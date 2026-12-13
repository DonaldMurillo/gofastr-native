import Foundation

/// Pure-Foundation watch companion policy and WatchConnectivity session bridge
/// for gofastr.watch/v1.
///
/// Enforces monotonic state revisions, bounded 32-entry FIFO inbox storage with
/// deduplication, strict request parsing and UTF-8 byte/token limits, honest
/// reachability/delivery reporting, single-settlement guards, and WCSession
/// lifecycle handling without UIKit or WatchConnectivity imports so it executes
/// directly under both macOS Swift and Linux Swift.

// MARK: - Store, Transport, Scheduler, Clock Seams

protocol WatchCompanionStore: AnyObject {
    func read(_ key: String) -> String?
    func write(_ key: String, value: String) -> Bool
}

protocol WatchSendHandle: AnyObject {
    func cancel()
}

protocol WatchCompanionTransport: AnyObject {
    /// Returns true when watch companion host/transport support is present. Never prompts.
    func isAvailable() -> Bool

    /// Returns honest companion pairing, installation, and reachability status. Never prompts.
    func status() -> WatchStatusSnapshot

    /// Attempts to publish a persisted state snapshot to the watch.
    /// Returns true only when the underlying transport accepts/confirms delivery.
    func publishState(revision: Int64, entries: [String: String]) -> Bool

    /// Starts a bounded foreground message send to a reachable companion.
    func sendMessage(
        messageID: String,
        topic: String,
        payload: String,
        timeoutMillis: Int,
        onReply: @escaping @Sendable (String) -> Void,
        onFailure: @escaping @Sendable (WatchTransportErrorKind) -> Void
    ) -> WatchSendHandle
}

protocol WatchScheduler: AnyObject {
    func scheduleTimeout(delayMillis: Int, action: @escaping @Sendable () -> Void) -> @Sendable () -> Void
    func post(_ action: @escaping @Sendable () -> Void)
}

protocol WatchClock: AnyObject {
    func nowMillis() -> Int64
}

enum WatchTransportErrorKind: String, Equatable, Sendable {
    case cancelled
    case denied
    case unsupported
    case failed
}

// MARK: - Value Types

struct WatchStatusSnapshot: Equatable, Sendable {
    let paired: Bool
    let companionInstalled: Bool
    let reachable: Bool

    init(paired: Bool, companionInstalled: Bool, reachable: Bool) {
        self.paired = paired
        self.companionInstalled = paired && companionInstalled
        self.reachable = paired && companionInstalled && reachable
    }
}

struct WatchStateSnapshot: Equatable, Codable, Sendable {
    let revision: Int64
    let entries: [String: String]

    init(revision: Int64, entries: [String: String]) {
        self.revision = max(0, revision)
        self.entries = entries
    }
}

struct WatchInboundMessage: Equatable, Codable, Sendable {
    let id: String
    let topic: String
    let payload: String
    let receivedAtMillis: Int64
}

enum WatchRequestError: Error, Equatable {
    case invalid(String)

    var message: String {
        switch self {
        case .invalid(let text): return text
        }
    }
}

enum WatchRequest: Equatable {
    case status
    case updateState(revision: Int64, entries: [String: String])
    case sendMessage(topic: String, payload: String, timeoutMillis: Int)
    case nextMessage
    case acknowledge(messageID: String)

    var operationName: String {
        switch self {
        case .status: return WatchCompanionPolicy.opStatus
        case .updateState: return WatchCompanionPolicy.opUpdateState
        case .sendMessage: return WatchCompanionPolicy.opSendMessage
        case .nextMessage: return WatchCompanionPolicy.opNextMessage
        case .acknowledge: return WatchCompanionPolicy.opAcknowledge
        }
    }

