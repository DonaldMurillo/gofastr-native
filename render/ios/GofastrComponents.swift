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
    let indeterminate: Bool?

    init(label: String, value: Int32, max: Int32, indeterminate: Bool? = nil) {
        self.label = label
        self.value = value
        self.max = max
        self.indeterminate = indeterminate
    }

    var isIndeterminate: Bool { indeterminate == true || max <= 0 }

    var clampedValue: Int32 {
        guard !isIndeterminate else { return 0 }
        return Swift.max(0, Swift.min(value, max))
    }

    var clampedFraction: Float {
        guard !isIndeterminate else { return 0 }
        return Float(clampedValue) / Float(max)
    }

    var percentage: Int {
        guard !isIndeterminate else { return 0 }
        return Int((Double(clampedFraction) * 100.0).rounded())
    }

    var detailText: String {
        if isIndeterminate { return "In progress" }
        return "\(clampedValue) of \(max) (\(percentage)%)"
    }

    var accessibilityValueText: String {
        if isIndeterminate { return "In progress" }
        return "\(percentage)%, \(clampedValue) of \(max)"
    }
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

struct MobileList: Decodable {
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
        selected.formIntersection(rows.map(\.id))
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
        if current.value != value {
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
            if let current = entries[key], current.revision == submitted.revision, current.value == submitted.value {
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
        "progress/v1"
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

    mutating func downgradeForInvalidCommand() -> Bool {
        guard includeOperations else { return false }
        includeOperations = false
        for capability in Self.downgradableCapabilities {
            capabilities.removeValue(forKey: capability)
            operations.removeValue(forKey: capability)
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
