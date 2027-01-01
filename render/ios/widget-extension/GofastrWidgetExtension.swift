import Foundation
import SwiftUI
import WidgetKit
#if canImport(UIKit)
import UIKit
#endif
#if canImport(ActivityKit) && !targetEnvironment(macCatalyst)
import ActivityKit
#endif
#if canImport(AppIntents)
import AppIntents
#endif

enum GofastrWidgetConfiguration {
    static let kind = "dev.gofastr.summary"
    static let configurableKind = MobileWidgetStore.configurableKind
    static var group: String { Bundle.main.object(forInfoDictionaryKey: "GofastrAppGroup") as? String ?? "" }
    static var scheme: String {
        let widgetScheme = Bundle.main.object(forInfoDictionaryKey: "GofastrWidgetScheme") as? String ?? ""
        if !widgetScheme.isEmpty { return widgetScheme }
        return Bundle.main.object(forInfoDictionaryKey: "GofastrLiveActivityScheme") as? String ?? ""
    }

    static func snapshot(kind slot: String? = nil) -> MobileWidgetSnapshot? {
        guard !group.isEmpty, let directory = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: group) else { return nil }
        do {
            let bytes = try MobileWidgetStore.read(directory.appendingPathComponent(MobileWidgetStore.filename(forKind: slot), isDirectory: false))
            let snapshot = try JSONDecoder().decode(MobileWidgetSnapshot.self, from: bytes)
            try snapshot.validate()
            return snapshot
        } catch { return nil }
    }

    static func slotEntries() -> [MobileWidgetSlotEntry] {
        guard !group.isEmpty, let directory = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: group) else { return [] }
        return MobileWidgetStore.readIndex(in: directory)
    }

    static func destination(_ snapshot: MobileWidgetSnapshot?) -> URL? {
        destination(route: snapshot?.route)
    }

    static func destination(route: String?) -> URL? {
        guard !scheme.isEmpty, scheme.range(of: "^[a-z][a-z0-9+.-]{0,63}$", options: .regularExpression) != nil,
              let route, MobileWidgetSnapshot.localRoute(route) else { return nil }
        return URL(string: scheme + ":" + route)
    }
}

private struct GofastrWidgetEntry: TimelineEntry {
    let date: Date
    let snapshot: MobileWidgetSnapshot?
}

private struct GofastrWidgetProvider: TimelineProvider {
    func placeholder(in context: Context) -> GofastrWidgetEntry {
        GofastrWidgetEntry(date: Date(), snapshot: MobileWidgetSnapshot(title: "App summary", text: "Open the app to choose widget content.", route: "/", items: nil))
    }
    func getSnapshot(in context: Context, completion: @escaping (GofastrWidgetEntry) -> Void) {
        completion(GofastrWidgetEntry(date: Date(), snapshot: GofastrWidgetConfiguration.snapshot()))
    }
    func getTimeline(in context: Context, completion: @escaping (Timeline<GofastrWidgetEntry>) -> Void) {
        completion(Timeline(entries: [GofastrWidgetEntry(date: Date(), snapshot: GofastrWidgetConfiguration.snapshot())], policy: .never))
    }
}

private struct GofastrWidgetActionBar: View {
    let actions: [MobileWidgetAction]

    var body: some View {
        HStack(spacing: 6) {
            ForEach(Array(actions.prefix(3)), id: \.id) { action in
                if let url = GofastrWidgetConfiguration.destination(route: action.route) {
                    Link(destination: url) {
                        HStack(spacing: 4) {
                            if let icon = action.icon, !icon.isEmpty {
                                Image(systemName: MobileWidgetSnapshot.symbolName(for: icon))
                                    .font(.caption2.weight(.semibold))
                            }
                            Text(action.label)
                                .font(.caption2.weight(.semibold))
                                .lineLimit(1)
                        }
                        .padding(.horizontal, 8)
                        .padding(.vertical, 5)
                        .frame(maxWidth: .infinity)
                        .background(pillBackground(for: action.style))
                        .foregroundColor(pillForeground(for: action.style))
                        .clipShape(Capsule())
                    }
                    .accessibilityLabel(action.label)
                }
            }
        }
    }

