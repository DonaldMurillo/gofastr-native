# Home-screen widgets

Widgets use one shared Go contract on Android and iOS. The app publishes a
small, public summary. The OS reads that saved summary without starting the Go
runtime or opening the database. Every installed widget shows the same summary.

Enable the native host with `--widgets --url-scheme notes-demo`. On iOS, also
provide `--app-group group.your.bundle.id`. The app and WidgetKit extension must
have that App Group entitlement. Widgets are disabled in builds that omit the
flag. WebView hosts do not advertise this capability.

Publish from an admitted Go action with a typed device service:

```go
nativeui.ServiceRequest{
    ID: "publish-summary",
    Widget: &widgets.Request{
        Operation: widgets.Publish,
        Snapshot: &widgets.Snapshot{
            Title: "Recent notes",
            Text:  "Last updated in the app",
            Route: "/notes",
            Items: []widgets.Item{
                {ID: "shopping", Title: "Shopping", Subtitle: "Milk and bread"},
            },
            Actions: []widgets.Action{
                {ID: "new-note", Label: "New note", Route: "/notes/new"},
            },
        },
    },
}
```

Use `widgets.Clear` to remove the saved summary, or `widgets.Status` to inspect
whether a valid summary is saved. Neither operation takes a snapshot. A
completed service has `Widget: &widgets.State{Published: true}` after publishing
and `Published: false` after clearing. Status reports either state. This state
does not report installed widget count or prove that the launcher has refreshed.
Publishing does not add a widget to the user's home screen. The user adds it
through the system widget picker.

The contract allows four items and up to three interactive actions
(`widgets.MaxActions = 3`). Titles are at most 200 UTF-8 bytes, summary text
2,048 bytes, item subtitles 512 bytes, action labels non-blank plain text of at
most 64 bytes, and the whole snapshot 16 KiB of JSON. Item IDs and action IDs
are unique tokens of at most 64 ASCII characters within their respective lists.
The snapshot route and every action route must be local routes of at most 2,048
bytes and must resolve to registered routes in `nativeui.App`. Items are summary
text; actions are optional buttons that open their own validated local route
when tapped. Normal Go navigation, departure guards, and authorization rules
still apply when the app opens. Publish again when the app changes the data, or
clear the snapshot when the user signs out.

### Interactive widget actions, Lock Screen accessories, and multi-kind slots

Plain snapshots without `Actions` continue to require only `widgets/v1`.
Publishing a snapshot with one to three `Actions` requires both `widgets/v1`
and `widget-actions/v1` (`nativeui.CapabilityWidgetActions`) to be
`SupportAvailable` in the negotiated contract, and must be initiated by an
explicit non-committing screen action (service, file, and presentation
continuations are refused with `invalid_request`).

Optional `Request.Kind` (a safe token up to 64 characters) publishes up to
`widgets.MaxKinds` (8) independent named feeds alongside the default summary.
Optional `Snapshot.Accessory` (`Inline`, `Label`, `Value`, `Progress` in
`[0, 1]`, and `Icon`) supplies compact Lock Screen and StandBy data, and each
`Action` may include an optional `Icon` token and `Style` (`"primary"` or
`"destructive"`).

Platform support for `widget-actions/v1`:

- **Native Android** (`--widgets --url-scheme`): supported, up to 3 action
  buttons (`MaxActions = 3`).
- **Native iOS** (`--widgets --url-scheme --app-group`): supported, up to 3
  action buttons on medium and large widgets (`Link(destination:)`), Lock
  Screen and StandBy accessory families (`.accessoryCircular`,
  `.accessoryRectangular`, `.accessoryInline` on iOS 16+), and multi-kind
  `AppIntentConfiguration` feed selection on iOS 17+.
- **Desktop (`appkit`, `win32`, `gtk`, `gpu`) and WebView**: widgets and widget
  actions are unavailable.

Widget content can be visible outside the app. Do not include passwords,
tokens, private attachment bytes, or text that requires biometric authentication.
The iOS view marks its content as privacy sensitive so supported system contexts
can redact it, but that is not a promise that the summary is hidden everywhere.

## Android adapter

`HomeWidget` is an API 24 compatible `AppWidgetProvider`. It stores the bounded
JSON in private app preferences, redraws installed widgets after publish/clear,
and restores their summary when the launcher requests an update. A background
worker performs storage, and the service completes once on the main thread.
The bundled RemoteViews layout displays the title, a multiline summary, and a
horizontal action row holding up to three bounded `Button` slots
(`gofastr_widget_action_1` through `gofastr_widget_action_3`). Unused slots and
the action row itself stay `GONE` when fewer than three (or zero) actions are
published, and `widgets.Clear` clears all button labels, content descriptions,
and click intents. Available height limits visible summary lines. Resize
requests redraw the summary and buttons.

