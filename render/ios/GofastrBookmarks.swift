import Foundation
import Security
import UniformTypeIdentifiers

/// Ensures a newly persisted document bookmark is rolled back at most once if
/// cancellation, backgrounding, owner loss, teardown, or Go rejection occurs
/// before delivery is accepted.
final class MobileBookmarkRollbackGuard {
    private enum State { case pending, sending, committed, rolledBack }
    private let lock = NSLock()
    private let store: MobileBookmarkStore
    let bookmarkID: String
    private var state = State.pending

    init(store: MobileBookmarkStore, bookmarkID: String) {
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

/// Persistent app-private bookmark store for UIKit (`files/v1` `"bookmarks"`).
/// Stores opaque `bm-<32 hex>` IDs alongside iOS `.minimalBookmark` data,
/// canonical POSIX path, and `(st_dev, st_ino)` file identity with fail-closed
/// `O_SEARCH` + `O_NOFOLLOW` opening, `NSFileCoordinator` read coordination,
/// stale bookmark refresh, and atomic backup-excluded writes.
final class MobileBookmarkStore {
    static let maxBookmarks = 32
    static let maxStoreBytes = 256 << 10
    static let storeFileName = "document_bookmarks.json"

    private static let storeLock = NSLock()

    typealias CreateBookmarkData = (URL) throws -> Data
    typealias ResolveBookmarkData = (Data) throws -> (url: URL, isStale: Bool)

    static func contractSupportsBookmarks(
        capabilities: [String: String]?,
        operations: [String: [String]]?,
        advertised: Bool
    ) -> Bool {
        guard advertised, capabilities?["files/v1"] == "available",
              let fileOps = operations?["files/v1"] else {
            return false
        }
        return fileOps.contains("stream") && fileOps.contains("bookmarks")
    }

    static var defaultBaseDirectory: URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSHomeDirectory(), isDirectory: true)
                .appendingPathComponent("Library/Application Support", isDirectory: true)
        let appID = Bundle.main.bundleIdentifier ?? "gofastr-app"
        return base.appendingPathComponent(appID, isDirectory: true)
    }

    static func defaultCreateBookmarkData(_ url: URL) throws -> Data {
        try url.bookmarkData(
            options: .minimalBookmark,
            includingResourceValuesForKeys: nil,
            relativeTo: nil
        )
    }

    static func defaultResolveBookmarkData(_ data: Data) throws -> (url: URL, isStale: Bool) {
        var isStale = false
        let url = try URL(
            resolvingBookmarkData: data,
            options: [],
            relativeTo: nil,
            bookmarkDataIsStale: &isStale
        )
        return (url, isStale)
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
        var bookmarkData: Data
        let canonicalPath: String
        let name: String
        let mediaType: String
        var size: Int64
        let device: Int64
        let inode: UInt64
        let extensions: [String]
    }

    let baseDirectory: URL
    let scopeAccess: MobileFileAccess.SecurityScopeAccess
    private let createBookmarkData: CreateBookmarkData
    private let resolveBookmarkData: ResolveBookmarkData

    init(
        baseDirectory: URL = MobileBookmarkStore.defaultBaseDirectory,
        scopeAccess: @escaping MobileFileAccess.SecurityScopeAccess = MobileFileAccess.defaultSecurityScopeAccess,
        createBookmarkData: @escaping CreateBookmarkData = MobileBookmarkStore.defaultCreateBookmarkData,
        resolveBookmarkData: @escaping ResolveBookmarkData = MobileBookmarkStore.defaultResolveBookmarkData
    ) {
        self.baseDirectory = baseDirectory
        self.scopeAccess = scopeAccess
        self.createBookmarkData = createBookmarkData
        self.resolveBookmarkData = resolveBookmarkData
    }

    var storeURL: URL {
        baseDirectory.appendingPathComponent(Self.storeFileName, isDirectory: false)
    }

    /// Checks whether the store is healthy and has capacity for another bookmark
    /// before presenting the native document picker.
    func canAddBookmark() -> Bool {
        Self.storeLock.withLock {
            guard let entries = try? loadEntriesLocked() else { return false }
            return entries.count < Self.maxBookmarks
        }
    }

