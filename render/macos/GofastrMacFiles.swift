import AppKit
import UniformTypeIdentifiers

/// The AppKit subset of nativeui.FileRequest. The renderer only answers the
/// opaque fileId on the reply, never the request definition's id.
enum MacFiles: Decodable {
    struct Pick: Decodable {
        let title: String
        let extensions: [String]?
        let maxBytes: Int

        func suffixes() throws -> [String] {
            let suffixes = extensions ?? []
            guard !title.isEmpty, title.utf8.count <= 200, (1...MacFileAccess.maximumBytes).contains(maxBytes),
                  suffixes.count <= 16, suffixes.allSatisfy({ suffix in
                      suffix.hasPrefix(".") && (2...16).contains(suffix.utf8.count) &&
                          suffix.dropFirst().unicodeScalars.allSatisfy {
                              !CharacterSet.controlCharacters.contains($0) && !"./\\,; ".unicodeScalars.contains($0)
                          }
                  }) else { throw MacFileAccess.Failure.invalid }
            return suffixes
        }
    }

    struct Export: Decodable {
        let name: String
        let data: String
    }

    case pick(Pick), export(Export), unsupported, invalid

    private enum CodingKeys: String, CodingKey {
        case pick, export, photo, `extension`, streamPick, streamExport
    }

    init(from decoder: Decoder) throws {
        guard let values = try? decoder.container(keyedBy: CodingKeys.self),
              values.allKeys.count == 1 else {
            self = .invalid
            return
        }
        switch values.allKeys[0] {
        case .pick: self = (try? values.decode(Pick.self, forKey: .pick)).map(Self.pick) ?? .invalid
        case .export: self = (try? values.decode(Export.self, forKey: .export)).map(Self.export) ?? .invalid
        default: self = .unsupported
        }
    }
}

enum MacFileOutcome: Equatable {
    case picked(name: String, mediaType: String, data: String)
    case saved, cancelled, denied, unsupported, failed

    var wire: [String: Any] {
        switch self {
        case let .picked(name, mediaType, data):
            return ["status": "completed", "file": ["name": name, "mediaType": mediaType, "data": data]]
        case .saved: return ["status": "completed"]
        case .cancelled: return ["status": "cancelled"]
        case .denied: return ["status": "denied"]
        case .unsupported: return ["status": "unsupported"]
        case .failed: return ["status": "failed"]
        }
    }
}

enum MacFileAccess {
    static let maximumBytes = 1 << 20
    enum Failure: Error { case invalid, unsupported, tooLarge }

    static func isLeafName(_ name: String) -> Bool {
        !name.isEmpty && name.utf8.count <= 200 && name != "." && name != ".." &&
            name.unicodeScalars.allSatisfy { !CharacterSet.controlCharacters.contains($0) && $0 != "/" && $0 != "\\" }
    }

