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

    // Cancel settles first once immediately, preserves serialization until
    // presenter completion lands, and reconciles policy.stack when applied.
    policy.cancelActiveOperation()
    check(firstCount.get() == 1 && firstOutcome.get()?.status == .cancelled, "cancel settles in-flight once immediately")
    check(policy.stackDepth == 0, "stack unchanged before deferred presenter completion lands")
    let overlapAfterCancel = runSync(policy, CarRequest(operation: "set-root", template: sampleGrid()))
    check(overlapAfterCancel.status == .failed, "serialization preserved until deferred native completion lands")
    presenter.finishDeferred(true)
    check(firstCount.get() == 1, "late completion after cancel does not double-settle")
    check(policy.stackDepth == 1, "applied cancelled op reconciles policy stack to match presenter")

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

// MARK: - Regression Test Doubles for CarInterfaceControllerClient

private final class MockNativeTemplate {
    let kind: String
    var title: String
    var rendered: CarTemplatePolicy.RenderedTemplate
    var resolvedGridImages: [String] = []

    init(rendered: CarTemplatePolicy.RenderedTemplate) {
        self.kind = rendered.template.kind
        self.title = rendered.template.title
        self.rendered = rendered
    }
}

private final class MockCarInterfaceDriver: CarInterfaceControllerDriver, @unchecked Sendable {
    typealias NativeTemplate = MockNativeTemplate

    private let lock = NSLock()
    var aliveValue = true
    var detachDriverCount = 0
    var templates: [MockNativeTemplate] = []
    var deferCompletions = false
    var dropDeferredOnDetach = false
    var pushResults: [Bool] = []
    var popResults: [Bool] = []
    var setRootResults: [Bool] = []
    var popToRootResults: [Bool] = []
    var gridImageProviderLookup: (@Sendable () -> (@Sendable (String, String) -> String?)?)?
    private var deferred: [() -> Void] = []

    var isAlive: Bool {
        lock.lock()
        defer { lock.unlock() }
        return aliveValue
    }

    var liveTemplates: [MockNativeTemplate] {
        lock.lock()
        defer { lock.unlock() }
        return templates
    }

    func runSerialized(_ work: @escaping @Sendable () -> Void) {
        work()
    }

    func buildTemplate(for rendered: CarTemplatePolicy.RenderedTemplate) -> MockNativeTemplate {
        let native = MockNativeTemplate(rendered: rendered)
        if rendered.template.kind == CarTemplatePolicy.kindGrid {
            let provider = gridImageProviderLookup?()
            native.resolvedGridImages = rendered.template.gridItems.map { item in
                provider?(item.id, item.actionID) ?? "default-grid-image"
            }
        }
        return native
    }

    func updateInPlace(existing: MockNativeTemplate, with rendered: CarTemplatePolicy.RenderedTemplate) -> Bool {
        let model = rendered.template
        switch model.kind {
        case CarTemplatePolicy.kindList:
            guard existing.kind == CarTemplatePolicy.kindList, existing.title == model.title else {
                return false
            }
            existing.rendered = rendered
            return true
        case CarTemplatePolicy.kindGrid:
            guard existing.kind == CarTemplatePolicy.kindGrid else {
                return false
            }
            existing.title = model.title
            existing.rendered = rendered
            let provider = gridImageProviderLookup?()
            existing.resolvedGridImages = model.gridItems.map { item in
                provider?(item.id, item.actionID) ?? "default-grid-image"
            }
            return true
        case CarTemplatePolicy.kindPane, CarTemplatePolicy.kindMessage:
            guard existing.kind == CarTemplatePolicy.kindPane || existing.kind == CarTemplatePolicy.kindMessage else {
                return false
            }
            existing.title = model.title
            existing.rendered = rendered
            return true
        default:
            return false
        }
    }

    private func nextFlag(_ queue: inout [Bool]) -> Bool {
        queue.isEmpty ? true : queue.removeFirst()
    }

    private func dispatchOrDefer(_ action: @escaping () -> Void) {
        lock.lock()
        let shouldDefer = deferCompletions
        if shouldDefer {
            deferred.append(action)
            lock.unlock()
            return
        }
        lock.unlock()
        action()
    }

    func flushNextDeferred() -> Bool {
        lock.lock()
        guard !deferred.isEmpty else {
            lock.unlock()
            return false
        }
        let next = deferred.removeFirst()
        lock.unlock()
        next()
        return true
    }

    func flushAllDeferred() {
        while flushNextDeferred() {}
    }

    func setRootTemplate(
        _ template: MockNativeTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        dispatchOrDefer {
            self.lock.lock()
            let ok = self.aliveValue && self.nextFlag(&self.setRootResults)
            if ok {
                self.templates = [template]
            }
            self.lock.unlock()
            completion(ok)
        }
    }

