import Foundation

struct MobilePushRequest: Codable {
    let operation: String
    var identifier: String? = nil
    func validate() throws {
        switch operation {
        case "register", "unregister", "status", "next":
            guard (identifier ?? "").isEmpty else { throw MobileServiceFailure.invalid }
        case "acknowledge":
            guard MobilePushMessage.validIdentifier(identifier ?? "") else { throw MobileServiceFailure.invalid }
        default: throw MobileServiceFailure.invalid
        }
    }
    func accept(_ state: MobilePushState) throws {
        try validate()
        guard state.provider == nil || state.provider == "apns",
              ["notDetermined", "denied", "authorized", "provisional", "ephemeral"].contains(state.permission),
              state.environment == nil || ["development", "production", ""].contains(state.environment!),
              operation != "unregister" || !state.registered,
              state.registered || (state.token ?? "").isEmpty else { throw MobileServiceFailure.invalid }
        let token = state.token ?? ""
        guard token.isEmpty || (["register", "status"].contains(operation) && token.utf8.count >= 2 && token.utf8.count <= 512 && token.utf8.count % 2 == 0 && token.allSatisfy({ "0123456789abcdef".contains($0) })) else { throw MobileServiceFailure.invalid }
        if let message = state.message {
            guard operation == "next" else { throw MobileServiceFailure.invalid }
            try message.validate()
        }
    }
}

struct MobilePushState: Codable {
    let permission: String
    let registered: Bool
    var token: String?
    var environment: String?
    /// The service that issued token; always APNs on iOS.
    var provider: String? = "apns"
    var message: MobilePushMessage? = nil

    static func environment(profile: Data) -> String? {
        guard profile.count <= 4_194_304,
              let start = profile.range(of: Data("<?xml".utf8)),
              let end = profile.range(of: Data("</plist>".utf8), in: start.lowerBound..<profile.endIndex),
              let root = try? PropertyListSerialization.propertyList(from: profile[start.lowerBound..<end.upperBound], format: nil) as? [String: Any],
              let entitlements = root["Entitlements"] as? [String: Any],
              let value = entitlements["aps-environment"] as? String,
              ["development", "production"].contains(value) else { return nil }
        return value
    }
}

final class MobileNotificationRouteQueue {
    private(set) var pending: String?
    private var recentRemoteTaps: [String] = []

    func enqueue(_ route: String, remoteIdentifier: String? = nil) {
        if let remoteIdentifier {
            // The scene and notification-center callbacks can observe the same tap.
            guard !recentRemoteTaps.contains(remoteIdentifier) else { return }
            recentRemoteTaps.append(remoteIdentifier)
            if recentRemoteTaps.count > MobilePushInbox.recentCapacity { recentRemoteTaps.removeFirst() }
        }
        pending = route
    }

    func flush(_ openRoute: ((String) -> Bool)?) {
        guard let route = pending, openRoute?(route) == true else { return }
        pending = nil
    }
}

enum MobilePushRoute {
    static func route(remote: Bool, identifier: String, userInfo: [AnyHashable: Any]) -> String? {
        guard remote || identifier.hasPrefix("gofastr.notification."),
              let route = userInfo["gofastr.route"] as? String,
              (remote ? MobileWidgetSnapshot.localRoute(route) : MobileNotificationRequest.localRoute(route)) else { return nil }
        return route
    }
}

struct MobileServiceRequest: Codable {
    let id: String
    let notification: MobileNotificationRequest?
    let share: MobileShareRequest?
    var print: MobilePrintRequest? = nil
    var browser: MobileBrowserRequest? = nil
    var openURL: MobileOpenURLRequest? = nil
    var appSettings: MobileAppSettingsRequest? = nil
    var keepAwake: MobileKeepAwakeRequest? = nil
    var orientation: MobileScreenOrientationRequest? = nil
    var statusBar: MobileStatusBarRequest? = nil
    var brightness: MobileWindowBrightnessRequest? = nil
    var bluetoothLE: MobileBluetoothLERequest? = nil
    var mediaControls: MobileMediaControlsRequest? = nil
    var handoff: MobileSystemHandoffRequest? = nil
    let clipboard: MobileClipboardRequest?
    let audio: MobileAudioRequest?
    var audioRoute: MobileAudioRouteSelectionRequest? = nil
    let incomingShare: MobileIncomingShareRequest?
    let secureStorage: MobileSecureStorageRequest?
    var deviceInfo: MobileDeviceInfoRequest? = nil
    var network: MobileNetworkRequest? = nil
    var speech: MobileSpeechRequest? = nil
    let location: MobileLocationRequest?
    var calendar: MobileCalendarRequest? = nil
    let widget: MobileWidgetRequest?
    var quickActions: MobileQuickActionsRequest? = nil
    var spotlight: MobileSpotlightRequest? = nil
    let contacts: MobileContactsRequest?
    let authentication: MobileAuthenticationRequest?
    var passkey: MobilePasskeyRequest? = nil
    var nfc: MobileNFCRequest? = nil
    let refresh: MobileRefreshRequest?
    var backgroundJob: MobileBackgroundJobRequest? = nil
    var push: MobilePushRequest? = nil
    var iap: MobileIAPRequest?
    let commit: Bool?
    var scan: MobileScanRequest? = nil
    var ar: MobileARRequest? = nil
    var storeReview: MobileStoreReviewRequest? = nil
    /// A service extension operation. The key is "extension" on the wire.
    var `extension`: MobileServiceExtensionOperation? = nil

