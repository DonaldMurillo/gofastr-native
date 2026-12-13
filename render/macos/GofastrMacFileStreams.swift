import AppKit

/// Binary I/O for the admitted files/v1 transfer. A generated host supplies
/// this bridge when it binds the renderer together with the Go app.
public struct GofastrMacFileStreams {
    let chunkSize: Int
    let beginImport: (String, String, String, String) throws -> Void
    let writeImport: (String, Data) throws -> Void
    let finishImport: (String) throws -> Void
    let finishMultiImport: ((String) throws -> Void)?
    let readExport: (String) throws -> Data
    let check: (String) throws -> Void
    let cancel: (String) -> Void
    let release: (String) -> Void

    /// Supply `finishMultiImport` to enable multi-file import negotiation.
    public init(chunkSize: Int, beginImport: @escaping (String, String, String, String) throws -> Void,
                writeImport: @escaping (String, Data) throws -> Void, finishImport: @escaping (String) throws -> Void,
                finishMultiImport: ((String) throws -> Void)? = nil,
                readExport: @escaping (String) throws -> Data, check: @escaping (String) throws -> Void,
                cancel: @escaping (String) -> Void, release: @escaping (String) -> Void) {
        self.chunkSize = chunkSize
        self.beginImport = beginImport
        self.writeImport = writeImport
        self.finishImport = finishImport
        self.finishMultiImport = finishMultiImport
        self.readExport = readExport
        self.check = check
        self.cancel = cancel
        self.release = release
    }
}

/// Cancellation stops admission to the final rename. Once that commit
/// starts, its result decides the outcome. The lock never covers file I/O.
final class MacFileStream {
    private enum State { case copying, cancelled, committing }
    private let bridge: GofastrMacFileStreams
    private let id: String
    private let directory: String
    private let coordinator = NSFileCoordinator(filePresenter: nil)
    private let lock = NSLock()
    private var state = State.copying
    private var released = false
    private var claimed = false

    init(_ bridge: GofastrMacFileStreams, id: String, directory: String) {
        self.bridge = bridge
        self.id = id
        self.directory = directory
    }

    var isCancelled: Bool { lock.withLock { state == .cancelled } }
    var supportsMultiImport: Bool { bridge.finishMultiImport != nil }

    func claim() {
        lock.withLock { claimed = true }
    }

    @discardableResult
    func cancel(onlyIfClaimed: Bool = false) -> Bool {
        let stopped = lock.withLock {
            guard state == .copying, !released, claimed || !onlyIfClaimed else { return false }
            state = .cancelled
            return true
        }
        if stopped {
            bridge.cancel(id)
            DispatchQueue.global(qos: .userInitiated).async { [coordinator] in coordinator.cancel() }
        }
        return stopped
    }

    func discard() {
        let shouldRelease = lock.withLock {
            guard !released else { return false }
            released = true
            return true
        }
        if shouldRelease { bridge.release(id) }
    }

    private func check() throws {
        if isCancelled { throw CocoaError(.userCancelled) }
        try bridge.check(id)
    }

    /// Checks both local stream cancellation and Go bridge liveness, mapping
    /// any cancelled/released bridge state to `CocoaError(.userCancelled)`.
    func checkTransferActive() throws {
        if isCancelled { throw CocoaError(.userCancelled) }
        do {
            try bridge.check(id)
        } catch {
            throw CocoaError(.userCancelled)
        }
    }

    struct DescriptorSnapshot: Equatable {
        let device: Int64
        let inode: UInt64
        let size: Int64
        let mtimeSec: Int64
        let mtimeNsec: Int64
        let ctimeSec: Int64
        let ctimeNsec: Int64

        init(stat st: stat) {
            self.device = Int64(st.st_dev)
            self.inode = UInt64(st.st_ino)
            self.size = Int64(st.st_size)
            self.mtimeSec = Int64(st.st_mtimespec.tv_sec)
            self.mtimeNsec = Int64(st.st_mtimespec.tv_nsec)
            self.ctimeSec = Int64(st.st_ctimespec.tv_sec)
            self.ctimeNsec = Int64(st.st_ctimespec.tv_nsec)
        }
    }

    func finishMultiImport() throws {
        guard let finish = bridge.finishMultiImport else { throw MacFileAccess.Failure.unsupported }
        try checkTransferActive()
        do {
            try finish(id)
        } catch {
            try checkTransferActive()
            throw error
        }
    }

