import Foundation

enum MobileWidgetFailure: Error { case invalid, unavailable }

struct MobileWidgetItem: Codable {
    let id: String
    let title: String
    let subtitle: String?
}

struct MobileWidgetAction: Codable, Equatable, Hashable {
    let id: String
    let label: String
    let route: String
    let icon: String?
    let style: String?

    init(id: String, label: String, route: String, icon: String? = nil, style: String? = nil) {
        self.id = id
        self.label = label
        self.route = route
        self.icon = icon
        self.style = style
    }
}

struct MobileWidgetAccessory: Codable, Equatable, Hashable {
    let inline: String?
    let label: String?
    let value: String?
    let progress: Double?
    let icon: String?

    init(inline: String? = nil, label: String? = nil, value: String? = nil, progress: Double? = nil, icon: String? = nil) {
        self.inline = inline
        self.label = label
        self.value = value
        self.progress = progress
        self.icon = icon
    }
}

struct MobileWidgetSlotEntry: Codable, Equatable, Hashable {
    let kind: String
    let title: String
}

struct MobileWidgetSnapshot: Codable {
    let title: String
    let text: String?
    let route: String
    let items: [MobileWidgetItem]?
    let actions: [MobileWidgetAction]?
    let accessory: MobileWidgetAccessory?

    init(title: String, text: String?, route: String, items: [MobileWidgetItem]?, actions: [MobileWidgetAction]? = nil, accessory: MobileWidgetAccessory? = nil) {
        self.title = title
        self.text = text
        self.route = route
        self.items = items
        self.actions = actions
        self.accessory = accessory
    }