    func validate() throws {
        guard !id.isEmpty, id.utf8.count <= 256, !id.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains),
              [deviceInfo != nil, network != nil, speech != nil, push != nil, browser != nil, openURL != nil, appSettings != nil, keepAwake != nil, orientation != nil, statusBar != nil, brightness != nil, bluetoothLE != nil, mediaControls != nil, handoff != nil, contacts != nil, notification != nil, share != nil, print != nil, clipboard != nil, audio != nil, audioRoute != nil, incomingShare != nil, secureStorage != nil, widget != nil, quickActions != nil, spotlight != nil, location != nil, scan != nil, ar != nil, storeReview != nil, authentication != nil, passkey != nil, nfc != nil, calendar != nil, refresh != nil, backgroundJob != nil, iap != nil, `extension` != nil].filter({ $0 }).count == 1 else {
            throw MobileServiceFailure.invalid
        }
        try contacts?.validate()
        try notification?.validate()
        try share?.validate()
        if let print {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try print.validate()
        }
        try browser?.validate()
        try openURL?.validate()
        try appSettings?.validate()
        try keepAwake?.validate()
        if let orientation {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try orientation.validate()
        }
        if let statusBar {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try statusBar.validate()
        }
        if let brightness {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try brightness.validate()
        }
        if let bluetoothLE {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try bluetoothLE.validate()
        }
        if let mediaControls {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try mediaControls.validate()
        }
        if let handoff {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try handoff.validate()
        }
        try clipboard?.validate()
        try audio?.validate()
        if let audioRoute {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try audioRoute.validate()
        }
        try incomingShare?.validate()
        try secureStorage?.validate()
        try location?.validate()
        if let widget {
            if !(widget.snapshot?.actions ?? []).isEmpty {
                guard commit != true else { throw MobileServiceFailure.invalid }
            }
            try widget.validate()
        }
        if let quickActions {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try quickActions.validate()
        }
        if let spotlight {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try spotlight.validate()
        }
        try deviceInfo?.validate()
        try network?.validate()
        try speech?.validate()
        try scan?.validate()
        try authentication?.validate()
        if let passkey {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try passkey.validate()
        }
        if let nfc {
            guard commit != true else { throw MobileServiceFailure.invalid }
            try nfc.validate()
        }
        try calendar?.validate()
        try refresh?.validate()
        try backgroundJob?.validate()
        try push?.validate()
        try iap?.validate()
        try storeReview?.validate()
        try `extension`?.validate()
    }
}

struct MobileAppSettingsResult: Codable {
    let handedOff: Bool
}

struct MobileAppSettingsRequest: Codable {
    let operation: String

    func validate() throws {
        guard operation == "open-app" else { throw MobileServiceFailure.unsupported }
    }

    func perform(canPresent: Bool, open: (@escaping (Bool) -> Void) -> Void,
                 completion: @escaping (MobileServiceResult) -> Void) {
        guard operation == "open-app" else {
            completion(MobileServiceResult(status: "unsupported"))
            return
        }
        guard canPresent else {
            completion(MobileServiceResult(status: "cancelled"))
            return
        }
        open { accepted in
            completion(accepted
                ? MobileServiceResult(status: "completed", appSettings: MobileAppSettingsResult(handedOff: true))
                : MobileServiceResult(status: "failed", message: "iOS could not open app settings."))
        }
    }
}

struct MobileBrowserRequest: Codable {
    let url: String
    let readerMode: Bool?
    let dismissLabel: String?

