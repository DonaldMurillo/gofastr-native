import AppKit

/// Binary I/O for the admitted files/v1 transfer. A generated host supplies
/// this bridge when it binds the renderer together with the Go app.
public struct GofastrMacFileStreams {
    let chunkSize: Int
    let beginImport: (String, String, String, String) throws -> Void
    let writeImport: (String, Data) throws -> Void
    let finishImport: (String) throws -> Void
    let readExport: (String) throws -> Data
    let check: (String) throws -> Void
    let cancel: (String) -> Void
    let release: (String) -> Void

    public init(chunkSize: Int, beginImport: @escaping (String, String, String, String) throws -> Void,
                writeImport: @escaping (String, Data) throws -> Void, finishImport: @escaping (String) throws -> Void,
                readExport: @escaping (String) throws -> Data, check: @escaping (String) throws -> Void,
                cancel: @escaping (String) -> Void, release: @escaping (String) -> Void) {
        self.chunkSize = chunkSize
        self.beginImport = beginImport
        self.writeImport = writeImport
        self.finishImport = finishImport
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

    init(_ bridge: GofastrMacFileStreams, id: String, directory: String) {
        self.bridge = bridge
        self.id = id
        self.directory = directory
    }

    var isCancelled: Bool { lock.withLock { state == .cancelled } }

    @discardableResult
    func cancel() -> Bool {
        let stopped = lock.withLock {
            guard state == .copying else { return false }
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

    func read(_ url: URL, suffixes: [String], limit: Int64) throws -> MacFileOutcome {
        guard (1...(32 << 10)).contains(bridge.chunkSize) else { throw MacFileAccess.Failure.invalid }
        try check()
        try MacFileAccess.withInput(url, suffixes: suffixes, limit: limit, coordinator: coordinator) { input, size in
            try check()
            try bridge.beginImport(id, directory, url.lastPathComponent, MacFileAccess.mediaType(of: url))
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
    private let transfer: (URL) throws -> MacFileOutcome
    private let done: (MacFileOutcome) -> Void
    private var owners: Set<ObjectIdentifier> = []
    private var observers: [NSObjectProtocol] = []
    private var progress: MacFileProgress?

    init(stream: MacFileStream, picker: NSSavePanel? = nil, owner: NSWindow, worker: DispatchQueue, title: String,
         transfer: @escaping (URL) throws -> MacFileOutcome, done: @escaping (MacFileOutcome) -> Void) {
        self.stream = stream
        self.picker = picker
        self.owner = owner
        self.worker = worker
        self.title = title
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

    func selected(_ answer: NSApplication.ModalResponse, _ url: URL?) {
        guard phase == .choosing else { return }
        guard answer == .OK else { return finish(.cancelled) }
        guard let url else { return finish(.failed) }
        phase = .selected
        // Allow AppKit to finish ending the chooser before adding its successor.
        DispatchQueue.main.async { self.copy(url) }
    }

    func start(_ url: URL) {
        guard phase == .choosing else { return }
        phase = .selected
        copy(url)
    }

    private func copy(_ url: URL) {
        guard phase == .selected else { return }
        guard let owner else { return finish(.cancelled) }
        let progress = MacFileProgress(title: title) { [weak self] in self?.cancel() }
        self.progress = progress
        phase = .copying
        owner.beginSheet(progress) { [weak self] _ in self?.cancel() }
        worker.async {
            let outcome: MacFileOutcome
            do { outcome = try self.transfer(url) }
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
        if let picker { picker.sheetParent?.endSheet(picker, returnCode: .cancel) }
        if let progress { progress.sheetParent?.endSheet(progress, returnCode: .cancel) }
    }

    func cancelForStop() {
        cancel()
        stream.discard()
        if let picker { picker.sheetParent?.endSheet(picker, returnCode: .cancel) }
        if let progress { progress.sheetParent?.endSheet(progress, returnCode: .cancel) }
    }

    private func finish(_ outcome: MacFileOutcome) {
        guard phase != .finished else { return }
        phase = .finished
        let outcome = stream.isCancelled ? .cancelled : outcome
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers.removeAll()
        if let progress { progress.sheetParent?.endSheet(progress) }
        done(outcome)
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