    private func pillBackground(for style: String?) -> Color {
        switch style {
        case "primary": return Color.accentColor
        case "destructive": return Color.red.opacity(0.18)
        default: return Color.secondary.opacity(0.16)
        }
    }

    private func pillForeground(for style: String?) -> Color {
        switch style {
        case "primary": return .white
        case "destructive": return .red
        default: return .primary
        }
    }
}

private struct GofastrWidgetView: View {
    @Environment(\.widgetFamily) private var family
    let entry: GofastrWidgetEntry

    private var displayTitle: String {
        entry.snapshot?.title ?? (Bundle.main.object(forInfoDictionaryKey: "CFBundleDisplayName") as? String ?? "App summary")
    }

    @ViewBuilder
    private var homeSummary: some View {
        let actions = entry.snapshot?.actions ?? []
        let showActions = !actions.isEmpty && (family == .systemMedium || family == .systemLarge)
        let maxItems: Int = {
            if family == .systemSmall { return 1 }
            if family == .systemMedium { return showActions ? 2 : 3 }
            return 4
        }()
        VStack(alignment: .leading, spacing: 6) {
            Text(displayTitle)
                .font(.headline).lineLimit(1)
            if let text = entry.snapshot?.text, !text.isEmpty {
                Text(text).font(.subheadline).lineLimit(family == .systemSmall ? 2 : (showActions ? 2 : 3))
            }
            ForEach(Array((entry.snapshot?.items ?? []).prefix(maxItems)), id: \.id) { item in
                VStack(alignment: .leading, spacing: 1) {
                    Text(item.title).font(.subheadline).lineLimit(1)
                    if let subtitle = item.subtitle, !subtitle.isEmpty {
                        Text(subtitle).font(.caption).foregroundColor(.secondary).lineLimit(1)
                    }
                }
            }
            if entry.snapshot == nil {
                Text("Open the app to choose widget content.").font(.subheadline)
            }
            Spacer(minLength: 0)
            if showActions {
                GofastrWidgetActionBar(actions: actions)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .widgetURL(GofastrWidgetConfiguration.destination(entry.snapshot))
        .privacySensitive()
    }

    @available(iOSApplicationExtension 16.0, *)
    @ViewBuilder
    private var accessoryCircularView: some View {
        let acc = entry.snapshot?.accessory
        if let progress = acc?.progress {
            Gauge(value: min(max(progress, 0), 1)) {
                Image(systemName: MobileWidgetSnapshot.symbolName(for: acc?.icon, fallback: "app.fill"))
            } currentValueLabel: {
                Text(acc?.value ?? "\(Int((progress * 100).rounded()))%")
                    .font(.caption2.weight(.semibold))
                    .minimumScaleFactor(0.6)
                    .lineLimit(1)
            }
            .gaugeStyle(.accessoryCircular)
            .widgetURL(GofastrWidgetConfiguration.destination(entry.snapshot))
            .privacySensitive()
        } else {
            VStack(spacing: 2) {
                Image(systemName: MobileWidgetSnapshot.symbolName(for: acc?.icon, fallback: "square.grid.2x2.fill"))
                    .font(.body.weight(.semibold))
                Text(acc?.value ?? acc?.label ?? displayTitle)
                    .font(.caption2.weight(.semibold))
                    .lineLimit(1)
                    .minimumScaleFactor(0.6)
            }
            .widgetURL(GofastrWidgetConfiguration.destination(entry.snapshot))
            .privacySensitive()
        }
    }

    @available(iOSApplicationExtension 16.0, *)
    private var accessoryRectangularView: some View {
        let acc = entry.snapshot?.accessory
        return VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 4) {
                if let icon = acc?.icon, !icon.isEmpty {
                    Image(systemName: MobileWidgetSnapshot.symbolName(for: icon))
                        .font(.caption2.weight(.semibold))
                }
                Text(acc?.label ?? displayTitle)
                    .font(.headline)
                    .lineLimit(1)
            }
            if let value = acc?.value, !value.isEmpty {
                Text(value).font(.subheadline).lineLimit(1)
            } else if let text = entry.snapshot?.text, !text.isEmpty {
                Text(text).font(.caption).lineLimit(2)
            } else if let first = entry.snapshot?.items?.first {
                Text(first.title).font(.caption).lineLimit(1)
            }
            if let progress = acc?.progress {
                ProgressView(value: min(max(progress, 0), 1))
                    .progressViewStyle(.linear)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .widgetURL(GofastrWidgetConfiguration.destination(entry.snapshot))
        .privacySensitive()
    }

    @available(iOSApplicationExtension 16.0, *)
    private var accessoryInlineView: some View {
        let acc = entry.snapshot?.accessory
        let labelText = acc?.inline ?? acc?.value ?? entry.snapshot?.title ?? displayTitle
        return Label(labelText, systemImage: MobileWidgetSnapshot.symbolName(for: acc?.icon, fallback: "app.fill"))
            .widgetURL(GofastrWidgetConfiguration.destination(entry.snapshot))
            .privacySensitive()
    }

    @ViewBuilder
    private var content: some View {
        if #available(iOSApplicationExtension 16.0, *) {
            switch family {
            case .accessoryCircular:
                accessoryCircularView
            case .accessoryRectangular:
                accessoryRectangularView
            case .accessoryInline:
                accessoryInlineView
            default:
                homeSummary
            }
        } else {
            homeSummary
        }
    }

    @ViewBuilder var body: some View {
        if #available(iOSApplicationExtension 17.0, *) {
            content.containerBackground(.background, for: .widget)
        } else {
            content.padding().background(Color(.systemBackground))
        }
    }
}

