import Foundation

struct MobileLiveActivityAction: Codable, Equatable, Hashable {
    let id: String
    let label: String
    let icon: String?
    let route: String
    let style: String?

    init(id: String, label: String, icon: String? = nil, route: String, style: String? = nil) {
        self.id = id
        self.label = label
        self.icon = icon
        self.route = route
        self.style = style
    }
}

struct MobileLiveActivity: Codable, Equatable, Hashable {
    let id: String
    let title: String
    let subtitle: String?
    let body: String?
    let badge: String?
    let leadingIcon: String?
    let leadingText: String?
    let leadingTintHex: String?
    let trailingIcon: String?
    let accentHex: String?
    let route: String?
    let alertRevision: String?
    let actions: [MobileLiveActivityAction]?

    func destinationURL(scheme: String) -> URL? {
        guard !scheme.isEmpty,
              scheme.range(of: "^[a-z][a-z0-9+.-]{0,63}$", options: .regularExpression) != nil,
              let route, MobileWidgetSnapshot.localRoute(route) else { return nil }
        return URL(string: scheme + ":" + route)
    }

    static func symbolName(for token: String?, fallback: String) -> String {
        switch token ?? "" {
        case "add": return "plus.circle.fill"
        case "app": return "square.grid.2x2.fill"
        case "bars": return "chart.bar.fill"
        case "message": return "bubble.left.fill"
        case "chat": return "message.fill"
        case "bell": return "bell.fill"
        case "check": return "checkmark.circle.fill"
        case "call": return "phone.fill"
        case "sparkle": return "sparkles"
        case "clock": return "clock.fill"
        case "person": return "person.fill"
        case "dot": return "circle.fill"
        case "play": return "play.fill"
        case "pause": return "pause.fill"
        case "stop": return "stop.fill"
        default: return fallback
        }
    }
}

#if canImport(ActivityKit) && os(iOS) && !targetEnvironment(macCatalyst)
import ActivityKit

@available(iOS 16.2, iOSApplicationExtension 16.2, *)
struct GofastrLiveActivityAttributes: ActivityAttributes {
    struct ContentState: Codable, Hashable {
        var title: String
        var subtitle: String
        var body: String
        var badge: String
        var leadingIcon: String
        var leadingText: String
        var leadingTintHex: String
        var trailingIcon: String
        var accentHex: String
        var route: String
        var actions: [MobileLiveActivityAction]
    }

    var activityID: String
}

@available(iOS 16.2, iOSApplicationExtension 16.2, *)
actor MobileLiveActivityCoordinator {
    static let shared = MobileLiveActivityCoordinator()

    private var lastModel: MobileLiveActivity?
    private var desiredModel: MobileLiveActivity?
    private var hasDesired = false
    private var reconciling = false

    func sync(_ model: MobileLiveActivity?) async {
        desiredModel = model
        hasDesired = true
        guard !reconciling else { return }
        reconciling = true
        defer { reconciling = false }
        while hasDesired {
            let target = desiredModel
            hasDesired = false
            await reconcile(target)
        }
    }

    private func reconcile(_ model: MobileLiveActivity?) async {
        guard Bundle.main.object(forInfoDictionaryKey: "GofastrLiveActivities") as? Bool == true else { return }
        guard ActivityAuthorizationInfo().areActivitiesEnabled else { return }

        let running = Activity<GofastrLiveActivityAttributes>.activities
        guard let model else {
            lastModel = nil
            for activity in running {
                await activity.end(nil, dismissalPolicy: .immediate)
            }
            return
        }

        let validatedActions = Array((model.actions ?? []).prefix(2).filter {
            MobileWidgetSnapshot.token($0.id)
                && !$0.label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                && MobileWidgetSnapshot.text($0.label, maximum: 32)
                && MobileWidgetSnapshot.localRoute($0.route)
        })
        let state = GofastrLiveActivityAttributes.ContentState(
            title: model.title,
            subtitle: model.subtitle ?? "",
            body: model.body ?? "",
            badge: model.badge ?? "",
            leadingIcon: model.leadingIcon ?? "",
            leadingText: model.leadingText ?? "",
            leadingTintHex: model.leadingTintHex ?? "",
            trailingIcon: model.trailingIcon ?? "message",
            accentHex: model.accentHex ?? "#34D399",
            route: model.route ?? "",
            actions: validatedActions
        )
        let content = ActivityContent(state: state, staleDate: Date().addingTimeInterval(3600))

        if let existing = running.first(where: { $0.attributes.activityID == model.id && $0.activityState == .active }) {
            for extra in running where extra.id != existing.id {
                await extra.end(nil, dismissalPolicy: .immediate)
            }
            if hasDesired || lastModel == model { return }
            let alertChanged = (model.alertRevision ?? "").isEmpty == false && model.alertRevision != lastModel?.alertRevision
            let alert: AlertConfiguration? = alertChanged
                ? AlertConfiguration(title: LocalizedStringResource(stringLiteral: model.title),
                                     body: LocalizedStringResource(stringLiteral: model.body ?? model.subtitle ?? model.title),
                                     sound: .default)
                : nil
            lastModel = model
            await existing.update(content, alertConfiguration: alert)
            return
        }

        for stale in running {
            await stale.end(nil, dismissalPolicy: .immediate)
        }
        if hasDesired { return }
        do {
            _ = try Activity.request(
                attributes: GofastrLiveActivityAttributes(activityID: model.id),
                content: content,
                pushType: nil
            )
            lastModel = model
        } catch {
            // ActivityKit refuses requests while backgrounded or restricted by the OS.
        }
    }
}
#endif
