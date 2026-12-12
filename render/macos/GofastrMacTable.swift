import AppKit

// MARK: - Table wire model and local ordering

struct MacTable: Decodable {
    let columns: [MacTableColumn]
    let rows: [MacTableRow]
    let empty: String?
    let order: MacTableOrder?
    let selection: MacListSelection?

    private enum CodingKeys: String, CodingKey {
        case columns, rows, empty, order, selection
    }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        columns = try values.decodeIfPresent([MacTableColumn].self, forKey: .columns) ?? []
        rows = try values.decodeIfPresent([MacTableRow].self, forKey: .rows) ?? []
        empty = try values.decodeIfPresent(String.self, forKey: .empty)
        order = try values.decodeIfPresent(MacTableOrder.self, forKey: .order)
        selection = try values.decodeIfPresent(MacListSelection.self, forKey: .selection)
    }

    init(columns: [MacTableColumn], rows: [MacTableRow], empty: String? = nil,
         order: MacTableOrder? = nil, selection: MacListSelection? = nil) {
        self.columns = columns
        self.rows = rows
        self.empty = empty
        self.order = order
        self.selection = selection
    }

    var emptyMessage: String {
        if let empty, !empty.isEmpty { return empty }
        return "No rows."
    }

    var effectiveOrder: MacTableOrder {
        guard let order, !order.column.isEmpty, canSort(order.column) else { return .none }
        return order
    }

    func sortColumnIndex(for id: String) -> Int? {
        columns.firstIndex { $0.id == id && $0.isSortable }
    }

    func canSort(_ id: String) -> Bool {
        sortColumnIndex(for: id) != nil
    }

    func nextOrder(clicking columnID: String, current: MacTableOrder) -> MacTableOrder? {
        guard canSort(columnID) else { return nil }
        return MacTableOrder(column: columnID, descending: current.column == columnID && !current.descending)
    }

    func orderedRows(for order: MacTableOrder) -> [MacTableRow] {
        guard let columnIndex = sortColumnIndex(for: order.column) else { return rows }
        let numeric = columns[columnIndex].sort == "integer"
        return rows.enumerated().sorted { lhs, rhs in
            let left = columnIndex < lhs.element.cells.count ? lhs.element.cells[columnIndex] : ""
            let right = columnIndex < rhs.element.cells.count ? rhs.element.cells[columnIndex] : ""
            let base: Int
            if numeric, let x = Int64(left), let y = Int64(right) {
                base = x < y ? -1 : (x > y ? 1 : 0)
            } else {
                base = macTableCompareUTF8(left, right)
            }
            if base == 0 {
                // Keep source order on equal keys in both directions.
                return lhs.offset < rhs.offset
            }
            return order.descending ? (base > 0) : (base < 0)
        }.map(\.element)
    }

    func initialSelectedID() -> String? {
        guard let wanted = selection?.selected?.first,
              let match = rows.first(where: { $0.id == wanted && !$0.isDisabled }) else { return nil }
        return match.id
    }

    func row(id: String) -> MacTableRow? {
        rows.first { $0.id == id }
    }
}

struct MacTableColumn: Decodable, Equatable {
    let id: String
    let label: String
    let sort: String?

    var isSortable: Bool { sort == "text" || sort == "integer" }
}

struct MacTableRow: Decodable, Equatable {
    let id: String
    let cells: [String]
    let destination: String?
    let disabled: Bool?

    private enum CodingKeys: String, CodingKey {
        case id, cells, destination, disabled
    }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        id = try values.decode(String.self, forKey: .id)
        cells = try values.decodeIfPresent([String].self, forKey: .cells) ?? []
        destination = try values.decodeIfPresent(String.self, forKey: .destination)
        disabled = try values.decodeIfPresent(Bool.self, forKey: .disabled)
    }

    init(id: String, cells: [String], destination: String? = nil, disabled: Bool? = nil) {
        self.id = id
        self.cells = cells
        self.destination = destination
        self.disabled = disabled
    }

    var isDisabled: Bool { disabled == true }
    var opens: Bool { destination?.isEmpty == false && !isDisabled }
}

