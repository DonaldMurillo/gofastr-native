import Foundation

// MARK: - Foundation Wire DTOs, Save Coordinator & Markdown Codec

struct IOSBlockEditorBridge {
    let save: (String, String, String) -> String
    let cancel: (String) -> Void
}

struct GofastrBlockEditorSaveResult: Decodable {
    let ok: Bool
    let error: String?
}

struct GofastrBlockEditorDocument: Decodable, Equatable {
    static let maximumMarkdownBytes = 1024 * 1024
    static let maximumBlocks = 2000

    let id: String
    let title: String?
    let subtitle: String?
    let badge: String?
    let markdown: String?
    let readOnly: Bool?
    let placeholder: String?
    let saveSession: String?

    var isReadOnly: Bool { readOnly ?? false }
    var canSave: Bool { !isReadOnly && !(saveSession ?? "").isEmpty }

    static func isSafeToken(_ token: String) -> Bool {
        let utf8 = token.utf8
        guard !utf8.isEmpty, utf8.count <= 128, token != ".", token != ".." else { return false }
        for b in utf8 {
            let ok = (b >= 0x61 && b <= 0x7A) || (b >= 0x41 && b <= 0x5A)
                || (b >= 0x30 && b <= 0x39) || b == 0x2D || b == 0x5F || b == 0x2E || b == 0x3A
            if !ok { return false }
        }
        return true
    }

    static func isValidSaveSession(_ session: String) -> Bool {
        session.hasPrefix("blk-") && session.count > 4 && isSafeToken(session)
    }

    static func decode(_ payload: String) throws -> Self {
        guard !payload.isEmpty, payload.utf8.count <= MobileComponent.maximumPayloadBytes else {
            throw MobileComponentFailure.invalidPayload
        }
        let doc = try JSONDecoder().decode(Self.self, from: Data(payload.utf8))
        guard Self.isSafeToken(doc.id),
              (doc.markdown?.utf8.count ?? 0) <= Self.maximumMarkdownBytes else {
            throw MobileComponentFailure.invalidPayload
        }
        if let md = doc.markdown, !md.isEmpty {
            let parsedCount = GofastrBlockMarkdown.parse(md, ensureNonEmpty: false, maxBlocks: Self.maximumBlocks + 1).count
            if parsedCount > Self.maximumBlocks {
                throw MobileComponentFailure.invalidPayload
            }
        }
        if let session = doc.saveSession, !session.isEmpty {
            guard Self.isValidSaveSession(session) else {
                throw MobileComponentFailure.invalidPayload
            }
        }
        return doc
    }
}

final class GofastrBlockEditorSaveCoordinator {
    private(set) var isSaving = false
    private(set) var saveGeneration: UInt64 = 0
    private var activeSession: String?
    private var disposed = false
    private let dispatchWork: (@escaping () -> Void) -> Void
    private let dispatchMain: (@escaping () -> Void) -> Void

    init(
        dispatchWork: @escaping (@escaping () -> Void) -> Void = { DispatchQueue.global(qos: .userInitiated).async(execute: $0) },
        dispatchMain: @escaping (@escaping () -> Void) -> Void = { DispatchQueue.main.async(execute: $0) }
    ) {
        self.dispatchWork = dispatchWork
        self.dispatchMain = dispatchMain
    }

    static func parseResponse(_ raw: String) -> Bool {
        guard let data = raw.data(using: .utf8),
              let decoded = try? JSONDecoder().decode(GofastrBlockEditorSaveResult.self, from: data) else {
            return false
        }
        return decoded.ok
    }

    @discardableResult
    func startSave(
        readOnly: Bool,
        session: String?,
        title: String,
        markdown: String,
        bridge: IOSBlockEditorBridge?,
        onStart: () -> Void,
        onComplete: @escaping (_ ok: Bool, _ title: String, _ markdown: String) -> Void
    ) -> Bool {
        guard !disposed, !readOnly, !isSaving,
              let session, GofastrBlockEditorDocument.isValidSaveSession(session),
              let bridge else {
            return false
        }
        isSaving = true
        activeSession = session
        let expectedGen = saveGeneration
        onStart()
        dispatchWork { [weak self] in
            let raw = bridge.save(session, title, markdown)
            let ok = Self.parseResponse(raw)
            self?.dispatchMain { [weak self] in
                guard let self, !self.disposed, self.saveGeneration == expectedGen else { return }
                self.isSaving = false
                self.activeSession = nil
                onComplete(ok, title, markdown)
            }
        }
        return true
    }

    func cancelInFlightSave(bridge: IOSBlockEditorBridge?) {
        saveGeneration &+= 1
        let session = activeSession
        activeSession = nil
        isSaving = false
        if let session {
            bridge?.cancel(session)
        }
    }

    func dispose(bridge: IOSBlockEditorBridge?) {
        disposed = true
        cancelInFlightSave(bridge: bridge)
    }
}

enum GofastrBlockKind: String, CaseIterable {
    case heading1
    case heading2
    case heading3
    case paragraph
    case todo
    case bullet
    case numbered
    case quote
    case code
    case callout
    case divider

    var menuTitle: String {
        switch self {
        case .paragraph: return "Text"
        case .heading1:  return "Heading 1"
        case .heading2:  return "Heading 2"
        case .heading3:  return "Heading 3"
        case .todo:      return "To-do list"
        case .bullet:    return "Bulleted list"
        case .numbered:  return "Numbered list"
        case .quote:     return "Quote"
        case .callout:   return "Callout"
        case .code:      return "Code block"
        case .divider:   return "Divider"
        }
    }

    var menuSubtitle: String {
        switch self {
        case .paragraph: return "Plain body paragraph"
        case .heading1:  return "Large section heading"
        case .heading2:  return "Medium section heading"
        case .heading3:  return "Small subsection heading"
        case .todo:      return "Interactive checklist item"
        case .bullet:    return "Unordered list item"
        case .numbered:  return "Ordered list item"
        case .quote:     return "Indented block quote"
        case .callout:   return "Highlighted note callout"
        case .code:      return "Monospace code snippet"
        case .divider:   return "Horizontal section rule"
        }
    }

    var menuShortcut: String {
        switch self {
        case .paragraph: return "Aa"
        case .heading1:  return "#"
        case .heading2:  return "##"
        case .heading3:  return "###"
        case .todo:      return "[]"
        case .bullet:    return "-"
        case .numbered:  return "1."
        case .quote:     return ">"
        case .callout:   return "!>"
        case .code:      return "```"
        case .divider:   return "---"
        }
    }

    var systemImage: String {
        switch self {
        case .paragraph: return "text.alignleft"
        case .heading1:  return "textformat.size.larger"
        case .heading2:  return "textformat.size"
        case .heading3:  return "textformat.size.smaller"
        case .todo:      return "checklist"
        case .bullet:    return "list.bullet"
        case .numbered:  return "list.number"
        case .quote:     return "text.quote"
        case .callout:   return "lightbulb"
        case .code:      return "chevron.left.forwardslash.chevron.right"
        case .divider:   return "minus"
        }
    }

    var isListKind: Bool {
        self == .todo || self == .bullet || self == .numbered
    }
}

struct GofastrEditorBlock: Equatable {
    let id: UUID
    var kind: GofastrBlockKind
    var text: String
    var checked: Bool
    var language: String

    init(
        id: UUID = UUID(),
        kind: GofastrBlockKind,
        text: String = "",
        checked: Bool = false,
        language: String = ""
    ) {
        self.id = id
        self.kind = kind
        self.text = text
        self.checked = checked
        self.language = language
    }
}

enum GofastrBlockMarkdown {
    static let maximumBlocks = 2000

    static func parse(_ raw: String, ensureNonEmpty: Bool = false, maxBlocks: Int = maximumBlocks) -> [GofastrEditorBlock] {
        let normalized = raw
            .replacingOccurrences(of: "\r\n", with: "\n")
            .replacingOccurrences(of: "\r", with: "\n")
        let lines = normalized.components(separatedBy: "\n")
        var blocks: [GofastrEditorBlock] = []
        var i = 0

        while i < lines.count {
            if maxBlocks > 0 && blocks.count >= maxBlocks {
                break
            }
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmed.isEmpty {
                i += 1
                continue
            }

            if let (fenceLen, lang) = parseOpeningFence(trimmed) {
                var codeLines: [String] = []
                i += 1
                while i < lines.count {
                    let cur = lines[i]
                    if isClosingFence(cur.trimmingCharacters(in: .whitespacesAndNewlines), openLen: fenceLen) {
                        i += 1
                        break
                    }
                    codeLines.append(cur)
                    i += 1
                }
                blocks.append(GofastrEditorBlock(kind: .code, text: codeLines.joined(separator: "\n"), language: lang))
                continue
            }

            if trimmed == "---" || trimmed == "***" || trimmed == "___" {
                blocks.append(GofastrEditorBlock(kind: .divider))
                i += 1
                continue
            }

            if trimmed.hasPrefix("### ") {
                blocks.append(GofastrEditorBlock(kind: .heading3, text: String(trimmed.dropFirst(4))))
                i += 1
                continue
            }
            if trimmed == "###" {
                blocks.append(GofastrEditorBlock(kind: .heading3, text: ""))
                i += 1
                continue
            }
            if trimmed.hasPrefix("## ") {
                blocks.append(GofastrEditorBlock(kind: .heading2, text: String(trimmed.dropFirst(3))))
                i += 1
                continue
            }
            if trimmed == "##" {
                blocks.append(GofastrEditorBlock(kind: .heading2, text: ""))
                i += 1
                continue
            }
            if trimmed.hasPrefix("# ") {
                blocks.append(GofastrEditorBlock(kind: .heading1, text: String(trimmed.dropFirst(2))))
                i += 1
                continue
            }
            if trimmed == "#" {
                blocks.append(GofastrEditorBlock(kind: .heading1, text: ""))
                i += 1
                continue
            }

            if let todo = parseTodo(trimmed) {
                blocks.append(todo)
                i += 1
                continue
            }

            if let bulletText = stripBulletPrefix(trimmed) {
                blocks.append(GofastrEditorBlock(kind: .bullet, text: bulletText))
                i += 1
                continue
            }

            if let dotText = stripNumberedPrefix(trimmed) {
                blocks.append(GofastrEditorBlock(kind: .numbered, text: dotText))
                i += 1
                continue
            }

            if trimmed.hasPrefix(">") {
                var quoteLines: [String] = []
                while i < lines.count {
                    let qt = lines[i].trimmingCharacters(in: .whitespacesAndNewlines)
                    if qt.hasPrefix("> ") {
                        quoteLines.append(String(qt.dropFirst(2)))
                        i += 1
                    } else if qt == ">" {
                        quoteLines.append("")
                        i += 1
                    } else if qt.hasPrefix(">") {
                        quoteLines.append(String(qt.dropFirst(1)))
                        i += 1
                    } else {
                        break
                    }
                }
                if let calloutText = parseCallout(quoteLines) {
                    blocks.append(GofastrEditorBlock(kind: .callout, text: calloutText))
                } else {
                    blocks.append(GofastrEditorBlock(kind: .quote, text: quoteLines.joined(separator: "\n")))
                }
                continue
            }

            var paraLines: [String] = [line]
            i += 1
            while i < lines.count {
                let next = lines[i]
                let nt = next.trimmingCharacters(in: .whitespacesAndNewlines)
                if nt.isEmpty || isBlockStarter(nt) {
                    break
                }
                paraLines.append(next)
                i += 1
            }
            blocks.append(GofastrEditorBlock(kind: .paragraph, text: paraLines.joined(separator: "\n")))
        }

        if ensureNonEmpty && blocks.isEmpty {
            blocks.append(GofastrEditorBlock(kind: .paragraph, text: ""))
        }
        return blocks
    }

