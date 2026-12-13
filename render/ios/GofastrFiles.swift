import Foundation
import UniformTypeIdentifiers

struct MobileFileExtension: Codable {
    let name: String
    let payload: String

    var isValid: Bool { !name.isEmpty && name.utf8.count <= 85 && !payload.isEmpty && payload.utf8.count <= 8192 }
}

struct MobileStreamPick: Decodable {
    let title: String
    let extensions: [String]?
    let maxBytes: Int64

    var isValid: Bool {
        !title.isEmpty && title.utf8.count <= 200 && maxBytes >= 1 &&
            (try? MobileFileAccess.streamExtensions(extensions)) != nil
    }
}

struct MobileMultiPick: Decodable {
    static let maxPickedFiles = 32
    let title: String
    let extensions: [String]?
    let maxFiles: Int
    let maxBytes: Int64
    let maxTotalBytes: Int64

    var isValid: Bool {
        !title.isEmpty && title.utf8.count <= 200 &&
            (1...Self.maxPickedFiles).contains(maxFiles) &&
            maxBytes >= 1 && maxTotalBytes >= 1 &&
            (try? MobileFileAccess.streamExtensions(extensions)) != nil
    }
}

struct MobileFolderPick: Decodable, Equatable {
    static let maxFolderFiles = MobileMultiPick.maxPickedFiles
    static let maxFolderDepth = 4
    static let maxFolderFileBytes: Int64 = 64 << 20
    static let maxFolderTotalBytes: Int64 = 256 << 20

    let title: String
    let extensions: [String]?
    let maxFiles: Int
    let maxBytes: Int64
    let maxTotalBytes: Int64
    let recursive: Bool

    private enum CodingKeys: String, CodingKey {
        case title, extensions, maxFiles, maxBytes, maxTotalBytes, recursive
    }

    init(
        title: String,
        extensions: [String]? = nil,
        maxFiles: Int,
        maxBytes: Int64,
        maxTotalBytes: Int64,
        recursive: Bool = false
    ) {
        self.title = title
        self.extensions = extensions
        self.maxFiles = maxFiles
        self.maxBytes = maxBytes
        self.maxTotalBytes = maxTotalBytes
        self.recursive = recursive
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        title = try container.decode(String.self, forKey: .title)
        extensions = try container.decodeIfPresent([String].self, forKey: .extensions)
        maxFiles = try container.decode(Int.self, forKey: .maxFiles)
        maxBytes = try container.decode(Int64.self, forKey: .maxBytes)
        maxTotalBytes = try container.decode(Int64.self, forKey: .maxTotalBytes)
        if container.contains(.recursive) {
            recursive = try container.decode(Bool.self, forKey: .recursive)
        } else {
            recursive = false
        }
    }

    var isValid: Bool {
        guard !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              title.utf8.count <= 200,
              !title.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) else {
            return false
        }
        guard (1...Self.maxFolderFiles).contains(maxFiles),
              (1...Self.maxFolderFileBytes).contains(maxBytes),
              maxTotalBytes >= maxBytes,
              maxTotalBytes <= Self.maxFolderTotalBytes else {
            return false
        }
        guard (try? MobileFileAccess.streamExtensions(extensions)) != nil else {
            return false
        }
        for ext in extensions ?? [] {
            guard ext == ext.lowercased() else { return false }
        }
        return true
    }
}

struct MobileStreamExport: Decodable {
    let name: String
    let mediaType: String

    var isValid: Bool {
        MobileFileAccess.isLeafName(name) && !mediaType.isEmpty && mediaType.utf8.count <= 128 &&
            !mediaType.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) })
    }
}

enum MobileBookmarkGrantStatus: String, Equatable {
    case active
    case revoked
    case expired
}

/// Opaque document bookmark metadata transmitted over the wire (never OS paths).
struct MobileBookmarkInfo: Equatable {
    let id: String
    let name: String
    let mediaType: String
    let size: Int64
    let status: String

    var wire: [String: Any] {
        [
            "id": id,
            "name": name,
            "mediaType": mediaType,
            "size": size,
            "status": status,
        ]
    }
}

