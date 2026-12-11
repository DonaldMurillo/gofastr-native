import AppKit

// MARK: - Wire & Metrics

struct MacGridLayout: Decodable, Equatable {
    let columns: Int

    var clampedColumns: Int {
        min(MacGridMetrics.maxColumns, max(MacGridMetrics.minColumns, columns))
    }
}

enum MacGridMetrics {
    static let maxTiles = 128
    static let minColumns = 1
    static let maxColumns = 6
    static let minTileWidth: CGFloat = 144
    static let tileHeight: CGFloat = 88
    static let tileHeightWithActions: CGFloat = 116
    static let spacing: CGFloat = 10
    static let horizontalInset: CGFloat = 20
    static let verticalInset: CGFloat = 6
}

enum MacGridDirection: Equatable {
    case left
    case right
    case up
    case down
    case first
    case last
}

// MARK: - Pure Grid Decisions

/// Clamps the requested column count (1–6) to what fits in the available width.
func macGridColumns(
    availableWidth: CGFloat,
    requestedColumns: Int,
    minTileWidth: CGFloat = MacGridMetrics.minTileWidth,
    spacing: CGFloat = MacGridMetrics.spacing
) -> Int {
    let clampedMax = min(MacGridMetrics.maxColumns, max(MacGridMetrics.minColumns, requestedColumns))
    guard availableWidth > 0 else { return 1 }
    let fit = Int(floor((availableWidth + spacing) / (minTileWidth + spacing)))
    return min(clampedMax, max(1, fit))
}

/// Computes an equal-width tile frame in row-major order inside a flipped coordinate space.
func macGridTileFrame(
    index: Int,
    columns: Int,
    availableWidth: CGFloat,
    tileHeight: CGFloat,
    spacing: CGFloat = MacGridMetrics.spacing,
    horizontalInset: CGFloat = MacGridMetrics.horizontalInset,
    verticalInset: CGFloat = MacGridMetrics.verticalInset
) -> NSRect {
    let safeColumns = max(1, columns)
    let row = index / safeColumns
    let col = index % safeColumns
    let usable = max(0, availableWidth - CGFloat(safeColumns - 1) * spacing)
    let tileWidth = max(1, floor(usable / CGFloat(safeColumns)))
    let x = horizontalInset + CGFloat(col) * (tileWidth + spacing)
    let y = verticalInset + CGFloat(row) * (tileHeight + spacing)
    return NSRect(x: x, y: y, width: tileWidth, height: tileHeight)
}

/// Stable identity for a grid tile.
func macGridTileID(_ row: MacRow, index: Int) -> String {
    if let id = row.id, !id.isEmpty { return id }
    if let key = macRowKey(row) { return key }
    return "tile-\(index)"
}

/// Keeps only IDs that still exist in rows and remain enabled, ordered by row appearance.
func macGridPruneSelection(_ ids: [String], in rows: [MacRow], maximum: Int) -> [String] {
    let limit = maximum > 0 ? maximum : 200
    let wanted = Set(ids)
    var kept: [String] = []
    var seen: Set<String> = []
    for row in rows {
        guard row.disabled != true, let id = row.id, !id.isEmpty,
              wanted.contains(id), seen.insert(id).inserted else { continue }
        kept.append(id)
        if kept.count >= limit { break }
    }
    return kept
}

/// Moves focus across a row-major grid, skipping disabled tiles.
/// Horizontal arrows stay within the current row; vertical arrows stay in the
/// current column; Home and End jump to the first and last enabled tiles.
func macGridMoveFocus(rows: [MacRow], columns: Int, from index: Int?, direction: MacGridDirection) -> Int? {
    guard !rows.isEmpty else { return nil }
    let safeColumns = max(1, columns)
    let current = index ?? 0
    let start: Int
    let end: Int
    let step: Int
    switch direction {
    case .left:
        guard index != nil else { return rows.firstIndex { $0.disabled != true } }
        start = current - 1
        end = (current / safeColumns) * safeColumns - 1
        step = -1
    case .right:
        guard index != nil else { return rows.firstIndex { $0.disabled != true } }
        start = current + 1
        end = min(rows.count, (current / safeColumns + 1) * safeColumns)
        step = 1
    case .up:
        guard index != nil else { return rows.firstIndex { $0.disabled != true } }
        start = current - safeColumns
        end = -1
        step = -safeColumns
    case .down:
        guard index != nil else { return rows.firstIndex { $0.disabled != true } }
        start = current + safeColumns
        end = rows.count
        step = safeColumns
    case .first:
        start = 0
        end = rows.count
        step = 1
    case .last:
        start = rows.count - 1
        end = -1
        step = -1
    }
    var at = start
    while at >= 0 && at < rows.count && ((step > 0 && at < end) || (step < 0 && at > end)) {
        if rows[at].disabled != true { return at }
        at += step
    }
    return nil
}

