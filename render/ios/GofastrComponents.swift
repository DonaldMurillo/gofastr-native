import Foundation

struct MobileOption: Decodable, Equatable {
    let value: String
    let label: String
    let disabled: Bool?
}

enum MobileComboboxFilter {
    static func filter(options: [MobileOption], query: String) -> [MobileOption] {
        let trimmed = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return options }
        return options.filter {
            $0.label.localizedCaseInsensitiveContains(trimmed) ||
            $0.value.localizedCaseInsensitiveContains(trimmed)
        }
    }
}

struct MobileNumberRange: Decodable, Equatable {
    let min: Double
    let max: Double
    let step: Double?

    init(min: Double, max: Double, step: Double? = nil) {
        self.min = min
        self.max = max
        self.step = step
    }

    // Go accepts a period as the decimal separator and validates the remaining syntax.
    static func wireValue(_ text: String, locale: Locale) -> String {
        guard let separator = locale.decimalSeparator, !separator.isEmpty, separator != "." else { return text }
        let canonical = text.replacingOccurrences(of: separator, with: ".")
        guard canonical.range(of: #"\A-?[0-9]+\.[0-9]+\z"#, options: .regularExpression) != nil else { return text }
        return canonical
    }

    var allowsNegative: Bool { min < 0 }

    var isIntegerOnly: Bool {
        guard min.isFinite, max.isFinite else { return false }
        if let step {
            return step.isFinite && step > 0 &&
                step.truncatingRemainder(dividingBy: 1) == 0 &&
                min.truncatingRemainder(dividingBy: 1) == 0 &&
                max.truncatingRemainder(dividingBy: 1) == 0
        }
        return min == max && min.truncatingRemainder(dividingBy: 1) == 0
    }

    var keyboardStyle: MobileNumberKeyboardStyle {
        if allowsNegative { return .numbersAndPunctuation }
        if isIntegerOnly { return .numberPad }
        return .decimalPad
    }
}

enum MobileNumberKeyboardStyle: Equatable {
    case decimalPad
    case numberPad
    case numbersAndPunctuation
}

struct MobileSliderRange: Decodable, Equatable {
    let min: Double
    let max: Double
    let step: Int

    init(min: Double, max: Double, step: Int) {
        self.min = min
        self.max = max
        self.step = step
    }

    var minInt: Int { min.isFinite ? Int(min.rounded()) : 0 }
    var maxInt: Int { max.isFinite ? Int(max.rounded()) : 1 }
    var effectiveStep: Int { Swift.max(1, step) }
    var stepCount: Int {
        guard maxInt > minInt else { return 0 }
        return (maxInt - minInt) / effectiveStep
    }

    func snap(_ raw: Double) -> Int {
        guard raw.isFinite, maxInt > minInt else { return minInt }
        let clamped = Swift.min(Double(maxInt), Swift.max(Double(minInt), raw))
        let index = Int(((clamped - Double(minInt)) / Double(effectiveStep)).rounded())
        let boundedIndex = Swift.min(stepCount, Swift.max(0, index))
        return minInt + boundedIndex * effectiveStep
    }

    func format(_ value: Int) -> String { String(value) }

    func parse(_ text: String, fallback: Int? = nil) -> Int {
        if let parsed = Int(text), String(parsed) == text,
           parsed >= minInt, parsed <= maxInt,
           (parsed - minInt) % effectiveStep == 0 {
            return parsed
        }
        if let parsed = Double(text), parsed.isFinite {
            return snap(parsed)
        }
        return snap(Double(fallback ?? minInt))
    }

    func incremented(from current: Int) -> Int {
        Swift.min(maxInt, snap(Double(current)) + effectiveStep)
    }

    func decremented(from current: Int) -> Int {
        Swift.max(minInt, snap(Double(current)) - effectiveStep)
    }
}

struct MobileProgress: Decodable, Equatable {
    let label: String
    let value: Int32
    let max: Int32
    var clampedValue: Int32 { Swift.max(0, Swift.min(value, max)) }

    var clampedFraction: Float {
        max > 0 ? Float(clampedValue) / Float(max) : 0
    }

    var percentage: Int { Int((Double(clampedFraction) * 100.0).rounded()) }

    var detailText: String { "\(clampedValue) of \(max) (\(percentage)%)" }

    var accessibilityValueText: String { "\(percentage)%, \(clampedValue) of \(max)" }
}

struct MobileField: Decodable, Equatable {
    static let secureTextKind = "secure-text"

    let key: String
    let label: String
    let placeholder: String?
    let value: String
    let kind: String
    let style: String?
    let required: Bool?
    let disabled: Bool?
    let readOnly: Bool?
    let options: [MobileOption]?
    let number: MobileNumberRange?
    let slider: MobileSliderRange?

    var isSecureText: Bool { kind == Self.secureTextKind }
    var isReadOnly: Bool { readOnly == true }
}

struct MobileRowAction: Decodable, Equatable {
    let id: String
    let label: String
    let role: String?
    let fullSwipe: Bool?

    var allowsFullSwipe: Bool { fullSwipe == true && role != "destructive" }
}

struct MobileRow: Decodable, Equatable {
    let id: String
    let title: String
    let subtitle: String?
    let metadata: String?
    let icon: String?
    let destination: String
    let disabled: Bool?
    let leadingActions: [MobileRowAction]?
    let trailingActions: [MobileRowAction]?

    var actions: [MobileRowAction] { (leadingActions ?? []) + (trailingActions ?? []) }
}

struct MobileListSelection: Decodable, Equatable {
    let key: String
    let selected: [String]?
    let maximum: Int?
}

struct MobileListPaging: Decodable, Equatable {
    let key: String
    let next: String?
    let label: String?
}

struct MobileGridLayout: Decodable, Equatable {
    let columns: Int
}

struct MobileListSection: Decodable, Equatable {
    let id: String
    let header: String?
    let rows: [MobileRow]

    private enum CodingKeys: String, CodingKey {
        case id, header, rows
    }

    init(id: String, header: String, rows: [MobileRow]) {
        self.id = id
        self.header = header
        self.rows = rows
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = try container.decode(String.self, forKey: .id)
        header = try container.decodeIfPresent(String.self, forKey: .header)
        rows = try container.decodeIfPresent([MobileRow].self, forKey: .rows) ?? []
    }
}

enum MobileListReorderDirection: String {
    case up
    case down

    var offset: Int { self == .up ? -1 : 1 }
    var label: String { self == .up ? "Move up" : "Move down" }
    var payloadKey: String { self == .up ? "moveBefore" : "moveAfter" }
}

struct MobileListReorderMove: Equatable {
    let action: String
    let rowID: String
    let neighborID: String
    let direction: MobileListReorderDirection

    var label: String { direction.label }
    var extraValues: [String: String] {
        ["row": rowID, direction.payloadKey: neighborID]
    }
}

struct MobileList: Decodable, Equatable {
    let grid: MobileGridLayout?
    let header: String?
    let footer: String?
    let empty: String?
    let searchKey: String?
    let searchPlaceholder: String?
    let refreshable: Bool?
    let rows: [MobileRow]
    let sections: [MobileListSection]?
    let visibleSections: [MobileListSection]
    let filters: [MobileField]?
    let selection: MobileListSelection?
    let paging: MobileListPaging?
    let reorderAction: String?

    private enum CodingKeys: String, CodingKey {
        case grid, header, footer, empty, searchKey, searchPlaceholder, refreshable, rows, sections, filters, selection, paging, reorderAction
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        grid = try container.decodeIfPresent(MobileGridLayout.self, forKey: .grid)
        header = try container.decodeIfPresent(String.self, forKey: .header)
        footer = try container.decodeIfPresent(String.self, forKey: .footer)
        empty = try container.decodeIfPresent(String.self, forKey: .empty)
        searchKey = try container.decodeIfPresent(String.self, forKey: .searchKey)
        searchPlaceholder = try container.decodeIfPresent(String.self, forKey: .searchPlaceholder)
        refreshable = try container.decodeIfPresent(Bool.self, forKey: .refreshable)
        rows = try container.decodeIfPresent([MobileRow].self, forKey: .rows) ?? []
        sections = try container.decodeIfPresent([MobileListSection].self, forKey: .sections)
        visibleSections = (sections ?? []).filter { !$0.rows.isEmpty }
        filters = try container.decodeIfPresent([MobileField].self, forKey: .filters)
        selection = try container.decodeIfPresent(MobileListSelection.self, forKey: .selection)
        paging = try container.decodeIfPresent(MobileListPaging.self, forKey: .paging)
        reorderAction = try container.decodeIfPresent(String.self, forKey: .reorderAction)
    }

    var isSectioned: Bool { !(sections?.isEmpty ?? true) }

    var orderedRows: [MobileRow] {
        isSectioned ? (sections ?? []).flatMap(\.rows) : rows
    }

    var isEmpty: Bool { isSectioned ? visibleSections.isEmpty : rows.isEmpty }

    var displaySectionCount: Int {
        isSectioned ? max(1, visibleSections.count) : 1
    }

    func numberOfRows(inSection section: Int) -> Int {
        if isEmpty { return section == 0 ? 1 : 0 }
        if isSectioned {
            return visibleSection(at: section)?.rows.count ?? 0
        }
        return section == 0 ? rows.count : 0
    }

    func visibleSection(at section: Int) -> MobileListSection? {
        visibleSections.indices.contains(section) ? visibleSections[section] : nil
    }

    func row(section: Int, row: Int) -> MobileRow? {
        if isSectioned {
            guard let sectionRows = visibleSection(at: section)?.rows else { return nil }
            return sectionRows.indices.contains(row) ? sectionRows[row] : nil
        }
        guard section == 0, rows.indices.contains(row) else { return nil }
        return rows[row]
    }

    func row(id: String) -> MobileRow? {
        orderedRows.first(where: { $0.id == id })
    }

    func location(ofRowID id: String) -> (section: Int, row: Int)? {
        if isSectioned {
            for (sectionIndex, section) in visibleSections.enumerated() {
                if let rowIndex = section.rows.firstIndex(where: { $0.id == id }) {
                    return (sectionIndex, rowIndex)
                }
            }
            return nil
        }
        guard let rowIndex = rows.firstIndex(where: { $0.id == id }) else { return nil }
        return (0, rowIndex)
    }

