import Foundation

/// Pure-Foundation distraction-optimization validator, 5-deep template stack
/// machine, session lifecycle tracker, top-template action-ID allowlist filter,
/// bounded 32-entry FIFO event inbox with optional deduplication, and CarPlay
/// session bridge for gofastr.car/v1.
///
/// Contains zero UIKit or CarPlay imports so it compiles and executes directly
/// under both macOS Swift and Linux Swift.

// MARK: - Injectable Seams

protocol CarClock: AnyObject {
    func nowMillis() -> Int64
}

final class CarSystemClock: CarClock, @unchecked Sendable {
    func nowMillis() -> Int64 {
        let millis = Int64(Date().timeIntervalSince1970 * 1000.0)
        return millis > 0 ? millis : 1
    }
}

protocol CarIDGenerator: AnyObject {
    /// Generates a 32-character lowercase hexadecimal token.
    func nextHex32() -> String
}

final class CarRandomIDGenerator: CarIDGenerator, @unchecked Sendable {
    func nextHex32() -> String {
        var rng = SystemRandomNumberGenerator()
        let hi = rng.next()
        let lo = rng.next()
        return Self.hex64(hi) + Self.hex64(lo)
    }

    private static func hex64(_ value: UInt64) -> String {
        let digits: [UInt8] = Array("0123456789abcdef".utf8)
        var out = [UInt8](repeating: 0, count: 16)
        var v = value
        for idx in stride(from: 15, through: 0, by: -1) {
            out[idx] = digits[Int(v & 0x0F)]
            v >>= 4
        }
        return String(decoding: out, as: UTF8.self)
    }
}

/// Injectable presenter seam decoupled from CarPlay / UIKit.
protocol CarTemplatePresenter: AnyObject {
    /// Read-only projection availability check. Never starts a session or prompts.
    var isProjectionAvailable: Bool { get }

    /// Applies the validated template stack to the active host session.
    /// Must invoke `completion` once with true if applied or false if declined.
    func applyStack(
        session: CarTemplatePolicy.Session,
        operation: String,
        stack: [CarTemplatePolicy.RenderedTemplate],
        completion: @escaping @Sendable (Bool) -> Void
    )

    /// Releases presenter resources during teardown.
    func onTeardown()
}

extension CarTemplatePresenter {
    func onTeardown() {}
}

/// Low-level injectable CarPlay interface controller seam decoupled from CarPlay.
protocol CarSessionClient: AnyObject {
    var isConnected: Bool { get }

    func setRootTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    )

    func pushTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    )

    func popTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    )

    func popToRootTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    )

    func updateTopTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        stackDepth: Int,
        completion: @escaping @Sendable (Bool) -> Void
    )

    func detach()
}

extension CarSessionClient {
    func detach() {}
}

// MARK: - Wire & Domain Value Types

struct CarListItem: Equatable, Sendable {
    let id: String
    let title: String
    let subtitle: String
    let actionID: String

    init(id: String, title: String, subtitle: String = "", actionID: String = "") {
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.actionID = actionID
    }
}

struct CarGridItem: Equatable, Sendable {
    let id: String
    let title: String
    let actionID: String

    init(id: String, title: String, actionID: String) {
        self.id = id
        self.title = title
        self.actionID = actionID
    }
}

struct CarPaneRow: Equatable, Sendable {
    let id: String
    let title: String
    let subtitle: String

    init(id: String, title: String, subtitle: String = "") {
        self.id = id
        self.title = title
        self.subtitle = subtitle
    }
}

struct CarAction: Equatable, Sendable {
    let id: String
    let label: String
    let primary: Bool

    init(id: String, label: String, primary: Bool = false) {
        self.id = id
        self.label = label
        self.primary = primary
    }
}

struct CarTemplate: Equatable, Sendable {
    let id: String
    let kind: String
    let title: String
    let items: [CarListItem]
    let emptyText: String
    let gridItems: [CarGridItem]
    let message: String
    let paneRows: [CarPaneRow]
    let actions: [CarAction]
    let allowedActionIDs: Set<String>

    init(
        id: String,
        kind: String,
        title: String,
        items: [CarListItem] = [],
        emptyText: String = "",
        gridItems: [CarGridItem] = [],
        message: String = "",
        paneRows: [CarPaneRow] = [],
        actions: [CarAction] = []
    ) {
        self.id = id
        self.kind = kind
        self.title = title
        self.items = items
        self.emptyText = emptyText
        self.gridItems = gridItems
        self.message = message
        self.paneRows = paneRows
        self.actions = actions

        var allowed = Set<String>()
        for action in actions where !action.id.isEmpty {
            allowed.insert(action.id)
        }
        for item in items where !item.actionID.isEmpty {
            allowed.insert(item.actionID)
        }
        for item in gridItems where !item.actionID.isEmpty {
            allowed.insert(item.actionID)
        }
        self.allowedActionIDs = allowed
    }
}

enum CarRequestError: Error, Equatable {
    case invalid(String)

    var message: String {
        switch self {
        case .invalid(let text): return text
        }
    }
}

struct CarRequest: Equatable, Sendable {
    let operation: String
    let template: CarTemplate?
    let eventID: String

    init(operation: String, template: CarTemplate? = nil, eventID: String = "") {
        self.operation = operation
        self.template = template
        self.eventID = eventID
    }

    static func parse(_ payload: String) throws -> CarRequest {
        let utf8 = Array(payload.utf8)
        guard !utf8.isEmpty, utf8.count <= CarTemplatePolicy.maxRequestBytes else {
            throw CarRequestError.invalid("Car request payload size is invalid.")
        }
        // Reject leading UTF-8 BOM.
        if utf8.count >= 3 && utf8[0] == 0xEF && utf8[1] == 0xBB && utf8[2] == 0xBF {
            throw CarRequestError.invalid("Car request payload is invalid.")
        }
        let wire: WireRequest
        do {
            wire = try JSONDecoder().decode(WireRequest.self, from: Data(utf8))
        } catch let error as CarRequestError {
            throw error
        } catch {
            throw CarRequestError.invalid("Car request payload must be a valid JSON object.")
        }
        return wire.toRequest()
    }
}

struct CarEvent: Equatable, Sendable {
    let id: String
    let sessionID: String
    let kind: String
    let actionID: String
    let templateID: String
    let timestampMillis: Int64

    init(
        id: String,
        sessionID: String,
        kind: String,
        actionID: String = "",
        templateID: String = "",
        timestampMillis: Int64
    ) {
        self.id = id
        self.sessionID = sessionID
        self.kind = kind
        self.actionID = actionID
        self.templateID = templateID
        self.timestampMillis = timestampMillis
    }
}

struct CarSnapshot: Equatable, Sendable {
    let available: Bool
    let connected: Bool
    let state: String
    let sessionID: String
    let stackDepth: Int
    let pendingEvents: Int
    let hasAppliedField: Bool
    let applied: Bool
    let hasEventFields: Bool
    let hasEvent: Bool
    let event: CarEvent?
    let hasAcknowledgedField: Bool
    let acknowledged: Bool
}

enum CarOutcomeStatus: String, Equatable, Sendable {
    case completed
    case cancelled
    case denied
    case unsupported
    case failed
}

struct CarOutcome: Equatable, Sendable {
    let status: CarOutcomeStatus
    let message: String
    let result: CarSnapshot?

    static func completed(_ result: CarSnapshot) -> CarOutcome {
        CarOutcome(status: .completed, message: "", result: result)
    }

    static func error(_ status: CarOutcomeStatus, _ message: String) -> CarOutcome {
        CarOutcome(status: status, message: message, result: nil)
    }

    static func failed(_ message: String) -> CarOutcome {
        .error(.failed, message)
    }

    static func unsupported(_ message: String) -> CarOutcome {
        .error(.unsupported, message)
    }

    static func cancelled(_ message: String) -> CarOutcome {
        .error(.cancelled, message)
    }