/// Accessible label and description for one grid tile.
func macGridTileAccessibility(_ row: MacRow, selectable: Bool, selected: Bool) -> (label: String, help: String) {
    var parts: [String] = [row.title]
    if let subtitle = row.subtitle, !subtitle.isEmpty { parts.append(subtitle) }
    if let metadata = row.metadata, !metadata.isEmpty { parts.append(metadata) }
    if row.disabled == true {
        parts.append("Unavailable")
    } else if selected {
        parts.append("Selected")
    }
    let label = parts.joined(separator: ", ")
    let help: String
    if row.disabled == true {
        help = "Unavailable"
    } else if selectable && row.opens {
        help = "Press Space to select, Return to open."
    } else if selectable {
        help = "Press Space to select."
    } else if row.opens {
        help = "Press Return to open."
    } else {
        help = ""
    }
    return (label, help)
}

// MARK: - Flipped Grid Document View

private final class MacGridDocumentView: NSView {
    override var isFlipped: Bool { true }
}

// MARK: - Grid Tile View

final class MacGridTileView: NSView {
    let tileID: String
    private(set) var row: MacRow
    private(set) var isSelectable = false
    private(set) var isSelected = false
    private(set) var isTileFocused = false

    var canInteract: (() -> Bool)?
    var onFocus: (() -> Void)?
    var onToggleSelect: (() -> Void)?
    var onActivate: (() -> Void)?
    var onMove: ((MacGridDirection) -> Void)?
    var onAction: ((String) -> Void)?

    private let iconView = NSImageView()
    private let titleLabel = NSTextField(labelWithString: "")
    private let badgeLabel = NSTextField(labelWithString: "")
    private let checkView = NSImageView()
    private let subtitleLabel = NSTextField(wrappingLabelWithString: "")
    private let actionBar = NSStackView()
    private var actionButtons: [NSButton] = []

