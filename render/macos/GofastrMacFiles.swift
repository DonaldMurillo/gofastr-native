import AppKit
import UniformTypeIdentifiers

/// The AppKit subset of nativeui.FileRequest. The renderer only answers the
/// opaque fileId on the reply, never the request definition's id.
enum MacFiles: Decodable {
    struct Pick: Decodable {
        let title: String
        let extensions: [String]?
        let maxBytes: Int64

        func suffixes(upTo limit: Int64) throws -> [String] {
            let suffixes = extensions ?? []
            guard !title.isEmpty, title.utf8.count <= 200, (1...limit).contains(maxBytes),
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

    struct StreamExport: Decodable { let name: String }

    case pick(Pick), export(Export), streamPick(Pick), streamExport(StreamExport), unsupported, invalid

    var isStream: Bool {
        switch self {
        case .streamPick, .streamExport: return true
        default: return false
        }
    }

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
        case .streamPick: self = (try? values.decode(Pick.self, forKey: .streamPick)).map(Self.streamPick) ?? .invalid
        case .streamExport: self = (try? values.decode(StreamExport.self, forKey: .streamExport)).map(Self.streamExport) ?? .invalid
        default: self = .unsupported
        }
    }
}

enum MacFileOutcome: Equatable {
    case picked(name: String, mediaType: String, data: String)
    case imported, saved, cancelled, denied, unsupported, failed

    var isImport: Bool {
        switch self {
        case .picked, .imported: return true
        default: return false
        }
    }

