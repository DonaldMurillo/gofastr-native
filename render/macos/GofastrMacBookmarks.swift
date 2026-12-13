import AppKit
import Security
import UniformTypeIdentifiers

func macContractSupportsBookmarks(_ contract: MacContract?, advertised: Bool) -> Bool {
    guard advertised, contract?.capabilities?["files/v1"] == "available",
          let operations = contract?.operations?["files/v1"] else {
        return false
    }
    return operations.contains("stream") && operations.contains("bookmarks")
}

/// Opaque document bookmark metadata transmitted over the wire (never OS paths).
struct MacBookmarkInfo: Equatable {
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

enum MacBookmarkGrantStatus: String, Equatable {
    case active
    case revoked
    case expired
}

/// Ensures a newly persisted bookmark is rolled back at most once if window
/// teardown, cancellation, or Go rejection occurs before delivery is accepted.
final class MacBookmarkRollbackGuard {
    private enum State { case pending, sending, committed, rolledBack }
    private let lock = NSLock()
    private let store: MacBookmarkStore
    let bookmarkID: String
    private var state = State.pending

    init(store: MacBookmarkStore, bookmarkID: String) {
        self.store = store
        self.bookmarkID = bookmarkID
    }

    @discardableResult
    func cancelBeforeSend() -> Bool {
        let shouldRemove = lock.withLock {
            guard state == .pending else { return false }
            state = .rolledBack
            return true
        }
        if shouldRemove {
            store.removeBookmarkQuietly(id: bookmarkID)
        }
        return shouldRemove
    }

    func beginSend() -> Bool {
        lock.withLock {
            guard state == .pending else { return false }
            state = .sending
            return true
        }
    }

    func commit() {
        lock.withLock {
            if state == .pending || state == .sending {
                state = .committed
            }
        }
    }

    @discardableResult
    func rollbackAfterRejection() -> Bool {
        let shouldRemove = lock.withLock {
            guard state == .pending || state == .sending else { return false }
            state = .rolledBack
            return true
        }
        if shouldRemove {
            store.removeBookmarkQuietly(id: bookmarkID)
        }
        return shouldRemove
    }

    deinit {
        _ = cancelBeforeSend()
    }
}

/// Persistent app-private bookmark store for AppKit (`files/v1` `"bookmarks"`).
/// Stores opaque `bm-<32 hex>` IDs alongside macOS bookmark data, canonical
/// POSIX path, and `(st_dev, st_ino)` file identity with fail-closed `O_NOFOLLOW`
/// opening and atomic backup-excluded writes.
final class MacBookmarkStore {
    static let maxBookmarks = 32
    static let maxStoreBytes = 256 << 10
    static let storeFileName = "document_bookmarks.json"

    private static let storeLock = NSLock()

    static var defaultBaseDirectory: URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("Library/Application Support", isDirectory: true)
        let appID = Bundle.main.bundleIdentifier ?? "gofastr-app"
        return base.appendingPathComponent(appID, isDirectory: true)
    }

    enum StoreError: Error {
        case corrupt
        case capacityExceeded
        case storeTooLarge
        case randomFailed
    }

    enum POSIXOpenError: Error {
        case denied
        case notFound
        case notRegular
        case other(Int32)
    }

    struct OpenedRegularFile {
        let fd: Int32
        let canonicalPath: String
        let device: Int64
        let inode: UInt64
        let size: Int64
    }

    struct StoredBookmark: Equatable {
        let id: String
        let bookmarkData: Data
        let canonicalPath: String
        let name: String
        let mediaType: String
        var size: Int64
        let device: Int64
        let inode: UInt64
        let isSecurityScoped: Bool
        let extensions: [String]
    }

    let baseDirectory: URL

    init(baseDirectory: URL = MacBookmarkStore.defaultBaseDirectory) {
        self.baseDirectory = baseDirectory
    }

    var storeURL: URL {
        baseDirectory.appendingPathComponent(Self.storeFileName, isDirectory: false)
    }

    /// Checks whether the store is healthy and has capacity for another bookmark
    /// before presenting the native file picker.
    func canAddBookmark() -> Bool {
        Self.storeLock.withLock {
            guard let entries = try? loadEntriesLocked() else { return false }
            return entries.count < Self.maxBookmarks
        }
    }

