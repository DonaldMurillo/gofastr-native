import AppKit

// MARK: - Wire & Sanitization

/// One literal UTF-8 text span with optional bold emphasis, matching nativeui.TextSpan.
struct MacTextSpan: Decodable, Equatable {
    let text: String
    let bold: Bool?

    var isBold: Bool { bold == true }

    private enum CodingKeys: String, CodingKey {
        case text
        case bold
    }

    init(text: String, bold: Bool? = nil) {
        self.text = text
        self.bold = bold
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        text = try container.decode(String.self, forKey: .text)
        bold = try container.decodeIfPresent(Bool.self, forKey: .bold)
    }
}

/// Ordered read-only text spans decoded safely from Screen.RichText ("richText").
/// Malformed span entries are skipped without rejecting the surrounding screen.
struct MacRichText: Decodable, Equatable {
    static let maxSpans = 64
    static let maxBytes = 8 * 1024

    let spans: [MacTextSpan]

    var isEmpty: Bool { spans.isEmpty }
    var plainText: String { spans.map(\.text).joined() }

    init(spans: [MacTextSpan]) {
        self.spans = Self.sanitize(spans)
    }

    init(from decoder: Decoder) throws {
        guard var container = try? decoder.unkeyedContainer() else {
            spans = []
            return
        }
        var decoded: [MacTextSpan] = []
        while !container.isAtEnd {
            if let span = try? container.decode(MacTextSpan.self) {
                decoded.append(span)
            } else {
                _ = try? container.decode(MacIgnoredRichTextValue.self)
            }
        }
        spans = Self.sanitize(decoded)
    }

    private static func sanitize(_ raw: [MacTextSpan]) -> [MacTextSpan] {
        var accepted: [MacTextSpan] = []
        var remainingBytes = maxBytes
        for span in raw {
            guard accepted.count < maxSpans else { break }
            guard !span.text.isEmpty else { continue }
            let byteCount = span.text.utf8.count
            guard byteCount <= remainingBytes else { continue }
            guard isValidSpanText(span.text) else { continue }
            accepted.append(MacTextSpan(text: span.text, bold: span.isBold ? true : nil))
            remainingBytes -= byteCount
        }
        return accepted
    }

    private static func isValidSpanText(_ text: String) -> Bool {
        for scalar in text.unicodeScalars {
            if scalar == "\n" { continue }
            if scalar == "\t" || scalar == "\r" || scalar.value == 0 { return false }
            if scalar.properties.generalCategory == .control { return false }
        }
        return true
    }
}

private struct MacIgnoredRichTextValue: Decodable {
    private struct DynamicKey: CodingKey {
        var stringValue: String
        var intValue: Int?
        init?(stringValue: String) { self.stringValue = stringValue }
        init?(intValue: Int) {
            self.intValue = intValue
            self.stringValue = "\(intValue)"
        }
    }

    init(from decoder: Decoder) throws {
        if var unkeyed = try? decoder.unkeyedContainer() {
            while !unkeyed.isAtEnd {
                _ = try? unkeyed.decode(MacIgnoredRichTextValue.self)
            }
        } else if let keyed = try? decoder.container(keyedBy: DynamicKey.self) {
            for key in keyed.allKeys {
                _ = try? keyed.decode(MacIgnoredRichTextValue.self, forKey: key)
            }
        } else if let single = try? decoder.singleValueContainer() {
            if single.decodeNil() { return }
            if (try? single.decode(Bool.self)) != nil { return }
            if (try? single.decode(Double.self)) != nil { return }
            if (try? single.decode(String.self)) != nil { return }
        }
    }
}

// MARK: - Pure Attributed String & Selection Helpers

/// Computes coalesced UTF-16 bold ranges for the spans, matching NSString / NSTextView indexing.
func macRichTextBoldRanges(_ spans: [MacTextSpan]) -> [NSRange] {
    var ranges: [NSRange] = []
    var offset = 0
    for span in spans {
        let length = span.text.utf16.count
        guard length > 0 else { continue }
        if span.isBold {
            if let last = ranges.last, last.location + last.length == offset {
                ranges[ranges.count - 1] = NSRange(location: last.location, length: last.length + length)
            } else {
                ranges.append(NSRange(location: offset, length: length))
            }
        }
        offset += length
    }
    return ranges
}