    init(tileID: String, row: MacRow) {
        self.tileID = tileID
        self.row = row
        super.init(frame: .zero)
        wantsLayer = true
        layer?.cornerRadius = 8
        layer?.borderWidth = 1

        iconView.symbolConfiguration = .init(textStyle: .body, scale: .medium)
        iconView.contentTintColor = .secondaryLabelColor
        iconView.setContentHuggingPriority(.required, for: .horizontal)
        iconView.setAccessibilityElement(false)
        iconView.cell?.setAccessibilityElement(false)

        titleLabel.font = NSFont.systemFont(ofSize: NSFont.preferredFont(forTextStyle: .body).pointSize, weight: .semibold)
        titleLabel.lineBreakMode = .byTruncatingTail
        titleLabel.maximumNumberOfLines = 1
        titleLabel.setContentHuggingPriority(.defaultLow, for: .horizontal)
        titleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        titleLabel.setAccessibilityElement(false)

        badgeLabel.font = .preferredFont(forTextStyle: .caption1)
        badgeLabel.textColor = .secondaryLabelColor
        badgeLabel.lineBreakMode = .byTruncatingTail
        badgeLabel.setContentHuggingPriority(.required, for: .horizontal)
        badgeLabel.setContentCompressionResistancePriority(.required, for: .horizontal)
        badgeLabel.setAccessibilityElement(false)

        checkView.symbolConfiguration = .init(textStyle: .body, scale: .medium)
        checkView.setContentHuggingPriority(.required, for: .horizontal)
        checkView.setAccessibilityElement(false)
        checkView.cell?.setAccessibilityElement(false)

        subtitleLabel.font = .preferredFont(forTextStyle: .subheadline)
        subtitleLabel.textColor = .secondaryLabelColor
        subtitleLabel.lineBreakMode = .byWordWrapping
        subtitleLabel.maximumNumberOfLines = 2
        subtitleLabel.cell?.truncatesLastVisibleLine = true
        subtitleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        subtitleLabel.setAccessibilityElement(false)

        let topRow = NSStackView(views: [iconView, titleLabel, badgeLabel, checkView])
        topRow.orientation = .horizontal
        topRow.alignment = .centerY
        topRow.spacing = 6
        topRow.setAccessibilityElement(false)

        actionBar.orientation = .horizontal
        actionBar.alignment = .centerY
        actionBar.spacing = 6
        actionBar.isHidden = true

        let content = NSStackView(views: [topRow, subtitleLabel, actionBar])
        content.orientation = .vertical
        content.alignment = .leading
        content.spacing = 4
        content.translatesAutoresizingMaskIntoConstraints = false
        addSubview(content)
        NSLayoutConstraint.activate([
            content.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 10),
            content.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -10),
            content.topAnchor.constraint(equalTo: topAnchor, constant: 9),
            content.bottomAnchor.constraint(lessThanOrEqualTo: bottomAnchor, constant: -9),
            topRow.widthAnchor.constraint(equalTo: content.widthAnchor),
            subtitleLabel.widthAnchor.constraint(equalTo: content.widthAnchor),
        ])

        setAccessibilityElement(true)
        configure(row: row, selectable: false, selected: false, focused: false)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    var isDisabled: Bool { row.disabled == true }

    var titleText: String { titleLabel.stringValue }
    var subtitleText: String { subtitleLabel.stringValue }
    var badgeText: String { badgeLabel.stringValue }
    var inlineActionButtons: [NSButton] { actionButtons }

    func configure(row: MacRow, selectable: Bool, selected: Bool, focused: Bool) {
        self.row = row
        isSelectable = selectable
        isSelected = selected && !isDisabled
        isTileFocused = focused && !isDisabled

        titleLabel.stringValue = row.title
        subtitleLabel.stringValue = row.subtitle ?? ""
        subtitleLabel.isHidden = subtitleLabel.stringValue.isEmpty
        badgeLabel.stringValue = row.metadata ?? ""
        badgeLabel.isHidden = badgeLabel.stringValue.isEmpty

        if let symbol = macSymbol(row.icon),
           let image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil) {
            iconView.image = image
            iconView.isHidden = false
        } else {
            iconView.image = nil
            iconView.isHidden = true
        }

        if selectable {
            let symbolName = isSelected ? "checkmark.circle.fill" : "circle"
            checkView.image = NSImage(systemSymbolName: symbolName, accessibilityDescription: nil)
            checkView.contentTintColor = isDisabled ? .disabledControlTextColor : (isSelected ? .controlAccentColor : .tertiaryLabelColor)
            checkView.isHidden = false
        } else {
            checkView.image = nil
            checkView.isHidden = true
        }

        rebuildActionButtons(row.rowActions)
        updateAppearance()
        updateAccessibility()
    }

    func setFocused(_ focused: Bool) {
        isTileFocused = focused && !isDisabled
        updateAppearance()
    }

    func setSelected(_ selected: Bool) {
        isSelected = selected && !isDisabled
        if isSelectable {
            let symbolName = isSelected ? "checkmark.circle.fill" : "circle"
            checkView.image = NSImage(systemSymbolName: symbolName, accessibilityDescription: nil)
            checkView.contentTintColor = isDisabled ? .disabledControlTextColor : (isSelected ? .controlAccentColor : .tertiaryLabelColor)
        }
        updateAppearance()
        updateAccessibility()
    }

    private func rebuildActionButtons(_ actions: [MacRowAction]) {
        for view in actionBar.arrangedSubviews { view.removeFromSuperview() }
        actionButtons = []
        guard !actions.isEmpty else {
            actionBar.isHidden = true
            return
        }
        actionBar.isHidden = false
        for action in actions {
            let button = NSButton(title: action.label, target: self, action: #selector(actionButtonClicked(_:)))
            button.identifier = NSUserInterfaceItemIdentifier(action.id)
            button.bezelStyle = .rounded
            button.controlSize = .small
            button.isEnabled = !isDisabled
            if action.role == "destructive" {
                button.contentTintColor = .systemRed
            }
            button.setAccessibilityLabel("\(action.label), \(row.title)")
            actionBar.addArrangedSubview(button)
            actionButtons.append(button)
        }
    }

    @objc private func actionButtonClicked(_ sender: NSButton) {
        guard !isDisabled, canInteract?() != false, let id = sender.identifier?.rawValue else { return }
        onAction?(id)
    }

    private func updateAppearance() {
        titleLabel.textColor = isDisabled ? .disabledControlTextColor : .labelColor
        subtitleLabel.textColor = isDisabled ? .disabledControlTextColor : .secondaryLabelColor
        badgeLabel.textColor = isDisabled ? .disabledControlTextColor : .secondaryLabelColor
        alphaValue = isDisabled ? 0.65 : 1.0

        let background: NSColor
        let border: NSColor
        let borderWidth: CGFloat
        if isSelected {
            background = NSColor.controlAccentColor.withAlphaComponent(0.14)
            border = NSColor.controlAccentColor
            borderWidth = isTileFocused ? 2 : 1.5
        } else if isTileFocused {
            background = NSColor.controlBackgroundColor
            border = NSColor.keyboardFocusIndicatorColor
            borderWidth = 2
        } else {
            background = NSColor.controlBackgroundColor
            border = NSColor.separatorColor
            borderWidth = 1
        }
        layer?.backgroundColor = background.cgColor
        layer?.borderColor = border.cgColor
        layer?.borderWidth = borderWidth
    }

    private func updateAccessibility() {
        let access = macGridTileAccessibility(row, selectable: isSelectable, selected: isSelected)
        setAccessibilityRole(isSelectable ? .checkBox : .button)
        setAccessibilityLabel(access.label)
        setAccessibilityHelp(access.help)
        setAccessibilityEnabled(!isDisabled)
        setAccessibilityValue(isSelectable ? NSNumber(value: isSelected ? 1 : 0) : nil)
        setAccessibilityChildren(actionButtons.isEmpty ? [] : actionButtons)
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        updateAppearance()
    }

    override var acceptsFirstResponder: Bool {
        !isDisabled && canInteract?() != false
    }

    override func becomeFirstResponder() -> Bool {
        guard acceptsFirstResponder else { return false }
        isTileFocused = true
        updateAppearance()
        onFocus?()
        scrollToVisible(bounds)
        return true
    }

    override func resignFirstResponder() -> Bool {
        isTileFocused = false
        updateAppearance()
        return true
    }

    override func mouseDown(with event: NSEvent) {
        guard !isDisabled, canInteract?() != false else { return }
        window?.makeFirstResponder(self)
        onFocus?()
        if event.clickCount >= 2 && row.opens {
            onActivate?()
        } else if isSelectable {
            onToggleSelect?()
        } else if row.opens {
            onActivate?()
        }
    }

    override func keyDown(with event: NSEvent) {
        guard canInteract?() != false else { return }
        switch event.keyCode {
        case 123: onMove?(.left)
        case 124: onMove?(.right)
        case 126: onMove?(.up)
        case 125: onMove?(.down)
        case 115: onMove?(.first)
        case 119: onMove?(.last)
        case 36, 76:
            if !isDisabled && row.opens { onActivate?() }
        case 49:
            guard !isDisabled else { return }
            if isSelectable {
                onToggleSelect?()
            } else if row.opens {
                onActivate?()
            }
        default:
            super.keyDown(with: event)
        }
    }

    override func accessibilityPerformPress() -> Bool {
        guard !isDisabled, canInteract?() != false else { return false }
        onFocus?()
        if isSelectable {
            onToggleSelect?()
            return true
        }
        guard row.opens else { return false }
        onActivate?()
        return true
    }
}

