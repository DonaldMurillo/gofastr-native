import Foundation

// MARK: - Foundation Wire DTOs, Save Coordinator & Markdown Codec

struct IOSBlockEditorBridge {
    /// Session, revision, title and Markdown.
    let save: (String, String, String, String) -> String
    /// Saves the unsaved text of an editor that has closed.
    let leave: (String, String, String, String) -> String
    let cancel: (String) -> Void
}

struct GofastrBlockEditorSaveResult: Decodable {
    let ok: Bool
    let error: String?
    let revision: String?
    let unhandled: Bool?
}

/// One text on its way to Go.
struct GofastrBlockEditorSentText {
    private let id = UUID()
    let session: String
    var revision: String
    let title: String
    let markdown: String

    init(session: String, revision: String, title: String, markdown: String) {
        self.session = session
        self.revision = revision
        self.title = title
        self.markdown = markdown
    }

    func isSame(as other: Self) -> Bool { id == other.id }

    /// The number of the save, which its session ends with.
    var number: Int { session.split(separator: ".").last.flatMap { Int($0) } ?? 0 }

    /// Both were sent for one revision of one editor.
    func hasSameBase(as other: Self) -> Bool {
        session.split(separator: ".").dropLast() == other.session.split(separator: ".").dropLast()
    }
}

/// What the editors of a document leave behind when they close. Shared with the
/// background work that saves.
final class GofastrBlockEditorMemory {
    /// An open editor gets a document from before a save only shortly after it.
    private static let late: TimeInterval = 10
    private static let lock = NSLock()
    private static var all: [(key: String, memory: GofastrBlockEditorMemory)] = []

    private let lock = NSLock()
    private var past: Set<String> = []
    private var latest: GofastrBlockEditorSentText?
    private var savedAt: TimeInterval = 0
    private var left: GofastrBlockEditorSentText?

    static func of(_ document: GofastrBlockEditorDocument) -> GofastrBlockEditorMemory {
        lock.lock()
        defer { lock.unlock() }
        let key = (document.saveSession ?? "") + " " + document.id
        if let known = all.first(where: { $0.key == key }) { return known.memory }
        let memory = GofastrBlockEditorMemory()
        all.append((key, memory))
        if all.count > 64 { all.removeFirst() }
        return memory
    }

    /// Records that a save replaced the text of its revision. An earlier save
    /// can end after a later one, which stays the latest. Go stores the saves of
    /// one base in order, so the earlier text is older then.
    func saved(_ text: GofastrBlockEditorSentText, as stored: String) {
        lock.lock()
        defer { lock.unlock() }
        guard !stored.isEmpty, !text.revision.isEmpty, stored != text.revision else { return }
        if let latest, text.number < latest.number {
            past.insert(text.revision)
            if text.hasSameBase(as: latest) { past.insert(stored) }
            past.remove(latest.revision)
            return
        }
        past.insert(text.revision)
        if let latest { past.insert(latest.revision) }
        past.remove(stored)
        var text = text
        text.revision = stored
        latest = text
        savedAt = ProcessInfo.processInfo.systemUptime
    }

    /// A document the app read before the last save, as that save left it.
    func current(_ document: GofastrBlockEditorDocument, opening: Bool) -> GofastrBlockEditorDocument {
        lock.lock()
        defer { lock.unlock() }
        guard let latest, document.draft == nil, past.contains(document.revision ?? ""),
              opening || ProcessInfo.processInfo.systemUptime - savedAt < Self.late else { return document }
        var document = document
        document.title = latest.title
        document.markdown = latest.markdown
        document.revision = latest.revision
        return document
    }

    func leave(_ text: GofastrBlockEditorSentText) {
        lock.lock()
        defer { lock.unlock() }
        left = text
    }

    /// The app has the text: it was stored, or the handler got it.
    func settled(_ text: GofastrBlockEditorSentText) {
        lock.lock()
        defer { lock.unlock() }
        if let left, left.isSame(as: text) { self.left = nil }
    }

    /// Hands the last text that no handler has got to the editor that opens now.
    func take() -> GofastrBlockEditorSentText? {
        lock.lock()
        defer { lock.unlock() }
        defer { left = nil }
        return left
    }
}

/// The text the editor last loaded or saved, and the revision it belongs to.
struct GofastrBlockEditorTextBase {
    private(set) var title: String
    private(set) var markdown: String
    private(set) var revision: String
    /// Newer text arrived while this one was being changed.
    private(set) var waiting = false
    private var waitingRevision = ""
    private var isSaving = false
    /// The revision the app last sent during this save.
    private var sent: String?
    /// Names this editor and revision to Go, which knows what became of the saves from there.
    private(set) var id = UUID().uuidString
    /// The revision before the last save, until the app has sent the saved text.
    private var olderRevision: String?
    /// Texts whose save has not been confirmed.
    private var tried: [(title: String, markdown: String)] = []
    /// The editor opened with a draft, which may start from an older text than the one beside it.
    private var isRestored = false
    /// The last save failed, but its text may have been stored.
    private var isFailing = false
    private static let lock = NSLock()
    private static var saves = 0

    /// The ID and the number of a save. The number grows with every save, so that Go can refuse one that arrives late.
    var saveID: String {
        Self.lock.lock()
        defer { Self.lock.unlock() }
        Self.saves += 1
        return "\(id).\(Self.saves)"
    }

    /// Whether the text differs from the stored one, or may do so after a failed save.
    func isDirty(title: String, markdown: String) -> Bool {
        (isFailing && !waiting) || !Self.isSameTitle(title, self.title) || markdown != self.markdown
    }

    init(title: String, markdown: String, revision: String) {
        self.title = title
        self.markdown = markdown
        self.revision = revision
    }

    private mutating func set(title: String, markdown: String, revision: String) {
        self.title = title
        self.markdown = markdown
        startFrom(revision)
        olderRevision = nil
        isRestored = false
        waiting = false
    }

    /// Starts from another revision, one that no save of this editor has used.
    private mutating func startFrom(_ revision: String) {
        guard revision != self.revision else { return }
        olderRevision = self.revision
        self.revision = revision
        id = UUID().uuidString
        tried = []
        isFailing = false
    }

    /// The editor shows a draft instead of the text it loaded.
    mutating func restored() { isRestored = true }

    /// The editor goes on with the last text of an earlier one, which may still be saving it.
    mutating func takeOver(_ text: GofastrBlockEditorSentText) {
        waiting = !revision.isEmpty && revision != text.revision
        waitingRevision = revision
        startFrom(text.revision)
        let parts = text.session.split(separator: ".")
        if parts.count > 1 { id = String(parts[1]) }
        tried.append((text.title, text.markdown))
        isRestored = true
        isFailing = true
    }

    private static func isSameTitle(_ a: String, _ b: String) -> Bool {
        a.trimmingCharacters(in: .whitespacesAndNewlines) == b.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func wasTried(_ title: String, _ markdown: String) -> Bool {
        tried.contains { Self.isSameTitle($0.title, title) && $0.markdown == markdown }
    }

    /// Offers the text sent by the app. Returns true when the editor must show it.
    mutating func offer(title: String, markdown: String, revision: String, currentTitle: String, currentMarkdown: String, held: Bool) -> Bool {
        if held && isSaving {
            sent = revision
            return false
        }
        let isStored = Self.isSameTitle(title, self.title) && markdown == self.markdown
        let known = (title == self.title && markdown == self.markdown
                && !(isRestored && isDirty(title: currentTitle, markdown: currentMarkdown)))
            || (title == currentTitle && markdown == currentMarkdown) || wasTried(title, markdown)
        if held && !known {
            waiting = !revision.isEmpty && revision != self.revision
            waitingRevision = revision
            if !waiting, !isStored {
                if !revision.isEmpty, let olderRevision {
                    // The app stored something else than the text it confirmed. Go back
                    // to the revision before, so the next save cannot replace it.
                    waiting = true
                    startFrom(olderRevision)
                } else if revision.isEmpty && self.revision.isEmpty && isFailing {
                    waiting = true
                }
            }
            return false
        }
        let isCurrent = Self.isSameTitle(title, currentTitle) && markdown == currentMarkdown
        if !known || (isCurrent && !isStored) { isFailing = false }
        set(title: title, markdown: markdown, revision: revision)
        return !known
    }

    /// Text the app sends from here on is judged once the save has ended.
    mutating func saving() {
        isSaving = true
        sent = nil
    }

    mutating func saving(title: String, markdown: String) {
        saving()
        guard !wasTried(title, markdown) else { return }
        tried.append((title, markdown))
        if tried.count > 8 { tried.removeFirst() }
    }

    mutating func failed() { isFailing = true }

    /// Records a finished save. Returns true when the app sent another revision
    /// meanwhile, and its text must be offered again. Text that was already
    /// waiting when the save started is replaced by the save.
    mutating func saved(title: String, markdown: String, revision: String) -> Bool {
        let sent = sent ?? ""
        let again = stopSaving() && !sent.isEmpty && sent != self.revision
            && sent != revision && !(waiting && sent == waitingRevision)
        let before = self.revision
        set(title: title, markdown: markdown, revision: revision.isEmpty ? before : revision)
        if before != self.revision { olderRevision = before }
        tried = []
        isFailing = false
        return again
    }

    /// Ends a save that stored nothing. Returns true when the app's text must be offered again.
    @discardableResult
    mutating func stopSaving() -> Bool {
        let offered = isSaving && sent != nil
        isSaving = false
        return offered
    }

    /// Returns next with every unchanged block replaced by the one already shown.
    static func keep(_ old: [GofastrEditorBlock], in next: [GofastrEditorBlock]) -> [GofastrEditorBlock] {
        func stored(_ block: GofastrEditorBlock) -> GofastrEditorBlock {
            GofastrEditorBlock(kind: block.kind, text: block.storedText, checked: block.checked, language: block.language)
        }
        let oldStored = old.map(stored)
        let nextStored = next.map(stored)
        var out = next
        var start = 0
        var oldEnd = old.count
        var end = next.count
        while start < oldEnd, start < end, oldStored[start].matches(nextStored[start]) {
            out[start] = old[start]
            start += 1
        }
        while oldEnd > start, end > start, oldStored[oldEnd - 1].matches(nextStored[end - 1]) {
            oldEnd -= 1
            end -= 1
            out[end] = old[oldEnd]
        }
        var from = start
        for i in start..<end {
            if let j = (from..<oldEnd).first(where: { oldStored[$0].matches(nextStored[i]) }) {
                out[i] = old[j]
                from = j + 1
            }
        }
        return out
    }

    /// Also keeps what a save drops from the block someone types in: the spaces
    /// and line breaks around its text, or that the paragraph is still empty.
    /// It is dropped after all where it would change the stored text. When the
    /// block is gone, an empty paragraph takes what is typed next.
    static func keep(_ old: [GofastrEditorBlock], in next: [GofastrEditorBlock], typing: Int?) -> [GofastrEditorBlock] {
        let out = keepTyped(old, in: next, typing: typing)
        return GofastrBlockMarkdown.render(out) == GofastrBlockMarkdown.render(next) ? out : keep(old, in: next)
    }

    private static func keepTyped(_ old: [GofastrEditorBlock], in next: [GofastrEditorBlock], typing: Int?) -> [GofastrEditorBlock] {
        var out = keep(old, in: next)
        guard let typing, old.indices.contains(typing) else { return out }
        let mine = old[typing]
        if out.contains(where: { $0.id == mine.id }) { return out }
        if isEmptyParagraph(mine) {
            return old.count > 1 ? withEmpty(out, at: placeBelow(typing, old: old, next: out), mine) : out
        }
        if let to = changedBlock(typing, from: old, to: out) {
            if mine.kind != .code, out[to].kind != .code { out[to].text = withTypedSpaces(out[to].text, from: mine) }
        } else if !mine.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return withEmpty(out, at: placeBelow(typing, old: old, next: out), GofastrEditorBlock(kind: .paragraph))
        }
        return out
    }

    /// Puts an empty paragraph at an index of blocks, or below it where that would change the stored text.
    private static func withEmpty(_ blocks: [GofastrEditorBlock], at index: Int, _ empty: GofastrEditorBlock) -> [GofastrEditorBlock] {
        guard blocks.count < GofastrBlockMarkdown.maximumBlocks else { return blocks }
        let stored = GofastrBlockMarkdown.render(blocks)
        for at in index...blocks.count {
            var out = blocks
            out.insert(empty, at: at)
            if GofastrBlockMarkdown.render(out) == stored { return out }
        }
        return blocks
    }

    /// Where a is in b, when b is a with whole words added on both sides. Nil
    /// also when that is a guess: a is there twice, or is a small part of b.
    fileprivate static func place(of a: [UInt16], in b: [UInt16]) -> Int? {
        guard !a.isEmpty, a.count <= b.count, 3 * a.count >= b.count else { return nil }
        // Any letter outside ASCII counts as part of a word.
        func joins(_ at: Int) -> Bool {
            guard b.indices.contains(at) else { return false }
            let c = b[at]
            return (48...57).contains(c) || (65...90).contains(c) || (97...122).contains(c) || c == 95 || c == 39 || c >= 0x80
        }
        var found: Int?
        for at in 0...(b.count - a.count) where b[at] == a[0] && b[at..<(at + a.count)].elementsEqual(a) {
            if found != nil { return nil }
            found = at
        }
        guard let found, !joins(found - 1), !joins(found + a.count) else { return nil }
        return found
    }

    /// How many characters two texts share at their start and end, or 0 when that is too few to be the same text.
    fileprivate static func sharedEnds(_ a: [UInt16], _ b: [UInt16]) -> Int {
        let shared = min(a.count, b.count)
        var start = 0
        while start < shared, a[start] == b[start] { start += 1 }
        var end = 0
        while end < shared - start, a[a.count - 1 - end] == b[b.count - 1 - end] { end += 1 }
        return 2 * (start + end) >= shared ? start + end : 0
    }

    private static func likeness(_ a: [UInt16], _ b: [UInt16]) -> Int {
        let ends = sharedEnds(a, b)
        if ends > 0 { return ends }
        return place(of: a, in: b) != nil || place(of: b, in: a) != nil ? min(a.count, b.count) : 0
    }

    /// The new block whose text is most like the one at index.
    private static func changedBlock(_ index: Int, from old: [GofastrEditorBlock], to next: [GofastrEditorBlock]) -> Int? {
        let text = Array(old[index].storedText.utf16)
        let known = Set(old.map { $0.id })
        var best = 0
        var found: Int?
        for (at, block) in next.enumerated() where block.kind != .divider && !known.contains(block.id) {
            let like = likeness(text, Array(block.storedText.utf16))
            if like > best || (like == best && like > 0 && abs(at - index) < abs((found ?? at) - index)) {
                best = like
                found = at
            }
        }
        return found
    }

