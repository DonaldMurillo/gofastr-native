import CryptoKit
import Foundation
import ImageIO
import UniformTypeIdentifiers
import UserNotifications

enum MobileNotificationBounds {
    static let maxActions = 3
    static let maxBadgeCount = 9999
    static let maxReplyBytes = 1024
    static let maxIdentifierBytes = 128
    static let maxActionIDBytes = 64
    static let maxLabelBytes = 48
    static let maxAttachmentBytes = 1 << 20
    static let maxAttachmentDimension = 2048
    static let maxAttachmentPixels = 4 << 20
    static let maxAttachmentAltBytes = 200
    static let maxPendingReplies = 64
    static let maxClaimedDeliveries = 128
    static let maxActiveTokens = 256

    static let prefix = "gofastr.notification."
    static let categoryPrefix = "gofastr.notification.category."
    static let actionPrefix = "gofastr.notification.action."
    static let attachmentIdentifier = "gofastr.notification.attachment"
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

struct MobileNotificationAttachment: Codable, Equatable {
    let mediaType: String
    let data: String
    var altText: String? = nil

    enum Format: Equatable {
        case png
        case jpeg

        var fileExtension: String {
            switch self {
            case .png: return "png"
            case .jpeg: return "jpg"
            }
        }

        var typeIdentifier: String {
            switch self {
            case .png: return UTType.png.identifier
            case .jpeg: return UTType.jpeg.identifier
            }
        }
    }

    struct Validated: Equatable {
        let format: Format
        let bytes: Data
        let width: Int
        let height: Int
        let altText: String?
    }

    private static let pngSignature: [UInt8] = [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A]
    private static let crc32Table: [UInt32] = (0..<256).map { index in
        var crc = UInt32(index)
        for _ in 0..<8 {
            crc = (crc & 1) != 0 ? (0xEDB8_8320 ^ (crc >> 1)) : (crc >> 1)
        }
        return crc
    }

    private static func crc32(_ slice: ArraySlice<UInt8>) -> UInt32 {
        var crc: UInt32 = 0xFFFF_FFFF
        for byte in slice {
            crc = crc32Table[Int((crc ^ UInt32(byte)) & 0xFF)] ^ (crc >> 8)
        }
        return crc ^ 0xFFFF_FFFF
    }

    private static func validDimensions(width: Int, height: Int) -> Bool {
        width >= 1 && height >= 1 &&
            width <= MobileNotificationBounds.maxAttachmentDimension &&
            height <= MobileNotificationBounds.maxAttachmentDimension &&
            Int64(width) * Int64(height) <= Int64(MobileNotificationBounds.maxAttachmentPixels)
    }

    private static func parsePNGDimensions(_ data: Data) -> (width: Int, height: Int)? {
        guard data.count >= 8 else { return nil }
        let bytes = [UInt8](data)
        guard bytes.starts(with: pngSignature) else { return nil }
        func uint32BE(_ index: Int) -> UInt32 {
            (UInt32(bytes[index]) << 24) | (UInt32(bytes[index + 1]) << 16) |
            (UInt32(bytes[index + 2]) << 8) | UInt32(bytes[index + 3])
        }
        var offset = 8
        var width = 0
        var height = 0
        var seenIHDR = false
        var seenIDAT = false
        var seenIEND = false
        while offset < bytes.count {
            guard offset + 12 <= bytes.count else { return nil }
            let length = uint32BE(offset)
            guard length <= 0x7FFF_FFFF else { return nil }
            let lengthInt = Int(length)
            let typeStart = offset + 4
            let dataStart = offset + 8
            let crcStart = dataStart + lengthInt
            guard crcStart + 4 <= bytes.count else { return nil }
            guard crc32(bytes[typeStart..<crcStart]) == uint32BE(crcStart) else { return nil }
            let type = uint32BE(typeStart)
            if !seenIHDR {
                guard type == 0x4948_4452, lengthInt == 13 else { return nil }
                let w = uint32BE(dataStart)
                let h = uint32BE(dataStart + 4)
                guard w <= UInt32(MobileNotificationBounds.maxAttachmentDimension),
                      h <= UInt32(MobileNotificationBounds.maxAttachmentDimension),
                      validDimensions(width: Int(w), height: Int(h)) else { return nil }
                width = Int(w)
                height = Int(h)
                seenIHDR = true
            } else if type == 0x4948_4452 {
                return nil
            } else if type == 0x4944_4154 {
                seenIDAT = true
            } else if type == 0x4945_4E44 {
                guard lengthInt == 0 else { return nil }
                seenIEND = true
                offset = crcStart + 4
                break
            }
            offset = crcStart + 4
        }
        guard seenIHDR, seenIDAT, seenIEND, offset == bytes.count else { return nil }
        return (width, height)
    }

