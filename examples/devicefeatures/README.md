# Native device features

`featuresnative` demonstrates native device services through shared Go
contracts. Calendar status, add and read are iOS-only. **Open calendar editor**
prefills the system editor on both platforms. iOS reports a confirmed save or
cancel when EventKitUI supplies that outcome. Android reports closure with the
save outcome unknown. See [calendar events](../../docs/calendar-events.md).

The main screen shows the available [scanner modes](../../docs/scanner.md).
On iOS, **Scan selected image** works with camera access disabled.

On native Android and UIKit (iOS 16+ with declared orientations; iPadOS requires
`UIRequiresFullScreen`), open **App orientation** and enter text in
**Sample draft**. Choose **Request portrait**, or use **More actions** for
**Request landscape** and **Restore app preference**. Check that the text and
caret stay in place when the device rotates. Leave the screen or background the
app to release the override. The result reports that the request was accepted.
See [Android orientation](../../docs/android.md#app-orientation) and
[UIKit screen orientation](../../render/ios/docs/services.md#screen-orientation).

## Language and time zone on Android

Open **Language and time zone** to see the last event from `SubscribeLocale`.
Change the language or time zone in Android settings, return to the app, and
reopen the screen to see the new event. **Read current settings** reads one
snapshot through `deviceinfo.ReadLocale`.

## Status-bar icons on Android and iOS (UIKit)

Open **Status-bar icons** and tap **Use light icons**. Under **More actions**,
choose **Use dark icons** or **Use app theme**. Change the icons again, then go
back or switch apps. The status-bar icons should follow the app theme when you
return. See [Android status-bar appearance](../../docs/android.md#status-bar-appearance)
and [UIKit status-bar appearance](../../render/ios/docs/services.md#status-bar-appearance).

## Calendar simulator build

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform ios-sim \
  --renderer native --pkg ./examples/devicefeatures/featuresnative \
  --calendar --out "$HOME/calendar-build"
```

`--calendar-usage` optionally sets the calendar purpose text. Install
`Featuresnative.app` on a compatible simulator, open **Calendar events**, then:

- **Open calendar editor** (under More actions) lets you review and save the
  prefilled sample event or cancel.
- **Add sample event** saves a one-hour `GoFastr sample event` tomorrow.
- **Calendar status** (under More actions) reports authorization without prompting.
- **Read next 7 days** (under More actions) shows returned titles and RFC3339
  start timestamps in the on-screen status area, or an explicit empty result.

Action IDs are `calendar-edit`, `calendar-add`, `calendar-status`, and `calendar-read`.
the native result accessibility ID remains `native.status`.

## Opt-in simulator UI acceptance

The calendar smoke script uses a standalone XCUITest target for direct add,
status and read:

```sh
GOFASTR_IOS_CALENDAR_UI=1 python3 scripts/ios_calendar_smoke.py \
  --app "$HOME/calendar-build/Featuresnative.app" \
  --device <booted-simulator-UDID> --out "$HOME/calendar-build/ui-tests"
```

Select a dedicated simulator using `xcrun simctl list devices booted`.
The script skips without opt-in, Xcode, or an available booted selected device.
It installs the app, runs `simctl privacy <udid> grant calendar <bundle-id>`,
then taps Add, verifies full authorization, and reads the sample event back.
It does not erase app data or remove calendar events; each run adds a sample.
Xcode result bundles retain the read-result screenshot. This checks pregranted
access, not the OS permission prompt or hardware behavior.

## iOS widgets, Quick Actions, Spotlight, Live Activities, Siri, and Controls

Build `featuresnative` with widgets, Live Activities, and the full
`appintents.Manifest` (`examples/devicefeatures/cmd/intents`):

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform ios-sim \
  --renderer native --pkg ./examples/devicefeatures/featuresnative \
  --url-scheme features-demo --app-group group.dev.gofastr.features \
  --widgets --live-activities \
  --ios-app-intents ./examples/devicefeatures/cmd/intents \
  --out "$HOME/surfaces-build"
```

Open **System surfaces** (`/features/surfaces`) to try:

- **Publish interactive widget**: publishes a summary with two action buttons
  (`widget-actions/v1`) and a Lock Screen / StandBy progress accessory.
- **Publish named feed widget**: publishes a separate `Kind: "tasks"` feed
  selectable in the iOS 17+ configurable widget ("Edit Widget").
- **Publish / Clear quick actions**: updates dynamic Home Screen app-icon
  shortcuts (`quick-actions/v1`, iOS `UIApplicationShortcutItem` and Android
  `ShortcutManager`).
- **Publish / Clear Spotlight entities**: indexes public tasks in CoreSpotlight
  and populates the `"task"` `AppEntity` query (`spotlight/v1`).
- **Start / Stop Live Activity**: toggles a Lock Screen & Dynamic Island Live
  Activity with two interactive buttons (`Open` and `Stop`).
- **Siri & Control Center**: invoke *"Add a High task in Featuresnative"*
  (background `quick_add` action with spoken Siri confirmation) or add the
  **Open Surfaces** button and **Focus Mode** toggle from iOS 18+ Control
  Center / Lock Screen / Action Button.

## Named background jobs

Build `featuresnative` with `--ios-background-jobs sync` (iOS native) or
`--android-background-jobs sync` (Android native) to enable the **Background
jobs** screen (`/features/jobs`). On iOS, `background-jobs/v1` schedules
one-shot `BGTaskScheduler` tasks (`BGAppRefreshTaskRequest` /
`BGProcessingTaskRequest`), reports `unsupported` for periodic intervals and
unmetered-only network constraints, and can coexist with `--background-refresh`.
See [named background jobs](../../docs/background-refresh.md#named-jobs-on-ios).


## Media controls

On renderers advertising `media-controls/v1` (UIKit, Android with
`--android-background-audio`, Win32, and Windows GPU), open **Media controls**
(`/features/media-controls`) to publish playing/paused Now Playing metadata and
clear the session. On iOS, foreground sessions clear when the app enters the
background unless `UIBackgroundModes` includes `audio`. See
[UIKit media controls](../../render/ios/docs/services.md#media-controls) and
[Android background audio and media controls](../../docs/android.md#background-audio-and-media-controls).