    /// Validates `selectedURL` without following symlinks, creates macOS bookmark
    /// data, persists an opaque entry atomically, and returns a rollback guard
    /// that removes the entry if delivery to Go is cancelled or rejected.
    func createBookmark(
        for selectedURL: URL,
        pick: MacFiles.PickBookmark,
        isCancelled: () -> Bool = { false }
    ) -> (outcome: MacFileOutcome, rollback: MacBookmarkRollbackGuard?) {
        if isCancelled() { return (.cancelled, nil) }
        guard let suffixes = try? pick.suffixes() else { return (.failed, nil) }
        guard selectedURL.isFileURL else { return (.failed, nil) }
        if let host = selectedURL.host, !host.isEmpty, host.lowercased() != "localhost" {
            return (.failed, nil)
        }

        let accessed = selectedURL.startAccessingSecurityScopedResource()
        defer { if accessed { selectedURL.stopAccessingSecurityScopedResource() } }

        let opened: OpenedRegularFile
        switch Self.openRegularFileNoFollow(path: selectedURL.path) {
        case .success(let file):
            opened = file
        case .failure(.denied):
            return (.bookmarkDenied(.revoked), nil)
        case .failure:
            return (.failed, nil)
        }
        defer { Darwin.close(opened.fd) }

        let canonicalURL = URL(fileURLWithPath: opened.canonicalPath, isDirectory: false)
        let name = canonicalURL.lastPathComponent
        guard Self.isValidLeafAndExtension(name: name, suffixes: suffixes) else {
            return (.failed, nil)
        }
        guard opened.size >= 0, opened.size <= pick.maxBytes else {
            return (.failed, nil)
        }
        let mediaType = Self.validatedMediaType(for: canonicalURL)

        let bookmarkData: Data
        let isSecurityScoped: Bool
        if let scopedData = try? canonicalURL.bookmarkData(
            options: [.withSecurityScope, .securityScopeAllowOnlyReadAccess],
            includingResourceValuesForKeys: nil,
            relativeTo: nil
        ) {
            bookmarkData = scopedData
            isSecurityScoped = true
        } else if let plainData = try? canonicalURL.bookmarkData(
            options: [],
            includingResourceValuesForKeys: nil,
            relativeTo: nil
        ) {
            bookmarkData = plainData
            isSecurityScoped = false
        } else {
            return (.failed, nil)
        }

        if isCancelled() { return (.cancelled, nil) }

        let createdID: String
        do {
            createdID = try Self.storeLock.withLock {
                if isCancelled() { throw CocoaError(.userCancelled) }
                var entries = try loadEntriesLocked()
                guard entries.count < Self.maxBookmarks else {
                    throw StoreError.capacityExceeded
                }
                var id = try Self.newBookmarkID()
                while entries.contains(where: { $0.id == id }) {
                    id = try Self.newBookmarkID()
                }
                let entry = StoredBookmark(
                    id: id,
                    bookmarkData: bookmarkData,
                    canonicalPath: opened.canonicalPath,
                    name: name,
                    mediaType: mediaType,
                    size: opened.size,
                    device: opened.device,
                    inode: opened.inode,
                    isSecurityScoped: isSecurityScoped,
                    extensions: suffixes
                )
                entries.append(entry)
                try saveEntriesLocked(entries)
                return id
            }
        } catch let err as CocoaError where err.code == .userCancelled {
            return (.cancelled, nil)
        } catch {
            return (.failed, nil)
        }

        let rollbackGuard = MacBookmarkRollbackGuard(store: self, bookmarkID: createdID)
        if isCancelled() {
            rollbackGuard.cancelBeforeSend()
            return (.cancelled, nil)
        }
        let info = MacBookmarkInfo(
            id: createdID,
            name: name,
            mediaType: mediaType,
            size: opened.size,
            status: MacBookmarkGrantStatus.active.rawValue
        )
        return (.bookmarkPicked(info), rollbackGuard)
    }

    /// Lists stored bookmarks with live status verified without reading file bytes.
    func listBookmarks(isCancelled: () -> Bool = { false }) -> MacFileOutcome {
        if isCancelled() { return .cancelled }
        let entries: [StoredBookmark]
        do {
            entries = try Self.storeLock.withLock { try loadEntriesLocked() }
        } catch {
            return .failed
        }
        var results: [MacBookmarkInfo] = []
        results.reserveCapacity(entries.count)
        for entry in entries {
            if isCancelled() { return .cancelled }
            let probed = probeEntry(entry)
            results.append(MacBookmarkInfo(
                id: entry.id,
                name: entry.name,
                mediaType: entry.mediaType,
                size: probed.size,
                status: probed.status.rawValue
            ))
        }
        return .bookmarkListed(results)
    }

