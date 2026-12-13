import Foundation

// Pure-Foundation executable test suite for WatchCompanionPolicy.swift and
// WatchSessionBridge (compatible with both macOS Swift and Linux Swift).

// MARK: - Test Doubles

final class MemoryStore: WatchCompanionStore, @unchecked Sendable {
    private let lock = NSLock()
    private var data: [String: String] = [:]
    var failReads = false
    var failWrites = false
    var onWrite: ((String, String) -> Void)?

    func read(_ key: String) throws -> String? {
        lock.lock()
        defer { lock.unlock() }
        if failReads {
            throw WatchStoreError.unreadable
        }
        return data[key]
    }

    func write(_ key: String, value: String) -> Bool {
        let hook: ((String, String) -> Void)?
        lock.lock()
        if failWrites {
            lock.unlock()
            return false
        }
        data[key] = value
        hook = onWrite
        lock.unlock()
        hook?(key, value)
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
    var delegateAttached = false
    var isDetached = false
    var contextUpdates: [[String: Any]] = []
    var throwOnContextUpdate = false
    var sentMessages: [[String: Any]] = []
    var transferredUserInfo: [[String: Any]] = []
    var lastReplyHandler: (([String: Any]) -> Void)?
    var lastErrorHandler: ((Error) -> Void)?
    var onStatusRead: (() -> Void)?
    var onUpdateApplicationContext: (([String: Any]) -> Void)?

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
        guard !isDetached else {
            lock.unlock()
            return
        }
        delegateAttached = true
        activateCalls += 1
        lock.unlock()
    }

    func detach() {
        lock.lock()
        isDetached = true
        delegateAttached = false
        lock.unlock()
    }

    func updateApplicationContext(_ context: [String: Any]) throws {
        lock.lock()
        let hook = onUpdateApplicationContext
        let shouldThrow = throwOnContextUpdate
        lock.unlock()

        hook?(context)

        lock.lock()
        defer { lock.unlock() }
        if shouldThrow {
            throw FakeSessionError.contextFailed
        }
        contextUpdates.append(context)
    }

