import AppKit

/// The app package's exported functions, as the generated host passes them.
/// They are the ones the iOS host calls (see bind.go.tmpl).
public struct GofastrMacBackend {
    let start: (String) throws -> Void
    let stop: () throws -> Void
    let root: () -> String
    let render: (String, String) throws -> String
    let dispatch: (String, String, String) throws -> String

    public init(
        start: @escaping (String) throws -> Void,
        stop: @escaping () throws -> Void,
        root: @escaping () -> String,
        render: @escaping (String, String) throws -> String,
        dispatch: @escaping (String, String, String) throws -> String
    ) {
        self.start = start
        self.stop = stop
        self.root = root
        self.render = render
        self.dispatch = dispatch
    }
}

// MARK: - Wire format

// The subset of the nativeui wire format this renderer draws. The decoder
// ignores fields it does not use.

struct MacResponse: Decodable {
    let version: Int
    let screen: MacScreen?
    let navigation: MacNavigation?
    let announcement: String?
}

struct MacNavigation: Decodable {
    let kind: String
    let route: String?
}

struct MacScreen: Decodable {
    let route: String
    let title: String
    let prompt: String?
    let text: String?
    let actions: [MacAction]?
    let list: MacList?
    let tabs: [MacTab]?
    let activeTab: String?
    let form: MacPresent?
    let filePreview: MacPresent?
    let images: [MacPresent]?
    let attachments: [MacPresent]?
    let components: [MacPresent]?

    /// Whether the screen holds content this renderer does not draw yet.
    var hasUndrawnContent: Bool {
        form != nil || filePreview != nil || images?.isEmpty == false
            || attachments?.isEmpty == false || components?.isEmpty == false
    }
}

/// Marks that a field is present without decoding it.
struct MacPresent: Decodable {
    init(from decoder: Decoder) throws {}
}

struct MacTab: Decodable, Equatable {
    let id: String
    let label: String
    let route: String
    let icon: String?
}

struct MacAction: Decodable {
    let id: String
    let label: String
    let icon: String?
    let primary: Bool?
}

struct MacList: Decodable {
    let header: String?
    let footer: String?
    let empty: String?
    let rows: [MacRow]
}

struct MacRow: Decodable {
    let id: String?
    let title: String
    let subtitle: String?
    let metadata: String?
    let icon: String?
    let destination: String?
    let disabled: Bool?
    let leadingActions: [MacRowAction]?
    let trailingActions: [MacRowAction]?

    var rowActions: [MacRowAction] { (leadingActions ?? []) + (trailingActions ?? []) }
    var opens: Bool { destination?.isEmpty == false && disabled != true }
}

struct MacRowAction: Decodable {
    let id: String
    let label: String
    let role: String?
}

struct MacFailure: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

func decodeResponse(_ json: String) throws -> MacResponse {
    guard let data = json.data(using: .utf8) else { throw MacFailure(message: "The app sent text that is not UTF-8.") }
    return try JSONDecoder().decode(MacResponse.self, from: data)
}

// MARK: - Decisions

/// Which column a screen belongs in. The Mac shows a list beside the item
/// it opens, as Mail and Notes do, instead of pushing one over the other.
enum MacColumn: Equatable {
    case content
    case detail
}

/// What a dispatch result does to the columns, kept apart from AppKit so
/// it can be tested. `from` is the column whose screen ran the action.
enum MacStep: Equatable {
    case show(MacColumn)
    case push(MacColumn)
    case pop(MacColumn)
    case replace(MacColumn)
    case reload
    case none
}

func macStep(for response: MacResponse, from column: MacColumn) -> MacStep {
    switch response.navigation?.kind {
    case "push", "sheet":
        guard response.screen != nil else { return .none }
        // An action on the list opens its result beside it; an action on
        // the detail goes deeper in the detail.
        return column == .content ? .show(.detail) : .push(.detail)
    case "pop", "dismiss":
        return .pop(column)
    default:
        return response.screen != nil ? .replace(column) : .reload
    }
}

