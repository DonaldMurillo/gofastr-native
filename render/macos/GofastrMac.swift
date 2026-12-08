import AppKit

/// The app package's exported functions, as the generated host passes them.
/// `command` is the runtime's editor and draft protocol (see
/// docs/mobile-runtime.md); every screen is opened through it.
public struct GofastrMacBackend {
    let start: (String) throws -> Void
    let stop: () throws -> Void
    let root: () -> String
    let command: (String) throws -> String

    public init(
        start: @escaping (String) throws -> Void,
        stop: @escaping () throws -> Void,
        root: @escaping () -> String,
        command: @escaping (String) throws -> String
    ) {
        self.start = start
        self.stop = stop
        self.root = root
        self.command = command
    }
}

// MARK: - Wire format

// The subset of the nativeui wire format this renderer draws. The decoder
// ignores fields it does not use.

struct MacReply: Decodable {
    let version: Int
    let connection: String?
    let instance: String?
    let revision: Int?
    let screen: MacScreen?
    let response: MacResponse?
    let editor: MacEditor?
    let error: MacActionError?
}

struct MacEditor: Decodable {
    let baseline: [String: String]
    let values: [String: String]
    let dirty: Bool
    let pending: Bool
    let unknown: Bool
    let restored: Bool
    let draftStored: Bool
    let canLeave: Bool
    let fields: [String: String]?
    let message: String?
}

struct MacActionError: Decodable, LocalizedError {
    let code: String
    let message: String
    let fields: [String: String]?
    var errorDescription: String? { message }
}

struct MacResponse: Decodable {
    let version: Int
    let screen: MacScreen?
    let navigation: MacNavigation?
    let announcement: String?
    let saved: MacSaved?
}

struct MacNavigation: Decodable {
    let kind: String
    let route: String?
}

struct MacSaved: Decodable {
    let route: String
    let draftKey: String?
}

struct MacScreen: Decodable {
    var route: String
    let title: String
    let prompt: String?
    let text: String?
    let actions: [MacAction]?
    let list: MacList?
    let form: MacForm?
    let tabs: [MacTab]?
    let activeTab: String?
    let filePreview: MacPresent?
    let images: [MacPresent]?
    let attachments: [MacPresent]?
    let components: [MacPresent]?

