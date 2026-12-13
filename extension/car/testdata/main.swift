import Dispatch
import Foundation

// Executable pure-Foundation test harness for unmodified CarTemplatePolicy.swift.
// Compiles and executes on both macOS Swift and Linux Swift.

private func fail(_ message: String, file: StaticString = #file, line: UInt = #line) -> Never {
    fputs("FAIL (\(file):\(line)): \(message)\n", stderr)
    exit(1)
}

private func check(_ condition: @autoclosure () -> Bool, _ message: String, file: StaticString = #file, line: UInt = #line) {
    if !condition() {
        fail(message, file: file, line: line)
    }
}

private final class AtomicBox<T>: @unchecked Sendable {
    private let lock = NSLock()
    private var storage: T
    init(_ value: T) { self.storage = value }
    func get() -> T {
        lock.lock()
        defer { lock.unlock() }
        return storage
    }
    func set(_ value: T) {
        lock.lock()
        storage = value
        lock.unlock()
    }
    func mutate<R>(_ body: (inout T) -> R) -> R {
        lock.lock()
        defer { lock.unlock() }
        return body(&storage)
    }
}

private final class FixedClock: CarClock, @unchecked Sendable {
    private let value: AtomicBox<Int64>
    init(_ start: Int64 = 1_700_000_000_000) { self.value = AtomicBox(start) }
    func nowMillis() -> Int64 {
        value.mutate { v in
            v += 1
            return v
        }
    }
}

private final class SequentialIDs: CarIDGenerator, @unchecked Sendable {
    private let counter = AtomicBox<UInt64>(0)
    func nextHex32() -> String {
        let next = counter.mutate { c -> UInt64 in
            c += 1
            return c
        }
        let hex = String(next, radix: 16, uppercase: false)
        return String(repeating: "0", count: max(0, 32 - hex.count)) + hex
    }
}

private final class RecordingPresenter: CarTemplatePresenter, @unchecked Sendable {
    private let lock = NSLock()
    var available: Bool = true
    var acceptApply: Bool = true
    var deferCompletion: Bool = false
    var teardownCount: Int = 0
    var duringApply: (() -> Void)?
    var operations: [String] = []
    var lastStack: [CarTemplatePolicy.RenderedTemplate] = []
    var deferredCompletions: [@Sendable (Bool) -> Void] = []

    var isProjectionAvailable: Bool {
        lock.lock()
        defer { lock.unlock() }
        return available
    }

    func applyStack(
        session: CarTemplatePolicy.Session,
        operation: String,
        stack: [CarTemplatePolicy.RenderedTemplate],
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        lock.lock()
        operations.append(operation)
        let shouldDefer = deferCompletion
        let accept = acceptApply
        let hook = duringApply
        if accept {
            lastStack = stack
        }
        if shouldDefer {
            deferredCompletions.append(completion)
            lock.unlock()
            return
        }
        lock.unlock()

        if accept {
            hook?()
        }
        completion(accept)
    }

    func finishDeferred(_ applied: Bool) {
        lock.lock()
        let pending = deferredCompletions
        deferredCompletions.removeAll()
        lock.unlock()
        for fn in pending {
            fn(applied)
        }
    }

    func onTeardown() {
        lock.lock()
        teardownCount += 1
        lock.unlock()
    }
}

private final class FakeCarSessionClient: CarSessionClient, @unchecked Sendable {
    private let lock = NSLock()
    var connectedValue = true
    var acceptMutations = true
    var detachCount = 0
    var recordedCalls: [String] = []
    var stack: [CarTemplatePolicy.RenderedTemplate] = []

    var isConnected: Bool {
        lock.lock()
        defer { lock.unlock() }
        return connectedValue && detachCount == 0
    }