    /// Resolves and verifies a stored bookmark without following symlinks, then
    /// streams a fresh bounded snapshot directly from the validated descriptor
    /// into `stream`.
    func reopenBookmark(
        _ request: MacFiles.ReopenBookmark,
        stream: MacFileStream
    ) -> MacFileOutcome {
        if stream.isCancelled { return .cancelled }
        guard Self.isValidBookmarkID(request.bookmarkId), request.maxBytes >= 1 else {
            return .failed
        }
        let requestSuffixes: [String]
        do {
            requestSuffixes = try request.suffixes()
        } catch {
            return .failed
        }

        let entries: [StoredBookmark]
        do {
            entries = try Self.storeLock.withLock { try loadEntriesLocked() }
        } catch {
            return .failed
        }
        guard let entry = entries.first(where: { $0.id == request.bookmarkId }) else {
            return .bookmarkFailed(.expired)
        }

        // Preserve valid bookmarks when extension policy rejects the reopen.
        if !Self.isValidLeafAndExtension(name: entry.name, suffixes: requestSuffixes) ||
            !Self.isValidLeafAndExtension(name: entry.name, suffixes: entry.extensions) {
            return .failed
        }

        let resolvedURL: URL
        switch resolveBookmarkURL(entry) {
        case .success(let url):
            resolvedURL = url
        case .failure(.denied):
            removeBookmarkQuietly(id: entry.id)
            return .bookmarkDenied(.revoked)
        case .failure(.expired):
            removeBookmarkQuietly(id: entry.id)
            return .bookmarkFailed(.expired)
        }

        let accessed = resolvedURL.startAccessingSecurityScopedResource()
        defer { if accessed { resolvedURL.stopAccessingSecurityScopedResource() } }

        guard let normalizedResolved = Self.normalizedPath(for: resolvedURL),
              normalizedResolved == entry.canonicalPath else {
            removeBookmarkQuietly(id: entry.id)
            return .bookmarkFailed(.expired)
        }

        enum CoordinatedOutcome {
            case reopened(Int64)
            case pruneRevoked
            case pruneExpired
            case plainFailed
        }

        let coordinated: CoordinatedOutcome
        do {
            coordinated = try stream.coordinateRead(at: resolvedURL) { source in
                guard let normalizedSource = Self.normalizedPath(for: source),
                      normalizedSource == entry.canonicalPath else {
                    return .pruneExpired
                }

                let opened: OpenedRegularFile
                switch Self.openRegularFileNoFollow(path: entry.canonicalPath) {
                case .success(let file):
                    opened = file
                case .failure(.denied):
                    return .pruneRevoked
                case .failure(.notFound), .failure(.notRegular):
                    return .pruneExpired
                case .failure(.other):
                    return .plainFailed
                }
                defer { Darwin.close(opened.fd) }

                guard opened.canonicalPath == entry.canonicalPath,
                      opened.device == entry.device,
                      opened.inode == entry.inode else {
                    return .pruneExpired
                }

                // Oversized document fails cleanly without removing the valid bookmark.
                guard opened.size >= 0, opened.size <= request.maxBytes else {
                    return .plainFailed
                }

                let copied = try stream.importValidatedDescriptor(
                    opened.fd,
                    name: entry.name,
                    mediaType: entry.mediaType,
                    expectedSize: opened.size,
                    maxBytes: request.maxBytes
                )
                return .reopened(copied)
            }
        } catch {
            if stream.isCancelled { return .cancelled }
            let mapped = MacFileAccess.outcome(for: error)
            if mapped == .cancelled { return .cancelled }
            if mapped == .denied {
                removeBookmarkQuietly(id: entry.id)
                return .bookmarkDenied(.revoked)
            }
            return .failed
        }

        switch coordinated {
        case .reopened(let copied):
            if copied != entry.size {
                updateBookmarkSizeQuietly(id: entry.id, size: copied)
            }
            let info = MacBookmarkInfo(
                id: entry.id,
                name: entry.name,
                mediaType: entry.mediaType,
                size: copied,
                status: MacBookmarkGrantStatus.active.rawValue
            )
            return .bookmarkReopened(info)
        case .pruneRevoked:
            removeBookmarkQuietly(id: entry.id)
            return .bookmarkDenied(.revoked)
        case .pruneExpired:
            removeBookmarkQuietly(id: entry.id)
            return .bookmarkFailed(.expired)
        case .plainFailed:
            return .failed
        }
    }

    /// Removes a stored bookmark atomically and reports revoked status.
    func forgetBookmark(_ request: MacFiles.ForgetBookmark, isCancelled: () -> Bool = { false }) -> MacFileOutcome {
        if isCancelled() { return .cancelled }
        guard Self.isValidBookmarkID(request.bookmarkId) else { return .failed }
        do {
            try Self.storeLock.withLock {
                if isCancelled() { throw CocoaError(.userCancelled) }
                var entries = try loadEntriesLocked()
                if let index = entries.firstIndex(where: { $0.id == request.bookmarkId }) {
                    entries.remove(at: index)
                    try saveEntriesLocked(entries)
                }
            }
            return .bookmarkForgotten
        } catch let err as CocoaError where err.code == .userCancelled {
            return .cancelled
        } catch {
            return .failed
        }
    }

    func removeBookmarkQuietly(id: String) {
        guard Self.isValidBookmarkID(id) else { return }
        Self.storeLock.withLock {
            guard var entries = try? loadEntriesLocked(),
                  let index = entries.firstIndex(where: { $0.id == id }) else {
                return
            }
            entries.remove(at: index)
            try? saveEntriesLocked(entries)
        }
    }

    private func updateBookmarkSizeQuietly(id: String, size: Int64) {
        guard size >= 0, Self.isValidBookmarkID(id) else { return }
        Self.storeLock.withLock {
            guard var entries = try? loadEntriesLocked(),
                  let index = entries.firstIndex(where: { $0.id == id }),
                  entries[index].size != size else {
                return
            }
            entries[index].size = size
            try? saveEntriesLocked(entries)
        }
    }

    // MARK: - Resolution & Probing

    private enum ResolveError: Error {
        case denied
        case expired
    }

    private func resolveBookmarkURL(_ entry: StoredBookmark) -> Result<URL, ResolveError> {
        var options: URL.BookmarkResolutionOptions = [.withoutUI, .withoutMounting]
        if entry.isSecurityScoped {
            options.insert(.withSecurityScope)
        }
        var stale = false
        do {
            let url = try URL(
                resolvingBookmarkData: entry.bookmarkData,
                options: options,
                relativeTo: nil,
                bookmarkDataIsStale: &stale
            )
            guard url.isFileURL else { return .failure(.expired) }
            return .success(url)
        } catch {
            if Self.isPermissionError(error) {
                return .failure(.denied)
            }
            return .failure(.expired)
        }
    }