    func validate() throws {
        guard url.utf8.count <= 2048,
              !url.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) || CharacterSet.whitespacesAndNewlines.contains($0) }),
              let parts = URLComponents(string: url), ["http", "https"].contains(parts.scheme ?? ""),
              let host = parts.host, !host.isEmpty, parts.user == nil, parts.password == nil,
              parts.url != nil, ["", "done", "close", "cancel"].contains(dismissLabel ?? "") else { throw MobileServiceFailure.invalid }
    }
}

struct MobileAuthenticationRequest: Codable {
    let operation: String
    let nonce: String?
    let authorizationURL: String?
    let redirectURI: String?
    let state: String?
    let preferEphemeralSession: Bool?

    private static func url(_ raw: String?, limit: Int = 8192) -> URLComponents? {
        guard let raw, token(raw, limit: limit), !raw.contains("#"), !raw.contains("\\"),
              let value = URLComponents(string: raw), value.scheme != nil,
              value.user == nil, value.password == nil else { return nil }
        return value
    }

    static func token(_ value: String?, limit: Int) -> Bool {
        guard let value, !value.isEmpty, value.utf8.count <= limit else { return false }
        return !value.unicodeScalars.contains(where: CharacterSet.controlCharacters.union(.whitespacesAndNewlines).contains)
    }

    var redirect: URLComponents? {
        guard let value = Self.url(redirectURI), let scheme = value.scheme?.lowercased(),
              !["http", "https", "file"].contains(scheme), value.port == nil, value.query == nil,
              value.path.hasPrefix("/") else { return nil }
        return value
    }

    var authorize: URL? {
        guard let value = Self.url(authorizationURL), value.scheme?.lowercased() == "https",
              let host = value.host, !host.isEmpty else { return nil }
        return value.url
    }

    func validate() throws {
        switch operation {
        case "apple":
            if Self.token(nonce, limit: 512), authorizationURL == nil, redirectURI == nil, state == nil, preferEphemeralSession != true { return }
        case "oauth":
            if nonce == nil, authorize != nil, redirect != nil, Self.token(state, limit: 512) { return }
        default: break
        }
        throw MobileServiceFailure.invalid
    }

    func acceptCallback(_ url: URL) -> MobileAuthenticationResult? {
        guard let expected = redirect, let state,
              let callback = Self.url(url.absoluteString, limit: 32768),
              callback.scheme?.lowercased() == expected.scheme?.lowercased(),
              callback.host?.lowercased() == expected.host?.lowercased(),
              callback.port == nil, callback.percentEncodedPath == expected.percentEncodedPath,
              let items = callback.queryItems, !items.contains(where: { $0.name == "error" }) else { return nil }
        let states = items.filter { $0.name == "state" }
        let codes = items.filter { $0.name == "code" }
        guard states.count == 1, let returned = states[0].value, returned.utf8.elementsEqual(state.utf8),
              codes.count == 1, let code = codes[0].value, Self.token(code, limit: 8192) else { return nil }
        return MobileAuthenticationResult(authorizationCode: code, state: state)
    }
}

struct MobileAuthenticationResult: Codable {
    let authorizationCode: String
    var identityToken: String?
    var user: String?
    var state: String?
}

enum MobileServiceBounds {
    static let maximumBytes = 1_048_576
    static let maximumText = 65_536
    static let maximumJSON = 4_194_304

    static func bytes(_ file: MobileFileExport, maximum: Int = maximumBytes) throws -> Data {
        guard maximum > 0, maximum <= maximumBytes,
              file.data.utf8.count <= ((maximum + 2) / 3) * 4,
              let bytes = Data(base64Encoded: file.data), bytes.count <= maximum else { throw MobileServiceFailure.tooLarge }
        guard !file.name.isEmpty, file.name.utf8.count <= 200,
              ![".", ".."].contains(file.name), !file.name.contains("/"), !file.name.contains("\\"),
              !file.name.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains),
              file.mediaType.contains("/"), file.mediaType.utf8.count <= 128,
              !file.mediaType.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains) else { throw MobileServiceFailure.invalid }
        return bytes
    }

    static func read(_ url: URL, maximum: Int) throws -> Data {
        precondition(!Thread.isMainThread)
        guard (1...maximumBytes).contains(maximum), url.isFileURL else { throw MobileServiceFailure.invalid }
        let handle = try FileHandle(forReadingFrom: url)
        defer { try? handle.close() }
        let bytes = try handle.read(upToCount: maximum + 1) ?? Data()
        guard bytes.count <= maximum else { throw MobileServiceFailure.tooLarge }
        guard !bytes.isEmpty else { throw MobileServiceFailure.invalid }
        return bytes
    }
}

