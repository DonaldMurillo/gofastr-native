import AppKit
import ImageIO
import UniformTypeIdentifiers

// The supported subset of nativeui.ServiceRequest. Go validates the full
// request and admits exactly one operation before it reaches this adapter.
struct MacServiceRequest: Decodable {
    struct ClipboardImage: Decodable {
        let mediaType: String
        let data: String
    }

    struct ClipboardFile: Decodable {
        let name: String?
        let mediaType: String?
        let data: String?
    }

    struct Clipboard: Decodable {
        let operation: String?
        let text: String?
        let image: ClipboardImage?
        let files: [ClipboardFile]?
        let hasMalformedFiles: Bool

        private enum CodingKeys: String, CodingKey { case operation, text, image, files }

        init(operation: String? = nil, text: String? = nil, image: ClipboardImage? = nil,
             files: [ClipboardFile]? = nil, hasMalformedFiles: Bool = false) {
            self.operation = operation
            self.text = text
            self.image = image
            self.files = files
            self.hasMalformedFiles = hasMalformedFiles
        }

        init(from decoder: Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            operation = try fields.decodeIfPresent(String.self, forKey: .operation)
            text = try fields.decodeIfPresent(String.self, forKey: .text)
            image = try fields.decodeIfPresent(ClipboardImage.self, forKey: .image)
            if fields.contains(.files), try !fields.decodeNil(forKey: .files) {
                do {
                    files = try fields.decode([ClipboardFile].self, forKey: .files)
                    hasMalformedFiles = false
                } catch {
                    files = nil
                    hasMalformedFiles = true
                }
            } else {
                files = nil
                hasMalformedFiles = false
            }
        }

        var isImage: Bool {
            operation == "read-image" || operation == "write-image"
        }

        var isFiles: Bool {
            operation == "read-files" || operation == "write-files"
        }
    }

    struct OpenURL: Decodable {
        let url: String
    }

    let clipboard: Clipboard?
    let openURL: OpenURL?
    let share: MacShareRequest?
    let print: MacPrintRequest?

    init(clipboard: Clipboard? = nil, openURL: OpenURL? = nil, share: MacShareRequest? = nil, print: MacPrintRequest? = nil) {
        self.clipboard = clipboard
        self.openURL = openURL
        self.share = share
        self.print = print
    }
}

struct MacServiceOutcome {
    enum Status: String { case completed, cancelled, denied, failed, unsupported }

    struct ClipboardImage: Equatable {
        let mediaType: String
        let data: Data
    }

    struct ClipboardFile: Equatable {
        let name: String
        let mediaType: String
        let data: Data
    }

    let status: Status
    let message: String
    var clipboardText: String? = nil
    var clipboardImage: ClipboardImage? = nil
    var clipboardFiles: [ClipboardFile]? = nil

    static let ownerLost = Self(status: .cancelled, message: "The window that requested the service closed or became unavailable.")
    static let clipboardBackground = Self(status: .denied, message: "Activate the app window to access clipboard images.")
    static let clipboardFilesBackground = Self(status: .denied, message: "Activate the app window to access clipboard files.")

    var wire: [String: Any] {
        var result: [String: Any] = ["status": status.rawValue, "message": message]
        if let clipboardText {
            result["clipboard"] = ["text": clipboardText]
        } else if let clipboardImage {
            result["clipboard"] = [
                "image": [
                    "mediaType": clipboardImage.mediaType,
                    "data": clipboardImage.data.base64EncodedString(),
                ]
            ]
        } else if let clipboardFiles {
            result["clipboard"] = [
                "files": clipboardFiles.map { file in
                    [
                        "name": file.name,
                        "mediaType": file.mediaType,
                        "data": file.data.base64EncodedString(),
                    ]
                }
            ]
        }
        return result
    }
}

final class MacClipboardFileStaging {
    struct ValidatedFile {
        let name: String
        let mediaType: String
        let data: Data
    }

    static var defaultStagingRoot: URL {
        FileManager.default.temporaryDirectory
            .appendingPathComponent("gofastr-native-clipboard", isDirectory: true)
    }

    private let lock = NSLock()
    private let stagingRoot: URL
    private let onStageFile: ((Int, URL) throws -> Void)?
    private var activeBatchDirectory: URL?

    init(stagingRoot: URL = MacClipboardFileStaging.defaultStagingRoot,
         onStageFile: ((Int, URL) throws -> Void)? = nil) {
        self.stagingRoot = stagingRoot
        self.onStageFile = onStageFile
    }

    deinit {
        clearActive()
    }