    static func render(_ blocks: [GofastrEditorBlock]) -> String {
        var parts: [(kind: GofastrBlockKind, text: String)] = []
        var numberCounter = 0

        for block in blocks {
            if block.kind == .numbered {
                numberCounter += 1
            } else {
                numberCounter = 0
            }

            let rendered: String
            switch block.kind {
            case .paragraph:
                if block.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    continue
                }
                rendered = block.text
            case .heading1:
                rendered = block.text.isEmpty ? "#" : "# \(block.text)"
            case .heading2:
                rendered = block.text.isEmpty ? "##" : "## \(block.text)"
            case .heading3:
                rendered = block.text.isEmpty ? "###" : "### \(block.text)"
            case .todo:
                let prefix = block.checked ? "- [x]" : "- [ ]"
                rendered = block.text.isEmpty ? prefix : "\(prefix) \(block.text)"
            case .bullet:
                rendered = block.text.isEmpty ? "-" : "- \(block.text)"
            case .numbered:
                rendered = block.text.isEmpty ? "\(numberCounter)." : "\(numberCounter). \(block.text)"
            case .quote:
                rendered = block.text
                    .components(separatedBy: "\n")
                    .map { $0.isEmpty ? ">" : "> " + $0 }
                    .joined(separator: "\n")
            case .callout:
                if block.text.isEmpty {
                    rendered = "> [!NOTE]"
                } else {
                    let body = block.text
                        .components(separatedBy: "\n")
                        .map { $0.isEmpty ? ">" : "> " + $0 }
                        .joined(separator: "\n")
                    rendered = "> [!NOTE]\n\(body)"
                }
            case .code:
                let fence = codeFence(for: block.text)
                let open = block.language.isEmpty ? fence : "\(fence)\(block.language)"
                rendered = block.text.isEmpty ? "\(open)\n\(fence)" : "\(open)\n\(block.text)\n\(fence)"
            case .divider:
                rendered = "---"
            }
            parts.append((block.kind, rendered))
        }

        var result = ""
        for (idx, part) in parts.enumerated() {
            if idx > 0 {
                let prev = parts[idx - 1].kind
                let compactList = prev.isListKind && part.kind == prev
                result += compactList ? "\n" : "\n\n"
            }
            result += part.text
        }
        return result.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static func parseOpeningFence(_ trimmed: String) -> (Int, String)? {
        var count = 0
        var idx = trimmed.startIndex
        while idx < trimmed.endIndex && trimmed[idx] == "`" {
            count += 1
            idx = trimmed.index(after: idx)
        }
        guard count >= 3 else { return nil }
        let rest = String(trimmed[idx...])
        guard !rest.contains("`") else { return nil }
        return (count, rest.trimmingCharacters(in: .whitespacesAndNewlines))
    }

    private static func isClosingFence(_ trimmed: String, openLen: Int) -> Bool {
        guard trimmed.count >= openLen else { return false }
        return trimmed.allSatisfy { $0 == "`" }
    }

    private static func codeFence(for text: String) -> String {
        var maxRun = 0
        var run = 0
        for ch in text {
            if ch == "`" {
                run += 1
                if run > maxRun { maxRun = run }
            } else {
                run = 0
            }
        }
        return String(repeating: "`", count: max(3, maxRun + 1))
    }

    private static func parseTodo(_ trimmed: String) -> GofastrEditorBlock? {
        for prefix in ["- [x] ", "- [X] ", "* [x] ", "* [X] "] {
            if trimmed.hasPrefix(prefix) {
                return GofastrEditorBlock(kind: .todo, text: String(trimmed.dropFirst(prefix.count)), checked: true)
            }
        }
        for prefix in ["- [ ] ", "* [ ] "] {
            if trimmed.hasPrefix(prefix) {
                return GofastrEditorBlock(kind: .todo, text: String(trimmed.dropFirst(prefix.count)), checked: false)
            }
        }
        switch trimmed {
        case "- [x]", "- [X]", "* [x]", "* [X]":
            return GofastrEditorBlock(kind: .todo, text: "", checked: true)
        case "- [ ]", "* [ ]":
            return GofastrEditorBlock(kind: .todo, text: "", checked: false)
        default:
            return nil
        }
    }

    private static func stripBulletPrefix(_ trimmed: String) -> String? {
        for prefix in ["- ", "* ", "• "] {
            if trimmed.hasPrefix(prefix) {
                return String(trimmed.dropFirst(prefix.count))
            }
        }
        if trimmed == "-" || trimmed == "*" || trimmed == "•" {
            return ""
        }
        return nil
    }

    private static func parseCallout(_ lines: [String]) -> String? {
        guard let firstLine = lines.first else { return nil }
        let first = firstLine.trimmingCharacters(in: .whitespacesAndNewlines)
        let markers = ["[!NOTE]", "[!CALLOUT]", "[!TIP]", "[!INFO]", "[!IMPORTANT]", "[!WARNING]", "[!CAUTION]"]
        for marker in markers {
            if first == marker {
                return lines.dropFirst().joined(separator: "\n")
            }
            if first.hasPrefix(marker + " ") {
                let inline = String(first.dropFirst(marker.count + 1))
                return ([inline] + Array(lines.dropFirst())).joined(separator: "\n")
            }
        }
        return nil
    }

    private static func stripNumberedPrefix(_ trimmed: String) -> String? {
        guard let dot = trimmed.firstIndex(of: ".") else { return nil }
        let prefix = trimmed[..<dot]
        guard !prefix.isEmpty, prefix.allSatisfy({ $0.isASCII && $0 >= "0" && $0 <= "9" }) else { return nil }
        let afterDot = trimmed.index(after: dot)
        if afterDot == trimmed.endIndex {
            return ""
        }
        guard trimmed[afterDot] == " " else { return nil }
        let contentStart = trimmed.index(after: afterDot)
        return String(trimmed[contentStart...])
    }

    private static func isBlockStarter(_ trimmed: String) -> Bool {
        parseOpeningFence(trimmed) != nil
            || trimmed == "---" || trimmed == "***" || trimmed == "___"
            || trimmed == "#" || trimmed == "##" || trimmed == "###"
            || trimmed.hasPrefix("# ") || trimmed.hasPrefix("## ") || trimmed.hasPrefix("### ")
            || parseTodo(trimmed) != nil
            || stripBulletPrefix(trimmed) != nil
            || trimmed.hasPrefix(">")
            || stripNumberedPrefix(trimmed) != nil
    }
}

// MARK: - UIKit Component Adapter

#if canImport(UIKit)
import UIKit

enum GofastrBlockEditorComponent: MobileComponentExtensionFactory {
    static let name = "gofastr.blockeditor/v1"
    static var bridge: IOSBlockEditorBridge?

    static func capabilities() -> [String: String] { [name: "available"] }

    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        let document = try GofastrBlockEditorDocument.decode(payload)
        return GofastrBlockEditorController(document: document, compact: compact, emit: emit)
    }
}

private enum GofastrInlineStyler {
    private static let codeRegex = try! NSRegularExpression(pattern: "`([^`\\n]+)`")
    private static let boldRegex = try! NSRegularExpression(pattern: "\\*\\*([^\\*\\n]+)\\*\\*")
    private static let strikeRegex = try! NSRegularExpression(pattern: "~~([^~\\n]+)~~")
    private static let italicRegex = try! NSRegularExpression(pattern: "(?<!\\*)\\*([^\\*\\n]+)\\*(?!\\*)")

    static func baseFont(for kind: GofastrBlockKind) -> UIFont {
        switch kind {
        case .heading1: return UIFont.systemFont(ofSize: 23, weight: .bold)
        case .heading2: return UIFont.systemFont(ofSize: 19.5, weight: .bold)
        case .heading3: return UIFont.systemFont(ofSize: 17, weight: .semibold)
        case .code:     return UIFont.monospacedSystemFont(ofSize: 13.5, weight: .regular)
        case .quote:    return UIFont.italicSystemFont(ofSize: 15.5)
        case .paragraph, .todo, .bullet, .numbered, .callout, .divider:
            return UIFont.systemFont(ofSize: 16, weight: .regular)
        }
    }

    static func baseAttributes(for kind: GofastrBlockKind, checked: Bool = false) -> [NSAttributedString.Key: Any] {
        let font = baseFont(for: kind)
        let para = NSMutableParagraphStyle()
        para.lineSpacing = kind == .code ? 3.5 : (kind == .heading1 || kind == .heading2 ? 2.5 : 4.5)
        let color: UIColor
        if kind == .todo && checked {
            color = .tertiaryLabel
        } else if kind == .quote {
            color = .secondaryLabel
        } else {
            color = .label
        }
        var attrs: [NSAttributedString.Key: Any] = [
            .font: font,
            .foregroundColor: color,
            .paragraphStyle: para
        ]
        if kind == .todo && checked {
            attrs[.strikethroughStyle] = NSUnderlineStyle.single.rawValue
            attrs[.strikethroughColor] = UIColor.tertiaryLabel
        }
        return attrs
    }

    static func styleLive(textStorage: NSTextStorage, kind: GofastrBlockKind, checked: Bool, accent: UIColor) {
        let text = textStorage.string
        let full = NSRange(location: 0, length: (text as NSString).length)
        let base = baseAttributes(for: kind, checked: checked)

        textStorage.beginEditing()
        textStorage.setAttributes(base, range: full)

        if kind != .code && full.length > 0 {
            let font = baseFont(for: kind)
            let syntaxColor = UIColor.tertiaryLabel.withAlphaComponent(0.6)

            for m in boldRegex.matches(in: text, range: full) {
                let inner = m.range(at: 1)
                textStorage.addAttribute(.font, value: fontWithTrait(font, trait: .traitBold), range: inner)
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location, length: 2))
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location + m.range.length - 2, length: 2))
            }

            for m in italicRegex.matches(in: text, range: full) {
                let inner = m.range(at: 1)
                textStorage.addAttribute(.font, value: fontWithTrait(font, trait: .traitItalic), range: inner)
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location, length: 1))
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location + m.range.length - 1, length: 1))
            }

            for m in strikeRegex.matches(in: text, range: full) {
                let inner = m.range(at: 1)
                textStorage.addAttributes([
                    .strikethroughStyle: NSUnderlineStyle.single.rawValue,
                    .strikethroughColor: UIColor.tertiaryLabel,
                    .foregroundColor: UIColor.tertiaryLabel
                ], range: inner)
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location, length: 2))
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location + m.range.length - 2, length: 2))
            }

            let monoFont = UIFont.monospacedSystemFont(ofSize: max(13, font.pointSize - 1.5), weight: .medium)
            for m in codeRegex.matches(in: text, range: full) {
                let inner = m.range(at: 1)
                textStorage.addAttributes([
                    .font: monoFont,
                    .foregroundColor: accent,
                    .backgroundColor: UIColor.secondarySystemBackground
                ], range: inner)
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location, length: 1))
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location + m.range.length - 1, length: 1))
            }
        }

        textStorage.endEditing()
    }

    private static func fontWithTrait(_ font: UIFont, trait: UIFontDescriptor.SymbolicTraits) -> UIFont {
        var traits = font.fontDescriptor.symbolicTraits
        traits.insert(trait)
        if let desc = font.fontDescriptor.withSymbolicTraits(traits) {
            return UIFont(descriptor: desc, size: font.pointSize)
        }
        return font
    }
}

private final class GofastrBorderedContainerView: UIView {
    var borderColorProvider: () -> UIColor = { .separator }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        layer.borderColor = borderColorProvider().resolvedColor(with: traitCollection).cgColor
    }
}

private final class GofastrBlockTextView: UITextView {
    var onBackspaceAtStart: (() -> Void)?
    private let placeholderLabel = UILabel()

    var placeholderText: String? {
        didSet {
            placeholderLabel.text = placeholderText
            updatePlaceholder()
        }
    }

    override var text: String! {
        didSet { updatePlaceholder() }
    }

    override var attributedText: NSAttributedString! {
        didSet { updatePlaceholder() }
    }