    /// Encodes a completed snapshot into the exact wire JSON expected by Go's
    /// `car.DecodeResult` and `Request.Accept`, matching `encoding/json` output.
    func encodeResultJSON() -> String? {
        guard status == .completed, let snap = result else {
            return nil
        }
        let wireEvent: WireResultEvent?
        if snap.hasEventFields && snap.hasEvent, let event = snap.event {
            wireEvent = WireResultEvent(
                id: event.id,
                sessionId: event.sessionID,
                kind: event.kind,
                actionId: event.actionID.isEmpty ? nil : event.actionID,
                templateId: event.templateID.isEmpty ? nil : event.templateID,
                timestampMillis: event.timestampMillis
            )
        } else {
            wireEvent = nil
        }
        let wire = WireResult(
            available: snap.available,
            connected: snap.connected,
            state: snap.state,
            sessionId: snap.sessionID.isEmpty ? nil : snap.sessionID,
            stackDepth: snap.stackDepth,
            pendingEvents: snap.pendingEvents,
            applied: snap.hasAppliedField ? snap.applied : nil,
            hasEvent: snap.hasEventFields ? snap.hasEvent : nil,
            event: wireEvent,
            acknowledged: snap.hasAcknowledgedField ? snap.acknowledged : nil
        )
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        guard let data = try? encoder.encode(wire),
              data.count <= CarTemplatePolicy.maxResultBytes else {
            return nil
        }
        return String(decoding: data, as: UTF8.self)
    }
}

// MARK: - Strict Wire Decoding & Encoding Helpers

private struct DynamicCodingKey: CodingKey {
    let stringValue: String
    let intValue: Int?

    init(_ stringValue: String) {
        self.stringValue = stringValue
        self.intValue = nil
    }

    init?(stringValue: String) {
        self.stringValue = stringValue
        self.intValue = nil
    }

    init?(intValue: Int) {
        self.stringValue = String(intValue)
        self.intValue = intValue
    }
}

private func checkAllowedKeys(
    _ container: KeyedDecodingContainer<DynamicCodingKey>,
    allowed: Set<String>,
    scope: String
) throws {
    for key in container.allKeys where !allowed.contains(key.stringValue) {
        throw CarRequestError.invalid("Unknown field in car \(scope).")
    }
}

private struct WireListItem: Decodable {
    private static let allowedKeys: Set<String> = ["id", "title", "subtitle", "actionId"]

    let id: String
    let title: String
    let subtitle: String
    let actionId: String

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: DynamicCodingKey.self)
        try checkAllowedKeys(container, allowed: Self.allowedKeys, scope: "list item")
        self.id = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("id")) ?? ""
        self.title = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("title")) ?? ""
        self.subtitle = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("subtitle")) ?? ""
        self.actionId = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("actionId")) ?? ""
    }
}

private struct WireGridItem: Decodable {
    private static let allowedKeys: Set<String> = ["id", "title", "actionId"]

    let id: String
    let title: String
    let actionId: String

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: DynamicCodingKey.self)
        try checkAllowedKeys(container, allowed: Self.allowedKeys, scope: "grid item")
        self.id = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("id")) ?? ""
        self.title = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("title")) ?? ""
        self.actionId = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("actionId")) ?? ""
    }
}

private struct WirePaneRow: Decodable {
    private static let allowedKeys: Set<String> = ["id", "title", "subtitle"]

    let id: String
    let title: String
    let subtitle: String

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: DynamicCodingKey.self)
        try checkAllowedKeys(container, allowed: Self.allowedKeys, scope: "pane row")
        self.id = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("id")) ?? ""
        self.title = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("title")) ?? ""
        self.subtitle = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("subtitle")) ?? ""
    }
}

private struct WireAction: Decodable {
    private static let allowedKeys: Set<String> = ["id", "label", "primary"]

    let id: String
    let label: String
    let primary: Bool

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: DynamicCodingKey.self)
        try checkAllowedKeys(container, allowed: Self.allowedKeys, scope: "action")
        self.id = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("id")) ?? ""
        self.label = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("label")) ?? ""
        self.primary = try container.decodeIfPresent(Bool.self, forKey: DynamicCodingKey("primary")) ?? false
    }
}

private struct WireTemplate: Decodable {
    private static let allowedKeys: Set<String> = [
        "id", "kind", "title", "items", "emptyText", "gridItems", "message", "paneRows", "actions"
    ]

    let id: String
    let kind: String
    let title: String
    let items: [WireListItem]
    let emptyText: String
    let gridItems: [WireGridItem]
    let message: String
    let paneRows: [WirePaneRow]
    let actions: [WireAction]

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: DynamicCodingKey.self)
        try checkAllowedKeys(container, allowed: Self.allowedKeys, scope: "template")
        self.id = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("id")) ?? ""
        self.kind = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("kind")) ?? ""
        self.title = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("title")) ?? ""
        self.items = try container.decodeIfPresent([WireListItem].self, forKey: DynamicCodingKey("items")) ?? []
        self.emptyText = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("emptyText")) ?? ""
        self.gridItems = try container.decodeIfPresent([WireGridItem].self, forKey: DynamicCodingKey("gridItems")) ?? []
        self.message = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("message")) ?? ""
        self.paneRows = try container.decodeIfPresent([WirePaneRow].self, forKey: DynamicCodingKey("paneRows")) ?? []
        self.actions = try container.decodeIfPresent([WireAction].self, forKey: DynamicCodingKey("actions")) ?? []
    }

    func toTemplate() -> CarTemplate {
        CarTemplate(
            id: id,
            kind: kind,
            title: title,
            items: items.map { CarListItem(id: $0.id, title: $0.title, subtitle: $0.subtitle, actionID: $0.actionId) },
            emptyText: emptyText,
            gridItems: gridItems.map { CarGridItem(id: $0.id, title: $0.title, actionID: $0.actionId) },
            message: message,
            paneRows: paneRows.map { CarPaneRow(id: $0.id, title: $0.title, subtitle: $0.subtitle) },
            actions: actions.map { CarAction(id: $0.id, label: $0.label, primary: $0.primary) }
        )
    }
}

private struct WireRequest: Decodable {
    private static let allowedKeys: Set<String> = ["operation", "template", "eventId"]

    let operation: String
    let template: WireTemplate?
    let eventId: String

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: DynamicCodingKey.self)
        try checkAllowedKeys(container, allowed: Self.allowedKeys, scope: "request")
        self.operation = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("operation")) ?? ""
        self.template = try container.decodeIfPresent(WireTemplate.self, forKey: DynamicCodingKey("template"))
        self.eventId = try container.decodeIfPresent(String.self, forKey: DynamicCodingKey("eventId")) ?? ""
    }

    func toRequest() -> CarRequest {
        CarRequest(operation: operation, template: template?.toTemplate(), eventID: eventId)
    }
}

private struct WireResultEvent: Encodable {
    let id: String
    let sessionId: String
    let kind: String
    let actionId: String?
    let templateId: String?
    let timestampMillis: Int64
}

private struct WireResult: Encodable {
    let available: Bool
    let connected: Bool
    let state: String
    let sessionId: String?
    let stackDepth: Int
    let pendingEvents: Int
    let applied: Bool?
    let hasEvent: Bool?
    let event: WireResultEvent?
    let acknowledged: Bool?
}

// MARK: - CarTemplatePolicy

final class CarTemplatePolicy: @unchecked Sendable {
    static let capability = "gofastr.car/v1"

    static let maxStackDepth = 5
    static let maxListItems = 12
    static let maxGridItems = 8
    static let maxPaneRows = 4
    static let maxActions = 2
    static let maxTitleBytes = 64
    static let maxSubtitleBytes = 96
    static let maxGridTitleBytes = 48
    static let maxActionLabelBytes = 48
    static let maxEmptyTextBytes = 128
    static let maxMessageBytes = 240
    static let maxInboxEvents = 32
    static let maxDedupeEntries = 64
    static let maxRequestBytes = 8192
    static let maxResultBytes = 64 * 1024

