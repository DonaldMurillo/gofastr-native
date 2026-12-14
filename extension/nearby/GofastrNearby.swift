import Foundation
import CryptoKit

/// Validation, opaque IDs and TXT bounds for gofastr.nearby/v1 on iOS. These
/// mirror nearby.go and NearbyPolicy.java; Go validates every request and
/// result again.
enum GofastrNearbyPolicy {
    static let capability = "gofastr.nearby/v1"
    static let defaultDurationMillis = 5000
    static let maxDurationMillis = 15000
    static let defaultMaxPeers = 16
    static let maxPeers = 32
    static let maxNameBytes = 63
    static let maxAttributes = 8
    static let maxAttributeKeyBytes = 32
    static let maxAttributeValueBytes = 64
    static let maxPort = 65535
    static let registerTimeoutMillis = 10000
    /// Services resolving at once during one discovery scan.
    static let maxResolving = 64

    private static let serviceTypePattern = try! NSRegularExpression(pattern: #"^_[a-z0-9][a-z0-9-]{0,14}\._(tcp|udp)\.$"#)
    private static let registrationPattern = try! NSRegularExpression(pattern: #"^adv-[0-9a-f]{32}$"#)

    static func validServiceType(_ value: String) -> Bool { matches(serviceTypePattern, value) }
    static func validRegistrationID(_ value: String) -> Bool { matches(registrationPattern, value) }

    private static func matches(_ pattern: NSRegularExpression, _ value: String) -> Bool {
        pattern.firstMatch(in: value, range: NSRange(value.startIndex..., in: value)) != nil
    }

    /// Normalizes an OS-reported type: lowercase, no leading dot, one trailing dot.
    static func canonicalServiceType(_ raw: String) -> String? {
        var value = raw.trimmingCharacters(in: .whitespaces).lowercased()
        if value.hasPrefix(".") { value.removeFirst() }
        if !value.hasSuffix(".") { value += "." }
        return validServiceType(value) ? value : nil
    }

    /// The NSBonjourServices spelling of a canonical type: no trailing dot.
    static func bonjourEntry(_ serviceType: String) -> String {
        serviceType.hasSuffix(".") ? String(serviceType.dropLast()).lowercased() : serviceType.lowercased()
    }

    static func hasControl(_ value: String) -> Bool {
        value.unicodeScalars.contains { $0.properties.generalCategory == .control }
    }

    static func validName(_ value: String) -> Bool {
        !value.isEmpty && !value.trimmingCharacters(in: .whitespaces).isEmpty && !hasControl(value) &&
            value.utf8.count <= maxNameBytes
    }

    static func validAttributeKey(_ key: String) -> Bool {
        !key.isEmpty && key.utf8.count <= maxAttributeKeyBytes && key.utf8.allSatisfy { $0 >= 0x21 && $0 <= 0x7E && $0 != 0x3D }
    }

    static func validAttributeValue(_ value: String) -> Bool {
        !hasControl(value) && value.utf8.count <= maxAttributeValueBytes
    }

    /// Drops malformed UTF-8, invalid keys, control characters, oversized
    /// values and entries beyond maxAttributes, in sorted key order.
    static func sanitizeObservedAttributes(_ raw: [String: Data]) -> [String: String] {
        var clean: [String: String] = [:]
        for key in raw.keys.sorted() {
            guard clean.count < maxAttributes else { break }
            guard validAttributeKey(key), let bytes = raw[key], bytes.count <= maxAttributeValueBytes,
                  let value = String(data: bytes, encoding: .utf8), validAttributeValue(value) else { continue }
            clean[key] = value
        }
        return clean
    }

    /// Opaque process-scoped IDs: a peer ID is an HMAC of the service type
    /// and instance name under a key that never leaves the process.
    private static let key = SymmetricKey(size: .bits256)

    static func peerID(serviceType: String, name: String) -> String {
        let code = HMAC<SHA256>.authenticationCode(for: Data("peer\0\(serviceType)\0\(name)".utf8), using: key)
        return "peer-" + hex(Array(code).prefix(16))
    }

    static func registrationID() -> String {
        "adv-" + hex(SymmetricKey(size: .bits128).withUnsafeBytes { Array($0) })
    }

    private static func hex<Bytes: Sequence>(_ bytes: Bytes) -> String where Bytes.Element == UInt8 {
        bytes.map { String(format: "%02x", $0) }.joined()
    }
}

/// A validated request. The adapter parses the payload strictly even though
/// Go has already checked it.
enum GofastrNearbyRequest: Equatable {
    case discover(serviceType: String, durationMillis: Int, maxPeers: Int)
    case advertise(serviceType: String, name: String, port: Int, attributes: [String: String])
    case stopAdvertise(registrationID: String)

    private static let keys: Set<String> = ["operation", "serviceType", "durationMillis", "maxPeers", "name", "port", "attributes", "registrationId"]

    // JSONSerialization bridges booleans and floating-point numbers to
    // NSNumber too. Accept only integer encodings.
    private static func integer(_ value: Any?) -> Int? {
        guard let number = value as? NSNumber, CFGetTypeID(number) != CFBooleanGetTypeID(),
              ["i", "l", "q", "s"].contains(String(cString: number.objCType)) else { return nil }
        return number.intValue
    }

    init?(_ payload: String) {
        guard !payload.isEmpty, payload.utf8.count <= 8192,
              let body = try? JSONSerialization.jsonObject(with: Data(payload.utf8)) as? [String: Any],
              Set(body.keys).isSubset(of: Self.keys),
              let operation = body["operation"] as? String else { return nil }
        let has = { (key: String) in body[key] != nil && !(body[key] is NSNull) }
        switch operation {
        case "discover":
            guard !has("name"), !has("port"), !has("attributes"), !has("registrationId"),
                  let type = body["serviceType"] as? String, GofastrNearbyPolicy.validServiceType(type) else { return nil }
            let duration = has("durationMillis") ? Self.integer(body["durationMillis"]) : GofastrNearbyPolicy.defaultDurationMillis
            let peers = has("maxPeers") ? Self.integer(body["maxPeers"]) : GofastrNearbyPolicy.defaultMaxPeers
            guard let duration, (1...GofastrNearbyPolicy.maxDurationMillis).contains(duration),
                  let peers, (1...GofastrNearbyPolicy.maxPeers).contains(peers) else { return nil }
            self = .discover(serviceType: type, durationMillis: duration, maxPeers: peers)
        case "advertise":
            guard !has("durationMillis"), !has("maxPeers"), !has("registrationId"),
                  let type = body["serviceType"] as? String, GofastrNearbyPolicy.validServiceType(type),
                  let name = body["name"] as? String, GofastrNearbyPolicy.validName(name),
                  let port = Self.integer(body["port"]), (1...GofastrNearbyPolicy.maxPort).contains(port) else { return nil }
            var attributes: [String: String] = [:]
            if has("attributes") {
                guard let raw = body["attributes"] as? [String: Any], raw.count <= GofastrNearbyPolicy.maxAttributes else { return nil }
                for (key, value) in raw {
                    guard let text = value as? String, GofastrNearbyPolicy.validAttributeKey(key),
                          GofastrNearbyPolicy.validAttributeValue(text) else { return nil }
                    attributes[key] = text
                }
            }
            self = .advertise(serviceType: type, name: name, port: port, attributes: attributes)
        case "stop-advertise":
            guard !has("serviceType"), !has("durationMillis"), !has("maxPeers"), !has("name"), !has("port"), !has("attributes") else { return nil }
            var id = ""
            if has("registrationId") {
                guard let value = body["registrationId"] as? String, GofastrNearbyPolicy.validRegistrationID(value) else { return nil }
                id = value
            }
            self = .stopAdvertise(registrationID: id)
        default:
            return nil
        }
    }
}

/// The JSON results Go decodes with nearby.DecodeResult.
enum GofastrNearbyResult {
    struct Peer: Encodable, Equatable {
        let id: String
        let name: String
        let serviceType: String
        let port: Int
        let attributes: [String: String]?
    }
    private struct Discover: Encodable { let operation = "discover"; let peers: [Peer] }
    private struct Advertise: Encodable { let operation = "advertise"; let registrationId: String; let name: String }
    private struct Stop: Encodable { let operation = "stop-advertise"; let stopped: Bool; let registrationId: String? }

    private static func json<Value: Encodable>(_ value: Value) -> String {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        guard let data = try? encoder.encode(value), let text = String(data: data, encoding: .utf8) else { return "{}" }
        return text
    }

    static func discover(_ peers: [Peer]) -> String { json(Discover(peers: peers)) }
    static func advertise(registrationID: String, name: String) -> String { json(Advertise(registrationId: registrationID, name: name)) }
    static func stop(stopped: Bool, registrationID: String) -> String {
        json(Stop(stopped: stopped, registrationId: registrationID.isEmpty ? nil : registrationID))
    }
}

#if canImport(UIKit)
import UIKit

/// iOS adapter for gofastr.nearby/v1, backed by NetServiceBrowser and
/// NetService (DNS-SD over mDNS), the same protocol Android NsdManager speaks.
///
/// The app's Info.plist must carry NSLocalNetworkUsageDescription and list
/// every service type in NSBonjourServices; otherwise the capability reports
/// "unavailable" and an undeclared type settles as unsupported. An
/// advertisement stays published after its request completes, until
/// stop-advertise, a newer advertisement, or the app leaving the foreground.
enum GofastrNearbyService: MobileServiceExtensionFactory {
    static let name = "gofastr.nearby/v1"

    private static var discovery: GofastrNearbyDiscovery?
    private static var advertisement: GofastrNearbyAdvertisement?

    static func capabilities() -> [String: String] {
        [name: configured ? "available" : "unavailable"]
    }

    private static var declaredServices: Set<String> {
        let entries = Bundle.main.object(forInfoDictionaryKey: "NSBonjourServices") as? [String] ?? []
        return Set(entries.map { GofastrNearbyPolicy.bonjourEntry($0.trimmingCharacters(in: .whitespaces)) })
    }

    private static var configured: Bool {
        let purpose = Bundle.main.object(forInfoDictionaryKey: "NSLocalNetworkUsageDescription") as? String ?? ""
        return !purpose.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !declaredServices.isEmpty
    }

    static func perform(payload: String, presenter: UIViewController?,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)
    }

    static func perform(payload: String, presenter: UIViewController?, context: MobileServiceExtensionContext,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        precondition(Thread.isMainThread)
        guard configured else {
            respond(.unsupported("Nearby peer discovery is unavailable on this device."))
            return
        }
        guard let request = GofastrNearbyRequest(payload) else {
            respond(.failed("The nearby request is invalid."))
            return
        }
        // Like Android, nearby work starts only from a current foreground action.
        guard context.canPresent else {
            respond(.cancelled)
            return
        }
        switch request {
        case let .discover(serviceType, durationMillis, maxPeers):
            guard declaredServices.contains(GofastrNearbyPolicy.bonjourEntry(serviceType)) else {
                respond(.unsupported("This service type is not declared in NSBonjourServices."))
                return
            }
            guard discovery == nil else {
                respond(.failed("A nearby discovery scan is already running."))
                return
            }
            let session = GofastrNearbyDiscovery(serviceType: serviceType, durationMillis: durationMillis, maxPeers: maxPeers) { session, outcome in
                if discovery === session { discovery = nil }
                respond(outcome)
            }
            discovery = session
            session.start()
        case let .advertise(serviceType, name, port, attributes):
            guard declaredServices.contains(GofastrNearbyPolicy.bonjourEntry(serviceType)) else {
                respond(.unsupported("This service type is not declared in NSBonjourServices."))
                return
            }
            if let previous = advertisement {
                guard previous.published else {
                    respond(.failed("A nearby advertisement is already starting."))
                    return
                }
                previous.teardown(.cancelled)
            }
            let session = GofastrNearbyAdvertisement(serviceType: serviceType, name: name, port: port, attributes: attributes,
                                                     isForegroundActive: context.isForegroundActive, respond: respond)
            session.ended = { ended in if advertisement === ended { advertisement = nil } }
            advertisement = session
            session.start()
        case let .stopAdvertise(registrationID):
            guard let current = advertisement, registrationID.isEmpty || registrationID == current.registrationID else {
                respond(.completed(GofastrNearbyResult.stop(stopped: false, registrationID: registrationID)))
                return
            }
            current.teardown(.cancelled)
            respond(.completed(GofastrNearbyResult.stop(stopped: true, registrationID: current.registrationID)))
        }
    }

    /// Stops the running request: a discovery scan or an advertisement that
    /// has not been published yet. A published advertisement is left to its
    /// own foreground monitor.
    static func cancel() {
        discovery?.settle(.cancelled)
        if let advertisement, !advertisement.published { advertisement.teardown(.cancelled) }
    }
}

/// One bounded discovery scan. All callbacks arrive on the main run loop.
final class GofastrNearbyDiscovery: NSObject, NetServiceBrowserDelegate, NetServiceDelegate {
    private let serviceType: String
    private let maxPeers: Int
    private let deadline: Date
    private let durationMillis: Int
    private let browser = NetServiceBrowser()
    private var resolving: [NetService] = []
    private var peers: [String: GofastrNearbyResult.Peer] = [:]
    private var order: [String] = []
    private var timeout: DispatchWorkItem?
    private var finish: ((GofastrNearbyDiscovery, MobileServiceExtensionResult) -> Void)?

