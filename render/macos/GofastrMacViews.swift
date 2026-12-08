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
    var onRowAction: ((MacRow, MacRowAction) -> Void)?
    var onFieldChange: ((String, String) -> Void)?

    private var rows: [MacRow] = []
    private var instance: String?
    private var selecting = false
    private let heading = NSTextField(labelWithString: "")
    private let prompt = NSTextField(wrappingLabelWithString: "")
    private let header = NSTextField(labelWithString: "")
    private let footer = NSTextField(wrappingLabelWithString: "")
    private let scroll = NSScrollView()
    private let table = MacTableView()
    private let textScroll = NSTextView.scrollableTextView()
    private let message = NSTextField(wrappingLabelWithString: "")
    private let formSlot = NSView()
    private var form: MacFormView?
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
        let footerRow = NSStackView(views: [footer])
        footerRow.edgeInsets = NSEdgeInsets(top: 0, left: 20, bottom: 0, right: 20)
        stack = NSStackView(views: [titles, headerRow, scroll, textScroll, formSlot, footerRow])
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        message.translatesAutoresizingMaskIntoConstraints = false
        root.addSubview(stack)
        root.addSubview(message)
        for view in [scroll, textScroll, formSlot] {
            view.widthAnchor.constraint(equalTo: stack.widthAnchor).isActive = true
            view.setContentHuggingPriority(.defaultLow, for: .vertical)
        }
        for view in [titles, headerRow, footerRow] {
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
        screen = nil
        instance = nil
        rows = []
        table.reloadData()
        removeForm()
        stack.isHidden = true
        message.stringValue = text
        message.isHidden = false
    }

    func show(_ session: MacSession) {
        loadViewIfNeeded()
        let screen = session.screen
        let sameList = self.screen?.route == screen.route
        let selected = sameList && rows.indices.contains(table.selectedRow) ? rows[table.selectedRow].id : nil
        let sameForm = instance == session.instance && form != nil
        self.screen = screen
        instance = session.instance
        stack.isHidden = false
        // In the content column the window title already names the screen,
        // and a document's title field is its heading.
        let titled = column == .detail && screen.form?.isDocument != true
        heading.stringValue = titled ? screen.title : ""
        prompt.stringValue = titled ? (screen.prompt ?? "") : ""
        heading.superview?.isHidden = heading.stringValue.isEmpty && prompt.stringValue.isEmpty
        prompt.isHidden = prompt.stringValue.isEmpty

        if let list = screen.list {
            removeForm()
            rows = list.rows
            header.stringValue = list.header ?? ""
            footer.stringValue = list.footer ?? ""
            header.superview?.isHidden = header.stringValue.isEmpty
            footer.superview?.isHidden = footer.stringValue.isEmpty
            scroll.isHidden = false
            textScroll.isHidden = true
            selecting = true
            table.reloadData()
            if let selected, let index = rows.firstIndex(where: { $0.id == selected }) {
                table.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false)
            }
            selecting = false
            message.stringValue = list.empty ?? ""
            message.isHidden = !rows.isEmpty || message.stringValue.isEmpty
            return
        }
        rows = []
        table.reloadData()
        header.superview?.isHidden = true
        footer.superview?.isHidden = true
        scroll.isHidden = true
        textScroll.isHidden = (screen.text ?? "").isEmpty || screen.form != nil
        (textScroll.documentView as? NSTextView)?.string = screen.text ?? ""
        if let spec = screen.form {
            // The same editor keeps its controls, so typing, the caret and
            // undo survive a refresh.
            if !sameForm {
                removeForm()
                let view = MacFormView(form: spec, values: session.values)
                view.onChange = { [weak self] key, value in self?.onFieldChange?(key, value) }
                view.translatesAutoresizingMaskIntoConstraints = false
                formSlot.addSubview(view)
                NSLayoutConstraint.activate([
                    view.leadingAnchor.constraint(equalTo: formSlot.leadingAnchor),
                    view.trailingAnchor.constraint(equalTo: formSlot.trailingAnchor),
                    view.topAnchor.constraint(equalTo: formSlot.topAnchor),
                    view.bottomAnchor.constraint(equalTo: formSlot.bottomAnchor),
                ])
                form = view
                view.focusFirstField()
            }
            formSlot.isHidden = false
            form?.setStatus(session.status, note: screen.hasUndrawnContent ? "Attachments and media are not shown on the Mac yet." : nil)
            message.isHidden = true
        } else {
            removeForm()
            message.stringValue = "This screen has content the Mac renderer cannot show yet."
            message.isHidden = !screen.hasUndrawnContent
        }
    }

    private func removeForm() {
        form?.removeFromSuperview()
        form = nil
        formSlot.isHidden = true
    }

    /// Selects the row that opens route, without opening it again.
    func select(route: String?) {
        loadViewIfNeeded()
        selecting = true
        defer { selecting = false }
        if let route, let index = rows.firstIndex(where: { $0.destination == route }) {
            if table.selectedRow != index { table.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false) }
            table.scrollRowToVisible(index)
        } else {
            table.deselectAll(nil)
        }
    }

    func showStatus(_ session: MacSession) {
        form?.setStatus(session.status, note: session.screen.hasUndrawnContent ? "Attachments and media are not shown on the Mac yet." : nil)
    }

    func showMessage(_ text: String) { form?.setStatus(text, note: nil, emphasized: true) }
    func showErrors(_ errors: [String: String]) { form?.setErrors(errors) }
    func setValues(_ values: [String: String]) { form?.setValues(values) }

    // MARK: Table

    func numberOfRows(in tableView: NSTableView) -> Int { rows.count }

    func tableView(_ tableView: NSTableView, viewFor tableColumn: NSTableColumn?, row: Int) -> NSView? {
        let cell = (tableView.makeView(withIdentifier: MacRowView.identifier, owner: self) as? MacRowView) ?? MacRowView()
        cell.configure(rows[row])
        return cell
    }

    func tableView(_ tableView: NSTableView, shouldSelectRow row: Int) -> Bool {
        rows.indices.contains(row) && rows[row].disabled != true
    }

    /// In the content column, selecting a row shows it beside the list.
    func tableViewSelectionDidChange(_ notification: Notification) {
        guard column == .content, !selecting, rows.indices.contains(table.selectedRow) else { return }
        let row = rows[table.selectedRow]
        if row.opens { onOpen?(row) }
    }

    @objc private func doubleClicked(_ sender: Any?) {
        guard column == .detail, rows.indices.contains(table.clickedRow) else { return }
        onOpen?(rows[table.clickedRow])
    }

    private func openSelected() {
        guard rows.indices.contains(table.selectedRow) else { return }
        onOpen?(rows[table.selectedRow])
    }

    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        let index = table.clickedRow >= 0 ? table.clickedRow : table.selectedRow
        guard rows.indices.contains(index) else { return }
        let row = rows[index]
        if row.opens {
            menu.addItem(withTitle: "Open", action: #selector(menuOpen(_:)), keyEquivalent: "").representedObject = index
            if !row.rowActions.isEmpty { menu.addItem(.separator()) }
        }
        for action in row.rowActions {
            let item = menu.addItem(withTitle: action.label, action: #selector(menuAction(_:)), keyEquivalent: "")
            item.representedObject = [index, action.id] as [Any]
            if action.role == "destructive" {
                item.attributedTitle = NSAttributedString(string: action.label, attributes: [.foregroundColor: NSColor.systemRed])
            }
        }
        for item in menu.items { item.target = self }
    }

    @objc private func menuOpen(_ sender: NSMenuItem) {
        guard let index = sender.representedObject as? Int, rows.indices.contains(index) else { return }
        onOpen?(rows[index])
    }

    @objc private func menuAction(_ sender: NSMenuItem) {
        guard let pair = sender.representedObject as? [Any], let index = pair.first as? Int, let id = pair.last as? String,
              rows.indices.contains(index), let action = rows[index].rowActions.first(where: { $0.id == id }) else { return }
        onRowAction?(rows[index], action)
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
        let line = NSStackView(views: [icon, text, metadata])
        line.orientation = .horizontal
        line.alignment = .centerY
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