    static let kindList = "list"
    static let kindGrid = "grid"
    static let kindMessage = "message"
    static let kindPane = "pane"

    static let stateDisconnected = "disconnected"
    static let stateConnected = "connected"
    static let stateForeground = "foreground"
    static let stateBackground = "background"

    static let eventConnected = "connected"
    static let eventDisconnected = "disconnected"
    static let eventForeground = "foreground"
    static let eventBackground = "background"
    static let eventAction = "action"
    static let eventTemplatePopped = "template-popped"

    static let opStatus = "status"
    static let opSetRoot = "set-root"
    static let opPush = "push"
    static let opPop = "pop"
    static let opPopToRoot = "pop-to-root"
    static let opUpdate = "update"
    static let opNextEvent = "next-event"
    static let opAcknowledge = "acknowledge"

    static let allOperations: [String] = [
        opStatus,
        opSetRoot,
        opPush,
        opPop,
        opPopToRoot,
        opUpdate,
        opNextEvent,
        opAcknowledge
    ]

    /// Lifecycle callbacks bound to one host projection session.
    final class Session: @unchecked Sendable {
        private weak var policy: CarTemplatePolicy?

        fileprivate init(policy: CarTemplatePolicy) {
            self.policy = policy
        }

        @discardableResult
        func onConnected() -> Bool {
            policy?.onConnected(self) ?? false
        }

        @discardableResult
        func onForeground() -> Bool {
            policy?.onVisibilityChanged(self, nextState: CarTemplatePolicy.stateForeground, eventKind: CarTemplatePolicy.eventForeground) ?? false
        }

        @discardableResult
        func onBackground() -> Bool {
            policy?.onVisibilityChanged(self, nextState: CarTemplatePolicy.stateBackground, eventKind: CarTemplatePolicy.eventBackground) ?? false
        }

        @discardableResult
        func onDisconnected() -> Bool {
            policy?.onDisconnected(self) ?? false
        }
    }

    /// Callback identity bound to one rendered instance of a validated template.
    final class RenderedTemplate: @unchecked Sendable {
        let template: CarTemplate
        private weak var policy: CarTemplatePolicy?

        fileprivate init(policy: CarTemplatePolicy, template: CarTemplate) {
            self.policy = policy
            self.template = template
        }

        @discardableResult
        func onAction(_ actionID: String, dedupeKey: String? = nil) -> Bool {
            policy?.onAction(self, actionID: actionID, dedupeKey: dedupeKey) ?? false
        }

        @discardableResult
        func onHeadUnitPop() -> Bool {
            policy?.onHeadUnitPop(self) ?? false
        }

        @discardableResult
        func onHeadUnitRemoved() -> Bool {
            policy?.onHeadUnitRemoved(self) ?? false
        }
    }

    private final class InFlightApply: @unchecked Sendable {
        let session: Session
        let generation: UInt64
        private let lock = NSLock()
        private var settled = false
        private let callback: @Sendable (CarOutcome) -> Void

        init(session: Session, generation: UInt64, callback: @escaping @Sendable (CarOutcome) -> Void) {
            self.session = session
            self.generation = generation
            self.callback = callback
        }

        var isSettled: Bool {
            lock.lock()
            defer { lock.unlock() }
            return settled
        }

        func settle(_ outcome: CarOutcome) {
            lock.lock()
            guard !settled else {
                lock.unlock()
                return
            }
            settled = true
            lock.unlock()
            callback(outcome)
        }
    }

    private let presenter: CarTemplatePresenter?
    private let clock: CarClock
    private let ids: CarIDGenerator
    private let lock = NSLock()

    private var stack: [RenderedTemplate] = []
    private var inbox: [CarEvent] = []
    private var dedupeKeys: [String] = []
    private var stateValue: String = CarTemplatePolicy.stateDisconnected
    private var sessionIDValue: String = ""
    private var pendingSession: Session?
    private var activeSession: Session?
    private var sessionGeneration: UInt64 = 0
    private var stackRevision: UInt64 = 0
    private var activeApply: InFlightApply?
    private var hasObservedSession = false
    private var disposed = false

    init(
        presenter: CarTemplatePresenter?,
        clock: CarClock = CarSystemClock(),
        ids: CarIDGenerator = CarRandomIDGenerator()
    ) {
        self.presenter = presenter
        self.clock = clock
        self.ids = ids
    }

    // MARK: Inspection & Capability Discovery

    var isDisposed: Bool {
        lock.lock()
        defer { lock.unlock() }
        return disposed
    }

    var state: String {
        lock.lock()
        defer { lock.unlock() }
        return stateValue
    }

    var sessionID: String {
        lock.lock()
        defer { lock.unlock() }
        return sessionIDValue
    }

    var stackDepth: Int {
        lock.lock()
        defer { lock.unlock() }
        return stack.count
    }

    var stackSnapshot: [CarTemplate] {
        lock.lock()
        defer { lock.unlock() }
        return stack.map(\.template)
    }

    var pendingEventCount: Int {
        lock.lock()
        defer { lock.unlock() }
        return inbox.count
    }

    /// Read-only capability discovery. Never starts a session or prompts.
    func operations() -> [String] {
        if isDisposed {
            return []
        }
        let bridgeReady = presenter?.isProjectionAvailable ?? false
        lock.lock()
        defer { lock.unlock() }
        if disposed {
            return []
        }
        if bridgeReady {
            return Self.allOperations
        }
        if !inbox.isEmpty {
            return [Self.opStatus, Self.opNextEvent, Self.opAcknowledge]
        }
        if activeSession != nil {
            return [Self.opStatus]
        }
        return []
    }

    var capabilityStatus: String {
        operations().isEmpty ? "unavailable" : "available"
    }

    // MARK: Session & Rendered Callbacks

    /// Creates callbacks for a new host session before it connects.
    func newSession() -> Session {
        let session = Session(policy: self)
        lock.lock()
        if !disposed && presenter != nil {
            pendingSession = session
        }
        lock.unlock()
        return session
    }