    func contextUpdateSnapshots() -> [[String: Any]] {
        lock.lock()
        defer { lock.unlock() }
        return contextUpdates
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

func testSlashHeavyUpdateState() {
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: MemoryStore(), transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    var entries: [String: String] = [:]
    for i in 0..<7 {
        entries["p\(i)"] = String(repeating: "/", count: 987)
    }
    entries["p7"] = String(repeating: "/", count: 991)

    let outcome = performSync(policy, .updateState(revision: 1, entries: entries))
    check(outcome.status == .completed && outcome.acceptedRevision == 1 && outcome.delivered,
          "slash-heavy <=8192B update-state must not be rejected due to JSON slash escaping")
    check(policy.currentState().entries["p7"] == entries["p7"], "slash-heavy state entries persisted verbatim")

    let replyOutcome = WatchOutcome.sendMessageResult(
        messageID: "wmsg-0123456789abcdef0123456789abcdef",
        replyPayload: "https://example.com/a/b/c"
    )
    let encodedReply = replyOutcome.encodeResultJSON() ?? ""
    check(!encodedReply.contains(#"\/"#), "encodeResultJSON must not escape forward slashes")
}

func testActivationFailureAllowsRetry() {
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .notActivated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: MemoryStore(), transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    let first = performSync(policy, .status)
    check(first.status == .completed && !first.paired && client.activateCalls == 1,
          "initial status triggers first activate call")

    // Transient activation error resets activationRequested so subsequent operations retry.
    bridge.handleActivationDidComplete(state: .notActivated, error: FakeSessionError.generic("transient"))
    check(bridge.observedActivationState == .notActivated, "observed activation state records notActivated")

    let second = performSync(policy, .status)
    check(second.status == .completed && client.activateCalls == 2,
          "subsequent operation after failed activation must retry activate()")

    // Non-activated completion without error also allows retry.
    bridge.handleActivationDidComplete(state: .notActivated, error: nil)
    let third = performSync(policy, .status)
    check(third.status == .completed && client.activateCalls == 3,
          "subsequent operation after .notActivated completion must retry activate()")

    // Activation now succeeds; subsequent operations complete without extra activate() calls.
    client.activationState = .activated
    bridge.handleActivationDidComplete(state: .activated, error: nil)
    let ready = performSync(policy, .status)
    check(ready.status == .completed && ready.paired && ready.companionInstalled && ready.reachable,
          "retried activation completes and reports live watch status")
    check(client.activateCalls == 3, "activated session does not redundantly re-call activate()")
}

func testPendingStateFlushOnActivationAndWatchStateChange() {
    // (a) Pre-activation update-state(revision: 1) flushes automatically on handleActivationDidComplete(.activated).
    let client1 = FakeSessionClient()
    client1.isSupported = true
    client1.activationState = .notActivated
    client1.isPaired = false
    client1.isWatchAppInstalled = false
    client1.isReachable = false

    let bridge1 = WatchSessionBridge(client: client1)
    let policy1 = WatchCompanionPolicy(store: MemoryStore(), transport: bridge1, scheduler: FakeScheduler(), clock: FakeClock())
    bridge1.attach(policy: policy1)

    let preAct = performSync(policy1, .updateState(revision: 1, entries: ["phase": "warmup"]))
    check(preAct.status == .completed && preAct.acceptedRevision == 1 && !preAct.delivered,
          "pre-activation update-state persists locally with delivered=false")
    check(client1.contextUpdates.isEmpty, "pre-activation update does not call updateApplicationContext before activation")

    client1.activationState = .activated
    client1.isPaired = true
    client1.isWatchAppInstalled = true
    client1.isReachable = false
    bridge1.handleActivationDidComplete(state: .activated, error: nil)

    check(client1.contextUpdates.count == 1,
          "handleActivationDidComplete(.activated) must flush pending pre-activation snapshot")
    check((client1.contextUpdates[0]["revision"] as? NSNumber)?.int64Value == 1,
          "flushed snapshot carries revision 1")
    check((client1.contextUpdates[0]["entries"] as? [String: String])?["phase"] == "warmup",
          "flushed snapshot carries persisted entries")

    // Repeated state/reachability notifications do not redundantly republish already-published revision 1.
    bridge1.handleWatchStateDidChange()
    bridge1.handleReachabilityDidChange()
    check(client1.contextUpdates.count == 1, "already-published snapshot is not redundantly republished")

    // (b) Watch becoming paired and installed via sessionWatchStateDidChange flushes pending snapshot.
    let client2 = FakeSessionClient()
    client2.isSupported = true
    client2.activationState = .activated
    client2.isPaired = false
    client2.isWatchAppInstalled = false
    client2.isReachable = false

    let bridge2 = WatchSessionBridge(client: client2)
    let policy2 = WatchCompanionPolicy(store: MemoryStore(), transport: bridge2, scheduler: FakeScheduler(), clock: FakeClock())
    bridge2.attach(policy: policy2)

    let unpairedUpd = performSync(policy2, .updateState(revision: 1, entries: ["mode": "trail"]))
    check(unpairedUpd.status == .completed && unpairedUpd.acceptedRevision == 1 && !unpairedUpd.delivered,
          "unpaired update-state persists locally with delivered=false")
    check(client2.contextUpdates.isEmpty, "unpaired watch does not publish context")

    client2.isPaired = true
    client2.isWatchAppInstalled = false
    bridge2.handleWatchStateDidChange()
    check(client2.contextUpdates.isEmpty, "paired but uninstalled watch still waits to publish")

    client2.isWatchAppInstalled = true
    bridge2.handleWatchStateDidChange()
    check(client2.contextUpdates.count == 1,
          "sessionWatchStateDidChange must flush pending snapshot when watch becomes paired+installed")
    check((client2.contextUpdates[0]["revision"] as? NSNumber)?.int64Value == 1,
          "watch-state flush carries revision 1")

    // (c) Transient updateApplicationContext failure retries on handleReachabilityDidChange.
    client2.throwOnContextUpdate = true
    let transientUpd = performSync(policy2, .updateState(revision: 2, entries: ["mode": "race"]))
    check(transientUpd.status == .completed && transientUpd.acceptedRevision == 2 && !transientUpd.delivered,
          "transient publish failure persists revision 2 with delivered=false")
    check(client2.contextUpdates.count == 1, "failed publish does not record update")

    client2.throwOnContextUpdate = false
    client2.isReachable = true
    bridge2.handleReachabilityDidChange()
    check(client2.contextUpdates.count == 2, "handleReachabilityDidChange retries unpublished snapshot after transient failure")
    check((client2.contextUpdates[1]["revision"] as? NSNumber)?.int64Value == 2,
          "retried snapshot carries revision 2")

    // No duplicate publish once revision 2 succeeded.
    bridge2.handleReachabilityDidChange()
    check(client2.contextUpdates.count == 2, "successful retry stops further republishing for same revision")

    // (d) Watch switch (sessionDidDeactivate -> re-activation) flushes latest snapshot to the new watch.
    bridge2.handleSessionDidDeactivate()
    client2.activationState = .activated
    bridge2.handleActivationDidComplete(state: .activated, error: nil)
    check(client2.contextUpdates.count == 3, "watch switch re-activation flushes latest persisted snapshot")
    check((client2.contextUpdates[2]["revision"] as? NSNumber)?.int64Value == 2,
          "watch switch flush carries latest revision 2")
}

func testDetachBlocksLateSessionDidDeactivate() {
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: MemoryStore(), transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    _ = performSync(policy, .status)
    check(client.activateCalls == 1 && client.delegateAttached, "initial activation attaches delegate")

    // Detach tears down both bridge and client permanently.
    bridge.detach()
    policy.dispose()
    check(client.isDetached && !client.delegateAttached, "detach marks client detached and clears delegate")

    // Late sessionDidDeactivate callback must be a no-op and never re-activate or re-attach.
    bridge.handleSessionDidDeactivate()
    check(client.activateCalls == 1 && !client.delegateAttached,
          "late sessionDidDeactivate after detach must not call activate() or re-attach delegate")

    // Even a direct activate() racing after detach must be a permanent no-op.
    client.activate()
    check(client.activateCalls == 1 && !client.delegateAttached,
          "detached client activate() must remain a permanent no-op")

    // Other late callbacks after detach are also no-ops.
    bridge.handleActivationDidComplete(state: .activated, error: nil)
    bridge.handleWatchStateDidChange()
    bridge.handleReachabilityDidChange()
    check(bridge.handleDidReceiveMessage(["topic": "late", "payload": "x"]) == nil,
          "detached bridge must ignore late inbound messages")
    check(client.activateCalls == 1 && !client.delegateAttached,
          "late delegate callbacks must not reactivate detached client")
}

func testFileStoreBackupExclusionAndFailClosedCorruption(tempDir: URL) {
    let storeDir = tempDir.appendingPathComponent("fail-closed-store", isDirectory: true)
    let fileStore = WatchFileStore(directory: storeDir)
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: fileStore, transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    // Persist revision 10 and one inbound message.
    let upd10 = performSync(policy, .updateState(revision: 10, entries: ["workout": "tempo"]))
    check(upd10.status == .completed && upd10.acceptedRevision == 10, "persisted revision 10")
    let msgID = policy.enqueueInbound(topic: "workout.lap", payload: #"{"lap":1}"#)
    check(msgID != nil && WatchCompanionPolicy.validMessageID(msgID!), "persisted inbound message")

    let stateFile = storeDir.appendingPathComponent(WatchCompanionPolicy.keyState + ".json")
    let inboxFile = storeDir.appendingPathComponent(WatchCompanionPolicy.keyInbox + ".json")
    check(FileManager.default.fileExists(atPath: stateFile.path), "state file created")
    check(FileManager.default.fileExists(atPath: inboxFile.path), "inbox file created")

    #if os(iOS) || os(macOS)
    let dirExcluded = (try? storeDir.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup) ?? false
    let stateExcluded = (try? stateFile.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup) ?? false
    let inboxExcluded = (try? inboxFile.resourceValues(forKeys: [.isExcludedFromBackupKey]).isExcludedFromBackup) ?? false
    check(dirExcluded, "store directory must have isExcludedFromBackup == true")
    check(stateExcluded, "freshly created state file must have isExcludedFromBackup == true")
    check(inboxExcluded, "freshly created inbox file must have isExcludedFromBackup == true")
    #endif

    // Corrupt watch_state.json -> update-state(revision: 1) and status MUST fail closed without regressing!
    let originalStateBytes = try! Data(contentsOf: stateFile)
    let corruptState = "{corrupt-state-json"
    try! Data(corruptState.utf8).write(to: stateFile, options: [.atomic])

    let regressAttempt = performSync(policy, .updateState(revision: 1, entries: ["workout": "regressed"]))
    check(regressAttempt.status == .failed,
          "corrupt state file must fail closed on update-state(revision: 1) instead of regressing")
    let advanceAttempt = performSync(policy, .updateState(revision: 11, entries: [:]))
    check(advanceAttempt.status == .failed,
          "corrupt state file must fail closed on update-state(revision: 11)")
    let corruptStatus = performSync(policy, .status)
    check(corruptStatus.status == .failed, "corrupt state file must fail closed on status")
    let stillCorrupt = try! String(contentsOf: stateFile, encoding: .utf8)
    check(stillCorrupt == corruptState, "failed update-state must not overwrite corrupt state file")

    // Truncated 0-byte state file must also fail closed (never treated as missing file / revision 0).
    try! Data().write(to: stateFile, options: [.atomic])
    let emptyFileAttempt = performSync(policy, .updateState(revision: 1, entries: [:]))
    check(emptyFileAttempt.status == .failed, "truncated empty state file must fail closed")

    // Restore valid revision 10 and verify monotonic enforcement resumes.
    try! originalStateBytes.write(to: stateFile, options: [.atomic])
    let restoredStatus = performSync(policy, .status)
    check(restoredStatus.status == .completed && restoredStatus.stateRevision == 10,
          "restored state file reports revision 10")
    check(performSync(policy, .updateState(revision: 1, entries: [:])).status == .failed,
          "revision 1 still rejected against revision 10")

    // Corrupt watch_inbox.json -> next-message, acknowledge, status, and enqueueInbound MUST fail closed!
    let corruptInbox = "[corrupt-inbox"
    try! Data(corruptInbox.utf8).write(to: inboxFile, options: [.atomic])
    check(performSync(policy, .nextMessage).status == .failed,
          "corrupt inbox file must fail closed on next-message")
    check(performSync(policy, .acknowledge(messageID: msgID!)).status == .failed,
          "corrupt inbox file must fail closed on acknowledge")
    check(performSync(policy, .status).status == .failed,
          "corrupt inbox file must fail closed on status")
    check(policy.enqueueInbound(topic: "ping", payload: "") == nil,
          "corrupt inbox file must fail closed on enqueueInbound")
    let inboxAfter = try! String(contentsOf: inboxFile, encoding: .utf8)
    check(inboxAfter == corruptInbox, "failed inbox operations must not overwrite corrupt inbox file")

    // Store read I/O error fails closed without resetting revision 10.
    let ioStore = MemoryStore()
    let ioPolicy = WatchCompanionPolicy(store: ioStore, transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    check(performSync(ioPolicy, .updateState(revision: 10, entries: ["k": "v"])).status == .completed,
          "seed revision 10 in memory store")
    ioStore.failReads = true
    check(performSync(ioPolicy, .updateState(revision: 1, entries: [:])).status == .failed,
          "unreadable store must fail closed on update-state(revision: 1)")
    check(performSync(ioPolicy, .status).status == .failed,
          "unreadable store must fail closed on status")
    check(performSync(ioPolicy, .nextMessage).status == .failed,
          "unreadable store must fail closed on next-message")
    check(performSync(ioPolicy, .acknowledge(messageID: msgID!)).status == .failed,
          "unreadable store must fail closed on acknowledge")
    ioStore.failReads = false
    check(performSync(ioPolicy, .status).stateRevision == 10,
          "revision 10 preserved after transient read I/O failure")

    // Bounded file read: oversized file (> maxStoreBytes) fails closed with WatchStoreError.tooLarge.
    let boundedDir = tempDir.appendingPathComponent("bounded-store", isDirectory: true)
    let boundedLimit = 256
    let boundedStore = WatchFileStore(directory: boundedDir, maxStoreBytes: boundedLimit)
    let boundedPolicy = WatchCompanionPolicy(store: boundedStore, transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    check(performSync(boundedPolicy, .updateState(revision: 7, entries: ["mode": "run"])).status == .completed,
          "seed revision 7 in bounded store")

    // Exact bound write + read succeeds; over-bound write is rejected.
    let exactPayload = String(repeating: "x", count: boundedLimit)
    check(boundedStore.write("exact_bound", value: exactPayload), "write at exact maxStoreBytes succeeds")
    let exactRead = try? boundedStore.read("exact_bound")
    check(exactRead == exactPayload, "read at exact maxStoreBytes succeeds")
    check(!boundedStore.write("over_bound", value: String(repeating: "x", count: boundedLimit + 1)),
          "write exceeding maxStoreBytes fails")

    // Oversized state file on disk throws WatchStoreError.tooLarge and fails closed in policy.
    let boundedStateFile = boundedDir.appendingPathComponent(WatchCompanionPolicy.keyState + ".json")
    let oversizedBytes = Data(repeating: 0x20, count: boundedLimit + 1)
    try! oversizedBytes.write(to: boundedStateFile, options: [.atomic])
    var readError: WatchStoreError?
    do {
        _ = try boundedStore.read(WatchCompanionPolicy.keyState)
    } catch let error as WatchStoreError {
        readError = error
    } catch {
        check(false, "unexpected error type for oversized file: \(error)")
    }
    check(readError == .tooLarge, "oversized file read must throw WatchStoreError.tooLarge")
    check(performSync(boundedPolicy, .status).status == .failed,
          "oversized state file must fail closed on status")
    check(performSync(boundedPolicy, .updateState(revision: 1, entries: [:])).status == .failed,
          "oversized state file must fail closed on update-state(revision: 1)")
    check((try! Data(contentsOf: boundedStateFile)).count == boundedLimit + 1,
          "failed update-state must not overwrite oversized state file")
}

func testConcurrentPublishSerialization() {
    let store = MemoryStore()
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .notActivated
    client.isPaired = false
    client.isWatchAppInstalled = false
    client.isReachable = false

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: store, transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    // Seed revision 1 while session is not yet activated.
    let upd1 = performSync(policy, .updateState(revision: 1, entries: ["v": "old"]))
    check(upd1.status == .completed && upd1.acceptedRevision == 1 && !upd1.delivered,
          "pre-activation revision 1 persisted with delivered=false")
    check(client.contextUpdateSnapshots().isEmpty, "no publish before activation")

    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let rev1Entered = DispatchSemaphore(value: 0)
    let releaseRev1 = DispatchSemaphore(value: 0)
    let rev2Persisted = DispatchSemaphore(value: 0)
    let flushDone = DispatchSemaphore(value: 0)
    let upd2Done = DispatchSemaphore(value: 0)
    let hookLock = NSLock()
    var rev1BlockedOnce = false
    var upd2Outcome: WatchOutcome?

    client.onUpdateApplicationContext = { context in
        guard (context["revision"] as? NSNumber)?.int64Value == 1 else { return }
        var shouldBlock = false
        hookLock.lock()
        if !rev1BlockedOnce {
            rev1BlockedOnce = true
            shouldBlock = true
        }
        hookLock.unlock()
        if shouldBlock {
            rev1Entered.signal()
            let waited = releaseRev1.wait(timeout: .now() + .seconds(5))
            check(waited == .success, "rev1 release semaphore must not time out")
        }
    }

    store.onWrite = { key, value in
        if key == WatchCompanionPolicy.keyState && value.contains(#""revision":2"#) {
            rev2Persisted.signal()
        }
    }

    let bg = DispatchQueue(label: "test.watch.publish.serialize", attributes: .concurrent)

    // Start background flush of revision 1; block inside updateApplicationContext(rev: 1).
    bg.async {
        bridge.handleActivationDidComplete(state: .activated, error: nil)
        flushDone.signal()
    }
    check(rev1Entered.wait(timeout: .now() + .seconds(5)) == .success,
          "background flush must enter updateApplicationContext(revision: 1)")

    // Concurrently issue update-state(revision: 2) while rev 1 publish is blocked.
    bg.async {
        let outcome = performSync(policy, .updateState(revision: 2, entries: ["v": "new"]))
        hookLock.lock()
        upd2Outcome = outcome
        hookLock.unlock()
        upd2Done.signal()
    }

    // Persistence must proceed immediately (lock is not held during publishState).
    check(rev2Persisted.wait(timeout: .now() + .seconds(5)) == .success,
          "update-state(revision: 2) must persist without waiting on publishState")

    // Publication of rev 2 must stay serialized behind the in-flight rev 1 publish.
    check(upd2Done.wait(timeout: .now() + .milliseconds(30)) == .timedOut,
          "update-state(revision: 2) must wait for publishLock while rev 1 publish is in flight")

    // Release rev 1 publish and wait for both operations to settle.
    releaseRev1.signal()
    check(flushDone.wait(timeout: .now() + .seconds(5)) == .success, "flush must complete")
    check(upd2Done.wait(timeout: .now() + .seconds(5)) == .success, "update-state(revision: 2) must complete")

    client.onUpdateApplicationContext = nil
    store.onWrite = nil

    hookLock.lock()
    let settledUpd2 = upd2Outcome
    hookLock.unlock()
    check(settledUpd2?.status == .completed && settledUpd2?.acceptedRevision == 2 && settledUpd2?.delivered == true,
          "concurrent update-state(revision: 2) must complete with delivered=true")

    let updates = client.contextUpdateSnapshots()
    let revisions = updates.compactMap { ($0["revision"] as? NSNumber)?.int64Value }
    check(revisions == [1, 2],
          "updateApplicationContext must serialize rev 1 before rev 2 (never stale 1 after 2), got \(revisions)")
    check((updates.last?["entries"] as? [String: String])?["v"] == "new",
          "final published watch context must carry revision 2 entries")

    // Subsequent delegate callbacks do not redundantly republish revision 2.
    bridge.handleReachabilityDidChange()
    bridge.handleWatchStateDidChange()
    check(client.contextUpdateSnapshots().count == 2,
          "already-published revision 2 must not be redundantly republished")
}

func testDeactivationDuringInFlightPublishFencesEpoch() {
    let client = FakeSessionClient()
    client.isSupported = true
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true

    let bridge = WatchSessionBridge(client: client)
    let policy = WatchCompanionPolicy(store: MemoryStore(), transport: bridge, scheduler: FakeScheduler(), clock: FakeClock())
    bridge.attach(policy: policy)

    let upd1 = performSync(policy, .updateState(revision: 1, entries: ["v": "one"]))
    check(upd1.status == .completed && upd1.acceptedRevision == 1 && upd1.delivered,
          "initial revision 1 published")
    check(client.contextUpdateSnapshots().count == 1, "one context update after revision 1")

    let rev2Entered = DispatchSemaphore(value: 0)
    let releaseRev2 = DispatchSemaphore(value: 0)
    let upd2Done = DispatchSemaphore(value: 0)
    let hookLock = NSLock()
    var rev2BlockedOnce = false
    var upd2Outcome: WatchOutcome?

    client.onUpdateApplicationContext = { context in
        guard (context["revision"] as? NSNumber)?.int64Value == 2 else { return }
        var shouldBlock = false
        hookLock.lock()
        if !rev2BlockedOnce {
            rev2BlockedOnce = true
            shouldBlock = true
        }
        hookLock.unlock()
        if shouldBlock {
            rev2Entered.signal()
            let waited = releaseRev2.wait(timeout: .now() + .seconds(5))
            check(waited == .success, "rev2 release semaphore must not time out")
        }
    }

    let bg = DispatchQueue(label: "test.watch.publish.epoch", attributes: .concurrent)
    bg.async {
        let outcome = performSync(policy, .updateState(revision: 2, entries: ["v": "two"]))
        hookLock.lock()
        upd2Outcome = outcome
        hookLock.unlock()
        upd2Done.signal()
    }

    // Wait until publishState(revision: 2) is in flight inside updateApplicationContext.
    check(rev2Entered.wait(timeout: .now() + .seconds(5)) == .success,
          "update-state(revision: 2) must enter updateApplicationContext")

    // Fire handleSessionDidDeactivate() mid-publish (simulating watch switch).
    // Must not block on publishLock because onSessionDeactivated() only touches lock.
    client.activationState = .notActivated
    bridge.handleSessionDidDeactivate()

    // Release the in-flight publishState(revision: 2) for the old watch.
    releaseRev2.signal()
    check(upd2Done.wait(timeout: .now() + .seconds(5)) == .success,
          "in-flight update-state(revision: 2) must finish after release")

    client.onUpdateApplicationContext = nil

    hookLock.lock()
    let settledUpd2 = upd2Outcome
    hookLock.unlock()
    check(settledUpd2?.status == .completed && settledUpd2?.acceptedRevision == 2 && settledUpd2?.delivered == false,
          "mid-publish deactivation must persist revision 2 honestly with delivered=false")
    check(client.contextUpdateSnapshots().count == 2,
          "old watch publish recorded before post-switch activation")

    // Post-switch activation on the new watch must still flush revision 2 (not suppressed by stale publish!).
    client.activationState = .activated
    client.isPaired = true
    client.isWatchAppInstalled = true
    client.isReachable = true
    bridge.handleActivationDidComplete(state: .activated, error: nil)

    let updates = client.contextUpdateSnapshots()
    check(updates.count == 3,
          "post-switch handleActivationDidComplete(.activated) must flush revision 2 to the new watch, got \(updates.count) updates")
    check((updates[2]["revision"] as? NSNumber)?.int64Value == 2,
          "post-switch flush must publish revision 2")
    check((updates[2]["entries"] as? [String: String])?["v"] == "two",
          "post-switch flush must publish revision 2 entries")

    // Once flushed in the new epoch, repeated callbacks do not duplicate.
    bridge.handleReachabilityDidChange()
    check(client.contextUpdateSnapshots().count == 3,
          "new-epoch revision 2 is not redundantly republished")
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

    // 1: update-state (entries with special chars)
    let req1 = try! WatchRequest.parse(payloads[1])
    results.append(performSync(policy, req1).encodeResultJSON()!)

    // 2: update-state (slash-heavy ~8017B Go payload)
    let req2 = try! WatchRequest.parse(payloads[2])
    let res2 = performSync(policy, req2)
    check(res2.status == .completed && res2.acceptedRevision == 6 && res2.delivered,
          "slash-heavy Go update-state payload must succeed in handleUpdateState")
    results.append(res2.encodeResultJSON()!)

    // 3: update-state (Int64.max, empty entries, unreachable)
    client.isReachable = false
    let req3 = try! WatchRequest.parse(payloads[3])
    results.append(performSync(policy, req3).encodeResultJSON()!)
    client.isReachable = true

    // 4: send-message (with reply payload)
    let req4 = try! WatchRequest.parse(payloads[4])
    var send4Out: WatchOutcome?
    policy.perform(request: req4, actionCurrent: { true }) { send4Out = $0 }
    client.lastReplyHandler?(["replyPayload": #"{"ok":true}"#])
    results.append(send4Out!.encodeResultJSON()!)

    // 5: send-message (empty reply)
    let req5 = try! WatchRequest.parse(payloads[5])
    var send5Out: WatchOutcome?
    policy.perform(request: req5, actionCurrent: { true }) { send5Out = $0 }
    client.lastReplyHandler?([:])
    results.append(send5Out!.encodeResultJSON()!)

    // 6: next-message (empty)
    let req6 = try! WatchRequest.parse(payloads[6])
    results.append(performSync(policy, req6).encodeResultJSON()!)

    // 7: next-message (present)
    let seededID = bridge.handleDidReceiveMessage(["topic": "workout.lap", "payload": #"{"lap":2}"#])!
    let req7 = try! WatchRequest.parse(payloads[7])
    results.append(performSync(policy, req7).encodeResultJSON()!)

    // 8: acknowledge (using Go-supplied acknowledge payload, plus acking seededID)
    let req8 = try! WatchRequest.parse(payloads[8])
    results.append(performSync(policy, req8).encodeResultJSON()!)

    // Verify seededID acknowledge works too.
    let seededAck = performSync(policy, .acknowledge(messageID: seededID))
    check(seededAck.status == .completed && seededAck.pendingMessages == 0, "seeded message acknowledged cleanly")

    return results
}

// MARK: - Entry Point

let args = Array(CommandLine.arguments.dropFirst())
check(args.count >= 10, "expected tempDir plus 9 Go wire payloads")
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
testSlashHeavyUpdateState()
testActivationFailureAllowsRetry()
testPendingStateFlushOnActivationAndWatchStateChange()
testDetachBlocksLateSessionDidDeactivate()
testFileStoreBackupExclusionAndFailClosedCorruption(tempDir: tempDir)
testConcurrentPublishSerialization()
testDeactivationDuringInFlightPublishFencesEpoch()

let replies = runGoWireRoundTrip(payloads: wirePayloads)
let encoded = try! JSONEncoder().encode(replies)
print(String(decoding: encoded, as: UTF8.self))