    override init(frame: CGRect, textContainer: NSTextContainer?) {
        super.init(frame: frame, textContainer: textContainer)
        backgroundColor = .clear
        isScrollEnabled = false
        textContainerInset = .zero
        self.textContainer.lineFragmentPadding = 0
        adjustsFontForContentSizeCategory = false

        placeholderLabel.textColor = .tertiaryLabel
        placeholderLabel.numberOfLines = 1
        placeholderLabel.isUserInteractionEnabled = false
        placeholderLabel.translatesAutoresizingMaskIntoConstraints = false
        addSubview(placeholderLabel)
        NSLayoutConstraint.activate([
            placeholderLabel.leadingAnchor.constraint(equalTo: leadingAnchor),
            placeholderLabel.trailingAnchor.constraint(lessThanOrEqualTo: trailingAnchor),
            placeholderLabel.topAnchor.constraint(equalTo: topAnchor)
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) not supported") }

    func setPlaceholderFont(_ font: UIFont) {
        placeholderLabel.font = font
    }

    func updatePlaceholder() {
        placeholderLabel.isHidden = !(text ?? "").isEmpty
    }

    override func deleteBackward() {
        if selectedRange.location == 0 && selectedRange.length == 0, let onBackspaceAtStart {
            onBackspaceAtStart()
            return
        }
        super.deleteBackward()
    }
}

private final class GofastrSlashMenuController: UIViewController {
    private let currentKind: GofastrBlockKind
    private let onSelect: (GofastrBlockKind) -> Void
    private let onCancel: () -> Void
    private var didComplete = false

    init(currentKind: GofastrBlockKind, onSelect: @escaping (GofastrBlockKind) -> Void, onCancel: @escaping () -> Void) {
        self.currentKind = currentKind
        self.onSelect = onSelect
        self.onCancel = onCancel
        super.init(nibName: nil, bundle: nil)
        modalPresentationStyle = .pageSheet
        if let sheet = sheetPresentationController {
            sheet.detents = [.medium(), .large()]
            sheet.prefersGrabberVisible = true
            sheet.preferredCornerRadius = 20
        }
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) not supported") }

    override func viewDidDisappear(_ animated: Bool) {
        super.viewDidDisappear(animated)
        if isBeingDismissed && !didComplete {
            didComplete = true
            onCancel()
        }
    }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .systemBackground

        let titleLabel = UILabel()
        titleLabel.text = "Insert or Turn Into"
        titleLabel.font = UIFont.systemFont(ofSize: 17, weight: .bold)
        titleLabel.textColor = .label

        let closeButton = UIButton(type: .system)
        closeButton.setImage(UIImage(systemName: "xmark.circle.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 22, weight: .medium)), for: .normal)
        closeButton.tintColor = .tertiaryLabel
        closeButton.accessibilityIdentifier = "gofastr.blockeditor.slash.close"
        closeButton.accessibilityLabel = "Close block menu"
        closeButton.addAction(UIAction { [weak self] _ in
            guard let self else { return }
            self.didComplete = true
            self.dismiss(animated: true) { self.onCancel() }
        }, for: .touchUpInside)

        let spacer = UIView()
        spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)

        let header = UIStackView(arrangedSubviews: [titleLabel, spacer, closeButton])
        header.axis = .horizontal
        header.alignment = .center
        header.spacing = 8
        header.translatesAutoresizingMaskIntoConstraints = false

        let scroll = UIScrollView()
        scroll.translatesAutoresizingMaskIntoConstraints = false
        let list = UIStackView()
        list.axis = .vertical
        list.spacing = 8
        list.translatesAutoresizingMaskIntoConstraints = false
        scroll.addSubview(list)

        view.addSubview(header)
        view.addSubview(scroll)

        NSLayoutConstraint.activate([
            header.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor, constant: 18),
            header.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 18),
            header.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -18),
            scroll.topAnchor.constraint(equalTo: header.bottomAnchor, constant: 14),
            scroll.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            scroll.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            scroll.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            list.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor, constant: 2),
            list.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor, constant: -28),
            list.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor, constant: 16),
            list.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor, constant: -16),
            list.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor, constant: -32)
        ])

        let order: [GofastrBlockKind] = [
            .heading1, .heading2, .heading3, .todo, .bullet, .numbered,
            .quote, .callout, .code, .divider, .paragraph
        ]
        for kind in order {
            list.addArrangedSubview(makeOptionRow(kind: kind))
        }
    }

    private func makeOptionRow(kind: GofastrBlockKind) -> UIControl {
        let isCurrent = kind == currentKind
        let card = UIControl()
        card.backgroundColor = isCurrent ? view.tintColor.withAlphaComponent(0.14) : .secondarySystemBackground
        card.layer.cornerRadius = 12
        card.layer.cornerCurve = .continuous
        card.accessibilityIdentifier = "gofastr.blockeditor.slash.\(kind.rawValue)"
        card.accessibilityLabel = "\(kind.menuTitle), \(kind.menuSubtitle)"
        card.accessibilityTraits = .button
        card.addAction(UIAction { [weak self] _ in
            guard let self else { return }
            self.didComplete = true
            self.dismiss(animated: true) { self.onSelect(kind) }
        }, for: .touchUpInside)

        let iconBox = UIView()
        iconBox.isUserInteractionEnabled = false
        iconBox.backgroundColor = isCurrent ? view.tintColor : .tertiarySystemBackground
        iconBox.layer.cornerRadius = 9
        iconBox.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            iconBox.widthAnchor.constraint(equalToConstant: 34),
            iconBox.heightAnchor.constraint(equalToConstant: 34)
        ])

        let icon = UIImageView(image: UIImage(systemName: kind.systemImage, withConfiguration: UIImage.SymbolConfiguration(pointSize: 15, weight: .semibold)))
        icon.tintColor = isCurrent ? .systemBackground : view.tintColor
        icon.translatesAutoresizingMaskIntoConstraints = false
        iconBox.addSubview(icon)
        NSLayoutConstraint.activate([
            icon.centerXAnchor.constraint(equalTo: iconBox.centerXAnchor),
            icon.centerYAnchor.constraint(equalTo: iconBox.centerYAnchor)
        ])

        let nameLabel = UILabel()
        nameLabel.text = kind.menuTitle
        nameLabel.font = UIFont.systemFont(ofSize: 15, weight: .semibold)
        nameLabel.textColor = .label

        let subLabel = UILabel()
        subLabel.text = kind.menuSubtitle
        subLabel.font = UIFont.systemFont(ofSize: 12.5, weight: .regular)
        subLabel.textColor = .secondaryLabel

        let textStack = UIStackView(arrangedSubviews: [nameLabel, subLabel])
        textStack.axis = .vertical
        textStack.spacing = 1.5
        textStack.isUserInteractionEnabled = false

        let shortcut = UILabel()
        shortcut.text = kind.menuShortcut
        shortcut.font = UIFont.monospacedSystemFont(ofSize: 12, weight: .semibold)
        shortcut.textColor = isCurrent ? view.tintColor : .secondaryLabel
        shortcut.setContentHuggingPriority(.required, for: .horizontal)

        let spacer = UIView()
        spacer.isUserInteractionEnabled = false
        spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)

        let row = UIStackView(arrangedSubviews: [iconBox, textStack, spacer, shortcut])
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 11
        row.isUserInteractionEnabled = false
        row.translatesAutoresizingMaskIntoConstraints = false

        card.addSubview(row)
        NSLayoutConstraint.activate([
            row.topAnchor.constraint(equalTo: card.topAnchor, constant: 11),
            row.bottomAnchor.constraint(equalTo: card.bottomAnchor, constant: -11),
            row.leadingAnchor.constraint(equalTo: card.leadingAnchor, constant: 13),
            row.trailingAnchor.constraint(equalTo: card.trailingAnchor, constant: -13)
        ])
        return card
    }
}

private final class GofastrBlockEditorToolbar: UIInputView {
    var onSlashMenu: (() -> Void)?
    var onCycleHeading: (() -> Void)?
    var onBold: (() -> Void)?
    var onItalic: (() -> Void)?
    var onInlineCode: (() -> Void)?
    var onToggleTodo: (() -> Void)?
    var onToggleBullet: (() -> Void)?
    var onToggleQuote: (() -> Void)?
    var onToggleCallout: (() -> Void)?
    var onMoveUp: (() -> Void)?
    var onMoveDown: (() -> Void)?
    var onDeleteBlock: (() -> Void)?
    var onDone: (() -> Void)?

    private var headingButton: UIButton?
    private var todoButton: UIButton?
    private var bulletButton: UIButton?
    private var quoteButton: UIButton?
    private var calloutButton: UIButton?
    private var blockActionButtons: [UIButton] = []