    /// Validates `selectedURL` without following symlinks, creates iOS bookmark
    /// data while holding security-scoped access, persists an opaque entry
    /// atomically, and returns a rollback guard that removes the entry if
    /// delivery to Go is cancelled or rejected.
    func createBookmark(
        for selectedURL: URL,
        pick: MobilePickBookmark,
        isCancelled: () -> Bool = { false }
    ) -> (result: MobileFileResult, rollback: MobileBookmarkRollbackGuard?) {
        if isCancelled() { return (MobileFileResult(status: .cancelled), nil) }
        guard pick.isValid,
              let normalizedExts = try? MobileFileAccess.streamExtensions(pick.extensions) else {
            return (MobileFileResult(status: .failed), nil)
        }
        let suffixes = normalizedExts.map { "." + $0 }
        guard selectedURL.isFileURL else { return (MobileFileResult(status: .failed), nil) }
        if let host = selectedURL.host, !host.isEmpty, host.lowercased() != "localhost" {
            return (MobileFileResult(status: .failed), nil)
        }

        let stopScope = scopeAccess(selectedURL)
        defer { stopScope() }

        let opened: OpenedRegularFile
        switch Self.openRegularFileNoFollow(path: selectedURL.path) {
        case .success(let file):
            opened = file
        case .failure(.denied):
            return (MobileFileResult(status: .denied, grantStatus: .revoked), nil)
        case .failure:
            return (MobileFileResult(status: .failed), nil)
        }
        defer { Darwin.close(opened.fd) }

        guard let normalizedSelected = Self.normalizedPath(for: selectedURL),
              normalizedSelected == opened.canonicalPath else {
            return (MobileFileResult(status: .failed), nil)
        }

        let canonicalURL = URL(fileURLWithPath: opened.canonicalPath, isDirectory: false)
        let name = canonicalURL.lastPathComponent
        guard Self.isValidLeafAndExtension(name: name, suffixes: suffixes) else {
            return (MobileFileResult(status: .failed), nil)
        }
        guard opened.size >= 0, opened.size <= pick.maxBytes else {
            return (MobileFileResult(status: .failed), nil)
        }
        let mediaType = Self.validatedMediaType(for: selectedURL, fallbackURL: canonicalURL)

        let bookmarkData: Data
        do {
            let generated = try createBookmarkData(selectedURL)
            guard !generated.isEmpty else {
                return (MobileFileResult(status: .failed), nil)
            }
            bookmarkData = generated
        } catch {
            if Self.isPermissionError(error) {
                return (MobileFileResult(status: .denied, grantStatus: .revoked), nil)
            }
            return (MobileFileResult(status: .failed), nil)
        }

        if isCancelled() { return (MobileFileResult(status: .cancelled), nil) }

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
                    extensions: suffixes
                )
                entries.append(entry)
                try saveEntriesLocked(entries)
                return id
            }
        } catch let err as CocoaError where err.code == .userCancelled {
            return (MobileFileResult(status: .cancelled), nil)
        } catch {
            return (MobileFileResult(status: .failed), nil)
        }

        let rollbackGuard = MobileBookmarkRollbackGuard(store: self, bookmarkID: createdID)
        if isCancelled() {
            rollbackGuard.cancelBeforeSend()
            return (MobileFileResult(status: .cancelled), nil)
        }
        let info = MobileBookmarkInfo(
            id: createdID,
            name: name,
            mediaType: mediaType,
            size: opened.size,
            status: MobileBookmarkGrantStatus.active.rawValue
        )
        return (MobileFileResult(status: .completed, bookmark: info, grantStatus: .active), rollbackGuard)
    }

    /// Lists stored bookmarks with live status verified without reading file bytes.
    func listBookmarks(isCancelled: () -> Bool = { false }) -> MobileFileResult {
        if isCancelled() { return MobileFileResult(status: .cancelled) }
        let entries: [StoredBookmark]
        do {
            entries = try Self.storeLock.withLock { try loadEntriesLocked() }
        } catch {
            return MobileFileResult(status: .failed)
        }
        var results: [MobileBookmarkInfo] = []
        results.reserveCapacity(entries.count)
        for entry in entries {
            if isCancelled() { return MobileFileResult(status: .cancelled) }
            let probed = probeEntry(entry)
            results.append(MobileBookmarkInfo(
                id: entry.id,
                name: entry.name,
                mediaType: entry.mediaType,
                size: probed.size,
                status: probed.status.rawValue
            ))
        }
        return MobileFileResult(status: .completed, bookmarks: results)
    }

    /// Resolves and verifies a stored bookmark without following symlinks,
    /// refreshes stale bookmark data atomically after confirming file identity,
    /// coordinates the read via `NSFileCoordinator`, and streams a fresh bounded
    /// snapshot directly from the validated descriptor into `stream`.
    func reopenBookmark(
        _ request: MobileReopenBookmark,
        stream: MobileFileStream
    ) -> MobileFileResult {
        precondition(!Thread.isMainThread)
        if stream.isCancelled { return MobileFileResult(status: .cancelled) }
        guard request.isValid,
              let normalizedRequestExts = try? MobileFileAccess.streamExtensions(request.extensions) else {
            return MobileFileResult(status: .failed)
        }
        let requestSuffixes = normalizedRequestExts.map { "." + $0 }

        let entries: [StoredBookmark]
        do {
            entries = try Self.storeLock.withLock { try loadEntriesLocked() }
        } catch {
            return MobileFileResult(status: .failed)
        }
        guard let entry = entries.first(where: { $0.id == request.bookmarkId }) else {
            return MobileFileResult(status: .failed, grantStatus: .expired)
        }

        // Preserve valid bookmarks when extension policy rejects the reopen.
        if !Self.isValidLeafAndExtension(name: entry.name, suffixes: requestSuffixes) ||
            !Self.isValidLeafAndExtension(name: entry.name, suffixes: entry.extensions) {
            return MobileFileResult(status: .failed)
        }

        let resolved: (url: URL, isStale: Bool)
        switch resolveBookmarkURL(entry) {
        case .success(let value):
            resolved = value
        case .failure(.denied):
            removeBookmarkQuietly(id: entry.id)
            return MobileFileResult(status: .denied, grantStatus: .revoked)
        case .failure(.expired):
            removeBookmarkQuietly(id: entry.id)
            return MobileFileResult(status: .failed, grantStatus: .expired)
        }

        let resolvedURL = resolved.url
        let stopScope = scopeAccess(resolvedURL)
        defer { stopScope() }

        guard let normalizedResolved = Self.normalizedPath(for: resolvedURL),
              normalizedResolved == entry.canonicalPath else {
            removeBookmarkQuietly(id: entry.id)
            return MobileFileResult(status: .failed, grantStatus: .expired)
        }

        enum CoordinatedOutcome {
            case reopened(Int64, Data?)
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

                var refreshedData: Data?
                if resolved.isStale,
                   let fresh = try? self.createBookmarkData(resolvedURL),
                   !fresh.isEmpty {
                    refreshedData = fresh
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
                return .reopened(copied, refreshedData)
            }
        } catch {
            if stream.isCancelled { return MobileFileResult(status: .cancelled) }
            let mapped = MobileFileAccess.status(for: error)
            if mapped == .cancelled { return MobileFileResult(status: .cancelled) }
            if mapped == .denied {
                removeBookmarkQuietly(id: entry.id)
                return MobileFileResult(status: .denied, grantStatus: .revoked)
            }
            return MobileFileResult(status: .failed)
        }

        switch coordinated {
        case .reopened(let copied, let refreshedData):
            if copied != entry.size || refreshedData != nil {
                updateBookmarkQuietly(
                    id: entry.id,
                    device: entry.device,
                    inode: entry.inode,
                    size: copied,
                    bookmarkData: refreshedData
                )
            }
            let info = MobileBookmarkInfo(
                id: entry.id,
                name: entry.name,
                mediaType: entry.mediaType,
                size: copied,
                status: MobileBookmarkGrantStatus.active.rawValue
            )
            return MobileFileResult(status: .completed, bookmark: info, grantStatus: .active)
        case .pruneRevoked:
            removeBookmarkQuietly(id: entry.id)
            return MobileFileResult(status: .denied, grantStatus: .revoked)
        case .pruneExpired:
            removeBookmarkQuietly(id: entry.id)
            return MobileFileResult(status: .failed, grantStatus: .expired)
        case .plainFailed:
            return MobileFileResult(status: .failed)
        }
    }

    /// Removes a stored bookmark atomically and reports revoked status.
    func forgetBookmark(_ request: MobileForgetBookmark, isCancelled: () -> Bool = { false }) -> MobileFileResult {
        if isCancelled() { return MobileFileResult(status: .cancelled) }
        guard request.isValid else { return MobileFileResult(status: .failed) }
        do {
            try Self.storeLock.withLock {
                if isCancelled() { throw CocoaError(.userCancelled) }
                var entries = try loadEntriesLocked()
                if let index = entries.firstIndex(where: { $0.id == request.bookmarkId }) {
                    entries.remove(at: index)
                    try saveEntriesLocked(entries)
                }
            }
            return MobileFileResult(status: .completed, grantStatus: .revoked)
        } catch let err as CocoaError where err.code == .userCancelled {
            return MobileFileResult(status: .cancelled)
        } catch {
            return MobileFileResult(status: .failed)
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

    private func updateBookmarkQuietly(
        id: String,
        device: Int64,
        inode: UInt64,
        size: Int64? = nil,
        bookmarkData: Data? = nil
    ) {
        guard Self.isValidBookmarkID(id) else { return }
        Self.storeLock.withLock {
            guard var entries = try? loadEntriesLocked(),
                  let index = entries.firstIndex(where: { $0.id == id }),
                  entries[index].device == device,
                  entries[index].inode == inode else {
                return
            }
            var changed = false
            if let size, size >= 0, entries[index].size != size {
                entries[index].size = size
                changed = true
            }
            if let bookmarkData, !bookmarkData.isEmpty, entries[index].bookmarkData != bookmarkData {
                entries[index].bookmarkData = bookmarkData
                changed = true
            }
            if changed {
                try? saveEntriesLocked(entries)
            }
        }
    }

    // MARK: - Resolution & Probing

    private enum ResolveError: Error {
        case denied
        case expired
    }

    private func resolveBookmarkURL(_ entry: StoredBookmark) -> Result<(url: URL, isStale: Bool), ResolveError> {
        do {
            let resolved = try resolveBookmarkData(entry.bookmarkData)
            guard resolved.url.isFileURL else { return .failure(.expired) }
            return .success(resolved)
        } catch {
            if Self.isPermissionError(error) {
                return .failure(.denied)
            }
            return .failure(.expired)
        }
    }

    private func probeEntry(_ entry: StoredBookmark) -> (status: MobileBookmarkGrantStatus, size: Int64) {
        let resolved: (url: URL, isStale: Bool)
        switch resolveBookmarkURL(entry) {
        case .success(let value):
            resolved = value
        case .failure(.denied):
            return (.revoked, entry.size)
        case .failure(.expired):
            return (.expired, entry.size)
        }
        let resolvedURL = resolved.url
        let stopScope = scopeAccess(resolvedURL)
        defer { stopScope() }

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
            if resolved.isStale,
               let refreshed = try? createBookmarkData(resolvedURL),
               !refreshed.isEmpty {
                updateBookmarkQuietly(
                    id: entry.id,
                    device: entry.device,
                    inode: entry.inode,
                    size: max(0, opened.size),
                    bookmarkData: refreshed
                )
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
        let dirComponents = Self.normalizeSystemRootPrefix(rawDirComponents)
        let normalizedDirPath = "/" + dirComponents.joined(separator: "/")
        var normalizedDirURL = URL(fileURLWithPath: normalizedDirPath, isDirectory: true)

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
            var dirRV = URLResourceValues()
            dirRV.isExcludedFromBackup = true
            try? normalizedDirURL.setResourceValues(dirRV)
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
        "size", "device", "inode", "extensions",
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
                  MobileFileAccess.isLeafName(name),
                  pathComponents.last == name,
                  let mediaType = item["mediaType"] as? String,
                  MobileFileAccess.isValidMediaType(mediaType),
                  let size = exactInt64(item["size"]), size >= 0,
                  let device = exactInt64(item["device"]),
                  let inode = exactUInt64(item["inode"]) else {
                throw StoreError.corrupt
            }
            var extensions: [String] = []
            if let rawExts = item["extensions"] {
                guard let extArray = rawExts as? [String],
                      extArray.count <= 16,
                      extArray.allSatisfy(MobileFileAccess.isValidExtensionSuffix) else {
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
                extensions: extensions
            ))
        }
        return entries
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
        let components = normalizeSystemRootPrefix(rawComponents)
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

    private static func normalizeSystemRootPrefix(_ components: [String]) -> [String] {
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
        return "/" + normalizeSystemRootPrefix(components).joined(separator: "/")
    }

    // MARK: - Helpers

    static func isValidBookmarkID(_ id: String) -> Bool {
        MobileFileAccess.isValidBookmarkID(id)
    }

    static func isValidLeafAndExtension(name: String, suffixes: [String]) -> Bool {
        guard MobileFileAccess.isLeafName(name) else { return false }
        guard !suffixes.isEmpty else { return true }
        let lowered = name.lowercased()
        return suffixes.contains(where: { lowered.hasSuffix($0.lowercased()) })
    }

    private static func validatedMediaType(for url: URL, fallbackURL: URL) -> String {
        let contentType = (try? url.resourceValues(forKeys: [.contentTypeKey]))?.contentType
        let candidate = MobileFileAccess.mediaType(of: fallbackURL, contentType: contentType)
        return MobileFileAccess.isValidMediaType(candidate) ? candidate : "application/octet-stream"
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
