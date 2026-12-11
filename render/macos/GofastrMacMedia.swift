import AppKit
import ImageIO
import UniformTypeIdentifiers

struct MacAttachment: Decodable {
    let id: String
    let name: String
    let mediaType: String
    let size: Int
    let destination: String
    let detail: String?
    let icon: String?

    // Audio and other original file bytes are intentionally not decoded.
    var valid: Bool {
        !id.isEmpty && id.utf8.count <= 128 &&
            (1...200).contains(name.utf8.count) && name != "." && name != ".." &&
            name.unicodeScalars.allSatisfy { $0.properties.generalCategory != .control && $0 != "/" && $0 != "\\" } &&
            (0...MacFileAccess.maximumBytes).contains(size) && mediaType.utf8.count <= 128
    }

    var metadata: String {
        if let detail, detail.utf8.count <= 128 { return detail }
        return ByteCountFormatter.string(fromByteCount: Int64(size), countStyle: .binary)
    }
}

struct MacFilePreview: Decodable {
    let file: MacAttachment
    let caption: String?
    let previewTitle: String?
    let text: String?
    let pdf: MacPDFDocument?

    var plainText: String? {
        guard let text, !text.isEmpty, text.utf8.count <= 16 * 1024,
              !text.utf8.contains(0) else { return nil }
        return text
    }
}

struct MacImagePreview: Decodable {
    let alt: String
    let data: String
    let width: Int
    let height: Int
    let destination: String?

    func image(thumbnail: Bool) -> NSImage? {
        let limit = 128 * 1024
        guard !alt.isEmpty, (1...1024).contains(width), (1...1024).contains(height),
              data.utf8.count <= ((limit + 2) / 3) * 4,
              let bytes = Data(base64Encoded: data), bytes.count <= limit,
              let source = CGImageSourceCreateWithData(bytes as CFData, nil),
              CGImageSourceGetType(source) == UTType.jpeg.identifier as CFString,
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
              properties[kCGImagePropertyPixelWidth] as? Int == width,
              properties[kCGImagePropertyPixelHeight] as? Int == height,
              let decoded = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                  kCGImageSourceCreateThumbnailFromImageAlways: true,
                  kCGImageSourceThumbnailMaxPixelSize: thumbnail ? 256 : 512,
              ] as CFDictionary) else { return nil }
        return NSImage(cgImage: decoded, size: .zero)
    }
}

struct MacMediaContent: Decodable {
    let attachments: [MacAttachment]?
    let images: [MacImagePreview]?
    let preview: MacFilePreview?
}

struct MacMediaComponent: Decodable {
    static let name = "gofastr.media/v1"
    let content: MacMediaContent?
    let destinations: [String: String]

    private enum CodingKeys: String, CodingKey { case name, payload, destinations }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        if try values.decodeIfPresent(String.self, forKey: .name) == Self.name,
           let payload = try values.decodeIfPresent(String.self, forKey: .payload),
           payload.utf8.count <= 2 * 1024 * 1024,
           let content = try? JSONDecoder().decode(MacMediaContent.self, from: Data(payload.utf8)),
           (content.images?.count ?? 0) + (content.attachments?.count ?? 0) <= 64 {
            self.content = content
            destinations = try values.decodeIfPresent([String: String].self, forKey: .destinations) ?? [:]
        } else {
            content = nil
            destinations = [:]
        }
    }
}

/// A native push button with a full-width card face. Its accessibility name
/// includes the visual content because the face's labels are decorative.
private final class MacMediaButton: NSButton {
    init(face: NSView, name: String, help: String?) {
        super.init(frame: .zero)
        title = ""
        bezelStyle = .regularSquare
        setButtonType(.momentaryPushIn)
        setAccessibilityElement(true)
        setAccessibilityRole(.button)
        setAccessibilityLabel(name)
        setAccessibilityHelp(help)
        setAccessibilityChildren([])
        face.setAccessibilityElement(false)
        face.translatesAutoresizingMaskIntoConstraints = false
        addSubview(face)
        NSLayoutConstraint.activate([
            face.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 12),
            face.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -12),
            face.topAnchor.constraint(equalTo: topAnchor, constant: 8),
            face.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -8),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func hitTest(_ point: NSPoint) -> NSView? {
        super.hitTest(point) == nil ? nil : self
    }