    static func parse(_ payload: String) throws -> WatchRequest {
        let utf8 = Array(payload.utf8)
        guard !utf8.isEmpty, utf8.count <= WatchCompanionPolicy.maxRequestBytes else {
            throw WatchRequestError.invalid("Watch request payload size is invalid.")
        }
        // Reject leading UTF-8 BOM.
        if utf8.count >= 3 && utf8[0] == 0xEF && utf8[1] == 0xBB && utf8[2] == 0xBF {
            throw WatchRequestError.invalid("Watch request payload is invalid.")
        }
        let data = Data(utf8)
        guard let rawObject = try? JSONSerialization.jsonObject(with: data, options: []),
              let dict = rawObject as? [String: Any],
              let operation = dict["operation"] as? String else {
            throw WatchRequestError.invalid("Watch request payload must be a JSON object.")
        }

        func rejectUnexpectedKeys(_ allowed: Set<String>) throws {
            for key in dict.keys where !allowed.contains(key) {
                throw WatchRequestError.invalid("Watch request contains an unsupported field.")
            }
        }

        func strictInt64(_ raw: Any?) -> Int64? {
            guard let number = raw as? NSNumber else { return nil }
            let objCType = String(cString: number.objCType)
            guard ["i", "q", "s", "l"].contains(objCType) else { return nil }
            return number.int64Value
        }

        switch operation {
        case WatchCompanionPolicy.opStatus:
            try rejectUnexpectedKeys(["operation"])
            return .status

        case WatchCompanionPolicy.opUpdateState:
            try rejectUnexpectedKeys(["operation", "revision", "entries"])
            guard let revision = strictInt64(dict["revision"]) else {
                throw WatchRequestError.invalid("Watch state revision must be an integer.")
            }
            var entries: [String: String] = [:]
            if let rawEntries = dict["entries"], !(rawEntries is NSNull) {
                guard let entriesDict = rawEntries as? [String: Any] else {
                    throw WatchRequestError.invalid("Watch state entries must be a JSON object.")
                }
                for (key, value) in entriesDict {
                    guard let stringValue = value as? String else {
                        throw WatchRequestError.invalid("Watch state entry values must be strings.")
                    }
                    entries[key] = stringValue
                }
            }
            return .updateState(revision: revision, entries: entries)

        case WatchCompanionPolicy.opSendMessage:
            try rejectUnexpectedKeys(["operation", "topic", "payload", "timeoutMillis"])
            guard let topic = dict["topic"] as? String else {
                throw WatchRequestError.invalid("Watch message topic is required.")
            }
            var body = ""
            if let rawPayload = dict["payload"], !(rawPayload is NSNull) {
                guard let stringPayload = rawPayload as? String else {
                    throw WatchRequestError.invalid("Watch message payload must be a string.")
                }
                body = stringPayload
            }
            var timeoutMillis = WatchCompanionPolicy.defaultTimeoutMillis
            if let rawTimeout = dict["timeoutMillis"] {
                guard !(rawTimeout is NSNull),
                      let parsedTimeout = strictInt64(rawTimeout),
                      parsedTimeout >= 1,
                      parsedTimeout <= Int64(WatchCompanionPolicy.maxTimeoutMillis) else {
                    throw WatchRequestError.invalid("Watch timeoutMillis must be between 1 and 10000.")
                }
                timeoutMillis = Int(parsedTimeout)
            }
            return .sendMessage(topic: topic, payload: body, timeoutMillis: timeoutMillis)

        case WatchCompanionPolicy.opNextMessage:
            try rejectUnexpectedKeys(["operation"])
            return .nextMessage

        case WatchCompanionPolicy.opAcknowledge:
            try rejectUnexpectedKeys(["operation", "messageId"])
            guard let messageID = dict["messageId"] as? String else {
                throw WatchRequestError.invalid("Watch acknowledge requires a messageId.")
            }
            return .acknowledge(messageID: messageID)

        default:
            throw WatchRequestError.invalid("Unsupported watch companion operation.")
        }
    }
}

enum WatchOutcomeStatus: String, Equatable, Sendable {
    case completed
    case cancelled
    case denied
    case unsupported
    case failed
}

struct WatchOutcome: Equatable, Sendable {
    let status: WatchOutcomeStatus
    let message: String
    let operation: String

    let paired: Bool
    let companionInstalled: Bool
    let reachable: Bool
    let stateRevision: Int64
    let pendingMessages: Int

    let acceptedRevision: Int64
    let delivered: Bool

    let messageID: String
    let replyPayload: String

    let hasMessage: Bool
    let inboundMessage: WatchInboundMessage?

    static func error(_ status: WatchOutcomeStatus, _ message: String) -> WatchOutcome {
        WatchOutcome(
            status: status, message: message, operation: "",
            paired: false, companionInstalled: false, reachable: false, stateRevision: 0, pendingMessages: 0,
            acceptedRevision: 0, delivered: false,
            messageID: "", replyPayload: "",
            hasMessage: false, inboundMessage: nil
        )
    }

    static func statusResult(
        paired: Bool,
        companionInstalled: Bool,
        reachable: Bool,
        stateRevision: Int64,
        pendingMessages: Int
    ) -> WatchOutcome {
        WatchOutcome(
            status: .completed, message: "", operation: WatchCompanionPolicy.opStatus,
            paired: paired,
            companionInstalled: paired && companionInstalled,
            reachable: paired && companionInstalled && reachable,
            stateRevision: max(0, stateRevision),
            pendingMessages: pendingMessages,
            acceptedRevision: 0, delivered: false,
            messageID: "", replyPayload: "",
            hasMessage: false, inboundMessage: nil
        )
    }

    static func updateStateResult(acceptedRevision: Int64, delivered: Bool) -> WatchOutcome {
        WatchOutcome(
            status: .completed, message: "", operation: WatchCompanionPolicy.opUpdateState,
            paired: false, companionInstalled: false, reachable: false, stateRevision: 0, pendingMessages: 0,
            acceptedRevision: acceptedRevision, delivered: delivered,
            messageID: "", replyPayload: "",
            hasMessage: false, inboundMessage: nil
        )
    }

    static func sendMessageResult(messageID: String, replyPayload: String) -> WatchOutcome {
        WatchOutcome(
            status: .completed, message: "", operation: WatchCompanionPolicy.opSendMessage,
            paired: false, companionInstalled: false, reachable: false, stateRevision: 0, pendingMessages: 0,
            acceptedRevision: 0, delivered: false,
            messageID: messageID, replyPayload: replyPayload,
            hasMessage: false, inboundMessage: nil
        )
    }

    static func nextMessageResult(_ inboundMessage: WatchInboundMessage?) -> WatchOutcome {
        WatchOutcome(
            status: .completed, message: "", operation: WatchCompanionPolicy.opNextMessage,
            paired: false, companionInstalled: false, reachable: false, stateRevision: 0, pendingMessages: 0,
            acceptedRevision: 0, delivered: false,
            messageID: "", replyPayload: "",
            hasMessage: inboundMessage != nil, inboundMessage: inboundMessage
        )
    }