    private func probeEntry(_ entry: StoredBookmark) -> (status: MacBookmarkGrantStatus, size: Int64) {
        let resolvedURL: URL
        switch resolveBookmarkURL(entry) {
        case .success(let url):
            resolvedURL = url
        case .failure(.denied):
            return (.revoked, entry.size)
        case .failure(.expired):
            return (.expired, entry.size)
        }
        let accessed = resolvedURL.startAccessingSecurityScopedResource()
        defer { if accessed { resolvedURL.stopAccessingSecurityScopedResource() } }

        guard let normalizedResolved = Self.normalizedPath(for: resolvedURL),
              normalizedResolved == entry.canonicalPath else {
            return (.expired, entry.size)
        }
        switch Self.openRegularFileNoFollow(path: entry.canonicalPath) {
        case .success(let opened):
            defer { Darwin.close(opened.fd) }
            guard opened.canonicalPath == entry.canonicalPath,
                  opened.device == entry.device,
                  opened.inode == entry.inode else {
                return (.expired, entry.size)
            }
            return (.active, max(0, opened.size))
        case .failure(.denied):
            return (.revoked, entry.size)
        case .failure:
            return (.expired, entry.size)
        }
    }

    // MARK: - Store Persistence (Caller Holds storeLock)

    private func loadEntriesLocked() throws -> [StoredBookmark] {
        let opened: OpenedRegularFile
        switch Self.openRegularFileNoFollow(path: storeURL.path) {
        case .success(let file):
            opened = file
        case .failure(.notFound):
            return []
        case .failure:
            throw StoreError.corrupt
        }
        defer { Darwin.close(opened.fd) }

        guard opened.size > 0, opened.size <= Int64(Self.maxStoreBytes) else {
            throw StoreError.corrupt
        }

        var data = Data()
        data.reserveCapacity(Int(opened.size))
        var buffer = [UInt8](repeating: 0, count: 16 << 10)
        while true {
            let limit = (Self.maxStoreBytes + 1) - data.count
            if limit <= 0 { throw StoreError.corrupt }
            let toRead = min(buffer.count, limit)
            let count = buffer.withUnsafeMutableBytes { raw -> Int in
                Darwin.read(opened.fd, raw.baseAddress!, toRead)
            }
            if count < 0 {
                if errno == EINTR { continue }
                throw StoreError.corrupt
            }
            if count == 0 { break }
            data.append(contentsOf: buffer[0..<count])
            if data.count > Self.maxStoreBytes {
                throw StoreError.corrupt
            }
        }
        guard !data.isEmpty, data.count <= Self.maxStoreBytes else {
            throw StoreError.corrupt
        }
        return try Self.decodeStoreJSON(data)
    }

    private func saveEntriesLocked(_ entries: [StoredBookmark]) throws {
        guard entries.count <= Self.maxBookmarks else {
            throw StoreError.capacityExceeded
        }
        let encoded = try Self.encodeStoreJSON(entries)
        guard encoded.count <= Self.maxStoreBytes else {
            throw StoreError.storeTooLarge
        }

        guard let rawDirComponents = Self.splitCanonicalAbsolutePath(baseDirectory.path) else {
            throw StoreError.corrupt
        }
        let dirComponents = Self.normalizeMacSystemRootPrefix(rawDirComponents)
        let normalizedDirPath = "/" + dirComponents.joined(separator: "/")
        let normalizedDirURL = URL(fileURLWithPath: normalizedDirPath, isDirectory: true)

        // Create base directory with 0700 if absent.
        var dirStat = stat()
        if lstat(normalizedDirPath, &dirStat) != 0 {
            guard errno == ENOENT else {
                throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
            }
            try FileManager.default.createDirectory(
                at: normalizedDirURL,
                withIntermediateDirectories: true,
                attributes: [.posixPermissions: 0o700]
            )
        }

        let dirFD: Int32
        switch Self.openNoFollowDirectory(dirComponents[...]) {
        case .success(let fd):
            dirFD = fd
        case .failure:
            throw StoreError.corrupt
        }
        defer { Darwin.close(dirFD) }

        guard fstat(dirFD, &dirStat) == 0,
              (dirStat.st_mode & S_IFMT) == S_IFDIR,
              dirStat.st_uid == getuid(),
              fchmod(dirFD, 0o700) == 0 else {
            throw StoreError.corrupt
        }

        // Refuse to replace a symlink or directory placed at the store file path.
        var existingStat = stat()
        if fstatat(dirFD, Self.storeFileName, &existingStat, AT_SYMLINK_NOFOLLOW) == 0 {
            guard (existingStat.st_mode & S_IFMT) == S_IFREG else {
                throw StoreError.corrupt
            }
        } else if errno != ENOENT {
            throw StoreError.corrupt
        }

        let tempName = ".document-bookmarks-\(UUID().uuidString).tmp"
        let tempFD = Darwin.openat(dirFD, tempName, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0o600)
        guard tempFD >= 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        var closedTemp = false
        var renamed = false
        defer {
            if !closedTemp { _ = Darwin.close(tempFD) }
            if !renamed { _ = Darwin.unlinkat(dirFD, tempName, 0) }
        }

        guard fchmod(tempFD, 0o600) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }

        try encoded.withUnsafeBytes { rawBuffer in
            guard let base = rawBuffer.baseAddress else { return }
            var offset = 0
            while offset < encoded.count {
                let written = Darwin.write(tempFD, base.advanced(by: offset), encoded.count - offset)
                if written < 0 {
                    if errno == EINTR { continue }
                    throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
                }
                offset += written
            }
        }

