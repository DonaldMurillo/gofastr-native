import CryptoKit
import Darwin
import Foundation

#if canImport(UIKit)
import UIKit

enum GofastrTransfers: MobileServiceExtensionFactory {
    static let name = "gofastr.transfers/v1"
    private static let queue = TransferManager.serialQueue()
    private static var manager: TransferManager?

    static func capabilities() -> [String: String] { [name: "available"] }

    static func perform(payload: String, presenter: UIViewController?,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        queue.addOperation {
            do {
                if manager == nil {
                    let base = try FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask,
                                                           appropriateFor: nil, create: true)
                    manager = try TransferManager(base: base, queue: queue)
                }
                guard let manager else { throw TransferFailure.invalid }
                respond(.completed(try manager.perform(payload)))
            } catch {
                // Foundation errors can include both the request URL and the local filename.
                respond(.failed("Transfer operation failed."))
            }
        }
    }
}
#endif

private enum TransferFailure: Error {
    case invalid, storage, checksum, restart
}

private func hex(_ digest: SHA256.Digest) -> String {
    digest.map { String(format: "%02x", $0) }.joined()
}

private func matches(_ value: String, _ pattern: String) -> Bool {
    value.range(of: "\\A" + pattern + "\\z", options: .regularExpression) != nil
}

private func safeText(_ text: String, limit: Int) -> Bool {
    !text.isEmpty && text.utf8.count <= limit && !text.utf8.contains { $0 < 32 || $0 == 127 }
}

private func https(_ raw: String) throws -> URL {
    guard safeText(raw, limit: 2048), raw.hasPrefix("https://"),
          !raw.contains("\\"), !raw.contains(where: { $0.isWhitespace }),
          raw.range(of: "%(?![0-9a-fA-F]{2})", options: .regularExpression) == nil,
          let authority = raw.dropFirst(8).split(omittingEmptySubsequences: false, whereSeparator: {
              $0 == "/" || $0 == "?" || $0 == "#"
          }).first, !authority.isEmpty, !authority.contains("@"), !authority.contains("%"),
          authority.utf8.allSatisfy({ $0 < 128 }),
          let url = URL(string: raw), url.scheme == "https", url.user == nil, url.password == nil,
          let host = url.host, !host.isEmpty,
          (1...65535).contains(url.port ?? 443) else { throw TransferFailure.invalid }
    if let colon = authority.lastIndex(of: ":"), !authority.hasSuffix("]") {
        let port = authority[authority.index(after: colon)...]
        guard !port.isEmpty, port.allSatisfy({ $0.isNumber }), let parsed = Int(port),
              (1...65535).contains(parsed), parsed == url.port else { throw TransferFailure.invalid }
    }
    if !host.contains(":") {
        guard matches(host, #"[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*\.?"#)
        else { throw TransferFailure.invalid }
    }
    return url
}

private struct TransferRequest: Codable {
    let operation: String
    let transferId: String?
    let direction: String?
    let url: String?
    let localPath: String?
    let maxBytes: Int?
    let expectedSha256: String?
    var headers: [String: String]?
    let allowMetered: Bool

    init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        operation = try fields.decode(String.self, forKey: .operation)
        transferId = try fields.decodeIfPresent(String.self, forKey: .transferId)
        direction = try fields.decodeIfPresent(String.self, forKey: .direction)
        url = try fields.decodeIfPresent(String.self, forKey: .url)
        localPath = try fields.decodeIfPresent(String.self, forKey: .localPath)
        maxBytes = try fields.decodeIfPresent(Int.self, forKey: .maxBytes)
        expectedSha256 = try fields.decodeIfPresent(String.self, forKey: .expectedSha256)
        headers = try fields.decodeIfPresent([String: String].self, forKey: .headers)
        // Only an omitted flag defaults to false. An explicit null is invalid.
        allowMetered = fields.contains(.allowMetered) ? try fields.decode(Bool.self, forKey: .allowMetered) : false
    }

    private static let forbidden: Set<String> = [
        "host", "content-length", "transfer-encoding", "connection", "cookie", "range", "if-range",
        "content-range", "keep-alive", "proxy-connection", "te", "trailer", "upgrade"
    ]

    func validate() throws {
        let id = transferId ?? ""
        if operation != "enqueue" {
            guard direction == nil, url == nil, localPath == nil, maxBytes == nil,
                  expectedSha256 == nil, headers == nil, !allowMetered,
                  id.isEmpty ? ["status", "cleanup"].contains(operation) :
                    (["status", "pause", "resume", "cancel"].contains(operation) && matches(id, "xfer-[0-9a-f]{32}"))
            else { throw TransferFailure.invalid }
            return
        }
        guard id.isEmpty, direction == "download" || direction == "upload",
              let url, let localPath, safeText(localPath, limit: 256),
              !localPath.contains("\\"), !localPath.contains(":"),
              let maxBytes, (1...(64 << 20)).contains(maxBytes),
              expectedSha256.map({ matches($0, "[0-9a-f]{64}") }) ?? true,
              (headers?.count ?? 0) <= 8 else { throw TransferFailure.invalid }
        _ = try https(url)
        for segment in localPath.components(separatedBy: "/") {
            guard !segment.isEmpty, segment != ".", segment != "..",
                  segment.trimmingCharacters(in: .whitespacesAndNewlines) == segment else { throw TransferFailure.invalid }
        }
        var seen = Set<String>()
        for (name, value) in headers ?? [:] {
            guard matches(name, "[A-Za-z][A-Za-z0-9-]{0,63}"), !Self.forbidden.contains(name.lowercased()),
                  seen.insert(name.lowercased()).inserted, safeText(value, limit: 1024),
                  !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { throw TransferFailure.invalid }
        }
    }
}

