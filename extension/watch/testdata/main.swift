import Foundation

// Pure-Foundation executable test suite for WatchCompanionPolicy.swift and
// WatchSessionBridge (compatible with both macOS Swift and Linux Swift).

// MARK: - Test Doubles

final class MemoryStore: WatchCompanionStore, @unchecked Sendable {
    private let lock = NSLock()
    private var data: [String: String] = [:]
    var failWrites = false

    func read(_ key: String) -> String? {
        lock.lock()
        defer { lock.unlock() }
        return data[key]
    }

    func write(_ key: String, value: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        if failWrites { return false }
        data[key] = value
        return true
    }
}

final class FakeClock: WatchClock, @unchecked Sendable {
    private let lock = NSLock()
    private var current: Int64

    init(_ initial: Int64 = 1_733_875_200_000) {
        self.current = initial
    }

    func nowMillis() -> Int64 {
        lock.lock()
        defer { lock.unlock() }
        current += 1
        return current
    }
}

final class FakeScheduler: WatchScheduler, @unchecked Sendable {
    private let lock = NSLock()
    private var pendingTimeout: (@Sendable () -> Void)?
    private(set) var timeoutCancelled = false

    func scheduleTimeout(delayMillis: Int, action: @escaping @Sendable () -> Void) -> @Sendable () -> Void {
        lock.lock()
        pendingTimeout = action
        timeoutCancelled = false
        lock.unlock()
        return { [weak self] in
            guard let self else { return }
            self.lock.lock()
            self.timeoutCancelled = true
            self.pendingTimeout = nil
            self.lock.unlock()
        }
    }

    func post(_ action: @escaping @Sendable () -> Void) {
        action()
    }

    func fireTimeout() {
        lock.lock()
        let action = pendingTimeout
        pendingTimeout = nil
        lock.unlock()
        action?()
    }
}

enum FakeSessionError: Error {
    case contextFailed
    case notSupported
    case generic(String)
}

final class FakeSessionClient: WatchSessionClient, @unchecked Sendable {
    private let lock = NSLock()
    var isSupported = true
    var activationState: WatchSessionActivationState = .notActivated
    var isPaired = false
    var isWatchAppInstalled = false
    var isReachable = false

    var activateCalls = 0
    var contextUpdates: [[String: Any]] = []
    var throwOnContextUpdate = false
    var sentMessages: [[String: Any]] = []
    var transferredUserInfo: [[String: Any]] = []
    var lastReplyHandler: (([String: Any]) -> Void)?
    var lastErrorHandler: ((Error) -> Void)?
    var onStatusRead: (() -> Void)?

    var snapshot: WatchSessionSnapshot {
        let hook: (() -> Void)?
        lock.lock()
        hook = onStatusRead
        let snap = WatchSessionSnapshot(
            activationState: activationState,
            isPaired: isPaired,
            isWatchAppInstalled: isWatchAppInstalled,
            isReachable: isReachable
        )
        lock.unlock()
        hook?()
        return snap
    }

    func activate() {
        lock.lock()
        activateCalls += 1
        lock.unlock()
    }

    func updateApplicationContext(_ context: [String: Any]) throws {
        lock.lock()
        defer { lock.unlock() }
        if throwOnContextUpdate {
            throw FakeSessionError.contextFailed
        }
        contextUpdates.append(context)
    }

    func sendMessage(
        _ message: [String: Any],
        replyHandler: (([String: Any]) -> Void)?,
        errorHandler: ((Error) -> Void)?
    ) {
        lock.lock()
        sentMessages.append(message)
        lastReplyHandler = replyHandler
        lastErrorHandler = errorHandler
        lock.unlock()
    }

    func transferUserInfo(_ userInfo: [String: Any]) {
        lock.lock()
        transferredUserInfo.append(userInfo)
        lock.unlock()
    }
}

final class FakeTransport: WatchCompanionTransport, @unchecked Sendable {
    var available = true
    var paired = true
    var companionInstalled = true
    var reachable = true
    var confirmStateDelivery = true
    var publishCalls = 0
    var sendCalls = 0
    var cancelCalls = 0
    var lastOnReply: (@Sendable (String) -> Void)?
    var lastOnFailure: (@Sendable (WatchTransportErrorKind) -> Void)?

    private final class Handle: WatchSendHandle, @unchecked Sendable {
        let onCancel: () -> Void
        init(_ onCancel: @escaping () -> Void) { self.onCancel = onCancel }
        func cancel() { onCancel() }
    }

