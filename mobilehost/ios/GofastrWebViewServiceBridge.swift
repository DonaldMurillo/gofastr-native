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
        let serviceID: String
        var reply: ((Any?, String?) -> Void)?
    }

    private struct Admitted {
        let generation: Int
        let serviceID: String
        let serviceKey: String
        let operation: String?
        let canonicalData: Data
        let requestJSON: String
    }

    private let origin: GofastrServiceOrigin
    private let capabilitiesProvider: () -> [String: String]
    private var currentURL: () -> URL?
    private var runner: GofastrWebViewServicePerforming?
    private var active: Pending?
    private var admitted: Admitted?
    private var consumedServiceIDs = Set<String>()
    private var generation = 0

    var currentGeneration: Int { generation }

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
        admitted = nil
        if let pending = active {
            active = nil
            pending.reply?(nil, "The app window closed.")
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

    func advanceGeneration() {
        generation += 1
        admitted = nil
    }

    func navigationStarted() {
        advanceGeneration()
        if let pending = active {
            active = nil
            pending.reply?(nil, "The screen changed. The native action was not retried.")
        }
        runner?.cancel()
    }

    func observeGoReply(_ replyJSON: String, expectedGeneration: Int? = nil) -> String {
        guard replyJSON.contains("\"iosService\""),
              let rawData = replyJSON.data(using: .utf8),
              var root = (try? JSONSerialization.jsonObject(with: rawData)) as? [String: Any],
              let admission = root.removeValue(forKey: "iosService") else {
            return replyJSON
        }
        let sanitized: String
        if JSONSerialization.isValidJSONObject(root),
           let cleaned = try? JSONSerialization.data(withJSONObject: root),
           let text = String(data: cleaned, encoding: .utf8) {
            sanitized = text
        } else {
            sanitized = replyJSON
        }
        guard let record = admission as? [String: Any],
              let serviceID = record["serviceId"] as? String,
              !serviceID.isEmpty else {
            return sanitized
        }
        if let expectedGeneration, expectedGeneration != generation {
            return sanitized
        }
        guard origin.permitsCurrent(currentURL()) else {
            return sanitized
        }
        guard let rawService = record["service"] else {
            consumedServiceIDs.insert(serviceID)
            if admitted?.serviceID == serviceID {
                admitted = nil
            }
            if let pending = active, pending.serviceID == serviceID {
                active = nil
                pending.reply?(nil, "The native service was already settled.")
                runner?.cancel()
            }
            return sanitized
        }
        guard !consumedServiceIDs.contains(serviceID),
              let serviceRequest = rawService as? [String: Any],
              let extracted = Self.extractService(from: serviceRequest),
              let canonical = Self.canonicalJSONData(serviceRequest),
              let requestJSON = String(data: canonical, encoding: .utf8) else {
            return sanitized
        }
        admitted = Admitted(
            generation: generation,
            serviceID: serviceID,
            serviceKey: extracted.key,
            operation: extracted.operation,
            canonicalData: canonical,
            requestJSON: requestJSON
        )
        return sanitized
    }

    private static func canonicalJSONData(_ object: [String: Any]) -> Data? {
        guard JSONSerialization.isValidJSONObject(object),
              let data = try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys, .withoutEscapingSlashes]),
              data.count <= maximumPayloadBytes else {
            return nil
        }
        return data
    }

    private static func extractService(from request: [String: Any]) -> (key: String, payload: [String: Any], operation: String?)? {
        let serviceKeys = request.keys.filter { $0 != "id" && $0 != "commit" }
        guard serviceKeys.count == 1,
              let serviceKey = serviceKeys.first,
              let servicePayload = request[serviceKey] as? [String: Any] else {
            return nil
        }
        let operation: String?
        switch serviceKey {
        case "browser":
            operation = "open"
        case "calendar", "location", "network", "deviceInfo", "notification":
            operation = servicePayload["operation"] as? String
        case "clipboard":
            if let raw = servicePayload["operation"] as? String, !raw.isEmpty {
                operation = raw
            } else if servicePayload["operation"] == nil || (servicePayload["operation"] as? String) == "" {
                operation = "write"
            } else {
                operation = nil
            }
        default:
            operation = nil
        }
        return (serviceKey, servicePayload, operation)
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
        guard kind == "perform", payload.count == 3,
              let serviceID = payload["serviceId"] as? String,
              !serviceID.isEmpty,
              let request = payload["request"] as? [String: Any],
              let canonical = Self.canonicalJSONData(request),
              let extracted = Self.extractService(from: request),
              let runner else {
            replyHandler(nil, "Invalid native service request.")
            return
        }
        if let refused = refusal(for: extracted.key, payload: extracted.payload) {
            replyHandler(refused, nil)
            return
        }
        guard let admission = admitted,
              admission.generation == generation,
              admission.serviceID == serviceID,
              !consumedServiceIDs.contains(serviceID),
              admission.serviceKey == extracted.key,
              admission.operation == extracted.operation,
              admission.canonicalData == canonical else {
            replyHandler(nil, "Native service request was not admitted by the app.")
            return
        }
        admitted = nil
        consumedServiceIDs.insert(serviceID)
        guard active == nil else {
            replyHandler(["status": "failed", "message": "Another native service is already active."], nil)
            return
        }
        let token = UUID()
        let admittedGeneration = generation
        active = Pending(token: token, generation: admittedGeneration, serviceID: serviceID, reply: replyHandler)
        runner.perform(requestJSON: admission.requestJSON) { [weak self] result in
            guard let self else { return }
            let settled: Pending?
            if self.active?.token == token {
                settled = self.active
                self.active = nil
            } else {
                settled = nil
            }
            guard let reply = settled?.reply else { return }
            guard admittedGeneration == self.generation, self.origin.permitsCurrent(self.currentURL()) else {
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