    func pushTemplate(
        _ template: MockNativeTemplate,
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        dispatchOrDefer {
            self.lock.lock()
            let ok = self.aliveValue && self.nextFlag(&self.pushResults)
            if ok {
                self.templates.append(template)
            }
            self.lock.unlock()
            completion(ok)
        }
    }

    func popTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        dispatchOrDefer {
            self.lock.lock()
            let ok = self.aliveValue && self.templates.count > 1 && self.nextFlag(&self.popResults)
            if ok {
                self.templates.removeLast()
            }
            self.lock.unlock()
            completion(ok)
        }
    }

    func popToRootTemplate(
        animated: Bool,
        completion: @escaping @Sendable (Bool) -> Void
    ) {
        dispatchOrDefer {
            self.lock.lock()
            let ok = self.aliveValue && self.templates.count > 1 && self.nextFlag(&self.popToRootResults)
            if ok {
                self.templates = [self.templates[0]]
            }
            self.lock.unlock()
            completion(ok)
        }
    }

    func detachDriver() {
        lock.lock()
        detachDriverCount += 1
        aliveValue = false
        if dropDeferredOnDetach {
            deferred.removeAll()
        }
        lock.unlock()
    }

    /// Simulates a driver pressing Back on the head unit by removing the current
    /// top template (above root) from the native stack.
    func simulateHeadUnitBackPop() -> MockNativeTemplate? {
        lock.lock()
        defer { lock.unlock() }
        guard templates.count > 1 else { return nil }
        return templates.removeLast()
    }
}

private final class DeferredDropCarSessionClient: CarSessionClient, @unchecked Sendable {
    private let lock = NSLock()
    var connectedValue = true
    var detachCount = 0
    var dropOnDetach = true
    var pendingCompletions: [@Sendable (Bool) -> Void] = []
    var staleCompletions: [@Sendable (Bool) -> Void] = []

    var isConnected: Bool {
        lock.lock()
        defer { lock.unlock() }
        return connectedValue && detachCount == 0
    }

    private func enqueue(_ completion: @escaping @Sendable (Bool) -> Void) {
        lock.lock()
        pendingCompletions.append(completion)
        lock.unlock()
    }

    func setRootTemplate(_ template: CarTemplatePolicy.RenderedTemplate, animated: Bool, completion: @escaping @Sendable (Bool) -> Void) {
        enqueue(completion)
    }

    func pushTemplate(_ template: CarTemplatePolicy.RenderedTemplate, animated: Bool, completion: @escaping @Sendable (Bool) -> Void) {
        enqueue(completion)
    }

    func popTemplate(animated: Bool, completion: @escaping @Sendable (Bool) -> Void) {
        enqueue(completion)
    }

    func popToRootTemplate(animated: Bool, completion: @escaping @Sendable (Bool) -> Void) {
        enqueue(completion)
    }

    func updateTopTemplate(_ template: CarTemplatePolicy.RenderedTemplate, stackDepth: Int, completion: @escaping @Sendable (Bool) -> Void) {
        enqueue(completion)
    }

    func detach() {
        lock.lock()
        detachCount += 1
        connectedValue = false
        if dropOnDetach {
            staleCompletions.append(contentsOf: pendingCompletions)
            pendingCompletions.removeAll()
        }
        lock.unlock()
    }

    func fireStaleCompletions(_ applied: Bool) {
        lock.lock()
        let stale = staleCompletions
        staleCompletions.removeAll()
        lock.unlock()
        for fn in stale {
            fn(applied)
        }
    }
}