    private func onConnected(_ session: Session) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        guard !disposed, session === pendingSession, activeSession == nil else {
            return false
        }
        let nextSession = "car-" + ids.nextHex32()
        guard Self.isValidSessionID(nextSession) else {
            return false
        }
        pendingSession = nil
        activeSession = session
        sessionGeneration &+= 1
        hasObservedSession = true
        sessionIDValue = nextSession
        stateValue = Self.stateConnected
        enqueueLocked(CarEvent(
            id: nextEventIDLocked(),
            sessionID: sessionIDValue,
            kind: Self.eventConnected,
            timestampMillis: positiveTimestamp()
        ))
        return true
    }

    private func onVisibilityChanged(_ session: Session, nextState: String, eventKind: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        guard !disposed, session === activeSession, nextState != stateValue else {
            return false
        }
        stateValue = nextState
        enqueueLocked(CarEvent(
            id: nextEventIDLocked(),
            sessionID: sessionIDValue,
            kind: eventKind,
            timestampMillis: positiveTimestamp()
        ))
        return true
    }

    private func onDisconnected(_ session: Session) -> Bool {
        let pendingApply: InFlightApply?
        lock.lock()
        if session === pendingSession {
            pendingSession = nil
        }
        guard !disposed, session === activeSession else {
            lock.unlock()
            return false
        }
        let endedSessionID = sessionIDValue
        activeSession = nil
        sessionGeneration &+= 1
        stateValue = Self.stateDisconnected
        sessionIDValue = ""
        stack.removeAll()
        stackRevision &+= 1
        if let currentApply = activeApply, currentApply.session === session {
            pendingApply = currentApply
            activeApply = nil
        } else {
            pendingApply = nil
        }
        enqueueLocked(CarEvent(
            id: nextEventIDLocked(),
            sessionID: endedSessionID,
            kind: Self.eventDisconnected,
            timestampMillis: positiveTimestamp()
        ))
        lock.unlock()

        pendingApply?.settle(.failed("Car session disconnected during the template operation."))
        return true
    }

    /// Records a driver action only when connected, `rendered` is the current top
    /// template, `actionID` appears on its allowlist, and optional `dedupeKey` has
    /// not already been accepted.
    private func onAction(_ rendered: RenderedTemplate, actionID: String, dedupeKey: String?) -> Bool {
        guard Self.isSafeToken(actionID) else {
            return false
        }
        let normalizedDedupe: String?
        if let key = dedupeKey, !key.isEmpty {
            guard Self.isSafeToken(key) else {
                return false
            }
            normalizedDedupe = key
        } else {
            normalizedDedupe = nil
        }

        lock.lock()
        defer { lock.unlock() }
        guard !disposed,
              let top = stack.last,
              top === rendered,
              top.template.allowedActionIDs.contains(actionID) else {
            return false
        }
        if let key = normalizedDedupe {
            if dedupeKeys.contains(key) {
                return false
            }
            dedupeKeys.append(key)
            while dedupeKeys.count > Self.maxDedupeEntries {
                dedupeKeys.removeFirst()
            }
        }
        enqueueLocked(CarEvent(
            id: nextEventIDLocked(),
            sessionID: sessionIDValue,
            kind: Self.eventAction,
            actionID: actionID,
            templateID: top.template.id,
            timestampMillis: positiveTimestamp()
        ))
        return true
    }

    /// Handles head-unit back navigation. Refuses to pop below root depth 1 and
    /// records a `template-popped` event for the popped top template.
    private func onHeadUnitPop(_ rendered: RenderedTemplate) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        guard !disposed, stack.count > 1, stack.last === rendered else {
            return false
        }
        stack.removeLast()
        stackRevision &+= 1
        enqueueLocked(CarEvent(
            id: nextEventIDLocked(),
            sessionID: sessionIDValue,
            kind: Self.eventTemplatePopped,
            templateID: rendered.template.id,
            timestampMillis: positiveTimestamp()
        ))
        return true
    }

    /// Reconciles a non-root template removed from the head-unit stack (for
    /// example when a driver back navigation occurred while another stack
    /// mutation was in flight). Never removes the root template at index 0.
    private func onHeadUnitRemoved(_ rendered: RenderedTemplate) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        guard !disposed,
              stack.count > 1,
              let index = stack.lastIndex(where: { $0 === rendered }),
              index > 0 else {
            return false
        }
        stack.remove(at: index)
        stackRevision &+= 1
        enqueueLocked(CarEvent(
            id: nextEventIDLocked(),
            sessionID: sessionIDValue,
            kind: Self.eventTemplatePopped,
            templateID: rendered.template.id,
            timestampMillis: positiveTimestamp()
        ))
        return true
    }

    // MARK: Execution & Lifecycle

    /// Executes one validated `CarRequest` asynchronously and invokes `completion`
    /// exactly once.
    func execute(_ request: CarRequest, completion: @escaping @Sendable (CarOutcome) -> Void) {
        let initialSession: Session?
        lock.lock()
        if disposed {
            lock.unlock()
            completion(.failed("Car adapter has been torn down."))
            return
        }
        initialSession = activeSession
        lock.unlock()

        if let validationError = Self.validateRequest(request) {
            completion(.failed(validationError))
            return
        }

        let bridgeReady = presenter?.isProjectionAvailable ?? false

        let candidate: [RenderedTemplate]
        let revision: UInt64
        let flight: InFlightApply
        let currentSession: Session

        lock.lock()
        if disposed {
            lock.unlock()
            completion(.failed("Car adapter has been torn down."))
            return
        }

        if request.operation == Self.opStatus {
            let snap = statusSnapshotLocked(available: bridgeReady, bridgeReady: bridgeReady)
            lock.unlock()
            completion(.completed(snap))
            return
        }

        if request.operation == Self.opNextEvent {
            if !bridgeReady && inbox.isEmpty && !hasObservedSession {
                lock.unlock()
                completion(.unsupported("CarPlay projection is unavailable."))
                return
            }
            let snap = nextEventSnapshotLocked(available: bridgeReady, bridgeReady: bridgeReady, head: inbox.first)
            lock.unlock()
            completion(.completed(snap))
            return
        }

        if request.operation == Self.opAcknowledge {
            if !bridgeReady && inbox.isEmpty && !hasObservedSession {
                lock.unlock()
                completion(.unsupported("CarPlay projection is unavailable."))
                return
            }
            let removed = removeEventLocked(request.eventID)
            let snap = acknowledgeSnapshotLocked(available: bridgeReady, bridgeReady: bridgeReady, acknowledged: removed)
            lock.unlock()
            completion(.completed(snap))
            return
        }

        guard bridgeReady, let presenter else {
            lock.unlock()
            completion(.unsupported("CarPlay projection is unavailable."))
            return
        }

        if initialSession !== activeSession {
            lock.unlock()
            completion(.failed("Car session changed before the template operation."))
            return
        }

        guard let session = activeSession else {
            let snap = appliedSnapshotLocked(available: true, applied: false)
            lock.unlock()
            completion(.completed(snap))
            return
        }

        if activeApply != nil {
            lock.unlock()
            completion(.failed("A car template operation is still in progress."))
            return
        }

        var nextStack = stack
        switch request.operation {
        case Self.opSetRoot:
            guard let template = request.template else {
                lock.unlock()
                completion(.failed("Operation requires a template."))
                return
            }
            nextStack = [RenderedTemplate(policy: self, template: template)]

        case Self.opPush:
            guard let template = request.template else {
                lock.unlock()
                completion(.failed("Operation requires a template."))
                return
            }
            if stack.isEmpty {
                lock.unlock()
                completion(.failed("Set a root template before pushing."))
                return
            }
            if stack.count >= Self.maxStackDepth {
                lock.unlock()
                completion(.failed("Car template stack limit reached."))
                return
            }
            nextStack.append(RenderedTemplate(policy: self, template: template))

        case Self.opPop, Self.opPopToRoot:
            if stack.isEmpty {
                lock.unlock()
                completion(.failed("No root template is active."))
                return
            }
            if stack.count == 1 {
                let snap = appliedSnapshotLocked(available: true, applied: false)
                lock.unlock()
                completion(.completed(snap))
                return
            }
            let keep = request.operation == Self.opPop ? stack.count - 1 : 1
            nextStack = Array(stack.prefix(keep))

        case Self.opUpdate:
            guard let template = request.template else {
                lock.unlock()
                completion(.failed("Operation requires a template."))
                return
            }
            if stack.isEmpty {
                lock.unlock()
                completion(.failed("No active template to update."))
                return
            }
            nextStack[nextStack.count - 1] = RenderedTemplate(policy: self, template: template)

        default:
            lock.unlock()
            completion(.failed("Unsupported car operation."))
            return
        }

        candidate = nextStack
        revision = stackRevision
        currentSession = session
        let generation = sessionGeneration
        flight = InFlightApply(session: currentSession, generation: generation, callback: completion)
        activeApply = flight
        lock.unlock()

        presenter.applyStack(session: currentSession, operation: request.operation, stack: candidate) { [weak self] applied in
            guard let self else {
                flight.settle(.failed("Car adapter has been torn down."))
                return
            }
            self.lock.lock()
            if self.activeApply === flight {
                self.activeApply = nil
            }
            if self.disposed {
                self.lock.unlock()
                flight.settle(.failed("Car adapter has been torn down."))
                return
            }
            if currentSession !== self.activeSession || generation != self.sessionGeneration {
                self.lock.unlock()
                flight.settle(.failed("Car session disconnected during the template operation."))
                return
            }
            if revision != self.stackRevision {
                self.lock.unlock()
                flight.settle(.failed("Car session or template stack changed during the operation."))
                return
            }
            if applied {
                self.stack = candidate
                self.stackRevision &+= 1
            }
            if flight.isSettled {
                self.lock.unlock()
                return
            }
            let snap = self.appliedSnapshotLocked(available: true, applied: applied)
            self.lock.unlock()
            flight.settle(.completed(snap))
        }
    }

    /// Cancels the caller's wait on any currently in-flight stack operation
    /// with `.cancelled`.
    ///
    /// Serialization (`activeApply`) stays held until the in-flight native
    /// mutation settles, the session disconnects, or teardown runs so another
    /// stack operation cannot overlap the running CarPlay transition. When the
    /// native completion arrives on the same connected session, `stack` is
    /// reconciled to match the applied native state.
    func cancelActiveOperation() {
        lock.lock()
        let pending = activeApply
        lock.unlock()
        pending?.settle(.cancelled("Car template operation was cancelled."))
    }

    /// Permanently tears down the policy, settles any in-flight operation, clears
    /// all state, and notifies the presenter once outside the lock.
    func teardown() {
        lock.lock()
        if disposed {
            lock.unlock()
            return
        }
        disposed = true
        stateValue = Self.stateDisconnected
        sessionIDValue = ""
        pendingSession = nil
        activeSession = nil
        sessionGeneration &+= 1
        hasObservedSession = false
        stack.removeAll()
        inbox.removeAll()
        dedupeKeys.removeAll()
        stackRevision &+= 1
        let pending = activeApply
        activeApply = nil
        lock.unlock()

        pending?.settle(.failed("Car adapter has been torn down."))
        presenter?.onTeardown()
    }

    // MARK: Snapshot Builders

    private func statusSnapshotLocked(available: Bool, bridgeReady: Bool) -> CarSnapshot {
        let connected = bridgeReady && activeSession != nil
        return CarSnapshot(
            available: available,
            connected: connected,
            state: connected ? stateValue : Self.stateDisconnected,
            sessionID: connected ? sessionIDValue : "",
            stackDepth: connected ? stack.count : 0,
            pendingEvents: inbox.count,
            hasAppliedField: false,
            applied: false,
            hasEventFields: false,
            hasEvent: false,
            event: nil,
            hasAcknowledgedField: false,
            acknowledged: false
        )
    }

    private func appliedSnapshotLocked(available: Bool, applied: Bool) -> CarSnapshot {
        let connected = available && stateValue != Self.stateDisconnected
        return CarSnapshot(
            available: available,
            connected: connected,
            state: connected ? stateValue : Self.stateDisconnected,
            sessionID: connected ? sessionIDValue : "",
            stackDepth: connected ? stack.count : 0,
            pendingEvents: inbox.count,
            hasAppliedField: true,
            applied: applied,
            hasEventFields: false,
            hasEvent: false,
            event: nil,
            hasAcknowledgedField: false,
            acknowledged: false
        )
    }

    private func nextEventSnapshotLocked(available: Bool, bridgeReady: Bool, head: CarEvent?) -> CarSnapshot {
        let connected = bridgeReady && stateValue != Self.stateDisconnected
        return CarSnapshot(
            available: available,
            connected: connected,
            state: connected ? stateValue : Self.stateDisconnected,
            sessionID: connected ? sessionIDValue : "",
            stackDepth: connected ? stack.count : 0,
            pendingEvents: inbox.count,
            hasAppliedField: false,
            applied: false,
            hasEventFields: true,
            hasEvent: head != nil,
            event: head,
            hasAcknowledgedField: false,
            acknowledged: false
        )
    }

    private func acknowledgeSnapshotLocked(available: Bool, bridgeReady: Bool, acknowledged: Bool) -> CarSnapshot {
        let connected = bridgeReady && stateValue != Self.stateDisconnected
        return CarSnapshot(
            available: available,
            connected: connected,
            state: connected ? stateValue : Self.stateDisconnected,
            sessionID: connected ? sessionIDValue : "",
            stackDepth: connected ? stack.count : 0,
            pendingEvents: inbox.count,
            hasAppliedField: false,
            applied: false,
            hasEventFields: false,
            hasEvent: false,
            event: nil,
            hasAcknowledgedField: true,
            acknowledged: acknowledged
        )
    }

    // MARK: Inbox Helpers

    private func enqueueLocked(_ event: CarEvent) {
        while inbox.count >= Self.maxInboxEvents {
            inbox.removeFirst()
        }
        inbox.append(event)
    }

    private func removeEventLocked(_ eventID: String) -> Bool {
        if let index = inbox.firstIndex(where: { $0.id == eventID }) {
            inbox.remove(at: index)
            return true
        }
        return false
    }

    private func nextEventIDLocked() -> String {
        let id = "carevt-" + ids.nextHex32()
        precondition(Self.isValidEventID(id), "Generated invalid event ID")
        return id
    }

    private func positiveTimestamp() -> Int64 {
        let now = clock.nowMillis()
        return now > 0 ? now : 1
    }

    // MARK: Authoritative Validators (Parity with car.go & CarTemplatePolicy.java)

    static func validateRequest(_ request: CarRequest) -> String? {
        switch request.operation {
        case opStatus, opPop, opPopToRoot, opNextEvent:
            if request.template != nil || !request.eventID.isEmpty {
                return "Operation forbids template and eventId."
            }
            return nil

        case opSetRoot, opPush, opUpdate:
            guard let template = request.template else {
                return "Operation requires a template."
            }
            if !request.eventID.isEmpty {
                return "Operation forbids eventId."
            }
            return validateTemplate(template)

        case opAcknowledge:
            if request.template != nil {
                return "Acknowledge forbids template."
            }
            if !isValidEventID(request.eventID) {
                return "Acknowledge requires a valid eventId."
            }
            return nil

        default:
            return "Unsupported car operation."
        }
    }

    static func validateTemplate(_ template: CarTemplate) -> String? {
        if !isSafeToken(template.id) {
            return "Invalid template id."
        }
        if !isValidText(template.title, maxBytes: maxTitleBytes, required: true) {
            return "Invalid template title."
        }
        if template.actions.count > maxActions {
            return "Template actions exceed limit."
        }
        if let actionError = validateActions(template.actions) {
            return actionError
        }

        switch template.kind {
        case kindList:
            if !template.gridItems.isEmpty || !template.message.isEmpty || !template.paneRows.isEmpty {
                return "List template forbids gridItems, message, and paneRows."
            }
            if template.items.count > maxListItems {
                return "List items exceed limit."
            }
            if !isValidText(template.emptyText, maxBytes: maxEmptyTextBytes, required: false) {
                return "Invalid list emptyText."
            }
            var seen = Set<String>()
            for item in template.items {
                if !isSafeToken(item.id) || !seen.insert(item.id).inserted {
                    return "Invalid or duplicate list item id."
                }
                if !isValidText(item.title, maxBytes: maxTitleBytes, required: true) {
                    return "Invalid list item title."
                }
                if !isValidText(item.subtitle, maxBytes: maxSubtitleBytes, required: false) {
                    return "Invalid list item subtitle."
                }
                if !item.actionID.isEmpty && !isSafeToken(item.actionID) {
                    return "Invalid list item actionId."
                }
            }
            return nil

        case kindGrid:
            if !template.items.isEmpty || !template.emptyText.isEmpty
                || !template.message.isEmpty || !template.paneRows.isEmpty {
                return "Grid template forbids items, emptyText, message, and paneRows."
            }
            if template.gridItems.isEmpty || template.gridItems.count > maxGridItems {
                return "Grid template requires 1 to 8 gridItems."
            }
            var seen = Set<String>()
            for item in template.gridItems {
                if !isSafeToken(item.id) || !seen.insert(item.id).inserted {
                    return "Invalid or duplicate grid item id."
                }
                if !isValidText(item.title, maxBytes: maxGridTitleBytes, required: true) {
                    return "Invalid grid item title."
                }
                if !isSafeToken(item.actionID) {
                    return "Grid item requires a valid actionId."
                }
            }
            return nil

        case kindMessage:
            if !template.items.isEmpty || !template.emptyText.isEmpty
                || !template.gridItems.isEmpty || !template.paneRows.isEmpty {
                return "Message template forbids items, emptyText, gridItems, and paneRows."
            }
            if !isValidText(template.message, maxBytes: maxMessageBytes, required: true) {
                return "Message template requires valid message text."
            }
            if template.actions.isEmpty {
                return "Message template requires 1 to 2 actions."
            }
            return nil

        case kindPane:
            if !template.items.isEmpty || !template.emptyText.isEmpty
                || !template.gridItems.isEmpty || !template.message.isEmpty {
                return "Pane template forbids items, emptyText, gridItems, and message."
            }
            if template.paneRows.isEmpty || template.paneRows.count > maxPaneRows {
                return "Pane template requires 1 to 4 paneRows."
            }
            if template.actions.isEmpty {
                return "Pane template requires 1 to 2 actions."
            }
            var seen = Set<String>()
            for row in template.paneRows {
                if !isSafeToken(row.id) || !seen.insert(row.id).inserted {
                    return "Invalid or duplicate pane row id."
                }
                if !isValidText(row.title, maxBytes: maxTitleBytes, required: true) {
                    return "Invalid pane row title."
                }
                if !isValidText(row.subtitle, maxBytes: maxSubtitleBytes, required: false) {
                    return "Invalid pane row subtitle."
                }
            }
            return nil

        default:
            return "Unsupported template kind."
        }
    }

    private static func validateActions(_ actions: [CarAction]) -> String? {
        var seen = Set<String>()
        var primaries = 0
        for action in actions {
            if !isSafeToken(action.id) || !seen.insert(action.id).inserted {
                return "Invalid or duplicate action id."
            }
            if !isValidText(action.label, maxBytes: maxActionLabelBytes, required: true) {
                return "Invalid action label."
            }
            if action.primary {
                primaries += 1
                if primaries > 1 {
                    return "At most one primary action is allowed per template."
                }
            }
        }
        return nil
    }

    /// Exact parity with Go's `behavior.SafeToken`.
    static func isSafeToken(_ token: String) -> Bool {
        let bytes = Array(token.utf8)
        if bytes.isEmpty || bytes.count > 128 || token == "." || token == ".." {
            return false
        }
        for byte in bytes {
            let ok = (0x61...0x7A).contains(byte) // a-z
                || (0x41...0x5A).contains(byte)   // A-Z
                || (0x30...0x39).contains(byte)   // 0-9
                || byte == 0x2D                   // -
                || byte == 0x5F                   // _
                || byte == 0x2E                   // .
                || byte == 0x3A                   // :
            if !ok {
                return false
            }
        }
        return true
    }

    /// Exact parity with Go's `unicode.IsSpace` (Unicode White_Space).
    static func isGoUnicodeSpace(_ scalar: Unicode.Scalar) -> Bool {
        switch scalar.value {
        case 0x0009...0x000D,
             0x0020,
             0x0085,
             0x00A0,
             0x1680,
             0x2000...0x200A,
             0x2028,
             0x2029,
             0x202F,
             0x205F,
             0x3000:
            return true
        default:
            return false
        }
    }

    /// Exact parity with Go's `unicode.IsControl` (Unicode General Category Cc).
    static func isGoUnicodeControl(_ scalar: Unicode.Scalar) -> Bool {
        let v = scalar.value
        return v <= 0x001F || (v >= 0x007F && v <= 0x009F)
    }

    /// Exact parity with `validRequiredText` / `validOptionalText` + `uitext.Plain`.
    static func isValidText(_ value: String, maxBytes: Int, required: Bool) -> Bool {
        if value.isEmpty {
            return !required
        }
        if required && value.unicodeScalars.allSatisfy(isGoUnicodeSpace) {
            return false
        }
        guard value.utf8.count <= maxBytes else {
            return false
        }
        return value.unicodeScalars.allSatisfy { !isGoUnicodeControl($0) }
    }

    static func isValidSessionID(_ id: String) -> Bool {
        isValidPrefixedHexID(id, prefix: "car-")
    }

    static func isValidEventID(_ id: String) -> Bool {
        isValidPrefixedHexID(id, prefix: "carevt-")
    }

    private static func isValidPrefixedHexID(_ id: String, prefix: String) -> Bool {
        let idBytes = Array(id.utf8)
        let prefixBytes = Array(prefix.utf8)
        guard idBytes.count == prefixBytes.count + 32 else {
            return false
        }
        for i in 0..<prefixBytes.count where idBytes[i] != prefixBytes[i] {
            return false
        }
        for byte in idBytes[prefixBytes.count...] {
            let isDigit = (0x30...0x39).contains(byte)
            let isLowerHex = (0x61...0x66).contains(byte)
            if !isDigit && !isLowerHex {
                return false
            }
        }
        return true
    }
}