// MARK: - Grid Container View

/// Scrollable responsive tile grid supporting up to 128 tiles in row-major order.
final class MacGridView: NSView, NSMenuDelegate {
    var canInteract: (() -> Bool)?
    var onOpen: ((MacRow) -> Void)?
    var onSelectionChange: (([MacRow]) -> Void)?
    var onRowAction: ((MacRow, MacRowAction) -> Void)?

    private let scrollView = NSScrollView()
    private let documentView = MacGridDocumentView()
    private var rows: [MacRow] = []
    private var tileIDs: [String] = []
    private var tilesByID: [String: MacGridTileView] = [:]
    private(set) var tiles: [MacGridTileView] = []
    private var selectionSpec: MacListSelection?
    private var requestedColumns = 1
    private(set) var currentColumns = 1
    private(set) var selectedIDs: [String] = []
    private(set) var focusedTileID: String?

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        scrollView.documentView = documentView
        scrollView.hasVerticalScroller = true
        scrollView.autohidesScrollers = true
        scrollView.drawsBackground = false
        scrollView.translatesAutoresizingMaskIntoConstraints = false
        scrollView.contentView.postsFrameChangedNotifications = true
        addSubview(scrollView)
        NSLayoutConstraint.activate([
            scrollView.leadingAnchor.constraint(equalTo: leadingAnchor),
            scrollView.trailingAnchor.constraint(equalTo: trailingAnchor),
            scrollView.topAnchor.constraint(equalTo: topAnchor),
            scrollView.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        NotificationCenter.default.addObserver(
            self,
            selector: #selector(contentFrameChanged(_:)),
            name: NSView.frameDidChangeNotification,
            object: scrollView.contentView
        )
        setAccessibilityRole(.group)
        setAccessibilityLabel("Grid")
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    deinit {
        NotificationCenter.default.removeObserver(self)
    }

    var selectedRows: [MacRow] {
        let chosen = Set(selectedIDs)
        return rows.filter { row in
            guard row.disabled != true, let id = row.id, !id.isEmpty else { return false }
            return chosen.contains(id)
        }
    }

    func tile(id: String) -> MacGridTileView? {
        tilesByID[id]
    }

    func clear() {
        for tile in tiles { tile.removeFromSuperview() }
        tiles = []
        tilesByID = [:]
        rows = []
        tileIDs = []
        selectedIDs = []
        focusedTileID = nil
        selectionSpec = nil
        requestedColumns = 1
        currentColumns = 1
        documentView.frame = .zero
    }

    func configure(list: MacList, grid: MacGridLayout, keepState: Bool) {
        let hadWindowFocus: Bool = {
            guard let responder = window?.firstResponder as? NSView else { return false }
            return responder.isDescendant(of: self)
        }()

        requestedColumns = grid.clampedColumns
        selectionSpec = list.selection
        rows = Array(list.rows.prefix(MacGridMetrics.maxTiles))
        tileIDs = rows.enumerated().map { macGridTileID($0.element, index: $0.offset) }

        let maximum = (list.selection?.maximum ?? 0) > 0 ? list.selection!.maximum! : 200
        let candidateSelection = keepState ? selectedIDs : (list.selection?.selected ?? [])
        selectedIDs = macGridPruneSelection(candidateSelection, in: rows, maximum: maximum)

        // Restore focus by stable tile ID if the tile still exists and is enabled.
        let preservedFocus: String?
        if keepState, let existing = focusedTileID,
           let idx = tileIDs.firstIndex(of: existing), rows[idx].disabled != true {
            preservedFocus = existing
        } else if let firstSelected = selectedIDs.first,
                  let idx = tileIDs.firstIndex(of: firstSelected), rows[idx].disabled != true {
            preservedFocus = firstSelected
        } else if let firstEnabled = rows.firstIndex(where: { $0.disabled != true }) {
            preservedFocus = tileIDs[firstEnabled]
        } else {
            preservedFocus = nil
        }
        focusedTileID = preservedFocus

        let selectable = selectionSpec != nil
        let selectedSet = Set(selectedIDs)
        var nextByID: [String: MacGridTileView] = [:]
        var nextTiles: [MacGridTileView] = []
        nextTiles.reserveCapacity(rows.count)

        for (index, row) in rows.enumerated() {
            let id = tileIDs[index]
            let tile = tilesByID.removeValue(forKey: id) ?? makeTile(tileID: id, row: row)
            tile.configure(
                row: row,
                selectable: selectable,
                selected: selectedSet.contains(id),
                focused: id == focusedTileID
            )
            if tile.superview !== documentView {
                documentView.addSubview(tile)
            }
            nextByID[id] = tile
            nextTiles.append(tile)
        }
        for stale in tilesByID.values {
            stale.removeFromSuperview()
        }
        tilesByID = nextByID
        tiles = nextTiles
        documentView.subviews = tiles

        reflow()

        if hadWindowFocus, let id = focusedTileID, let tile = tilesByID[id],
           window?.firstResponder !== tile {
            window?.makeFirstResponder(tile)
            documentView.scrollToVisible(tile.frame)
        }
    }

    private func makeTile(tileID: String, row: MacRow) -> MacGridTileView {
        let tile = MacGridTileView(tileID: tileID, row: row)
        tile.canInteract = { [weak self] in self?.canInteract?() != false }
        tile.onFocus = { [weak self] in self?.recordFocus(tileID) }
        tile.onToggleSelect = { [weak self] in _ = self?.toggleSelection(tileID: tileID) }
        tile.onActivate = { [weak self] in _ = self?.activateTile(id: tileID) }
        tile.onMove = { [weak self] direction in _ = self?.moveFocus(direction) }
        tile.onAction = { [weak self] actionID in _ = self?.triggerRowAction(tileID: tileID, actionID: actionID) }
        let menu = NSMenu()
        menu.delegate = self
        tile.menu = menu
        return tile
    }

    /// Highlights/focuses the tile matching route without firing selection callbacks.
    func select(route: String?) {
        guard let route, let index = rows.firstIndex(where: { $0.destination == route && $0.disabled != true }) else {
            if selectionSpec == nil {
                selectedIDs = []
                for tile in tiles { tile.setSelected(false) }
            }
            return
        }
        let id = tileIDs[index]
        recordFocus(id)
        if selectionSpec != nil, let rowID = rows[index].id, !rowID.isEmpty {
            selectedIDs = [rowID]
            for tile in tiles { tile.setSelected(tile.tileID == rowID) }
        }
        if let tile = tilesByID[id] {
            documentView.scrollToVisible(tile.frame)
        }
    }

    func focusTile(id: String) -> Bool {
        guard canInteract?() != false,
              let index = tileIDs.firstIndex(of: id),
              rows[index].disabled != true,
              let tile = tilesByID[id] else { return false }
        recordFocus(id)
        if let window, window.firstResponder !== tile {
            window.makeFirstResponder(tile)
        }
        documentView.scrollToVisible(tile.frame)
        return true
    }

    @discardableResult
    func moveFocus(_ direction: MacGridDirection) -> String? {
        guard canInteract?() != false else { return nil }
        let currentIndex = focusedTileID.flatMap { tileIDs.firstIndex(of: $0) }
        guard let nextIndex = macGridMoveFocus(rows: rows, columns: currentColumns, from: currentIndex, direction: direction) else {
            return nil
        }
        let nextID = tileIDs[nextIndex]
        _ = focusTile(id: nextID)
        return nextID
    }

    @discardableResult
    func toggleSelection(tileID: String) -> Bool {
        guard canInteract?() != false,
              let selection = selectionSpec,
              let index = tileIDs.firstIndex(of: tileID),
              rows[index].disabled != true,
              let rowID = rows[index].id, !rowID.isEmpty else { return false }
        recordFocus(tileID)
        let maximum = (selection.maximum ?? 0) > 0 ? selection.maximum! : 200
        if maximum == 1 {
            selectedIDs = selectedIDs == [rowID] ? [] : [rowID]
        } else if let existing = selectedIDs.firstIndex(of: rowID) {
            selectedIDs.remove(at: existing)
        } else {
            if selectedIDs.count >= maximum {
                NSSound.beep()
                NSAccessibility.post(
                    element: self,
                    notification: .announcementRequested,
                    userInfo: [
                        .announcement: "You can select up to \(maximum) items.",
                        .priority: NSAccessibilityPriorityLevel.high.rawValue,
                    ]
                )
                return false
            }
            let nextSet = Set(selectedIDs + [rowID])
            selectedIDs = rows.compactMap { row in
                guard row.disabled != true, let id = row.id, nextSet.contains(id) else { return nil }
                return id
            }
        }
        let selectedSet = Set(selectedIDs)
        for tile in tiles { tile.setSelected(selectedSet.contains(tile.tileID)) }
        onSelectionChange?(selectedRows)
        return true
    }

    @discardableResult
    func activateTile(id: String) -> Bool {
        guard canInteract?() != false,
              let index = tileIDs.firstIndex(of: id),
              rows[index].opens else { return false }
        recordFocus(id)
        onOpen?(rows[index])
        return true
    }

    @discardableResult
    func triggerRowAction(tileID: String, actionID: String) -> Bool {
        guard canInteract?() != false,
              let index = tileIDs.firstIndex(of: tileID),
              rows[index].disabled != true,
              let action = rows[index].rowActions.first(where: { $0.id == actionID }) else { return false }
        recordFocus(tileID)
        onRowAction?(rows[index], action)
        return true
    }

    private func recordFocus(_ id: String) {
        focusedTileID = id
        for tile in tiles {
            tile.setFocused(tile.tileID == id)
        }
    }

    // MARK: Layout & Reflow

    override func layout() {
        super.layout()
        reflow()
    }

    @objc private func contentFrameChanged(_ notification: Notification) {
        reflow()
    }

    func reflow() {
        let viewportWidth = scrollView.contentView.bounds.width > 0 ? scrollView.contentView.bounds.width : bounds.width
        let availableWidth = max(0, viewportWidth - MacGridMetrics.horizontalInset * 2)
        let columns = macGridColumns(availableWidth: availableWidth, requestedColumns: requestedColumns)
        currentColumns = columns

        let hasAnyActions = rows.contains { !$0.rowActions.isEmpty }
        let tileHeight = hasAnyActions ? MacGridMetrics.tileHeightWithActions : MacGridMetrics.tileHeight

        for (index, tile) in tiles.enumerated() {
            tile.frame = macGridTileFrame(
                index: index,
                columns: columns,
                availableWidth: availableWidth,
                tileHeight: tileHeight
            )
        }
        let rowCount = rows.isEmpty ? 0 : (rows.count + columns - 1) / columns
        let totalHeight = rowCount == 0
            ? 0
            : MacGridMetrics.verticalInset * 2
                + CGFloat(rowCount) * tileHeight
                + CGFloat(max(0, rowCount - 1)) * MacGridMetrics.spacing
        documentView.frame = NSRect(x: 0, y: 0, width: max(viewportWidth, 1), height: totalHeight)
    }

    // MARK: Context Menu

    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        guard canInteract?() != false else { return }
        let tile = tiles.first { $0.menu === menu }
        guard let tile, let index = tileIDs.firstIndex(of: tile.tileID),
              rows[index].disabled != true else { return }
        let row = rows[index]
        let id = tile.tileID
        if row.opens {
            let openItem = menu.addItem(withTitle: "Open", action: #selector(menuOpen(_:)), keyEquivalent: "")
            openItem.representedObject = id
            if !row.rowActions.isEmpty { menu.addItem(.separator()) }
        }
        for action in row.rowActions {
            let item = menu.addItem(withTitle: action.label, action: #selector(menuAction(_:)), keyEquivalent: "")
            item.representedObject = [id, action.id]
            if action.role == "destructive" {
                item.attributedTitle = NSAttributedString(string: action.label, attributes: [.foregroundColor: NSColor.systemRed])
            }
        }
        for item in menu.items { item.target = self }
    }

    @objc private func menuOpen(_ sender: NSMenuItem) {
        guard let id = sender.representedObject as? String else { return }
        _ = activateTile(id: id)
    }

    @objc private func menuAction(_ sender: NSMenuItem) {
        guard let pair = sender.representedObject as? [String], pair.count == 2 else { return }
        _ = triggerRowAction(tileID: pair[0], actionID: pair[1])
    }
}
