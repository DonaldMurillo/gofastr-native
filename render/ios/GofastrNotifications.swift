import CryptoKit
import Foundation
import UserNotifications

enum MobileNotificationBounds {
    static let maxActions = 3
    static let maxBadgeCount = 9999
    static let maxReplyBytes = 1024
    static let maxIdentifierBytes = 128
    static let maxActionIDBytes = 64
    static let maxLabelBytes = 48
    static let maxPendingReplies = 64
    static let maxClaimedDeliveries = 128
    static let maxActiveTokens = 256

    static let prefix = "gofastr.notification."
    static let categoryPrefix = "gofastr.notification.category."
    static let actionPrefix = "gofastr.notification.action."
    static let routeKey = "gofastr.route"
    static let identifierKey = "gofastr.notification.id"
    static let tokenKey = "gofastr.notification.token"
    static let actionsKey = "gofastr.notification.actions"

    static func validToken(_ value: String, maxBytes: Int) -> Bool {
        !value.isEmpty && value.utf8.count <= maxBytes &&
            value.utf8.allSatisfy { (48...57).contains($0) || (65...90).contains($0) || (97...122).contains($0) || [46, 95, 58, 45].contains($0) }
    }

    static func validPlainText(_ value: String, maxBytes: Int) -> Bool {
        !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
            value.utf8.count <= maxBytes &&
            !value.unicodeScalars.contains(where: { $0.properties.generalCategory == .control })
    }

    static func validClaimKey(_ value: String) -> Bool {
        value.utf8.count == 32 && value.allSatisfy { "0123456789abcdef".contains($0) }
    }
}

struct MobileNotificationReplyInput: Codable, Equatable {
    let placeholder: String
    var maxBytes: Int? = nil

    var effectiveMaxBytes: Int {
        (maxBytes ?? 0) == 0 ? MobileNotificationBounds.maxReplyBytes : maxBytes!
    }

    func validate() throws {
        guard MobileNotificationBounds.validPlainText(placeholder, maxBytes: MobileNotificationBounds.maxLabelBytes) else {
            throw MobileServiceFailure.invalid
        }
        if let maxBytes {
            guard (0...MobileNotificationBounds.maxReplyBytes).contains(maxBytes) else {
                throw MobileServiceFailure.invalid
            }
        }
    }
}

struct MobileNotificationAction: Codable, Equatable {
    let id: String
    let label: String
    let route: String
    var reply: MobileNotificationReplyInput? = nil

    func validate() throws {
        guard MobileNotificationBounds.validToken(id, maxBytes: MobileNotificationBounds.maxActionIDBytes),
              MobileNotificationBounds.validPlainText(label, maxBytes: MobileNotificationBounds.maxLabelBytes),
              MobileNotificationRequest.localRoute(route) else {
            throw MobileServiceFailure.invalid
        }
        try reply?.validate()
    }
}

struct MobileNotificationReply: Codable, Equatable {
    let identifier: String
    let actionId: String
    let route: String
    let text: String

    func validate(maxBytes: Int = MobileNotificationBounds.maxReplyBytes) throws {
        let limit = min(max(1, maxBytes), MobileNotificationBounds.maxReplyBytes)
        guard MobileNotificationBounds.validToken(identifier, maxBytes: MobileNotificationBounds.maxIdentifierBytes),
              MobileNotificationBounds.validToken(actionId, maxBytes: MobileNotificationBounds.maxActionIDBytes),
              MobileNotificationRequest.localRoute(route),
              MobileNotificationBounds.validPlainText(text, maxBytes: limit) else {
            throw MobileServiceFailure.invalid
        }
    }

    var wire: [String: Any] {
        ["identifier": identifier, "actionId": actionId, "route": route, "text": text]
    }
}

enum MobileNotificationBuilder {
    static func categoryIdentifier(for reminderID: String) -> String {
        MobileNotificationBounds.categoryPrefix + reminderID
    }

    static func actionIdentifier(for actionID: String) -> String {
        MobileNotificationBounds.actionPrefix + actionID
    }