    init(serviceType: String, durationMillis: Int, maxPeers: Int,
         finish: @escaping (GofastrNearbyDiscovery, MobileServiceExtensionResult) -> Void) {
        self.serviceType = serviceType
        self.maxPeers = maxPeers
        self.durationMillis = durationMillis
        self.deadline = Date().addingTimeInterval(Double(durationMillis) / 1000)
        self.finish = finish
        super.init()
    }

    func start() {
        let timeout = DispatchWorkItem { [weak self] in self?.complete() }
        self.timeout = timeout
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(durationMillis), execute: timeout)
        browser.delegate = self
        browser.searchForServices(ofType: serviceType, inDomain: "local.")
    }

    func netServiceBrowser(_ browser: NetServiceBrowser, didFind service: NetService, moreComing: Bool) {
        guard finish != nil, resolving.count < GofastrNearbyPolicy.maxResolving,
              !resolving.contains(where: { $0 == service }) else { return }
        resolving.append(service)
        service.delegate = self
        service.resolve(withTimeout: max(0.5, deadline.timeIntervalSinceNow))
    }

    func netServiceBrowser(_ browser: NetServiceBrowser, didNotSearch errorDict: [String: NSNumber]) {
        let code = errorDict[NetService.errorCode]?.intValue ?? 0
        switch code {
        case -65570: settle(.denied("Local network access was denied."))
        case -72008: settle(.unsupported("This service type is not declared in NSBonjourServices."))
        default: settle(.failed("Nearby discovery failed."))
        }
    }