private enum TransferState: String, Codable {
    case queued, running, paused, completed, cancelled, failed
    // Private to the manifest. The serial queue resolves this before serving status.
    case committing
    var active: Bool { self == .queued || self == .running || self == .paused }
}

// This is the only transfer shape sent to Go. No request or system error is encoded here.
private struct TransferSnapshot: Codable {
    let id, direction, localPath: String
    let allowMetered: Bool
    var state: TransferState = .queued
    var bytesTransferred = 0
    var totalBytes = 0
    var resumable = true
    var sha256: String?
    var error: String?
}

private struct TransferResult: Encodable {
    let operation: String
    var transfer: TransferSnapshot?
    var transfers: [TransferSnapshot]?
    var removedEntries: Int?
    var removedPartFiles: Int?
}

private struct Checkpoint: Codable {
    var request: TransferRequest
    var info: TransferSnapshot
    var validator: String?
    var validatorResource: String?
    var requiresCredentials = false

    var id: String { info.id }
    var download: Bool { info.direction == "download" }
    var limit: Int { request.maxBytes ?? 0 }
    var part: String { id + ".part" }

    var persisted: Checkpoint {
        var copy = self
        copy.request.headers = request.headers?.filter {
            !["authorization", "proxy-authorization"].contains($0.key.lowercased())
        }
        copy.requiresCredentials = copy.requiresCredentials || copy.request.headers?.count != request.headers?.count
        return copy
    }

    mutating func transition(_ state: TransferState) {
        info.state = state
        info.resumable = state.active
        info.error = state == .failed ? "Transfer failed." : nil
        if !state.active {
            request.headers = nil
            validator = nil
            validatorResource = nil
        }
        if state == .failed || state == .cancelled || (!download && state == .paused) {
            info.bytesTransferred = 0
            info.sha256 = nil
        }
    }