        var tempPathBuf = [CChar](repeating: 0, count: Int(MAXPATHLEN))
        if fcntl(tempFD, F_GETPATH, &tempPathBuf) == 0 {
            var tempURL = URL(fileURLWithPath: String(cString: tempPathBuf), isDirectory: false)
            var rv = URLResourceValues()
            rv.isExcludedFromBackup = true
            try? tempURL.setResourceValues(rv)
        }

        guard Darwin.fsync(tempFD) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        let closeResult = Darwin.close(tempFD)
        closedTemp = true
        guard closeResult == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }

        guard Darwin.renameat(dirFD, tempName, dirFD, Self.storeFileName) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        renamed = true
        _ = Darwin.fsync(dirFD)
    }

    // MARK: - JSON Serialization & Strict Validation

    private static let allowedRootKeys: Set<String> = ["version", "bookmarks"]
    private static let allowedEntryKeys: Set<String> = [
        "id", "bookmarkData", "canonicalPath", "name", "mediaType",
        "size", "device", "inode", "isSecurityScoped", "extensions",
    ]

    private static func encodeStoreJSON(_ entries: [StoredBookmark]) throws -> Data {
        let items: [[String: Any]] = entries.map { entry in
            var dict: [String: Any] = [
                "id": entry.id,
                "bookmarkData": entry.bookmarkData.base64EncodedString(),
                "canonicalPath": entry.canonicalPath,
                "name": entry.name,
                "mediaType": entry.mediaType,
                "size": entry.size,
                "device": entry.device,
                "inode": entry.inode,
                "isSecurityScoped": entry.isSecurityScoped,
            ]
            if !entry.extensions.isEmpty {
                dict["extensions"] = entry.extensions
            }
            return dict
        }
        let root: [String: Any] = ["version": 1, "bookmarks": items]
        return try JSONSerialization.data(withJSONObject: root, options: [.sortedKeys])
    }

    private static func decodeStoreJSON(_ data: Data) throws -> [StoredBookmark] {
        guard let rawObject = try? JSONSerialization.jsonObject(with: data, options: []),
              let root = rawObject as? [String: Any] else {
            throw StoreError.corrupt
        }
        guard Set(root.keys).isSubset(of: allowedRootKeys),
              let version = exactInt64(root["version"]), version == 1,
              let rawItems = root["bookmarks"] as? [Any],
              rawItems.count <= maxBookmarks else {
            throw StoreError.corrupt
        }
        var seen: Set<String> = []
        var entries: [StoredBookmark] = []
        entries.reserveCapacity(rawItems.count)
        for rawItem in rawItems {
            guard let item = rawItem as? [String: Any],
                  Set(item.keys).isSubset(of: allowedEntryKeys),
                  let id = item["id"] as? String, isValidBookmarkID(id),
                  seen.insert(id).inserted,
                  let b64 = item["bookmarkData"] as? String, !b64.isEmpty,
                  let bookmarkData = Data(base64Encoded: b64), !bookmarkData.isEmpty,
                  let canonicalPath = item["canonicalPath"] as? String,
                  let pathComponents = splitCanonicalAbsolutePath(canonicalPath),
                  let name = item["name"] as? String,
                  MacFileAccess.isLeafName(name),
                  pathComponents.last == name,
                  let mediaType = item["mediaType"] as? String,
                  isValidMediaType(mediaType),
                  let size = exactInt64(item["size"]), size >= 0,
                  let device = exactInt64(item["device"]),
                  let inode = exactUInt64(item["inode"]) else {
                throw StoreError.corrupt
            }
            let isSecurityScoped: Bool
            if let rawScoped = item["isSecurityScoped"] {
                guard let boolVal = exactBool(rawScoped) else { throw StoreError.corrupt }
                isSecurityScoped = boolVal
            } else {
                isSecurityScoped = false
            }
            var extensions: [String] = []
            if let rawExts = item["extensions"] {
                guard let extArray = rawExts as? [String],
                      extArray.count <= 16,
                      extArray.allSatisfy(isValidExtensionSuffix) else {
                    throw StoreError.corrupt
                }
                extensions = extArray
            }
            entries.append(StoredBookmark(
                id: id,
                bookmarkData: bookmarkData,
                canonicalPath: canonicalPath,
                name: name,
                mediaType: mediaType,
                size: size,
                device: device,
                inode: inode,
                isSecurityScoped: isSecurityScoped,
                extensions: extensions
            ))
        }
        return entries
    }

    private static func exactBool(_ value: Any) -> Bool? {
        guard let num = value as? NSNumber, CFGetTypeID(num) == CFBooleanGetTypeID() else { return nil }
        return num.boolValue
    }

    private static func exactInt64(_ value: Any?) -> Int64? {
        guard let num = value as? NSNumber, CFGetTypeID(num) != CFBooleanGetTypeID() else { return nil }
        let dbl = num.doubleValue
        guard dbl.isFinite, dbl == floor(dbl) else { return nil }
        let val = num.int64Value
        guard Double(val) == dbl || abs(dbl) >= Double(1 << 52) else { return nil }
        return val
    }

    private static func exactUInt64(_ value: Any?) -> UInt64? {
        guard let num = value as? NSNumber, CFGetTypeID(num) != CFBooleanGetTypeID() else { return nil }
        let dbl = num.doubleValue
        guard dbl.isFinite, dbl >= 0, dbl == floor(dbl) else { return nil }
        return num.uint64Value
    }

    // MARK: - Fail-Closed POSIX File Opening (Zero TOCTOU)

    static func openRegularFileNoFollow(path: String) -> Result<OpenedRegularFile, POSIXOpenError> {
        guard let rawComponents = splitCanonicalAbsolutePath(path) else {
            return .failure(.notRegular)
        }
        let components = normalizeMacSystemRootPrefix(rawComponents)
        let parentFD: Int32
        switch openNoFollowDirectory(components.dropLast()) {
        case .success(let fd):
            parentFD = fd
        case .failure(let err):
            return .failure(err)
        }
        defer { Darwin.close(parentFD) }

        let leaf = components[components.count - 1]
        var lst = stat()
        guard fstatat(parentFD, leaf, &lst, AT_SYMLINK_NOFOLLOW) == 0 else {
            return .failure(mapPOSIXError(errno))
        }
        guard (lst.st_mode & S_IFMT) == S_IFREG else {
            return .failure(.notRegular)
        }

        let normalizedPath = "/" + components.joined(separator: "/")
        let normalizedURL = URL(fileURLWithPath: normalizedPath, isDirectory: false)
        if let values = try? normalizedURL.resourceValues(forKeys: [.isAliasFileKey, .isPackageKey]),
           values.isAliasFile == true || values.isPackage == true {
            return .failure(.notRegular)
        }

        let fd = Darwin.openat(parentFD, leaf, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
        guard fd >= 0 else {
            return .failure(mapPOSIXError(errno))
        }
        var st = stat()
        guard fstat(fd, &st) == 0 else {
            let code = errno
            Darwin.close(fd)
            return .failure(mapPOSIXError(code))
        }
        guard (st.st_mode & S_IFMT) == S_IFREG,
              st.st_dev == lst.st_dev,
              st.st_ino == lst.st_ino,
              st.st_size >= 0 else {
            Darwin.close(fd)
            return .failure(.notRegular)
        }

        var pathBuf = [CChar](repeating: 0, count: Int(MAXPATHLEN))
        guard fcntl(fd, F_GETPATH, &pathBuf) == 0 else {
            let code = errno
            Darwin.close(fd)
            return .failure(mapPOSIXError(code))
        }
        let canonicalPath = String(cString: pathBuf)
        guard splitCanonicalAbsolutePath(canonicalPath) != nil else {
            Darwin.close(fd)
            return .failure(.notRegular)
        }

        return .success(OpenedRegularFile(
            fd: fd,
            canonicalPath: canonicalPath,
            device: Int64(st.st_dev),
            inode: UInt64(st.st_ino),
            size: Int64(st.st_size)
        ))
    }

    private static func openNoFollowDirectory(_ directories: ArraySlice<String>) -> Result<Int32, POSIXOpenError> {
        var currentFD = Darwin.open("/", O_SEARCH | O_DIRECTORY | O_CLOEXEC)
        guard currentFD >= 0 else {
            return .failure(mapPOSIXError(errno))
        }
        for component in directories {
            let nextFD = Darwin.openat(currentFD, component, O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
            guard nextFD >= 0 else {
                let code = errno
                Darwin.close(currentFD)
                return .failure(mapPOSIXError(code))
            }
            Darwin.close(currentFD)
            currentFD = nextFD
        }
        return .success(currentFD)
    }

    private static func mapPOSIXError(_ code: Int32) -> POSIXOpenError {
        switch code {
        case EACCES, EPERM: return .denied
        case ENOENT: return .notFound
        case ELOOP, ENOTDIR, EISDIR, ENXIO, EOPNOTSUPP: return .notRegular
        default: return .other(code)
        }
    }

    static func splitCanonicalAbsolutePath(_ path: String) -> [String]? {
        guard path.utf8.first == UInt8(ascii: "/"), !path.utf8.contains(0) else { return nil }
        let slices = path.utf8.dropFirst().split(
            separator: UInt8(ascii: "/"),
            omittingEmptySubsequences: false
        )
        guard !slices.isEmpty else { return nil }
        var components: [String] = []
        components.reserveCapacity(slices.count)
        for slice in slices {
            guard !slice.isEmpty else { return nil }
            let component = String(decoding: slice, as: UTF8.self)
            guard component != ".", component != ".." else { return nil }
            components.append(component)
        }
        return components
    }

    private static func normalizeMacSystemRootPrefix(_ components: [String]) -> [String] {
        guard components.count >= 2 else { return components }
        let first = components[0]
        guard first == "var" || first == "tmp" || first == "etc" else {
            return components
        }
        var st = stat()
        guard lstat("/" + first, &st) == 0,
              (st.st_mode & S_IFMT) == S_IFLNK,
              st.st_uid == 0 else {
            return components
        }
        var target = [CChar](repeating: 0, count: 64)
        let length = readlink("/" + first, &target, target.count - 1)
        guard length > 0 else { return components }
        target[length] = 0
        let destination = String(cString: target)
        guard destination == "private/" + first || destination == "/private/" + first else {
            return components
        }
        return ["private"] + components
    }

    private static func normalizedPath(for url: URL) -> String? {
        guard url.isFileURL, let components = splitCanonicalAbsolutePath(url.path) else { return nil }
        return "/" + normalizeMacSystemRootPrefix(components).joined(separator: "/")
    }

    // MARK: - Helpers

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
                !CharacterSet.controlCharacters.contains($0) && !"./\\,; ".unicodeScalars.contains($0)
            }
    }

    static func isValidLeafAndExtension(name: String, suffixes: [String]) -> Bool {
        guard MacFileAccess.isLeafName(name) else { return false }
        guard !suffixes.isEmpty else { return true }
        let lowered = name.lowercased()
        return suffixes.contains(where: { lowered.hasSuffix($0.lowercased()) })
    }

    static func isValidMediaType(_ value: String) -> Bool {
        guard !value.isEmpty, value.utf8.count <= 128 else { return false }
        guard value.unicodeScalars.allSatisfy({ !CharacterSet.controlCharacters.contains($0) }) else { return false }
        let main = value.split(separator: ";", maxSplits: 1, omittingEmptySubsequences: false)[0]
            .trimmingCharacters(in: .whitespaces)
        let parts = main.split(separator: "/", omittingEmptySubsequences: false)
        return parts.count == 2 && !parts[0].isEmpty && !parts[1].isEmpty
    }

    private static func validatedMediaType(for url: URL) -> String {
        let candidate = MacFileAccess.mediaType(of: url)
        return isValidMediaType(candidate) ? candidate : "application/octet-stream"
    }

    private static func newBookmarkID() throws -> String {
        var bytes = [UInt8](repeating: 0, count: 16)
        guard SecRandomCopyBytes(kSecRandomDefault, bytes.count, &bytes) == errSecSuccess else {
            throw StoreError.randomFailed
        }
        let hex = bytes.map { String(format: "%02x", $0) }.joined()
        return "bm-" + hex
    }

    private static func isPermissionError(_ error: Error) -> Bool {
        var cause = error as NSError
        for _ in 0..<8 {
            if cause.domain == NSCocoaErrorDomain &&
                (cause.code == CocoaError.fileReadNoPermission.rawValue ||
                    cause.code == CocoaError.fileWriteNoPermission.rawValue) {
                return true
            }
            if cause.domain == NSPOSIXErrorDomain && (cause.code == Int(EACCES) || cause.code == Int(EPERM)) {
                return true
            }
            guard let underlying = cause.userInfo[NSUnderlyingErrorKey] as? NSError else { break }
            cause = underlying
        }
        return false
    }
}