    func setRootTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        lock.lock()
        recordedCalls.append("set-root:\(template.template.id)")
        let ok = acceptMutations && connectedValue && detachCount == 0
        if ok { stack = [template] }
        lock.unlock()
        completion(ok)
    }

    func pushTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        lock.lock()
        recordedCalls.append("push:\(template.template.id)")
        let ok = acceptMutations && connectedValue && detachCount == 0
        if ok { stack.append(template) }
        lock.unlock()
        completion(ok)
    }

    func popTemplate(animated: Bool, completion: @escaping @Sendable (Bool) -> Void) {
        lock.lock()
        recordedCalls.append("pop")
        let ok = acceptMutations && connectedValue && detachCount == 0 && stack.count > 1
        if ok { stack.removeLast() }
        lock.unlock()
        completion(ok)
    }

    func popToRootTemplate(animated: Bool, completion: @escaping @Sendable (Bool) -> Void) {
        lock.lock()
        recordedCalls.append("pop-to-root")
        let ok = acceptMutations && connectedValue && detachCount == 0 && stack.count > 1
        if ok { stack = [stack[0]] }
        lock.unlock()
        completion(ok)
    }

    func updateTopTemplate(
        _ template: CarTemplatePolicy.RenderedTemplate,
        stackDepth: Int,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        lock.lock()
        recordedCalls.append("update:\(template.template.id):\(stackDepth)")
        let ok = acceptMutations && connectedValue && detachCount == 0 && !stack.isEmpty
        if ok { stack[stack.count - 1] = template }
        lock.unlock()
        completion(ok)
    }

    func detach() {
        lock.lock()
        detachCount += 1
        connectedValue = false
        stack.removeAll()
        lock.unlock()
    }
}

private func runSync(_ policy: CarTemplatePolicy, _ request: CarRequest) -> CarOutcome {
    let box = AtomicBox<CarOutcome?>(nil)
    let count = AtomicBox<Int>(0)
    policy.execute(request) { outcome in
        count.mutate { $0 += 1 }
        box.set(outcome)
    }
    check(count.get() == 1, "execute must invoke completion exactly once, got \(count.get())")
    guard let result = box.get() else {
        fail("execute did not produce an outcome synchronously")
    }
    return result
}

private func sampleList(id: String = "root-list", title: String = "Favorites", rowAction: String = "nav-home", barAction: String = "refresh") -> CarTemplate {
    CarTemplate(
        id: id,
        kind: CarTemplatePolicy.kindList,
        title: title,
        items: [CarListItem(id: "row-1", title: "Home", subtitle: "12 min", actionID: rowAction)],
        actions: barAction.isEmpty ? [] : [CarAction(id: barAction, label: "Refresh", primary: true)]
    )
}

private func sampleGrid(id: String = "quick-grid", actionID: String = "find-fuel") -> CarTemplate {
    CarTemplate(
        id: id,
        kind: CarTemplatePolicy.kindGrid,
        title: "Quick",
        gridItems: [
            CarGridItem(id: "tile-1", title: "Fuel", actionID: actionID),
            CarGridItem(id: "tile-2", title: "Charge", actionID: "find-charge")
        ]
    )
}

private func sampleMessage(id: String = "alert-msg", actionID: String = "dismiss") -> CarTemplate {
    CarTemplate(
        id: id,
        kind: CarTemplatePolicy.kindMessage,
        title: "Notice",
        message: "Battery at 80%.",
        actions: [CarAction(id: actionID, label: "Dismiss", primary: true)]
    )
}

private func samplePane(id: String = "trip-pane", primary: String = "start", secondary: String = "cancel") -> CarTemplate {
    CarTemplate(
        id: id,
        kind: CarTemplatePolicy.kindPane,
        title: "Trip",
        paneRows: [
            CarPaneRow(id: "eta", title: "ETA", subtitle: "14:20"),
            CarPaneRow(id: "dist", title: "Distance", subtitle: "18 km")
        ],
        actions: [
            CarAction(id: primary, label: "Start", primary: true),
            CarAction(id: secondary, label: "Cancel", primary: false)
        ]
    )
}

// MARK: - Unit Test Suites