    func stage(_ files: [ValidatedFile]) throws -> (directory: URL, urls: [URL]) {
        let fm = FileManager.default
        let rootDir = try prepareStagingRoot(fm: fm)
        let batchDir = rootDir.appendingPathComponent("batch-\(UUID().uuidString)", isDirectory: true)
        guard Darwin.mkdir(batchDir.path, 0o700) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        do {
            try enforceDirectoryMode(batchDir.path, mode: 0o700)
            guard let canonicalBatch = Self.canonicalPath(batchDir.path) else {
                throw MacFailure(message: "Could not resolve clipboard staging directory.")
            }
            var urls: [URL] = []
            urls.reserveCapacity(files.count)
            for (index, file) in files.enumerated() {
                // Isolate each document in its own numbered slot so duplicate or
                // case-equivalent filenames preserve their exact basename.
                let slot = URL(fileURLWithPath: canonicalBatch, isDirectory: true)
                    .appendingPathComponent("\(index)", isDirectory: true)
                guard Darwin.mkdir(slot.path, 0o700) == 0 else {
                    throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
                }
                try enforceDirectoryMode(slot.path, mode: 0o700)
                guard let canonicalSlot = Self.canonicalPath(slot.path),
                      canonicalSlot == canonicalBatch + "/\(index)" else {
                    throw MacFailure(message: "Clipboard staging slot escaped staging root.")
                }
                let slotURL = URL(fileURLWithPath: canonicalSlot, isDirectory: true)
                let target = slotURL.appendingPathComponent(file.name, isDirectory: false)
                guard target.deletingLastPathComponent().path == canonicalSlot,
                      target.path == canonicalSlot + "/" + file.name,
                      target.lastPathComponent == file.name else {
                    throw MacFailure(message: "Invalid clipboard filename.")
                }
                if let onStageFile {
                    try onStageFile(index, target)
                }
                try writePrivateAtomicFile(file.data, in: slotURL, to: target)
                let slotPrefix = (canonicalSlot + "/").utf8
                guard let canonicalTarget = Self.canonicalPath(target.path),
                      canonicalTarget.utf8.starts(with: slotPrefix) else {
                    throw MacFailure(message: "Staged clipboard file escaped staging slot.")
                }
                let stagedNameUTF8 = canonicalTarget.utf8.dropFirst(slotPrefix.count)
                guard !stagedNameUTF8.isEmpty,
                      !stagedNameUTF8.contains(UInt8(ascii: "/")),
                      stagedNameUTF8.elementsEqual(file.name.utf8) || String(decoding: stagedNameUTF8, as: UTF8.self) == file.name else {
                    throw MacFailure(message: "Staged clipboard file escaped staging slot.")
                }
                urls.append(target)
            }
            return (URL(fileURLWithPath: canonicalBatch, isDirectory: true), urls)
        } catch {
            try? fm.removeItem(at: batchDir)
            throw error
        }
    }

    func commit(_ batchDirectory: URL) {
        let previous: URL? = lock.withLock {
            let old = activeBatchDirectory
            activeBatchDirectory = batchDirectory
            return old
        }
        if let previous, previous.standardizedFileURL != batchDirectory.standardizedFileURL {
            try? FileManager.default.removeItem(at: previous)
        }
    }

    func discard(_ batchDirectory: URL) {
        try? FileManager.default.removeItem(at: batchDirectory)
    }

    func clearActive() {
        let previous: URL? = lock.withLock {
            let old = activeBatchDirectory
            activeBatchDirectory = nil
            return old
        }
        if let previous {
            try? FileManager.default.removeItem(at: previous)
        }
    }

    var currentBatchDirectory: URL? {
        lock.withLock { activeBatchDirectory }
    }

    private func prepareStagingRoot(fm: FileManager) throws -> URL {
        var rootInfo = stat()
        if lstat(stagingRoot.path, &rootInfo) == 0 {
            guard (rootInfo.st_mode & S_IFMT) == S_IFDIR, rootInfo.st_uid == getuid() else {
                throw MacFailure(message: "Clipboard staging root is not a private directory.")
            }
        } else if errno == ENOENT {
            try fm.createDirectory(at: stagingRoot, withIntermediateDirectories: true,
                                   attributes: [.posixPermissions: 0o700])
            guard lstat(stagingRoot.path, &rootInfo) == 0,
                  (rootInfo.st_mode & S_IFMT) == S_IFDIR, rootInfo.st_uid == getuid() else {
                throw MacFailure(message: "Clipboard staging root is not a private directory.")
            }
        } else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        try enforceDirectoryMode(stagingRoot.path, mode: 0o700)
        guard let canonicalRoot = Self.canonicalPath(stagingRoot.path) else {
            throw MacFailure(message: "Could not resolve clipboard staging root.")
        }
        return URL(fileURLWithPath: canonicalRoot, isDirectory: true)
    }

    private func enforceDirectoryMode(_ path: String, mode: mode_t) throws {
        let fd = Darwin.open(path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW)
        guard fd >= 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        defer { Darwin.close(fd) }
        var info = stat()
        guard fstat(fd, &info) == 0, (info.st_mode & S_IFMT) == S_IFDIR,
              info.st_uid == getuid(), fchmod(fd, mode) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
    }

    private func writePrivateAtomicFile(_ data: Data, in slot: URL, to target: URL) throws {
        let tempURL = slot.appendingPathComponent(".gofastr-clip-\(UUID().uuidString)", isDirectory: false)
        let fd = Darwin.open(tempURL.path, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0o600)
        guard fd >= 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        var committed = false
        defer {
            if !committed {
                try? FileManager.default.removeItem(at: tempURL)
            }
        }
        let handle = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
        guard fchmod(fd, 0o600) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        if !data.isEmpty {
            try handle.write(contentsOf: data)
        }
        try handle.close()
        guard renamex_np(tempURL.path, target.path, UInt32(RENAME_EXCL)) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        committed = true
    }

