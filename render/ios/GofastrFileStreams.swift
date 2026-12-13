import Foundation

/// Binary I/O for admitted files/v1 stream transfers. A generated iOS host
/// supplies this bridge when it binds the UIKit renderer with the Go app.
public struct GofastrIOSFileStreams {
    let chunkSize: Int
    let beginImport: (String, String, String, String) throws -> Void
    let writeImport: (String, Data) throws -> Void
    let finishImport: (String) throws -> Void
    let finishMultiImport: (String) throws -> Void
    let readExport: (String) throws -> Data
    let check: (String) throws -> Void
    let cancel: (String) -> Void
    let release: (String) -> Void

    public init(
        chunkSize: Int,
        beginImport: @escaping (String, String, String, String) throws -> Void,
        writeImport: @escaping (String, Data) throws -> Void,
        finishImport: @escaping (String) throws -> Void,
        finishMultiImport: @escaping (String) throws -> Void,
        readExport: @escaping (String) throws -> Data,
        check: @escaping (String) throws -> Void,
        cancel: @escaping (String) -> Void,
        release: @escaping (String) -> Void
    ) {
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

    public static func check(_ call: (AutoreleasingUnsafeMutablePointer<NSError?>) -> Bool) throws {
        var error: NSError?
        guard call(&error) else { throw error ?? CocoaError(.fileWriteUnknown) }
    }

    public static func read(_ call: (AutoreleasingUnsafeMutablePointer<NSError?>) -> Data?) throws -> Data {
        var error: NSError?
        let data = call(&error)
        if let error { throw error }
        return data ?? Data()
    }
}

/// Bounded chunked import/export worker bound to one opaque Go file transfer ID.
final class MobileFileStream {
    private enum State { case copying, publishing, cancelled }
    private let bridge: GofastrIOSFileStreams
    private let id: String
    private let directory: String
    private let coordinator = NSFileCoordinator(filePresenter: nil)
    private let scopeAccess: MobileFileAccess.SecurityScopeAccess
    private let lock = NSLock()
    private var state = State.copying
    private var released = false

    init(
        _ bridge: GofastrIOSFileStreams,
        id: String,
        directory: String,
        scopeAccess: @escaping MobileFileAccess.SecurityScopeAccess = MobileFileAccess.defaultSecurityScopeAccess
    ) {
        self.bridge = bridge
        self.id = id
        self.directory = directory
        self.scopeAccess = scopeAccess
    }

    var isCancelled: Bool { lock.withLock { state == .cancelled } }
    var isPublishing: Bool { lock.withLock { state == .publishing } }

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

    func checkTransferActive() throws {
        try check()
    }

    private func check() throws {
        if isCancelled { throw CocoaError(.userCancelled) }
        try bridge.check(id)
    }

    private func importOne(_ url: URL, allowedExtensions: [String], limit: Int64) throws -> Int64 {
        var copied: Int64 = 0
        try MobileFileAccess.withStreamInput(
            url,
            allowedExtensions: allowedExtensions,
            limit: limit,
            coordinator: coordinator,
            scopeAccess: scopeAccess
        ) { handle, size, name, mediaType in
            try check()
            try bridge.beginImport(id, directory, name, mediaType)
            copied = size
            var remaining = size
            while true {
                try check()
                guard let data = try handle.read(upToCount: bridge.chunkSize), !data.isEmpty else { break }
                guard Int64(data.count) <= remaining else { throw MobileFileAccess.Failure.tooLarge }
                try bridge.writeImport(id, data)
                remaining -= Int64(data.count)
            }
            guard remaining == 0 else { throw MobileFileAccess.Failure.invalid }
        }
        try check()
        try bridge.finishImport(id)
        return copied
    }

    /// Coordinates a read of `url` against concurrent document writers using
    /// this stream's cancellable `NSFileCoordinator`.
    func coordinateRead<T>(at url: URL, _ body: (URL) throws -> T) throws -> T {
        precondition(!Thread.isMainThread)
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
        guard let result else { throw MobileFileAccess.Failure.invalid }
        return try result.get()
    }