/// Main-thread lifetime of a single `PickBookmark` chooser and its off-main persistence,
/// ensuring window teardown or cancellation rolls back any newly persisted bookmark.
final class MacBookmarkPickTask {
    private enum Phase { case choosing, persisting, finished }
    private let lock = NSLock()
    private var cancelled = false
    private var pendingRollback: MacBookmarkRollbackGuard?
    private var phase = Phase.choosing
    private let picker: NSSavePanel
    private weak var owner: NSWindow?
    private let worker: DispatchQueue
    private let persistGroup: DispatchGroup?
    private let store: MacBookmarkStore
    private let pick: MacFiles.PickBookmark
    private let onEndSheet: (() -> Void)?
    private let done: (MacFileOutcome, MacBookmarkRollbackGuard?) -> Void
    private var owners: Set<ObjectIdentifier> = []
    private var observers: [NSObjectProtocol] = []

    init(
        picker: NSSavePanel,
        owner: NSWindow,
        worker: DispatchQueue,
        persistGroup: DispatchGroup? = nil,
        store: MacBookmarkStore,
        pick: MacFiles.PickBookmark,
        onEndSheet: (() -> Void)? = nil,
        done: @escaping (MacFileOutcome, MacBookmarkRollbackGuard?) -> Void
    ) {
        self.picker = picker
        self.owner = owner
        self.worker = worker
        self.persistGroup = persistGroup
        self.store = store
        self.pick = pick
        self.onEndSheet = onEndSheet
        self.done = done
        var ancestor: NSWindow? = owner
        while let window = ancestor {
            owners.insert(ObjectIdentifier(window))
            observers.append(NotificationCenter.default.addObserver(
                forName: NSWindow.willCloseNotification,
                object: window,
                queue: nil
            ) { [weak self] note in
                if let window = note.object as? NSWindow { self?.ownerLost(window) }
            })
            ancestor = window.sheetParent
        }
    }