enum MobileServiceFailure: LocalizedError {
    case invalid, tooLarge, unsupported

    var errorDescription: String? {
        switch self {
        case .invalid: return "The device service request or audio data is invalid."
        case .tooLarge: return "The device service exceeds its size or duration limit."
        case .unsupported: return "This device cannot perform the requested service."
        }
    }
}

struct MobileNotificationRequest: Codable {
    let operation: String
    let identifier: String
    let title: String?
    let body: String?
    let route: String?
    let date: String?
    let time: String?
    var `repeat`: String? = nil
    var actions: [MobileNotificationAction]? = nil
    var badgeCount: Int? = nil
    var attachment: MobileNotificationAttachment? = nil

    func repeatInterval() throws -> MobileNotificationRepeat? {
        guard let `repeat`, !`repeat`.isEmpty else { return nil }
        guard let parsed = MobileNotificationRepeat(rawValue: `repeat`) else {
            throw MobileServiceFailure.unsupported
        }
        return parsed
    }

    func validate() throws {
        guard ["schedule", "cancel", "status"].contains(operation),
              MobileNotificationBounds.validToken(identifier, maxBytes: MobileNotificationBounds.maxIdentifierBytes) else { throw MobileServiceFailure.invalid }
        if operation == "schedule" {
            guard let title, !title.isEmpty, title.utf8.count <= 200,
                  !title.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }),
                  (body ?? "").utf8.count <= 65_536, !(body ?? "").contains("\0"),
                  let route, Self.localRoute(route), date != nil, time != nil else { throw MobileServiceFailure.invalid }
            _ = try repeatInterval()
            if let badgeCount {
                guard (0...MobileNotificationBounds.maxBadgeCount).contains(badgeCount) else { throw MobileServiceFailure.invalid }
            }
            if let actions {
                guard actions.count <= MobileNotificationBounds.maxActions else { throw MobileServiceFailure.invalid }
                var seen = Set<String>()
                for action in actions {
                    guard seen.insert(action.id).inserted else { throw MobileServiceFailure.invalid }
                    try action.validate()
                }
            }
            try attachment?.validate()
        } else if [title, body, route, date, time, `repeat`].contains(where: { !($0 ?? "").isEmpty }) ||
            !(actions ?? []).isEmpty || badgeCount != nil || attachment != nil {
            throw MobileServiceFailure.invalid
        }
    }

    static func localRoute(_ route: String) -> Bool {
        guard route.hasPrefix("/"), !route.hasPrefix("//"), route.utf8.count <= 4_096,
              !route.contains(" "), !route.contains("\\"), !route.contains("#"),
              !route.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }),
              let parts = URLComponents(string: route), parts.scheme == nil, parts.host == nil else { return false }
        let path = parts.path
        guard !path.contains("//"), !path.contains("?"), !path.contains("#"), !path.contains("\\"),
              !path.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) else { return false }
        if path.split(separator: "/").contains(where: { $0 == "." || $0 == ".." }) { return false }
        if let query = parts.query, query.unicodeScalars.contains(where: { $0.properties.generalCategory == .control }) { return false }
        return true
    }

    func scheduledDate(now: Date = Date(), timeZone: TimeZone = .current) throws -> Date {
        guard let date, let time,
              date.count == 10, time.count == 5,
              date.utf8.allSatisfy({ (48...57).contains($0) || $0 == 45 }),
              time.utf8.allSatisfy({ (48...57).contains($0) || $0 == 58 }) else { throw MobileServiceFailure.invalid }
        let dateParts = date.split(separator: "-", omittingEmptySubsequences: false)
        let timeParts = time.split(separator: ":", omittingEmptySubsequences: false)
        guard dateParts.map(\.count) == [4, 2, 2], timeParts.map(\.count) == [2, 2],
              let year = Int(dateParts[0]), let month = Int(dateParts[1]), let day = Int(dateParts[2]),
              let hour = Int(timeParts[0]), let minute = Int(timeParts[1]),
              (1...9999).contains(year), (1...12).contains(month), (1...31).contains(day),
              (0...23).contains(hour), (0...59).contains(minute) else { throw MobileServiceFailure.invalid }
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = timeZone
        let components = DateComponents(timeZone: timeZone, year: year, month: month, day: day, hour: hour, minute: minute, second: 0)
        guard let value = calendar.date(from: components), value > now else { throw MobileServiceFailure.invalid }
        let actual = calendar.dateComponents([.year, .month, .day, .hour, .minute], from: value)
        guard actual.year == year, actual.month == month, actual.day == day,
              actual.hour == hour, actual.minute == minute else { throw MobileServiceFailure.invalid }
        return value
    }
}