    /// Whether the screen holds content this renderer does not draw yet.
    var hasUndrawnContent: Bool {
        filePreview != nil || images?.isEmpty == false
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

struct MacForm: Decodable {
    let fields: [MacField]
    let status: String?
    let draft: MacDraft?
    let style: String?
    let detailsTitle: String?

    var isDocument: Bool { style == "document" }
}

struct MacField: Decodable {
    let key: String
    let label: String
    let placeholder: String?
    let value: String
    let kind: String
    let style: String?
    let required: Bool?
    let disabled: Bool?
    let options: [MacOption]?
}

struct MacOption: Decodable {
    let value: String
    let label: String
    let disabled: Bool?
}

struct MacDraft: Decodable {
    let key: String
    let changed: String?
    let restored: String?
    let title: String?
    let message: String?
    let keepEditing: String?
    let keepDraft: String?
    let discard: String?
}

struct MacFailure: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

func decodeReply(_ json: String) throws -> MacReply {
    let reply = try JSONDecoder().decode(MacReply.self, from: Data(json.utf8))
    guard reply.version == 1 else { throw MacFailure(message: "The app answered with an unsupported protocol version.") }
    return reply
}

// MARK: - Decisions

/// Which column a screen belongs in. The Mac shows a list beside the item
/// it opens, as Mail and Notes do, instead of pushing one over the other.
enum MacColumn: Equatable {
    case content
    case detail
}

/// What an action's result does to the columns, kept apart from AppKit so
/// it can be tested. `from` is the column whose screen ran the action.
enum MacStep: Equatable {
    case show(String)
    case push(String)
    case pop(MacColumn)
    case replace(MacColumn)
    case reload
}

func macStep(for response: MacResponse, from column: MacColumn) -> MacStep {
    switch response.navigation?.kind {
    case "push", "sheet":
        guard let route = response.navigation?.route ?? response.screen?.route else { return .reload }
        // An action on the list opens its result beside it; an action on
        // the detail goes deeper in the detail.
        return column == .content ? .show(route) : .push(route)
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

/// The values a form opens with: its fields, then a restored draft over them.
func macInitialValues(_ form: MacForm, editor: MacEditor?) -> [String: String] {
    var values: [String: String] = [:]
    for field in form.fields { values[field.key] = field.value }
    for (key, value) in editor?.values ?? [:] where values[key] != nil { values[key] = value }
    return values
}

/// The line under a form: an error, then the draft's state, then the
/// form's own status.
func macFormStatus(_ form: MacForm, editor: MacEditor?, changed: Bool) -> String? {
    if let message = editor?.message, !message.isEmpty { return message }
    // A form without a draft (a text box to speak, say) has no draft state
    // to report.
    guard let draft = form.draft else { return form.status }
    let dirty = changed || editor?.dirty == true
    if dirty && editor?.restored == true, let restored = draft.restored { return restored }
    if dirty {
        if !changed && editor?.draftStored == false { return "Draft recovery is unavailable. Save before leaving." }
        return draft.changed ?? "Unsaved changes"
    }
    return form.status
}

/// The words of the prompt shown before leaving unsaved changes.
struct MacLeavePrompt: Equatable {
    let title: String
    let message: String
    let keepDraft: String
    let keepEditing: String
    let discard: String

    init(_ draft: MacDraft?) {
        func pick(_ value: String?, _ fallback: String) -> String { (value?.isEmpty == false ? value : nil) ?? fallback }
        title = pick(draft?.title, "Discard your changes?")
        message = pick(draft?.message, "Your changes haven’t been saved.")
        keepDraft = pick(draft?.keepDraft, "Keep Draft")
        keepEditing = pick(draft?.keepEditing, "Keep Editing")
        discard = pick(draft?.discard, "Discard Changes")
    }
}

// MARK: - Sessions

/// One open screen: the runtime's instance of it and, for a form, the live
/// editing buffer. The buffer stays here; Go sees it at checkpoints.
final class MacSession {
    let instance: String
    var screen: MacScreen
    var editor: MacEditor?
    var values: [String: String]
    /// Raised on every edit; the runtime rejects commands older than the
    /// newest it has seen.
    var revision = 0
    /// Edits made since the runtime last acknowledged a checkpoint.
    var changed = false
    var checkpoint: DispatchWorkItem?

    init(instance: String, screen: MacScreen, editor: MacEditor?) {
        self.instance = instance
        self.screen = screen
        self.editor = editor
        values = screen.form.map { macInitialValues($0, editor: editor) } ?? [:]
    }

    var isForm: Bool { screen.form != nil }
    var dirty: Bool { isForm && (changed || editor?.dirty == true) }
    var status: String? { screen.form.flatMap { macFormStatus($0, editor: editor, changed: changed) } }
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
    private var connection = ""
    private var contentSession: MacSession?
    private var detailStack: [MacSession] = []
    /// One request at a time. When it finishes, a request kept meanwhile
    /// runs, after the finished one's own follow-up has started.
    private var busy = false {
        didSet {
            if oldValue && !busy { DispatchQueue.main.async { self.runWaiting() } }
        }
    }
    private var waiting: (() -> Void)?
    private var closing = false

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
        detailItem.minimumThickness = 360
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
        content.onOpen = { [weak self] row in self?.select(row) }
        content.onRowAction = { [weak self] row, action in self?.perform(action.id, extra: ["row": row.id ?? ""], from: .content) }
        detail.onOpen = { [weak self] row in self?.push(row) }
        detail.onRowAction = { [weak self] row, action in self?.perform(action.id, extra: ["row": row.id ?? ""], from: .detail) }
        detail.onFieldChange = { [weak self] key, value in self?.edit(key, value, in: .detail) }
        content.onFieldChange = { [weak self] key, value in self?.edit(key, value, in: .content) }
        content.placeholder("Starting…")
        detail.placeholder("No Selection")
        installGoMenu()
        window.makeKeyAndOrderFront(nil)

        busy = true
        queue.async { [backend] in
            let result = Result { () -> String in
                try backend.start(directory)
                return backend.root()
            }
            DispatchQueue.main.async {
                switch result {
                case .success(let root): self.connect(root: root)
                case .failure(let error):
                    self.busy = false
                    self.content.placeholder(error.localizedDescription)
                }
            }
        }
    }

    /// Stops the backend. The host calls it when the app terminates.
    public func stop() {
        queue.sync { try? backend.stop() }
    }

    /// Asks an unsaved editor before the app quits. The host returns this
    /// from applicationShouldTerminate.
    public func shouldTerminate() -> NSApplication.TerminateReply {
        guard detailStack.last?.dirty == true || contentSession?.dirty == true else { return .terminateNow }
        leaveAll({ NSApp.reply(toApplicationShouldTerminate: true) },
                 cancelled: { NSApp.reply(toApplicationShouldTerminate: false) })
        return .terminateLater
    }

    private func connect(root: String) {
        let capabilities = ["navigation/v1": "available", "editor/v1": "available", "drafts/v1": "available",
                            "announcement/v1": "available"]
        command(["kind": "hello", "hello": ["minimum": 1, "maximum": 1, "renderer": "appkit", "capabilities": capabilities]]) { result in
            self.busy = false
            switch result {
            case .success(let reply) where reply.error == nil:
                self.connection = reply.connection ?? ""
                self.open(root, failed: { self.content.placeholder($0) }) { self.showContent($0) }
            case .success(let reply):
                self.content.placeholder(reply.error?.message ?? "Couldn’t start.")
            case .failure(let error):
                self.content.placeholder(error.localizedDescription)
            }
        }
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

    // MARK: Commands

    /// Sends one runtime command and hands the reply to done on the main thread.
    private func command(_ fields: [String: Any], done: @escaping (Result<MacReply, Error>) -> Void) {
        var payload = fields
        payload["version"] = 1
        payload["connection"] = connection
        queue.async { [backend] in
            let result = Result { () throws -> MacReply in
                let data = try JSONSerialization.data(withJSONObject: payload)
                return try decodeReply(backend.command(String(decoding: data, as: UTF8.self)))
            }
            DispatchQueue.main.async { done(result) }
        }
    }

    /// Sends a command for an open screen with its current buffer.
    private func send(_ session: MacSession, _ kind: String, extra: [String: Any] = [:], done: @escaping (Result<MacReply, Error>) -> Void) {
        var fields: [String: Any] = ["kind": kind, "instance": session.instance, "revision": session.revision, "values": session.values]
        fields.merge(extra) { _, new in new }
        command(fields, done: done)
    }

    /// Opens a screen instance. A failure goes to failed as a message.
    private func open(_ route: String, failed: @escaping (String) -> Void, done: @escaping (MacSession) -> Void) {
        guard !busy else {
            // A row or tab chosen while a request runs is kept, the latest
            // one only, and opened when the request finishes.
            waiting = { [weak self] in self?.open(route, failed: failed, done: done) }
            return
        }
        busy = true
        command(["kind": "open", "route": route, "values": [String: String]()]) { result in
            self.busy = false
            switch result {
            case .success(let reply):
                if let instance = reply.instance, let screen = reply.screen, reply.error == nil {
                    done(MacSession(instance: instance, screen: screen, editor: reply.editor))
                } else {
                    failed(reply.error?.message ?? "Couldn’t open this screen.")
                }
            case .failure(let error):
                failed(error.localizedDescription)
            }
        }
    }

    /// Runs the request kept while busy, once nothing else is running.
    private func runWaiting() {
        guard !busy, let next = waiting else { return }
        waiting = nil
        next()
    }

    private func close(_ session: MacSession) {
        session.checkpoint?.cancel()
        send(session, "close") { _ in }
    }

    // MARK: Columns

    private func showContent(_ session: MacSession) {
        if let old = contentSession, old !== session { close(old) }
        contentSession = session
        let screen = session.screen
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
        content.show(session)
        // A screen without a list has nothing to open beside it: it takes
        // the content column alone, unless it has opened something there.
        detailItem.isCollapsed = screen.list == nil && detailStack.isEmpty
        content.select(route: detailStack.first?.screen.route)
        refreshToolbar()
    }

    /// Replaces the detail stack, closing the screens it drops.
    private func setDetail(_ stack: [MacSession]) {
        for old in detailStack where !stack.contains(where: { $0 === old }) { close(old) }
        detailStack = stack
        if let top = stack.last {
            detail.show(top)
        } else {
            detail.placeholder("No Selection")
        }
        // A list-less screen hides the detail column until it opens
        // something there.
        detailItem.isCollapsed = stack.isEmpty && contentSession?.screen.list == nil
        content.select(route: stack.first?.screen.route)
        refreshToolbar()
    }

    private func openTab(_ tab: MacTab) {
        leaveAll({
            self.open(tab.route, failed: { self.fail(MacFailure(message: $0)) }) { session in
                self.setDetail([])
                self.showContent(session)
            }
        }, cancelled: {
            self.sidebar.select(self.contentSession?.screen.activeTab)
        })
    }

    /// Shows a row of the list in the detail column.
    private func select(_ row: MacRow) {
        guard row.opens, let destination = row.destination, detailStack.first?.screen.route != destination else { return }
        leaveDetail({ self.show(destination) }, cancelled: {
            self.content.select(route: self.detailStack.first?.screen.route)
        })
    }

    /// Opens route as the only screen in the detail column.
    private func show(_ route: String) {
        open(route, failed: { message in
            self.setDetail([])
            self.detail.placeholder(message)
        }) { self.setDetail([$0]) }
    }

    /// Opens a row of a detail list deeper in the detail column.
    private func push(_ row: MacRow) {
        guard row.opens, let destination = row.destination else { return }
        open(destination, failed: { self.fail(MacFailure(message: $0)) }) { self.setDetail(self.detailStack + [$0]) }
    }

    @objc func goBack(_ sender: Any?) {
        guard detailStack.count > 1, !busy else { return }
        leaveDetail { self.setDetail(Array(self.detailStack.dropLast())) }
    }

    /// Opens the list again after a change, keeping the selection.
    private func reloadContent(then next: @escaping () -> Void = {}) {
        // Only a list is reloaded: reopening a form would drop its buffer.
        guard let route = contentSession?.screen.route, contentSession?.isForm != true else { return next() }
        open(route, failed: { _ in next() }) {
            self.showContent($0)
            next()
        }
    }

    // MARK: Editing

    /// The pane showing session, if it is on screen.
    private func pane(_ session: MacSession) -> MacPaneController? {
        if detailStack.last === session { return detail }
        if contentSession === session { return content }
        return nil
    }

    private func edit(_ key: String, _ value: String, in column: MacColumn) {
        guard let session = session(column), session.isForm, session.values[key] != value else { return }
        session.values[key] = value
        session.revision += 1
        session.changed = true
        pane(session)?.showStatus(session)
        session.checkpoint?.cancel()
        // Go sees the buffer at most four times a second, not per keystroke.
        let work = DispatchWorkItem { [weak self, weak session] in
            guard let self, let session else { return }
            self.checkpoint(session)
        }
        session.checkpoint = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.25, execute: work)
    }

    private func checkpoint(_ session: MacSession) {
        session.checkpoint = nil
        let revision = session.revision
        send(session, "checkpoint") { result in
            guard case .success(let reply) = result, reply.error == nil, let editor = reply.editor,
                  reply.revision == session.revision else { return }
            session.editor = editor
            if revision == session.revision { session.changed = false }
            self.pane(session)?.showStatus(session)
        }
    }

    /// Asks the open editor whether it may close, and runs proceed when it
    /// may: at once when it has no unsaved changes, or after the person
    /// keeps or discards them. cancelled runs when they keep editing.
    private func leaveDetail(_ proceed: @escaping () -> Void, cancelled: @escaping () -> Void = {}) {
        leave(detailStack.last, proceed, cancelled: cancelled)
    }

    /// Leaves the detail editor, then a form in the content column.
    private func leaveAll(_ proceed: @escaping () -> Void, cancelled: @escaping () -> Void = {}) {
        leave(detailStack.last, { self.leave(self.contentSession, proceed, cancelled: cancelled) }, cancelled: cancelled)
    }

    private func leave(_ session: MacSession?, _ proceed: @escaping () -> Void, cancelled: @escaping () -> Void) {
        guard let top = session, top.dirty else { return proceed() }
        guard !busy else { return cancelled() }
        top.checkpoint?.cancel()
        top.revision += 1
        busy = true
        send(top, "leave") { result in
            self.busy = false
            guard case .success(let reply) = result, reply.error == nil, let editor = reply.editor else {
                self.notify(top, (try? result.get())?.error?.message ?? "Couldn’t check the draft.")
                return cancelled()
            }
            top.editor = editor
            top.changed = false
            if editor.pending || editor.unknown {
                self.notify(top, editor.message ?? "Wait for the save to finish before leaving.")
                return cancelled()
            }
            if editor.canLeave { return proceed() }
            self.confirmLeave(top, proceed: proceed, cancelled: cancelled)
        }
    }

    private func confirmLeave(_ session: MacSession, proceed: @escaping () -> Void, cancelled: @escaping () -> Void) {
        let words = MacLeavePrompt(session.screen.form?.draft)
        let alert = NSAlert()
        alert.messageText = words.title
        alert.informativeText = words.message
        // A form without a draft has nothing to keep: only stay or discard.
        var choices: [String] = []
        if session.screen.form?.draft != nil {
            alert.addButton(withTitle: words.keepDraft)
            choices.append("keep")
        }
        alert.addButton(withTitle: words.keepEditing).keyEquivalent = "\u{1b}"
        choices.append("")
        alert.addButton(withTitle: words.discard).hasDestructiveAction = true
        choices.append("discard")
        alert.beginSheetModal(for: window) { answer in
            let index = answer.rawValue - NSApplication.ModalResponse.alertFirstButtonReturn.rawValue
            let choice = choices.indices.contains(index) ? choices[index] : ""
            if choice.isEmpty { return cancelled() }
            self.choose(session, choice, proceed: proceed, cancelled: cancelled)
        }
    }

    private func choose(_ session: MacSession, _ choice: String, proceed: @escaping () -> Void, cancelled: @escaping () -> Void) {
        session.revision += 1
        busy = true
        send(session, "leave", extra: ["choice": choice]) { result in
            self.busy = false
            guard case .success(let reply) = result, reply.error == nil, let editor = reply.editor,
                  editor.canLeave, !editor.pending, !editor.unknown else {
                let message = (try? result.get())?.error?.message ?? "The draft could not be kept. Save it or try again."
                self.notify(session, message)
                return cancelled()
            }
            session.editor = editor
            proceed()
        }
    }

    // MARK: Actions

    private func session(_ column: MacColumn) -> MacSession? {
        column == .content ? contentSession : detailStack.last
    }

    private func perform(_ action: String, extra: [String: String], from column: MacColumn) {
        guard let session = session(column), !busy else { return }
        busy = true
        session.checkpoint?.cancel()
        session.checkpoint = nil
        let request = UUID().uuidString
        send(session, "action", extra: ["requestId": request, "action": action, "values": session.values.merging(extra) { $1 }]) { result in
            switch result {
            case .success(let reply) where reply.error != nil && reply.response == nil:
                self.busy = false
                session.editor = reply.editor ?? session.editor
                self.report(reply.error!, in: session, column: column)
            case .failure(let error):
                self.busy = false
                self.fail(error)
            default:
                self.complete(request, session: session, column: column, retries: 1)
            }
        }
    }

    /// Reads an action's settled result. The action itself never runs twice.
    private func complete(_ request: String, session: MacSession, column: MacColumn, retries: Int) {
        let sent = session.revision
        send(session, "complete", extra: ["requestId": request]) { result in
            guard case .success(let reply) = result else {
                self.busy = false
                return self.report(MacActionError(code: "unknown", message: "The outcome is unconfirmed. It was not retried; check what was saved.", fields: nil),
                                   in: session, column: column)
            }
            // An edit made while the request ran makes this reply describe
            // an older buffer. Asking again settles the result against the
            // newest one, so newer edits are neither reverted nor closed.
            let outdated = reply.error?.code == "stale" || (reply.error == nil && session.revision != sent)
            if outdated, retries > 0 {
                return self.complete(request, session: session, column: column, retries: retries - 1)
            }
            self.busy = false
            if outdated {
                return self.report(MacActionError(code: "unknown", message: "The result could not be confirmed for your newest edits. They are kept; check what was saved.", fields: nil),
                                   in: session, column: column)
            }
            if let editor = reply.editor { session.editor = editor }
            if let error = reply.error { return self.report(error, in: session, column: column) }
            guard let response = reply.response else { return }
            if let saved = response.saved { session.screen.route = saved.route }
            if let editor = reply.editor, session.isForm {
                session.changed = false
                // A clean editor shows the values Go saved, which may be
                // normalized; newer typing is never replaced.
                if !editor.dirty {
                    session.values = session.values.merging(editor.values) { $1 }
                    self.pane(session)?.setValues(session.values)
                }
                self.pane(session)?.showErrors([:])
                self.pane(session)?.showStatus(session)
            }
            if let announcement = response.announcement, !announcement.isEmpty {
                NSAccessibility.post(element: self.window as Any, notification: .announcementRequested,
                                     userInfo: [.announcement: announcement, .priority: NSAccessibilityPriorityLevel.high.rawValue])
            }
            self.apply(response, from: column, session: session)
        }
    }

    private func apply(_ response: MacResponse, from column: MacColumn, session: MacSession) {
        switch macStep(for: response, from: column) {
        case .show(let route):
            // The new item replaces the open one, which may have unsaved
            // changes to keep or discard first.
            leaveDetail { self.show(route) }
        case .push(let route):
            open(route, failed: { self.fail(MacFailure(message: $0)) }) { self.setDetail(self.detailStack + [$0]) }
        case .pop(.detail):
            let rest = Array(detailStack.dropLast())
            if rest.isEmpty, let saved = response.saved?.route {
                // On the Mac a saved item stays open beside the list rather
                // than closing, as the item it now is.
                setDetail([])
                reloadContent { self.show(saved) }
            } else {
                setDetail(rest)
                reloadContent()
            }
        case .pop(.content), .reload:
            if column == .detail, !session.isForm, detailStack.last === session {
                let route = session.screen.route
                reloadContent {
                    self.open(route, failed: { _ in }) { self.setDetail(Array(self.detailStack.dropLast()) + [$0]) }
                }
            } else {
                reloadContent()
            }
        case .replace(let target):
            if let screen = response.screen, !session.isForm {
                session.screen = screen
                if target == .content { showContent(session) } else if detailStack.last === session { detail.show(session) }
            }
            if target == .detail { reloadContent() }
        }
    }

    /// Shows a failed action: beside a form's fields, or as an alert.
    private func report(_ error: MacActionError, in session: MacSession, column: MacColumn) {
        if session.isForm, let pane = pane(session) {
            pane.showErrors(session.editor?.fields ?? error.fields ?? [:])
            notify(session, error.message)
        } else {
            fail(error)
        }
    }

    /// Shows message under the open form, or as an alert.
    private func notify(_ session: MacSession, _ message: String) {
        if session.isForm, let pane = pane(session) {
            pane.showMessage(message)
            NSAccessibility.post(element: window as Any, notification: .announcementRequested,
                                 userInfo: [.announcement: message, .priority: NSAccessibilityPriorityLevel.high.rawValue])
        } else {
            fail(MacFailure(message: message))
        }
    }

    private func fail(_ error: Error) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "Couldn’t Finish"
        alert.informativeText = error.localizedDescription
        if let window, window.attachedSheet == nil { alert.beginSheetModal(for: window) } else { alert.runModal() }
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
        macToolbarLayout(session(column)?.screen.actions ?? [])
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
        // Items carry the current screens' actions, so they are rebuilt
        // rather than reused.
        while !toolbar.items.isEmpty { toolbar.removeItem(at: 0) }
        for id in identifiers() { toolbar.insertItem(withItemIdentifier: id, at: toolbar.items.count) }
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
            perform(String(raw.dropFirst(Self.contentPrefix.count)), extra: [:], from: .content)
        } else if raw.hasPrefix(Self.detailPrefix) {
            perform(String(raw.dropFirst(Self.detailPrefix.count)), extra: [:], from: .detail)
        }
    }

    @objc private func runMenuAction(_ sender: NSMenuItem) {
        guard let pair = sender.representedObject as? [String], pair.count == 2 else { return }
        perform(pair[1], extra: [:], from: pair[0] == "content" ? .content : .detail)
    }

    public func toolbarAllowedItemIdentifiers(_ toolbar: NSToolbar) -> [NSToolbarItem.Identifier] { identifiers() }
    public func toolbarDefaultItemIdentifiers(_ toolbar: NSToolbar) -> [NSToolbarItem.Identifier] { [] }

    // MARK: Window

    public func windowShouldClose(_ sender: NSWindow) -> Bool {
        guard !closing, detailStack.last?.dirty == true || contentSession?.dirty == true else { return true }
        leaveAll {
            self.closing = true
            self.setDetail([])
            self.window.close()
        }
        return false
    }

    public func windowWillClose(_ notification: Notification) {
        NSApp.terminate(nil)
    }
}