private func testRequestParsingAndStrictValidation() {
    // Reject empty, BOM, over-8KiB, non-object, trailing JSON, unknown fields, wrong types.
    let badPayloads: [String] = [
        "",
        "\u{FEFF}{\"operation\":\"status\"}",
        String(repeating: " ", count: CarTemplatePolicy.maxRequestBytes + 1),
        "[]",
        "\"status\"",
        "{\"operation\":\"status\"} {}",
        "{\"operation\":\"status\",\"extra\":true}",
        "{\"operation\":123}",
        "{\"operation\":\"set-root\",\"template\":\"not-an-object\"}",
        "{\"operation\":\"set-root\",\"template\":{\"id\":\"t\",\"kind\":\"list\",\"title\":\"L\",\"unknown\":1}}",
        "{\"operation\":\"set-root\",\"template\":{\"id\":\"t\",\"kind\":\"list\",\"title\":\"L\",\"items\":[{\"id\":\"r\",\"title\":\"T\",\"extra\":true}]}}",
        "{\"operation\":\"set-root\",\"template\":{\"id\":\"t\",\"kind\":\"grid\",\"title\":\"G\",\"gridItems\":[{\"id\":\"g\",\"title\":\"T\",\"actionId\":\"a\",\"extra\":1}]}}",
        "{\"operation\":\"set-root\",\"template\":{\"id\":\"t\",\"kind\":\"pane\",\"title\":\"P\",\"paneRows\":[{\"id\":\"p\",\"title\":\"T\",\"extra\":1}],\"actions\":[{\"id\":\"a\",\"label\":\"A\"}]}}",
        "{\"operation\":\"set-root\",\"template\":{\"id\":\"t\",\"kind\":\"list\",\"title\":\"L\",\"actions\":[{\"id\":\"a\",\"label\":\"A\",\"primary\":1}]}}",
        "{\"operation\":\"set-root\",\"template\":{\"id\":\"t\",\"kind\":\"list\",\"title\":\"L\",\"actions\":[{\"id\":\"a\",\"label\":\"A\",\"extra\":true}]}}",
        "{\"operation\":\"set-root\",\"template\":{\"id\":\"t\",\"kind\":\"list\",\"title\":\"L\",\"items\":[123]}}"
    ]
    for raw in badPayloads {
        do {
            _ = try CarRequest.parse(raw)
            fail("CarRequest.parse unexpectedly accepted: \(raw.prefix(80))")
        } catch {
            // expected
        }
    }

    // Valid null optional fields match Go encoding/json.
    do {
        let req = try CarRequest.parse("{\"operation\":\"status\",\"template\":null,\"eventId\":null}")
        check(req.operation == "status" && req.template == nil && req.eventID.isEmpty, "null optional request fields")
    } catch {
        fail("valid null optional request fields failed: \(error)")
    }
}