struct MacTableOrder: Decodable, Equatable {
    let column: String
    let descending: Bool

    static let none = MacTableOrder(column: "", descending: false)

    private enum CodingKeys: String, CodingKey {
        case column, descending
    }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        column = try values.decodeIfPresent(String.self, forKey: .column) ?? ""
        descending = try values.decodeIfPresent(Bool.self, forKey: .descending) ?? false
    }

    init(column: String, descending: Bool = false) {
        self.column = column
        self.descending = descending
    }
}

/// Case-sensitive UTF-8 byte comparison, matching Go's `strings.Compare`.
func macTableCompareUTF8(_ lhs: String, _ rhs: String) -> Int {
    var a = lhs.utf8.makeIterator()
    var b = rhs.utf8.makeIterator()
    while true {
        switch (a.next(), b.next()) {
        case (.none, .none): return 0
        case (.none, .some): return -1
        case (.some, .none): return 1
        case (.some(let x), .some(let y)) where x != y: return x < y ? -1 : 1
        default: continue
        }
    }
}

struct MacTableHeaderInfo: Equatable {
    let label: String
    let accessibleLabel: String
    let accessibleHelp: String?
}

func macTableHeader(_ column: MacTableColumn, order: MacTableOrder) -> MacTableHeaderInfo {
    if order.column == column.id && column.isSortable {
        if order.descending {
            return MacTableHeaderInfo(
                label: "↓ " + column.label,
                accessibleLabel: column.label + ", sorted descending",
                accessibleHelp: "Click to sort ascending"
            )
        }
        return MacTableHeaderInfo(
            label: "↑ " + column.label,
            accessibleLabel: column.label + ", sorted ascending",
            accessibleHelp: "Click to sort descending"
        )
    }
    return MacTableHeaderInfo(
        label: column.label,
        accessibleLabel: column.label,
        accessibleHelp: column.isSortable ? "Click to sort ascending" : nil
    )
}

// MARK: - AppKit Table Views

final class MacTableHeaderCell: NSTableHeaderCell {
    var accessibleHeaderLabel: String = ""
    var accessibleHeaderHelp: String?

    override func accessibilityLabel() -> String? {
        accessibleHeaderLabel.isEmpty ? stringValue : accessibleHeaderLabel
    }

    override func accessibilityTitle() -> String? {
        accessibleHeaderLabel.isEmpty ? stringValue : accessibleHeaderLabel
    }

    override func accessibilityHelp() -> String? {
        accessibleHeaderHelp
    }
}

final class MacDataTableView: NSTableView {
    var onReturn: (() -> Void)?
    var onMoveSelection: ((Int) -> Void)?
    var canInteract: (() -> Bool)?

    override func keyDown(with event: NSEvent) {
        if canInteract?() == false { return }
        switch event.keyCode {
        case 36, 76: // Return, keypad Enter
            onReturn?()
        case 125: // Down arrow
            onMoveSelection?(1)
        case 126: // Up arrow
            onMoveSelection?(-1)
        default:
            super.keyDown(with: event)
        }
    }
}

final class MacDataTableCellView: NSTableCellView {
    static let identifier = NSUserInterfaceItemIdentifier("GofastrTableCell")
    var onPress: (() -> Bool)?
    private let label = NSTextField(labelWithString: "")

    init() {
        super.init(frame: .zero)
        identifier = Self.identifier
        label.font = .preferredFont(forTextStyle: .body)
        label.lineBreakMode = .byTruncatingTail
        label.translatesAutoresizingMaskIntoConstraints = false
        addSubview(label)
        NSLayoutConstraint.activate([
            label.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 4),
            label.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -4),
            label.centerYAnchor.constraint(equalTo: centerYAnchor),
        ])
        textField = label
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    func configure(text: String, disabled: Bool) {
        label.stringValue = text
        label.textColor = disabled ? .disabledControlTextColor : .labelColor
        setAccessibilityEnabled(!disabled)
        label.setAccessibilityLabel(text)
    }

    override func accessibilityPerformPress() -> Bool {
        onPress?() ?? false
    }
}