private func testDisconnectDuringInFlightOperationsAndReconnect() {
    // Verify for set-root, push, pop, pop-to-root, and update that disconnecting
    // while an async native call is pending (with dropped XPC callback) settles
    // immediately, ignores late stale completions, and allows a reconnected
    // session to execute stack operations cleanly.
    for op in ["set-root", "push", "pop", "pop-to-root", "update"] {
        let bridge = CarPlaySessionBridge(sceneConfigured: false)
        let policy = CarTemplatePolicy(presenter: bridge)
        bridge.attach(policy: policy)

        let driver1 = MockCarInterfaceDriver()
        let client1 = CarInterfaceControllerClient(driver: driver1)
        check(bridge.handleDidConnect(client: client1), "connect client1 for \(op)")

        if op != "set-root" {
            check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "r1", rowAction: "r1-act"))).result?.applied == true, "seed root for \(op)")
        }
        if op == "pop" || op == "pop-to-root" || op == "update" {
            check(runSync(policy, CarRequest(operation: "push", template: sampleMessage(id: "d1", actionID: "d1-act"))).result?.applied == true, "seed detail for \(op)")
        }

        // Now defer native completion and drop XPC callback on detach (plus test late stale callback).
        driver1.deferCompletions = true
        let outcomeBox = AtomicBox<CarOutcome?>(nil)
        let settleCount = AtomicBox<Int>(0)
        let req = CarRequest(
            operation: op,
            template: (op == "pop" || op == "pop-to-root") ? nil : sampleGrid(id: "inflight-\(op)", actionID: "g-act")
        )
        policy.execute(req) { outcome in
            settleCount.mutate { $0 += 1 }
            outcomeBox.set(outcome)
        }
        check(settleCount.get() == 0, "operation \(op) is in flight before disconnect")

        // Disconnect while in flight -> settles immediately with .failed!
        check(bridge.handleDidDisconnect(client: client1), "disconnect during \(op)")
        check(settleCount.get() == 1, "disconnect must settle in-flight \(op) immediately once")
        check(outcomeBox.get()?.status == .failed, "disconnect during \(op) settles as failed")
        check(policy.stackDepth == 0 && policy.state == "disconnected", "disconnect clears stack for \(op)")

        // Reconnect a brand new session and ensure stack operations are NOT wedged!
        let driver2 = MockCarInterfaceDriver()
        let client2 = CarInterfaceControllerClient(driver: driver2)
        check(bridge.handleDidConnect(client: client2), "reconnect client2 after \(op)")

        // Start a deferred op on session 2, then fire stale completion from dead session 1:
        // stale completion must NOT settle or corrupt session 2!
        driver2.deferCompletions = true
        let s2Outcome = AtomicBox<CarOutcome?>(nil)
        let s2Count = AtomicBox<Int>(0)
        policy.execute(CarRequest(operation: "set-root", template: sampleList(id: "new-root", rowAction: "new-act"))) { outcome in
            s2Count.mutate { $0 += 1 }
            s2Outcome.set(outcome)
        }
        check(s2Count.get() == 0, "session2 op still in flight")
        driver1.flushAllDeferred() // late stale callback from dead session 1
        check(s2Count.get() == 0, "stale session1 callback must not affect session2")
        check(settleCount.get() == 1, "stale session1 callback must not double-settle session1")

        driver2.flushAllDeferred()
        check(s2Count.get() == 1 && s2Outcome.get()?.result?.applied == true && s2Outcome.get()?.result?.stackDepth == 1,
              "session2 set-root completes cleanly after \(op)")
        check(driver2.liveTemplates.last?.rendered.onAction("new-act") == true, "session2 top action works")
        policy.teardown()
    }

    // Also verify a raw CarSessionClient that drops pending callbacks on detach()
    // and later fires a stale completion(true) after reconnect cannot wedge or mutate session 2.
    let bridge = CarPlaySessionBridge(sceneConfigured: false)
    let policy = CarTemplatePolicy(presenter: bridge)
    bridge.attach(policy: policy)
    let dropClient = DeferredDropCarSessionClient()
    check(bridge.handleDidConnect(client: dropClient), "connect dropClient")

    let firstOutcome = AtomicBox<CarOutcome?>(nil)
    let firstCount = AtomicBox<Int>(0)
    policy.execute(CarRequest(operation: "set-root", template: sampleList(id: "stale-root"))) { outcome in
        firstCount.mutate { $0 += 1 }
        firstOutcome.set(outcome)
    }
    check(firstCount.get() == 0, "dropClient op in flight")
    check(bridge.handleDidDisconnect(client: dropClient), "disconnect dropClient")
    check(firstCount.get() == 1 && firstOutcome.get()?.status == .failed, "dropClient settled on disconnect")

    let freshClient = FakeCarSessionClient()
    check(bridge.handleDidConnect(client: freshClient), "connect freshClient")
    dropClient.fireStaleCompletions(true)
    check(firstCount.get() == 1, "stale completion ignored")
    check(policy.stackDepth == 0, "stale completion did not mutate reconnected session")
    let res = runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "fresh-root", rowAction: "fresh-act")))
    check(res.status == .completed && res.result?.applied == true && res.result?.stackDepth == 1, "fresh session succeeds")
    policy.teardown()
}