    static func category(for request: MobileNotificationRequest) -> UNNotificationCategory? {
        guard let actions = request.actions, !actions.isEmpty else { return nil }
        let built: [UNNotificationAction] = actions.map { action in
            let identifier = actionIdentifier(for: action.id)
            if let reply = action.reply {
                return UNTextInputNotificationAction(
                    identifier: identifier,
                    title: action.label,
                    options: [.foreground],
                    textInputButtonTitle: action.label,
                    textInputPlaceholder: reply.placeholder
                )
            }
            return UNNotificationAction(identifier: identifier, title: action.label, options: [.foreground])
        }
        return UNNotificationCategory(
            identifier: categoryIdentifier(for: request.identifier),
            actions: built,
            intentIdentifiers: [],
            options: []
        )
    }

    static func mergedCategories(existing: Set<UNNotificationCategory>, reminderID: String,
                                 category: UNNotificationCategory?) -> Set<UNNotificationCategory> {
        let targetID = categoryIdentifier(for: reminderID)
        var updated = existing.filter { $0.identifier != targetID }
        if let category { updated.insert(category) }
        return updated
    }

    static func content(for request: MobileNotificationRequest, token: String) -> UNMutableNotificationContent {
        let content = UNMutableNotificationContent()
        content.title = request.title ?? ""
        content.body = request.body ?? ""
        content.sound = .default
        if let badgeCount = request.badgeCount {
            content.badge = NSNumber(value: badgeCount)
        }
        var userInfo: [AnyHashable: Any] = [
            MobileNotificationBounds.routeKey: request.route ?? "",
            MobileNotificationBounds.identifierKey: request.identifier,
            MobileNotificationBounds.tokenKey: token
        ]
        if let actions = request.actions, !actions.isEmpty {
            content.categoryIdentifier = categoryIdentifier(for: request.identifier)
            var metadata: [String: [String: Any]] = [:]
            for action in actions {
                var entry: [String: Any] = ["route": action.route, "reply": action.reply != nil]
                if let reply = action.reply {
                    entry["maxBytes"] = reply.effectiveMaxBytes
                }
                metadata[action.id] = entry
            }
            userInfo[MobileNotificationBounds.actionsKey] = metadata
        }
        content.userInfo = userInfo
        return content
    }
}

struct MobileNotificationSettings: Equatable {
    let authorizationStatus: UNAuthorizationStatus
    let badgeSetting: UNNotificationSetting

    init(authorizationStatus: UNAuthorizationStatus, badgeSetting: UNNotificationSetting = .enabled) {
        self.authorizationStatus = authorizationStatus
        self.badgeSetting = badgeSetting
    }
}

/// Thread-safe cancellation handle shared between a schedule operation and its
/// caller so mid-flight rollback completes even if the caller is deallocated.
final class MobileNotificationScheduleCancellation {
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

/// Serializes asynchronous notification-center category and identifier mutations
/// so overlapping read-modify-write operations cannot clobber sibling categories.
private final class MobileNotificationSerialQueue {
    private let lock = NSLock()
    private var running = false
    private var pending: [(@escaping () -> Void) -> Void] = []

    func enqueue(_ operation: @escaping (@escaping () -> Void) -> Void) {
        lock.lock()
        pending.append(operation)
        let shouldStart = !running
        if shouldStart { running = true }
        lock.unlock()
        if shouldStart {
            drain()
        }
    }

    private func drain() {
        while true {
            lock.lock()
            guard !pending.isEmpty else {
                running = false
                lock.unlock()
                return
            }
            let next = pending.removeFirst()
            lock.unlock()

            let stateLock = NSLock()
            var completedSynchronously = false
            var finished = false
            var inCall = true

            next { [weak self] in
                stateLock.lock()
                guard !finished else {
                    stateLock.unlock()
                    return
                }
                finished = true
                if inCall {
                    completedSynchronously = true
                    stateLock.unlock()
                    return
                }
                stateLock.unlock()
                self?.drain()
            }

            stateLock.lock()
            inCall = false
            let sync = completedSynchronously
            stateLock.unlock()
            if !sync {
                return
            }
        }
    }
}

protocol MobileNotificationCenter: AnyObject {
    func requestAuthorization(includeBadge: Bool, completion: @escaping (Bool, Error?) -> Void)
    func getNotificationSettings(completion: @escaping (MobileNotificationSettings) -> Void)
    func getPendingNotificationRequestIdentifiers(completion: @escaping ([String]) -> Void)
    func getNotificationCategories(completion: @escaping (Set<UNNotificationCategory>) -> Void)
    func setNotificationCategories(_ categories: Set<UNNotificationCategory>)
    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void)
    func removePendingNotificationRequests(withIdentifiers identifiers: [String])
    func removeDeliveredNotifications(withIdentifiers identifiers: [String])
}