    func netServiceDidResolveAddress(_ sender: NetService) {
        defer { release(sender) }
        guard finish != nil, let type = GofastrNearbyPolicy.canonicalServiceType(sender.type), type == serviceType,
              GofastrNearbyPolicy.validName(sender.name), (0...GofastrNearbyPolicy.maxPort).contains(sender.port) else { return }
        let raw = sender.txtRecordData().map { NetService.dictionary(fromTXTRecord: $0) } ?? [:]
        let attributes = GofastrNearbyPolicy.sanitizeObservedAttributes(raw)
        let id = GofastrNearbyPolicy.peerID(serviceType: serviceType, name: sender.name)
        if peers[id] == nil { order.append(id) }
        peers[id] = GofastrNearbyResult.Peer(id: id, name: sender.name, serviceType: serviceType, port: sender.port,
                                             attributes: attributes.isEmpty ? nil : attributes)
        if peers.count >= maxPeers { complete() }
    }

    func netService(_ sender: NetService, didNotResolve errorDict: [String: NSNumber]) {
        release(sender)
    }

    private func release(_ service: NetService) {
        service.delegate = nil
        service.stop()
        resolving.removeAll { $0 == service }
    }

    private func complete() {
        guard finish != nil else { return }
        settle(.completed(GofastrNearbyResult.discover(order.compactMap { peers[$0] })))
    }