struct MobileShareRequest: Codable {
    let title: String?
    let text: String?
    let files: [MobileFileExport]?

    func validate() throws {
        guard (title ?? "").utf8.count <= 200,
              !(title ?? "").unicodeScalars.contains(where: CharacterSet.controlCharacters.contains),
              (text ?? "").utf8.count <= MobileServiceBounds.maximumText,
              !(text ?? "").contains("\0"),
              (files ?? []).count <= 4,
              !(text ?? "").isEmpty || !(files ?? []).isEmpty else { throw MobileServiceFailure.invalid }
        var total = 0
        for file in files ?? [] {
            total += try MobileServiceBounds.bytes(file).count
            guard total <= MobileServiceBounds.maximumBytes else { throw MobileServiceFailure.tooLarge }
        }
    }

    func prepare() throws -> (URL, [URL]) {
        precondition(!Thread.isMainThread)
        try validate()
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent("gofastr-share-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        do {
            var names = Set<String>()
            var urls: [URL] = []
            for (index, file) in (files ?? []).enumerated() {
                let sanitized = MobileFileAccess.sanitizedName(file.name)
                var name = sanitized
                var suffix = index + 1
                while !names.insert(name.lowercased()).inserted { name = "\(suffix)-\(sanitized)"; suffix += 1 }
                let url = directory.appendingPathComponent(name, isDirectory: false)
                try MobileServiceBounds.bytes(file).write(to: url, options: .atomic)
                try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
                urls.append(url)
            }
            return (directory, urls)
        } catch {
            try? FileManager.default.removeItem(at: directory)
            throw error
        }
    }
}

struct MobileAudioRequest: Codable {
    let title: String?
    let maxSeconds: Int?
    let maxBytes: Int?

    var seconds: Int { (maxSeconds ?? 0) == 0 ? 60 : maxSeconds! }
    var bytes: Int { (maxBytes ?? 0) == 0 ? MobileServiceBounds.maximumBytes : maxBytes! }