    private func importFile(_ url: URL, suffixes: [String], limit: Int64) throws -> Int64 {
        var copied: Int64 = 0
        try MacFileAccess.withInput(url, suffixes: suffixes, limit: limit, coordinator: coordinator) { input, size in
            try check()
            try bridge.beginImport(id, directory, url.lastPathComponent, MacFileAccess.mediaType(of: url))
            copied = size
            var remaining = size
            while true {
                try check()
                guard let data = try input.read(upToCount: bridge.chunkSize), !data.isEmpty else { break }
                guard data.count <= remaining else { throw MacFileAccess.Failure.invalid }
                try bridge.writeImport(id, data)
                remaining -= Int64(data.count)
            }
            guard remaining == 0 else { throw MacFileAccess.Failure.invalid }
        }
        try check()
        try bridge.finishImport(id)
        return copied
    }

    func read(_ url: URL, suffixes: [String], limit: Int64) throws -> MacFileOutcome {
        guard (1...(32 << 10)).contains(bridge.chunkSize), limit > 0 else { throw MacFileAccess.Failure.invalid }
        try check()
        _ = try importFile(url, suffixes: suffixes, limit: limit)
        return .imported
    }

    /// Coordinates a read of `url` against concurrent document writers using
    /// this stream's cancellable `NSFileCoordinator`.
    func coordinateRead<T>(at url: URL, _ body: (URL) throws -> T) throws -> T {
        try check()
        var coordinationError: NSError?
        var result: Result<T, Error>?
        coordinator.coordinate(readingItemAt: url, options: .withoutChanges, error: &coordinationError) { source in
            result = Result {
                try self.check()
                return try body(source)
            }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw MacFileAccess.Failure.invalid }
        return try result.get()
    }

    /// Streams directly from an already-opened, O_NOFOLLOW-validated regular-file
    /// descriptor into `macfilebind` in bounded chunks without reopening by path.
    /// Captures and re-verifies descriptor identity, size, mtime, and ctime across
    /// the copy so concurrent in-place modifications (including same-size overwrites)
    /// fail before committing the staged file.
    func importValidatedDescriptor(
        _ fd: Int32,
        name: String,
        mediaType: String,
        expectedSize: Int64,
        maxBytes: Int64,
        expectedSnapshot: DescriptorSnapshot? = nil
    ) throws -> Int64 {
        guard (1...(32 << 10)).contains(bridge.chunkSize),
              maxBytes > 0,
              expectedSize >= 0,
              expectedSize <= maxBytes else {
            throw MacFileAccess.Failure.tooLarge
        }
        var beforeStat = stat()
        guard fstat(fd, &beforeStat) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        guard (beforeStat.st_mode & S_IFMT) == S_IFREG else {
            throw MacFileAccess.Failure.invalid
        }
        let baseline = DescriptorSnapshot(stat: beforeStat)
        guard baseline.size == expectedSize else {
            throw MacFileAccess.Failure.invalid
        }
        if let expectedSnapshot, baseline != expectedSnapshot {
            throw MacFileAccess.Failure.invalid
        }

        try check()
        try bridge.beginImport(id, directory, name, mediaType)
        var buffer = [UInt8](repeating: 0, count: bridge.chunkSize)
        var total: Int64 = 0
        while true {
            try check()
            let count = buffer.withUnsafeMutableBytes { raw -> Int in
                Darwin.read(fd, raw.baseAddress!, bridge.chunkSize)
            }
            if count < 0 {
                let code = errno
                if code == EINTR { continue }
                throw NSError(domain: NSPOSIXErrorDomain, code: Int(code))
            }
            if count == 0 { break }
            if Int64(count) > maxBytes - total {
                throw MacFileAccess.Failure.tooLarge
            }
            if Int64(count) > expectedSize - total {
                throw MacFileAccess.Failure.invalid
            }
            try bridge.writeImport(id, Data(buffer[0..<count]))
            total += Int64(count)
        }
        guard total == expectedSize else { throw MacFileAccess.Failure.invalid }

        var afterStat = stat()
        guard fstat(fd, &afterStat) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        guard (afterStat.st_mode & S_IFMT) == S_IFREG,
              DescriptorSnapshot(stat: afterStat) == baseline else {
            throw MacFileAccess.Failure.invalid
        }

        try check()
        try bridge.finishImport(id)
        return total
    }

    func readMultiple(_ urls: [URL], suffixes: [String], maxFiles: Int,
                      maxBytes: Int64, maxTotalBytes: Int64) throws -> MacFileOutcome {
        guard let finishMultiImport = bridge.finishMultiImport else { throw CocoaError(.featureUnsupported) }
        guard (1...(32 << 10)).contains(bridge.chunkSize),
              (1...MacFiles.MultiPick.maxPickedFiles).contains(maxFiles),
              maxBytes > 0, maxTotalBytes > 0,
              !urls.isEmpty, urls.count <= maxFiles else { throw MacFileAccess.Failure.invalid }
        try check()
        var remainingTotal = maxTotalBytes
        for url in urls {
            try check()
            let copied = try importFile(url, suffixes: suffixes, limit: min(maxBytes, remainingTotal))
            remainingTotal -= copied
        }
        try check()
        try finishMultiImport(id)
        return .imported
    }

