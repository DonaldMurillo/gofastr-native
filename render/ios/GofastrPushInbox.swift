import CryptoKit
import Foundation

struct MobilePushMessage: Codable, Equatable {
    let identifier: String
    let title: String?
    let body: String?
    let route: String?

    static func validIdentifier(_ value: String) -> Bool {
        value.utf8.count == 32 && value.allSatisfy { "0123456789abcdef".contains($0) }
    }

    private static func validBody(_ value: String) -> Bool {
        value.utf8.count <= 4096 && !value.utf8.contains(0)
    }

    func validate() throws {
        guard Self.validIdentifier(identifier),
              title.map({ !$0.isEmpty && MobileWidgetSnapshot.text($0, maximum: 200) }) ?? true,
              body.map({ !$0.isEmpty && Self.validBody($0) }) ?? true,
              route.map(MobileWidgetSnapshot.localRoute) ?? true,
              title != nil || body != nil || route != nil else { throw MobileServiceFailure.invalid }
    }

    init?(identifier: String, title: String, body: String, route: String?) {
        self.identifier = identifier
        self.title = !title.isEmpty && MobileWidgetSnapshot.text(title, maximum: 200) ? title : nil
        self.body = !body.isEmpty && Self.validBody(body) ? body : nil
        self.route = route
        guard self.title != nil || self.body != nil || self.route != nil else { return nil }
    }
}

/// The notification-center delegate and scene connection project notifications
/// onto the same bounded fields before the event leaves the callback.
struct MobileNotificationObservation {
    enum Callback { case foreground, defaultTap }

    let tapRoute: String?
    let presentsInForeground: Bool
    let inboxMessage: MobilePushMessage?

    init(_ callback: Callback, remote: Bool, pushEnabled: Bool, requestIdentifier: String, date: Date, title: String, body: String, userInfo: [AnyHashable: Any]) {
        let route = MobilePushRoute.route(remote: remote, identifier: requestIdentifier, userInfo: userInfo)
        tapRoute = callback == .defaultTap ? route : nil
        presentsInForeground = callback == .foreground && (route != nil || (!remote && requestIdentifier.hasPrefix("gofastr.notification.")))
        if remote && pushEnabled {
            // Use the system's delivery identity. Including the notification date
            // distinguishes later deliveries that reuse a collapse identifier.
            let identity = "\(date.timeIntervalSinceReferenceDate.bitPattern):\(requestIdentifier)"
            let digest = SHA256.hash(data: Data(identity.utf8))
            let identifier = digest.prefix(16).map { String(format: "%02x", $0) }.joined()
            inboxMessage = MobilePushMessage(identifier: identifier, title: title, body: body, route: route)
        } else {
            inboxMessage = nil
        }
    }
}

/// Access from the push adapter's serial worker. Each atomic snapshot commits
/// the queue and recent delivery identifiers together.
struct MobilePushInbox {
    static let capacity = 32
    static let recentCapacity = 128
    private static let maximumBytes = 1_048_576
    let directory: URL

    private var file: URL { directory.appendingPathComponent("inbox.json") }

    private struct Snapshot: Codable {
        var messages: [MobilePushMessage] = []
        var recent: [String] = []

        mutating func remember(_ identifier: String) {
            recent.removeAll { $0 == identifier }
            recent.append(identifier)
            if recent.count > MobilePushInbox.recentCapacity { recent.removeFirst() }
        }
    }

    func perform(_ request: MobilePushRequest) throws -> MobilePushMessage? {
        try request.validate()
        switch request.operation {
        case "next": return try next()
        case "acknowledge":
            try acknowledge(request.identifier ?? "")
            return nil
        default: throw MobileServiceFailure.invalid
        }
    }

    func append(_ message: MobilePushMessage) throws {
        try message.validate()
        var snapshot = try read()
        guard !snapshot.recent.contains(message.identifier),
              !snapshot.messages.contains(where: { $0.identifier == message.identifier }) else { return }
        snapshot.messages.append(message)
        if snapshot.messages.count > Self.capacity { snapshot.messages.removeFirst() }
        snapshot.remember(message.identifier)
        try write(snapshot)
    }

    func next() throws -> MobilePushMessage? {
        try read().messages.first
    }

    func acknowledge(_ identifier: String) throws {
        guard MobilePushMessage.validIdentifier(identifier) else { throw MobileServiceFailure.invalid }
        var snapshot = try read()
        guard let index = snapshot.messages.firstIndex(where: { $0.identifier == identifier }) else { return }
        snapshot.messages.remove(at: index)
        snapshot.remember(identifier)
        try write(snapshot)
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
        guard snapshot.messages.count <= Self.capacity, snapshot.recent.count <= Self.recentCapacity,
              snapshot.recent.allSatisfy(MobilePushMessage.validIdentifier) else { throw MobileServiceFailure.invalid }
        for message in snapshot.messages { try message.validate() }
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