    /// Streams directly from an already-opened, O_NOFOLLOW-validated regular-file
    /// descriptor into `iosfilebind` in bounded chunks without reopening by path.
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
        precondition(!Thread.isMainThread)
        guard (1...(32 << 10)).contains(bridge.chunkSize),
              maxBytes > 0,
              expectedSize >= 0,
              expectedSize <= maxBytes else {
            throw MobileFileAccess.Failure.tooLarge
        }
        var beforeStat = stat()
        guard fstat(fd, &beforeStat) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        guard (beforeStat.st_mode & S_IFMT) == S_IFREG else {
            throw MobileFileAccess.Failure.invalid
        }
        let baseline = DescriptorSnapshot(stat: beforeStat)
        guard baseline.size == expectedSize else {
            throw MobileFileAccess.Failure.invalid
        }
        if let expectedSnapshot, baseline != expectedSnapshot {
            throw MobileFileAccess.Failure.invalid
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
                throw MobileFileAccess.Failure.tooLarge
            }
            if Int64(count) > expectedSize - total {
                throw MobileFileAccess.Failure.invalid
            }
            try bridge.writeImport(id, Data(buffer[0..<count]))
            total += Int64(count)
        }
        guard total == expectedSize else { throw MobileFileAccess.Failure.invalid }
        var afterStat = stat()
        guard fstat(fd, &afterStat) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        guard (afterStat.st_mode & S_IFMT) == S_IFREG,
              DescriptorSnapshot(stat: afterStat) == baseline else {
            throw MobileFileAccess.Failure.invalid
        }
        try check()
        try bridge.finishImport(id)
        return total
    }

    /// Streams an already-sniffed header prefix followed by the remainder of an
    /// already-opened, `O_NOFOLLOW`-validated regular-file descriptor directly into
    /// `iosfilebind` in bounded chunks without buffering the whole file in memory.
    func importValidatedDescriptorWithPrefix(
        _ fd: Int32,
        prefix: [UInt8],
        name: String,
        mediaType: String,
        expectedSize: Int64,
        maxBytes: Int64
    ) throws -> Int64 {
        precondition(!Thread.isMainThread)
        guard (1...(32 << 10)).contains(bridge.chunkSize),
              maxBytes > 0,
              expectedSize > 0,
              expectedSize <= maxBytes,
              Int64(prefix.count) <= expectedSize else {
            throw MobileFileAccess.Failure.tooLarge
        }
        try check()
        try bridge.beginImport(id, directory, name, mediaType)
        var total: Int64 = 0
        var prefixOffset = 0
        while prefixOffset < prefix.count {
            try check()
            let part = min(bridge.chunkSize, prefix.count - prefixOffset)
            try bridge.writeImport(id, Data(prefix[prefixOffset..<(prefixOffset + part)]))
            prefixOffset += part
            total += Int64(part)
        }
        var buffer = [UInt8](repeating: 0, count: bridge.chunkSize)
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
                throw MobileFileAccess.Failure.tooLarge
            }
            if Int64(count) > expectedSize - total {
                throw MobileFileAccess.Failure.invalid
            }
            try bridge.writeImport(id, Data(buffer[0..<count]))
            total += Int64(count)
        }
        guard total == expectedSize else { throw MobileFileAccess.Failure.invalid }
        try check()
        try bridge.finishImport(id)
        return total
    }

    /// Streams validated in-memory bytes (such as a normalized metadata-stripped
    /// photo) into `iosfilebind` in bounded chunks.
    func importValidatedMemoryData(
        _ data: Data,
        name: String,
        mediaType: String,
        maxBytes: Int64
    ) throws -> Int64 {
        precondition(!Thread.isMainThread)
        guard (1...(32 << 10)).contains(bridge.chunkSize),
              !data.isEmpty,
              maxBytes > 0,
              Int64(data.count) <= maxBytes else {
            throw MobileFileAccess.Failure.tooLarge
        }
        try check()
        try bridge.beginImport(id, directory, name, mediaType)
        var offset = data.startIndex
        while offset < data.endIndex {
            try check()
            let end = min(data.endIndex, offset + bridge.chunkSize)
            try bridge.writeImport(id, data[offset..<end])
            offset = end
        }
        try check()
        try bridge.finishImport(id)
        return Int64(data.count)
    }

    func finishMultiImport() throws {
        precondition(!Thread.isMainThread)
        try check()
        do {
            try bridge.finishMultiImport(id)
        } catch {
            try check()
            throw error
        }
    }

    func readSingle(_ url: URL, pick: MobileStreamPick) throws -> MobileFileStatus {
        guard (1...(32 << 10)).contains(bridge.chunkSize), pick.isValid else { throw MobileFileAccess.Failure.invalid }
        let allowed = try MobileFileAccess.streamExtensions(pick.extensions)
        try check()
        _ = try importOne(url, allowedExtensions: allowed, limit: pick.maxBytes)
        return .completed
    }

    func readMultiple(_ urls: [URL], pick: MobileMultiPick) throws -> MobileFileStatus {
        guard (1...(32 << 10)).contains(bridge.chunkSize),
              pick.isValid,
              !urls.isEmpty,
              urls.count <= pick.maxFiles else { throw MobileFileAccess.Failure.invalid }
        let allowed = try MobileFileAccess.streamExtensions(pick.extensions)
        try check()
        var remainingTotal = pick.maxTotalBytes
        for url in urls {
            try check()
            let copied = try importOne(url, allowedExtensions: allowed, limit: min(pick.maxBytes, remainingTotal))
            remainingTotal -= copied
        }
        try check()
        try bridge.finishMultiImport(id)
        return .completed
    }

    func runSingleImport(_ url: URL, pick: MobileStreamPick) -> MobileFileStatus {
        do {
            let status = try readSingle(url, pick: pick)
            if isCancelled {
                discard()
                return .cancelled
            }
            return status
        } catch {
            discard()
            return isCancelled ? .cancelled : MobileFileAccess.status(for: error)
        }
    }

    func runMultiImport(_ urls: [URL], pick: MobileMultiPick) -> MobileFileStatus {
        do {
            let status = try readMultiple(urls, pick: pick)
            if isCancelled {
                discard()
                return .cancelled
            }
            return status
        } catch {
            discard()
            return isCancelled ? .cancelled : MobileFileAccess.status(for: error)
        }
    }

    func writeExport(_ export: MobileStreamExport, to folder: URL,
                     move: @escaping (URL, URL) throws -> Void = { try FileManager.default.moveItem(at: $0, to: $1) }) throws {
        precondition(!Thread.isMainThread)
        guard (1...(32 << 10)).contains(bridge.chunkSize), export.isValid, folder.isFileURL else {
            throw MobileFileAccess.Failure.invalid
        }
        try check()
        let stopScope = scopeAccess(folder)
        defer { stopScope() }
        var coordinationError: NSError?
        var result: Result<Void, Error>?
        coordinator.coordinate(writingItemAt: folder, options: [], error: &coordinationError) { coordinated in
            result = Result { try writeCoordinatedExport(export, to: coordinated, move: move) }
        }
        if let result { try result.get(); return }
        if let coordinationError { throw coordinationError }
        throw MobileFileAccess.Failure.invalid
    }

    private func writeCoordinatedExport(_ export: MobileStreamExport, to folder: URL,
                                        move: (URL, URL) throws -> Void) throws {
        try check()
        let metadata = try folder.resourceValues(forKeys: [.isDirectoryKey, .isSymbolicLinkKey])
        guard metadata.isDirectory == true, metadata.isSymbolicLink != true else {
            throw MobileFileAccess.Failure.unsupported
        }
        let manager = FileManager.default
        let destination = folder.appendingPathComponent(export.name, isDirectory: false)
        // The folder picker does not confirm replacements.
        guard !manager.fileExists(atPath: destination.path) else { throw CocoaError(.fileWriteFileExists) }
        let staging = folder.appendingPathComponent(".gofastr-export-\(UUID().uuidString)", isDirectory: true)
        try manager.createDirectory(at: staging, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        defer { try? manager.removeItem(at: staging) }
        let temporary = staging.appendingPathComponent(export.name, isDirectory: false)
        guard manager.createFile(atPath: temporary.path, contents: nil, attributes: [.posixPermissions: 0o600]) else {
            throw MobileFileAccess.Failure.invalid
        }
        let output = try FileHandle(forWritingTo: temporary)
        defer { try? output.close() }
        while true {
            try check()
            let chunk = try bridge.readExport(id)
            if chunk.isEmpty { break }
            guard chunk.count <= bridge.chunkSize else { throw MobileFileAccess.Failure.invalid }
            try output.write(contentsOf: chunk)
        }
        try output.close()
        try check()
        let canPublish = lock.withLock {
            guard state == .copying else { return false }
            state = .publishing
            return true
        }
        guard canPublish else { throw CocoaError(.userCancelled) }
        // Once publication starts, the worker owns the final outcome. Do
        // not hold the lock while a provider moves the file.
        try move(temporary, destination)
    }
}