private func testTemplateValidationAndUnicodeParity() {
    // Exact Go unicode.IsSpace parity: NBSP (U+00A0) and ideographic space (U+3000) are whitespace-only!
    check(!CarTemplatePolicy.isValidText("   ", maxBytes: 64, required: true), "ASCII spaces rejected as required")
    check(!CarTemplatePolicy.isValidText("\u{00A0}\u{3000}", maxBytes: 64, required: true), "Unicode NBSP + ideographic space rejected as required")
    check(CarTemplatePolicy.isValidText("\u{00A0}OK", maxBytes: 64, required: true), "non-blank with NBSP allowed")
    // C0 & C1 control characters rejected.
    check(!CarTemplatePolicy.isValidText("Hi\nThere", maxBytes: 64, required: true), "LF control rejected")
    check(!CarTemplatePolicy.isValidText("Hi\0There", maxBytes: 64, required: true), "NUL control rejected")
    check(!CarTemplatePolicy.isValidText("Hi\u{0085}There", maxBytes: 64, required: true), "NEL C1 control rejected")
    check(!CarTemplatePolicy.isValidText("Hi\u{007F}There", maxBytes: 64, required: true), "DEL control rejected")
    // Strict UTF-8 byte boundary (each "é" is 2 UTF-8 bytes; 32 * 2 = 64 bytes passes, 32 * 2 + 1 = 65 fails).
    check(CarTemplatePolicy.isValidText(String(repeating: "é", count: 32), maxBytes: 64, required: true), "exact 64 UTF-8 bytes passes")
    check(!CarTemplatePolicy.isValidText(String(repeating: "é", count: 32) + "a", maxBytes: 64, required: true), "65 UTF-8 bytes rejected")

    // SafeToken edge cases.
    check(CarTemplatePolicy.isSafeToken("a-Z_0.9:ok"), "valid SafeToken")
    check(!CarTemplatePolicy.isSafeToken(""), "empty SafeToken rejected")
    check(!CarTemplatePolicy.isSafeToken("."), "dot SafeToken rejected")
    check(!CarTemplatePolicy.isSafeToken(".."), "dotdot SafeToken rejected")
    check(!CarTemplatePolicy.isSafeToken("../escape"), "slash SafeToken rejected")
    check(!CarTemplatePolicy.isSafeToken(String(repeating: "a", count: 129)), "129-byte SafeToken rejected")
    check(CarTemplatePolicy.isSafeToken(String(repeating: "a", count: 128)), "128-byte SafeToken passes")

    // All 4 valid template kinds.
    check(CarTemplatePolicy.validateTemplate(sampleList()) == nil, "valid list")
    check(CarTemplatePolicy.validateTemplate(CarTemplate(id: "empty", kind: "list", title: "Empty", emptyText: "None")) == nil, "valid empty list")
    check(CarTemplatePolicy.validateTemplate(sampleGrid()) == nil, "valid grid")
    check(CarTemplatePolicy.validateTemplate(sampleMessage()) == nil, "valid message")
    check(CarTemplatePolicy.validateTemplate(samplePane()) == nil, "valid pane")

    // Boundary rejections.
    let thirteenItems = (0..<13).map { CarListItem(id: "r\($0)", title: "Row \($0)") }
    check(CarTemplatePolicy.validateTemplate(CarTemplate(id: "l", kind: "list", title: "L", items: thirteenItems)) != nil, ">12 list items rejected")

    let nineGrid = (0..<9).map { CarGridItem(id: "g\($0)", title: "Tile \($0)", actionID: "act-\($0)") }
    check(CarTemplatePolicy.validateTemplate(CarTemplate(id: "g", kind: "grid", title: "G", gridItems: nineGrid)) != nil, ">8 grid items rejected")
    check(CarTemplatePolicy.validateTemplate(CarTemplate(id: "g", kind: "grid", title: "G", gridItems: [])) != nil, "0 grid items rejected")

    let fiveRows = (0..<5).map { CarPaneRow(id: "p\($0)", title: "Row \($0)") }
    check(CarTemplatePolicy.validateTemplate(CarTemplate(id: "p", kind: "pane", title: "P", paneRows: fiveRows, actions: [CarAction(id: "ok", label: "OK")])) != nil, ">4 pane rows rejected")
    check(CarTemplatePolicy.validateTemplate(CarTemplate(id: "p", kind: "pane", title: "P", paneRows: [CarPaneRow(id: "r", title: "R")], actions: [])) != nil, "pane without actions rejected")
    check(CarTemplatePolicy.validateTemplate(CarTemplate(id: "m", kind: "message", title: "M", message: "Hi", actions: [])) != nil, "message without actions rejected")

    let threeActions = [CarAction(id: "a1", label: "1"), CarAction(id: "a2", label: "2"), CarAction(id: "a3", label: "3")]
    check(CarTemplatePolicy.validateTemplate(CarTemplate(id: "l", kind: "list", title: "L", actions: threeActions)) != nil, ">2 actions rejected")

    let twoPrimaries = [CarAction(id: "a1", label: "1", primary: true), CarAction(id: "a2", label: "2", primary: true)]
    check(CarTemplatePolicy.validateTemplate(CarTemplate(id: "l", kind: "list", title: "L", actions: twoPrimaries)) != nil, "2 primary actions rejected")

    check(CarTemplatePolicy.validateTemplate(CarTemplate(id: "l", kind: "list", title: "L", message: "bad")) != nil, "cross-kind field rejected")
}