    func validate() throws {
        guard (1...60).contains(seconds), (1...MobileServiceBounds.maximumBytes).contains(bytes),
              let title, !title.isEmpty, title.utf8.count <= 200,
              !title.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains) else { throw MobileServiceFailure.invalid }
    }

    func accept(_ file: MobileFileExport, durationMillis: Int) throws {
        try validate()
        guard (1...(seconds * 1_000)).contains(durationMillis) else { throw MobileServiceFailure.invalid }
        let content = try MobileServiceBounds.bytes(file, maximum: bytes)
        guard Self.hasAudioSignature(content, mediaType: file.mediaType) else { throw MobileServiceFailure.invalid }
    }

    static func hasAudioSignature(_ data: Data, mediaType: String) -> Bool {
        let bytes = [UInt8](data)
        func contains(_ text: String, at offset: Int) -> Bool {
            let signature = Array(text.utf8)
            return bytes.count >= offset + signature.count && Array(bytes[offset..<(offset + signature.count)]) == signature
        }
        func integer(_ offset: Int, littleEndian: Bool = false) -> Int {
            guard offset >= 0, offset + 4 <= bytes.count else { return -1 }
            let chunk = Array(bytes[offset..<(offset + 4)])
            let ordered = littleEndian ? Array(chunk.reversed()) : chunk
            return ordered.reduce(0) { ($0 << 8) | Int($1) }
        }
        let parts = mediaType.lowercased().split(separator: ";").map { $0.trimmingCharacters(in: .whitespaces) }
        if parts.dropFirst().contains(where: { !["codecs=opus", "codecs=\"opus\"", "codecs=mp4a.40.2", "codecs=\"mp4a.40.2\""].contains($0) }) { return false }
        switch parts.first ?? "" {
        case "audio/mp4", "audio/x-m4a":
            var offset = 0
            var brand = false
            var codec = false
            var payload = false
            while offset + 8 <= bytes.count {
                let length = integer(offset)
                guard length >= 8, length <= bytes.count - offset else { return false }
                if contains("ftyp", at: offset + 4) {
                    guard length >= 16, length % 4 == 0 else { return false }
                    for position in stride(from: offset + 8, to: offset + length, by: 4) where position != offset + 12 {
                        if ["M4A ", "mp42", "isom", "iso2"].contains(where: { contains($0, at: position) }) { brand = true }
                    }
                }
                if contains("moov", at: offset + 4) { codec = data.subdata(in: (offset + 8)..<(offset + length)).range(of: Data("mp4a".utf8)) != nil }
                if contains("mdat", at: offset + 4) { payload = length > 8 }
                offset += length
            }
            return offset == bytes.count && brand && codec && payload
        case "audio/aac":
            var offset = 0
            while offset < bytes.count {
                guard offset + 7 <= bytes.count, bytes[offset] == 0xff, bytes[offset + 1] & 0xf6 == 0xf0,
                      bytes[offset + 2] >> 2 & 15 <= 12 else { return false }
                let header = bytes[offset + 1] & 1 == 0 ? 9 : 7
                let length = Int(bytes[offset + 3] & 3) << 11 | Int(bytes[offset + 4]) << 3 | Int(bytes[offset + 5] >> 5)
                guard length > header, length <= bytes.count - offset else { return false }
                offset += length
            }
            return !bytes.isEmpty
        case "audio/wav", "audio/x-wav", "audio/wave":
            guard bytes.count >= 44, contains("RIFF", at: 0), contains("WAVE", at: 8), integer(4, littleEndian: true) + 8 == bytes.count else { return false }
            var offset = 12
            var format = false
            var payload = false
            var alignment = 0
            while offset + 8 <= bytes.count {
                let length = integer(offset + 4, littleEndian: true)
                guard length >= 0, length <= bytes.count - offset - 8 else { return false }
                if contains("fmt ", at: offset) {
                    guard length >= 16 else { return false }
                    let encoding = Int(bytes[offset + 8]) | Int(bytes[offset + 9]) << 8
                    let channels = Int(bytes[offset + 10]) | Int(bytes[offset + 11]) << 8
                    let bits = Int(bytes[offset + 22]) | Int(bytes[offset + 23]) << 8
                    alignment = Int(bytes[offset + 20]) | Int(bytes[offset + 21]) << 8
                    format = [1, 3].contains(encoding) && (1...2).contains(channels) && (8...32).contains(bits) && bits % 8 == 0 && alignment == channels * bits / 8 && integer(offset + 12, littleEndian: true) > 0
                }
                if contains("data", at: offset) { payload = format && alignment > 0 && length > 0 && length % alignment == 0 }
                offset += 8 + length + length % 2
            }
            return offset == bytes.count && format && payload
        case "audio/ogg", "application/ogg":
            var offset = 0
            var first = true
            var payload = false
            while offset < bytes.count {
                guard offset + 27 <= bytes.count, contains("OggS", at: offset), bytes[offset + 4] == 0 else { return false }
                let segments = Int(bytes[offset + 26])
                let start = offset + 27 + segments
                guard start <= bytes.count else { return false }
                let size = bytes[(offset + 27)..<start].reduce(0) { $0 + Int($1) }
                guard size > 0, size <= bytes.count - start else { return false }
                if first {
                    guard bytes[offset + 5] & 2 != 0, size >= 19, contains("OpusHead", at: start), bytes[start + 8] == 1, (1...2).contains(bytes[start + 9]) else { return false }
                    first = false
                } else if !contains("OpusTags", at: start) { payload = true }
                offset = start + size
            }
            return !first && payload
        case "audio/webm":
            return bytes.count > 32 && Array(bytes.prefix(4)) == [0x1a, 0x45, 0xdf, 0xa3] && data.range(of: Data("webm".utf8)) != nil && data.range(of: Data("OpusHead".utf8)) != nil && data.range(of: Data([0x18, 0x53, 0x80, 0x67])) != nil
        default: return false
        }
    }
}

struct MobileAudioDocument: Codable, Equatable {
    let file: MobileFileExport
    let durationMillis: Int

    func validatedBytes() throws -> Data {
        try MobileAudioRequest(title: "Playback", maxSeconds: nil, maxBytes: nil).accept(file, durationMillis: durationMillis)
        return try MobileServiceBounds.bytes(file)
    }
}