    static func acknowledgeResult(messageID: String, pendingMessages: Int) -> WatchOutcome {
        WatchOutcome(
            status: .completed, message: "", operation: WatchCompanionPolicy.opAcknowledge,
            paired: false, companionInstalled: false, reachable: false, stateRevision: 0, pendingMessages: pendingMessages,
            acceptedRevision: 0, delivered: false,
            messageID: messageID, replyPayload: "",
            hasMessage: false, inboundMessage: nil
        )
    }

    /// Encodes the completed result body matching extension/watch Go wire schema.
    func encodeResultJSON() -> String? {
        guard status == .completed else { return nil }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        let data: Data?
        switch operation {
        case WatchCompanionPolicy.opStatus:
            struct Body: Encodable {
                let paired: Bool
                let companionInstalled: Bool
                let reachable: Bool
                let stateRevision: Int64
                let pendingMessages: Int
            }
            data = try? encoder.encode(Body(
                paired: paired,
                companionInstalled: companionInstalled,
                reachable: reachable,
                stateRevision: stateRevision,
                pendingMessages: pendingMessages
            ))
        case WatchCompanionPolicy.opUpdateState:
            struct Body: Encodable {
                let acceptedRevision: Int64
                let delivered: Bool
            }
            data = try? encoder.encode(Body(
                acceptedRevision: acceptedRevision,
                delivered: delivered
            ))
        case WatchCompanionPolicy.opSendMessage:
            struct Body: Encodable {
                let messageId: String
                let replyPayload: String?
            }
            data = try? encoder.encode(Body(
                messageId: messageID,
                replyPayload: replyPayload.isEmpty ? nil : replyPayload
            ))
        case WatchCompanionPolicy.opNextMessage:
            struct Body: Encodable {
                let hasMessage: Bool
                let message: WatchInboundMessage?
            }
            data = try? encoder.encode(Body(
                hasMessage: hasMessage,
                message: hasMessage ? inboundMessage : nil
            ))
        case WatchCompanionPolicy.opAcknowledge:
            struct Body: Encodable {
                let messageId: String
                let pendingMessages: Int
            }
            data = try? encoder.encode(Body(
                messageId: messageID,
                pendingMessages: pendingMessages
            ))
        default:
            return nil
        }
        guard let encoded = data, encoded.count <= WatchCompanionPolicy.maxServiceResultBytes else {
            return nil
        }
        return String(decoding: encoded, as: UTF8.self)
    }
}

// MARK: - Default Clock, Scheduler, and App-Private File Store

final class WatchSystemClock: WatchClock, @unchecked Sendable {
    func nowMillis() -> Int64 {
        Int64((Date().timeIntervalSince1970 * 1000.0).rounded(.towardZero))
    }
}

final class WatchDispatchScheduler: WatchScheduler, @unchecked Sendable {
    private let queue: DispatchQueue

    init(queue: DispatchQueue = .main) {
        self.queue = queue
    }

    func scheduleTimeout(delayMillis: Int, action: @escaping @Sendable () -> Void) -> @Sendable () -> Void {
        let item = DispatchWorkItem(block: action)
        queue.asyncAfter(deadline: .now() + .milliseconds(max(1, delayMillis)), execute: item)
        return { item.cancel() }
    }

    func post(_ action: @escaping @Sendable () -> Void) {
        queue.async(execute: action)
    }
}

final class WatchFileStore: WatchCompanionStore, @unchecked Sendable {
    private let directory: URL
    private let lock = NSLock()

    init(directory: URL) {
        self.directory = directory
    }

    static func defaultApplicationSupportDirectory() -> URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? FileManager.default.temporaryDirectory
        return base.appendingPathComponent("gofastr-watch", isDirectory: true)
    }

    private func fileURL(for key: String) -> URL? {
        guard key.utf8.allSatisfy({
            (0x30...0x39).contains($0) || (0x41...0x5A).contains($0) ||
            (0x61...0x7A).contains($0) || $0 == 0x5F || $0 == 0x2D
        }), !key.isEmpty else {
            return nil
        }
        return directory.appendingPathComponent(key + ".json", isDirectory: false)
    }

    func read(_ key: String) -> String? {
        lock.lock()
        defer { lock.unlock() }
        guard let url = fileURL(for: key),
              let data = try? Data(contentsOf: url),
              let text = String(data: data, encoding: .utf8) else {
            return nil
        }
        return text
    }

    func write(_ key: String, value: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        guard let url = fileURL(for: key) else { return false }
        do {
            try FileManager.default.createDirectory(
                at: directory,
                withIntermediateDirectories: true,
                attributes: [.posixPermissions: 0o700]
            )
            try Data(value.utf8).write(to: url, options: [.atomic])
            try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
            return true
        } catch {
            return false
        }
    }
}

// MARK: - Core WatchCompanionPolicy

final class WatchCompanionPolicy: @unchecked Sendable {
    static let capability = "gofastr.watch/v1"

    static let opStatus = "status"
    static let opUpdateState = "update-state"
    static let opSendMessage = "send-message"
    static let opNextMessage = "next-message"
    static let opAcknowledge = "acknowledge"

    static let operations = [opStatus, opUpdateState, opSendMessage, opNextMessage, opAcknowledge]

