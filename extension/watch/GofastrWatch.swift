import Foundation

#if canImport(UIKit) && canImport(WatchConnectivity)
import UIKit
import WatchConnectivity

/// Maps Apple WatchConnectivity errors to fixed WatchCompanionPolicy error kinds
/// so raw system error descriptions never cross the Go bridge.
func mapWatchConnectivityError(_ error: Error) -> WatchTransportErrorKind {
    let nsError = error as NSError
    if nsError.domain == WCErrorDomain, let code = WCError.Code(rawValue: nsError.code) {
        switch code {
        case .sessionNotSupported:
            return .unsupported
        default:
            return .failed
        }
    }
    return .failed
}

/// Concrete WatchSessionClient wrapping WCSession.default.
/// Never accesses WCSession.default when WCSession.isSupported() is false.
private final class RealWatchSessionClient: NSObject, WCSessionDelegate, WatchSessionClient, @unchecked Sendable {
    private let lock = NSLock()
    private weak var bridge: WatchSessionBridge?
    private var delegateAttached = false
    private var detached = false

    func attach(bridge: WatchSessionBridge) {
        lock.lock()
        if !detached {
            self.bridge = bridge
        }
        lock.unlock()
    }

    var isSupported: Bool {
        WCSession.isSupported()
    }

    var snapshot: WatchSessionSnapshot {
        guard WCSession.isSupported() else {
            return WatchSessionSnapshot(
                activationState: .notActivated,
                isPaired: false,
                isWatchAppInstalled: false,
                isReachable: false
            )
        }
        let session = WCSession.default
        let state = Self.mapActivationState(session.activationState)
        guard state == .activated else {
            return WatchSessionSnapshot(
                activationState: state,
                isPaired: false,
                isWatchAppInstalled: false,
                isReachable: false
            )
        }
        return WatchSessionSnapshot(
            activationState: state,
            isPaired: session.isPaired,
            isWatchAppInstalled: session.isWatchAppInstalled,
            isReachable: session.isReachable
        )
    }

    func activate() {
        guard WCSession.isSupported() else { return }
        let session = WCSession.default
        lock.lock()
        guard !detached else {
            lock.unlock()
            return
        }
        if !delegateAttached {
            session.delegate = self
            delegateAttached = true
        }
        lock.unlock()
        session.activate()
    }

    func detach() {
        lock.lock()
        detached = true
        let wasAttached = delegateAttached
        delegateAttached = false
        bridge = nil
        if wasAttached && WCSession.isSupported() {
            let session = WCSession.default
            if session.delegate === self {
                session.delegate = nil
            }
        }
        lock.unlock()
    }

    func updateApplicationContext(_ context: [String: Any]) throws {
        guard !isDetached else {
            throw NSError(domain: WCErrorDomain, code: WCError.sessionNotActivated.rawValue)
        }
        guard WCSession.isSupported() else {
            throw NSError(domain: WCErrorDomain, code: WCError.sessionNotSupported.rawValue)
        }
        try WCSession.default.updateApplicationContext(context)
    }

    func sendMessage(
        _ message: [String: Any],
        replyHandler: (([String: Any]) -> Void)?,
        errorHandler: ((Error) -> Void)?
    ) {
        guard !isDetached else {
            errorHandler?(NSError(domain: WCErrorDomain, code: WCError.sessionNotActivated.rawValue))
            return
        }
        guard WCSession.isSupported() else {
            errorHandler?(NSError(domain: WCErrorDomain, code: WCError.sessionNotSupported.rawValue))
            return
        }
        WCSession.default.sendMessage(message, replyHandler: replyHandler, errorHandler: errorHandler)
    }

    func transferUserInfo(_ userInfo: [String: Any]) {
        guard !isDetached, WCSession.isSupported() else { return }
        _ = WCSession.default.transferUserInfo(userInfo)
    }

    // MARK: WCSessionDelegate

    func session(
        _ session: WCSession,
        activationDidCompleteWith activationState: WCSessionActivationState,
        error: Error?
    ) {
        currentBridge()?.handleActivationDidComplete(
            state: Self.mapActivationState(activationState),
            error: error
        )
    }

    func sessionDidBecomeInactive(_ session: WCSession) {
        currentBridge()?.handleSessionDidBecomeInactive()
    }

