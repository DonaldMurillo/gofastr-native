import AppKit

struct MacShareFile: Decodable {
    let name: String?
    let mediaType: String?
    let data: String?
}

struct MacSharePayload {
    struct File {
        let name: String
        let mediaType: String
        let data: Data
    }

    let title: String?
    let text: String?
    let files: [File]
}

struct MacShareRequest: Decodable {
    static let maxFiles = 4
    static let maxTitleBytes = 200
    static let maxTextBytes = 64 << 10
    static let maxBytes = 1 << 20
    static let maxBase64Bytes = ((maxBytes + 2) / 3) * 4
    static let maxNameBytes = 200
    static let maxMediaTypeBytes = 128

    let title: String?
    let text: String?
    let files: [MacShareFile]?
    let hasMalformedFiles: Bool

    private enum CodingKeys: String, CodingKey { case title, text, files }

    init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        title = try fields.decodeIfPresent(String.self, forKey: .title)
        text = try fields.decodeIfPresent(String.self, forKey: .text)
        if fields.contains(.files), try !fields.decodeNil(forKey: .files) {
            do {
                files = try fields.decode([MacShareFile].self, forKey: .files)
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

    var hasAttachments: Bool {
        hasMalformedFiles || !(files?.isEmpty ?? true)
    }

    func validated() -> MacSharePayload? {
        guard !hasMalformedFiles else { return nil }
        let validTitle: String?
        if let title, !title.isEmpty {
            guard title.utf8.count <= Self.maxTitleBytes,
                  !title.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) else { return nil }
            validTitle = title
        } else {
            validTitle = nil
        }

        let validText: String?
        if let text, !text.isEmpty {
            guard text.utf8.count <= Self.maxTextBytes, !text.utf8.contains(0) else { return nil }
            validText = text
        } else {
            validText = nil
        }

        let rawFiles = files ?? []
        guard rawFiles.count <= Self.maxFiles else { return nil }
        guard validText != nil || !rawFiles.isEmpty else { return nil }

        var validFiles: [MacSharePayload.File] = []
        validFiles.reserveCapacity(rawFiles.count)
        var totalBytes = 0
        for file in rawFiles {
            guard let name = file.name, Self.validFilename(name),
                  let mediaType = file.mediaType, Self.validMediaType(mediaType),
                  let encoded = file.data, encoded.utf8.count <= Self.maxBase64Bytes,
                  let decoded = Data(base64Encoded: encoded), decoded.count <= Self.maxBytes else { return nil }
            totalBytes += decoded.count
            guard totalBytes <= Self.maxBytes else { return nil }
            validFiles.append(.init(name: name, mediaType: mediaType, data: decoded))
        }
        return MacSharePayload(title: validTitle, text: validText, files: validFiles)
    }

    static func validFilename(_ name: String) -> Bool {
        guard !name.isEmpty, name.utf8.count <= maxNameBytes, name != ".", name != "..",
              name.utf8.first != 0x20, name.utf8.last != 0x20, name.utf8.last != 0x2E else { return false }
        let forbidden: Set<Unicode.Scalar> = ["/", "\\", "<", ">", ":", "\"", "|", "?", "*"]
        if name.unicodeScalars.contains(where: { $0.properties.generalCategory == .control || forbidden.contains($0) }) {
            return false
        }
        let stem = name.split(separator: ".", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? name
        var trimmed = stem
        while trimmed.utf8.last == 0x20 { trimmed.removeLast() }
        let upper = trimmed.uppercased()
        switch upper {
        case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
            return false
        default:
            break
        }
        if upper.hasPrefix("COM") || upper.hasPrefix("LPT") {
            let suffix = String(upper.dropFirst(3))
            if ["1", "2", "3", "4", "5", "6", "7", "8", "9", "\u{00B9}", "\u{00B2}", "\u{00B3}"].contains(suffix) {
                return false
            }
        }
        return true
    }

    static func validMediaType(_ value: String) -> Bool {
        guard !value.isEmpty, value.utf8.count <= maxMediaTypeBytes,
              !value.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) else { return false }
        let bytes = Array(value.utf8)
        let firstSemi = bytes.firstIndex(of: 0x3B) ?? bytes.endIndex
        let base = trimASCIIWhitespace(bytes[..<firstSemi])
        guard let slash = base.firstIndex(of: 0x2F) else { return false }
        guard isMediaToken(base[..<slash]), isMediaToken(base[base.index(after: slash)...]) else { return false }
        guard firstSemi < bytes.endIndex else { return true }
        var seenParams: Set<String> = []
        var index = bytes.index(after: firstSemi)
        while index < bytes.endIndex {
            while index < bytes.endIndex && isASCIIWhitespace(bytes[index]) { index += 1 }
            if index == bytes.endIndex { break }
            let attrStart = index
            while index < bytes.endIndex && bytes[index] != 0x3D { index += 1 }
            let attrSlice = bytes[attrStart..<index]
            guard index < bytes.endIndex, isMediaToken(attrSlice) else { return false }
            let attrKey = String(decoding: attrSlice, as: UTF8.self).lowercased()
            guard seenParams.insert(attrKey).inserted else { return false }
            index += 1 // skip '='
            guard index < bytes.endIndex else { return false }
            if bytes[index] == 0x22 {
                index += 1
                var closed = false
                while index < bytes.endIndex {
                    let byte = bytes[index]
                    if byte == 0x5C {
                        index += 1
                        guard index < bytes.endIndex else { return false }
                        let escaped = bytes[index]
                        guard (escaped >= 0x20 && escaped < 0x7F) || escaped == 0x09 else { return false }
                        index += 1
                    } else if byte == 0x22 {
                        index += 1
                        closed = true
                        break
                    } else {
                        guard (byte >= 0x20 && byte != 0x7F) || byte == 0x09 else { return false }
                        index += 1
                    }
                }
                guard closed else { return false }
                while index < bytes.endIndex && isASCIIWhitespace(bytes[index]) { index += 1 }
                if index < bytes.endIndex {
                    guard bytes[index] == 0x3B else { return false }
                    index += 1
                }
            } else {
                let valStart = index
                while index < bytes.endIndex && bytes[index] != 0x3B { index += 1 }
                let valSlice = trimASCIIWhitespace(bytes[valStart..<index])
                guard isMediaToken(valSlice) else { return false }
                if index < bytes.endIndex { index += 1 }
            }
        }
        return true
    }

    private static func isASCIIWhitespace(_ byte: UInt8) -> Bool {
        byte == 0x20 || byte == 0x09
    }

    private static func trimASCIIWhitespace(_ slice: ArraySlice<UInt8>) -> ArraySlice<UInt8> {
        var start = slice.startIndex
        var end = slice.endIndex
        while start < end && isASCIIWhitespace(slice[start]) { start += 1 }
        while end > start && isASCIIWhitespace(slice[end - 1]) { end -= 1 }
        return slice[start..<end]
    }

    private static func isMediaToken(_ slice: ArraySlice<UInt8>) -> Bool {
        guard !slice.isEmpty else { return false }
        let tspecials: Set<UInt8> = Set("()<>@,;:\\\"/[]?=".utf8)
        return slice.allSatisfy { $0 > 0x20 && $0 < 0x7F && !tspecials.contains($0) }
    }
}

/// One native chooser for the foreground pane. Retain its weak AppKit
/// delegates and any private staged files until a result, owner loss, or
/// the deadline.
final class MacShare {
    typealias Present = (NSSharingServicePicker, [Any], NSView) -> Void