final class GofastrSystemNotificationCenter: MobileNotificationCenter {
    func requestAuthorization(includeBadge: Bool, completion: @escaping (Bool, Error?) -> Void) {
        let options: UNAuthorizationOptions = includeBadge ? [.alert, .sound, .badge] : [.alert, .sound]
        UNUserNotificationCenter.current().requestAuthorization(options: options, completionHandler: completion)
    }

    func getNotificationSettings(completion: @escaping (MobileNotificationSettings) -> Void) {
        UNUserNotificationCenter.current().getNotificationSettings { settings in
            completion(MobileNotificationSettings(
                authorizationStatus: settings.authorizationStatus,
                badgeSetting: settings.badgeSetting
            ))
        }
    }

    func getPendingNotificationRequestIdentifiers(completion: @escaping ([String]) -> Void) {
        UNUserNotificationCenter.current().getPendingNotificationRequests { requests in
            completion(requests.map(\.identifier))
        }
    }

    func getNotificationCategories(completion: @escaping (Set<UNNotificationCategory>) -> Void) {
        UNUserNotificationCenter.current().getNotificationCategories(completionHandler: completion)
    }

    func setNotificationCategories(_ categories: Set<UNNotificationCategory>) {
        UNUserNotificationCenter.current().setNotificationCategories(categories)
    }

    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void) {
        UNUserNotificationCenter.current().add(request) { completion($0) }
    }

    func removePendingNotificationRequests(withIdentifiers identifiers: [String]) {
        UNUserNotificationCenter.current().removePendingNotificationRequests(withIdentifiers: identifiers)
    }

    func removeDeliveredNotifications(withIdentifiers identifiers: [String]) {
        UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: identifiers)
    }
}

/// Durable app-private store tracking active reminder delivery tokens and
/// consumed reply/action deliveries so duplicate callbacks, scene reconnects,
/// cancellations, reschedules, and relaunches cannot deliver a reply twice.
struct MobileNotificationReplyStore {
    private static let maximumBytes = 1_048_576
    let directory: URL

    private var file: URL { directory.appendingPathComponent("claims.json") }

    enum ClaimOutcome: Equatable {
        case claimed
        case staleOrDuplicate
        case storageFailed(matchedActive: Bool)
    }

    private struct Snapshot: Codable {
        var activeOrder: [String] = []
        var activeTokens: [String: String] = [:]
        var claimed: [String] = []

        mutating func setActive(identifier: String, token: String) {
            activeOrder.removeAll { $0 == identifier }
            activeOrder.append(identifier)
            activeTokens[identifier] = token
            while activeOrder.count > MobileNotificationBounds.maxActiveTokens {
                let evicted = activeOrder.removeFirst()
                activeTokens.removeValue(forKey: evicted)
            }
        }

        mutating func removeActive(identifier: String, matchingToken: String? = nil) -> Bool {
            guard let existing = activeTokens[identifier] else { return false }
            if let matchingToken, existing != matchingToken { return false }
            activeTokens.removeValue(forKey: identifier)
            activeOrder.removeAll { $0 == identifier }
            return true
        }

        mutating func rememberClaim(_ key: String) {
            claimed.removeAll { $0 == key }
            claimed.append(key)
            if claimed.count > MobileNotificationBounds.maxClaimedDeliveries {
                claimed.removeFirst()
            }
        }
    }

    static func claimKey(requestIdentifier: String, deliveryDate: Date, token: String, actionID: String) -> String {
        let identity = "\(deliveryDate.timeIntervalSinceReferenceDate.bitPattern):\(requestIdentifier):\(token):\(actionID)"
        let digest = SHA256.hash(data: Data(identity.utf8))
        return digest.prefix(16).map { String(format: "%02x", $0) }.joined()
    }