    private static func parseJPEGDimensions(_ data: Data) -> (width: Int, height: Int)? {
        guard data.count >= 4 else { return nil }
        let bytes = [UInt8](data)
        guard bytes[0] == 0xFF, bytes[1] == 0xD8, bytes[2] == 0xFF else { return nil }
        let count = bytes.count
        var offset = 2
        var width = 0
        var height = 0
        var seenSOF = false
        var seenSOS = false
        var seenEOI = false

        while offset < count {
            guard bytes[offset] == 0xFF else { return nil }
            while offset < count && bytes[offset] == 0xFF {
                offset += 1
            }
            guard offset < count else { return nil }
            let marker = bytes[offset]
            offset += 1

            if marker == 0xD9 {
                seenEOI = true
                break
            }
            if marker == 0x00 || marker == 0xD8 {
                return nil
            }
            if marker == 0x01 || (0xD0...0xD7).contains(marker) {
                continue
            }
            guard offset + 2 <= count else { return nil }
            let segmentLength = (Int(bytes[offset]) << 8) | Int(bytes[offset + 1])
            guard segmentLength >= 2, offset + segmentLength <= count else { return nil }

            let isSOF = (0xC0...0xC3).contains(marker) || (0xC5...0xC7).contains(marker) ||
                (0xC9...0xCB).contains(marker) || (0xCD...0xCF).contains(marker)
            if isSOF {
                guard !seenSOF, segmentLength >= 8 else { return nil }
                let h = (Int(bytes[offset + 3]) << 8) | Int(bytes[offset + 4])
                let w = (Int(bytes[offset + 5]) << 8) | Int(bytes[offset + 6])
                guard validDimensions(width: w, height: h) else { return nil }
                width = w
                height = h
                seenSOF = true
            }
            offset += segmentLength

            if marker == 0xDA {
                seenSOS = true
                while offset < count {
                    if bytes[offset] != 0xFF {
                        offset += 1
                        continue
                    }
                    var next = offset + 1
                    while next < count && bytes[next] == 0xFF {
                        next += 1
                    }
                    guard next < count else { return nil }
                    let scanMarker = bytes[next]
                    if scanMarker == 0x00 || (0xD0...0xD7).contains(scanMarker) {
                        offset = next + 1
                        continue
                    }
                    offset = next - 1
                    break
                }
            }
        }
        guard seenSOF, seenSOS, seenEOI, offset == count else { return nil }
        return (width, height)
    }

    func validate() throws {
        _ = try validated()
    }