    var wire: [String: Any] {
        switch self {
        case let .picked(name, mediaType, data):
            return ["status": "completed", "file": ["name": name, "mediaType": mediaType, "data": data]]
        case .imported, .saved: return ["status": "completed"]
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
        guard (1...maximumBytes).contains(limit) else { throw Failure.invalid }
        return try withInput(url, suffixes: suffixes, limit: Int64(limit)) { handle, _ in
            var data = Data()
            while data.count <= limit {
                guard let chunk = try handle.read(upToCount: limit + 1 - data.count), !chunk.isEmpty else { break }
                data.append(chunk)
            }
            guard data.count <= limit else { throw Failure.tooLarge }
            return .picked(name: url.lastPathComponent, mediaType: mediaType(of: url), data: data.base64EncodedString())
        }
    }

    static func mediaType(of url: URL) -> String {
        UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
    }

    static func withInput<T>(_ url: URL, suffixes: [String], limit: Int64,
                             coordinator: NSFileCoordinator = NSFileCoordinator(filePresenter: nil),
                             read: (FileHandle, Int64) throws -> T) throws -> T {
        guard url.isFileURL, limit > 0 else { throw Failure.invalid }
        let name = url.lastPathComponent
        guard isLeafName(name), suffixes.isEmpty || suffixes.contains(where: {
            name.lowercased().hasSuffix($0.lowercased())
        }) else { throw Failure.unsupported }

        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let metadata = try url.resourceValues(forKeys: [.isRegularFileKey, .isSymbolicLinkKey, .isAliasFileKey])
        guard metadata.isRegularFile == true, metadata.isSymbolicLink != true, metadata.isAliasFile != true else { throw Failure.unsupported }
        var coordinationError: NSError?
        var result: Result<T, Error>?
        coordinator.coordinate(readingItemAt: url, options: .withoutChanges, error: &coordinationError) { source in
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
                var info = stat()
                guard fstat(descriptor, &info) == 0 else {
                    throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
                }
                guard info.st_mode & S_IFMT == S_IFREG else { throw Failure.unsupported }
                guard info.st_size <= limit else { throw Failure.tooLarge }
                let value = try read(handle, info.st_size)
                try handle.close()
                return value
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
        try withDestination(url) { try data.write(to: $0, options: .atomic) }
    }

    static func withDestination(_ url: URL, coordinator: NSFileCoordinator = NSFileCoordinator(filePresenter: nil),
                                write: (URL) throws -> Void) throws {
        guard url.isFileURL else { throw Failure.invalid }
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        var coordinationError: NSError?
        var result: Result<Void, Error>?
        coordinator.coordinate(writingItemAt: url, options: .forReplacing, error: &coordinationError) { destination in
            result = Result { try write(destination) }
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

final class MacFilePanel {
    typealias Selection = (NSApplication.ModalResponse, URL?) -> Void
    typealias Present = (NSSavePanel, NSWindow, @escaping Selection) -> Void
    typealias ValidateDrop = (URL, [String], Int64) throws -> URL
    private let present: Present
    private let validateDrop: ValidateDrop
    private let worker = DispatchQueue(label: "dev.gofastr.macos.files", qos: .userInitiated)
    private var streamTask: MacFileStreamTask?
    private var panelActive = false

    var isBusy: Bool { streamTask != nil || panelActive }

    init(validateDrop: @escaping ValidateDrop = MacFileDrop.validatedURL,
         present: @escaping Present = { panel, owner, done in
             panel.beginSheetModal(for: owner) { done($0, panel.url) }
         }) {
        self.present = present
        self.validateDrop = validateDrop
    }

    func ownerLost(_ owner: NSWindow) { streamTask?.ownerLost(owner) }

    func cancelAll() { streamTask?.cancelForStop() }

    func streamDropped(_ url: URL, pick: MacFiles.Pick, on owner: NSWindow?, stream: MacFileStream?,
                       done: @escaping (MacFileOutcome) -> Void) {
        guard let owner, owner.attachedSheet == nil, !isBusy else { return done(.failed) }
        guard let stream else { return done(.unsupported) }
        guard let suffixes = try? pick.suffixes(upTo: Int64.max) else { return done(.failed) }
        let task = MacFileStreamTask(stream: stream, owner: owner, worker: worker, title: "Importing File…",
                                     transfer: { [validateDrop] source in
            guard !stream.isCancelled else { throw CocoaError(.userCancelled) }
            let scoped = source.startAccessingSecurityScopedResource()
            defer { if scoped { source.stopAccessingSecurityScopedResource() } }
            let file = try validateDrop(source, suffixes, pick.maxBytes)
            return try stream.read(file, suffixes: suffixes, limit: pick.maxBytes)
        }) { [weak self] outcome in
            self?.streamTask = nil
            done(outcome)
        }
        streamTask = task
        task.start(url)
    }

    func show(_ request: MacFiles, on owner: NSWindow?, stream: MacFileStream? = nil,
              done: @escaping (MacFileOutcome) -> Void) {
        guard let owner, owner.attachedSheet == nil, !isBusy else { return done(.failed) }
        if request.isStream && stream == nil { return done(.unsupported) }
        let panel: NSSavePanel
        let transfer: (URL) throws -> MacFileOutcome
        switch request {
        case .pick(let pick), .streamPick(let pick):
            let limit = request.isStream ? Int64.max : Int64(MacFileAccess.maximumBytes)
            guard let suffixes = try? pick.suffixes(upTo: limit) else { return done(.failed) }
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
            transfer = { url in
                if let stream { return try stream.read(url, suffixes: suffixes, limit: pick.maxBytes) }
                return try MacFileAccess.read(url, suffixes: suffixes, limit: Int(pick.maxBytes))
            }
        case .export(let export):
            guard MacFileAccess.isLeafName(export.name) else { return done(.failed) }
            panel = savePanel(export.name)
            transfer = {
                try MacFileAccess.write(export, to: $0)
                return .saved
            }
        case .streamExport(let export):
            guard MacFileAccess.isLeafName(export.name), let stream else { return done(.failed) }
            panel = savePanel(export.name)
            transfer = { try stream.write(to: $0) }
        case .unsupported: return done(.unsupported)
        case .invalid: return done(.failed)
        }

        if let stream {
            let task = MacFileStreamTask(stream: stream, picker: panel, owner: owner, worker: worker,
                                         title: panel is NSOpenPanel ? "Importing File…" : "Exporting File…",
                                         transfer: transfer) { [weak self] outcome in
                self?.streamTask = nil
                done(outcome)
            }
            streamTask = task
            present(panel, owner, task.selected)
            return
        }

        var answered = false
        panelActive = true
        present(panel, owner) { [weak self, worker] answer, url in
            guard !answered else { return }
            answered = true
            self?.panelActive = false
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

    private func savePanel(_ name: String) -> NSSavePanel {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = name
        panel.canCreateDirectories = true
        return panel
    }
}