    var supportsReorder: Bool {
        guard let action = reorderAction, !action.isEmpty,
              !isSectioned, paging == nil, selection == nil,
              (searchKey ?? "").isEmpty, (filters ?? []).isEmpty,
              rows.count >= 2 else { return false }
        return true
    }

    func move(rowID: String, offset: Int) -> MobileListReorderMove? {
        guard supportsReorder, let index = rows.firstIndex(where: { $0.id == rowID }) else { return nil }
        return move(at: index, offset: offset)
    }

    private func move(at index: Int, offset: Int) -> MobileListReorderMove? {
        guard let action = reorderAction, rows.indices.contains(index), offset == -1 || offset == 1 else { return nil }
        let neighborIndex = index + offset
        guard rows.indices.contains(neighborIndex) else { return nil }
        let row = rows[index], neighbor = rows[neighborIndex]
        guard row.disabled != true, neighbor.disabled != true, !row.id.isEmpty,
              !neighbor.id.isEmpty, neighbor.id != row.id else { return nil }
        return MobileListReorderMove(action: action, rowID: row.id, neighborID: neighbor.id,
            direction: offset == -1 ? .up : .down)
    }

    func availableMoves(forRowID rowID: String) -> [MobileListReorderMove] {
        guard supportsReorder, let index = rows.firstIndex(where: { $0.id == rowID }) else { return [] }
        return availableMoves(at: index)
    }

    func availableMoves(at index: Int, section: Int = 0) -> [MobileListReorderMove] {
        guard supportsReorder, section == 0 else { return [] }
        return [move(at: index, offset: -1), move(at: index, offset: 1)].compactMap { $0 }
    }

    func canMoveRow(at index: Int, section: Int = 0) -> Bool {
        guard supportsReorder, section == 0 else { return false }
        return move(at: index, offset: -1) != nil || move(at: index, offset: 1) != nil
    }

    var hasMovableRows: Bool {
        supportsReorder && rows.indices.contains(where: { canMoveRow(at: $0) })
    }

    func targetRowForDrag(from sourceRow: Int, sourceSection: Int, toProposedRow proposedRow: Int, proposedSection: Int) -> (section: Int, row: Int) {
        guard canMoveRow(at: sourceRow, section: sourceSection), proposedSection == sourceSection else {
            return (sourceSection, sourceRow)
        }
        if proposedRow < sourceRow, move(at: sourceRow, offset: -1) != nil {
            return (sourceSection, sourceRow - 1)
        }
        if proposedRow > sourceRow, move(at: sourceRow, offset: 1) != nil {
            return (sourceSection, sourceRow + 1)
        }
        return (sourceSection, sourceRow)
    }

    func dragMove(from sourceRow: Int, sourceSection: Int, to destinationRow: Int, destinationSection: Int) -> MobileListReorderMove? {
        guard supportsReorder, sourceSection == 0, destinationSection == 0, rows.indices.contains(sourceRow) else {
            return nil
        }
        let offset = destinationRow - sourceRow
        guard offset == -1 || offset == 1 else { return nil }
        return move(at: sourceRow, offset: offset)
    }

    func queryValues(_ values: [String: String]) -> [String: String] {
        let keys = Set((filters ?? []).map(\.key) + [searchKey, paging?.key].compactMap { $0 })
        return values.filter { keys.contains($0.key) }
    }

    func refreshedValues(_ query: [String: String], authoritative: [String: String]?) -> [String: String] {
        queryValues(query).merging(authoritative ?? [:]) { _, current in current }
    }
}

struct MobileListReorderGuard {
    let navigationBlocked: Bool
    let listLoading: Bool
    let modalActive: Bool
    let capabilityNegotiated: Bool

    var allowsInteraction: Bool {
        !navigationBlocked && !listLoading && !modalActive && capabilityNegotiated
    }

    func validateMove(_ list: MobileList?, rowID: String, offset: Int) -> MobileListReorderMove? {
        guard allowsInteraction, let list else { return nil }
        return list.move(rowID: rowID, offset: offset)
    }

    func validateDrag(_ list: MobileList?, from sourceRow: Int, sourceSection: Int, to destinationRow: Int, destinationSection: Int) -> MobileListReorderMove? {
        guard allowsInteraction, let list else { return nil }
        return list.dragMove(from: sourceRow, sourceSection: sourceSection, to: destinationRow, destinationSection: destinationSection)
    }
}

struct MobileListSelectionState {
    private(set) var selected: Set<String>

    init(_ selection: MobileListSelection?) {
        selected = Set(selection?.selected ?? [])
    }

    mutating func toggle(_ row: MobileRow, maximum: Int) -> Bool {
        guard row.disabled != true else { return false }
        if selected.contains(row.id) { selected.remove(row.id); return true }
        guard maximum <= 0 || selected.count < maximum else { return false }
        selected.insert(row.id)
        return true
    }

    mutating func reset() { selected.removeAll() }

    mutating func reconcile(_ rows: [MobileRow]) {
        selected.formIntersection(rows.filter { $0.disabled != true }.map(\.id))
    }

    var wire: String {
        String(decoding: (try? JSONEncoder().encode(selected.sorted())) ?? Data("[]".utf8), as: UTF8.self)
    }
}

struct MobileTabItem: Decodable, Equatable {
    let id: String
    let label: String
    let route: String
    let icon: String?
    let badge: String?
    let push: Bool?
}

struct MobileTab: Decodable, Equatable {
    let id: String
    let label: String
    let route: String
    let icon: String?
    let hideBarOnPush: Bool?
    let badge: String?
    let badgeColor: String?
    let sheet: Bool?
    var items: [MobileTabItem]?

    var isMenuTab: Bool { !(items?.isEmpty ?? true) }
    var isRegularTab: Bool { sheet != true && !isMenuTab }
}

struct MobileRequirement: Decodable {
    let capability: String
    let allowFallback: Bool?

    func isSupported(by capabilities: [String: String]) -> Bool {
        let support = capabilities[capability]
        return support == "available" || (support == "fallback" && allowFallback == true)
    }
}

enum MobileLocalRoute {
    static func normalize(_ url: URL) -> String? {
        guard url.baseURL == nil, let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              parts.fragment == nil, parts.user == nil, parts.password == nil, parts.port == nil else { return nil }
        let path: String
        if let scheme = parts.scheme {
            guard !["http", "https", "file", "ftp", "data", "javascript", "mailto", "tel", "sms", "about"].contains(scheme.lowercased()),
                  parts.host == nil || parts.host?.range(of: "^[A-Za-z0-9._~-]+$", options: .regularExpression) != nil else { return nil }
            if let host = parts.host { path = "/" + host + parts.percentEncodedPath }
            else { path = parts.percentEncodedPath }
        } else {
            guard parts.host == nil else { return nil }
            path = parts.percentEncodedPath
        }
        return validate(path + (parts.percentEncodedQuery.map { "?" + $0 } ?? ""))
    }

    static func validate(_ route: String) -> String? {
        guard !route.isEmpty, route.utf8.count <= 2048, route.hasPrefix("/"), !route.hasPrefix("//"),
              !route.contains("#"), !route.contains("\\"),
              route.unicodeScalars.allSatisfy({ !$0.properties.isWhitespace && !CharacterSet.controlCharacters.contains($0) }),
              let parts = URLComponents(string: route), parts.scheme == nil, parts.host == nil,
              let decoded = parts.percentEncodedPath.removingPercentEncoding,
              !decoded.contains("\\"), !decoded.contains("//"), !decoded.contains("?"), !decoded.contains("#"),
              !parts.percentEncodedPath.lowercased().contains("%2f"),
              decoded.unicodeScalars.allSatisfy({ !CharacterSet.controlCharacters.contains($0) }),
              !decoded.split(separator: "/").contains(where: { $0 == "." || $0 == ".." }),
              let decodedRoute = route.removingPercentEncoding,
              decodedRoute.unicodeScalars.allSatisfy({ !CharacterSet.controlCharacters.contains($0) }) else { return nil }
        let bytes = Array(route.utf8)
        for index in bytes.indices where bytes[index] == 37 {
            guard index + 2 < bytes.count,
                  bytes[(index + 1)...(index + 2)].allSatisfy({ (48...57).contains($0) || (65...70).contains($0) || (97...102).contains($0) }) else { return nil }
        }
        return route
    }
}

struct MobileNavigationMetadata: Codable {
    let version: Int
    let activeTab: String
    let stacks: [String: [String]]

    static let maximumTabs = 16
    static let maximumDepth = 6

    func routes(for tab: MobileTab) -> [String] {
        guard version == 1, let stored = stacks[tab.id], stored.first == tab.route,
              stored.count <= Self.maximumDepth else { return [tab.route] }
        var routes: [String] = []
        for route in stored {
            guard let valid = MobileLocalRoute.validate(route), !routes.contains(valid) else { break }
            routes.append(valid)
        }
        return routes.isEmpty ? [tab.route] : routes
    }
}

enum MobileFieldDate {
    static func formatter(_ kind: String) -> DateFormatter {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.calendar = Calendar(identifier: .gregorian)
        formatter.timeZone = TimeZone(secondsFromGMT: 0)
        formatter.dateFormat = kind == "date" ? "yyyy-MM-dd" : "HH:mm"
        formatter.isLenient = false
        return formatter
    }

    static func parse(_ value: String, kind: String) -> Date? {
        let formatter = formatter(kind)
        guard let date = formatter.date(from: value), formatter.string(from: date) == value else { return nil }
        return date
    }

    /// The local date and time, as the UTC date the formatter and picker read.
    static func start(at now: Date = Date(), in zone: TimeZone = .current) -> Date {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        let local = calendar.dateComponents([.year, .month, .day, .hour, .minute], from: now)
        calendar.timeZone = TimeZone(secondsFromGMT: 0)!
        return calendar.date(from: local) ?? now
    }
}

struct MobileSecureFieldStore {
    struct Entry: Equatable {
        var value: String
        var revision: Int
        var masked: Bool
    }