private func testCarPlaySessionBridgeLifecycleAndStack() {
    let clock = FixedClock()
    let ids = SequentialIDs()
    let bridge = CarPlaySessionBridge(sceneConfigured: false)
    let policy = CarTemplatePolicy(presenter: bridge, clock: clock, ids: ids)
    bridge.attach(policy: policy)

    // Before CarPlay scene connects: unavailable, status returns available=false disconnected, set-root is unsupported.
    check(policy.capabilityStatus == "unavailable", "no scene connected must be unavailable")
    check(policy.operations().isEmpty, "no scene connected exposes no ops")
    let unavailStatus = runSync(policy, CarRequest(operation: "status"))
    check(unavailStatus.status == .completed && unavailStatus.result?.available == false && unavailStatus.result?.connected == false && unavailStatus.result?.state == "disconnected",
          "unavailable status snapshot")
    let unavailRoot = runSync(policy, CarRequest(operation: "set-root", template: sampleList()))
    check(unavailRoot.status == .unsupported, "set-root without connected scene must be unsupported")

    // Connect CarPlay scene via FakeCarSessionClient.
    let client1 = FakeCarSessionClient()
    check(bridge.handleDidConnect(client: client1), "connect client1")
    check(policy.capabilityStatus == "available", "connected scene must be available")
    check(policy.operations() == CarTemplatePolicy.allOperations, "connected exposes all 8 ops")
    check(policy.state == "connected", "state is connected")
    check(CarTemplatePolicy.isValidSessionID(policy.sessionID), "valid session ID")
    let firstSessionID = policy.sessionID

    // Visibility transitions (duplicate foreground ignored).
    check(bridge.handleWillEnterForeground(), "foreground")
    check(!bridge.handleWillEnterForeground(), "duplicate foreground ignored")
    check(policy.state == "foreground", "state is foreground")
    check(bridge.handleDidEnterBackground(), "background")
    check(!bridge.handleDidEnterBackground(), "duplicate background ignored")
    check(policy.state == "background", "state is background")
    check(bridge.handleWillEnterForeground(), "foreground again")

    // Push/pop/update before root must fail cleanly.
    check(runSync(policy, CarRequest(operation: "push", template: sampleGrid())).status == .failed, "push before root fails")
    check(runSync(policy, CarRequest(operation: "pop")).status == .failed, "pop before root fails")
    check(runSync(policy, CarRequest(operation: "pop-to-root")).status == .failed, "pop-to-root before root fails")
    check(runSync(policy, CarRequest(operation: "update", template: sampleMessage())).status == .failed, "update before root fails")

    // Set root -> depth 1, pop/pop-to-root at root -> applied=false.
    let setRoot = runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "tpl-1", rowAction: "row-a", barAction: "bar-a")))
    check(setRoot.status == .completed && setRoot.result?.applied == true && setRoot.result?.stackDepth == 1, "set-root depth 1")
    let popAtRoot = runSync(policy, CarRequest(operation: "pop"))
    check(popAtRoot.status == .completed && popAtRoot.result?.applied == false && popAtRoot.result?.stackDepth == 1, "pop at root refused cleanly")
    let popToRootAtRoot = runSync(policy, CarRequest(operation: "pop-to-root"))
    check(popToRootAtRoot.status == .completed && popToRootAtRoot.result?.applied == false && popToRootAtRoot.result?.stackDepth == 1, "pop-to-root at root refused cleanly")

    // Push up to max depth 5 across all 4 kinds, 6th push rejected.
    check(runSync(policy, CarRequest(operation: "push", template: sampleGrid(id: "tpl-2", actionID: "grid-a"))).result?.stackDepth == 2, "depth 2")
    check(runSync(policy, CarRequest(operation: "push", template: samplePane(id: "tpl-3", primary: "p1", secondary: "p2"))).result?.stackDepth == 3, "depth 3")
    check(runSync(policy, CarRequest(operation: "push", template: sampleMessage(id: "tpl-4", actionID: "m1"))).result?.stackDepth == 4, "depth 4")
    check(runSync(policy, CarRequest(operation: "push", template: sampleList(id: "tpl-5", rowAction: "leaf-a", barAction: ""))).result?.stackDepth == 5, "depth 5")
    check(runSync(policy, CarRequest(operation: "push", template: sampleMessage(id: "tpl-6"))).status == .failed && policy.stackDepth == 5, "6th push rejected")

    // Update top in place keeps depth 5.
    let upd = runSync(policy, CarRequest(operation: "update", template: sampleMessage(id: "tpl-5-upd", actionID: "confirm")))
    check(upd.status == .completed && upd.result?.applied == true && upd.result?.stackDepth == 5, "update keeps depth 5")
    check(policy.stackSnapshot.last?.id == "tpl-5-upd", "top updated")

    // Action allowlist & deduplication on top template vs stale lower templates.
    let topRendered = client1.stack[4]
    let lowerRendered = client1.stack[0]
    check(!lowerRendered.onAction("row-a"), "lower template action dropped")
    check(!topRendered.onAction("unknown"), "unknown action dropped")
    check(topRendered.onAction("confirm", dedupeKey: "tap-1"), "top action with dedupeKey accepted")
    check(!topRendered.onAction("confirm", dedupeKey: "tap-1"), "duplicate dedupeKey suppressed")
    check(topRendered.onAction("confirm"), "unkeyed repeated tap accepted")

    // Head-unit back pop from depth 5 -> 4.
    check(topRendered.onHeadUnitPop(), "head-unit pop succeeds")
    check(policy.stackDepth == 4, "depth is 4 after head-unit pop")
    check(!topRendered.onAction("confirm"), "popped template action dropped")

    // Pop 4 -> 3, pop-to-root 3 -> 1.
    check(runSync(policy, CarRequest(operation: "pop")).result?.stackDepth == 3, "pop to 3")
    check(runSync(policy, CarRequest(operation: "pop-to-root")).result?.stackDepth == 1, "pop-to-root to 1")
    check(!client1.stack[0].onHeadUnitPop(), "cannot head-unit pop root")

    // Stale client disconnect ignored; real client disconnect clears stack & enqueues disconnected.
    let unrelatedClient = FakeCarSessionClient()
    check(!bridge.handleDidDisconnect(client: unrelatedClient), "stale disconnect ignored")
    check(bridge.handleDidDisconnect(client: client1), "disconnect client1")
    check(client1.detachCount == 1, "client1 detached")
    check(policy.state == "disconnected" && policy.sessionID.isEmpty && policy.stackDepth == 0, "disconnect cleared state & stack")

    // Pending events remain drainable after disconnect, then capability returns to unavailable!
    check(policy.capabilityStatus == "available", "post-disconnect inbox keeps capability available to drain")
    var drainedKinds: [String] = []
    while true {
        let peek1 = runSync(policy, CarRequest(operation: "next-event"))
        check(peek1.status == .completed, "next-event completed")
        guard let snap = peek1.result, snap.hasEvent, let ev = snap.event else {
            break
        }
        let peek2 = runSync(policy, CarRequest(operation: "next-event"))
        check(peek2.result?.event?.id == ev.id, "next-event is non-destructive peek")
        check(ev.sessionID == firstSessionID, "event retained sessionID")
        check(CarTemplatePolicy.isValidEventID(ev.id), "valid event ID")
        drainedKinds.append(ev.kind)

        let ack = runSync(policy, CarRequest(operation: "acknowledge", eventID: ev.id))
        check(ack.status == .completed && ack.result?.acknowledged == true, "ack removes event")
        let dupAck = runSync(policy, CarRequest(operation: "acknowledge", eventID: ev.id))
        check(dupAck.status == .completed && dupAck.result?.acknowledged == false, "duplicate ack returns false")
    }
    let expectedKinds = ["connected", "foreground", "background", "foreground", "action", "action", "template-popped", "disconnected"]
    check(drainedKinds == expectedKinds, "expected \(expectedKinds), got \(drainedKinds)")
    check(policy.capabilityStatus == "unavailable", "drained disconnected bridge returns to unavailable")
}

