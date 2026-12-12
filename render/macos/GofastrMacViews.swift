import AppKit

// MARK: - Sidebar

/// The app's tabs as a source list.
final class MacSidebarController: NSViewController, NSTableViewDataSource, NSTableViewDelegate {
    var onSelect: ((MacTab) -> Void)?
    private var tabs: [MacTab] = []
    private let table = NSTableView()
    private var updating = false

    override func loadView() {
        let column = NSTableColumn(identifier: NSUserInterfaceItemIdentifier("tab"))
        table.addTableColumn(column)
        table.headerView = nil
        table.style = .sourceList
        table.rowSizeStyle = .default
        table.dataSource = self
        table.delegate = self
        table.setAccessibilityLabel("Sidebar")
        let scroll = NSScrollView()
        scroll.documentView = table
        scroll.drawsBackground = false
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        view = scroll
    }

    func show(_ tabs: [MacTab]) {
        self.tabs = tabs
        updating = true
        table.reloadData()
        updating = false
    }

    func select(_ id: String?) {
        guard let index = tabs.firstIndex(where: { $0.id == id }), table.selectedRow != index else { return }
        updating = true
        table.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false)
        updating = false
    }

    func numberOfRows(in tableView: NSTableView) -> Int { tabs.count }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        let cell = NSTableCellView()
        let tab = tabs[row]
        let image = NSImageView(image: NSImage(systemSymbolName: macSymbol(tab.icon) ?? "circle", accessibilityDescription: nil) ?? NSImage())
        image.setAccessibilityElement(false)
        image.cell?.setAccessibilityElement(false)
        let label = NSTextField(labelWithString: tab.label)
        label.lineBreakMode = .byTruncatingTail
        let stack = NSStackView(views: [image, label])
        stack.spacing = 6
        stack.translatesAutoresizingMaskIntoConstraints = false
        cell.addSubview(stack)
        cell.textField = label
        NSLayoutConstraint.activate([
            stack.leadingAnchor.constraint(equalTo: cell.leadingAnchor, constant: 2),
            stack.trailingAnchor.constraint(lessThanOrEqualTo: cell.trailingAnchor),
            stack.centerYAnchor.constraint(equalTo: cell.centerYAnchor),
        ])
        return cell
    }

    func tableViewSelectionDidChange(_ notification: Notification) {
        guard !updating, tabs.indices.contains(table.selectedRow) else { return }
        onSelect?(tabs[table.selectedRow])
    }
}

// MARK: - Panes

/// One column's screen: a list, text or a form, under an optional heading.
final class MacPaneController: NSViewController, NSTableViewDataSource, NSTableViewDelegate, NSMenuDelegate {
    let column: MacColumn
    private(set) var screen: MacScreen?
    var onOpen: ((MacRow) -> Void)?
    /// The content column's selection changed, by the person.
    var onSelectRows: (([MacRow]) -> Void)?
    var onLoadMore: (() -> Void)?
    var onRowAction: ((MacRow, MacRowAction) -> Void)?
    var onFieldChange: ((String, String) -> Void)?
    var canSelectRows: (() -> Bool)?
    var onOpenTableRow: ((String) -> Void)?
    var onTableSelectionChange: (([String]) -> Void)?
    var canInteractTable: (() -> Bool)?
    let dataTable = MacTableController()
    let media = MacMediaView()
    let progressView = MacProgressView()
    private let progressSpacer = NSView()
    var canInteract: (() -> Bool)?
    let gridView = MacGridView()
    let richTextView = MacRichTextView()
    private var mediaHeight: NSLayoutConstraint?
    private var isBusy = false

