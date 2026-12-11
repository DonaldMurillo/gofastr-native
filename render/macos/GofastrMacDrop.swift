import AppKit

/// The displayed screen and editor revision that admitted an incoming file drop.
struct MacFileDropTarget: Equatable {
    let column: MacColumn
    let instance: String
    let route: String
    let revision: Int
    let actionID: String
    let actionLabel: String
    let extensions: [String]
    let maxBytes: Int64?

    init(column: MacColumn, instance: String, route: String, revision: Int, actionID: String, actionLabel: String,
         extensions: [String] = [], maxBytes: Int64? = nil) {
        self.column = column
        self.instance = instance
        self.route = route
        self.revision = revision
        self.actionID = actionID
        self.actionLabel = actionLabel
        self.extensions = extensions
        self.maxBytes = maxBytes
    }
}

struct MacPendingDrop {
    let target: MacFileDropTarget
    let url: URL
}

/// Resolves whether a screen declares a valid non-commit file drop action.
func macFileDropTarget(for session: MacSession, in column: MacColumn) -> MacFileDropTarget? {
    guard let actionID = session.screen.fileDropAction, !actionID.isEmpty,
          let action = session.screen.actions?.first(where: { $0.id == actionID }),
          action.commit != true else {
        return nil
    }
    return MacFileDropTarget(
        column: column,
        instance: session.instance,
        route: session.screen.route,
        revision: session.revision,
        actionID: action.id,
        actionLabel: action.label
    )
}

func macContractSupportsFileDrop(_ contract: MacContract?, advertised: Bool) -> Bool {
    guard advertised else { return false }
    guard let contract else { return true }
    guard contract.capabilities?["files/v1"] == "available",
          let operations = contract.operations?["files/v1"] else {
        return false
    }
    return operations.contains("stream") && operations.contains("drop")
}

func macShouldDowngradeFileDrop(_ result: Result<MacReply, Error>) -> Bool {
    switch result {
    case .success(let reply):
        guard let code = reply.error?.code else { return false }
        return code == "protocol" || code == "invalid_request"
    case .failure(let error):
        return error.localizedDescription == "nativeui: invalid command"
    }
}

/// Validates a single dragged local regular file without following symlinks.
enum MacFileDrop {
    /// Extracts exactly one local `file://` URL from a dragging pasteboard.
    /// Rejects multi-item drags, non-file URLs, directories, symlinks, Finder
    /// aliases, and special files (pipes, sockets, devices).
    static func singleFileURL(from pasteboard: NSPasteboard, suffixes: [String] = [], maxBytes: Int64? = nil) -> URL? {
        guard let items = pasteboard.pasteboardItems, items.count == 1,
              let raw = items[0].string(forType: .fileURL),
              let parsed = URL(string: raw), parsed.isFileURL else {
            return nil
        }
        let nsURL = parsed as NSURL
        let url: URL
        if nsURL.isFileReferenceURL() {
            guard let pathURL = nsURL.filePathURL else { return nil }
            url = pathURL
        } else {
            url = parsed
        }
        guard url.isFileURL, !url.path.isEmpty else { return nil }
        if let host = url.host, !host.isEmpty, host != "localhost" {
            return nil
        }
        guard (try? validate(url, suffixes: suffixes, maxBytes: maxBytes)) != nil else {
            return nil
        }
        return url
    }

    /// Validates that `url` refers to a local regular file (not a directory,
    /// symlink, Finder alias, package, pipe, socket, or device), satisfies any
    /// declared extension filter, and fits within `maxBytes` when specified.
    static func validate(_ url: URL, suffixes: [String] = [], maxBytes: Int64? = nil) throws {
        guard url.isFileURL, !url.path.isEmpty else { throw MacFileAccess.Failure.invalid }
        if let host = url.host, !host.isEmpty, host != "localhost" {
            throw MacFileAccess.Failure.unsupported
        }
        let name = url.lastPathComponent
        guard MacFileAccess.isLeafName(name) else { throw MacFileAccess.Failure.unsupported }
        if !suffixes.isEmpty {
            let lowered = name.lowercased()
            guard suffixes.contains(where: { lowered.hasSuffix($0.lowercased()) }) else {
                throw MacFileAccess.Failure.unsupported
            }
        }
        if let limit = maxBytes, limit <= 0 {
            throw MacFileAccess.Failure.invalid
        }

        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }

        // lstat inspects the path itself without following symlinks.
        var info = stat()
        guard lstat(url.path, &info) == 0 else {
            let code = errno
            if code == EACCES || code == EPERM {
                throw NSError(domain: NSPOSIXErrorDomain, code: Int(code))
            }
            throw MacFileAccess.Failure.unsupported
        }
        guard (info.st_mode & S_IFMT) == S_IFREG else {
            throw MacFileAccess.Failure.unsupported
        }
        let values = try url.resourceValues(forKeys: [
            .isRegularFileKey, .isSymbolicLinkKey, .isDirectoryKey, .isAliasFileKey, .isPackageKey,
        ])
        guard values.isRegularFile == true,
              values.isSymbolicLink != true,
              values.isDirectory != true,
              values.isAliasFile != true,
              values.isPackage != true else {
            throw MacFileAccess.Failure.unsupported
        }
        if let limit = maxBytes, info.st_size > limit {
            throw MacFileAccess.Failure.tooLarge
        }
    }
}

private final class MacDropHighlightOverlay: NSView {
    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        wantsLayer = true
        isHidden = true
        setAccessibilityElement(false)
        applyColors()
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func hitTest(_ point: NSPoint) -> NSView? { nil }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        applyColors()
    }

    private func applyColors() {
        layer?.borderWidth = 2
        layer?.cornerRadius = 8
        layer?.borderColor = NSColor.controlAccentColor.cgColor
        layer?.backgroundColor = NSColor.controlAccentColor.withAlphaComponent(0.08).cgColor
    }
}

/// Pane container view that accepts single-file drags when its screen opts in.
final class MacFileDropView: NSView {
    var canAcceptDrop: ((NSDraggingInfo) -> Bool)?
    var onPerformDrop: ((NSDraggingInfo) -> Bool)?

    private let highlight = MacDropHighlightOverlay()
    private(set) var isDropHighlighted = false
    private(set) var isDropRegistered = false

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        highlight.translatesAutoresizingMaskIntoConstraints = false
        addSubview(highlight, positioned: .above, relativeTo: nil)
        NSLayoutConstraint.activate([
            highlight.topAnchor.constraint(equalTo: topAnchor, constant: 4),
            highlight.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 4),
            highlight.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -4),
            highlight.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -4),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func didAddSubview(_ subview: NSView) {
        super.didAddSubview(subview)
        if subview !== highlight, highlight.superview === self {
            addSubview(highlight, positioned: .above, relativeTo: nil)
        }
    }

    func setDropEnabled(_ enabled: Bool) {
        if enabled {
            if !isDropRegistered {
                registerForDraggedTypes([.fileURL])
                isDropRegistered = true
            }
        } else {
            clearHighlight()
            if isDropRegistered {
                unregisterDraggedTypes()
                isDropRegistered = false
            }
        }
    }

    func clearHighlight() {
        isDropHighlighted = false
        highlight.isHidden = true
    }

    private func setHighlighted(_ active: Bool) {
        isDropHighlighted = active
        highlight.isHidden = !active
    }

    override func draggingEntered(_ sender: NSDraggingInfo) -> NSDragOperation {
        let accepted = isDropRegistered &&
            sender.draggingSourceOperationMask.contains(.copy) &&
            (canAcceptDrop?(sender) == true)
        setHighlighted(accepted)
        return accepted ? .copy : []
    }

    override func draggingUpdated(_ sender: NSDraggingInfo) -> NSDragOperation {
        let accepted = isDropRegistered &&
            sender.draggingSourceOperationMask.contains(.copy) &&
            (canAcceptDrop?(sender) == true)
        setHighlighted(accepted)
        return accepted ? .copy : []
    }

    override func draggingExited(_ sender: NSDraggingInfo?) {
        clearHighlight()
    }

    override func draggingEnded(_ sender: NSDraggingInfo) {
        clearHighlight()
    }

    override func prepareForDragOperation(_ sender: NSDraggingInfo) -> Bool {
        let accepted = isDropRegistered &&
            sender.draggingSourceOperationMask.contains(.copy) &&
            (canAcceptDrop?(sender) == true)
        if !accepted { clearHighlight() }
        return accepted
    }

    override func performDragOperation(_ sender: NSDraggingInfo) -> Bool {
        clearHighlight()
        guard isDropRegistered, sender.draggingSourceOperationMask.contains(.copy) else { return false }
        return onPerformDrop?(sender) == true
    }
}