struct MobilePickBookmark: Decodable {
    let title: String
    let extensions: [String]?
    let maxBytes: Int64

    var isValid: Bool {
        !title.isEmpty && title.utf8.count <= 200 && maxBytes >= 1 &&
            (try? MobileFileAccess.streamExtensions(extensions)) != nil
    }
}

struct MobileReopenBookmark: Decodable {
    let bookmarkId: String
    let maxBytes: Int64
    let extensions: [String]?

    init(bookmarkId: String, maxBytes: Int64, extensions: [String]? = nil) {
        self.bookmarkId = bookmarkId
        self.maxBytes = maxBytes
        self.extensions = extensions
    }

    var isValid: Bool {
        MobileFileAccess.isValidBookmarkID(bookmarkId) && maxBytes >= 1 &&
            (try? MobileFileAccess.streamExtensions(extensions)) != nil
    }
}

struct MobileForgetBookmark: Decodable {
    let bookmarkId: String

    var isValid: Bool {
        MobileFileAccess.isValidBookmarkID(bookmarkId)
    }
}

struct MobileListBookmarks: Decodable {}

struct MobileMediaPick: Decodable, Equatable {
    static let maxMediaItems = 10
    static let maxMediaItemBytes: Int64 = 64 << 20
    static let maxMediaTotalBytes: Int64 = 256 << 20
    static let maxImageDimensionLimit = 2048
    static let maxMediaDimension = 16384
    static let maxDurationMillis: Int64 = 24 * 60 * 60 * 1000

    let title: String
    let kinds: [String]
    let maxItems: Int
    let maxItemBytes: Int64
    let maxTotalBytes: Int64
    let maxImageDimension: Int?

    init(
        title: String,
        kinds: [String],
        maxItems: Int,
        maxItemBytes: Int64,
        maxTotalBytes: Int64,
        maxImageDimension: Int? = nil
    ) {
        self.title = title
        self.kinds = kinds
        self.maxItems = maxItems
        self.maxItemBytes = maxItemBytes
        self.maxTotalBytes = maxTotalBytes
        self.maxImageDimension = maxImageDimension
    }

    var effectiveMaxImageDimension: Int { maxImageDimension ?? 0 }
    var allowsPhoto: Bool { kinds.contains("photo") }
    var allowsVideo: Bool { kinds.contains("video") }

    func allowsKind(_ kind: String) -> Bool {
        (kind == "photo" && allowsPhoto) || (kind == "video" && allowsVideo)
    }

    var isValid: Bool {
        guard !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              title.utf8.count <= 200,
              !title.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) else {
            return false
        }
        guard (1...2).contains(kinds.count) else { return false }
        var seen = Set<String>()
        for kind in kinds {
            guard (kind == "photo" || kind == "video"), seen.insert(kind).inserted else {
                return false
            }
        }
        guard (1...Self.maxMediaItems).contains(maxItems),
              (1...Self.maxMediaItemBytes).contains(maxItemBytes),
              maxTotalBytes >= maxItemBytes,
              maxTotalBytes <= Self.maxMediaTotalBytes else {
            return false
        }
        let dim = effectiveMaxImageDimension
        guard (0...Self.maxImageDimensionLimit).contains(dim) else { return false }
        if dim > 0 && !seen.contains("photo") { return false }
        return true
    }
}

struct MobileMediaItem: Equatable {
    let kind: String
    let name: String
    let mediaType: String
    let size: Int64
    let width: Int
    let height: Int
    let durationMillis: Int64

    init(
        kind: String,
        name: String,
        mediaType: String,
        size: Int64,
        width: Int = 0,
        height: Int = 0,
        durationMillis: Int64 = 0
    ) {
        self.kind = kind
        self.name = name
        self.mediaType = mediaType
        self.size = size
        self.width = width
        self.height = height
        self.durationMillis = durationMillis
    }

    var wire: [String: Any] {
        var out: [String: Any] = [
            "kind": kind,
            "name": name,
            "mediaType": mediaType,
            "size": size,
        ]
        if width > 0 && height > 0 {
            out["width"] = width
            out["height"] = height
        }
        if kind == "video" && durationMillis > 0 {
            out["durationMillis"] = durationMillis
        }
        return out
    }
}