    static let maxStateEntries = 32
    static let maxRequestBytes = 8192
    static let maxServiceResultBytes = 64 * 1024
    static let maxKeyBytes = 64
    static let maxValueBytes = 1024
    static let maxMessageTopicBytes = 64
    static let maxReplyBytes = 8192
    static let maxInboxPayloadBytes = 8192
    static let maxInboxEntries = 32
    static let maxTimeoutMillis = 10000
    static let defaultTimeoutMillis = 5000
    static let maxDedupeEntries = 64

    static let keyState = "watch_state"
    static let keyInbox = "watch_inbox"
    static let keyDedupe = "watch_dedupe"

    private struct DedupeEntry: Codable, Equatable {
        let key: String
        let messageID: String
    }

    private final class InFlightSend: @unchecked Sendable {
        let messageID: String
        let callback: @Sendable (WatchOutcome) -> Void
        private let lock = NSLock()
        private weak var policy: WatchCompanionPolicy?
        private var settled = false
        private var cancelled = false
        private var handle: WatchSendHandle?
        private var cancelTimeout: (@Sendable () -> Void)?

        init(policy: WatchCompanionPolicy, messageID: String, callback: @escaping @Sendable (WatchOutcome) -> Void) {
            self.policy = policy
            self.messageID = messageID
            self.callback = callback
        }

        var isSettled: Bool {
            lock.lock()
            defer { lock.unlock() }
            return settled
        }

        func attachHandle(_ sendHandle: WatchSendHandle) {
            var cancelNow = false
            lock.lock()
            if cancelled || settled {
                cancelNow = true
            } else {
                handle = sendHandle
            }
            lock.unlock()
            if cancelNow {
                sendHandle.cancel()
            }
        }

        func attachTimeout(_ timeoutCanceller: @escaping @Sendable () -> Void) {
            var cancelNow = false
            lock.lock()
            if settled {
                cancelNow = true
            } else {
                cancelTimeout = timeoutCanceller
            }
            lock.unlock()
            if cancelNow {
                timeoutCanceller()
            }
        }

        func settle(_ outcome: WatchOutcome, cancelTransport: Bool) {
            let timeoutCanceller: (@Sendable () -> Void)?
            let sendHandle: WatchSendHandle?
            lock.lock()
            guard !settled else {
                lock.unlock()
                return
            }
            settled = true
            if cancelTransport {
                cancelled = true
            }
            timeoutCanceller = cancelTimeout
            cancelTimeout = nil
            sendHandle = handle
            handle = nil
            lock.unlock()

            policy?.clearActiveSend(self)
            timeoutCanceller?()
            if cancelTransport {
                sendHandle?.cancel()
            }
            callback(outcome)
        }
    }

    private let store: WatchCompanionStore
    private let transport: WatchCompanionTransport?
    private let scheduler: WatchScheduler
    private let clock: WatchClock
    private let lock = NSLock()
    private var activeSend: InFlightSend?
    private var disposed = false

    init(
        store: WatchCompanionStore,
        transport: WatchCompanionTransport?,
        scheduler: WatchScheduler = WatchDispatchScheduler(),
        clock: WatchClock = WatchSystemClock()
    ) {
        self.store = store
        self.transport = transport
        self.scheduler = scheduler
        self.clock = clock
    }

    // MARK: Validation Helpers

    static func validMessageID(_ id: String) -> Bool {
        let bytes = Array(id.utf8)
        guard bytes.count == 37,
              bytes[0] == 0x77, bytes[1] == 0x6D, bytes[2] == 0x73, bytes[3] == 0x67, bytes[4] == 0x2D else {
            return false
        }
        for byte in bytes[5...] {
            let isDigit = (0x30...0x39).contains(byte)
            let isLowerHex = (0x61...0x66).contains(byte)
            if !isDigit && !isLowerHex {
                return false
            }
        }
        return true
    }

    static func validToken(_ value: String, maxBytes: Int) -> Bool {
        guard !value.isEmpty, value.utf8.count <= maxBytes else {
            return false
        }
        return value.unicodeScalars.allSatisfy { $0.properties.generalCategory != .control }
    }

    static func validBoundedString(_ value: String, maxBytes: Int) -> Bool {
        guard value.utf8.count <= maxBytes else {
            return false
        }
        return !value.utf8.contains(0)
    }