// MARK: - Pure-Foundation CarPlay Scene Bridge

/// Bridges a `CarSessionClient` (the real CarPlay `CPInterfaceController` wrapper
/// on iOS, or a test double on macOS/Linux) to `CarTemplatePolicy`.
///
/// Lock safety: `bridge.lock` is never held while calling `CarTemplatePolicy` or
/// `CarSessionClient` methods, preventing lock inversion or reentrant deadlocks.
final class CarPlaySessionBridge: CarTemplatePresenter, @unchecked Sendable {
    private let lock = NSLock()
    private weak var policy: CarTemplatePolicy?
    private var client: CarSessionClient?
    private var activeSession: CarTemplatePolicy.Session?
    private var sceneConfigured: Bool
    private var detached = false

    init(sceneConfigured: Bool = false) {
        self.sceneConfigured = sceneConfigured
    }

    func attach(policy: CarTemplatePolicy) {
        lock.lock()
        if !detached {
            self.policy = policy
        }
        lock.unlock()
    }

    var isDetached: Bool {
        lock.lock()
        defer { lock.unlock() }
        return detached
    }

    var isProjectionAvailable: Bool {
        lock.lock()
        let isOff = detached
        let configured = sceneConfigured
        let currentClient = client
        lock.unlock()
        if isOff {
            return false
        }
        return configured || (currentClient?.isConnected ?? false)
    }