private var supportedWidgetFamilies: [WidgetFamily] {
    if #available(iOSApplicationExtension 16.0, *) {
        return [.systemSmall, .systemMedium, .systemLarge, .accessoryCircular, .accessoryRectangular, .accessoryInline]
    }
    return [.systemSmall, .systemMedium, .systemLarge]
}

struct GofastrSummaryWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: GofastrWidgetConfiguration.kind, provider: GofastrWidgetProvider()) { entry in
            GofastrWidgetView(entry: entry)
        }
        .configurationDisplayName("App summary")
        .description("Shows the summary published by the app with quick actions and Lock Screen support.")
        .supportedFamilies(supportedWidgetFamilies)
    }
}

#if canImport(AppIntents)
@available(iOS 17.0, iOSApplicationExtension 17.0, *)
struct GofastrWidgetSlotEntity: AppEntity {
    static var typeDisplayRepresentation: TypeDisplayRepresentation = "Widget Feed"
    static var defaultQuery = GofastrWidgetSlotQuery()

    let id: String
    let title: String

    var displayRepresentation: DisplayRepresentation {
        DisplayRepresentation(title: "\(title)")
    }
}

@available(iOS 17.0, iOSApplicationExtension 17.0, *)
struct GofastrWidgetSlotQuery: EntityQuery {
    func entities(for identifiers: [String]) async throws -> [GofastrWidgetSlotEntity] {
        let all = availableSlots()
        let set = Set(identifiers)
        return all.filter { set.contains($0.id) }
    }

    func suggestedEntities() async throws -> [GofastrWidgetSlotEntity] {
        availableSlots()
    }

    func defaultResult() async -> GofastrWidgetSlotEntity? {
        availableSlots().first
    }

    private func availableSlots() -> [GofastrWidgetSlotEntity] {
        let entries = GofastrWidgetConfiguration.slotEntries()
        if entries.isEmpty {
            return [GofastrWidgetSlotEntity(id: MobileWidgetStore.defaultSlotEntityID, title: "Default summary")]
        }
        return entries.map {
            GofastrWidgetSlotEntity(id: $0.kind.isEmpty ? MobileWidgetStore.defaultSlotEntityID : $0.kind, title: $0.title)
        }
    }
}