    func sessionDidDeactivate(_ session: WCSession) {
        currentBridge()?.handleSessionDidDeactivate()
    }

    func sessionWatchStateDidChange(_ session: WCSession) {
        currentBridge()?.handleWatchStateDidChange()
    }

    func sessionReachabilityDidChange(_ session: WCSession) {
        currentBridge()?.handleReachabilityDidChange()
    }

    func session(_ session: WCSession, didReceiveMessage message: [String: Any]) {
        _ = currentBridge()?.handleDidReceiveMessage(message)
    }

    func session(
        _ session: WCSession,
        didReceiveMessage message: [String: Any],
        replyHandler: @escaping ([String: Any]) -> Void
    ) {
        if let bridge = currentBridge() {
            bridge.handleDidReceiveMessage(message, replyHandler: replyHandler)
        } else {
            replyHandler(["accepted": false])
        }
    }

    func session(_ session: WCSession, didReceiveApplicationContext applicationContext: [String: Any]) {
        _ = currentBridge()?.handleDidReceiveApplicationContext(applicationContext)
    }

    func session(_ session: WCSession, didReceiveUserInfo userInfo: [String: Any] = [:]) {
        _ = currentBridge()?.handleDidReceiveUserInfo(userInfo)
    }

    private var isDetached: Bool {
        lock.lock()
        defer { lock.unlock() }
        return detached
    }

    private func currentBridge() -> WatchSessionBridge? {
        lock.lock()
        defer { lock.unlock() }
        guard !detached else { return nil }
        return bridge
    }

    private static func mapActivationState(_ state: WCSessionActivationState) -> WatchSessionActivationState {
        switch state {
        case .notActivated: return .notActivated
        case .inactive: return .inactive
        case .activated: return .activated
        @unknown default: return .notActivated
        }
    }
}

/// Native iOS UIKit WatchConnectivity service extension for gofastr.watch/v1 (adapter API 2).
enum GofastrWatch: MobileServiceExtensionFactory {
    static let name = "gofastr.watch/v1"

    private final class State: @unchecked Sendable {
        let lock = NSLock()
        let store = WatchFileStore(directory: WatchFileStore.defaultApplicationSupportDirectory())
        let scheduler = WatchDispatchScheduler(queue: .main)
        let clock = WatchSystemClock()
        var customTransport: WatchCompanionTransport?
        var sessionClient: RealWatchSessionClient?
        var sessionBridge: WatchSessionBridge?
        var policy: WatchCompanionPolicy?
        var observers: [NSObjectProtocol] = []

        func ensurePolicy() -> WatchCompanionPolicy {
            lock.lock()
            if let existing = policy {
                lock.unlock()
                return existing
            }
            let transport: WatchCompanionTransport
            if let custom = customTransport {
                transport = custom
            } else {
                let client = RealWatchSessionClient()
                let bridge = WatchSessionBridge(client: client, mapError: mapWatchConnectivityError)
                client.attach(bridge: bridge)
                sessionClient = client
                sessionBridge = bridge
                transport = bridge
            }
            let created = WatchCompanionPolicy(
                store: store,
                transport: transport,
                scheduler: scheduler,
                clock: clock
            )
            if customTransport == nil {
                sessionBridge?.attach(policy: created)
            }
            policy = created
            registerObserversLocked()
            lock.unlock()
            return created
        }

        func installTransport(_ transport: WatchCompanionTransport?) {
            let oldPolicy: WatchCompanionPolicy?
            let oldBridge: WatchSessionBridge?
            let oldClient: RealWatchSessionClient?
            lock.lock()
            oldPolicy = policy
            oldBridge = sessionBridge
            oldClient = sessionClient
            policy = nil
            sessionBridge = nil
            sessionClient = nil
            customTransport = transport
            lock.unlock()
            oldBridge?.detach()
            oldPolicy?.dispose()
            oldClient?.detach()
        }

        func teardown() {
            let oldPolicy: WatchCompanionPolicy?
            let oldBridge: WatchSessionBridge?
            let oldClient: RealWatchSessionClient?
            let oldObservers: [NSObjectProtocol]
            lock.lock()
            oldPolicy = policy
            oldBridge = sessionBridge
            oldClient = sessionClient
            oldObservers = observers
            policy = nil
            sessionBridge = nil
            sessionClient = nil
            observers = []
            lock.unlock()
            for token in oldObservers {
                NotificationCenter.default.removeObserver(token)
            }
            oldBridge?.detach()
            oldPolicy?.dispose()
            oldClient?.detach()
        }

