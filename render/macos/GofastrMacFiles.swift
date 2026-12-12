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

    struct MultiPick: Decodable {
        static let maxPickedFiles = 32
        let title: String
        let extensions: [String]?
        let maxFiles: Int
        let maxBytes: Int64
        let maxTotalBytes: Int64

        func suffixes() throws -> [String] {
            guard (1...Self.maxPickedFiles).contains(maxFiles), maxBytes > 0, maxTotalBytes > 0 else {
                throw MacFileAccess.Failure.invalid
            }
            return try Pick(title: title, extensions: extensions, maxBytes: maxBytes).suffixes(upTo: Int64.max)
        }
    }

    struct Export: Decodable {
        let name: String
        let data: String
    }

    struct StreamExport: Decodable { let name: String }

    case pick(Pick), export(Export), streamPick(Pick), multiPick(MultiPick), streamExport(StreamExport), unsupported, invalid

    var isStream: Bool {
        switch self {
        case .streamPick, .multiPick, .streamExport: return true
        default: return false
        }
    }

    private enum CodingKeys: String, CodingKey {
        case pick, export, photo, `extension`, streamPick, multiPick, streamExport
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
        case .multiPick: self = (try? values.decode(MultiPick.self, forKey: .multiPick)).map(Self.multiPick) ?? .invalid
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
        guard url.isFileURL, limit >= 0 else { throw Failure.invalid }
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
                guard info.st_size >= 0, info.st_size <= limit else { throw Failure.tooLarge }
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
    typealias MultiSelection = (NSApplication.ModalResponse, [URL]) -> Void
    typealias Present = (NSSavePanel, NSWindow, @escaping Selection) -> Void
    typealias ValidateDrop = (URL, [String], Int64) throws -> URL
    private let validateDrop: ValidateDrop
    typealias PresentMultiple = (NSSavePanel, NSWindow, @escaping MultiSelection) -> Void
    private let present: PresentMultiple
    private let worker = DispatchQueue(label: "dev.gofastr.macos.files", qos: .userInitiated)
    private var streamTask: MacFileStreamTask?
    private var settling: MacFileSettlement?

    private var panelActive = false
    var isBusy: Bool { streamTask != nil || settling != nil || panelActive }

    init(validateDrop: @escaping ValidateDrop = MacFileDrop.validatedURL,
         presentMultiple: @escaping PresentMultiple = { panel, owner, done in
        panel.beginSheetModal(for: owner) { response in
            if let picker = panel as? NSOpenPanel, picker.allowsMultipleSelection {
                done(response, picker.urls)
            } else {
                done(response, panel.url.map { [$0] } ?? [])
            }
        }
    }) {
        self.present = presentMultiple
        self.validateDrop = validateDrop
    }

    convenience init(present: @escaping Present) {
        self.init(presentMultiple: { panel, owner, done in
            present(panel, owner) { response, url in
                done(response, url.map { [$0] } ?? [])
            }
        })
    }

    func ownerLost(_ owner: NSWindow) {
        streamTask?.ownerLost(owner)
        settling?.ownerLost(owner)
    }

    func endSettlement(for stream: MacFileStream) {
        guard settling?.stream === stream else { return }
        settling?.end()
        settling = nil
    }

    func cancelAll() {
        streamTask?.cancelForStop()
        settling?.end()
        settling = nil
    }

    func streamDropped(_ url: URL, pick: MacFiles.Pick, on owner: NSWindow?, stream: MacFileStream?,
                       done: @escaping (MacFileOutcome) -> Void) {
        guard let owner, owner.attachedSheet == nil, !isBusy else { return done(.failed) }
        guard let stream else { return done(.unsupported) }
        guard let suffixes = try? pick.suffixes(upTo: Int64.max) else { return done(.failed) }
        let task = MacFileStreamTask(stream: stream, owner: owner, worker: worker, title: "Importing File…",
                                     transfer: { [validateDrop] urls in
            guard urls.count == 1, let source = urls.first else { return .failed }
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
              onEndSheet: (() -> Void)? = nil, done: @escaping (MacFileOutcome) -> Void) {
        guard let owner, owner.attachedSheet == nil, !isBusy else { return done(.failed) }
        if request.isStream && stream == nil { return done(.unsupported) }
        let panel: NSSavePanel
        let transfer: ([URL]) throws -> MacFileOutcome
        let maxSelection: Int
        let copyTitle: String
        switch request {
        case .pick(let pick), .streamPick(let pick):
            let limit = request.isStream ? Int64.max : Int64(MacFileAccess.maximumBytes)
            guard let suffixes = try? pick.suffixes(upTo: limit) else { return done(.failed) }
            let types = suffixes.compactMap { UTType(filenameExtension: String($0.dropFirst())) }
            guard types.count == suffixes.count else { return done(.unsupported) }
            panel = openPanel(title: pick.title, types: types, multiple: false)
            maxSelection = 1
            copyTitle = "Importing File…"
            transfer = { urls in
                guard urls.count == 1 else { throw MacFileAccess.Failure.invalid }
                if let stream { return try stream.read(urls[0], suffixes: suffixes, limit: pick.maxBytes) }
                return try MacFileAccess.read(urls[0], suffixes: suffixes, limit: Int(pick.maxBytes))
            }
        case .multiPick(let pick):
            guard let stream, let suffixes = try? pick.suffixes() else { return done(.failed) }
            let types = suffixes.compactMap { UTType(filenameExtension: String($0.dropFirst())) }
            guard types.count == suffixes.count else { return done(.unsupported) }
            panel = openPanel(title: pick.title, types: types, multiple: true)
            maxSelection = pick.maxFiles
            copyTitle = "Importing Files…"
            transfer = { urls in
                try stream.readMultiple(urls, suffixes: suffixes, maxFiles: pick.maxFiles,
                                        maxBytes: pick.maxBytes, maxTotalBytes: pick.maxTotalBytes)
            }
        case .export(let export):
            guard MacFileAccess.isLeafName(export.name) else { return done(.failed) }
            panel = savePanel(export.name)
            maxSelection = 1
            copyTitle = "Exporting File…"
            transfer = { urls in
                guard urls.count == 1 else { throw MacFileAccess.Failure.invalid }
                try MacFileAccess.write(export, to: urls[0])
                return .saved
            }
        case .streamExport(let export):
            guard MacFileAccess.isLeafName(export.name), let stream else { return done(.failed) }
            panel = savePanel(export.name)
            maxSelection = 1
            copyTitle = "Exporting File…"
            transfer = { urls in
                guard urls.count == 1 else { throw MacFileAccess.Failure.invalid }
                return try stream.write(to: urls[0])
            }
        case .unsupported: return done(.unsupported)
        case .invalid: return done(.failed)
        }

        if let stream {
            let task = MacFileStreamTask(stream: stream, picker: panel, owner: owner, worker: worker,
                                         title: copyTitle, maxSelection: maxSelection,
                                         onEndSheet: onEndSheet, transfer: transfer) { [weak self, weak owner] outcome in
                self?.streamTask = nil
                if outcome == .imported {
                    guard let owner else {
                        stream.discard()
                        return done(.cancelled)
                    }
                    self?.settling = MacFileSettlement(stream: stream, owner: owner)
                } else {
                    stream.discard()
                }
                done(outcome)
            }
            streamTask = task
            present(panel, owner, task.selected)
            return
        }

        var answered = false
        panelActive = true
        present(panel, owner) { [weak self, worker] answer, urls in
            guard !answered else { return }
            answered = true
            self?.panelActive = false
            guard answer == .OK else { return done(.cancelled) }
            guard urls.count == 1 else { return done(.failed) }
            worker.async {
                let outcome: MacFileOutcome
                do { outcome = try transfer(urls) }
                catch { outcome = MacFileAccess.outcome(for: error) }
                DispatchQueue.main.async { done(outcome) }
            }
        }
    }

    private func openPanel(title: String, types: [UTType], multiple: Bool) -> NSOpenPanel {
        let picker = NSOpenPanel()
        picker.title = title
        picker.canChooseFiles = true
        picker.canChooseDirectories = false
        picker.allowsMultipleSelection = multiple
        picker.resolvesAliases = false
        picker.allowedContentTypes = types
        return picker
    }

    private func savePanel(_ name: String) -> NSSavePanel {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = name
        panel.canCreateDirectories = true
        return panel
    }
}