    init() {
        super.init(frame: CGRect(x: 0, y: 0, width: 390, height: 46), inputViewStyle: .keyboard)
        allowsSelfSizing = true
        backgroundColor = .secondarySystemBackground

        let hairline = UIView()
        hairline.backgroundColor = .separator
        hairline.translatesAutoresizingMaskIntoConstraints = false
        addSubview(hairline)

        let scroll = UIScrollView()
        scroll.showsHorizontalScrollIndicator = false
        scroll.translatesAutoresizingMaskIntoConstraints = false
        addSubview(scroll)

        let stack = UIStackView()
        stack.axis = .horizontal
        stack.alignment = .center
        stack.spacing = 4
        stack.translatesAutoresizingMaskIntoConstraints = false
        scroll.addSubview(stack)

        let plusBtn = makeToolButton(title: nil, icon: "plus.circle.fill", accent: true, id: "gofastr.blockeditor.tool.plus", label: "Insert block") { [weak self] in self?.onSlashMenu?() }
        let hBtn = makeToolButton(title: "H", icon: nil, id: "gofastr.blockeditor.tool.heading", label: "Cycle heading") { [weak self] in self?.onCycleHeading?() }
        headingButton = hBtn
        let bBtn = makeToolButton(title: "B", icon: nil, bold: true, id: "gofastr.blockeditor.tool.bold", label: "Bold") { [weak self] in self?.onBold?() }
        let iBtn = makeToolButton(title: "I", icon: nil, italic: true, id: "gofastr.blockeditor.tool.italic", label: "Italic") { [weak self] in self?.onItalic?() }
        let codeBtn = makeToolButton(title: nil, icon: "chevron.left.forwardslash.chevron.right", id: "gofastr.blockeditor.tool.code", label: "Inline code") { [weak self] in self?.onInlineCode?() }
        let todoBtn = makeToolButton(title: nil, icon: "checklist", id: "gofastr.blockeditor.tool.todo", label: "Checklist") { [weak self] in self?.onToggleTodo?() }
        todoButton = todoBtn
        let bulletBtn = makeToolButton(title: nil, icon: "list.bullet", id: "gofastr.blockeditor.tool.bullet", label: "Bullet list") { [weak self] in self?.onToggleBullet?() }
        bulletButton = bulletBtn
        let quoteBtn = makeToolButton(title: nil, icon: "text.quote", id: "gofastr.blockeditor.tool.quote", label: "Quote") { [weak self] in self?.onToggleQuote?() }
        quoteButton = quoteBtn
        let calloutBtn = makeToolButton(title: nil, icon: "lightbulb", id: "gofastr.blockeditor.tool.callout", label: "Callout") { [weak self] in self?.onToggleCallout?() }
        calloutButton = calloutBtn
        let upBtn = makeToolButton(title: nil, icon: "arrow.up", id: "gofastr.blockeditor.tool.up", label: "Move block up") { [weak self] in self?.onMoveUp?() }
        let downBtn = makeToolButton(title: nil, icon: "arrow.down", id: "gofastr.blockeditor.tool.down", label: "Move block down") { [weak self] in self?.onMoveDown?() }
        let delBtn = makeToolButton(title: nil, icon: "trash", id: "gofastr.blockeditor.tool.delete", label: "Delete block") { [weak self] in self?.onDeleteBlock?() }

        blockActionButtons = [hBtn, bBtn, iBtn, codeBtn, todoBtn, bulletBtn, quoteBtn, calloutBtn, upBtn, downBtn, delBtn]
        for b in [plusBtn, hBtn, bBtn, iBtn, codeBtn, todoBtn, bulletBtn, quoteBtn, calloutBtn, upBtn, downBtn, delBtn] {
            stack.addArrangedSubview(b)
        }

        let sep = UIView()
        sep.backgroundColor = .separator
        sep.translatesAutoresizingMaskIntoConstraints = false
        addSubview(sep)

        let doneBtn = UIButton(type: .system)
        doneBtn.setTitle("Done", for: .normal)
        doneBtn.titleLabel?.font = UIFont.systemFont(ofSize: 15, weight: .semibold)
        doneBtn.accessibilityIdentifier = "gofastr.blockeditor.tool.done"
        doneBtn.accessibilityLabel = "Done editing"
        doneBtn.translatesAutoresizingMaskIntoConstraints = false
        doneBtn.addAction(UIAction { [weak self] _ in self?.onDone?() }, for: .touchUpInside)
        addSubview(doneBtn)

        NSLayoutConstraint.activate([
            heightAnchor.constraint(equalToConstant: 46),
            hairline.topAnchor.constraint(equalTo: topAnchor),
            hairline.leadingAnchor.constraint(equalTo: leadingAnchor),
            hairline.trailingAnchor.constraint(equalTo: trailingAnchor),
            hairline.heightAnchor.constraint(equalToConstant: 0.75),

            doneBtn.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -14),
            doneBtn.centerYAnchor.constraint(equalTo: centerYAnchor),
            doneBtn.widthAnchor.constraint(greaterThanOrEqualToConstant: 44),

            sep.trailingAnchor.constraint(equalTo: doneBtn.leadingAnchor, constant: -10),
            sep.centerYAnchor.constraint(equalTo: centerYAnchor),
            sep.widthAnchor.constraint(equalToConstant: 0.75),
            sep.heightAnchor.constraint(equalToConstant: 22),

            scroll.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 6),
            scroll.trailingAnchor.constraint(equalTo: sep.leadingAnchor, constant: -6),
            scroll.topAnchor.constraint(equalTo: hairline.bottomAnchor),
            scroll.bottomAnchor.constraint(equalTo: bottomAnchor),

            stack.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor, constant: 2),
            stack.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor, constant: -6),
            stack.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor),
            stack.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor),
            stack.heightAnchor.constraint(equalTo: scroll.frameLayoutGuide.heightAnchor)
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) not supported") }

    func updateActiveKind(_ kind: GofastrBlockKind) {
        let headingTitle: String
        switch kind {
        case .heading1: headingTitle = "H1"
        case .heading2: headingTitle = "H2"
        case .heading3: headingTitle = "H3"
        default:        headingTitle = "H"
        }
        headingButton?.setTitle(headingTitle, for: .normal)
        setHighlighted(headingButton, active: kind == .heading1 || kind == .heading2 || kind == .heading3)
        setHighlighted(todoButton, active: kind == .todo)
        setHighlighted(bulletButton, active: kind == .bullet)
        setHighlighted(quoteButton, active: kind == .quote)
        setHighlighted(calloutButton, active: kind == .callout)
    }

    func setBlockControlsEnabled(_ enabled: Bool) {
        for button in blockActionButtons {
            button.isEnabled = enabled
            button.alpha = enabled ? 1.0 : 0.35
        }
        if !enabled {
            updateActiveKind(.paragraph)
        }
    }

    private func setHighlighted(_ button: UIButton?, active: Bool) {
        guard let button else { return }
        button.backgroundColor = active ? tintColor.withAlphaComponent(0.14) : .clear
        button.tintColor = active ? tintColor : .label
        button.setTitleColor(active ? tintColor : .label, for: .normal)
    }

    private func makeToolButton(
        title: String?,
        icon: String?,
        bold: Bool = false,
        italic: Bool = false,
        accent: Bool = false,
        id: String,
        label: String,
        action: @escaping () -> Void
    ) -> UIButton {
        let b = UIButton(type: .system)
        if let icon {
            b.setImage(UIImage(systemName: icon, withConfiguration: UIImage.SymbolConfiguration(pointSize: 15, weight: .semibold)), for: .normal)
        }
        if let title {
            b.setTitle(title, for: .normal)
            if italic {
                b.titleLabel?.font = UIFont.italicSystemFont(ofSize: 15.5)
            } else {
                b.titleLabel?.font = UIFont.systemFont(ofSize: 14.5, weight: bold ? .bold : .semibold)
            }
        }
        b.tintColor = accent ? tintColor : .label
        b.setTitleColor(accent ? tintColor : .label, for: .normal)
        b.layer.cornerRadius = 8
        b.layer.cornerCurve = .continuous
        b.accessibilityIdentifier = id
        b.accessibilityLabel = label
        b.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            b.widthAnchor.constraint(greaterThanOrEqualToConstant: 36),
            b.heightAnchor.constraint(equalToConstant: 34)
        ])
        b.addAction(UIAction { _ in
            UISelectionFeedbackGenerator().selectionChanged()
            action()
        }, for: .touchUpInside)
        return b
    }
}

private final class GofastrBlockRowView: UIView {
    let blockID: UUID
    private(set) var kind: GofastrBlockKind
    var textView: GofastrBlockTextView?

    private let cardView = GofastrBorderedContainerView()
    private var cardTopConstraint: NSLayoutConstraint?
    private var cardBottomConstraint: NSLayoutConstraint?
    private var dynamicConstraints: [NSLayoutConstraint] = []
    private var checkboxButton: UIButton?
    private var numberLabel: UILabel?
    private var isCheckedState = false
    private var onToggleCheck: () -> Void
    private var onDeleteDivider: () -> Void
    private var onBackspaceAtStart: () -> Void

    init(
        block: GofastrEditorBlock,
        numberIndex: Int,
        editable: Bool,
        showPlaceholder: Bool,
        customParagraphPlaceholder: String?,
        toolbar: GofastrBlockEditorToolbar,
        delegate: UITextViewDelegate,
        onToggleCheck: @escaping () -> Void,
        onDeleteDivider: @escaping () -> Void,
        onBackspaceAtStart: @escaping () -> Void
    ) {
        self.blockID = block.id
        self.kind = block.kind
        self.onToggleCheck = onToggleCheck
        self.onDeleteDivider = onDeleteDivider
        self.onBackspaceAtStart = onBackspaceAtStart
        super.init(frame: .zero)

        reconfigure(
            block: block,
            numberIndex: numberIndex,
            editable: editable,
            showPlaceholder: showPlaceholder,
            customParagraphPlaceholder: customParagraphPlaceholder,
            toolbar: toolbar,
            delegate: delegate,
            preserveSelection: false
        )
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) not supported") }

    func reconfigure(
        block: GofastrEditorBlock,
        numberIndex: Int,
        editable: Bool,
        showPlaceholder: Bool,
        customParagraphPlaceholder: String?,
        toolbar: GofastrBlockEditorToolbar,
        delegate: UITextViewDelegate,
        preserveSelection: Bool
    ) {
        NSLayoutConstraint.deactivate(dynamicConstraints)
        dynamicConstraints.removeAll()
        checkboxButton = nil
        numberLabel = nil
        kind = block.kind
        isCheckedState = block.checked

        if block.kind == .divider {
            if cardView.superview != nil {
                cardView.removeFromSuperview()
            }
            cardTopConstraint = nil
            cardBottomConstraint = nil
            textView = nil
            for sub in subviews {
                sub.removeFromSuperview()
            }
            buildDivider(editable: editable, onDelete: onDeleteDivider)
            invalidateIntrinsicContentSize()
            return
        }

        if cardView.superview !== self {
            for sub in subviews {
                sub.removeFromSuperview()
            }
            cardView.translatesAutoresizingMaskIntoConstraints = false
            addSubview(cardView)
            let top = cardView.topAnchor.constraint(equalTo: topAnchor)
            let bottom = cardView.bottomAnchor.constraint(equalTo: bottomAnchor)
            cardTopConstraint = top
            cardBottomConstraint = bottom
            NSLayoutConstraint.activate([
                top,
                bottom,
                cardView.leadingAnchor.constraint(equalTo: leadingAnchor),
                cardView.trailingAnchor.constraint(equalTo: trailingAnchor)
            ])
        }

        let tv: GofastrBlockTextView
        if let existing = self.textView {
            tv = existing
            if tv.superview !== cardView {
                tv.translatesAutoresizingMaskIntoConstraints = false
                cardView.addSubview(tv)
            }
        } else {
            let created = GofastrBlockTextView()
            created.translatesAutoresizingMaskIntoConstraints = false
            cardView.addSubview(created)
            self.textView = created
            tv = created
        }

        for sub in cardView.subviews where sub !== tv {
            sub.removeFromSuperview()
        }

        let previousRange = tv.selectedRange
        if tv.text != block.text {
            tv.text = block.text
        }
        tv.isEditable = editable
        tv.delegate = delegate
        tv.inputAccessoryView = editable ? toolbar : nil
        tv.onBackspaceAtStart = onBackspaceAtStart
        tv.accessibilityIdentifier = "gofastr.blockeditor.block.\(block.kind.rawValue)"
        tv.accessibilityLabel = block.kind.menuTitle
        if block.kind == .heading1 || block.kind == .heading2 || block.kind == .heading3 {
            tv.accessibilityTraits.insert(.header)
        } else {
            tv.accessibilityTraits.remove(.header)
        }
        tv.autocorrectionType = block.kind == .code ? .no : .default
        tv.autocapitalizationType = block.kind == .code ? .none : .sentences
        tv.smartQuotesType = block.kind == .code ? .no : .default
        tv.smartDashesType = block.kind == .code ? .no : .default
        tv.setPlaceholderFont(GofastrInlineStyler.baseFont(for: block.kind))
        if showPlaceholder && editable {
            tv.placeholderText = Self.placeholder(for: block.kind, customParagraphPlaceholder: customParagraphPlaceholder)
        } else {
            tv.placeholderText = nil
        }
        GofastrInlineStyler.styleLive(textStorage: tv.textStorage, kind: block.kind, checked: block.checked, accent: tintColor)
        tv.typingAttributes = GofastrInlineStyler.baseAttributes(for: block.kind, checked: block.checked)
        if preserveSelection {
            let maxLen = (tv.text as NSString?)?.length ?? 0
            let loc = min(max(0, previousRange.location), maxLen)
            let len = min(max(0, previousRange.length), maxLen - loc)
            tv.selectedRange = NSRange(location: loc, length: len)
        }
        tv.updatePlaceholder()

        cardView.backgroundColor = .clear
        cardView.layer.cornerRadius = 0
        cardView.layer.borderWidth = 0
        cardView.borderColorProvider = { .clear }
        cardView.layer.borderColor = UIColor.clear.cgColor
        cardTopConstraint?.constant = 0
        cardBottomConstraint?.constant = 0

        switch block.kind {
        case .heading1:
            dynamicConstraints = embedTextConstraints(tv, in: cardView, insets: UIEdgeInsets(top: 10, left: 0, bottom: 2, right: 0))
        case .heading2:
            dynamicConstraints = embedTextConstraints(tv, in: cardView, insets: UIEdgeInsets(top: 8, left: 0, bottom: 2, right: 0))
        case .heading3:
            dynamicConstraints = embedTextConstraints(tv, in: cardView, insets: UIEdgeInsets(top: 6, left: 0, bottom: 1, right: 0))
        case .paragraph:
            dynamicConstraints = embedTextConstraints(tv, in: cardView, insets: UIEdgeInsets(top: 2, left: 0, bottom: 2, right: 0))
        case .todo:
            let btn = UIButton(type: .custom)
            btn.translatesAutoresizingMaskIntoConstraints = false
            btn.accessibilityIdentifier = "gofastr.blockeditor.checkbox"
            btn.accessibilityLabel = block.checked ? "Completed checklist item" : "Incomplete checklist item"
            btn.isEnabled = editable
            let toggleHandler = onToggleCheck
            btn.addAction(UIAction { _ in
                UIImpactFeedbackGenerator(style: .light).impactOccurred()
                toggleHandler()
            }, for: .touchUpInside)
            styleCheckbox(btn, checked: block.checked)
            self.checkboxButton = btn

            cardView.addSubview(btn)
            dynamicConstraints = [
                btn.leadingAnchor.constraint(equalTo: cardView.leadingAnchor),
                btn.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 1),
                btn.widthAnchor.constraint(equalToConstant: 24),
                btn.heightAnchor.constraint(equalToConstant: 24),

                tv.leadingAnchor.constraint(equalTo: btn.trailingAnchor, constant: 10),
                tv.trailingAnchor.constraint(equalTo: cardView.trailingAnchor),
                tv.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 2),
                tv.bottomAnchor.constraint(equalTo: cardView.bottomAnchor, constant: -2),
                cardView.heightAnchor.constraint(greaterThanOrEqualToConstant: 28)
            ]