    @discardableResult
    func handleDidConnect(client newClient: CarSessionClient) -> Bool {
        let previousClient: CarSessionClient?
        let previousSession: CarTemplatePolicy.Session?
        let currentPolicy: CarTemplatePolicy?

        lock.lock()
        guard !detached else {
            lock.unlock()
            return false
        }
        previousClient = self.client
        previousSession = self.activeSession
        self.client = newClient
        self.activeSession = nil
        currentPolicy = self.policy
        lock.unlock()

        if let previousSession {
            _ = previousSession.onDisconnected()
        }
        if let previousClient, previousClient !== newClient {
            previousClient.detach()
        }

        guard let currentPolicy else {
            return false
        }
        let nextSession = currentPolicy.newSession()

        lock.lock()
        guard !detached, self.client === newClient else {
            lock.unlock()
            _ = nextSession.onDisconnected()
            return false
        }
        self.activeSession = nextSession
        lock.unlock()

        return nextSession.onConnected()
    }

    @discardableResult
    func handleWillEnterForeground() -> Bool {
        lock.lock()
        let session = detached ? nil : activeSession
        lock.unlock()
        return session?.onForeground() ?? false
    }

    @discardableResult
    func handleDidEnterBackground() -> Bool {
        lock.lock()
        let session = detached ? nil : activeSession
        lock.unlock()
        return session?.onBackground() ?? false
    }