    func registerActive(identifier: String, token: String) throws {
        _ = try replaceActive(identifier: identifier, token: token)
    }

    /// Replaces the active token for `identifier` with `token` and returns the
    /// previously active token, if any.
    func replaceActive(identifier: String, token: String) throws -> String? {
        guard MobileNotificationBounds.validToken(identifier, maxBytes: MobileNotificationBounds.maxIdentifierBytes),
              MobileNotificationBounds.validToken(token, maxBytes: MobileNotificationBounds.maxIdentifierBytes) else {
            throw MobileServiceFailure.invalid
        }
        var snapshot = try read()
        let previous = snapshot.activeTokens[identifier]
        snapshot.setActive(identifier: identifier, token: token)
        try write(snapshot)
        return previous
    }

    /// Restores `previousToken` (or removes `identifier` when `previousToken` is nil)
    /// only if `expectedToken` is still the active token for `identifier`.
    func restoreActive(identifier: String, expectedToken: String, previousToken: String?) throws {
        guard MobileNotificationBounds.validToken(identifier, maxBytes: MobileNotificationBounds.maxIdentifierBytes),
              MobileNotificationBounds.validToken(expectedToken, maxBytes: MobileNotificationBounds.maxIdentifierBytes) else {
            throw MobileServiceFailure.invalid
        }
        if let previousToken {
            guard MobileNotificationBounds.validToken(previousToken, maxBytes: MobileNotificationBounds.maxIdentifierBytes) else {
                throw MobileServiceFailure.invalid
            }
        }
        var snapshot = try read()
        guard snapshot.activeTokens[identifier] == expectedToken else { return }
        if let previousToken {
            snapshot.setActive(identifier: identifier, token: previousToken)
        } else {
            _ = snapshot.removeActive(identifier: identifier, matchingToken: expectedToken)
        }
        try write(snapshot)
    }

    func removeActive(identifier: String, matchingToken: String? = nil) throws {
        guard MobileNotificationBounds.validToken(identifier, maxBytes: MobileNotificationBounds.maxIdentifierBytes) else {
            throw MobileServiceFailure.invalid
        }
        var snapshot = try read()
        guard snapshot.removeActive(identifier: identifier, matchingToken: matchingToken) else { return }
        try write(snapshot)
    }

    func claimDelivery(identifier: String, token: String, claimKey: String) -> ClaimOutcome {
        guard MobileNotificationBounds.validToken(identifier, maxBytes: MobileNotificationBounds.maxIdentifierBytes),
              MobileNotificationBounds.validToken(token, maxBytes: MobileNotificationBounds.maxIdentifierBytes),
              MobileNotificationBounds.validClaimKey(claimKey) else {
            return .staleOrDuplicate
        }
        var snapshot: Snapshot
        do {
            snapshot = try read()
        } catch {
            return .storageFailed(matchedActive: false)
        }
        guard snapshot.activeTokens[identifier] == token, !snapshot.claimed.contains(claimKey) else {
            return .staleOrDuplicate
        }
        _ = snapshot.removeActive(identifier: identifier, matchingToken: token)
        snapshot.rememberClaim(claimKey)
        do {
            try write(snapshot)
            return .claimed
        } catch {
            return .storageFailed(matchedActive: true)
        }
    }

    private func read() throws -> Snapshot {
        let stream: FileHandle
        do {
            stream = try FileHandle(forReadingFrom: file)
        } catch let error as CocoaError where error.code == .fileNoSuchFile || error.code == .fileReadNoSuchFile {
            return Snapshot()
        }
        defer { try? stream.close() }
        let data = try stream.read(upToCount: Self.maximumBytes + 1) ?? Data()
        guard data.count <= Self.maximumBytes else { throw MobileServiceFailure.tooLarge }
        let snapshot = try JSONDecoder().decode(Snapshot.self, from: data)
        guard snapshot.activeOrder.count <= MobileNotificationBounds.maxActiveTokens,
              snapshot.activeTokens.count <= MobileNotificationBounds.maxActiveTokens,
              snapshot.claimed.count <= MobileNotificationBounds.maxClaimedDeliveries,
              snapshot.claimed.allSatisfy(MobileNotificationBounds.validClaimKey),
              snapshot.activeTokens.allSatisfy({
                  MobileNotificationBounds.validToken($0.key, maxBytes: MobileNotificationBounds.maxIdentifierBytes) &&
                  MobileNotificationBounds.validToken($0.value, maxBytes: MobileNotificationBounds.maxIdentifierBytes)
              }) else {
            throw MobileServiceFailure.invalid
        }
        return snapshot
    }