    private weak var currentSession: MacSession?
    private var rows: [MacRow] = []
    private var selectedIDs: [String] = []
    private var selecting = false
    private let heading = NSTextField(labelWithString: "")
    private let prompt = NSTextField(wrappingLabelWithString: "")
    private let header = NSTextField(labelWithString: "")
    private let footer = NSTextField(wrappingLabelWithString: "")
    /// What the last action said, such as "Launched Chord Harp on D's
    /// iPhone.": VoiceOver hears it, and this shows it to everyone else.
    private let note = NSTextField(wrappingLabelWithString: "")
    /// The routes the note belongs to; showing any other clears it.
    private var noteRoutes: Set<String> = []
    private let loadMore = NSButton(title: "Load More", target: nil, action: nil)
    private let scroll = NSScrollView()
    private let table = MacTableView()
    private let textScroll = NSTextView.scrollableTextView()
    private let message = NSTextField(wrappingLabelWithString: "")
    private let formSlot = NSView()
    private var form: MacFormView?
    /// The mounted form can be removed while its session stays on the navigation stack.
    private weak var formSession: MacSession?
    private var stack: NSStackView!

    init(column: MacColumn) {
        self.column = column
        super.init(nibName: nil, bundle: nil)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func loadView() {
        let root = NSView()
        let tableColumn = NSTableColumn(identifier: NSUserInterfaceItemIdentifier("row"))
        tableColumn.resizingMask = .autoresizingMask
        table.addTableColumn(tableColumn)
        table.headerView = nil
        table.style = .inset
        table.usesAutomaticRowHeights = true
        table.allowsEmptySelection = true
        table.dataSource = self
        table.delegate = self
        table.target = self
        table.doubleAction = #selector(doubleClicked(_:))
        table.onReturn = { [weak self] in self?.openSelected() }
        table.setAccessibilityLabel("Items")
        let menu = NSMenu()
        menu.delegate = self
        table.menu = menu
        scroll.documentView = table
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.drawsBackground = false

        gridView.canInteract = { [weak self] in
            guard let self else { return false }
            if let canInteract = self.canInteract { return canInteract() }
            return self.canSelectRows?() != false
        }
        gridView.onOpen = { [weak self] row in self?.onOpen?(row) }
        gridView.onFocusChange = { [weak self] id in self?.currentSession?.gridState?.focusedTileID = id }
        gridView.onSelectionChange = { [weak self] rows in
            guard let self else { return }
            self.syncGridSelection()
            if self.column == .content {
                self.onSelectRows?(rows)
            }
        }
        gridView.isHidden = true
        richTextView.isHidden = true

        if let text = textScroll.documentView as? NSTextView {
            text.isEditable = false
            text.isSelectable = true
            text.drawsBackground = false
            text.font = .preferredFont(forTextStyle: .body)
            // The text container pads each line by 5 points; with 15 more the
            // text lines up with the heading.
            text.textContainerInset = NSSize(width: 15, height: 4)
        }
        textScroll.drawsBackground = false

        heading.font = .preferredFont(forTextStyle: .title1)
        heading.lineBreakMode = .byTruncatingTail
        prompt.font = .preferredFont(forTextStyle: .body)
        prompt.textColor = .secondaryLabelColor
        header.font = .preferredFont(forTextStyle: .headline)
        header.textColor = .secondaryLabelColor
        footer.font = .preferredFont(forTextStyle: .footnote)
        footer.textColor = .secondaryLabelColor
        note.font = .preferredFont(forTextStyle: .callout)
        note.textColor = .labelColor
        note.isHidden = true
        message.alignment = .center
        message.font = .preferredFont(forTextStyle: .title3)
        message.textColor = .tertiaryLabelColor

        let titles = NSStackView(views: [heading, prompt])
        titles.orientation = .vertical
        titles.alignment = .leading
        titles.spacing = 2
        titles.edgeInsets = NSEdgeInsets(top: 0, left: 20, bottom: 0, right: 20)
        let headerRow = NSStackView(views: [header])
        headerRow.edgeInsets = NSEdgeInsets(top: 0, left: 20, bottom: 0, right: 20)
        loadMore.bezelStyle = .push
        loadMore.controlSize = .small
        loadMore.target = self
        loadMore.action = #selector(loadMoreClicked(_:))
        let footerRow = NSStackView(views: [note, footer, loadMore])
        footerRow.orientation = .vertical
        footerRow.alignment = .leading
        footerRow.spacing = 6
        footerRow.edgeInsets = NSEdgeInsets(top: 0, left: 20, bottom: 0, right: 20)
        dataTable.canInteract = { [weak self] in self?.canInteractTable?() != false }
        dataTable.onOpenRow = { [weak self] destination in self?.onOpenTableRow?(destination) }
        dataTable.onSelectionChange = { [weak self] ids in self?.onTableSelectionChange?(ids) }
        dataTable.view.isHidden = true
        stack = NSStackView(views: [titles, progressView, headerRow, scroll, gridView, dataTable.view, textScroll, richTextView, formSlot, media, progressSpacer, footerRow])
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        message.translatesAutoresizingMaskIntoConstraints = false
        progressSpacer.isHidden = true
        root.addSubview(stack)
        root.addSubview(message)
        for view in [scroll, gridView, dataTable.view, textScroll, richTextView, formSlot, media, progressSpacer] {
            view.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
            view.setContentHuggingPriority(.defaultLow, for: .vertical)
        }
        for view in [titles, progressView, headerRow, footerRow] {
            view.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
        }
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: root.safeAreaLayoutGuide.topAnchor, constant: 12),
            stack.leadingAnchor.constraint(equalTo: root.leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: root.trailingAnchor),
            stack.bottomAnchor.constraint(equalTo: root.bottomAnchor, constant: -12),
            message.centerXAnchor.constraint(equalTo: root.centerXAnchor),
            message.centerYAnchor.constraint(equalTo: root.centerYAnchor),
            message.widthAnchor.constraint(lessThanOrEqualTo: root.widthAnchor, constant: -48),
        ])
        view = root
    }

    /// Shows a centered message instead of a screen.
    func placeholder(_ text: String) {
        loadViewIfNeeded()
        currentSession = nil
        screen = nil
        clearNote()
        rows = []
        table.reloadData()
        dataTable.reset()
        dataTable.view.isHidden = true
        gridView.clear()
        gridView.isHidden = true
        richTextView.clear()
        richTextView.isHidden = true
        removeForm()
        progressView.update(nil)
        progressSpacer.isHidden = true
        media.show(nil)
        stack.isHidden = true
        message.stringValue = text
        message.isHidden = false
    }

    func show(_ session: MacSession) {
        loadViewIfNeeded()
        if let previous = currentSession, previous !== session, let tableState = dataTable.captureState() {
            previous.tableState = tableState
        }
        let restoredTableState = currentSession === session ? nil : session.tableState
        session.tableState = nil
        let screen = session.screen
        let sameList = self.screen?.route == screen.route && screen.list != nil
        let sameRichText = self.screen?.route == screen.route && self.screen?.richText != nil && screen.richText != nil
        if let previous = currentSession, previous !== session {
            previous.gridState?.restoreKeyboardFocus = gridView.hasKeyboardFocus
        }
        currentSession = session
        showMedia(session)
        stack.isHidden = false
        if !noteRoutes.contains(screen.route) { clearNote() }
        // In the content column the window title already names the screen,
        // and a document's title field is its heading.
        let titled = column != .content && screen.form?.isDocument != true
        heading.stringValue = titled ? screen.title : ""
        prompt.stringValue = titled ? (screen.prompt ?? "") : ""
        heading.superview?.isHidden = heading.stringValue.isEmpty && prompt.stringValue.isEmpty
        prompt.isHidden = prompt.stringValue.isEmpty

        if let list = screen.list {
            dataTable.reset()
            dataTable.view.isHidden = true
            removeForm()
            progressSpacer.isHidden = true
            richTextView.clear()
            richTextView.isHidden = true
            textScroll.isHidden = true
            header.stringValue = list.header ?? ""
            footer.stringValue = list.footer ?? ""
            footer.isHidden = footer.stringValue.isEmpty
            let next = list.paging?.next ?? ""
            loadMore.title = list.paging?.label?.isEmpty == false ? list.paging!.label! : "Load More"
            loadMore.isHidden = next.isEmpty
            loadMore.isEnabled = true
            header.superview?.isHidden = header.stringValue.isEmpty
            footer.superview?.isHidden = footer.isHidden && loadMore.isHidden && note.isHidden
            if let grid = list.grid {
                rows = Array(list.rows.prefix(MacGridMetrics.maxTiles))
                scroll.isHidden = true
                gridView.isHidden = false
                gridView.configure(list: list, grid: grid, state: session.gridState)
                syncGridSelection()
                message.stringValue = list.empty ?? ""
                message.isHidden = !rows.isEmpty || message.stringValue.isEmpty || !media.isHidden
                return
            }
            gridView.clear()
            gridView.isHidden = true
            rows = list.rows
            scroll.isHidden = false
            // Several rows at once only where the list takes a selection.
            table.allowsMultipleSelection = column == .content && list.selection != nil
            // A reload keeps the rows that are still there selected; a new
            // list starts with the ones it names.
            let keep = sameList ? selectedIDs : (list.selection?.selected ?? [])
            selecting = true
            table.reloadData()
            let indexes = IndexSet(rows.indices.filter { rows[$0].id.map(keep.contains) == true && rows[$0].disabled != true })
            table.selectRowIndexes(table.allowsMultipleSelection ? indexes : IndexSet(indexes.first.map { [$0] } ?? []),
                                   byExtendingSelection: false)
            selectedIDs = selectedRows.compactMap(\.id)
            syncSelectionToSession(selectedRows)
            selecting = false
            message.stringValue = list.empty ?? ""
            message.isHidden = !rows.isEmpty || message.stringValue.isEmpty || !media.isHidden
            return
        }
        rows = []
        selectedIDs = []
        table.reloadData()
        gridView.clear()
        gridView.isHidden = true
        header.superview?.isHidden = true
        footer.isHidden = true
        loadMore.isHidden = true
        footer.superview?.isHidden = note.isHidden
        scroll.isHidden = true
        if let tableSpec = screen.table {
            richTextView.clear()
            richTextView.isHidden = true
            progressSpacer.isHidden = true
            removeForm()
            textScroll.isHidden = true
            message.isHidden = true
            dataTable.view.isHidden = false
            view.layoutSubtreeIfNeeded()
            dataTable.show(tableSpec, route: screen.route, restoredState: restoredTableState)
            if let key = tableSpec.selection?.key, !key.isEmpty {
                session.values[key] = macSelectionValue(dataTable.selectedRowIDs)
            }
            return
        }
        dataTable.reset()
        dataTable.view.isHidden = true
        if let richText = screen.richText, !richText.isEmpty, screen.form == nil {
            progressSpacer.isHidden = true
            removeForm()
            textScroll.isHidden = true
            richTextView.isHidden = false
            richTextView.show(richText, title: screen.title, preserveSelection: sameRichText)
            message.isHidden = true
            return
        }
        richTextView.clear()
        richTextView.isHidden = true
        textScroll.isHidden = (screen.text ?? "").isEmpty || screen.form != nil
        (textScroll.documentView as? NSTextView)?.string = screen.text ?? ""
        if let spec = screen.form {
            // The same editor keeps its controls, so typing, the caret and
            // undo survive a refresh.
            if formSession !== session {
                removeForm()
                let view = MacFormView(form: spec, values: session.values)
                view.onChange = { [weak self] key, value in self?.onFieldChange?(key, value) }
                view.setBusy(isBusy)
                view.translatesAutoresizingMaskIntoConstraints = false
                formSlot.addSubview(view)
                NSLayoutConstraint.activate([
                    view.leadingAnchor.constraint(equalTo: formSlot.leadingAnchor),
                    view.trailingAnchor.constraint(equalTo: formSlot.trailingAnchor),
                    view.topAnchor.constraint(equalTo: formSlot.topAnchor),
                    view.bottomAnchor.constraint(equalTo: formSlot.bottomAnchor),
                ])
                form = view
                formSession = session
                view.focusFirstField()
            }
            formSlot.isHidden = false
            form?.setBusy(isBusy)
            form?.setStatus(session.status, note: nil)
            progressSpacer.isHidden = true
            message.isHidden = true
        } else {
            removeForm()
            progressSpacer.isHidden = screen.progress == nil || !textScroll.isHidden || !media.isHidden
            message.isHidden = true
        }
    }

    func showMedia(_ session: MacSession) {
        screen = session.screen
        progressView.update(session.screen.progress)
        media.show(session.screen)
        mediaHeight?.isActive = false
        let screen = session.screen
        if !media.isHidden && (screen.list != nil || screen.table != nil || screen.form != nil || screen.text?.isEmpty == false || screen.richText?.isEmpty == false) {
            let height = media.heightAnchor.constraint(equalToConstant: 168)
            height.priority = .defaultHigh
            height.isActive = true
            mediaHeight = height
        }
    }

    func updateProgress(_ progress: MacProgress?) {
        loadViewIfNeeded()
        progressView.update(progress)
    }

    private func removeForm() {
        form?.clearSecureFields()
        form?.removeFromSuperview()
        form = nil
        formSession?.clearAllSecureValues()
        formSession = nil
        formSlot.isHidden = true
    }

    /// Selects the row that opens route, without opening it again.
    func select(route: String?, restoringCancelledSelection: Bool = false) {
        loadViewIfNeeded()
        if screen?.list?.grid != nil {
            // Navigation does not own the grid's selection within a query.
            guard restoringCancelledSelection else { return }
            gridView.select(route: route)
            syncGridSelection()
            return
        }
        selecting = true
        defer {
            selectedIDs = selectedRows.compactMap(\.id)
            syncSelectionToSession(selectedRows)
            selecting = false
        }
        if let route, let index = rows.firstIndex(where: { $0.destination == route }) {
            if table.selectedRowIndexes != IndexSet(integer: index) {
                table.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false)
            }
            table.scrollRowToVisible(index)
        } else {
            table.deselectAll(nil)
        }
    }

    /// The selected rows, in list order.
    var selectedRows: [MacRow] {
        if screen?.list?.grid != nil {
            return gridView.selectedRows
        }
        return table.selectedRowIndexes.filter { rows.indices.contains($0) }.map { rows[$0] }
    }

    private func syncGridSelection() {
        selectedIDs = gridView.selectedIDs
        currentSession?.gridState = MacGridState(selectedIDs: gridView.selectedIDs, focusedTileID: gridView.focusedTileID)
        syncSelectionToSession(gridView.selectedRows)
    }

    var sendsPaneSelection: Bool { column == .content || screen?.list?.grid != nil }

    private func syncSelectionToSession(_ selected: [MacRow]) {
        guard sendsPaneSelection, let key = screen?.list?.selection?.key, !key.isEmpty else { return }
        currentSession?.values[key] = macSelectionValue(selected.compactMap(\.id))
    }

    /// The selected row ID for a shared sortable table, if any.
    var selectedTableRowIDs: [String] { dataTable.selectedRowIDs }

    /// Stops a second Load More while the next page is read.
    func pagingStarted() { loadMore.isEnabled = false }

    func showStatus(_ session: MacSession) {
        form?.setStatus(session.status, note: nil)
    }

    /// Shows what an action said under the screen that ran it. It stays
    /// while the pane shows one of routes, the screens the action itself
    /// opens or reads again, and clears when any other screen shows.
    func showNote(_ text: String, routes: Set<String>) {
        loadViewIfNeeded()
        guard !routes.isEmpty else { return clearNote() }
        note.stringValue = text
        note.isHidden = false
        footer.superview?.isHidden = false
        noteRoutes = routes
    }

    private func clearNote() {
        note.stringValue = ""
        note.isHidden = true
        noteRoutes = []
    }

    func showMessage(_ text: String) { form?.setStatus(text, note: nil, emphasized: true) }
    func showErrors(_ errors: [String: String]) { form?.setErrors(errors) }
    func setValues(_ values: [String: String]) { form?.setValues(values) }
    func setBusy(_ busy: Bool) {
        isBusy = busy
        form?.setBusy(busy)
    }
    func clearSecureFields(keys: [String]? = nil) { form?.clearSecureFields(keys: keys) }
    var formView: MacFormView? { form }

    // MARK: Table

    func numberOfRows(in tableView: NSTableView) -> Int { rows.count }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        let cell = (tableView.makeView(withIdentifier: MacRowView.identifier, owner: self) as? MacRowView) ?? MacRowView()
        cell.configure(rows[row])
        // VoiceOver's press (VO-Space) opens the row, as Return does. The
        // row is found by identity when pressed, not by its old position.
        let key = macRowKey(rows[row])
        cell.onPress = { [weak self] in
            guard let self, let key, let row = self.rows.first(where: { macRowKey($0) == key }), row.opens else { return false }
            self.onOpen?(row)
            return true
        }
        return cell
    }

    func tableView(_ tableView: NSTableView, shouldSelectRow row: Int) -> Bool {
        canSelectRows?() != false && rows.indices.contains(row) && rows[row].disabled != true
    }

    /// Keeps disabled rows out of a selection, and a selection within the
    /// list's maximum.
    func tableView(_ tableView: NSTableView, selectionIndexesForProposedSelection proposed: IndexSet) -> IndexSet {
        guard canSelectRows?() != false else { return tableView.selectedRowIndexes }
        let allowed = IndexSet(proposed.filter { rows.indices.contains($0) && rows[$0].disabled != true })
        let maximum = screen?.list?.selection?.maximum ?? 0
        guard maximum > 0, allowed.count > maximum, allowed.count > tableView.selectedRowIndexes.count else { return allowed }
        NSSound.beep()
        NSAccessibility.post(element: tableView, notification: .announcementRequested,
                             userInfo: [.announcement: "You can select up to \(maximum) items.",
                                        .priority: NSAccessibilityPriorityLevel.high.rawValue])
        return tableView.selectedRowIndexes
    }

    /// In the content column, selecting a row shows it beside the list.
    func tableViewSelectionDidChange(_ notification: Notification) {
        guard !selecting else { return }
        selectedIDs = selectedRows.compactMap(\.id)
        syncSelectionToSession(selectedRows)
        guard column == .content else { return }
        onSelectRows?(selectedRows)
    }

    @objc private func loadMoreClicked(_ sender: Any?) { onLoadMore?() }

    @objc private func doubleClicked(_ sender: Any?) {
        guard column != .content, rows.indices.contains(table.clickedRow) else { return }
        onOpen?(rows[table.clickedRow])
    }

    private func openSelected() {
        guard rows.indices.contains(table.selectedRow) else { return }
        onOpen?(rows[table.selectedRow])
    }

    // The menu names its row by identity, not position: the list can reload
    // while the menu is open, and an action must not land on whichever row
    // took the old one's place.
    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        let index = table.clickedRow >= 0 ? table.clickedRow : table.selectedRow
        guard rows.indices.contains(index), let key = macRowKey(rows[index]) else { return }
        let row = rows[index]
        if row.opens {
            menu.addItem(withTitle: "Open", action: #selector(menuOpen(_:)), keyEquivalent: "").representedObject = key
            if !row.rowActions.isEmpty { menu.addItem(.separator()) }
        }
        for action in row.rowActions {
            let item = menu.addItem(withTitle: action.label, action: #selector(menuAction(_:)), keyEquivalent: "")
            item.representedObject = [key, action.id]
            if action.role == "destructive" {
                item.attributedTitle = NSAttributedString(string: action.label, attributes: [.foregroundColor: NSColor.systemRed])
            }
        }
        for item in menu.items { item.target = self }
    }

    /// The row the menu was opened on, if the list still has it.
    private func row(_ key: String) -> MacRow? {
        rows.first { macRowKey($0) == key }
    }

    @objc private func menuOpen(_ sender: NSMenuItem) {
        guard let key = sender.representedObject as? String, let row = row(key), row.opens else { return }
        onOpen?(row)
    }

    @objc private func menuAction(_ sender: NSMenuItem) {
        guard let pair = sender.representedObject as? [String], pair.count == 2, let row = row(pair[0]),
              let action = row.rowActions.first(where: { $0.id == pair[1] }) else { return }
        onRowAction?(row, action)
    }
}

