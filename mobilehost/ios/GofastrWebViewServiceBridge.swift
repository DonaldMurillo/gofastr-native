import Foundation

protocol GofastrWebViewServicePerforming: AnyObject {
    func perform(requestJSON: String, completion: @escaping (String) -> Void)
    func cancel()
}

final class GofastrWebViewServiceSession {
    static let maximumPayloadBytes = 2 << 20

    static let supportedCapabilities = [
        "notifications/v1",
        "sharing/v1",
        "clipboard/v1",
        "contacts/v1",
        "audio/v1",
        "browser/v1",
        "calendar/v1",
        "location/v1",
        "network/v1",
        "deviceinfo/v1",
    ]

    static let supportedOperations: [String: [String]] = [
        "notifications/v1": ["status", "schedule", "cancel"],
        "sharing/v1": ["text", "files"],
        "clipboard/v1": ["write"],
        "contacts/v1": ["single-phone", "single-email", "single-postal", "session"],
        "browser/v1": ["open"],
        "calendar/v1": ["status", "add", "read", "edit", "calendars", "update", "delete"],
        "location/v1": ["status", "authorize", "current", "track"],
        "network/v1": ["status"],
        "deviceinfo/v1": ["info", "battery"],
    ]

    private struct Pending {
        let token: UUID
        let generation: Int
        var reply: ((Any?, String?) -> Void)?
    }

    private let origin: GofastrServiceOrigin
    private let capabilitiesProvider: () -> [String: String]
    private var currentURL: () -> URL?
    private var runner: GofastrWebViewServicePerforming?
    private var active: Pending?
    private var generation = 0

    init(origin: GofastrServiceOrigin,
         capabilitiesProvider: @escaping () -> [String: String],
         currentURL: @escaping () -> URL? = { nil },
         runner: GofastrWebViewServicePerforming? = nil) {
        self.origin = origin
        self.capabilitiesProvider = capabilitiesProvider
        self.currentURL = currentURL
        self.runner = runner
    }

    deinit {
        if let reply = active?.reply {
            active?.reply = nil
            reply(nil, "The app window closed.")
        }
        runner?.cancel()
    }

    func attach(runner: GofastrWebViewServicePerforming?, currentURL: @escaping () -> URL?) {
        self.runner = runner
        self.currentURL = currentURL
    }

    func capabilities() -> [String: String] {
        let raw = capabilitiesProvider()
        var result: [String: String] = ["iap/v1": "unavailable"]
        for capability in Self.supportedCapabilities {
            if let support = raw[capability], support == "available" || support == "fallback" {
                result[capability] = support
            } else {
                result[capability] = "unavailable"
            }
        }
        return result
    }

    func operations() -> [String: [String]] {
        let caps = capabilities()
        var result: [String: [String]] = [:]
        for (capability, list) in Self.supportedOperations {
            let support = caps[capability]
            if support == "available" || support == "fallback" {
                result[capability] = list
            }
        }
        return result
    }

    func discoveryPayload() -> [String: Any] {
        var payload: [String: Any] = capabilities()
        payload["operations"] = operations()
        return payload
    }

    func navigationStarted() {
        generation += 1
        if let reply = active?.reply {
            active?.reply = nil
            reply(nil, "The screen changed. The native action was not retried.")
        }
        runner?.cancel()
    }