    func validate() throws {
        guard !title.isEmpty, Self.text(title, maximum: 200),
              Self.text(text ?? "", maximum: 2_048, multiline: true),
              Self.localRoute(route), (items ?? []).count <= 4, (actions ?? []).count <= 3 else { throw MobileWidgetFailure.invalid }
        var identifiers = Set<String>()
        for item in items ?? [] {
            guard Self.token(item.id), identifiers.insert(item.id).inserted,
                  !item.title.isEmpty, Self.text(item.title, maximum: 200),
                  Self.text(item.subtitle ?? "", maximum: 512, multiline: true) else { throw MobileWidgetFailure.invalid }
        }
        var actionIDs = Set<String>()
        for action in actions ?? [] {
            guard Self.token(action.id), actionIDs.insert(action.id).inserted,
                  !action.label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                  Self.text(action.label, maximum: 64),
                  Self.localRoute(action.route) else { throw MobileWidgetFailure.invalid }
            if let icon = action.icon, !icon.isEmpty, !Self.validIcon(icon) { throw MobileWidgetFailure.invalid }
            if let style = action.style, !style.isEmpty, style != "primary", style != "destructive" { throw MobileWidgetFailure.invalid }
        }
        if let accessory {
            guard Self.text(accessory.inline ?? "", maximum: 64),
                  Self.text(accessory.label ?? "", maximum: 32),
                  Self.text(accessory.value ?? "", maximum: 32) else { throw MobileWidgetFailure.invalid }
            if let icon = accessory.icon, !icon.isEmpty, !Self.validIcon(icon) { throw MobileWidgetFailure.invalid }
            if let progress = accessory.progress, (!progress.isFinite || progress < 0 || progress > 1) { throw MobileWidgetFailure.invalid }
            let hasContent = !(accessory.inline ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                || !(accessory.label ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                || !(accessory.value ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                || accessory.progress != nil
                || !(accessory.icon ?? "").isEmpty
            guard hasContent else { throw MobileWidgetFailure.invalid }
        }
        guard try JSONEncoder().encode(self).count <= 16_384 else { throw MobileWidgetFailure.invalid }
    }

    static func token(_ value: String, maximum: Int = 64) -> Bool {
        !value.isEmpty && value.utf8.count <= maximum && value.utf8.allSatisfy({
            (48...57).contains($0) || (65...90).contains($0) || (97...122).contains($0) || [46, 95, 58, 45].contains($0)
        })
    }

    static func validIcon(_ icon: String) -> Bool {
        switch icon {
        case "add", "app", "bell", "bolt", "bookmark", "calendar", "camera", "check", "clock", "compose", "dot", "message", "pause", "person", "pin", "play", "refresh", "search", "star":
            return true
        default:
            return false
        }
    }

    static func symbolName(for token: String?, fallback: String = "arrow.up.right") -> String {
        switch token ?? "" {
        case "add": return "plus.circle.fill"
        case "app": return "square.grid.2x2.fill"
        case "bell": return "bell.fill"
        case "bolt": return "bolt.fill"
        case "bookmark": return "bookmark.fill"
        case "calendar": return "calendar"
        case "camera": return "camera.fill"
        case "check": return "checkmark.circle.fill"
        case "clock": return "clock.fill"
        case "compose": return "square.and.pencil"
        case "dot": return "circle.fill"
        case "message": return "bubble.left.fill"
        case "pause": return "pause.fill"
        case "person": return "person.fill"
        case "pin": return "pin.fill"
        case "play": return "play.fill"
        case "refresh": return "arrow.clockwise"
        case "search": return "magnifyingglass"
        case "star": return "star.fill"
        default: return fallback
        }
    }

    static func text(_ value: String, maximum: Int, multiline: Bool = false) -> Bool {
        value.utf8.count <= maximum && !value.unicodeScalars.contains(where: {
            CharacterSet.controlCharacters.contains($0) && !(multiline && ($0.value == 9 || $0.value == 10))
        })
    }

    static func localRoute(_ route: String) -> Bool {
        guard route.hasPrefix("/"), !route.hasPrefix("//"), text(route, maximum: 2_048),
              !route.unicodeScalars.contains(where: CharacterSet.whitespacesAndNewlines.contains),
              !route.contains("\\"), !route.contains("#"),
              let components = URLComponents(string: route), components.scheme == nil, components.host == nil,
              let path = components.percentEncodedPath.removingPercentEncoding,
              !path.contains("//"), !path.contains("\\"), !path.contains("?"), !path.contains("#"),
              !components.percentEncodedPath.lowercased().contains("%2f"),
              let decoded = route.removingPercentEncoding, text(decoded, maximum: 2_048) else { return false }
        // URLComponents can repair stray percent signs; reject these rather than
        // opening a route that differs from the admitted Go request.
        let bytes = Array(route.utf8)
        for index in bytes.indices where bytes[index] == 37 {
            guard index + 2 < bytes.count, hex(bytes[index + 1]), hex(bytes[index + 2]) else { return false }
        }
        return !path.split(separator: "/").contains(where: { $0 == "." || $0 == ".." })
    }

    private static func hex(_ value: UInt8) -> Bool {
        (48...57).contains(value) || (65...70).contains(value) || (97...102).contains(value)
    }
}

struct MobileWidgetRequest: Codable {
    static let defaultFilename = "gofastr-widget-v1.json"
    static let defaultSlotEntityID = "$default"

    let operation: String
    let kind: String?
    let snapshot: MobileWidgetSnapshot?

    init(operation: String, kind: String? = nil, snapshot: MobileWidgetSnapshot? = nil) {
        self.operation = operation
        self.kind = kind
        self.snapshot = snapshot
    }

    static func filename(forKind kind: String?) -> String {
        guard let kind, !kind.isEmpty, kind != defaultSlotEntityID, MobileWidgetSnapshot.token(kind) else {
            return defaultFilename
        }
        return "gofastr-widget-v1-\(kind).json"
    }

    func validate() throws {
        if let kind, !kind.isEmpty, !MobileWidgetSnapshot.token(kind) {
            throw MobileWidgetFailure.invalid
        }
        switch operation {
        case "publish":
            guard let snapshot else { throw MobileWidgetFailure.invalid }
            try snapshot.validate()
        case "clear", "status":
            guard snapshot == nil else { throw MobileWidgetFailure.invalid }
        default: throw MobileWidgetFailure.invalid
        }
    }
}

struct MobileWidgetState: Codable {
    let published: Bool
    let kind: String?

    init(published: Bool, kind: String? = nil) {
        self.published = published
        self.kind = kind
    }
}

#if canImport(WidgetKit) && os(iOS)
import WidgetKit

/// Stores bounded public summaries in the app group. WidgetKit consumes only
/// these validated JSON files; the widget extension never starts the Go runtime.
final class MobileWidgetStore {
    static let filename = MobileWidgetRequest.defaultFilename
    static let indexFilename = "gofastr-widget-index-v1.json"
    static let configurableKind = "dev.gofastr.configurable"
    static let defaultSlotEntityID = MobileWidgetRequest.defaultSlotEntityID
    static let maxKinds = 8

    private let appGroup: String
    private let kind: String
    private let queue = DispatchQueue(label: "dev.gofastr.widget", qos: .utility)

    init(appGroup: String, kind: String = "dev.gofastr.summary") {
        self.appGroup = appGroup
        self.kind = kind
    }

    var available: Bool {
        !appGroup.isEmpty && FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroup) != nil
    }

    static func filename(forKind kind: String?) -> String {
        MobileWidgetRequest.filename(forKind: kind)
    }

    static func readIndex(in directory: URL) -> [MobileWidgetSlotEntry] {
        let url = directory.appendingPathComponent(indexFilename, isDirectory: false)
        guard let data = try? read(url),
              let decoded = try? JSONDecoder().decode([MobileWidgetSlotEntry].self, from: data) else {
            return []
        }
        return Array(decoded.filter {
            ($0.kind.isEmpty || MobileWidgetSnapshot.token($0.kind)) && MobileWidgetSnapshot.text($0.title, maximum: 200)
        }.prefix(maxKinds))
    }

    private static func updateIndex(in directory: URL, kind: String, title: String?) {
        var entries = readIndex(in: directory).filter { $0.kind != kind }
        if let title, !title.isEmpty {
            entries.insert(MobileWidgetSlotEntry(kind: kind, title: title), at: 0)
            if entries.count > maxKinds { entries = Array(entries.prefix(maxKinds)) }
        }
        let url = directory.appendingPathComponent(indexFilename, isDirectory: false)
        if entries.isEmpty {
            try? FileManager.default.removeItem(at: url)
            return
        }
        if let data = try? JSONEncoder().encode(entries), data.count <= 16_384 {
            try? data.write(to: url, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
        }
    }

    /// Completion returns on main exactly once. A completed publish means the
    /// file was saved and a reload requested, not that WidgetKit displayed it.
    func perform(_ request: MobileWidgetRequest, completion: @escaping ([String: Any]) -> Void) {
        queue.async {
            let result: [String: Any]
            do {
                guard self.available, let directory = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: self.appGroup) else {
                    DispatchQueue.main.async { completion(["status": "unsupported"]) }
                    return
                }
                try request.validate()
                let slot = request.kind ?? ""
                let file = directory.appendingPathComponent(Self.filename(forKind: request.kind), isDirectory: false)
                switch request.operation {
                case "publish":
                    guard let snapshot = request.snapshot else { throw MobileWidgetFailure.invalid }
                    let content = try JSONEncoder().encode(snapshot)
                    try content.write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
                    Self.updateIndex(in: directory, kind: slot, title: snapshot.title)
                case "clear":
                    do { try FileManager.default.removeItem(at: file) }
                    catch let error as CocoaError where error.code == .fileNoSuchFile { }
                    Self.updateIndex(in: directory, kind: slot, title: nil)
                default: break
                }
                let published: Bool
                if FileManager.default.fileExists(atPath: file.path) {
                    let bytes = try Self.read(file)
                    let snapshot = try JSONDecoder().decode(MobileWidgetSnapshot.self, from: bytes)
                    try snapshot.validate()
                    published = true
                } else { published = false }
                if request.operation != "status" {
                    WidgetCenter.shared.reloadTimelines(ofKind: self.kind)
                    WidgetCenter.shared.reloadTimelines(ofKind: Self.configurableKind)
                }
                var widget: [String: Any] = ["published": published]
                if !slot.isEmpty { widget["kind"] = slot }
                result = ["status": "completed", "widget": widget]
            } catch {
                result = ["status": "failed", "message": "The widget snapshot could not be updated."]
            }
            DispatchQueue.main.async { completion(result) }
        }
    }

    static func read(_ file: URL) throws -> Data {
        let handle = try FileHandle(forReadingFrom: file)
        defer { try? handle.close() }
        let content = try handle.read(upToCount: 16_385) ?? Data()
        guard !content.isEmpty, content.count <= 16_384 else { throw MobileWidgetFailure.invalid }
        return content
    }
}
#endif