    private var entries: [String: Entry] = [:]
    private var secureKeys: Set<String> = []
    private var editableKeys: Set<String> = []
    private(set) var editRevision = 0
    private var nextRevision = 0

    mutating func register(fields: [MobileField]) {
        secureKeys = Set(fields.filter(\.isSecureText).map(\.key))
        editableKeys = Set(fields.filter { $0.isSecureText && $0.disabled != true && $0.readOnly != true }.map(\.key))
        entries = entries.filter { secureKeys.contains($0.key) }
        for key in secureKeys {
            if !editableKeys.contains(key) {
                entries[key] = Entry(value: "", revision: 0, masked: true)
            } else if entries[key] == nil {
                entries[key] = Entry(value: "", revision: 0, masked: true)
            }
        }
    }

    func isSecure(_ key: String) -> Bool { secureKeys.contains(key) }

    func value(for key: String) -> String {
        guard editableKeys.contains(key) else { return "" }
        return entries[key]?.value ?? ""
    }

    func isMasked(for key: String) -> Bool {
        entries[key]?.masked ?? true
    }

    mutating func setValue(_ value: String, for key: String) {
        guard editableKeys.contains(key) else { return }
        var current = entries[key] ?? Entry(value: "", revision: 0, masked: true)
        if !current.value.utf8.elementsEqual(value.utf8) {
            nextRevision += 1
            editRevision = nextRevision
            current.value = value
            current.revision = nextRevision
            entries[key] = current
        }
    }

    @discardableResult
    mutating func toggleMask(for key: String) -> Bool {
        guard editableKeys.contains(key) else { return true }
        var current = entries[key] ?? Entry(value: "", revision: 0, masked: true)
        current.masked.toggle()
        entries[key] = current
        return current.masked
    }

    mutating func remaskAll() {
        for key in secureKeys {
            var current = entries[key] ?? Entry(value: "", revision: 0, masked: true)
            current.masked = true
            entries[key] = current
        }
    }

    mutating func clearAll() {
        for key in secureKeys {
            nextRevision += 1
            entries[key] = Entry(value: "", revision: nextRevision, masked: true)
        }
    }

    func snapshotForAction() -> [String: Entry] {
        var result: [String: Entry] = [:]
        for key in secureKeys {
            let entry = entries[key] ?? Entry(value: "", revision: 0, masked: true)
            if editableKeys.contains(key) {
                result[key] = entry
            }
        }
        return result
    }

    func actionValues(merging ordinary: [String: String], snapshot: [String: Entry]) -> [String: String] {
        var merged = stripSecure(from: ordinary)
        for (key, entry) in snapshot where editableKeys.contains(key) {
            merged[key] = entry.value
        }
        return merged
    }

    @discardableResult
    mutating func clearAccepted(_ snapshot: [String: Entry]) -> Set<String> {
        var cleared = Set<String>()
        for (key, submitted) in snapshot {
            if let current = entries[key], current.revision == submitted.revision,
               current.value.utf8.elementsEqual(submitted.value.utf8) {
                nextRevision += 1
                entries[key] = Entry(value: "", revision: nextRevision, masked: true)
                cleared.insert(key)
            }
        }
        return cleared
    }

    func stripSecure(from values: [String: String]) -> [String: String] {
        values.filter { !secureKeys.contains($0.key) }
    }
}

struct MobileHelloNegotiation {
    static let downgradableCapabilities: Set<String> = [
        "lifecycle/v1",
        "number-field/v1",
        "secure-text-field/v1",
        "slider/v1",
        "progress/v1", "pdf-preview/v1", "print/v1",
        "table/v1", "grid/v1", "rich-text/v1",
        "sectioned-list/v1", "list-reorder/v1", "store-review/v1", "app-settings/v1", "keep-awake/v1", "screen-orientation/v1", "status-bar/v1", "window-brightness/v1", "bluetooth-le/v1", "bluetooth-le-gatt/v1", "motion/v1", "media-controls/v1",
        "background-jobs/v1",
        "repeating-notifications/v1", "notification-actions/v1", "passkeys/v1", "nfc/v1",
        "widget-actions/v1", "quick-actions/v1", "spotlight/v1",
        "video/v1",
        "view/v1", "view-patch/v1", "viewport/v1"
    ]

    private(set) var capabilities: [String: String]
    private(set) var operations: [String: [String]]
    private(set) var includeOperations = true

    init(capabilities: [String: String], operations: [String: [String]]) {
        self.capabilities = capabilities
        self.operations = operations
    }

    func helloPayload() -> [String: Any] {
        var hello: [String: Any] = [
            "minimum": 1,
            "maximum": 1,
            "renderer": "uikit",
            "capabilities": capabilities
        ]
        if includeOperations && !operations.isEmpty {
            hello["operations"] = operations
        }
        return hello
    }

    var availableCapabilities: Set<String> {
        Set(capabilities.compactMap { $0.value == "available" ? $0.key : nil })
    }

    private mutating func removeOperations(_ rejected: Set<String>, for capability: String) -> Bool {
        guard let existing = operations[capability] else { return false }
        let remaining = existing.filter { !rejected.contains($0) }
        guard remaining.count != existing.count else { return false }
        operations[capability] = remaining.isEmpty ? nil : remaining
        return true
    }

    mutating func downgrade(commandError: String) -> Bool {
        guard commandError == "nativeui: invalid command", includeOperations else { return false }
        if let audioOps = operations["audio/v1"], audioOps == ["select-route"] {
            capabilities["audio/v1"] = "unavailable"
        }
        if let photoOps = operations["photos/v1"], !photoOps.contains("library") {
            capabilities["photos/v1"] = "unavailable"
        }
        includeOperations = false
        operations.removeAll()
        for capability in Self.downgradableCapabilities {
            capabilities.removeValue(forKey: capability)
        }
        return true
    }

    func retry(transportError: String? = nil, protocolError: String? = nil) -> Self? {
        var next = self
        if let error = transportError, next.downgrade(commandError: error) { return next }
        if let message = protocolError, next.downgradeForErrorMessage(message) { return next }
        return nil
    }