struct MobileMediaPickResult: Equatable {
    let items: [MobileMediaItem]

    var wire: [String: Any] {
        ["items": items.map(\.wire)]
    }
}

struct MobileFiles: Decodable {
    let id: String
    let pick: MobileFilePick?
    let export: MobileFileExport?
    let photo: MobilePhoto?
    let mediaPick: MobileMediaPick?
    let `extension`: MobileFileExtension?
    let streamPick: MobileStreamPick?
    let multiPick: MobileMultiPick?
    let folderPick: MobileFolderPick?
    let streamExport: MobileStreamExport?
    let pickBookmark: MobilePickBookmark?
    let reopenBookmark: MobileReopenBookmark?
    let forgetBookmark: MobileForgetBookmark?
    let listBookmarks: MobileListBookmarks?

    init(
        id: String,
        pick: MobileFilePick? = nil,
        export: MobileFileExport? = nil,
        photo: MobilePhoto? = nil,
        mediaPick: MobileMediaPick? = nil,
        `extension`: MobileFileExtension? = nil,
        streamPick: MobileStreamPick? = nil,
        multiPick: MobileMultiPick? = nil,
        folderPick: MobileFolderPick? = nil,
        streamExport: MobileStreamExport? = nil,
        pickBookmark: MobilePickBookmark? = nil,
        reopenBookmark: MobileReopenBookmark? = nil,
        forgetBookmark: MobileForgetBookmark? = nil,
        listBookmarks: MobileListBookmarks? = nil
    ) {
        self.id = id
        self.pick = pick
        self.export = export
        self.photo = photo
        self.mediaPick = mediaPick
        self.extension = `extension`
        self.streamPick = streamPick
        self.multiPick = multiPick
        self.folderPick = folderPick
        self.streamExport = streamExport
        self.pickBookmark = pickBookmark
        self.reopenBookmark = reopenBookmark
        self.forgetBookmark = forgetBookmark
        self.listBookmarks = listBookmarks
    }

    var isMediaPick: Bool { mediaPick != nil }
    var isFolderPick: Bool { folderPick != nil }
    var isStream: Bool { streamPick != nil || multiPick != nil || folderPick != nil || streamExport != nil || mediaPick != nil }
    var isBookmark: Bool { pickBookmark != nil || reopenBookmark != nil || forgetBookmark != nil || listBookmarks != nil }
    var usesStreamBridge: Bool { isStream || reopenBookmark != nil }

    var operation: MobileFileExtension? {
        if let operation = self.extension { return operation }
        guard let photo, let data = try? JSONEncoder().encode(photo) else { return nil }
        return MobileFileExtension(name: "gofastr.photos/v1", payload: String(decoding: data, as: UTF8.self))
    }

    var isValid: Bool {
        !id.isEmpty && [
            pick != nil, export != nil, photo != nil, mediaPick != nil, self.extension != nil,
            streamPick != nil, multiPick != nil, folderPick != nil, streamExport != nil,
            pickBookmark != nil, reopenBookmark != nil, forgetBookmark != nil, listBookmarks != nil
        ].filter { $0 }.count == 1 &&
            (pick.map { (0...MobileFileAccess.maximumBytes).contains($0.maxBytes) } ?? true) &&
            (photo?.isValid ?? true) && (mediaPick?.isValid ?? true) && (self.extension?.isValid ?? true) &&
            (streamPick?.isValid ?? true) && (multiPick?.isValid ?? true) && (folderPick?.isValid ?? true) && (streamExport?.isValid ?? true) &&
            (pickBookmark?.isValid ?? true) && (reopenBookmark?.isValid ?? true) && (forgetBookmark?.isValid ?? true)
    }
}

struct MobilePhoto: Codable {
    enum Source: String, Codable { case library, camera }
    let title: String
    let source: Source
    let maxBytes: Int
    let maxDimension: Int

    var isValid: Bool {
        (1...MobileFileAccess.maximumBytes).contains(maxBytes) && (1...2048).contains(maxDimension)
    }
}

