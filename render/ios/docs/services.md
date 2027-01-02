# UIKit device services and live collections

## Open this app’s settings

Offer an **Open app settings** action when the negotiated contract reports
`SupportAvailable` for `OperationSupport(nativeui.CapabilityAppSettings, settings.OpenApp)`.
UIKit supports the same [request as Android](../../../docs/android.md#app-settings).
The iOS WebView bridge does not advertise this operation.

The foreground action opens the current app’s page using
`UIApplication.openSettingsURLString`. The app cannot supply a URL or choose
another app. A stale or background action returns `cancelled`. A file drop or a
service continuation cannot trigger the handoff. If iOS accepts the request,
the result contains `AppSettings.HandedOff` and the action can complete before
the user returns. Check the relevant permission separately after returning.

## Keep-awake

Check `contract.OperationSupport(nativeui.CapabilityKeepAwake, keepawake.Set)`
for `nativeui.SupportAvailable`. UIKit advertises `set` under `keep-awake/v1`
on iOS and iPadOS native hosts, reports `unavailable` on Mac Catalyst, and
never advertises or executes it in the iOS WebView bridge.

An explicit foreground screen action with `keepawake.Request{Enabled: true}`
disables `UIApplication.shared.isIdleTimerDisabled` while that screen owns the
foreground, and `Enabled: false` releases that screen’s ownership. Multiple
active owners are tracked independently so releasing one owner keeps the screen
awake until every owner releases. When the first owner activates keep-awake, the
controller records the host application’s prior `isIdleTimerDisabled` state and
restores it once no owners remain, avoiding clearing an external host override.
Leaving the screen, presenting a modal sheet, switching tabs, closing or
retiring the screen, resigning active, entering the background, resetting tabs,
or stopping the renderer releases ownership so the device is never left
permanently awake. Physical-device idle-timer verification remains pending real
hardware (`VerifyRealDevice`).

## Screen orientation

Check `contract.OperationSupport(nativeui.CapabilityScreenOrientation, string(operation))`
for `nativeui.SupportAvailable`. On iOS 16 and later, UIKit advertises the
subset of `portrait`, `landscape`, and `reset` permitted by the app bundle’s
`UISupportedInterfaceOrientations` (and `UISupportedInterfaceOrientations~ipad`
on iPad). Mac Catalyst, iPadOS apps without `UIRequiresFullScreen = true`
(where iPadOS rejects geometry orientation locks), and apps without supported
orientation declarations report `screen-orientation/v1` as `unavailable`, and the
iOS WebView bridge never advertises or executes it.

An explicit, non-committing foreground screen action applies the requested
orientation mask through the UIKit controller hierarchy
(`MobileNavigationController`, `MobileTabController`, `NativeScreenController`),
calls `setNeedsUpdateOfSupportedInterfaceOrientations()`, and dispatches
`UIWindowScene.requestGeometryUpdate(.iOS(interfaceOrientations:))`. Card modal
sheets (`.pageSheet` / `.formSheet`), non-fullscreen iPad multitasking scenes
(Split View, Slide Over, Stage Manager), and undeclared orientations report
`unsupported`. If a fullscreen iPad window is resized out of fullscreen, an
active override is released back to the declared mask. If UIKit rejects a
geometry update via its error handler, the controller removes that pending
override without restoring any previously rejected mask. Leaving the screen,
presenting a modal sheet, switching tabs, closing or retiring the screen,
resigning active, entering the background, resetting tabs, or stopping the
renderer restores the app’s declared orientation mask. Physical-device rotation
verification remains pending real hardware (`VerifyRealDevice`).

## Status-bar appearance

Check `contract.OperationSupport(nativeui.CapabilityStatusBar, string(operation))`
for `nativeui.SupportAvailable`. UIKit advertises `light-icons`, `dark-icons`,
and `reset` under `status-bar/v1` when view-controller-based status-bar
appearance is active (the default unless `UIViewControllerBasedStatusBarAppearance`
is explicitly `false`). Mac Catalyst reports `status-bar/v1` as `unavailable`,
and the iOS WebView bridge never advertises or executes it.

`MobileNavigationController` and `MobileTabController` forward
`childForStatusBarStyle` to the active `NativeScreenController`, whose
`preferredStatusBarStyle` returns `.lightContent`, `.darkContent`, or `.default`
(following the screen’s theme and dynamic Light/Dark Mode appearance). Card
modal sheets (`.pageSheet` / `.formSheet`) without
`modalPresentationCapturesStatusBarAppearance` respect UIKit’s system-controlled
status bar and report `light-icons`/`dark-icons` as `unsupported`. Status-bar
visibility and safe-area insets are left untouched. Leaving the screen,
presenting a sheet, switching tabs, closing or retiring the screen, resigning
active, entering the background, resetting tabs, or stopping the renderer
restores `.default`. Physical-device contrast verification against real hardware
cutouts remains pending real hardware (`VerifyRealDevice`).

## Display brightness

Check `contract.OperationSupport(nativeui.CapabilityWindowBrightness, string(operation))`
for `nativeui.SupportAvailable`. UIKit advertises `set` and `reset` under
`window-brightness/v1` on iOS and iPadOS, reports `unavailable` on Mac Catalyst,
and keeps the iOS WebView bridge isolated.

Unlike Android’s per-window `WindowManager.LayoutParams.screenBrightness`, iOS
only exposes display-wide `UIWindowScene.screen.brightness`. Because an override
affects the entire display rather than an isolated window:

- `set` requires an active, unobstructed, full-screen scene; non-fullscreen iPad
  multitasking scenes (Split View, Slide Over, Stage Manager) report
  `unsupported` rather than altering the display shared with other apps.
- Repeated `set` calls on the active screen preserve the original pre-override
  user brightness as the baseline.
- `UIScreen.brightnessDidChangeNotification` and a tolerance check (`0.005`)
  detect external user or system adjustments (Control Center, hardware dimmer,
  auto-brightness). Once the user changes brightness after an override, UIKit
  yields ownership so `reset`, navigation, backgrounding, or renderer stop never
  overwrites the user’s newer setting.
- Leaving the screen, presenting a modal sheet, closing or retiring the screen,
  resigning active, entering the background, resetting tabs, terminating, or
  stopping the renderer restores the baseline when still owned and unmodified.

Physical-device backlight verification (including Control Center interaction and
auto-brightness) remains pending real hardware (`VerifyRealDevice`).

## Bluetooth LE

Check `contract.OperationSupport(nativeui.CapabilityBluetoothLE, operation)` for
`nativeui.SupportAvailable` (`bluetoothle.Scan`, `bluetoothle.Connect`,
`bluetoothle.Disconnect`, `bluetoothle.Read`, `bluetoothle.Write`,
`bluetoothle.ReadNotifications`). GATT requires both peers to negotiate
`bluetooth-le-gatt/v1`; an older Go runtime that rejects `bluetooth-le-gatt/v1`
downgrades cleanly to `scan`-only under `bluetooth-le/v1`. Build native iOS apps
with `--bluetooth-le --bluetooth-usage "Describe why your app connects to accessories."`
to emit `NSBluetoothAlwaysUsageDescription` in `Info.plist`. Without a nonempty
`NSBluetoothAlwaysUsageDescription`, UIKit advertises `bluetooth-le/v1` as
`unavailable`, refuses Bluetooth LE requests as `unsupported`, and never
instantiates `CBCentralManager`. The iOS WebView bridge never advertises or
executes `bluetooth-le/v1` or `bluetooth-le-gatt/v1`.

Capability discovery inspects `Info.plist` only and does not trigger a Bluetooth
permission prompt. On an explicit, non-committing foreground screen action:

- `denied` / `restricted` authorization or CoreBluetooth `.unauthorized` settles
  as `denied`; `.unsupported` (including iOS Simulator without BLE hardware)
  settles as `unsupported`; `.poweredOff` or radio reset settles as `failed`.
- `CBCentralManager` initializes with `CBCentralManagerOptionShowPowerAlertKey: false`
  so powered-off radios return a structured `failed` outcome. A first-use system
  permission alert is preserved across transient scene inactivity and starts
  once the app returns to the active foreground.
- Scans filter by the requested 1 to 8 full lowercase 128-bit `serviceUUIDs`
  (expanding CoreBluetooth's 16-bit and 32-bit `CBUUID` strings to full 128-bit
  lowercase form), bound results by `durationMillis` (1–15,000 ms) and
  `maxResults` (1–32), drop out-of-range RSSI values (including CoreBluetooth's
  `127` sentinel), and deduplicate peripherals under process-scoped opaque
  HMAC-SHA256 `ble-...` IDs derived from `peripheral.identifier`.
- `connect` opens a bounded foreground GATT session (`CBPeripheral`) to a known
  scanned `deviceID` with a `timeoutMillis` cap (default/max 15,000 ms), performs
  two-phase CoreBluetooth service and characteristic discovery (optionally
  filtered by up to 8 `serviceUUIDs`, capped at 16 services and 32
  characteristics per service), and returns a process-scoped opaque `sessionID`
  (`bles-...`). At most 4 GATT sessions may remain open at once; unknown or
  stale session IDs fail cleanly.
- `read` and `write` transfer single bounded characteristic values (up to 512
  bytes) with timeout enforcement (`withoutResponse: true` checks
  `maximumWriteValueLength(for: .withoutResponse)` and waits on
  `peripheralIsReady(toSendWriteWithoutResponse:)` when backpressured). A timed-out
  or cancelled read/write closes its session so late callbacks cannot settle a
  retry.
- `read-notifications` enables notifications/indications via `setNotifyValue(true, for:)`,
  collects up to `maxNotifications` (1–32) packets of at most 512 bytes with
  monotonic `timestampNanos` within `durationMillis` (1–15,000 ms), and waits up
  to 5 seconds for `setNotifyValue(false, for:)` confirmation before returning
  (closing the session if cleanup cannot be confirmed).
- `disconnect` explicitly closes an active `sessionID` and calls
  `cancelPeripheralConnection`. Leaving the screen, entering the background,
  central radio loss, termination, or stopping the renderer stops scanning and
  disconnects all active GATT sessions.

Physical-device BLE radio, permission-prompt, peripheral discovery, and GATT
transfer verification remains pending real hardware (`VerifyRealDevice`).

## Foreground video playback

Check `contract.OperationSupport(nativeui.CapabilityVideo, operation)` for
`nativeui.SupportAvailable` before authoring `Screen.Video`. UIKit advertises
`video/v1` with `play-local`, `play-stream`, and `seek`, and keeps the iOS
WebView bridge isolated. Picture-in-Picture is not advertised on UIKit; Go
strips `allowPictureInPicture` on the wire and `AVPlayerViewController` disables
PiP (`allowsPictureInPicturePlayback = false`,
`canStartPictureInPictureAutomaticallyFromInline = false`) and Lock Screen
metadata publication (`updatesNowPlayingInfoCenter = false`).

- `GofastrVideo.swift` validates every source on iOS before loading an
  `AVPlayerItem`: local paths must pass relative syntax checks and
  segment-by-segment POSIX `lstat`/`realpath` containment inside
  `Application Support/app` (rejecting traversal, escaping symlinks, dangling
  symlinks, directories, and unreadable files), and stream URLs must use
  credential-free `https://`.
- `MobileVideoPlayerView` embeds `AVPlayerViewController` as a child view
  controller of `NativeScreenController` with VoiceOver labels derived from
  `PosterLabel`, `Title`, or `"Video player"` and bounded safe error banners.
- Playback activates `AVAudioSession` (`.playback` / `.moviePlayback`) only
  while visible and playing. Leaving the screen (outside the player’s own
  fullscreen transition), presenting a modal sheet, audio interruptions,
  headphone unplug (`oldDeviceUnavailable`), backgrounding, protected-screen
  retirement, or disposal pause playback, release the audio session, and fence
  late KVO/notification callbacks via a monotonic generation counter.

Physical-device hardware video decode, streaming, and audio-interruption
verification remains pending real hardware (`VerifyRealDevice`).

## Media controls

Check `contract.OperationSupport(nativeui.CapabilityMediaControls, op)` for
`nativeui.SupportAvailable` with `string(mediacontrols.Publish)`,
`string(mediacontrols.Clear)`, and `mediacontrols.ObserveControls`. UIKit
advertises `media-controls/v1` on native iOS, iPadOS, and Mac Catalyst hosts
and keeps the iOS WebView bridge isolated. Discovery never touches
`MPNowPlayingInfoCenter` or `MPRemoteCommandCenter`.

An explicit, non-committing foreground screen action publishes bounded Now
Playing metadata (`Title`, optional `Artist`, `Album`, `PositionMillis`,
`DurationMillis`, `PlaybackRate`, and `State`) to
`MPNowPlayingInfoCenter.default()` and registers only the actions declared in
`AllowedActions` on `MPRemoteCommandCenter.shared()` (`play`, `pause`, `stop`,
`next`, `previous`, and `seek` via `changePlaybackPositionCommand`).
Single-button headset toggles (`togglePlayPauseCommand`) are mapped to the
explicit allowed `pause` or `play` action matching the active playback state.
Remote commands are filtered against the current publication generation and
`AllowedActions`, negative seeks are dropped, seeks past positive durations are
clamped to `DurationMillis`, and every emitted `ControlEvent` carries a
strictly monotonic positive nanosecond timestamp.

When `RuntimeOptions.Events` is attached, Go receives remote transport
commands through `AppEvents.SubscribeMediaControls()` and receives a
`*nativeui.MediaControlsPublication` handle on completed non-stopped
publications (both foreground and background) so the player can issue
asynchronous `Update(ctx, request)` calls via `media-controls-interest` /
`media-controls-result` without blocking screen watches or lifecycle events:

- **Foreground sessions (`BackgroundAudio: false`)** require no `Info.plist`
  background mode, stay active across in-app screen navigation and transient
  Control Center deactivation (`willResignActive`), and clear automatically
  when the app enters the background (`didEnterBackground`).
- **Background sessions (`BackgroundAudio: true`)** require
  `UIBackgroundModes` in `Info.plist` to include `audio` (otherwise `publish`
  or `Update` returns `unsupported`). When declared, the Now Playing session,
  remote command targets, and event relay survive backgrounding so Lock Screen
  and headset commands reach Go and `Update` works while hidden.
- **`clear`, `StateStopped`, scene disconnect, termination, or renderer stop**
  unconditionally remove all registered `MPRemoteCommandCenter` targets,
  disable managed commands, clear `MPNowPlayingInfoCenter.default()`, and
  invalidate active publication handles so stale metadata and handlers are
  never leaked. Scene disconnect clears the active session while keeping the
  controller and relay reusable if iOS reconnects the scene; termination and
  renderer stop dispose both permanently.

The application or player owns audio playback and `AVAudioSession` lifecycle.
Physical-device Lock Screen, Control Center, AirPods/Bluetooth headset media
keys, and background audio persistence remain pending real hardware
(`VerifyRealDevice`).

## Snapshots and speech

UIKit advertises [network status](../../../docs/network-status.md) and
[device and battery reads](../../../docs/deviceinfo.md) without prompting.
[Speech](../../../docs/speech.md) uses separate capabilities for synthesis and
dictation. Both require an explicit processing policy. Status checks omit
the policy and never prompt. The speech sheet holds the foreground slot
until capture or playback stops and UIKit dismisses it. A permission sheet
can temporarily make the scene
inactive. Wait for it to become active before continuing authorization or
starting audio. Cancel on backgrounding and ignore retired provider callbacks.

## Local augmented reality

The [UIKit AR service](../../../docs/ios-ar.md) advertises a camera-free
`check` and gates `place` on hardware and camera purpose text. `place` first
requires `canPresent` (the runner's `admittedAction && isForegroundActive()`)
and otherwise settles as `cancelled`. Each placement uses the shared
foreground slot. Start world tracking after authorization on
the active scene. Retain the pending request through transient permission
inactivity. On background, interruption or dismissal, end the placement
without restarting the session. The controller fences callbacks by session and
anchor identity, pauses and detaches the AR view, then lets the shared runner
dismiss and report the result.

## Barcode scanner

`GofastrScanner.swift` offers `image` through PHPicker and Vision, and `live`
through AVFoundation when camera hardware and purpose text are available.
Both modes use the same result validation and settle through the shared
service runner after dismissal. The runner opens neither unless `canPresent`
holds; otherwise the scan settles as `cancelled`. Read provider bytes inside the file
representation callback. The provider removes its temporary file when that
callback returns. Decode the bounded image off the main thread. On
cancellation, release the provider and ignore late work. See
[scanner](../../../docs/scanner.md) for the app-facing API and acceptance.

## Calendar events

The opt-in native build flag `--calendar` enables `calendar/v1`.
`--calendar-usage` overrides the purpose text used for
`NSCalendarsFullAccessUsageDescription`,
`NSCalendarsWriteOnlyAccessUsageDescription`, and legacy
`NSCalendarsUsageDescription`.

`GofastrCalendar.swift` opens the prefilled editor with EventKitUI. The
delegate can confirm a save or report cancellation or deletion. A dismissal
without a delegate action yields an unknown save outcome. Keep the store and
event paired for the editor's lifetime. Direct provider work runs on a
private serial queue. Cancellation before submission can prevent a write.
After submission, return the provider outcome when it arrives and avoid
replaying the write. See [calendar events](../../../docs/calendar-events.md)
for operation discovery, authorization and limits.

An earlier simulator run of `scripts/ios_calendar_smoke.py` used pregranted
access to add a sample event, report full authorization and display the
event title and start on an iPhone 17 with iOS 26.5. The System Calendar
editor, destination selection, update/delete, permission prompts, hardware
and accessibility acceptance are **NOT RUN**. Executable Swift contract
checks and SDK compilation cover the current adapter without a device.

## Push notifications (iOS)

Build a native app with `--push` to opt into `push/v1`. Without the
Info.plist opt-in the capability is unavailable. Simulator entitlements include
`aps-environment=development`; device signing requires an explicit App ID and a
profile granting APNs, and preserves that profile's development/production value.
The simulator embeds APNs entitlements in the executable's
`__TEXT,__entitlements` section rather than its macOS code signature.

`device/push.Request` supports `register`, `unregister`, `status`, `next`, and
`acknowledge` on iOS.
Register asks for alert, sound and badge permission, then registers with APNs.
It settles once on the app-delegate token/failure callback or a 45-second timeout;
denial returns denied without a token. Status never prompts or registers.
Unregister stops remote registration and clears the in-memory token. It does
not revoke notification permission. Generated native delegates forward callbacks
to `GofastrPush.didRegister(deviceToken:)` and `didFailToRegister(error:)`;
custom hosts must forward those callbacks and call `GofastrPush.prepare()`
at launch before creating the window. Scene-based custom hosts should pass
the scene's `options.notificationResponse` to
`GofastrPush.handleSceneNotificationResponse(_:)` when present.

Completed state includes permission, OS registration, `provider: "apns"`, and
an optional lowercase hex token (1–256 bytes). A registered app may have no observed token after a
process restart; explicitly register to obtain the current token. Never treat
tokens as identity, log them, or assume they are permanent. Send updated tokens
to an authenticated application server. Environment is optional, read from the
embedded provisioning profile's APNs entitlement when readable; simulators may
omit it.

A default remote-notification tap with a validated local route in the top-level
`gofastr.route` key uses the same pending/cold-tap navigation as local reminders.
Foreground pushes with routes show banner and sound without navigating.
Missing/invalid routes and non-default actions forward to the previous delegate.
Routes remain subject to normal Go routing and authorization.
Pending taps retry after the renderer resumes, once navigation is active again;
this applies to both remote pushes and local reminders.

### APNs inbox

The app can copy a remote notification given to
`UNUserNotificationCenterDelegate.willPresent` in the foreground or supplied
as a default tap in `didReceive` or scene connection options. An alert
displayed while the app is in the background or terminated can enter the
inbox when tapped. Opening the app from its icon provides no delivery callback
for those alerts. Local reminders, custom actions and dismissals are excluded.
The generated host does not subscribe to the `remote-notification` background
mode or implement its fetch callback, so `content-available` alone cannot
populate the inbox. The inbox does not enumerate Notification Center or
provide delivery guarantees for pushes iOS did not expose to the app.

Each entry stores a 32-character lowercase hexadecimal identifier and the
system-resolved `UNNotificationContent` title and body when valid. Titles are
bounded to 200 UTF-8 bytes and exclude control characters. Bodies allow up to
4,096 UTF-8 bytes and exclude NUL. A top-level `gofastr.route` string is copied
only if the existing remote tap guard accepts it, including its 2,048-byte
limit. Invalid and empty fields are omitted. An event with no remaining
fields is skipped. Attachments, subtitle, `aps`, headers, timestamps, raw
request identifiers, tokens and arbitrary custom data are excluded. Keep
sensitive content out of notification text and routes. The record is private
app-support data, excluded from backup and protected until the first device
unlock. Storage failures log a fixed diagnostic with no payload or identifier.

`next` returns the oldest unacknowledged entry observed by the app, or a
completed result without `State.Message` when empty. Repeated reads return the
same entry until it is acknowledged or evicted. `acknowledge` removes exactly
the requested inbox identifier. An already-removed or unknown well-formed
identifier succeeds without a write. Both operations return observed
permission and OS registration state without a token or permission prompt.
Acknowledgement affects the inbox only. Tapping a system alert still uses the
normal navigation guard. Unregistering leaves the inbox available.

The inbox holds the newest 32 unique observed entries in observation order.
It derives the identifier from the system request identity and notification
delivery date to coalesce repeat callbacks for the same system notification.
Duplicates leave the original entry and its position intact. The queue also
retains the last 128 recorded or acknowledged identifiers across restarts to
avoid reinserting a recently acknowledged or evicted message. This deduplication
is bounded and depends on iOS supplying the same delivery identity.

An atomic write updates the queue and identifiers together. A read or
acknowledgement that cannot access the inbox returns `failed`; a damaged
snapshot is left in place. A callback that fails to save a message still
completes its presentation or tap handling. A later callback for that same
notification can try to store it again.

### Verification

For the Notes example, open Settings → Push notifications. Register for push
and Push status display permission/token results in rows with accessibility IDs
`native.row.push-permission`, `native.row.push-token`, and
`native.row.push-environment`. A separate `native.row.push-result` row shows
the operation status and any failure message, without treating it as permission.
The permission row labels `registered` as the OS remote-registration flag, and
the token row says when no token was received in this process, so a timed-out
Register followed by Status does not read as a successful registration.
Action IDs are `native.action.push-register`
and `native.action.push-status`. Build with:

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform ios-sim --renderer native --pkg ./examples/notes/notesnative --push --out dist/mobile/ios-push
```

Save this APNs payload as `payload.json`:

```json
{
  "aps": {"alert": {"title": "Notes", "body": "Open push settings"}, "sound": "default"},
  "gofastr.route": "/settings/push"
}
```

Install and launch the built app on a booted simulator, background it, then send:

```sh
xcrun simctl push <udid> <bundle-id> payload.json
```

Tap the notification to open push settings. Simulator injection exercises
payload callbacks without APNs token issuance or provider authentication.

The inbox checks execute Swift callback observations, guarded routing, the
private inbox and Go result validation on macOS. The generated host builds
with the iOS Simulator SDK and Go bindings. Run the source-wiring checks on
any Go host with `GOWORK=off go test ./render/ios ./cmd/gofastr-native -run 'TestPushInbox|TestPushOptIn'`.

Before the inbox change, simulator verification on iOS 26.5 showed permission
authorization and no-prompt status displayed authorized/registered state with
no observed token. A simulated remote payload displayed a banner. A foreground
payload displayed a banner without navigating. A warm default tap from the
background opened push settings in the same process after renderer resume.
On an iOS 27.0 simulator, a cold-launch default tap opened the routed note.
Simulator execution with the inbox, physical-device execution, APNs token
issuance and real APNs delivery: **NOT RUN**.

## Device service overview

Implementation notes, November 5, 2026. These are library/protocol verification
notes, not real microphone, notification, or share-provider acceptance results.
The frozen cross-worker contract is `../../../docs/mobile-services-plan.md`.
Android native remains deferred. All imports are Apple system frameworks.

## Reusable public runner

### In-app browser

`device/browser.Request` is carried by `ServiceRequest.Browser` and negotiated
as `browser/v1`. UIKit and trusted iOS WKWebView hosts advertise it as
available (`open`). Plain browsers and Android WebView report unavailable.
URLs must be absolute HTTP/HTTPS, at most 2048 UTF-8 bytes, with a
host, no credentials, whitespace or control characters. `ReaderMode` requests
Reader when available. `DismissLabel` is `done` (the default), `close` or `cancel`.

The runner presents `SFSafariViewController` on main with accessibility identifier
`gofastr.browser`. Dismissing it completes the service without device content;
an initial page-load failure leaves the browser open and does not settle it.
Host cancellation remains cancellation. Settlement is one-shot, after dismissal.
Starter's About screen exposes **Open docs** and shows the returned status.

`TestBrowserUI` uses XCTest UI automation against an installed native Starter
app, with `GOFASTR_BROWSER_UI_DEVICE` selecting a simulator. It opens About,
taps Open docs, checks the Safari controller, taps Done, and checks the
Go continuation's Browser completed screen. Three consecutive runs passed on
iOS 26.5. Safari chrome requires a hittable-control wait and a center-coordinate
tap; an ordinary element tap did not dismiss it in the simulator UI test.
Set `GOFASTR_BROWSER_UI_RESULTS` to retain an XCTest result bundle including
Safari-open and completed-screen screenshots. The default Go test run skips
this opt-in simulator test.
Physical-device and VoiceOver acceptance: NOT RUN.

### External web URLs

The native UIKit runner exposes `ServiceRequest.OpenURL` as `open-url/v1`.
It settles from the `UIApplication.open` callback on main. A true callback
reports `completed` and a false callback reports `failed`. See
[iOS web links](../../../docs/ios-web-links.md) for typed requests, associated
domains, and device acceptance.

`GofastrServiceRunner` is ordinary Swift source, embedded unchanged by
`sources.go`, with no gomobile binding imports or application-specific code:

```swift
public init(presenter: UIViewController, openRoute: @escaping (String) -> Bool)
public static func capabilities() -> [String: String]
public func perform(requestJSON: String, completion: @escaping (String) -> Void)
public func cancel()
```

Pass the admitted `nativeui.ServiceRequest` JSON, not a transport command or the
application's declared continuation ID. Completion is `ServiceResult` JSON.
Calls are main-thread operations; off-main perform/cancel calls are marshalled
to main, and completions return on main after owned UI dismissal and temporary
share-file cleanup. Static capabilities are availability facts, never permission
grants. A nonempty `NSMicrophoneUsageDescription` is required for `audio/v1`.
Retain the runner until completion and cancel it when its host is retired.

The runner bounds JSON to 4 MiB of UTF-8 and serializes decoding, share-file
I/O, recorded-file reads, and encoding work off-main. Each invocation settles
once; cancelled preparation and late permission/provider callbacks cannot invoke
the continuation again. Concurrent perform calls fail instead of replacing an
active task. Only completed audio includes `file` and `durationMillis`.
Outcome messages are bounded to 512 UTF-8 bytes with control characters removed.

## Native transport ownership

The host negotiates notifications/sharing/clipboard/audio availability alongside
legacy `share/v1` and `live/v1`. `MobileForegroundCoordinator` reserves the same
slot for presentations, files/photos, and services, and retains input/VoiceOver
focus between chained foreground tasks. The native renderer consumes the opaque
`serviceId` issued by `complete`, performs the OS operation once, submits a fresh
`requestId` with `service-result`, and observes it through `complete`. Never use
`ServiceRequest.id` as the transport identity. Never repeat a service-result
write or OS operation to recover an uncertain result. Existing read-only
completion recovery remains the only retry path. Per-screen observed service
IDs prevent duplicate OS execution.

Editor controls are not reconstructed on service return. A completed service
can update a dirty draft through the final reply's `editor.values` without
making those values the saved baseline. The submitted service revision and
the completion revision must both match the local buffer. A read-only retry
must not apply an older service edit to newer typing. Marked text, secure
fields and disabled fields retain their existing protections.

## Reminders, actions, inline replies, and badge counts

Schedule parses exact Gregorian `YYYY-MM-DD` / `HH:MM` in `TimeZone.current`.
Round-tripping the calendar components rejects invalid dates and nonexistent
DST wall times. A time must be strictly future both before permission and after
the permission sheet returns. Repeated fall-back times use Calendar's selected
occurrence. One-shot requests use `UNCalendarNotificationTrigger` with
`repeats: false`; repeating requests (`every-24-hours` and `every-7-days`) use
`UNCalendarNotificationTrigger` with `repeats: true` matching `[.hour, .minute, .second]`
(daily) or `[.weekday, .hour, .minute, .second]` (weekly) with `second = 0` in
the Gregorian calendar and scheduling time zone, honoring Apple's 60-second
repeating floor. Unlike Android's fixed-interval `AlarmManager` schedule, iOS
`UNCalendarNotificationTrigger` repeats at the matching local wall-clock time
across DST transitions and cannot defer the start of a repeating trigger past an
earlier matching occurrence: if the requested first `date`/`time` is not the
next upcoming matching occurrence (within 24 hours for daily or 7 days for
weekly), UIKit reports `unsupported` without requesting authorization or
altering an existing schedule. Unknown repeat intervals are also rejected as
`unsupported`, and `cancel`/`status` reject non-empty `repeat` as invalid.
Permission is requested only by schedule (native UIKit requests `.badge` alongside
`.alert` and `.sound` even for plain reminders so a later badged reminder does
not lose badge authorization, and checks `badgeSetting` when `badgeCount` is
set; WebView hosts request `.alert` and `.sound`). Status and cancellation do
not prompt. Status returns permission plus `scheduled`/`not scheduled`;
cancellation removes the identifier's pending and delivered notifications, its
per-reminder `UNNotificationCategory`, and its active delivery token and
repeating state.
Identifiers use a private `gofastr.notification.` prefix in this app's
notification-center namespace. Category and per-identifier mutations are
serialized and fenced by attempt generation so overlapping schedules preserve
sibling categories and a late rollback cannot disturb a newer schedule. If
rescheduling fails in `UNUserNotificationCenter.add` or cancels before `add`,
any previously scheduled reminder, category, and active delivery token stay
intact; if cancellation races after `add` succeeds (even if `GofastrServiceRunner`
is already deallocated), the newly added request, category, and token are rolled
back before reporting cancellation.

Native UIKit advertises `repeating-notifications/v1`, `notification-actions/v1`,
and `notifications/v1` operations `status`, `schedule`, `cancel`,
`inline-reply`, `badge-count`, and `attachment`, with selective legacy `hello`
downgrade when an older Go runtime rejects `repeating-notifications/v1`,
`notification-actions/v1`, `attachment`, `inline-reply`, `badge-count`, or
`notifications/v1` operations. iOS WKWebView hosts (`nativeServices: false`)
omit `repeating-notifications/v1`, `notification-actions/v1`, and `attachment`,
refusing reminders containing `repeat`, actions, badge counts, or image
attachments as `unsupported` before decoding, staging, or prompting for
permission. For repeating reminders with actions or inline replies, the durable
claim store retains the active delivery token across occurrences while
deduplicating each occurrence by `(requestIdentifier, deliveryDate, token)` so
later occurrences remain interactive until the reminder is replaced or
cancelled. Physical-device repeating delivery across Low Power Mode, DST
transitions, and reboot remains pending real hardware (`VerifyRealDevice`).

Scheduled local reminders on UIKit accept up to three actions
(`notifications.MaxActions`), registered on a per-reminder
`UNNotificationCategory` (`gofastr.notification.category.<identifier>`) while
preserving unrelated host categories and other reminders' categories. Regular
actions register `UNNotificationAction` with `.foreground`; inline-reply
actions register `UNTextInputNotificationAction` with `.foreground`, using the
action label as the title and submit button label and `reply.placeholder` as
the input placeholder. Rescheduling without actions or cancelling removes only
that reminder's category. `badgeCount` (`0..9999`) sets
`UNMutableNotificationContent.badge` (including `0` to clear); omitting
`badgeCount` leaves `badge` unset. Foreground delivery also requests badge
presentation for reminders that carry a count.
Scheduling, cancellation, and reply claims wait for the pending add and its
cleanup, so a failed reschedule preserves the last successful reminder.

Scheduled local reminders on UIKit also accept one bounded inline PNG or JPEG
image (`notifications.Attachment`: `mediaType` strictly `image/png` or
`image/jpeg`, strict RFC 4648 base64, at most 1 MiB decoded, matching container
magic and structure, ImageIO `CGImageSource` bounds of at most 2048x2048 pixels
and 4M total pixels plus a bounded full decode sanity check, and optional plain
`altText` of at most 200 UTF-8 bytes; `UNNotificationAttachment` has no separate
alt-text API, so `altText` is validated without mutating `body` or logging).
Validation runs off the main thread before requesting notification
authorization. Validated bytes are staged atomically inside a private,
backup-excluded `0700` directory
(`Application Support/gofastr-notifications/attachments/`) with `0600` files
(protected until first unlock on iOS) and unique `<hash>-<uuid>.(png|jpg)`
filenames, then passed to `UNNotificationAttachment` with an explicit
`UNNotificationAttachmentOptionsTypeHintKey` (`public.png` or `public.jpeg`).
`UNNotificationAttachment` init failures, `UNUserNotificationCenter.add` errors,
and pre-`add` cancellations remove any unmoved staged file while preserving any
previously scheduled reminder, category, and active delivery token; mid-`add`
cancellation and coordinator startup/maintenance sweep leftover `.tmp-*` and
unmoved staged files so crashes do not leak disk space.

The process-wide `MobileNotificationRouter` owns the UN delegate and shares
both `didReceive` and scene connection `options.notificationResponse`
(`GofastrNotifications.handleSceneNotificationResponse(_:)`) through the same
`MobileNotificationCoordinator`. Remote push notifications continue to enter
the push inbox only on foreground delivery and default taps; custom actions and
dismissals forward to the prior delegate and are excluded from the push inbox.
Local reminder actions and `UNTextInputNotificationResponse` replies are
verified against the notification's `userInfo` metadata and a durable
app-private claim store (`Application Support/gofastr-notifications/claims.json`,
excluded from backup and protected until first device unlock on iOS). Each
scheduled reminder carries a fresh delivery token; claiming consumes that
active token and records a bounded delivery digest before emitting any reply,
so duplicate delegate/scene callbacks, scene reconnects, relaunches,
cancellations, or stale responses after rescheduling cannot emit a reply twice
or dismiss a newer reminder. Validated replies queue in a 64-entry FIFO buffer
for cold-launch delivery and flush as `notification-reply` commands as soon as
`hello` completes (matching `AppEvents.SubscribeNotificationReplies`), while
routing the action's validated local route through `openRoute`. Blank,
whitespace-only, control-character, or oversized reply text (`> maxBytes`,
default 1,024 UTF-8 bytes) is rejected whole after claiming and dismissing the
notification without emitting a Go event or logging reply text. Storage
failures fail closed.

Executable macOS Swift tests cover `UNTextInputNotificationAction` and regular
`UNNotificationAction` category registration and preservation, `badgeCount`
(`nil`, `0`, positive, disabled `badgeSetting` diagnostics, UIKit vs WebView
badge authorization, and out-of-range rejection), bounded PNG/JPEG attachment
validation, atomic private staging, `UNNotificationAttachment` type-hint
construction and move/unmoved cleanup, orphan staging file sweeps, invalid/bomb/
corrupt attachment rejection, warm and cold inline-reply delivery, durable
single-delivery deduplication across relaunches and duplicate callbacks,
stale/cancelled/rescheduled/corrupt-store/malformed/oversized reply rejection,
serialized scheduling and rollback, failed and pre-`add`-cancelled reschedule
preservation, WebView attachment refusal before staging or prompting, mid-flight
cancellation rollback after `GofastrServiceRunner`/`MobileServiceTask`
deallocation (via Mac Catalyst UIKit), and legacy `hello` downgrade. Go tests
cover `nativeui` UIKit admission and `notification-reply` delivery, `inspect`
profile parity, and full iOS Simulator SDK compilation. Live APNs/banner
interaction, live iOS Simulator notification banner thumbnail rendering,
interactive iOS Simulator notification replies, physical iPhone testing, and
VoiceOver checks are **NOT RUN**.

## Sharing and clipboard

Sharing accepts at most four files, each at most 1 MiB, combined decoded bytes
at most 1 MiB, and text at most 64 KiB. It rejects malformed base64 and unsafe
filenames. Share files live in an operation-private 0700 temporary directory
with 0600 files; case-insensitive duplicate names are uniquified. Completion,
failure, explicit cancellation, and late cancelled preparation all clean up
temporary files. `UIActivityViewController` completion distinguishes completed,
cancelled, and failed; presenting a sheet is not evidence of sharing. iPad
popover anchoring uses the presenter. For `clipboard/v1`, native UIKit
advertises `write`, `read-image`, `write-image`, `read-files`, and
`write-files` (with selective legacy `hello` downgrade stripping rejected file
operations first, then image operations, for older Go runtimes).
Plain-text `read` remains unadvertised on UIKit, and iOS WKWebView hosts remain
text-write-only (omitting and refusing image and file operations as
`unsupported`). Text writes execute only for an explicitly admitted clipboard
request, including intentional clear. `read-image` and `write-image` are
strictly PNG-only (`public.png`, up to 1 MiB and 2048 pixels per side, checked
for PNG signature, chunk CRCs, and IHDR bounds before ImageIO decode) and
require an admitted action on a foreground active scene; non-PNG pasteboards
return `unsupported` without decoding, and settled write results omit image bytes.
`read-files` and `write-files` transfer 1–4 nonempty documents up to 1 MiB
combined decoded bytes on an admitted foreground active scene without exposing
or writing OS file paths. Writes validate leaf filenames (at most 200 UTF-8
bytes, rejecting `/`, `\`, `:`, control characters, `.`, `..`, and Go
`unicode.IsSpace`-blank names), RFC 2045 media types (normalized to concrete
base types), and strict base64 payloads off the main thread before mapping each
file to a concrete non-dynamic `UTType` (falling back to `public.data` for
unregistered MIME types) and calling `UIPasteboard.general.setItems(_:options:)`
with raw bytes plus leaf-filename and media-type metadata. Reads pre-inspect
metadata-only `numberOfItems` and `types(forItemSet:)` before accessing
`UIPasteboard.general.itemProviders` or calling
`UIPasteboard.general.data(forPasteboardType:inItemSet:)`, returning
`unsupported` with zero data or `itemProviders` reads for empty, bare
plain-text, rich-text (`public.rtf`, `public.html`, `com.apple.webarchive`,
`public.xhtml`, ignoring UIKit-synthesized `com.apple.rtfd` when accompanied by
a flat rich-text representation), or web-URL (`public.url`, `public.url-name`)
pasteboards, `failed` with zero data or `itemProviders` reads for
`public.file-url`, directory, symlink, alias, standalone `com.apple.rtfd`,
package, bundle, mixed, or >4-item pasteboards,
`failed` for 0-byte or >1 MiB pasteboards, and `denied` if `UIPasteboard`
withholds data, reading `NSItemProvider.suggestedName` at most once per call
only after pre-inspection succeeds for items lacking explicit filename metadata
while sanitizing filenames and synthesizing defaults such as `clipboard-1.pdf`
when a pasteboard item lacks a valid name.
A background transition invalidates pending clipboard image and file replies
and cancels installed clipboard image/file tasks, including tasks that are still
queued for runner startup. Resuming leaves the old request cancelled. If
validation was already in progress, its callback cannot write to the pasteboard
or return image or file bytes.

Run `GOWORK=off go test ./render/ios -run '^TestClipboard'`
on macOS with Xcode. The Mac Catalyst lifecycle check drives the UIKit action,
`complete`, and `service-result` path for both image and file reads and writes,
using a controlled backend and pasteboard. It checks a delayed reply,
cancellation before runner startup, and cancellation during off-main validation
after a suspend and resume. Keep the result reply pending until queued
callbacks drain so premature task teardown cannot hide a late pasteboard write.
Interactive iOS Simulator pasteboard, physical iOS device `UIPasteboard`
paste-permission prompts ("Allow Paste"), cross-app paste, and VoiceOver
for clipboard images and files are **NOT RUN**.

## Recording and saved playback

The recording sheet has explicit Record, Pause/Resume, Stop, Play/Pause preview,
Use recording, and Cancel controls. Permission is requested on Record, not on
capability discovery. Recording is mono AAC in M4A (16 kHz / 32 kbps), capped by
the requested maximum (default 60 seconds / 1 MiB). Recorder duration and 100 ms
file-size monitoring bound acquisition; an oversized final file fails rather
than truncating or committing it. Final FileHandle reads are capped at max+1,
container signatures and duration are checked, and AVAudioPlayer must decode a
finite duration before Use recording is enabled. Only that explicit button
returns audio bytes. Pause does not commit or start another service.

Cancellation, audio interruption, and background departure stop recording and
preview, release the session, invalidate callbacks, and remove temporary files.
No background recording or speech recognition is configured. Files never pass
an OS path into Go. Request/attachment signature checks understand AAC/M4A,
PCM/float WAV, Ogg/Opus and WebM/Opus; decoding support is device-dependent, and
unsupported playback fails honestly instead of treating MIME as proof.

`Attachment.audio` uses the typed `{file, durationMillis}` document. Its card
has independent play/pause and seek controls; bounded bytes, not remote URLs,
initialize the player off-main. Departure, background and interruption release
players. Updating image/attachment metadata does not replace an editor session.

## Visible live lists

Only the visible, active application's live list can issue `watch`; forms and
hidden navigation/tab controllers do not watch. Watches have a separate serial
operation queue so the Go maximum-ten-second read cannot starve the existing
four-operation action/checkpoint pool. Cancellation invalidates a generation,
cancels queued work, and sends a read-only list checkpoint to cancel an executing
Go watch. No new command kind or arbitrary backend cancellation API is required.
Navigation, queries, actions, foreground tasks, retirement, and backgrounding
cancel observation. A cancelled/obsolete completion cannot refresh a new query.
Pending or uncertain editor/mutation outcomes also suspend observation; live
read retry must never become a path around an unknown mutation outcome.

Changed versions refresh using current query controls; only matching-generation
responses replace list data. The prior instance is closed after successful
replacement. Selection is intersected with valid returned row IDs, and scroll is
restored by first-visible row ID/offset (clamped old offset if the row vanished).
Loading, failed, cancelled, retry, and pause-live controls are exposed as
`native.list.status`, `native.list.retry`, and `native.list.cancel`. Cancelling a
fetch discards/ closes any late opened instance; it does not cancel a write or
erase existing items/selection. Errors never auto-replay an action. The initial
synchronous gomobile render/open has no transport cancellation primitive: its
late result is invalidated and closed, not falsely claimed to be interrupted.

## Parent bootstrap requirements

- Package `NSMicrophoneUsageDescription` through the parent's
  `--microphone-usage` option. Missing/empty text intentionally reports audio
  unavailable instead of requesting microphone permission or crashing.
- Hosted WebView bootstrap must retain one runner initialized early in launch
  with its actual presenter and validated local-route callback, install the
  trusted-main-frame reply-capable `gofastrServices` handler, and call the runner
  only for admitted user actions. Reply to `capabilities` (including per-operation
  details) and `operations` without prompting, refuse `iap/v1` and UIKit-only
  services explicitly, and decode completion JSON into the bridge response
  object. Cancel and revoke pending replies on navigation or retirement.
- Initialize the runner/native renderer during launch before notification
  response delivery; preserve its UN delegate (or forward responses to it).
  Return false from hosted `openRoute` while bootstrap/navigation is unsafe so
  the tap remains cached. Native startup and appearance flush that cache.
- Keep UIKit, AVFoundation, UserNotifications, and existing framework sources
  in the parent's Swift bind/link inputs. No production dependency is needed.
- Background refresh needs `GofastrBackgroundRefresh.register(ready:run:cancel:)`
  in `didFinishLaunching`, before launch returns, plus the Info.plist entries in
  `docs/background-refresh.md` at the repository root. The runner reports the
  `refresh` service `unsupported` until both are present. Keep BackgroundTasks in
  the link inputs.

## Regression commands and limits

```sh
go test ./cmd/gofastr-native ./render/ios
go vet ./cmd/gofastr-native ./render/ios
```

`TestServicesSwiftWireBoundsAndOneShotLifecycle` compiles and executes optimized
Swift Foundation code against actual Go-generated DTOs, checks local/DST/past
time validation, malformed/oversized transfers, private duplicate share files,
audio containers/duration/read bounds, failed-result byte stripping, one-shot
settlement, stale generations, and preserved valid selection. The Swift result
is decoded and accepted by the actual Go audio validator. Existing full-source
UIKit typechecking and optimized simulator-target library linking cover all new
source without Go bindings; a separate client module typechecks the public
runner interface. Offline AVAudioFile AAC/M4A encoding and AVAudioPlayer decoding
also execute and round-trip through Go's validator without recording a microphone.
These tests do not grant OS permission, record a real
microphone, tap a real notification, or finish a share provider. Parent E2E/GUI
acceptance must verify those, plus cold launch, VoiceOver, IME and real playback.

### Next-time lessons

- Scope: `ios/webview`. A failed provisional load can leave the same URL and
  JavaScript context alive after the service generation changes. Next time,
  hold a form reply across that failure and check rejection in the surviving
  page, not just the final URL. Run the [mounted WebView tests](../../../docs/webview-hosting.md#ios-simulator-verification).
- Scope: `ios/services`. Go omits false `ServiceRequest.commit`; decode it as
  optional while leaving required legacy wire flags strict. Next time, generate
  Swift fixtures from Go instead of assuming optional JSON flags are serialized.
- Scope: `ios/live`. A watch must not occupy the action/checkpoint worker pool;
  cancellation needs both generation invalidation and a Go checkpoint to release
  the long-poll wait. Next time, test stale callbacks before adding automatic retry.
- Scope: `ios/live`. Restored/retained controllers can outlive retired watch
  instances. Use the bounded read-only policy in [mobile reliability](../../../docs/design/mobile-reliability.md),
  not a hidden action retry or connection reset that invalidates dirty editors.
- Scope: `ios/audio`. AVAudioRecorder writes may buffer until Stop; size polling
  alone cannot validate the final transfer. Next time, bound the final read and
  decode the actual container before exposing a successful recording result.
- Scope: `ios/services`. Swift JSON encoding can escape base64 slashes and
  control text, expanding an admitted 1 MiB file plus 64 KiB text beyond 1.6 MiB.
  Next time, bound the wire envelope separately from decoded content limits.

## Contact picker

The iOS [contact picker](../../../docs/contacts-services.md) supports explicit single or multiple
selection with requested fields only, through `contacts/v1`. The native and
WebView hosts reuse the service runner. No Contacts authorization or
`NSContactsUsageDescription` is needed for the system picker. Android does
not advertise this capability. Native picker GUI acceptance: NOT RUN.

## Store review handoff

UIKit advertises [store review handoff](../../../docs/store-review.md)
(`store-review/v1`, operation `request`) in `GofastrServiceRunner.nativeCapabilities()`
and `MobileHost.connect`, with selective legacy `hello` downgrade when an older
Go runtime rejects `store-review/v1`. WebView hosts (`nativeServices: false`)
omit the capability and refuse requests as `unsupported`.

`GofastrStoreReview.swift` invokes `SKStoreReviewController.requestReview(in: windowScene)`
on the main thread only when an explicit admitted screen action is still in the
same active foreground generation and the presenter has a `foregroundActive`
`UIWindowScene`; otherwise it settles `cancelled` with zero StoreKit calls.
A completed result carries `{ "handedOff": true }`, confirming only that iOS
accepted the handoff — never that StoreKit displayed a prompt or that a review
was submitted. Interactive iOS Simulator runs, physical iOS device / TestFlight /
App Store review prompt presentation, and VoiceOver acceptance are **NOT RUN**.

## Composers and dialer

`GofastrSystemHandoff.swift` opens the mail or message composer, or the dialer,
for a `ServiceRequest.Handoff` from `device/handoff`. The fields and limits are
the same as on [Android](../../../docs/android.md#composers-and-dialer), and Swift
checks them again before it builds a `mailto:`, `sms:` or `tel:` address.

Native UIKit advertises `system-handoff/v1` with the operations that
`UIApplication.canOpenURL` confirms when the app connects, so an iPad without a
phone app offers no `dial`. iOS answers only for schemes listed in the app's
`Info.plist`. Generated apps list them. A host that embeds the renderer has to add
`mailto`, `sms` and `tel` to `LSApplicationQueriesSchemes`, or the
capability is unavailable.

`completed` means iOS accepted the handoff. Sending or calling stays with the
person and is not reported. iOS asks before it calls a number. `unsupported`
means no app took it. Hosted iOS WKWebView runners (`nativeServices: false`)
refuse the request as `unsupported`.

## Passkeys

Opt-in native iOS builds (`--ios-passkeys-rp-id <domain>`) embed
`webcredentials:<domain>` entries into `com.apple.developer.associated-domains`
(preserving any `applinks:` entries) and pass `MobilePasskeysConfiguration` to
`GofastrNativeBackend`. UIKit advertises [passkeys](../../../docs/passkeys.md)
(`passkeys/v1`, operations `create` and `sign-in`) in
`GofastrServiceRunner.nativeCapabilities(passkeys:)` and `MobileHost.connect`
only when at least one valid relying party ID is configured and the device runs
iOS 16 or newer, with selective legacy `hello` downgrade when an older Go
runtime rejects `passkeys/v1` or its operations. WebView hosts
(`nativeServices: false`) omit `passkeys/v1` and refuse requests as
`unsupported`.

`GofastrPasskeys.swift` parses and validates WebAuthn creation and sign-in
options strictly (unpadded base64url, bounds, optional `attestation`,
`userVerification`, `authenticatorSelection.authenticatorAttachment`,
`excludeCredentials`/`allowCredentials`, `pubKeyCredParams`, with explicit JSON
`null` on optional fields treated as omitted) and enforces exact build-time RP
ID matching before presenting `ASAuthorizationController` via
`ASAuthorizationPlatformPublicKeyCredentialProvider` on a `foregroundActive`
`UIWindowScene`. Creation requests with non-empty `pubKeyCredParams` omitting
ES256 (`-7`), with `"cross-platform"` `authenticatorAttachment`, or with
non-empty `excludeCredentials` on iOS 16.0–17.3 (where `excludedCredentials` is
unavailable) are refused as `unsupported` before starting authorization.
Returned WebAuthn credentials report the dynamic `attachment` (`"platform"` or
`"cross-platform"`) on iOS 16.6+ (falling back to `"platform"` on iOS 16.0–16.5)
and are encoded with unpadded base64url and `.withoutEscapingSlashes` without
interpreting or verifying them on-device. One passkey request may be active at a
time; each flight binds an immutable per-flight delegate token that hops
off-main-thread callbacks to the main queue before checking active generation,
and backgrounding, owner departure, protected-screen locking, or host teardown
cancels the active `ASAuthorizationController`, fences stale delegate callbacks,
and settles once.
Interactive iOS Simulator and physical iPhone passkey UI, Apple AASA
`webcredentials` domain verification, and VoiceOver checks are **NOT RUN**.

## Audio output route selection

Native UIKit advertises `audio/v1` as `available` in
`GofastrServiceRunner.nativeCapabilities()` even when
`NSMicrophoneUsageDescription` is absent, with
`operations["audio/v1"] = ["select-route"]` (or `["record", "select-route"]`
when microphone purpose text is configured). Voice-note recording (`record`)
still requires `NSMicrophoneUsageDescription` and settles `unsupported` when it
is absent. Older Go runtimes that reject `select-route` selectively downgrade
`audio/v1` during `hello`: `record` is preserved when configured, and
`audio/v1` downgrades to `unavailable` when `select-route` was the only
operation. Hosted iOS WKWebView runners (`nativeServices: false`) keep
`audio/v1` gated on microphone purpose text, omit `select-route`, and refuse
`audioRoute` requests as `unsupported`.

`GofastrAudio.swift` validates `audioRoute` strictly (`mode: "system-picker"`,
rejecting unknown modes, unexpected fields, non-object JSON, and `commit: true`)
and presents a native UIKit `"Audio output"` sheet
(`MobileAudioRoutePickerController` inside a `UINavigationController` with a
`.medium()` sheet detent on iOS 15+) on the main thread only for an explicit,
admitted, non-committing screen action in an active, non-privacy-shielded
foreground window without an active modal or locked editor. The sheet displays
a coarse current-output status label (`native.audio.route.status`) that updates
live on `AVAudioSession.routeChangeNotification` and
`AVRoutePickerViewDelegate.routePickerViewDidEndPresentingRoutes`, alongside a
visible, interactive, VoiceOver-accessible `AVKit.AVRoutePickerView`
(`native.audio.route.picker`, `prioritizesVideoDevices = false`, minimum
44×44 pt touch target). Tapping `"Done"` (`native.audio.route.done`) dismisses
the sheet and settles `completed` with `{ "handedOff": true }` and a fresh
read-only coarse `route` snapshot from `AVAudioSession.sharedInstance().currentRoute`
without activating or changing the audio session category/mode and without
exposing `portName`, `uid`, hardware addresses, or Bluetooth device names.
Tapping `"Cancel"` (`native.audio.route.cancel`) or swiping the sheet down
(`UIAdaptivePresentationControllerDelegate`) settles `cancelled` once without
an `audioRoute` payload. Resign-active while the sheet or its system AirPlay /
Bluetooth route popover is open does not cancel or double-settle; backgrounding
(`didEnterBackgroundNotification`), owner departure, or privacy lock dismisses
the sheet, removes observers and delegates, and cancels any unsettled request
once.

Interactive iOS Simulator and physical iPhone AirPlay/Bluetooth route-picker
UI, physical Bluetooth/headset route switching, and VoiceOver checks are
**NOT RUN**.

## Named background jobs

Opt-in native iOS builds (`--ios-background-jobs <name1,name2>`) declare named
one-shot background jobs (`background-jobs/v1`) backed by public
`BackgroundTasks` (`BGTaskScheduler`, `BGAppRefreshTaskRequest`, and
`BGProcessingTaskRequest`). `GofastrServiceRunner.nativeCapabilities()`
advertises `background-jobs/v1` as `available` only when `Info.plist` configures
at least one valid job in `GofastrBackgroundJobs` whose task identifier is
listed in `BGTaskSchedulerPermittedIdentifiers`, is disjoint from
`GofastrBackgroundRefresh.identifier`, and has a compatible `UIBackgroundModes`
entry (`fetch` and/or `processing`) outside Mac Catalyst. Hosted iOS WKWebView
runners (`nativeServices: false`) never advertise `background-jobs/v1` and
refuse requests as `unsupported`. Older Go runtimes that reject
`background-jobs/v1` selectively downgrade during `hello`.

`GofastrBackgroundJobs.swift` owns the Foundation-only request/state DTOs,
strict validation, `MobileBackgroundJobConfiguration` collision filtering,
`MobileBackgroundJobPlan` constraint mapping, atomic local metadata persistence
(`Application Support/gofastr-jobs/<name>.json`, excluded from iCloud backup),
and `MobileBackgroundJobCoordinator` lifecycle/generation fencing.
`GofastrBackgroundTasks.swift` connects `GofastrNamedBackgroundJobs` to
`BGTaskScheduler.shared` and `UIApplication.shared.backgroundRefreshStatus`
(queried on the main thread only):

- **Supported specs**: `OneShot` with optional `DelayMinutes`
  (`earliestBeginDate`), `NetworkNone` (uses `BGAppRefreshTaskRequest` when
  `fetch` is enabled, or `BGProcessingTaskRequest` when only `processing` is
  enabled), `NetworkConnected` (`BGProcessingTaskRequest.requiresNetworkConnectivity`),
  and `RequiresCharging` (`BGProcessingTaskRequest.requiresExternalPower`).
- **Unsupported specs**: `Periodic` intervals return `unsupported` (use
  `background-refresh/v1` for periodic app refresh), and `NetworkUnmetered`
  returns `unsupported` because `BGTaskRequest` does not offer an unmetered-only
  scheduling constraint.
- **Graceful platform handling**: Mac Catalyst, iOS Simulator
  (`BGTaskScheduler.Error.unavailable`), missing/unpermitted identifiers
  (`BGTaskScheduler.Error.notPermitted`), and unconfigured builds settle cleanly
  as `unsupported` without crashing. `BGTaskScheduler.Error.tooManyPendingTaskRequests`
  and other submit failures settle as `failed` without overwriting prior job
  records.
- **Cross-launch reconciliation and reboot honesty**: `status` reconciles
  pending OS task identifiers with local per-job records (including interrupted
  `running` recovery and durable cancellation intent). A launch that iOS
  delivers after a cancel, even in a later process, ends without running the
  job. If iOS ends a launch before its work starts, `status` reports `failed`
  with `interrupted` and does not count an attempt, because iOS has used up the
  request. Android keeps such a job and reports it as `scheduled`. Because
  `BGTaskScheduler`
  does not guarantee schedule survival across device reboots, iOS reports
  `persisted: false` (omitted) while retaining local run history across app
  launches.
- **Non-conflicting registration**: generated apps derive `<bundle id>.job.<name>`
  and merge `BGTaskSchedulerPermittedIdentifiers` and `UIBackgroundModes` with
  `--background-refresh` (`<bundle id>.refresh`); `GofastrNamedBackgroundJobs.register`
  runs once per permitted identifier on the main thread during
  `didFinishLaunching` and skips `GofastrBackgroundRefresh.identifier`.

Physical-device iOS `BGTaskScheduler` delivery, expiration under real OS power
budgets, and process-restart verification are **NOT RUN**
(`real-device-required`).


## NFC NDEF tag reading and writing

Opt-in native iOS builds (`--ios-nfc` with a plain, nonempty `--ios-nfc-usage`
string of at most 512 UTF-8 bytes) write `GofastrNFC` (`true`) and
`NFCReaderUsageDescription` into `Info.plist`, weak-link `CoreNFC`, and embed
`com.apple.developer.nfc.readersession.formats` (`["TAG"]`) into entitlements
(requiring an explicit App ID and matching provisioning profile grant on
`--platform ios-device`). UIKit advertises [NFC](../../../docs/nfc.md)
(`nfc/v1`, operations `read-ndef` and `write-ndef`) in
`GofastrServiceRunner.nativeCapabilities()` and `MobileHost.connect` only when
the opt-in keys are present, any embedded provisioning profile grants `TAG`,
and `NFCNDEFReaderSession.readingAvailable` is true. Mac Catalyst, iOS
Simulator, iPads, iPhones without NFC hardware, builds lacking the opt-in or
entitlement, and iOS WKWebView hosts (`nativeServices: false`) omit or mark
`nfc/v1` unavailable and refuse requests as `unsupported`. Older Go runtimes
that reject `write-ndef` selectively downgrade only `write-ndef` during `hello`
negotiation while keeping `read-ndef` advertised.

`GofastrNFC.swift` validates requests and NDEF records strictly against the
`device/nfc` bounds (timeout 10s default / 30s max, up to 16 records, 4 KiB per
record, 16 KiB combined payload, 24 KiB encoded NDEF wire message, NFC Forum
URI prefix compression/expansion, strict UTF-8/UTF-16 Text RTD with BOM and
surrogate validation, MIME and `domain:type` External validation, and unknown
JSON key rejection) before releasing active screen overrides
(keep-awake, orientation, status-bar, brightness) and presenting CoreNFC's
system scan sheet (`NFCNDEFReaderSession` with `invalidateAfterFirstRead: false`,
gated under `#if canImport(CoreNFC) && os(iOS) && !targetEnvironment(macCatalyst)`).
Because `NFCNDEFTag` does not expose a hardware UID, completed UIKit results
omit `tagId`; empty NDEF tags (`NFCReaderError.ndefReaderSessionErrorZeroLengthMessage`)
settle `completed` with an empty `records` list. For `write-ndef`, `.notSupported`
(including unformatted tags, as CoreNFC exposes no `NdefFormatable` API) settles
`unsupported`, `.readOnly` or insufficient tag capacity settles `failed` without
writing, `formatted` is `false`, and `writeLock` is never invoked. Transient
`willResignActive` while the CoreNFC sheet is presented does not cancel the
session; timeout, user cancellation, backgrounding, screen departure, or host
stop retires the thread-safe flight fence, invalidates the session, skips any
subsequent tag I/O, and settles once.

Go tests, CLI flag/entitlement/provisioning checks, and executable macOS Swift
Foundation contract tests (`TestNFCSwiftContracts`, verified against Go's
`nfc.Request.Accept`) plus iOS Simulator SDK compilation cover the
implementation. Physical iPhone CoreNFC tag reading and writing, system scan
sheet UI, and VoiceOver checks are **NOT RUN** (`real-device-required`).


## Foreground motion sensors

Native UIKit advertises [foreground motion sensors](../../../docs/motion.md)
(`motion/v1`) from `MobileHost` using public `CoreMotion` APIs in
`GofastrMotion.swift`. Discovery inspects hardware availability without starting
listeners or prompting:

- `accelerometer`: `CMMotionManager.isAccelerometerAvailable` (converts g-units
  to m/s² via `-g * 9.80665` to match `device/motion` proper acceleration).
- `gyroscope`: `CMMotionManager.isGyroAvailable` (rad/s, right-hand axes).
- `compass`: `CMMotionManager.isDeviceMotionAvailable` with
  `.xMagneticNorthZVertical` (`showsDeviceMovementDisplay = false`, rejecting
  negative uncalibrated headings and normalizing into `[0, 360)`).
- `barometer`: `CMAltimeter.isRelativeAltitudeAvailable()` gated on a nonempty
  `NSMotionUsageDescription` in `Info.plist` (opt-in via `--ios-motion-usage`;
  converts kPa to hPa via `× 10`).
- `steps`: `CMPedometer.isStepCountingAvailable()` gated on a nonempty
  `NSMotionUsageDescription` in `Info.plist` (opt-in via `--ios-motion-usage`;
  monotonic non-negative counts in `[0, motion.MaxSteps]` with counter-reset
  re-anchoring).

Without `NSMotionUsageDescription`, `barometer` and `steps` are omitted and
`CMAltimeter`/`CMPedometer` are never instantiated. On iOS Simulator and Mac
Catalyst (`#if canImport(CoreMotion) && os(iOS) && !targetEnvironment(macCatalyst)`),
hardware discovery reports no operations and advertises `motion/v1` as
`unavailable`. Older Go runtimes that reject `steps` (or another operation) or
`motion/v1` selectively downgrade during `hello` via `MobileHelloNegotiation`.
Hosted iOS WKWebView runners (`GofastrServiceRunner`) never advertise or handle
`motion/v1`.

`MobileMotionEventRelay` runs one `motion-interest` long-poll on a dedicated
serial wait queue and delivers at most one pending latest-wins `motion-sample`
per sensor on a separate serial delivery queue, enforcing a 50 ms sampling
floor and monotonic timestamps. Sensors start only when Go has active
subscribers and the UIKit host is active, foregrounded, and not privacy-shielded.
Resign-active / scene deactivation, backgrounding, privacy lock, termination,
scene disconnect, `stop()`, `closeAppEvents()`, and `deinit` stop active
hardware updates (preserving only a `.notDetermined` `CMAltimeter`/`CMPedometer`
authorization prompt across transient `willResignActive` until backgrounding or
dismissal) and cancel per-sensor queues so hardware updates never leak.

Go protocol tests (`nativeui`), CLI `--ios-motion-usage` packaging and `inspect`
profile tests (`cmd/gofastr-native`), full iOS Simulator `-O` library
compilation, and executable macOS Swift contract tests
(`TestMotionSwiftContracts`) cover availability, `NSMotionUsageDescription`
gating, unit/sign conversions, 50 ms sampling floor, step-count monotonicity
across resets and transient pauses, latest-wins coalescing, teardown on
suspend/stop/close/`deinit`, and legacy `hello` downgrade. Physical iPhone/iPad
CoreMotion hardware sampling, Motion & Fitness TCC prompt flows, and VoiceOver
checks are **NOT RUN**.