/// A table that opens the selected row on Return.
final class MacTableView: NSTableView {
    var onReturn: (() -> Void)?

    override func keyDown(with event: NSEvent) {
        if event.keyCode == 36 || event.keyCode == 76 {
            onReturn?()
        } else {
            super.keyDown(with: event)
        }
    }
}

/// One list row: an optional icon, the title over the subtitle, and the
/// metadata at the trailing edge.
final class MacRowView: NSTableCellView {
    static let identifier = NSUserInterfaceItemIdentifier("GofastrRow")
    var onPress: (() -> Bool)?
    private let icon = NSImageView()
    private let title = NSTextField(labelWithString: "")
    private let subtitle = NSTextField(labelWithString: "")
    private let metadata = NSTextField(labelWithString: "")

    init() {
        super.init(frame: .zero)
        identifier = Self.identifier
        icon.symbolConfiguration = .init(textStyle: .body, scale: .large)
        icon.contentTintColor = .secondaryLabelColor
        icon.setAccessibilityElement(false)
        icon.cell?.setAccessibilityElement(false)
        icon.setContentHuggingPriority(.required, for: .horizontal)
        title.font = .preferredFont(forTextStyle: .body)
        title.lineBreakMode = .byTruncatingTail
        subtitle.font = .preferredFont(forTextStyle: .subheadline)
        subtitle.textColor = .secondaryLabelColor
        // Subtitles wrap to two lines, as message previews do in Mail.
        subtitle.cell?.wraps = true
        subtitle.cell?.truncatesLastVisibleLine = true
        subtitle.lineBreakMode = .byWordWrapping
        subtitle.maximumNumberOfLines = 2
        // The labels give way to the column's width instead of widening it.
        for label in [title, subtitle] {
            label.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        }
        metadata.font = .preferredFont(forTextStyle: .subheadline)
        metadata.textColor = .secondaryLabelColor
        metadata.setContentCompressionResistancePriority(.required, for: .horizontal)
        metadata.setContentHuggingPriority(.required, for: .horizontal)
        let text = NSStackView(views: [title, subtitle])
        text.orientation = .vertical
        text.alignment = .leading
        text.spacing = 1
        text.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        text.setClippingResistancePriority(.defaultLow, for: .horizontal)
        // The text takes the spare width, so the metadata sits at the
        // trailing edge.
        text.setHuggingPriority(.defaultLow, for: .horizontal)
        let line = NSStackView(views: [icon, text, metadata])
        line.orientation = .horizontal
        line.alignment = .centerY
        line.distribution = .fill
        line.spacing = 10
        line.translatesAutoresizingMaskIntoConstraints = false
        addSubview(line)
        NSLayoutConstraint.activate([
            line.leadingAnchor.constraint(equalTo: leadingAnchor, constant: 4),
            line.trailingAnchor.constraint(equalTo: trailingAnchor, constant: -4),
            line.topAnchor.constraint(equalTo: topAnchor, constant: 7),
            line.bottomAnchor.constraint(equalTo: bottomAnchor, constant: -7),
        ])
        textField = title
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func accessibilityPerformPress() -> Bool { onPress?() ?? false }

    func configure(_ row: MacRow) {
        title.stringValue = row.title
        subtitle.stringValue = row.subtitle ?? ""
        subtitle.isHidden = subtitle.stringValue.isEmpty
        metadata.stringValue = row.metadata ?? ""
        metadata.isHidden = metadata.stringValue.isEmpty
        if let symbol = macSymbol(row.icon) {
            icon.image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)
            icon.isHidden = false
        } else {
            icon.isHidden = true
        }
        let enabled = row.disabled != true
        title.textColor = enabled ? .labelColor : .disabledControlTextColor
        setAccessibilityLabel([row.title, row.subtitle, row.metadata].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", "))
    }
}