    private func write(_ snapshot: Snapshot) throws {
        let data = try JSONEncoder().encode(snapshot)
        guard data.count <= Self.maximumBytes else { throw MobileServiceFailure.tooLarge }
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        var url = directory
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try url.setResourceValues(values)
        #if os(iOS)
        try data.write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
        #else
        try data.write(to: file, options: .atomic)
        #endif
    }
}

final class MobileNotificationReplyQueue {
    private(set) var pending: [MobileNotificationReply] = []

    func enqueue(_ reply: MobileNotificationReply) {
        if pending.count == MobileNotificationBounds.maxPendingReplies {
            pending.removeFirst()
        }
        pending.append(reply)
    }

    func flush(_ deliver: ((MobileNotificationReply) -> Bool)?) {
        while let first = pending.first {
            guard deliver?(first) == true else { return }
            pending.removeFirst()
        }
    }
}

enum MobileNotificationActionOutcome: Equatable {
    case unhandled
    case defaultTap
    case staleOrDuplicate
    case rejectedAfterClaim
    case handledAction(route: String)
    case handledReply(MobileNotificationReply)
}

/// Coordinates local notification scheduling, category updates, cancellation,
/// and single-delivery action/reply verification against the durable claim store.
final class MobileNotificationCoordinator {
    static let shared = MobileNotificationCoordinator(
        center: GofastrSystemNotificationCenter(),
        store: MobileNotificationReplyStore(
            directory: FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
                .appendingPathComponent("gofastr-notifications", isDirectory: true)
        )
    )

    private enum IdentifierOwner: Equatable {
        case schedule(UInt64)
        case cancelled(UInt64)
    }

    let center: MobileNotificationCenter
    let store: MobileNotificationReplyStore
    let claimQueue: DispatchQueue
    private let tokenFactory: () -> String
    private let mutationQueue = MobileNotificationSerialQueue()
    private var nextGeneration: UInt64 = 0
    private var owners: [String: IdentifierOwner] = [:]

    init(center: MobileNotificationCenter,
         store: MobileNotificationReplyStore,
         claimQueue: DispatchQueue = DispatchQueue(label: "gofastr.native.notifications.claims", qos: .userInitiated),
         tokenFactory: @escaping () -> String = { UUID().uuidString.lowercased() }) {
        self.center = center
        self.store = store
        self.claimQueue = claimQueue
        self.tokenFactory = tokenFactory
    }

    func cancel(_ reminderID: String, completion: @escaping () -> Void) {
        let identifier = MobileNotificationBounds.prefix + reminderID
        mutationQueue.enqueue { done in
            self.nextGeneration += 1
            self.owners[reminderID] = .cancelled(self.nextGeneration)
            self.center.removePendingNotificationRequests(withIdentifiers: [identifier])
            self.center.removeDeliveredNotifications(withIdentifiers: [identifier])
            self.center.getNotificationCategories { existing in
                let updated = MobileNotificationBuilder.mergedCategories(existing: existing, reminderID: reminderID, category: nil)
                if updated.count != existing.count {
                    self.center.setNotificationCategories(updated)
                }
                self.claimQueue.async {
                    try? self.store.removeActive(identifier: reminderID)
                    done()
                    DispatchQueue.main.async { completion() }
                }
            }
        }
    }

    func status(_ reminderID: String, completion: @escaping (UNAuthorizationStatus, Bool) -> Void) {
        let identifier = MobileNotificationBounds.prefix + reminderID
        center.getNotificationSettings { settings in
            self.center.getPendingNotificationRequestIdentifiers { identifiers in
                let scheduled = identifiers.contains(identifier)
                DispatchQueue.main.async { completion(settings.authorizationStatus, scheduled) }
            }
        }
    }

