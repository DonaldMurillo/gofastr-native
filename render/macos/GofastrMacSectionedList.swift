import AppKit

// MARK: - Sectioned Lists & Reordering

/// A declared section in a sectioned list, matching nativeui.ListSection.
struct MacListSection: Decodable {
    let id: String
    let header: String
    let rows: [MacRow]

    private enum CodingKeys: String, CodingKey {
        case id, header, rows
    }

    init(id: String, header: String, rows: [MacRow]) {
        self.id = id
        self.header = header
        self.rows = rows
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = try container.decode(String.self, forKey: .id)
        header = try container.decode(String.self, forKey: .header)
        rows = try container.decodeIfPresent([MacRow].self, forKey: .rows) ?? []
    }
}

/// One visual row in the pane's table: either a non-selectable section header
/// or a data row.
enum MacListEntry {
    case header(id: String, title: String)
    case row(MacRow, sectionID: String?)

    var row: MacRow? {
        if case .row(let row, _) = self { return row }
        return nil
    }

    var sectionID: String? {
        switch self {
        case .header(let id, _): return id
        case .row(_, let sectionID): return sectionID
        }
    }

    var isHeader: Bool {
        if case .header = self { return true }
        return false
    }

    var headerTitle: String? {
        if case .header(_, let title) = self { return title }
        return nil
    }
}

/// Flattens a list into display entries. Declared sections appear in exact
/// slice order, and empty sections omit their headers.
func macListEntries(_ list: MacList) -> [MacListEntry] {
    if let sections = list.sections, !sections.isEmpty {
        var entries: [MacListEntry] = []
        for section in sections where !section.rows.isEmpty {
            entries.append(.header(id: section.id, title: section.header))
            for row in section.rows {
                entries.append(.row(row, sectionID: section.id))
            }
        }
        return entries
    }
    return list.rows.map { .row($0, sectionID: nil) }
}

/// Returns a list's data rows in display order, without section headers.
func macOrderedRows(_ list: MacList) -> [MacRow] {
    macListEntries(list).compactMap(\.row)
}

/// Direction of an adjacent list reorder move.
enum MacReorderDirection: Equatable {
    case up
    case down

    var offset: Int { self == .up ? -1 : 1 }
    var targetKey: String { self == .up ? "moveBefore" : "moveAfter" }
    var verb: String { self == .up ? "up" : "down" }
    var menuTitle: String { self == .up ? "Move Up" : "Move Down" }
}

/// Validated reorder submission matching nativeui/reorder.go.
struct MacReorderPayload: Equatable {
    let action: String
    let rowID: String
    let direction: MacReorderDirection
    let neighborID: String

    var extraValues: [String: String] {
        ["row": rowID, direction.targetKey: neighborID]
    }
}

/// Returns the adjacent enabled neighbor row ID within the same section or list
/// that moving `rowID` in `direction` would cross, or nil if unavailable.
func macMoveNeighbor(in entries: [MacListEntry], list: MacList, rowID: String, direction: MacReorderDirection) -> String? {
    guard let action = list.reorderAction, !action.isEmpty, !rowID.isEmpty else { return nil }
    guard let index = entries.firstIndex(where: { entry in
        guard let row = entry.row else { return false }
        return row.id == rowID && row.disabled != true
    }) else { return nil }
    let sectionID = entries[index].sectionID
    let neighborIndex = index + direction.offset
    guard entries.indices.contains(neighborIndex) else { return nil }
    guard case .row(let neighbor, let neighborSectionID) = entries[neighborIndex],
          neighborSectionID == sectionID,
          neighbor.disabled != true,
          let neighborID = neighbor.id, !neighborID.isEmpty else { return nil }
    return neighborID
}

/// Builds the exact reorder action payload if the move is allowed by current
/// list boundaries and neighbor enabled state.
func macReorderPayload(in entries: [MacListEntry], list: MacList, rowID: String, direction: MacReorderDirection) -> MacReorderPayload? {
    guard let action = list.reorderAction, !action.isEmpty,
          let neighborID = macMoveNeighbor(in: entries, list: list, rowID: rowID, direction: direction) else { return nil }
    return MacReorderPayload(action: action, rowID: rowID, direction: direction, neighborID: neighborID)
}

/// Reconciled table selection and keyboard focus keyed by stable row ID.
struct MacListSelectionState: Equatable {
    let selectedRowIDs: [String]
    let selectedEntryIndexes: IndexSet
    let focusedRowID: String?
    let focusedEntryIndex: Int?
}