// MARK: - Sheets

/// A screen presented as a window sheet: its pane over a row of buttons,
/// with the primary action as the default button. Escape cancels.
final class MacSheetController: NSViewController {
    let pane = MacPaneController(column: .sheet)
    var onBack: (() -> Void)?
    var onCancel: (() -> Void)?
    var onAction: ((String) -> Void)?
    private let bar = NSStackView()

    override func loadView() {
        let root = NSView(frame: NSRect(x: 0, y: 0, width: 520, height: 420))
        addChild(pane)
        let paneView = pane.view
        paneView.translatesAutoresizingMaskIntoConstraints = false
        bar.orientation = .horizontal
        bar.spacing = 12
        bar.translatesAutoresizingMaskIntoConstraints = false
        root.addSubview(paneView)
        root.addSubview(bar)
        NSLayoutConstraint.activate([
            paneView.topAnchor.constraint(equalTo: root.topAnchor, constant: 8),
            paneView.leadingAnchor.constraint(equalTo: root.leadingAnchor),
            paneView.trailingAnchor.constraint(equalTo: root.trailingAnchor),
            bar.topAnchor.constraint(equalTo: paneView.bottomAnchor, constant: 8),
            bar.leadingAnchor.constraint(equalTo: root.leadingAnchor, constant: 20),
            bar.trailingAnchor.constraint(equalTo: root.trailingAnchor, constant: -20),
            bar.bottomAnchor.constraint(equalTo: root.bottomAnchor, constant: -20),
        ])
        view = root
    }