    func write(to url: URL) throws -> MacFileOutcome {
        guard (1...(32 << 10)).contains(bridge.chunkSize) else { throw MacFileAccess.Failure.invalid }
        try check()
        try MacFileAccess.withDestination(url, coordinator: coordinator) { destination in
            try check()
            // A sibling on the same filesystem makes POSIX rename atomic.
            var path = destination.deletingLastPathComponent().appendingPathComponent(".gofastr-export-XXXXXX").path.utf8CString
            let descriptor = path.withUnsafeMutableBufferPointer { mkstemp($0.baseAddress!) }
            guard descriptor >= 0 else { throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno)) }
            let temporary = path.withUnsafeBufferPointer { String(cString: $0.baseAddress!) }
            defer { unlink(temporary) }
            let output = FileHandle(fileDescriptor: descriptor, closeOnDealloc: true)
            while true {
                try check()
                let data = try bridge.readExport(id)
                if data.isEmpty { break }
                guard data.count <= bridge.chunkSize else { throw MacFileAccess.Failure.invalid }
                try output.write(contentsOf: data)
            }
            try output.close()
            try check()
            try lock.withLock {
                guard state == .copying else { throw CocoaError(.userCancelled) }
                state = .committing
            }
            guard rename(temporary, destination.path) == 0 else {
                throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
            }
        }
        return .saved
    }
}

/// Main-thread lifetime of a single chooser and its owned copy sheet.
final class MacFileStreamTask {
    private enum Phase { case choosing, selected, copying, finished }
    private var phase = Phase.choosing
    private let stream: MacFileStream
    private let picker: NSSavePanel?
    private weak var owner: NSWindow?
    private let worker: DispatchQueue
    private let title: String
    private let maxSelection: Int
    private let onEndSheet: (() -> Void)?
    private let transfer: ([URL]) throws -> MacFileOutcome
    private let done: (MacFileOutcome) -> Void
    private var owners: Set<ObjectIdentifier> = []
    private var observers: [NSObjectProtocol] = []
    private var progress: MacFileProgress?

    init(stream: MacFileStream, picker: NSSavePanel? = nil, owner: NSWindow, worker: DispatchQueue, title: String,
         maxSelection: Int = 1, onEndSheet: (() -> Void)? = nil,
         transfer: @escaping ([URL]) throws -> MacFileOutcome, done: @escaping (MacFileOutcome) -> Void) {
        self.stream = stream
        stream.claim()
        self.picker = picker
        self.owner = owner
        self.worker = worker
        self.title = title
        self.maxSelection = maxSelection
        self.onEndSheet = onEndSheet
        self.transfer = transfer
        self.done = done
        var ancestor: NSWindow? = owner
        while let window = ancestor {
            owners.insert(ObjectIdentifier(window))
            observers.append(NotificationCenter.default.addObserver(forName: NSWindow.willCloseNotification,
                                                                     object: window, queue: nil) { [weak self] note in
                if let window = note.object as? NSWindow { self?.ownerLost(window) }
            })
            ancestor = window.sheetParent
        }
    }

    convenience init(stream: MacFileStream, picker: NSSavePanel, owner: NSWindow, worker: DispatchQueue, title: String,
                     transfer: @escaping (URL) throws -> MacFileOutcome, done: @escaping (MacFileOutcome) -> Void) {
        self.init(stream: stream, picker: picker, owner: owner, worker: worker, title: title, maxSelection: 1,
                  transfer: { urls in
                      guard urls.count == 1 else { throw MacFileAccess.Failure.invalid }
                      return try transfer(urls[0])
                  }, done: done)
    }

    func start(_ url: URL) {
        guard phase == .choosing else { return }
        phase = .selected
        copy([url])
    }

    func startWithoutPicker() {
        guard phase == .choosing else { return }
        phase = .selected
        copy([])
    }

    func selected(_ answer: NSApplication.ModalResponse, _ url: URL?) {
        selected(answer, url.map { [$0] } ?? [])
    }

    func selected(_ answer: NSApplication.ModalResponse, _ urls: [URL]) {
        guard phase == .choosing else { return }
        guard answer == .OK else { return finish(.cancelled) }
        guard !urls.isEmpty, urls.count <= maxSelection else { return finish(.failed) }
        phase = .selected
        // Allow AppKit to finish ending the chooser before adding its successor.
        DispatchQueue.main.async { self.copy(urls) }
    }