private func testTeardownDuringInFlightAndCancelThenTeardown() {
    // 1. Teardown during in-flight CarInterfaceControllerClient operation settles cleanly and blocks resurrection.
    let bridge = CarPlaySessionBridge(sceneConfigured: true)
    let policy = CarTemplatePolicy(presenter: bridge)
    bridge.attach(policy: policy)

    let driver = MockCarInterfaceDriver()
    let client = CarInterfaceControllerClient(driver: driver)
    check(bridge.handleDidConnect(client: client), "connect for teardown test")
    driver.deferCompletions = true

    let outcomeBox = AtomicBox<CarOutcome?>(nil)
    let countBox = AtomicBox<Int>(0)
    policy.execute(CarRequest(operation: "set-root", template: sampleList(id: "r"))) { outcome in
        countBox.mutate { $0 += 1 }
        outcomeBox.set(outcome)
    }
    check(countBox.get() == 0, "in-flight before teardown")

    policy.teardown()
    check(countBox.get() == 1 && outcomeBox.get()?.status == .failed, "teardown settles in-flight as failed immediately")
    driver.flushAllDeferred()
    check(countBox.get() == 1, "late completion after teardown ignored")
    check(policy.isDisposed && bridge.isDetached && driver.detachDriverCount == 1, "teardown tombstones installed")
    check(!bridge.handleDidConnect(client: FakeCarSessionClient()), "resurrection blocked after teardown")
    check(runSync(policy, CarRequest(operation: "status")).status == .failed, "execute rejected after teardown")

    // 2. Cancel then teardown before deferred completion lands -> stays settled once as .cancelled.
    let bridge2 = CarPlaySessionBridge(sceneConfigured: false)
    let policy2 = CarTemplatePolicy(presenter: bridge2)
    bridge2.attach(policy: policy2)
    let driver2 = MockCarInterfaceDriver()
    let client2 = CarInterfaceControllerClient(driver: driver2)
    check(bridge2.handleDidConnect(client: client2), "connect for cancel-then-teardown")
    driver2.deferCompletions = true

    let c2Outcome = AtomicBox<CarOutcome?>(nil)
    let c2Count = AtomicBox<Int>(0)
    policy2.execute(CarRequest(operation: "set-root", template: sampleList(id: "r2"))) { outcome in
        c2Count.mutate { $0 += 1 }
        c2Outcome.set(outcome)
    }
    policy2.cancelActiveOperation()
    check(c2Count.get() == 1 && c2Outcome.get()?.status == .cancelled, "cancel settled once")
    policy2.teardown()
    driver2.flushAllDeferred()
    check(c2Count.get() == 1 && c2Outcome.get()?.status == .cancelled, "teardown after cancel does not double-settle")
    check(policy2.isDisposed && bridge2.isDetached, "disposed after cancel+teardown")
}