Packaging includes a receiver only when enabled, with an `APPWIDGET_UPDATE`
intent filter and `android.appwidget.provider` metadata pointing at
`@xml/gofastr_widget`. The provider XML uses
`@layout/gofastr_widget`, enables horizontal and vertical resizing,
and sets `updatePeriodMillis="0"`. The application metadata
`dev.gofastr.nativeui.widgetScheme` supplies the configured URL scheme.
Immutable pending intents explicitly target the containing app's launcher
component. The widget body opens `scheme:/local/route` as an ordinary deep
link. Each action button carries an opaque random token in its intent data.
Android stores the tokens and snapshot together in private app preferences.
Both cold launches (`onCreate`) and warm launches (`onNewIntent`) resolve
the token to an action in the current validated snapshot before handing its
route to Go's normal route resolution, departure guard, and protected-screen
locking. Clearing or replacing the snapshot retires all of its tokens, even
if the launcher still holds an old pending intent. Older Go runtimes
that reject `widget-actions/v1` during `hello` downgrade cleanly to `widgets/v1`
alone.

## iOS adapter

`GofastrWidgets.swift` contains Foundation wire types and `MobileWidgetStore`.
The store atomically replaces `gofastr-widget-v1.json` (or
`gofastr-widget-v1-<kind>.json` for named slots) and maintains a bounded slot
index (`gofastr-widget-index-v1.json`, up to 8 entries) in the App Group
container, using file protection until the first device unlock after restart.
It requests `WidgetCenter.reloadTimelines` for `dev.gofastr.summary` and
`dev.gofastr.configurable`. WidgetKit controls when that request takes effect.
Completion reports stored content, not screen display.

`render/ios/widget-extension/GofastrWidgetExtension.swift` is a separate WidgetKit
executable. Compile it together with `GofastrWidgets.swift` and
`GofastrLiveActivities.swift`, and embed the signed result in the app's
`PlugIns` directory. Do not compile its `@main` entry point into the containing
app. The separate `ios.WidgetSources` embedded filesystem keeps these sources
out of the normal renderer source collection. The extension Info.plist needs
`GofastrAppGroup` and `GofastrWidgetScheme`. Its extension point is
`com.apple.widgetkit-extension`. The app and extension share the App Group
entitlement. No Go framework is linked into the extension.

`GofastrSummaryWidget` supports small, medium, and large Home Screen families
as well as Lock Screen and StandBy `.accessoryCircular`, `.accessoryRectangular`,
and `.accessoryInline` families on iOS 16+. Medium and large layouts render up
to 3 validated `Link(destination:)` action buttons that route back through the
app's URL scheme and normal navigation guards. On iOS 17+,
`GofastrConfigurableWidget` (`AppIntentConfiguration`) lets users place
multiple widgets and pick any published named `Kind` feed from "Edit Widget".
`GofastrLiveActivityWidget` also renders up to 2 interactive `LiveActivity.Actions`
buttons on the Lock Screen banner and expanded Dynamic Island bottom region.
A missing, protected, or damaged file displays an empty state.

## Home-screen quick actions and Spotlight indexing

Apps can also publish up to 4 dynamic home-screen app-icon quick actions with
`device/quickactions` (`quick-actions/v1`, supported on native iOS via
`UIApplicationShortcutItem` and Android API 25+ via `ShortcutManager`) and up
to 64 bounded public search/AppEntity records per domain with `device/spotlight`
(`spotlight/v1`, supported on native iOS via CoreSpotlight `CSSearchableIndex`
and App Group entity storage). Every quick-action and Spotlight route is
validated against registered routes in `nativeui.App`, requires an explicit
non-committing action, and opens through the app's standard navigation guards.

## Validation

`go test ./device/widgets ./nativeui ./render/ios` checks the Go validators,
capability gating, registered-route resolution, and explicit non-committing
action admission. Controlled JDK 17 JVM fixture tests in
`cmd/gofastr-native/android_ui_components_test.go` compile unmodified
`HomeWidget.java` and extracted `GofastrActivity` launch and handshake logic
against stubbed Android APIs to verify 1-to-3 action rendering, hidden unused
slots, invalid-publish state preservation, cold and warm rejection of unverified
markers and retired tokens, ordinary deep links, and legacy-hello downgrade. On
macOS, `TestWidgetSwiftContract` compiles and executes the actual Foundation DTOs
against Go-produced JSON, including false state values, duplicate IDs, unsafe
routes, and encoded path traversal. Android SDK compilation and `aapt2` widget
resource linking are part of `go test ./cmd/gofastr-native`.

Android 14 x86-64 acceptance previously exercised plain snapshots with a
separate AppWidgetHost to render the real RemoteViews, follow its tap into the
declared Go route, and observe clearing. The host test caught that
`TwoLineListItem` cannot be inflated by RemoteViews; the bundled layout uses
supported `LinearLayout`, `TextView`, and `Button` controls.

For interactive widget actions on Android: Android emulator runs, physical-device
home-screen widget pinning, cold-launch and warm-launch button taps, and TalkBack
acceptance are **NOT RUN**. Windows cannot compile WidgetKit or run an iOS
widget. Launcher/gallery installation and resizing, protected-device behavior,
other Android versions, physical devices, and WidgetKit refresh timing still
need platform acceptance.

Platform references: [Android app widgets](https://developer.android.com/develop/ui/views/appwidgets/overview),
[creating a WidgetKit extension](https://developer.apple.com/documentation/widgetkit/creating-a-widget-extension),
and [WidgetKit reload timing](https://developer.apple.com/documentation/widgetkit/keeping-a-widget-up-to-date).