    /// Where an old block goes in next, below what was above it and above what was below it.
    private static func placeBelow(_ index: Int, old: [GofastrEditorBlock], next: [GofastrEditorBlock]) -> Int {
        guard index > 0 else { return 0 }
        func place(_ block: GofastrEditorBlock) -> Int? { next.firstIndex { $0.id == block.id } }
        if let above = place(old[index - 1]) { return above + 1 }
        let low = old[..<index].compactMap(place).max().map { $0 + 1 } ?? 0
        let high = old[(index + 1)...].compactMap(place).min() ?? next.count
        return min(high, max(low, (follow(index - 1, from: old, to: next) ?? -1) + 1))
    }

    private static func isEmptyParagraph(_ block: GofastrEditorBlock) -> Bool {
        block.kind == .paragraph && block.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// Puts the spaces and line breaks around mine around text, unless it has its own.
    static func withOuterSpaces(_ text: String, around mine: String) -> String {
        guard let first = mine.firstIndex(where: { !$0.isWhitespace }), let last = mine.lastIndex(where: { !$0.isWhitespace }),
              text.contains(where: { !$0.isWhitespace }) else { return text }
        let before = text.first?.isWhitespace == true ? "" : String(mine[..<first])
        let after = text.last?.isWhitespace == true ? "" : String(mine[mine.index(after: last)...])
        return before + text + after
    }

    /// Puts the spaces a save drops from mine back into text. A quote drops them at the end of every line.
    static func withTypedSpaces(_ text: String, from mine: GofastrEditorBlock) -> String {
        guard mine.kind == .quote || mine.kind == .callout else { return withOuterSpaces(text, around: mine.text) }
        let stored = mine.storedText
        if stored == mine.text { return text }
        let typed = mine.text.components(separatedBy: "\n")
        var lines = text.components(separatedBy: "\n")
        let follower = GofastrTextFollower(from: stored, to: text)
        // Where each line ends in the old text and in the new one.
        var end = -1
        var at = 0
        var lineEnd = lines[0].utf16.count
        for (i, kept) in stored.components(separatedBy: "\n").enumerated() {
            end += kept.utf16.count + 1
            if typed[i] == kept { continue }
            let to = follower.follow(end)
            while lineEnd < to {
                at += 1
                lineEnd += lines[at].utf16.count + 1
            }
            if kept.isEmpty == lines[at].isEmpty, lines[at].last?.isWhitespace != true {
                lines[at] += typed[i].dropFirst(kept.count)
            }
        }
        return lines.joined(separator: "\n")
    }

    /// Where the block at index went, or the closest block that takes text.
    static func follow(_ index: Int, from old: [GofastrEditorBlock], to next: [GofastrEditorBlock]) -> Int? {
        guard old.indices.contains(index) else { return nil }
        if !next.contains(where: { $0.id == old[index].id }) {
            if let changed = changedBlock(index, from: old, to: next) { return changed }
            if let own = next.firstIndex(where: { block in isEmptyParagraph(block) && !old.contains { $0.id == block.id } }) { return own }
        }
        var target = index
        for i in stride(from: index, through: 0, by: -1) {
            if let at = next.firstIndex(where: { $0.id == old[i].id }) {
                target = at + index - i
                break
            }
        }
        target = min(target, next.count - 1)
        return next.indices.filter { next[$0].kind != .divider }.min { abs($0 - target) < abs($1 - target) }
    }

    /// Where a UTF-16 offset in a text is after the text around it changed.
    static func follow(_ offset: Int, from old: String, to next: String) -> Int {
        GofastrTextFollower(from: old, to: next).follow(offset)
    }
}

/// Tells where UTF-16 offsets in a text are after the text around them changed.
struct GofastrTextFollower {
    private let next: [UInt16]
    private let oldCount: Int
    private let start: Int
    private let end: Int
    /// Where the shorter text is in both when it is whole in both.
    private let whole: (from: Int, to: Int, count: Int)?

    init(from old: String, to new: String) {
        let a = Array(old.utf16), b = Array(new.utf16)
        whole = Self.whole(a, b)
        let shared = min(a.count, b.count)
        var start = 0
        while start < shared, a[start] == b[start] { start += 1 }
        if Self.splits(a, start) || Self.splits(b, start) { start -= 1 }
        var end = 0
        while end < shared - start, a[a.count - 1 - end] == b[b.count - 1 - end] { end += 1 }
        if Self.splits(a, a.count - end) || Self.splits(b, b.count - end) { end -= 1 }
        self.next = b
        self.oldCount = a.count
        self.start = start
        self.end = end
    }

    private static func isSpace(_ c: UInt16) -> Bool {
        Unicode.Scalar(c).map { CharacterSet.whitespacesAndNewlines.contains($0) } ?? false
    }

    private static func whole(_ a: [UInt16], _ b: [UInt16]) -> (from: Int, to: Int, count: Int)? {
        func words(_ text: [UInt16]) -> ArraySlice<UInt16> {
            guard let first = text.firstIndex(where: { !isSpace($0) }), let last = text.lastIndex(where: { !isSpace($0) }) else { return [] }
            return text[first...last]
        }
        let was = words(a), now = words(b)
        let old = Array(was), new = Array(now)
        guard GofastrBlockEditorTextBase.sharedEnds(old, new) == 0 else { return nil }
        if let added = GofastrBlockEditorTextBase.place(of: old, in: new) {
            return (was.startIndex, now.startIndex + added, old.count)
        }
        if let removed = GofastrBlockEditorTextBase.place(of: new, in: old) {
            return (was.startIndex + removed, now.startIndex, new.count)
        }
        return nil
    }

    /// Whether at is between the two halves of a character such as an emoji.
    private static func splits(_ text: [UInt16], _ at: Int) -> Bool {
        at > 0 && at < text.count && UTF16.isLeadSurrogate(text[at - 1]) && UTF16.isTrailSurrogate(text[at])
    }

    func follow(_ offset: Int) -> Int {
        if let whole {
            let at = whole.to + max(0, min(offset - whole.from, whole.count))
            return offset - whole.from > whole.count && next.indices.contains(at) && Self.isSpace(next[at]) ? at + 1 : at
        }
        if offset <= start { return offset }
        let at = offset >= oldCount - end ? max(0, offset + next.count - oldCount) : min(offset, next.count - end)
        return Self.splits(next, at) ? at - 1 : at
    }
}

struct GofastrBlockTriggerItem: Decodable, Equatable {
    let id: String
    let label: String
    let subtitle: String?
    let badge: String?
    let tint: String?
    let keywords: String?
    let insertText: String?
    let tokenLabel: String?
    let event: String?
}

struct GofastrBlockTrigger: Decodable, Equatable {
    let prefix: String
    let label: String?
    let presentation: String?
    let event: String?
    let items: [GofastrBlockTriggerItem]?

    var resolvedPresentation: String {
        guard let presentation, !presentation.isEmpty else { return "popover" }
        return presentation
    }
}

struct GofastrBlockToolbarAction: Decodable, Equatable {
    let id: String
    let label: String
    let icon: String?
    let triggerPrefix: String?
    let insertText: String?
    let event: String?
}

/// A link the editor shows as its label.
struct GofastrBlockEditorToken: Decodable, Equatable {
    let label: String
    let text: String
    let tint: String?

    /// A stored text cut into plain text and tokens.
    static func split(_ stored: String, known: [GofastrBlockEditorToken]) -> [(text: String, token: GofastrBlockEditorToken?)] {
        var parts: [(text: String, token: GofastrBlockEditorToken?)] = []
        var rest = stored[...]
        // Where each token is next, so no part of the text is searched twice.
        var next = known.map { stored.range(of: $0.text, options: .literal) }
        let lengths = known.map { $0.text.utf8.count }
        while !rest.isEmpty {
            let start = rest.startIndex
            // The first token, and the longest of those that start together.
            var best: (range: Range<String.Index>, index: Int)?
            for n in next.indices {
                guard var range = next[n] else { continue }
                if range.lowerBound < start {
                    next[n] = stored.range(of: known[n].text, options: .literal, range: start..<stored.endIndex)
                    guard let later = next[n] else { continue }
                    range = later
                }
                if let found = best {
                    if range.lowerBound > found.range.lowerBound { continue }
                    if range.lowerBound == found.range.lowerBound && lengths[n] <= lengths[found.index] { continue }
                }
                best = (range, n)
            }
            guard let best else { break }
            if best.range.lowerBound > start { parts.append((String(rest[..<best.range.lowerBound]), nil)) }
            parts.append((known[best.index].text, known[best.index]))
            rest = rest[best.range.upperBound...]
        }
        if !rest.isEmpty { parts.append((String(rest), nil)) }
        return parts
    }

    /// Where a UTF-16 offset in the stored text is on screen, given how long
    /// each token is there. Inside a link it is after its label.
    static func offset(_ stored: Int, in parts: [(text: String, token: GofastrBlockEditorToken?)], shownLength: (GofastrBlockEditorToken) -> Int) -> Int {
        var left = stored
        var shown = 0
        for part in parts {
            if left <= 0 { break }
            let length = part.text.utf16.count
            shown += part.token.map(shownLength) ?? min(left, length)
            left -= length
        }
        return shown
    }
}

/// Unsaved text a new editor opens with.
struct GofastrBlockEditorDraft: Decodable, Equatable {
    let title: String?
    let markdown: String?
}

struct GofastrBlockEditorDocument: Decodable, Equatable {
    static let maximumMarkdownBytes = 1024 * 1024
    static let maximumBlocks = 2000
    static let maximumTriggers = 8
    static let maximumTriggerItems = 250
    static let maximumTotalTriggerItems = 500
    static let maximumInsertTextBytes = 1024
    static let maximumTokenLabelBytes = 96
    static let maximumToolbarActions = 8
    static let maximumToolbarActionLabelBytes = 32

    let id: String
    var revision: String?
    var title: String?
    let subtitle: String?
    let badge: String?
    var markdown: String?
    let readOnly: Bool?
    let placeholder: String?
    let saveSession: String?
    let autoSave: Bool?
    let draft: GofastrBlockEditorDraft?
    let tokens: [GofastrBlockEditorToken]?
    let triggers: [GofastrBlockTrigger]?
    let toolbarActions: [GofastrBlockToolbarAction]?

    var isReadOnly: Bool { readOnly ?? false }
    var canSave: Bool { !isReadOnly && !(saveSession ?? "").isEmpty }
    var savesItself: Bool { canSave && autoSave == true }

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

    static func isValidTriggerPrefix(_ prefix: String) -> Bool {
        let bytes = Array(prefix.utf8)
        guard bytes.count >= 1 && bytes.count <= 2 else { return false }
        return bytes.allSatisfy { $0 >= 0x21 && $0 <= 0x7E }
    }

    static func isValidHexColorRGB(_ hex: String) -> Bool {
        let bytes = Array(hex.utf8)
        guard bytes.count == 7, bytes[0] == 0x23 else { return false }
        for b in bytes[1...] {
            let ok = (b >= 0x30 && b <= 0x39) || (b >= 0x41 && b <= 0x46) || (b >= 0x61 && b <= 0x66)
            if !ok { return false }
        }
        return true
    }

    static func decode(_ payload: String) throws -> Self {
        guard !payload.isEmpty, payload.utf8.count <= MobileComponent.maximumPayloadBytes else {
            throw MobileComponentFailure.invalidPayload
        }
        let doc = try JSONDecoder().decode(Self.self, from: Data(payload.utf8))
        guard Self.isSafeToken(doc.id),
              (doc.tokens ?? []).allSatisfy({ !$0.label.isEmpty && !$0.text.isEmpty }) else {
            throw MobileComponentFailure.invalidPayload
        }
        if let revision = doc.revision, !revision.isEmpty {
            guard Self.isSafeToken(revision) else {
                throw MobileComponentFailure.invalidPayload
            }
        }
        for md in [doc.markdown, doc.draft?.markdown].compactMap({ $0 }) where !md.isEmpty {
            guard md.utf8.count <= Self.maximumMarkdownBytes else {
                throw MobileComponentFailure.invalidPayload
            }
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
        var declaredPrefixes = Set<String>()
        if let triggers = doc.triggers {
            guard triggers.count <= Self.maximumTriggers else {
                throw MobileComponentFailure.invalidPayload
            }
            var totalItems = 0
            for trig in triggers {
                guard Self.isValidTriggerPrefix(trig.prefix),
                      declaredPrefixes.insert(trig.prefix).inserted,
                      (trig.label?.utf8.count ?? 0) <= 64 else {
                    throw MobileComponentFailure.invalidPayload
                }
                let pres = trig.resolvedPresentation
                guard pres == "popover" || pres == "sheet" || pres == "action" else {
                    throw MobileComponentFailure.invalidPayload
                }
                if let ev = trig.event, !ev.isEmpty, !Self.isSafeToken(ev) {
                    throw MobileComponentFailure.invalidPayload
                }
                if pres == "action", (trig.event ?? "").isEmpty {
                    throw MobileComponentFailure.invalidPayload
                }
                if let items = trig.items {
                    guard items.count <= Self.maximumTriggerItems else {
                        throw MobileComponentFailure.invalidPayload
                    }
                    totalItems += items.count
                    guard totalItems <= Self.maximumTotalTriggerItems else {
                        throw MobileComponentFailure.invalidPayload
                    }
                    var seenItemIDs = Set<String>()
                    for item in items {
                        guard Self.isSafeToken(item.id),
                              seenItemIDs.insert(item.id).inserted,
                              !item.label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                              item.label.utf8.count <= 128,
                              (item.subtitle?.utf8.count ?? 0) <= 160,
                              (item.badge?.utf8.count ?? 0) <= 32,
                              (item.keywords?.utf8.count ?? 0) <= 160,
                              (item.insertText?.utf8.count ?? 0) <= Self.maximumInsertTextBytes else {
                            throw MobileComponentFailure.invalidPayload
                        }
                        if let tint = item.tint, !tint.isEmpty, !Self.isValidHexColorRGB(tint) {
                            throw MobileComponentFailure.invalidPayload
                        }
                        if let tok = item.tokenLabel, !tok.isEmpty {
                            guard !tok.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                                  tok.utf8.count <= Self.maximumTokenLabelBytes else {
                                throw MobileComponentFailure.invalidPayload
                            }
                        }
                        if let ev = item.event, !ev.isEmpty, !Self.isSafeToken(ev) {
                            throw MobileComponentFailure.invalidPayload
                        }
                    }
                }
            }
        }
        if let toolbarActions = doc.toolbarActions {
            guard toolbarActions.count <= Self.maximumToolbarActions else {
                throw MobileComponentFailure.invalidPayload
            }
            var seenActionIDs = Set<String>()
            for act in toolbarActions {
                guard Self.isSafeToken(act.id),
                      seenActionIDs.insert(act.id).inserted,
                      !act.label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                      act.label.utf8.count <= Self.maximumToolbarActionLabelBytes,
                      (act.insertText?.utf8.count ?? 0) <= Self.maximumInsertTextBytes else {
                    throw MobileComponentFailure.invalidPayload
                }
                if let icon = act.icon, !icon.isEmpty, (!Self.isSafeToken(icon) || icon.utf8.count > 64) {
                    throw MobileComponentFailure.invalidPayload
                }
                if let tp = act.triggerPrefix, !tp.isEmpty, !declaredPrefixes.contains(tp) {
                    throw MobileComponentFailure.invalidPayload
                }
                if let ev = act.event, !ev.isEmpty, !Self.isSafeToken(ev) {
                    throw MobileComponentFailure.invalidPayload
                }
            }
        }
        return doc
    }
}

extension NSAttributedString.Key {
    static let blockEditorTokenInsertText = NSAttributedString.Key("dev.gofastr.blockEditorTokenInsertText")
    static let blockEditorTokenID = NSAttributedString.Key("dev.gofastr.blockEditorTokenID")
    static let blockEditorTokenTint = NSAttributedString.Key("dev.gofastr.blockEditorTokenTint")
}

/// Pure-Foundation codec for styled inline tokens inside block attributed strings.
enum GofastrBlockTokenCodec {
    static func serialize(_ attributed: NSAttributedString?) -> String {
        guard let attributed, attributed.length > 0 else { return "" }
        var out = ""
        let ns = attributed.string as NSString
        let full = NSRange(location: 0, length: attributed.length)
        var pos = 0
        while pos < full.length {
            var effective = NSRange(location: 0, length: 0)
            let attrs = attributed.attributes(at: pos, effectiveRange: &effective)
            if let wire = attrs[.blockEditorTokenInsertText] as? String {
                // Consume the full contiguous run sharing the same token ID.
                let tokenID = attrs[.blockEditorTokenID] as? String
                var end = NSMaxRange(effective)
                while end < full.length {
                    var nextRange = NSRange(location: 0, length: 0)
                    let nextAttrs = attributed.attributes(at: end, effectiveRange: &nextRange)
                    if let nextWire = nextAttrs[.blockEditorTokenInsertText] as? String,
                       nextWire == wire,
                       (nextAttrs[.blockEditorTokenID] as? String) == tokenID {
                        end = NSMaxRange(nextRange)
                    } else {
                        break
                    }
                }
                out += wire
                pos = end
            } else {
                out += ns.substring(with: effective)
                pos = NSMaxRange(effective)
            }
        }
        return out
    }