    /// Lays out the buttons for the screen on top: Back at the leading
    /// edge, then Cancel or Close, the other actions, and the primary one.
    func configure(_ session: MacSession, canGoBack: Bool, isPreview: Bool) {
        loadViewIfNeeded()
        for view in bar.arrangedSubviews { view.removeFromSuperview() }
        let actions = session.screen.actions ?? []
        if canGoBack {
            let back = NSButton(title: "Back", target: self, action: #selector(back(_:)))
            back.image = NSImage(systemSymbolName: "chevron.backward", accessibilityDescription: nil)
            back.imagePosition = .imageLeading
            bar.addArrangedSubview(back)
        }
        let spacer = NSView()
        spacer.setContentHuggingPriority(.init(1), for: .horizontal)
        bar.addArrangedSubview(spacer)
        // A preview always has a way out beside its Go-defined actions.
        if isPreview || session.isForm || actions.isEmpty {
            let cancel = NSButton(title: session.isForm ? "Cancel" : "Close", target: self, action: #selector(cancel(_:)))
            if isPreview {
                cancel.keyEquivalent = "\u{1b}"
            } else if !session.isForm {
                cancel.keyEquivalent = "\r"
            }
            bar.addArrangedSubview(cancel)
        }
        let primary = actions.firstIndex { $0.primary == true }
        for (index, action) in actions.enumerated() where index != primary {
            bar.addArrangedSubview(button(action))
        }
        if let primary {
            let button = button(actions[primary])
            button.keyEquivalent = "\r"
            bar.addArrangedSubview(button)
        }
    }

    private func button(_ action: MacAction) -> NSButton {
        let button = NSButton(title: action.label, target: self, action: #selector(run(_:)))
        button.identifier = NSUserInterfaceItemIdentifier(action.id)
        return button
    }

    @objc private func run(_ sender: NSButton) {
        guard let id = sender.identifier?.rawValue else { return }
        onAction?(id)
    }

    @objc private func back(_ sender: Any?) { onBack?() }
    @objc private func cancel(_ sender: Any?) { onCancel?() }

    override func cancelOperation(_ sender: Any?) { onCancel?() }
}
