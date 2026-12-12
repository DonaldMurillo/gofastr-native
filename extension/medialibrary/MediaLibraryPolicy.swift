import Foundation
#if canImport(Darwin)
import Darwin
#else
import Glibc
#endif

enum MediaLibraryFailure: Error {
    case invalid, denied
}

// Serialize PhotoKit callbacks on main before claiming a terminal image.
struct MediaLibraryImageDelivery {
    private var finished = false

    mutating func accept(degraded: Bool, cancelled: Bool, failed: Bool) -> Bool {
        guard !finished, cancelled || failed || !degraded else { return false }
        finished = true
        return true
    }
}

enum MediaLibraryRequest {
    case status
    case albums(String, Int)
    case browse(String, String, Int, Int)
    case thumbnail(String, Int, Int)
    case pick(String, Int, Int, Int)
    case release(String?)

    init(_ payload: String) throws {
        guard payload.utf8.count <= 8192,
              let fields = try JSONSerialization.jsonObject(with: Data(payload.utf8)) as? [String: Any],
              let operation = fields["operation"] as? String else { throw MediaLibraryFailure.invalid }
        func only(_ keys: String...) throws {
            guard Set(fields.keys).isSubset(of: keys + ["operation"]) else { throw MediaLibraryFailure.invalid }
        }
        func kind() throws -> String {
            guard let value = fields["kind"] as? String, ["photo", "video", "mixed"].contains(value)
            else { throw MediaLibraryFailure.invalid }
            return value
        }
        func integer(_ key: String, _ range: ClosedRange<Int>) throws -> Int {
            guard let number = fields[key] as? NSNumber,
                  ["i", "q", "s", "l"].contains(String(cString: number.objCType)),
                  let value = Int(number.stringValue), range.contains(value) else { throw MediaLibraryFailure.invalid }
            return value
        }
        func id(_ key: String, _ prefix: String) throws -> String {
            guard let value = fields[key] as? String, value.hasPrefix(prefix),
                  value.utf8.count == prefix.utf8.count + 32,
                  value.utf8.dropFirst(prefix.utf8.count).allSatisfy({ (48...57).contains($0) || (97...102).contains($0) })
            else { throw MediaLibraryFailure.invalid }
            return value
        }
        switch operation {
        case "access-status":
            try only("kind")
            _ = try kind()
            self = .status
        case "list-albums":
            try only("kind", "maxAlbums")
            self = try .albums(kind(), integer("maxAlbums", 1...64))
        case "browse-album":
            try only("kind", "albumId", "limit", "offset")
            self = try .browse(kind(), id("albumId", "album-"), integer("limit", 1...32),
                               fields["offset"] == nil ? 0 : integer("offset", 0...10000))
        case "thumbnail":
            try only("assetId", "maxDimension", "maxBytes")
            self = try .thumbnail(id("assetId", "media-"), integer("maxDimension", 32...512),
                                  integer("maxBytes", 1...(36 << 10)))
        case "pick-media":
            try only("kind", "maxItems", "maxItemBytes", "maxTotalBytes")
            let item = try integer("maxItemBytes", 1...(64 << 20))
            self = try .pick(kind(), integer("maxItems", 1...16), item, integer("maxTotalBytes", item...(256 << 20)))
        case "release":
            try only("assetId")
            self = try .release(fields["assetId"] == nil || fields["assetId"] as? String == "" ? nil : id("assetId", "media-"))
        default: throw MediaLibraryFailure.invalid
        }
    }

    static func title(_ raw: String?) -> String {
        let value = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty, value.utf8.count <= 96, !value.contains(".."),
              value.rangeOfCharacter(from: .controlCharacters.union(CharacterSet(charactersIn: "/\\"))) == nil
        else { return "Album" }
        return value
    }
}

struct MediaLibraryFormat {
    let kind: String
    let mime: String
    let suffix: String
    var name: String { kind + "." + suffix }

    init?(_ mime: String?, matching requested: String) {
        guard let mime, let suffix = [
            "image/jpeg": "jpg", "image/png": "png", "image/webp": "webp", "image/heic": "heic",
            "image/heif": "heif", "video/mp4": "mp4", "video/webm": "webm",
            "video/quicktime": "mov", "video/3gpp": "3gp"
        ][mime] else { return nil }
        kind = mime.hasPrefix("image/") ? "photo" : "video"
        guard requested == "mixed" || kind == requested else { return nil }
        self.mime = mime
        self.suffix = suffix
    }

    func item(_ id: String, bytes: Int) -> [String: Any] {
        ["id": id, "name": name, "kind": kind, "mediaType": mime, "sizeBytes": bytes]
    }
}

// All snapshot operations run on the same serial queue. Count even files left
// by failed deletions against the process budget. Only generated names reach disk.
final class MediaLibrarySnapshots {
    let directory: URL
    private var initialized = false

    init(root: URL) {
        directory = root.appendingPathComponent("gofastr-medialibrary", isDirectory: true)
    }

    func prepare(count: Int, total: Int) throws -> Int {
        let files = FileManager.default
        if !initialized {
            if files.fileExists(atPath: directory.path) { try files.removeItem(at: directory) }
            try files.createDirectory(at: directory, withIntermediateDirectories: true,
                                      attributes: [.posixPermissions: 0o700])
            initialized = true
        }
        let cached = try files.contentsOfDirectory(at: directory, includingPropertiesForKeys: [.fileSizeKey])
        guard count > 0, cached.count + count <= 16 else { throw MediaLibraryFailure.invalid }
        var remaining = 256 << 20
        for file in cached {
            guard let size = try file.resourceValues(forKeys: [.fileSizeKey]).fileSize, size < remaining
            else { throw MediaLibraryFailure.invalid }
            remaining -= size
        }
        return min(total, remaining)
    }

    func clear() {
        try? FileManager.default.removeItem(at: directory)
        initialized = false
    }
}

final class MediaLibrarySnapshot {
    let id = "media-" + UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
    let url: URL
    let format: MediaLibraryFormat
    private let limit: Int
    private let output: FileHandle
    private(set) var size = 0

    init(in store: MediaLibrarySnapshots, format: MediaLibraryFormat, limit: Int) throws {
        self.format = format
        self.limit = limit
        url = store.directory.appendingPathComponent(id).appendingPathExtension(format.suffix)
        let fd = open(url.path, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0o600)
        guard fd >= 0 else { throw MediaLibraryFailure.invalid }
        output = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
    }

    func append(_ data: Data) throws {
        guard data.count <= limit - size else { throw MediaLibraryFailure.invalid }
        try output.write(contentsOf: data)
        size += data.count
    }

    func copy(_ source: URL, cancelled: () -> Bool) throws {
        guard source.isFileURL else { throw MediaLibraryFailure.invalid }
        let fd = open(source.path, O_RDONLY | O_NOFOLLOW | O_NONBLOCK)
        guard fd >= 0 else { throw MediaLibraryFailure.invalid }
        let input = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
        defer { try? input.close() }
        var info = stat()
        guard fstat(fd, &info) == 0, (info.st_mode & S_IFMT) == S_IFREG,
              info.st_size > 0, info.st_size <= limit else { throw MediaLibraryFailure.invalid }
        while !cancelled(), let chunk = try input.read(upToCount: 64 * 1024), !chunk.isEmpty {
            try append(chunk)
        }
        guard !cancelled(), size == info.st_size else { throw MediaLibraryFailure.invalid }
    }

    func finish() throws {
        try output.close()
        guard size > 0 else { throw MediaLibraryFailure.invalid }
    }

    func remove() {
        try? output.close()
        try? FileManager.default.removeItem(at: url)
    }
}