    static func tokenRanges(in attributed: NSAttributedString?) -> [NSRange] {
        guard let attributed, attributed.length > 0 else { return [] }
        var ranges: [NSRange] = []
        var pos = 0
        while pos < attributed.length {
            var effective = NSRange(location: 0, length: 0)
            let attrs = attributed.attributes(at: pos, effectiveRange: &effective)
            if let wire = attrs[.blockEditorTokenInsertText] as? String {
                let tokenID = attrs[.blockEditorTokenID] as? String
                var end = NSMaxRange(effective)
                while end < attributed.length {
                    var nextRange = NSRange(location: 0, length: 0)
                    let nextAttrs = attributed.attributes(at: end, effectiveRange: &nextRange)
                    if (nextAttrs[.blockEditorTokenInsertText] as? String) == wire,
                       (nextAttrs[.blockEditorTokenID] as? String) == tokenID {
                        end = NSMaxRange(nextRange)
                    } else {
                        break
                    }
                }
                ranges.append(NSRange(location: pos, length: end - pos))
                pos = end
            } else {
                pos = NSMaxRange(effective)
            }
        }
        return ranges
    }

    static func tokenRange(in attributed: NSAttributedString?, containing index: Int) -> NSRange? {
        guard let attributed, index >= 0, index < attributed.length else { return nil }
        for r in tokenRanges(in: attributed) {
            if NSLocationInRange(index, r) {
                return r
            }
        }
        return nil
    }

    static func expandedRange(in attributed: NSAttributedString?, intersecting range: NSRange) -> NSRange? {
        guard let attributed, range.location != NSNotFound, NSMaxRange(range) <= attributed.length else { return nil }
        let tokens = tokenRanges(in: attributed)
        guard !tokens.isEmpty else { return nil }
        var start = range.location
        var end = NSMaxRange(range)
        var changed = false
        for tok in tokens {
            let tokStart = tok.location
            let tokEnd = NSMaxRange(tok)
            if range.length == 0 {
                if range.location > tokStart && range.location < tokEnd {
                    start = min(start, tokStart)
                    end = max(end, tokEnd)
                    changed = true
                }
            } else if start < tokEnd && end > tokStart {
                if tokStart < start { start = tokStart; changed = true }
                if tokEnd > end { end = tokEnd; changed = true }
            }
        }
        return changed ? NSRange(location: start, length: end - start) : nil
    }
}

/// Pure-Foundation trigger detection and filtering for block editor text views.
enum GofastrBlockTriggerEngine {
    struct Match: Equatable {
        let trigger: GofastrBlockTrigger
        let query: String
        let replaceRange: NSRange
    }

    private static func isWhitespace(_ unit: unichar) -> Bool {
        unit == 0x20 || unit == 0x09 || unit == 0x0A || unit == 0x0D
    }

    private static func intersects(_ ranges: [NSRange], range: NSRange) -> Bool {
        guard range.location != NSNotFound else { return false }
        let s = range.location
        let e = NSMaxRange(range)
        return ranges.contains { s < NSMaxRange($0) && e > $0.location }
    }

    static func detect(
        in text: NSString,
        tokenRanges: [NSRange] = [],
        cursorLocation: Int,
        triggers: [GofastrBlockTrigger]
    ) -> Match? {
        guard !triggers.isEmpty else { return nil }
        let cursor = max(0, min(cursorLocation, text.length))
        var lineStart = cursor
        while lineStart > 0 {
            let ch = text.character(at: lineStart - 1)
            if ch == 0x0A || ch == 0x0D { break }
            lineStart -= 1
        }
        var wordStart = cursor
        while wordStart > lineStart {
            if isWhitespace(text.character(at: wordStart - 1)) { break }
            wordStart -= 1
        }

        var best: Match?
        for trigger in triggers {
            let prefixNS = trigger.prefix as NSString
            let prefixLen = prefixNS.length
            guard prefixLen > 0 else { continue }

            let candidate: Match?
            if trigger.prefix == "[[" {
                let searchRange = NSRange(location: lineStart, length: cursor - lineStart)
                let found = text.range(of: "[[", options: .backwards, range: searchRange)
                if found.location != NSNotFound {
                    let prefixStart = found.location
                    let afterPrefix = prefixStart + prefixLen
                    let queryRange = NSRange(location: afterPrefix, length: cursor - afterPrefix)
                    let closed = text.range(of: "]]", options: [], range: queryRange)
                    let boundaryOK = prefixStart == lineStart || isWhitespace(text.character(at: prefixStart - 1))
                    if closed.location == NSNotFound && boundaryOK {
                        let replaceRange = NSRange(location: prefixStart, length: cursor - prefixStart)
                        if !intersects(tokenRanges, range: replaceRange) {
                            let query = text.substring(with: queryRange)
                            candidate = Match(trigger: trigger, query: query, replaceRange: replaceRange)
                        } else {
                            candidate = nil
                        }
                    } else {
                        candidate = nil
                    }
                } else {
                    candidate = nil
                }
            } else {
                if wordStart + prefixLen <= cursor {
                    let prefixRange = NSRange(location: wordStart, length: prefixLen)
                    if text.substring(with: prefixRange) == trigger.prefix {
                        let replaceRange = NSRange(location: wordStart, length: cursor - wordStart)
                        if !intersects(tokenRanges, range: replaceRange) {
                            let query = text.substring(with: NSRange(location: wordStart + prefixLen, length: cursor - wordStart - prefixLen))
                            candidate = Match(trigger: trigger, query: query, replaceRange: replaceRange)
                        } else {
                            candidate = nil
                        }
                    } else {
                        candidate = nil
                    }
                } else {
                    candidate = nil
                }
            }

            if let candidate {
                if let currentBest = best {
                    if candidate.replaceRange.location > currentBest.replaceRange.location ||
                       (candidate.replaceRange.location == currentBest.replaceRange.location &&
                        candidate.trigger.prefix.count > currentBest.trigger.prefix.count) {
                        best = candidate
                    }
                } else {
                    best = candidate
                }
            }
        }
        return best
    }

    static func filter(items: [GofastrBlockTriggerItem], query: String) -> [GofastrBlockTriggerItem] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !q.isEmpty else { return items }
        var prefixMatches: [GofastrBlockTriggerItem] = []
        var otherMatches: [GofastrBlockTriggerItem] = []
        for item in items {
            let labelLower = item.label.lowercased()
            if labelLower.hasPrefix(q) {
                prefixMatches.append(item)
                continue
            }
            if labelLower.contains(q) ||
               (item.subtitle?.lowercased().contains(q) == true) ||
               (item.badge?.lowercased().contains(q) == true) ||
               (item.keywords?.lowercased().contains(q) == true) {
                otherMatches.append(item)
            }
        }
        return prefixMatches + otherMatches
    }
}

/// Decides when changed text needs a new save timer.
struct GofastrBlockEditorAutoSave {
    static let delay: TimeInterval = 1
    private var text: [String]?
    private var failures = 0
    private var failed: Bool { failures > 0 }

    /// Returns true when a timer must start for this unsaved text.
    mutating func changed(title: String, markdown: String, newerWaiting: Bool) -> Bool {
        if (failed && newerWaiting) || text == [title, markdown] { return false }
        text = [title, markdown]
        return true
    }

    mutating func finished(_ ok: Bool) { failures = ok ? 0 : failures + 1 }

    /// Someone pressed Save, so the wait between tries starts over.
    mutating func pressed() { failures = 0 }

    /// The first failure of a series is announced, not each new try.
    var firstFailure: Bool { failures == 1 }

    /// How long to wait before the same text is tried again: 5 seconds, then twice as long each time, up to a minute.
    var retryDelay: TimeInterval { failed ? min(5 * pow(2, Double(min(failures, 5) - 1)), 60) : Self.delay }

    /// Refused text waits for the person while newer text is there to see.
    func mayTry(newerWaiting: Bool) -> Bool { !(failed && newerWaiting) }

    /// The app sent the document again, so text whose save failed is worth another try.
    mutating func retry() { if failed { reset() } }

    mutating func reset() { text = nil }
}

final class GofastrBlockEditorSaveCoordinator {
    private typealias Text = GofastrBlockEditorSentText

    /// One save, and the text to save after it.
    private final class Flight {
        private let lock = NSLock()
        private let title: String
        private let markdown: String
        private var result: (ok: Bool, revision: String)?
        private var next: Text?

        init(title: String, markdown: String) {
            self.title = title
            self.markdown = markdown
        }

        /// Returns false when the save has already ended.
        func add(_ text: Text) -> Bool {
            lock.lock()
            defer { lock.unlock() }
            guard result == nil else { return false }
            next = text
            return true
        }

        func finish(_ result: (ok: Bool, revision: String)) -> Text? {
            lock.lock()
            defer { lock.unlock() }
            self.result = result
            return next
        }

        /// The text as it must be saved after this save, or nil when this save stored it.
        func after(_ text: Text) -> Text? {
            lock.lock()
            defer { lock.unlock() }
            guard let result, result.ok else { return text }
            if text.title == title && text.markdown == markdown { return nil }
            var text = text
            if !result.revision.isEmpty { text.revision = result.revision }
            return text
        }
    }

    /// The save whose result the editor has not seen yet.
    private var flight: Flight?
    private(set) var isSaving = false
    private(set) var saveGeneration: UInt64 = 0
    private var activeSession: String?
    private var disposed = false
    /// The memory of the document that saves from here on belong to.
    var memory = GofastrBlockEditorMemory()
    private let dispatchWork: (@escaping () -> Void) -> Void
    private let dispatchMain: (@escaping () -> Void) -> Void

    init(
        dispatchWork: @escaping (@escaping () -> Void) -> Void = GofastrBlockEditorSaveCoordinator.runInBackground,
        dispatchMain: @escaping (@escaping () -> Void) -> Void = { DispatchQueue.main.async(execute: $0) }
    ) {
        self.dispatchWork = dispatchWork
        self.dispatchMain = dispatchMain
    }

    static func parseResponse(_ raw: String) -> (ok: Bool, revision: String) {
        guard let data = raw.data(using: .utf8),
              let decoded = try? JSONDecoder().decode(GofastrBlockEditorSaveResult.self, from: data) else {
            return (false, "")
        }
        return (decoded.ok, decoded.revision ?? "")
    }

    /// Hands over the last text of an editor. The memory keeps it when no handler got it.
    private static func send(_ text: Text, after flight: Flight?, memory: GofastrBlockEditorMemory, bridge: IOSBlockEditorBridge) {
        var last = text
        if let flight {
            guard let missed = flight.after(text) else { return memory.settled(text) }
            last = missed
        }
        let raw = bridge.leave(last.session, last.revision, last.title, last.markdown)
        guard let result = try? JSONDecoder().decode(GofastrBlockEditorSaveResult.self, from: Data(raw.utf8)) else { return }
        if result.ok { memory.saved(last, as: result.revision ?? "") }
        if result.unhandled != true { memory.settled(text) }
    }

    @discardableResult
    func startSave(
        readOnly: Bool,
        session: String?,
        revision: String,
        title: String,
        markdown: String,
        bridge: IOSBlockEditorBridge?,
        onStart: () -> Void,
        onComplete: @escaping (_ ok: Bool, _ title: String, _ markdown: String, _ revision: String) -> Void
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
        let sent = Flight(title: title, markdown: markdown)
        flight = sent
        let memory = self.memory
        dispatchWork { [weak self] in
            let raw = bridge.save(session, revision, title, markdown)
            let result = Self.parseResponse(raw)
            if result.ok { memory.saved(Text(session: session, revision: revision, title: title, markdown: markdown), as: result.revision) }
            if let next = sent.finish(result) { Self.send(next, after: sent, memory: memory, bridge: bridge) }
            self?.dispatchMain { [weak self] in
                guard let self, !self.disposed, self.saveGeneration == expectedGen else { return }
                self.isSaving = false
                self.activeSession = nil
                self.flight = nil
                onComplete(result.ok, title, markdown, result.revision)
            }
        }
        return true
    }

    /// Saves text whose editor is closing. A save in flight finishes first, and
    /// this one then starts from the revision that save stored.
    func leave(session: String?, revision: String, title: String, markdown: String, bridge: IOSBlockEditorBridge?) {
        guard !disposed, let session, GofastrBlockEditorDocument.isValidSaveSession(session), let bridge else { return }
        saveGeneration &+= 1
        activeSession = nil
        isSaving = false
        let text = Text(session: session, revision: revision, title: title, markdown: markdown)
        let memory = self.memory
        memory.leave(text)
        let before = flight
        flight = nil
        if before?.add(text) != true {
            dispatchWork { Self.send(text, after: before, memory: memory, bridge: bridge) }
        }
    }