        private func registerObserversLocked() {
            guard observers.isEmpty else { return }
            let center = NotificationCenter.default
            observers.append(center.addObserver(
                forName: UIApplication.didEnterBackgroundNotification,
                object: nil,
                queue: .main
            ) { [weak self] _ in
                self?.currentPolicy()?.onPause()
            })
            observers.append(center.addObserver(
                forName: UIApplication.willResignActiveNotification,
                object: nil,
                queue: .main
            ) { [weak self] _ in
                self?.currentPolicy()?.onPause()
            })
            observers.append(center.addObserver(
                forName: UIApplication.willTerminateNotification,
                object: nil,
                queue: .main
            ) { [weak self] _ in
                self?.teardown()
            })
        }

        func cancelActiveSend() {
            currentPolicy()?.cancelActiveSend()
        }

        private func currentPolicy() -> WatchCompanionPolicy? {
            lock.lock()
            defer { lock.unlock() }
            return policy
        }
    }

    private static let shared = State()

    /// Optionally activates WCSession early during host startup when supported.
    static func activate() {
        _ = shared.ensurePolicy().isAvailable
    }

    /// Installs or clears a custom companion transport; nil restores WatchConnectivity.
    static func installTransport(_ transport: WatchCompanionTransport?) {
        shared.installTransport(transport)
    }

    /// Enqueues a watch-originated inbound message into app-private storage so
    /// Go can read it with next-message and settle it with acknowledge.
    @discardableResult
    static func deliverInboundMessage(
        topic: String,
        payload: String,
        receivedAtMillis: Int64? = nil,
        dedupeKey: String? = nil
    ) -> String? {
        shared.ensurePolicy().enqueueInbound(
            topic: topic,
            payload: payload,
            receivedAtMillis: receivedAtMillis,
            dedupeKey: dedupeKey
        )
    }

    /// Cancels any active foreground send, removes lifecycle observers, and detaches WCSession.
    static func teardown() {
        shared.teardown()
    }

    static func capabilities() -> [String: String] {
        precondition(Thread.isMainThread)
        let policy = shared.ensurePolicy()
        return [name: policy.capabilityStatus]
    }

    static func perform(
        payload: String,
        presenter: UIViewController?,
        respond: @escaping (MobileServiceExtensionResult) -> Void
    ) {
        perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)
    }

    static func perform(
        payload: String,
        presenter: UIViewController?,
        context: MobileServiceExtensionContext,
        respond: @escaping (MobileServiceExtensionResult) -> Void
    ) {
        precondition(Thread.isMainThread)
        let policy = shared.ensurePolicy()
        guard policy.isAvailable else {
            respond(.unsupported("Watch companion support is unavailable."))
            return
        }
        let request: WatchRequest
        do {
            request = try WatchRequest.parse(payload)
        } catch let error as WatchRequestError {
            respond(.failed(error.message))
            return
        } catch {
            respond(.failed("Watch request is invalid."))
            return
        }

        let actionCurrent: () -> Bool = { [weak presenter] in
            guard context.canPresent else { return false }
            guard let presenter,
                  let window = presenter.viewIfLoaded?.window,
                  window.windowScene?.activationState == .foregroundActive,
                  !presenter.isBeingDismissed,
                  !presenter.isMovingFromParent else {
                return false
            }
            return true
        }

        policy.perform(request: request, actionCurrent: actionCurrent) { outcome in
            respond(outcome.toExtensionResult())
        }
    }

    static func cancel() {
        precondition(Thread.isMainThread)
        shared.cancelActiveSend()
    }
}

private extension WatchOutcome {
    func toExtensionResult() -> MobileServiceExtensionResult {
        switch status {
        case .completed:
            guard let json = encodeResultJSON() else {
                return .failed("Watch companion result could not be encoded.")
            }
            return .completed(json)
        case .cancelled:
            return .cancelled
        case .denied:
            return .denied(message.isEmpty ? nil : message)
        case .unsupported:
            return .unsupported(message.isEmpty ? nil : message)
        case .failed:
            return .failed(message.isEmpty ? nil : message)
        }
    }
}
#endif
