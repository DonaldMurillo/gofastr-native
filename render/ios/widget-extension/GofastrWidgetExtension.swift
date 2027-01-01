import Foundation
import SwiftUI
import WidgetKit
#if canImport(UIKit)
import UIKit
#endif
#if canImport(ActivityKit) && !targetEnvironment(macCatalyst)
import ActivityKit
#endif

private enum GofastrWidgetConfiguration {
    static let kind = "dev.gofastr.summary"
    static var group: String { Bundle.main.object(forInfoDictionaryKey: "GofastrAppGroup") as? String ?? "" }
    static var scheme: String {
        let widgetScheme = Bundle.main.object(forInfoDictionaryKey: "GofastrWidgetScheme") as? String ?? ""
        if !widgetScheme.isEmpty { return widgetScheme }
        return Bundle.main.object(forInfoDictionaryKey: "GofastrLiveActivityScheme") as? String ?? ""
    }

    static func snapshot() -> MobileWidgetSnapshot? {
        guard !group.isEmpty, let directory = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: group) else { return nil }
        do {
            let bytes = try MobileWidgetStore.read(directory.appendingPathComponent(MobileWidgetStore.filename, isDirectory: false))
            let snapshot = try JSONDecoder().decode(MobileWidgetSnapshot.self, from: bytes)
            try snapshot.validate()
            return snapshot
        } catch { return nil }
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

private struct GofastrWidgetView: View {
    @Environment(\.widgetFamily) private var family
    let entry: GofastrWidgetEntry

    private var summary: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(entry.snapshot?.title ?? (Bundle.main.object(forInfoDictionaryKey: "CFBundleDisplayName") as? String ?? "App summary"))
                .font(.headline).lineLimit(1)
            if let text = entry.snapshot?.text, !text.isEmpty {
                Text(text).font(.subheadline).lineLimit(family == .systemSmall ? 2 : 3)
            }
            ForEach(Array((entry.snapshot?.items ?? []).prefix(family == .systemSmall ? 1 : 4)), id: \.id) { item in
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
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .widgetURL(GofastrWidgetConfiguration.destination(entry.snapshot))
        .privacySensitive()
    }

    @ViewBuilder var body: some View {
        if #available(iOSApplicationExtension 17.0, *) {
            summary.containerBackground(.background, for: .widget)
        } else {
            summary.padding().background(Color(.systemBackground))
        }
    }
}

struct GofastrSummaryWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: GofastrWidgetConfiguration.kind, provider: GofastrWidgetProvider()) { entry in
            GofastrWidgetView(entry: entry)
        }
        .configurationDisplayName("App summary")
        .description("Shows the summary published by the app. Tap to open it.")
        .supportedFamilies([.systemSmall, .systemMedium, .systemLarge])
    }
}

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
        let wantsAppIcon = state.leadingIcon.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "app-icon"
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
struct GofastrLiveActivityWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: GofastrLiveActivityAttributes.self) { context in
            let state = context.state
            let accent = GofastrLiveColor.color(state.accentHex, fallback: Color(red: 0.20, green: 0.83, blue: 0.60))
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
                    if !state.body.isEmpty {
                        Text(state.body)
                            .font(.footnote)
                            .foregroundColor(.white.opacity(0.88))
                            .lineLimit(2)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal, 4)
                            .padding(.top, 2)
                    }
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
        #if canImport(ActivityKit) && !targetEnvironment(macCatalyst)
        if #available(iOSApplicationExtension 16.2, *) {
            GofastrLiveActivityWidget()
        }
        #endif
    }
}