    private static let defaultStagingRoot = FileManager.default.temporaryDirectory
        .appendingPathComponent("gofastr-native-share", isDirectory: true)

    private let timeout: TimeInterval
    private let stagingRoot: URL
    private let present: Present
    private var task: MacShareTask?

    init(
        timeout: TimeInterval = 30,
        stagingRoot: URL = MacShare.defaultStagingRoot,
        present: @escaping Present = { picker, _, anchor in
            let bounds = anchor.visibleRect
            let rect = NSRect(x: bounds.midX, y: anchor.isFlipped ? bounds.minY : bounds.maxY, width: 1, height: 1)
            picker.show(relativeTo: rect, of: anchor, preferredEdge: anchor.isFlipped ? .maxY : .minY)
        }
    ) {
        self.timeout = timeout
        self.stagingRoot = stagingRoot
        self.present = present
    }

    func show(_ request: MacShareRequest, on anchor: NSView, done: @escaping (MacServiceOutcome) -> Void) {
        guard let owner = anchor.window, owner.isVisible, !anchor.isHiddenOrHasHiddenAncestor,
              !anchor.visibleRect.isEmpty else { return done(.ownerLost) }
        guard task == nil, let payload = request.validated() else {
            let message = request.hasAttachments
                ? "Could not open the file sharing chooser."
                : "Could not open the text sharing chooser."
            return done(.init(status: .failed, message: message))
        }
        var items: [Any] = []
        if let text = payload.text { items.append(text as NSString) }
        let stagedDirectory: URL?
        if !payload.files.isEmpty {
            do {
                let staged = try stageFiles(payload.files)
                stagedDirectory = staged.directory
                items.append(contentsOf: staged.urls)
            } catch {
                return done(.init(status: .failed, message: "Could not prepare the files for sharing."))
            }
        } else {
            stagedDirectory = nil
        }
        let task = MacShareTask(
            items: items,
            title: payload.title,
            hasFiles: !payload.files.isEmpty,
            stagedDirectory: stagedDirectory,
            owner: owner
        ) { [weak self] outcome in
            self?.task = nil
            done(outcome)
        }
        self.task = task
        task.show(on: anchor, timeout: timeout, present: present)
    }