    func cancelInFlightSave(bridge: IOSBlockEditorBridge?) {
        saveGeneration &+= 1
        let session = activeSession
        activeSession = nil
        isSaving = false
        flight = nil
        if let session {
            bridge?.cancel(session)
        }
    }

    func dispose(bridge: IOSBlockEditorBridge?) {
        disposed = true
        cancelInFlightSave(bridge: bridge)
    }
}

extension GofastrBlockEditorSaveCoordinator {
    /// Runs a save to its end, also when the app goes to the background.
    static func runInBackground(_ work: @escaping () -> Void) {
        #if canImport(UIKit)
        let task = GofastrBlockEditorBackgroundTask()
        #endif
        DispatchQueue.global(qos: .userInitiated).async {
            work()
            #if canImport(UIKit)
            task.end()
            #endif
        }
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

    /// The text without the spaces that reading it back would drop.
    var storedText: String {
        switch kind {
        case .code: return text
        case .quote, .callout:
            return text.components(separatedBy: "\n")
                .map { line in line.lastIndex { !$0.isWhitespace }.map { String(line[...$0]) } ?? "" }
                .joined(separator: "\n")
        default: return text.trimmingCharacters(in: .whitespacesAndNewlines)
        }
    }

    func matches(_ other: GofastrEditorBlock) -> Bool {
        kind == other.kind && text == other.text && checked == other.checked && language == other.language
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

            let own = block.storedText
            let rendered: String
            switch block.kind {
            case .paragraph:
                if own.isEmpty {
                    continue
                }
                rendered = own
            case .heading1:
                rendered = own.isEmpty ? "#" : "# \(own)"
            case .heading2:
                rendered = own.isEmpty ? "##" : "## \(own)"
            case .heading3:
                rendered = own.isEmpty ? "###" : "### \(own)"
            case .todo:
                let prefix = block.checked ? "- [x]" : "- [ ]"
                rendered = own.isEmpty ? prefix : "\(prefix) \(own)"
            case .bullet:
                rendered = own.isEmpty ? "-" : "- \(own)"
            case .numbered:
                rendered = own.isEmpty ? "\(numberCounter)." : "\(numberCounter). \(own)"
            case .quote:
                rendered = own
                    .components(separatedBy: "\n")
                    .map { $0.isEmpty ? ">" : "> " + $0 }
                    .joined(separator: "\n")
            case .callout:
                if own.isEmpty {
                    rendered = "> [!NOTE]"
                } else {
                    let body = own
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

/// Keeps the app running until a save ends.
private final class GofastrBlockEditorBackgroundTask {
    private let lock = NSLock()
    private var id = UIBackgroundTaskIdentifier.invalid
    private var ended = false

    init() {
        let id = UIApplication.shared.beginBackgroundTask(withName: "gofastr.blockeditor.save") { [weak self] in self?.end() }
        lock.lock()
        self.id = id
        let late = ended
        lock.unlock()
        if late { UIApplication.shared.endBackgroundTask(id) }
    }

    func end() {
        lock.lock()
        let id = id
        self.id = .invalid
        ended = true
        lock.unlock()
        if id != .invalid { UIApplication.shared.endBackgroundTask(id) }
    }
}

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

    static func color(hex: String?) -> UIColor? {
        guard let hex, GofastrBlockEditorDocument.isValidHexColorRGB(hex) else { return nil }
        let start = hex.index(after: hex.startIndex)
        guard let value = UInt32(hex[start...], radix: 16) else { return nil }
        let r = CGFloat((value >> 16) & 0xFF) / 255.0
        let g = CGFloat((value >> 8) & 0xFF) / 255.0
        let b = CGFloat(value & 0xFF) / 255.0
        return UIColor(red: r, green: g, blue: b, alpha: 1.0)
    }

    static func symbolName(for icon: String?) -> String? {
        guard let icon, !icon.isEmpty else { return nil }
        let mapped: String
        switch icon.lowercased() {
        case "at", "mention": mapped = "at"
        case "hash", "tag", "channel": mapped = "number"
        case "doc", "document", "page", "note": mapped = "doc.text"
        case "quote", "citation", "cite": mapped = "text.quote"
        case "plus", "add": mapped = "plus"
        case "link": mapped = "link"
        case "search": mapped = "magnifyingglass"
        case "calendar", "date": mapped = "calendar"
        case "person", "user", "people": mapped = "person"
        case "sparkle", "sparkles": mapped = "sparkles"
        case "check", "checklist", "todo": mapped = "checklist"
        case "code": mapped = "chevron.left.forwardslash.chevron.right"
        case "image", "photo": mapped = "photo"
        case "paperclip", "attachment", "attach": mapped = "paperclip"
        case "folder": mapped = "folder"
        case "star": mapped = "star"
        case "bookmark": mapped = "bookmark"
        default: mapped = icon
        }
        return UIImage(systemName: mapped) != nil ? mapped : nil
    }

    static func tokenAttributes(
        wireText: String,
        tokenID: String,
        tintHex: String?,
        kind: GofastrBlockKind,
        checked: Bool,
        accent: UIColor
    ) -> [NSAttributedString.Key: Any] {
        let base = baseFont(for: kind)
        let tokenFont = UIFont.systemFont(ofSize: base.pointSize, weight: .semibold)
        let resolvedTint = color(hex: tintHex) ?? accent
        let para = NSMutableParagraphStyle()
        para.lineSpacing = kind == .code ? 3.5 : (kind == .heading1 || kind == .heading2 ? 2.5 : 4.5)
        var attrs: [NSAttributedString.Key: Any] = [
            .font: tokenFont,
            .foregroundColor: checked && kind == .todo ? resolvedTint.withAlphaComponent(0.6) : resolvedTint,
            .backgroundColor: resolvedTint.withAlphaComponent(0.16),
            .paragraphStyle: para,
            .blockEditorTokenInsertText: wireText,
            .blockEditorTokenID: tokenID
        ]
        if let tintHex, !tintHex.isEmpty {
            attrs[.blockEditorTokenTint] = tintHex
        }
        if kind == .todo && checked {
            attrs[.strikethroughStyle] = NSUnderlineStyle.single.rawValue
            attrs[.strikethroughColor] = resolvedTint.withAlphaComponent(0.5)
        }
        return attrs
    }

    static func makeTokenAttributedString(
        label: String,
        wireText: String,
        tintHex: String?,
        kind: GofastrBlockKind,
        checked: Bool,
        accent: UIColor
    ) -> NSAttributedString {
        let attrs = tokenAttributes(
            wireText: wireText,
            tokenID: UUID().uuidString,
            tintHex: tintHex,
            kind: kind,
            checked: checked,
            accent: accent
        )
        return NSAttributedString(string: "\u{2009}\(label)\u{2009}", attributes: attrs)
    }

    static func styleLive(textStorage: NSTextStorage, kind: GofastrBlockKind, checked: Bool, accent: UIColor) {
        let text = textStorage.string
        let full = NSRange(location: 0, length: (text as NSString).length)
        let base = baseAttributes(for: kind, checked: checked)

        // Preserve any existing inline tokens before restyling plain runs.
        var savedTokens: [(range: NSRange, wire: String, id: String, tint: String?)] = []
        for tokRange in GofastrBlockTokenCodec.tokenRanges(in: textStorage) {
            let attrs = textStorage.attributes(at: tokRange.location, effectiveRange: nil)
            if let wire = attrs[.blockEditorTokenInsertText] as? String {
                let id = (attrs[.blockEditorTokenID] as? String) ?? UUID().uuidString
                let tint = attrs[.blockEditorTokenTint] as? String
                savedTokens.append((tokRange, wire, id, tint))
            }
        }
        let tokenRanges = savedTokens.map(\.range)
        func intersectsToken(_ range: NSRange) -> Bool {
            let s = range.location
            let e = NSMaxRange(range)
            return tokenRanges.contains { s < NSMaxRange($0) && e > $0.location }
        }

        textStorage.beginEditing()
        textStorage.setAttributes(base, range: full)

        if kind != .code && full.length > 0 {
            let font = baseFont(for: kind)
            let syntaxColor = UIColor.tertiaryLabel.withAlphaComponent(0.6)

            for m in boldRegex.matches(in: text, range: full) where !intersectsToken(m.range) {
                let inner = m.range(at: 1)
                textStorage.addAttribute(.font, value: fontWithTrait(font, trait: .traitBold), range: inner)
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location, length: 2))
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location + m.range.length - 2, length: 2))
            }

            for m in italicRegex.matches(in: text, range: full) where !intersectsToken(m.range) {
                let inner = m.range(at: 1)
                textStorage.addAttribute(.font, value: fontWithTrait(font, trait: .traitItalic), range: inner)
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location, length: 1))
                textStorage.addAttribute(.foregroundColor, value: syntaxColor, range: NSRange(location: m.range.location + m.range.length - 1, length: 1))
            }

            for m in strikeRegex.matches(in: text, range: full) where !intersectsToken(m.range) {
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
            for m in codeRegex.matches(in: text, range: full) where !intersectsToken(m.range) {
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

        for tok in savedTokens {
            let tokAttrs = tokenAttributes(
                wireText: tok.wire,
                tokenID: tok.id,
                tintHex: tok.tint,
                kind: kind,
                checked: checked,
                accent: accent
            )
            textStorage.setAttributes(tokAttrs, range: tok.range)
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
    var onAtomicTokenDelete: ((NSRange) -> Bool)?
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
        if selectedRange.length == 0 && selectedRange.location > 0,
           let tokRange = GofastrBlockTokenCodec.tokenRange(in: attributedText, containing: selectedRange.location - 1),
           let onAtomicTokenDelete, onAtomicTokenDelete(tokRange) {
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

private final class GofastrBlockTriggerTray: UIView {
    var onSelect: ((GofastrBlockTriggerItem) -> Void)?
    var onDismiss: (() -> Void)?

    private let headerLabel = UILabel()
    private let listStack = UIStackView()
    private let scrollView = UIScrollView()
    private var heightConstraint: NSLayoutConstraint?

    override init(frame: CGRect) {
        super.init(frame: frame)
        backgroundColor = .secondarySystemBackground
        layer.cornerRadius = 14
        layer.cornerCurve = .continuous
        layer.borderWidth = 0.75
        layer.borderColor = UIColor.separator.cgColor
        layer.shadowColor = UIColor.black.cgColor
        layer.shadowOpacity = 0.08
        layer.shadowOffset = CGSize(width: 0, height: 3)
        layer.shadowRadius = 8
        accessibilityIdentifier = "gofastr.blockeditor.trigger.tray"
        isHidden = true

        headerLabel.font = UIFont.systemFont(ofSize: 12, weight: .semibold)
        headerLabel.textColor = .secondaryLabel

        let closeButton = UIButton(type: .system)
        closeButton.setImage(UIImage(systemName: "xmark.circle.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 17, weight: .medium)), for: .normal)
        closeButton.tintColor = .tertiaryLabel
        closeButton.accessibilityIdentifier = "gofastr.blockeditor.trigger.tray.dismiss"
        closeButton.accessibilityLabel = "Dismiss suggestions"
        closeButton.addAction(UIAction { [weak self] _ in self?.onDismiss?() }, for: .touchUpInside)

        let spacer = UIView()
        spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)

        let header = UIStackView(arrangedSubviews: [headerLabel, spacer, closeButton])
        header.axis = .horizontal
        header.alignment = .center
        header.spacing = 6
        header.translatesAutoresizingMaskIntoConstraints = false
        addSubview(header)

        let hairline = UIView()
        hairline.backgroundColor = .separator
        hairline.translatesAutoresizingMaskIntoConstraints = false
        addSubview(hairline)

        scrollView.showsVerticalScrollIndicator = true
        scrollView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(scrollView)

        listStack.axis = .vertical
        listStack.spacing = 4
        listStack.translatesAutoresizingMaskIntoConstraints = false
        scrollView.addSubview(listStack)

        let scrollHeight = scrollView.heightAnchor.constraint(equalToConstant: 0)
        scrollHeight.priority = .defaultHigh
        self.heightConstraint = scrollHeight

        NSLayoutConstraint.activate([
            header.topAnchor.constraint(equalTo: topAnchor, constant: 8),
            header.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 12),
            header.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -10),

            hairline.topAnchor.constraint(equalTo: header.bottomAnchor, constant: 6),
            hairline.leadingAnchor.constraint(equalTo: leadingAnchor),
            hairline.trailingAnchor.constraint(equalTo: trailingAnchor),
            hairline.heightAnchor.constraint(equalToConstant: 0.5),

            scrollView.topAnchor.constraint(equalTo: hairline.bottomAnchor, constant: 4),
            scrollView.leadingAnchor.constraint(equalTo: leadingAnchor),
            scrollView.trailingAnchor.constraint(equalTo: trailingAnchor),
            scrollView.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -6),
            scrollHeight,

            listStack.topAnchor.constraint(equalTo: scrollView.contentLayoutGuide.topAnchor, constant: 2),
            listStack.bottomAnchor.constraint(equalTo: scrollView.contentLayoutGuide.bottomAnchor, constant: -2),
            listStack.leadingAnchor.constraint(equalTo: scrollView.contentLayoutGuide.leadingAnchor, constant: 8),
            listStack.trailingAnchor.constraint(equalTo: scrollView.contentLayoutGuide.trailingAnchor, constant: -8),
            listStack.widthAnchor.constraint(equalTo: scrollView.frameLayoutGuide.widthAnchor, constant: -16)
        ])
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) not supported") }

    override func traitCollectionDidChange(_ previousTraitCollection: UITraitCollection?) {
        super.traitCollectionDidChange(previousTraitCollection)
        layer.borderColor = UIColor.separator.resolvedColor(with: traitCollection).cgColor
    }

    func update(title: String, items: [GofastrBlockTriggerItem]) {
        headerLabel.text = title
        for sub in listStack.arrangedSubviews {
            listStack.removeArrangedSubview(sub)
            sub.removeFromSuperview()
        }
        if items.isEmpty {
            let empty = UILabel()
            empty.text = "No matching items"
            empty.font = UIFont.systemFont(ofSize: 13.5, weight: .regular)
            empty.textColor = .tertiaryLabel
            empty.textAlignment = .center
            empty.heightAnchor.constraint(equalToConstant: 36).isActive = true
            listStack.addArrangedSubview(empty)
            heightConstraint?.constant = 42
        } else {
            let visibleLimit = min(items.count, 50)
            for item in items.prefix(visibleLimit) {
                listStack.addArrangedSubview(makeRow(item: item))
            }
            let rowHeight: CGFloat = 46
            let desired = min(CGFloat(min(items.count, 5)) * rowHeight + 8, 232)
            heightConstraint?.constant = desired
        }
        isHidden = false
    }

    func hide() {
        isHidden = true
        removeFromSuperview()
    }

    private func makeRow(item: GofastrBlockTriggerItem) -> UIControl {
        let card = UIControl()
        card.backgroundColor = .tertiarySystemBackground
        card.layer.cornerRadius = 10
        card.layer.cornerCurve = .continuous
        card.accessibilityIdentifier = "gofastr.blockeditor.trigger.item.\(item.id)"
        card.accessibilityLabel = [item.label, item.subtitle, item.badge].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
        card.accessibilityTraits = .button
        card.addAction(UIAction { [weak self] _ in
            UISelectionFeedbackGenerator().selectionChanged()
            self?.onSelect?(item)
        }, for: .touchUpInside)

        let row = UIStackView()
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 9
        row.isUserInteractionEnabled = false
        row.translatesAutoresizingMaskIntoConstraints = false

        let accentColor = GofastrInlineStyler.color(hex: item.tint) ?? tintColor ?? .systemBlue
        let dot = UIView()
        dot.backgroundColor = accentColor
        dot.layer.cornerRadius = 4
        dot.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            dot.widthAnchor.constraint(equalToConstant: 8),
            dot.heightAnchor.constraint(equalToConstant: 8)
        ])
        row.addArrangedSubview(dot)

        let nameLabel = UILabel()
        nameLabel.text = item.label
        nameLabel.font = UIFont.systemFont(ofSize: 14.5, weight: .semibold)
        nameLabel.textColor = .label
        nameLabel.lineBreakMode = .byTruncatingTail

        let textStack = UIStackView(arrangedSubviews: [nameLabel])
        textStack.axis = .vertical
        textStack.spacing = 1
        textStack.isUserInteractionEnabled = false
        if let sub = item.subtitle, !sub.isEmpty {
            let subLabel = UILabel()
            subLabel.text = sub
            subLabel.font = UIFont.systemFont(ofSize: 12, weight: .regular)
            subLabel.textColor = .secondaryLabel
            subLabel.lineBreakMode = .byTruncatingTail
            textStack.addArrangedSubview(subLabel)
        }
        row.addArrangedSubview(textStack)

        let spacer = UIView()
        spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)
        row.addArrangedSubview(spacer)

        if let badge = item.badge, !badge.isEmpty {
            let badgeView = UILabel()
            badgeView.text = " \(badge) "
            badgeView.font = UIFont.monospacedSystemFont(ofSize: 11, weight: .semibold)
            badgeView.textColor = accentColor
            badgeView.backgroundColor = accentColor.withAlphaComponent(0.14)
            badgeView.layer.cornerRadius = 6
            badgeView.layer.masksToBounds = true
            badgeView.setContentHuggingPriority(.required, for: .horizontal)
            row.addArrangedSubview(badgeView)
        }

        card.addSubview(row)
        NSLayoutConstraint.activate([
            row.topAnchor.constraint(equalTo: card.topAnchor, constant: 8),
            row.bottomAnchor.constraint(equalTo: card.bottomAnchor, constant: -8),
            row.leadingAnchor.constraint(equalTo: card.leadingAnchor, constant: 10),
            row.trailingAnchor.constraint(equalTo: card.trailingAnchor, constant: -10)
        ])
        return card
    }
}

private final class GofastrBlockTriggerSheetController: UIViewController, UISearchBarDelegate {
    private var trigger: GofastrBlockTrigger
    private var queryText: String
    private let onSelect: (GofastrBlockTriggerItem) -> Void
    private let onCancel: () -> Void
    private var didComplete = false