    func schedule(_ request: MobileNotificationRequest,
                  requestBadgeAuthorization: Bool = true,
                  beginCommit: @escaping () -> Void = {},
                  cancellation: MobileNotificationScheduleCancellation = MobileNotificationScheduleCancellation(),
                  now: @escaping () -> Date = Date.init,
                  timeZone: TimeZone = .current,
                  completion: @escaping (MobileServiceResult) -> Void) {
        do { _ = try request.scheduledDate(now: now(), timeZone: timeZone) }
        catch {
            completion(MobileServiceResult(status: "failed", message: "Choose a valid future local date and time."))
            return
        }
        let identifier = MobileNotificationBounds.prefix + request.identifier
        let includeBadge = requestBadgeAuthorization || request.badgeCount != nil
        center.requestAuthorization(includeBadge: includeBadge) { granted, error in
            DispatchQueue.main.async {
                if cancellation.isCancelled {
                    completion(MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: request.identifier))
                    return
                }
                guard error == nil, granted else {
                    completion(MobileServiceResult(status: error == nil ? "denied" : "failed",
                                                   message: error?.localizedDescription,
                                                   permission: granted ? "granted" : "denied",
                                                   identifier: request.identifier))
                    return
                }
                let proceed: (String?) -> Void = { badgeDisabledMessage in
                    if cancellation.isCancelled {
                        completion(MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: request.identifier))
                        return
                    }
                    let date: Date
                    do { date = try request.scheduledDate(now: now(), timeZone: timeZone) }
                    catch {
                        completion(MobileServiceResult(status: "failed", message: "The chosen local time is no longer in the future."))
                        return
                    }
                    let deliveryToken = self.tokenFactory()
                    let category = MobileNotificationBuilder.category(for: request)
                    let content = MobileNotificationBuilder.content(for: request, token: deliveryToken)
                    var calendar = Calendar(identifier: .gregorian)
                    calendar.timeZone = timeZone
                    var components = calendar.dateComponents([.year, .month, .day, .hour, .minute], from: date)
                    components.calendar = calendar
                    components.timeZone = timeZone
                    let notification = UNNotificationRequest(
                        identifier: identifier,
                        content: content,
                        trigger: UNCalendarNotificationTrigger(dateMatching: components, repeats: false)
                    )
                    beginCommit()
                    self.commitSchedule(
                        request: request,
                        identifier: identifier,
                        deliveryToken: deliveryToken,
                        category: category,
                        notification: notification,
                        badgeDisabledMessage: badgeDisabledMessage,
                        cancellation: cancellation,
                        completion: completion
                    )
                }
                if request.badgeCount != nil {
                    self.center.getNotificationSettings { settings in
                        DispatchQueue.main.async {
                            let message = settings.badgeSetting == .enabled ? nil : "Badge display is disabled in system notification settings."
                            proceed(message)
                        }
                    }
                } else {
                    proceed(nil)
                }
            }
        }
    }

    private func commitSchedule(request: MobileNotificationRequest,
                                identifier: String,
                                deliveryToken: String,
                                category: UNNotificationCategory?,
                                notification: UNNotificationRequest,
                                badgeDisabledMessage: String?,
                                cancellation: MobileNotificationScheduleCancellation,
                                completion: @escaping (MobileServiceResult) -> Void) {
        let reminderID = request.identifier
        mutationQueue.enqueue { done in
            if cancellation.isCancelled {
                done()
                DispatchQueue.main.async {
                    completion(MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: reminderID))
                }
                return
            }
            self.center.getNotificationCategories { existing in
                if cancellation.isCancelled {
                    done()
                    DispatchQueue.main.async {
                        completion(MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: reminderID))
                    }
                    return
                }
                let targetCategoryID = MobileNotificationBuilder.categoryIdentifier(for: reminderID)
                let previousCategory = existing.first(where: { $0.identifier == targetCategoryID })
                let updated = MobileNotificationBuilder.mergedCategories(existing: existing, reminderID: reminderID, category: category)
                let categoryChanged = category != nil || previousCategory != nil

                self.claimQueue.async {
                    if cancellation.isCancelled {
                        done()
                        DispatchQueue.main.async {
                            completion(MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: reminderID))
                        }
                        return
                    }
                    let previousToken: String?
                    do {
                        previousToken = try self.store.replaceActive(identifier: reminderID, token: deliveryToken)
                    } catch {
                        done()
                        DispatchQueue.main.async {
                            completion(MobileServiceResult(status: "failed", message: "The reminder state could not be saved.", identifier: reminderID))
                        }
                        return
                    }
                    self.nextGeneration += 1
                    let attemptID = self.nextGeneration
                    self.owners[reminderID] = .schedule(attemptID)
                    if categoryChanged {
                        self.center.setNotificationCategories(updated)
                    }
                    self.center.add(notification) { addError in
                        self.handleAddCompletion(
                            reminderID: reminderID,
                            identifier: identifier,
                            attemptID: attemptID,
                            token: deliveryToken,
                            previousToken: previousToken,
                            previousCategory: previousCategory,
                            categoryChanged: categoryChanged,
                            badgeDisabledMessage: badgeDisabledMessage,
                            addError: addError,
                            cancellation: cancellation,
                            completion: completion
                        )
                    }
                    done()
                }
            }
        }
    }

    private func handleAddCompletion(reminderID: String,
                                     identifier: String,
                                     attemptID: UInt64,
                                     token: String,
                                     previousToken: String?,
                                     previousCategory: UNNotificationCategory?,
                                     categoryChanged: Bool,
                                     badgeDisabledMessage: String?,
                                     addError: Error?,
                                     cancellation: MobileNotificationScheduleCancellation,
                                     completion: @escaping (MobileServiceResult) -> Void) {
        if let addError {
            restoreAfterFailedAdd(
                reminderID: reminderID,
                attemptID: attemptID,
                token: token,
                previousToken: previousToken,
                previousCategory: previousCategory,
                categoryChanged: categoryChanged
            ) {
                if cancellation.isCancelled {
                    completion(MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: reminderID))
                } else {
                    completion(MobileServiceResult(status: "failed", message: addError.localizedDescription,
                                                   permission: "granted", identifier: reminderID))
                }
            }
            return
        }
        mutationQueue.enqueue { done in
            let cancelled = cancellation.isCancelled
            let shouldRollback: Bool
            switch self.owners[reminderID] {
            case .schedule(let currentID) where currentID == attemptID:
                shouldRollback = cancelled
            case .cancelled:
                shouldRollback = true
            default:
                // A newer schedule attempt now owns this identifier; never disturb its state.
                shouldRollback = false
            }
            guard shouldRollback else {
                done()
                DispatchQueue.main.async {
                    if cancelled {
                        completion(MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: reminderID))
                    } else {
                        completion(MobileServiceResult(status: "completed", message: badgeDisabledMessage, permission: "granted", identifier: reminderID))
                    }
                }
                return
            }
            self.center.removePendingNotificationRequests(withIdentifiers: [identifier])
            self.center.removeDeliveredNotifications(withIdentifiers: [identifier])
            self.center.getNotificationCategories { existing in
                let updated = MobileNotificationBuilder.mergedCategories(existing: existing, reminderID: reminderID, category: nil)
                if updated.count != existing.count {
                    self.center.setNotificationCategories(updated)
                }
                self.claimQueue.async {
                    try? self.store.removeActive(identifier: reminderID, matchingToken: token)
                    done()
                    DispatchQueue.main.async {
                        completion(MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: reminderID))
                    }
                }
            }
        }
    }

    private func restoreAfterFailedAdd(reminderID: String,
                                       attemptID: UInt64,
                                       token: String,
                                       previousToken: String?,
                                       previousCategory: UNNotificationCategory?,
                                       categoryChanged: Bool,
                                       completion: @escaping () -> Void) {
        mutationQueue.enqueue { done in
            guard self.owners[reminderID] == .schedule(attemptID) else {
                done()
                DispatchQueue.main.async { completion() }
                return
            }
            let finishStore: () -> Void = {
                self.claimQueue.async {
                    try? self.store.restoreActive(identifier: reminderID, expectedToken: token, previousToken: previousToken)
                    done()
                    DispatchQueue.main.async { completion() }
                }
            }
            if categoryChanged {
                self.center.getNotificationCategories { existing in
                    let restored = MobileNotificationBuilder.mergedCategories(existing: existing, reminderID: reminderID, category: previousCategory)
                    self.center.setNotificationCategories(restored)
                    finishStore()
                }
            } else {
                finishStore()
            }
        }
    }

    /// Evaluates a local notification action or inline reply response on `claimQueue`
    /// with single-delivery durable claim enforcement before returning on main.
    func handleLocalResponse(remote: Bool, requestIdentifier: String, deliveryDate: Date,
                             actionIdentifier: String, userText: String?,
                             userInfo: [AnyHashable: Any],
                             completion: @escaping (MobileNotificationActionOutcome) -> Void) {
        if remote || !requestIdentifier.hasPrefix(MobileNotificationBounds.prefix) {
            DispatchQueue.main.async { completion(.unhandled) }
            return
        }
        if actionIdentifier == UNNotificationDefaultActionIdentifier {
            DispatchQueue.main.async { completion(.defaultTap) }
            return
        }
        guard actionIdentifier.hasPrefix(MobileNotificationBounds.actionPrefix) else {
            DispatchQueue.main.async { completion(.unhandled) }
            return
        }
        let reminderID = String(requestIdentifier.dropFirst(MobileNotificationBounds.prefix.count))
        let actionID = String(actionIdentifier.dropFirst(MobileNotificationBounds.actionPrefix.count))
        guard MobileNotificationBounds.validToken(reminderID, maxBytes: MobileNotificationBounds.maxIdentifierBytes),
              MobileNotificationBounds.validToken(actionID, maxBytes: MobileNotificationBounds.maxActionIDBytes),
              let storedID = userInfo[MobileNotificationBounds.identifierKey] as? String, storedID == reminderID,
              let token = userInfo[MobileNotificationBounds.tokenKey] as? String,
              MobileNotificationBounds.validToken(token, maxBytes: MobileNotificationBounds.maxIdentifierBytes),
              let actions = userInfo[MobileNotificationBounds.actionsKey] as? [String: [String: Any]],
              let actionInfo = actions[actionID],
              let route = actionInfo["route"] as? String,
              MobileNotificationRequest.localRoute(route),
              let isReply = actionInfo["reply"] as? Bool else {
            DispatchQueue.main.async { completion(.staleOrDuplicate) }
            return
        }
        let maxBytes: Int
        if isReply {
            guard userText != nil,
                  let limit = actionInfo["maxBytes"] as? Int,
                  (1...MobileNotificationBounds.maxReplyBytes).contains(limit) else {
                DispatchQueue.main.async { completion(.staleOrDuplicate) }
                return
            }
            maxBytes = limit
        } else {
            guard userText == nil else {
                DispatchQueue.main.async { completion(.staleOrDuplicate) }
                return
            }
            maxBytes = 0
        }

        let claimKey = MobileNotificationReplyStore.claimKey(
            requestIdentifier: requestIdentifier,
            deliveryDate: deliveryDate,
            token: token,
            actionID: actionID
        )
        claimQueue.async {
            let claimed = self.store.claimDelivery(identifier: reminderID, token: token, claimKey: claimKey)
            switch claimed {
            case .staleOrDuplicate:
                DispatchQueue.main.async { completion(.staleOrDuplicate) }
            case .storageFailed(let matchedActive):
                if matchedActive {
                    self.center.removeDeliveredNotifications(withIdentifiers: [requestIdentifier])
                }
                DispatchQueue.main.async { completion(.rejectedAfterClaim) }
            case .claimed:
                self.center.removeDeliveredNotifications(withIdentifiers: [requestIdentifier])
                if !isReply {
                    DispatchQueue.main.async { completion(.handledAction(route: route)) }
                    return
                }
                let reply = MobileNotificationReply(identifier: reminderID, actionId: actionID, route: route, text: userText ?? "")
                do {
                    try reply.validate(maxBytes: maxBytes)
                    DispatchQueue.main.async { completion(.handledReply(reply)) }
                } catch {
                    DispatchQueue.main.async { completion(.rejectedAfterClaim) }
                }
            }
        }
    }
}