struct MacTableState: Equatable {
    let route: String
    let order: MacTableOrder
    let selectedRowID: String?
    let scrollOrigin: NSPoint
    let columnWidths: [String: CGFloat]
}

// MARK: - Table Controller

/// Renders `nativeui.Table` with a native `NSScrollView` + `NSTableView`,
/// local text/integer sorting, single-row selection, empty state, and
/// same-route preservation of sort order, selection, scroll position and focus.
final class MacTableController: NSObject, NSTableViewDataSource, NSTableViewDelegate {
    let view = NSView()
    let scrollView = NSScrollView()
    let tableView = MacDataTableView()
    let emptyLabel = NSTextField(wrappingLabelWithString: "")

    var canInteract: (() -> Bool)?
    var onOpenRow: ((String) -> Void)?
    var onSelectionChange: (([String]) -> Void)?

    private(set) var table: MacTable?
    private(set) var order: MacTableOrder = .none
    private(set) var displayedRows: [MacTableRow] = []
    private(set) var selectedRowID: String?
    private var currentRoute: String?
    private var updating = false

    var selectedRowIDs: [String] {
        selectedRowID.map { [$0] } ?? []
    }

    override init() {
        super.init()
        configureViews()
    }

    private func configureViews() {
        tableView.headerView = NSTableHeaderView()
        tableView.style = .plain
        tableView.rowHeight = 24
        tableView.intercellSpacing = NSSize(width: 8, height: 2)
        tableView.usesAlternatingRowBackgroundColors = true
        tableView.columnAutoresizingStyle = .noColumnAutoresizing
        tableView.allowsColumnReordering = false
        tableView.allowsColumnResizing = true
        tableView.allowsColumnSelection = false
        tableView.allowsMultipleSelection = false
        tableView.allowsEmptySelection = true
        tableView.dataSource = self
        tableView.delegate = self
        tableView.target = self
        tableView.doubleAction = #selector(doubleClicked(_:))
        tableView.canInteract = { [weak self] in self?.canInteract?() != false }
        tableView.onReturn = { [weak self] in _ = self?.activateSelectedRow() }
        tableView.onMoveSelection = { [weak self] delta in self?.moveSelection(delta: delta) }
        tableView.setAccessibilityLabel("Table")

        scrollView.documentView = tableView
        scrollView.hasVerticalScroller = true
        scrollView.hasHorizontalScroller = true
        scrollView.autohidesScrollers = true
        scrollView.drawsBackground = false
        scrollView.translatesAutoresizingMaskIntoConstraints = false

        emptyLabel.alignment = .center
        emptyLabel.font = .preferredFont(forTextStyle: .title3)
        emptyLabel.textColor = .tertiaryLabelColor
        emptyLabel.isHidden = true
        emptyLabel.translatesAutoresizingMaskIntoConstraints = false

        view.addSubview(scrollView)
        view.addSubview(emptyLabel)
        NSLayoutConstraint.activate([
            scrollView.topAnchor.constraint(equalTo: view.topAnchor),
            scrollView.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 20),
            scrollView.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -20),
            scrollView.bottomAnchor.constraint(equalTo: view.bottomAnchor),
            emptyLabel.centerXAnchor.constraint(equalTo: scrollView.centerXAnchor),
            emptyLabel.centerYAnchor.constraint(equalTo: scrollView.centerYAnchor),
            emptyLabel.widthAnchor.constraint(lessThanOrEqualTo: scrollView.widthAnchor, constant: -32),
        ])
    }

    func reset() {
        currentRoute = nil
        table = nil
        order = .none
        displayedRows = []
        selectedRowID = nil
        updating = true
        while let last = tableView.tableColumns.last {
            tableView.removeTableColumn(last)
        }
        tableView.reloadData()
        tableView.deselectAll(nil)
        scrollView.contentView.scroll(to: .zero)
        scrollView.reflectScrolledClipView(scrollView.contentView)
        emptyLabel.stringValue = ""
        emptyLabel.isHidden = true
        updating = false
    }

    func captureState() -> MacTableState? {
        guard let route = currentRoute, table != nil else { return nil }
        var widths: [String: CGFloat] = [:]
        for column in tableView.tableColumns {
            widths[column.identifier.rawValue] = column.width
        }
        return MacTableState(
            route: route,
            order: order,
            selectedRowID: selectedRowID,
            scrollOrigin: scrollView.contentView.bounds.origin,
            columnWidths: widths
        )
    }

    func show(_ nextTable: MacTable, route: String, restoredState: MacTableState? = nil) {
        let restored = restoredState?.route == route ? restoredState : nil
        let sameRoute = restored == nil && currentRoute == route && table != nil
        let savedOrigin: NSPoint? = restored?.scrollOrigin ?? (sameRoute ? scrollView.contentView.bounds.origin : nil)
        let hadFocus = sameRoute && hasFocus(in: scrollView.window)
        let previousSelected = selectedRowID

        currentRoute = route
        table = nextTable

        if let restored {
            if restored.order.column.isEmpty || nextTable.canSort(restored.order.column) {
                order = restored.order
            } else {
                order = nextTable.effectiveOrder
            }
            if let existing = restored.selectedRowID,
               let row = nextTable.row(id: existing), !row.isDisabled {
                selectedRowID = existing
            } else {
                selectedRowID = nil
            }
        } else if sameRoute {
            if order.column.isEmpty || nextTable.canSort(order.column) {
                // Keep existing local sort order.
            } else {
                order = nextTable.effectiveOrder
            }
            if let existing = selectedRowID,
               let row = nextTable.row(id: existing), !row.isDisabled {
                selectedRowID = existing
            } else {
                selectedRowID = nil
            }
        } else {
            order = nextTable.effectiveOrder
            selectedRowID = nextTable.initialSelectedID()
        }

        displayedRows = nextTable.orderedRows(for: order)
        syncColumns(for: nextTable, preserveWidths: sameRoute, restoredWidths: restored?.columnWidths)
        reloadTable(preservingScroll: savedOrigin, restoreFocus: hadFocus)
        updateEmptyState(for: nextTable)

        if sameRoute && selectedRowID != previousSelected {
            onSelectionChange?(selectedRowIDs)
        }
    }

    @discardableResult
    func sortByColumn(id columnID: String) -> Bool {
        guard canInteract?() != false, let table,
              let next = table.nextOrder(clicking: columnID, current: order) else { return false }
        let savedOrigin = scrollView.contentView.bounds.origin
        let hadFocus = hasFocus(in: scrollView.window)
        order = next
        displayedRows = table.orderedRows(for: order)
        updateColumnHeaders(for: table)
        reloadTable(preservingScroll: savedOrigin, restoreFocus: hadFocus)
        if let column = table.columns.first(where: { $0.id == columnID }) {
            let header = macTableHeader(column, order: order)
            if tableView.window != nil {
                NSAccessibility.post(element: tableView, notification: .announcementRequested,
                                     userInfo: [.announcement: header.accessibleLabel,
                                                .priority: NSAccessibilityPriorityLevel.high.rawValue])
            }
        }
        return true
    }

    @discardableResult
    func selectRow(at index: Int, userInitiated: Bool = true) -> Bool {
        if userInitiated, canInteract?() == false { return false }
        guard displayedRows.indices.contains(index), !displayedRows[index].isDisabled else { return false }
        let row = displayedRows[index]
        updating = true
        tableView.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false)
        tableView.scrollRowToVisible(index)
        updating = false
        if selectedRowID != row.id {
            selectedRowID = row.id
            onSelectionChange?(selectedRowIDs)
        }
        return true
    }

    @discardableResult
    func selectRow(id: String, userInitiated: Bool = true) -> Bool {
        guard let index = displayedRows.firstIndex(where: { $0.id == id }) else { return false }
        return selectRow(at: index, userInitiated: userInitiated)
    }

    func clearSelection(userInitiated: Bool = true) {
        if userInitiated, canInteract?() == false { return }
        updating = true
        tableView.deselectAll(nil)
        updating = false
        if selectedRowID != nil {
            selectedRowID = nil
            onSelectionChange?(selectedRowIDs)
        }
    }

    @discardableResult
    func activateSelectedRow() -> Bool {
        guard canInteract?() != false else { return false }
        let index = tableView.selectedRow
        guard displayedRows.indices.contains(index) else { return false }
        return activateRow(at: index)
    }

    @discardableResult
    func activateRow(at index: Int) -> Bool {
        guard canInteract?() != false, displayedRows.indices.contains(index) else { return false }
        let row = displayedRows[index]
        guard row.opens, let destination = row.destination else { return false }
        if selectedRowID != row.id {
            selectedRowID = row.id
            restoreSelection()
            onSelectionChange?(selectedRowIDs)
        }
        onOpenRow?(destination)
        return true
    }

    private func moveSelection(delta: Int) {
        guard canInteract?() != false, !displayedRows.isEmpty else { return }
        let current = tableView.selectedRow
        let candidates: [Int]
        if delta > 0 {
            let start = current >= 0 ? current + 1 : 0
            candidates = start < displayedRows.count ? Array(start..<displayedRows.count) : []
        } else {
            let end = current >= 0 ? current : displayedRows.count
            candidates = end > 0 ? Array((0..<end).reversed()) : []
        }
        guard let target = candidates.first(where: { !displayedRows[$0].isDisabled }) else { return }
        selectRow(at: target, userInitiated: true)
    }

    private func syncColumns(for table: MacTable, preserveWidths: Bool, restoredWidths: [String: CGFloat]? = nil) {
        let existingIDs = tableView.tableColumns.map(\.identifier.rawValue)
        let nextIDs = table.columns.map(\.id)
        if existingIDs != nextIDs || !preserveWidths {
            while let last = tableView.tableColumns.last {
                tableView.removeTableColumn(last)
            }
            for (index, column) in table.columns.enumerated() {
                let tc = NSTableColumn(identifier: NSUserInterfaceItemIdentifier(column.id))
                tc.minWidth = 80
                tc.maxWidth = 600
                tc.width = restoredWidths?[column.id] ?? preferredWidth(for: column, at: index, rows: table.rows)
                tc.resizingMask = .userResizingMask
                tableView.addTableColumn(tc)
            }
        }
        updateColumnHeaders(for: table)
    }

    private func preferredWidth(for column: MacTableColumn, at index: Int, rows: [MacTableRow]) -> CGFloat {
        let font = NSFont.preferredFont(forTextStyle: .body)
        let headerFont = NSFont.systemFont(ofSize: NSFont.smallSystemFontSize, weight: .medium)
        var width = ceil(("↓ " + column.label as NSString).size(withAttributes: [.font: headerFont]).width) + 24
        for row in rows.prefix(64) where index < row.cells.count {
            let cellWidth = ceil((row.cells[index] as NSString).size(withAttributes: [.font: font]).width) + 20
            if cellWidth > width { width = cellWidth }
        }
        return min(max(width, 100), 260)
    }

    private func updateColumnHeaders(for table: MacTable) {
        for (index, column) in table.columns.enumerated() where index < tableView.tableColumns.count {
            let tc = tableView.tableColumns[index]
            let info = macTableHeader(column, order: order)
            let cell: MacTableHeaderCell
            if let existing = tc.headerCell as? MacTableHeaderCell {
                cell = existing
            } else {
                cell = MacTableHeaderCell(textCell: info.label)
                tc.headerCell = cell
            }
            tc.title = info.label
            cell.stringValue = info.label
            cell.accessibleHeaderLabel = info.accessibleLabel
            cell.accessibleHeaderHelp = info.accessibleHelp
            cell.setAccessibilityLabel(info.accessibleLabel)
            cell.setAccessibilityHelp(info.accessibleHelp)
            tc.headerToolTip = info.accessibleHelp
        }
        tableView.headerView?.needsDisplay = true
    }

    private func reloadTable(preservingScroll origin: NSPoint?, restoreFocus: Bool) {
        updating = true
        tableView.reloadData()
        restoreSelection()
        tableView.tile()
        scrollView.layoutSubtreeIfNeeded()
        if let origin {
            let clipSize = scrollView.contentView.bounds.size
            let docSize = tableView.frame.size
            let maxX = max(0, docSize.width - clipSize.width)
            let maxY = max(0, docSize.height - clipSize.height)
            let clamped = NSPoint(x: min(max(0, origin.x), maxX), y: min(max(0, origin.y), maxY))
            scrollView.contentView.scroll(to: clamped)
            scrollView.reflectScrolledClipView(scrollView.contentView)
        } else {
            scrollView.contentView.scroll(to: .zero)
            scrollView.reflectScrolledClipView(scrollView.contentView)
        }
        updating = false
        if restoreFocus, let window = scrollView.window, !tableView.isHiddenOrHasHiddenAncestor,
           !hasFocus(in: window) {
            window.makeFirstResponder(tableView)
        }
    }

    private func restoreSelection() {
        updating = true
        if let selectedRowID,
           let index = displayedRows.firstIndex(where: { $0.id == selectedRowID && !$0.isDisabled }) {
            tableView.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false)
        } else {
            selectedRowID = nil
            tableView.deselectAll(nil)
        }
        updating = false
    }

    private func updateEmptyState(for table: MacTable) {
        if displayedRows.isEmpty {
            emptyLabel.stringValue = table.emptyMessage
            emptyLabel.isHidden = false
        } else {
            emptyLabel.stringValue = ""
            emptyLabel.isHidden = true
        }
    }

    private func hasFocus(in window: NSWindow?) -> Bool {
        guard let responder = window?.firstResponder as? NSView else { return false }
        return responder === tableView || responder.isDescendant(of: scrollView)
    }

    // MARK: NSTableViewDataSource & NSTableViewDelegate

    func numberOfRows(in tableView: NSTableView) -> Int {
        displayedRows.count
    }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        guard let table, let tableColumn, displayedRows.indices.contains(row),
              let colIndex = table.columns.firstIndex(where: { $0.id == tableColumn.identifier.rawValue }) else {
            return nil
        }
        let cell = (tableView.makeView(withIdentifier: MacDataTableCellView.identifier, owner: self) as? MacDataTableCellView)
            ?? MacDataTableCellView()
        let item = displayedRows[row]
        let text = colIndex < item.cells.count ? item.cells[colIndex] : ""
        cell.configure(text: text, disabled: item.isDisabled)
        let rowID = item.id
        cell.onPress = { [weak self] in
            guard let self, let currentIndex = self.displayedRows.firstIndex(where: { $0.id == rowID }) else {
                return false
            }
            return self.activateRow(at: currentIndex)
        }
        return cell
    }

    func tableView(_ tableView: NSTableView, shouldSelectRow row: Int) -> Bool {
        guard canInteract?() != false, displayedRows.indices.contains(row) else { return false }
        return !displayedRows[row].isDisabled
    }

    func tableView(_ tableView: NSTableView, selectionIndexesForProposedSelection proposed: IndexSet) -> IndexSet {
        guard canInteract?() != false else { return tableView.selectedRowIndexes }
        if proposed.isEmpty { return IndexSet() }
        let allowed = proposed.filter { displayedRows.indices.contains($0) && !displayedRows[$0].isDisabled }
        if let first = allowed.first {
            return IndexSet(integer: first)
        }
        // Refusing a disabled row keeps the prior valid selection intact.
        return tableView.selectedRowIndexes
    }

    func tableViewSelectionDidChange(_ notification: Notification) {
        guard !updating else { return }
        guard canInteract?() != false else {
            restoreSelection()
            return
        }
        let rowIndex = tableView.selectedRow
        let nextID: String?
        if displayedRows.indices.contains(rowIndex), !displayedRows[rowIndex].isDisabled {
            nextID = displayedRows[rowIndex].id
        } else {
            nextID = nil
        }
        if selectedRowID != nextID {
            selectedRowID = nextID
            onSelectionChange?(selectedRowIDs)
        }
    }

    func tableView(_ tableView: NSTableView, didClick tableColumn: NSTableColumn) {
        sortByColumn(id: tableColumn.identifier.rawValue)
    }

    @objc private func doubleClicked(_ sender: Any?) {
        guard canInteract?() != false else { return }
        let rowIndex = tableView.clickedRow
        guard displayedRows.indices.contains(rowIndex) else { return }
        activateRow(at: rowIndex)
    }
}
