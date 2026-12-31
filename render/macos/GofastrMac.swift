import AppKit

/// The app package's exported functions, as the generated host passes them.
/// `command` is the runtime's editor and draft protocol (see
/// docs/mobile-runtime.md); every screen is opened through it.
public struct GofastrMacBackend {
    let start: (String) throws -> Void
    let stop: () throws -> Void
    let root: () -> String
    let command: (String) throws -> String
    let fileStreams: GofastrMacFileStreams?

    public init(
        start: @escaping (String) throws -> Void,
        stop: @escaping () throws -> Void,
        root: @escaping () -> String,
        command: @escaping (String) throws -> String,
        fileStreams: GofastrMacFileStreams? = nil
    ) {
        self.start = start
        self.stop = stop
        self.root = root
        self.command = command
        self.fileStreams = fileStreams
    }

    fileprivate func disconnect(_ connection: String) {
        let payload: [String: Any] = ["version": 1, "connection": connection, "kind": "disconnect"]
        guard let data = try? JSONSerialization.data(withJSONObject: payload) else { return }
        _ = try? command(String(decoding: data, as: UTF8.self))
    }
}

// MARK: - Wire format

// The subset of the nativeui wire format this renderer draws. The decoder
// ignores fields it does not use.

struct MacContract: Decodable {
    let capabilities: [String: String]?
    let operations: [String: [String]]?
}

struct MacReply: Decodable {
    let version: Int
    let connection: String?
    let contract: MacContract?
    let recoverableCloseDiscard: Bool?
    let instance: String?
    let revision: Int?
    let screen: MacScreen?
    let response: MacResponse?
    let editor: MacEditor?
    let error: MacActionError?
    let presentationId: String?
    let fileId: String?
    let serviceId: String?

    var acceptsSecondaryWindows: Bool {
        (contract?.capabilities?["secondary-windows/v1"] ?? "available") == "available"
    }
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

/// What a leave reply means for the form that asked. Typing that arrived
/// while the request was on its way keeps the form open: the reply
/// approved an older buffer.
enum MacLeaveOutcome: Equatable {
    case typed
    case wait(String)
    case leave
    case ask
}

func macLeaveOutcome(_ editor: MacEditor, sent: Int, current: Int) -> MacLeaveOutcome {
    if current != sent { return .typed }
    if editor.pending || editor.unknown { return .wait(editor.message ?? "Wait for the save to finish before leaving.") }
    return editor.canLeave ? .leave : .ask
}

let macTypedWhileLeaving = "You kept typing, so this form stayed open."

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
    let presentation: MacPresentation?
    let files: MacFiles?
    let service: MacServiceRequest?
}

/// A short task Go asks for: a confirmation, or a choice among options.
struct MacPresentation: Decodable {
    let id: String
    let kind: String
    let title: String
    let message: String?
    let choices: [MacChoice]
    let selection: MacOptions?
    let dismissible: Bool?
}

struct MacChoice: Decodable, Equatable {
    let id: String
    let label: String
    let role: String?
    let disabled: Bool?
}

struct MacOptions: Decodable {
    struct Option: Decodable {
        let id: String
        let label: String
        let detail: String?
        let disabled: Bool?
    }
    let options: [Option]
    let selected: [String]?
    let multiple: Bool?
    let max: Int?

    /// One option at most: radio buttons rather than checkboxes.
    var single: Bool { multiple != true || max == 1 }
}

/// A presentation's buttons in NSAlert order: the first is the default,
/// at the trailing edge, and a cancel choice comes last. A dismissible
/// presentation without one gets Cancel, answered with no choice.
/// Whether Return may answer with the first choice: not when it is
/// destructive or disabled.
func macAlertHasDefault(_ choices: [MacChoice]) -> Bool {
    guard let first = choices.first else { return false }
    return first.role != "destructive" && first.disabled != true
}

func macAlertChoices(_ presentation: MacPresentation) -> [MacChoice] {
    let cancels = presentation.choices.filter { $0.role == "cancel" }
    var choices = presentation.choices.filter { $0.role != "cancel" } + cancels
    if cancels.isEmpty, presentation.dismissible == true {
        choices.append(MacChoice(id: "", label: "Cancel", role: "cancel", disabled: false))
    }
    return choices
}

struct MacNavigation: Decodable {
    let kind: String
    let route: String?
}

struct MacSaved: Decodable {
    let route: String
    let draftKey: String?
}

struct MacViewFill: Decodable, Equatable {
    let solidHex: String?
}

struct MacScreenTheme: Decodable, Equatable {
    let appearance: String?
    let background: MacViewFill?
    let accentHex: String?
    let fullBleed: Bool?
    let sheetStyle: String?
}

func macParseHexColor(_ raw: String?) -> NSColor? {
    guard var hex = raw?.trimmingCharacters(in: .whitespacesAndNewlines), hex.hasPrefix("#") else { return nil }
    hex.removeFirst()
    guard hex.count == 6 || hex.count == 8, let value = UInt64(hex, radix: 16) else { return nil }
    if hex.count == 6 {
        let r = CGFloat((value >> 16) & 0xFF) / 255
        let g = CGFloat((value >> 8) & 0xFF) / 255
        let b = CGFloat(value & 0xFF) / 255
        return NSColor(srgbRed: r, green: g, blue: b, alpha: 1)
    }
    let r = CGFloat((value >> 24) & 0xFF) / 255
    let g = CGFloat((value >> 16) & 0xFF) / 255
    let b = CGFloat((value >> 8) & 0xFF) / 255
    let a = CGFloat(value & 0xFF) / 255
    return NSColor(srgbRed: r, green: g, blue: b, alpha: a)
}

struct MacScreen: Decodable {
    var route: String
    let title: String
    let prompt: String?
    let text: String?
    let richText: MacRichText?
    var theme: MacScreenTheme? = nil
    let actions: [MacAction]?
    let appMenu: [MacMenuGroup]?
    let list: MacList?
    let table: MacTable?
    let form: MacForm?
    let tabs: [MacTab]?
    let activeTab: String?
    let values: [String: String]?
    var progress: MacProgress?
    let notificationAreaMenu: [MacMenuEntry]?
    let fileDropAction: String?
    var filePreview: MacFilePreview?
    var images: [MacImagePreview]?
    var attachments: [MacAttachment]?
    var components: [MacMediaComponent]?

    /// Matches the Go collection query. Paging can add rows to the same query.
    var gridQuery: [String: String]? {
        guard let list, list.grid != nil else { return nil }
        var query: [String: String] = [:]
        if let key = list.searchKey, !key.isEmpty { query[key] = values?[key] ?? "" }
        for field in list.filters ?? [] { query[field.key] = field.value }
        return query
    }

    var hasUndrawnContent: Bool { components?.contains { $0.content == nil } == true }

    mutating func updateMedia(from screen: MacScreen) {
        progress = screen.progress
        filePreview = screen.filePreview
        images = screen.images
        attachments = screen.attachments
        components = screen.components
    }
}

struct MacTab: Decodable, Equatable {
    let id: String
    let label: String
    let route: String
    let icon: String?
}

struct MacAction: Decodable, Equatable {
    let id: String
    let label: String
    let icon: String?
    let primary: Bool?
    let shortcut: String?
    var disabled: Bool?
    var commit: Bool?
    var windowRoute: String?
}

struct MacList: Decodable {
    let grid: MacGridLayout?
    let header: String?
    let footer: String?
    let empty: String?
    let searchKey: String?
    let searchPlaceholder: String?
    let filters: [MacField]?
    let selection: MacListSelection?
    let paging: MacPaging?
    let reorderAction: String?
    let rows: [MacRow]
    let sections: [MacListSection]?

    private enum CodingKeys: String, CodingKey {
        case grid, header, footer, empty, searchKey, searchPlaceholder, filters, selection, paging, reorderAction, rows, sections
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        grid = try container.decodeIfPresent(MacGridLayout.self, forKey: .grid)
        header = try container.decodeIfPresent(String.self, forKey: .header)
        footer = try container.decodeIfPresent(String.self, forKey: .footer)
        empty = try container.decodeIfPresent(String.self, forKey: .empty)
        searchKey = try container.decodeIfPresent(String.self, forKey: .searchKey)
        searchPlaceholder = try container.decodeIfPresent(String.self, forKey: .searchPlaceholder)
        filters = try container.decodeIfPresent([MacField].self, forKey: .filters)
        selection = try container.decodeIfPresent(MacListSelection.self, forKey: .selection)
        paging = try container.decodeIfPresent(MacPaging.self, forKey: .paging)
        reorderAction = try container.decodeIfPresent(String.self, forKey: .reorderAction)
        rows = try container.decodeIfPresent([MacRow].self, forKey: .rows) ?? []
        sections = try container.decodeIfPresent([MacListSection].self, forKey: .sections)
    }

    /// The keys a reload of this list carries: its search, filters and page.
    var queryKeys: Set<String> {
        Set((filters ?? []).map(\.key) + [searchKey, paging?.key].compactMap { $0 }.filter { !$0.isEmpty })
    }

    /// The values a reload of this list sends.
    func queryValues(_ values: [String: String]) -> [String: String] {
        values.filter { queryKeys.contains($0.key) }
    }
}

struct MacListSelection: Decodable {
    let key: String?
    let selected: [String]?
    let maximum: Int?
}

struct MacPaging: Decodable {
    let key: String
    let next: String?
    let label: String?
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
    let readOnly: Bool?
    let options: [MacOption]?
    let number: MacNumberRange?
    let slider: MacSliderRange?

    var isSecureText: Bool { kind == "secure-text" }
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
    /// A window sheet over both, for a task the person finishes or dismisses.
    case sheet
}

/// What an action's result does to the columns, kept apart from AppKit so
/// it can be tested. `from` is the column whose screen ran the action.
enum MacStep: Equatable {
    case show(String)
    case push(String)
    case present(String)
    case pop(MacColumn)
    case replace(MacColumn)
    case reload
}

/// The routes an action's note stays on in the pane that ran it: the
/// screen it ran on, and the one it pushes there. A step that leaves the
/// pane (a pop) is handled by the pane it returns to.
func macNoteRoutes(_ step: MacStep, current: String) -> Set<String> {
    switch step {
    case .push(let route): return [current, route]
    case .pop: return []
    case .show, .present, .replace, .reload: return [current]
    }
}