    var isCancelled: Bool { lock.withLock { cancelled } }

    func selected(_ answer: NSApplication.ModalResponse, _ urls: [URL]) {
        guard phase == .choosing else { return }
        if isCancelled { return finish(.cancelled, rollback: nil) }
        guard answer == .OK else { return finish(.cancelled, rollback: nil) }
        guard urls.count == 1, let chosen = urls.first else { return finish(.failed, rollback: nil) }
        guard owner != nil else { return finish(.cancelled, rollback: nil) }
        phase = .persisting
        persistGroup?.enter()
        worker.async { [weak self, store, pick, persistGroup] in
            defer { persistGroup?.leave() }
            guard let self else { return }
            let result = store.createBookmark(for: chosen, pick: pick) { self.isCancelled }
            let immediateRollback: MacBookmarkRollbackGuard? = self.lock.withLock {
                if self.cancelled {
                    return result.rollback
                }
                self.pendingRollback = result.rollback
                return nil
            }
            if let immediateRollback {
                immediateRollback.cancelBeforeSend()
                return
            }
            DispatchQueue.main.async {
                let claimed = self.lock.withLock { () -> MacBookmarkRollbackGuard? in
                    let rollback = self.pendingRollback
                    self.pendingRollback = nil
                    return rollback
                }
                if self.isCancelled || self.owner == nil || self.phase == .finished {
                    (claimed ?? result.rollback)?.cancelBeforeSend()
                    self.finish(.cancelled, rollback: nil)
                    return
                }
                self.finish(result.outcome, rollback: claimed ?? result.rollback)
            }
        }
    }