struct MobileServiceResult: Codable {
    let status: String
    var message: String?
    var permission: String?
    var identifier: String?
    var file: MobileFileExport?
    var durationMillis: Int?
    var incomingShare: MobileIncomingShareItem?
    var secureStorage: MobileSecureStorageResult?
    var location: MobileLocationResult?
    var calendar: MobileCalendarResult?
    var widget: MobileWidgetState?
    var quickActions: MobileQuickActionsState? = nil
    var spotlight: MobileSpotlightState? = nil
    var contacts: MobileContactSelection?
    var scan: MobileScanResult?
    var ar: MobileARResult?
    var authentication: MobileAuthenticationResult?
    var passkey: MobilePasskeyResult? = nil
    var nfc: MobileNFCResult? = nil
    var refresh: MobileRefreshState?
    var backgroundJob: MobileBackgroundJobState? = nil
    var push: MobilePushState?
    var iap: MobileIAPResult?
    var network: MobileNetworkResult?
    var deviceInfo: MobileDeviceInfoResult?
    var storeReview: MobileStoreReviewResult?
    var appSettings: MobileAppSettingsResult?
    var audioRoute: MobileAudioRouteSelectionResult? = nil
    var bluetoothLE: MobileBluetoothLEResult? = nil
    var transcript: String?
    var speechCapabilities: MobileSpeechStatus?
    /// A completed service extension's JSON result, sent as "extension".
    var extensionResult: String?
    var clipboard: MobileClipboardResult? = nil
    var mediaControlsId: String? = nil

    private enum CodingKeys: String, CodingKey {
        case status, message, permission, identifier, file, durationMillis
        case incomingShare, secureStorage, location, calendar, widget, quickActions, spotlight, contacts
        case scan, ar, authentication, passkey, nfc, refresh, backgroundJob, push, iap
        case network, deviceInfo, storeReview, appSettings, audioRoute, bluetoothLE, transcript, speechCapabilities
        case extensionResult = "extension"
        case clipboard, mediaControlsId
    }

    var wire: [String: Any] {
        var value: [String: Any] = ["status": status]
        if let message { value["message"] = Self.safeMessage(message) }
        if let permission { value["permission"] = permission }
        if let identifier { value["identifier"] = identifier }
        if status == "completed", let file, let durationMillis {
            value["file"] = ["name": file.name, "mediaType": file.mediaType, "data": file.data]
            value["durationMillis"] = durationMillis
        }
        if status == "completed" {
            if let network, let data = try? JSONEncoder().encode(network), let encoded = try? JSONSerialization.jsonObject(with: data) { value["network"] = encoded }
            if let deviceInfo, let data = try? JSONEncoder().encode(deviceInfo), let encoded = try? JSONSerialization.jsonObject(with: data) { value["deviceInfo"] = encoded }
            if let transcript { value["transcript"] = transcript }
            if let speechCapabilities, let data = try? JSONEncoder().encode(speechCapabilities), let encoded = try? JSONSerialization.jsonObject(with: data) { value["speechCapabilities"] = encoded }
            if let contacts, let data = try? JSONEncoder().encode(contacts), let encoded = try? JSONSerialization.jsonObject(with: data) { value["contacts"] = encoded }
            if let scan { value["scan"] = scan.wire }
            if let ar { value["ar"] = ar.wire }
            if let push, let data = try? JSONEncoder().encode(push), let encoded = try? JSONSerialization.jsonObject(with: data) { value["push"] = encoded }
            if let incomingShare { value["incomingShare"] = incomingShare.wire }
            if let calendar { value["calendar"] = calendar.wire }
            if let secureStorage { value["secureStorage"] = secureStorage.wire }
            if let location { value["location"] = location.wire }
            if let widget, let data = try? JSONEncoder().encode(widget), let encoded = try? JSONSerialization.jsonObject(with: data) { value["widget"] = encoded }
            if let quickActions, let data = try? JSONEncoder().encode(quickActions), let encoded = try? JSONSerialization.jsonObject(with: data) { value["quickActions"] = encoded }
            if let spotlight, let data = try? JSONEncoder().encode(spotlight), let encoded = try? JSONSerialization.jsonObject(with: data) { value["spotlight"] = encoded }
            if let authentication, let data = try? JSONEncoder().encode(authentication), let encoded = try? JSONSerialization.jsonObject(with: data) { value["authentication"] = encoded }
            if let passkey { value["passkey"] = ["responseJSON": passkey.responseJSON] }
            if let nfc { value["nfc"] = nfc.wire }
            if let refresh { value["refresh"] = ["scheduled": refresh.scheduled] }
            if let backgroundJob, let data = try? JSONEncoder().encode(backgroundJob), let encoded = try? JSONSerialization.jsonObject(with: data) { value["backgroundJob"] = encoded }
            if let extensionResult { value["extension"] = extensionResult }
            if let iap, let data = try? JSONEncoder().encode(iap), let encoded = try? JSONSerialization.jsonObject(with: data) { value["iap"] = encoded }
            if let clipboard, let encoded = clipboard.wire { value["clipboard"] = encoded }
            if let appSettings { value["appSettings"] = ["handedOff": appSettings.handedOff] }
            if let storeReview { value["storeReview"] = ["handedOff": storeReview.handedOff] }
            if let audioRoute { value["audioRoute"] = audioRoute.wire }
            if let bluetoothLE { value["bluetoothLE"] = bluetoothLE.wire }
            if let mediaControlsId, !mediaControlsId.isEmpty { value["mediaControlsId"] = mediaControlsId }
        }
        return value
    }