private func testCancelDuringInFlightPreservesSerializationAndReconcilesStack() {
    // Test cancellation during EVERY stack mutation (set-root, push, update, pop, pop-to-root)
    // when the native operation ultimately succeeds:
    // - caller immediately receives .cancelled once
    // - serialization remains held until native completion lands
    // - once native completion lands, policy.stack, stackDepth, action allowlist, and
    //   client tracked templates stay 100% consistent and taps on visible top template work!

    // 1. Cancel during push -> native succeeds -> depth 2, top detail action works, subsequent pop works!
    do {
        let bridge = CarPlaySessionBridge(sceneConfigured: false)
        let policy = CarTemplatePolicy(presenter: bridge)
        bridge.attach(policy: policy)
        let driver = MockCarInterfaceDriver()
        let client = CarInterfaceControllerClient(driver: driver)
        check(bridge.handleDidConnect(client: client), "connect cancel-push")
        check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "root", rowAction: "act-root"))).result?.applied == true, "seed root")

        driver.deferCompletions = true
        let pushOutcome = AtomicBox<CarOutcome?>(nil)
        let pushCount = AtomicBox<Int>(0)
        policy.execute(CarRequest(operation: "push", template: sampleMessage(id: "detail", actionID: "act-detail"))) { outcome in
            pushCount.mutate { $0 += 1 }
            pushOutcome.set(outcome)
        }

        policy.cancelActiveOperation()
        check(pushCount.get() == 1 && pushOutcome.get()?.status == .cancelled, "cancelled push settles immediately")
        // Serialization MUST stay held while native push is still in flight!
        check(runSync(policy, CarRequest(operation: "pop")).status == .failed, "pop rejected while cancelled push still in flight")
        check(runSync(policy, CarRequest(operation: "push", template: sampleGrid())).status == .failed, "second push rejected while cancelled push still in flight")
        check(runSync(policy, CarRequest(operation: "status")).status == .completed, "read-only status still allowed while in flight")

        // Native push now completes with success.
        driver.flushAllDeferred()
        check(pushCount.get() == 1, "cancelled push not double-settled")
        check(policy.stackDepth == 2, "policy stackDepth reconciled to 2 after cancelled push succeeded")
        check(driver.liveTemplates.count == 2 && client.trackedRenderedTemplates().count == 2, "driver & tracked templates at depth 2")
        check(policy.stackSnapshot.map(\.id) == ["root", "detail"], "policy stack matches native stack")
        check(driver.liveTemplates.last?.rendered.onAction("act-detail") == true, "taps on visible pushed template succeed!")
        check(driver.liveTemplates.first?.rendered.onAction("act-root") == false, "taps on obscured root template rejected")

        // Subsequent navigation now works cleanly.
        driver.deferCompletions = false
        let popRes = runSync(policy, CarRequest(operation: "pop"))
        check(popRes.status == .completed && popRes.result?.applied == true && popRes.result?.stackDepth == 1, "pop after reconciled cancelled push succeeds")
        check(driver.liveTemplates.last?.rendered.onAction("act-root") == true, "root action works after pop")
        policy.teardown()
    }

    // 2. Cancel during non-root replace (update) -> native succeeds -> depth 2 with new top template & actions!
    do {
        let bridge = CarPlaySessionBridge(sceneConfigured: false)
        let policy = CarTemplatePolicy(presenter: bridge)
        bridge.attach(policy: policy)
        let driver = MockCarInterfaceDriver()
        let client = CarInterfaceControllerClient(driver: driver)
        check(bridge.handleDidConnect(client: client), "connect cancel-update")
        check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "root", rowAction: "act-root"))).result?.applied == true, "root")
        check(runSync(policy, CarRequest(operation: "push", template: sampleList(id: "old-list", title: "Old Title", rowAction: "act-old"))).result?.applied == true, "push old-list")

        // Changing kind from list -> message triggers pop + push replacement.
        driver.deferCompletions = true
        let updOutcome = AtomicBox<CarOutcome?>(nil)
        let updCount = AtomicBox<Int>(0)
        policy.execute(CarRequest(operation: "update", template: sampleMessage(id: "new-msg", actionID: "act-new"))) { outcome in
            updCount.mutate { $0 += 1 }
            updOutcome.set(outcome)
        }
        policy.cancelActiveOperation()
        check(updCount.get() == 1 && updOutcome.get()?.status == .cancelled, "cancelled update settles once")
        check(runSync(policy, CarRequest(operation: "pop")).status == .failed, "serialization held during cancelled update pop+push")

        // Step 1: pop completes -> still serialized while replacement push is in flight!
        check(driver.flushNextDeferred(), "flush pop")
        check(runSync(policy, CarRequest(operation: "pop")).status == .failed, "serialization still held during replacement push")
        // Step 2: replacement push completes -> stacks reconciled!
        check(driver.flushNextDeferred(), "flush replacement push")
        check(policy.stackDepth == 2 && policy.stackSnapshot.map(\.id) == ["root", "new-msg"], "cancelled update reconciled")
        check(driver.liveTemplates.count == 2 && driver.liveTemplates.last?.rendered.onAction("act-new") == true, "visible replacement template accepts actions")
        policy.teardown()
    }

    // 3. Cancel during pop & pop-to-root -> native succeeds -> depth reconciled & root actions work!
    for op in ["pop", "pop-to-root"] {
        let bridge = CarPlaySessionBridge(sceneConfigured: false)
        let policy = CarTemplatePolicy(presenter: bridge)
        bridge.attach(policy: policy)
        let driver = MockCarInterfaceDriver()
        let client = CarInterfaceControllerClient(driver: driver)
        check(bridge.handleDidConnect(client: client), "connect cancel-\(op)")
        check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "root", rowAction: "act-root"))).result?.applied == true, "root")
        check(runSync(policy, CarRequest(operation: "push", template: sampleGrid(id: "g2", actionID: "act-g2"))).result?.applied == true, "push g2")
        check(runSync(policy, CarRequest(operation: "push", template: sampleMessage(id: "m3", actionID: "act-m3"))).result?.applied == true, "push m3")

        let expectedDepth = (op == "pop") ? 2 : 1
        let expectedAction = (op == "pop") ? "act-g2" : "act-root"

        driver.deferCompletions = true
        let outcomeBox = AtomicBox<CarOutcome?>(nil)
        policy.execute(CarRequest(operation: op)) { outcome in
            outcomeBox.set(outcome)
        }
        policy.cancelActiveOperation()
        check(outcomeBox.get()?.status == .cancelled, "cancel \(op) settled")
        check(runSync(policy, CarRequest(operation: "push", template: sampleMessage())).status == .failed, "serialization held during cancelled \(op)")

        driver.flushAllDeferred()
        check(policy.stackDepth == expectedDepth && driver.liveTemplates.count == expectedDepth, "reconciled depth for cancelled \(op)")
        check(driver.liveTemplates.last?.rendered.onAction(expectedAction) == true, "visible top action works after cancelled \(op)")
        policy.teardown()
    }

    // 4. Cancel during push when native push FAILS -> stacks stay at depth 1 and root action works!
    do {
        let bridge = CarPlaySessionBridge(sceneConfigured: false)
        let policy = CarTemplatePolicy(presenter: bridge)
        bridge.attach(policy: policy)
        let driver = MockCarInterfaceDriver()
        let client = CarInterfaceControllerClient(driver: driver)
        check(bridge.handleDidConnect(client: client), "connect cancel-push-fail")
        check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "root", rowAction: "act-root"))).result?.applied == true, "root")

        driver.deferCompletions = true
        driver.pushResults = [false]
        let outcomeBox = AtomicBox<CarOutcome?>(nil)
        policy.execute(CarRequest(operation: "push", template: sampleMessage(id: "detail", actionID: "act-detail"))) { outcome in
            outcomeBox.set(outcome)
        }
        policy.cancelActiveOperation()
        check(outcomeBox.get()?.status == .cancelled, "cancel push-fail settled")
        driver.flushAllDeferred()
        check(policy.stackDepth == 1 && driver.liveTemplates.count == 1, "failed cancelled push keeps depth 1")
        check(driver.liveTemplates.last?.rendered.onAction("act-root") == true, "root action still works")
        driver.deferCompletions = false
        check(runSync(policy, CarRequest(operation: "push", template: sampleMessage(id: "detail2", actionID: "act-d2"))).result?.stackDepth == 2,
              "serialization released after failed cancelled push")
        policy.teardown()
    }

    // 5. Cancel during push, then disconnect BEFORE native completion lands -> no double-settle, reconnect works!
    do {
        let bridge = CarPlaySessionBridge(sceneConfigured: false)
        let policy = CarTemplatePolicy(presenter: bridge)
        bridge.attach(policy: policy)
        let driver1 = MockCarInterfaceDriver()
        let client1 = CarInterfaceControllerClient(driver: driver1)
        check(bridge.handleDidConnect(client: client1), "connect cancel-then-disconnect")
        check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "root"))).result?.applied == true, "root")

        driver1.deferCompletions = true
        let countBox = AtomicBox<Int>(0)
        let outcomeBox = AtomicBox<CarOutcome?>(nil)
        policy.execute(CarRequest(operation: "push", template: sampleMessage(id: "detail"))) { outcome in
            countBox.mutate { $0 += 1 }
            outcomeBox.set(outcome)
        }
        policy.cancelActiveOperation()
        check(countBox.get() == 1 && outcomeBox.get()?.status == .cancelled, "cancelled once")
        check(bridge.handleDidDisconnect(client: client1), "disconnect after cancel")
        check(countBox.get() == 1, "disconnect after cancel does not double-settle")

        let driver2 = MockCarInterfaceDriver()
        let client2 = CarInterfaceControllerClient(driver: driver2)
        check(bridge.handleDidConnect(client: client2), "reconnect after cancel+disconnect")
        driver1.flushAllDeferred() // late stale completion from session 1
        let setRoot2 = runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "root2", rowAction: "act2")))
        check(setRoot2.status == .completed && setRoot2.result?.applied == true && setRoot2.result?.stackDepth == 1,
              "new session unblocked immediately after cancel+disconnect")
        policy.teardown()
    }
}