    static func read(_ url: URL, suffixes: [String], limit: Int) throws -> MacFileOutcome {
        guard url.isFileURL, (1...maximumBytes).contains(limit) else { throw Failure.invalid }
        let name = url.lastPathComponent
        guard isLeafName(name), suffixes.isEmpty || suffixes.contains(where: {
            name.lowercased().hasSuffix($0.lowercased())
        }) else { throw Failure.unsupported }

        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let metadata = try url.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey])
        guard metadata.isRegularFile == true, metadata.isSymbolicLink != true else { throw Failure.unsupported }
        var coordinationError: NSError?
        var result: Result<MacFileOutcome, Error>?
        NSFileCoordinator(filePresenter: nil).coordinate(readingItemAt: url, options: .withoutChanges, error: &coordinationError) { source in
            result = Result {
                // Inspect the opened object. A substituted symlink or FIFO
                // must neither disclose another file nor block the worker.
                let descriptor = Darwin.open(source.path, O_RDONLY | O_NOFOLLOW | O_NONBLOCK)
                guard descriptor >= 0 else {
                    let code = errno
                    if code == ELOOP { throw Failure.unsupported }
                    throw NSError(domain: NSPOSIXErrorDomain, code: Int(code))
                }
                let handle = FileHandle(fileDescriptor: descriptor, closeOnDealloc: true)
                defer { try? handle.close() }
                var info = stat()
                guard fstat(descriptor, &info) == 0 else {
                    throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
                }
                guard info.st_mode & S_IFMT == S_IFREG else { throw Failure.unsupported }
                guard info.st_size <= limit else { throw Failure.tooLarge }
                var data = Data()
                while data.count <= limit {
                    guard let chunk = try handle.read(upToCount: limit + 1 - data.count), !chunk.isEmpty else { break }
                    data.append(chunk)
                }
                guard data.count <= limit else { throw Failure.tooLarge }
                let mediaType = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
                return .picked(name: name, mediaType: mediaType, data: data.base64EncodedString())
            }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw Failure.invalid }
        return try result.get()
    }

    static func write(_ export: MacFiles.Export, to url: URL) throws {
        guard url.isFileURL, isLeafName(export.name) else { throw Failure.invalid }
        guard export.data.utf8.count <= ((maximumBytes + 2) / 3) * 4,
              let data = Data(base64Encoded: export.data), data.count <= maximumBytes else { throw Failure.tooLarge }
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        var coordinationError: NSError?
        var result: Result<Void, Error>?
        NSFileCoordinator(filePresenter: nil).coordinate(writingItemAt: url, options: .forReplacing, error: &coordinationError) { destination in
            result = Result { try data.write(to: destination, options: .atomic) }
        }
        if let coordinationError { throw coordinationError }
        guard let result else { throw Failure.invalid }
        try result.get()
    }

    static func outcome(for error: Error) -> MacFileOutcome {
        if case Failure.unsupported = error { return .unsupported }
        var cause = error as NSError
        for _ in 0..<8 {
            if cause.domain == NSCocoaErrorDomain {
                switch cause.code {
                case CocoaError.userCancelled.rawValue: return .cancelled
                case CocoaError.fileReadNoPermission.rawValue, CocoaError.fileWriteNoPermission.rawValue: return .denied
                default: break
                }
            }
            if cause.domain == NSPOSIXErrorDomain && [Int(EACCES), Int(EPERM)].contains(cause.code) { return .denied }
            guard let underlying = cause.userInfo[NSUnderlyingErrorKey] as? NSError else { break }
            cause = underlying
        }
        return .failed
    }
}

struct MacFilePanel {
    typealias Selection = (NSApplication.ModalResponse, URL?) -> Void
    typealias Present = (NSSavePanel, NSWindow, @escaping Selection) -> Void
    private let present: Present
    private let worker = DispatchQueue(label: "dev.gofastr.macos.files", qos: .userInitiated)

    init(present: @escaping Present = { panel, owner, done in
        panel.beginSheetModal(for: owner) { done($0, panel.url) }
    }) {
        self.present = present
    }

    func show(_ request: MacFiles, on owner: NSWindow?, done: @escaping (MacFileOutcome) -> Void) {
        guard let owner, owner.attachedSheet == nil else { return done(.failed) }
        let panel: NSSavePanel
        let transfer: (URL) throws -> MacFileOutcome
        switch request {
        case .pick(let pick):
            guard let suffixes = try? pick.suffixes() else { return done(.failed) }
            let types = suffixes.compactMap { UTType(filenameExtension: String($0.dropFirst())) }
            guard types.count == suffixes.count else { return done(.unsupported) }
            let picker = NSOpenPanel()
            picker.title = pick.title
            picker.canChooseFiles = true
            picker.canChooseDirectories = false
            picker.allowsMultipleSelection = false
            picker.resolvesAliases = false
            picker.allowedContentTypes = types
            panel = picker
            transfer = { try MacFileAccess.read($0, suffixes: suffixes, limit: pick.maxBytes) }
        case .export(let export):
            guard MacFileAccess.isLeafName(export.name) else { return done(.failed) }
            panel = NSSavePanel()
            panel.nameFieldStringValue = export.name
            panel.canCreateDirectories = true
            transfer = {
                try MacFileAccess.write(export, to: $0)
                return .saved
            }
        case .unsupported: return done(.unsupported)
        case .invalid: return done(.failed)
        }

        var answered = false
        present(panel, owner) { answer, url in
            guard !answered else { return }
            answered = true
            guard answer == .OK else { return done(.cancelled) }
            guard let url else { return done(.failed) }
            worker.async {
                let outcome: MacFileOutcome
                do { outcome = try transfer(url) }
                catch { outcome = MacFileAccess.outcome(for: error) }
                DispatchQueue.main.async { done(outcome) }
            }
        }
    }
}