    func ownerLost(_ owner: NSWindow) {
        guard let task, task.owner === owner else { return }
        task.finish(.ownerLost, closePicker: true)
    }

    private func stageFiles(_ files: [MacSharePayload.File]) throws -> (directory: URL, urls: [URL]) {
        let fm = FileManager.default
        var rootInfo = stat()
        if lstat(stagingRoot.path, &rootInfo) == 0 {
            guard (rootInfo.st_mode & S_IFMT) == S_IFDIR else {
                throw MacFailure(message: "Share staging root is not a directory.")
            }
        } else {
            try fm.createDirectory(at: stagingRoot, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        }
        try fm.setAttributes([.posixPermissions: 0o700], ofItemAtPath: stagingRoot.path)
        let directory = stagingRoot.appendingPathComponent("share-\(UUID().uuidString)", isDirectory: true)
        try fm.createDirectory(at: directory, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        do {
            var urls: [URL] = []
            urls.reserveCapacity(files.count)
            for (index, file) in files.enumerated() {
                // Isolate each document in its own directory so duplicate or
                // case-equivalent filenames preserve their original spelling.
                let slot = directory.appendingPathComponent("\(index)", isDirectory: true)
                try fm.createDirectory(at: slot, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
                let target = slot.appendingPathComponent(file.name, isDirectory: false)
                guard target.standardizedFileURL.deletingLastPathComponent() == slot.standardizedFileURL,
                      target.lastPathComponent == file.name else {
                    throw MacFailure(message: "Invalid share filename.")
                }
                try writePrivateFile(file.data, to: target)
                urls.append(target)
            }
            return (directory, urls)
        } catch {
            try? fm.removeItem(at: directory)
            throw error
        }
    }

    private func writePrivateFile(_ data: Data, to url: URL) throws {
        let fd = Darwin.open(url.path, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0o600)
        guard fd >= 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        let handle = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
        guard fchmod(fd, 0o600) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        if !data.isEmpty {
            try handle.write(contentsOf: data)
        }
        try handle.close()
    }
}

private final class MacShareTask: NSObject, NSSharingServicePickerDelegate, NSSharingServiceDelegate {
    weak var owner: NSWindow?
    private let picker: NSSharingServicePicker
    private let items: [Any]
    private let title: String?
    private let hasFiles: Bool
    private var stagedDirectory: URL?
    private var service: NSSharingService?
    private var deadline: Timer?
    private var done: ((MacServiceOutcome) -> Void)?

    init(
        items: [Any],
        title: String?,
        hasFiles: Bool,
        stagedDirectory: URL?,
        owner: NSWindow,
        done: @escaping (MacServiceOutcome) -> Void
    ) {
        self.items = items
        picker = NSSharingServicePicker(items: items)
        self.title = title
        self.hasFiles = hasFiles
        self.stagedDirectory = stagedDirectory
        self.owner = owner
        self.done = done
        super.init()
    }

    deinit {
        cleanupStagedFiles()
    }

    func show(on anchor: NSView, timeout: TimeInterval, present: MacShare.Present) {
        picker.delegate = self
        let deadline = Timer(timeInterval: timeout, repeats: false) { [weak self] _ in
            self?.finish(.init(status: .failed, message: "The share handoff could not be confirmed."), closePicker: true)
        }
        self.deadline = deadline
        RunLoop.main.add(deadline, forMode: .common)
        present(picker, items, anchor)
    }

    func finish(_ outcome: MacServiceOutcome, closePicker: Bool = false) {
        guard let done else { return }
        self.done = nil
        deadline?.invalidate()
        deadline = nil
        picker.delegate = nil
        if service?.delegate === self { service?.delegate = nil }
        // AppKit can call didChoose while closing the picker.
        if closePicker { picker.close() }
        cleanupStagedFiles()
        done(outcome)
    }

    private func cleanupStagedFiles() {
        guard let directory = stagedDirectory else { return }
        stagedDirectory = nil
        try? FileManager.default.removeItem(at: directory)
    }

    func sharingServicePicker(_ picker: NSSharingServicePicker, delegateFor sharingService: NSSharingService) -> NSSharingServiceDelegate? {
        guard done != nil, picker === self.picker, service == nil || service === sharingService else { return nil }
        service = sharingService
        return self
    }

    func sharingServicePicker(_ picker: NSSharingServicePicker, didChoose service: NSSharingService?) {
        guard done != nil, picker === self.picker else { return }
        if let service, self.service == nil {
            self.service = service
        } else if service == nil, self.service == nil {
            finish(.init(status: .cancelled, message: "Sharing cancelled."))
        }
    }

    func sharingService(_ sharingService: NSSharingService, willShareItems items: [Any]) {
        guard done != nil, service === sharingService, let title, !title.isEmpty else { return }
        sharingService.subject = title
    }

    func sharingService(_ sharingService: NSSharingService, sourceWindowForShareItems items: [Any],
                        sharingContentScope: UnsafeMutablePointer<NSSharingService.SharingContentScope>) -> NSWindow? {
        done != nil && service === sharingService ? owner : nil
    }

    func sharingService(_ sharingService: NSSharingService, didShareItems items: [Any]) {
        guard service === sharingService else { return }
        let message = hasFiles ? "Files handed to the sharing service." : "Text handed to the sharing service."
        finish(.init(status: .completed, message: message))
    }

    func sharingService(_ sharingService: NSSharingService, didFailToShareItems items: [Any], error: Error) {
        guard service === sharingService else { return }
        let reported = error as NSError
        if reported.domain == NSCocoaErrorDomain, reported.code == NSUserCancelledError {
            finish(.init(status: .cancelled, message: "Sharing cancelled."))
        } else {
            let message = hasFiles
                ? "The sharing service could not accept the files."
                : "The sharing service could not accept the text."
            finish(.init(status: .failed, message: message))
        }
    }
}