    private static func safeMessage(_ value: String) -> String {
        var result = ""
        for scalar in value.unicodeScalars {
            let text = CharacterSet.controlCharacters.contains(scalar) ? " " : String(scalar)
            guard result.utf8.count + text.utf8.count <= 512 else { break }
            result += text
        }
        return result
    }

    var json: String {
        String(decoding: (try? JSONSerialization.data(withJSONObject: wire)) ?? Data(#"{"status":"failed"}"#.utf8), as: UTF8.self)
    }
}

struct MobileServiceSettlement {
    private(set) var active: UUID?
    mutating func begin() -> UUID? {
        guard active == nil else { return nil }
        let token = UUID()
        active = token
        return token
    }
    mutating func finish(_ token: UUID) -> Bool {
        guard active == token else { return false }
        active = nil
        return true
    }
}

struct MobileLive: Decodable { let version: String }

struct MobileReadGeneration {
    private(set) var generation = 0
    private(set) var active = false
    mutating func begin() -> Int { generation += 1; active = true; return generation }
    mutating func cancel() { generation += 1; active = false }
    func accepts(_ token: Int) -> Bool { active && token == generation }
}

struct MobileReadRecovery {
    private var attempted = false
    private var transientAttempts = 0

    mutating func recover(_ code: String) -> Bool {
        guard !attempted, ["stale", "expired"].contains(code) else { return false }
        attempted = true
        return true
    }

    mutating func retry(_ code: String) -> Bool {
        guard ["pending", "cancelled"].contains(code), transientAttempts < 3 else { return false }
        transientAttempts += 1
        return true
    }

    mutating func reset() { attempted = false; transientAttempts = 0 }
}

struct MobileContactsRequest: Codable {
    let multiple: Bool
    let fields: [String]?
    func validate() throws {
        let values = fields ?? []
        guard Set(values).count == values.count, values.allSatisfy({ ["phone", "email", "postal", "organization"].contains($0) }) else { throw MobileServiceFailure.invalid }
    }
    func accept(_ selection: MobileContactSelection) throws {
        try validate()
        guard !selection.contacts.isEmpty, selection.contacts.count <= 50, multiple || selection.contacts.count == 1 else { throw MobileServiceFailure.invalid }
        let requested = Set(fields ?? [])
        for contact in selection.contacts {
            guard !contact.id.isEmpty, [contact.id, contact.givenName, contact.familyName, contact.organization ?? ""].allSatisfy({ Self.valid($0, maximum: 512) }),
                  requested.contains("organization") || (contact.organization ?? "").isEmpty,
                  requested.contains("phone") || (contact.phones ?? []).isEmpty,
                  requested.contains("email") || (contact.emails ?? []).isEmpty,
                  requested.contains("postal") || (contact.postal ?? []).isEmpty else { throw MobileServiceFailure.invalid }
            for list in [contact.phones ?? [], contact.emails ?? []] {
                guard list.count <= 20, list.allSatisfy({ Self.valid($0.label, maximum: 512) && Self.valid($0.value, maximum: 512) }) else { throw MobileServiceFailure.invalid }
            }
            guard (contact.postal ?? []).count <= 20, (contact.postal ?? []).allSatisfy({ Self.valid($0, maximum: 2048, multiline: true) }) else { throw MobileServiceFailure.invalid }
        }
    }
    static func valid(_ text: String, maximum: Int, multiline: Bool = false) -> Bool {
        text.utf8.count <= maximum && !text.unicodeScalars.contains { CharacterSet.controlCharacters.contains($0) && !(multiline && ($0 == "\n" || $0 == "\t")) }
    }
}
struct MobileContactLabeled: Codable { let label: String; let value: String }
struct MobileContact: Codable {
    let id: String
    let givenName: String
    let familyName: String
    var organization: String?
    var phones: [MobileContactLabeled]?
    var emails: [MobileContactLabeled]?
    var postal: [String]?
}
struct MobileContactSelection: Codable { let contacts: [MobileContact] }