    func isAvailable() -> Bool { available }
    func status() -> WatchStatusSnapshot {
        WatchStatusSnapshot(paired: paired, companionInstalled: companionInstalled, reachable: reachable)
    }
    func publishState(revision: Int64, entries: [String: String]) -> Bool {
        publishCalls += 1
        return confirmStateDelivery
    }
    func sendMessage(
        messageID: String,
        topic: String,
        payload: String,
        timeoutMillis: Int,
        onReply: @escaping @Sendable (String) -> Void,
        onFailure: @escaping @Sendable (WatchTransportErrorKind) -> Void
    ) -> WatchSendHandle {
        sendCalls += 1
        lastOnReply = onReply
        lastOnFailure = onFailure
        return Handle { [weak self] in self?.cancelCalls += 1 }
    }
}

// MARK: - Helpers

func check(_ condition: Bool, _ message: String) {
    if !condition {
        fputs("FAIL: \(message)\n", stderr)
        exit(1)
    }
}

func performSync(
    _ policy: WatchCompanionPolicy,
    _ request: WatchRequest,
    actionCurrent: @escaping () -> Bool = { true }
) -> WatchOutcome {
    var results: [WatchOutcome] = []
    policy.perform(request: request, actionCurrent: actionCurrent) { results.append($0) }
    check(results.count == 1, "expected single synchronous settlement for \(request.operationName), got \(results.count)")
    return results[0]
}

// MARK: - Test Cases

func testUnsupportedHardware() {
    let client = FakeSessionClient()
    client.isSupported = false
    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: MemoryStore(), transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    check(!policy.isAvailable, "unsupported device must report isAvailable == false")
    check(policy.capabilityStatus == "unavailable", "unsupported device capability must be unavailable")
    check(client.activateCalls == 0, "unsupported device must never activate WCSession")

    let outcome = performSync(policy, .status)
    check(outcome.status == .unsupported, "status on unsupported device must settle unsupported")
    check(client.activateCalls == 0, "perform on unsupported device must never activate WCSession")
}

func testActivationAndHonestStatus() {
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .notActivated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: MemoryStore(), transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    check(policy.capabilityStatus == "available", "supported device must advertise available")
    check(client.activateCalls == 1, "availability check lazily activates once")

    // Before activation completes, paired/installed/reachable must be honestly false.
    let beforeAct = performSync(policy, .status)
    check(beforeAct.status == .completed && !beforeAct.paired && !beforeAct.companionInstalled && !beforeAct.reachable,
          "notActivated session must report paired/installed/reachable as false")

    // Inactive session must also report false.
    client.activationState = .inactive
    let inactive = performSync(policy, .status)
    check(!inactive.paired && !inactive.companionInstalled && !inactive.reachable,
          "inactive session must report false")

    // Activated, paired, not installed -> reachable must still be false.
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = false
    client.isReachable = true
    bridge.handleActivationDidComplete(state: .activated, error: nil)
    let notInstalled = performSync(policy, .status)
    check(notInstalled.paired && !notInstalled.companionInstalled && !notInstalled.reachable,
          "uninstalled watch app cannot report reachable")

    // Activated, paired, installed, reachable.
    client.isWatchAppInstalled = true
    bridge.handleReachabilityDidChange()
    let ready = performSync(policy, .status)
    check(ready.paired && ready.companionInstalled && ready.reachable, "activated reachable watch reports all true")
}