@available(iOS 17.0, iOSApplicationExtension 17.0, *)
struct GofastrSelectWidgetKindIntent: WidgetConfigurationIntent {
    static var title: LocalizedStringResource = "Select Widget"
    static var description = IntentDescription("Choose which published feed this widget displays.")

    @Parameter(title: "Feed")
    var slot: GofastrWidgetSlotEntity?
}

@available(iOS 17.0, iOSApplicationExtension 17.0, *)
private struct GofastrConfigurableWidgetProvider: AppIntentTimelineProvider {
    func placeholder(in context: Context) -> GofastrWidgetEntry {
        GofastrWidgetEntry(date: Date(), snapshot: MobileWidgetSnapshot(title: "App feed", text: "Edit widget to pick a published feed.", route: "/", items: nil))
    }

    func snapshot(for configuration: GofastrSelectWidgetKindIntent, in context: Context) async -> GofastrWidgetEntry {
        let slot = configuration.slot?.id == MobileWidgetStore.defaultSlotEntityID ? nil : configuration.slot?.id
        return GofastrWidgetEntry(date: Date(), snapshot: GofastrWidgetConfiguration.snapshot(kind: slot))
    }

    func timeline(for configuration: GofastrSelectWidgetKindIntent, in context: Context) async -> Timeline<GofastrWidgetEntry> {
        let slot = configuration.slot?.id == MobileWidgetStore.defaultSlotEntityID ? nil : configuration.slot?.id
        let entry = GofastrWidgetEntry(date: Date(), snapshot: GofastrWidgetConfiguration.snapshot(kind: slot))
        return Timeline(entries: [entry], policy: .never)
    }
}

@available(iOS 17.0, iOSApplicationExtension 17.0, *)
struct GofastrConfigurableWidget: Widget {
    var body: some WidgetConfiguration {
        AppIntentConfiguration(kind: GofastrWidgetConfiguration.configurableKind, intent: GofastrSelectWidgetKindIntent.self, provider: GofastrConfigurableWidgetProvider()) { entry in
            GofastrWidgetView(entry: entry)
        }
        .configurationDisplayName("App feed")
        .description("Choose any named summary feed published by the app.")
        .supportedFamilies(supportedWidgetFamilies)
    }
}
#endif

#if canImport(ActivityKit) && !targetEnvironment(macCatalyst)
@available(iOSApplicationExtension 16.2, *)
private enum GofastrLiveColor {
    private static func rgba(_ hex: String) -> (Double, Double, Double, Double)? {
        var raw = hex.trimmingCharacters(in: .whitespacesAndNewlines)
        if raw.hasPrefix("#") { raw.removeFirst() }
        guard let value = UInt64(raw, radix: 16) else { return nil }
        switch raw.count {
        case 6:
            return (
                Double((value >> 16) & 0xFF) / 255.0,
                Double((value >> 8) & 0xFF) / 255.0,
                Double(value & 0xFF) / 255.0,
                1.0
            )
        case 8:
            return (
                Double((value >> 24) & 0xFF) / 255.0,
                Double((value >> 16) & 0xFF) / 255.0,
                Double((value >> 8) & 0xFF) / 255.0,
                Double(value & 0xFF) / 255.0
            )
        default:
            return nil
        }
    }

    static func color(_ hex: String, fallback: Color) -> Color {
        guard let (r, g, b, a) = rgba(hex) else { return fallback }
        return Color(red: r, green: g, blue: b, opacity: a)
    }

    static func isLight(_ hex: String) -> Bool {
        guard let (r, g, b, _) = rgba(hex) else { return true }
        return (0.299 * r + 0.587 * g + 0.114 * b) > 0.65
    }
}