/// Builds a literal NSAttributedString applying bold system font to coalesced bold spans.
/// Never interprets HTML, RTF, or Markdown.
func macRichTextAttributedString(
    _ spans: [MacTextSpan],
    baseFont: NSFont = .preferredFont(forTextStyle: .body),
    textColor: NSColor = .labelColor
) -> NSAttributedString {
    let literal = spans.map(\.text).joined()
    let attributed = NSMutableAttributedString(
        string: literal,
        attributes: [
            .font: baseFont,
            .foregroundColor: textColor,
        ]
    )
    let boldFont = NSFont.boldSystemFont(ofSize: baseFont.pointSize)
    for range in macRichTextBoldRanges(spans) {
        attributed.addAttribute(.font, value: boldFont, range: range)
    }
    return attributed
}

/// Clamps an existing UTF-16 selection range into the bounds of refreshed text.
func macClampTextSelection(_ range: NSRange, utf16Length: Int) -> NSRange {
    let limit = max(0, utf16Length)
    let location = min(max(0, range.location), limit)
    let rawEnd = range.location + max(0, range.length)
    let end = min(max(location, rawEnd), limit)
    return NSRange(location: location, length: end - location)
}

// MARK: - Read-Only Rich Text View

/// Read-only, selectable NSTextView for Screen.RichText. Skips redundant re-binds
/// on unchanged content and restores clamped selection across in-place refreshes.
final class MacRichTextView: NSView {
    private let scrollView = NSTextView.scrollableTextView()
    private(set) var renderedSpans: [MacTextSpan] = []
    private(set) var bindCount = 0

    var textView: NSTextView {
        scrollView.documentView as! NSTextView
    }

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        let text = textView
        text.isEditable = false
        text.isSelectable = true
        text.isRichText = true
        text.importsGraphics = false
        text.allowsImageEditing = false
        text.isAutomaticLinkDetectionEnabled = false
        text.isAutomaticDataDetectionEnabled = false
        text.isAutomaticTextReplacementEnabled = false
        text.isAutomaticQuoteSubstitutionEnabled = false
        text.isAutomaticDashSubstitutionEnabled = false
        text.isAutomaticSpellingCorrectionEnabled = false
        text.isContinuousSpellCheckingEnabled = false
        text.isGrammarCheckingEnabled = false
        text.drawsBackground = false
        text.font = .preferredFont(forTextStyle: .body)
        text.textColor = .labelColor
        text.textContainerInset = NSSize(width: 15, height: 4)
        text.setAccessibilityRole(.textArea)

        scrollView.drawsBackground = false
        scrollView.hasVerticalScroller = true
        scrollView.autohidesScrollers = true
        scrollView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(scrollView)
        NSLayoutConstraint.activate([
            scrollView.leadingAnchor.constraint(equalTo: leadingAnchor),
            scrollView.trailingAnchor.constraint(equalTo: trailingAnchor),
            scrollView.topAnchor.constraint(equalTo: topAnchor),
            scrollView.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func show(_ richText: MacRichText, title: String, preserveSelection: Bool) {
        let text = textView
        if !title.isEmpty {
            text.setAccessibilityLabel(title)
        }
        if preserveSelection && richText.spans == renderedSpans {
            return
        }
        let savedSelection = preserveSelection ? text.selectedRange() : NSRange(location: 0, length: 0)
        let savedOrigin = preserveSelection ? scrollView.contentView.bounds.origin : .zero

        let attributed = macRichTextAttributedString(richText.spans)
        text.textStorage?.setAttributedString(attributed)
        renderedSpans = richText.spans
        bindCount += 1

        let clamped = macClampTextSelection(savedSelection, utf16Length: attributed.length)
        text.setSelectedRange(clamped)
        if preserveSelection {
            scrollView.contentView.scroll(to: savedOrigin)
            scrollView.reflectScrolledClipView(scrollView.contentView)
        }
    }

    func clear() {
        renderedSpans = []
        textView.textStorage?.setAttributedString(NSAttributedString())
        textView.setSelectedRange(NSRange(location: 0, length: 0))
    }
}