    func validated() throws -> Validated {
        let normalizedAlt: String?
        if let altText, !altText.isEmpty {
            guard MobileNotificationBounds.validPlainText(altText, maxBytes: MobileNotificationBounds.maxAttachmentAltBytes) else {
                throw MobileServiceFailure.invalid
            }
            normalizedAlt = altText
        } else {
            normalizedAlt = nil
        }

        let format: Format
        switch mediaType {
        case "image/png": format = .png
        case "image/jpeg": format = .jpeg
        default: throw MobileServiceFailure.invalid
        }

        let maxEncoded = ((MobileNotificationBounds.maxAttachmentBytes + 2) / 3) * 4
        guard !data.isEmpty else { throw MobileServiceFailure.invalid }
        guard data.utf8.count <= maxEncoded else { throw MobileServiceFailure.tooLarge }
        guard data.utf8.count % 4 == 0,
              let bytes = Data(base64Encoded: data),
              !bytes.isEmpty else {
            throw MobileServiceFailure.invalid
        }
        guard bytes.count <= MobileNotificationBounds.maxAttachmentBytes else {
            throw MobileServiceFailure.tooLarge
        }
        guard bytes.base64EncodedString() == data else {
            throw MobileServiceFailure.invalid
        }

        let parsedDimensions: (width: Int, height: Int)
        switch format {
        case .png:
            guard let dims = Self.parsePNGDimensions(bytes) else { throw MobileServiceFailure.invalid }
            parsedDimensions = dims
        case .jpeg:
            guard let dims = Self.parseJPEGDimensions(bytes) else { throw MobileServiceFailure.invalid }
            parsedDimensions = dims
        }

        let noCache: CFDictionary = [kCGImageSourceShouldCache: false] as CFDictionary
        guard let source = CGImageSourceCreateWithData(bytes as CFData, noCache),
              CGImageSourceGetType(source) == format.typeIdentifier as CFString,
              CGImageSourceGetCount(source) >= 1,
              CGImageSourceGetStatusAtIndex(source, 0) == .statusComplete,
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, noCache) as? [CFString: Any],
              let width = properties[kCGImagePropertyPixelWidth] as? Int,
              let height = properties[kCGImagePropertyPixelHeight] as? Int,
              width == parsedDimensions.width,
              height == parsedDimensions.height,
              Self.validDimensions(width: width, height: height) else {
            throw MobileServiceFailure.invalid
        }

        guard let decoded = CGImageSourceCreateImageAtIndex(source, 0, [
                  kCGImageSourceShouldCacheImmediately: true
              ] as CFDictionary),
              CGImageSourceGetStatusAtIndex(source, 0) == .statusComplete,
              decoded.width == width,
              decoded.height == height,
              let provider = decoded.dataProvider,
              let pixels = provider.data,
              CFDataGetLength(pixels) > 0 else {
            throw MobileServiceFailure.invalid
        }

        return Validated(format: format, bytes: bytes, width: width, height: height, altText: normalizedAlt)
    }
}

/// Stages validated notification attachment bytes atomically inside a private,
/// backup-excluded directory with unique filenames so rescheduling or rollback
/// can never clobber another attachment, and sweeps orphaned staging files.
struct MobileNotificationAttachmentStore {
    let directory: URL

    func stage(_ attachment: MobileNotificationAttachment.Validated) throws -> URL {
        let fm = FileManager.default
        try fm.createDirectory(at: directory, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
        try fm.setAttributes([.posixPermissions: 0o700], ofItemAtPath: directory.path)
        var dirURL = directory
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try dirURL.setResourceValues(values)

        let digest = SHA256.hash(data: attachment.bytes)
        let hashPrefix = digest.prefix(8).map { String(format: "%02x", $0) }.joined()
        let unique = UUID().uuidString.lowercased()
        let tempURL = directory.appendingPathComponent(".tmp-\(unique)", isDirectory: false)
        let finalURL = directory.appendingPathComponent("\(hashPrefix)-\(unique).\(attachment.format.fileExtension)", isDirectory: false)
        do {
            #if os(iOS)
            try attachment.bytes.write(to: tempURL, options: [.completeFileProtectionUntilFirstUserAuthentication])
            #else
            try attachment.bytes.write(to: tempURL)
            #endif
            try fm.setAttributes([.posixPermissions: 0o600], ofItemAtPath: tempURL.path)
            try fm.moveItem(at: tempURL, to: finalURL)
            return finalURL
        } catch {
            try? fm.removeItem(at: tempURL)
            try? fm.removeItem(at: finalURL)
            throw error
        }
    }

    func remove(_ url: URL) {
        let targetParent = url.resolvingSymlinksInPath().deletingLastPathComponent().path
        let storePath = directory.resolvingSymlinksInPath().path
        guard targetParent == storePath else { return }
        try? FileManager.default.removeItem(at: url)
    }

    func sweepOrphans() {
        let fm = FileManager.default
        guard let entries = try? fm.contentsOfDirectory(at: directory, includingPropertiesForKeys: nil, options: []) else {
            return
        }
        for entry in entries {
            let name = entry.lastPathComponent
            if name.hasPrefix(".tmp-") || name.hasSuffix(".png") || name.hasSuffix(".jpg") {
                try? fm.removeItem(at: entry)
            }
        }
    }
}

enum MobileNotificationRepeat: String, Equatable {
    case every24Hours = "every-24-hours"
    case every7Days = "every-7-days"

