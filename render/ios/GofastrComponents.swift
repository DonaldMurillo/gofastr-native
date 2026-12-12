import Foundation

struct MobileOption: Decodable {
    let value: String
    let label: String
    let disabled: Bool?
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

struct MobileField: Decodable {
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

struct MobileRowAction: Decodable {
    let id: String
    let label: String
    let role: String?
    let fullSwipe: Bool?

    var allowsFullSwipe: Bool { fullSwipe == true && role != "destructive" }
}

struct MobileRow: Decodable {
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

struct MobileListSelection: Decodable {
    let key: String
    let selected: [String]?
    let maximum: Int?
}

struct MobileListPaging: Decodable {
    let key: String
    let next: String?
    let label: String?
}

struct MobileGridLayout: Decodable, Equatable {
    let columns: Int
}

struct MobileList: Decodable {
    let grid: MobileGridLayout?
    let header: String?
    let footer: String?
    let empty: String?
    let searchKey: String?
    let searchPlaceholder: String?
    let refreshable: Bool?
    let rows: [MobileRow]
    let filters: [MobileField]?
    let selection: MobileListSelection?
    let paging: MobileListPaging?

    func queryValues(_ values: [String: String]) -> [String: String] {
        let keys = Set((filters ?? []).map(\.key) + [searchKey, paging?.key].compactMap { $0 })
        return values.filter { keys.contains($0.key) }
    }

    func refreshedValues(_ query: [String: String], authoritative: [String: String]?) -> [String: String] {
        queryValues(query).merging(authoritative ?? [:]) { _, current in current }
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

struct MobileTab: Decodable {
    let id: String
    let label: String
    let route: String
    let icon: String?
}

struct MobileRequirement: Decodable {
    let capability: String
    let allowFallback: Bool?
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
        "table/v1", "grid/v1", "rich-text/v1"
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

    mutating func downgrade(commandError: String) -> Bool {
        guard commandError == "nativeui: invalid command", includeOperations else { return false }
        includeOperations = false
        operations.removeAll()
        for capability in Self.downgradableCapabilities {
            capabilities.removeValue(forKey: capability)
        }
        return true
    }

    mutating func downgradeForErrorMessage(_ message: String) -> Bool {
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