private func testNonRootUpdateReplacementFailureRestoreAndReconcile() {
    // 1. Pop succeeds + replacement push fails + restore push SUCCEEDS ->
    //    original template is restored on CarPlay and both stacks stay at depth 2 with working actions.
    do {
        let bridge = CarPlaySessionBridge(sceneConfigured: false)
        let policy = CarTemplatePolicy(presenter: bridge)
        bridge.attach(policy: policy)
        let driver = MockCarInterfaceDriver()
        let client = CarInterfaceControllerClient(driver: driver)
        check(bridge.handleDidConnect(client: client), "connect update-restore-ok")

        check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "root", title: "Root", rowAction: "act-root"))).result?.applied == true, "root")
        check(runSync(policy, CarRequest(operation: "push", template: sampleList(id: "orig-top", title: "Original", rowAction: "act-orig"))).result?.applied == true, "push orig-top")

        // Changing list title forces pop + push replacement.
        // 1st push (replacement) fails, 2nd push (restore original) succeeds!
        driver.pushResults = [false, true]
        let upd = runSync(policy, CarRequest(operation: "update", template: sampleList(id: "new-top", title: "Changed Title", rowAction: "act-new")))
        check(upd.status == .completed && upd.result?.applied == false && upd.result?.stackDepth == 2,
              "restored update reports applied=false at depth 2")
        check(policy.stackDepth == 2 && policy.stackSnapshot.map(\.id) == ["root", "orig-top"],
              "policy retains original stack after restore")
        check(driver.liveTemplates.count == 2 && driver.liveTemplates.last?.rendered.template.id == "orig-top",
              "native stack restored original top template")
        check(client.trackedRenderedTemplates().map(\.template.id) == ["root", "orig-top"],
              "trackedTemplates matches restored stack")
        check(driver.liveTemplates.last?.rendered.onAction("act-orig") == true,
              "taps on restored top template succeed!")
        check(driver.liveTemplates.first?.rendered.onAction("act-root") == false,
              "root template still obscured")
        policy.teardown()
    }

    // 2. Pop succeeds + replacement push fails + restore push ALSO FAILS ->
    //    both trackedTemplates and CarTemplatePolicy.stack reconcile cleanly to depth N - 1 ([root]),
    //    emitting template-popped and allowing taps on the now-visible parent template!
    do {
        let bridge = CarPlaySessionBridge(sceneConfigured: false)
        let policy = CarTemplatePolicy(presenter: bridge)
        bridge.attach(policy: policy)
        let driver = MockCarInterfaceDriver()
        let client = CarInterfaceControllerClient(driver: driver)
        check(bridge.handleDidConnect(client: client), "connect update-restore-fail")

        check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "root", title: "Root", rowAction: "act-root"))).result?.applied == true, "root")
        check(runSync(policy, CarRequest(operation: "push", template: sampleList(id: "orig-top", title: "Original", rowAction: "act-orig"))).result?.applied == true, "push orig-top")
        let oldTopRendered = driver.liveTemplates[1].rendered

        // Both replacement push AND restore push fail!
        driver.pushResults = [false, false]
        let upd = runSync(policy, CarRequest(operation: "update", template: sampleMessage(id: "new-msg", actionID: "act-new")))
        check(upd.status == .failed, "unrestorable replacement failure fails due to stack change")
        check(driver.liveTemplates.count == 1 && driver.liveTemplates[0].rendered.template.id == "root",
              "native stack is at depth 1 (root)")
        check(policy.stackDepth == 1 && policy.stackSnapshot.map(\.id) == ["root"],
              "policy stack reconciled to depth 1 (root)")
        check(client.trackedRenderedTemplates().map(\.template.id) == ["root"],
              "trackedTemplates reconciled to depth 1 (root)")
        check(driver.liveTemplates[0].rendered.onAction("act-root") == true,
              "taps on now-visible parent (root) succeed!")
        check(oldTopRendered.onAction("act-orig") == false,
              "taps on popped old top are rejected")

        // Verify template-popped event was recorded for orig-top.
        var sawTemplatePopped = false
        while true {
            let ev = runSync(policy, CarRequest(operation: "next-event"))
            guard let event = ev.result?.event else { break }
            if event.kind == CarTemplatePolicy.eventTemplatePopped && event.templateID == "orig-top" {
                sawTemplatePopped = true
            }
            _ = runSync(policy, CarRequest(operation: "acknowledge", eventID: event.id))
        }
        check(sawTemplatePopped, "template-popped event recorded when restore fails")
        policy.teardown()
    }
}