        case .bullet:
            let dot = UIView()
            dot.backgroundColor = tintColor
            dot.layer.cornerRadius = 3
            dot.translatesAutoresizingMaskIntoConstraints = false
            cardView.addSubview(dot)
            dynamicConstraints = [
                dot.leadingAnchor.constraint(equalTo: cardView.leadingAnchor, constant: 7),
                dot.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 10),
                dot.widthAnchor.constraint(equalToConstant: 6),
                dot.heightAnchor.constraint(equalToConstant: 6),

                tv.leadingAnchor.constraint(equalTo: dot.trailingAnchor, constant: 11),
                tv.trailingAnchor.constraint(equalTo: cardView.trailingAnchor),
                tv.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 2),
                tv.bottomAnchor.constraint(equalTo: cardView.bottomAnchor, constant: -2)
            ]

        case .numbered:
            let num = UILabel()
            num.text = "\(numberIndex)."
            num.font = UIFont.monospacedSystemFont(ofSize: 15, weight: .semibold)
            num.textColor = .secondaryLabel
            num.textAlignment = .right
            num.translatesAutoresizingMaskIntoConstraints = false
            self.numberLabel = num
            cardView.addSubview(num)
            dynamicConstraints = [
                num.leadingAnchor.constraint(equalTo: cardView.leadingAnchor),
                num.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 3),
                num.widthAnchor.constraint(greaterThanOrEqualToConstant: 24),

                tv.leadingAnchor.constraint(equalTo: num.trailingAnchor, constant: 8),
                tv.trailingAnchor.constraint(equalTo: cardView.trailingAnchor),
                tv.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 2),
                tv.bottomAnchor.constraint(equalTo: cardView.bottomAnchor, constant: -2)
            ]

        case .quote:
            cardView.backgroundColor = .secondarySystemBackground
            cardView.layer.cornerRadius = 11
            cardView.layer.cornerCurve = .continuous
            cardTopConstraint?.constant = 3
            cardBottomConstraint?.constant = -3

            let bar = UIView()
            bar.backgroundColor = tintColor
            bar.layer.cornerRadius = 1.75
            bar.translatesAutoresizingMaskIntoConstraints = false
            cardView.addSubview(bar)
            dynamicConstraints = [
                bar.leadingAnchor.constraint(equalTo: cardView.leadingAnchor, constant: 11),
                bar.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 11),
                bar.bottomAnchor.constraint(equalTo: cardView.bottomAnchor, constant: -11),
                bar.widthAnchor.constraint(equalToConstant: 3.5),

                tv.leadingAnchor.constraint(equalTo: bar.trailingAnchor, constant: 11),
                tv.trailingAnchor.constraint(equalTo: cardView.trailingAnchor, constant: -13),
                tv.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 11),
                tv.bottomAnchor.constraint(equalTo: cardView.bottomAnchor, constant: -11)
            ]

        case .callout:
            cardView.backgroundColor = tintColor.withAlphaComponent(0.1)
            cardView.layer.cornerRadius = 12
            cardView.layer.cornerCurve = .continuous
            cardView.layer.borderWidth = 0.75
            cardView.borderColorProvider = { [weak self] in (self?.tintColor ?? .separator).withAlphaComponent(0.35) }
            cardView.layer.borderColor = cardView.borderColorProvider().resolvedColor(with: traitCollection).cgColor
            cardTopConstraint?.constant = 4
            cardBottomConstraint?.constant = -4

            let icon = UIImageView(image: UIImage(systemName: "lightbulb.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 15, weight: .semibold)))
            icon.tintColor = tintColor
            icon.translatesAutoresizingMaskIntoConstraints = false
            icon.setContentHuggingPriority(.required, for: .horizontal)
            cardView.addSubview(icon)
            dynamicConstraints = [
                icon.leadingAnchor.constraint(equalTo: cardView.leadingAnchor, constant: 12),
                icon.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 12),
                icon.widthAnchor.constraint(equalToConstant: 20),
                icon.heightAnchor.constraint(equalToConstant: 20),

                tv.leadingAnchor.constraint(equalTo: icon.trailingAnchor, constant: 10),
                tv.trailingAnchor.constraint(equalTo: cardView.trailingAnchor, constant: -12),
                tv.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 11),
                tv.bottomAnchor.constraint(equalTo: cardView.bottomAnchor, constant: -11)
            ]

        case .code:
            cardView.backgroundColor = .secondarySystemBackground
            cardView.layer.cornerRadius = 12
            cardView.layer.cornerCurve = .continuous
            cardView.layer.borderWidth = 0.75
            cardView.borderColorProvider = { .separator }
            cardView.layer.borderColor = UIColor.separator.resolvedColor(with: traitCollection).cgColor
            cardTopConstraint?.constant = 4
            cardBottomConstraint?.constant = -4

            let badge = UILabel()
            badge.text = block.language.isEmpty ? "CODE" : block.language.uppercased()
            badge.font = UIFont.monospacedSystemFont(ofSize: 10, weight: .bold)
            badge.textColor = .tertiaryLabel
            badge.translatesAutoresizingMaskIntoConstraints = false
            cardView.addSubview(badge)
            dynamicConstraints = [
                badge.topAnchor.constraint(equalTo: cardView.topAnchor, constant: 9),
                badge.leadingAnchor.constraint(equalTo: cardView.leadingAnchor, constant: 12),

                tv.topAnchor.constraint(equalTo: badge.bottomAnchor, constant: 5),
                tv.leadingAnchor.constraint(equalTo: cardView.leadingAnchor, constant: 12),
                tv.trailingAnchor.constraint(equalTo: cardView.trailingAnchor, constant: -12),
                tv.bottomAnchor.constraint(equalTo: cardView.bottomAnchor, constant: -11)
            ]

        case .divider:
            break
        }

        NSLayoutConstraint.activate(dynamicConstraints)
        tv.invalidateIntrinsicContentSize()
        invalidateIntrinsicContentSize()
    }

    func updateTextInPlace(_ text: String, checked: Bool) {
        guard let tv = textView else { return }
        if tv.text != text {
            tv.text = text
        }
        GofastrInlineStyler.styleLive(textStorage: tv.textStorage, kind: kind, checked: checked, accent: tintColor)
        tv.typingAttributes = GofastrInlineStyler.baseAttributes(for: kind, checked: checked)
        tv.updatePlaceholder()
        tv.invalidateIntrinsicContentSize()
    }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        if let btn = checkboxButton {
            styleCheckbox(btn, checked: isCheckedState)
        }
    }

    func updateChecked(_ checked: Bool) {
        isCheckedState = checked
        guard let btn = checkboxButton, let tv = textView else { return }
        styleCheckbox(btn, checked: checked)
        btn.accessibilityLabel = checked ? "Completed checklist item" : "Incomplete checklist item"
        GofastrInlineStyler.styleLive(textStorage: tv.textStorage, kind: .todo, checked: checked, accent: tintColor)
        tv.typingAttributes = GofastrInlineStyler.baseAttributes(for: .todo, checked: checked)
    }

    func updateNumber(_ index: Int) {
        numberLabel?.text = "\(index)."
    }

    private func styleCheckbox(_ btn: UIButton, checked: Bool) {
        btn.layer.cornerRadius = 6.5
        btn.layer.cornerCurve = .continuous
        if checked {
            btn.backgroundColor = tintColor
            btn.layer.borderWidth = 0
            btn.setImage(UIImage(systemName: "checkmark", withConfiguration: UIImage.SymbolConfiguration(pointSize: 12, weight: .bold)), for: .normal)
            btn.tintColor = .systemBackground
        } else {
            btn.backgroundColor = .systemBackground
            btn.layer.borderWidth = 1.5
            btn.layer.borderColor = UIColor.opaqueSeparator.resolvedColor(with: traitCollection).cgColor
            btn.setImage(nil, for: .normal)
        }
    }

    private func embedTextConstraints(_ tv: UITextView, in container: UIView, insets: UIEdgeInsets) -> [NSLayoutConstraint] {
        [
            tv.topAnchor.constraint(equalTo: container.topAnchor, constant: insets.top),
            tv.bottomAnchor.constraint(equalTo: container.bottomAnchor, constant: -insets.bottom),
            tv.leadingAnchor.constraint(equalTo: container.leadingAnchor, constant: insets.left),
            tv.trailingAnchor.constraint(equalTo: container.trailingAnchor, constant: -insets.right)
        ]
    }

    private func buildDivider(editable: Bool, onDelete: @escaping () -> Void) {
        let rule = UIView()
        rule.backgroundColor = .separator
        rule.translatesAutoresizingMaskIntoConstraints = false
        addSubview(rule)

        if editable {
            let del = UIButton(type: .system)
            del.setImage(UIImage(systemName: "xmark.circle.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 16, weight: .medium)), for: .normal)
            del.tintColor = .tertiaryLabel
            del.accessibilityIdentifier = "gofastr.blockeditor.divider.delete"
            del.accessibilityLabel = "Remove divider"
            del.translatesAutoresizingMaskIntoConstraints = false
            del.addAction(UIAction { _ in
                UIImpactFeedbackGenerator(style: .light).impactOccurred()
                onDelete()
            }, for: .touchUpInside)
            addSubview(del)
            dynamicConstraints = [
                heightAnchor.constraint(equalToConstant: 30),
                rule.leadingAnchor.constraint(equalTo: leadingAnchor),
                rule.trailingAnchor.constraint(equalTo: del.leadingAnchor, constant: -8),
                rule.centerYAnchor.constraint(equalTo: centerYAnchor),
                rule.heightAnchor.constraint(equalToConstant: 1),
                del.trailingAnchor.constraint(equalTo: trailingAnchor),
                del.centerYAnchor.constraint(equalTo: centerYAnchor),
                del.widthAnchor.constraint(equalToConstant: 24),
                del.heightAnchor.constraint(equalToConstant: 24)
            ]
        } else {
            dynamicConstraints = [
                heightAnchor.constraint(equalToConstant: 22),
                rule.leadingAnchor.constraint(equalTo: leadingAnchor),
                rule.trailingAnchor.constraint(equalTo: trailingAnchor),
                rule.centerYAnchor.constraint(equalTo: centerYAnchor),
                rule.heightAnchor.constraint(equalToConstant: 1)
            ]
        }
        NSLayoutConstraint.activate(dynamicConstraints)
    }

    static func placeholder(for kind: GofastrBlockKind, customParagraphPlaceholder: String?) -> String {
        switch kind {
        case .heading1:  return "Heading 1"
        case .heading2:  return "Heading 2"
        case .heading3:  return "Heading 3"
        case .todo:      return "To-do item"
        case .bullet:    return "List item"
        case .numbered:  return "List item"
        case .quote:     return "Write a quote…"
        case .callout:   return "Write a callout note…"
        case .code:      return "Paste or type code…"
        case .paragraph: return (customParagraphPlaceholder?.isEmpty == false) ? customParagraphPlaceholder! : "Type '/' for commands…"
        case .divider:   return ""
        }
    }
}

private final class GofastrBlockEditorController: NSObject, MobileComponentExtensionView, UITextViewDelegate {
    private let root = UIStackView()
    private let eyebrowStack = UIStackView()
    private let badgeContainer = UIView()
    private let badgeLabel = UILabel()
    private let statusPill = UIView()
    private let statusDot = UIView()
    private let statusLabel = UILabel()
    private let saveButton = UIButton(type: .system)
    private let titleView = GofastrBlockTextView()
    private let subtitleLabel = UILabel()
    private let blocksStack = UIStackView()
    private let addRow = UIStackView()
    private let toolbar = GofastrBlockEditorToolbar()

    private let saveCoordinator = GofastrBlockEditorSaveCoordinator()
    private var document: GofastrBlockEditorDocument
    private var emit: (String) -> Void
    private var disposed = false

    private var blocks: [GofastrEditorBlock] = []
    private var rowViews: [UUID: GofastrBlockRowView] = [:]
    private var activeBlockID: UUID?
    private var currentTitle: String
    private var savedTitle: String
    private var savedMarkdown: String
    private var isPresentingSlash = false
    private weak var activeSlashMenu: GofastrSlashMenuController?

    var view: UIView { root }

    init(document: GofastrBlockEditorDocument, compact: Bool, emit: @escaping (String) -> Void) {
        self.document = document
        self.emit = emit
        self.currentTitle = document.title ?? ""
        self.savedTitle = document.title ?? ""
        self.blocks = GofastrBlockMarkdown.parse(document.markdown ?? "", ensureNonEmpty: !document.isReadOnly)
        self.savedMarkdown = GofastrBlockMarkdown.render(self.blocks)
        super.init()

        root.axis = .vertical
        root.spacing = compact ? 10 : 14
        root.backgroundColor = .systemBackground
        root.accessibilityIdentifier = "gofastr.blockeditor.root"

        configureToolbar()
        toolbar.setBlockControlsEnabled(false)
        buildLayout()
        applyChrome()
        rebuildBlockViews(focusID: nil)
        updateDirtyStatus()
        NotificationCenter.default.addObserver(
            self,
            selector: #selector(handleSceneDidEnterBackground(_:)),
            name: UIScene.didEnterBackgroundNotification,
            object: nil
        )
    }

    @objc private func handleSceneDidEnterBackground(_ notice: Notification) {
        cancelInFlightSave()
        updateDirtyStatus()
    }

    func update(payload: String, emit: @escaping (String) -> Void) throws {
        let next = try GofastrBlockEditorDocument.decode(payload)
        self.emit = emit

        let sameDocument = next.id == document.id
        let modeChanged = next.isReadOnly != document.isReadOnly
        let sessionChanged = (next.saveSession ?? "") != (document.saveSession ?? "")
        let currentlyEditing = isActivelyEditing()
        let dirty = isDirty()

        document = next
        if sessionChanged && saveCoordinator.isSaving {
            cancelInFlightSave()
        }
        applyChrome()

        if sameDocument && !modeChanged && !next.isReadOnly && (dirty || currentlyEditing || saveCoordinator.isSaving) {
            return
        }

        let nextTitle = next.title ?? ""
        let nextBlocks = GofastrBlockMarkdown.parse(next.markdown ?? "", ensureNonEmpty: !next.isReadOnly)
        let nextMarkdown = GofastrBlockMarkdown.render(nextBlocks)

        if sameDocument && !modeChanged && nextTitle == savedTitle && nextMarkdown == savedMarkdown {
            return
        }

        cancelInFlightSave()
        dismissSlashMenuIfNeeded()
        currentTitle = nextTitle
        savedTitle = nextTitle
        blocks = nextBlocks
        savedMarkdown = nextMarkdown
        activeBlockID = nil
        toolbar.setBlockControlsEnabled(false)
        titleView.text = currentTitle
        titleView.isEditable = !next.isReadOnly
        titleView.inputAccessoryView = next.isReadOnly ? nil : toolbar
        titleView.updatePlaceholder()
        rebuildBlockViews(focusID: nil)
        updateDirtyStatus()
    }

    func dispose() {
        guard !disposed else { return }
        disposed = true
        NotificationCenter.default.removeObserver(self)
        saveCoordinator.dispose(bridge: GofastrBlockEditorComponent.bridge)
        saveButton.isEnabled = false
        dismissSlashMenuIfNeeded()
        root.endEditing(true)
        emit = { _ in }
    }

    deinit {
        disposed = true
        NotificationCenter.default.removeObserver(self)
        saveCoordinator.dispose(bridge: GofastrBlockEditorComponent.bridge)
        let presentedMenu = activeSlashMenu
        activeSlashMenu = nil
        if let presentedMenu {
            if Thread.isMainThread {
                if presentedMenu.presentingViewController != nil {
                    presentedMenu.dismiss(animated: false)
                }
            } else {
                DispatchQueue.main.async {
                    if presentedMenu.presentingViewController != nil {
                        presentedMenu.dismiss(animated: false)
                    }
                }
            }
        }
    }

    private func cancelInFlightSave() {
        saveCoordinator.cancelInFlightSave(bridge: GofastrBlockEditorComponent.bridge)
        saveButton.isEnabled = canSaveNow()
    }

    private func canSaveNow() -> Bool {
        document.canSave && GofastrBlockEditorComponent.bridge != nil
    }

    private func dismissSlashMenuIfNeeded() {
        isPresentingSlash = false
        if let menu = activeSlashMenu {
            activeSlashMenu = nil
            if menu.presentingViewController != nil {
                menu.dismiss(animated: false)
            }
        }
    }

    private func isActivelyEditing() -> Bool {
        if titleView.isFirstResponder { return true }
        return rowViews.values.contains { $0.textView?.isFirstResponder == true }
    }

    private func isDirty() -> Bool {
        let currentMD = GofastrBlockMarkdown.render(blocks)
        return currentTitle.trimmingCharacters(in: .whitespacesAndNewlines) != savedTitle.trimmingCharacters(in: .whitespacesAndNewlines)
            || currentMD != savedMarkdown
    }

    // MARK: - Layout & Chrome

    private func buildLayout() {
        badgeContainer.backgroundColor = .secondarySystemBackground
        badgeContainer.layer.cornerRadius = 8
        badgeContainer.layer.cornerCurve = .continuous
        badgeLabel.font = UIFont.monospacedSystemFont(ofSize: 11.5, weight: .semibold)
        badgeLabel.textColor = .secondaryLabel
        badgeLabel.translatesAutoresizingMaskIntoConstraints = false
        badgeContainer.addSubview(badgeLabel)
        NSLayoutConstraint.activate([
            badgeLabel.topAnchor.constraint(equalTo: badgeContainer.topAnchor, constant: 4),
            badgeLabel.bottomAnchor.constraint(equalTo: badgeContainer.bottomAnchor, constant: -4),
            badgeLabel.leadingAnchor.constraint(equalTo: badgeContainer.leadingAnchor, constant: 8),
            badgeLabel.trailingAnchor.constraint(equalTo: badgeContainer.trailingAnchor, constant: -8)
        ])

        statusPill.layer.cornerRadius = 10
        statusPill.layer.cornerCurve = .continuous
        statusPill.accessibilityIdentifier = "gofastr.blockeditor.status"
        statusPill.isAccessibilityElement = true
        statusPill.accessibilityLabel = "Save status"
        statusDot.layer.cornerRadius = 3
        statusDot.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            statusDot.widthAnchor.constraint(equalToConstant: 6),
            statusDot.heightAnchor.constraint(equalToConstant: 6)
        ])
        statusLabel.font = UIFont.systemFont(ofSize: 12, weight: .semibold)
        let statusRow = UIStackView(arrangedSubviews: [statusDot, statusLabel])
        statusRow.axis = .horizontal
        statusRow.alignment = .center
        statusRow.spacing = 5
        statusRow.translatesAutoresizingMaskIntoConstraints = false
        statusPill.addSubview(statusRow)
        NSLayoutConstraint.activate([
            statusRow.topAnchor.constraint(equalTo: statusPill.topAnchor, constant: 4),
            statusRow.bottomAnchor.constraint(equalTo: statusPill.bottomAnchor, constant: -4),
            statusRow.leadingAnchor.constraint(equalTo: statusPill.leadingAnchor, constant: 8.5),
            statusRow.trailingAnchor.constraint(equalTo: statusPill.trailingAnchor, constant: -8.5)
        ])

        var saveConfig = UIButton.Configuration.filled()
        saveConfig.title = "Save"
        saveConfig.cornerStyle = .capsule
        saveConfig.contentInsets = NSDirectionalEdgeInsets(top: 5, leading: 12, bottom: 5, trailing: 12)
        saveConfig.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { incoming in
            var out = incoming
            out.font = UIFont.systemFont(ofSize: 12.5, weight: .semibold)
            return out
        }
        saveButton.configuration = saveConfig
        saveButton.accessibilityIdentifier = "gofastr.blockeditor.save"
        saveButton.accessibilityLabel = "Save document"
        saveButton.addAction(UIAction { [weak self] _ in self?.triggerSave() }, for: .touchUpInside)

        let spacer = UIView()
        spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)

        eyebrowStack.axis = .horizontal
        eyebrowStack.alignment = .center
        eyebrowStack.spacing = 8
        eyebrowStack.addArrangedSubview(badgeContainer)
        eyebrowStack.addArrangedSubview(spacer)
        eyebrowStack.addArrangedSubview(statusPill)
        eyebrowStack.addArrangedSubview(saveButton)
        root.addArrangedSubview(eyebrowStack)

        let titleFont = UIFont.systemFont(ofSize: 27, weight: .bold)
        titleView.font = titleFont
        titleView.textColor = .label
        titleView.text = currentTitle
        titleView.isEditable = !document.isReadOnly
        titleView.returnKeyType = .next
        titleView.delegate = self
        titleView.placeholderText = "Untitled"
        titleView.setPlaceholderFont(titleFont)
        titleView.accessibilityIdentifier = "gofastr.blockeditor.title"
        titleView.accessibilityLabel = "Document title"
        titleView.inputAccessoryView = document.isReadOnly ? nil : toolbar
        root.addArrangedSubview(titleView)

        subtitleLabel.font = UIFont.systemFont(ofSize: 13, weight: .medium)
        subtitleLabel.textColor = .secondaryLabel
        subtitleLabel.numberOfLines = 0
        root.addArrangedSubview(subtitleLabel)

        let separator = UIView()
        separator.backgroundColor = .separator
        separator.heightAnchor.constraint(equalToConstant: 0.75).isActive = true
        root.addArrangedSubview(separator)

        blocksStack.axis = .vertical
        blocksStack.spacing = 6
        root.addArrangedSubview(blocksStack)

        let addBtn = UIButton(type: .system)
        var addCfg = UIButton.Configuration.tinted()
        addCfg.title = "Add block"
        addCfg.image = UIImage(systemName: "plus", withConfiguration: UIImage.SymbolConfiguration(pointSize: 12.5, weight: .bold))
        addCfg.imagePadding = 6
        addCfg.cornerStyle = .capsule
        addCfg.contentInsets = NSDirectionalEdgeInsets(top: 8, leading: 13, bottom: 8, trailing: 14)
        addCfg.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { incoming in
            var out = incoming
            out.font = UIFont.systemFont(ofSize: 13.5, weight: .semibold)
            return out
        }
        addBtn.configuration = addCfg
        addBtn.accessibilityIdentifier = "gofastr.blockeditor.add_block"
        addBtn.accessibilityLabel = "Add block"
        addBtn.addAction(UIAction { [weak self] _ in self?.presentSlashMenu(replacingSlash: false) }, for: .touchUpInside)

        let hint = UILabel()
        hint.text = "or type / on any line"
        hint.font = UIFont.systemFont(ofSize: 12.5, weight: .regular)
        hint.textColor = .tertiaryLabel

        let addSpacer = UIView()
        addSpacer.setContentHuggingPriority(.defaultLow, for: .horizontal)

        addRow.axis = .horizontal
        addRow.alignment = .center
        addRow.spacing = 10
        addRow.addArrangedSubview(addBtn)
        addRow.addArrangedSubview(hint)
        addRow.addArrangedSubview(addSpacer)
        root.addArrangedSubview(addRow)
    }

    private func applyChrome() {
        let badge = document.badge ?? ""
        badgeLabel.text = badge
        badgeContainer.isHidden = badge.isEmpty

        let subtitle = document.subtitle ?? ""
        subtitleLabel.text = subtitle
        subtitleLabel.isHidden = subtitle.isEmpty

        let hasSave = canSaveNow()
        saveButton.isHidden = !hasSave
        saveButton.isEnabled = hasSave && !saveCoordinator.isSaving
        addRow.isHidden = document.isReadOnly
    }

    private func updateDirtyStatus() {
        if saveCoordinator.isSaving {
            updateStatusPill(text: "Saving…", color: .systemOrange)
            return
        }
        if document.isReadOnly {
            updateStatusPill(text: "Read only", color: .secondaryLabel)
            return
        }
        if !canSaveNow() {
            updateStatusPill(text: isDirty() ? "Unsaved draft" : "Draft", color: .secondaryLabel)
            return
        }
        if isDirty() {
            updateStatusPill(text: "Unsaved changes", color: .systemOrange)
        } else {
            updateStatusPill(text: "Saved", color: .systemGreen)
        }
    }

    private func updateStatusPill(text: String, color: UIColor) {
        statusDot.backgroundColor = color
        statusLabel.text = text
        statusLabel.textColor = color
        statusPill.backgroundColor = color.withAlphaComponent(0.14)
        statusPill.accessibilityValue = text
    }

    private func configureToolbar() {
        toolbar.onSlashMenu = { [weak self] in self?.presentSlashMenu(replacingSlash: false) }
        toolbar.onCycleHeading = { [weak self] in self?.cycleHeadingOnActiveBlock() }
        toolbar.onBold = { [weak self] in self?.wrapSelection(with: "**") }
        toolbar.onItalic = { [weak self] in self?.wrapSelection(with: "*") }
        toolbar.onInlineCode = { [weak self] in self?.wrapSelection(with: "`") }
        toolbar.onToggleTodo = { [weak self] in self?.toggleActiveBlockKind(.todo) }
        toolbar.onToggleBullet = { [weak self] in self?.toggleActiveBlockKind(.bullet) }
        toolbar.onToggleQuote = { [weak self] in self?.toggleActiveBlockKind(.quote) }
        toolbar.onToggleCallout = { [weak self] in self?.toggleActiveBlockKind(.callout) }
        toolbar.onMoveUp = { [weak self] in self?.moveActiveBlock(delta: -1) }
        toolbar.onMoveDown = { [weak self] in self?.moveActiveBlock(delta: 1) }
        toolbar.onDeleteBlock = { [weak self] in
            guard let self, let idx = self.activeBlockIndex() else { return }
            self.deleteBlock(blockID: self.blocks[idx].id)
        }
        toolbar.onDone = { [weak self] in self?.root.endEditing(true) }
    }

    // MARK: - Save Support

    private func triggerSave() {
        guard !disposed, canSaveNow(), !saveCoordinator.isSaving else { return }
        let rendered = GofastrBlockMarkdown.render(blocks)
        let titleSnapshot = currentTitle
        saveCoordinator.startSave(
            readOnly: document.isReadOnly,
            session: document.saveSession,
            title: titleSnapshot,
            markdown: rendered,
            bridge: GofastrBlockEditorComponent.bridge,
            onStart: { [weak self] in
                guard let self else { return }
                self.saveButton.isEnabled = false
                self.updateDirtyStatus()
            },
            onComplete: { [weak self] ok, title, markdown in
                guard let self, !self.disposed else { return }
                self.saveButton.isEnabled = self.canSaveNow()
                if ok {
                    self.savedTitle = title
                    self.savedMarkdown = markdown
                    self.updateDirtyStatus()
                    UIAccessibility.post(notification: .announcement, argument: "Document saved")
                } else {
                    self.updateStatusPill(text: "Save failed", color: .systemRed)
                    UIAccessibility.post(notification: .announcement, argument: "Save failed")
                }
            }
        )
    }

    // MARK: - Block Stack Management

    private func numberIndex(for index: Int) -> Int {
        guard blocks.indices.contains(index), blocks[index].kind == .numbered else { return 0 }
        var count = 0
        var i = index
        while i >= 0 && blocks[i].kind == .numbered {
            count += 1
            i -= 1
        }
        return count
    }

    private func makeRowView(for block: GofastrEditorBlock, numberIndex: Int, showPlaceholder: Bool) -> GofastrBlockRowView {
        GofastrBlockRowView(
            block: block,
            numberIndex: numberIndex,
            editable: !document.isReadOnly,
            showPlaceholder: showPlaceholder,
            customParagraphPlaceholder: document.placeholder,
            toolbar: toolbar,
            delegate: self,
            onToggleCheck: { [weak self] in self?.toggleCheck(blockID: block.id) },
            onDeleteDivider: { [weak self] in self?.deleteBlock(blockID: block.id) },
            onBackspaceAtStart: { [weak self] in self?.handleBackspaceAtStart(blockID: block.id) }
        )
    }

    private func focusRow(blockID: UUID, cursorLocation: Int? = nil) {
        guard let tv = rowViews[blockID]?.textView else { return }
        activeBlockID = blockID
        toolbar.setBlockControlsEnabled(true)
        if let block = blocks.first(where: { $0.id == blockID }) {
            toolbar.updateActiveKind(block.kind)
        }
        if !tv.isFirstResponder {
            tv.becomeFirstResponder()
        }
        let maxLen = (tv.text as NSString?)?.length ?? 0
        let loc = min(max(0, cursorLocation ?? maxLen), maxLen)
        tv.selectedRange = NSRange(location: loc, length: 0)
        scrollCaretIntoView(tv)
    }

    private func insertRowInPlace(block: GofastrEditorBlock, at idx: Int, focus: Bool, cursorLocation: Int = 0) {
        let clampedIndex = min(max(0, idx), blocks.count)
        blocks.insert(block, at: clampedIndex)
        let row = makeRowView(
            for: block,
            numberIndex: numberIndex(for: clampedIndex),
            showPlaceholder: focus || block.kind != .paragraph || blocks.count == 1
        )
        rowViews[block.id] = row
        blocksStack.insertArrangedSubview(row, at: clampedIndex)
        refreshNumbers()
        if focus {
            focusRow(blockID: block.id, cursorLocation: cursorLocation)
        }
    }

    private func reconfigureRowInPlace(at idx: Int, cursorLocation: Int? = nil, focus: Bool = true) {
        guard blocks.indices.contains(idx) else { return }
        let block = blocks[idx]
        guard let row = rowViews[block.id] else {
            rebuildBlockViews(focusID: focus ? block.id : nil, cursorLocation: cursorLocation)
            return
        }
        let showPlaceholder = (idx == 0 && blocks.count == 1) || focus || (block.id == activeBlockID) || block.kind != .paragraph
        row.reconfigure(
            block: block,
            numberIndex: numberIndex(for: idx),
            editable: !document.isReadOnly,
            showPlaceholder: showPlaceholder,
            customParagraphPlaceholder: document.placeholder,
            toolbar: toolbar,
            delegate: self,
            preserveSelection: cursorLocation == nil
        )
        refreshNumbers()
        if focus, let tv = row.textView {
            activeBlockID = block.id
            toolbar.setBlockControlsEnabled(true)
            toolbar.updateActiveKind(block.kind)
            if !tv.isFirstResponder {
                tv.becomeFirstResponder()
            }
            if let cursorLocation {
                let maxLen = (tv.text as NSString?)?.length ?? 0
                let loc = min(max(0, cursorLocation), maxLen)
                tv.selectedRange = NSRange(location: loc, length: 0)
            }
            scrollCaretIntoView(tv)
        }
    }

    private func removeRowInPlace(at idx: Int) {
        guard blocks.indices.contains(idx) else { return }
        let removed = blocks.remove(at: idx)
        if let row = rowViews.removeValue(forKey: removed.id) {
            blocksStack.removeArrangedSubview(row)
            row.removeFromSuperview()
        }
        refreshNumbers()
    }

    private func rebuildBlockViews(focusID: UUID?, cursorLocation: Int? = nil) {
        for v in blocksStack.arrangedSubviews {
            blocksStack.removeArrangedSubview(v)
            v.removeFromSuperview()
        }
        rowViews.removeAll()

        var numCounter = 0
        for (idx, block) in blocks.enumerated() {
            if block.kind == .numbered { numCounter += 1 } else { numCounter = 0 }
            let showPlaceholder = (idx == 0 && blocks.count == 1) || (block.id == focusID) || block.kind != .paragraph
            let row = makeRowView(for: block, numberIndex: numCounter, showPlaceholder: showPlaceholder)
            rowViews[block.id] = row
            blocksStack.addArrangedSubview(row)
        }

        if let focusID {
            focusRow(blockID: focusID, cursorLocation: cursorLocation)
        }
    }

    private func refreshNumbers() {
        var num = 0
        for block in blocks {
            if block.kind == .numbered {
                num += 1
                rowViews[block.id]?.updateNumber(num)
            } else {
                num = 0
            }
        }
    }

    private func index(for textView: UITextView) -> Int? {
        for (idx, block) in blocks.enumerated() {
            if rowViews[block.id]?.textView === textView {
                return idx
            }
        }
        return nil
    }

    private func activeBlockIndex() -> Int? {
        guard let activeBlockID else { return nil }
        return blocks.firstIndex(where: { $0.id == activeBlockID })
    }

    // MARK: - UITextViewDelegate

    func textViewDidBeginEditing(_ textView: UITextView) {
        if textView === titleView {
            activeBlockID = nil
            toolbar.setBlockControlsEnabled(false)
            return
        }
        if let idx = index(for: textView) {
            activeBlockID = blocks[idx].id
            toolbar.setBlockControlsEnabled(true)
            toolbar.updateActiveKind(blocks[idx].kind)
            (textView as? GofastrBlockTextView)?.placeholderText = GofastrBlockRowView.placeholder(
                for: blocks[idx].kind,
                customParagraphPlaceholder: document.placeholder
            )
            (textView as? GofastrBlockTextView)?.updatePlaceholder()
        }
    }

    func textViewDidEndEditing(_ textView: UITextView) {
        if textView === titleView { return }
        if let idx = index(for: textView), blocks[idx].kind == .paragraph && blocks.count > 1 {
            (textView as? GofastrBlockTextView)?.placeholderText = nil
        }
    }

    func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText text: String) -> Bool {
        if textView === titleView && text == "\n" && textView.markedTextRange == nil {
            if let first = blocks.first {
                if first.kind == .divider {
                    guard blocks.count < GofastrBlockMarkdown.maximumBlocks else {
                        return false
                    }
                    let p = GofastrEditorBlock(kind: .paragraph)
                    insertRowInPlace(block: p, at: 0, focus: true, cursorLocation: 0)
                    updateDirtyStatus()
                } else {
                    focusRow(blockID: first.id, cursorLocation: 0)
                }
            } else {
                let p = GofastrEditorBlock(kind: .paragraph)
                insertRowInPlace(block: p, at: 0, focus: true, cursorLocation: 0)
                updateDirtyStatus()
            }
            return false
        }

        if text == "\n", textView.markedTextRange == nil, let idx = index(for: textView) {
            let block = blocks[idx]
            if block.kind == .code {
                return true
            }
            handleEnter(at: idx, textView: textView, range: range)
            return false
        }
        return true
    }

    func textViewDidChange(_ textView: UITextView) {
        if textView === titleView {
            currentTitle = textView.text ?? ""
            titleView.updatePlaceholder()
            updateDirtyStatus()
            return
        }

        guard let idx = index(for: textView) else { return }
        let raw = textView.text ?? ""
        blocks[idx].text = raw
        (textView as? GofastrBlockTextView)?.updatePlaceholder()

        if textView.markedTextRange == nil {
            if raw == "/" && blocks[idx].kind != .code && !isPresentingSlash {
                presentSlashMenu(replacingSlash: true)
                updateDirtyStatus()
                return
            }

            if blocks[idx].kind != .code, applyLiveShortcutIfMatched(at: idx, raw: raw) {
                updateDirtyStatus()
                return
            }

            let savedRange = textView.selectedRange
            GofastrInlineStyler.styleLive(
                textStorage: textView.textStorage,
                kind: blocks[idx].kind,
                checked: blocks[idx].checked,
                accent: root.tintColor
            )
            textView.selectedRange = savedRange
            textView.typingAttributes = GofastrInlineStyler.baseAttributes(for: blocks[idx].kind, checked: blocks[idx].checked)
        }

        textView.invalidateIntrinsicContentSize()
        updateDirtyStatus()
        scrollCaretIntoView(textView)
    }

    // MARK: - Smart Enter, Backspace & Shortcuts

    private func handleEnter(at idx: Int, textView: UITextView, range: NSRange) {
        let block = blocks[idx]
        let nsText = (textView.text ?? "") as NSString

        if nsText.length == 0 && block.kind != .paragraph {
            blocks[idx].kind = .paragraph
            blocks[idx].checked = false
            reconfigureRowInPlace(at: idx, cursorLocation: 0, focus: true)
            updateDirtyStatus()
            return
        }

        let before = nsText.substring(to: min(range.location, nsText.length))
        let afterStart = min(range.location + range.length, nsText.length)
        let after = nsText.substring(from: afterStart)
        guard blocks.count < GofastrBlockMarkdown.maximumBlocks else {
            return
        }
        blocks[idx].text = before
        rowViews[block.id]?.updateTextInPlace(before, checked: blocks[idx].checked)

        let nextKind: GofastrBlockKind = block.kind.isListKind ? block.kind : .paragraph
        let newBlock = GofastrEditorBlock(kind: nextKind, text: after, checked: false)
        insertRowInPlace(block: newBlock, at: idx + 1, focus: true, cursorLocation: 0)
        updateDirtyStatus()
    }

    private func handleBackspaceAtStart(blockID: UUID) {
        guard let idx = blocks.firstIndex(where: { $0.id == blockID }) else { return }
        let block = blocks[idx]

        if block.kind != .paragraph {
            blocks[idx].kind = .paragraph
            blocks[idx].checked = false
            reconfigureRowInPlace(at: idx, cursorLocation: 0, focus: true)
            updateDirtyStatus()
            return
        }

        if idx == 0 {
            if block.text.isEmpty {
                titleView.becomeFirstResponder()
            }
            return
        }

        if blocks[idx - 1].kind == .divider {
            removeRowInPlace(at: idx - 1)
            updateDirtyStatus()
            return
        }

        let prevID = blocks[idx - 1].id
        let joinOffset = (blocks[idx - 1].text as NSString).length
        blocks[idx - 1].text += block.text
        rowViews[prevID]?.updateTextInPlace(blocks[idx - 1].text, checked: blocks[idx - 1].checked)
        focusRow(blockID: prevID, cursorLocation: joinOffset)
        removeRowInPlace(at: idx)
        updateDirtyStatus()
    }

    private func applyLiveShortcutIfMatched(at idx: Int, raw: String) -> Bool {
        let shortcuts: [(String, GofastrBlockKind, Bool)] = [
            ("### ", .heading3, false),
            ("## ", .heading2, false),
            ("# ", .heading1, false),
            ("- [x] ", .todo, true),
            ("- [X] ", .todo, true),
            ("[x] ", .todo, true),
            ("- [ ] ", .todo, false),
            ("[] ", .todo, false),
            ("[ ] ", .todo, false),
            ("- ", .bullet, false),
            ("* ", .bullet, false),
            ("1. ", .numbered, false),
            ("!> ", .callout, false),
            ("> ", .quote, false)
        ]

        for (prefix, targetKind, checked) in shortcuts {
            if raw.hasPrefix(prefix) {
                blocks[idx].kind = targetKind
                blocks[idx].text = String(raw.dropFirst(prefix.count))
                blocks[idx].checked = checked
                reconfigureRowInPlace(at: idx, cursorLocation: 0, focus: true)
                return true
            }
        }

        let trimmed = raw.trimmingCharacters(in: .whitespaces)
        if trimmed == "---" {
            blocks[idx].kind = .divider
            blocks[idx].text = ""
            blocks[idx].checked = false
            if blocks.count < GofastrBlockMarkdown.maximumBlocks {
                let next = GofastrEditorBlock(kind: .paragraph)
                insertRowInPlace(block: next, at: idx + 1, focus: true, cursorLocation: 0)
            }
            reconfigureRowInPlace(at: idx, cursorLocation: nil, focus: false)
            return true
        }
        if trimmed == "```" {
            blocks[idx].kind = .code
            blocks[idx].text = ""
            reconfigureRowInPlace(at: idx, cursorLocation: 0, focus: true)
            return true
        }
        return false
    }

    // MARK: - Block Commands

    private func toggleCheck(blockID: UUID) {
        guard let idx = blocks.firstIndex(where: { $0.id == blockID }) else { return }
        blocks[idx].checked.toggle()
        rowViews[blockID]?.updateChecked(blocks[idx].checked)
        updateDirtyStatus()
    }

    private func deleteBlock(blockID: UUID) {
        guard let idx = blocks.firstIndex(where: { $0.id == blockID }) else { return }
        if blocks.count == 1 {
            blocks[0].kind = .paragraph
            blocks[0].text = ""
            blocks[0].checked = false
            blocks[0].language = ""
            reconfigureRowInPlace(at: 0, cursorLocation: 0, focus: true)
            updateDirtyStatus()
            return
        }
        let neighborIdx = idx > 0 ? idx - 1 : idx + 1
        let neighborID = blocks[neighborIdx].id
        if blocks[neighborIdx].kind != .divider {
            focusRow(blockID: neighborID)
        }
        removeRowInPlace(at: idx)
        updateDirtyStatus()
    }

    private func cycleHeadingOnActiveBlock() {
        guard let idx = activeBlockIndex() else { return }
        let next: GofastrBlockKind
        switch blocks[idx].kind {
        case .heading1: next = .heading2
        case .heading2: next = .heading3
        case .heading3: next = .paragraph
        default:        next = .heading1
        }
        let loc = rowViews[blocks[idx].id]?.textView?.selectedRange.location
        blocks[idx].kind = next
        reconfigureRowInPlace(at: idx, cursorLocation: loc, focus: true)
        updateDirtyStatus()
    }

    private func toggleActiveBlockKind(_ kind: GofastrBlockKind) {
        guard let idx = activeBlockIndex() else { return }
        let loc = rowViews[blocks[idx].id]?.textView?.selectedRange.location
        blocks[idx].kind = blocks[idx].kind == kind ? .paragraph : kind
        if blocks[idx].kind != .todo { blocks[idx].checked = false }
        reconfigureRowInPlace(at: idx, cursorLocation: loc, focus: true)
        updateDirtyStatus()
    }

    private func wrapSelection(with delim: String) {
        guard let idx = activeBlockIndex(), let tv = rowViews[blocks[idx].id]?.textView else { return }
        let ns = (tv.text ?? "") as NSString
        let sel = tv.selectedRange
        let selected = ns.substring(with: sel)
        let replacement = delim + selected + delim
        let updated = ns.replacingCharacters(in: sel, with: replacement)
        blocks[idx].text = updated
        tv.text = updated
        GofastrInlineStyler.styleLive(textStorage: tv.textStorage, kind: blocks[idx].kind, checked: blocks[idx].checked, accent: root.tintColor)
        let newCursor = sel.length > 0
            ? sel.location + (replacement as NSString).length
            : sel.location + (delim as NSString).length
        tv.selectedRange = NSRange(location: newCursor, length: 0)
        tv.updatePlaceholder()
        updateDirtyStatus()
    }

    private func moveActiveBlock(delta: Int) {
        guard let idx = activeBlockIndex() else { return }
        let target = idx + delta
        guard target >= 0 && target < blocks.count else { return }
        let blockID = blocks[idx].id
        blocks.swapAt(idx, target)
        if let movedRow = rowViews[blockID] {
            blocksStack.insertArrangedSubview(movedRow, at: target)
            refreshNumbers()
            if let tv = movedRow.textView {
                scrollCaretIntoView(tv)
            }
        } else {
            rebuildBlockViews(focusID: blockID)
            refreshNumbers()
        }
        updateDirtyStatus()
    }

    private func presentSlashMenu(replacingSlash: Bool) {
        guard !disposed, !document.isReadOnly, !isPresentingSlash else { return }
        guard let presenter = nearestViewController(), presenter.presentedViewController == nil else { return }
        isPresentingSlash = true

        let targetIdx = activeBlockIndex()
        let curKind = targetIdx.map { blocks[$0].kind } ?? .paragraph
        let menu = GofastrSlashMenuController(
            currentKind: curKind,
            onSelect: { [weak self] chosenKind in
                guard let self, !self.disposed else { return }
                self.isPresentingSlash = false
                self.activeSlashMenu = nil
                self.applySlashChoice(chosenKind, targetIndex: targetIdx, replacingSlash: replacingSlash)
            },
            onCancel: { [weak self] in
                guard let self, !self.disposed else { return }
                self.isPresentingSlash = false
                self.activeSlashMenu = nil
                if let targetIdx, self.blocks.indices.contains(targetIdx) {
                    self.rowViews[self.blocks[targetIdx].id]?.textView?.becomeFirstResponder()
                }
            }
        )
        activeSlashMenu = menu
        presenter.present(menu, animated: true)
    }

    private func applySlashChoice(_ chosen: GofastrBlockKind, targetIndex: Int?, replacingSlash: Bool) {
        if let idx = targetIndex, blocks.indices.contains(idx) {
            if replacingSlash && blocks[idx].text == "/" {
                blocks[idx].text = ""
            }
            if chosen == .divider {
                if blocks[idx].text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    blocks[idx].kind = .divider
                    blocks[idx].text = ""
                    blocks[idx].checked = false
                    if blocks.count < GofastrBlockMarkdown.maximumBlocks {
                        let next = GofastrEditorBlock(kind: .paragraph)
                        insertRowInPlace(block: next, at: idx + 1, focus: true, cursorLocation: 0)
                    }
                    reconfigureRowInPlace(at: idx, cursorLocation: nil, focus: false)
                } else {
                    guard blocks.count < GofastrBlockMarkdown.maximumBlocks else { return }
                    let div = GofastrEditorBlock(kind: .divider)
                    insertRowInPlace(block: div, at: idx + 1, focus: false)
                    if blocks.count < GofastrBlockMarkdown.maximumBlocks {
                        let next = GofastrEditorBlock(kind: .paragraph)
                        insertRowInPlace(block: next, at: idx + 2, focus: true, cursorLocation: 0)
                    }
                }
                updateDirtyStatus()
                return
            }

            if replacingSlash || blocks[idx].text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                blocks[idx].kind = chosen
                blocks[idx].checked = false
                reconfigureRowInPlace(at: idx, cursorLocation: 0, focus: true)
            } else {
                guard blocks.count < GofastrBlockMarkdown.maximumBlocks else { return }
                let inserted = GofastrEditorBlock(kind: chosen)
                insertRowInPlace(block: inserted, at: idx + 1, focus: true, cursorLocation: 0)
            }
            updateDirtyStatus()
            return
        }

        guard blocks.count < GofastrBlockMarkdown.maximumBlocks else { return }
        if chosen == .divider {
            let div = GofastrEditorBlock(kind: .divider)
            insertRowInPlace(block: div, at: blocks.count, focus: false)
            if blocks.count < GofastrBlockMarkdown.maximumBlocks {
                let next = GofastrEditorBlock(kind: .paragraph)
                insertRowInPlace(block: next, at: blocks.count, focus: true, cursorLocation: 0)
            }
        } else {
            let added = GofastrEditorBlock(kind: chosen)
            insertRowInPlace(block: added, at: blocks.count, focus: true, cursorLocation: 0)
        }
        updateDirtyStatus()
    }

    private func nearestViewController() -> UIViewController? {
        var r: UIResponder? = root.next
        while let current = r {
            if let vc = current as? UIViewController { return vc }
            r = current.next
        }
        return nil
    }

    private func scrollCaretIntoView(_ textView: UITextView) {
        var cursor: UIView? = root.superview
        while let current = cursor {
            if let scroll = current as? UIScrollView {
                scroll.layoutIfNeeded()
                let targetRect: CGRect
                if let range = textView.selectedTextRange {
                    let caret = textView.convert(textView.caretRect(for: range.end), to: scroll)
                    if !caret.isNull && !caret.isInfinite {
                        targetRect = caret.insetBy(dx: 0, dy: -28)
                    } else {
                        targetRect = textView.convert(textView.bounds, to: scroll).insetBy(dx: 0, dy: -28)
                    }
                } else {
                    targetRect = textView.convert(textView.bounds, to: scroll).insetBy(dx: 0, dy: -28)
                }
                scroll.scrollRectToVisible(targetRect, animated: false)
                return
            }
            cursor = current.superview
        }
    }
}
#endif