func macStep(for response: MacResponse, from column: MacColumn) -> MacStep {
    switch response.navigation?.kind {
    case "push", "sheet":
        guard let route = response.navigation?.route ?? response.screen?.route else { return .reload }
        // A sheet opens over the window; inside a sheet it goes deeper.
        if response.navigation?.kind == "sheet" { return column == .sheet ? .push(route) : .present(route) }
        // An action on the list opens its result beside it; an action on
        // the detail or a sheet goes deeper there.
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
    case "add": return "plus"
    case "compose": return "square.and.pencil"
    case "info": return "info.circle"
    case "share": return "square.and.arrow.up"
    case "file": return "doc"
    case "photo": return "photo"
    case "audio": return "waveform"
    case "notes": return "note.text"
    case "settings": return "gearshape"
    case "refresh": return "arrow.clockwise"
    case "device": return "iphone"
    case "build": return "shippingbox"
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

/// The values a list reloads with after a search or filter change: the
/// list's query keys from the current values, with the page reset.
func macQuery(_ list: MacList, current: [String: String], changing key: String, to value: String) -> [String: String] {
    var query = list.queryValues(current)
    query[key] = value
    if let page = list.paging?.key, page != key { query[page] = "" }
    return query
}

/// One filter in the toolbar's Filter menu, with its choices.
struct MacFilterSection: Equatable {
    struct Choice: Equatable {
        let value: String
        let label: String
        let chosen: Bool
        let enabled: Bool
    }
    let key: String
    let title: String
    let choices: [Choice]
}

/// The list's filters as menu sections. A select lists its options with
/// the current one checked; a switch is one checkable item. Other kinds
/// are not offered in the menu.
func macFilterMenu(_ list: MacList?, values: [String: String]) -> [MacFilterSection] {
    (list?.filters ?? []).compactMap { field in
        guard field.disabled != true else { return nil }
        let current = values[field.key] ?? field.value
        switch field.kind {
        case "select", "combobox":
            let choices = (field.options ?? []).map {
                MacFilterSection.Choice(value: $0.value, label: $0.label, chosen: $0.value == current, enabled: $0.disabled != true)
            }
            return choices.isEmpty ? nil : MacFilterSection(key: field.key, title: field.label, choices: choices)
        case "toggle":
            let on = current == "true"
            return MacFilterSection(key: field.key, title: field.label,
                                    choices: [.init(value: on ? "false" : "true", label: field.label, chosen: on, enabled: true)])
        default:
            return nil
        }
    }
}

/// A row's identity for a menu that may outlive the list it was opened
/// on: its ID, or failing that its destination. A row with neither has no
/// stable identity and gets no menu.
func macRowKey(_ row: MacRow) -> String? {
    if let id = row.id, !id.isEmpty { return "id:" + id }
    if let destination = row.destination, !destination.isEmpty { return "to:" + destination }
    return nil
}

/// The selection value an action carries: the selected row IDs as JSON.
func macSelectionValue(_ ids: [String]) -> String {
    (try? JSONEncoder().encode(ids.sorted())).flatMap { String(data: $0, encoding: .utf8) } ?? "[]"
}

/// The values a form opens with: its fields, then a restored draft over them.
/// Secure text fields stay volatile and are never seeded from drafts.
func macInitialValues(_ form: MacForm, editor: MacEditor?) -> [String: String] {
    var values: [String: String] = [:]
    var fieldsByKey: [String: MacField] = [:]
    for field in form.fields where !field.isSecureText {
        values[field.key] = field.value
        fieldsByKey[field.key] = field
    }
    for (key, value) in editor?.values ?? [:] where values[key] != nil {
        if let field = fieldsByKey[key], field.disabled == true { continue }
        if let field = fieldsByKey[key], field.kind == "slider",
           let range = field.slider, !macIsValidSliderValue(value, range: range) {
            continue
        }
        values[key] = value
    }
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
    private(set) var instance: String
    var screen: MacScreen
    var editor: MacEditor?
    var values: [String: String]
    /// Volatile secure-text inputs kept outside `values`, checkpoints, drafts
    /// and continuations.
    private(set) var secureValues: [String: String] = [:]
    private var secureRevisions: [String: Int] = [:]
    private var secureRevision = 0
    var gridState: MacGridState?

    func keepGridState(from previous: MacSession?) {
        guard let previous, screen.route == previous.screen.route,
              let query = screen.gridQuery, query == previous.screen.gridQuery else { return }
        gridState = previous.gridState
    }

    func replaceScreen(_ next: MacScreen) {
        if screen.route != next.route || screen.gridQuery != next.gridQuery { gridState = nil }
        if next.list?.grid != nil { values = next.values ?? [:] }
        screen = next
    }

    /// Raised on every edit; the runtime rejects commands older than the
    /// newest it has seen.
    var revision = 0
    /// Edits made since the runtime last acknowledged a checkpoint.
    var changed = false
    var checkpoint: DispatchWorkItem?
    var handledServices: Set<String> = []
    var actionCommands = 0
    // Go keeps at most 64 action records. Leave room for continuations.
    var needsActionRenewal: Bool { actionCommands >= 48 }

    func renewInstance(_ instance: String) {
        self.instance = instance
        actionCommands = 0
        handledServices.removeAll()
    }
    /// The revision a leave was approved at. Typing after it, while the
    /// next screen opens, is checkpointed before the screen closes.
    var leftAt: Int?
    /// A list's search, filter or page change on its way to Go. It joins
    /// values only as the reopened screen's own values, so a failed read
    /// leaves the list, its Filter menu and its actions as they were.
    var pendingQuery: [String: String] = [:]
    /// Local table state kept while another screen is pushed over this session
    /// in the detail column or an app sheet, so Back restores order, selection
    /// and scroll position.
    var tableState: MacTableState?

    init(instance: String, screen: MacScreen, editor: MacEditor?) {
        self.instance = instance
        self.screen = screen
        self.editor = editor
        // A form edits its fields; a list keeps the values it was read
        // with, its search and filters among them.
        values = screen.form.map { macInitialValues($0, editor: editor) } ?? screen.values ?? [:]
    }

    var isForm: Bool { screen.form != nil }
    var dirty: Bool { isForm && (changed || editor?.dirty == true) }
    var status: String? { screen.form.flatMap { macFormStatus($0, editor: editor, changed: changed) } }

    func field(for key: String) -> MacField? {
        screen.form?.fields.first { $0.key == key }
    }

    func setSecureValue(_ key: String, _ value: String) {
        guard let field = field(for: key), field.isSecureText, field.disabled != true, field.readOnly != true else { return }
        // Swift string equality treats canonically equivalent spellings as equal.
        if (secureValues[key] ?? "").utf8.elementsEqual(value.utf8) { return }
        secureRevision += 1
        if value.isEmpty {
            secureValues.removeValue(forKey: key)
            secureRevisions.removeValue(forKey: key)
        } else {
            secureValues[key] = value
            secureRevisions[key] = secureRevision
        }
    }

    func snapshotSecureValues() -> [(key: String, value: String, revision: Int)] {
        secureValues.compactMap { key, value in
            guard let rev = secureRevisions[key] else { return nil }
            return (key: key, value: value, revision: rev)
        }
    }

    @discardableResult
    func clearSubmittedSecureValues(_ submitted: [(key: String, value: String, revision: Int)]) -> [String] {
        var cleared: [String] = []
        for entry in submitted where secureRevisions[entry.key] == entry.revision {
            secureValues.removeValue(forKey: entry.key)
            secureRevisions.removeValue(forKey: entry.key)
            cleared.append(entry.key)
        }
        return cleared
    }

    func clearAllSecureValues() {
        secureValues.removeAll()
        secureRevisions.removeAll()
    }
}

private struct MacPreviewOrigin {
    let session: MacSession
    let focus: MacPaneFocus
}

private final class MacSheetLayer {
    let controller: MacSheetController
    let window: MacHostWindow
    let origin: MacPreviewOrigin?
    var stack: [MacSession]
    var refreshOrigin = false

    init(controller: MacSheetController, window: MacHostWindow, session: MacSession, origin: MacPreviewOrigin?) {
        self.controller = controller
        self.window = window
        self.origin = origin
        stack = [session]
    }
}

// MARK: - Renderer

final class MacBackendLifetime {
    struct Ticket: Hashable {
        let window: ObjectIdentifier
        let id: String
    }
    let lock = NSLock()
    let commands = DispatchGroup()
    var stopped = false
    var settling = false
    var streams: [Ticket: MacFileStream] = [:]
    private var connections: [String] = []

    func registerConnection(_ connection: String) {
        lock.withLock { connections.append(connection) }
    }

    func beginDisconnect(_ connection: String) -> Bool {
        lock.withLock {
            guard !stopped || settling, let index = connections.firstIndex(of: connection) else { return false }
            commands.enter()
            connections.remove(at: index)
            return true
        }
    }

    func takeRemainingConnections() -> [String] {
        lock.withLock {
            defer { connections.removeAll() }
            return connections.reversed()
        }
    }
}

/// GofastrMacRenderer owns the app's window: a sidebar with the app's tabs,
/// a content column with the current list, and a detail column with the
/// item opened from it. Backend calls run on one serial queue; AppKit work
/// stays on the main thread.
public final class GofastrMacRenderer: NSObject, NSWindowDelegate, NSToolbarDelegate {
    let role: MacWindowRole
    private var ownedCoordinator: MacWindowCoordinator?
    private weak var parentCoordinator: MacWindowCoordinator?
    var coordinator: MacWindowCoordinator? { ownedCoordinator ?? parentCoordinator }
    private let backend: GofastrMacBackend
    private let filePanel: MacFilePanel
    private let services: MacDesktopServices
    private let share: MacShare
    private let statusItem: MacStatusItemController
    private let pdfWorker: MacPDFWorker
    private let pdfCoordinator = MacPDFCoordinator()
    private let printer: MacPrint
    private let isForeground: (NSWindow) -> Bool
    private let menuBar: NSMenu?
    private let lifetime: MacBackendLifetime
    private func streamKey(_ id: String) -> MacBackendLifetime.Ticket {
        .init(window: ObjectIdentifier(self), id: id)
    }
    private var isStopped: Bool { lifetime.lock.withLock { lifetime.stopped } }
    private let hooks: MacWindowHooks
    private let queue: DispatchQueue
    private var window: MacHostWindow!
    private let split = NSSplitViewController()
    private let sidebar = MacSidebarController()
    private let content = MacPaneController(column: .content)
    private let detail = MacPaneController(column: .detail)
    private var sidebarItem: NSSplitViewItem!
    private var detailItem: NSSplitViewItem!
    private var tabs: [MacTab] = []
    private var connection = ""
    private(set) var secondaryWindowsEnabled = false
    private(set) var recoverableCloseDiscard = false
    private var started = false
    private var contentSession: MacSession?
    private var detailStack: [MacSession] = []
    private var sheets: [MacSheetLayer] = []
    private var sheetStack: [MacSession] {
        get { sheets.last?.stack ?? [] }
        set { sheets.last?.stack = newValue }
    }
    private var sheet: MacSheetController? { sheets.last?.controller }
    private var sheetWindow: MacHostWindow? { sheets.last?.window }
    private var mediaOpening = false {
        didSet {
            if oldValue != mediaOpening { syncAppMenu() }
        }
    }
    private var previewActive: Bool { mediaOpening || sheets.last?.origin != nil }
    /// The count shown in the detail column while several rows are selected.
    private var selectionShown = 0
    private var searchItem: NSSearchToolbarItem?
    private var searchRoute: String?
    /// One request at a time. When it finishes, a request kept meanwhile
    /// runs, after the finished one's own follow-up has started.
    private var busy = false {
        didSet {
            updateFormBusy()
            if oldValue != busy { syncAppMenu() }
            if window != nil { syncFileDropTargets() }
            if oldValue && !busy { DispatchQueue.main.async { self.runWaiting() } }
        }
    }
    private var promptDepth = 0 {
        didSet {
            if oldValue != promptDepth { syncAppMenu() }
        }
    }

    private func updateFormBusy() {
        content.setBusy(busy)
        detail.setBusy(busy)
        for layer in sheets { layer.controller.pane.setBusy(busy) }
    }
    private var waiting: (() -> Void)? {
        didSet { syncStatusItem() }
    }
    private var closing = false {
        didSet {
            if oldValue != closing { syncAppMenu() }
        }
    }
    private var checkingClose = false { didSet { syncAppMenu() } }
    private var windowClosed = false
    private var dataDirectory = ""
    private var fileDropEnabled = false
    private var bookmarksEnabled = false
    private var folderImportEnabled = false
    private var dropBlockedByModal = false
    private var initialTitle = ""
    private var retiredSheets: [MacSession] = []
    private var serviceRetry: (session: MacSession, settle: () -> Void)?
    private var installedGoItem: NSMenuItem?
    private var appObservers: [NSObjectProtocol] = []
    private lazy var appMenu = MacAppMenuController(
        menuBar: { [weak self] in self?.activeMainMenu },
        isAvailable: { [weak self] in self?.isAppMenuAvailable == true },
        canDispatch: { [weak self] in self?.canDispatchAppMenu == true },
        onKeyEquivalent: { [weak self] event in
            guard let self, let window = self.window,
                  event.window == nil || event.window === window else { return false }
            return self.handleKeyEquivalent(in: window, event: event)
        },
        onAction: { [weak self] column, actionId, instance, route in
            self?.runMenuBarAction(column: column, actionId: actionId, instance: instance, route: route)
        }
    )

    public convenience init(backend: GofastrMacBackend) {
        self.init(backend: backend, filePanel: MacFilePanel())
    }

    init(backend: GofastrMacBackend, filePanel: MacFilePanel, services: MacDesktopServices = MacDesktopServices(),
         share: MacShare = MacShare(), printer: MacPrint = MacPrint(), pdfWorker: MacPDFWorker = MacPDFWorker(),
         statusBarHost: MacStatusBarHost = MacSystemStatusBarHost(),
         isForeground: @escaping (NSWindow) -> Bool = { NSApp.isActive && $0.isKeyWindow },
         menuBar: NSMenu? = nil,
         hooks: MacWindowHooks? = nil,
         terminateApp: @escaping () -> Void = { NSApp.terminate(nil) }) {
        var resolvedHooks = hooks ?? MacWindowHooks()
        if hooks == nil {
            resolvedHooks.terminate = terminateApp
            resolvedHooks.services = services
            resolvedHooks.isForeground = isForeground
        }
        self.role = .primary
        self.lifetime = MacBackendLifetime()
        self.backend = backend
        self.filePanel = filePanel
        self.services = services
        self.share = share
        self.pdfWorker = pdfWorker
        self.printer = printer
        self.isForeground = isForeground
        self.menuBar = menuBar
        self.statusItem = MacStatusItemController(host: statusBarHost)
        self.hooks = resolvedHooks
        self.queue = DispatchQueue(label: "dev.gofastr.macos.backend.primary")
        super.init()
        self.ownedCoordinator = MacWindowCoordinator(primary: self, backend: backend, hooks: resolvedHooks)
        statusItem.currentState = { [weak self] in self?.statusItemState() ?? .unavailable }
        statusItem.onShow = { [weak self] in self?.showWindowFromStatusItem() }
        statusItem.onAction = { [weak self] token in self?.performStatusItemAction(token) }
        statusItem.onClose = { [weak self] in self?.closeWindowFromStatusItem() }
    }

    deinit {
        let controller = statusItem
        if Thread.isMainThread {
            controller.uninstall()
        } else {
            DispatchQueue.main.async { controller.uninstall() }
        }
        for observer in appObservers { NotificationCenter.default.removeObserver(observer) }
    }

    init(role: MacWindowRole, coordinator: MacWindowCoordinator, primary: GofastrMacRenderer, backend: GofastrMacBackend,
         filePanel: MacFilePanel, services: MacDesktopServices, share: MacShare, hooks: MacWindowHooks) {
        self.role = role
        self.parentCoordinator = coordinator
        self.menuBar = primary.menuBar
        self.lifetime = primary.lifetime
        self.statusItem = MacStatusItemController(host: MacSystemStatusBarHost())
        self.printer = MacPrint()
        self.pdfWorker = MacPDFWorker()
        self.backend = backend
        self.filePanel = filePanel
        self.services = services
        self.share = share
        self.isForeground = hooks.isForeground
        self.hooks = hooks
        self.queue = DispatchQueue(label: "dev.gofastr.macos.backend.secondary.\(UUID().uuidString)")
        super.init()
    }

    var isStarted: Bool { started }
    var isClosingOrClosed: Bool { isStopped || closing || windowClosed }
    var isBusy: Bool { busy }
    var hasUnsavedEdits: Bool { anyDirty }
    var blocksAppClose: Bool { busy || previewActive || promptDepth > 0 || checkingClose || (window != nil && alertWindow.attachedSheet != nil) }
    var dataDirectoryPath: String { dataDirectory }
    var appTitle: String { initialTitle }
    var hostWindow: NSWindow? { window }
    var secondaryWindowRenderers: [GofastrMacRenderer] { coordinator?.secondaries.map(\.renderer) ?? [] }

    func ownsWindow(_ candidate: NSWindow?) -> Bool {
        var current = candidate
        while let currentWindow = current {
            if currentWindow === window || sheets.contains(where: { $0.window === currentWindow }) {
                return true
            }
            let parent = currentWindow.sheetParent
            current = parent === currentWindow ? nil : parent
        }
        return false
    }

    /// Opens the window and starts the backend with its data in directory.
    public func start(directory: String, title: String) {
        guard !isStopped else { return }
        dataDirectory = directory
        initialTitle = title
        buildWindow(title: title, autosave: true, anchorWindow: nil)
        content.placeholder("Starting…")
        detail.placeholder("No Selection")
        installGoMenu()
        window.makeKeyAndOrderFront(nil)
        statusItem.install(appName: title)
        syncAppMenu()

        busy = true
        queue.async { [backend] in
            guard !self.isStopped else { return }
            let result = Result { () -> String in
                try backend.start(directory)
                return backend.root()
            }
            DispatchQueue.main.async {
                guard !self.isStopped else { return }
                switch result {
                case .success(let root): self.connect(root: root)
                case .failure(let error):
                    self.busy = false
                    self.content.placeholder(error.localizedDescription)
                }
            }
        }
    }

    func startSecondary(directory: String, route: String, title: String, anchorWindow: NSWindow?,
                        ready: @escaping (Result<Void, Error>) -> Void) {
        dataDirectory = directory
        initialTitle = title
        buildWindow(title: title, autosave: false, anchorWindow: anchorWindow)
        content.placeholder("Opening…")
        detail.placeholder("No Selection")
        busy = true
        sendHello { result, advertisedSecondary in
            self.busy = false
            guard !self.windowClosed else {
                return ready(.failure(MacFailure(message: "The window closed before opening.")))
            }
            switch result {
            case .success(let reply) where reply.error == nil:
                let negotiated = advertisedSecondary && reply.acceptsSecondaryWindows
                self.connection = reply.connection ?? ""
                self.recoverableCloseDiscard = reply.recoverableCloseDiscard == true
                self.secondaryWindowsEnabled = negotiated
                guard negotiated, !self.connection.isEmpty else {
                    return ready(.failure(MacFailure(message: "Secondary windows are unavailable in this app.")))
                }
                self.open(route, failed: { message in
                    ready(.failure(MacFailure(message: message)))
                }) { session in
                    guard !self.windowClosed else {
                        self.close(session)
                        return ready(.failure(MacFailure(message: "The window closed before opening.")))
                    }
                    self.started = true
                    self.showContent(session)
                    ready(.success(()))
                }
            case .success(let reply):
                ready(.failure(MacFailure(message: reply.error?.message ?? "Couldn’t open this window.")))
            case .failure(let error):
                ready(.failure(error))
            }
        }
    }

    func presentReadyWindow() {
        guard !windowClosed, let window else { return }
        if let target = content.initialFocusView {
            window.initialFirstResponder = target
            window.makeFirstResponder(target)
        }
        window.makeKeyAndOrderFront(nil)
    }

    func activateWindow() {
        guard !windowClosed, let window else { return }
        if window.isMiniaturized { window.deminiaturize(nil) }
        window.makeKeyAndOrderFront(nil)
    }

    private func buildWindow(title: String, autosave: Bool, anchorWindow: NSWindow?) {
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
        if autosave { split.splitView.autosaveName = "GofastrColumns" }

        window = MacHostWindow(contentRect: NSRect(x: 0, y: 0, width: 1040, height: 660),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                          backing: .buffered, defer: false)
        window.onKeyEquivalent = { [weak self] sender, event in
            self?.handleKeyEquivalent(in: sender, event: event) ?? false
        }
        window.title = title
        window.minSize = NSSize(width: 640, height: 420)
        window.delegate = self
        window.isReleasedWhenClosed = false
        window.contentViewController = split
        window.setContentSize(NSSize(width: 1040, height: 660))
        let toolbarPrefix = autosave ? "GofastrToolbar" : "GofastrSecondaryToolbar"
        let toolbar = NSToolbar(identifier: "\(toolbarPrefix).\(UUID().uuidString)")
        toolbar.delegate = self
        toolbar.displayMode = .iconOnly
        toolbar.allowsUserCustomization = false
        window.toolbar = toolbar
        window.toolbarStyle = .unified
        window.titlebarSeparatorStyle = .automatic
        if autosave {
            if !window.setFrameUsingName("GofastrMain") { window.center() }
            window.setFrameAutosaveName("GofastrMain")
        } else if let anchorWindow {
            let origin = anchorWindow.cascadeTopLeft(from: .zero)
            window.cascadeTopLeft(from: origin)
        } else {
            window.center()
        }

        sidebar.onSelect = { [weak self] tab in self?.openTab(tab) }
        content.onOpen = { [weak self] row in self?.select(row) }
        content.onSelectRows = { [weak self] rows in self?.selectionChanged(rows) }
        content.onLoadMore = { [weak self] in self?.loadMore(.content) }
        detail.onLoadMore = { [weak self] in self?.loadMore(.detail) }
        content.onRowAction = { [weak self] row, action in self?.perform(action.id, extra: ["row": row.id ?? ""], from: .content) }
        detail.onOpen = { [weak self] row in self?.push(row) }
        detail.onRowAction = { [weak self] row, action in self?.perform(action.id, extra: ["row": row.id ?? ""], from: .detail) }
        detail.onFieldChange = { [weak self] key, value in self?.edit(key, value, in: .detail) }
        content.onFieldChange = { [weak self] key, value in self?.edit(key, value, in: .content) }
        connectMedia(content)
        connectMedia(detail)
        connectTable(content)
        connectTable(detail)
        connectDrop(content)
        connectDrop(detail)
        observeApplicationActivity()
        NotificationCenter.default.addObserver(self, selector: #selector(updateFileDropModalState),
                                               name: NSApplication.didUpdateNotification, object: NSApp)
    }

    /// Cancels AppKit transfers and releases pending tickets before stopping the backend.
    public func stop() {
        guard role == .primary else { return }
        let shouldStop = lifetime.lock.withLock {
            guard !lifetime.stopped else { return false }
            lifetime.stopped = true
            return true
        }
        guard shouldStop else { return }

        let tearDown = {
            NotificationCenter.default.removeObserver(self, name: NSApplication.didUpdateNotification, object: NSApp)
            self.waiting = nil
            self.syncFileDropTargets()
            self.filePanel.cancelAll()
            self.cancelWindowServices()
            self.services.cleanup()
            self.ownedCoordinator?.closeAllSecondariesImmediately()
            self.window?.toolbar?.delegate = nil
            self.window?.toolbar = nil
            self.clearMedia()
            self.teardownMenus()
            self.statusItem.uninstall()
        }
        if Thread.isMainThread {
            lifetime.settling = true
            tearDown()
            disconnectConnection(sync: !busy)
            lifetime.settling = false
        } else {
            DispatchQueue.main.async(execute: tearDown)
        }
        lifetime.commands.wait()

        queue.sync {
            for connection in lifetime.takeRemainingConnections() {
                backend.disconnect(connection)
            }
            let remaining = lifetime.lock.withLock {
                let streams = Array(lifetime.streams.values)
                lifetime.streams.removeAll()
                return streams
            }
            for stream in remaining {
                stream.cancel(onlyIfClaimed: true)
                stream.discard()
            }
            self.services.cleanup()
            try? backend.stop()
        }
    }

    /// Asks an unsaved editor before the app quits. The host returns this
    /// from applicationShouldTerminate.
    public func shouldTerminate() -> NSApplication.TerminateReply {
        guard !busy else { return .terminateCancel }
        if windowClosed, ownedCoordinator?.secondaries.isEmpty != false { return .terminateNow }
        guard !blocksAppClose, ownedCoordinator?.hasBusyOrBlockedSecondary != true,
              ownedCoordinator?.isClosingAll != true else { return .terminateCancel }
        guard anyDirty || ownedCoordinator?.hasAnyDirtySecondary == true else { return .terminateNow }
        if let coordinator = ownedCoordinator {
            coordinator.requestPrimaryClose(proceed: {
                self.closing = true
                self.hooks.replyTerminate(true)
            }, cancelled: {
                self.hooks.replyTerminate(false)
            })
            return .terminateLater
        }
        leaveAll({ self.hooks.replyTerminate(true) },
                 cancelled: { self.hooks.replyTerminate(false) })
        return .terminateLater
    }

    private func sendHello(done: @escaping (Result<MacReply, Error>, Bool) -> Void) {
        let capabilities = ["navigation/v1": "available", "editor/v1": "available", "drafts/v1": "available",
                            "announcement/v1": "available", "presentation/v1": "available", "sheets/v1": "available",
                            "files/v1": "available", "pdf-preview/v1": "available", "clipboard/v1": "available",
                            "open-url/v1": "available", "sharing/v1": "available", "print/v1": "available",
                            "sectioned-list/v1": "available", "list-reorder/v1": "available", "grid/v1": "available",
                            "rich-text/v1": "available", "number-field/v1": "available", "secure-text-field/v1": "available",
                            "slider/v1": "available", "progress/v1": "available", "table/v1": "available",
                            "secondary-windows/v1": "available"]
        var operations = ["clipboard/v1": ["read", "write", "read-image", "write-image", "read-files", "write-files"],
                          "open-url/v1": ["open"], "sharing/v1": ["text", "files"],
                          "print/v1": ["pdf"]]
        if backend.fileStreams != nil { operations["files/v1"] = ["stream", "drop", "bookmarks"] }
        if backend.fileStreams?.finishMultiImport != nil {
            operations["files/v1"]?.append("multi-import")
            operations["files/v1"]?.append("folder-import")
        }
        let hello: [String: Any] = ["minimum": 1, "maximum": 1, "renderer": "appkit", "capabilities": capabilities,
                                    "components": [MacMediaComponent.name], "operations": operations]
        func negotiate(_ payload: [String: Any], secondary: Bool, drop: Bool, bookmarks: Bool, folderImport: Bool) {
            command(["kind": "hello", "hello": payload], advertisesSecondaryWindows: secondary) { result in
                var fallback = payload
                if secondary, case .success(let reply) = result,
                   reply.error?.message == "nativeui: invalid capability \"secondary-windows/v1\"" {
                    var legacy = (fallback["capabilities"] as? [String: String]) ?? capabilities
                    legacy.removeValue(forKey: "secondary-windows/v1")
                    fallback["capabilities"] = legacy
                    return negotiate(fallback, secondary: false, drop: drop, bookmarks: bookmarks, folderImport: folderImport)
                }
                if case .success(let reply) = result, let message = reply.error?.message,
                   let currentOperations = fallback["operations"] as? [String: [String]],
                   let downgraded = Self.downgradeClipboardHelloOperations(currentOperations, for: message) {
                    fallback["operations"] = downgraded
                    return negotiate(fallback, secondary: secondary, drop: drop, bookmarks: bookmarks, folderImport: folderImport)
                }
                if folderImport,
                   let currentOperations = fallback["operations"] as? [String: [String]],
                   let downgraded = Self.downgradeFolderImportHelloOperations(currentOperations, for: result) {
                    fallback["operations"] = downgraded
                    return negotiate(fallback, secondary: secondary, drop: drop, bookmarks: bookmarks, folderImport: false)
                }
                if bookmarks,
                   let currentOperations = fallback["operations"] as? [String: [String]],
                   let downgraded = Self.downgradeBookmarkHelloOperations(currentOperations, for: result) {
                    fallback["operations"] = downgraded
                    return negotiate(fallback, secondary: secondary, drop: drop, bookmarks: false, folderImport: folderImport)
                }
                if drop && macShouldDowngradeFileDrop(result) {
                    var fallbackOperations = (fallback["operations"] as? [String: [String]]) ?? operations
                    fallbackOperations["files/v1"] = ["stream"]
                    fallback["operations"] = fallbackOperations
                    return negotiate(fallback, secondary: secondary, drop: false, bookmarks: false, folderImport: false)
                }
                if case .success(let reply) = result, reply.error == nil {
                    self.fileDropEnabled = macContractSupportsFileDrop(reply.contract, advertised: drop)
                    self.bookmarksEnabled = macContractSupportsBookmarks(reply.contract, advertised: bookmarks)
                    self.folderImportEnabled = macContractSupportsFolderImport(reply.contract, advertised: folderImport)
                }
                done(result, secondary)
            }
        }
        negotiate(
            hello,
            secondary: true,
            drop: backend.fileStreams != nil,
            bookmarks: backend.fileStreams != nil,
            folderImport: backend.fileStreams?.finishMultiImport != nil
        )
    }

    private static func downgradeFolderImportHelloOperations(
        _ operations: [String: [String]],
        for result: Result<MacReply, Error>
    ) -> [String: [String]]? {
        guard let current = operations["files/v1"], current.contains("folder-import") else { return nil }
        let shouldDowngrade: Bool
        switch result {
        case .success(let reply):
            guard let error = reply.error, error.code == "protocol" || error.code == "invalid_request" else {
                return nil
            }
            let msg = error.message
            if (msg.contains(#""drop""#) || msg.contains(#""bookmarks""#) ||
                msg == "nativeui: document bookmarks require streamed files" ||
                msg == "nativeui: file drop requires streamed files") &&
                !msg.contains(#""folder-import""#) {
                return nil
            }
            shouldDowngrade = msg.contains(#""folder-import""#) ||
                msg.contains(#""files/v1""#) ||
                msg == "nativeui: folder import requires streamed files" ||
                macShouldDowngradeFileDrop(result)
        case .failure(let error):
            shouldDowngrade = error.localizedDescription == "nativeui: invalid command"
        }
        guard shouldDowngrade else { return nil }
        let filtered = current.filter { $0 != "folder-import" }
        var next = operations
        next["files/v1"] = filtered.isEmpty ? nil : filtered
        return next
    }

    private static func downgradeBookmarkHelloOperations(
        _ operations: [String: [String]],
        for result: Result<MacReply, Error>
    ) -> [String: [String]]? {
        guard let current = operations["files/v1"], current.contains("bookmarks") else { return nil }
        let shouldDowngrade: Bool
        switch result {
        case .success(let reply):
            guard let error = reply.error, error.code == "protocol" || error.code == "invalid_request" else {
                return nil
            }
            let msg = error.message
            if msg.contains(#""drop""#) && !msg.contains(#""bookmarks""#) {
                return nil
            }
            shouldDowngrade = msg.contains(#""bookmarks""#) ||
                msg.contains(#""files/v1""#) ||
                msg == "nativeui: document bookmarks require streamed files" ||
                macShouldDowngradeFileDrop(result)
        case .failure(let error):
            shouldDowngrade = error.localizedDescription == "nativeui: invalid command"
        }
        guard shouldDowngrade else { return nil }
        let filtered = current.filter { $0 != "bookmarks" }
        var next = operations
        next["files/v1"] = filtered.isEmpty ? nil : filtered
        return next
    }

    private static func downgradeClipboardHelloOperations(
        _ operations: [String: [String]],
        for message: String
    ) -> [String: [String]]? {
        guard let current = operations["clipboard/v1"], !current.isEmpty else { return nil }
        let genericInvalid = message == #"nativeui: invalid operation for capability "clipboard/v1""# ||
            message == #"nativeui: invalid operations for capability "clipboard/v1""#
        guard genericInvalid || message.contains(#""clipboard/v1""#) else { return nil }
        let mentionsReadFiles = message.contains(#""read-files""#)
        let mentionsWriteFiles = message.contains(#""write-files""#)
        var next = operations
        if mentionsReadFiles && !mentionsWriteFiles {
            let filtered = current.filter { $0 != "read-files" }
            guard filtered.count != current.count else { return nil }
            next["clipboard/v1"] = filtered.isEmpty ? nil : filtered
            return next
        }
        if mentionsWriteFiles && !mentionsReadFiles {
            let filtered = current.filter { $0 != "write-files" }
            guard filtered.count != current.count else { return nil }
            next["clipboard/v1"] = filtered.isEmpty ? nil : filtered
            return next
        }
        guard genericInvalid || (mentionsReadFiles && mentionsWriteFiles) else { return nil }
        if current.contains("read-files") || current.contains("write-files") {
            let filtered = current.filter { $0 != "read-files" && $0 != "write-files" }
            next["clipboard/v1"] = filtered.isEmpty ? nil : filtered
            return next
        }
        if current.contains("read-image") || current.contains("write-image") {
            let filtered = current.filter { $0 != "read-image" && $0 != "write-image" }
            next["clipboard/v1"] = filtered.isEmpty ? nil : filtered
            return next
        }
        next.removeValue(forKey: "clipboard/v1")
        return next
    }

    private func connect(root: String) {
        sendHello { result, advertisedSecondary in
            self.busy = false
            switch result {
            case .success(let reply) where reply.error == nil:
                self.connection = reply.connection ?? ""
                self.recoverableCloseDiscard = reply.recoverableCloseDiscard == true
                self.secondaryWindowsEnabled = advertisedSecondary && reply.acceptsSecondaryWindows
                self.open(root, failed: { self.content.placeholder($0) }) {
                    self.started = true
                    self.showContent($0)
                }
            case .success(let reply):
                self.content.placeholder(reply.error?.message ?? "Couldn’t start.")
            case .failure(let error):
                self.content.placeholder(error.localizedDescription)
            }
        }
    }

    private var activeMainMenu: NSMenu? { menuBar ?? NSApp.mainMenu }

    /// Adds a Go menu with Back (⌘[) to the host's main menu.
    private func installGoMenu() {
        guard let main = activeMainMenu, main.item(withTitle: "Go") == nil else { return }
        let menu = NSMenu(title: "Go")
        let back = menu.addItem(withTitle: "Back", action: #selector(goBackFromMenu(_:)), keyEquivalent: "[")
        back.target = self
        let item = NSMenuItem(title: "Go", action: nil, keyEquivalent: "")
        item.submenu = menu
        main.insertItem(item, at: min(2, main.items.count))
        installedGoItem = item
    }

    private func observeApplicationActivity() {
        guard appObservers.isEmpty else { return }
        let center = NotificationCenter.default
        let names: [Notification.Name] = [
            NSApplication.didBecomeActiveNotification,
            NSApplication.didResignActiveNotification,
        ]
        appObservers = names.map { name in
            center.addObserver(forName: name, object: NSApp, queue: .main) { [weak self] _ in
                self?.syncAppMenu()
            }
        }
    }

    private func teardownMenus() {
        for observer in appObservers { NotificationCenter.default.removeObserver(observer) }
        appObservers.removeAll()
        appMenu.clear()
        window?.onKeyEquivalent = nil
        for layer in sheets { layer.window.onKeyEquivalent = nil }
        if let goItem = installedGoItem {
            if let submenu = goItem.submenu {
                for entry in submenu.items {
                    entry.target = nil
                    entry.action = nil
                }
                submenu.removeAllItems()
            }
            goItem.submenu = nil
            goItem.menu?.removeItem(goItem)
            installedGoItem = nil
        }
    }

    /// The top screen in the main window under any sheet: detail when open,
    /// otherwise content.
    private var topMainScreen: (column: MacColumn, session: MacSession)? {
        if let top = detailStack.last { return (.detail, top) }
        if let list = contentSession { return (.content, list) }
        return nil
    }

    private var isAppMenuAvailable: Bool {
        guard let window, !isStopped, !windowClosed, !closing, !busy, !mediaOpening,
              promptDepth == 0, sheets.isEmpty, window.attachedSheet == nil,
              !window.isMiniaturized, window.isVisible, isForeground(window) else { return false }
        return topMainScreen != nil
    }

    private var canDispatchAppMenu: Bool {
        isAppMenuAvailable && !macIsComposingText(in: window)
    }

    private func syncAppMenu() {
        syncStatusItem()
        guard !isClosingOrClosed, coordinator?.menuOwner === self else {
            appMenu.clear()
            return
        }
        guard let top = topMainScreen else {
            appMenu.sync(binding: nil, available: false, enabled: false)
            return
        }
        let groups = macValidatedAppMenu(top.session.screen.appMenu, actions: top.session.screen.actions)
        if groups.isEmpty {
            appMenu.sync(binding: nil, available: false, enabled: false)
            return
        }
        let shortcuts = macActionShortcutsByID(top.session.screen.actions, blocked: appMenu.standardChords)
        let binding = MacAppMenuBinding(
            instance: top.session.instance,
            route: top.session.screen.route,
            column: top.column,
            groups: groups,
            shortcuts: shortcuts
        )
        let available = isAppMenuAvailable
        appMenu.sync(binding: binding, available: available, enabled: available && !macIsComposingText(in: window))
    }

    private func runMenuBarAction(column: MacColumn, actionId: String, instance: String, route: String) {
        guard canDispatchAppMenu, let top = topMainScreen,
              top.column == column, top.session.instance == instance, top.session.screen.route == route,
              top.session.screen.actions?.contains(where: { $0.id == actionId }) == true else { return }
        perform(actionId, extra: [:], from: column)
    }

    private func focusedShortcutColumn() -> MacColumn? {
        guard let window else { return nil }
        let responder = window.firstResponder
        if !detailItem.isCollapsed, !detailStack.isEmpty {
            if responder === detail || macResponder(responder, isInside: detail.view) { return .detail }
            if responder === content || macResponder(responder, isInside: content.view) { return .content }
            if let searchField = searchItem?.searchField, macResponder(responder, isInside: searchField) { return .content }
            return nil
        }
        if !sidebarItem.isCollapsed, responder === sidebar || macResponder(responder, isInside: sidebar.view) {
            return nil
        }
        return contentSession != nil ? .content : nil
    }

    private func handleKeyEquivalent(in senderWindow: MacHostWindow, event: NSEvent) -> Bool {
        guard !macIsStandardTextEditingEvent(event),
              let shortcut = MacShortcut.from(event: event),
              !appMenu.standardChords.contains(shortcut) else { return false }
        guard !macIsComposingText(in: senderWindow) else { return false }
        guard !isStopped, !windowClosed, !closing, !busy, !mediaOpening, promptDepth == 0,
              senderWindow.attachedSheet == nil, !senderWindow.isMiniaturized,
              senderWindow.isVisible, isForeground(senderWindow) else { return false }

        let target: (column: MacColumn, session: MacSession)?
        if !sheets.isEmpty {
            guard senderWindow === sheetWindow, let session = sheetStack.last else { return false }
            target = (.sheet, session)
        } else {
            guard senderWindow === window else { return false }
            if let column = focusedShortcutColumn(), let session = session(column) {
                target = (column, session)
            } else {
                target = nil
            }
        }

        if let target,
           let actionId = macScreenShortcutActions(target.session.screen.actions, blocked: appMenu.standardChords)[shortcut] {
            if event.isARepeat { return true }
            perform(actionId, extra: [:], from: target.column)
            return true
        }
        return false
    }

    @objc private func goBackFromMenu(_ sender: Any?) {
        let target = ownedCoordinator?.activeRenderer(for: NSApp.keyWindow) ?? self
        target.goBack(sender)
    }

    func openSecondaryWindow(route: String, ready: ((Result<GofastrMacRenderer, Error>) -> Void)? = nil) {
        guard let coordinator else {
            let error = MacFailure(message: "Secondary windows are unavailable in this app.")
            if let ready { ready(.failure(error)) } else { fail(error) }
            return
        }
        coordinator.openSecondary(route: route, requestedBy: self) { [weak self] result in
            if let ready {
                ready(result)
                return
            }
            if case .failure(let error) = result, let self, !self.windowClosed {
                self.fail(MacFailure(message: "Could not open another window. " + error.localizedDescription))
            }
        }
    }

    // MARK: Commands

    /// Sends one runtime command and hands the reply to done on the main thread.
    private func command(_ fields: [String: Any], retryTransport: Bool = false,
                         advertisesSecondaryWindows: Bool = false,
                         preparePayload: ((inout [String: Any]) -> Void)? = nil,
                         onQueueReply: ((Result<MacReply, Error>) -> Void)? = nil,
                         done: @escaping (Result<MacReply, Error>) -> Void) {
        let settling = lifetime.settling && fields["kind"] as? String == "service-result"
        guard !isStopped || settling else { return }
        var payload = fields
        payload["version"] = 1
        payload["connection"] = connection
        let directory = dataDirectory
        queue.async(group: lifetime.commands) { [backend] in
            guard !self.isStopped || settling else { return }
            var outgoing = payload
            preparePayload?(&outgoing)
            let result = Result { () throws -> MacReply in
                let data = try JSONSerialization.data(withJSONObject: outgoing)
                let wire = String(decoding: data, as: UTF8.self)
                do {
                    return try decodeReply(backend.command(wire))
                } catch where retryTransport && !self.isStopped {
                    // Only for commands that Go can deduplicate. Retrying here
                    // keeps a later editor checkpoint behind this exact payload.
                    return try decodeReply(backend.command(wire))
                }
            }
            onQueueReply?(result)
            if advertisesSecondaryWindows, case .success(let reply) = result, reply.error == nil,
               reply.acceptsSecondaryWindows, let connection = reply.connection, !connection.isEmpty {
                self.lifetime.registerConnection(connection)
            }
            if case .success(let reply) = result, reply.error == nil, reply.response?.files?.usesStreamBridge == true,
               let id = reply.fileId, !id.isEmpty, let bridge = backend.fileStreams {
                let stream = MacFileStream(bridge, id: id, directory: directory)
                let streamKey = self.streamKey(id)
                self.lifetime.lock.withLock {
                    if self.lifetime.streams[streamKey] == nil { self.lifetime.streams[streamKey] = stream }
                }
            }
            DispatchQueue.main.async {
                guard !self.isStopped else { return }
                done(result)
            }
        }
    }

    /// Sends a command for an open screen with its current buffer.
    private func send(_ session: MacSession, _ kind: String, extra: [String: Any] = [:], retryTransport: Bool = false,
                      preparePayload: ((inout [String: Any]) -> Void)? = nil,
                      onQueueReply: ((Result<MacReply, Error>) -> Void)? = nil,
                      done: @escaping (Result<MacReply, Error>) -> Void) {
        switch kind {
        case "action", "respond", "file-result", "service-result": session.actionCommands += 1
        default: break
        }
        var fields: [String: Any] = ["kind": kind, "instance": session.instance, "revision": session.revision, "values": session.values]
        fields.merge(extra) { _, new in new }
        command(fields, retryTransport: retryTransport, preparePayload: preparePayload, onQueueReply: onQueueReply, done: done)
    }

    /// Opens a screen instance. A failure goes to failed as a message.
    /// values is read when the request is sent, so a search typed while
    /// another request runs is not lost.
    private func open(_ route: String, values: @escaping () -> [String: String] = { [:] },
                      failed: @escaping (String) -> Void, done: @escaping (MacSession) -> Void) {
        guard !busy else {
            // A row or tab chosen while a request runs is kept, the latest
            // one only, and opened when the request finishes.
            waiting = { [weak self] in self?.open(route, values: values, failed: failed, done: done) }
            return
        }
        busy = true
        command(["kind": "open", "route": route, "values": values()]) { result in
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
        guard !isStopped, !busy else { return }
        if windowClosed {
            if role == .primary { hooks.terminate() }
            return
        }
        for session in retiredSheets { close(session) }
        retiredSheets.removeAll()
        guard let next = waiting else { return }
        waiting = nil
        next()
    }

    private func close(_ session: MacSession) {
        session.checkpoint?.cancel()
        session.clearAllSecureValues()
        if session.isForm, let left = session.leftAt, session.revision != left {
            // Typed after leaving was approved, while the next screen
            // opened: the newer text reaches the draft before the close.
            // Commands run in order on one queue.
            send(session, "checkpoint") { _ in }
        }
        send(session, "close") { _ in }
    }

    // MARK: Columns

    private func showContent(_ session: MacSession, reloading: Bool = false) {
        if reloading { session.keepGridState(from: contentSession) }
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
        // A mounted list reconciles keyed rows itself. Legacy rows without
        // IDs can still follow the open detail by destination.
        let followDetailRoute = !content.isShowingSameList(as: screen) ||
            content.selectedRows.contains { $0.id?.isEmpty != false }
        content.show(session)
        if let target = content.initialFocusView {
            window.initialFirstResponder = target
        }
        // A screen without a list has nothing to open beside it: it takes
        // the content column alone, unless it has opened something there.
        detailItem.isCollapsed = screen.list == nil && detailStack.isEmpty
        if let open = detailStack.first {
            if followDetailRoute { content.select(route: open.screen.route) }
        } else {
            showSelectionCount()
        }
        refreshToolbar()
        syncWindowChrome()
        syncAppMenu()
        syncFileDropTargets()
    }

    /// While several rows are selected the detail column counts them.
    private func showSelectionCount() {
        let count = content.selectedRows.count
        if count > 1 {
            detail.placeholder("\(count) Items Selected")
        } else if selectionShown > 1 {
            detail.placeholder("No Selection")
        }
        selectionShown = count > 1 ? count : 0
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
        // An emptied column keeps the list's selection, which may be
        // several rows.
        if let first = stack.first {
            selectionShown = 0
            content.select(route: first.screen.route)
        }
        refreshToolbar()
        syncWindowChrome()
        syncAppMenu()
        syncFileDropTargets()
    }

    private func openTab(_ tab: MacTab) {
        guard !previewActive else { return sidebar.select(contentSession?.screen.activeTab) }
        leaveAll({
            self.open(tab.route, failed: { self.fail(MacFailure(message: $0)) }) { session in
                self.setDetail([])
                self.showContent(session)
            }
        }, cancelled: {
            self.sidebar.select(self.contentSession?.screen.activeTab)
        })
    }

    /// Follows the list's selection: one row opens beside it, several are
    /// counted there.
    private func selectionChanged(_ rows: [MacRow]) {
        if rows.count > 1 {
            leaveDetail({
                self.setDetail([])
                self.showSelectionCount()
            }, cancelled: {
                self.content.select(route: self.detailStack.first?.screen.route, restoringCancelledSelection: true)
            })
        } else if let row = rows.first {
            select(row)
        } else if detailStack.isEmpty {
            showSelectionCount()
        }
    }

    /// Shows a row of the list in the detail column.
    private func select(_ row: MacRow) {
        guard !previewActive, row.opens, let destination = row.destination, detailStack.first?.screen.route != destination else { return }
        leaveDetail({ self.show(destination) }, cancelled: {
            self.content.select(route: self.detailStack.first?.screen.route, restoringCancelledSelection: true)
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
        guard !previewActive, row.opens, let destination = row.destination else { return }
        open(destination, failed: { self.fail(MacFailure(message: $0)) }) { self.setDetail(self.detailStack + [$0]) }
    }

    @objc func goBack(_ sender: Any?) {
        guard !busy, !windowClosed, !closing, !mediaOpening, promptDepth == 0,
              alertWindow.attachedSheet == nil, !macIsComposingText(in: alertWindow) else { return }
        if sheetWindow != nil {
            guard sheetStack.count > 1 else { return }
            return leave(sheetStack.last, {
                if let top = self.sheetStack.popLast() { self.close(top) }
                self.showSheet()
            }, cancelled: {})
        }
        guard detailStack.count > 1 else { return }
        leaveDetail {
            self.setDetail(Array(self.detailStack.dropLast()))
            if let top = self.detailStack.last, top.isForm { self.refreshMedia(top) }
        }
    }

    /// Opens the list again after a change, keeping the selection.
    private func reloadContent(then next: @escaping () -> Void = {}) {
        // Only a list is reloaded: reopening a form would drop its buffer.
        guard let route = contentSession?.screen.route, contentSession?.isForm != true else { return next() }
        open(route, values: { self.listQuery(self.contentSession) }, failed: { _ in next() }) {
            self.showContent($0, reloading: true)
            next()
        }
    }

    /// The values a list reopens with: its search, filters and page.
    private func listQuery(_ session: MacSession?) -> [String: String] {
        guard let session, let list = session.screen.list else { return [:] }
        return list.queryValues(session.values)
    }

    /// Reads a list again with one query value changed: a search, a filter
    /// or the next page. A search or filter starts from the first page.
    private func requery(_ column: MacColumn, key: String, value: String) {
        guard allowsInteraction(in: column), let session = session(column), let list = session.screen.list else { return }
        let current = session.values.merging(session.pendingQuery) { $1 }
        session.pendingQuery.merge(macQuery(list, current: current, changing: key, to: value)) { $1 }
        let route = session.screen.route
        // A newer search typed while this one waits replaces it, and the
        // values are read when it is sent; the result goes to whichever
        // screen of the same list is showing by then.
        open(route, values: { list.queryValues(session.values).merging(session.pendingQuery) { $1 } }, failed: { message in
            session.pendingQuery = [:]
            if let pane = self.pane(session) { pane.show(session) }
            self.fail(MacFailure(message: message))
        }) { fresh in
            switch column {
            case .content:
                guard self.contentSession?.screen.route == route else { return self.close(fresh) }
                self.showContent(fresh, reloading: true)
            case .detail:
                guard let old = self.detailStack.last, old.screen.route == route else { return self.close(fresh) }
                fresh.keepGridState(from: old)
                self.setDetail(Array(self.detailStack.dropLast()) + [fresh])
            case .sheet:
                guard let old = self.sheetStack.last, old.screen.route == route else { return self.close(fresh) }
                fresh.keepGridState(from: old)
                self.sheetStack[self.sheetStack.count - 1] = fresh
                self.close(old)
                self.showSheet()
            }
        }
    }

    private func loadMore(_ column: MacColumn) {
        guard allowsInteraction(in: column), let session = session(column), let paging = session.screen.list?.paging, let next = paging.next, !next.isEmpty else { return }
        pane(session)?.pagingStarted()
        requery(column, key: paging.key, value: next)
    }

    // MARK: Sheets

    /// Presents route as a window sheet.
    private func present(_ route: String) {
        open(route, failed: { self.fail(MacFailure(message: $0)) }) { session in
            if self.sheetWindow != nil {
                self.sheetStack.append(session)
                return self.showSheet()
            }
            self.beginSheet(session, on: self.window)
        }
    }

    private func beginSheet(_ session: MacSession, on owner: NSWindow, origin: MacPreviewOrigin? = nil) {
        let controller = MacSheetController()
        // A covered sheet stays mounted. Its callbacks may only act on
        // the controller that currently owns the sheet commands.
        let active = { [weak self, weak controller] () -> GofastrMacRenderer? in
            guard let self, let controller, self.sheet === controller else { return nil }
            return self
        }
        controller.onAction = { id in active()?.perform(id, extra: [:], from: .sheet) }
        controller.onBack = { active()?.goBack(nil) }
        controller.onCancel = { active()?.cancelSheet() }
        controller.pane.onOpen = { row in active()?.pushSheet(row) }
        controller.pane.onLoadMore = { active()?.loadMore(.sheet) }
        controller.pane.onRowAction = { row, action in
            active()?.perform(action.id, extra: ["row": row.id ?? ""], from: .sheet)
        }
        controller.pane.onFieldChange = { key, value in active()?.edit(key, value, in: .sheet) }
        controller.pane.canInteractTable = { active()?.allowsTableInteraction(in: .sheet) == true }
        controller.pane.onOpenTableRow = { destination in active()?.openTableDestination(destination, from: .sheet) }
        controller.pane.onTableSelectionChange = { ids in
            guard let renderer = active(), let session = renderer.session(.sheet),
                  let key = session.screen.table?.selection?.key, !key.isEmpty else { return }
            session.values[key] = macSelectionValue(ids)
        }
        connectMedia(controller.pane)
        connectDrop(controller.pane, active: active)
        let sheetWindow = MacHostWindow(contentViewController: controller)
        sheetWindow.styleMask = [.titled, .resizable]
        sheetWindow.contentMinSize = NSSize(width: 420, height: 260)
        sheetWindow.onKeyEquivalent = { [weak self] sender, event in
            self?.handleKeyEquivalent(in: sender, event: event) ?? false
        }
        sheets.append(MacSheetLayer(controller: controller, window: sheetWindow, session: session, origin: origin))
        showSheet()
        syncStatusItem()
        owner.beginSheet(sheetWindow) { [weak self, weak owner, weak sheetWindow] _ in
            if let sheetWindow { self?.sheetEnded(sheetWindow) }
            guard let owner, self?.alertWindow === owner, owner.attachedSheet == nil else { return }
            origin?.focus.restore(in: owner)
        }
        syncAppMenu()
        syncFileDropTargets()
    }

    private func showSheet() {
        guard let sheet, let top = sheetStack.last else { return }
        sheet.pane.show(top)
        sheet.configure(top, canGoBack: sheetStack.count > 1, isPreview: sheets.last?.origin != nil)
        sheetWindow?.title = top.screen.title
        syncAppMenu()
        syncFileDropTargets()
    }

    private func pushSheet(_ row: MacRow) {
        guard allowsInteraction(in: .sheet), row.opens, let destination = row.destination else { return }
        open(destination, failed: { self.fail(MacFailure(message: $0)) }) { session in
            guard self.sheetWindow != nil else { return self.close(session) }
            self.sheetStack.append(session)
            self.showSheet()
        }
    }

    /// Cancel or Escape: each form in the sheet with changes asks first.
    private func cancelSheet() {
        guard !busy, allowsInteraction(in: .sheet) else { return }
        leaveSheet({ self.endSheet() }, cancelled: {})
    }

    /// Leaves every screen in the sheet, top first. A form further down
    /// with unsaved changes is brought to the top before it asks.
    /// below limits the search to screens not yet asked about: a kept draft
    /// is still unsaved, and must not be asked about twice.
    private func leaveSheet(below limit: Int? = nil, _ proceed: @escaping () -> Void, cancelled: @escaping () -> Void) {
        let end = min(limit ?? sheetStack.count, sheetStack.count)
        guard let index = sheetStack[..<end].lastIndex(where: { $0.dirty }) else { return proceed() }
        if index < sheetStack.count - 1 {
            for above in sheetStack[(index + 1)...] { close(above) }
            sheetStack.removeSubrange((index + 1)...)
            showSheet()
        }
        leave(sheetStack[index], { self.leaveSheet(below: index, proceed, cancelled: cancelled) }, cancelled: cancelled)
    }

    /// Takes the top sheet down without remounting the pane beneath it.
    private func endSheet() {
        guard let layer = sheets.popLast() else { return }
        layer.window.onKeyEquivalent = nil
        layer.controller.pane.media.clear()
        for session in layer.stack { close(session) }
        layer.window.sheetParent?.endSheet(layer.window)
        syncFileDropTargets()
        if layer.refreshOrigin, let origin = layer.origin { refreshMedia(origin.session) }
        syncAppMenu()
    }

    private func sheetEnded(_ window: NSWindow) {
        filePanel.ownerLost(window)
        printer.ownerLost(window)
        guard let index = sheets.firstIndex(where: { $0.window === window }) else {
            syncAppMenu()
            return
        }
        let removed = Array(sheets[index...])
        sheets.removeSubrange(index...)
        // A platform dismissal can take the owner away during a file copy,
        // share or print. Settle the task before closing its instance in Go.
        retiredSheets += removed.flatMap(\.stack)
        for layer in removed {
            layer.window.onKeyEquivalent = nil
            layer.controller.pane.media.clear()
            share.ownerLost(layer.window)
            printer.ownerLost(layer.window)
        }
        for layer in removed.reversed() { layer.window.sheetParent?.endSheet(layer.window) }
        if let pending = serviceRetry, retiredSheets.contains(where: { $0 === pending.session }) {
            serviceRetry = nil
            busy = false
        }
        syncAppMenu()
        syncFileDropTargets()
        runWaiting()
    }

    // MARK: Media

    private func allowsInteraction(in column: MacColumn) -> Bool {
        guard !mediaOpening else { return false }
        if column == .sheet { return sheetWindow?.attachedSheet == nil && sheetWindow != nil }
        return sheetWindow == nil && window.attachedSheet == nil
    }

    private func allowsTableInteraction(in column: MacColumn) -> Bool {
        !busy && !windowClosed && allowsInteraction(in: column)
    }

    private func connectTable(_ pane: MacPaneController) {
        let column = pane.column
        pane.canInteractTable = { [weak self] in self?.allowsTableInteraction(in: column) == true }
        pane.onOpenTableRow = { [weak self] destination in self?.openTableDestination(destination, from: column) }
        pane.onTableSelectionChange = { [weak self] ids in
            guard let self, let session = self.session(column),
                  let key = session.screen.table?.selection?.key, !key.isEmpty else { return }
            session.values[key] = macSelectionValue(ids)
        }
    }

    private func openTableDestination(_ destination: String, from column: MacColumn) {
        guard allowsTableInteraction(in: column), !destination.isEmpty else { return }
        switch column {
        case .content:
            guard !(detailStack.count == 1 && detailStack.first?.screen.route == destination) else { return }
            leaveDetail { self.show(destination) }
        case .detail:
            open(destination, failed: { self.fail(MacFailure(message: $0)) }) { self.setDetail(self.detailStack + [$0]) }
        case .sheet:
            open(destination, failed: { self.fail(MacFailure(message: $0)) }) { session in
                guard self.sheetWindow != nil else { return self.close(session) }
                self.sheetStack.append(session)
                self.showSheet()
            }
        }
    }

    private func canInteract(in column: MacColumn) -> Bool {
        !busy && !windowClosed && allowsInteraction(in: column)
    }

    private func connectMedia(_ pane: MacPaneController) {
        let column = pane.column
        pane.media.pdfWorker = pdfWorker
        pane.media.pdfCoordinator = pdfCoordinator
        pane.canSelectRows = { [weak self] in self?.allowsInteraction(in: column) == true }
        pane.canInteract = { [weak self] in self?.canInteract(in: column) == true }
        pane.onReorder = { [weak self] payload in self?.reorder(payload, from: column) }
        pane.media.onOpen = { [weak self] button, route in self?.openMedia(route, card: button, in: column) }
    }

    private func reorder(_ payload: MacReorderPayload, from column: MacColumn) {
        guard canInteract(in: column), let session = session(column),
              session.screen.list?.reorderAction == payload.action else { return }
        pane(session)?.expectFocusAfterReload(rowID: payload.rowID)
        perform(payload.action, extra: payload.extraValues, from: column)
    }

    private func openMedia(_ route: String, card: NSButton, in column: MacColumn) {
        guard !busy, waiting == nil, allowsInteraction(in: column),
              let source = session(column), let owner = card.window, owner === alertWindow,
              pane(source)?.media.contains(card) == true else { return }
        if source.editor?.pending == true || source.editor?.unknown == true {
            return notify(source, "Resolve the pending or unconfirmed save before opening this attachment.")
        }
        let origin = MacPreviewOrigin(session: source, focus: MacPaneFocus(window: owner, card: card))
        let revision = source.revision
        mediaOpening = true

        func current() -> Bool {
            session(column) === source && pane(source)?.media.contains(card) == true &&
                owner === alertWindow && owner.attachedSheet == nil
        }
        func show() {
            open(route, failed: { message in
                self.mediaOpening = false
                if current() { self.notify(source, message) }
            }) { preview in
                self.mediaOpening = false
                guard current() else { return self.close(preview) }
                guard source.revision == revision else {
                    self.close(preview)
                    return self.notify(source, "You kept typing. Open the attachment again when ready.")
                }
                self.beginSheet(preview, on: owner, origin: origin)
            }
        }

        guard source.dirty else { return show() }
        source.checkpoint?.cancel()
        source.checkpoint = nil
        busy = true
        send(source, "checkpoint") { result in
            self.busy = false
            guard current() else { self.mediaOpening = false; return }
            guard source.revision == revision else {
                self.mediaOpening = false
                return self.notify(source, "You kept typing. Open the attachment again when ready.")
            }
            guard case .success(let reply) = result, reply.error == nil, let editor = reply.editor,
                  !editor.pending, !editor.unknown, !editor.dirty || editor.draftStored else {
                self.mediaOpening = false
                return self.notify(source, "Save your changes before opening this attachment. The draft could not be kept.")
            }
            source.editor = editor
            source.changed = false
            self.pane(source)?.showStatus(source)
            show()
        }
    }

    private func paneForOrigin(_ source: MacSession) -> MacPaneController? {
        if let covered = sheets.dropLast().last, covered.stack.last === source { return covered.controller.pane }
        return pane(source)
    }

    private func refreshMedia(_ source: MacSession) {
        command(["kind": "render-media", "instance": source.instance]) { result in
            guard case .success(let reply) = result, reply.error == nil, let screen = reply.screen,
                  source.screen.route == screen.route, let pane = self.pane(source) else { return }
            source.screen.updateMedia(from: screen)
            pane.showMedia(source)
        }
    }

    // MARK: Editing

    /// The pane showing session, if it is on screen.
    private func pane(_ session: MacSession) -> MacPaneController? {
        if let sheet, sheetStack.last === session { return sheet.pane }
        if detailStack.last === session { return detail }
        if contentSession === session { return content }
        return nil
    }

    private func edit(_ key: String, _ value: String, in column: MacColumn) {
        guard let session = session(column), session.isForm,
              let field = session.field(for: key), field.disabled != true, field.readOnly != true else { return }
        if field.isSecureText {
            session.setSecureValue(key, value)
            return
        }
        if field.kind == "slider", let range = field.slider, !macIsValidSliderValue(value, range: range) {
            return
        }
        guard session.values[key] != value else { return }
        session.values[key] = value
        session.revision += 1
        session.changed = true
        pane(session)?.showStatus(session)
        session.checkpoint?.cancel()
        if let retry = serviceRetry, retry.session === session {
            serviceRetry = nil
            return retry.settle()
        }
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

    /// Leaves an editor in a sheet, then the detail editor, then a form in
    /// the content column.
    private func leaveAll(_ proceed: @escaping () -> Void, cancelled: @escaping () -> Void = {}) {
        leaveSheet({
            self.leave(self.detailStack.last, { self.leave(self.contentSession, proceed, cancelled: cancelled) }, cancelled: cancelled)
        }, cancelled: cancelled)
    }

    private var closeSessions: [MacSession] {
        Array(sheetStack.reversed()) + [detailStack.last, contentSession].compactMap { $0 }
    }

    private var anyDirty: Bool { closeSessions.contains { $0.dirty } }

    func unapprovedCloseSession(_ approvals: [MacCloseApproval]) -> MacSession? {
        closeSessions.first { session in
            session.dirty && !approvals.contains { $0.matches(session) }
        }
    }

    /// The window an alert attaches to: the sheet when one is up.
    private var alertWindow: NSWindow { sheetWindow ?? window }

    private func leave(_ session: MacSession?, _ proceed: @escaping () -> Void,
                       cancelled: @escaping () -> Void, deferDiscard: (() -> Void)? = nil) {
        guard !busy else { return cancelled() }
        guard let top = session, top.dirty else { return proceed() }
        top.checkpoint?.cancel()
        top.revision += 1
        let sent = top.revision
        busy = true
        send(top, "leave") { result in
            self.busy = false
            guard case .success(let reply) = result, reply.error == nil, let editor = reply.editor else {
                self.notify(top, (try? result.get())?.error?.message ?? "Couldn’t check the draft.")
                return cancelled()
            }
            let outcome = macLeaveOutcome(editor, sent: sent, current: top.revision)
            if outcome == .typed {
                // The newer typing has its own checkpoint coming.
                self.notify(top, macTypedWhileLeaving)
                return cancelled()
            }
            top.editor = editor
            top.changed = false
            switch outcome {
            case .wait(let message):
                self.notify(top, message)
                cancelled()
            case .leave:
                top.leftAt = top.revision
                proceed()
            case .ask, .typed:
                self.confirmLeave(top, proceed: proceed, cancelled: cancelled, deferDiscard: deferDiscard)
            }
        }
    }

    private func confirmLeave(_ session: MacSession, proceed: @escaping () -> Void,
                              cancelled: @escaping () -> Void, deferDiscard: (() -> Void)?) {
        let words = MacLeavePrompt(session.screen.form?.draft)
        let hasDraft = session.screen.form?.draft != nil
        let revision = session.revision
        let finish: (String) -> Void = { choice in
            guard !choice.isEmpty, !self.busy else { return cancelled() }
            guard session.revision == revision else {
                self.notify(session, macTypedWhileLeaving)
                return cancelled()
            }
            if choice == "discard", let deferDiscard { return deferDiscard() }
            self.choose(session, choice, proceed: proceed, cancelled: cancelled)
        }
        if let askLeave = hooks.askLeave {
            askLeave(alertWindow, words, hasDraft, finish)
            return
        }
        let alert = NSAlert()
        alert.messageText = words.title
        alert.informativeText = words.message
        // A form without a draft has nothing to keep: only stay or discard.
        var choices: [String] = []
        if hasDraft {
            alert.addButton(withTitle: words.keepDraft)
            choices.append("keep")
        }
        alert.addButton(withTitle: words.keepEditing).keyEquivalent = "\u{1b}"
        choices.append("")
        alert.addButton(withTitle: words.discard).hasDestructiveAction = true
        choices.append("discard")
        promptDepth += 1
        alert.beginSheetModal(for: alertWindow) { answer in
            self.promptDepth = max(0, self.promptDepth - 1)
            DispatchQueue.main.async { self.syncAppMenu() }
            self.syncFileDropTargets()
            let index = answer.rawValue - NSApplication.ModalResponse.alertFirstButtonReturn.rawValue
            let choice = choices.indices.contains(index) ? choices[index] : ""
            finish(choice)
        }
        syncFileDropTargets()
    }

    private func choose(_ session: MacSession, _ choice: String, proceed: @escaping () -> Void, cancelled: @escaping () -> Void) {
        session.revision += 1
        let sent = session.revision
        busy = true
        send(session, "leave", extra: ["choice": choice]) { result in
            self.busy = false
            guard case .success(let reply) = result, reply.error == nil, let editor = reply.editor,
                  editor.canLeave, !editor.pending, !editor.unknown else {
                let message = (try? result.get())?.error?.message ?? "The draft could not be kept. Save it or try again."
                self.notify(session, message)
                return cancelled()
            }
            if macLeaveOutcome(editor, sent: sent, current: session.revision) == .typed {
                self.notify(session, macTypedWhileLeaving)
                return cancelled()
            }
            session.editor = editor
            session.leftAt = session.revision
            proceed()
        }
    }

    // MARK: Actions

    private func session(_ column: MacColumn) -> MacSession? {
        switch column {
        case .content: return contentSession
        case .detail: return detailStack.last
        case .sheet: return sheetStack.last
        }
    }

    private func perform(_ action: String, extra: [String: String], from column: MacColumn) {
        guard !busy, !isClosingOrClosed, allowsInteraction(in: column), let session = session(column) else { return }
        if extra["row"] == nil,
           let screenAction = session.screen.actions?.first(where: { $0.id == action }),
           let route = screenAction.windowRoute, !route.isEmpty {
            openSecondaryWindow(route: route)
            return
        }
        if session.needsActionRenewal, serviceRetry?.session !== session,
           session.editor?.pending != true, session.editor?.unknown != true {
            return renewActionSession(session, in: column) { self.perform(action, extra: extra, from: column) }
        }
        var extra = extra
        // An action on a list or grid acts on its selected rows.
        if let key = session.screen.list?.selection?.key, !key.isEmpty,
           let activePane = pane(session), activePane.sendsPaneSelection {
            extra[key] = macSelectionValue(activePane.selectedRows.compactMap(\.id))
        }
        if let key = session.screen.table?.selection?.key, !key.isEmpty, let pane = pane(session) {
            extra[key] = macSelectionValue(pane.selectedTableRowIDs)
        }
        busy = true
        session.checkpoint?.cancel()
        session.checkpoint = nil
        let request = UUID().uuidString
        let baseValues = session.values.merging(extra) { $1 }
        let secureSnapshot = session.snapshotSecureValues()
        var actionValues = baseValues
        for entry in secureSnapshot { actionValues[entry.key] = entry.value }
        send(session, "action", extra: ["requestId": request, "action": action, "values": actionValues]) { result in
            switch result {
            case .success(let reply) where reply.error != nil && reply.response == nil:
                self.busy = false
                session.editor = reply.editor ?? session.editor
                self.report(reply.error!, in: session, column: column)
            case .failure(let error):
                self.busy = false
                self.pane(session)?.clearPendingFocus()
                self.fail(error)
            default:
                if case .success(let reply) = result, reply.error == nil, !secureSnapshot.isEmpty {
                    let cleared = session.clearSubmittedSecureValues(secureSnapshot)
                    self.pane(session)?.clearSecureFields(keys: cleared)
                }
                self.complete(request, session: session, column: column, values: baseValues, retries: 1)
            }
        }
    }

    /// Renew the Go instance behind the existing controls and keep subsequent
    /// actions on the live editing buffer. Reopening the route runs its Go
    /// screen loader again.
    private func renewActionSession(_ session: MacSession, in column: MacColumn, then next: @escaping () -> Void) {
        let previous = session.instance
        let reopen = {
            self.open(session.screen.route, values: { self.listQuery(session) },
                      failed: { self.report(MacActionError(code: "expired", message: $0, fields: nil), in: session, column: column) }) { fresh in
                guard !self.windowClosed, self.session(column) === session else { return self.close(fresh) }
                guard fresh.instance != previous else {
                    return self.report(MacActionError(code: "protocol", message: "The screen could not be renewed.", fields: nil),
                                       in: session, column: column)
                }
                session.renewInstance(fresh.instance)
                if session.isForm, let editor = fresh.editor {
                    session.editor = editor
                    session.changed = session.values != editor.values
                    self.pane(session)?.showStatus(session)
                }
                self.syncStatusItem()
                self.command(["kind": "close", "instance": previous]) { _ in }
                next()
            }
        }
        guard session.isForm else { return reopen() }
        session.checkpoint?.cancel()
        session.checkpoint = nil
        busy = true
        send(session, "checkpoint") { result in
            self.busy = false
            guard !self.windowClosed, self.session(column) === session else { return }
            guard case .success(let reply) = result, reply.error == nil,
                  reply.editor?.pending != true, reply.editor?.unknown != true else {
                let message = (try? result.get())?.error?.message ?? "The draft could not be kept before renewing the screen."
                return self.report(MacActionError(code: "draft", message: message, fields: nil), in: session, column: column)
            }
            reopen()
        }
    }

    /// Reads an action's settled result. The action itself never runs twice.
    /// Values keep the action's original row and selection for a continuation.
    private func complete(_ request: String, session: MacSession, column: MacColumn, values: [String: String],
                          retries: Int, fileOutcome: MacFileOutcome? = nil, serviceOutcome: MacServiceOutcome? = nil,
                          droppedFile: MacPendingDrop? = nil) {
        let sent = session.revision
        let current = session.isForm ? values.merging(session.values) { $1 } : values
        send(session, "complete", extra: ["requestId": request, "values": current]) { result in
            guard case .success(let reply) = result else {
                if retries > 0 {
                    return self.complete(request, session: session, column: column, values: values,
                                         retries: retries - 1, fileOutcome: fileOutcome, serviceOutcome: serviceOutcome,
                                         droppedFile: droppedFile)
                }
                self.busy = false
                guard !self.windowClosed, self.session(column) === session else { return }
                let message = serviceOutcome == nil ? "The outcome is unconfirmed. It was not retried; check what was saved."
                    : "The app could not confirm the service result."
                return self.report(MacActionError(code: "unknown", message: message, fields: nil), in: session, column: column)
            }
            // An edit made while the request ran makes this reply describe
            // an older buffer. Asking again settles the result against the
            // newest one, so newer edits are neither reverted nor closed.
            let outdated = reply.error?.code == "stale" || (reply.error == nil && session.revision != sent)
            let unobservedFile = fileOutcome != nil && reply.error?.code == "pending" && reply.response == nil
            let unobservedService = serviceOutcome != nil && reply.error?.code == "pending" && reply.response == nil
            if reply.error == nil, let service = reply.response?.service {
                guard let id = reply.serviceId, !id.isEmpty, session.handledServices.insert(id).inserted else {
                    self.busy = false
                    guard !self.windowClosed, self.session(column) === session else { return }
                    return self.report(MacActionError(code: "protocol", message: "The device service could not be confirmed.", fields: nil),
                                       in: session, column: column)
                }
                return self.performService(service, id: id, session: session, column: column, values: values)
            }
            if reply.error == nil, let files = reply.response?.files {
                guard let id = reply.fileId, !id.isEmpty else {
                    self.busy = false
                    return self.report(MacActionError(code: "protocol", message: "The file task could not be shown.", fields: nil),
                                       in: session, column: column)
                }
                if let droppedFile {
                    return self.streamDroppedFile(files, id: id, drop: droppedFile, session: session, column: column, values: values)
                }
                return self.showFile(files, id: id, session: session, column: column, values: values)
            }
            if (outdated || unobservedFile || unobservedService), retries > 0 {
                return self.complete(request, session: session, column: column, values: values,
                                     retries: retries - 1, fileOutcome: fileOutcome, serviceOutcome: serviceOutcome,
                                     droppedFile: droppedFile)
            }
            if fileOutcome != nil || serviceOutcome != nil, self.windowClosed || self.session(column) !== session {
                self.busy = false
                return
            }
            // A question stays modal: nothing else runs until it is answered.
            if reply.error == nil, let presentation = reply.response?.presentation {
                guard let id = reply.presentationId, !id.isEmpty else {
                    self.busy = false
                    return self.report(MacActionError(code: "protocol", message: "The question could not be shown. Nothing was changed.", fields: nil),
                                       in: session, column: column)
                }
                return self.ask(presentation, id: id, note: nil, session: session, column: column, values: values)
            }
            self.busy = false
            if unobservedFile {
                return self.report(MacActionError(code: "unknown", message: "The file result is unconfirmed. It was not repeated.", fields: nil),
                                   in: session, column: column)
            }
            if unobservedService {
                return self.report(MacActionError(code: "unknown", message: "The app could not confirm the service result.", fields: nil),
                                   in: session, column: column)
            }
            if outdated {
                return self.report(MacActionError(code: "unknown", message: "The result could not be confirmed for your newest edits. They are kept; check what was saved.", fields: nil),
                                   in: session, column: column)
            }
            if let editor = reply.editor { session.editor = editor }
            if let error = reply.error { return self.report(error, in: session, column: column) }
            guard let response = reply.response else { return }
            if let saved = response.saved {
                session.screen.route = saved.route
                self.syncStatusItem()
            }
            if let editor = reply.editor, session.isForm {
                session.changed = false
                // A clean editor shows the values Go saved, which may be
                // normalized; newer typing is never replaced.
                if !editor.dirty, serviceOutcome == nil || response.saved != nil {
                    session.values = session.values.merging(editor.values) { $1 }
                    self.pane(session)?.setValues(session.values)
                }
                self.pane(session)?.showErrors([:])
                self.pane(session)?.showStatus(session)
            }
            if let announcement = response.announcement ?? serviceOutcome?.message ?? (fileOutcome == .saved ? "File saved" : nil),
               !announcement.isEmpty {
                self.note(announcement, for: response, from: column, session: session)
                NSAccessibility.post(element: self.window as Any, notification: .announcementRequested,
                                     userInfo: [.announcement: announcement, .priority: NSAccessibilityPriorityLevel.high.rawValue])
            }
            // An outcome alone leaves the mounted editor, list and focus in place.
            if serviceOutcome != nil, response.navigation == nil, response.screen == nil, response.saved == nil { return }
            // Only an import or bookmark continuation can change its screen.
            if fileOutcome == nil || fileOutcome?.runsContinuation == true {
                if column == .sheet { self.sheets.last?.refreshOrigin = true }
                self.apply(response, from: column, session: session)
            }
        }
    }

    // MARK: Desktop services

    private func serviceAnchor(_ session: MacSession, in column: MacColumn) -> NSView? {
        guard !windowClosed, self.session(column) === session, allowsInteraction(in: column),
              let anchor = pane(session)?.view, let owner = anchor.window, owner === alertWindow,
              owner.isVisible, column != .sheet || owner.sheetParent?.attachedSheet === owner else { return nil }
        return anchor
    }

    private func performService(_ service: MacServiceRequest, id: String, session: MacSession, column: MacColumn,
                                values: [String: String]) {
        let anchor = serviceAnchor(session, in: column)
        if let printRequest = service.print,
           service.clipboard == nil, service.openURL == nil, service.share == nil {
            let settle = { (outcome: MacServiceOutcome) in
                self.serviceResult(outcome, id: id, session: session, column: column, values: values, retryTransport: true)
            }
            guard let anchor, let owner = anchor.window else { return settle(.ownerLost) }
            let focus = MacPaneFocus(window: owner)
            printer.show(printRequest, on: owner, isForeground: isForeground) { [weak owner] outcome in
                guard let owner, !self.windowClosed, owner.isVisible, self.session(column) === session,
                      column != .sheet || owner.sheetParent?.attachedSheet === owner else { return settle(.ownerLost) }
                if self.serviceAnchor(session, in: column)?.window === owner,
                   owner.firstResponder == nil || owner.firstResponder === owner {
                    focus.restore(in: owner)
                }
                settle(outcome)
            }
            return
        }
        guard let shareRequest = service.share, service.clipboard == nil, service.openURL == nil, service.print == nil else {
            let outcome: MacServiceOutcome
            if let owner = anchor?.window {
                if service.openURL == nil, service.share == nil, service.print == nil, service.clipboard?.isImage == true, !isForeground(owner) {
                    outcome = .clipboardBackground
                } else if service.openURL == nil, service.share == nil, service.print == nil, service.clipboard?.isFiles == true, !isForeground(owner) {
                    outcome = .clipboardFilesBackground
                } else {
                    outcome = services.perform(service)
                }
            } else {
                outcome = .ownerLost
            }
            return serviceResult(outcome, id: id, session: session, column: column, values: values)
        }
        let settle = { (outcome: MacServiceOutcome) in
            self.serviceResult(outcome, id: id, session: session, column: column, values: values, isShare: true, retryTransport: true)
        }
        guard let anchor, let owner = anchor.window, isForeground(owner) else { return settle(.ownerLost) }
        let focus = MacPaneFocus(window: owner)
        share.show(shareRequest, on: anchor) { [weak owner] outcome in
            guard let owner, !self.windowClosed, owner.isVisible, self.session(column) === session,
                  column != .sheet || owner.sheetParent?.attachedSheet === owner else { return settle(.ownerLost) }
            if self.serviceAnchor(session, in: column)?.window === owner,
               owner.firstResponder == nil || owner.firstResponder === owner {
                focus.restore(in: owner)
            }
            settle(outcome)
        }
    }

    private func serviceResult(_ outcome: MacServiceOutcome, id: String, session: MacSession, column: MacColumn,
                               values: [String: String], isShare: Bool = false, retryTransport: Bool = false) {
        session.checkpoint?.cancel()
        session.checkpoint = nil
        let request = UUID().uuidString
        let sent = session.revision
        let submitted = session.isForm ? values.merging(session.values) { $1 } : values
        send(session, "service-result", extra: ["requestId": request, "serviceId": id,
                                                "serviceResult": outcome.wire, "values": submitted],
             retryTransport: retryTransport) { [self, session] result in
            if case .success(let reply) = result, let error = reply.error, reply.response == nil, error.code != "pending" {
                let current = !self.windowClosed && self.session(column) === session
                let fields = Set(session.screen.form?.fields.map(\.key) ?? [])
                if !isShare, current, error.code == "validation", let invalid = error.fields,
                   fields.contains(where: { invalid[$0] != nil }) {
                    // Keep the observed outcome while the live inputs are corrected.
                    // Go refused this result before invoking its continuation.
                    let settle = { [weak self, weak session] in
                        guard let self, let session else { return }
                        self.serviceResult(outcome, id: id, session: session, column: column, values: values)
                    }
                    if session.revision != sent { return settle() }
                    self.serviceRetry = (session, settle)
                    session.editor = reply.editor ?? session.editor
                    return self.report(error, in: session, column: column)
                }
                self.busy = false
                guard current else { return }
                session.editor = reply.editor ?? session.editor
                return self.report(error, in: session, column: column)
            }
            self.complete(request, session: session, column: column, values: values, retries: 1, serviceOutcome: outcome)
        }
    }

    // MARK: Files

    private func connectDrop(_ pane: MacPaneController, active: (() -> GofastrMacRenderer?)? = nil) {
        let column = pane.column
        let resolve = active ?? { [weak self] in self }
        pane.dropView.canAcceptDrop = { sender in resolve()?.canAcceptFileDrop(sender, in: column) == true }
        pane.dropView.onPerformDrop = { sender in resolve()?.performFileDrop(sender, in: column) == true }
    }

    @objc private func updateFileDropModalState() {
        // AppKit updates windows in both the normal and application-modal event loops.
        let blocked = NSApp.modalWindow != nil
        guard blocked != dropBlockedByModal else { return }
        dropBlockedByModal = blocked
        syncFileDropTargets()
    }

    private func frontDropColumn() -> MacColumn? {
        guard !isStopped, NSApp.modalWindow == nil else { return nil }
        if let sheetWindow {
            guard sheetWindow.attachedSheet == nil, !sheetWindow.isMiniaturized,
                  sheetWindow.sheetParent?.attachedSheet === sheetWindow else { return nil }
            return .sheet
        }
        guard window != nil, window.attachedSheet == nil, !window.isMiniaturized else { return nil }
        if !detailStack.isEmpty, detailItem?.isCollapsed != true { return .detail }
        return contentSession != nil ? .content : nil
    }

    private func currentDropTarget(for column: MacColumn) -> MacFileDropTarget? {
        guard fileDropEnabled, backend.fileStreams != nil, !windowClosed, !mediaOpening,
              serviceRetry == nil, allowsInteraction(in: column), frontDropColumn() == column,
              let session = session(column) else { return nil }
        return macFileDropTarget(for: session, in: column)
    }

    private func syncFileDropTargets() {
        guard window != nil else { return }
        setFileDropTargets(front: busy || filePanel.isBusy ? nil : frontDropColumn())
    }

    private func setFileDropTargets(front: MacColumn?) {
        content.dropView.setDropEnabled(front == .content && currentDropTarget(for: .content) != nil)
        detail.dropView.setDropEnabled(front == .detail && currentDropTarget(for: .detail) != nil)
        for (index, layer) in sheets.enumerated() {
            let isTop = index == sheets.count - 1
            layer.controller.pane.dropView.setDropEnabled(isTop && front == .sheet && currentDropTarget(for: .sheet) != nil)
        }
    }

    private func canAcceptFileDrop(_ sender: NSDraggingInfo, in column: MacColumn) -> Bool {
        guard !busy, !filePanel.isBusy, currentDropTarget(for: column) != nil else { return false }
        return MacFileDrop.singleFileURL(from: sender.draggingPasteboard) != nil
    }

    private func performFileDrop(_ sender: NSDraggingInfo, in column: MacColumn) -> Bool {
        guard !busy, !filePanel.isBusy, let target = currentDropTarget(for: column),
              let url = MacFileDrop.singleFileURL(from: sender.draggingPasteboard) else { return false }
        startFileDrop(target, url: url)
        return true
    }

    private func startFileDrop(_ target: MacFileDropTarget, url: URL) {
        guard !busy, !filePanel.isBusy, !windowClosed,
              let session = session(target.column), currentDropTarget(for: target.column) == target else { return }
        if session.needsActionRenewal, serviceRetry?.session !== session,
           session.editor?.pending != true, session.editor?.unknown != true {
            return renewActionSession(session, in: target.column) {
                guard let renewed = self.currentDropTarget(for: target.column),
                      renewed.route == target.route, renewed.revision == target.revision,
                      renewed.actionID == target.actionID else { return }
                self.startFileDrop(renewed, url: url)
            }
        }
        var extra: [String: String] = [:]
        if target.column == .content, let key = session.screen.list?.selection?.key, !key.isEmpty {
            extra[key] = macSelectionValue(content.selectedRows.compactMap(\.id))
        }
        busy = true
        session.checkpoint?.cancel()
        session.checkpoint = nil
        let request = UUID().uuidString
        let values = session.values.merging(extra) { $1 }
        let drop = MacPendingDrop(target: target, url: url)
        send(session, "action", extra: ["requestId": request, "action": target.actionID,
                                        "fileDrop": true, "values": values]) { result in
            switch result {
            case .success(let reply) where reply.error != nil && reply.response == nil:
                self.busy = false
                session.editor = reply.editor ?? session.editor
                self.report(reply.error!, in: session, column: target.column)
            case .failure(let error):
                self.busy = false
                self.fail(error)
            default:
                self.complete(request, session: session, column: target.column, values: values, retries: 1, droppedFile: drop)
            }
        }
    }

    private func streamDroppedFile(_ files: MacFiles, id: String, drop: MacPendingDrop,
                                   session: MacSession, column: MacColumn, values: [String: String]) {
        let stream = lifetime.lock.withLock { lifetime.streams[streamKey(id)] }
        let settle = { (outcome: MacFileOutcome) in
            session.checkpoint?.cancel()
            session.checkpoint = nil
            let finalOutcome: MacFileOutcome = (outcome == .imported && session.revision != drop.target.revision) ? .cancelled : outcome
            let submitted = session.isForm ? values.merging(session.values) { $1 } : values
            self.fileResult(finalOutcome, id: id, session: session, column: column, values: submitted)
        }
        guard case .streamPick(let pick) = files else {
            return settle(files.isStream ? .failed : .unsupported)
        }
        guard !windowClosed, self.session(column) === session,
              currentDropTarget(for: column) == drop.target else { return settle(.cancelled) }
        let owner = column == .sheet ? sheetWindow : window
        filePanel.streamDropped(drop.url, pick: pick, on: owner, stream: stream, done: settle)
    }

    private func resolvedBookmarkStore() -> MacBookmarkStore {
        if let dir = hooks.bookmarkDirectory {
            return MacBookmarkStore(baseDirectory: dir)
        }
        if !dataDirectory.isEmpty {
            return MacBookmarkStore(baseDirectory: URL(fileURLWithPath: dataDirectory, isDirectory: true))
        }
        return MacBookmarkStore()
    }

    private func showFile(_ files: MacFiles, id: String, session: MacSession, column: MacColumn, values: [String: String]) {
        let stream = lifetime.lock.withLock { lifetime.streams[streamKey(id)] }
        let owner = column == .sheet ? sheetWindow : window
        let focus = owner.map { MacPaneFocus(window: $0) }
        let restoreFocus = { [weak owner] in
            guard let owner, !self.windowClosed, self.session(column) === session,
                  owner.attachedSheet == nil,
                  column != .sheet || owner.sheetParent?.attachedSheet === owner,
                  owner.firstResponder == nil || owner.firstResponder === owner else { return }
            focus?.restore(in: owner)
        }
        let settle = { (outcome: MacFileOutcome, rollback: MacBookmarkRollbackGuard?) in
            session.checkpoint?.cancel()
            session.checkpoint = nil
            restoreFocus()
            let submitted = session.isForm ? values.merging(session.values) { $1 } : values
            self.fileResult(outcome, id: id, session: session, column: column, values: submitted, bookmarkRollback: rollback)
        }
        guard !windowClosed, self.session(column) === session else {
            stream?.discard()
            return settle(.cancelled, nil)
        }
        filePanel.show(
            files,
            on: owner,
            stream: stream,
            bookmarkStore: resolvedBookmarkStore(),
            bookmarksSupported: bookmarksEnabled && backend.fileStreams != nil,
            folderImportSupported: folderImportEnabled && backend.fileStreams?.finishMultiImport != nil,
            onEndSheet: restoreFocus,
            done: settle
        )
    }

    private func fileResult(_ outcome: MacFileOutcome, id: String, session: MacSession, column: MacColumn,
                            values: [String: String], bookmarkRollback: MacBookmarkRollbackGuard? = nil) {
        guard !isStopped else {
            bookmarkRollback?.cancelBeforeSend()
            if let bookmarkRollback { filePanel.endBookmarkSettlement(for: bookmarkRollback) }
            return
        }
        let request = UUID().uuidString
        var sentOutcome = outcome
        send(
            session,
            "file-result",
            extra: ["requestId": request, "fileId": id, "fileResult": outcome.wire, "values": values],
            preparePayload: { outgoing in
                if let bookmarkRollback, !bookmarkRollback.beginSend() {
                    outgoing["fileResult"] = MacFileOutcome.cancelled.wire
                    sentOutcome = .cancelled
                }
            },
            onQueueReply: { result in
                guard let bookmarkRollback else { return }
                if case .success(let reply) = result {
                    if reply.error == nil {
                        bookmarkRollback.commit()
                    } else if reply.response == nil, reply.error?.code != "pending" {
                        bookmarkRollback.rollbackAfterRejection()
                    }
                }
            }
        ) { result in
            let stream = self.lifetime.lock.withLock { self.lifetime.streams.removeValue(forKey: self.streamKey(id)) }
            defer {
                if let stream {
                    stream.discard()
                    self.filePanel.endSettlement(for: stream)
                }
                if let bookmarkRollback {
                    self.filePanel.endBookmarkSettlement(for: bookmarkRollback)
                }
            }
            let effectiveOutcome = sentOutcome
            if case .success(let reply) = result, let error = reply.error, reply.response == nil, error.code != "pending" {
                bookmarkRollback?.rollbackAfterRejection()
                if effectiveOutcome.isImport, error.code == "validation" {
                    // Go rejected the bytes or inputs before invoking the
                    // continuation. Release this admission with no payload.
                    return self.fileResult(.failed, id: id, session: session, column: column, values: values)
                }
                self.busy = false
                guard !self.windowClosed, self.session(column) === session else { return }
                session.editor = reply.editor ?? session.editor
                return self.report(error, in: session, column: column)
            }
            // A lost acknowledgement can still have run the continuation.
            // Only read completion after a potentially accepted result.
            self.complete(request, session: session, column: column, values: values, retries: 1, fileOutcome: effectiveOutcome)
        }
    }

    /// Shows what an action said on the pane that shows its outcome, for
    /// as long as that pane shows the screen the action led to.
    private func note(_ text: String, for response: MacResponse, from column: MacColumn, session: MacSession) {
        let step = macStep(for: response, from: column)
        switch (column, step) {
        case (.sheet, .pop(.sheet)) where response.navigation?.kind == "pop" && sheetStack.count > 1:
            sheet?.pane.showNote(text, routes: [sheetStack[sheetStack.count - 2].screen.route])
        case (.sheet, .pop(.sheet)):
            // The sheet ends; the screen under it shows what changed.
            if let origin = sheets.last?.origin, let pane = paneForOrigin(origin.session) {
                pane.showNote(text, routes: [origin.session.screen.route])
            } else if let top = detailStack.last {
                detail.showNote(text, routes: [top.screen.route])
            } else if let list = contentSession {
                content.showNote(text, routes: [list.screen.route])
            }
        case (.detail, .pop(.detail)) where detailStack.count > 1:
            detail.showNote(text, routes: [detailStack[detailStack.count - 2].screen.route])
        case (.detail, .pop(.detail)):
            // The detail closes; the list it came from shows it.
            if let list = contentSession { content.showNote(text, routes: [list.screen.route]) }
        default:
            pane(session)?.showNote(text, routes: macNoteRoutes(step, current: session.screen.route))
        }
    }

    // MARK: Presentations

    /// Shows a presentation as an alert on the window, or on its sheet.
    private func ask(_ presentation: MacPresentation, id: String, note: String?, picked: [String]? = nil,
                     session: MacSession, column: MacColumn, values: [String: String]) {
        let alert = NSAlert()
        alert.messageText = presentation.title
        alert.informativeText = [presentation.message, note].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: "\n\n")
        if note != nil { alert.alertStyle = .warning }
        let choices = macAlertChoices(presentation)
        for choice in choices {
            let button = alert.addButton(withTitle: choice.label)
            button.isEnabled = choice.disabled != true
            if choice.role == "destructive" { button.hasDestructiveAction = true }
            if choice.role == "cancel" { button.keyEquivalent = "\u{1b}" }
        }
        // Return never confirms a destructive choice: it has to be clicked.
        if !macAlertHasDefault(choices) { alert.buttons.first?.keyEquivalent = "" }
        var boxes: [(id: String, button: NSButton)] = []
        if let selection = presentation.selection, !selection.options.isEmpty {
            let stack = NSStackView()
            stack.orientation = .vertical
            stack.alignment = .leading
            stack.spacing = 6
            let chosen = Set(picked ?? selection.selected ?? [])
            for option in selection.options {
                let button = selection.single
                    ? NSButton(radioButtonWithTitle: option.label, target: self, action: #selector(radioChosen(_:)))
                    : NSButton(checkboxWithTitle: option.label, target: nil, action: nil)
                button.state = chosen.contains(option.id) ? .on : .off
                button.isEnabled = option.disabled != true
                stack.addArrangedSubview(button)
                // Why a choice is off, or what it means, shows under it:
                // a tooltip never appears for the keyboard.
                if let detail = option.detail, !detail.isEmpty {
                    button.setAccessibilityHelp(detail)
                    let note = NSTextField(wrappingLabelWithString: detail)
                    note.font = .preferredFont(forTextStyle: .footnote)
                    note.textColor = .secondaryLabelColor
                    note.setAccessibilityElement(false)
                    let indent = NSStackView(views: [note])
                    indent.edgeInsets = NSEdgeInsets(top: 0, left: 20, bottom: 0, right: 0)
                    note.preferredMaxLayoutWidth = 260
                    stack.addArrangedSubview(indent)
                    stack.setCustomSpacing(2, after: button)
                }
                boxes.append((option.id, button))
            }
            stack.frame.size = stack.fittingSize
            alert.accessoryView = stack
        }
        promptDepth += 1
        alert.beginSheetModal(for: alertWindow) { answer in
            self.promptDepth = max(0, self.promptDepth - 1)
            DispatchQueue.main.async { self.syncAppMenu() }
            let index = answer.rawValue - NSApplication.ModalResponse.alertFirstButtonReturn.rawValue
            let choice = choices.indices.contains(index) ? choices[index].id : ""
            let selected = boxes.filter { $0.button.state == .on }.map(\.id)
            self.respond(presentation, id: id, choice: choice, selected: selected, session: session, column: column, values: values)
        }
    }

    /// Radio buttons in one stack act as one group.
    @objc private func radioChosen(_ sender: NSButton) {
        for case let other as NSButton in sender.superview?.subviews ?? [] where other !== sender { other.state = .off }
    }

    private func respond(_ presentation: MacPresentation, id: String, choice: String, selected: [String],
                         session: MacSession, column: MacColumn, values: [String: String]) {
        let request = UUID().uuidString
        send(session, "respond", extra: ["requestId": request, "presentationId": id, "choice": choice,
                                          "selected": selected, "values": values]) { result in
            if case .success(let reply) = result, let error = reply.error, reply.response == nil {
                switch error.code {
                case "validation", "stale":
                    // The answer was refused: ask again, saying why.
                    return self.ask(presentation, id: id, note: error.message, picked: selected, session: session, column: column, values: values)
                case "unknown", "internal", "pending":
                    break
                default:
                    self.busy = false
                    return self.report(error, in: session, column: column)
                }
            }
            self.complete(request, session: session, column: column, values: values, retries: 1)
        }
    }

    private func apply(_ response: MacResponse, from column: MacColumn, session: MacSession) {
        switch macStep(for: response, from: column) {
        case .present(let route):
            present(route)
        case .push(let route) where column == .sheet:
            open(route, failed: { self.fail(MacFailure(message: $0)) }) { fresh in
                guard self.sheetWindow != nil else { return self.close(fresh) }
                self.sheetStack.append(fresh)
                self.showSheet()
            }
        case .pop(.sheet):
            // Pop goes back one screen; dismiss, or popping the last one,
            // ends the sheet. What it changed shows in the columns.
            if response.navigation?.kind == "pop", sheetStack.count > 1 {
                if let top = sheetStack.popLast() { close(top) }
                showSheet()
            } else {
                let isPreview = sheets.last?.origin != nil
                endSheet()
                if !isPreview || response.saved != nil {
                    reloadContent {
                        if let saved = response.saved?.route { self.show(saved) }
                    }
                }
            }
        case .replace(.sheet):
            if let screen = response.screen, !session.isForm, sheetStack.last === session {
                session.replaceScreen(screen)
                showSheet()
            } else if let screen = response.screen, session.isForm, sheetStack.last === session {
                session.screen.progress = screen.progress
                sheet?.pane.updateProgress(screen.progress)
            }
            if session.isForm { refreshMedia(session) }
            if !previewActive { reloadContent() }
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
                // The screen popped to may list what the action changed,
                // such as an app just uninstalled: read it again too.
                setDetail(rest)
                reloadContent {
                    guard let top = rest.last, self.detailStack.last === top else { return }
                    if top.isForm { return self.refreshMedia(top) }
                    guard top.screen.list != nil || top.screen.table != nil else { return }
                    self.open(top.screen.route, values: { self.listQuery(top) }, failed: { _ in }) { fresh in
                        guard self.detailStack.last === top else { return self.close(fresh) }
                        fresh.keepGridState(from: top)
                        self.setDetail(Array(self.detailStack.dropLast()) + [fresh])
                    }
                }
            }
        case .reload where column == .sheet:
            // A list in a sheet shows what the action changed, and so does
            // the list under the sheet.
            let reloadSheet = {
                if session.isForm {
                    self.refreshMedia(session)
                } else if (session.screen.list != nil || session.screen.table != nil), self.sheetStack.last === session {
                    self.open(session.screen.route, values: { self.listQuery(session) }, failed: { _ in }) { fresh in
                        guard self.sheetStack.last === session else { return self.close(fresh) }
                        fresh.keepGridState(from: session)
                        self.sheetStack[self.sheetStack.count - 1] = fresh
                        self.close(session)
                        self.showSheet()
                    }
                } else {
                    self.refreshMedia(session)
                }
            }
            if previewActive { reloadSheet() } else { reloadContent(then: reloadSheet) }
        case .pop(.content), .reload:
            if column == .detail, !session.isForm, detailStack.last === session {
                let route = session.screen.route
                let query = listQuery(session)
                reloadContent {
                    self.open(route, values: { query }, failed: { _ in self.detail.clearPendingFocus() }) { fresh in
                        guard self.detailStack.last === session else { return self.close(fresh) }
                        fresh.keepGridState(from: session)
                        self.setDetail(Array(self.detailStack.dropLast()) + [fresh])
                    }
                }
            } else {
                if session.isForm { refreshMedia(session) }
                reloadContent()
            }
        case .replace(let target):
            if session.isForm {
                if let screen = response.screen {
                    session.screen.progress = screen.progress
                    pane(session)?.updateProgress(screen.progress)
                }
                refreshMedia(session)
            } else if let screen = response.screen {
                session.replaceScreen(screen)
                if target == .content {
                    showContent(session, reloading: true)
                } else if detailStack.last === session {
                    detail.show(session)
                    refreshToolbar()
                    syncWindowChrome()
                    syncAppMenu()
                }
            }
            if target == .detail { reloadContent() }
        }
    }

    /// Shows a failed action: beside a form's fields, or as an alert.
    private func report(_ error: MacActionError, in session: MacSession, column: MacColumn) {
        pane(session)?.clearPendingFocus()
        if session.isForm, let pane = pane(session) {
            pane.showErrors(session.editor?.fields ?? error.fields ?? [:])
            notify(session, error.message)
        } else {
            fail(error)
        }
    }

    /// Shows message under the open form, or as an alert.
    func notify(_ session: MacSession, _ message: String) {
        if session.isForm, let pane = pane(session) {
            pane.showMessage(message)
            NSAccessibility.post(element: window as Any, notification: .announcementRequested,
                                 userInfo: [.announcement: message, .priority: NSAccessibilityPriorityLevel.high.rawValue])
        } else {
            fail(MacFailure(message: message))
        }
    }

    private func fail(_ error: Error) {
        if let presentError = hooks.presentError {
            presentError(window != nil ? alertWindow : nil, error.localizedDescription)
            return
        }
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = "Couldn’t Finish"
        alert.informativeText = error.localizedDescription
        promptDepth += 1
        if window != nil, alertWindow.attachedSheet == nil {
            alert.beginSheetModal(for: alertWindow) { _ in
                self.promptDepth = max(0, self.promptDepth - 1)
                self.syncFileDropTargets()
                DispatchQueue.main.async { self.syncAppMenu() }
            }
            syncFileDropTargets()
        } else {
            if window != nil { setFileDropTargets(front: nil) }
            alert.runModal()
            syncFileDropTargets()
            promptDepth = max(0, promptDepth - 1)
        }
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
    private static let filter = NSToolbarItem.Identifier("gofastr.filter")
    private static let search = NSToolbarItem.Identifier("gofastr.search")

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
        if !macFilterMenu(contentSession?.screen.list, values: contentSession?.values ?? [:]).isEmpty { ids.append(Self.filter) }
        if contentSession?.screen.list?.searchKey?.isEmpty == false { ids.append(Self.search) }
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
        let ids = identifiers()
        // The same items are updated where they stand, so the search field
        // keeps its text and focus while the list reloads under it.
        if toolbar.items.map(\.itemIdentifier) == ids {
            for item in toolbar.items { configure(item) }
            return
        }
        while !toolbar.items.isEmpty { toolbar.removeItem(at: 0) }
        for id in ids { toolbar.insertItem(withItemIdentifier: id, at: toolbar.items.count) }
    }

    private func syncWindowChrome() {
        guard let window else { return }
        let theme = contentSession?.screen.theme ?? detailStack.last?.screen.theme
        let fullBleed = theme?.fullBleed == true
        switch theme?.appearance {
        case "dark": window.appearance = NSAppearance(named: .darkAqua)
        case "light": window.appearance = NSAppearance(named: .aqua)
        default: window.appearance = nil
        }
        window.backgroundColor = macParseHexColor(theme?.background?.solidHex) ?? .windowBackgroundColor
        if fullBleed {
            window.titleVisibility = .hidden
            window.titlebarAppearsTransparent = true
            window.titlebarSeparatorStyle = .none
            window.isMovableByWindowBackground = true
            let hasControls = (window.toolbar?.items ?? []).contains {
                $0.itemIdentifier != .flexibleSpace &&
                $0.itemIdentifier != .sidebarTrackingSeparator &&
                $0.itemIdentifier != Self.detailSeparator
            }
            window.toolbarStyle = hasControls ? .unifiedCompact : .unified
            window.toolbar?.isVisible = hasControls
        } else {
            window.titleVisibility = .visible
            window.titlebarAppearsTransparent = false
            window.titlebarSeparatorStyle = .automatic
            window.toolbarStyle = .unified
            window.toolbar?.isVisible = true
            window.isMovableByWindowBackground = false
        }
    }

    public func toolbar(_ toolbar: NSToolbar, itemForItemIdentifier identifier: NSToolbarItem.Identifier, willBeInsertedIntoToolbar flag: Bool) -> NSToolbarItem? {
        let item: NSToolbarItem
        switch identifier {
        case .sidebarTrackingSeparator, Self.detailSeparator:
            return NSTrackingSeparatorToolbarItem(identifier: identifier, splitView: split.splitView,
                                                  dividerIndex: identifier == .sidebarTrackingSeparator ? 0 : 1)
        case Self.back:
            item = NSToolbarItem(itemIdentifier: identifier)
            item.label = "Back"
            item.toolTip = "Back"
            item.image = NSImage(systemSymbolName: "chevron.backward", accessibilityDescription: "Back")
            item.target = self
            item.action = #selector(goBack(_:))
            item.isNavigational = true
            item.isBordered = true
            return item
        case Self.search:
            // One search item lives as long as the window, so its text
            // survives the toolbar changing around it. Reinserted, it takes
            // the current list's placeholder and, for another list, its query.
            if let searchItem {
                configure(searchItem)
                return searchItem
            }
            let search = NSSearchToolbarItem(itemIdentifier: identifier)
            search.searchField.sendsSearchStringImmediately = true
            search.searchField.target = self
            search.searchField.action = #selector(searchChanged(_:))
            searchItem = search
            item = search
        case Self.contentMore, Self.detailMore, Self.filter:
            let menu = NSMenuToolbarItem(itemIdentifier: identifier)
            menu.showsIndicator = false
            item = menu
        default:
            guard identifier.rawValue.hasPrefix(Self.contentPrefix) || identifier.rawValue.hasPrefix(Self.detailPrefix) else { return nil }
            item = NSToolbarItem(itemIdentifier: identifier)
            item.isBordered = true
            item.target = self
            item.action = #selector(runToolbarAction(_:))
        }
        configure(item)
        return item
    }

    /// Gives an item the current screens' labels, menus and values.
    private func configure(_ item: NSToolbarItem) {
        let identifier = item.itemIdentifier
        switch identifier {
        case Self.search:
            guard let search = item as? NSSearchToolbarItem, let session = contentSession, let list = session.screen.list else { return }
            let placeholder = list.searchPlaceholder?.isEmpty == false ? list.searchPlaceholder! : "Search"
            search.searchField.placeholderString = placeholder
            search.searchField.setAccessibilityLabel(placeholder)
            search.label = "Search"
            // A different list shows its own search; the same one keeps
            // what is being typed.
            if searchRoute != session.screen.route {
                searchRoute = session.screen.route
                search.searchField.stringValue = list.searchKey.flatMap { session.values[$0] } ?? ""
            }
        case Self.filter:
            guard let menuItem = item as? NSMenuToolbarItem else { return }
            menuItem.label = "Filter"
            menuItem.toolTip = "Filter"
            menuItem.image = NSImage(systemSymbolName: "line.3.horizontal.decrease.circle", accessibilityDescription: "Filter")
            let menu = NSMenu()
            menu.autoenablesItems = false
            for section in macFilterMenu(contentSession?.screen.list, values: contentSession?.values ?? [:]) {
                menu.addItem(.sectionHeader(title: section.title))
                for choice in section.choices {
                    let entry = menu.addItem(withTitle: choice.label, action: #selector(runFilter(_:)), keyEquivalent: "")
                    entry.target = self
                    entry.state = choice.chosen ? .on : .off
                    entry.isEnabled = choice.enabled
                    entry.representedObject = [section.key, choice.value]
                }
            }
            menuItem.menu = menu
        case Self.contentMore, Self.detailMore:
            guard let menuItem = item as? NSMenuToolbarItem else { return }
            let column: MacColumn = identifier == Self.contentMore ? .content : .detail
            menuItem.label = "More"
            menuItem.toolTip = "More"
            menuItem.image = NSImage(systemSymbolName: "ellipsis.circle", accessibilityDescription: "More")
            let menu = NSMenu()
            for action in layout(column).more {
                let entry = menu.addItem(withTitle: action.label, action: #selector(runMenuAction(_:)), keyEquivalent: "")
                entry.target = self
                entry.representedObject = [column == .content ? "content" : "detail", action.id]
            }
            menuItem.menu = menu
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
                return
            }
            guard let action = layout(column).buttons.first(where: { $0.id == id }) else { return }
            item.label = action.label
            item.toolTip = action.label
            if let symbol = macSymbol(action.icon), let image = NSImage(systemSymbolName: symbol, accessibilityDescription: action.label) {
                item.image = image
                item.title = ""
            } else {
                item.image = nil
                item.title = action.label
            }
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

    @objc private func runFilter(_ sender: NSMenuItem) {
        guard let pair = sender.representedObject as? [String], pair.count == 2,
              contentSession?.values[pair[0]] != pair[1] else { return }
        requery(.content, key: pair[0], value: pair[1])
    }

    private var searchWork: DispatchWorkItem?

    /// Reads the list again a moment after typing stops.
    @objc private func searchChanged(_ sender: NSSearchField) {
        guard let key = contentSession?.screen.list?.searchKey, !key.isEmpty else { return }
        let text = sender.stringValue
        searchWork?.cancel()
        let work = DispatchWorkItem { [weak self] in
            guard let self, (self.contentSession?.values[key] ?? "") != text else { return }
            self.requery(.content, key: key, value: text)
        }
        searchWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.3, execute: work)
    }

    public func toolbarAllowedItemIdentifiers(_ toolbar: NSToolbar) -> [NSToolbarItem.Identifier] { identifiers() }
    public func toolbarDefaultItemIdentifiers(_ toolbar: NSToolbar) -> [NSToolbarItem.Identifier] { [] }

    // MARK: Status Item

    private var hasModalPresentation: Bool {
        guard let window else { return false }
        let owner = sheetWindow ?? window
        return promptDepth > 0 || owner.attachedSheet != nil || NSApp.modalWindow != nil
    }

    private var canCloseWindow: Bool {
        !isStopped && window != nil && !windowClosed && !closing && !busy && !previewActive && !hasModalPresentation
    }

    private var canDispatchStatusItemActions: Bool {
        window != nil && !windowClosed && !closing && !busy && waiting == nil &&
            sheets.isEmpty && !previewActive && !hasModalPresentation
    }

    private func activeStatusItemTarget() -> (column: MacColumn, session: MacSession)? {
        if let top = detailStack.last { return (.detail, top) }
        if let list = contentSession { return (.content, list) }
        return nil
    }

    private func statusItemState() -> MacStatusItemState {
        guard !isStopped else { return .unavailable }
        let available = window != nil && !windowClosed && !closing
        let target = activeStatusItemTarget()
        let pane = target.map {
            MacStatusItemPane(column: $0.column, instance: $0.session.instance, route: $0.session.screen.route)
        }
        let actions = target.map { macStatusItemActions(for: $0.session.screen) } ?? []
        return MacStatusItemState(
            windowAvailable: available,
            canDispatchScreenActions: canDispatchStatusItemActions && pane != nil,
            canClose: canCloseWindow,
            activePane: pane,
            actions: actions
        )
    }

    private func syncStatusItem() {
        statusItem.sync()
    }

    private func syncLiveFormTextEdits(in column: MacColumn) {
        guard let session = session(column), session.isForm,
              let live = pane(session)?.takeLiveFormTextEdits() else { return }
        var updated = false
        for (key, value) in live {
            if session.field(for: key)?.isSecureText == true {
                session.setSecureValue(key, value)
                continue
            }
            guard session.values[key] != value else { continue }
            session.values[key] = value
            updated = true
        }
        if updated {
            session.revision += 1
            session.changed = true
            session.checkpoint?.cancel()
            session.checkpoint = nil
            pane(session)?.showStatus(session)
        }
    }

    private func activateWindowForStatusItem() {
        guard let window, !windowClosed else { return }
        let target = NSApp.modalWindow ?? alertWindow.attachedSheet ?? sheetWindow ?? window
        macActivateStatusWindow(main: window, front: target, host: statusItem.host)
    }

    private func showWindowFromStatusItem() {
        guard !isStopped, window != nil, !windowClosed, !closing else { return }
        activateWindowForStatusItem()
    }

    private func performStatusItemAction(_ token: MacStatusItemActionToken) {
        guard statusItem.isActionStillEligible(token), let window, !windowClosed else { return }
        // Reconcile live text edits before restoring or activating so
        // unsaved edits in active controls are never lost.
        syncLiveFormTextEdits(in: token.pane.column)
        guard statusItem.isActionStillEligible(token) else { return }
        activateWindowForStatusItem()
        guard !windowClosed, !window.isMiniaturized, window.isVisible,
              statusItem.isActionStillEligible(token) else { return }
        perform(token.actionID, extra: [:], from: token.pane.column)
    }

    private func closeWindowFromStatusItem() {
        guard let window, canCloseWindow else { return }
        syncLiveFormTextEdits(in: .sheet)
        syncLiveFormTextEdits(in: .detail)
        syncLiveFormTextEdits(in: .content)
        activateWindowForStatusItem()
        guard canCloseWindow else { return }
        if sheets.isEmpty {
            window.performClose(nil)
        } else if windowShouldClose(window) {
            closing = true
            while !sheets.isEmpty { endSheet() }
            setDetail([])
            window.close()
        }
    }

    // MARK: Window

    func requestCloseApproval(for session: MacSession, approved: @escaping (MacCloseApproval) -> Void,
                              cancelled: @escaping () -> Void) {
        guard !blocksAppClose else { return cancelled() }
        checkingClose = true
        let finish = { (discard: Bool) in
            let approval = MacCloseApproval(session: session, revision: session.revision, discard: discard)
            // AppKit can call the alert completion while its sheet is still
            // attached. Recheck the windows after the sheet has detached.
            DispatchQueue.main.async {
                self.checkingClose = false
                approved(approval)
            }
        }
        leave(session, { finish(false) }, cancelled: {
            self.checkingClose = false
            cancelled()
        }, deferDiscard: { finish(true) })
    }

    func approvedCloseDiscards(_ approvals: [MacCloseApproval]) -> [MacSession] {
        closeSessions.filter { session in
            session.dirty && approvals.contains { $0.discard && $0.matches(session) }
        }
    }

    func discardForClose(_ session: MacSession) throws {
        let choice = recoverableCloseDiscard ? "discard-on-close" : "discard"
        let reply = try? closeCommand("leave", for: session, choice: choice)
        if let error = reply?.error { throw error }
        guard let editor = reply?.editor, editor.canLeave, !editor.pending, !editor.unknown else {
            throw MacFailure(message: "The draft could not be discarded. Try again.")
        }
    }

    func checkpointAfterFailedClose(_ session: MacSession) throws {
        // Keep the live form dirty if the recovery write also fails.
        session.changed = true
        guard let reply = try? closeCommand("checkpoint", for: session),
              reply.error == nil, reply.revision == session.revision, let editor = reply.editor,
              session.editor?.draftStored != true || editor.draftStored else {
            throw MacFailure(message: "The draft could not be restored. Your text is still here. Save it or try again.")
        }
        session.editor = editor
        session.changed = false
        pane(session)?.showStatus(session)
    }

    private func closeCommand(_ kind: String, for session: MacSession, choice: String? = nil) throws -> MacReply {
        var payload: [String: Any] = [
            "version": 1, "connection": connection, "kind": kind, "instance": session.instance,
            "revision": session.revision, "values": session.values,
        ]
        payload["choice"] = choice
        // Finish on the main thread so editors cannot change between the
        // final approval and teardown or recovery.
        return try queue.sync {
            let data = try JSONSerialization.data(withJSONObject: payload)
            return try decodeReply(backend.command(String(decoding: data, as: UTF8.self)))
        }
    }

    private func checkLeaveBeforeClose(proceed: @escaping () -> Void, cancelled: @escaping () -> Void) {
        checkingClose = true
        leaveAll({
            self.checkingClose = false
            proceed()
        }, cancelled: {
            self.checkingClose = false
            cancelled()
        })
    }

    func closeAfterLeaveApproved() {
        closing = true
        for layer in sheets.reversed() {
            layer.window.sheetParent?.endSheet(layer.window)
        }
        window?.close()
        if !windowClosed {
            tearDownWindow(syncDisconnect: !busy)
        }
    }

    func forceCloseAndDisconnect(sync: Bool) {
        closing = true
        for layer in sheets.reversed() {
            layer.window.sheetParent?.endSheet(layer.window)
        }
        window?.orderOut(nil)
        window?.close()
        if !windowClosed {
            tearDownWindow(syncDisconnect: sync)
        }
    }

    private func disconnectConnection(sync: Bool) {
        let conn = connection
        connection = ""
        guard lifetime.beginDisconnect(conn) else { return }
        let sessions = [contentSession].compactMap { $0 } + detailStack + sheets.flatMap(\.stack)
        var payloads: [[String: Any]] = []
        for session in sessions {
            session.checkpoint?.cancel()
            session.checkpoint = nil
            if session.isForm, let left = session.leftAt, session.revision != left {
                payloads.append([
                    "version": 1,
                    "connection": conn,
                    "kind": "checkpoint",
                    "instance": session.instance,
                    "revision": session.revision,
                    "values": session.values,
                ])
            }
        }
        let sendAll = { [backend, lifetime] in
            defer { lifetime.commands.leave() }
            for payload in payloads {
                guard let data = try? JSONSerialization.data(withJSONObject: payload) else { continue }
                _ = try? backend.command(String(decoding: data, as: UTF8.self))
            }
            backend.disconnect(conn)
        }
        if sync {
            queue.sync(execute: sendAll)
        } else {
            queue.async(execute: sendAll)
        }
    }

    private func tearDownWindow(syncDisconnect: Bool) {
        guard !windowClosed else { return }
        windowClosed = true
        NotificationCenter.default.removeObserver(self, name: NSApplication.didUpdateNotification, object: NSApp)
        waiting = nil
        searchWork?.cancel()
        searchWork = nil
        teardownMenus()
        statusItem.uninstall()
        syncFileDropTargets()
        if let window { filePanel.ownerLost(window) }
        for layer in sheets { filePanel.ownerLost(layer.window) }
        cancelWindowServices()
        clearMedia()
        if serviceRetry != nil {
            serviceRetry = nil
            busy = false
        }
        if role == .primary {
            ownedCoordinator?.closeAllSecondariesImmediately()
        }
        disconnectConnection(sync: syncDisconnect)
        for session in [contentSession].compactMap({ $0 }) + detailStack + sheets.flatMap(\.stack) + retiredSheets {
            session.clearAllSecureValues()
            session.checkpoint?.cancel()
            session.checkpoint = nil
        }
        contentSession = nil
        detailStack = []
        sheets = []
        retiredSheets = []
        window?.delegate = nil
        window?.toolbar?.delegate = nil
        window?.toolbar = nil
        window?.contentViewController = nil
        if role == .secondary {
            parentCoordinator?.secondaryDidClose(self)
        } else if !busy {
            hooks.terminate()
        }
    }

    public func windowShouldClose(_ sender: NSWindow) -> Bool {
        if closing { return true }
        guard !blocksAppClose, coordinator?.isClosingAll != true else { return false }
        if role == .primary, let coordinator = ownedCoordinator {
            guard !coordinator.hasBusyOrBlockedSecondary else { return false }
            guard !coordinator.secondaries.isEmpty || anyDirty else { return true }
            coordinator.requestPrimaryClose(proceed: {
                self.closeAfterLeaveApproved()
            }, cancelled: {})
            return false
        }
        guard anyDirty else { return true }
        checkLeaveBeforeClose(proceed: {
            self.closeAfterLeaveApproved()
        }, cancelled: {})
        return false
    }

    public func windowWillClose(_ notification: Notification) {
        tearDownWindow(syncDisconnect: !busy)
    }

    public func windowDidBecomeKey(_ notification: Notification) { syncAppMenu() }
    public func windowDidResignKey(_ notification: Notification) { syncAppMenu() }
    public func windowDidBecomeMain(_ notification: Notification) {
        guard !isClosingOrClosed, let coordinator else { return }
        if coordinator.menuOwner !== self {
            coordinator.menuOwner?.appMenu.clear()
            coordinator.menuOwner = self
        }
        syncAppMenu()
    }
    public func windowDidResignMain(_ notification: Notification) { syncAppMenu() }
    public func windowWillBeginSheet(_ notification: Notification) { syncAppMenu() }
    public func windowDidEndSheet(_ notification: Notification) { syncAppMenu() }

    public func windowDidMiniaturize(_ notification: Notification) {
        syncFileDropTargets()
        cancelWindowServices()
        syncAppMenu()
    }

    public func windowDidDeminiaturize(_ notification: Notification) { syncAppMenu(); syncFileDropTargets() }

    private func cancelWindowServices() {
        if let window {
            share.ownerLost(window)
            printer.ownerLost(window)
        }
        for layer in sheets {
            share.ownerLost(layer.window)
            printer.ownerLost(layer.window)
        }
    }

    private func clearMedia() {
        pdfCoordinator.clear()
        content.media.clear()
        detail.media.clear()
        for layer in sheets { layer.controller.pane.media.clear() }
    }
}
