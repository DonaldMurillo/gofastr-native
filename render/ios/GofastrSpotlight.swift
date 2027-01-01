import Foundation

enum MobileSpotlightFailure: Error { case invalid, unavailable }

struct MobileSpotlightItem: Codable, Equatable {
    let id: String
    let title: String
    let subtitle: String?
    let keywords: [String]?
    let route: String

    init(id: String, title: String, subtitle: String? = nil, keywords: [String]? = nil, route: String) {
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.keywords = keywords
        self.route = route
    }
}

struct MobileSpotlightRequest: Codable {
    let operation: String
    let domain: String?
    let items: [MobileSpotlightItem]?

    func validate() throws {
        if let domain, !domain.isEmpty, !MobileWidgetSnapshot.token(domain) {
            throw MobileSpotlightFailure.invalid
        }
        switch operation {
        case "publish":
            guard let items, !items.isEmpty, items.count <= 64 else { throw MobileSpotlightFailure.invalid }
            var ids = Set<String>()
            for item in items {
                guard MobileWidgetSnapshot.token(item.id), ids.insert(item.id).inserted,
                      !item.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                      MobileWidgetSnapshot.text(item.title, maximum: 128),
                      MobileWidgetSnapshot.text(item.subtitle ?? "", maximum: 256),
                      (item.keywords ?? []).count <= 8,
                      MobileWidgetSnapshot.localRoute(item.route) else { throw MobileSpotlightFailure.invalid }
                for keyword in item.keywords ?? [] {
                    guard !keyword.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                          MobileWidgetSnapshot.text(keyword, maximum: 48) else { throw MobileSpotlightFailure.invalid }
                }
            }
            guard try JSONEncoder().encode(self).count <= 65_536 else { throw MobileSpotlightFailure.invalid }
        case "clear", "status":
            guard (items ?? []).isEmpty else { throw MobileSpotlightFailure.invalid }
        default:
            throw MobileSpotlightFailure.invalid
        }
    }
}

struct MobileSpotlightState: Codable, Equatable {
    let published: Bool
    let domain: String?
    let count: Int
}

/// Persists bounded public entity records for AppIntents EntityQuery and CoreSpotlight.
final class MobileSpotlightStore {
    static let maxPayloadBytes = 65_536
    private let appGroup: String
    private let queue = DispatchQueue(label: "dev.gofastr.spotlight", qos: .utility)

    init(appGroup: String = "") {
        self.appGroup = appGroup
    }

    static func filename(forDomain domain: String?) -> String {
        let key = (domain ?? "").isEmpty ? "default" : domain!
        return "gofastr-entities-v1-\(key).json"
    }

    private func storageDirectory() -> URL? {
        if !appGroup.isEmpty, let container = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroup) {
            return container
        }
        return FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
    }

    func readItems(domain: String?) -> [MobileSpotlightItem] {
        guard let directory = storageDirectory() else { return [] }
        let file = directory.appendingPathComponent(Self.filename(forDomain: domain), isDirectory: false)
        guard let handle = try? FileHandle(forReadingFrom: file) else { return [] }
        defer { try? handle.close() }
        guard let data = try? handle.read(upToCount: Self.maxPayloadBytes + 1),
              !data.isEmpty, data.count <= Self.maxPayloadBytes,
              let decoded = try? JSONDecoder().decode([MobileSpotlightItem].self, from: data) else {
            return []
        }
        return Array(decoded.prefix(64).filter {
            MobileWidgetSnapshot.token($0.id) && MobileWidgetSnapshot.localRoute($0.route)
        })
    }

    func routeForIdentifier(_ identifier: String) -> String? {
        let parts = identifier.split(separator: "|", maxSplits: 1).map(String.init)
        guard parts.count == 2 else { return nil }
        let domain = parts[0] == "default" ? nil : parts[0]
        let itemID = parts[1]
        return readItems(domain: domain).first(where: { $0.id == itemID })?.route
    }

    #if canImport(CoreSpotlight) && os(iOS)
    func perform(_ request: MobileSpotlightRequest, completion: @escaping ([String: Any]) -> Void) {
        queue.async {
            do {
                try request.validate()
                guard let directory = self.storageDirectory() else { throw MobileSpotlightFailure.unavailable }
                try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
                let domainKey = (request.domain ?? "").isEmpty ? "default" : request.domain!
                let file = directory.appendingPathComponent(Self.filename(forDomain: request.domain), isDirectory: false)
                let csDomain = (Bundle.main.bundleIdentifier ?? "dev.gofastr") + ".spotlight." + domainKey

                switch request.operation {
                case "publish":
                    let items = request.items ?? []
                    let data = try JSONEncoder().encode(items)
                    guard data.count <= Self.maxPayloadBytes else { throw MobileSpotlightFailure.invalid }
                    try data.write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
                    self.indexSpotlight(items: items, domainKey: domainKey, csDomain: csDomain) {
                        var payload: [String: Any] = ["published": !items.isEmpty, "count": items.count]
                        if let domain = request.domain, !domain.isEmpty { payload["domain"] = domain }
                        DispatchQueue.main.async { completion(["status": "completed", "spotlight": payload]) }
                    }
                    return
                case "clear":
                    do { try FileManager.default.removeItem(at: file) }
                    catch let error as CocoaError where error.code == .fileNoSuchFile { }
                    self.clearSpotlight(csDomain: csDomain) {
                        var payload: [String: Any] = ["published": false, "count": 0]
                        if let domain = request.domain, !domain.isEmpty { payload["domain"] = domain }
                        DispatchQueue.main.async { completion(["status": "completed", "spotlight": payload]) }
                    }
                    return
                default:
                    let count = self.readItems(domain: request.domain).count
                    var payload: [String: Any] = ["published": count > 0, "count": count]
                    if let domain = request.domain, !domain.isEmpty { payload["domain"] = domain }
                    DispatchQueue.main.async { completion(["status": "completed", "spotlight": payload]) }
                }
            } catch {
                DispatchQueue.main.async { completion(["status": "failed", "message": "System search items could not be updated."]) }
            }
        }
    }

    static func route(for userActivity: NSUserActivity, appGroup: String = "") -> String? {
        guard userActivity.activityType == CSSearchableItemActionType,
              let identifier = userActivity.userInfo?[CSSearchableItemActivityIdentifier] as? String else {
            return nil
        }
        return MobileSpotlightStore(appGroup: appGroup).routeForIdentifier(identifier)
    }
    #endif
}

#if canImport(CoreSpotlight) && os(iOS)
import CoreSpotlight
import UniformTypeIdentifiers

extension MobileSpotlightStore {
    private func indexSpotlight(items: [MobileSpotlightItem], domainKey: String, csDomain: String, done: @escaping () -> Void) {
        let index = CSSearchableIndex.default()
        index.deleteSearchableItems(withDomainIdentifiers: [csDomain]) { _ in
            let searchable = items.map { item -> CSSearchableItem in
                let attrs = CSSearchableItemAttributeSet(contentType: .content)
                attrs.title = item.title
                attrs.contentDescription = item.subtitle
                attrs.keywords = item.keywords
                return CSSearchableItem(uniqueIdentifier: "\(domainKey)|\(item.id)", domainIdentifier: csDomain, attributeSet: attrs)
            }
            index.indexSearchableItems(searchable) { _ in done() }
        }
    }

    private func clearSpotlight(csDomain: String, done: @escaping () -> Void) {
        CSSearchableIndex.default().deleteSearchableItems(withDomainIdentifiers: [csDomain]) { _ in done() }
    }
}
#endif