    private func copy(_ urls: [URL]) {
        guard phase == .selected else { return }
        guard let owner else { return finish(.cancelled) }
        let progress = MacFileProgress(title: title) { [weak self] in self?.cancel() }
        self.progress = progress
        phase = .copying
        let onEndSheet = self.onEndSheet
        owner.beginSheet(progress) { [weak self] _ in
            self?.cancel()
            onEndSheet?()
        }
        worker.async {
            let outcome: MacFileOutcome
            do { outcome = try self.transfer(urls) }
            catch { outcome = MacFileAccess.outcome(for: error) }
            DispatchQueue.main.async { self.finish(outcome) }
        }
    }

    private func cancel() {
        guard phase != .finished else { return }
        if stream.cancel() { progress?.stopping() }
        if phase != .copying { finish(.cancelled) }
    }

    func ownerLost(_ window: NSWindow) {
        guard owners.contains(ObjectIdentifier(window)) else { return }
        cancel()
        stream.discard()
        if let picker { picker.sheetParent?.endSheet(picker, returnCode: .cancel) }
        if let progress { (progress.sheetParent ?? owner)?.endSheet(progress, returnCode: .cancel) }
    }

    func cancelForStop() {
        cancel()
        if let picker { picker.sheetParent?.endSheet(picker, returnCode: .cancel) }
        if let progress { (progress.sheetParent ?? owner)?.endSheet(progress, returnCode: .cancel) }
    }

    private func finish(_ outcome: MacFileOutcome) {
        guard phase != .finished else { return }
        phase = .finished
        let outcome = stream.isCancelled ? .cancelled : outcome
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers.removeAll()
        if let progress { (progress.sheetParent ?? owner)?.endSheet(progress) }
        done(outcome)
    }
}

/// Watches the importing owner while Go settles a completed stream import so
/// owner loss after copy still revokes the transfer before settlement.
final class MacFileSettlement {
    let stream: MacFileStream
    private var owners: Set<ObjectIdentifier> = []
    private var observers: [NSObjectProtocol] = []

    init(stream: MacFileStream, owner: NSWindow) {
        self.stream = stream
        var ancestor: NSWindow? = owner
        while let window = ancestor {
            owners.insert(ObjectIdentifier(window))
            observers.append(NotificationCenter.default.addObserver(forName: NSWindow.willCloseNotification,
                                                                     object: window, queue: nil) { [weak self] note in
                if let window = note.object as? NSWindow { self?.ownerLost(window) }
            })
            ancestor = window.sheetParent
        }
    }

    func ownerLost(_ window: NSWindow) {
        guard owners.contains(ObjectIdentifier(window)) else { return }
        end()
    }

    func end() {
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers.removeAll()
        stream.discard()
    }

    deinit {
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
    }
}

private final class MacFileProgress: NSPanel {
    private let label: NSTextField
    private let button = NSButton(title: "Cancel", target: nil, action: nil)
    private let cancel: () -> Void

    init(title: String, cancel: @escaping () -> Void) {
        label = NSTextField(labelWithString: title)
        self.cancel = cancel
        super.init(contentRect: NSRect(x: 0, y: 0, width: 330, height: 96),
                   styleMask: [.titled], backing: .buffered, defer: false)
        self.title = title
        isReleasedWhenClosed = false
        let spinner = NSProgressIndicator()
        spinner.style = .spinning
        spinner.controlSize = .small
        spinner.startAnimation(nil)
        button.target = self
        button.action = #selector(cancelCopy)
        button.keyEquivalent = "\u{1b}"

        let row = NSStackView(views: [spinner, label, NSView(), button])
        row.alignment = .centerY
        row.spacing = 10
        row.translatesAutoresizingMaskIntoConstraints = false
        contentView?.addSubview(row)
        if let contentView {
            NSLayoutConstraint.activate([
                spinner.widthAnchor.constraint(equalToConstant: 16),
                spinner.heightAnchor.constraint(equalTo: spinner.widthAnchor),
                row.leadingAnchor.constraint(equalTo: contentView.leadingAnchor, constant: 20),
                row.trailingAnchor.constraint(equalTo: contentView.trailingAnchor, constant: -20),
                row.centerYAnchor.constraint(equalTo: contentView.centerYAnchor),
            ])
        }
    }

    func stopping() {
        button.isEnabled = false
        label.stringValue = "Cancelling…"
    }

    @objc private func cancelCopy() { cancel() }
}