    static func generateMessageID() -> String {
        var rng = SystemRandomNumberGenerator()
        let hi = rng.next()
        let lo = rng.next()
        return "wmsg-" + hex64(hi) + hex64(lo)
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

    // MARK: Capabilities & Inspection

    var isAvailable: Bool {
        transport?.isAvailable() ?? false
    }

    var capabilityStatus: String {
        isAvailable ? "available" : "unavailable"
    }

    func currentState() -> WatchStateSnapshot {
        lock.lock()
        defer { lock.unlock() }
        return loadStateLocked()
    }

    func pendingInbox() -> [WatchInboundMessage] {
        lock.lock()
        defer { lock.unlock() }
        return loadInboxLocked()
    }

    // MARK: Inbound Inbox Enqueue (Bounded 32-Entry FIFO + Optional Deduplication)

    @discardableResult
    func enqueueInbound(
        topic: String,
        payload: String,
        receivedAtMillis: Int64? = nil,
        dedupeKey: String? = nil
    ) -> String? {
        guard Self.validToken(topic, maxBytes: Self.maxMessageTopicBytes),
              Self.validBoundedString(payload, maxBytes: Self.maxInboxPayloadBytes) else {
            return nil
        }
        let timestamp = (receivedAtMillis ?? 0) > 0 ? (receivedAtMillis ?? 0) : clock.nowMillis()
        guard timestamp > 0 else { return nil }

        let normalizedDedupe: String?
        if let key = dedupeKey, !key.isEmpty {
            guard Self.validToken(key, maxBytes: 128) else { return nil }
            normalizedDedupe = key
        } else {
            normalizedDedupe = nil
        }

        lock.lock()
        defer { lock.unlock() }

        var dedupe = loadDedupeLocked()
        if let key = normalizedDedupe, let existing = dedupe.first(where: { $0.key == key }) {
            return existing.messageID
        }

        var inbox = loadInboxLocked()
        let id = generateUniqueMessageIDLocked(existing: inbox)
        while inbox.count >= Self.maxInboxEntries {
            inbox.removeFirst()
        }
        inbox.append(WatchInboundMessage(id: id, topic: topic, payload: payload, receivedAtMillis: timestamp))
        guard saveInboxLocked(inbox) else {
            return nil
        }

        if let key = normalizedDedupe {
            dedupe.append(DedupeEntry(key: key, messageID: id))
            while dedupe.count > Self.maxDedupeEntries {
                dedupe.removeFirst()
            }
            _ = saveDedupeLocked(dedupe)
        }
        return id
    }

    // MARK: Perform & Lifecycle

    func perform(
        request: WatchRequest,
        actionCurrent: @escaping () -> Bool,
        callback: @escaping @Sendable (WatchOutcome) -> Void
    ) {
        lock.lock()
        let isDisposed = disposed
        lock.unlock()
        if isDisposed {
            callback(.error(.cancelled, "Watch companion service was disposed."))
            return
        }
        guard isAvailable else {
            callback(.error(.unsupported, "Watch companion support is unavailable."))
            return
        }

        switch request {
        case .status:
            callback(handleStatus())
        case let .updateState(revision, entries):
            callback(handleUpdateState(revision: revision, entries: entries))
        case let .sendMessage(topic, payload, timeoutMillis):
            handleSendMessage(
                topic: topic,
                payload: payload,
                timeoutMillis: timeoutMillis,
                actionCurrent: actionCurrent,
                callback: callback
            )
        case .nextMessage:
            callback(handleNextMessage())
        case let .acknowledge(messageID):
            callback(handleAcknowledge(messageID: messageID))
        }
    }

    func cancelActiveSend(reason: String = "Watch message was cancelled.") {
        lock.lock()
        let pending = activeSend
        lock.unlock()
        pending?.settle(.error(.cancelled, reason), cancelTransport: true)
    }

    func onPause() {
        cancelActiveSend(reason: "Watch message cancelled when the app paused.")
    }

    func onSessionInterrupted() {
        lock.lock()
        let pending = activeSend
        lock.unlock()
        pending?.settle(.error(.failed, "Watch session became inactive."), cancelTransport: true)
    }

    func dispose() {
        lock.lock()
        disposed = true
        let pending = activeSend
        lock.unlock()
        pending?.settle(.error(.cancelled, "Watch companion service was disposed."), cancelTransport: true)
    }

    // MARK: Operation Handlers

    private func handleStatus() -> WatchOutcome {
        let snapshot = safeStatus()
        lock.lock()
        let revision = loadStateLocked().revision
        let pending = loadInboxLocked().count
        lock.unlock()
        return .statusResult(
            paired: snapshot.paired,
            companionInstalled: snapshot.companionInstalled,
            reachable: snapshot.reachable,
            stateRevision: revision,
            pendingMessages: pending
        )
    }

    private func handleUpdateState(revision: Int64, entries: [String: String]) -> WatchOutcome {
        guard revision >= 1 else {
            return .error(.failed, "Watch state revision must be at least 1.")
        }
        guard entries.count <= Self.maxStateEntries else {
            return .error(.failed, "Watch state exceeds the maximum entry count.")
        }
        for (key, value) in entries {
            guard Self.validToken(key, maxBytes: Self.maxKeyBytes) else {
                return .error(.failed, "Watch state key is invalid.")
            }
            guard Self.validBoundedString(value, maxBytes: Self.maxValueBytes) else {
                return .error(.failed, "Watch state value is invalid or too large.")
            }
        }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        guard let entriesData = try? encoder.encode(entries),
              entriesData.count <= Self.maxRequestBytes else {
            return .error(.failed, "Watch state snapshot exceeds the request size limit.")
        }

        lock.lock()
        let existing = loadStateLocked()
        guard revision > existing.revision else {
            lock.unlock()
            return .error(.failed, "Watch state revision must advance past the accepted revision.")
        }
        let nextState = WatchStateSnapshot(revision: revision, entries: entries)
        guard saveStateLocked(nextState) else {
            lock.unlock()
            return .error(.failed, "Watch state snapshot could not be persisted.")
        }
        lock.unlock()

        let snapshot = safeStatus()
        var delivered = false
        if snapshot.paired && snapshot.companionInstalled, let transport {
            let published = transport.publishState(revision: revision, entries: entries)
            delivered = snapshot.reachable && published
        }
        return .updateStateResult(acceptedRevision: revision, delivered: delivered)
    }

    private func handleSendMessage(
        topic: String,
        payload: String,
        timeoutMillis: Int,
        actionCurrent: @escaping () -> Bool,
        callback: @escaping @Sendable (WatchOutcome) -> Void
    ) {
        guard actionCurrent() else {
            callback(Self.inactiveAction())
            return
        }
        guard Self.validToken(topic, maxBytes: Self.maxMessageTopicBytes) else {
            callback(.error(.failed, "Watch message topic is invalid."))
            return
        }
        guard Self.validBoundedString(payload, maxBytes: Self.maxRequestBytes) else {
            callback(.error(.failed, "Watch message payload is invalid or exceeds the request size limit."))
            return
        }
        let effectiveTimeout = timeoutMillis == 0 ? Self.defaultTimeoutMillis : timeoutMillis
        guard (1...Self.maxTimeoutMillis).contains(effectiveTimeout) else {
            callback(.error(.failed, "Watch message timeout must be between 1 and 10000 ms."))
            return
        }
        let snapshot = safeStatus()
        guard snapshot.paired && snapshot.companionInstalled && snapshot.reachable else {
            callback(.error(.failed, "Watch companion is not reachable."))
            return
        }
        guard actionCurrent() else {
            callback(Self.inactiveAction())
            return
        }
        guard let transport else {
            callback(.error(.unsupported, "Watch companion support is unavailable."))
            return
        }

        let messageID = Self.generateMessageID()
        let flight = InFlightSend(policy: self, messageID: messageID, callback: callback)
        lock.lock()
        if disposed {
            lock.unlock()
            callback(.error(.cancelled, "Watch companion service was disposed."))
            return
        }
        if activeSend != nil {
            lock.unlock()
            callback(.error(.failed, "Another watch message is already in progress."))
            return
        }
        activeSend = flight
        lock.unlock()

        let cancelTimeout = scheduler.scheduleTimeout(delayMillis: effectiveTimeout) {
            flight.settle(.error(.failed, "Watch message timed out."), cancelTransport: true)
        }
        flight.attachTimeout(cancelTimeout)

        if flight.isSettled || !actionCurrent() {
            flight.settle(Self.inactiveAction(), cancelTransport: true)
            return
        }

        let handle = transport.sendMessage(
            messageID: messageID,
            topic: topic,
            payload: payload,
            timeoutMillis: effectiveTimeout,
            onReply: { [weak self] replyPayload in
                self?.scheduler.post {
                    guard Self.validBoundedString(replyPayload, maxBytes: Self.maxReplyBytes) else {
                        flight.settle(.error(.failed, "Watch reply exceeded the 8 KiB message limit."), cancelTransport: false)
                        return
                    }
                    flight.settle(.sendMessageResult(messageID: messageID, replyPayload: replyPayload), cancelTransport: false)
                }
            },
            onFailure: { [weak self] errorKind in
                self?.scheduler.post {
                    flight.settle(Self.transportFailure(errorKind), cancelTransport: false)
                }
            }
        )
        flight.attachHandle(handle)
    }

    private func handleNextMessage() -> WatchOutcome {
        lock.lock()
        let first = loadInboxLocked().first
        lock.unlock()
        return .nextMessageResult(first)
    }

    private func handleAcknowledge(messageID: String) -> WatchOutcome {
        guard Self.validMessageID(messageID) else {
            return .error(.failed, "Watch acknowledge requires a valid messageId.")
        }
        lock.lock()
        let inbox = loadInboxLocked()
        let kept = inbox.filter { $0.id != messageID }
        let removed = kept.count != inbox.count
        if removed && !saveInboxLocked(kept) {
            lock.unlock()
            return .error(.failed, "Watch inbox update could not be persisted.")
        }
        lock.unlock()
        return .acknowledgeResult(messageID: messageID, pendingMessages: kept.count)
    }

    // MARK: Helpers

    private func clearActiveSend(_ flight: InFlightSend) {
        lock.lock()
        if activeSend === flight {
            activeSend = nil
        }
        lock.unlock()
    }

    private func safeStatus() -> WatchStatusSnapshot {
        transport?.status() ?? WatchStatusSnapshot(paired: false, companionInstalled: false, reachable: false)
    }

    private static func inactiveAction() -> WatchOutcome {
        .error(.cancelled, "Send watch messages from the foreground screen that started the action.")
    }

    private static func transportFailure(_ kind: WatchTransportErrorKind) -> WatchOutcome {
        switch kind {
        case .cancelled: return .error(.cancelled, "Watch message was cancelled.")
        case .denied: return .error(.denied, "Watch message was denied.")
        case .unsupported: return .error(.unsupported, "Watch messaging is unsupported.")
        case .failed: return .error(.failed, "Watch message could not be sent.")
        }
    }

    private func generateUniqueMessageIDLocked(existing: [WatchInboundMessage]) -> String {
        let existingIDs = Set(existing.map(\.id))
        for _ in 0..<16 {
            let candidate = Self.generateMessageID()
            if !existingIDs.contains(candidate) {
                return candidate
            }
        }
        return Self.generateMessageID()
    }

    private func loadStateLocked() -> WatchStateSnapshot {
        guard let raw = store.read(Self.keyState), !raw.isEmpty,
              let decoded = try? JSONDecoder().decode(WatchStateSnapshot.self, from: Data(raw.utf8)),
              decoded.revision >= 0 else {
            return WatchStateSnapshot(revision: 0, entries: [:])
        }
        return decoded
    }

    private func saveStateLocked(_ state: WatchStateSnapshot) -> Bool {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        guard let data = try? encoder.encode(state) else { return false }
        return store.write(Self.keyState, value: String(decoding: data, as: UTF8.self))
    }

    private func loadInboxLocked() -> [WatchInboundMessage] {
        guard let raw = store.read(Self.keyInbox), !raw.isEmpty,
              let decoded = try? JSONDecoder().decode([WatchInboundMessage].self, from: Data(raw.utf8)) else {
            return []
        }
        let valid = decoded.filter { item in
            Self.validMessageID(item.id) &&
            Self.validToken(item.topic, maxBytes: Self.maxMessageTopicBytes) &&
            Self.validBoundedString(item.payload, maxBytes: Self.maxInboxPayloadBytes) &&
            item.receivedAtMillis > 0
        }
        if valid.count > Self.maxInboxEntries {
            return Array(valid.suffix(Self.maxInboxEntries))
        }
        return valid
    }

    private func saveInboxLocked(_ inbox: [WatchInboundMessage]) -> Bool {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        guard let data = try? encoder.encode(inbox) else { return false }
        return store.write(Self.keyInbox, value: String(decoding: data, as: UTF8.self))
    }

    private func loadDedupeLocked() -> [DedupeEntry] {
        guard let raw = store.read(Self.keyDedupe), !raw.isEmpty,
              let decoded = try? JSONDecoder().decode([DedupeEntry].self, from: Data(raw.utf8)) else {
            return []
        }
        let valid = decoded.filter { Self.validToken($0.key, maxBytes: 128) && Self.validMessageID($0.messageID) }
        if valid.count > Self.maxDedupeEntries {
            return Array(valid.suffix(Self.maxDedupeEntries))
        }
        return valid
    }

    private func saveDedupeLocked(_ entries: [DedupeEntry]) -> Bool {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys]
        guard let data = try? encoder.encode(entries) else { return false }
        return store.write(Self.keyDedupe, value: String(decoding: data, as: UTF8.self))
    }
}