    mutating func downgradeForErrorMessage(_ message: String) -> Bool {
        let isClipboardOpError = message == #"nativeui: invalid operation for capability "clipboard/v1""# ||
            message == #"nativeui: invalid operations for capability "clipboard/v1""#
        let rejectsReadFiles = message.contains("read-files")
        let rejectsWriteFiles = message.contains("write-files")
        if rejectsReadFiles || rejectsWriteFiles {
            var rejected = Set<String>()
            if rejectsReadFiles { rejected.insert("read-files") }
            if rejectsWriteFiles { rejected.insert("write-files") }
            return removeOperations(rejected, for: "clipboard/v1")
        }
        if message.contains("read-image") || message.contains("write-image") {
            return removeOperations(["read-image", "write-image"], for: "clipboard/v1")
        }
        if isClipboardOpError {
            if removeOperations(["read-files", "write-files"], for: "clipboard/v1") {
                return true
            }
            return removeOperations(["read-image", "write-image"], for: "clipboard/v1")
        }
        if message == "nativeui: media pick requires streamed files" ||
            message == #"nativeui: invalid operation "pick-media" for capability "photos/v1""# ||
            message == #"nativeui: invalid operation for capability "photos/v1""# ||
            message == #"nativeui: invalid operations for capability "photos/v1""# ||
            (message.contains(#""photos/v1""#) && message.contains(#""pick-media""#)) {
            if removeOperations(["pick-media"], for: "photos/v1") {
                if operations["photos/v1"] == nil {
                    capabilities["photos/v1"] = "unavailable"
                }
                return true
            }
        }
        if message == "nativeui: folder import requires streamed files" ||
            (message.contains(#""files/v1""#) && message.contains(#""folder-import""#)) {
            return removeOperations(["folder-import"], for: "files/v1")
        }
        if message == "nativeui: document bookmarks require streamed files" ||
            (message.contains(#""files/v1""#) && message.contains(#""bookmarks""#)) {
            return removeOperations(["bookmarks"], for: "files/v1")
        }
        if message == "nativeui: multi-file import requires streamed files" ||
            (message.contains(#""files/v1""#) && message.contains(#""multi-import""#)) {
            return removeOperations(["multi-import"], for: "files/v1")
        }
        if message == #"nativeui: invalid operation for capability "files/v1""# ||
            message == #"nativeui: invalid operations for capability "files/v1""# {
            if removeOperations(["folder-import"], for: "files/v1") {
                return true
            }
            if removeOperations(["bookmarks"], for: "files/v1") {
                return true
            }
            return removeOperations(["multi-import"], for: "files/v1")
        }
        let isNotificationOpError = message == #"nativeui: invalid operation for capability "notifications/v1""# ||
            message == #"nativeui: invalid operations for capability "notifications/v1""#
        let mentionsNotifications = message.contains(#""notifications/v1""#)
        let rejectsInlineReply = message.contains("inline-reply")
        let rejectsBadgeCount = message.contains("badge-count")
        let rejectsAttachment = mentionsNotifications && message.contains(#""attachment""#)
        if rejectsInlineReply || rejectsBadgeCount || rejectsAttachment {
            var rejected = Set<String>()
            if rejectsInlineReply { rejected.insert("inline-reply") }
            if rejectsBadgeCount { rejected.insert("badge-count") }
            if rejectsAttachment { rejected.insert("attachment") }
            return removeOperations(rejected, for: "notifications/v1")
        }
        if isNotificationOpError {
            if removeOperations(["attachment"], for: "notifications/v1") {
                return true
            }
            if removeOperations(["inline-reply", "badge-count"], for: "notifications/v1") {
                return true
            }
            return operations.removeValue(forKey: "notifications/v1") != nil
        }
        if message == #"nativeui: invalid operation for capability "passkeys/v1""# ||
            message == #"nativeui: invalid operations for capability "passkeys/v1""# ||
            (message.contains(#""passkeys/v1""#) && message.contains("invalid operation")) {
            let removedOps = operations.removeValue(forKey: "passkeys/v1") != nil
            let removedCap = capabilities.removeValue(forKey: "passkeys/v1") != nil
            return removedOps || removedCap
        }
        if message.contains(#""nfc/v1""#) && message.contains(#""write-ndef""#) {
            return removeOperations(["write-ndef"], for: "nfc/v1")
        }
        if message == #"nativeui: invalid operation for capability "nfc/v1""# ||
            message == #"nativeui: invalid operations for capability "nfc/v1""# ||
            (message.contains(#""nfc/v1""#) && message.contains("invalid operation")) {
            if removeOperations(["write-ndef"], for: "nfc/v1") {
                return true
            }
            let removedOps = operations.removeValue(forKey: "nfc/v1") != nil
            let removedCap = capabilities.removeValue(forKey: "nfc/v1") != nil
            return removedOps || removedCap
        }
        let isAudioOpError = message == #"nativeui: invalid operation for capability "audio/v1""# ||
            message == #"nativeui: invalid operations for capability "audio/v1""# ||
            (message.contains(#""audio/v1""#) && (message.contains("invalid operation") || message.contains("select-route")))
        if isAudioOpError, removeOperations(["select-route"], for: "audio/v1") {
            if operations["audio/v1"] == nil {
                capabilities["audio/v1"] = "unavailable"
            }
            return true
        }
        if message.contains(#""video/v1""#) && message.contains(#""picture-in-picture""#),
           removeOperations(["picture-in-picture"], for: "video/v1") {
            return true
        }
        if message == #"nativeui: invalid operation for capability "video/v1""# ||
            message == #"nativeui: invalid operations for capability "video/v1""# ||
            (message.contains(#""video/v1""#) && message.contains("invalid operation")) {
            let removedOps = operations.removeValue(forKey: "video/v1") != nil
            let removedCap = capabilities.removeValue(forKey: "video/v1") != nil
            return removedOps || removedCap
        }
        if message.contains(#""media-controls/v1""#) {
            if message.contains("observe-controls"), removeOperations(["observe-controls"], for: "media-controls/v1") {
                return true
            }
            if message.contains("invalid operation") {
                let removedOps = operations.removeValue(forKey: "media-controls/v1") != nil
                let removedCap = capabilities.removeValue(forKey: "media-controls/v1") != nil
                return removedOps || removedCap
            }
        }
        let isMotionOpError = message == #"nativeui: invalid operation for capability "motion/v1""# ||
            message == #"nativeui: invalid operations for capability "motion/v1""# ||
            (message.contains(#""motion/v1""#) && message.contains("invalid operation"))
        if isMotionOpError, let existingMotion = operations["motion/v1"], !existingMotion.isEmpty {
            let candidates = ["steps", "barometer", "compass", "gyroscope", "accelerometer"]
            var removed = false
            for op in candidates where message.contains("\"\(op)\"") {
                if removeOperations([op], for: "motion/v1") {
                    removed = true
                }
            }
            if !removed {
                for op in candidates where existingMotion.contains(op) {
                    if removeOperations([op], for: "motion/v1") {
                        removed = true
                        break
                    }
                }
            }
            if removed {
                if operations["motion/v1"] == nil {
                    capabilities.removeValue(forKey: "motion/v1")
                }
                return true
            }
        }
        let prefix = "nativeui: invalid capability \""
        let suffix = "\""
        guard message.hasPrefix(prefix), message.hasSuffix(suffix) else { return false }
        let start = message.index(message.startIndex, offsetBy: prefix.count)
        let end = message.index(message.endIndex, offsetBy: -suffix.count)
        guard start < end else { return false }
        let capability = String(message[start..<end])
        guard Self.downgradableCapabilities.contains(capability),
              capabilities.removeValue(forKey: capability) != nil else { return false }
        operations.removeValue(forKey: capability)
        if capability == "notification-actions/v1" {
            _ = removeOperations(["inline-reply"], for: "notifications/v1")
        }
        if capability == "bluetooth-le-gatt/v1" {
            if let ops = operations["bluetooth-le/v1"], ops.contains("scan") {
                operations["bluetooth-le/v1"] = ["scan"]
            } else {
                operations.removeValue(forKey: "bluetooth-le/v1")
            }
        }
        if capability == "bluetooth-le/v1" {
            capabilities.removeValue(forKey: "bluetooth-le-gatt/v1")
        }
        return true
    }
}

struct MobileTableColumn: Decodable, Equatable {
    let id: String
    let label: String
    let sort: String?

    var isSortable: Bool { sort == "text" || sort == "integer" }
}

struct MobileTableRow: Decodable, Equatable {
    let id: String
    let cells: [String]
    let destination: String?
    let disabled: Bool?

    var isDisabled: Bool { disabled == true }
    var hasDestination: Bool { destination?.isEmpty == false }
}

struct MobileTableOrder: Decodable, Equatable {
    let column: String?
    let descending: Bool?

    init(column: String? = nil, descending: Bool? = nil) {
        self.column = column
        self.descending = descending
    }

    var activeColumn: String? {
        guard let column, !column.isEmpty else { return nil }
        return column
    }

    var isDescending: Bool {
        activeColumn != nil && descending == true
    }
}

struct MobileTable: Decodable {
    let columns: [MobileTableColumn]
    let rows: [MobileTableRow]
    let empty: String?
    let order: MobileTableOrder?
    let selection: MobileListSelection?

    func sortColumnIndex(for id: String?) -> Int? {
        guard let id, !id.isEmpty else { return nil }
        return columns.firstIndex { $0.id == id && $0.isSortable }
    }

    func canSort(_ id: String) -> Bool {
        sortColumnIndex(for: id) != nil
    }

    func orderedRows(_ order: MobileTableOrder) -> [MobileTableRow] {
        guard let columnIndex = sortColumnIndex(for: order.activeColumn) else {
            return rows
        }
        let numeric = columns[columnIndex].sort == "integer"
        let descending = order.isDescending
        return rows.enumerated().sorted { lhs, rhs in
            let leftCell = columnIndex < lhs.element.cells.count ? lhs.element.cells[columnIndex] : ""
            let rightCell = columnIndex < rhs.element.cells.count ? rhs.element.cells[columnIndex] : ""
            let comparison: Int
            if numeric {
                let x = Int64(leftCell) ?? 0
                let y = Int64(rightCell) ?? 0
                comparison = x < y ? -1 : (x > y ? 1 : 0)
            } else if leftCell.utf8.elementsEqual(rightCell.utf8) {
                comparison = 0
            } else if leftCell.utf8.lexicographicallyPrecedes(rightCell.utf8) {
                comparison = -1
            } else {
                comparison = 1
            }
            if comparison == 0 {
                // Ties preserve source order in both ascending and descending directions.
                return lhs.offset < rhs.offset
            }
            return descending ? comparison > 0 : comparison < 0
        }.map(\.element)
    }
}

struct MobileTableState {
    private(set) var order: MobileTableOrder
    private(set) var selectedID: String?

    init(_ table: MobileTable?) {
        if let table {
            let initialOrder = table.order ?? MobileTableOrder()
            order = table.canSort(initialOrder.activeColumn ?? "") ? initialOrder : MobileTableOrder()
            let initialSelected = table.selection?.selected?.first
            if let initialSelected, table.rows.contains(where: { $0.id == initialSelected && !$0.isDisabled }) {
                selectedID = initialSelected
            } else {
                selectedID = nil
            }
        } else {
            order = MobileTableOrder()
            selectedID = nil
        }
    }

    @discardableResult
    mutating func toggleSort(columnID: String, in table: MobileTable, busy: Bool = false) -> Bool {
        guard !busy, table.canSort(columnID) else { return false }
        if order.activeColumn == columnID {
            order = MobileTableOrder(column: columnID, descending: !order.isDescending)
        } else {
            order = MobileTableOrder(column: columnID, descending: false)
        }
        return true
    }

    @discardableResult
    mutating func selectRow(id: String?, in table: MobileTable, busy: Bool = false) -> Bool {
        guard !busy else { return false }
        guard let id, !id.isEmpty else {
            let changed = selectedID != nil
            selectedID = nil
            return changed
        }
        guard table.rows.contains(where: { $0.id == id && !$0.isDisabled }) else {
            return false
        }
        selectedID = id
        return true
    }

    @discardableResult
    mutating func toggleRowSelection(id: String, in table: MobileTable, busy: Bool = false) -> Bool {
        guard !busy, table.selection != nil,
              table.rows.contains(where: { $0.id == id && !$0.isDisabled }) else {
            return false
        }
        if selectedID == id {
            selectedID = nil
        } else {
            selectedID = id
        }
        return true
    }

    func activationDestination(forRowID id: String, in table: MobileTable, busy: Bool = false) -> String? {
        guard !busy, let row = table.rows.first(where: { $0.id == id }),
              !row.isDisabled, let destination = row.destination, !destination.isEmpty else {
            return nil
        }
        return destination
    }

    mutating func reconcile(with table: MobileTable) {
        if let active = order.activeColumn, !table.canSort(active) {
            let fallback = table.order ?? MobileTableOrder()
            order = table.canSort(fallback.activeColumn ?? "") ? fallback : MobileTableOrder()
        }
        if let current = selectedID, !table.rows.contains(where: { $0.id == current && !$0.isDisabled }) {
            selectedID = nil
        }
    }

    func headerDisplay(for column: MobileTableColumn) -> (title: String, accessibilityLabel: String, accessibilityValue: String?, accessibilityHint: String?) {
        guard column.isSortable else {
            return (column.label, column.label, nil, nil)
        }
        if order.activeColumn == column.id {
            if order.isDescending {
                return ("↓ " + column.label, "\(column.label), sorted descending", "Sorted descending", "Double-tap to sort ascending")
            }
            return ("↑ " + column.label, "\(column.label), sorted ascending", "Sorted ascending", "Double-tap to sort descending")
        }
        return (column.label, column.label, "Not sorted", "Double-tap to sort ascending")
    }

    func rowAccessibilityLabel(for row: MobileTableRow, columns: [MobileTableColumn]) -> String {
        var parts: [String] = []
        for (index, column) in columns.enumerated() {
            let cell = index < row.cells.count ? row.cells[index] : ""
            if !cell.isEmpty {
                parts.append("\(column.label): \(cell)")
            }
        }
        return parts.isEmpty ? row.cells.joined(separator: ", ") : parts.joined(separator: ", ")
    }

    var wire: String {
        guard let selectedID else { return "[]" }
        return String(decoding: (try? JSONEncoder().encode([selectedID])) ?? Data("[]".utf8), as: UTF8.self)
    }
}

enum MobileGridLayoutMetrics {
    static let minimumColumns = 1
    static let maximumColumns = 6
    static let maximumTiles = 128
    static let minimumTileWidth: Double = 144
    static let accessibilityMinimumTileWidth: Double = 220
    static let spacing: Double = 12
    static let horizontalInset: Double = 16

    static func columnCount(availableWidth: Double, declaredColumns: Int, isAccessibilityCategory: Bool = false) -> Int {
        let clampedMax = max(minimumColumns, min(maximumColumns, declaredColumns))
        let usable = availableWidth - 2 * horizontalInset
        guard usable > 0 else { return minimumColumns }
        let minWidth = isAccessibilityCategory ? accessibilityMinimumTileWidth : minimumTileWidth
        let fit = Int(floor((usable + spacing) / (minWidth + spacing)))
        let effectiveMax = isAccessibilityCategory ? min(clampedMax, 2) : clampedMax
        return max(minimumColumns, min(effectiveMax, fit))
    }
}

enum MobileGridState {
    static func tile(at index: Int, in rows: [MobileRow]) -> MobileRow? {
        guard index >= 0, index < rows.count else { return nil }
        return rows[index]
    }

    static func tile(id: String, in rows: [MobileRow]) -> MobileRow? {
        rows.first { $0.id == id }
    }

    static func activationDestination(for row: MobileRow, busy: Bool, loading: Bool) -> String? {
        guard !busy, !loading, row.disabled != true, !row.destination.isEmpty else { return nil }
        return row.destination
    }

    static func canToggleSelection(_ row: MobileRow, selection: MobileListSelection?, busy: Bool, loading: Bool) -> Bool {
        !busy && !loading && selection != nil && row.disabled != true
    }

    static func tileAccessibilityLabel(_ row: MobileRow) -> String {
        [row.title, row.metadata, row.subtitle]
            .compactMap { value -> String? in
                guard let value, !value.isEmpty else { return nil }
                return value
            }
            .joined(separator: ", ")
    }

    static func tileAccessibilityValue(selected: Bool, selectable: Bool, disabled: Bool) -> String? {
        if disabled { return "Disabled" }
        guard selectable else { return nil }
        return selected ? "Selected" : "Not selected"
    }
}

struct MobileTextSpan: Decodable, Equatable {
    let text: String
    let bold: Bool?

    var isBold: Bool { bold == true }
}

struct MobileRichTextRun: Equatable {
    let location: Int
    let length: Int
    let bold: Bool

    var nsRange: NSRange { NSRange(location: location, length: length) }
}

struct MobileRichTextDocument: Equatable {
    static let maximumSpans = 64
    static let maximumBytes = 8 * 1024

    let spans: [MobileTextSpan]
    let plainText: String
    let runs: [MobileRichTextRun]

    init(_ spans: [MobileTextSpan]) {
        let bounded = Array(spans.prefix(Self.maximumSpans))
        self.spans = bounded
        var combined = ""
        var computed: [MobileRichTextRun] = []
        var utf16Offset = 0
        for span in bounded {
            let length = span.text.utf16.count
            combined.append(span.text)
            if length > 0 {
                computed.append(MobileRichTextRun(location: utf16Offset, length: length, bold: span.isBold))
                utf16Offset += length
            }
        }
        self.plainText = combined
        self.runs = computed
    }
}


// MARK: - Composable View Tree Wire Models (view/v1)

struct MobileScreenTheme: Decodable, Equatable {
    let appearance: String?
    let background: MobileViewFill?
    let accentHex: String?
    let fullBleed: Bool?
    let sheetStyle: String?
}

struct MobileScreenLocalization: Decodable, Equatable {
    let locale: String?
    let direction: String?
    let strings: [String: String]?

    init(locale: String? = nil, direction: String? = nil, strings: [String: String]? = nil) {
        self.locale = locale
        self.direction = direction
        self.strings = strings
    }

    var resolvedLocale: Locale? {
        guard let raw = locale?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else { return nil }
        return Locale(identifier: raw)
    }

    var resolvedDirection: String? {
        if let dir = direction?.lowercased() {
            if dir == "rtl" { return "rtl" }
            if dir == "ltr" { return "ltr" }
        }
        guard let raw = locale?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else { return nil }
        return Locale.Language(identifier: raw).characterDirection == .rightToLeft ? "rtl" : "ltr"
    }

    var isRTL: Bool {
        resolvedDirection == "rtl"
    }

    func text(_ key: String, fallback: String) -> String {
        guard let value = strings?[key], !value.isEmpty else { return fallback }
        return value
    }

    func prefixed(_ key: String, fallbackPrefix: String, value: String, suffix: String = "") -> String {
        let pattern = text(key, fallback: fallbackPrefix)
        if pattern.contains("{1}") {
            return pattern.replacingOccurrences(of: "{1}", with: value) + suffix
        }
        return "\(pattern) \(value)\(suffix)"
    }
}

struct MobileViewColorStop: Decodable, Equatable {
    let colorHex: String
    let location: Double
}

struct MobileViewGradient: Decodable, Equatable {
    let kind: String
    let angleDeg: Double?
    let stops: [MobileViewColorStop]
}

struct MobileViewFill: Decodable, Equatable {
    let solidHex: String?
    let gradient: MobileViewGradient?
}

struct MobileViewBorder: Decodable, Equatable {
    let colorHex: String?
    let gradient: MobileViewGradient?
    let width: Double?
    let radius: Double?
}

struct MobileViewShadow: Decodable, Equatable {
    let colorHex: String
    let radius: Double?
    let opacity: Double?
    let dx: Double?
    let dy: Double?
}

struct MobileViewEdgeInsets: Decodable, Equatable {
    let top: Double?
    let leading: Double?
    let bottom: Double?
    let trailing: Double?
}

struct MobileViewStyle: Decodable, Equatable {
    let background: MobileViewFill?
    let blur: String?
    let border: MobileViewBorder?
    let shadow: MobileViewShadow?
    let padding: MobileViewEdgeInsets?
    let flex: Double?
    let width: Double?
    let height: Double?
    let minWidth: Double?
    let minHeight: Double?
    let maxWidth: Double?
    let maxHeight: Double?
    let opacity: Double?
    let rotationDeg: Double?
    let scale: Double?
    let offsetX: Double?
    let offsetY: Double?
    let safeArea: Bool?
    let showsIndicator: Bool?
    let clipToBounds: Bool?
    let multiTouch: Bool?
    var aspectRatio: Double? = nil
    var widthFraction: Double? = nil
    var heightFraction: Double? = nil
    var clipShape: String? = nil
}

struct MobileViewPickerOption: Decodable, Equatable {
    let value: String
    let label: String
}

struct MobileViewTextStyle: Decodable, Equatable {
    let size: Double?
    let weight: String?
    let colorHex: String?
    let align: String?
    let tabular: Bool?
    let monospace: Bool?
    let adjustsToFit: Bool?
    let shadow: MobileViewShadow?
}

struct MobileViewAction: Decodable, Equatable {
    let action: String
    let values: [String: String]?
    let haptic: String?
    let guardInset: Double?
    let guardInsets: MobileViewEdgeInsets?
    let flashHex: String?
    var localMutation: MobileLocalMutation? = nil
}

struct MobileViewHoldAction: Decodable, Equatable {
    let action: String
    let values: [String: String]?
    let delayMs: Int?
    let repeatMs: Int?
    let dragCancelPt: Double?
    let haptic: String?
    var localMutation: MobileLocalMutation? = nil
}

struct MobileViewSwipeAction: Decodable, Equatable {
    let action: String
    let values: [String: String]?
    let direction: String?
    let touches: Int?
    let haptic: String?
    var localMutation: MobileLocalMutation? = nil
}

struct MobileViewMultiTapAction: Decodable, Equatable {
    let action: String
    let values: [String: String]?
    let touches: Int?
    let haptic: String?
    let flashHex: String?
    let accessibilityLabel: String?
    var localMutation: MobileLocalMutation? = nil
}

struct MobileViewDragSource: Decodable, Equatable {
    let payload: String
    let multiTouchRemove: Bool?
    let swirlMultiply: Bool?
    let tapMultiply: Bool?
    let swirlMax: Int?
    let previewLabel: String?
    let previewTintHex: String?
    let dropBanner: String?
    let removeBanner: String?
    let excludeTargetId: String?
    let snapshotSource: Bool?
    let holdDelayMs: Int?
    let handleId: String?
    let extractFromId: String?
    let edgeScroll: Bool?
    let moveLabel: String?
    let cancelLabel: String?
    let moveHint: String?
}

struct MobileViewDropZone: Decodable, Equatable {
    let action: String
    let values: [String: String]?
    let highlightTintHex: String?
    let banner: String?
    let positions: MobileViewDropPositions?
}

/// A drop target that takes a drop at a place among its items.
struct MobileViewDropPositions: Decodable, Equatable {
    let containerId: String?
    let axis: String?
    let indicatorHex: String?
    let beforeLabel: String?
    let afterLabel: String?
}

/// Opens a screen at one row or node; the same value on a refresh moves nothing.
struct MobileScrollTo: Decodable, Equatable {
    let id: String
    let position: String?
    let highlight: Bool?
    let token: String?
}

/// Runs an action once for each page while the reader is near the top.
struct MobileLoadEarlier: Decodable, Equatable {
    let action: String
    let values: [String: String]?
    let page: String?
}

struct MobileMotionSnap: Decodable, Equatable {
    let id: String
    let x: Double?
    let y: Double?
}

struct MobileMotionBinding: Decodable, Equatable {
    let targetId: String?
    let input: String
    let property: String
    let inputMin: Double
    let inputMax: Double
    let outputMin: Double
    let outputMax: Double
    let clamp: Bool?
}

struct MobileViewMotion: Decodable, Equatable {
    let axis: String
    let minX: Double?
    let maxX: Double?
    let minY: Double?
    let maxY: Double?
    let rubberBand: Bool?
    let snapPoints: [MobileMotionSnap]?
    let initialSnapId: String?
    let onSnap: MobileViewAction?
    let bindings: [MobileMotionBinding]?
    let springDamping: Double?
    let springDurationMs: Int?
}

struct MobileViewScrubAction: Decodable, Equatable {
    let action: String
    let values: [String: String]?
    let tapHoldAction: String?
    let tapHoldValues: [String: String]?
    let initialValue: Int
    let minValue: Int?
    let maxValue: Int?
    let delayMs: Int?
    let step: Int?
    let fastStep: Int?
    let centerFraction: Double?
    let instantDrag: Bool?
    let accentHex: String?
    let label: String?
    let haptic: String?
}

struct MobileViewDrawAction: Decodable, Equatable {
    let action: String
    let values: [String: String]?
    let strokeColorHex: String?
    let glowColorHex: String?
    let strokeWidth: Double?
    let commitDelayMs: Int?
    let minTouches: Int?
    let haptic: String?
}

struct MobileViewGestures: Decodable, Equatable {
    let onTap: MobileViewAction?
    let onHold: MobileViewHoldAction?
    let onMultiTap: MobileViewMultiTapAction?
    let onSwipe: MobileViewSwipeAction?
    let onScrub: MobileViewScrubAction?
    let onDraw: MobileViewDrawAction?
    let draggable: MobileViewDragSource?
    let dropTarget: MobileViewDropZone?
    let motion: MobileViewMotion?
}

struct MobileViewAnimation: Decodable, Equatable {
    let kind: String
    let durationMs: Int?
    let delayMs: Int?
    let damping: Double?
    let repeatCount: Int?
    let autoReverse: Bool?
    var sequence: [MobileViewAnimationStep]? = nil
    var onComplete: MobileLocalMutation? = nil
    var onCompleteAction: String? = nil
    var onCompleteValues: [String: String]? = nil
    var triggerKey: String? = nil
    // Set by MobileLocalStore.resolve: the node's scope key, which keys
    // the sequence's run, and the TriggerKey's current value.
    var runKey: String? = nil
    var triggerValue: String? = nil
}

/// One step of a view/v1 animation sequence.
struct MobileViewAnimationStep: Decodable, Equatable {
    let kind: String
    var durationMs: Int? = nil
    var delayMs: Int? = nil
    var damping: Double? = nil
    var scale: Double? = nil
    var rotationDeg: Double? = nil
    var offsetX: Double? = nil
    var offsetY: Double? = nil
    var opacity: Double? = nil
    var onComplete: MobileLocalMutation? = nil
}

/// A client-side local-state declaration of a view/v1 node.
struct MobileLocalStateVar: Decodable, Equatable {
    let type: String
    var bool: Bool? = nil
    var number: Double? = nil
    var string: String? = nil
    var reconcile: String? = nil
    var min: Double? = nil
    var max: Double? = nil
}

/// A change to one local-state key. scope is set by MobileLocalStore.resolve
/// to the scope that declares key.
struct MobileLocalMutation: Decodable, Equatable {
    let key: String
    let op: String
    var bool: Bool? = nil
    var number: Double? = nil
    var string: String? = nil
    var cycle: [String]? = nil
    var scope: String? = nil
}

/// A test of one local-state key.
struct MobileLocalCondition: Decodable, Equatable {
    let key: String
    let op: String
    var bool: Bool? = nil
    var number: Double? = nil
    var string: String? = nil
}

/// What a view/v1 node shows from local state.
struct MobileViewBindings: Decodable, Equatable {
    var visible: MobileLocalCondition? = nil
    var textTemplate: String? = nil
    var checkedKey: String? = nil
    var selectedKey: String? = nil
    var openKey: String? = nil
    var activeWhen: MobileLocalCondition? = nil
    var activeStyle: MobileViewStyle? = nil
    var activeTypography: MobileViewTextStyle? = nil
}

struct MobileViewNode: Decodable, Equatable {
    private enum CodingKeys: String, CodingKey {
        case id, kind, spacing, align, justify, axis, text, label, icon, maxLines
        case checked, disabled, action, values, destination, tintHex, thickness, pathData, componentId
        case style, typography, gestures, animation
        case accessibilityLabel, accessibilityHint, accessibilityId
        case children
        case imageSource, contentMode, placeholderHex
        case value, placeholder, secure, multiline, keyboard, maxLength, changeAction
        case sliderValue, min, max, step
        case options, selected, pickerStyle
        case columns, minItemWidth, columnSpacing
        case open, overlayStyle, backdropHex, dismissAction, dismissLocalMutation
        case localState, localMutation, bindings
        case localSourceKey
    }

    // Heap-backed copy-on-write storage keeps MobileViewNode pointer-sized (8 bytes)
    // so recursive JSONDecoder / reconciliation walks never exhaust iOS's 512 KB
    // background worker thread stack on real devices.
    private final class Storage: Equatable {
        var id: String?
        var kind: String
        var spacing: Double?
        var align: String?
        var justify: String?
        var axis: String?
        var text: String?
        var label: String?
        var icon: String?
        var maxLines: Int?
        var checked: Bool?
        var disabled: Bool?
        var action: String?
        var values: [String: String]?
        var destination: String?
        var tintHex: String?
        var thickness: Double?
        var pathData: String?
        var componentId: String?
        var style: MobileViewStyle?
        var typography: MobileViewTextStyle?
        var gestures: MobileViewGestures?
        var animation: MobileViewAnimation?
        var accessibilityLabel: String?
        var accessibilityHint: String?
        var accessibilityId: String?
        var children: [MobileViewNode]?
        // image
        var imageSource: String?
        var contentMode: String?
        var placeholderHex: String?
        // text-input
        var value: String?
        var placeholder: String?
        var secure: Bool?
        var multiline: Bool?
        var keyboard: String?
        var maxLength: Int?
        var changeAction: String?
        // slider
        var sliderValue: Double?
        var min: Double?
        var max: Double?
        var step: Double?
        // picker
        var options: [MobileViewPickerOption]?
        var selected: String?
        var pickerStyle: String?
        // grid
        var columns: Int?
        var minItemWidth: Double?
        var columnSpacing: Double?
        // overlay
        var open: Bool?
        var overlayStyle: String?
        var backdropHex: String?
        var dismissAction: String?
        var dismissLocalMutation: MobileLocalMutation?
        // local state
        var localState: [String: MobileLocalStateVar]?
        var localMutation: MobileLocalMutation?
        var bindings: MobileViewBindings?
        // Set by MobileLocalStore.resolve. Go does not send it.
        var localSourceKey: String?

        init(kind: String) {
            self.kind = kind
        }

        // Keep temporary decoded optionals (MobileViewStyle?, MobileViewGestures?,
        // MobileViewBindings?, etc.) in a separate non-inlined frame so their stack
        // slots are reclaimed before MobileViewNode.init(from:) recurses into children.
        @inline(never)
        static func decodeNonChildren(from container: KeyedDecodingContainer<CodingKeys>) throws -> Storage {
            let box = Storage(kind: try container.decode(String.self, forKey: .kind))
            box.id = try container.decodeIfPresent(String.self, forKey: .id)
            box.spacing = try container.decodeIfPresent(Double.self, forKey: .spacing)
            box.align = try container.decodeIfPresent(String.self, forKey: .align)
            box.justify = try container.decodeIfPresent(String.self, forKey: .justify)
            box.axis = try container.decodeIfPresent(String.self, forKey: .axis)
            box.text = try container.decodeIfPresent(String.self, forKey: .text)
            box.label = try container.decodeIfPresent(String.self, forKey: .label)
            box.icon = try container.decodeIfPresent(String.self, forKey: .icon)
            box.maxLines = try container.decodeIfPresent(Int.self, forKey: .maxLines)
            box.checked = try container.decodeIfPresent(Bool.self, forKey: .checked)
            box.disabled = try container.decodeIfPresent(Bool.self, forKey: .disabled)
            box.action = try container.decodeIfPresent(String.self, forKey: .action)
            box.values = try container.decodeIfPresent([String: String].self, forKey: .values)
            box.destination = try container.decodeIfPresent(String.self, forKey: .destination)
            box.tintHex = try container.decodeIfPresent(String.self, forKey: .tintHex)
            box.thickness = try container.decodeIfPresent(Double.self, forKey: .thickness)
            box.pathData = try container.decodeIfPresent(String.self, forKey: .pathData)
            box.componentId = try container.decodeIfPresent(String.self, forKey: .componentId)
            box.style = try container.decodeIfPresent(MobileViewStyle.self, forKey: .style)
            box.typography = try container.decodeIfPresent(MobileViewTextStyle.self, forKey: .typography)
            box.gestures = try container.decodeIfPresent(MobileViewGestures.self, forKey: .gestures)
            box.animation = try container.decodeIfPresent(MobileViewAnimation.self, forKey: .animation)
            box.accessibilityLabel = try container.decodeIfPresent(String.self, forKey: .accessibilityLabel)
            box.accessibilityHint = try container.decodeIfPresent(String.self, forKey: .accessibilityHint)
            box.accessibilityId = try container.decodeIfPresent(String.self, forKey: .accessibilityId)
            box.imageSource = try container.decodeIfPresent(String.self, forKey: .imageSource)
            box.contentMode = try container.decodeIfPresent(String.self, forKey: .contentMode)
            box.placeholderHex = try container.decodeIfPresent(String.self, forKey: .placeholderHex)
            box.value = try container.decodeIfPresent(String.self, forKey: .value)
            box.placeholder = try container.decodeIfPresent(String.self, forKey: .placeholder)
            box.secure = try container.decodeIfPresent(Bool.self, forKey: .secure)
            box.multiline = try container.decodeIfPresent(Bool.self, forKey: .multiline)
            box.keyboard = try container.decodeIfPresent(String.self, forKey: .keyboard)
            box.maxLength = try container.decodeIfPresent(Int.self, forKey: .maxLength)
            box.changeAction = try container.decodeIfPresent(String.self, forKey: .changeAction)
            box.sliderValue = try container.decodeIfPresent(Double.self, forKey: .sliderValue)
            box.min = try container.decodeIfPresent(Double.self, forKey: .min)
            box.max = try container.decodeIfPresent(Double.self, forKey: .max)
            box.step = try container.decodeIfPresent(Double.self, forKey: .step)
            box.options = try container.decodeIfPresent([MobileViewPickerOption].self, forKey: .options)
            box.selected = try container.decodeIfPresent(String.self, forKey: .selected)
            box.pickerStyle = try container.decodeIfPresent(String.self, forKey: .pickerStyle)
            box.columns = try container.decodeIfPresent(Int.self, forKey: .columns)
            box.minItemWidth = try container.decodeIfPresent(Double.self, forKey: .minItemWidth)
            box.columnSpacing = try container.decodeIfPresent(Double.self, forKey: .columnSpacing)
            box.open = try container.decodeIfPresent(Bool.self, forKey: .open)
            box.overlayStyle = try container.decodeIfPresent(String.self, forKey: .overlayStyle)
            box.backdropHex = try container.decodeIfPresent(String.self, forKey: .backdropHex)
            box.dismissAction = try container.decodeIfPresent(String.self, forKey: .dismissAction)
            box.dismissLocalMutation = try container.decodeIfPresent(MobileLocalMutation.self, forKey: .dismissLocalMutation)
            box.localState = try container.decodeIfPresent([String: MobileLocalStateVar].self, forKey: .localState)
            box.localMutation = try container.decodeIfPresent(MobileLocalMutation.self, forKey: .localMutation)
            box.bindings = try container.decodeIfPresent(MobileViewBindings.self, forKey: .bindings)
            box.localSourceKey = try container.decodeIfPresent(String.self, forKey: .localSourceKey)
            return box
        }

        func copy() -> Storage {
            let clone = Storage(kind: kind)
            clone.id = id
            clone.spacing = spacing
            clone.align = align
            clone.justify = justify
            clone.axis = axis
            clone.text = text
            clone.label = label
            clone.icon = icon
            clone.maxLines = maxLines
            clone.checked = checked
            clone.disabled = disabled
            clone.action = action
            clone.values = values
            clone.destination = destination
            clone.tintHex = tintHex
            clone.thickness = thickness
            clone.pathData = pathData
            clone.componentId = componentId
            clone.style = style
            clone.typography = typography
            clone.gestures = gestures
            clone.animation = animation
            clone.accessibilityLabel = accessibilityLabel
            clone.accessibilityHint = accessibilityHint
            clone.accessibilityId = accessibilityId
            clone.children = children
            clone.imageSource = imageSource
            clone.contentMode = contentMode
            clone.placeholderHex = placeholderHex
            clone.value = value
            clone.placeholder = placeholder
            clone.secure = secure
            clone.multiline = multiline
            clone.keyboard = keyboard
            clone.maxLength = maxLength
            clone.changeAction = changeAction
            clone.sliderValue = sliderValue
            clone.min = min
            clone.max = max
            clone.step = step
            clone.options = options
            clone.selected = selected
            clone.pickerStyle = pickerStyle
            clone.columns = columns
            clone.minItemWidth = minItemWidth
            clone.columnSpacing = columnSpacing
            clone.open = open
            clone.overlayStyle = overlayStyle
            clone.backdropHex = backdropHex
            clone.dismissAction = dismissAction
            clone.dismissLocalMutation = dismissLocalMutation
            clone.localState = localState
            clone.localMutation = localMutation
            clone.bindings = bindings
            clone.localSourceKey = localSourceKey
            return clone
        }

        static func == (lhs: Storage, rhs: Storage) -> Bool {
            if lhs === rhs { return true }
            return lhs.id == rhs.id &&
                lhs.kind == rhs.kind &&
                lhs.spacing == rhs.spacing &&
                lhs.align == rhs.align &&
                lhs.justify == rhs.justify &&
                lhs.axis == rhs.axis &&
                lhs.text == rhs.text &&
                lhs.label == rhs.label &&
                lhs.icon == rhs.icon &&
                lhs.maxLines == rhs.maxLines &&
                lhs.checked == rhs.checked &&
                lhs.disabled == rhs.disabled &&
                lhs.action == rhs.action &&
                lhs.values == rhs.values &&
                lhs.destination == rhs.destination &&
                lhs.tintHex == rhs.tintHex &&
                lhs.thickness == rhs.thickness &&
                lhs.pathData == rhs.pathData &&
                lhs.componentId == rhs.componentId &&
                lhs.style == rhs.style &&
                lhs.typography == rhs.typography &&
                lhs.gestures == rhs.gestures &&
                lhs.animation == rhs.animation &&
                lhs.accessibilityLabel == rhs.accessibilityLabel &&
                lhs.accessibilityHint == rhs.accessibilityHint &&
                lhs.accessibilityId == rhs.accessibilityId &&
                lhs.children == rhs.children &&
                lhs.imageSource == rhs.imageSource &&
                lhs.contentMode == rhs.contentMode &&
                lhs.placeholderHex == rhs.placeholderHex &&
                lhs.value == rhs.value &&
                lhs.placeholder == rhs.placeholder &&
                lhs.secure == rhs.secure &&
                lhs.multiline == rhs.multiline &&
                lhs.keyboard == rhs.keyboard &&
                lhs.maxLength == rhs.maxLength &&
                lhs.changeAction == rhs.changeAction &&
                lhs.sliderValue == rhs.sliderValue &&
                lhs.min == rhs.min &&
                lhs.max == rhs.max &&
                lhs.step == rhs.step &&
                lhs.options == rhs.options &&
                lhs.selected == rhs.selected &&
                lhs.pickerStyle == rhs.pickerStyle &&
                lhs.columns == rhs.columns &&
                lhs.minItemWidth == rhs.minItemWidth &&
                lhs.columnSpacing == rhs.columnSpacing &&
                lhs.open == rhs.open &&
                lhs.overlayStyle == rhs.overlayStyle &&
                lhs.backdropHex == rhs.backdropHex &&
                lhs.dismissAction == rhs.dismissAction &&
                lhs.dismissLocalMutation == rhs.dismissLocalMutation &&
                lhs.localState == rhs.localState &&
                lhs.localMutation == rhs.localMutation &&
                lhs.bindings == rhs.bindings &&
                lhs.localSourceKey == rhs.localSourceKey
        }
    }

    private var storage: Storage

    private mutating func ensureUnique() {
        if !isKnownUniquelyReferenced(&storage) {
            storage = storage.copy()
        }
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let box = try Storage.decodeNonChildren(from: container)
        box.children = try container.decodeIfPresent([MobileViewNode].self, forKey: .children)
        self.storage = box
    }

    var id: String? { get { storage.id } set { ensureUnique(); storage.id = newValue } }
    var kind: String { get { storage.kind } set { ensureUnique(); storage.kind = newValue } }
    var spacing: Double? { get { storage.spacing } set { ensureUnique(); storage.spacing = newValue } }
    var align: String? { get { storage.align } set { ensureUnique(); storage.align = newValue } }
    var justify: String? { get { storage.justify } set { ensureUnique(); storage.justify = newValue } }
    var axis: String? { get { storage.axis } set { ensureUnique(); storage.axis = newValue } }
    var text: String? { get { storage.text } set { ensureUnique(); storage.text = newValue } }
    var label: String? { get { storage.label } set { ensureUnique(); storage.label = newValue } }
    var icon: String? { get { storage.icon } set { ensureUnique(); storage.icon = newValue } }
    var maxLines: Int? { get { storage.maxLines } set { ensureUnique(); storage.maxLines = newValue } }
    var checked: Bool? { get { storage.checked } set { ensureUnique(); storage.checked = newValue } }
    var disabled: Bool? { get { storage.disabled } set { ensureUnique(); storage.disabled = newValue } }
    var action: String? { get { storage.action } set { ensureUnique(); storage.action = newValue } }
    var values: [String: String]? { get { storage.values } set { ensureUnique(); storage.values = newValue } }
    var destination: String? { get { storage.destination } set { ensureUnique(); storage.destination = newValue } }
    var tintHex: String? { get { storage.tintHex } set { ensureUnique(); storage.tintHex = newValue } }
    var thickness: Double? { get { storage.thickness } set { ensureUnique(); storage.thickness = newValue } }
    var pathData: String? { get { storage.pathData } set { ensureUnique(); storage.pathData = newValue } }
    var componentId: String? { get { storage.componentId } set { ensureUnique(); storage.componentId = newValue } }
    var style: MobileViewStyle? { get { storage.style } set { ensureUnique(); storage.style = newValue } }
    var typography: MobileViewTextStyle? { get { storage.typography } set { ensureUnique(); storage.typography = newValue } }
    var gestures: MobileViewGestures? { get { storage.gestures } set { ensureUnique(); storage.gestures = newValue } }
    var animation: MobileViewAnimation? { get { storage.animation } set { ensureUnique(); storage.animation = newValue } }
    var accessibilityLabel: String? { get { storage.accessibilityLabel } set { ensureUnique(); storage.accessibilityLabel = newValue } }
    var accessibilityHint: String? { get { storage.accessibilityHint } set { ensureUnique(); storage.accessibilityHint = newValue } }
    var accessibilityId: String? { get { storage.accessibilityId } set { ensureUnique(); storage.accessibilityId = newValue } }
    var children: [MobileViewNode]? { get { storage.children } set { ensureUnique(); storage.children = newValue } }
    // image
    var imageSource: String? { get { storage.imageSource } set { ensureUnique(); storage.imageSource = newValue } }
    var contentMode: String? { get { storage.contentMode } set { ensureUnique(); storage.contentMode = newValue } }
    var placeholderHex: String? { get { storage.placeholderHex } set { ensureUnique(); storage.placeholderHex = newValue } }
    // text-input
    var value: String? { get { storage.value } set { ensureUnique(); storage.value = newValue } }
    var placeholder: String? { get { storage.placeholder } set { ensureUnique(); storage.placeholder = newValue } }
    var secure: Bool? { get { storage.secure } set { ensureUnique(); storage.secure = newValue } }
    var multiline: Bool? { get { storage.multiline } set { ensureUnique(); storage.multiline = newValue } }
    var keyboard: String? { get { storage.keyboard } set { ensureUnique(); storage.keyboard = newValue } }
    var maxLength: Int? { get { storage.maxLength } set { ensureUnique(); storage.maxLength = newValue } }
    var changeAction: String? { get { storage.changeAction } set { ensureUnique(); storage.changeAction = newValue } }
    // slider
    var sliderValue: Double? { get { storage.sliderValue } set { ensureUnique(); storage.sliderValue = newValue } }
    var min: Double? { get { storage.min } set { ensureUnique(); storage.min = newValue } }
    var max: Double? { get { storage.max } set { ensureUnique(); storage.max = newValue } }
    var step: Double? { get { storage.step } set { ensureUnique(); storage.step = newValue } }
    // picker
    var options: [MobileViewPickerOption]? { get { storage.options } set { ensureUnique(); storage.options = newValue } }
    var selected: String? { get { storage.selected } set { ensureUnique(); storage.selected = newValue } }
    var pickerStyle: String? { get { storage.pickerStyle } set { ensureUnique(); storage.pickerStyle = newValue } }
    // grid
    var columns: Int? { get { storage.columns } set { ensureUnique(); storage.columns = newValue } }
    var minItemWidth: Double? { get { storage.minItemWidth } set { ensureUnique(); storage.minItemWidth = newValue } }
    var columnSpacing: Double? { get { storage.columnSpacing } set { ensureUnique(); storage.columnSpacing = newValue } }
    // overlay
    var open: Bool? { get { storage.open } set { ensureUnique(); storage.open = newValue } }
    var overlayStyle: String? { get { storage.overlayStyle } set { ensureUnique(); storage.overlayStyle = newValue } }
    var backdropHex: String? { get { storage.backdropHex } set { ensureUnique(); storage.backdropHex = newValue } }
    var dismissAction: String? { get { storage.dismissAction } set { ensureUnique(); storage.dismissAction = newValue } }
    var dismissLocalMutation: MobileLocalMutation? { get { storage.dismissLocalMutation } set { ensureUnique(); storage.dismissLocalMutation = newValue } }
    // local state
    var localState: [String: MobileLocalStateVar]? { get { storage.localState } set { ensureUnique(); storage.localState = newValue } }
    var localMutation: MobileLocalMutation? { get { storage.localMutation } set { ensureUnique(); storage.localMutation = newValue } }
    var bindings: MobileViewBindings? { get { storage.bindings } set { ensureUnique(); storage.bindings = newValue } }
    /// Set by MobileLocalStore.resolve, never sent by Go: the node's place
    /// in Go's tree with hidden siblings counted. Unkeyed views match by it.
    var localSourceKey: String? { get { storage.localSourceKey } set { ensureUnique(); storage.localSourceKey = newValue } }

    func applying(_ patch: MobileViewPatch) -> MobileViewNode? {
        var root = self
        for op in patch.ops {
            let path = op.path ?? []
            if op.op == "replace" && path.isEmpty {
                guard let node = op.node else { return nil }
                root = node
                continue
            }
            if !root.applyOp(op, path: path[...]) {
                return nil
            }
        }
        return root
    }

    private mutating func applyOp(_ op: MobileViewPatchOp, path: ArraySlice<Int>) -> Bool {
        if let idx = path.first {
            guard var list = children, idx >= 0, idx < list.count else { return false }
            let ok = list[idx].applyOp(op, path: path.dropFirst())
            if ok { children = list }
            return ok
        }
        switch op.op {
        case "set-text":
            text = op.text
        case "set-label":
            label = op.label
        case "set-checked":
            guard let v = op.checked else { return false }
            checked = v ? true : nil
        case "set-disabled":
            guard let v = op.disabled else { return false }
            disabled = v ? true : nil
        case "set-style":
            style = (op.clearStyle == true) ? nil : op.style
        case "set-typography":
            typography = (op.clearTypography == true) ? nil : op.typography
        case "set-vector":
            pathData = op.pathData
            tintHex = op.tintHex
            thickness = op.thickness
        case "set-gestures":
            action = op.action
            values = op.values
            destination = op.destination
            localMutation = op.localMutation
            gestures = (op.clearGestures == true) ? nil : op.gestures
        case "set-animation":
            animation = (op.clearAnimation == true) ? nil : op.animation
        case "set-accessibility":
            accessibilityLabel = op.accessibilityLabel
            accessibilityHint = op.accessibilityHint
            accessibilityId = op.accessibilityId
        case "set-image":
            imageSource = op.imageSource
            contentMode = op.contentMode
            placeholderHex = op.placeholderHex
        case "set-value":
            value = op.value
            placeholder = op.placeholder
            secure = op.secure == true ? true : nil
            keyboard = op.keyboard
            maxLength = op.maxLength
            changeAction = op.changeAction
        case "set-slider":
            for number in [op.sliderValue, op.min, op.max, op.step] {
                if let number, !number.isFinite { return false }
            }
            sliderValue = op.sliderValue
            min = op.min
            max = op.max
            step = op.step
        case "set-picker":
            options = op.options
            selected = op.selected
        case "set-open":
            guard let v = op.open else { return false }
            open = v ? true : nil
            backdropHex = op.backdropHex
            dismissAction = op.dismissAction
            dismissLocalMutation = op.dismissLocalMutation
        case "set-local-state":
            localState = (op.localState?.isEmpty ?? true) ? nil : op.localState
        case "set-bindings":
            bindings = op.bindings
        case "replace":
            guard let node = op.node else { return false }
            self = node
        case "insert":
            guard let node = op.node, let idx = op.index else { return false }
            var list = children ?? []
            guard idx >= 0, idx <= list.count else { return false }
            list.insert(node, at: idx)
            children = list
        case "remove":
            guard let idx = op.index, var list = children, idx >= 0, idx < list.count else { return false }
            list.remove(at: idx)
            children = list.isEmpty ? nil : list
        case "reorder":
            guard let order = op.order, let list = children, order.count == list.count else { return false }
            var seen = Array(repeating: false, count: list.count)
            var next: [MobileViewNode] = []
            next.reserveCapacity(list.count)
            for oldIdx in order {
                guard oldIdx >= 0, oldIdx < list.count, !seen[oldIdx] else { return false }
                seen[oldIdx] = true
                next.append(list[oldIdx])
            }
            children = next
        default:
            return false
        }
        return true
    }
}

struct MobileViewPatch: Decodable, Equatable {
    let ops: [MobileViewPatchOp]
    var baseRevision: Int? = nil
}

struct MobileViewPatchOp: Decodable, Equatable {
    let op: String
    let path: [Int]?
    let index: Int?
    let order: [Int]?
    let node: MobileViewNode?
    let text: String?
    let label: String?
    let checked: Bool?
    let disabled: Bool?
    let style: MobileViewStyle?
    let clearStyle: Bool?
    let typography: MobileViewTextStyle?
    let clearTypography: Bool?
    let pathData: String?
    let tintHex: String?
    let thickness: Double?
    let gestures: MobileViewGestures?
    let clearGestures: Bool?
    let action: String?
    let values: [String: String]?
    let destination: String?
    let animation: MobileViewAnimation?
    let clearAnimation: Bool?
    let accessibilityLabel: String?
    let accessibilityHint: String?
    let accessibilityId: String?
    var imageSource: String? = nil
    var contentMode: String? = nil
    var placeholderHex: String? = nil
    var value: String? = nil
    var placeholder: String? = nil
    var secure: Bool? = nil
    var keyboard: String? = nil
    var maxLength: Int? = nil
    var changeAction: String? = nil
    var sliderValue: Double? = nil
    var min: Double? = nil
    var max: Double? = nil
    var step: Double? = nil
    var options: [MobileViewPickerOption]? = nil
    var selected: String? = nil
    var open: Bool? = nil
    var backdropHex: String? = nil
    var dismissAction: String? = nil
    var dismissLocalMutation: MobileLocalMutation? = nil
    var localMutation: MobileLocalMutation? = nil
    var localState: [String: MobileLocalStateVar]? = nil
    var bindings: MobileViewBindings? = nil
}

struct MobileSwirlTracker {
    private(set) var count: Int = 1
    private var lastPoint: (x: Double, y: Double)?
    private var prevVector: (x: Double, y: Double)?
    private var accumulatedAngle: Double = 0
    let maxCount: Int

    init(maxCount: Int = 20) {
        self.maxCount = max(1, maxCount)
    }

    var progress: Double {
        min(1.0, abs(accumulatedAngle) / 5.4)
    }

    mutating func reset() {
        count = 1
        lastPoint = nil
        prevVector = nil
        accumulatedAngle = 0
    }

    mutating func step(x: Double, y: Double) -> Bool {
        guard let last = lastPoint else {
            lastPoint = (x, y)
            return false
        }
        let vx = x - last.x
        let vy = y - last.y
        guard hypot(vx, vy) >= 7.0 else { return false }
        lastPoint = (x, y)
        let cur = (vx, vy)
        defer { prevVector = cur }
        guard let prev = prevVector else { return false }

        let dTheta = atan2(prev.x * cur.1 - prev.y * cur.0, prev.x * cur.0 + prev.y * cur.1)
        if abs(dTheta) >= 1.8 {
            accumulatedAngle *= 0.5
        } else if abs(dTheta) < 0.05 {
            accumulatedAngle *= 0.82
        } else {
            accumulatedAngle += dTheta
        }
        if abs(accumulatedAngle) >= 5.4 {
            accumulatedAngle = 0
            if count < maxCount {
                count += 1
                return true
            }
        }
        return false
    }
}