private func testConcurrentHeadUnitBackPopReconcilesAfterMutation() {
    // 1. Head-unit Back pop arrives while a push is in flight (mutatingStackCount > 0),
    //    and the push fails -> once mutatingStackCount returns to 0, both stacks reconcile to [root]!
    do {
        let bridge = CarPlaySessionBridge(sceneConfigured: false)
        let policy = CarTemplatePolicy(presenter: bridge)
        bridge.attach(policy: policy)
        let driver = MockCarInterfaceDriver()
        let client = CarInterfaceControllerClient(driver: driver)
        check(bridge.handleDidConnect(client: client), "connect concurrent-back-fail")

        check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "root", rowAction: "act-root"))).result?.applied == true, "root")
        check(runSync(policy, CarRequest(operation: "push", template: sampleGrid(id: "mid", actionID: "act-mid"))).result?.applied == true, "push mid")

        driver.deferCompletions = true
        driver.pushResults = [false]
        let pushOutcome = AtomicBox<CarOutcome?>(nil)
        policy.execute(CarRequest(operation: "push", template: sampleMessage(id: "leaf", actionID: "act-leaf"))) { outcome in
            pushOutcome.set(outcome)
        }

        // Driver taps Back on head unit while push is in flight: templateDidDisappear is suppressed!
        check(driver.simulateHeadUnitBackPop()?.rendered.template.id == "mid", "driver popped mid")
        client.handleTemplateDidDisappear()
        check(policy.stackDepth == 2, "suppressed while mutatingStackCount > 0")

        // Now push finishes (failed) -> mutatingStackCount returns to 0 -> reconciles to [root]!
        driver.flushAllDeferred()
        check(pushOutcome.get()?.status == .failed, "push fails when head-unit pop changed stack")
        check(policy.stackDepth == 1 && policy.stackSnapshot.map(\.id) == ["root"], "policy reconciled to [root]")
        check(client.trackedRenderedTemplates().map(\.template.id) == ["root"], "trackedTemplates reconciled to [root]")
        check(driver.liveTemplates.last?.rendered.onAction("act-root") == true, "root action works after reconciliation")
        policy.teardown()
    }

    // 2. Head-unit Back pop pops mid while push(leaf) succeeds -> liveTemplates == [root, leaf];
    //    once mutatingStackCount returns to 0, both stacks reconcile to [root, leaf]!
    do {
        let bridge = CarPlaySessionBridge(sceneConfigured: false)
        let policy = CarTemplatePolicy(presenter: bridge)
        bridge.attach(policy: policy)
        let driver = MockCarInterfaceDriver()
        let client = CarInterfaceControllerClient(driver: driver)
        check(bridge.handleDidConnect(client: client), "connect concurrent-back-push-ok")

        check(runSync(policy, CarRequest(operation: "set-root", template: sampleList(id: "root", rowAction: "act-root"))).result?.applied == true, "root")
        check(runSync(policy, CarRequest(operation: "push", template: sampleGrid(id: "mid", actionID: "act-mid"))).result?.applied == true, "push mid")

        driver.deferCompletions = true
        let pushOutcome = AtomicBox<CarOutcome?>(nil)
        policy.execute(CarRequest(operation: "push", template: sampleMessage(id: "leaf", actionID: "act-leaf"))) { outcome in
            pushOutcome.set(outcome)
        }

        // Driver pops mid before push(leaf) completes; templateDidDisappear suppressed while in flight.
        check(driver.simulateHeadUnitBackPop()?.rendered.template.id == "mid", "driver popped mid")
        client.handleTemplateDidDisappear()

        // push(leaf) completes with true -> liveTemplates becomes [root, leaf], then reconciliation removes mid!
        driver.flushAllDeferred()
        check(pushOutcome.get()?.status == .completed && pushOutcome.get()?.result?.applied == true, "push succeeded")
        check(driver.liveTemplates.map(\.rendered.template.id) == ["root", "leaf"], "live stack is [root, leaf]")
        check(policy.stackDepth == 2 && policy.stackSnapshot.map(\.id) == ["root", "leaf"], "policy reconciled to [root, leaf]")
        check(client.trackedRenderedTemplates().map(\.template.id) == ["root", "leaf"], "trackedTemplates reconciled to [root, leaf]")
        check(driver.liveTemplates.last?.rendered.onAction("act-leaf") == true, "leaf action works")
        policy.teardown()
    }
}