    private static func canonicalPath(_ path: String) -> String? {
        guard let resolved = realpath(path, nil) else { return nil }
        defer { free(resolved) }
        return String(cString: resolved)
    }
}

struct MacDesktopServices {
    private static let clipboardTextLimit = 64 << 10
    private static let clipboardImageLimit = 1 << 20
    private static let clipboardImageMaxDimension = 2048
    private static let clipboardPNGMediaType = "image/png"
    private static let clipboardMaxFiles = 4
    private static let clipboardFilesLimit = 1 << 20
    private static let clipboardMaxFilenameBytes = 200
    private static let clipboardMaxMediaTypeBytes = 128
    private static let clipboardMaxPasteboardScan = 32
    private static let defaultMediaType = "application/octet-stream"
    private static let pngSignature: [UInt8] = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]
    private static let crc32Table: [UInt32] = (0..<256).map { index in
        var value = UInt32(index)
        for _ in 0..<8 {
            value = (value & 1) != 0 ? (0xEDB88320 ^ (value >> 1)) : (value >> 1)
        }
        return value
    }

    // Resolve the general pasteboard only when an admitted operation needs it.
    var pasteboard: () -> NSPasteboard
    var openURL: (URL) -> Bool
    var writeFileURLs: (NSPasteboard, [URL]) -> Bool
    let fileStaging: MacClipboardFileStaging

    init(
        pasteboard: @escaping () -> NSPasteboard = { .general },
        openURL: @escaping (URL) -> Bool = { NSWorkspace.shared.open($0) },
        stagingRoot: URL = MacClipboardFileStaging.defaultStagingRoot,
        onStageFile: ((Int, URL) throws -> Void)? = nil,
        writeFileURLs: @escaping (NSPasteboard, [URL]) -> Bool = { board, urls in
            let before = board.changeCount
            return board.clearContents() != before && board.writeObjects(urls as [NSURL])
        }
    ) {
        self.pasteboard = pasteboard
        self.openURL = openURL
        self.writeFileURLs = writeFileURLs
        self.fileStaging = MacClipboardFileStaging(stagingRoot: stagingRoot, onStageFile: onStageFile)
    }

    func cleanup() {
        fileStaging.clearActive()
    }

    func perform(_ request: MacServiceRequest) -> MacServiceOutcome {
        switch (request.clipboard, request.openURL, request.share, request.print) {
        case (let clipboard?, nil, nil, nil):
            return clipboardOutcome(clipboard)
        case (nil, let request?, nil, nil):
            guard let target = webURL(request.url) else {
                return MacServiceOutcome(status: .failed, message: "The web URL is invalid.")
            }
            return openURL(target)
                ? MacServiceOutcome(status: .completed, message: "Link handed to macOS.")
                : MacServiceOutcome(status: .failed, message: "macOS could not hand off this link.")
        case (nil, nil, _, nil), (nil, nil, nil, _):
            return MacServiceOutcome(status: .unsupported, message: "This service is unavailable on AppKit.")
        default:
            return MacServiceOutcome(status: .failed, message: "The device service request is invalid.")
        }
    }

    private func clipboardOutcome(_ request: MacServiceRequest.Clipboard) -> MacServiceOutcome {
        let text = request.text ?? ""
        switch request.operation ?? "" {
        case "read" where text.isEmpty && request.image == nil && request.files == nil && !request.hasMalformedFiles:
            guard let data = pasteboard().data(forType: .string), data.count <= Self.clipboardTextLimit,
                  !data.contains(0) else {
                return MacServiceOutcome(status: .failed, message: "Could not read supported text from the clipboard.")
            }
            let text = String(decoding: data, as: UTF8.self)
            // Reject bytes the decoder would have repaired with replacement characters.
            guard text.utf8.elementsEqual(data) else {
                return MacServiceOutcome(status: .failed, message: "The clipboard text is not valid UTF-8.")
            }
            return MacServiceOutcome(status: .completed, message: "Read text from the clipboard.", clipboardText: text)
        case "", "write":
            guard request.image == nil, request.files == nil, !request.hasMalformedFiles,
                  text.utf8.count <= Self.clipboardTextLimit, !text.utf8.contains(0) else { break }
            let board = pasteboard()
            let before = board.changeCount
            guard board.clearContents() != before, text.isEmpty || board.setString(text, forType: .string) else {
                return MacServiceOutcome(status: .failed, message: "Could not write to the clipboard.")
            }
            fileStaging.clearActive()
            return MacServiceOutcome(status: .completed, message: text.isEmpty ? "Clipboard cleared." : "Copied to the clipboard.")
        case "read-image" where text.isEmpty && request.image == nil && request.files == nil && !request.hasMalformedFiles:
            return readClipboardImage()
        case "write-image" where text.isEmpty && request.files == nil && !request.hasMalformedFiles:
            guard let image = request.image else { break }
            return writeClipboardImage(image)
        case "read-files" where text.isEmpty && request.image == nil && request.files == nil && !request.hasMalformedFiles:
            return readClipboardFiles()
        case "write-files" where text.isEmpty && request.image == nil && !request.hasMalformedFiles:
            guard let files = request.files else { break }
            return writeClipboardFiles(files)
        default:
            break
        }
        return MacServiceOutcome(status: .failed, message: "The clipboard request is invalid.")
    }

    private func readClipboardImage() -> MacServiceOutcome {
        let board = pasteboard()
        let types = board.types ?? []
        guard types.contains(.png) else {
            return MacServiceOutcome(status: .unsupported, message: "The clipboard contains no supported image.")
        }
        guard let data = board.data(forType: .png) else {
            return MacServiceOutcome(status: .failed, message: "Could not read the clipboard image.")
        }
        guard let png = Self.parsePNG(data, allowTrailing: true) else {
            return MacServiceOutcome(status: .failed, message: "The clipboard image is invalid or exceeds the PNG limits.")
        }
        return MacServiceOutcome(
            status: .completed,
            message: "Read a PNG image from the clipboard.",
            clipboardImage: .init(mediaType: Self.clipboardPNGMediaType, data: png)
        )
    }

    private func writeClipboardImage(_ image: MacServiceRequest.ClipboardImage) -> MacServiceOutcome {
        guard image.mediaType == Self.clipboardPNGMediaType,
              let decoded = Self.decodeStrictBase64(image.data, maxDecodedBytes: Self.clipboardImageLimit),
              let png = Self.parsePNG(decoded, allowTrailing: false) else {
            return MacServiceOutcome(status: .failed, message: "The clipboard image is invalid or exceeds the PNG limits.")
        }
        let board = pasteboard()
        let before = board.changeCount
        guard board.clearContents() != before, board.setData(png, forType: .png) else {
            return MacServiceOutcome(status: .failed, message: "Could not copy the image to the clipboard.")
        }
        fileStaging.clearActive()
        return MacServiceOutcome(status: .completed, message: "Copied the PNG image to the clipboard.")
    }

    private func writeClipboardFiles(_ files: [MacServiceRequest.ClipboardFile]) -> MacServiceOutcome {
        guard (1...Self.clipboardMaxFiles).contains(files.count) else {
            return Self.invalidClipboardFiles()
        }
        var validated: [MacClipboardFileStaging.ValidatedFile] = []
        validated.reserveCapacity(files.count)
        var remaining = Self.clipboardFilesLimit
        for file in files {
            guard remaining > 0,
                  let name = file.name, Self.isValidClipboardFilename(name),
                  let mediaType = file.mediaType, Self.isValidMediaType(mediaType),
                  let encoded = file.data,
                  let decoded = Self.decodeStrictBase64(encoded, maxDecodedBytes: remaining) else {
                return Self.invalidClipboardFiles()
            }
            remaining -= decoded.count
            validated.append(.init(name: name, mediaType: mediaType, data: decoded))
        }
        let staged: (directory: URL, urls: [URL])
        do {
            staged = try fileStaging.stage(validated)
        } catch {
            return MacServiceOutcome(status: .failed, message: "Could not copy the files to the clipboard.")
        }
        let board = pasteboard()
        guard writeFileURLs(board, staged.urls) else {
            fileStaging.discard(staged.directory)
            return MacServiceOutcome(status: .failed, message: "Could not copy the files to the clipboard.")
        }
        fileStaging.commit(staged.directory)
        return MacServiceOutcome(status: .completed, message: "Copied files to the clipboard.")
    }

    private func readClipboardFiles() -> MacServiceOutcome {
        let board = pasteboard()
        guard let items = board.pasteboardItems, !items.isEmpty else {
            return Self.noClipboardFiles()
        }
        let scanCount = min(items.count, Self.clipboardMaxPasteboardScan)
        var sawFileURL = board.types?.contains(.fileURL) == true
        var rawURLs: [String] = []
        rawURLs.reserveCapacity(min(items.count, Self.clipboardMaxFiles))
        var invalidItem = false
        for index in 0..<scanCount {
            let item = items[index]
            if item.types.contains(.fileURL) {
                sawFileURL = true
                guard rawURLs.count < Self.clipboardMaxFiles,
                      let raw = item.string(forType: .fileURL), !raw.isEmpty else {
                    invalidItem = true
                    break
                }
                rawURLs.append(raw)
            } else if sawFileURL {
                invalidItem = true
                break
            }
        }
        if !sawFileURL {
            return Self.noClipboardFiles()
        }
        if invalidItem || items.count > scanCount || rawURLs.count != items.count || rawURLs.isEmpty {
            return Self.invalidClipboardFiles()
        }

        var remaining = Self.clipboardFilesLimit
        var documents: [MacServiceOutcome.ClipboardFile] = []
        documents.reserveCapacity(rawURLs.count)
        for (index, raw) in rawURLs.enumerated() {
            guard remaining > 0 else { return Self.invalidClipboardFiles() }
            switch Self.readLocalClipboardFile(raw: raw, index: index, remaining: remaining) {
            case .success(let document):
                remaining -= document.data.count
                documents.append(document)
            case .failure(let outcome):
                return outcome
            }
        }
        return MacServiceOutcome(
            status: .completed,
            message: "Read files from the clipboard.",
            clipboardFiles: documents
        )
    }

    private enum ClipboardFileReadResult {
        case success(MacServiceOutcome.ClipboardFile)
        case failure(MacServiceOutcome)
    }

    private enum DirectoryOpenResult {
        case success(Int32)
        case failure(MacServiceOutcome)
    }

    private static func hasCanonicalEncodedFilePath(_ encodedPath: String) -> Bool {
        guard encodedPath.utf8.first == UInt8(ascii: "/") else { return false }
        let segments = encodedPath.utf8.dropFirst().split(
            separator: UInt8(ascii: "/"),
            omittingEmptySubsequences: false
        )
        guard !segments.isEmpty else { return false }
        for rawSegment in segments {
            guard !rawSegment.isEmpty else { return false }
            let encoded = String(decoding: rawSegment, as: UTF8.self)
            guard encoded != ".", encoded != "..",
                  let decoded = encoded.removingPercentEncoding,
                  !decoded.isEmpty, decoded != ".", decoded != "..",
                  !decoded.utf8.contains(UInt8(ascii: "/")),
                  !decoded.utf8.contains(0) else {
                return false
            }
        }
        return true
    }

    private static func splitCanonicalAbsolutePath(_ path: String) -> [String]? {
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

    private static func openNoFollowDirectory(_ directories: ArraySlice<String>) -> DirectoryOpenResult {
        var currentFD = Darwin.open("/", O_RDONLY | O_DIRECTORY | O_CLOEXEC)
        guard currentFD >= 0 else {
            let code = errno
            if code == EACCES || code == EPERM {
                return .failure(clipboardFilesDenied())
            }
            return .failure(readClipboardFilesFailed())
        }
        for component in directories {
            let nextFD = Darwin.openat(currentFD, component, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
            guard nextFD >= 0 else {
                let code = errno
                Darwin.close(currentFD)
                if code == EACCES || code == EPERM {
                    return .failure(clipboardFilesDenied())
                }
                if code == ELOOP || code == ENOTDIR || code == EISDIR || code == ENXIO {
                    return .failure(invalidClipboardFiles())
                }
                return .failure(readClipboardFilesFailed())
            }
            Darwin.close(currentFD)
            currentFD = nextFD
        }
        return .success(currentFD)
    }

    private static func readLocalClipboardFile(raw: String, index: Int, remaining: Int) -> ClipboardFileReadResult {
        let schemePrefix = raw.utf8.prefix(7)
        guard schemePrefix.count == 7,
              String(decoding: schemePrefix, as: UTF8.self).lowercased() == "file://" else {
            return .failure(invalidClipboardFiles())
        }
        let afterScheme = raw.utf8.dropFirst(7)
        guard let pathSlash = afterScheme.firstIndex(of: UInt8(ascii: "/")) else {
            return .failure(invalidClipboardFiles())
        }
        let rawAuthority = String(decoding: afterScheme[..<pathSlash], as: UTF8.self)
        guard rawAuthority.isEmpty || rawAuthority.lowercased() == "localhost" else {
            return .failure(invalidClipboardFiles())
        }
        guard let parts = URLComponents(string: raw),
              parts.scheme?.lowercased() == "file",
              parts.user == nil,
              parts.password == nil,
              parts.port == nil,
              parts.query == nil,
              parts.fragment == nil,
              parts.percentEncodedPath.utf8.first == UInt8(ascii: "/"),
              Self.hasCanonicalEncodedFilePath(parts.percentEncodedPath),
              let parsedURL = parts.url else {
            return .failure(invalidClipboardFiles())
        }
        if let host = parts.host, !host.isEmpty, host.lowercased() != "localhost" {
            return .failure(invalidClipboardFiles())
        }
        let nsURL = parsedURL as NSURL
        let fileURL: URL
        if nsURL.isFileReferenceURL() {
            guard let resolved = nsURL.filePathURL else {
                return .failure(readClipboardFilesFailed())
            }
            fileURL = resolved
        } else {
            fileURL = parsedURL
        }
        guard fileURL.isFileURL,
              !fileURL.path.isEmpty,
              !fileURL.path.utf8.contains(0),
              let rawComponents = Self.splitCanonicalAbsolutePath(fileURL.path) else {
            return .failure(invalidClipboardFiles())
        }
        if let host = fileURL.host, !host.isEmpty, host.lowercased() != "localhost" {
            return .failure(invalidClipboardFiles())
        }
        let components = Self.normalizeMacSystemRootPrefix(rawComponents)
        let normalizedPath = "/" + components.joined(separator: "/")
        let normalizedURL = URL(fileURLWithPath: normalizedPath, isDirectory: false)

        let parentFD: Int32
        switch Self.openNoFollowDirectory(components.dropLast()) {
        case .success(let fd):
            parentFD = fd
        case .failure(let outcome):
            return .failure(outcome)
        }
        defer { Darwin.close(parentFD) }

        let leaf = components[components.count - 1]
        var lstatInfo = stat()
        guard fstatat(parentFD, leaf, &lstatInfo, AT_SYMLINK_NOFOLLOW) == 0 else {
            let code = errno
            if code == EACCES || code == EPERM {
                return .failure(clipboardFilesDenied())
            }
            return .failure(readClipboardFilesFailed())
        }
        guard (lstatInfo.st_mode & S_IFMT) == S_IFREG else {
            return .failure(invalidClipboardFiles())
        }
        do {
            let values = try normalizedURL.resourceValues(forKeys: [
                .isRegularFileKey,
                .isSymbolicLinkKey,
                .isDirectoryKey,
                .isAliasFileKey,
                .isPackageKey,
                .volumeIsLocalKey,
            ])
            guard values.isRegularFile == true,
                  values.isSymbolicLink != true,
                  values.isDirectory != true,
                  values.isAliasFile != true,
                  values.isPackage != true,
                  values.volumeIsLocal == true else {
                return .failure(invalidClipboardFiles())
            }
        } catch {
            let err = error as NSError
            if err.domain == NSCocoaErrorDomain && err.code == CocoaError.fileReadNoPermission.rawValue ||
               err.domain == NSPOSIXErrorDomain && (err.code == Int(EACCES) || err.code == Int(EPERM)) {
                return .failure(clipboardFilesDenied())
            }
            return .failure(readClipboardFilesFailed())
        }

        let fd = Darwin.openat(parentFD, leaf, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
        guard fd >= 0 else {
            let code = errno
            if code == EACCES || code == EPERM {
                return .failure(clipboardFilesDenied())
            }
            if code == ELOOP || code == EISDIR || code == ENXIO || code == ENOTDIR {
                return .failure(invalidClipboardFiles())
            }
            return .failure(readClipboardFilesFailed())
        }
        defer { Darwin.close(fd) }

        var fstatInfo = stat()
        guard fstat(fd, &fstatInfo) == 0 else {
            return .failure(readClipboardFilesFailed())
        }
        var fsInfo = statfs()
        guard fstatfs(fd, &fsInfo) == 0,
              (fsInfo.f_flags & UInt32(MNT_LOCAL)) != 0 else {
            return .failure(invalidClipboardFiles())
        }
        guard (fstatInfo.st_mode & S_IFMT) == S_IFREG,
              fstatInfo.st_dev == lstatInfo.st_dev,
              fstatInfo.st_ino == lstatInfo.st_ino else {
            return .failure(invalidClipboardFiles())
        }
        guard fstatInfo.st_size > 0, fstatInfo.st_size <= Int64(remaining) else {
            return .failure(invalidClipboardFiles())
        }

        var data = Data()
        data.reserveCapacity(min(Int(fstatInfo.st_size), remaining))
        var buffer = [UInt8](repeating: 0, count: 16 << 10)
        while true {
            let toRead = min(buffer.count, (remaining + 1) - data.count)
            let count = buffer.withUnsafeMutableBytes { raw -> Int in
                Darwin.read(fd, raw.baseAddress!, toRead)
            }
            if count < 0 {
                let code = errno
                if code == EINTR { continue }
                if code == EACCES || code == EPERM {
                    return .failure(clipboardFilesDenied())
                }
                return .failure(readClipboardFilesFailed())
            }
            if count == 0 { break }
            data.append(contentsOf: buffer[0..<count])
            if data.count > remaining {
                return .failure(invalidClipboardFiles())
            }
        }
        guard !data.isEmpty, data.count <= remaining else {
            return .failure(invalidClipboardFiles())
        }

        let name = sanitizeClipboardFilename(leaf, index: index)
        let mediaType = resolveClipboardMediaType(for: normalizedURL)
        return .success(.init(name: name, mediaType: mediaType, data: data))
    }

    static func isUnicodeSpace(_ scalar: Unicode.Scalar) -> Bool {
        switch scalar.value {
        case 0x0009...0x000D, 0x0020, 0x0085, 0x00A0,
             0x1680, 0x2000...0x200A, 0x2028, 0x2029,
             0x202F, 0x205F, 0x3000:
            return true
        default:
            let category = scalar.properties.generalCategory
            return category == .spaceSeparator || category == .lineSeparator || category == .paragraphSeparator
        }
    }

    private static func trimUnicodeSpace(_ value: String) -> String {
        let scalars = value.unicodeScalars
        var start = scalars.startIndex
        var end = scalars.endIndex
        while start < end && isUnicodeSpace(scalars[start]) {
            start = scalars.index(after: start)
        }
        while end > start {
            let prev = scalars.index(before: end)
            if !isUnicodeSpace(scalars[prev]) { break }
            end = prev
        }
        return String(scalars[start..<end])
    }

    static func isValidClipboardFilename(_ name: String) -> Bool {
        guard !name.isEmpty, name.utf8.count <= clipboardMaxFilenameBytes,
              name != ".", name != "..",
              !name.unicodeScalars.allSatisfy(isUnicodeSpace) else {
            return false
        }
        for scalar in name.unicodeScalars {
            if scalar.properties.generalCategory == .control || scalar == "/" || scalar == "\\" || scalar == ":" {
                return false
            }
        }
        return true
    }

    static func isValidMediaType(_ value: String) -> Bool {
        guard !value.isEmpty, value.utf8.count <= clipboardMaxMediaTypeBytes,
              !value.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) else {
            return false
        }
        let scalars = Array(value.unicodeScalars)
        let firstSemi = scalars.firstIndex(of: ";") ?? scalars.count
        let base = trimUnicodeSpace(String(String.UnicodeScalarView(scalars[..<firstSemi])))
        guard isValidBaseMediaType(base) else { return false }
        guard firstSemi < scalars.count else { return true }

        var seenParams: Set<String> = []
        var index = firstSemi
        while index < scalars.count {
            guard scalars[index] == ";" else { return false }
            index += 1
            while index < scalars.count && isUnicodeSpace(scalars[index]) { index += 1 }
            guard index < scalars.count else { return false }
            let nameStart = index
            while index < scalars.count && isMimeTokenScalar(scalars[index]) { index += 1 }
            guard index > nameStart else { return false }
            let paramKey = String(String.UnicodeScalarView(scalars[nameStart..<index])).lowercased()
            guard seenParams.insert(paramKey).inserted else { return false }
            while index < scalars.count && isUnicodeSpace(scalars[index]) { index += 1 }
            guard index < scalars.count, scalars[index] == "=" else { return false }
            index += 1
            while index < scalars.count && isUnicodeSpace(scalars[index]) { index += 1 }
            guard index < scalars.count else { return false }
            if scalars[index] == "\"" {
                index += 1
                var closed = false
                while index < scalars.count {
                    let scalar = scalars[index]
                    index += 1
                    if scalar == "\\" {
                        guard index < scalars.count else { return false }
                        index += 1
                    } else if scalar == "\"" {
                        closed = true
                        break
                    }
                }
                guard closed else { return false }
            } else {
                let valueStart = index
                while index < scalars.count && isMimeTokenScalar(scalars[index]) { index += 1 }
                guard index > valueStart else { return false }
            }
            while index < scalars.count && isUnicodeSpace(scalars[index]) { index += 1 }
        }
        return true
    }

    private static func isValidBaseMediaType(_ base: String) -> Bool {
        let scalars = Array(base.unicodeScalars)
        guard let slash = scalars.firstIndex(of: "/"),
              slash > 0, slash < scalars.count - 1,
              !scalars[(slash + 1)...].contains("/") else {
            return false
        }
        return scalars[..<slash].allSatisfy(isMimeTokenScalar) &&
               scalars[(slash + 1)...].allSatisfy(isMimeTokenScalar)
    }

    private static func isMimeTokenScalar(_ scalar: Unicode.Scalar) -> Bool {
        guard scalar.value > 0x20 && scalar.value < 0x7F else { return false }
        switch scalar {
        case "(", ")", "<", ">", "@", ",", ";", ":", "\\", "\"", "/", "[", "]", "?", "=":
            return false
        default:
            return true
        }
    }

    static func sanitizeClipboardFilename(_ raw: String, index: Int) -> String {
        let fallback = "file-\(index + 1)"
        guard !raw.isEmpty else { return fallback }
        let base: Substring
        if let slash = raw.unicodeScalars.lastIndex(where: { $0 == "/" || $0 == "\\" }) {
            base = Substring(raw.unicodeScalars[raw.unicodeScalars.index(after: slash)...])
        } else {
            base = raw[...]
        }
        var clean = String.UnicodeScalarView()
        for scalar in base.unicodeScalars {
            if scalar.properties.generalCategory == .control { continue }
            clean.append(scalar == ":" ? "_" : scalar)
        }
        let trimmed = trimUnicodeSpace(String(clean))
        guard !trimmed.isEmpty, trimmed != ".", trimmed != ".." else { return fallback }
        let bounded = trimUnicodeSpace(boundFilenameUTF8(trimmed, maxBytes: clipboardMaxFilenameBytes))
        return isValidClipboardFilename(bounded) ? bounded : fallback
    }

    private static func boundFilenameUTF8(_ value: String, maxBytes: Int) -> String {
        if value.utf8.count <= maxBytes { return value }
        var ext = ""
        if let dot = value.lastIndex(of: "."), dot > value.startIndex, value.index(after: dot) < value.endIndex {
            let candidate = String(value[dot...])
            if candidate.utf8.count <= 16 && candidate.utf8.count < maxBytes && !candidate.unicodeScalars.contains(where: isUnicodeSpace) {
                ext = candidate
            }
        }
        let stemSource = ext.isEmpty ? value : String(value[..<value.lastIndex(of: ".")!])
        let stemLimit = maxBytes - ext.utf8.count
        var out = String.UnicodeScalarView()
        var used = 0
        for scalar in stemSource.unicodeScalars {
            let size = scalar.utf8.count
            if used + size > stemLimit { break }
            out.append(scalar)
            used += size
        }
        return String(out) + ext
    }

    private static func resolveClipboardMediaType(for url: URL) -> String {
        let ext = url.pathExtension
        if !ext.isEmpty,
           let candidate = UTType(filenameExtension: ext)?.preferredMIMEType,
           isValidMediaType(candidate) {
            return candidate
        }
        return defaultMediaType
    }

    private static func noClipboardFiles() -> MacServiceOutcome {
        MacServiceOutcome(status: .unsupported, message: "The clipboard contains no files.")
    }

    private static func invalidClipboardFiles() -> MacServiceOutcome {
        MacServiceOutcome(status: .failed, message: "The clipboard files are invalid or exceed the transfer limits.")
    }

    private static func readClipboardFilesFailed() -> MacServiceOutcome {
        MacServiceOutcome(status: .failed, message: "Could not read the clipboard files.")
    }

    private static func clipboardFilesDenied() -> MacServiceOutcome {
        MacServiceOutcome(status: .denied, message: "Access to the clipboard files was denied.")
    }

    private static func decodeStrictBase64(_ value: String, maxDecodedBytes: Int) -> Data? {
        let maxEncoded = ((maxDecodedBytes + 2) / 3) * 4
        guard !value.isEmpty, value.utf8.count <= maxEncoded, value.utf8.count % 4 == 0,
              let decoded = Data(base64Encoded: value),
              !decoded.isEmpty, decoded.count <= maxDecodedBytes,
              decoded.base64EncodedString() == value else { return nil }
        return decoded
    }

    private static func crc32(_ slice: ArraySlice<UInt8>) -> UInt32 {
        var crc: UInt32 = 0xFFFF_FFFF
        for byte in slice {
            crc = crc32Table[Int((crc ^ UInt32(byte)) & 0xFF)] ^ (crc >> 8)
        }
        return crc ^ 0xFFFF_FFFF
    }

    private static func parsePNG(_ data: Data, allowTrailing: Bool) -> Data? {
        guard data.count >= 8, data.count <= clipboardImageLimit else { return nil }
        let bytes = [UInt8](data)
        guard bytes.starts(with: pngSignature) else { return nil }
        func uint32BE(_ index: Int) -> UInt32 {
            (UInt32(bytes[index]) << 24) | (UInt32(bytes[index + 1]) << 16) |
            (UInt32(bytes[index + 2]) << 8) | UInt32(bytes[index + 3])
        }
        var offset = 8
        var width = 0
        var height = 0
        var seenIHDR = false
        var seenIDAT = false
        var seenIEND = false
        while offset < bytes.count {
            guard offset + 12 <= bytes.count else { return nil }
            let length = uint32BE(offset)
            guard length <= 0x7FFF_FFFF else { return nil }
            let lengthInt = Int(length)
            let typeStart = offset + 4
            let dataStart = offset + 8
            let crcStart = dataStart + lengthInt
            guard crcStart + 4 <= bytes.count else { return nil }
            guard crc32(bytes[typeStart..<crcStart]) == uint32BE(crcStart) else { return nil }
            let type = uint32BE(typeStart)
            if !seenIHDR {
                guard type == 0x49484452, lengthInt == 13 else { return nil }
                let w = uint32BE(dataStart)
                let h = uint32BE(dataStart + 4)
                guard w >= 1, h >= 1,
                      w <= UInt32(clipboardImageMaxDimension),
                      h <= UInt32(clipboardImageMaxDimension) else { return nil }
                width = Int(w)
                height = Int(h)
                seenIHDR = true
            } else if type == 0x49484452 {
                return nil
            } else if type == 0x49444154 {
                seenIDAT = true
            } else if type == 0x49454E44 {
                guard lengthInt == 0 else { return nil }
                seenIEND = true
                offset = crcStart + 4
                break
            }
            offset = crcStart + 4
        }
        guard seenIHDR, seenIDAT, seenIEND else { return nil }
        if !allowTrailing && offset != bytes.count { return nil }
        let exact = offset == bytes.count ? data : Data(bytes[0..<offset])
        guard let source = CGImageSourceCreateWithData(exact as CFData, nil),
              CGImageSourceGetType(source) == UTType.png.identifier as CFString,
              CGImageSourceGetCount(source) >= 1,
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              properties[kCGImagePropertyPixelWidth] as? Int == width,
              properties[kCGImagePropertyPixelHeight] as? Int == height,
              let decoded = CGImageSourceCreateImageAtIndex(source, 0, [
                  kCGImageSourceShouldCacheImmediately: true,
              ] as CFDictionary),
              decoded.width == width, decoded.height == height,
              let provider = decoded.dataProvider,
              let pixels = provider.data, CFDataGetLength(pixels) > 0 else { return nil }
        return exact
    }

    // device/links validates the admitted URL. Check the Foundation target
    // as well, since URLComponents can repair invalid input and rewrite hosts.
    private func webURL(_ value: String) -> URL? {
        guard value.utf8.count <= 2048, !value.contains("\\"),
              !value.unicodeScalars.contains(where: { $0.properties.isWhitespace || CharacterSet.controlCharacters.contains($0) }),
              value.range(of: "%(?![a-fA-F0-9]{2})", options: .regularExpression) == nil,
              let parts = URLComponents(string: value), let scheme = parts.scheme?.lowercased(),
              scheme == "http" || scheme == "https", parts.user == nil, parts.password == nil,
              let host = parts.encodedHost, !host.isEmpty, let separator = value.range(of: "://") else { return nil }
        let authority = value[separator.upperBound...].prefix { !"/?#".contains($0) }
        guard authority.hasPrefix(host) else { return nil }
        let suffix = authority.dropFirst(host.count)
        if !suffix.isEmpty {
            guard suffix.first == ":", suffix.dropFirst().utf8.allSatisfy({ (48...57).contains($0) }),
                  let port = parts.port, (1...65535).contains(port) else { return nil }
        }
        return parts.url
    }
}