private func testFifo32EvictionAndReentrantCallbacks() {
    let presenter = RecordingPresenter()
    let policy = CarTemplatePolicy(presenter: presenter)
    let session = policy.newSession()
    check(session.onConnected(), "connect")
    check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(rowAction: "act"))).result?.applied == true, "set-root")
    let root = presenter.lastStack[0]
    for _ in 0..<40 {
        check(root.onAction("act"), "enqueue action")
    }
    check(policy.pendingEventCount == CarTemplatePolicy.maxInboxEvents, "inbox capped at 32")
    let oldest = runSync(policy, CarRequest(operation: "next-event"))
    check(oldest.result?.event?.kind == "action", "oldest connected event evicted")

    // Reentrant disconnect during every stack mutation must fail once and leave stack empty.
    for op in ["set-root", "push", "update", "pop", "pop-to-root"] {
        let p = RecordingPresenter()
        let pol = CarTemplatePolicy(presenter: p)
        let s = pol.newSession()
        check(s.onConnected(), "connect \(op)")
        check(runSync(pol, CarRequest(operation: "set-root", template: sampleMessage(id: "r"))).result?.applied == true, "root \(op)")
        check(runSync(pol, CarRequest(operation: "push", template: sampleMessage(id: "d"))).result?.applied == true, "push \(op)")
        p.duringApply = { _ = s.onDisconnected() }
        let req = CarRequest(operation: op, template: op.hasPrefix("pop") ? nil : sampleMessage(id: "n"))
        let res = runSync(pol, req)
        check(res.status == .failed, "disconnect during \(op) must fail")
        check(pol.stackDepth == 0 && pol.state == "disconnected", "disconnect during \(op) leaves stack empty")
    }

    // Reentrant head-unit pop during update supersedes update.
    let p2 = RecordingPresenter()
    let pol2 = CarTemplatePolicy(presenter: p2)
    let s2 = pol2.newSession()
    check(s2.onConnected(), "connect pop-during-update")
    check(runSync(pol2, CarRequest(operation: "set-root", template: sampleMessage(id: "root"))).result?.applied == true, "root")
    check(runSync(pol2, CarRequest(operation: "push", template: sampleMessage(id: "details"))).result?.applied == true, "push")
    let top = p2.lastStack[1]
    p2.duringApply = { _ = top.onHeadUnitPop() }
    let res2 = runSync(pol2, CarRequest(operation: "update", template: sampleMessage(id: "updated")))
    check(res2.status == .failed, "head-unit pop during update must fail")
    check(pol2.stackSnapshot.map(\.id) == ["root"], "root preserved after head-unit pop")
}