/// SF Symbols for nativeui's semantic icons.
func macSymbol(_ icon: String?) -> String? {
    switch icon {
    case "compose": return "square.and.pencil"
    case "info": return "info.circle"
    case "share": return "square.and.arrow.up"
    case "file": return "doc"
    case "photo": return "photo"
    case "audio": return "waveform"
    case "notes": return "note.text"
    case "settings": return "gearshape"
    default: return nil
    }
}

/// Splits a screen's actions into toolbar buttons and the More menu: an
/// action with an icon gets a button, and so does the primary action; the
/// rest go in the menu, as the Mac's toolbar guidelines ask.
func macToolbarLayout(_ actions: [MacAction]) -> (buttons: [MacAction], more: [MacAction]) {
    var buttons: [MacAction] = []
    var more: [MacAction] = []
    for action in actions {
        if macSymbol(action.icon) != nil || action.primary == true {
            buttons.append(action)
        } else {
            more.append(action)
        }
    }
    return (buttons, more)
}

// MARK: - Renderer

/// GofastrMacRenderer owns the app's window: a sidebar with the app's tabs,
/// a content column with the current list, and a detail column with the
/// item opened from it. Backend calls run on one serial queue; AppKit work
/// stays on the main thread.
public final class GofastrMacRenderer: NSObject, NSWindowDelegate, NSToolbarDelegate {
    private let backend: GofastrMacBackend
    private let queue = DispatchQueue(label: "dev.gofastr.macos.backend")
    private var window: NSWindow!
    private let split = NSSplitViewController()
    private let sidebar = MacSidebarController()
    private let content = MacPaneController(column: .content)
    private let detail = MacPaneController(column: .detail)
    private var sidebarItem: NSSplitViewItem!
    private var detailItem: NSSplitViewItem!
    private var tabs: [MacTab] = []
    private var detailStack: [MacScreen] = []
    private var busy = false
    private var waiting: (() -> Void)?

    public init(backend: GofastrMacBackend) {
        self.backend = backend
        super.init()
    }