// MARK: - Injectable WatchConnectivity Session Seam & Bridge

enum WatchSessionActivationState: Int, Equatable, Sendable {
    case notActivated = 0
    case inactive = 1
    case activated = 2
}

struct WatchSessionSnapshot: Equatable, Sendable {
    let activationState: WatchSessionActivationState
    let isPaired: Bool
    let isWatchAppInstalled: Bool
    let isReachable: Bool

    var statusSnapshot: WatchStatusSnapshot {
        guard activationState == .activated else {
            return WatchStatusSnapshot(paired: false, companionInstalled: false, reachable: false)
        }
        return WatchStatusSnapshot(
            paired: isPaired,
            companionInstalled: isPaired && isWatchAppInstalled,
            reachable: isPaired && isWatchAppInstalled && isReachable
        )
    }
}

protocol WatchSessionClient: AnyObject {
    var isSupported: Bool { get }
    var snapshot: WatchSessionSnapshot { get }
    func activate()
    func updateApplicationContext(_ context: [String: Any]) throws
    func sendMessage(
        _ message: [String: Any],
        replyHandler: (([String: Any]) -> Void)?,
        errorHandler: ((Error) -> Void)?
    )
    func transferUserInfo(_ userInfo: [String: Any])
}

/// Bridges a WatchSessionClient (real WCSession on iOS or a fake in tests) to
/// WatchCompanionPolicy, handling activation, watch switching, reply/error
/// mapping, and inbound message/context/userInfo delivery into the app-private inbox.
final class WatchSessionBridge: WatchCompanionTransport, @unchecked Sendable {
    static let kindKey = "gofastr.watch.v1.kind"
    static let kindState = "state"
    static let kindMessage = "message"