private func testConcurrencyCancelAndTeardownTombstone() {
    // 1. Overlapping async apply is rejected, and cancelActiveOperation settles once.
    let presenter = RecordingPresenter()
    presenter.deferCompletion = true
    let policy = CarTemplatePolicy(presenter: presenter)
    let session = policy.newSession()
    check(session.onConnected(), "connect")

    let firstOutcome = AtomicBox<CarOutcome?>(nil)
    let firstCount = AtomicBox<Int>(0)
    policy.execute(CarRequest(operation: "set-root", template: sampleList())) { outcome in
        firstCount.mutate { $0 += 1 }
        firstOutcome.set(outcome)
    }
    // Overlapping mutation while first is in-flight must fail immediately.
    let overlap = runSync(policy, CarRequest(operation: "set-root", template: sampleGrid()))
    check(overlap.status == .failed, "overlapping stack op must fail")

    // Cancel settles first once; late presenter completion is ignored!
    policy.cancelActiveOperation()
    presenter.finishDeferred(true)
    check(firstCount.get() == 1 && firstOutcome.get()?.status == .cancelled, "cancel settles in-flight once")
    check(policy.stackDepth == 0, "cancelled op did not mutate stack")

    // 2. Teardown settles in-flight op once, calls onTeardown once, and installs permanent tombstone.
    let secondOutcome = AtomicBox<CarOutcome?>(nil)
    let secondCount = AtomicBox<Int>(0)
    policy.execute(CarRequest(operation: "set-root", template: sampleList())) { outcome in
        secondCount.mutate { $0 += 1 }
        secondOutcome.set(outcome)
    }
    policy.teardown()
    policy.teardown()
    presenter.finishDeferred(true)
    check(secondCount.get() == 1 && secondOutcome.get()?.status == .failed, "teardown settles in-flight as failed once")
    check(policy.isDisposed, "policy disposed")
    check(presenter.teardownCount == 1, "onTeardown called exactly once")
    check(policy.capabilityStatus == "unavailable" && policy.operations().isEmpty, "disposed policy is unavailable")
    check(!session.onConnected(), "session cannot reconnect after teardown")
    check(runSync(policy, CarRequest(operation: "status")).status == .failed, "execute fails after teardown")

    // 3. Bridge permanent detach tombstone.
    let bridge = CarPlaySessionBridge(sceneConfigured: true)
    let bPolicy = CarTemplatePolicy(presenter: bridge)
    bridge.attach(policy: bPolicy)
    let client = FakeCarSessionClient()
    check(bridge.handleDidConnect(client: client), "bridge connect before detach")
    bPolicy.teardown()
    check(bridge.isDetached && !bridge.isProjectionAvailable, "bridge detached via teardown")
    check(client.detachCount == 1, "client detached on teardown")
    let client2 = FakeCarSessionClient()
    check(!bridge.handleDidConnect(client: client2), "detached bridge refuses new connect")

    // 4. Multi-threaded concurrent status, next-event, and action stress test.
    let stressBridge = CarPlaySessionBridge(sceneConfigured: false)
    let stressPolicy = CarTemplatePolicy(presenter: stressBridge)
    stressBridge.attach(policy: stressPolicy)
    let stressClient = FakeCarSessionClient()
    check(stressBridge.handleDidConnect(client: stressClient), "stress connect")
    check(runSync(stressPolicy, CarRequest(operation: "set-root", template: sampleList(rowAction: "tap"))).result?.applied == true, "stress root")
    let stressRoot = stressClient.stack[0]

    let group = DispatchGroup()
    let queue = DispatchQueue(label: "car.stress", attributes: .concurrent)
    for idx in 0..<24 {
        group.enter()
        queue.async {
            if idx % 3 == 0 {
                _ = stressRoot.onAction("tap")
            } else if idx % 3 == 1 {
                let res = runSync(stressPolicy, CarRequest(operation: "status"))
                check(res.status == .completed, "concurrent status ok")
            } else {
                let res = runSync(stressPolicy, CarRequest(operation: "next-event"))
                check(res.status == .completed, "concurrent next-event ok")
            }
            group.leave()
        }
    }
    group.wait()
    check(stressPolicy.pendingEventCount <= CarTemplatePolicy.maxInboxEvents, "stress inbox bounded")
    stressPolicy.teardown()
}

