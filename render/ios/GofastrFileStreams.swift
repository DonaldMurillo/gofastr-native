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

/// Selective hello negotiation for UIKit capability and files/v1 operations.
enum MobileHelloNegotiation {
    static let streamOperation = "stream"
    static let multiImportOperation = "multi-import"

    static func shouldDowngradeMultiImport(replyErrorMessage: String?, operations: [String: [String]]) -> Bool {
        guard operations["files/v1"]?.contains(multiImportOperation) == true,
              let message = replyErrorMessage else { return false }
        return message == "nativeui: invalid operation for capability \"files/v1\"" ||
            message == "nativeui: invalid operations for capability \"files/v1\"" ||
            message == "nativeui: multi-file import requires streamed files"
    }

    static func downgradeMultiImport(in operations: [String: [String]]) -> [String: [String]] {
        var downgraded = operations
        if let existing = downgraded["files/v1"] {
            let remaining = existing.filter { $0 != multiImportOperation }
            if remaining.isEmpty { downgraded.removeValue(forKey: "files/v1") }
            else { downgraded["files/v1"] = remaining }
        }
        return downgraded
    }

    static func connect<Reply>(
        capabilities: [String: String],
        operations: [String: [String]],
        errorMessage: @escaping (Reply) -> String?,
        send: @escaping ([String: Any], @escaping (Result<Reply, Error>) -> Void) -> Void,
        completion: @escaping (Result<Reply, Error>) -> Void
    ) {
        let hello: [String: Any] = ["minimum": 1, "maximum": 1, "renderer": "uikit", "capabilities": capabilities, "operations": operations]
        send(["kind": "hello", "hello": hello]) { result in
            handleReply(result, capabilities: capabilities, operations: operations, triedLegacyWithoutOperations: false, errorMessage: errorMessage, send: send, completion: completion)
        }
    }

    static func handleReply<Reply>(
        _ result: Result<Reply, Error>,
        capabilities: [String: String],
        operations: [String: [String]],
        triedLegacyWithoutOperations: Bool = false,
        errorMessage: @escaping (Reply) -> String?,
        send: @escaping ([String: Any], @escaping (Result<Reply, Error>) -> Void) -> Void,
        completion: @escaping (Result<Reply, Error>) -> Void
    ) {
        var nextCapabilities = capabilities
        var nextOperations = operations
        var nextLegacy = triedLegacyWithoutOperations
        switch result {
        case .failure(let error) where !nextLegacy && error.localizedDescription == "nativeui: invalid command":
            nextLegacy = true
            nextCapabilities.removeValue(forKey: "lifecycle/v1")
        case .success(let reply):
            let message = errorMessage(reply)
            if message == "nativeui: invalid capability \"lifecycle/v1\"", nextCapabilities["lifecycle/v1"] != nil {
                nextCapabilities.removeValue(forKey: "lifecycle/v1")
            } else if !nextLegacy, shouldDowngradeMultiImport(replyErrorMessage: message, operations: nextOperations) {
                nextOperations = downgradeMultiImport(in: nextOperations)
            } else {
                completion(result)
                return
            }
        default:
            completion(result)
            return
        }
        var retryHello: [String: Any] = ["minimum": 1, "maximum": 1, "renderer": "uikit", "capabilities": nextCapabilities]
        if !nextLegacy { retryHello["operations"] = nextOperations }
        send(["kind": "hello", "hello": retryHello]) { nextResult in
            handleReply(nextResult, capabilities: nextCapabilities, operations: nextOperations, triedLegacyWithoutOperations: nextLegacy, errorMessage: errorMessage, send: send, completion: completion)
        }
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