    /// Opens the window and starts the backend with its data in directory.
    public func start(directory: String, title: String) {
        sidebarItem = NSSplitViewItem(sidebarWithViewController: sidebar)
        sidebarItem.minimumThickness = 170
        sidebarItem.maximumThickness = 260
        let contentItem = NSSplitViewItem(contentListWithViewController: content)
        contentItem.minimumThickness = 260
        detailItem = NSSplitViewItem(viewController: detail)
        detailItem.minimumThickness = 320
        split.addSplitViewItem(sidebarItem)
        split.addSplitViewItem(contentItem)
        split.addSplitViewItem(detailItem)
        sidebarItem.isCollapsed = true
        split.splitView.autosaveName = "GofastrColumns"

        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1040, height: 660),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                          backing: .buffered, defer: false)
        window.title = title
        window.minSize = NSSize(width: 640, height: 420)
        window.delegate = self
        window.isReleasedWhenClosed = false
        window.contentViewController = split
        window.setContentSize(NSSize(width: 1040, height: 660))
        let toolbar = NSToolbar(identifier: "GofastrToolbar")
        toolbar.delegate = self
        toolbar.displayMode = .iconOnly
        toolbar.allowsUserCustomization = false
        window.toolbar = toolbar
        window.toolbarStyle = .unified
        window.titlebarSeparatorStyle = .automatic
        if !window.setFrameUsingName("GofastrMain") { window.center() }
        window.setFrameAutosaveName("GofastrMain")

        sidebar.onSelect = { [weak self] tab in self?.openTab(tab) }
        content.onOpen = { [weak self] row in self?.open(row) }
        content.onRowAction = { [weak self] row, action in self?.perform(action.id, values: ["row": row.id ?? ""], from: .content) }
        detail.onOpen = { [weak self] row in self?.open(row, in: .detail) }
        detail.onRowAction = { [weak self] row, action in self?.perform(action.id, values: ["row": row.id ?? ""], from: .detail) }
        detail.onBack = { [weak self] in self?.goBack(nil) }
        content.placeholder("Starting…")
        detail.placeholder("No Selection")
        installGoMenu()
        window.makeKeyAndOrderFront(nil)

        call({ [backend] in
            try backend.start(directory)
            return try backend.render(backend.root(), "{}")
        }) { [weak self] response in
            guard let self, let screen = response.screen else { return }
            self.showContent(screen)
        }
    }

    /// Stops the backend. The host calls it when the app terminates.
    public func stop() {
        queue.sync { try? backend.stop() }
    }

    /// Adds a Go menu with Back (⌘[) to the host's main menu.
    private func installGoMenu() {
        guard let main = NSApp.mainMenu, main.item(withTitle: "Go") == nil else { return }
        let menu = NSMenu(title: "Go")
        let back = menu.addItem(withTitle: "Back", action: #selector(goBack(_:)), keyEquivalent: "[")
        back.target = self
        let item = NSMenuItem(title: "Go", action: nil, keyEquivalent: "")
        item.submenu = menu
        main.insertItem(item, at: min(2, main.items.count))
    }

    // MARK: Columns

    private func showContent(_ screen: MacScreen) {
        if let next = screen.tabs, !next.isEmpty {
            if next != tabs {
                tabs = next
                sidebar.show(next)
            }
            sidebar.select(screen.activeTab)
            sidebarItem.isCollapsed = false
        } else if tabs.isEmpty {
            sidebarItem.isCollapsed = true
        }
        window.title = screen.title
        window.subtitle = screen.prompt ?? ""
        content.show(screen)
        // A screen without a list has nothing to open beside it: it takes
        // the content column alone, unless it has opened something there.
        detailItem.isCollapsed = screen.list == nil && detailStack.isEmpty
        refreshToolbar()
    }

    private func showDetail(_ screens: [MacScreen]) {
        detailStack = screens
        if let top = screens.last {
            detail.show(top, canGoBack: screens.count > 1)
        } else {
            detail.placeholder("No Selection")
        }
        // A list-less screen hides the detail column until it opens
        // something there.
        detailItem.isCollapsed = screens.isEmpty && content.screen?.list == nil
        refreshToolbar()
    }

    private func openTab(_ tab: MacTab) {
        call({ [backend] in try backend.render(tab.route, "{}") }) { [weak self] response in
            guard let self, let screen = response.screen else { return }
            self.showDetail([])
            self.showContent(screen)
        }
    }

    private func open(_ row: MacRow, in column: MacColumn = .content) {
        guard row.opens, let destination = row.destination else { return }
        call({ [backend] in try backend.render(destination, "{}") }) { [weak self] response in
            guard let self, let screen = response.screen else { return }
            if column == .content && self.content.screen?.list != nil {
                self.showDetail([screen])
            } else {
                self.showDetail(self.detailStack + [screen])
            }
        }
    }

    @objc func goBack(_ sender: Any?) {
        guard detailStack.count > 1, !busy else { return }
        reloadDetail(Array(detailStack.dropLast()))
    }

    /// Renders the content screen again, after a change.
    private func reloadContent() {
        guard let route = content.screen?.route else { return }
        call({ [backend] in try backend.render(route, "{}") }) { [weak self] response in
            guard let self, let screen = response.screen else { return }
            self.showContent(screen)
        }
    }

    /// Renders the top of stack again and shows it in the detail column.
    private func reloadDetail(_ stack: [MacScreen]) {
        guard let route = stack.last?.route else {
            showDetail([])
            return
        }
        call({ [backend] in try backend.render(route, "{}") }) { [weak self] response in
            guard let self, let screen = response.screen else { return }
            self.showDetail(Array(stack.dropLast()) + [screen])
        }
    }

    private func perform(_ action: String, values: [String: String], from column: MacColumn) {
        let screen = column == .content ? content.screen : detailStack.last
        guard let route = screen?.route else { return }
        let encoded = (try? JSONEncoder().encode(values)).flatMap { String(data: $0, encoding: .utf8) } ?? "{}"
        call({ [backend] in try backend.dispatch(route, action, encoded) }) { [weak self] response in
            guard let self else { return }
            if let announcement = response.announcement, !announcement.isEmpty {
                NSAccessibility.post(element: self.window as Any, notification: .announcementRequested,
                                     userInfo: [.announcement: announcement, .priority: NSAccessibilityPriorityLevel.high.rawValue])
            }
            switch macStep(for: response, from: column) {
            case .show:
                self.showDetail([response.screen!])
            case .push:
                self.showDetail(self.detailStack + [response.screen!])
            case .pop(.detail):
                // The item may have changed or gone: refresh both columns.
                let stack = Array(self.detailStack.dropLast())
                self.reloadContentThen { self.reloadDetail(stack) }
            case .pop(.content):
                self.reloadContent()
            case .replace(.content):
                self.showContent(response.screen!)
            case .replace(.detail):
                self.showDetail(Array(self.detailStack.dropLast()) + [response.screen!])
                self.reloadContent()
            case .reload:
                let stack = self.detailStack
                self.reloadContentThen { if !stack.isEmpty { self.reloadDetail(stack) } }
            case .none:
                break
            }
        }
    }

    private func reloadContentThen(_ next: @escaping () -> Void) {
        guard let route = content.screen?.route else { return next() }
        call({ [backend] in try backend.render(route, "{}") }) { [weak self] response in
            guard let self else { return }
            if let screen = response.screen { self.showContent(screen) }
            next()
        }
    }

    /// Runs work on the backend queue and hands the decoded response to done
    /// on the main thread; a failure is shown as a sheet.
    private func call(_ work: @escaping () throws -> String, done: @escaping (MacResponse) -> Void) {
        guard !busy else {
            // A click made while a request runs is kept, the latest one
            // only, and made when the request finishes.
            waiting = { [weak self] in self?.call(work, done: done) }
            return
        }
        busy = true
        queue.async {
            let result = Result { try decodeResponse(work()) }
            DispatchQueue.main.async {
                self.busy = false
                switch result {
                case .success(let response): done(response)
                case .failure(let error): self.fail(error)
                }
                if !self.busy, let next = self.waiting {
                    self.waiting = nil
                    next()
                }
            }
        }
    }

    private func fail(_ error: Error) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "Couldn’t Finish"
        alert.informativeText = error.localizedDescription
        if let window { alert.beginSheetModal(for: window) } else { alert.runModal() }
    }

    // MARK: Toolbar

    // The toolbar follows the columns: the sidebar toggle over the sidebar,
    // the list's actions over the list, and the item's Back and actions
    // over the item.
    private static let contentPrefix = "gofastr.content."
    private static let detailPrefix = "gofastr.detail."
    private static let back = NSToolbarItem.Identifier("gofastr.back")
    private static let detailSeparator = NSToolbarItem.Identifier("gofastr.detail.separator")
    private static let contentMore = NSToolbarItem.Identifier("gofastr.content.more")
    private static let detailMore = NSToolbarItem.Identifier("gofastr.detail.more")

    private func layout(_ column: MacColumn) -> (buttons: [MacAction], more: [MacAction]) {
        let screen = column == .content ? content.screen : detailStack.last
        return macToolbarLayout(screen?.actions ?? [])
    }

    private func identifiers() -> [NSToolbarItem.Identifier] {
        // An app without tabs has no sidebar to toggle.
        var ids: [NSToolbarItem.Identifier] = tabs.isEmpty ? [] : [.toggleSidebar, .sidebarTrackingSeparator]
        ids.append(.flexibleSpace)
        let list = layout(.content)
        ids += list.buttons.map { NSToolbarItem.Identifier(Self.contentPrefix + $0.id) }
        if !list.more.isEmpty { ids.append(Self.contentMore) }
        if !detailItem.isCollapsed {
            ids.append(Self.detailSeparator)
            if detailStack.count > 1 { ids.append(Self.back) }
            ids.append(.flexibleSpace)
            let item = layout(.detail)
            ids += item.buttons.map { NSToolbarItem.Identifier(Self.detailPrefix + $0.id) }
            if !item.more.isEmpty { ids.append(Self.detailMore) }
        }
        return ids
    }

    private func refreshToolbar() {
        guard let toolbar = window.toolbar else { return }
        let wanted = identifiers()
        // Items carry the current screens' actions, so they are rebuilt
        // rather than reused.
        while !toolbar.items.isEmpty { toolbar.removeItem(at: 0) }
        for id in wanted { toolbar.insertItem(withItemIdentifier: id, at: toolbar.items.count) }
    }

    public func toolbar(_ toolbar: NSToolbar, itemForItemIdentifier identifier: NSToolbarItem.Identifier, willBeInsertedIntoToolbar flag: Bool) -> NSToolbarItem? {
        switch identifier {
        case .sidebarTrackingSeparator, Self.detailSeparator:
            return NSTrackingSeparatorToolbarItem(identifier: identifier, splitView: split.splitView,
                                                  dividerIndex: identifier == .sidebarTrackingSeparator ? 0 : 1)
        case Self.back:
            let item = NSToolbarItem(itemIdentifier: identifier)
            item.label = "Back"
            item.toolTip = "Back"
            item.image = NSImage(systemSymbolName: "chevron.backward", accessibilityDescription: "Back")
            item.target = self
            item.action = #selector(goBack(_:))
            item.isNavigational = true
            item.isBordered = true
            return item
        case Self.contentMore, Self.detailMore:
            let column: MacColumn = identifier == Self.contentMore ? .content : .detail
            let item = NSMenuToolbarItem(itemIdentifier: identifier)
            item.label = "More"
            item.toolTip = "More"
            item.image = NSImage(systemSymbolName: "ellipsis.circle", accessibilityDescription: "More")
            item.showsIndicator = false
            let menu = NSMenu()
            for action in layout(column).more {
                let entry = menu.addItem(withTitle: action.label, action: #selector(runMenuAction(_:)), keyEquivalent: "")
                entry.target = self
                entry.representedObject = [column == .content ? "content" : "detail", action.id]
            }
            item.menu = menu
            return item
        default:
            let raw = identifier.rawValue
            let column: MacColumn
            let id: String
            if raw.hasPrefix(Self.contentPrefix) {
                column = .content
                id = String(raw.dropFirst(Self.contentPrefix.count))
            } else if raw.hasPrefix(Self.detailPrefix) {
                column = .detail
                id = String(raw.dropFirst(Self.detailPrefix.count))
            } else {
                return nil
            }
            guard let action = layout(column).buttons.first(where: { $0.id == id }) else { return nil }
            let item = NSToolbarItem(itemIdentifier: identifier)
            item.label = action.label
            item.toolTip = action.label
            item.isBordered = true
            if let symbol = macSymbol(action.icon), let image = NSImage(systemSymbolName: symbol, accessibilityDescription: action.label) {
                item.image = image
            } else {
                item.title = action.label
            }
            item.target = self
            item.action = #selector(runToolbarAction(_:))
            return item
        }
    }

    @objc private func runToolbarAction(_ sender: NSToolbarItem) {
        let raw = sender.itemIdentifier.rawValue
        if raw.hasPrefix(Self.contentPrefix) {
            perform(String(raw.dropFirst(Self.contentPrefix.count)), values: [:], from: .content)
        } else if raw.hasPrefix(Self.detailPrefix) {
            perform(String(raw.dropFirst(Self.detailPrefix.count)), values: [:], from: .detail)
        }
    }

    @objc private func runMenuAction(_ sender: NSMenuItem) {
        guard let pair = sender.representedObject as? [String], pair.count == 2 else { return }
        perform(pair[1], values: [:], from: pair[0] == "content" ? .content : .detail)
    }

    public func toolbarAllowedItemIdentifiers(_ toolbar: NSToolbar) -> [NSToolbarItem.Identifier] { identifiers() }
    public func toolbarDefaultItemIdentifiers(_ toolbar: NSToolbar) -> [NSToolbarItem.Identifier] { [] }

    public func windowWillClose(_ notification: Notification) {
        NSApp.terminate(nil)
    }
}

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