    override func accessibilityPerformPress() -> Bool {
        guard isEnabled, window != nil, !isHiddenOrHasHiddenAncestor else { return false }
        return sendAction(action, to: target)
    }
}

/// An independently scrolling section leaves an existing list or editor in
/// place above the cards, including when the media snapshot is refreshed.
final class MacMediaView: NSScrollView {
    private final class Document: NSView {
        override var isFlipped: Bool { true }
    }
    var onOpen: ((NSButton, String) -> Void)?
    var pdfWorker = MacPDFWorker()
    var pdfCoordinator = MacPDFCoordinator()
    private var targets: [NSButton: String] = [:]
    private var pdfPreviews: [MacPDFPreviewView] = []
    private let cards = NSStackView()

    init() {
        super.init(frame: .zero)
        drawsBackground = false
        hasVerticalScroller = true
        autohidesScrollers = true
        setAccessibilityLabel("Attachments and previews")

        let document = Document()
        documentView = document
        document.addSubview(cards)
        cards.orientation = .vertical
        cards.alignment = .leading
        cards.spacing = 8
        cards.translatesAutoresizingMaskIntoConstraints = false
        document.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            document.widthAnchor.constraint(equalTo: contentView.widthAnchor),
            cards.topAnchor.constraint(equalTo: document.topAnchor),
            cards.leadingAnchor.constraint(equalTo: document.leadingAnchor, constant: 20),
            cards.trailingAnchor.constraint(equalTo: document.trailingAnchor, constant: -20),
            cards.bottomAnchor.constraint(equalTo: document.bottomAnchor),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func contains(_ button: NSButton) -> Bool { targets[button] != nil }

    func clear() { show(nil) }

    func show(_ screen: MacScreen?) {
        for preview in pdfPreviews { preview.cancelAndClear() }
        pdfPreviews.removeAll()
        targets.removeAll()
        for card in cards.arrangedSubviews { card.removeFromSuperview() }
        if let screen {
            add(MacMediaContent(attachments: screen.attachments, images: screen.images, preview: screen.filePreview),
                on: screen.route, destinations: nil)
            for component in (screen.components ?? []).prefix(16) {
                if let media = component.content {
                    add(media, on: screen.route, destinations: component.destinations)
                }
            }
            if screen.hasUndrawnContent {
                append(label("This screen has content the Mac renderer cannot show yet.", style: .callout))
            }
        }
        isHidden = cards.arrangedSubviews.isEmpty
        contentView.scroll(to: .zero)
        reflectScrolledClipView(contentView)
    }

    private func add(_ media: MacMediaContent, on route: String, destinations: [String: String]?) {
        func target(_ event: String, _ destination: String?) -> String? {
            guard let destination, destination != route, !destination.isEmpty,
                  destinations == nil || destinations?[event] == destination else { return nil }
            return destination
        }
        let preview = media.preview.flatMap { $0.file.valid ? $0 : nil }
        if let preview {
            let file = preview.file
            addCard(fileFace(file), name: file.name, detail: file.metadata, destination: target("preview", file.destination))
            if let caption = preview.caption, !caption.isEmpty, caption.utf8.count <= 4096 {
                append(label(caption, style: .callout))
            }
        }
        var imageShown = false
        for (index, image) in (media.images ?? []).prefix(64).enumerated() {
            let destination = target("image.\(index)", image.destination)
            guard let picture = image.image(thumbnail: destination != nil) else { continue }
            let view = NSImageView(image: picture)
            view.imageScaling = .scaleProportionallyDown
            view.heightAnchor.constraint(equalToConstant: destination == nil ? min(CGFloat(image.height), 240) : 96).isActive = true
            view.setAccessibilityLabel(image.alt)
            imageShown = true
            addCard(view, name: image.alt, detail: nil, destination: destination)
        }
        for (index, file) in (media.attachments ?? []).prefix(64).enumerated() where file.valid {
            if file.id == preview?.file.id && file.destination == preview?.file.destination { continue }
            addCard(fileFace(file), name: file.name, detail: file.metadata, destination: target("file.\(index)", file.destination))
        }
        if let preview {
            if let text = preview.plainText {
                let title = preview.previewTitle.flatMap { !$0.isEmpty && $0.utf8.count <= 200 ? $0 : nil } ?? "Text preview"
                append(label(title, style: .headline))
                let scroll = NSTextView.scrollableTextView()
                if let view = scroll.documentView as? NSTextView {
                    view.isEditable = false
                    view.isSelectable = true
                    view.isRichText = false
                    view.isAutomaticLinkDetectionEnabled = false
                    view.string = text
                    view.font = .monospacedSystemFont(ofSize: NSFont.systemFontSize, weight: .regular)
                    view.textContainerInset = NSSize(width: 6, height: 6)
                    view.setAccessibilityLabel(title)
                }
                scroll.borderType = .bezelBorder
                scroll.heightAnchor.constraint(equalToConstant: 180).isActive = true
                append(scroll)
            } else if let pdf = preview.pdf {
                let viewer = MacPDFPreviewView(pdf: pdf, matching: preview.file, worker: pdfWorker, coordinator: pdfCoordinator)
                pdfPreviews.append(viewer)
                append(viewer)
            } else if !imageShown {
                let notice = preview.file.mediaType.hasPrefix("audio/")
                    ? "Audio playback is unavailable in this window."
                    : "No preview is available for this file."
                append(label(notice, style: .callout))
            }
        }
    }

    private func label(_ text: String, style: NSFont.TextStyle) -> NSTextField {
        let field = NSTextField(wrappingLabelWithString: text)
        field.font = .preferredFont(forTextStyle: style)
        if style == .callout { field.textColor = .secondaryLabelColor }
        return field
    }

    private func fileFace(_ file: MacAttachment) -> NSStackView {
        let fields = NSStackView(views: [label(file.name, style: .headline), label(file.metadata, style: .callout)])
        fields.orientation = .vertical
        fields.alignment = .leading
        fields.spacing = 2
        let icon = NSImage(systemSymbolName: macSymbol(file.icon) ?? "doc", accessibilityDescription: nil) ?? NSImage()
        let image = NSImageView(image: icon)
        image.setAccessibilityElement(false)
        let face = NSStackView(views: [image, fields])
        face.alignment = .centerY
        face.spacing = 8
        return face
    }

    private func addCard(_ face: NSView, name: String, detail: String?, destination: String?) {
        guard let destination else { return append(face) }
        let button = MacMediaButton(face: face, name: name, help: detail)
        button.target = self
        button.action = #selector(openCard(_:))
        targets[button] = destination
        append(button)
    }

    private func append(_ view: NSView) {
        cards.addArrangedSubview(view)
        view.widthAnchor.constraint(equalTo: cards.widthAnchor).isActive = true
    }

    @objc private func openCard(_ button: NSButton) {
        guard let destination = targets[button] else { return }
        onOpen?(button, destination)
    }
}

/// NSTextField uses the window's shared field editor. Restore its owning
/// control and selection instead of making the detached field editor active.
final class MacPaneFocus {
    private weak var responder: NSView?
    private weak var card: NSButton?
    private let selection: NSRange?

    init(window: NSWindow, card: NSButton? = nil) {
        self.card = card
        if let text = window.firstResponder as? NSTextView {
            responder = text.isFieldEditor ? text.delegate as? NSView : text
            selection = text.selectedRange()
        } else {
            responder = window.firstResponder as? NSView
            selection = nil
        }
    }

    func restore(in window: NSWindow) {
        if let responder, responder.window === window, !responder.isHiddenOrHasHiddenAncestor,
           window.makeFirstResponder(responder) {
            if let selection, let text = window.firstResponder as? NSTextView,
               NSMaxRange(selection) <= text.string.utf16.count {
                text.setSelectedRange(selection)
            }
        } else if let card, card.window === window {
            window.makeFirstResponder(card)
        }
    }
}