    private final class CancellableSendHandle: WatchSendHandle, @unchecked Sendable {
        private let lock = NSLock()
        private var cancelled = false

        var isCancelled: Bool {
            lock.lock()
            defer { lock.unlock() }
            return cancelled
        }

        func cancel() {
            lock.lock()
            cancelled = true
            lock.unlock()
        }
    }

    private let client: WatchSessionClient
    private let mapError: @Sendable (Error) -> WatchTransportErrorKind
    private let lock = NSLock()
    private weak var policy: WatchCompanionPolicy?
    private var activationRequested = false
    private var lastActivationState: WatchSessionActivationState = .notActivated

    init(
        client: WatchSessionClient,
        mapError: @escaping @Sendable (Error) -> WatchTransportErrorKind = { _ in .failed }
    ) {
        self.client = client
        self.mapError = mapError
    }

    func attach(policy: WatchCompanionPolicy) {
        lock.lock()
        self.policy = policy
        lock.unlock()
    }

    func ensureActivated() {
        guard client.isSupported else { return }
        var shouldActivate = false
        lock.lock()
        if !activationRequested {
            activationRequested = true
            shouldActivate = true
        }
        lock.unlock()
        if shouldActivate {
            client.activate()
        }
    }

    // MARK: WatchCompanionTransport

    func isAvailable() -> Bool {
        guard client.isSupported else { return false }
        ensureActivated()
        return true
    }