    /// iOS UNTimeIntervalNotificationTrigger enforces a 60-second floor for repeating triggers.
    static let minimumTimeInterval: TimeInterval = 60

    var intervalSeconds: TimeInterval {
        switch self {
        case .every24Hours: return 24 * 60 * 60
        case .every7Days: return 7 * 24 * 60 * 60
        }
    }

    var isValidTimeInterval: Bool {
        intervalSeconds >= Self.minimumTimeInterval
    }
}

enum MobileNotificationTriggerError: Error, Equatable {
    case invalidSchedule
    case unsupportedRepeat
    case delayedRepeatingStart
}

enum MobileNotificationBuilder {
    typealias AttachmentFactory = (String, URL, [AnyHashable: Any]?) throws -> UNNotificationAttachment

    static let defaultAttachmentFactory: AttachmentFactory = { identifier, url, options in
        try UNNotificationAttachment(identifier: identifier, url: url, options: options)
    }

    static func attachmentOptions(for format: MobileNotificationAttachment.Format) -> [AnyHashable: Any] {
        [UNNotificationAttachmentOptionsTypeHintKey: format.typeIdentifier]
    }

    static func trigger(for request: MobileNotificationRequest,
                        now: Date,
                        timeZone: TimeZone) throws -> UNCalendarNotificationTrigger {
        let date: Date
        do {
            date = try request.scheduledDate(now: now, timeZone: timeZone)
        } catch {
            throw MobileNotificationTriggerError.invalidSchedule
        }
        let repeatInterval: MobileNotificationRepeat?
        do {
            repeatInterval = try request.repeatInterval()
        } catch {
            throw MobileNotificationTriggerError.unsupportedRepeat
        }
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        guard let repeatInterval else {
            var components = calendar.dateComponents([.year, .month, .day, .hour, .minute], from: date)
            components.calendar = calendar
            components.timeZone = timeZone
            return UNCalendarNotificationTrigger(dateMatching: components, repeats: false)
        }
        guard repeatInterval.isValidTimeInterval else {
            throw MobileNotificationTriggerError.unsupportedRepeat
        }
        let componentSet: Set<Calendar.Component>
        switch repeatInterval {
        case .every24Hours:
            componentSet = [.hour, .minute, .second]
        case .every7Days:
            componentSet = [.weekday, .hour, .minute, .second]
        }
        var components = calendar.dateComponents(componentSet, from: date)
        components.second = 0
        var match = components
        match.calendar = nil
        match.timeZone = nil
        guard let firstFire = calendar.nextDate(
            after: now,
            matching: match,
            matchingPolicy: .nextTime,
            repeatedTimePolicy: .first
        ), abs(firstFire.timeIntervalSince(date)) < 1 else {
            throw MobileNotificationTriggerError.delayedRepeatingStart
        }
        components.calendar = calendar
        components.timeZone = timeZone
        return UNCalendarNotificationTrigger(dateMatching: components, repeats: true)
    }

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

