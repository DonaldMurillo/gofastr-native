import Foundation
import UniformTypeIdentifiers
import Darwin

/// Bounded descriptor-pinned folder importer for native iOS UIKit
/// (`files/v1` `"folder-import"`).
///
/// Traverses the user-selected root directory strictly off the main thread using
/// component-wise `O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC` root
/// resolution, `openat(..., O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)`
/// subdirectory descent, and `openat(..., O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)`
/// regular-file streaming directly from validated file descriptors into
/// `iosfilebind`.
enum MobileFolderImport {
    static let maxEntriesVisited = 8192
    static let maxRelativePathBytes = 200

    static func contractSupportsFolderImport(
        capabilities: [String: String]?,
        operations: [String: [String]]?,
        advertised: Bool
    ) -> Bool {
        guard advertised,
              capabilities?["files/v1"] == "available",
              let fileOps = operations?["files/v1"] else {
            return false
        }
        return fileOps.contains("stream") && fileOps.contains("folder-import")
    }

    struct FileIdentity: Hashable {
        let device: Int64
        let inode: UInt64
    }

    private struct OpenedDirectory {
        let fd: Int32
        let canonicalPath: String
        let identity: FileIdentity
    }

    private struct ScannedAncestor {
        let name: String
        let identity: FileIdentity
    }

    private struct ScannedFile {
        let ancestors: [ScannedAncestor]
        let leafName: String
        let relativePath: String
        let mediaType: String
        let snapshot: MobileFileStream.DescriptorSnapshot
    }

    /// Scans `rootURL` according to `pick`, verifies every security invariant and
    /// budget before opening any scratch snapshot, streams matched regular files in
    /// deterministic UTF-8 sorted relative POSIX path order, and commits the batch
    /// only after every file finishes cleanly and root identity still holds.
    ///
    /// On any failure, policy violation, or cancellation, the stream ticket is
    /// discarded immediately so zero staged scratch files remain.
    static func transfer(
        _ rootURL: URL,
        pick: MobileFolderPick,
        stream: MobileFileStream,
        scopeAccess: MobileFileAccess.SecurityScopeAccess = MobileFileAccess.defaultSecurityScopeAccess
    ) throws -> MobileFileStatus {
        precondition(!Thread.isMainThread)
        do {
            try stream.checkTransferActive()
            guard pick.isValid else { throw MobileFileAccess.Failure.invalid }
            let suffixes = try MobileFileAccess.streamExtensions(pick.extensions).map { ".\($0)" }
            guard rootURL.isFileURL else { throw MobileFileAccess.Failure.invalid }
            if let host = rootURL.host, !host.isEmpty, host.lowercased() != "localhost" {
                throw MobileFileAccess.Failure.invalid
            }
            let stopScope = scopeAccess(rootURL)
            defer { stopScope() }

            let root = try openRootDirectory(path: rootURL.path)
            defer { Darwin.close(root.fd) }

            let scanned = try scanDirectoryTree(
                root: root,
                pick: pick,
                suffixes: suffixes,
                stream: stream
            )
            try verifyRootDirectory(path: rootURL.path, expected: root.identity)

            var remainingTotal = pick.maxTotalBytes
            for entry in scanned {
                try stream.checkTransferActive()
                let copied = try copyScannedFile(
                    rootFD: root.fd,
                    entry: entry,
                    maxBytes: pick.maxBytes,
                    remainingTotal: remainingTotal,
                    stream: stream
                )
                remainingTotal -= copied
            }

            try verifyRootDirectory(path: rootURL.path, expected: root.identity)
            try stream.checkTransferActive()
            try stream.finishMultiImport()
            return .completed
        } catch {
            var mappedError = error
            if stream.isCancelled {
                mappedError = CocoaError(.userCancelled)
            } else {
                do {
                    try stream.checkTransferActive()
                } catch {
                    mappedError = CocoaError(.userCancelled)
                }
            }
            stream.discard()
            throw mappedError
        }
    }

    static func runTransfer(
        _ rootURL: URL,
        pick: MobileFolderPick,
        stream: MobileFileStream,
        scopeAccess: MobileFileAccess.SecurityScopeAccess = MobileFileAccess.defaultSecurityScopeAccess
    ) -> MobileFileStatus {
        do {
            let status = try transfer(rootURL, pick: pick, stream: stream, scopeAccess: scopeAccess)
            if stream.isCancelled {
                stream.discard()
                return .cancelled
            }
            return status
        } catch {
            return MobileFileAccess.status(for: error)
        }
    }