    func settle(_ outcome: MobileServiceExtensionResult) {
        guard let finish else { return }
        self.finish = nil
        timeout?.cancel()
        timeout = nil
        browser.delegate = nil
        browser.stop()
        for service in resolving {
            service.delegate = nil
            service.stop()
        }
        resolving.removeAll()
        peers.removeAll()
        order.removeAll()
        finish(self, outcome)
    }
}

/// One published DNS-SD service. The start request completes when the
/// service is published; the advertisement then lives until teardown.
final class GofastrNearbyAdvertisement: NSObject, NetServiceDelegate {
    let registrationID = GofastrNearbyPolicy.registrationID()
    private(set) var published = false
    var ended: ((GofastrNearbyAdvertisement) -> Void)?
    private let service: NetService
    private let requestedName: String
    private let attributes: [String: String]
    private let isForegroundActive: () -> Bool
    private var respond: ((MobileServiceExtensionResult) -> Void)?
    private var timeout: DispatchWorkItem?
    private var monitor: Timer?
    private var observers: [NSObjectProtocol] = []
    private var stopped = false

    init(serviceType: String, name: String, port: Int, attributes: [String: String],
         isForegroundActive: @escaping () -> Bool, respond: @escaping (MobileServiceExtensionResult) -> Void) {
        service = NetService(domain: "local.", type: serviceType, name: name, port: Int32(port))
        requestedName = name
        self.attributes = attributes
        self.isForegroundActive = isForegroundActive
        self.respond = respond
        super.init()
    }