    func validate() throws {
        try request.validate()
        guard request.operation == "enqueue", matches(id, "xfer-[0-9a-f]{32}"),
              info.direction == request.direction, info.localPath == request.localPath,
              info.allowMetered == request.allowMetered,
              (0...limit).contains(info.bytesTransferred), (0...limit).contains(info.totalBytes),
              info.totalBytes == 0 || info.bytesTransferred <= info.totalBytes,
              info.sha256.map({ matches($0, "[0-9a-f]{64}") }) ?? true,
              info.resumable == info.state.active else { throw TransferFailure.invalid }
        if info.state == .committing || info.state == .completed {
            guard info.state != .committing || download, info.bytesTransferred == info.totalBytes,
                  let sha = info.sha256, request.expectedSha256 ?? sha == sha else { throw TransferFailure.invalid }
        }
        if let validator {
            guard validETag(validator) || httpDate(validator) != nil,
                  matches(validatorResource ?? "", "[0-9a-f]{64}") else { throw TransferFailure.invalid }
        }
    }
}

// Walk from a trusted directory descriptor. O_NOFOLLOW applies to every component,
// including the final filename. renameat keeps promotion on the same volume.
private struct TransferStorage {
    let root, files, staging: FileHandle
    let stagingURL: URL

    init(base: URL) throws {
        let fd = open(base.path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW)
        guard fd >= 0 else { throw TransferFailure.storage }
        defer { close(fd) }
        root = try Self.directory(fd, "gofastr-transfers")
        files = try Self.directory(root.fileDescriptor, "files")
        staging = try Self.directory(root.fileDescriptor, "staging")
        stagingURL = base.appendingPathComponent("gofastr-transfers/staging", isDirectory: true)
    }

    private static func directory(_ parent: Int32, _ name: String, create: Bool = true) throws -> FileHandle {
        if create && mkdirat(parent, name, 0o700) != 0 && errno != EEXIST { throw TransferFailure.storage }
        let fd = openat(parent, name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW)
        guard fd >= 0 else { throw TransferFailure.storage }
        return FileHandle(fileDescriptor: fd, closeOnDealloc: true)
    }

    private func target(_ path: String, create: Bool) throws -> (FileHandle, String) {
        var components = path.components(separatedBy: "/")
        let filename = components.removeLast()
        var folder = files
        for component in components {
            folder = try Self.directory(folder.fileDescriptor, component, create: create)
        }
        return (folder, filename)
    }

    func regular(_ folder: FileHandle, _ name: String, flags: Int32 = O_RDONLY) throws -> FileHandle {
        let fd = openat(folder.fileDescriptor, name, flags | O_NOFOLLOW | O_NONBLOCK, 0o600)
        guard fd >= 0 else { throw TransferFailure.storage }
        let handle = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
        var s = stat()
        guard fstat(fd, &s) == 0, s.st_mode & S_IFMT == S_IFREG, s.st_nlink == 1 else { throw TransferFailure.storage }
        return handle
    }

    func source(_ path: String) throws -> FileHandle {
        let (parent, name) = try target(path, create: false)
        return try regular(parent, name)
    }

    func checkDestination(_ path: String) throws {
        let (parent, name) = try target(path, create: true)
        if try exists(parent, name) { _ = try regular(parent, name) }
    }

    func exists(_ folder: FileHandle, _ name: String) throws -> Bool {
        var s = stat()
        if fstatat(folder.fileDescriptor, name, &s, AT_SYMLINK_NOFOLLOW) == 0 { return true }
        guard errno == ENOENT else { throw TransferFailure.storage }
        return false
    }

    func promote(_ record: Checkpoint, verified: FileHandle) throws {
        let (parent, name) = try target(record.info.localPath, create: true)
        if try exists(parent, name) { _ = try regular(parent, name) }
        var current = stat()
        var checked = stat()
        guard fstat(verified.fileDescriptor, &checked) == 0,
              fstatat(staging.fileDescriptor, record.part, &current, AT_SYMLINK_NOFOLLOW) == 0,
              current.st_dev == checked.st_dev, current.st_ino == checked.st_ino,
              current.st_size == record.info.bytesTransferred, current.st_nlink == 1,
              renameat(staging.fileDescriptor, record.part, parent.fileDescriptor, name) == 0 else {
            throw TransferFailure.storage
        }
    }

    func remove(_ name: String) {
        unlinkat(staging.fileDescriptor, name, 0)
    }