private func testDynamicGridImageProviderUpdatesWhileConnected() {
    let providerBox = CarDynamicValueBox<@Sendable (String, String) -> String?>()
    providerBox.set { itemID, actionID in "v1:\(itemID):\(actionID)" }

    let bridge = CarPlaySessionBridge(sceneConfigured: false)
    let policy = CarTemplatePolicy(presenter: bridge)
    bridge.attach(policy: policy)
    let driver = MockCarInterfaceDriver()
    driver.gridImageProviderLookup = { providerBox.get() }
    let client = CarInterfaceControllerClient(driver: driver)
    check(bridge.handleDidConnect(client: client), "connect dynamic provider")

    // Initial render uses v1 provider.
    check(runSync(policy, CarRequest(operation: "set-root", template: sampleGrid(id: "g1", actionID: "fuel"))).result?.applied == true, "set-root grid v1")
    check(driver.liveTemplates.last?.resolvedGridImages == ["v1:tile-1:fuel", "v1:tile-2:find-charge"],
          "initial grid uses v1 image provider")

    // Update provider while already connected -> next update immediately uses v2!
    providerBox.set { itemID, _ in "v2:\(itemID)" }
    check(runSync(policy, CarRequest(operation: "update", template: sampleGrid(id: "g1", actionID: "fuel"))).result?.applied == true, "update grid v2")
    check(driver.liveTemplates.last?.resolvedGridImages == ["v2:tile-1", "v2:tile-2"],
          "updated grid image provider takes effect while connected")

    // Clear provider to nil while connected -> immediately falls back to default image!
    providerBox.set(nil)
    check(runSync(policy, CarRequest(operation: "update", template: sampleGrid(id: "g1", actionID: "fuel"))).result?.applied == true, "update grid default")
    check(driver.liveTemplates.last?.resolvedGridImages == ["default-grid-image", "default-grid-image"],
          "cleared grid image provider falls back to default while connected")

    // Detach tombstone clears provider and ignores subsequent installs.
    providerBox.set { _, _ in "v3" }
    providerBox.detach()
    check(providerBox.get() == nil, "detached provider box returns nil")
    providerBox.set { _, _ in "v4" }
    check(providerBox.get() == nil, "detached provider box ignores subsequent set")
    policy.teardown()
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
testDisconnectDuringInFlightOperationsAndReconnect()
testTeardownDuringInFlightAndCancelThenTeardown()
testCancelDuringInFlightPreservesSerializationAndReconcilesStack()
testNonRootUpdateReplacementFailureRestoreAndReconcile()
testConcurrentHeadUnitBackPopReconcilesAfterMutation()
testDynamicGridImageProviderUpdatesWhileConnected()

let payloads = Array(CommandLine.arguments.dropFirst())
let replies = runWireRoundTrip(payloads: payloads)
let encoder = JSONEncoder()
encoder.outputFormatting = [.withoutEscapingSlashes]
guard let outputData = try? encoder.encode(replies),
      let outputText = String(data: outputData, encoding: .utf8) else {
    fail("could not encode replies JSON")
}
print(outputText)