    @discardableResult
    func handleDidDisconnect(client disconnectedClient: CarSessionClient? = nil) -> Bool {
        let oldClient: CarSessionClient?
        let oldSession: CarTemplatePolicy.Session?

        lock.lock()
        guard !detached else {
            lock.unlock()
            return false
        }
        if let disconnectedClient, let current = self.client, current !== disconnectedClient {
            lock.unlock()
            return false
        }
        oldClient = self.client
        oldSession = self.activeSession
        self.client = nil
        self.activeSession = nil
        lock.unlock()

        let disconnected = oldSession?.onDisconnected() ?? false
        oldClient?.detach()
        return disconnected
    }

    func applyStack(
        session: CarTemplatePolicy.Session,
        operation: String,
        stack: [CarTemplatePolicy.RenderedTemplate],
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        lock.lock()
        let valid = !detached && session === activeSession
        let currentClient = valid ? client : nil
        lock.unlock()

        guard let currentClient, currentClient.isConnected else {
            completion(false)
            return
        }

        switch operation {
        case CarTemplatePolicy.opSetRoot:
            guard let root = stack.first else {
                completion(false)
                return
            }
            currentClient.setRootTemplate(root, animated: false, completion: completion)

        case CarTemplatePolicy.opPush:
            guard let top = stack.last else {
                completion(false)
                return
            }
            currentClient.pushTemplate(top, animated: true, completion: completion)

        case CarTemplatePolicy.opPop:
            currentClient.popTemplate(animated: true, completion: completion)

        case CarTemplatePolicy.opPopToRoot:
            currentClient.popToRootTemplate(animated: true, completion: completion)

        case CarTemplatePolicy.opUpdate:
            guard let top = stack.last else {
                completion(false)
                return
            }
            currentClient.updateTopTemplate(top, stackDepth: stack.count, completion: completion)

        default:
            completion(false)
        }
    }

    func detach() {
        let oldClient: CarSessionClient?
        lock.lock()
        if detached {
            lock.unlock()
            return
        }
        detached = true
        oldClient = client
        client = nil
        activeSession = nil
        policy = nil
        lock.unlock()

        oldClient?.detach()
    }

    func onTeardown() {
        detach()
    }
}

// MARK: - Pure-Foundation Interface Controller Client & Dynamic Value Box

/// Thread-safe mutable value store with a permanent detach tombstone.
/// Used by `GofastrCar` so grid image provider updates or clears take effect
/// immediately on an already-connected CarPlay session.
final class CarDynamicValueBox<Value>: @unchecked Sendable {
    private let lock = NSLock()
    private var value: Value?
    private var detached = false

    func set(_ newValue: Value?) {
        lock.lock()
        if !detached {
            value = newValue
        }
        lock.unlock()
    }

    func get() -> Value? {
        lock.lock()
        defer { lock.unlock() }
        return detached ? nil : value
    }

    func detach() {
        lock.lock()
        detached = true
        value = nil
        lock.unlock()
    }
}

/// Low-level driver seam wrapping one CarPlay `CPInterfaceController` (or a
/// test double on macOS/Linux).
protocol CarInterfaceControllerDriver: AnyObject {
    associatedtype NativeTemplate: AnyObject

    var isAlive: Bool { get }
    var liveTemplates: [NativeTemplate] { get }

    func runSerialized(_ work: @escaping @Sendable () -> Void)
    func buildTemplate(for rendered: CarTemplatePolicy.RenderedTemplate) -> NativeTemplate
    func updateInPlace(existing: NativeTemplate, with rendered: CarTemplatePolicy.RenderedTemplate) -> Bool

    func setRootTemplate(
        _ template: NativeTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    )

    func pushTemplate(
        _ template: NativeTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    )

    func popTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    )

    func popToRootTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    )

    func detachDriver()
}

/// Pure-Foundation `CarSessionClient` managing tracked native templates,
/// in-flight mutation serialization/suppression, non-root update pop+push
/// rollback/reconciliation, head-unit back-pop reconciliation, and permanent
/// detach settling.
final class CarInterfaceControllerClient<Driver: CarInterfaceControllerDriver>: CarSessionClient, @unchecked Sendable {
    private struct TrackedTemplate {
        let nativeTemplate: Driver.NativeTemplate
        var rendered: CarTemplatePolicy.RenderedTemplate
    }

    private final class PendingCompletion: @unchecked Sendable {
        let id: UInt64
        private let lock = NSLock()
        private var settled = false
        private let completion: @Sendable (Bool) -> Void

        init(id: UInt64, completion: @escaping @Sendable (Bool) -> Void) {
            self.id = id
            self.completion = completion
        }

        func settle(_ applied: Bool) {
            lock.lock()
            guard !settled else {
                lock.unlock()
                return
            }
            settled = true
            lock.unlock()
            completion(applied)
        }
    }

    private let lock = NSLock()
    private let driver: Driver
    private var detached = false
    private var nextCompletionID: UInt64 = 0
    private var pendingCompletions: [UInt64: PendingCompletion] = [:]

    // Accessed strictly inside `driver.runSerialized`.
    private var trackedTemplates: [TrackedTemplate] = []
    private var mutatingStackCount = 0

    init(driver: Driver) {
        self.driver = driver
    }

    var isConnected: Bool {
        !isDetached && driver.isAlive
    }

    private var isDetached: Bool {
        lock.lock()
        defer { lock.unlock() }
        return detached
    }

    private func registerCompletion(_ completion: @escaping @Sendable (Bool) -> Void) -> PendingCompletion? {
        lock.lock()
        guard !detached else {
            lock.unlock()
            return nil
        }
        nextCompletionID &+= 1
        let id = nextCompletionID
        let box = PendingCompletion(id: id, completion: completion)
        pendingCompletions[id] = box
        lock.unlock()
        return box
    }

    private func finishCompletion(_ box: PendingCompletion, applied: Bool) {
        lock.lock()
        pendingCompletions.removeValue(forKey: box.id)
        lock.unlock()
        box.settle(applied)
    }