    func sweep(keeping names: Set<String>) throws -> Int {
        var removed = 0
        for name in try FileManager.default.contentsOfDirectory(atPath: stagingURL.path) {
            if removed == 1024 { break }
            if name.hasSuffix(".part"), !names.contains(name), unlinkat(staging.fileDescriptor, name, 0) == 0 {
                removed += 1
            }
        }
        return removed
    }

    func load() throws -> [Checkpoint] {
        guard try exists(root, "checkpoints.json") else { return [] }
        let file = try regular(root, "checkpoints.json")
        guard try file.seekToEnd() <= 256 * 1024 else { throw TransferFailure.storage }
        try file.seek(toOffset: 0)
        let data = try file.readToEnd() ?? Data()
        guard let manifest = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              manifest["format"] as? String == "GOFASTR_TRANSFERS_V1",
              let records = manifest["records"] as? [Any] else { return [] }
        return records.prefix(8).compactMap {
            guard let object = $0 as? [String: Any], let bytes = try? JSONSerialization.data(withJSONObject: object),
                  var record = try? JSONDecoder().decode(Checkpoint.self, from: bytes),
                  (try? record.validate()) != nil else { return nil }
            // Derive the public error and terminal fields from the validated state.
            record.transition(record.info.state)
            return record.persisted
        }
    }

    func save(_ records: [Checkpoint]) throws {
        struct Manifest: Encodable {
            let format = "GOFASTR_TRANSFERS_V1"
            let records: [Checkpoint]
        }
        let bytes = try JSONEncoder().encode(Manifest(records: records.map(\.persisted)))
        let tmp = "checkpoints.tmp"
        unlinkat(root.fileDescriptor, tmp, 0)
        let file = try regular(root, tmp, flags: O_WRONLY | O_CREAT | O_EXCL)
        try file.write(contentsOf: bytes)
        try file.synchronize()
        try file.close()
        guard renameat(root.fileDescriptor, tmp, root.fileDescriptor, "checkpoints.json") == 0 else {
            throw TransferFailure.storage
        }
    }
}

// Hash the bytes actually read. For PUT, freeze the checked bytes in a private
// snapshot so changes to the source cannot change the body after verification.
private func digest(_ input: FileHandle, size: Int, limit: Int, copyTo output: FileHandle? = nil) throws -> String {
    var hash = SHA256()
    var count = 0
    while let data = try input.read(upToCount: 16 * 1024), !data.isEmpty {
        count += data.count
        guard count <= size, count <= limit else { throw TransferFailure.invalid }
        hash.update(data: data)
        try output?.write(contentsOf: data)
    }
    guard count == size else { throw TransferFailure.invalid }
    return hex(hash.finalize())
}

