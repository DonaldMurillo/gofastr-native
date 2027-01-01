import Foundation

enum MobileQuickActionsFailure: Error { case invalid, unavailable }

struct MobileQuickActionItem: Codable, Equatable {
    let id: String
    let title: String
    let subtitle: String?
    let icon: String?
    let route: String

    init(id: String, title: String, subtitle: String? = nil, icon: String? = nil, route: String) {
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.icon = icon
        self.route = route
    }

    static func validIcon(_ icon: String) -> Bool {
        switch icon {
        case "add", "bell", "bookmark", "calendar", "call", "camera", "check", "compose", "folder", "home", "mail", "message", "person", "pin", "play", "search", "settings", "share", "star":
            return true
        default:
            return false
        }
    }

    static func symbolName(for icon: String?) -> String? {
        switch icon ?? "" {
        case "add": return "plus.circle"
        case "bell": return "bell"
        case "bookmark": return "bookmark"
        case "calendar": return "calendar"
        case "call": return "phone"
        case "camera": return "camera"
        case "check": return "checkmark.circle"
        case "compose": return "square.and.pencil"
        case "folder": return "folder"
        case "home": return "house"
        case "mail": return "envelope"
        case "message": return "bubble.left"
        case "person": return "person"
        case "pin": return "pin"
        case "play": return "play"
        case "search": return "magnifyingglass"
        case "settings": return "gearshape"
        case "share": return "square.and.arrow.up"
        case "star": return "star"
        default: return nil
        }
    }
}

struct MobileQuickActionsRequest: Codable {
    let operation: String
    let items: [MobileQuickActionItem]?

    func validate() throws {
        switch operation {
        case "publish":
            guard let items, !items.isEmpty, items.count <= 4 else { throw MobileQuickActionsFailure.invalid }
            var ids = Set<String>()
            for item in items {
                guard MobileWidgetSnapshot.token(item.id), ids.insert(item.id).inserted,
                      !item.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                      MobileWidgetSnapshot.text(item.title, maximum: 64),
                      MobileWidgetSnapshot.text(item.subtitle ?? "", maximum: 128),
                      MobileWidgetSnapshot.localRoute(item.route) else { throw MobileQuickActionsFailure.invalid }
                if let icon = item.icon, !icon.isEmpty, !MobileQuickActionItem.validIcon(icon) {
                    throw MobileQuickActionsFailure.invalid
                }
            }
            guard try JSONEncoder().encode(self).count <= 8_192 else { throw MobileQuickActionsFailure.invalid }
        case "clear", "status":
            guard (items ?? []).isEmpty else { throw MobileQuickActionsFailure.invalid }
        default:
            throw MobileQuickActionsFailure.invalid
        }
    }
}

struct MobileQuickActionsState: Codable, Equatable {
    let published: Bool
    let count: Int
}

#if canImport(UIKit) && os(iOS)
import UIKit

/// Manages dynamic Home Screen Quick Actions (long-press app icon shortcuts).
enum MobileQuickActionsStore {
    private static let typePrefix = "dev.gofastr.quickaction."
    private static let routeKey = "route"

    static func perform(_ request: MobileQuickActionsRequest, completion: @escaping ([String: Any]) -> Void) {
        let apply = {
            do {
                try request.validate()
                switch request.operation {
                case "publish":
                    let items = (request.items ?? []).map { item -> UIApplicationShortcutItem in
                        let icon = MobileQuickActionItem.symbolName(for: item.icon).map { UIApplicationShortcutIcon(systemImageName: $0) }
                        return UIApplicationShortcutItem(
                            type: typePrefix + item.id,
                            localizedTitle: item.title,
                            localizedSubtitle: item.subtitle,
                            icon: icon,
                            userInfo: [routeKey: item.route as NSSecureCoding]
                        )
                    }
                    UIApplication.shared.shortcutItems = items
                case "clear":
                    UIApplication.shared.shortcutItems = []
                default:
                    break
                }
                let count = min(4, (UIApplication.shared.shortcutItems ?? []).filter { $0.type.hasPrefix(typePrefix) }.count)
                completion(["status": "completed", "quickActions": ["published": count > 0, "count": count]])
            } catch {
                completion(["status": "failed", "message": "Quick actions could not be updated."])
            }
        }
        if Thread.isMainThread { apply() } else { DispatchQueue.main.async(execute: apply) }
    }

    static func route(for shortcutItem: UIApplicationShortcutItem) -> String? {
        guard shortcutItem.type.hasPrefix(typePrefix),
              let route = shortcutItem.userInfo?[routeKey] as? String,
              MobileWidgetSnapshot.localRoute(route) else { return nil }
        return route
    }
}
#endif
