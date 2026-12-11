import Foundation

struct MobileOption: Decodable {
    let value: String
    let label: String
    let disabled: Bool?
}

struct MobileField: Decodable {
    let key: String
    let label: String
    let placeholder: String?
    let value: String
    let kind: String
    let style: String?
    let required: Bool?
    let disabled: Bool?
    let options: [MobileOption]?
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

struct MobileListSection: Decodable {
    let id: String
    let header: String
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
        header = try container.decode(String.self, forKey: .header)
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

struct MobileList: Decodable {
    let header: String?
    let footer: String?
    let empty: String?
    let searchKey: String?
    let searchPlaceholder: String?
    let refreshable: Bool?
    let rows: [MobileRow]
    let sections: [MobileListSection]?
    let filters: [MobileField]?
    let selection: MobileListSelection?
    let paging: MobileListPaging?
    let reorderAction: String?

    private enum CodingKeys: String, CodingKey {
        case header, footer, empty, searchKey, searchPlaceholder, refreshable, rows, sections, filters, selection, paging, reorderAction
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        header = try container.decodeIfPresent(String.self, forKey: .header)
        footer = try container.decodeIfPresent(String.self, forKey: .footer)
        empty = try container.decodeIfPresent(String.self, forKey: .empty)
        searchKey = try container.decodeIfPresent(String.self, forKey: .searchKey)
        searchPlaceholder = try container.decodeIfPresent(String.self, forKey: .searchPlaceholder)
        refreshable = try container.decodeIfPresent(Bool.self, forKey: .refreshable)
        rows = try container.decodeIfPresent([MobileRow].self, forKey: .rows) ?? []
        sections = try container.decodeIfPresent([MobileListSection].self, forKey: .sections)
        filters = try container.decodeIfPresent([MobileField].self, forKey: .filters)
        selection = try container.decodeIfPresent(MobileListSelection.self, forKey: .selection)
        paging = try container.decodeIfPresent(MobileListPaging.self, forKey: .paging)
        reorderAction = try container.decodeIfPresent(String.self, forKey: .reorderAction)
    }

    var isSectioned: Bool { !(sections?.isEmpty ?? true) }

    var visibleSections: [MobileListSection] {
        (sections ?? []).filter { !$0.rows.isEmpty }
    }

    var orderedRows: [MobileRow] {
        isSectioned ? (sections ?? []).flatMap(\.rows) : rows
    }

    var isEmpty: Bool { orderedRows.isEmpty }

    var displaySectionCount: Int {
        isSectioned ? max(1, visibleSections.count) : 1
    }

    func numberOfRows(inSection section: Int) -> Int {
        if isEmpty { return section == 0 ? 1 : 0 }
        if isSectioned {
            let groups = visibleSections
            return groups.indices.contains(section) ? groups[section].rows.count : 0
        }
        return section == 0 ? rows.count : 0
    }

    func visibleSection(at section: Int) -> MobileListSection? {
        guard isSectioned, !isEmpty else { return nil }
        let groups = visibleSections
        return groups.indices.contains(section) ? groups[section] : nil
    }

    func row(section: Int, row: Int) -> MobileRow? {
        guard !isEmpty else { return nil }
        if isSectioned {
            let groups = visibleSections
            guard groups.indices.contains(section) else { return nil }
            let sectionRows = groups[section].rows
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

struct MobileHelloNegotiation {
    static let downgradableCapabilities: Set<String> = [
        "lifecycle/v1", "sectioned-list/v1", "list-reorder/v1"
    ]

    let renderer: String
    private(set) var capabilities: [String: String]
    private(set) var operations: [String: [String]]?

    init(renderer: String = "uikit", capabilities: [String: String], operations: [String: [String]]?) {
        self.renderer = renderer
        self.capabilities = capabilities
        self.operations = operations
    }

    var helloPayload: [String: Any] {
        var payload: [String: Any] = [
            "minimum": 1,
            "maximum": 1,
            "renderer": renderer,
            "capabilities": capabilities
        ]
        if let operations, !operations.isEmpty {
            payload["operations"] = operations
        }
        return payload
    }

    var availableCapabilities: Set<String> {
        Set(capabilities.filter { $0.value == "available" }.map(\.key))
    }

    mutating func downgrade(commandError: String) -> Bool {
        guard commandError == "nativeui: invalid command", operations != nil else { return false }
        operations = nil
        for capability in Self.downgradableCapabilities {
            capabilities.removeValue(forKey: capability)
        }
        return true
    }

    mutating func downgrade(replyErrorMessage: String) -> Bool {
        let prefix = "nativeui: invalid capability \""
        guard replyErrorMessage.hasPrefix(prefix), replyErrorMessage.hasSuffix("\"") else { return false }
        let start = replyErrorMessage.index(replyErrorMessage.startIndex, offsetBy: prefix.count)
        let end = replyErrorMessage.index(before: replyErrorMessage.endIndex)
        let capability = String(replyErrorMessage[start..<end])
        guard Self.downgradableCapabilities.contains(capability),
              capabilities.removeValue(forKey: capability) != nil else { return false }
        operations?.removeValue(forKey: capability)
        return true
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