    func setRootTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        guard let box = registerCompletion(completion) else {
            completion(false)
            return
        }
        driver.runSerialized { [weak self] in
            guard let self, !self.isDetached, self.driver.isAlive else {
                self?.finishCompletion(box, applied: false) ?? box.settle(false)
                return
            }
            self.setRootTemplateSerialized(template, animated: animated, box: box)
        }
    }

    private func setRootTemplateSerialized(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        box: PendingCompletion
    ) {
        let nativeTemplate = driver.buildTemplate(for: template)
        mutatingStackCount += 1
        driver.setRootTemplate(nativeTemplate, animated: animated) { [weak self] success in
            guard let self else {
                box.settle(false)
                return
            }
            self.driver.runSerialized { [weak self] in
                guard let self else {
                    box.settle(false)
                    return
                }
                if self.isDetached {
                    self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                    self.finishCompletion(box, applied: false)
                    return
                }
                if success {
                    self.trackedTemplates = [TrackedTemplate(nativeTemplate: nativeTemplate, rendered: template)]
                    self.finishCompletion(box, applied: true)
                    self.endMutationAndReconcile()
                } else {
                    self.endMutationAndReconcile()
                    self.finishCompletion(box, applied: false)
                }
            }
        }
    }

    func pushTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        guard let box = registerCompletion(completion) else {
            completion(false)
            return
        }
        driver.runSerialized { [weak self] in
            guard let self, !self.isDetached, self.driver.isAlive else {
                self?.finishCompletion(box, applied: false) ?? box.settle(false)
                return
            }
            let nativeTemplate = self.driver.buildTemplate(for: template)
            self.mutatingStackCount += 1
            self.driver.pushTemplate(nativeTemplate, animated: animated) { [weak self] success in
                guard let self else {
                    box.settle(false)
                    return
                }
                self.driver.runSerialized { [weak self] in
                    guard let self else {
                        box.settle(false)
                        return
                    }
                    if self.isDetached {
                        self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                        self.finishCompletion(box, applied: false)
                        return
                    }
                    if success {
                        self.trackedTemplates.append(TrackedTemplate(nativeTemplate: nativeTemplate, rendered: template))
                        self.finishCompletion(box, applied: true)
                        self.endMutationAndReconcile()
                    } else {
                        self.endMutationAndReconcile()
                        self.finishCompletion(box, applied: false)
                    }
                }
            }
        }
    }

    func popTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        guard let box = registerCompletion(completion) else {
            completion(false)
            return
        }
        driver.runSerialized { [weak self] in
            guard let self, !self.isDetached, self.driver.isAlive else {
                self?.finishCompletion(box, applied: false) ?? box.settle(false)
                return
            }
            self.mutatingStackCount += 1
            self.driver.popTemplate(animated: animated) { [weak self] success in
                guard let self else {
                    box.settle(false)
                    return
                }
                self.driver.runSerialized { [weak self] in
                    guard let self else {
                        box.settle(false)
                        return
                    }
                    if self.isDetached {
                        self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                        self.finishCompletion(box, applied: false)
                        return
                    }
                    if success {
                        if self.trackedTemplates.count > 1 {
                            self.trackedTemplates.removeLast()
                        }
                        self.finishCompletion(box, applied: true)
                        self.endMutationAndReconcile()
                    } else {
                        self.endMutationAndReconcile()
                        self.finishCompletion(box, applied: false)
                    }
                }
            }
        }
    }

    func popToRootTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        guard let box = registerCompletion(completion) else {
            completion(false)
            return
        }
        driver.runSerialized { [weak self] in
            guard let self, !self.isDetached, self.driver.isAlive else {
                self?.finishCompletion(box, applied: false) ?? box.settle(false)
                return
            }
            self.mutatingStackCount += 1
            self.driver.popToRootTemplate(animated: animated) { [weak self] success in
                guard let self else {
                    box.settle(false)
                    return
                }
                self.driver.runSerialized { [weak self] in
                    guard let self else {
                        box.settle(false)
                        return
                    }
                    if self.isDetached {
                        self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                        self.finishCompletion(box, applied: false)
                        return
                    }
                    if success {
                        if self.trackedTemplates.count > 1 {
                            self.trackedTemplates = [self.trackedTemplates[0]]
                        }
                        self.finishCompletion(box, applied: true)
                        self.endMutationAndReconcile()
                    } else {
                        self.endMutationAndReconcile()
                        self.finishCompletion(box, applied: false)
                    }
                }
            }
        }
    }

    func updateTopTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        stackDepth: Int,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        guard let box = registerCompletion(completion) else {
            completion(false)
            return
        }
        driver.runSerialized { [weak self] in
            guard let self, !self.isDetached, self.driver.isAlive else {
                self?.finishCompletion(box, applied: false) ?? box.settle(false)
                return
            }
            // Prefer in-place CarPlay updates when the active top template matches.
            if let lastIndex = self.trackedTemplates.indices.last {
                let existing = self.trackedTemplates[lastIndex].nativeTemplate
                if self.driver.updateInPlace(existing: existing, with: template) {
                    self.trackedTemplates[lastIndex].rendered = template
                    self.finishCompletion(box, applied: true)
                    return
                }
            }

            // Fallback when the template kind or immutable CPListTemplate title changed.
            if stackDepth <= 1 {
                self.setRootTemplateSerialized(template, animated: false, box: box)
                return
            }

            let previousTop = self.trackedTemplates.last
            let replacement = self.driver.buildTemplate(for: template)
            self.mutatingStackCount += 1
            self.driver.popTemplate(animated: false) { [weak self] popped in
                guard let self else {
                    box.settle(false)
                    return
                }
                self.driver.runSerialized { [weak self] in
                    guard let self else {
                        box.settle(false)
                        return
                    }
                    guard !self.isDetached, self.driver.isAlive else {
                        self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                        self.finishCompletion(box, applied: false)
                        return
                    }
                    guard popped else {
                        self.endMutationAndReconcile()
                        self.finishCompletion(box, applied: false)
                        return
                    }
                    self.driver.pushTemplate(replacement, animated: false) { [weak self] pushed in
                        guard let self else {
                            box.settle(false)
                            return
                        }
                        self.driver.runSerialized { [weak self] in
                            guard let self else {
                                box.settle(false)
                                return
                            }
                            guard !self.isDetached, self.driver.isAlive else {
                                self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                                self.finishCompletion(box, applied: false)
                                return
                            }
                            if pushed {
                                if !self.trackedTemplates.isEmpty {
                                    self.trackedTemplates[self.trackedTemplates.count - 1] = TrackedTemplate(
                                        nativeTemplate: replacement,
                                        rendered: template
                                    )
                                } else {
                                    self.trackedTemplates = [TrackedTemplate(nativeTemplate: replacement, rendered: template)]
                                }
                                self.finishCompletion(box, applied: true)
                                self.endMutationAndReconcile()
                                return
                            }

                            // Pop succeeded and replacement push failed while still connected.
                            // Attempt to restore the original top template; if restore also fails,
                            // reconcile trackedTemplates and CarTemplatePolicy.stack to the live stack.
                            guard let previousTop else {
                                self.endMutationAndReconcile()
                                self.finishCompletion(box, applied: false)
                                return
                            }
                            let restored = self.driver.buildTemplate(for: previousTop.rendered)
                            self.driver.pushTemplate(restored, animated: false) { [weak self] restoredOK in
                                guard let self else {
                                    box.settle(false)
                                    return
                                }
                                self.driver.runSerialized { [weak self] in
                                    guard let self else {
                                        box.settle(false)
                                        return
                                    }
                                    guard !self.isDetached, self.driver.isAlive else {
                                        self.mutatingStackCount = max(0, self.mutatingStackCount - 1)
                                        self.finishCompletion(box, applied: false)
                                        return
                                    }
                                    if restoredOK && !self.trackedTemplates.isEmpty {
                                        self.trackedTemplates[self.trackedTemplates.count - 1] = TrackedTemplate(
                                            nativeTemplate: restored,
                                            rendered: previousTop.rendered
                                        )
                                    }
                                    self.endMutationAndReconcile()
                                    self.finishCompletion(box, applied: false)
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    func handleTemplateDidDisappear() {
        driver.runSerialized { [weak self] in
            guard let self, !self.isDetached, self.mutatingStackCount == 0, self.driver.isAlive else {
                return
            }
            self.reconcileWithDriver()
        }
    }

    func detach() {
        let pending: [PendingCompletion]
        lock.lock()
        if detached {
            lock.unlock()
            return
        }
        detached = true
        pending = Array(pendingCompletions.values)
        pendingCompletions.removeAll()
        lock.unlock()

        driver.detachDriver()
        driver.runSerialized { [weak self] in
            self?.trackedTemplates.removeAll()
            self?.mutatingStackCount = 0
        }
        for box in pending {
            box.settle(false)
        }
    }

    /// Snapshot of currently tracked rendered templates (serialized access).
    func trackedRenderedTemplates() -> [CarTemplatePolicy.RenderedTemplate] {
        trackedTemplates.map(\.rendered)
    }

    private func endMutationAndReconcile() {
        mutatingStackCount = max(0, mutatingStackCount - 1)
        guard mutatingStackCount == 0, !isDetached, driver.isAlive else {
            return
        }
        reconcileWithDriver()
    }

    private func reconcileWithDriver() {
        let liveIDs = Set(driver.liveTemplates.map(ObjectIdentifier.init))
        while trackedTemplates.count > 1,
              let top = trackedTemplates.last,
              !liveIDs.contains(ObjectIdentifier(top.nativeTemplate)) {
            trackedTemplates.removeLast()
            _ = top.rendered.onHeadUnitPop()
        }
        if !liveIDs.isEmpty && trackedTemplates.count > 2 {
            for index in stride(from: trackedTemplates.count - 2, through: 1, by: -1) {
                if !liveIDs.contains(ObjectIdentifier(trackedTemplates[index].nativeTemplate)) {
                    let removed = trackedTemplates.remove(at: index)
                    _ = removed.rendered.onHeadUnitRemoved()
                }
            }
        }
    }
}