/// One column's screen: a list, or text, under an optional heading.
final class MacPaneController: NSViewController, NSTableViewDataSource, NSTableViewDelegate, NSMenuDelegate {
    let column: MacColumn
    private(set) var screen: MacScreen?
    var onOpen: ((MacRow) -> Void)?
    var onRowAction: ((MacRow, MacRowAction) -> Void)?
    var onBack: (() -> Void)?

    private var rows: [MacRow] = []
    private let heading = NSTextField(labelWithString: "")
    private let prompt = NSTextField(wrappingLabelWithString: "")
    private let header = NSTextField(labelWithString: "")
    private let footer = NSTextField(wrappingLabelWithString: "")
    private let scroll = NSScrollView()
    private let table = MacTableView()
    private let textScroll = NSTextView.scrollableTextView()
    private let message = NSTextField(wrappingLabelWithString: "")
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
        stack = NSStackView(views: [titles, headerRow, scroll, textScroll, footerRow])
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        message.translatesAutoresizingMaskIntoConstraints = false
        root.addSubview(stack)
        root.addSubview(message)
        for view in [scroll, textScroll] {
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
        rows = []
        table.reloadData()
        stack.isHidden = true
        message.stringValue = text
        message.isHidden = false
    }

    func show(_ screen: MacScreen, canGoBack: Bool = false) {
        loadViewIfNeeded()
        let sameList = self.screen?.route == screen.route
        let selected = sameList && rows.indices.contains(table.selectedRow) ? rows[table.selectedRow].id : nil
        self.screen = screen
        stack.isHidden = false
        // In the content column the window title already names the screen.
        heading.stringValue = column == .detail ? screen.title : ""
        prompt.stringValue = column == .detail ? (screen.prompt ?? "") : ""
        heading.superview?.isHidden = heading.stringValue.isEmpty && prompt.stringValue.isEmpty
        prompt.isHidden = prompt.stringValue.isEmpty

        if let list = screen.list {
            rows = list.rows
            header.stringValue = list.header ?? ""
            footer.stringValue = list.footer ?? ""
            header.superview?.isHidden = header.stringValue.isEmpty
            footer.superview?.isHidden = footer.stringValue.isEmpty
            scroll.isHidden = false
            textScroll.isHidden = true
            table.reloadData()
            if let selected, let index = rows.firstIndex(where: { $0.id == selected }) {
                table.selectRowIndexes(IndexSet(integer: index), byExtendingSelection: false)
            }
            message.stringValue = list.empty ?? ""
            message.isHidden = !rows.isEmpty || message.stringValue.isEmpty
        } else {
            rows = []
            table.reloadData()
            header.superview?.isHidden = true
            footer.superview?.isHidden = true
            scroll.isHidden = true
            textScroll.isHidden = (screen.text ?? "").isEmpty
            (textScroll.documentView as? NSTextView)?.string = screen.text ?? ""
            message.stringValue = "This screen has content the Mac renderer cannot show yet."
            message.isHidden = !screen.hasUndrawnContent
        }
    }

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
        guard column == .content, rows.indices.contains(table.selectedRow) else { return }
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