private func validETag(_ value: String) -> Bool {
    value.utf8.count <= 256 && matches(value, #""[\x21\x23-\x7e\x80-\xff]*""#)
}

private func httpDate(_ value: String?) -> Date? {
    guard let value, value.utf8.count == 29 else { return nil }
    let formatter = DateFormatter()
    formatter.locale = Locale(identifier: "en_US_POSIX")
    formatter.timeZone = TimeZone(secondsFromGMT: 0)
    formatter.dateFormat = "EEE, dd MMM yyyy HH:mm:ss 'GMT'"
    guard let date = formatter.date(from: value), formatter.string(from: date) == value else { return nil }
    return date
}

private func validator(_ response: HTTPURLResponse) -> String? {
    if let tag = response.value(forHTTPHeaderField: "ETag") {
        return validETag(tag) ? tag : nil
    }
    let modified = response.value(forHTTPHeaderField: "Last-Modified")
    guard let earlier = httpDate(modified), let date = httpDate(response.value(forHTTPHeaderField: "Date")),
          date.timeIntervalSince(earlier) >= 60 else { return nil }
    return modified
}

private func resource(_ url: URL) -> String {
    hex(SHA256.hash(data: Data(url.absoluteString.utf8)))
}

private struct PartialRange {
    let start, end: Int
    let total: Int?

    init(_ value: String?) throws {
        guard let value, matches(value, #"bytes [0-9]+-[0-9]+/(?:[0-9]+|\*)"#) else { throw TransferFailure.invalid }
        let fields = value.dropFirst(6).split { $0 == "-" || $0 == "/" }
        guard let start = Int(fields[0]), let end = Int(fields[1]), start <= end else { throw TransferFailure.invalid }
        self.start = start
        self.end = end
        total = Int(fields[2])
        guard fields[2] == "*" || (total ?? 0) > end else { throw TransferFailure.invalid }
    }
}

private final class TransferRun {
    let id: String
    let session: URLSession
    var task: URLSessionTask?
    var output: FileHandle?
    var uploadDigest: String?
    var uploadPart: String?
    var redirects = 0
    var sendHeaders = true
    var rangeSent = false
    var partial = false
    var endExclusive: Int?
    var lastSaved = 0
    var responseBytes = 0

    init(id: String, session: URLSession) {
        self.id = id
        self.session = session
    }

    func request(for url: URL, record: Checkpoint) -> URLRequest {
        var request = URLRequest(url: url)
        request.httpMethod = record.download ? "GET" : "PUT"
        if sendHeaders {
            for (key, value) in record.request.headers ?? [:] { request.setValue(value, forHTTPHeaderField: key) }
        }
        request.setValue("identity", forHTTPHeaderField: "Accept-Encoding")
        rangeSent = false
        if record.download, record.info.bytesTransferred > 0, let tag = record.validator,
           record.validatorResource == resource(url) {
            request.setValue("bytes=\(record.info.bytesTransferred)-", forHTTPHeaderField: "Range")
            request.setValue(tag, forHTTPHeaderField: "If-Range")
            rangeSent = true
        }
        return request
    }

    func redirect(_ response: HTTPURLResponse, to next: URL, record: Checkpoint) throws -> URLRequest {
        guard record.download, redirects < 3, let previous = response.url,
              [301, 302, 303, 307, 308].contains(response.statusCode) else { throw TransferFailure.invalid }
        let url = try https(next.absoluteString)
        redirects += 1
        if previous.host?.lowercased() != url.host?.lowercased() || (previous.port ?? 443) != (url.port ?? 443) {
            sendHeaders = false
        }
        return request(for: url, record: record)
    }

    func receive(_ response: HTTPURLResponse, record: inout Checkpoint, storage: TransferStorage) throws {
        guard let url = response.url, response.value(forHTTPHeaderField: "Content-Encoding")?.lowercased() ?? "identity" == "identity"
        else { throw TransferFailure.invalid }
        var length = response.expectedContentLength
        if let raw = response.value(forHTTPHeaderField: "Content-Length") {
            guard matches(raw, "[0-9]+"), let size = Int64(raw), length < 0 || length == size
            else { throw TransferFailure.invalid }
            length = size
        }
        guard length <= record.limit else { throw TransferFailure.invalid }
        if response.statusCode == 206 {
            let range = try PartialRange(response.value(forHTTPHeaderField: "Content-Range"))
            let offset = record.info.bytesTransferred
            guard offset > 0, let tag = record.validator else { throw TransferFailure.invalid }
            let header = validETag(tag) ? "ETag" : "Last-Modified"
            let total = range.total ?? record.info.totalBytes
            guard rangeSent, record.validatorResource == resource(url),
                  response.value(forHTTPHeaderField: header) ?? tag == tag,
                  record.info.totalBytes == 0 || total == record.info.totalBytes else { throw TransferFailure.restart }
            guard range.start == offset, range.end < record.limit, total <= record.limit,
                  total == 0 || range.end < total, length < 0 || length == range.end + 1 - offset
            else { throw TransferFailure.invalid }
            let file = try storage.regular(storage.staging, record.part, flags: O_WRONLY | O_APPEND)
            guard try file.seekToEnd() == offset else { throw TransferFailure.invalid }
            output = file
            partial = true
            endExclusive = range.end + 1
            record.info.totalBytes = total
        } else {
            guard response.statusCode == 200 else { throw TransferFailure.invalid }
            storage.remove(record.part)
            output = try storage.regular(storage.staging, record.part, flags: O_WRONLY | O_CREAT | O_EXCL)
            record.info.bytesTransferred = 0
            record.info.totalBytes = max(0, Int(length))
            record.validator = validator(response)
            record.validatorResource = record.validator == nil ? nil : resource(url)
            endExclusive = length < 0 ? nil : Int(length)
        }
    }
}

// Commands, checkpoint writes and all URLSession callbacks share this serial queue.
// A task identity check fences late callbacks after cancellation or a fresh attempt.
final class TransferManager: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    private let queue: OperationQueue
    private let storage: TransferStorage
    private let configuration: () -> URLSessionConfiguration
    private var records: [String: Checkpoint] = [:]
    private var runs: [String: TransferRun] = [:]
    #if !canImport(UIKit)
    var afterPromoteForTest: (() -> Void)?
    // Called on the delegate queue with the redirecting path and whether the redirect is followed.
    var redirectDecisionForTest: ((String, Bool) -> Void)?
    #endif

    static func serialQueue() -> OperationQueue {
        let queue = OperationQueue()
        queue.maxConcurrentOperationCount = 1
        queue.qualityOfService = .utility
        return queue
    }

    init(base: URL, queue: OperationQueue, configuration: @escaping () -> URLSessionConfiguration = { .ephemeral }) throws {
        self.queue = queue
        self.configuration = configuration
        storage = try TransferStorage(base: base)
        super.init()
        for var record in try storage.load() where records[record.id] == nil {
            if record.info.state == .committing {
                do {
                    try recoverPromotion(record)
                    record.transition(.completed)
                } catch {
                    record.transition(.failed)
                }
            } else if record.info.state.active {
                do {
                    guard !record.requiresCredentials, !conflicts(record) else { throw TransferFailure.invalid }
                    try reconcile(&record)
                    record.transition(.paused)
                } catch {
                    record.transition(.failed)
                }
            }
            records[record.id] = record
        }
        _ = try sweep()
        try save()
    }

    private func conflicts(_ record: Checkpoint) -> Bool {
        records.values.contains {
            $0.info.state.active && ($0.download || record.download) &&
                $0.info.localPath.caseInsensitiveCompare(record.info.localPath) == .orderedSame
        }
    }

    private func recoverPromotion(_ record: Checkpoint) throws {
        let staged = try storage.exists(storage.staging, record.part)
        let file = try staged ? storage.regular(storage.staging, record.part) : storage.source(record.info.localPath)
        guard try digest(file, size: record.info.bytesTransferred, limit: record.limit) == record.info.sha256
        else { throw TransferFailure.checksum }
        if staged { try storage.promote(record, verified: file) }
    }

    private func reconcile(_ record: inout Checkpoint) throws {
        if record.download {
            try storage.checkDestination(record.info.localPath)
            if try storage.exists(storage.staging, record.part) {
                let size = try storage.regular(storage.staging, record.part).seekToEnd()
                guard size <= record.limit, record.info.totalBytes == 0 || size <= record.info.totalBytes else {
                    throw TransferFailure.invalid
                }
                record.info.bytesTransferred = Int(size)
            } else if record.info.bytesTransferred != 0 {
                throw TransferFailure.invalid
            }
        } else {
            let size = try storage.source(record.info.localPath).seekToEnd()
            guard size <= record.limit else { throw TransferFailure.invalid }
            record.info.totalBytes = Int(size)
            record.info.bytesTransferred = 0
        }
    }

    private func save() throws {
        try storage.save(Array(records.values))
    }

    private func sweep() throws -> Int {
        let keep = records.values.filter { $0.info.state.active && $0.download }
        return try storage.sweep(keeping: Set(keep.map(\.part) + runs.values.compactMap(\.uploadPart)))
    }

    func perform(_ payload: String) throws -> String {
        guard payload.utf8.count <= 8192 else { throw TransferFailure.invalid }
        let request = try JSONDecoder().decode(TransferRequest.self, from: Data(payload.utf8))
        try request.validate()
        var result = TransferResult(operation: request.operation)
        let id = request.transferId ?? ""
        switch request.operation {
        case "enqueue":
            guard records.count < 8, let direction = request.direction, let path = request.localPath else {
                throw TransferFailure.invalid
            }
            let newID = "xfer-" + UUID().uuidString.lowercased().replacingOccurrences(of: "-", with: "")
            let info = TransferSnapshot(id: newID, direction: direction, localPath: path, allowMetered: request.allowMetered)
            var record = Checkpoint(request: request, info: info)
            guard !conflicts(record) else { throw TransferFailure.invalid }
            try reconcile(&record)
            try schedule(record)
            result.transfer = record.info
        case "status" where id.isEmpty:
            result.transfers = records.values.map(\.info).sorted { $0.id < $1.id }
        case "cleanup":
            let count = records.count
            records = records.filter { $0.value.info.state.active }
            try save()
            result.removedEntries = count - records.count
            result.removedPartFiles = try sweep()
        default:
            guard var record = records[id] else { throw TransferFailure.invalid }
            switch request.operation {
            case "pause" where record.info.state.active:
                try stop(record, .paused)
            case "cancel":
                try stop(record, .cancelled)
            case "resume":
                guard record.info.state.active else { throw TransferFailure.invalid }
                if record.info.state == .paused {
                    record.transition(.queued)
                    try schedule(record)
                }
            default: break
            }
            result.transfer = records[id]?.info
        }
        return String(decoding: try JSONEncoder().encode(result), as: UTF8.self)
    }

    private func schedule(_ record: Checkpoint) throws {
        let previous = records.updateValue(record, forKey: record.id)
        do { try save() } catch {
            records[record.id] = previous
            throw error
        }
        queue.addOperation { [weak self] in self?.start(record.id) }
    }

    private func start(_ id: String) {
        guard var record = records[id], record.info.state == .queued else { return }
        do {
            try reconcile(&record)
            let url = try https(record.request.url ?? "")
            let config = configuration()
            config.urlCache = nil
            config.httpCookieStorage = nil
            config.urlCredentialStorage = nil
            config.timeoutIntervalForRequest = 30
            config.allowsExpensiveNetworkAccess = record.info.allowMetered
            config.allowsConstrainedNetworkAccess = record.info.allowMetered
            let session = URLSession(configuration: config, delegate: self, delegateQueue: queue)
            let run = TransferRun(id: id, session: session)
            runs[id] = run
            if record.download {
                if record.validator == nil || record.info.bytesTransferred == record.info.totalBytes {
                    record.info.bytesTransferred = 0
                    record.info.totalBytes = 0
                    record.validator = nil
                    record.validatorResource = nil
                    storage.remove(record.part)
                }
                run.task = session.dataTask(with: run.request(for: url, record: record))
            } else {
                let source = try storage.source(record.info.localPath)
                // Never reuse a filename while a cancelled PUT may still be unwinding.
                let part = UUID().uuidString + ".part"
                let file = try storage.regular(storage.staging, part, flags: O_WRONLY | O_CREAT | O_EXCL)
                run.uploadPart = part
                let sha = try digest(source, size: record.info.totalBytes, limit: record.limit, copyTo: file)
                try file.close()
                guard record.request.expectedSha256 ?? sha == sha else { throw TransferFailure.checksum }
                run.uploadDigest = sha
                run.task = session.uploadTask(with: run.request(for: url, record: record),
                                              fromFile: storage.stagingURL.appendingPathComponent(part))
            }
            record.transition(.running)
            records[id] = record
            try save()
            run.task?.resume()
        } catch {
            try? stop(record, .failed)
        }
    }

    private func stop(_ checkpoint: Checkpoint, _ state: TransferState) throws {
        var record = checkpoint
        if let run = runs.removeValue(forKey: record.id) {
            try? run.output?.close()
            run.session.invalidateAndCancel()
            if let part = run.uploadPart { storage.remove(part) }
        }
        if !state.active || !record.download { storage.remove(record.part) }
        record.transition(state)
        records[record.id] = record
        try save()
    }

    private func current(_ task: URLSessionTask) -> TransferRun? {
        runs.values.first { $0.task === task }
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        var redirect: URLRequest?
        if let run = current(task), let record = records[run.id], let next = request.url {
            redirect = try? run.redirect(response, to: next, record: record)
        }
        #if !canImport(UIKit)
        redirectDecisionForTest?(response.url?.path ?? "", redirect != nil)
        #endif
        completionHandler(redirect)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive response: URLResponse,
                    completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
        guard let run = current(dataTask), var record = records[run.id], let http = response as? HTTPURLResponse else {
            completionHandler(.cancel)
            return
        }
        let code = http.statusCode
        guard (200..<300).contains(code) else {
            completionHandler(.cancel)
            try? stop(record, (400..<500).contains(code) && code != 429 ? .failed : .paused)
            return
        }
        do {
            if record.download {
                try run.receive(http, record: &record, storage: storage)
                records[record.id] = record
                try save()
            }
            completionHandler(.allow)
        } catch TransferFailure.restart {
            completionHandler(.cancel)
            // A changed resource or validator must never be spliced onto the old bytes.
            record.validator = nil
            record.validatorResource = nil
            record.info.bytesTransferred = 0
            record.info.totalBytes = 0
            storage.remove(record.part)
            do {
                try stop(record, .queued)
                start(record.id)
            } catch {
                try? stop(record, .failed)
            }
        } catch {
            completionHandler(.cancel)
            try? stop(record, .failed)
        }
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        guard let run = current(dataTask), var record = records[run.id] else { return }
        do {
            if !record.download {
                // Discard PUT response bodies without accumulating them in memory.
                run.responseBytes += data.count
                guard run.responseBytes <= 64 << 20 else { throw TransferFailure.invalid }
                return
            }
            let end = record.info.bytesTransferred + data.count
            guard let output = run.output, end <= record.limit, end <= (run.endExclusive ?? record.limit)
            else { throw TransferFailure.invalid }
            try output.write(contentsOf: data)
            record.info.bytesTransferred = end
            records[record.id] = record
            if run.lastSaved == 0 || end - run.lastSaved >= 64 * 1024 {
                try output.synchronize()
                try save()
                run.lastSaved = end
            }
        } catch {
            try? stop(record, .failed)
        }
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        guard let run = current(task), var record = records[run.id] else { return }
        guard error == nil, let http = task.response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            try? stop(record, .paused)
            return
        }
        do {
            if record.download {
                let count = record.info.bytesTransferred
                guard let output = run.output, run.endExclusive ?? count == count,
                      !run.partial || count == record.info.totalBytes else {
                    try stop(record, .paused)
                    return
                }
                try output.synchronize()
                try output.close()
                run.output = nil
                let file = try storage.regular(storage.staging, record.part)
                let sha = try digest(file, size: count, limit: record.limit)
                guard record.request.expectedSha256 ?? sha == sha else { throw TransferFailure.checksum }
                record.info.sha256 = sha
                record.info.totalBytes = count
                record.transition(.committing)
                records[record.id] = record
                try save()
                try storage.promote(record, verified: file)
                #if !canImport(UIKit)
                afterPromoteForTest?()
                #endif
            } else {
                guard task.countOfBytesSent == record.info.totalBytes, let sha = run.uploadDigest else {
                    try stop(record, .paused)
                    return
                }
                record.info.bytesTransferred = record.info.totalBytes
                record.info.sha256 = sha
            }
        } catch {
            try? stop(record, .failed)
            return
        }
        // The rename has committed. If the final save fails, the verified
        // checkpoint still identifies the destination on the next launch.
        try? stop(record, .completed)
    }
}