    // MARK: - Root Resolution (O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)

    private static func openRootDirectory(path: String) throws -> OpenedDirectory {
        guard let rawComponents = splitAbsoluteDirectoryPath(path) else {
            throw MobileFileAccess.Failure.invalid
        }
        let components = normalizeSystemRootPrefix(rawComponents)
        let parentFD = try openNoFollowAncestors(components.dropLast())
        defer { Darwin.close(parentFD) }

        let leaf = components[components.count - 1]
        var lst = stat()
        guard fstatat(parentFD, leaf, &lst, AT_SYMLINK_NOFOLLOW) == 0 else {
            throw mapPOSIXError(errno)
        }
        guard (lst.st_mode & S_IFMT) == S_IFDIR else {
            throw MobileFileAccess.Failure.invalid
        }

        let normalizedPath = "/" + components.joined(separator: "/")
        let rootFlags = try entryResourceFlags(path: normalizedPath, isDirectory: true)
        guard !rootFlags.isPackage, !rootFlags.isAlias else {
            throw MobileFileAccess.Failure.invalid
        }

        let rootFD = Darwin.openat(parentFD, leaf, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
        guard rootFD >= 0 else {
            throw mapPOSIXError(errno)
        }
        var keepOpen = false
        defer { if !keepOpen { Darwin.close(rootFD) } }

        var st = stat()
        guard fstat(rootFD, &st) == 0 else {
            throw mapPOSIXError(errno)
        }
        guard (st.st_mode & S_IFMT) == S_IFDIR,
              st.st_dev == lst.st_dev,
              st.st_ino == lst.st_ino else {
            throw MobileFileAccess.Failure.invalid
        }

        guard let canonical = canonicalPath(forFD: rootFD) else {
            throw MobileFileAccess.Failure.invalid
        }
        let canonicalFlags = try entryResourceFlags(path: canonical, isDirectory: true)
        guard !canonicalFlags.isPackage, !canonicalFlags.isAlias else {
            throw MobileFileAccess.Failure.invalid
        }

        keepOpen = true
        return OpenedDirectory(
            fd: rootFD,
            canonicalPath: canonical,
            identity: FileIdentity(device: Int64(st.st_dev), inode: UInt64(st.st_ino))
        )
    }

    private static func verifyRootDirectory(path: String, expected: FileIdentity) throws {
        let reopened = try openRootDirectory(path: path)
        defer { Darwin.close(reopened.fd) }
        guard reopened.identity == expected else {
            throw MobileFileAccess.Failure.invalid
        }
    }

    private static func openNoFollowAncestors(_ directories: ArraySlice<String>) throws -> Int32 {
        var currentFD = Darwin.open("/", O_SEARCH | O_DIRECTORY | O_CLOEXEC)
        guard currentFD >= 0 else {
            throw mapPOSIXError(errno)
        }
        for component in directories {
            let nextFD = Darwin.openat(currentFD, component, O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
            guard nextFD >= 0 else {
                let code = errno
                Darwin.close(currentFD)
                throw mapPOSIXError(code)
            }
            Darwin.close(currentFD)
            currentFD = nextFD
        }
        return currentFD
    }

    // MARK: - Phase 1: Bounded Descriptor Traversal & Deterministic Sort

    private static func scanDirectoryTree(
        root: OpenedDirectory,
        pick: MobileFolderPick,
        suffixes: [String],
        stream: MobileFileStream
    ) throws -> [ScannedFile] {
        var visitedDirs: Set<FileIdentity> = [root.identity]
        var visitedEntries = 0
        var totalBytes: Int64 = 0
        var selected: [ScannedFile] = []

        func walk(
            dirFD: Int32,
            dirCanonicalPath: String,
            ancestors: [ScannedAncestor],
            relDir: String,
            depth: Int
        ) throws {
            try stream.checkTransferActive()
            let names = try readSortedDirectoryNames(
                dirFD: dirFD,
                visitedEntries: &visitedEntries,
                stream: stream
            )
            for name in names {
                try stream.checkTransferActive()
                guard isValidEntrySegment(name) else {
                    throw MobileFileAccess.Failure.invalid
                }
                var lst = stat()
                guard fstatat(dirFD, name, &lst, AT_SYMLINK_NOFOLLOW) == 0 else {
                    throw mapPOSIXError(errno)
                }
                let kind = lst.st_mode & S_IFMT
                if kind == S_IFLNK {
                    throw MobileFileAccess.Failure.invalid
                }

                let childCanonical = dirCanonicalPath == "/" ? "/" + name : dirCanonicalPath + "/" + name
                let relName = relDir.isEmpty ? name : relDir + "/" + name

                if kind == S_IFDIR {
                    let flags = try entryResourceFlags(path: childCanonical, isDirectory: true)
                    if flags.isAlias {
                        throw MobileFileAccess.Failure.invalid
                    }
                    if flags.isPackage {
                        // Never descend into Apple package bundles (.rtfd, .pages, .bundle, .app, etc.).
                        continue
                    }
                    if !pick.recursive {
                        continue
                    }
                    if depth >= MobileFolderPick.maxFolderDepth {
                        continue
                    }
                    let childIdentity = FileIdentity(device: Int64(lst.st_dev), inode: UInt64(lst.st_ino))
                    guard visitedDirs.insert(childIdentity).inserted else {
                        throw MobileFileAccess.Failure.invalid
                    }

                    let childFD = Darwin.openat(dirFD, name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
                    guard childFD >= 0 else {
                        throw mapPOSIXError(errno)
                    }
                    defer { Darwin.close(childFD) }

                    var childSt = stat()
                    guard fstat(childFD, &childSt) == 0 else {
                        throw mapPOSIXError(errno)
                    }
                    guard (childSt.st_mode & S_IFMT) == S_IFDIR,
                          childSt.st_dev == lst.st_dev,
                          childSt.st_ino == lst.st_ino else {
                        throw MobileFileAccess.Failure.invalid
                    }

                    guard let resolvedCanonical = canonicalPath(forFD: childFD) else {
                        throw MobileFileAccess.Failure.invalid
                    }
                    let verifiedFlags = try entryResourceFlags(path: resolvedCanonical, isDirectory: true)
                    if verifiedFlags.isAlias {
                        throw MobileFileAccess.Failure.invalid
                    }
                    if verifiedFlags.isPackage {
                        continue
                    }

                    var nextAncestors = ancestors
                    nextAncestors.append(ScannedAncestor(name: name, identity: childIdentity))
                    try walk(
                        dirFD: childFD,
                        dirCanonicalPath: resolvedCanonical,
                        ancestors: nextAncestors,
                        relDir: relName,
                        depth: depth + 1
                    )
                    continue
                }

                guard kind == S_IFREG else {
                    // Reject FIFOs, sockets, device nodes, and any other non-regular entries.
                    throw MobileFileAccess.Failure.invalid
                }
                let fileFlags = try entryResourceFlags(path: childCanonical, isDirectory: false)
                guard !fileFlags.isAlias, !fileFlags.isPackage else {
                    throw MobileFileAccess.Failure.invalid
                }

                if !suffixes.isEmpty && !matchesExtension(name, suffixes: suffixes) {
                    continue
                }
                guard isValidRelativePath(relName, recursive: pick.recursive) else {
                    throw MobileFileAccess.Failure.invalid
                }
                let mediaType = validatedMediaType(forFileName: name)
                let snapshot = MobileFileStream.DescriptorSnapshot(stat: lst)
                let size = snapshot.size
                guard size >= 0, size <= pick.maxBytes else {
                    throw MobileFileAccess.Failure.tooLarge
                }
                guard size <= pick.maxTotalBytes - totalBytes else {
                    throw MobileFileAccess.Failure.tooLarge
                }
                guard selected.count < pick.maxFiles else {
                    throw MobileFileAccess.Failure.tooLarge
                }

                selected.append(ScannedFile(
                    ancestors: ancestors,
                    leafName: name,
                    relativePath: relName,
                    mediaType: mediaType,
                    snapshot: snapshot
                ))
                totalBytes += size
            }
        }

        try walk(
            dirFD: root.fd,
            dirCanonicalPath: root.canonicalPath,
            ancestors: [],
            relDir: "",
            depth: 0
        )

        guard !selected.isEmpty else {
            throw MobileFileAccess.Failure.invalid
        }
        selected.sort { $0.relativePath.utf8.lexicographicallyPrecedes($1.relativePath.utf8) }
        for index in 1..<selected.count {
            if selected[index].relativePath == selected[index - 1].relativePath {
                throw MobileFileAccess.Failure.invalid
            }
        }
        return selected
    }

    private static func readSortedDirectoryNames(
        dirFD: Int32,
        visitedEntries: inout Int,
        stream: MobileFileStream
    ) throws -> [String] {
        let dupFD = fcntl(dirFD, F_DUPFD_CLOEXEC, 0)
        guard dupFD >= 0 else {
            throw mapPOSIXError(errno)
        }
        guard let dirStream = fdopendir(dupFD) else {
            let code = errno
            Darwin.close(dupFD)
            throw mapPOSIXError(code)
        }
        defer { closedir(dirStream) }

        var names: [String] = []
        var seen: Set<String> = []
        while true {
            try stream.checkTransferActive()
            errno = 0
            guard let entry = Darwin.readdir(dirStream) else {
                let code = errno
                if code != 0 {
                    throw mapPOSIXError(code)
                }
                break
            }
            let nameLen = Int(entry.pointee.d_namlen)
            let rawBytes: [UInt8] = withUnsafePointer(to: &entry.pointee.d_name) { ptr in
                ptr.withMemoryRebound(to: UInt8.self, capacity: nameLen) { buf in
                    Array(UnsafeBufferPointer(start: buf, count: nameLen))
                }
            }
            guard let name = String(bytes: rawBytes, encoding: .utf8) else {
                throw MobileFileAccess.Failure.invalid
            }
            if name == "." || name == ".." {
                continue
            }
            visitedEntries += 1
            if visitedEntries > maxEntriesVisited {
                throw MobileFileAccess.Failure.tooLarge
            }
            guard seen.insert(name).inserted else {
                throw MobileFileAccess.Failure.invalid
            }
            names.append(name)
        }
        names.sort { $0.utf8.lexicographicallyPrecedes($1.utf8) }
        return names
    }

    // MARK: - Phase 2: Descriptor-Pinned Coordinated Copy

    private static func copyScannedFile(
        rootFD: Int32,
        entry: ScannedFile,
        maxBytes: Int64,
        remainingTotal: Int64,
        stream: MobileFileStream
    ) throws -> Int64 {
        let size = entry.snapshot.size
        guard size >= 0, size <= maxBytes, size <= remainingTotal else {
            throw MobileFileAccess.Failure.tooLarge
        }
        return try withVerifiedAncestors(rootFD: rootFD, ancestors: entry.ancestors[...]) { leafDirFD in
            guard let leafDirCanonical = canonicalPath(forFD: leafDirFD) else {
                throw MobileFileAccess.Failure.invalid
            }
            let targetPath = leafDirCanonical == "/" ? "/" + entry.leafName : leafDirCanonical + "/" + entry.leafName
            let targetURL = URL(fileURLWithPath: targetPath, isDirectory: false)
            do {
                return try stream.coordinateRead(at: targetURL) { _ in
                    try stream.checkTransferActive()
                    var lst = stat()
                    guard fstatat(leafDirFD, entry.leafName, &lst, AT_SYMLINK_NOFOLLOW) == 0 else {
                        throw mapPOSIXError(errno)
                    }
                    guard (lst.st_mode & S_IFMT) == S_IFREG,
                          MobileFileStream.DescriptorSnapshot(stat: lst) == entry.snapshot else {
                        throw MobileFileAccess.Failure.invalid
                    }

                    let fd = Darwin.openat(leafDirFD, entry.leafName, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
                    guard fd >= 0 else {
                        throw mapPOSIXError(errno)
                    }
                    defer { Darwin.close(fd) }

                    var st = stat()
                    guard fstat(fd, &st) == 0 else {
                        throw mapPOSIXError(errno)
                    }
                    guard (st.st_mode & S_IFMT) == S_IFREG,
                          MobileFileStream.DescriptorSnapshot(stat: st) == entry.snapshot else {
                        throw MobileFileAccess.Failure.invalid
                    }
                    try verifyRegularFileDescriptor(fd)

                    return try stream.importValidatedDescriptor(
                        fd,
                        name: entry.relativePath,
                        mediaType: entry.mediaType,
                        expectedSize: size,
                        maxBytes: maxBytes,
                        expectedSnapshot: entry.snapshot
                    )
                }
            } catch {
                // Re-map Go-side bridge cancellation into CocoaError.userCancelled.
                try stream.checkTransferActive()
                throw error
            }
        }
    }

    private static func withVerifiedAncestors<T>(
        rootFD: Int32,
        ancestors: ArraySlice<ScannedAncestor>,
        body: (Int32) throws -> T
    ) throws -> T {
        guard let next = ancestors.first else {
            return try body(rootFD)
        }
        let childFD = Darwin.openat(rootFD, next.name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
        guard childFD >= 0 else {
            throw mapPOSIXError(errno)
        }
        defer { Darwin.close(childFD) }

        var st = stat()
        guard fstat(childFD, &st) == 0 else {
            throw mapPOSIXError(errno)
        }
        guard (st.st_mode & S_IFMT) == S_IFDIR,
              Int64(st.st_dev) == next.identity.device,
              UInt64(st.st_ino) == next.identity.inode else {
            throw MobileFileAccess.Failure.invalid
        }
        return try withVerifiedAncestors(rootFD: childFD, ancestors: ancestors.dropFirst(), body: body)
    }

    // MARK: - Path, Extension & Metadata Validation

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

    static func splitAbsoluteDirectoryPath(_ rawPath: String) -> [String]? {
        var path = rawPath
        while path.count > 1 && path.hasSuffix("/") {
            path.removeLast()
        }
        return splitCanonicalAbsolutePath(path)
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

    private static func canonicalPath(forFD fd: Int32) -> String? {
        var pathBuf = [CChar](repeating: 0, count: Int(MAXPATHLEN))
        guard fcntl(fd, F_GETPATH, &pathBuf) == 0 else { return nil }
        let path = String(cString: pathBuf)
        return splitCanonicalAbsolutePath(path) != nil ? path : nil
    }

    static func entryResourceFlags(path: String, isDirectory: Bool) throws -> (isPackage: Bool, isAlias: Bool) {
        let url = URL(fileURLWithPath: path, isDirectory: isDirectory)
        let values = try url.resourceValues(forKeys: [.isPackageKey, .isAliasFileKey])
        guard let isPackage = values.isPackage, let isAlias = values.isAliasFile else {
            throw MobileFileAccess.Failure.invalid
        }
        return (isPackage, isAlias)
    }

    static func verifyRegularFileDescriptor(_ fd: Int32) throws {
        try rejectFinderAliasXattr(on: fd)
        guard let fdCanonical = canonicalPath(forFD: fd) else {
            throw MobileFileAccess.Failure.invalid
        }
        let flags = try entryResourceFlags(path: fdCanonical, isDirectory: false)
        guard !flags.isAlias, !flags.isPackage else {
            throw MobileFileAccess.Failure.invalid
        }
    }

    static func rejectFinderAliasXattr(on fd: Int32) throws {
        var finderInfo = [UInt8](repeating: 0, count: 32)
        let length = finderInfo.withUnsafeMutableBytes { raw -> Int in
            fgetxattr(fd, "com.apple.FinderInfo", raw.baseAddress, raw.count, 0, 0)
        }
        if length < 0 {
            let code = errno
            if code == ENOATTR || code == ENOTSUP {
                return
            }
            throw mapPOSIXError(code)
        }
        guard length >= 10 else {
            throw MobileFileAccess.Failure.invalid
        }
        let finderFlags = (UInt16(finderInfo[8]) << 8) | UInt16(finderInfo[9])
        let kIsAliasFlag: UInt16 = 0x8000
        if (finderFlags & kIsAliasFlag) != 0 {
            throw MobileFileAccess.Failure.invalid
        }
    }

    static func isValidEntrySegment(_ name: String) -> Bool {
        MobileFileAccess.isLeafName(name) && !name.contains(":")
    }

    static func isValidRelativePath(_ rel: String, recursive: Bool) -> Bool {
        guard !rel.isEmpty, rel.utf8.count <= maxRelativePathBytes else { return false }
        guard !rel.hasPrefix("/"), !rel.hasSuffix("/"), !rel.contains("\\"), !rel.contains("//") else {
            return false
        }
        guard rel.unicodeScalars.allSatisfy({ !CharacterSet.controlCharacters.contains($0) }) else {
            return false
        }
        let segments = rel.split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        guard !segments.isEmpty else { return false }
        if recursive {
            guard segments.count - 1 <= MobileFolderPick.maxFolderDepth else { return false }
        } else {
            guard segments.count == 1 else { return false }
        }
        return segments.allSatisfy(isValidEntrySegment)
    }

    static func fileExtension(of name: String) -> String {
        guard let dot = name.lastIndex(of: ".") else { return "" }
        return String(name[dot...])
    }

    static func matchesExtension(_ name: String, suffixes: [String]) -> Bool {
        guard !suffixes.isEmpty else { return true }
        let ext = fileExtension(of: name)
        guard !ext.isEmpty else { return false }
        let lowered = ext.lowercased()
        return suffixes.contains(where: { $0 == lowered || ext.caseInsensitiveCompare($0) == .orderedSame })
    }

    static func validatedMediaType(forFileName name: String) -> String {
        let ext = fileExtension(of: name)
        let extWithoutDot = ext.hasPrefix(".") ? String(ext.dropFirst()) : ""
        let candidate = extWithoutDot.isEmpty
            ? "application/octet-stream"
            : (UTType(filenameExtension: extWithoutDot)?.preferredMIMEType ?? "application/octet-stream")
        return MobileFileAccess.isValidMediaType(candidate) ? candidate : "application/octet-stream"
    }

    private static func mapPOSIXError(_ code: Int32) -> Error {
        switch code {
        case EACCES, EPERM:
            return NSError(domain: NSPOSIXErrorDomain, code: Int(code))
        default:
            return MobileFileAccess.Failure.invalid
        }
    }
}

#if canImport(UIKit)
import UIKit

/// Injectable folder-picker presentation seam so tests can exercise the full
/// UIKit lifecycle without a live modal document picker.
protocol MobileFolderPickerPresenting: AnyObject {
    func presentFolderPicker(
        request: MobileFolderPick,
        from source: UIViewController,
        onSelect: @escaping (URL) -> Void,
        onCancel: @escaping () -> Void
    ) -> UIViewController?
}

final class MobileSystemFolderPickerPresenter: NSObject, MobileFolderPickerPresenting,
    UIDocumentPickerDelegate, UIAdaptivePresentationControllerDelegate {
    private weak var presented: UIDocumentPickerViewController?
    private var onSelect: ((URL) -> Void)?
    private var onCancel: (() -> Void)?
    private var delivered = false

    func presentFolderPicker(
        request: MobileFolderPick,
        from source: UIViewController,
        onSelect: @escaping (URL) -> Void,
        onCancel: @escaping () -> Void
    ) -> UIViewController? {
        precondition(Thread.isMainThread)
        let picker = UIDocumentPickerViewController(forOpeningContentTypes: [.folder])
        picker.title = request.title
        picker.allowsMultipleSelection = false
        picker.delegate = self
        picker.view.accessibilityIdentifier = "native.folder-picker"
        picker.view.accessibilityViewIsModal = true
        self.onSelect = onSelect
        self.onCancel = onCancel
        self.presented = picker
        self.delivered = false
        source.present(picker, animated: true) { [weak self] in
            picker.presentationController?.delegate = self
        }
        return picker
    }

    func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
        guard presented === controller, !delivered else { return }
        delivered = true
        controller.delegate = nil
        controller.presentationController?.delegate = nil
        let select = onSelect
        let cancel = onCancel
        onSelect = nil
        onCancel = nil
        if urls.count == 1, let url = urls.first {
            select?(url)
        } else {
            cancel?()
        }
    }

    func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
        guard presented === controller, !delivered else { return }
        delivered = true
        controller.delegate = nil
        controller.presentationController?.delegate = nil
        let cancel = onCancel
        onSelect = nil
        onCancel = nil
        cancel?()
    }

    func presentationControllerShouldDismiss(_ presentationController: UIPresentationController) -> Bool {
        !delivered
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        guard presented === presentationController.presentedViewController, !delivered else { return }
        delivered = true
        presented?.delegate = nil
        let cancel = onCancel
        onSelect = nil
        onCancel = nil
        cancel?()
    }
}

/// Foreground task implementing `files/v1` `"folder-import"` on native iOS UIKit
/// via `UIDocumentPickerViewController(forOpeningContentTypes: [.folder])` (or
/// an injected presenter seam) and `iosfilebind`.
final class MobileFolderImportTask: NSObject, MobileStreamForegroundTask {
    let identifier: String
    private let request: MobileFolderPick
    private weak var source: UIViewController?
    private let focus: MobileForegroundFocus
    private let queue: DispatchQueue
    private let stream: MobileFileStream
    private let presenter: MobileFolderPickerPresenting
    private let scopeAccess: MobileFileAccess.SecurityScopeAccess
    private let submission: (MobileFileResult) -> Void
    private var controller: UIViewController?
    private var state = MobileFileTaskState()

    init(
        _ request: MobileFolderPick,
        identifier: String,
        source: UIViewController,
        focus: MobileForegroundFocus,
        fileStreams: GofastrIOSFileStreams,
        scratchDirectory: String = FileManager.default.temporaryDirectory.path,
        queue: DispatchQueue = DispatchQueue(label: "gofastr.native.folder-import", qos: .userInitiated),
        presenter: MobileFolderPickerPresenting? = nil,
        scopeAccess: @escaping MobileFileAccess.SecurityScopeAccess = MobileFileAccess.defaultSecurityScopeAccess,
        respond: @escaping (MobileFileResult) -> Void
    ) {
        self.request = request
        self.identifier = identifier
        self.source = source
        self.focus = focus
        self.queue = queue
        self.stream = MobileFileStream(fileStreams, id: identifier, directory: scratchDirectory, scopeAccess: scopeAccess)
        self.presenter = presenter ?? MobileSystemFolderPickerPresenter()
        self.scopeAccess = scopeAccess
        self.submission = respond
        super.init()
    }

    deinit {
        stream.cancel()
        stream.discard()
    }

    func isStreamOwned(by controller: UIViewController) -> Bool {
        source === controller
    }

    func suspendForBackground() {
        guard state.phase != .reported else { return }
        cancelStream()
    }

    func cancelStream() {
        guard state.phase != .finished else { return }
        cancelAndReport(.cancelled)
    }

    func show() {
        precondition(Thread.isMainThread)
        guard request.isValid,
              let source,
              source.viewIfLoaded?.window != nil,
              source.presentedViewController == nil else {
            cancelAndReport(.failed)
            return
        }
        guard state.present() else { return }
        let presented = presenter.presentFolderPicker(
            request: request,
            from: source,
            onSelect: { [weak self] url in
                DispatchQueue.main.async { self?.didSelect(url) }
            },
            onCancel: { [weak self] in
                DispatchQueue.main.async { self?.didCancel() }
            }
        )
        if let presented {
            controller = presented
        } else if state.phase == .presented {
            cancelAndReport(.failed)
        }
    }

    private func didCancel() {
        guard state.receive() else { return }
        cancelAndReport(.cancelled)
    }

    private func didSelect(_ url: URL) {
        guard state.receive() else { return }
        controller?.isModalInPresentation = true
        guard source?.viewIfLoaded?.window != nil, !stream.isCancelled else {
            cancelAndReport(.cancelled)
            return
        }
        let request = self.request
        let stream = self.stream
        let scopeAccess = self.scopeAccess
        queue.async { [weak self] in
            let status = MobileFolderImport.runTransfer(
                url,
                pick: request,
                stream: stream,
                scopeAccess: scopeAccess
            )
            DispatchQueue.main.async {
                guard let self, self.state.phase == .reading else { return }
                guard self.source?.viewIfLoaded?.window != nil, !stream.isCancelled else {
                    self.cancelAndReport(.cancelled)
                    return
                }
                if status != .completed {
                    self.cancelAndReport(status)
                    return
                }
                self.report(MobileFileResult(status: .completed))
            }
        }
    }

    private func cancelAndReport(_ status: MobileFileStatus) {
        stream.cancel()
        stream.discard()
        report(MobileFileResult(status: status))
    }

    private func report(_ result: MobileFileResult) {
        precondition(Thread.isMainThread)
        guard state.report() else { return }
        controller?.isModalInPresentation = true
        if result.status != .completed {
            stream.cancel()
            stream.discard()
        }
        submission(result)
    }

    func finish(restoreFocus: Bool, completion: @escaping () -> Void) {
        precondition(Thread.isMainThread)
        state.finish()
        stream.cancel()
        stream.discard()
        (controller as? UIDocumentPickerViewController)?.delegate = nil
        controller?.presentationController?.delegate = nil
        MobileForegroundDismissal.dismiss(controller) { [self] in
            controller = nil
            if restoreFocus { focus.restore(source) }
            completion()
        }
    }
}
#endif