    func status() -> WatchStatusSnapshot {
        guard client.isSupported else {
            return WatchStatusSnapshot(paired: false, companionInstalled: false, reachable: false)
        }
        ensureActivated()
        return client.snapshot.statusSnapshot
    }

    func publishState(revision: Int64, entries: [String: String]) -> Bool {
        guard client.isSupported else { return false }
        ensureActivated()
        let snap = client.snapshot
        guard snap.activationState == .activated, snap.isPaired, snap.isWatchAppInstalled else {
            return false
        }
        let context: [String: Any] = [
            Self.kindKey: Self.kindState,
            "revision": NSNumber(value: revision),
            "entries": entries
        ]
        do {
            try client.updateApplicationContext(context)
            return true
        } catch {
            return false
        }
    }

    func sendMessage(
        messageID: String,
        topic: String,
        payload: String,
        timeoutMillis: Int,
        onReply: @escaping @Sendable (String) -> Void,
        onFailure: @escaping @Sendable (WatchTransportErrorKind) -> Void
    ) -> WatchSendHandle {
        let handle = CancellableSendHandle()
        guard client.isSupported else {
            onFailure(.unsupported)
            return handle
        }
        ensureActivated()
        let wire: [String: Any] = [
            Self.kindKey: Self.kindMessage,
            "messageId": messageID,
            "topic": topic,
            "payload": payload
        ]
        let errorMapper = self.mapError
        client.sendMessage(
            wire,
            replyHandler: { reply in
                guard !handle.isCancelled else { return }
                guard let parsed = Self.extractReplyPayload(from: reply) else {
                    onFailure(.failed)
                    return
                }
                onReply(parsed)
            },
            errorHandler: { error in
                guard !handle.isCancelled else { return }
                onFailure(errorMapper(error))
            }
        )
        return handle
    }

    // MARK: WCSessionDelegate Event Handlers

    func handleActivationDidComplete(state: WatchSessionActivationState, error: Error?) {
        lock.lock()
        lastActivationState = state
        let currentPolicy = policy
        lock.unlock()
        if error != nil || state != .activated {
            currentPolicy?.onSessionInterrupted()
        }
    }

    func handleSessionDidBecomeInactive() {
        lock.lock()
        lastActivationState = .inactive
        let currentPolicy = policy
        lock.unlock()
        currentPolicy?.onSessionInterrupted()
    }

    func handleSessionDidDeactivate() {
        lock.lock()
        lastActivationState = .notActivated
        activationRequested = true
        let currentPolicy = policy
        lock.unlock()
        currentPolicy?.onSessionInterrupted()
        if client.isSupported {
            client.activate()
        }
    }

    func handleReachabilityDidChange() {
        // Live reachability is queried directly from client.snapshot on demand;
        // in-flight sends settle via replyHandler, errorHandler, timeout, or cancel.
    }

    @discardableResult
    func handleDidReceiveMessage(_ message: [String: Any]) -> String? {
        enqueueInboundDictionary(message, defaultDedupePrefix: nil)
    }

    func handleDidReceiveMessage(
        _ message: [String: Any],
        replyHandler: ([String: Any]) -> Void
    ) {
        if let id = enqueueInboundDictionary(message, defaultDedupePrefix: nil) {
            replyHandler(["accepted": true, "messageId": id])
        } else {
            replyHandler(["accepted": false])
        }
    }

    @discardableResult
    func handleDidReceiveUserInfo(_ userInfo: [String: Any]) -> String? {
        enqueueInboundDictionary(userInfo, defaultDedupePrefix: "userinfo:")
    }

    @discardableResult
    func handleDidReceiveApplicationContext(_ context: [String: Any]) -> String? {
        enqueueInboundDictionary(context, defaultDedupePrefix: "ctx:")
    }

    var observedActivationState: WatchSessionActivationState {
        lock.lock()
        defer { lock.unlock() }
        return lastActivationState
    }

    // MARK: Wire Extraction Helpers

    static func extractReplyPayload(from reply: [String: Any]) -> String? {
        if let raw = reply["replyPayload"] {
            return raw as? String
        }
        if let raw = reply["payload"] {
            return raw as? String
        }
        return ""
    }

    private func enqueueInboundDictionary(
        _ dict: [String: Any],
        defaultDedupePrefix: String?
    ) -> String? {
        guard let topic = dict["topic"] as? String else { return nil }
        let payload: String
        if let rawPayload = dict["payload"] {
            guard let stringPayload = rawPayload as? String else { return nil }
            payload = stringPayload
        } else {
            payload = ""
        }
        var dedupeKey: String?
        if let explicit = dict["dedupeKey"] as? String, !explicit.isEmpty {
            dedupeKey = explicit
        } else if let senderID = dict["messageId"] as? String, !senderID.isEmpty {
            dedupeKey = senderID
        } else if let prefix = defaultDedupePrefix, let rev = dict["revision"] as? NSNumber {
            let objCType = String(cString: rev.objCType)
            if ["i", "q", "s", "l"].contains(objCType) {
                dedupeKey = prefix + String(rev.int64Value)
            }
        }
        lock.lock()
        let currentPolicy = policy
        lock.unlock()
        return currentPolicy?.enqueueInbound(topic: topic, payload: payload, dedupeKey: dedupeKey)
    }
}