func testMonotonicStatePersistenceAndApplicationContext(tempDir: URL) {
    let fileStore = WatchFileStore(directory: tempDir.appendingPathComponent("watch-store", isDirectory: true))
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = false

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: fileStore, transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    // Unreachable paired+installed watch: persists state, queues applicationContext, reports delivered=false.
    let upd1 = performSync(policy, .updateState(revision: 1, entries: ["workout": "running", "zone": "2"]))
    check(upd1.status == .completed && upd1.acceptedRevision == 1 && !upd1.delivered,
          "unreachable update must report delivered=false")
    check(client.contextUpdates.count == 1, "paired+installed watch queues updateApplicationContext")
    check((client.contextUpdates[0]["revision"] as? NSNumber)?.int64Value == 1, "context carries revision 1")

    // Stale equal revision rejected cleanly without changing state.
    let stale = performSync(policy, .updateState(revision: 1, entries: ["workout": "stale"]))
    check(stale.status == .failed, "equal revision must fail")
    check(policy.currentState().entries["workout"] == "running", "state unchanged after equal revision")

    // Reachable update confirms delivery when updateApplicationContext succeeds.
    client.isReachable = true
    let upd2 = performSync(policy, .updateState(revision: 4, entries: ["workout": "cycling"]))
    check(upd2.status == .completed && upd2.acceptedRevision == 4 && upd2.delivered,
          "reachable update with successful context update reports delivered=true")
    check(client.contextUpdates.count == 2, "second context update sent")

    // Throwing updateApplicationContext still persists state but reports delivered=false honestly.
    client.throwOnContextUpdate = true
    let upd3 = performSync(policy, .updateState(revision: 5, entries: ["workout": "paused"]))
    check(upd3.status == .completed && upd3.acceptedRevision == 5 && !upd3.delivered,
          "throwing updateApplicationContext must report delivered=false")
    client.throwOnContextUpdate = false

    // Simulate app restart with a fresh WatchCompanionPolicy pointing to the same WatchFileStore.
    let restarted = WatchCompanionPolicy(store: fileStore, transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    let statusAfterRestart = performSync(restarted, .status)
    check(statusAfterRestart.stateRevision == 5, "persisted revision survives restart")
    check(restarted.currentState().entries["workout"] == "paused", "persisted entries survive restart")

    // Regressing revision rejected after restart.
    let regress = performSync(restarted, .updateState(revision: 3, entries: [:]))
    check(regress.status == .failed, "regressing revision rejected after restart")

    // Store write failure must not advance state revision.
    let failingStore = MemoryStore()
    let failPolicy = WatchCompanionPolicy(store: failingStore, transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    failingStore.failWrites = true
    let failUpd = performSync(failPolicy, .updateState(revision: 1, entries: ["a": "b"]))
    check(failUpd.status == .failed, "store write failure must fail")
    failingStore.failWrites = false
    check(failPolicy.currentState().revision == 0, "revision unchanged after store failure")
}

func testSendMessageLifecycleTimeoutAndErrorMapping() {
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = false

    let scheduler = FakeScheduler()
    let bridge = WatchSessionBridge(client: client) { error in
        if case FakeSessionError.notSupported = error { return .unsupported }
        return .failed
    }
    let policy = WatchCompanionPolicy(store: MemoryStore(), transport: bridge, scheduler: scheduler, clock: FakeClock())
    bridge.attach(policy: policy)

    // Unreachable -> fails without calling WCSession.sendMessage.
    let unreachable = performSync(policy, .sendMessage(topic: "ping", payload: "hi", timeoutMillis: 3000))
    check(unreachable.status == .failed, "unreachable send must fail")
    check(client.sentMessages.isEmpty, "unreachable send must not touch WCSession")

    // Inactive foreground action authority -> cancelled without calling WCSession.
    client.isReachable = true
    let inactiveAction = performSync(policy, .sendMessage(topic: "ping", payload: "", timeoutMillis: 1000), actionCurrent: { false })
    check(inactiveAction.status == .cancelled && client.sentMessages.isEmpty, "unadmitted action must settle cancelled")

    // Authority revoked during reachability check -> cancelled before sendMessage.
    var live = true
    client.onStatusRead = { live = false }
    let revokedMidCheck = performSync(policy, .sendMessage(topic: "ping", payload: "", timeoutMillis: 1000), actionCurrent: { live })
    client.onStatusRead = nil
    check(revokedMidCheck.status == .cancelled && client.sentMessages.isEmpty,
          "authority lost after status check must settle cancelled before transport")

    // Reachable send + concurrent rejection + single settlement with duplicate/late callbacks.
    var outcomes: [WatchOutcome] = []
    policy.perform(request: .sendMessage(topic: "workout.lap", payload: #"{"lap":1}"#, timeoutMillis: 0), actionCurrent: { true }) {
        outcomes.append($0)
    }
    check(client.sentMessages.count == 1, "sendMessage invoked once")
    let sentID = client.sentMessages[0]["messageId"] as? String ?? ""
    check(WatchCompanionPolicy.validMessageID(sentID), "valid opaque messageId sent")

    // Concurrent send rejected cleanly.
    let concurrent = performSync(policy, .sendMessage(topic: "ping", payload: "", timeoutMillis: 1000))
    check(concurrent.status == .failed, "concurrent send must fail")

    client.lastReplyHandler?(["replyPayload": #"{"ack":1}"#])
    client.lastReplyHandler?(["replyPayload": #"{"ack":2}"#])
    client.lastErrorHandler?(FakeSessionError.generic("secret/path/leak"))
    scheduler.fireTimeout()

    check(outcomes.count == 1, "single settlement enforced")
    check(outcomes[0].status == .completed && outcomes[0].messageID == sentID && outcomes[0].replyPayload == #"{"ack":1}"#,
          "matching reply settled once")
    check(scheduler.timeoutCancelled, "timeout cancelled on reply")

    // Empty reply dictionary produces empty replyPayload.
    outcomes.removeAll()
    policy.perform(request: .sendMessage(topic: "ping", payload: "", timeoutMillis: 2000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    client.lastReplyHandler?([:])
    check(outcomes.count == 1 && outcomes[0].status == .completed && outcomes[0].replyPayload.isEmpty,
          "empty reply dict settles completed with empty replyPayload")

    // Non-string replyPayload rejected cleanly.
    outcomes.removeAll()
    policy.perform(request: .sendMessage(topic: "ping", payload: "", timeoutMillis: 2000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    client.lastReplyHandler?(["replyPayload": 12345])
    check(outcomes.count == 1 && outcomes[0].status == .failed, "non-string replyPayload rejected")

    // Oversized reply (> 8 KiB) rejected cleanly.
    outcomes.removeAll()
    policy.perform(request: .sendMessage(topic: "big", payload: "", timeoutMillis: 2000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    client.lastReplyHandler?(["replyPayload": String(repeating: "r", count: WatchCompanionPolicy.maxReplyBytes + 1)])
    check(outcomes.count == 1 && outcomes[0].status == .failed, "oversized reply rejected")

    // NUL byte in reply rejected cleanly.
    outcomes.removeAll()
    policy.perform(request: .sendMessage(topic: "nul", payload: "", timeoutMillis: 2000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    client.lastReplyHandler?(["replyPayload": "ok\0bad"])
    check(outcomes.count == 1 && outcomes[0].status == .failed, "NUL byte in reply rejected")

    // Timeout cancels handle and ignores late reply.
    outcomes.removeAll()
    policy.perform(request: .sendMessage(topic: "slow", payload: "", timeoutMillis: 2000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    scheduler.fireTimeout()
    client.lastReplyHandler?(["replyPayload": "late"])
    check(outcomes.count == 1 && outcomes[0].status == .failed, "timeout settles once as failed")

    // Error mapping never leaks raw diagnostic text.
    outcomes.removeAll()
    policy.perform(request: .sendMessage(topic: "err", payload: "", timeoutMillis: 1000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    client.lastErrorHandler?(FakeSessionError.generic("/private/var/sensitive-device-id"))
    check(outcomes.count == 1 && outcomes[0].status == .failed && !outcomes[0].message.contains("sensitive"),
          "generic error uses fixed message without leaking diagnostics")

    outcomes.removeAll()
    policy.perform(request: .sendMessage(topic: "unsup", payload: "", timeoutMillis: 1000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    client.lastErrorHandler?(FakeSessionError.notSupported)
    check(outcomes.count == 1 && outcomes[0].status == .unsupported, "unsupported error maps to unsupported")
}

func testDelegateLifecycleWatchSwitchAndCancellation() {
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: MemoryStore(), transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    // 1. sessionDidBecomeInactive interrupts active send.
    var outcomes: [WatchOutcome] = []
    policy.perform(request: .sendMessage(topic: "ping", payload: "", timeoutMillis: 4000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    bridge.handleSessionDidBecomeInactive()
    client.lastReplyHandler?(["replyPayload": "late"])
    check(bridge.observedActivationState == .inactive, "observed state becomes inactive")
    check(outcomes.count == 1 && outcomes[0].status == .failed, "sessionDidBecomeInactive interrupts active send once")

    // 2. sessionDidDeactivate interrupts active send AND re-activates cleanly for watch switch!
    outcomes.removeAll()
    let activatesBefore = client.activateCalls
    policy.perform(request: .sendMessage(topic: "ping", payload: "", timeoutMillis: 4000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    bridge.handleSessionDidDeactivate()
    client.lastReplyHandler?(["replyPayload": "late-after-deactivate"])
    check(bridge.observedActivationState == .notActivated, "observed state resets to notActivated")
    check(client.activateCalls == activatesBefore + 1, "sessionDidDeactivate must call session.activate() for watch switch")
    check(outcomes.count == 1 && outcomes[0].status == .failed, "sessionDidDeactivate interrupts active send once")

    // 3. onPause & cancelActiveSend & dispose.
    let fakeTransport = FakeTransport()
    let p2 = WatchCompanionPolicy(store: MemoryStore(), transport: fakeTransport, scheduler: FakeScheduler(), clock: FakeClock())
    outcomes.removeAll()
    p2.perform(request: .sendMessage(topic: "ping", payload: "", timeoutMillis: 4000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    p2.onPause()
    fakeTransport.lastOnReply?("late")
    check(outcomes.count == 1 && outcomes[0].status == .cancelled && fakeTransport.cancelCalls == 1,
          "onPause cancels active send once")

    outcomes.removeAll()
    p2.perform(request: .sendMessage(topic: "ping", payload: "", timeoutMillis: 4000), actionCurrent: { true }) {
        outcomes.append($0)
    }
    p2.dispose()
    check(outcomes.count == 1 && outcomes[0].status == .cancelled && fakeTransport.cancelCalls == 2,
          "dispose cancels active send once")

    let afterDispose = performSync(p2, .status)
    check(afterDispose.status == .cancelled, "operations after dispose settle cancelled")

    // Transport failure kinds map to exact fixed messages.
    let p3 = WatchCompanionPolicy(store: MemoryStore(), transport: fakeTransport, scheduler: FakeScheduler(), clock: FakeClock())
    let mapping: [(WatchTransportErrorKind, WatchOutcomeStatus, String)] = [
        (.cancelled, .cancelled, "Watch message was cancelled."),
        (.denied, .denied, "Watch message was denied."),
        (.unsupported, .unsupported, "Watch messaging is unsupported."),
        (.failed, .failed, "Watch message could not be sent.")
    ]
    for (kind, expectedStatus, expectedMsg) in mapping {
        outcomes.removeAll()
        p3.perform(request: .sendMessage(topic: "ping", payload: "", timeoutMillis: 1000), actionCurrent: { true }) {
            outcomes.append($0)
        }
        fakeTransport.lastOnFailure?(kind)
        check(outcomes.count == 1 && outcomes[0].status == expectedStatus && outcomes[0].message == expectedMsg,
              "fixed failure message mismatch for \(kind)")
    }
}

func testInboundDeliveryDeduplicationAndInboxCap(tempDir: URL) {
    let store = WatchFileStore(directory: tempDir.appendingPathComponent("inbox-store", isDirectory: true))
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: store, transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    // Empty inbox.
    let empty = performSync(policy, .nextMessage)
    check(empty.status == .completed && !empty.hasMessage && empty.inboundMessage == nil, "empty inbox")
    check(empty.encodeResultJSON() == #"{"hasMessage":false}"#, "empty next-message JSON omits message")

    // didReceiveMessage with replyHandler -> accepted + opaque wmsg ID.
    var replyDict: [String: Any]?
    bridge.handleDidReceiveMessage(["topic": "workout.lap", "payload": #"{"lap":1}"#, "dedupeKey": "lap-1"]) {
        replyDict = $0
    }
    let id1 = replyDict?["messageId"] as? String ?? ""
    check(replyDict?["accepted"] as? Bool == true && WatchCompanionPolicy.validMessageID(id1),
          "didReceiveMessage with replyHandler accepts and returns opaque ID")

    // Duplicate dedupeKey returns the same ID without adding a second inbox entry.
    var dupReply: [String: Any]?
    bridge.handleDidReceiveMessage(["topic": "workout.lap", "payload": #"{"lap":1}"#, "dedupeKey": "lap-1"]) {
        dupReply = $0
    }
    check(dupReply?["accepted"] as? Bool == true && (dupReply?["messageId"] as? String) == id1,
          "duplicate dedupeKey returns existing opaque ID")
    check(policy.pendingInbox().count == 1, "deduplication prevents duplicate inbox entry")

    // Invalid message to didReceiveMessage with replyHandler -> replyHandler still invoked with accepted=false!
    var badReply: [String: Any]?
    bridge.handleDidReceiveMessage(["topic": "bad\ntopic", "payload": "x"]) { badReply = $0 }
    check(badReply?["accepted"] as? Bool == false, "invalid message replies accepted=false")

    // didReceiveUserInfo + didReceiveApplicationContext enqueue cleanly with dedupe.
    let id2 = bridge.handleDidReceiveUserInfo(["topic": "sync.done", "payload": "ok", "revision": NSNumber(value: 10)])
    let id2Dup = bridge.handleDidReceiveUserInfo(["topic": "sync.done", "payload": "ok", "revision": NSNumber(value: 10)])
    check(id2 != nil && id2 == id2Dup, "didReceiveUserInfo deduplicates by revision")

    let id3 = bridge.handleDidReceiveApplicationContext(["topic": "watch.mode", "payload": "trail", "revision": NSNumber(value: 20)])
    let id3Dup = bridge.handleDidReceiveApplicationContext(["topic": "watch.mode", "payload": "trail", "revision": NSNumber(value: 20)])
    check(id3 != nil && id3 == id3Dup, "didReceiveApplicationContext deduplicates by revision")

    // Context without topic is ignored gracefully without crashing.
    check(bridge.handleDidReceiveApplicationContext(["unrelated": 123]) == nil, "context without topic ignored")

    // Peek does not remove.
    let peek1 = performSync(policy, .nextMessage)
    let peek2 = performSync(policy, .nextMessage)
    check(peek1.hasMessage && peek1.inboundMessage?.id == id1, "first peek returns oldest")
    check(peek2.hasMessage && peek2.inboundMessage?.id == id1, "second peek still returns oldest")

    // Acknowledge removes id1 and is idempotent.
    let ack1 = performSync(policy, .acknowledge(messageID: id1))
    check(ack1.status == .completed && ack1.messageID == id1 && ack1.pendingMessages == 2, "ack1 leaves 2")
    let ack1Again = performSync(policy, .acknowledge(messageID: id1))
    check(ack1Again.status == .completed && ack1Again.pendingMessages == 2, "re-ack is idempotent")

    // Clear remaining two and test 32-entry FIFO eviction with 35 messages.
    _ = performSync(policy, .acknowledge(messageID: id2!))
    _ = performSync(policy, .acknowledge(messageID: id3!))
    var ids: [String] = []
    for i in 0..<35 {
        let id = bridge.handleDidReceiveMessage(["topic": "tick", "payload": "msg-\(i)"])
        check(id != nil && WatchCompanionPolicy.validMessageID(id!), "enqueued tick \(i)")
        ids.append(id!)
    }
    let capStatus = performSync(policy, .status)
    check(capStatus.pendingMessages == WatchCompanionPolicy.maxInboxEntries, "inbox capped at 32")
    let oldest = performSync(policy, .nextMessage)
    check(oldest.inboundMessage?.id == ids[3] && oldest.inboundMessage?.payload == "msg-3",
          "oldest 3 evicted FIFO")

    // Inbox survives restart.
    let restarted = WatchCompanionPolicy(store: store, transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    let persisted = performSync(restarted, .nextMessage)
    check(persisted.inboundMessage?.id == ids[3], "inbox survives restart")

    // Bounds & invalid inbound payloads rejected.
    let huge = String(repeating: "p", count: WatchCompanionPolicy.maxInboxPayloadBytes + 1)
    check(policy.enqueueInbound(topic: "", payload: "ok") == nil, "empty topic rejected")
    check(policy.enqueueInbound(topic: String(repeating: "é", count: 33), payload: "ok") == nil, ">64 UTF-8 bytes topic rejected")
    check(policy.enqueueInbound(topic: String(repeating: "é", count: 32), payload: "ok") != nil, "64 UTF-8 bytes topic accepted")
    check(policy.enqueueInbound(topic: "ok", payload: huge) == nil, ">8192B inbound payload rejected")
    check(policy.enqueueInbound(topic: "ok", payload: "a\0b") == nil, "NUL inbound payload rejected")
}

func testStrictRequestParsingAndBounds() {
    let invalidPayloads = [
        "",
        "[]",
        "null",
        "\u{FEFF}{\"operation\":\"status\"}",
        #"{"operation":"status","extra":true}"#,
        #"{"operation":"status","revision":0}"#,
        #"{"operation":"pair"}"#,
        #"{"operation":"update-state","revision":true}"#,
        #"{"operation":"update-state","revision":1.0}"#,
        #"{"operation":"update-state","revision":1.5}"#,
        #"{"operation":"update-state","revision":"1"}"#,
        #"{"operation":"update-state","revision":1,"entries":["a"]}"#,
        #"{"operation":"update-state","revision":1,"entries":{"k":123}}"#,
        #"{"operation":"update-state","revision":1,"topic":"a"}"#,
        #"{"operation":"send-message","topic":"ping","timeoutMillis":0}"#,
        #"{"operation":"send-message","topic":"ping","timeoutMillis":10001}"#,
        #"{"operation":"send-message","topic":"ping","timeoutMillis":1.5}"#,
        #"{"operation":"send-message","topic":"ping","timeoutMillis":true}"#,
        #"{"operation":"send-message","topic":"ping","timeoutMillis":null}"#,
        #"{"operation":"send-message","topic":"ping","revision":1}"#,
        #"{"operation":"send-message","payload":"hi"}"#,
        #"{"operation":"next-message","timeoutMillis":0}"#,
        #"{"operation":"acknowledge"}"#,
        #"{"operation":"acknowledge","messageId":123}"#,
        #"{"operation":"acknowledge","messageId":"wmsg-0123456789abcdef0123456789abcdef","payload":""}"#,
        #"{"operation":"status"}{}"#,
        String(repeating: " ", count: WatchCompanionPolicy.maxRequestBytes + 1)
    ]
    for bad in invalidPayloads {
        let parsed = try? WatchRequest.parse(bad)
        check(parsed == nil, "expected WatchRequest.parse to reject: \(bad.prefix(80))")
    }

    // Policy-level bounds checks.
    let transport = FakeTransport()
    let policy = WatchCompanionPolicy(store: MemoryStore(), transport: transport, scheduler: FakeScheduler(), clock: FakeClock())

    var tooMany: [String: String] = [:]
    for i in 0...WatchCompanionPolicy.maxStateEntries { tooMany["k\(i)"] = "v" }
    check(performSync(policy, .updateState(revision: 1, entries: tooMany)).status == .failed, ">32 state entries rejected")
    check(performSync(policy, .updateState(revision: 0, entries: [:])).status == .failed, "revision 0 rejected")
    check(performSync(policy, .updateState(revision: 1, entries: ["bad\nkey": "v"])).status == .failed, "control char key rejected")
    check(performSync(policy, .updateState(revision: 1, entries: ["k": "a\0b"])).status == .failed, "NUL value rejected")
    check(performSync(policy, .updateState(revision: 1, entries: ["k": String(repeating: "v", count: WatchCompanionPolicy.maxValueBytes + 1)])).status == .failed,
          ">1024B value rejected")
    check(performSync(policy, .updateState(revision: 1, entries: [String(repeating: "☃", count: 22): "v"])).status == .failed,
          ">64 UTF-8 bytes key rejected")
    check(performSync(policy, .acknowledge(messageID: "wmsg-0123456789ABCDEF0123456789abcdef")).status == .failed,
          "uppercase hex messageId rejected")
    check(performSync(policy, .acknowledge(messageID: "msg-0123456789abcdef0123456789abcdef")).status == .failed,
          "wrong prefix messageId rejected")
}

func testThreadSafetyAndConcurrentSettlement() {
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(
        store: MemoryStore(),
        transport: bridge,
        scheduler: FakeScheduler(),
        clock: FakeClock()
    )
    bridge.attach(policy: policy)

    let group = DispatchGroup()
    let bg = DispatchQueue(label: "test.watch.bg", attributes: .concurrent)

    // Race 40 background inbound deliveries with concurrent reads.
    for i in 0..<40 {
        group.enter()
        bg.async {
            _ = bridge.handleDidReceiveMessage(["topic": "bg.event", "payload": "n-\(i)"])
            group.leave()
        }
        group.enter()
        bg.async {
            _ = performSync(policy, .status)
            _ = performSync(policy, .nextMessage)
            group.leave()
        }
    }
    group.wait()
    check(policy.pendingInbox().count == WatchCompanionPolicy.maxInboxEntries,
          "concurrent inbound deliveries stay capped at 32")

    // Race replyHandler, errorHandler, and cancelActiveSend across threads -> exact single settlement.
    for _ in 0..<25 {
        let countLock = NSLock()
        var settledCount = 0
        let settled = DispatchSemaphore(value: 0)
        policy.perform(request: .sendMessage(topic: "race", payload: "go", timeoutMillis: 5000), actionCurrent: { true }) { _ in
            countLock.lock()
            settledCount += 1
            let c = settledCount
            countLock.unlock()
            if c == 1 { settled.signal() }
        }
        let reply = client.lastReplyHandler
        let fail = client.lastErrorHandler
        let raceGroup = DispatchGroup()
        raceGroup.enter()
        bg.async { reply?(["replyPayload": "ok"]); raceGroup.leave() }
        raceGroup.enter()
        bg.async { fail?(FakeSessionError.generic("boom")); raceGroup.leave() }
        raceGroup.enter()
        bg.async { policy.cancelActiveSend(); raceGroup.leave() }
        raceGroup.wait()
        _ = settled.wait(timeout: .now() + .seconds(2))
        countLock.lock()
        let finalCount = settledCount
        countLock.unlock()
        check(finalCount == 1, "concurrent reply/error/cancel must settle exactly once, got \(finalCount)")
    }
}

func runGoWireRoundTrip(payloads: [String]) -> [String] {
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: MemoryStore(), transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    // Pre-seed one inbound message for the non-empty next-message check (after an initial empty check).
    var results: [String] = []

    // 0: status
    let req0 = try! WatchRequest.parse(payloads[0])
    results.append(performSync(policy, req0).encodeResultJSON()!)

    // 1: update-state (entries + Int64.max or positive revision)
    let req1 = try! WatchRequest.parse(payloads[1])
    results.append(performSync(policy, req1).encodeResultJSON()!)

    // 2: update-state (empty entries, unreachable)
    client.isReachable = false
    let req2 = try! WatchRequest.parse(payloads[2])
    results.append(performSync(policy, req2).encodeResultJSON()!)
    client.isReachable = true

    // 3: send-message (with reply payload)
    let req3 = try! WatchRequest.parse(payloads[3])
    var send3Out: WatchOutcome?
    policy.perform(request: req3, actionCurrent: { true }) { send3Out = $0 }
    client.lastReplyHandler?(["replyPayload": #"{"ok":true}"#])
    results.append(send3Out!.encodeResultJSON()!)

    // 4: send-message (empty reply)
    let req4 = try! WatchRequest.parse(payloads[4])
    var send4Out: WatchOutcome?
    policy.perform(request: req4, actionCurrent: { true }) { send4Out = $0 }
    client.lastReplyHandler?([:])
    results.append(send4Out!.encodeResultJSON()!)

    // 5: next-message (empty)
    let req5 = try! WatchRequest.parse(payloads[5])
    results.append(performSync(policy, req5).encodeResultJSON()!)

    // 6: next-message (present)
    let seededID = bridge.handleDidReceiveMessage(["topic": "workout.lap", "payload": #"{"lap":2}"#])!
    let req6 = try! WatchRequest.parse(payloads[6])
    results.append(performSync(policy, req6).encodeResultJSON()!)

    // 7: acknowledge (using Go-supplied acknowledge payload, plus acking seededID)
    let req7 = try! WatchRequest.parse(payloads[7])
    results.append(performSync(policy, req7).encodeResultJSON()!)

    // Verify seededID acknowledge works too.
    let seededAck = performSync(policy, .acknowledge(messageID: seededID))
    check(seededAck.status == .completed && seededAck.pendingMessages == 0, "seeded message acknowledged cleanly")

    return results
}

// MARK: - Entry Point

let args = Array(CommandLine.arguments.dropFirst())
check(args.count >= 9, "expected tempDir plus 8 Go wire payloads")
let tempDir = URL(fileURLWithPath: args[0], isDirectory: true)
let wirePayloads = Array(args.dropFirst())

testUnsupportedHardware()
testActivationAndHonestStatus()
testMonotonicStatePersistenceAndApplicationContext(tempDir: tempDir)
testSendMessageLifecycleTimeoutAndErrorMapping()
testDelegateLifecycleWatchSwitchAndCancellation()
testInboundDeliveryDeduplicationAndInboxCap(tempDir: tempDir)
testStrictRequestParsingAndBounds()
testThreadSafetyAndConcurrentSettlement()

let replies = runGoWireRoundTrip(payloads: wirePayloads)
let encoded = try! JSONEncoder().encode(replies)
print(String(decoding: encoded, as: UTF8.self))
