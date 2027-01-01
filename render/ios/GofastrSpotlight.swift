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
    private let directoryOverride: URL?
    private let queue = DispatchQueue(label: "dev.gofastr.spotlight", qos: .utility)

    init(appGroup: String = "", directory: URL? = nil) {
        self.appGroup = appGroup
        self.directoryOverride = directory
    }

    static func filename(forDomain domain: String?) -> String? {
        guard let domain, !domain.isEmpty else {
            return "gofastr-entities-v1.json"
        }
        guard MobileWidgetSnapshot.token(domain) else { return nil }
        return "gofastr-entities-v1-\(domain).json"
    }

    static func spotlightDomainIdentifier(forDomain domain: String?, bundleIdentifier: String? = Bundle.main.bundleIdentifier) -> String {
        let base = (bundleIdentifier ?? "dev.gofastr") + ".spotlight"
        guard let domain, !domain.isEmpty, MobileWidgetSnapshot.token(domain) else {
            return base
        }
        return base + ".domain." + domain
    }

    private static var writeOptions: Data.WritingOptions {
        #if os(iOS)
        return [.atomic, .completeFileProtectionUntilFirstUserAuthentication]
        #else
        return [.atomic]
        #endif
    }

    private func storageDirectory() -> URL? {
        if let directoryOverride { return directoryOverride }
        if !appGroup.isEmpty, let container = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroup) {
            return container
        }
        return FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
    }

    private func restoreFile(_ file: URL, previousData: Data?) {
        if let previousData {
            try? previousData.write(to: file, options: Self.writeOptions)
        } else {
            try? FileManager.default.removeItem(at: file)
        }
    }

    func readItems(domain: String?) -> [MobileSpotlightItem] {
        guard let directory = storageDirectory(), let name = Self.filename(forDomain: domain) else { return [] }
        let file = directory.appendingPathComponent(name, isDirectory: false)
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
        guard let sep = identifier.firstIndex(of: "|") else { return nil }
        let rawDomain = String(identifier[..<sep])
        let itemID = String(identifier[identifier.index(after: sep)...])
        guard !itemID.isEmpty else { return nil }
        if !rawDomain.isEmpty, !MobileWidgetSnapshot.token(rawDomain) { return nil }
        let domain: String? = rawDomain.isEmpty ? nil : rawDomain
        return readItems(domain: domain).first(where: { $0.id == itemID })?.route
    }

    func perform(
        _ request: MobileSpotlightRequest,
        deleteDomain: @escaping (_ csDomain: String, _ done: @escaping (Error?) -> Void) -> Void,
        indexItems: @escaping (_ items: [MobileSpotlightItem], _ domainKey: String, _ csDomain: String, _ done: @escaping (Error?) -> Void) -> Void,
        completion: @escaping ([String: Any]) -> Void
    ) {
        let fail: () -> Void = {
            DispatchQueue.main.async {
                completion(["status": "failed", "message": "System search items could not be updated."])
            }
        }
        queue.async {
            do {
                try request.validate()
                guard let directory = self.storageDirectory() else { throw MobileSpotlightFailure.unavailable }
                try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
                let domainKey = (request.domain ?? "").isEmpty ? "" : request.domain!
                guard let name = Self.filename(forDomain: request.domain) else { throw MobileSpotlightFailure.invalid }
                let file = directory.appendingPathComponent(name, isDirectory: false)
                let csDomain = Self.spotlightDomainIdentifier(forDomain: request.domain)

                switch request.operation {
                case "publish":
                    let items = request.items ?? []
                    let data = try JSONEncoder().encode(items)
                    guard data.count <= Self.maxPayloadBytes else { throw MobileSpotlightFailure.invalid }
                    let previousData = try? Data(contentsOf: file)
                    try data.write(to: file, options: Self.writeOptions)
                    deleteDomain(csDomain) { deleteError in
                        if deleteError != nil {
                            self.queue.async {
                                self.restoreFile(file, previousData: previousData)
                                fail()
                            }
                            return
                        }
                        indexItems(items, domainKey, csDomain) { indexError in
                            if indexError != nil {
                                self.queue.async {
                                    try? FileManager.default.removeItem(at: file)
                                    fail()
                                }
                                return
                            }
                            var payload: [String: Any] = ["published": !items.isEmpty, "count": items.count]
                            if let domain = request.domain, !domain.isEmpty { payload["domain"] = domain }
                            DispatchQueue.main.async { completion(["status": "completed", "spotlight": payload]) }
                        }
                    }
                    return
                case "clear":
                    deleteDomain(csDomain) { deleteError in
                        if deleteError != nil {
                            fail()
                            return
                        }
                        self.queue.async {
                            do {
                                do { try FileManager.default.removeItem(at: file) }
                                catch let error as CocoaError where error.code == .fileNoSuchFile { }
                                var payload: [String: Any] = ["published": false, "count": 0]
                                if let domain = request.domain, !domain.isEmpty { payload["domain"] = domain }
                                DispatchQueue.main.async { completion(["status": "completed", "spotlight": payload]) }
                            } catch {
                                fail()
                            }
                        }
                    }
                    return
                default:
                    let count = self.readItems(domain: request.domain).count
                    var payload: [String: Any] = ["published": count > 0, "count": count]
                    if let domain = request.domain, !domain.isEmpty { payload["domain"] = domain }
                    DispatchQueue.main.async { completion(["status": "completed", "spotlight": payload]) }
                }
            } catch {
                fail()
            }
        }
    }

    #if canImport(CoreSpotlight) && os(iOS)
    func perform(_ request: MobileSpotlightRequest, completion: @escaping ([String: Any]) -> Void) {
        perform(request, deleteDomain: clearSpotlight, indexItems: indexSpotlight, completion: completion)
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
    private func indexSpotlight(items: [MobileSpotlightItem], domainKey: String, csDomain: String, done: @escaping (Error?) -> Void) {
        let searchable = items.map { item -> CSSearchableItem in
            let attrs = CSSearchableItemAttributeSet(contentType: .content)
            attrs.title = item.title
            attrs.contentDescription = item.subtitle
            attrs.keywords = item.keywords
            return CSSearchableItem(uniqueIdentifier: "\(domainKey)|\(item.id)", domainIdentifier: csDomain, attributeSet: attrs)
        }
        CSSearchableIndex.default().indexSearchableItems(searchable, completionHandler: done)
    }

    private func clearSpotlight(csDomain: String, done: @escaping (Error?) -> Void) {
        CSSearchableIndex.default().deleteSearchableItems(withDomainIdentifiers: [csDomain], completionHandler: done)
    }
}
#endif