    static func content(for request: MobileNotificationRequest,
                        token: String,
                        attachments: [UNNotificationAttachment] = []) -> UNMutableNotificationContent {
        let content = UNMutableNotificationContent()
        content.title = request.title ?? ""
        content.body = request.body ?? ""
        content.sound = .default
        if let badgeCount = request.badgeCount {
            content.badge = NSNumber(value: badgeCount)
        }
        if !attachments.isEmpty {
            content.attachments = attachments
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
        var activeRepeating: [String] = []
        var claimed: [String] = []

        private enum CodingKeys: String, CodingKey {
            case activeOrder, activeTokens, activeRepeating, claimed
        }

        init() {}

        init(from decoder: Decoder) throws {
            let container = try decoder.container(keyedBy: CodingKeys.self)
            activeOrder = try container.decode([String].self, forKey: .activeOrder)
            activeTokens = try container.decode([String: String].self, forKey: .activeTokens)
            activeRepeating = try container.decodeIfPresent([String].self, forKey: .activeRepeating) ?? []
            claimed = try container.decode([String].self, forKey: .claimed)
        }

        mutating func setActive(identifier: String, token: String, repeating: Bool = false) {
            activeOrder.removeAll { $0 == identifier }
            activeOrder.append(identifier)
            activeTokens[identifier] = token
            activeRepeating.removeAll { $0 == identifier }
            if repeating {
                activeRepeating.append(identifier)
            }
            while activeOrder.count > MobileNotificationBounds.maxActiveTokens {
                let evicted = activeOrder.removeFirst()
                activeTokens.removeValue(forKey: evicted)
                activeRepeating.removeAll { $0 == evicted }
            }
        }

        mutating func removeActive(identifier: String, matchingToken: String? = nil) -> Bool {
            guard let existing = activeTokens[identifier] else { return false }
            if let matchingToken, existing != matchingToken { return false }
            activeTokens.removeValue(forKey: identifier)
            activeOrder.removeAll { $0 == identifier }
            activeRepeating.removeAll { $0 == identifier }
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

    /// The coordinator holds its mutation slot until the caller commits or
    /// invokes the undo, which also restores any token evicted at capacity.
    func stageActive(identifier: String, token: String, repeating: Bool = false) throws -> () throws -> Void {
        guard MobileNotificationBounds.validToken(identifier, maxBytes: MobileNotificationBounds.maxIdentifierBytes),
              MobileNotificationBounds.validToken(token, maxBytes: MobileNotificationBounds.maxIdentifierBytes) else {
            throw MobileServiceFailure.invalid
        }
        let previous = try read()
        var snapshot = previous
        snapshot.setActive(identifier: identifier, token: token, repeating: repeating)
        try write(snapshot)
        return {
            guard try self.read().activeTokens[identifier] == token else { return }
            try self.write(previous)
        }
    }

    func removeActive(identifier: String, matchingToken: String? = nil) throws {
        guard MobileNotificationBounds.validToken(identifier, maxBytes: MobileNotificationBounds.maxIdentifierBytes) else {
            throw MobileServiceFailure.invalid
        }
        var snapshot = try read()
        guard snapshot.removeActive(identifier: identifier, matchingToken: matchingToken) else { return }
        try write(snapshot)
    }

    func claimDelivery(identifier: String, token: String, claimKey: String, deliveryKey: String? = nil) -> ClaimOutcome {
        guard MobileNotificationBounds.validToken(identifier, maxBytes: MobileNotificationBounds.maxIdentifierBytes),
              MobileNotificationBounds.validToken(token, maxBytes: MobileNotificationBounds.maxIdentifierBytes),
              MobileNotificationBounds.validClaimKey(claimKey),
              deliveryKey.map(MobileNotificationBounds.validClaimKey) ?? true else {
            return .staleOrDuplicate
        }
        var snapshot: Snapshot
        do {
            snapshot = try read()
        } catch {
            return .storageFailed(matchedActive: false)
        }
        let isRepeating = snapshot.activeRepeating.contains(identifier)
        let effectiveKey = isRepeating ? (deliveryKey ?? claimKey) : claimKey
        guard snapshot.activeTokens[identifier] == token, !snapshot.claimed.contains(effectiveKey) else {
            return .staleOrDuplicate
        }
        if !isRepeating {
            _ = snapshot.removeActive(identifier: identifier, matchingToken: token)
        }
        snapshot.rememberClaim(effectiveKey)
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
              snapshot.activeRepeating.count <= MobileNotificationBounds.maxActiveTokens,
              Set(snapshot.activeRepeating).count == snapshot.activeRepeating.count,
              snapshot.activeRepeating.allSatisfy({
                  MobileNotificationBounds.validToken($0, maxBytes: MobileNotificationBounds.maxIdentifierBytes) &&
                  snapshot.activeTokens[$0] != nil
              }),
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

    let center: MobileNotificationCenter
    let store: MobileNotificationReplyStore
    let attachmentStore: MobileNotificationAttachmentStore
    let claimQueue: DispatchQueue
    private let tokenFactory: () -> String
    private let attachmentFactory: MobileNotificationBuilder.AttachmentFactory
    private let mutationQueue = MobileNotificationSerialQueue()

    init(center: MobileNotificationCenter,
         store: MobileNotificationReplyStore,
         attachmentStore: MobileNotificationAttachmentStore? = nil,
         claimQueue: DispatchQueue = DispatchQueue(label: "gofastr.native.notifications.claims", qos: .userInitiated),
         tokenFactory: @escaping () -> String = { UUID().uuidString.lowercased() },
         attachmentFactory: @escaping MobileNotificationBuilder.AttachmentFactory = MobileNotificationBuilder.defaultAttachmentFactory) {
        self.center = center
        self.store = store
        self.attachmentStore = attachmentStore ?? MobileNotificationAttachmentStore(
            directory: store.directory.appendingPathComponent("attachments", isDirectory: true)
        )
        self.claimQueue = claimQueue
        self.tokenFactory = tokenFactory
        self.attachmentFactory = attachmentFactory
        self.sweepOrphanedAttachments()
    }

    func sweepOrphanedAttachments(completion: (() -> Void)? = nil) {
        mutationQueue.enqueue { done in
            self.claimQueue.async {
                self.attachmentStore.sweepOrphans()
                if let completion {
                    DispatchQueue.main.async { completion() }
                }
                done()
            }
        }
    }

    func cancel(_ reminderID: String, completion: @escaping () -> Void) {
        mutationQueue.enqueue { done in
            self.removeSchedule(reminderID: reminderID) {
                DispatchQueue.main.async { completion() }
                done()
            }
        }
    }

    private func removeSchedule(reminderID: String, matchingToken: String? = nil, completion: @escaping () -> Void) {
        let identifier = MobileNotificationBounds.prefix + reminderID
        center.removePendingNotificationRequests(withIdentifiers: [identifier])
        center.removeDeliveredNotifications(withIdentifiers: [identifier])
        center.getNotificationCategories { existing in
            let updated = MobileNotificationBuilder.mergedCategories(existing: existing, reminderID: reminderID, category: nil)
            if updated.count != existing.count {
                self.center.setNotificationCategories(updated)
            }
            self.claimQueue.async {
                try? self.store.removeActive(identifier: reminderID, matchingToken: matchingToken)
                self.attachmentStore.sweepOrphans()
                completion()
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

    private static func triggerFailureResult(_ error: MobileNotificationTriggerError,
                                             identifier: String,
                                             afterAuthorization: Bool) -> MobileServiceResult {
        switch error {
        case .invalidSchedule:
            return MobileServiceResult(
                status: "failed",
                message: afterAuthorization ? "The chosen local time is no longer in the future." : "Choose a valid future local date and time.",
                identifier: identifier
            )
        case .unsupportedRepeat:
            return MobileServiceResult(
                status: "unsupported",
                message: "Unsupported reminder repeat interval.",
                identifier: identifier
            )
        case .delayedRepeatingStart:
            return MobileServiceResult(
                status: "unsupported",
                message: "Repeating reminders on iOS must start at the next matching local occurrence.",
                identifier: identifier
            )
        }
    }

    func schedule(_ request: MobileNotificationRequest,
                  requestBadgeAuthorization: Bool = true,
                  beginCommit: @escaping () -> Void = {},
                  cancellation: MobileNotificationScheduleCancellation = MobileNotificationScheduleCancellation(),
                  now: @escaping () -> Date = Date.init,
                  timeZone: TimeZone = .current,
                  completion: @escaping (MobileServiceResult) -> Void) {
        do { _ = try MobileNotificationBuilder.trigger(for: request, now: now(), timeZone: timeZone) }
        catch let error as MobileNotificationTriggerError {
            completion(Self.triggerFailureResult(error, identifier: request.identifier, afterAuthorization: false))
            return
        } catch {
            completion(MobileServiceResult(status: "failed", message: "Choose a valid future local date and time.", identifier: request.identifier))
            return
        }
        let startAuthorization: (MobileNotificationAttachment.Validated?) -> Void = { validatedAttachment in
            if cancellation.isCancelled {
                completion(MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: request.identifier))
                return
            }
            let includeBadge = requestBadgeAuthorization || request.badgeCount != nil
            self.center.requestAuthorization(includeBadge: includeBadge) { granted, error in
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
                        let trigger: UNCalendarNotificationTrigger
                        do { trigger = try MobileNotificationBuilder.trigger(for: request, now: now(), timeZone: timeZone) }
                        catch let error as MobileNotificationTriggerError {
                            completion(Self.triggerFailureResult(error, identifier: request.identifier, afterAuthorization: true))
                            return
                        } catch {
                            completion(MobileServiceResult(status: "failed", message: "The chosen local time is no longer in the future.", identifier: request.identifier))
                            return
                        }
                        let deliveryToken = self.tokenFactory()
                        let category = MobileNotificationBuilder.category(for: request)
                        beginCommit()
                        self.commitSchedule(
                            request: request,
                            deliveryToken: deliveryToken,
                            category: category,
                            trigger: trigger,
                            repeating: trigger.repeats,
                            validatedAttachment: validatedAttachment,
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
        if let attachment = request.attachment {
            DispatchQueue.global(qos: .userInitiated).async {
                if cancellation.isCancelled {
                    DispatchQueue.main.async {
                        completion(MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: request.identifier))
                    }
                    return
                }
                let result = Result { try attachment.validated() }
                DispatchQueue.main.async {
                    switch result {
                    case .success(let validated):
                        startAuthorization(validated)
                    case .failure(let error):
                        completion(MobileServiceResult(status: "failed", message: error.localizedDescription, identifier: request.identifier))
                    }
                }
            }
        } else {
            startAuthorization(nil)
        }
    }

    private func commitSchedule(request: MobileNotificationRequest,
                                deliveryToken: String,
                                category: UNNotificationCategory?,
                                trigger: UNNotificationTrigger,
                                repeating: Bool,
                                validatedAttachment: MobileNotificationAttachment.Validated?,
                                badgeDisabledMessage: String?,
                                cancellation: MobileNotificationScheduleCancellation,
                                completion: @escaping (MobileServiceResult) -> Void) {
        let reminderID = request.identifier
        let identifier = MobileNotificationBounds.prefix + reminderID
        mutationQueue.enqueue { done in
            let cancelled = MobileServiceResult(status: "cancelled", message: "Reminder scheduling cancelled.", identifier: reminderID)
            let settle: (MobileServiceResult) -> Void = { result in
                DispatchQueue.main.async { completion(result) }
                done()
            }
            if cancellation.isCancelled {
                settle(cancelled)
                return
            }
            self.center.getNotificationCategories { existing in
                let targetCategoryID = MobileNotificationBuilder.categoryIdentifier(for: reminderID)
                let previousCategory = existing.first(where: { $0.identifier == targetCategoryID })
                let updated = MobileNotificationBuilder.mergedCategories(existing: existing, reminderID: reminderID, category: category)
                let categoryChanged = category != nil || previousCategory != nil

                self.claimQueue.async {
                    if cancellation.isCancelled {
                        settle(cancelled)
                        return
                    }
                    self.attachmentStore.sweepOrphans()
                    var stagedURL: URL? = nil
                    var attachments: [UNNotificationAttachment] = []
                    if let validatedAttachment {
                        do {
                            let url = try self.attachmentStore.stage(validatedAttachment)
                            stagedURL = url
                            if cancellation.isCancelled {
                                self.attachmentStore.remove(url)
                                settle(cancelled)
                                return
                            }
                            let options = MobileNotificationBuilder.attachmentOptions(for: validatedAttachment.format)
                            let built = try self.attachmentFactory(MobileNotificationBounds.attachmentIdentifier, url, options)
                            attachments = [built]
                        } catch {
                            if let stagedURL {
                                self.attachmentStore.remove(stagedURL)
                            }
                            settle(MobileServiceResult(status: "failed", message: "The notification image attachment could not be prepared.", identifier: reminderID))
                            return
                        }
                    }
                    let cleanupStaged: () -> Void = {
                        if let stagedURL {
                            self.attachmentStore.remove(stagedURL)
                        }
                    }
                    let undo: () throws -> Void
                    do {
                        undo = try self.store.stageActive(identifier: reminderID, token: deliveryToken, repeating: repeating)
                    } catch {
                        cleanupStaged()
                        settle(MobileServiceResult(status: "failed", message: "The reminder state could not be saved.", identifier: reminderID))
                        return
                    }
                    if cancellation.isCancelled {
                        cleanupStaged()
                        try? undo()
                        settle(cancelled)
                        return
                    }
                    let content = MobileNotificationBuilder.content(for: request, token: deliveryToken, attachments: attachments)
                    let notification = UNNotificationRequest(identifier: identifier, content: content, trigger: trigger)
                    if categoryChanged {
                        self.center.setNotificationCategories(updated)
                    }
                    // Keep the mutation slot until add and any cleanup finish.
                    // A later schedule must see the last committed reminder.
                    self.center.add(notification) { addError in
                        if let addError {
                            func restoreStore() {
                                self.claimQueue.async {
                                    cleanupStaged()
                                    try? undo()
                                    let result = cancellation.isCancelled ? cancelled : MobileServiceResult(
                                        status: "failed", message: addError.localizedDescription, permission: "granted", identifier: reminderID)
                                    settle(result)
                                }
                            }
                            if categoryChanged {
                                self.center.getNotificationCategories { latest in
                                    self.center.setNotificationCategories(MobileNotificationBuilder.mergedCategories(
                                        existing: latest, reminderID: reminderID, category: previousCategory))
                                    restoreStore()
                                }
                            } else {
                                restoreStore()
                            }
                        } else if cancellation.isCancelled {
                            self.removeSchedule(reminderID: reminderID, matchingToken: deliveryToken) {
                                cleanupStaged()
                                settle(cancelled)
                            }
                        } else if stagedURL != nil {
                            self.claimQueue.async {
                                cleanupStaged()
                                settle(MobileServiceResult(status: "completed", message: badgeDisabledMessage,
                                                           permission: "granted", identifier: reminderID))
                            }
                        } else {
                            settle(MobileServiceResult(status: "completed", message: badgeDisabledMessage,
                                                       permission: "granted", identifier: reminderID))
                        }
                    }
                }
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
        let deliveryKey = MobileNotificationReplyStore.claimKey(
            requestIdentifier: requestIdentifier,
            deliveryDate: deliveryDate,
            token: token,
            actionID: ""
        )
        mutationQueue.enqueue { done in
            self.claimQueue.async {
                defer { done() }
                let claimed = self.store.claimDelivery(identifier: reminderID, token: token, claimKey: claimKey, deliveryKey: deliveryKey)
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
}
