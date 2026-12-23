import Foundation

/// Opens the mail or message composer, or the dialer, for the person to review.
struct MobileSystemHandoffRequest: Codable {
    enum Operation: String, Codable, CaseIterable {
        case mail, sms, dial

        var scheme: String {
            switch self {
            case .mail: return "mailto"
            case .sms: return "sms"
            case .dial: return "tel"
            }
        }
    }

    let operation: Operation
    var recipient: String? = nil
    var number: String? = nil
    var subject: String? = nil
    var body: String? = nil

    /// The operations with an installed app. iOS answers only for the schemes
    /// listed under LSApplicationQueriesSchemes in Info.plist.
    static func operations(canOpen: (URL) -> Bool) -> [String] {
        Operation.allCases.filter { operation in
            URL(string: operation.scheme + ":").map(canOpen) == true
        }.map(\.rawValue)
    }

    func validate() throws {
        guard url != nil else { throw MobileServiceFailure.invalid }
    }

    func perform(open: (URL, @escaping (Bool) -> Void) -> Void, completion: @escaping (MobileServiceResult) -> Void) {
        guard let url else {
            completion(MobileServiceResult(status: "failed", message: "The composer or dialer could not be opened."))
            return
        }
        open(url) { accepted in
            completion(accepted ? MobileServiceResult(status: "completed", message: "iOS accepted the handoff.")
                : MobileServiceResult(status: "unsupported", message: "No app can open this composer or dialer."))
        }
    }

    var url: URL? {
        let recipient = recipient ?? "", number = number ?? "", subject = subject ?? "", body = body ?? ""
        guard Self.plain(subject, maximum: 256), Self.plain(body, maximum: 4096) else { return nil }
        switch operation {
        case .mail:
            guard number.isEmpty, recipient.isEmpty || Self.mailbox(recipient) else { return nil }
            let fields = [("subject", subject), ("body", body)].filter { !$0.1.isEmpty }
                .map { $0.0 + "=" + Self.encode($0.1) }
            return URL(string: "mailto:" + Self.encode(recipient, keeping: "@")
                + (fields.isEmpty ? "" : "?" + fields.joined(separator: "&")))
        case .sms:
            guard recipient.isEmpty, subject.isEmpty, number.isEmpty || Self.phone(number) else { return nil }
            // Messages reads the text after "&", also without a number.
            return URL(string: "sms:" + number + (body.isEmpty ? "" : "&body=" + Self.encode(body)))
        case .dial:
            guard recipient.isEmpty, subject.isEmpty, body.isEmpty, Self.phone(number) else { return nil }
            return URL(string: "tel:" + number)
        }
    }

    private static func plain(_ value: String, maximum: Int) -> Bool {
        value.utf8.count <= maximum && !value.unicodeScalars.contains(where: { $0.properties.generalCategory == .control })
    }

    private static func phone(_ value: String) -> Bool {
        matches(value, "\\+?[0-9]{1,15}")
    }

    private static func mailbox(_ value: String) -> Bool {
        guard value.utf8.count <= 254, let at = value.firstIndex(of: "@"), value[..<at].utf8.count <= 64 else { return false }
        return matches(value, "[a-zA-Z0-9_+-]+(\\.[a-zA-Z0-9_+-]+)*@([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\\.)+[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?")
    }

    private static func matches(_ value: String, _ pattern: String) -> Bool {
        value.range(of: "\\A(?:" + pattern + ")\\z", options: .regularExpression) != nil
    }

    private static func encode(_ value: String, keeping extra: String = "") -> String {
        let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~" + extra)
        return value.addingPercentEncoding(withAllowedCharacters: unreserved) ?? ""
    }
}