    private let titleLabel = UILabel()
    private let searchBar = UISearchBar()
    private let listStack = UIStackView()

    init(
        trigger: GofastrBlockTrigger,
        initialQuery: String,
        onSelect: @escaping (GofastrBlockTriggerItem) -> Void,
        onCancel: @escaping () -> Void
    ) {
        self.trigger = trigger
        self.queryText = initialQuery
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

    var prefix: String { trigger.prefix }

    func refresh(trigger next: GofastrBlockTrigger) {
        self.trigger = next
        titleLabel.text = (next.label?.isEmpty == false) ? next.label! : "Insert \(next.prefix)"
        rebuildRows()
    }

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

        titleLabel.text = (trigger.label?.isEmpty == false) ? trigger.label! : "Insert \(trigger.prefix)"
        titleLabel.font = UIFont.systemFont(ofSize: 17, weight: .bold)
        titleLabel.textColor = .label

        let closeButton = UIButton(type: .system)
        closeButton.setImage(UIImage(systemName: "xmark.circle.fill", withConfiguration: UIImage.SymbolConfiguration(pointSize: 22, weight: .medium)), for: .normal)
        closeButton.tintColor = .tertiaryLabel
        closeButton.accessibilityIdentifier = "gofastr.blockeditor.trigger.sheet.close"
        closeButton.accessibilityLabel = "Close picker"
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

        searchBar.searchBarStyle = .minimal
        searchBar.placeholder = "Search…"
        searchBar.text = queryText
        searchBar.delegate = self
        searchBar.accessibilityIdentifier = "gofastr.blockeditor.trigger.sheet.search"
        searchBar.translatesAutoresizingMaskIntoConstraints = false

        let scroll = UIScrollView()
        scroll.keyboardDismissMode = .onDrag
        scroll.translatesAutoresizingMaskIntoConstraints = false
        listStack.axis = .vertical
        listStack.spacing = 8
        listStack.translatesAutoresizingMaskIntoConstraints = false
        scroll.addSubview(listStack)

        view.addSubview(header)
        view.addSubview(searchBar)
        view.addSubview(scroll)

        NSLayoutConstraint.activate([
            header.topAnchor.constraint(equalTo: view.safeAreaLayoutGuide.topAnchor, constant: 18),
            header.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 18),
            header.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -18),

            searchBar.topAnchor.constraint(equalTo: header.bottomAnchor, constant: 8),
            searchBar.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 10),
            searchBar.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -10),

            scroll.topAnchor.constraint(equalTo: searchBar.bottomAnchor, constant: 6),
            scroll.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            scroll.trailingAnchor.constraint(equalTo: view.trailingAnchor),
            scroll.bottomAnchor.constraint(equalTo: view.bottomAnchor),