    func start() {
        let timeout = DispatchWorkItem { [weak self] in self?.teardown(.failed("Nearby advertisement timed out.")) }
        self.timeout = timeout
        DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(GofastrNearbyPolicy.registerTimeoutMillis), execute: timeout)
        // Leaving the foreground ends the advertisement, as screen loss does on Android.
        let center = NotificationCenter.default
        for name in [UIApplication.didEnterBackgroundNotification, UIApplication.willTerminateNotification] {
            observers.append(center.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                self?.teardown(.cancelled)
            })
        }
        if !attributes.isEmpty {
            let record = NetService.data(fromTXTRecord: attributes.mapValues { Data($0.utf8) })
            guard service.setTXTRecord(record) else {
                teardown(.failed("Nearby advertisement could not start."))
                return
            }
        }
        service.delegate = self
        service.publish()
    }

    func netServiceDidPublish(_ sender: NetService) {
        guard sender === service, !stopped, let respond else { return }
        self.respond = nil
        published = true
        timeout?.cancel()
        timeout = nil
        // The service context reports false once the app leaves the
        // foreground; poll it as a backstop for missed notifications.
        let monitor = Timer(timeInterval: 1, repeats: true) { [weak self] _ in
            guard let self, !self.isForegroundActive() else { return }
            self.teardown(.cancelled)
        }
        RunLoop.main.add(monitor, forMode: .common)
        self.monitor = monitor
        let assigned = GofastrNearbyPolicy.validName(sender.name) ? sender.name : requestedName
        respond(.completed(GofastrNearbyResult.advertise(registrationID: registrationID, name: assigned)))
    }

    func netService(_ sender: NetService, didNotPublish errorDict: [String: NSNumber]) {
        guard sender === service else { return }
        let code = errorDict[NetService.errorCode]?.intValue ?? 0
        switch code {
        case -65570: teardown(.denied("Local network access was denied."))
        case -72008: teardown(.unsupported("This service type is not declared in NSBonjourServices."))
        default: teardown(.failed("Nearby advertisement could not start."))
        }
    }

    func netServiceDidStop(_ sender: NetService) {
        guard sender === service else { return }
        teardown(.cancelled)
    }

    /// Unpublishes the service once. outcome settles a start request that
    /// has not completed yet.
    func teardown(_ outcome: MobileServiceExtensionResult) {
        guard !stopped else { return }
        stopped = true
        timeout?.cancel()
        timeout = nil
        monitor?.invalidate()
        monitor = nil
        observers.forEach(NotificationCenter.default.removeObserver)
        observers.removeAll()
        service.delegate = nil
        service.stop()
        if let respond {
            self.respond = nil
            respond(outcome)
        }
        ended?(self)
        ended = nil
    }
}
#endif