// MARK: - Go-to-Swift Wire Round-Trip Execution

private func runWireRoundTrip(payloads: [String]) -> [String] {
    let clock = FixedClock()
    let ids = SequentialIDs()
    let bridge = CarPlaySessionBridge(sceneConfigured: false)
    let policy = CarTemplatePolicy(presenter: bridge, clock: clock, ids: ids)
    bridge.attach(policy: policy)

    let client = FakeCarSessionClient()
    var replies: [String] = []

    for (index, payload) in payloads.enumerated() {
        // Drive realistic CarPlay lifecycle milestones between Go requests:
        // 0: status (unavailable before connect)
        // 1: connect + foreground -> status (connected/foreground)
        // 2: set-root (list with slash text)
        // 3: push (grid)
        // 4: push (pane)
        // 5: update (message)
        // 6: driver action tap -> next-event (connected event first, or drained earlier)
        // Actually we keep transitions explicit by index to match ios_test.go!
        switch index {
        case 1:
            check(bridge.handleDidConnect(client: client), "wire connect")
            check(bridge.handleWillEnterForeground(), "wire foreground")
        case 6:
            // Trigger an allowlisted action on the top message template before popping.
            check(client.stack.last?.onAction("ok") == true, "wire top action")
        case 16:
            // Disconnect CarPlay scene before final status + next-event + acknowledge.
            check(bridge.handleDidDisconnect(client: client), "wire disconnect")
        default:
            break
        }

        let req: CarRequest
        do {
            req = try CarRequest.parse(payload)
        } catch {
            fail("wire payload \(index) failed to parse: \(error)")
        }

        // For acknowledge requests where Go passed a placeholder eventId, use the
        // actual head event ID from the policy inbox if requested via a sentinel, or
        // execute directly with the payload's eventId.
        let effectiveReq: CarRequest
        if req.operation == CarTemplatePolicy.opAcknowledge && req.eventID == "carevt-00000000000000000000000000000000" {
            let peek = runSync(policy, CarRequest(operation: "next-event"))
            guard let headID = peek.result?.event?.id else {
                fail("expected pending event for acknowledge at index \(index)")
            }
            effectiveReq = CarRequest(operation: CarTemplatePolicy.opAcknowledge, eventID: headID)
        } else {
            effectiveReq = req
        }

        let outcome = runSync(policy, effectiveReq)
        guard outcome.status == .completed, let encoded = outcome.encodeResultJSON() else {
            fail("wire case \(index) (\(req.operation)) failed: \(outcome.status) \(outcome.message)")
        }
        replies.append(encoded)
    }

    return replies
}

// MARK: - Main Entrypoint

testRequestParsingAndStrictValidation()
testTemplateValidationAndUnicodeParity()
testCarPlaySessionBridgeLifecycleAndStack()
testFifo32EvictionAndReentrantCallbacks()
testConcurrencyCancelAndTeardownTombstone()

let payloads = Array(CommandLine.arguments.dropFirst())
let replies = runWireRoundTrip(payloads: payloads)
let encoder = JSONEncoder()
encoder.outputFormatting = [.withoutEscapingSlashes]
guard let outputData = try? encoder.encode(replies),
      let outputText = String(data: outputData, encoding: .utf8) else {
    fail("could not encode replies JSON")
}
print(outputText)