    func ownerLost(_ window: NSWindow) {
        guard owners.contains(ObjectIdentifier(window)) else { return }
        cancel()
        picker.sheetParent?.endSheet(picker, returnCode: .cancel)
    }

    func cancelForStop() {
        cancel()
        picker.sheetParent?.endSheet(picker, returnCode: .cancel)
    }

    private func cancel() {
        let pending = lock.withLock { () -> MacBookmarkRollbackGuard? in
            cancelled = true
            let rollback = pendingRollback
            pendingRollback = nil
            return rollback
        }
        pending?.cancelBeforeSend()
        if phase != .finished {
            finish(.cancelled, rollback: nil)
        }
    }

    private func finish(_ outcome: MacFileOutcome, rollback: MacBookmarkRollbackGuard?) {
        let stray = lock.withLock { () -> MacBookmarkRollbackGuard? in
            let pending = pendingRollback
            pendingRollback = nil
            return pending
        }
        guard phase != .finished else {
            if let stray, stray !== rollback { stray.cancelBeforeSend() }
            rollback?.cancelBeforeSend()
            return
        }
        phase = .finished
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers.removeAll()
        onEndSheet?()
        if isCancelled {
            if let stray, stray !== rollback { stray.cancelBeforeSend() }
            rollback?.cancelBeforeSend()
            done(.cancelled, nil)
        } else {
            if let stray, stray !== rollback { stray.cancelBeforeSend() }
            done(outcome, rollback)
        }
    }
}

/// Main-thread lifetime of a non-modal bookmark task (`ListBookmarks` / `ForgetBookmark`),
/// cancelling cleanly if the owning window closes or the renderer stops.
final class MacBookmarkQueryTask {
    private let lock = NSLock()
    private var cancelled = false
    private var finished = false
    private weak var owner: NSWindow?
    private let worker: DispatchQueue
    private let done: (MacFileOutcome) -> Void
    private var owners: Set<ObjectIdentifier> = []
    private var observers: [NSObjectProtocol] = []

    init(owner: NSWindow, worker: DispatchQueue, done: @escaping (MacFileOutcome) -> Void) {
        self.owner = owner
        self.worker = worker
        self.done = done
        var ancestor: NSWindow? = owner
        while let window = ancestor {
            owners.insert(ObjectIdentifier(window))
            observers.append(NotificationCenter.default.addObserver(
                forName: NSWindow.willCloseNotification,
                object: window,
                queue: nil
            ) { [weak self] note in
                if let window = note.object as? NSWindow { self?.ownerLost(window) }
            })
            ancestor = window.sheetParent
        }
    }

    var isCancelled: Bool { lock.withLock { cancelled } }

    func run(_ work: @escaping (() -> Bool) -> MacFileOutcome) {
        worker.async { [weak self] in
            guard let self else { return }
            let outcome = work { self.isCancelled }
            DispatchQueue.main.async {
                if self.isCancelled || self.owner == nil {
                    self.finish(.cancelled)
                } else {
                    self.finish(outcome)
                }
            }
        }
    }

    func ownerLost(_ window: NSWindow) {
        guard owners.contains(ObjectIdentifier(window)) else { return }
        cancelForStop()
    }

    func cancelForStop() {
        lock.withLock { cancelled = true }
        finish(.cancelled)
    }

    private func finish(_ outcome: MacFileOutcome) {
        guard !finished else { return }
        finished = true
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers.removeAll()
        done(isCancelled ? .cancelled : outcome)
    }
}

/// Watches the owning window while a newly picked bookmark's `file-result` is
/// waiting to be sent to Go so owner loss before delivery rolls it back immediately.
final class MacBookmarkSettlement {
    let rollback: MacBookmarkRollbackGuard
    private var owners: Set<ObjectIdentifier> = []
    private var observers: [NSObjectProtocol] = []

    init(rollback: MacBookmarkRollbackGuard, owner: NSWindow) {
        self.rollback = rollback
        var ancestor: NSWindow? = owner
        while let window = ancestor {
            owners.insert(ObjectIdentifier(window))
            observers.append(NotificationCenter.default.addObserver(
                forName: NSWindow.willCloseNotification,
                object: window,
                queue: nil
            ) { [weak self] note in
                if let window = note.object as? NSWindow { self?.ownerLost(window) }
            })
            ancestor = window.sheetParent
        }
    }

    func ownerLost(_ window: NSWindow) {
        guard owners.contains(ObjectIdentifier(window)) else { return }
        cancelAndEnd()
    }

    func cancelAndEnd() {
        rollback.cancelBeforeSend()
        end()
    }

    func end() {
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers.removeAll()
    }

    deinit {
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
    }
}