    func handle(mainFrame: Bool,
                scheme: String,
                host: String,
                port: Int,
                body: Any,
                replyHandler: @escaping (Any?, String?) -> Void) {
        guard origin.permits(mainFrame: mainFrame, scheme: scheme, host: host, port: port, current: currentURL()),
              let payload = body as? [String: Any],
              let kind = payload["kind"] as? String else {
            replyHandler(nil, "Native services require the trusted app main frame.")
            return
        }
        if kind == "capabilities", payload.count == 1 {
            replyHandler(discoveryPayload(), nil)
            return
        }
        if kind == "operations", payload.count == 1 {
            replyHandler(operations(), nil)
            return
        }
        guard kind == "perform", payload.count == 2,
              let request = payload["request"] as? [String: Any],
              JSONSerialization.isValidJSONObject(request),
              let data = try? JSONSerialization.data(withJSONObject: request),
              data.count <= Self.maximumPayloadBytes,
              let encoded = String(data: data, encoding: .utf8),
              let runner else {
            replyHandler(nil, "Invalid native service request.")
            return
        }
        let serviceKeys = request.keys.filter { $0 != "id" && $0 != "commit" }
        guard serviceKeys.count == 1,
              let serviceKey = serviceKeys.first,
              let servicePayload = request[serviceKey] as? [String: Any] else {
            replyHandler(nil, "Invalid native service request.")
            return
        }
        if let refused = refusal(for: serviceKey, payload: servicePayload) {
            replyHandler(refused, nil)
            return
        }
        guard active == nil else {
            replyHandler(["status": "failed", "message": "Another native service is already active."], nil)
            return
        }
        let token = UUID()
        let admitted = generation
        active = Pending(token: token, generation: admitted, reply: replyHandler)
        runner.perform(requestJSON: encoded) { [weak self] result in
            guard let self else { return }
            let settled: Pending?
            if self.active?.token == token {
                settled = self.active
                self.active = nil
            } else {
                settled = nil
            }
            guard let reply = settled?.reply else { return }
            guard admitted == self.generation, self.origin.permitsCurrent(self.currentURL()) else {
                reply(nil, "The screen changed. The native action was not retried.")
                return
            }
            guard let data = result.data(using: .utf8), data.count <= Self.maximumPayloadBytes,
                  let value = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
                reply(nil, "Invalid native service result. The action was not retried.")
                return
            }
            reply(value, nil)
        }
    }

    private func refusal(for serviceKey: String, payload: [String: Any]) -> [String: Any]? {
        if serviceKey == "iap" {
            return ["status": "unsupported", "message": "In-app purchases require the native iOS renderer."]
        }
        let caps = capabilities()
        let ops = operations()
        func available(_ capability: String) -> Bool {
            caps[capability] == "available" || caps[capability] == "fallback"
        }
        switch serviceKey {
        case "browser":
            guard available("browser/v1"), ops["browser/v1"]?.contains("open") == true else {
                return ["status": "unsupported", "message": "The in-app browser is unavailable in this iOS WebView."]
            }
            return nil
        case "calendar":
            guard available("calendar/v1") else {
                return ["status": "unsupported", "message": "Calendar events are unavailable in this iOS WebView."]
            }
            guard let operation = payload["operation"] as? String, ops["calendar/v1"]?.contains(operation) == true else {
                return ["status": "unsupported", "message": "This calendar operation is unavailable in this iOS WebView."]
            }
            return nil
        case "location":
            guard available("location/v1") else {
                return ["status": "unsupported", "message": "Location services are unavailable in this iOS WebView."]
            }
            guard let operation = payload["operation"] as? String, ops["location/v1"]?.contains(operation) == true else {
                return ["status": "unsupported", "message": "This location operation is unavailable in this iOS WebView."]
            }
            return nil
        case "network":
            guard available("network/v1") else {
                return ["status": "unsupported", "message": "Network status is unavailable in this iOS WebView."]
            }
            guard let operation = payload["operation"] as? String, ops["network/v1"]?.contains(operation) == true else {
                return ["status": "unsupported", "message": "This network operation is unavailable in this iOS WebView."]
            }
            return nil
        case "deviceInfo":
            guard available("deviceinfo/v1") else {
                return ["status": "unsupported", "message": "Device snapshots are unavailable in this iOS WebView."]
            }
            guard let operation = payload["operation"] as? String, ops["deviceinfo/v1"]?.contains(operation) == true else {
                return ["status": "unsupported", "message": "This device snapshot operation is unavailable in this iOS WebView."]
            }
            return nil
        case "notification":
            guard available("notifications/v1") else {
                return ["status": "unsupported", "message": "Reminders are unavailable in this iOS WebView."]
            }
            if let repeating = payload["repeat"] {
                if let value = repeating as? String {
                    if !value.isEmpty {
                        return ["status": "unsupported", "message": "Repeating reminders are unavailable in this iOS WebView."]
                    }
                } else {
                    return ["status": "unsupported", "message": "Repeating reminders are unavailable in this iOS WebView."]
                }
            }
            guard let operation = payload["operation"] as? String, ops["notifications/v1"]?.contains(operation) == true else {
                return ["status": "unsupported", "message": "This reminder operation is unavailable in this iOS WebView."]
            }
            return nil
        case "clipboard":
            guard available("clipboard/v1") else {
                return ["status": "unsupported", "message": "Clipboard writes are unavailable in this iOS WebView."]
            }
            if let rawOperation = payload["operation"] {
                guard let operation = rawOperation as? String,
                      operation.isEmpty || operation == "write" else {
                    return ["status": "unsupported", "message": "This iOS WebView supports explicit clipboard text writes only."]
                }
            }
            guard ops["clipboard/v1"]?.contains("write") == true else {
                return ["status": "unsupported", "message": "Clipboard writes are unavailable in this iOS WebView."]
            }
            return nil
        case "share":
            guard available("sharing/v1") else {
                return ["status": "unsupported", "message": "System sharing is unavailable in this iOS WebView."]
            }
            if let files = payload["files"] as? [Any], !files.isEmpty, ops["sharing/v1"]?.contains("files") != true {
                return ["status": "unsupported", "message": "File sharing is unavailable in this iOS WebView."]
            }
            if let text = payload["text"] as? String, !text.isEmpty, ops["sharing/v1"]?.contains("text") != true {
                return ["status": "unsupported", "message": "Text sharing is unavailable in this iOS WebView."]
            }
            return nil
        case "contacts":
            guard available("contacts/v1") else {
                return ["status": "unsupported", "message": "Contact picking is unavailable in this iOS WebView."]
            }
            return nil
        case "audio":
            guard available("audio/v1") else {
                return ["status": "unsupported", "message": "Microphone recording is unavailable in this iOS WebView."]
            }
            return nil
        default:
            return ["status": "unsupported", "message": "This device service requires the native iOS renderer."]
        }
    }
}