@available(iOSApplicationExtension 16.2, *)
private struct GofastrLiveLeadingBadge: View {
    let state: GofastrLiveActivityAttributes.ContentState
    let size: CGFloat

    private static let bundledIcon: Image? = {
        #if canImport(UIKit)
        guard let url = Bundle.main.url(forResource: "LiveActivityBadge", withExtension: "png"),
              let ui = UIImage(contentsOfFile: url.path) else { return nil }
        return Image(uiImage: ui)
        #else
        return nil
        #endif
    }()

    var body: some View {
        let wantsAppIcon = state.leadingIcon.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "app"
        if wantsAppIcon, let icon = Self.bundledIcon {
            icon
                .resizable()
                .scaledToFill()
                .frame(width: size, height: size)
                .clipShape(Circle())
        } else {
            let bgHex = state.leadingTintHex.isEmpty ? "#FFFFFF" : state.leadingTintHex
            let bg = GofastrLiveColor.color(bgHex, fallback: .white)
            let fg: Color = GofastrLiveColor.isLight(bgHex) ? Color(red: 0.07, green: 0.07, blue: 0.09) : .white
            ZStack {
                Circle().fill(bg)
                if !state.leadingText.isEmpty {
                    Text(state.leadingText)
                        .font(.system(size: size * 0.52, weight: .bold, design: .rounded))
                        .foregroundColor(fg)
                        .minimumScaleFactor(0.6)
                        .lineLimit(1)
                } else {
                    Image(systemName: MobileLiveActivity.symbolName(for: state.leadingIcon, fallback: "app.fill"))
                        .font(.system(size: size * 0.52, weight: .bold))
                        .foregroundColor(fg)
                }
            }
            .frame(width: size, height: size)
        }
    }
}

@available(iOSApplicationExtension 16.2, *)
private struct GofastrLiveTrailingIndicator: View {
    let state: GofastrLiveActivityAttributes.ContentState
    let iconSize: CGFloat

    var body: some View {
        let accent = GofastrLiveColor.color(state.accentHex, fallback: Color(red: 0.20, green: 0.83, blue: 0.60))
        HStack(spacing: 4) {
            if !state.badge.isEmpty {
                Text(state.badge)
                    .font(.system(size: max(11, iconSize - 2), weight: .semibold, design: .rounded))
                    .monospacedDigit()
                    .foregroundColor(accent)
                    .lineLimit(1)
            }
            Image(systemName: MobileLiveActivity.symbolName(for: state.trailingIcon, fallback: "bubble.left.fill"))
                .font(.system(size: iconSize, weight: .semibold))
                .foregroundColor(accent)
        }
    }
}

@available(iOSApplicationExtension 16.2, *)
private struct GofastrLiveActionRow: View {
    let actions: [MobileLiveActivityAction]
    let accent: Color