            listStack.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor, constant: 4),
            listStack.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor, constant: -28),
            listStack.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor, constant: 16),
            listStack.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor, constant: -16),
            listStack.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor, constant: -32)
        ])

        rebuildRows()
    }

    func searchBar(_ searchBar: UISearchBar, textDidChange searchText: String) {
        queryText = searchText
        rebuildRows()
    }

    func searchBarSearchButtonClicked(_ searchBar: UISearchBar) {
        let filtered = GofastrBlockTriggerEngine.filter(items: trigger.items ?? [], query: queryText)
        if let first = filtered.first {
            didComplete = true
            dismiss(animated: true) { self.onSelect(first) }
        } else {
            searchBar.resignFirstResponder()
        }
    }

    private func rebuildRows() {
        for sub in listStack.arrangedSubviews {
            listStack.removeArrangedSubview(sub)
            sub.removeFromSuperview()
        }
        let items = GofastrBlockTriggerEngine.filter(items: trigger.items ?? [], query: queryText)
        if items.isEmpty {
            let empty = UILabel()
            empty.text = "No matching items"
            empty.font = UIFont.systemFont(ofSize: 14, weight: .regular)
            empty.textColor = .tertiaryLabel
            empty.textAlignment = .center
            empty.heightAnchor.constraint(equalToConstant: 48).isActive = true
            listStack.addArrangedSubview(empty)
            return
        }
        for item in items {
            listStack.addArrangedSubview(makeCard(item: item))
        }
    }

    private func makeCard(item: GofastrBlockTriggerItem) -> UIControl {
        let card = UIControl()
        card.backgroundColor = .secondarySystemBackground
        card.layer.cornerRadius = 12
        card.layer.cornerCurve = .continuous
        card.accessibilityIdentifier = "gofastr.blockeditor.trigger.sheet.item.\(item.id)"
        card.accessibilityLabel = [item.label, item.subtitle, item.badge].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
        card.accessibilityTraits = .button
        card.addAction(UIAction { [weak self] _ in
            guard let self else { return }
            self.didComplete = true
            self.dismiss(animated: true) { self.onSelect(item) }
        }, for: .touchUpInside)

        let accent = GofastrInlineStyler.color(hex: item.tint) ?? view.tintColor ?? .systemBlue
        let dot = UIView()
        dot.backgroundColor = accent
        dot.layer.cornerRadius = 5
        dot.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            dot.widthAnchor.constraint(equalToConstant: 10),
            dot.heightAnchor.constraint(equalToConstant: 10)
        ])

        let nameLabel = UILabel()
        nameLabel.text = item.label
        nameLabel.font = UIFont.systemFont(ofSize: 15, weight: .semibold)
        nameLabel.textColor = .label

        let textStack = UIStackView(arrangedSubviews: [nameLabel])
        textStack.axis = .vertical
        textStack.spacing = 2
        textStack.isUserInteractionEnabled = false
        if let sub = item.subtitle, !sub.isEmpty {
            let subLabel = UILabel()
            subLabel.text = sub
            subLabel.font = UIFont.systemFont(ofSize: 12.5, weight: .regular)
            subLabel.textColor = .secondaryLabel
            subLabel.numberOfLines = 2
            textStack.addArrangedSubview(subLabel)
        }

        let spacer = UIView()
        spacer.isUserInteractionEnabled = false
        spacer.setContentHuggingPriority(.defaultLow, for: .horizontal)

        let row = UIStackView(arrangedSubviews: [dot, textStack, spacer])
        row.axis = .horizontal
        row.alignment = .center
        row.spacing = 10
        row.isUserInteractionEnabled = false
        row.translatesAutoresizingMaskIntoConstraints = false

        if let badge = item.badge, !badge.isEmpty {
            let badgeLabel = UILabel()
            badgeLabel.text = " \(badge) "
            badgeLabel.font = UIFont.monospacedSystemFont(ofSize: 11.5, weight: .semibold)
            badgeLabel.textColor = accent
            badgeLabel.backgroundColor = accent.withAlphaComponent(0.14)
            badgeLabel.layer.cornerRadius = 6
            badgeLabel.layer.masksToBounds = true
            badgeLabel.setContentHuggingPriority(.required, for: .horizontal)
            row.addArrangedSubview(badgeLabel)
        }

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
    var onCustomAction: ((GofastrBlockToolbarAction) -> Void)?

    private let customActionsStack = UIStackView()
    private let customDivider = UIView()
    private var headingButton: UIButton?
    private var todoButton: UIButton?
    private var bulletButton: UIButton?
    private var quoteButton: UIButton?
    private var calloutButton: UIButton?
    private var blockActionButtons: [UIButton] = []
    private var accentButtons: [UIButton] = []
    private var currentCustomActions: [GofastrBlockToolbarAction] = []
    private var editorTint: UIColor?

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

        customActionsStack.axis = .horizontal
        customActionsStack.alignment = .center
        customActionsStack.spacing = 6
        customActionsStack.isHidden = true

        customDivider.backgroundColor = .separator
        customDivider.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            customDivider.widthAnchor.constraint(equalToConstant: 0.75),
            customDivider.heightAnchor.constraint(equalToConstant: 20)
        ])
        customDivider.isHidden = true

        stack.addArrangedSubview(customActionsStack)
        stack.addArrangedSubview(customDivider)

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
        accentButtons = [plusBtn, doneBtn]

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

    func applyEditorTint(_ color: UIColor) {
        editorTint = color
        // UIKit can supply its own tint to the input accessory view.
        for button in accentButtons {
            button.tintColor = color
            button.setTitleColor(color, for: .normal)
        }
        for button in customActionsStack.arrangedSubviews {
            button.tintColor = color
        }
    }

    func setCustomActions(_ actions: [GofastrBlockToolbarAction]) {
        guard actions != currentCustomActions else { return }
        currentCustomActions = actions
        for sub in customActionsStack.arrangedSubviews {
            customActionsStack.removeArrangedSubview(sub)
            sub.removeFromSuperview()
        }
        let hasActions = !actions.isEmpty
        customActionsStack.isHidden = !hasActions
        customDivider.isHidden = !hasActions
        for action in actions {
            customActionsStack.addArrangedSubview(makeCustomPillButton(action))
        }
    }

    private func makeCustomPillButton(_ action: GofastrBlockToolbarAction) -> UIButton {
        let button = UIButton(type: .system)
        button.tintColor = editorTint
        var cfg = UIButton.Configuration.tinted()
        cfg.title = action.label
        cfg.cornerStyle = .capsule
        cfg.contentInsets = NSDirectionalEdgeInsets(top: 5, leading: 10, bottom: 5, trailing: 10)
        if let sym = GofastrInlineStyler.symbolName(for: action.icon) {
            cfg.image = UIImage(systemName: sym, withConfiguration: UIImage.SymbolConfiguration(pointSize: 12, weight: .semibold))
            cfg.imagePadding = 4
        }
        cfg.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { incoming in
            var out = incoming
            out.font = UIFont.systemFont(ofSize: 12.5, weight: .semibold)
            return out
        }
        button.configuration = cfg
        button.accessibilityIdentifier = "gofastr.blockeditor.tool.custom.\(action.id)"
        button.accessibilityLabel = action.label
        button.addAction(UIAction { [weak self] _ in
            UISelectionFeedbackGenerator().selectionChanged()
            self?.onCustomAction?(action)
        }, for: .touchUpInside)
        return button
    }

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
        let accent = editorTint ?? tintColor ?? .systemBlue
        button.backgroundColor = active ? accent.withAlphaComponent(0.14) : .clear
        button.tintColor = active ? accent : .label
        button.setTitleColor(active ? accent : .label, for: .normal)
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
        // Accent buttons take the editor's tint when the keyboard opens.
        b.tintColor = accent ? nil : .label
        if !accent { b.setTitleColor(.label, for: .normal) }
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
    private var onAtomicTokenDelete: (NSRange) -> Bool
    private let tokens: () -> [GofastrBlockEditorToken]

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
        onBackspaceAtStart: @escaping () -> Void,
        onAtomicTokenDelete: @escaping (NSRange) -> Bool,
        tokens: @escaping () -> [GofastrBlockEditorToken]
    ) {
        self.tokens = tokens
        self.blockID = block.id
        self.kind = block.kind
        self.onToggleCheck = onToggleCheck
        self.onDeleteDivider = onDeleteDivider
        self.onBackspaceAtStart = onBackspaceAtStart
        self.onAtomicTokenDelete = onAtomicTokenDelete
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
        if GofastrBlockTokenCodec.serialize(tv.attributedText) != block.text {
            show(block.text, in: tv, checked: block.checked)
        }
        tv.isEditable = editable
        tv.delegate = delegate
        tv.inputAccessoryView = editable ? toolbar : nil
        tv.onBackspaceAtStart = onBackspaceAtStart
        tv.onAtomicTokenDelete = onAtomicTokenDelete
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

    /// Shows a stored text, with the links the document names as their labels.
    private func show(_ stored: String, in tv: GofastrBlockTextView, checked: Bool) {
        let parts = kind == .code ? [] : GofastrBlockEditorToken.split(stored, known: tokens())
        guard parts.contains(where: { $0.token != nil }) else {
            tv.text = stored
            return
        }
        let shown = NSMutableAttributedString()
        for part in parts {
            if let token = part.token {
                shown.append(GofastrInlineStyler.makeTokenAttributedString(
                    label: token.label, wireText: token.text, tintHex: token.tint, kind: kind, checked: checked, accent: tintColor))
            } else {
                shown.append(NSAttributedString(string: part.text, attributes: GofastrInlineStyler.baseAttributes(for: kind, checked: checked)))
            }
        }
        tv.attributedText = shown
    }

    func updateTextInPlace(_ text: String, checked: Bool) {
        guard let tv = textView else { return }
        if GofastrBlockTokenCodec.serialize(tv.attributedText) != text {
            show(text, in: tv, checked: checked)
        }
        GofastrInlineStyler.styleLive(textStorage: tv.textStorage, kind: kind, checked: checked, accent: tintColor)
        tv.typingAttributes = GofastrInlineStyler.baseAttributes(for: kind, checked: checked)
        tv.updatePlaceholder()
        tv.invalidateIntrinsicContentSize()
    }

    func updateAttributedTextInPlace(_ attributed: NSAttributedString, checked: Bool) {
        guard let tv = textView else { return }
        tv.attributedText = attributed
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
            btn.backgroundColor = .clear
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
    private let triggerTray = GofastrBlockTriggerTray()
    private let customActionsScroll = UIScrollView()
    private let customActionsStack = UIStackView()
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
    private var base: GofastrBlockEditorTextBase
    private var autoSave = GofastrBlockEditorAutoSave()
    private var autoSaveTimer: DispatchWorkItem?
    /// AutoSave was turned off before the text was saved.
    private var owesSave = false
    private var isPresentingSlash = false
    private weak var activeSlashMenu: GofastrSlashMenuController?
    private var activeTriggerMatch: GofastrBlockTriggerEngine.Match?
    private var activeTriggerBlockID: UUID?
    private var dismissedTriggerKey: String?
    private var lastActionTriggerKey: String?
    private var isPresentingTriggerSheet = false
    private weak var activeTriggerSheet: GofastrBlockTriggerSheetController?
    private var updatingBlockText = false
    private weak var watchedScroll: UIScrollView?
    private var scrollWatches: [NSKeyValueObservation] = []
    private var caretWasShown = false
    private var isKeepingCaret = false
    private var renderedCustomActions: [GofastrBlockToolbarAction] = []

    var view: UIView { root }

    init(document: GofastrBlockEditorDocument, compact: Bool, emit: @escaping (String) -> Void) {
        let memory = GofastrBlockEditorMemory.of(document)
        let document = memory.current(document, opening: true)
        self.document = document
        self.emit = emit
        self.currentTitle = document.title ?? ""
        let blocks = GofastrBlockMarkdown.parse(document.markdown ?? "", ensureNonEmpty: !document.isReadOnly)
        self.blocks = blocks
        self.base = GofastrBlockEditorTextBase(title: document.title ?? "", markdown: GofastrBlockMarkdown.render(blocks), revision: document.revision ?? "")
        super.init()
        saveCoordinator.memory = memory
        showDraft()

        root.axis = .vertical
        root.spacing = compact ? 10 : 14
        root.backgroundColor = .clear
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
        guard savesItself else {
            cancelInFlightSave()
            updateDirtyStatus()
            return
        }
        if isDirty() { triggerSave(announced: false) }
    }

    private var savesItself: Bool { document.canSave && (document.autoSave == true || owesSave) }

    /// The save session, with the ID that tells Go which text this one starts from, and the number of the save.
    private var session: String? {
        guard let session = document.saveSession, !session.isEmpty else { return nil }
        return session + "." + base.saveID
    }

    /// Opens a new document with the unsaved text the app or an earlier editor kept for it.
    private func showDraft() {
        guard !document.isReadOnly else { return }
        let left = saveCoordinator.memory.take()
        if let left {
            // It was typed onto the draft, if there is one.
            base.takeOver(left)
            currentTitle = left.title
            // It may be over the limit.
            blocks = GofastrBlockMarkdown.parse(left.markdown, ensureNonEmpty: true, maxBlocks: 0)
        } else if let draft = document.draft {
            base.restored()
            currentTitle = draft.title ?? ""
            blocks = GofastrBlockMarkdown.parse(draft.markdown ?? "", ensureNonEmpty: true)
        }
    }

    /// Hands unsaved text to Go when this editor stops showing its document.
    private func leaveText() {
        autoSaveTimer?.cancel()
        autoSaveTimer = nil
        autoSave.reset()
        guard savesItself, saveCoordinator.isSaving || isDirty() else { return }
        owesSave = false
        saveCoordinator.leave(
            session: session, revision: base.revision, title: currentTitle,
            markdown: GofastrBlockMarkdown.render(blocks), bridge: GofastrBlockEditorComponent.bridge)
        base.stopSaving()
    }

    private func scheduleAutoSave() {
        guard !disposed, !saveCoordinator.isSaving else { return }
        if !isDirty() { owesSave = false }
        guard savesItself, isDirty() else {
            autoSaveTimer?.cancel()
            autoSaveTimer = nil
            autoSave.reset()
            return
        }
        if autoSave.changed(title: currentTitle, markdown: GofastrBlockMarkdown.render(blocks), newerWaiting: base.waiting) {
            startAutoSaveTimer()
        }
    }

    private func startAutoSaveTimer(after delay: TimeInterval = GofastrBlockEditorAutoSave.delay) {
        autoSaveTimer?.cancel()
        let timer = DispatchWorkItem { [weak self] in
            guard let self, !self.disposed, self.savesItself, self.isDirty(),
                  self.autoSave.mayTry(newerWaiting: self.base.waiting) else { return }
            // A half-typed character is not text yet.
            if self.isComposing() { self.startAutoSaveTimer() } else { self.triggerSave(announced: false) }
        }
        autoSaveTimer = timer
        DispatchQueue.main.asyncAfter(deadline: .now() + delay, execute: timer)
    }

    private func isComposing() -> Bool {
        ([titleView] + rowViews.values.compactMap { $0.textView }).contains { $0.markedTextRange != nil }
    }

    func update(payload: String, emit: @escaping (String) -> Void) throws {
        let received = try GofastrBlockEditorDocument.decode(payload)
        let memory = GofastrBlockEditorMemory.of(received)
        let sameDocument = received.id == document.id
        let next = memory.current(received, opening: !sameDocument)
        self.emit = emit

        let modeChanged = next.isReadOnly != document.isReadOnly
        let sessionChanged = (next.saveSession ?? "") != (document.saveSession ?? "")

        if !sameDocument || modeChanged || (next.saveSession ?? "").isEmpty {
            leaveText()
        } else if savesItself, next.autoSave != true, saveCoordinator.isSaving || isDirty() {
            owesSave = true
        }
        autoSave.retry()
        document = next
        saveCoordinator.memory = memory
        if sessionChanged && saveCoordinator.isSaving {
            cancelInFlightSave()
        }
        applyChrome()
        keepCaretInView()

        showText(replacing: !sameDocument || modeChanged)
    }

    /// Notes whether the cursor is on screen, so a change in the page's height
    /// can tell someone typing from someone reading elsewhere.
    private func watchCaret() {
        if let scroll = enclosingScrollView(), scroll !== watchedScroll {
            watchedScroll = scroll
            scrollWatches = [
                scroll.observe(\.contentSize, options: [.old, .new]) { [weak self] _, change in
                    if change.oldValue != change.newValue { MainActor.assumeIsolated { self?.keepCaretInView() } }
                },
                // A new height sets the same offset again before it is reported.
                scroll.observe(\.contentOffset, options: [.old, .new]) { [weak self] _, change in
                    if change.oldValue != change.newValue { MainActor.assumeIsolated { self?.noteCaret() } }
                },
            ]
        }
        noteCaret()
    }

    private func noteCaret() {
        guard !isKeepingCaret else { return }
        caretWasShown = focusedTextView().map { showsCaret($0, whole: false) } ?? false
    }

    /// Anything above the line being typed can grow, such as a notice above the
    /// editor, and push that line below the keyboard.
    private func keepCaretInView() {
        guard !isKeepingCaret, caretWasShown else { return }
        isKeepingCaret = true
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.isKeepingCaret = false
            guard !self.disposed, let textView = self.focusedTextView() else { return }
            textView.window?.layoutIfNeeded()
            if !self.showsCaret(textView) { self.scrollCaretIntoView(textView) }
            self.noteCaret()
        }
    }

    private func focusedTextView() -> UITextView? {
        ([titleView] + rowViews.values.compactMap { $0.textView }).first { $0.isFirstResponder }
    }

    private func showsCaret(_ textView: UITextView, whole: Bool = true) -> Bool {
        guard let scroll = enclosingScrollView(), let range = textView.selectedTextRange else { return true }
        let caret = textView.convert(textView.caretRect(for: range.end), to: scroll)
        let visible = scroll.bounds.inset(by: scroll.adjustedContentInset)
        return whole ? caret.minY >= visible.minY && caret.maxY <= visible.maxY : caret.maxY > visible.minY && caret.minY < visible.maxY
    }

    private func keepsText() -> Bool {
        if document.isReadOnly { return false }
        if saveCoordinator.isSaving || isDirty() { return true }
        if isComposing() { return true }
        // An open menu acts on a block of the text it was opened for.
        if (isPresentingSlash || isPresentingTriggerSheet) && !(document.revision ?? "").isEmpty { return true }
        return isActivelyEditing() && (document.revision ?? "").isEmpty
    }

    private func showWaitingText() {
        guard base.waiting else { return }
        DispatchQueue.main.async { [weak self] in
            guard let self, !self.disposed, self.base.waiting, !self.keepsText() else { return }
            self.showText(replacing: false)
        }
    }

    /// Shows the document's text unless the reader is changing the current one.
    private func showText(replacing: Bool) {
        let next = document
        let nextTitle = next.title ?? ""
        let nextBlocks = GofastrBlockMarkdown.parse(next.markdown ?? "", ensureNonEmpty: !next.isReadOnly)
        let nextMarkdown = GofastrBlockMarkdown.render(nextBlocks)

        if replacing {
            base = GofastrBlockEditorTextBase(title: nextTitle, markdown: nextMarkdown, revision: next.revision ?? "")
        } else if !base.offer(
            title: nextTitle, markdown: nextMarkdown, revision: next.revision ?? "",
            currentTitle: currentTitle, currentMarkdown: GofastrBlockMarkdown.render(blocks), held: keepsText()) {
            refreshOpenTriggerPresentation()
            updateDirtyStatus()
            return
        }

        cancelInFlightSave()
        dismissSlashMenuIfNeeded()
        let suggesting = !triggerTray.isHidden && activeTriggerMatch != nil
        dismissTriggerUI(rememberDismissed: false)
        currentTitle = nextTitle
        if !replacing, !next.isReadOnly, titleView.isFirstResponder {
            currentTitle = GofastrBlockEditorTextBase.withOuterSpaces(nextTitle, around: titleView.text ?? "")
        }
        if replacing {
            blocks = nextBlocks
            showDraft()
        }
        if titleView.text != currentTitle {
            let old = titleView.text ?? ""
            let selected = titleView.selectedRange
            titleView.text = currentTitle
            let start = GofastrBlockEditorTextBase.follow(selected.location, from: old, to: currentTitle)
            let end = GofastrBlockEditorTextBase.follow(NSMaxRange(selected), from: old, to: currentTitle)
            titleView.selectedRange = NSRange(location: start, length: max(0, end - start))
        }
        titleView.isEditable = !next.isReadOnly
        titleView.inputAccessoryView = next.isReadOnly ? nil : toolbar
        titleView.updatePlaceholder()
        if replacing {
            activeBlockID = nil
            toolbar.setBlockControlsEnabled(false)
            rebuildBlockViews(focusID: nil)
        } else {
            let typing = next.isReadOnly ? nil : blocks.firstIndex { rowViews[$0.id]?.textView?.isFirstResponder == true }
            replaceChangedRows(with: GofastrBlockEditorTextBase.keep(blocks, in: nextBlocks, typing: typing))
            // Suggestions stay open while the cursor is still behind their prefix.
            if suggesting, let idx = activeBlockIndex(), let textView = rowViews[blocks[idx].id]?.textView {
                evaluateTriggers(for: textView, blockIndex: idx, allowSideEffects: false)
            }
        }
        updateDirtyStatus()
    }

    /// Unchanged rows stay in place, with their focus, selection and undo.
    private func replaceChangedRows(with next: [GofastrEditorBlock]) {
        let old = blocks
        let kept = Set(next.map { $0.id })
        var focus: (id: UUID, cursor: Int)?
        if let at = old.firstIndex(where: { rowViews[$0.id]?.textView?.isFirstResponder == true }),
           let textView = rowViews[old[at].id]?.textView,
           !kept.contains(old[at].id),
           let to = GofastrBlockEditorTextBase.follow(at, from: old, to: next) {
            let shown = textView.attributedText.attributedSubstring(from: NSRange(location: 0, length: textView.selectedRange.location))
            let stored = GofastrBlockEditorTextBase.follow(
                (GofastrBlockTokenCodec.serialize(shown) as NSString).length,
                from: GofastrBlockTokenCodec.serialize(textView.attributedText), to: next[to].text)
            let known = next[to].kind == .code ? [] : document.tokens ?? []
            focus = (next[to].id, GofastrBlockEditorToken.offset(stored, in: GofastrBlockEditorToken.split(next[to].text, known: known)) {
                // The space a shown label takes.
                GofastrInlineStyler.makeTokenAttributedString(
                    label: $0.label, wireText: $0.text, tintHex: nil, kind: next[to].kind, checked: false, accent: .label).length
            })
        }
        blocks = next
        // Stale rows leave the window last, so the keyboard stays up while the
        // focus moves.
        let stale = old.filter { !kept.contains($0.id) }.compactMap { rowViews.removeValue(forKey: $0.id) }
        stale.forEach { blocksStack.removeArrangedSubview($0) }
        for (idx, block) in next.enumerated() where rowViews[block.id] == nil {
            let row = makeRowView(
                for: block,
                numberIndex: numberIndex(for: idx),
                showPlaceholder: next.count == 1 || block.id == focus?.id || block.kind != .paragraph
            )
            rowViews[block.id] = row
            blocksStack.insertArrangedSubview(row, at: idx)
        }
        refreshNumbers()
        if let focus {
            // A text view that takes focus scrolls to its cursor in its next
            // layout, even for someone reading elsewhere.
            let scroll = enclosingScrollView()
            let offset = scroll?.contentOffset
            focusRow(blockID: focus.id, cursorLocation: focus.cursor, scroll: false)
            rowViews[focus.id]?.textView?.layoutIfNeeded()
            if let scroll, let offset, scroll.contentOffset != offset { scroll.contentOffset = offset }
        } else if activeBlockIndex() == nil {
            activeBlockID = nil
            toolbar.setBlockControlsEnabled(false)
        }
        stale.forEach { $0.removeFromSuperview() }
    }

    func dispose() {
        guard !disposed else { return }
        leaveText()
        disposed = true
        NotificationCenter.default.removeObserver(self)
        saveCoordinator.dispose(bridge: GofastrBlockEditorComponent.bridge)
        saveButton.isEnabled = false
        dismissSlashMenuIfNeeded()
        dismissTriggerUI(rememberDismissed: false)
        root.endEditing(true)
        scrollWatches = []
        emit = { _ in }
    }

    deinit {
        disposed = true
        NotificationCenter.default.removeObserver(self)
        saveCoordinator.dispose(bridge: GofastrBlockEditorComponent.bridge)
        let presentedMenu = activeSlashMenu
        let presentedTriggerSheet = activeTriggerSheet
        activeSlashMenu = nil
        activeTriggerSheet = nil
        let dismissPresented = {
            if let presentedMenu, presentedMenu.presentingViewController != nil {
                presentedMenu.dismiss(animated: false)
            }
            if let presentedTriggerSheet, presentedTriggerSheet.presentingViewController != nil {
                presentedTriggerSheet.dismiss(animated: false)
            }
        }
        if presentedMenu != nil || presentedTriggerSheet != nil {
            if Thread.isMainThread {
                dismissPresented()
            } else {
                DispatchQueue.main.async(execute: dismissPresented)
            }
        }
    }

    private func cancelInFlightSave() {
        saveCoordinator.cancelInFlightSave(bridge: GofastrBlockEditorComponent.bridge)
        autoSave.reset()
        base.stopSaving()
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
        base.isDirty(title: currentTitle, markdown: GofastrBlockMarkdown.render(blocks))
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

        triggerTray.onSelect = { [weak self] item in
            guard let self, let match = self.activeTriggerMatch, let blockID = self.activeTriggerBlockID else { return }
            self.applyTriggerItem(item, match: match, blockID: blockID)
        }
        triggerTray.onDismiss = { [weak self] in
            self?.dismissTriggerUI(rememberDismissed: true)
        }

        customActionsScroll.showsHorizontalScrollIndicator = false
        customActionsScroll.accessibilityIdentifier = "gofastr.blockeditor.toolbar.actions"
        customActionsScroll.isHidden = true
        customActionsStack.axis = .horizontal
        customActionsStack.alignment = .center
        customActionsStack.spacing = 8
        customActionsStack.translatesAutoresizingMaskIntoConstraints = false
        customActionsScroll.addSubview(customActionsStack)
        NSLayoutConstraint.activate([
            customActionsScroll.heightAnchor.constraint(equalToConstant: 36),
            customActionsStack.topAnchor.constraint(equalTo: customActionsScroll.contentLayoutGuide.topAnchor),
            customActionsStack.bottomAnchor.constraint(equalTo: customActionsScroll.contentLayoutGuide.bottomAnchor),
            customActionsStack.leadingAnchor.constraint(equalTo: customActionsScroll.contentLayoutGuide.leadingAnchor),
            customActionsStack.trailingAnchor.constraint(equalTo: customActionsScroll.contentLayoutGuide.trailingAnchor),
            customActionsStack.heightAnchor.constraint(equalTo: customActionsScroll.frameLayoutGuide.heightAnchor)
        ])
        root.addArrangedSubview(customActionsScroll)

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

        let customActions = document.isReadOnly ? [] : (document.toolbarActions ?? [])
        toolbar.setCustomActions(customActions)
        rebuildInlineCustomActions(customActions)
        if document.isReadOnly {
            dismissTriggerUI(rememberDismissed: false)
        }
    }

    private func rebuildInlineCustomActions(_ actions: [GofastrBlockToolbarAction]) {
        customActionsScroll.isHidden = actions.isEmpty
        guard actions != renderedCustomActions else { return }
        renderedCustomActions = actions
        for sub in customActionsStack.arrangedSubviews {
            customActionsStack.removeArrangedSubview(sub)
            sub.removeFromSuperview()
        }
        for act in actions {
            let btn = UIButton(type: .system)
            var cfg = UIButton.Configuration.tinted()
            cfg.title = act.label
            cfg.cornerStyle = .capsule
            cfg.contentInsets = NSDirectionalEdgeInsets(top: 6, leading: 11, bottom: 6, trailing: 12)
            if let sym = GofastrInlineStyler.symbolName(for: act.icon) {
                cfg.image = UIImage(systemName: sym, withConfiguration: UIImage.SymbolConfiguration(pointSize: 12, weight: .semibold))
                cfg.imagePadding = 5
            }
            cfg.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { incoming in
                var out = incoming
                out.font = UIFont.systemFont(ofSize: 12.5, weight: .semibold)
                return out
            }
            btn.configuration = cfg
            btn.accessibilityIdentifier = "gofastr.blockeditor.action.\(act.id)"
            btn.accessibilityLabel = act.label
            btn.addAction(UIAction { [weak self] _ in
                UISelectionFeedbackGenerator().selectionChanged()
                self?.handleCustomToolbarAction(act)
            }, for: .touchUpInside)
            customActionsStack.addArrangedSubview(btn)
        }
    }

    private func updateDirtyStatus() {
        scheduleAutoSave()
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
        if base.waiting {
            let newer = "Newer version available"
            if statusLabel.text != newer { UIAccessibility.post(notification: .announcement, argument: newer) }
            updateStatusPill(text: newer, color: .systemOrange)
            showWaitingText()
        } else if isDirty() {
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
        toolbar.onCustomAction = { [weak self] action in self?.handleCustomToolbarAction(action) }
    }

    // MARK: - Save Support

    private func triggerSave(announced: Bool = true) {
        guard !disposed, canSaveNow(), !saveCoordinator.isSaving else { return }
        if announced { autoSave.pressed() }
        let rendered = GofastrBlockMarkdown.render(blocks)
        let titleSnapshot = currentTitle
        saveCoordinator.startSave(
            readOnly: document.isReadOnly,
            session: session,
            revision: base.revision,
            title: titleSnapshot,
            markdown: rendered,
            bridge: GofastrBlockEditorComponent.bridge,
            onStart: { [weak self] in
                guard let self else { return }
                self.base.saving(title: titleSnapshot, markdown: rendered)
                self.saveButton.isEnabled = false
                self.updateDirtyStatus()
            },
            onComplete: { [weak self] ok, title, markdown, revision in
                guard let self, !self.disposed else { return }
                self.saveButton.isEnabled = self.canSaveNow()
                self.autoSave.finished(ok)
                if ok {
                    if self.base.saved(title: title, markdown: markdown, revision: revision) { self.showText(replacing: false) }
                    self.updateDirtyStatus()
                    if announced { UIAccessibility.post(notification: .announcement, argument: "Document saved") }
                } else {
                    self.base.failed()
                    if self.base.stopSaving() {
                        self.showText(replacing: false)
                        // The text the app sent was the text being saved.
                        if !self.isDirty() { return }
                    }
                    self.updateStatusPill(text: "Save failed", color: .systemRed)
                    self.showWaitingText()
                    if self.savesItself { self.startAutoSaveTimer(after: self.autoSave.retryDelay) }
                    self.scheduleAutoSave()
                    if self.autoSave.firstFailure { UIAccessibility.post(notification: .announcement, argument: "Save failed") }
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
            onBackspaceAtStart: { [weak self] in self?.handleBackspaceAtStart(blockID: block.id) },
            onAtomicTokenDelete: { [weak self] tokenRange in
                self?.deleteTokenRange(blockID: block.id, range: tokenRange) ?? false
            },
            tokens: { [weak self] in self?.document.tokens ?? [] }
        )
    }

    private func focusRow(blockID: UUID, cursorLocation: Int? = nil, scroll: Bool = true) {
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
        if scroll { scrollCaretIntoView(tv) }
    }

    private func insertRowInPlace(block: GofastrEditorBlock, at idx: Int, focus: Bool, cursorLocation: Int = 0) {
        let clampedIndex = min(max(0, idx), blocks.count)
        triggerTray.hide()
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
        toolbar.applyEditorTint(textView.tintColor ?? root.tintColor ?? .systemBlue)
        watchCaret()
        if textView === titleView {
            activeBlockID = nil
            toolbar.setBlockControlsEnabled(false)
            dismissTriggerUI(rememberDismissed: false)
            return
        }
        if let idx = index(for: textView) {
            if activeTriggerBlockID != blocks[idx].id {
                dismissTriggerUI(rememberDismissed: false)
            }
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

    func textViewDidChangeSelection(_ textView: UITextView) {
        noteCaret()
    }

    func textViewDidEndEditing(_ textView: UITextView) {
        showWaitingText()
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

        if let idx = index(for: textView) {
            if textView.markedTextRange == nil,
               let expanded = GofastrBlockTokenCodec.expandedRange(in: textView.attributedText, intersecting: range) {
                // UIKit makes the change itself, so it can be undone.
                textView.typingAttributes = GofastrInlineStyler.baseAttributes(for: blocks[idx].kind, checked: blocks[idx].checked)
                if text.isEmpty { return !Self.delete(expanded, in: textView) }
                if expanded == range { return true }
                textView.selectedRange = expanded
                textView.insertText(text)
                return false
            }

            if text == "\n", textView.markedTextRange == nil {
                let block = blocks[idx]
                if block.kind == .code {
                    return true
                }
                handleEnter(at: idx, textView: textView, range: range)
                return false
            }
        }
        return true
    }

    func textViewDidChange(_ textView: UITextView) {
        if updatingBlockText { return }
        if textView === titleView {
            currentTitle = textView.text ?? ""
            titleView.updatePlaceholder()
            updateDirtyStatus()
            return
        }

        guard let idx = index(for: textView) else { return }
        let serialized = GofastrBlockTokenCodec.serialize(textView.attributedText)
        let raw = textView.text ?? ""
        blocks[idx].text = serialized
        (textView as? GofastrBlockTextView)?.updatePlaceholder()

        if textView.markedTextRange == nil {
            let hasCustomSlash = (document.triggers ?? []).contains(where: { $0.prefix == "/" })
            if raw == "/" && !hasCustomSlash && blocks[idx].kind != .code && !isPresentingSlash {
                dismissTriggerUI(rememberDismissed: false)
                presentSlashMenu(replacingSlash: true)
                updateDirtyStatus()
                return
            }

            let hasTokens = !GofastrBlockTokenCodec.tokenRanges(in: textView.attributedText).isEmpty
            if !hasTokens && blocks[idx].kind != .code, applyLiveShortcutIfMatched(at: idx, raw: raw) {
                dismissTriggerUI(rememberDismissed: false)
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

            evaluateTriggers(for: textView, blockIndex: idx, allowSideEffects: true)
        }

        textView.invalidateIntrinsicContentSize()
        updateDirtyStatus()
        scrollCaretIntoView(textView)
    }

    // MARK: - Smart Enter, Backspace & Shortcuts

    private func handleEnter(at idx: Int, textView: UITextView, range: NSRange) {
        let block = blocks[idx]
        let attr = textView.attributedText ?? NSAttributedString()
        let fullLen = attr.length

        if fullLen == 0 && block.kind != .paragraph {
            blocks[idx].kind = .paragraph
            blocks[idx].checked = false
            reconfigureRowInPlace(at: idx, cursorLocation: 0, focus: true)
            updateDirtyStatus()
            return
        }

        let beforeLen = min(max(0, range.location), fullLen)
        let afterStart = min(max(beforeLen, range.location + range.length), fullLen)
        let beforeAttr = attr.attributedSubstring(from: NSRange(location: 0, length: beforeLen))
        let afterAttr = attr.attributedSubstring(from: NSRange(location: afterStart, length: fullLen - afterStart))
        guard blocks.count < GofastrBlockMarkdown.maximumBlocks else {
            return
        }
        dismissTriggerUI(rememberDismissed: false)
        blocks[idx].text = GofastrBlockTokenCodec.serialize(beforeAttr)
        rowViews[block.id]?.updateAttributedTextInPlace(beforeAttr, checked: blocks[idx].checked)

        let nextKind: GofastrBlockKind = block.kind.isListKind ? block.kind : .paragraph
        let newBlock = GofastrEditorBlock(kind: nextKind, text: GofastrBlockTokenCodec.serialize(afterAttr), checked: false)
        insertRowInPlace(block: newBlock, at: idx + 1, focus: true, cursorLocation: 0)
        if afterAttr.length > 0 && !GofastrBlockTokenCodec.tokenRanges(in: afterAttr).isEmpty {
            rowViews[newBlock.id]?.updateAttributedTextInPlace(afterAttr, checked: false)
            rowViews[newBlock.id]?.textView?.selectedRange = NSRange(location: 0, length: 0)
        }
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
        let prevAttr = rowViews[prevID]?.textView?.attributedText ?? NSAttributedString(string: blocks[idx - 1].text)
        let curAttr = rowViews[block.id]?.textView?.attributedText ?? NSAttributedString(string: block.text)
        let joinOffset = prevAttr.length
        let combined = NSMutableAttributedString(attributedString: prevAttr)
        combined.append(curAttr)
        blocks[idx - 1].text = GofastrBlockTokenCodec.serialize(combined)
        rowViews[prevID]?.updateAttributedTextInPlace(combined, checked: blocks[idx - 1].checked)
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
        let current = NSMutableAttributedString(attributedString: tv.attributedText ?? NSAttributedString())
        let sel = tv.selectedRange
        guard sel.location != NSNotFound, NSMaxRange(sel) <= current.length else { return }
        let baseAttrs = GofastrInlineStyler.baseAttributes(for: blocks[idx].kind, checked: blocks[idx].checked)
        let delimAttr = NSAttributedString(string: delim, attributes: baseAttrs)
        let selectedAttr = current.attributedSubstring(from: sel)
        let replacement = NSMutableAttributedString()
        replacement.append(delimAttr)
        replacement.append(selectedAttr)
        replacement.append(delimAttr)
        current.replaceCharacters(in: sel, with: replacement)
        updatingBlockText = true
        tv.attributedText = current
        GofastrInlineStyler.styleLive(textStorage: tv.textStorage, kind: blocks[idx].kind, checked: blocks[idx].checked, accent: root.tintColor)
        let newCursor = sel.length > 0
            ? sel.location + replacement.length
            : sel.location + delimAttr.length
        tv.selectedRange = NSRange(location: newCursor, length: 0)
        tv.typingAttributes = baseAttrs
        updatingBlockText = false
        blocks[idx].text = GofastrBlockTokenCodec.serialize(tv.attributedText)
        tv.updatePlaceholder()
        updateDirtyStatus()
    }

    // MARK: - Triggers, Custom Toolbar Actions & Inline Tokens

    /// UIKit makes the change itself, so it can be undone. Deleting a selection
    /// instead would also take a space beside it.
    private static func delete(_ range: NSRange, in textView: UITextView) -> Bool {
        guard let start = textView.position(from: textView.beginningOfDocument, offset: range.location),
              let end = textView.position(from: start, offset: range.length),
              let target = textView.textRange(from: start, to: end) else { return false }
        textView.replace(target, withText: "")
        return true
    }

    private func deleteTokenRange(blockID: UUID, range: NSRange) -> Bool {
        guard let idx = blocks.firstIndex(where: { $0.id == blockID }),
              let tv = rowViews[blockID]?.textView else { return false }
        guard range.location != NSNotFound, NSMaxRange(range) <= tv.textStorage.length else { return false }
        guard Self.delete(range, in: tv) else { return false }
        tv.typingAttributes = GofastrInlineStyler.baseAttributes(for: blocks[idx].kind, checked: blocks[idx].checked)
        tv.invalidateIntrinsicContentSize()
        dismissTriggerUI(rememberDismissed: false)
        return true
    }

    private func ensureActiveEditableBlock() -> (Int, GofastrBlockTextView)? {
        if let idx = activeBlockIndex(), let tv = rowViews[blocks[idx].id]?.textView {
            return (idx, tv)
        }
        if let idx = blocks.lastIndex(where: { $0.kind != .divider }),
           let tv = rowViews[blocks[idx].id]?.textView {
            focusRow(blockID: blocks[idx].id, cursorLocation: (tv.text as NSString?)?.length ?? 0)
            return (idx, tv)
        }
        guard blocks.count < GofastrBlockMarkdown.maximumBlocks else { return nil }
        let newBlock = GofastrEditorBlock(kind: .paragraph)
        insertRowInPlace(block: newBlock, at: blocks.count, focus: true, cursorLocation: 0)
        if let tv = rowViews[newBlock.id]?.textView {
            return (blocks.count - 1, tv)
        }
        return nil
    }

    private func handleCustomToolbarAction(_ action: GofastrBlockToolbarAction) {
        guard !disposed, !document.isReadOnly else { return }

        if let prefix = action.triggerPrefix, !prefix.isEmpty,
           let trigger = (document.triggers ?? []).first(where: { $0.prefix == prefix }) {
            guard let (idx, tv) = ensureActiveEditableBlock() else { return }
            let blockID = blocks[idx].id
            let sel = tv.selectedRange
            let caret = min(max(0, sel.location), (tv.text as NSString?)?.length ?? 0)
            switch trigger.resolvedPresentation {
            case "action":
                if let ev = trigger.event, !ev.isEmpty {
                    emit(ev)
                }
            case "sheet":
                let match = GofastrBlockTriggerEngine.Match(
                    trigger: trigger,
                    query: "",
                    replaceRange: NSRange(location: caret, length: sel.length)
                )
                activeTriggerMatch = match
                activeTriggerBlockID = blockID
                presentTriggerSheet(match: match, blockID: blockID)
            default:
                let ns = (tv.text ?? "") as NSString
                let needsSpace = caret > 0 && {
                    let ch = ns.character(at: caret - 1)
                    return ch != 0x20 && ch != 0x09 && ch != 0x0A && ch != 0x0D
                }()
                let insertion = (needsSpace ? " " : "") + prefix
                insertTextAtRange(blockIndex: idx, textView: tv, range: sel, plainText: insertion)
                dismissedTriggerKey = nil
                evaluateTriggers(for: tv, blockIndex: idx, allowSideEffects: true)
            }
        }

        if let text = action.insertText, !text.isEmpty {
            if let (idx, tv) = ensureActiveEditableBlock() {
                insertTextAtRange(blockIndex: idx, textView: tv, range: tv.selectedRange, plainText: text)
            }
        }

        if let ev = action.event, !ev.isEmpty {
            emit(ev)
        }
    }

    private func insertTextAtRange(blockIndex idx: Int, textView tv: GofastrBlockTextView, range: NSRange, plainText: String) {
        let current = NSMutableAttributedString(attributedString: tv.attributedText ?? NSAttributedString())
        let loc = min(max(0, range.location), current.length)
        let len = min(max(0, range.length), current.length - loc)
        let safeRange = NSRange(location: loc, length: len)
        let baseAttrs = GofastrInlineStyler.baseAttributes(for: blocks[idx].kind, checked: blocks[idx].checked)
        let replacement = NSAttributedString(string: plainText, attributes: baseAttrs)
        current.replaceCharacters(in: safeRange, with: replacement)
        updatingBlockText = true
        tv.attributedText = current
        GofastrInlineStyler.styleLive(textStorage: tv.textStorage, kind: blocks[idx].kind, checked: blocks[idx].checked, accent: root.tintColor)
        tv.selectedRange = NSRange(location: loc + replacement.length, length: 0)
        tv.typingAttributes = baseAttrs
        updatingBlockText = false
        blocks[idx].text = GofastrBlockTokenCodec.serialize(tv.attributedText)
        tv.updatePlaceholder()
        tv.invalidateIntrinsicContentSize()
        updateDirtyStatus()
        scrollCaretIntoView(tv)
    }

    private func evaluateTriggers(for textView: UITextView, blockIndex idx: Int, allowSideEffects: Bool) {
        guard !disposed, !document.isReadOnly else {
            dismissTriggerUI(rememberDismissed: false)
            return
        }
        let triggers = document.triggers ?? []
        guard !triggers.isEmpty else {
            dismissTriggerUI(rememberDismissed: false)
            return
        }
        let ns = (textView.text ?? "") as NSString
        let cursor = textView.selectedRange.location
        let tokenRanges = GofastrBlockTokenCodec.tokenRanges(in: textView.attributedText)
        guard let match = GofastrBlockTriggerEngine.detect(in: ns, tokenRanges: tokenRanges, cursorLocation: cursor, triggers: triggers) else {
            dismissedTriggerKey = nil
            lastActionTriggerKey = nil
            dismissTriggerUI(rememberDismissed: false)
            return
        }

        let blockID = blocks[idx].id
        let spanKey = "\(blockID.uuidString):\(match.trigger.prefix)@\(match.replaceRange.location)"
        if dismissedTriggerKey == spanKey {
            activeTriggerMatch = nil
            activeTriggerBlockID = nil
            triggerTray.hide()
            return
        }

        activeTriggerMatch = match
        activeTriggerBlockID = blockID

        switch match.trigger.resolvedPresentation {
        case "action":
            triggerTray.hide()
            guard allowSideEffects, lastActionTriggerKey != spanKey,
                  let ev = match.trigger.event, !ev.isEmpty else { return }
            lastActionTriggerKey = spanKey
            defer { lastActionTriggerKey = nil }
            if let blockTV = textView as? GofastrBlockTextView {
                insertTextAtRange(blockIndex: idx, textView: blockTV, range: match.replaceRange, plainText: "")
            }
            activeTriggerMatch = nil
            activeTriggerBlockID = nil
            emit(ev)
        case "sheet":
            triggerTray.hide()
            if allowSideEffects {
                presentTriggerSheet(match: match, blockID: blockID)
            }
        default:
            let filtered = GofastrBlockTriggerEngine.filter(items: match.trigger.items ?? [], query: match.query)
            let heading = (match.trigger.label?.isEmpty == false) ? match.trigger.label! : "Suggestions (\(match.trigger.prefix))"
            triggerTray.update(title: heading, items: filtered)
            placeTriggerTray(under: blockID)
            if allowSideEffects, let scroll = enclosingScrollView() {
                scroll.layoutIfNeeded()
                scroll.scrollRectToVisible(triggerTray.convert(triggerTray.bounds, to: scroll).insetBy(dx: 0, dy: -8), animated: false)
                scrollCaretIntoView(textView)
            }
        }
    }

    /// Suggestions sit right below the block being typed in, however long the
    /// document is. Hiding them takes them out, so rows keep their positions.
    private func placeTriggerTray(under blockID: UUID) {
        guard let row = rowViews[blockID] else { return }
        let shown = blocksStack.arrangedSubviews
        if let at = shown.firstIndex(of: row), at + 1 < shown.count, shown[at + 1] === triggerTray { return }
        triggerTray.removeFromSuperview()
        guard let at = blocksStack.arrangedSubviews.firstIndex(of: row) else { return }
        blocksStack.insertArrangedSubview(triggerTray, at: at + 1)
    }

    private func presentTriggerSheet(match: GofastrBlockTriggerEngine.Match, blockID: UUID) {
        guard !disposed, !document.isReadOnly, !isPresentingTriggerSheet else { return }
        guard let presenter = nearestViewController(), presenter.presentedViewController == nil else { return }
        isPresentingTriggerSheet = true

        let sheet = GofastrBlockTriggerSheetController(
            trigger: match.trigger,
            initialQuery: match.query,
            onSelect: { [weak self] item in
                guard let self, !self.disposed else { return }
                self.isPresentingTriggerSheet = false
                self.activeTriggerSheet = nil
                self.applyTriggerItem(item, match: match, blockID: blockID)
            },
            onCancel: { [weak self] in
                guard let self, !self.disposed else { return }
                self.isPresentingTriggerSheet = false
                self.activeTriggerSheet = nil
                self.dismissedTriggerKey = "\(blockID.uuidString):\(match.trigger.prefix)@\(match.replaceRange.location)"
                self.rowViews[blockID]?.textView?.becomeFirstResponder()
                self.showWaitingText()
            }
        )
        activeTriggerSheet = sheet
        presenter.present(sheet, animated: true)
    }

    private func applyTriggerItem(_ item: GofastrBlockTriggerItem, match: GofastrBlockTriggerEngine.Match, blockID: UUID) {
        dismissTriggerUI(rememberDismissed: false)
        dismissedTriggerKey = nil
        lastActionTriggerKey = nil

        if let idx = blocks.firstIndex(where: { $0.id == blockID }),
           let tv = rowViews[blockID]?.textView {
            let current = NSMutableAttributedString(attributedString: tv.attributedText ?? NSAttributedString())
            let loc = min(max(0, match.replaceRange.location), current.length)
            let len = min(max(0, match.replaceRange.length), current.length - loc)
            let safeRange = NSRange(location: loc, length: len)
            let baseAttrs = GofastrInlineStyler.baseAttributes(for: blocks[idx].kind, checked: blocks[idx].checked)

            let insertText = item.insertText ?? ""
            let tokenLabel = item.tokenLabel ?? ""

            let replacement = NSMutableAttributedString()
            if !insertText.isEmpty && !tokenLabel.isEmpty {
                let endsWithSpace = insertText.hasSuffix(" ")
                let wire = endsWithSpace ? String(insertText.dropLast()) : insertText
                replacement.append(GofastrInlineStyler.makeTokenAttributedString(
                    label: tokenLabel,
                    wireText: wire,
                    tintHex: item.tint,
                    kind: blocks[idx].kind,
                    checked: blocks[idx].checked,
                    accent: root.tintColor
                ))
                let afterPos = NSMaxRange(safeRange)
                let nextIsWS: Bool = {
                    guard afterPos < current.length else { return false }
                    let ch = (current.string as NSString).character(at: afterPos)
                    return ch == 0x20 || ch == 0x09 || ch == 0x0A || ch == 0x0D
                }()
                if endsWithSpace || (!insertText.hasSuffix("\n") && !nextIsWS) {
                    replacement.append(NSAttributedString(string: " ", attributes: baseAttrs))
                }
            } else if !insertText.isEmpty {
                replacement.append(NSAttributedString(string: insertText, attributes: baseAttrs))
            }

            current.replaceCharacters(in: safeRange, with: replacement)
            updatingBlockText = true
            tv.attributedText = current
            GofastrInlineStyler.styleLive(textStorage: tv.textStorage, kind: blocks[idx].kind, checked: blocks[idx].checked, accent: root.tintColor)
            let newCursor = loc + replacement.length
            tv.selectedRange = NSRange(location: newCursor, length: 0)
            tv.typingAttributes = baseAttrs
            updatingBlockText = false

            blocks[idx].text = GofastrBlockTokenCodec.serialize(tv.attributedText)
            tv.updatePlaceholder()
            tv.invalidateIntrinsicContentSize()
            updateDirtyStatus()
            focusRow(blockID: blockID, cursorLocation: newCursor)
        }

        if let ev = item.event, !ev.isEmpty {
            emit(ev)
        }
    }

    private func refreshOpenTriggerPresentation() {
        if let sheet = activeTriggerSheet,
           let updated = (document.triggers ?? []).first(where: { $0.prefix == sheet.prefix }) {
            sheet.refresh(trigger: updated)
        }
        if !triggerTray.isHidden, let blockID = activeTriggerBlockID,
           let idx = blocks.firstIndex(where: { $0.id == blockID }),
           let tv = rowViews[blockID]?.textView {
            evaluateTriggers(for: tv, blockIndex: idx, allowSideEffects: false)
        }
    }

    private func dismissTriggerUI(rememberDismissed: Bool) {
        if rememberDismissed, let match = activeTriggerMatch, let blockID = activeTriggerBlockID {
            dismissedTriggerKey = "\(blockID.uuidString):\(match.trigger.prefix)@\(match.replaceRange.location)"
        }
        activeTriggerMatch = nil
        activeTriggerBlockID = nil
        triggerTray.hide()
        isPresentingTriggerSheet = false
        if let sheet = activeTriggerSheet {
            activeTriggerSheet = nil
            if sheet.presentingViewController != nil {
                sheet.dismiss(animated: false)
            }
        }
    }

    private func moveActiveBlock(delta: Int) {
        guard let idx = activeBlockIndex() else { return }
        let target = idx + delta
        guard target >= 0 && target < blocks.count else { return }
        let blockID = blocks[idx].id
        blocks.swapAt(idx, target)
        if let movedRow = rowViews[blockID] {
            triggerTray.hide()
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
                self.showWaitingText()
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

    private func enclosingScrollView() -> UIScrollView? {
        var parent = root.superview
        while let current = parent, !(current is UIScrollView) { parent = current.superview }
        return parent as? UIScrollView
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