struct MobileFilePick: Decodable {
    let title: String
    let extensions: [String]?
    let maxBytes: Int
}

struct MobileFileExport: Codable, Equatable {
    let name: String
    let mediaType: String
    let data: String
}

enum MobileFileStatus: String {
    case completed, cancelled, denied, unsupported, failed
}

struct MobileFilePayload: Equatable {
    let name: String
    let mediaType: String
    let data: String
}

struct MobileFileResult: Equatable {
    let status: MobileFileStatus
    var file: MobileFilePayload?
    var media: MobileMediaPickResult?
    var bookmark: MobileBookmarkInfo?
    var bookmarks: [MobileBookmarkInfo]?
    var grantStatus: MobileBookmarkGrantStatus?

    init(
        status: MobileFileStatus,
        file: MobileFilePayload? = nil,
        media: MobileMediaPickResult? = nil,
        bookmark: MobileBookmarkInfo? = nil,
        bookmarks: [MobileBookmarkInfo]? = nil,
        grantStatus: MobileBookmarkGrantStatus? = nil
    ) {
        self.status = status
        self.file = file
        self.media = media
        self.bookmark = bookmark
        self.bookmarks = bookmarks
        self.grantStatus = grantStatus
    }

    var wire: [String: Any] {
        var result: [String: Any] = ["status": status.rawValue]
        if status == .completed, let file {
            result["file"] = ["name": file.name, "mediaType": file.mediaType, "data": file.data]
        }
        if status == .completed, let media {
            result["media"] = media.wire
        }
        if status == .completed, let bookmark {
            result["bookmark"] = bookmark.wire
        }
        if status == .completed, let bookmarks {
            result["bookmarks"] = bookmarks.map(\.wire)
        }
        if let grantStatus {
            if status == .completed || ((status == .denied || status == .failed) && grantStatus != .active) {
                result["grantStatus"] = grantStatus.rawValue
            }
        }
        return result
    }
}

struct MobileFileTaskState {
    enum Phase { case preparing, presented, reading, reported, finished }
    private(set) var phase = Phase.preparing

    mutating func present() -> Bool {
        guard phase == .preparing else { return false }
        phase = .presented
        return true
    }

    mutating func beginReading() -> Bool {
        guard phase == .preparing else { return false }
        phase = .reading
        return true
    }

    mutating func receive() -> Bool {
        guard phase == .presented else { return false }
        phase = .reading
        return true
    }

    mutating func report() -> Bool {
        guard phase != .reported && phase != .finished else { return false }
        phase = .reported
        return true
    }

    mutating func finish() { phase = .finished }
}

enum MobileFileAccess {
    static let maximumBytes = 1_048_576

    enum Failure: Error { case invalid, unsupported, tooLarge }

    typealias SecurityScopeAccess = (URL) -> (() -> Void)

    static func defaultSecurityScopeAccess(_ url: URL) -> (() -> Void) {
        let scoped = url.startAccessingSecurityScopedResource()
        return { if scoped { url.stopAccessingSecurityScopedResource() } }
    }

    static func isLeafName(_ name: String) -> Bool {
        !name.isEmpty && name.utf8.count <= 200 && name != "." && name != ".." &&
            name.unicodeScalars.allSatisfy { !CharacterSet.controlCharacters.contains($0) && $0 != "/" && $0 != "\\" }
    }

    static func isValidBookmarkID(_ id: String) -> Bool {
        let bytes = Array(id.utf8)
        guard (1...64).contains(bytes.count) else { return false }
        let first = bytes[0]
        guard (first >= 0x61 && first <= 0x7A) || (first >= 0x30 && first <= 0x39) else { return false }
        for b in bytes.dropFirst() {
            let ok = (b >= 0x61 && b <= 0x7A) || (b >= 0x30 && b <= 0x39) || b == 0x2E || b == 0x5F || b == 0x2D
            if !ok { return false }
        }
        return true
    }

    static func isValidExtensionSuffix(_ suffix: String) -> Bool {
        suffix.hasPrefix(".") && (2...16).contains(suffix.utf8.count) &&
            suffix.dropFirst().unicodeScalars.allSatisfy {
                !CharacterSet.controlCharacters.contains($0) && !"./\\,; :".unicodeScalars.contains($0)
            }
    }