    var body: some View {
        HStack(spacing: 8) {
            ForEach(Array(actions.prefix(2)), id: \.id) { action in
                if let url = GofastrWidgetConfiguration.destination(route: action.route) {
                    let isDestructive = action.style == "destructive"
                    let isPrimary = action.style == "primary"
                    Link(destination: url) {
                        HStack(spacing: 4) {
                            if let icon = action.icon, !icon.isEmpty {
                                Image(systemName: MobileLiveActivity.symbolName(for: icon, fallback: "arrow.up.right"))
                                    .font(.caption2.weight(.semibold))
                            }
                            Text(action.label)
                                .font(.caption2.weight(.semibold))
                                .lineLimit(1)
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .frame(maxWidth: .infinity)
                        .background(isDestructive ? Color.red.opacity(0.28) : (isPrimary ? accent : Color.white.opacity(0.16)))
                        .foregroundColor(isDestructive ? Color.red : (isPrimary ? Color.black : Color.white))
                        .clipShape(Capsule())
                    }
                    .accessibilityLabel(action.label)
                }
            }
        }
    }
}

@available(iOSApplicationExtension 16.2, *)
struct GofastrLiveActivityWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: GofastrLiveActivityAttributes.self) { context in
            let state = context.state
            let accent = GofastrLiveColor.color(state.accentHex, fallback: Color(red: 0.20, green: 0.83, blue: 0.60))
            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .center, spacing: 12) {
                    GofastrLiveLeadingBadge(state: state, size: 36)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(state.title)
                                .font(.subheadline.weight(.semibold))
                                .foregroundColor(.white)
                                .lineLimit(1)
                            if !state.subtitle.isEmpty {
                                Text(state.subtitle)
                                    .font(.caption)
                                    .foregroundColor(.white.opacity(0.68))
                                    .lineLimit(1)
                            }
                        }
                        if !state.body.isEmpty {
                            Text(state.body)
                                .font(.footnote)
                                .foregroundColor(.white.opacity(0.86))
                                .lineLimit(2)
                        }
                    }
                    Spacer(minLength: 4)
                    GofastrLiveTrailingIndicator(state: state, iconSize: 16)
                }
                if !state.actions.isEmpty {
                    GofastrLiveActionRow(actions: state.actions, accent: accent)
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            .activityBackgroundTint(Color.black.opacity(0.86))
            .activitySystemActionForegroundColor(accent)
            .widgetURL(GofastrWidgetConfiguration.destination(route: state.route))
        } dynamicIsland: { context in
            let state = context.state
            let accent = GofastrLiveColor.color(state.accentHex, fallback: Color(red: 0.20, green: 0.83, blue: 0.60))
            let url = GofastrWidgetConfiguration.destination(route: state.route)
            return DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    GofastrLiveLeadingBadge(state: state, size: 32)
                        .padding(.leading, 4)
                }
                DynamicIslandExpandedRegion(.trailing) {
                    GofastrLiveTrailingIndicator(state: state, iconSize: 16)
                        .padding(.trailing, 4)
                }
                DynamicIslandExpandedRegion(.center) {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(state.title)
                            .font(.subheadline.weight(.semibold))
                            .foregroundColor(.white)
                            .lineLimit(1)
                        if !state.subtitle.isEmpty {
                            Text(state.subtitle)
                                .font(.caption)
                                .foregroundColor(.white.opacity(0.7))
                                .lineLimit(1)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                DynamicIslandExpandedRegion(.bottom) {
                    VStack(alignment: .leading, spacing: 6) {
                        if !state.body.isEmpty {
                            Text(state.body)
                                .font(.footnote)
                                .foregroundColor(.white.opacity(0.88))
                                .lineLimit(2)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        if !state.actions.isEmpty {
                            GofastrLiveActionRow(actions: state.actions, accent: accent)
                        }
                    }
                    .padding(.horizontal, 4)
                    .padding(.top, 2)
                }
            } compactLeading: {
                GofastrLiveLeadingBadge(state: state, size: 22)
            } compactTrailing: {
                GofastrLiveTrailingIndicator(state: state, iconSize: 14)
            } minimal: {
                Image(systemName: MobileLiveActivity.symbolName(for: state.trailingIcon, fallback: "bubble.left.fill"))
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundColor(accent)
            }
            .widgetURL(url)
            .keylineTint(accent)
        }
    }
}
#endif

@main
struct GofastrWidgetBundle: WidgetBundle {
    @WidgetBundleBuilder
    var body: some Widget {
        GofastrSummaryWidget()
        #if canImport(AppIntents)
        if #available(iOSApplicationExtension 17.0, *) {
            GofastrConfigurableWidget()
        }
        #endif
        #if canImport(ActivityKit) && !targetEnvironment(macCatalyst)
        if #available(iOSApplicationExtension 16.2, *) {
            GofastrLiveActivityWidget()
        }
        #endif
        #if GOFASTR_HAS_CONTROLS
        if #available(iOS 18.0, iOSApplicationExtension 18.0, *) {
            GofastrGeneratedControlsBundle().body
        }
        #endif
    }
}