/// Preserves row selection and focus by stable row ID across section reorders,
/// cross-section moves, and list reloads while pruning removed or disabled IDs.
func macReconcileListSelection(
    entries: [MacListEntry],
    candidateSelectedIDs: [String],
    candidateFocusedID: String?,
    allowsMultipleSelection: Bool,
    selectionMaximum: Int?
) -> MacListSelectionState {
    var indexByID: [String: Int] = [:]
    for (index, entry) in entries.enumerated() {
        guard let row = entry.row, row.disabled != true, let id = row.id, !id.isEmpty else { continue }
        indexByID[id] = index
    }

    var keptIDs: [String] = []
    var seen: Set<String> = []
    let limit: Int? = {
        if !allowsMultipleSelection { return 1 }
        if let max = selectionMaximum, max > 0 { return max }
        return nil
    }()
    for id in candidateSelectedIDs {
        guard indexByID[id] != nil, seen.insert(id).inserted else { continue }
        keptIDs.append(id)
        if let limit, keptIDs.count >= limit { break }
    }

    let selectedEntryIndexes = IndexSet(keptIDs.compactMap { indexByID[$0] })
    let selectedRowIDs = selectedEntryIndexes.compactMap { entries[$0].row?.id }
    let focusedEntryIndex = candidateFocusedID.flatMap { indexByID[$0] }
    let focusedRowID = focusedEntryIndex != nil ? candidateFocusedID : nil
    return MacListSelectionState(
        selectedRowIDs: selectedRowIDs,
        selectedEntryIndexes: selectedEntryIndexes,
        focusedRowID: focusedRowID,
        focusedEntryIndex: focusedEntryIndex
    )
}

// MARK: - Section Header & Reorder Views

/// Non-selectable section header row for sectioned lists.
final class MacSectionHeaderView: NSTableCellView {
    static let identifier = NSUserInterfaceItemIdentifier("GofastrSectionHeader")
    private let label = NSTextField(labelWithString: "")

    init() {
        super.init(frame: .zero)
        identifier = Self.identifier
        label.font = .preferredFont(forTextStyle: .headline)
        label.textColor = .secondaryLabelColor
        label.lineBreakMode = .byTruncatingTail
        label.translatesAutoresizingMaskIntoConstraints = false
        addSubview(label)
        NSLayoutConstraint.activate([
            label.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 4),
            label.trailingAnchor.constraint(lessThanOrEqualTo: trailingAnchor, constant: -4),
            label.topAnchor.constraint(equalTo: topAnchor, constant: 8),
            label.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -4),
        ])
        textField = label
        setAccessibilityRole(.group)
        setAccessibilityRoleDescription("section heading")
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func accessibilityPerformPress() -> Bool { false }

    func configure(title: String) {
        label.stringValue = title
        label.setAccessibilityLabel(title)
        setAccessibilityLabel(title)
    }
}

/// Accessible Move Up and Move Down buttons placed on rows of a reorderable list.
final class MacReorderControlsView: NSStackView {
    static let upIdentifier = NSUserInterfaceItemIdentifier("gofastr.reorder.up")
    static let downIdentifier = NSUserInterfaceItemIdentifier("gofastr.reorder.down")

    let moveUpButton = NSButton(title: "Move Up", target: nil, action: nil)
    let moveDownButton = NSButton(title: "Move Down", target: nil, action: nil)
    var onMove: ((MacReorderDirection) -> Void)?

    init() {
        super.init(frame: .zero)
        orientation = .horizontal
        alignment = .centerY
        spacing = 4
        setContentHuggingPriority(.required, for: .horizontal)
        setContentCompressionResistancePriority(.required, for: .horizontal)

        configureButton(moveUpButton, identifier: Self.upIdentifier, symbol: "arrow.up", action: #selector(moveUpClicked(_:)))
        configureButton(moveDownButton, identifier: Self.downIdentifier, symbol: "arrow.down", action: #selector(moveDownClicked(_:)))
        addArrangedSubview(moveUpButton)
        addArrangedSubview(moveDownButton)
        isHidden = true
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    private func configureButton(_ button: NSButton, identifier: NSUserInterfaceItemIdentifier, symbol: String, action: Selector) {
        button.identifier = identifier
        button.bezelStyle = .rounded
        button.controlSize = .small
        button.image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)
        button.imagePosition = .imageOnly
        button.target = self
        button.action = action
        button.setContentHuggingPriority(.required, for: .horizontal)
        button.setContentCompressionResistancePriority(.required, for: .horizontal)
    }

    func configure(rowTitle: String, visible: Bool, canMoveUp: Bool, canMoveDown: Bool, onMove: ((MacReorderDirection) -> Void)?) {
        self.onMove = onMove
        isHidden = !visible
        let upLabel = "Move \(rowTitle) up"
        let downLabel = "Move \(rowTitle) down"
        moveUpButton.toolTip = upLabel
        moveUpButton.setAccessibilityLabel(upLabel)
        moveUpButton.isEnabled = visible && canMoveUp
        moveDownButton.toolTip = downLabel
        moveDownButton.setAccessibilityLabel(downLabel)
        moveDownButton.isEnabled = visible && canMoveDown
    }

    @objc private func moveUpClicked(_ sender: Any?) {
        guard moveUpButton.isEnabled else { return }
        onMove?(.up)
    }

    @objc private func moveDownClicked(_ sender: Any?) {
        guard moveDownButton.isEnabled else { return }
        onMove?(.down)
    }
}