    static func isValidMediaType(_ value: String) -> Bool {
        guard !value.isEmpty, value.utf8.count <= 128 else { return false }
        guard value.unicodeScalars.allSatisfy({ !CharacterSet.controlCharacters.contains($0) }) else { return false }
        let main = value.split(separator: ";", maxSplits: 1, omittingEmptySubsequences: false)[0]
            .trimmingCharacters(in: .whitespaces)
        let parts = main.split(separator: "/", omittingEmptySubsequences: false)
        return parts.count == 2 && !parts[0].isEmpty && !parts[1].isEmpty
    }

    static func sanitizedName(_ value: String) -> String {
        let component = (value.replacingOccurrences(of: "\\", with: "/") as NSString).lastPathComponent
        let cleaned = component.unicodeScalars.filter { !CharacterSet.controlCharacters.contains($0) && $0 != ":" }
        var name = ""
        for scalar in cleaned {
            guard name.utf8.count + scalar.utf8.count <= 200 else { break }
            name.unicodeScalars.append(scalar)
        }
        name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        return name.isEmpty || name == "." || name == ".." || name == "/" ? "document" : name
    }

    static func extensions(_ pick: MobileFilePick) throws -> [String] {
        try (pick.extensions ?? []).map { value in
            let normalized = value.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            let suffix = normalized.hasPrefix(".") ? String(normalized.dropFirst()) : normalized
            guard !suffix.isEmpty, suffix != ".", !suffix.hasPrefix("."),
                  !suffix.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) || "/\\:".unicodeScalars.contains($0) }) else {
                throw Failure.invalid
            }
            return suffix
        }
    }

    static func streamExtensions(_ raw: [String]?) throws -> [String] {
        let values = raw ?? []
        guard values.count <= 16 else { throw Failure.invalid }
        return try values.map { value in
            guard value.hasPrefix("."), (2...16).contains(value.utf8.count) else { throw Failure.invalid }
            let suffix = String(value.dropFirst())
            guard suffix.unicodeScalars.allSatisfy({
                !CharacterSet.controlCharacters.contains($0) && !"./\\,; :".unicodeScalars.contains($0)
            }) else { throw Failure.invalid }
            return suffix.lowercased()
        }
    }

    static func contentTypes(_ pick: MobileFilePick) throws -> [UTType] {
        try contentTypes(fromNormalized: try extensions(pick))
    }

    static func contentTypes(forExtensions raw: [String]?) throws -> [UTType] {
        try contentTypes(fromNormalized: try streamExtensions(raw))
    }

    private static func contentTypes(fromNormalized extensions: [String]) throws -> [UTType] {
        if extensions.isEmpty { return [.data] }
        return try extensions.map {
            guard let type = UTType(filenameExtension: $0) else { throw Failure.unsupported }
            return type
        }
    }

    static func mediaType(of url: URL, contentType: UTType? = nil) -> String {
        contentType?.preferredMIMEType ?? UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
    }

    static func withStreamInput<T>(
        _ url: URL,
        allowedExtensions: [String],
        limit: Int64,
        coordinator: NSFileCoordinator = NSFileCoordinator(filePresenter: nil),
        scopeAccess: SecurityScopeAccess = defaultSecurityScopeAccess,
        read: (FileHandle, Int64, String, String) throws -> T
    ) throws -> T {
        precondition(!Thread.isMainThread)
        guard url.isFileURL, limit >= 0 else { throw Failure.invalid }
        let stopScope = scopeAccess(url)
        defer { stopScope() }
        let name = url.lastPathComponent
        let lowerName = name.lowercased()
        guard isLeafName(name),
              allowedExtensions.isEmpty || allowedExtensions.contains(where: { lowerName.hasSuffix(".\($0)") }) else {
            throw Failure.unsupported
        }
        let metadata = try url.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey, .contentTypeKey])
        guard metadata.isRegularFile == true, metadata.isSymbolicLink != true else { throw Failure.unsupported }
        var coordinationError: NSError?
        var result: Result<T, Error>?
        coordinator.coordinate(readingItemAt: url, options: .withoutChanges, error: &coordinationError) { coordinated in
            result = Result {
                // Inspect the opened descriptor so a substituted symlink or FIFO
                // cannot disclose another file or block the worker.
                let descriptor = Darwin.open(coordinated.path, O_RDONLY | O_NOFOLLOW | O_NONBLOCK)
                guard descriptor >= 0 else {
                    let code = errno
                    if code == ELOOP { throw Failure.unsupported }
                    throw NSError(domain: NSPOSIXErrorDomain, code: Int(code))
                }
                let handle = FileHandle(fileDescriptor: descriptor, closeOnDealloc: true)
                var info = stat()
                guard fstat(descriptor, &info) == 0 else {
                    throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
                }
                guard info.st_mode & S_IFMT == S_IFREG else { throw Failure.unsupported }
                guard info.st_size >= 0, info.st_size <= limit else { throw Failure.tooLarge }
                let type = mediaType(of: url, contentType: metadata.contentType)
                let value = try read(handle, info.st_size, name, type)
                try handle.close()
                return value
            }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw Failure.invalid }
        return try result.get()
    }

    static func read(_ url: URL, pick: MobileFilePick) throws -> MobileFilePayload {
        precondition(!Thread.isMainThread)
        guard (0...maximumBytes).contains(pick.maxBytes), url.isFileURL else { throw Failure.invalid }
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        var coordinationError: NSError?
        var result: Result<MobileFilePayload, Error>?
        NSFileCoordinator(filePresenter: nil).coordinate(readingItemAt: url, options: .withoutChanges, error: &coordinationError) { coordinated in
            result = Result {
                let metadata = try coordinated.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey, .contentTypeKey])
                guard metadata.isRegularFile == true, metadata.isSymbolicLink != true else { throw Failure.unsupported }
                let name = sanitizedName(url.lastPathComponent)
                let allowed = try extensions(pick)
                guard allowed.isEmpty || allowed.contains(where: { name.lowercased().hasSuffix(".\($0)") }) else { throw Failure.unsupported }
                let handle = try FileHandle(forReadingFrom: coordinated)
                defer { try? handle.close() }
                var bytes = Data()
                while bytes.count <= pick.maxBytes {
                    guard let chunk = try handle.read(upToCount: pick.maxBytes + 1 - bytes.count), !chunk.isEmpty else { break }
                    bytes.append(chunk)
                }
                guard bytes.count <= pick.maxBytes else { throw Failure.tooLarge }
                let mediaType = metadata.contentType?.preferredMIMEType ?? UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
                return MobileFilePayload(name: name, mediaType: mediaType, data: bytes.base64EncodedString())
            }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw Failure.invalid }
        return try result.get()
    }

    static func prepareExport(_ model: MobileFileExport) throws -> URL {
        precondition(!Thread.isMainThread)
        guard model.data.utf8.count <= ((maximumBytes + 2) / 3) * 4,
              let bytes = Data(base64Encoded: model.data), bytes.count <= maximumBytes else { throw Failure.tooLarge }
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent("gofastr-file-export-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        do {
            let url = directory.appendingPathComponent(sanitizedName(model.name), isDirectory: false)
            try bytes.write(to: url, options: [.atomic])
            return url
        } catch {
            try? FileManager.default.removeItem(at: directory)
            throw error
        }
    }

    static func status(for error: Error) -> MobileFileStatus {
        if case Failure.unsupported = error { return .unsupported }
        var underlying = error as NSError
        for _ in 0..<8 {
            if underlying.domain == NSCocoaErrorDomain {
                if underlying.code == CocoaError.userCancelled.rawValue { return .cancelled }
                if [CocoaError.fileReadNoPermission.rawValue, CocoaError.fileWriteNoPermission.rawValue].contains(underlying.code) { return .denied }
            }
            if underlying.domain == NSPOSIXErrorDomain && [1, 13].contains(underlying.code) { return .denied }
            guard let next = underlying.userInfo[NSUnderlyingErrorKey] as? NSError else { break }
            underlying = next
        }
        return .failed
    }
}
