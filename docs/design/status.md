# Status

## Unreleased

- UIKit supports [named background jobs](../../render/ios/docs/services.md#named-background-jobs)
  through `background-jobs/v1` (`schedule`, `cancel`, `status`) via opt-in
  `--ios-background-jobs` and public `BackgroundTasks` (`BGTaskScheduler`,
  `BGAppRefreshTaskRequest` for unconstrained one-shots, and
  `BGProcessingTaskRequest` for `NetworkConnected` via
  `requiresNetworkConnectivity` and/or `RequiresCharging` via
  `requiresExternalPower`, with `DelayMinutes` mapped to `earliestBeginDate`).
  Task identifiers use `<bundle id>.job.<name>` and exclude
  `GofastrBackgroundRefresh.identifier` so `background-jobs/v1` and
  `background-refresh/v1` share `BGTaskSchedulerPermittedIdentifiers` without
  conflicts. Unlike Android `JobScheduler`, iOS reports `unsupported` for
  `Periodic` intervals (use `background-refresh/v1` for periodic app refresh)
  and `NetworkUnmetered` constraints, returns `unsupported` cleanly on Mac
  Catalyst / iOS Simulator / unconfigured builds without crashing, persists
  per-job status metadata atomically across app launches, and reports
  `Persisted: false` because `BGTaskScheduler` schedules are not guaranteed to
  survive device reboots. The iOS WebView bridge remains isolated. Go tests,
  CLI inspection profile checks, and macOS Swift contract/compile checks cover
  the implementation; physical-device `BGTaskScheduler` scheduling, OS power
  budgets, and process restart verification are NOT RUN (`real-device-required`).
- UIKit supports [foreground Bluetooth LE discovery and bounded GATT operations](../../render/ios/docs/services.md#bluetooth-le)
  through `bluetooth-le/v1` and `bluetooth-le-gatt/v1` (`scan`, `connect`,
  `disconnect`, `read`, `write`, `read-notifications`) using CoreBluetooth
  (`CBCentralManager` and `CBPeripheral`), gated on a nonempty
  `NSBluetoothAlwaysUsageDescription` in `Info.plist` (`--bluetooth-le
  --bluetooth-usage "..."` on iOS builds) so capability discovery never
  instantiates `CBCentralManager`, never prompts, and never crashes when the key
  is absent. Discovery enforces requested 128-bit `serviceUUIDs` filtering
  (expanding 16-bit and 32-bit CoreBluetooth `CBUUID` values), `durationMillis`
  and `maxResults` bounds, RSSI range checks, peripheral deduplication with
  process-scoped opaque HMAC `ble-...` device IDs derived from
  `peripheral.identifier`, and permission-prompt preservation across transient
  scene inactivity. GATT maintains a bounded session table (at most 4 concurrent
  opaque `bles-...` sessions), performs two-phase service and characteristic
  discovery with timeouts, supports `read`, `write` (with response and
  backpressured without-response), and bounded `read-notifications` (up to 32
  packets / 15 s with 5 s disable confirmation), rejects unknown/stale session
  IDs, and tears down scans and disconnects all active peripherals on screen
  disappearance, backgrounding, radio loss, termination, or renderer stop. The
  iOS WebView bridge remains isolated. Go tests, CLI flag/plist checks, and
  macOS Swift contract/compile checks cover the implementation; physical-device
  BLE radio, permission, and peripheral GATT verification is NOT RUN
  (`real-device-required`).
- UIKit supports [NFC NDEF tag reading and writing](../../render/ios/docs/services.md#nfc-ndef-tag-reading-and-writing)
  through `nfc/v1` (`read-ndef`, `write-ndef`) via opt-in `--ios-nfc` and
  `--ios-nfc-usage` (`GofastrNFC`, `NFCReaderUsageDescription`, weak-linked
  `CoreNFC`, and `com.apple.developer.nfc.readersession.formats` = `["TAG"]`
  requiring an explicit App ID on `ios-device` builds). `GofastrNFC.swift` gates
  `CoreNFC` under `#if canImport(CoreNFC) && os(iOS) && !targetEnvironment(macCatalyst)`
  and `NFCNDEFReaderSession.readingAvailable`, returning `unsupported` on Mac
  Catalyst, Simulator, iPad, iPhones without NFC hardware, iOS WKWebView hosts,
  or builds missing the opt-in or entitlement; releases active screen overrides
  before presenting CoreNFC's system scan sheet; matches `device/nfc` bounds and
  NDEF record codecs (omitting `tagId` because `NFCNDEFTag` exposes no hardware
  UID, reporting unformatted tags as `unsupported` with `formatted: false`, and
  never calling `writeLock`); and enforces single settlement across timeout,
  cancellation, invalidation, backgrounding, screen departure, or stop. Go
  tests, CLI entitlement/provisioning checks, and macOS Swift contract/compile
  checks cover the implementation; physical iPhone NFC tag hardware verification
  is NOT RUN (`real-device-required`).
- UIKit supports [foreground video playback](../../render/ios/docs/services.md#foreground-video-playback)
  through `video/v1` (`play-local`, `play-stream`, `seek`) using
  `AVKit.AVPlayerViewController` and `AVFoundation.AVPlayer` mounted on
  `NativeScreenController` as a child view controller with
  `allowsPictureInPicturePlayback = false`, `updatesNowPlayingInfoCenter = false`,
  segment-by-segment POSIX `lstat`/`realpath` app-sandbox local file validation,
  strict credential-free `https://` stream validation, generation-fenced
  callbacks, audio-session activation/deactivation, and pause/teardown on
  disappear, modal presentation, audio interruption, route loss, backgrounding,
  protected-screen retirement, or disposal. The iOS WebView bridge remains
  isolated. Go unit tests, CLI inspection profile checks, and macOS Swift
  contract/UIKit runtime checks cover the implementation; physical-device
  hardware video decode and audio-interruption verification is NOT RUN
  (`real-device-required`).
- UIKit supports [media controls](../../render/ios/docs/services.md#media-controls)
  through `media-controls/v1` (`publish`, `clear`, `observe-controls`) using
  public `MediaPlayer` APIs (`MPNowPlayingInfoCenter.default()` and
  `MPRemoteCommandCenter.shared()`), with `AllowedActions` command filtering,
  headset `togglePlayPauseCommand` mapping, bounded/clamped seek translation,
  strictly monotonic positive nanosecond timestamps, live
  `MediaControlsPublication.Update` and `AppEvents.SubscribeMediaControls()`
  relay on dedicated wait/control queues, `UIBackgroundModes` `audio` gating
  for `BackgroundAudio: true` requests, foreground-session cleanup on
  backgrounding, and unconditional target/metadata teardown on `clear`,
  `StateStopped`, scene disconnect, termination, or renderer stop. The iOS
  WebView bridge remains isolated. Go tests, CLI inspection profile checks,
  and macOS Swift contract/compile checks cover the implementation;
  physical-device Lock Screen, Control Center, and Bluetooth/headset media-key
  verification is NOT RUN (`real-device-required`).
- UIKit supports [foreground motion sensors](../motion.md) through `motion/v1`
  (`accelerometer`, `gyroscope`, `compass`, and opt-in `barometer` and `steps`
  via `--ios-motion-usage` / `NSMotionUsageDescription`) using public
  `CoreMotion` APIs (`CMMotionManager`, `CMAltimeter`, `CMPedometer`) in
  [services](../../render/ios/docs/services.md#foreground-motion-sensors).
  Discovery checks hardware availability and `NSMotionUsageDescription` without
  prompting, omits `barometer` and `steps` when purpose text is absent, reports
  no operations on iOS Simulator and Mac Catalyst, keeps `motion/v1` isolated
  from the iOS WebView bridge, and selectively downgrades unsupported operations
  during `hello`. `MobileMotionEventRelay` runs one `motion-interest` long-poll
  with 1-slot latest-wins sample coalescing, a 50 ms sampling floor, carried
  monotonic step counts across transient pauses, and teardown on scene
  deactivation/background/disconnect, app background, privacy lock, termination,
  `stop()`, or `deinit`. Go tests, CLI `--ios-motion-usage` and `inspect`
  profile checks, iOS Simulator `-O` library compilation, and executable macOS
  Swift contract checks (`TestMotionSwiftContracts`) cover the implementation;
  physical iOS CoreMotion hardware sampling, Motion & Fitness TCC prompt flows,
  and VoiceOver checks are NOT RUN (`real-device-required` /
  `Pending real-device check`).
- UIKit supports [repeating local reminders](../../render/ios/docs/services.md#reminders-actions-inline-replies-and-badge-counts)
  through `repeating-notifications/v1` using repeating
  `UNCalendarNotificationTrigger`s (`every-24-hours` matching `[.hour, .minute, .second]`
  and `every-7-days` matching `[.weekday, .hour, .minute, .second]`, honoring
  Apple's 60-second repeating floor). Unlike Android's fixed-interval alarms,
  iOS repeats at local wall-clock time across DST transitions and reports
  `unsupported` when a requested first `date`/`time` skips an earlier matching
  occurrence. Replacement/rescheduling (daily/weekly/one-shot) and cancellation
  preserve sibling categories and rollback safely on failure, and the durable
  claim store retains the active token across repeating occurrences while
  deduplicating each delivery. Legacy `hello` downgrade strips
  `repeating-notifications/v1` for older Go runtimes, and the iOS WebView bridge
  remains isolated. Go runtime admission tests, CLI inspection profile checks,
  and macOS Swift contract/compile checks cover the implementation;
  physical-device repeating delivery across Low Power Mode and reboot is NOT RUN
  (`real-device-required`).
- Desktop GPU (`render/desktop`) expands macOS and Linux shared file and desktop
  APIs: macOS GPU adds pure-Go AppKit file dialogs (`NSOpenPanel`/`NSSavePanel`)
  for bounded Open/Save, `stream`, `multi-import`, and root-pinned
  `folder-import`, native `NSSharingServicePicker` sharing (`sharing/v1` `text`
  and `files` with private per-request staging, timeout, and cleanup), and
  native `NSApplication.mainMenu` synchronization for `Screen.AppMenu`. Both
  macOS and Linux GPU support single-file drag-and-drop (`files/v1` `drop`) via
  Ebitengine's desktop drop surface with pane and top-dialog hit-testing, and
  Linux GPU renders `Screen.AppMenu` as an accessible in-window top menu bar.
  Inspection profiles `macos-gpu` and `linux-gpu-portal` reflect the new
  capabilities. `secondary-windows/v1` remains Windows GPU only. Verified by
  Go unit and race tests, `internal/repocheck`, `make quality`, inspect profile
  parity checks, and cross-compilation for Linux, macOS (`arm64`/`amd64`), and
  Windows; live macOS and Linux desktop GUI runs remain NOT RUN.
- Linux GTK 4 (`render/linux`, `render/nativeframe`, `nativeui`,
  `cmd/gofastr-native`) expands desktop file actions and system integrations:
  - **Multi-file and folder import (`files/v1` `multi-import`, `folder-import`)**:
    adds portal-capable `GtkFileDialog.open_multiple` / `select_folder` (with
    `GtkFileChooserNative` fallback) backed by `hostfiles.TransferMultiImport`
    and `winhost.TransferPortalFolderImport` (`openat`/`O_NOFOLLOW` traversal,
    refusing symlinks, directory cycles, non-regular entries, and over-depth
    trees), with modal cancellable progress dialogs and owner-loss cleanup.
  - **Rich PNG clipboard (`clipboard/v1` `write-image`, `read-image`)**:
    adds bounded PNG writes (`gdk_content_provider_new_for_bytes`, up to 1 MiB
    and 2048 px per side) and asynchronous Wayland bounded PNG reads
    (`ReadClipboardImageAsync`, returning `unsupported` when no `image/png` is
    present and cancelling on timeout or owner loss).
  - **Single-file desktop sharing (`sharing/v1` `files`)**:
    advertises `files` only when GTK 4.12+ `GtkFileLauncher` symbols resolve,
    staging one validated bounded document inside a UID/mode-verified,
    `os.OpenRoot`-pinned `0700`/`0600` subdirectory of the app's private data
    directory and launching `GtkFileLauncher` with `always-ask = true` (routing
    through XDG Desktop Portal `OpenURI.OpenFile` where available) under a 30 s
    deadline. Multi-file batches and requests with a non-empty `Text` payload
    return `unsupported` without staging; `Title` is not separately forwarded,
    and `text` / `stream-files` remain unadvertised.
  - **Notification-area tray icon (`NotificationAreaIcon` /
    `--notification-area-icon`)**:
    exports a StatusNotifierItem (`/StatusNotifierItem`) and Canonical DBusMenu
    (`/MenuBar`) over a private session D-Bus connection for the primary window
    when `org.kde.StatusNotifierWatcher` is present (re-registering on watcher
    restarts, and remaining idle without failing when absent). Exposes
    **Open**, the active primary pane's `Screen.NotificationAreaMenu` entries
    (with monotonic item IDs and modal/busy/pane re-validation), and **Close**
    (routing through unsaved-draft guards).
  - Verified with `GOWORK=off` Go unit tests, `-race` tests, CLI inspect
    profile parity checks, cross-compilation for macOS and Windows
    (`CGO_ENABLED=0`), `internal/repocheck`, and an in-process `dbus-daemon`
    StatusNotifierItem/DBusMenu integration test. Live Wayland/X11 desktop
    environment runs, XDG Desktop Portal chooser dialogs, desktop panel tray
    rendering, and Orca screen-reader checks are **NOT RUN**.
- Native Android [Google Play Billing](../iap.md#android-google-play-billing)
  (`iap/v1`) adds consumable one-time products (`consumables` in
  `--play-billing-config`), unfinished-purchase reconciliation via `updates`
  (unconsumed consumables plus unacknowledged non-consumables and subscriptions),
  idempotent consumption via `BillingClient.consumeAsync` on `finish` (handling
  `ITEM_NOT_OWNED` and session retries without exposing purchase tokens),
  `BillingClient` auto-reconnection (`enableAutoServiceReconnection()`) plus
  bounded reconnect on `SERVICE_DISCONNECTED` for non-launched steps, immediate
  teardown of unlaunched purchase connections on host stop or screen departure,
  and `"play-billing"` in release reports. `Sync` remains unsupported on
  Android. Verified with Go contract tests (`device/iap`, `nativeui`,
  `cmd/gofastr-native`), fake-client and Play Billing stub-SDK Java tests, and
  Android SDK compilation checks; Google Play Console test-storefront runs,
  Android emulator runtime acceptance, physical-device purchases, and TalkBack
  checks are NOT RUN (`real-device-required`).
- UIKit supports [display brightness](../../render/ios/docs/services.md#display-brightness)
  through `window-brightness/v1` (`set`, `reset`) using
  `UIWindowScene.screen.brightness` with full-screen scene gating (returning
  `unsupported` on Mac Catalyst and non-fullscreen iPad multitasking scenes),
  original baseline preservation across repeated writes, user-change detection
  via `UIScreen.brightnessDidChangeNotification` so manual adjustments are never
  overwritten, and restoration on navigation, sheet presentation, backgrounding,
  termination, or stop. Unlike Android’s window-scoped brightness, iOS adjusts
  the active display; the contract and gallery screen state this difference
  explicitly. The iOS WebView bridge remains isolated. Go tests, CLI inspection
  profile checks, and macOS Swift contract/compile checks cover the
  implementation; physical-device display backlight verification is NOT RUN
  (`real-device-required`).
- UIKit supports [status-bar appearance](../../render/ios/docs/services.md#status-bar-appearance)
  through `status-bar/v1` (`light-icons`, `dark-icons`, `reset`) using
  `childForStatusBarStyle` forwarding across `MobileNavigationController` and
  `MobileTabController`, `NativeScreenController.preferredStatusBarStyle`,
  dynamic appearance/theme refresh, card-sheet system-control gating, and
  restoration on navigation, backgrounding, or stop. The iOS WebView bridge
  remains isolated. Go tests, CLI inspection profile checks, and macOS Swift
  contract/compile checks cover the implementation; physical-device status-bar
  cutout contrast verification is NOT RUN (`real-device-required`).
- UIKit supports [screen orientation](../../render/ios/docs/services.md#screen-orientation)
  through `screen-orientation/v1` (`portrait`, `landscape`, `reset`) using
  `supportedInterfaceOrientations` forwarding and iOS 16+
  `UIWindowScene.requestGeometryUpdate(.iOS(interfaceOrientations:))`,
  filtered by bundle orientation declarations and gated against Mac Catalyst
  and non-fullscreen iPad multitasking scenes. The iOS WebView bridge remains
  isolated. Go tests, CLI inspection profile checks, and macOS Swift
  contract/compile checks cover the implementation; physical-device rotation
  verification is NOT RUN (`real-device-required`).
- UIKit supports [keep-awake](../../render/ios/docs/services.md#keep-awake)
  through `keep-awake/v1` (`set`) using `UIApplication.shared.isIdleTimerDisabled`
  with multi-owner tracking, prior-state restoration, and release on screen
  departure, modal cover, backgrounding, or renderer stop. The iOS WebView bridge
  remains isolated. Go tests, CLI inspection profile checks, and macOS Swift
  contract/compile checks cover the implementation; physical-device auto-lock
  verification is NOT RUN (`real-device-required`).
- UIKit can [open the current app’s settings](../../render/ios/docs/services.md#open-this-apps-settings)
  through `app-settings/v1` and `open-app`. The handoff requires a foreground
  action and reports whether iOS accepted the launch. A live Settings handoff
  on an iPhone or simulator was NOT RUN.
- The [desktop GPU renderer](desktop-renderers.md) now advertises number
  fields, secure text fields, sliders, progress, rich text, tables, grids,
  sectioned lists and list reordering on macOS and Linux as well as Windows.
  The macOS and Linux accessibility adapters identify protected text and
  report read-only progress. The macOS adapter also accepts slider
  increment and decrement actions. Linux renderer tests passed. Desktop test
  binaries cross-compiled for macOS and Windows. Native GUI and screen
  reader checks were NOT RUN.
- [Screen inspection](../debugging.md) adds `macos-gpu`, `ios-webview`
  and `tui` profiles. All three opened all 17 Notes screens and the
  Starter root. These profiles simulate capability negotiation.
- Incoming WebRTC file offers appear once the local data channel can
  accept them. The regression test covers an offer arriving before the
  open callback. Browser tests now report ICE candidate counts on failure.

## v0.18.0

- **iOS widgets, interactive actions, Live Activity actions, Quick Actions,
  Spotlight, Siri App Intents, and iOS 18+ ControlWidgets** (`device/widgets`,
  `device/quickactions`, `device/spotlight`, `nativeui`, `nativeui/appintents`,
  `render/ios`, `render/android`, `cmd/gofastr-native`):
  `device/widgets` adds named widget kinds (`Request.Kind`, up to `MaxKinds`),
  Lock Screen / StandBy `Accessory` payloads, and `Action` icons/styles, and
  native iOS now implements `widget-actions/v1` parity alongside Lock Screen
  (`.accessoryCircular`, `.accessoryRectangular`, `.accessoryInline`) and iOS
  17+ `AppIntentConfiguration` multi-kind feed selection in
  `GofastrWidgetExtension.swift`. `nativeui.LiveActivity` adds up to 2
  interactive `Actions` rendered on both Lock Screen and expanded Dynamic
  Island views. New shared contracts `device/quickactions` (`quick-actions/v1`,
  iOS `UIApplicationShortcutItem` and Android API 25+ `ShortcutManager`) and
  `device/spotlight` (`spotlight/v1`, iOS CoreSpotlight + App Group entity
  storage) validate registered routes and enforce explicit non-committing
  actions. `nativeui/appintents` adds `Manifest` (`Enums`, Spotlight-backed
  `Entities`/`IndexedEntity`, typed `ParamBool`/`ParamInt`/`ParamEnum`/`ParamEntity`,
  Siri `{$param}` phrases, `ParameterSummary`, spoken `Dialog`, `ModeBackground`
  dispatch via `iosintentbind.Resolve`, and iOS 18+ `ControlWidget` generation
  into `Widget.appex`). Verified with Go unit tests, capability-matrix parity
  checks, and `internal/repocheck` on Linux. macOS Swift compilation, iOS
  Simulator, Android emulator, Siri, WidgetKit, ActivityKit, Control Center,
  Spotlight, and physical device checks remain NOT RUN.

- **UIKit drag handles and anchored menu popovers** (`nativeui`, `render/ios`):
  `DragHandle(id)` (`DragSource.HandleID`) scopes drag gestures to a handle
  view, delivers touches through transparent drag handles and yields scroll
  gestures on initial touch, and UIKit menu popovers anchor to their triggering
  views. Covered by Go validation and UIKit Swift tests; physical device
  touch checks remain NOT RUN.

- **Screen request metadata and form commit flushing** (`nativeui`,
  `nativeuitest`, `extension/blockeditor`, `render/ios`, `render/android`,
  `render/webview`): `Request.Instance`, `Request.ForAction`,
  `Request.Refresh`, `nativeuitest.Session.Screen`, `Form.ComponentsFirst` and
  `blockeditor.Document.HideSaveButton`. Startup loading screens stay held
  across tab restoration, and mounted components flush edits before form
  commits and direct composer sends. Verified by Go, Android JVM, WebView and
  UIKit Swift tests; Android emulator and physical device checks remain NOT RUN.

- **UIKit and Android polish, terminal reordering, Android 17 local network
  and icons** (`render/ios`, `render/android`, `render/tui`, `device/network`,
  `extension/nearby`, `extension/rtc`, `cmd/gofastr-native`): view-tree
  announcement and keyboard-anchored toasts, swipe-motion and drawer hardening,
  empty-column drop indicators, Core Image QR fallback on iOS simulators,
  action-origin automatic RTC joins and preserved Android WebView RTC signaling
  bodies, list reordering in `render/tui`, Android 17 local network permission
  requests (`LocalAccessGranted`, `--android-local-network`), target API
  pinning against the compile SDK, and Android launcher icon generation from a
  square PNG (`--icon`) plus a drawn native share icon (see
  [Android icons](../android.md#launcher-and-screen-icons)). Verified by Go,
  JVM, WebView and UIKit Swift tests; Android emulator and physical phone
  verification remain NOT RUN.

- UIKit can [reset retained tabs](../../render/ios/docs/components.md#switching-workspaces)
  after a workspace switch and [save inline composer drafts](../composer.md#saving-inline-drafts-on-uikit)
  through the Go runtime draft store. Simulator and hardware checks NOT RUN.

- Native iOS builds can opt into [App Intents and Siri Shortcuts](../ios-app-intents.md)
  with `--ios-app-intents ./cmd/shortcuts`. A Go command declares the actions,
  phrases and text parameters. UIKit opens a local screen through its existing
  navigation guards. The starter example opens an item draft for review.
  Go tests cover declaration validation, Swift generation and routing.
  Simulator, device, Siri and accessibility checks NOT RUN.

- **Merge gate, PR review gate, and native capability parity matrix**
  (`cmd/mergegate`, `scripts/pr-review-findings.sh`, `nativeui`,
  `cmd/gofastr-native/internal/inspectcmd`):
  `cmd/mergegate` now refuses merges while any reviewer has an active
  `CHANGES_REQUESTED` review (paginated across all review pages, cleared only
  by `APPROVED` or `DISMISSED`) and mirrors the hardened shell/heredoc parser.
  `scripts/pr-review-findings.sh --gate` collects paginated line comments,
  review bodies, issue comments, unresolved threads, active
  `CHANGES_REQUESTED` reviews, unaddressed review-summary must-fix items, and
  bot quota/skip zero-coverage gaps. `nativeui.CapabilityMatrix()` maps every
  built-in capability to its implementing renderers and verification tier
  (`unit`, `simulator-or-emulator`, `real-device-required`), cross-checked
  against renderer declarations in `cmd/gofastr-native` tests, and
  `gofastr-native inspect` now lists required hardware capabilities as
  `Pending real-device check` in text and JSON reports. Verified with
  `GOWORK=off go test ./cmd/mergegate ./nativeui ./cmd/gofastr-native/... ./internal/repocheck`.
  Physical device checks for `real-device-required` capabilities remain NOT RUN.

- The [desktop GPU renderer](desktop-renderers.md) now advertises number
  fields, secure text fields, sliders, progress, rich text, tables, grids,
  sectioned lists and list reordering on macOS and Linux as well as Windows.
  The macOS and Linux accessibility adapters identify protected text and
  report read-only progress. The macOS adapter also accepts slider
  increment and decrement actions. Linux renderer tests passed. Desktop test
  binaries cross-compiled for macOS and Windows. Native GUI and screen
  reader checks were NOT RUN.
- [Screen inspection](../debugging.md) adds `macos-gpu`, `ios-webview`
  and `tui` profiles. All three opened all 17 Notes screens and the
  Starter root. These profiles simulate capability negotiation.
- Incoming WebRTC file offers appear once the local data channel can
  accept them. The regression test covers an offer arriving before the
  open callback. Browser tests now report ICE candidate counts on failure.

- [Chord Harp](../../examples/chordharp/README.md#phone) mounts the instrument
  in a declarative screen with local playing tips. Android and UIKit share
  generated bindings, adaptive control geometry and multi-touch chord handling.
  Android exposes rhythm, tempo and latch actions to TalkBack. Physical device
  playback and screen reader checks for this revision are **NOT RUN**.
- UIKit and Android can [replace a finished form](../mobile-runtime.md#leaving-a-completed-form)
  and load an action destination once. UIKit shows progress during slow
  actions without changing the title. Long grouped labels wrap beside switches.
  Command completions report successful writes across picker and confirmation
  steps, even if later navigation or draft storage fails. A push or sheet
  can retain its source when the runtime advertises `retainingOpen`.
  [Composer draft keys](../composer.md#keeping-a-draft-with-its-destination)
  let an app keep unsent input bound to the same account and recipient.
- In the UIKit [block editor](../blockeditor-uikit-pictures.md), picture
  actions sit on the picture. The full-screen viewer keeps its zoom and
  stays open through ordinary refreshes. Multiline UIKit composers can use
  [`Composer.ImagePaste`](../composer.md#pasting-an-image) to accept images
  through the text field's standard Paste command without adding a menu item.
  In the iOS 26.5 simulator, a photo copied from Photos produced an image
  preview through Paste and could be sent. Hardware verification NOT RUN.

- UIKit tabs can set [`Tab.HideBarOnPush`](../../render/ios/docs/components.md#tabs-restoration-and-pending-policy)
  to hide the tab bar below the root. Mounted UIKit tests cover nested pushes,
  popping back, replacing a stack and the unchanged default on a second tab.

- **macOS full-bleed title-bar chrome** (`nativeui`, `render/macos`,
  `render/desktop`, `render/webview`, `cmd/gofastr-native`):
  `ScreenTheme.FullBleed` extends content into a transparent, hidden macOS
  title bar across all three macOS renderers (AppKit native, Metal GPU, and
  WKWebView), and `Viewport.Titlebar` (`TitlebarInsets`) reports overlaid
  title-bar height and traffic-light leading clearance (zero in native
  full-screen mode). Empty title-bar space drags the window and honors
  double-click zoom/minimize, while controls in the bar remain interactive.
  In `render/webview`, `ViewDivider` inside `ViewHStack` also lays out as a
  vertical hairline via `--gfw-divider-thickness` and full-bleed view roots
  flex-fill `100dvh`. Verified by Go unit tests (`nativeui`, `render/webview`,
  `render/desktop`, `cmd/gofastr-native`), Node viewport and view tests
  (`render/webview/viewport.test.cjs`, `render/webview/view.test.cjs`),
  rendered `WebApp.swift.tmpl` Swift `-typecheck -warnings-as-errors` checks,
  executable AppKit Swift runtime checks (`render/macos`), and visual
  inspection of launched macOS windows for all three renderers (Metal GPU,
  WKWebView, and AppKit native). VoiceOver/hardware accessibility pass NOT RUN.

## v0.17.0

- **A place among items** (`nativeui`, UIKit, Android, WebView): a `DropZone`
  with `Positions` takes a drop between its items and sends `dropBefore` and
  `dropAfter`. The dropped node is shown in its new place while the action
  runs, the next tree from Go decides where it is, and a failed action puts it
  back. Dropping a node where it is sends nothing. See
  [Dragging to a place among items](../board-drag.md).
- **Hold to drag in a WebView**: `DragSource.HoldDelayMs` lifts the node after
  a still touch, so a touch on a draggable node scrolls and a quick touch is
  its `OnTap`. A mouse drags after it moves 6 px. `SnapshotSource` drags a
  picture of the node there.
- **Edge scrolling** (`DragSource.EdgeScroll`): a held drag scrolls the areas
  under it near their edges, innermost first, and stops at their end.
- **Ending a drag**: a second finger, the app leaving the foreground, a
  rotation or change of width and navigation end a held drag without a drop. A
  refresh from Go does not; the place under the finger is read again.
- **Moving without dragging**: VoiceOver, TalkBack and the WebView actions bar
  offer Move, then Drop before and Drop after on every other item, next to
  Drop on. The app names them.
- **Opening at an item** (`Screen.ScrollTo`), **keeping the reading place** on
  a refresh, and **loading earlier content** (`Screen.LoadEarlier`), for lists,
  composer screens and view scroll views. UIKit lists already kept their first
  visible row. See
  [Opening at an item and keeping the reading place](../reading-place.md).
- **Sideways scroll in a WebView**: the content of a horizontal `ViewScroll`
  keeps its own width and scrolls. It was squeezed to the screen before.
- **Pictures in a WebView**: a `ViewImage` that finished loading before the
  page's scripts ran, from the cache or a data URI, is shown. It stayed a
  placeholder before.
- **List pages in a WebView**: a page or query that replaces every row starts
  at its top. A page that adds rows keeps the reader where they are.
- **Preview** (`cmd/gofastr-native`): the app's own scripts and styles under
  `/__gofastr/` reach the app. They answered 404 before, so screens had no
  styling. A phone frame taller or wider than the window is drawn smaller, so
  the tab bar, composer and bottom menus are on screen. A form that was saved
  does not ask before leaving; that fix was already in place and was checked.
- **Verification**: Go tests for the new fields, their bounds and the wire.
  The WebView was run in Chromium at 390 by 844 with touch input through the
  gallery's `/lists/board`, `/lists/history` and `/lists/thread`: scrolling
  and tapping on a card before the lift, the lift, the insertion line, drops
  between cards and into an empty column, a drop in place, both edges, a second
  finger, a refused move, the centered and top `ScrollTo`, rows staying in place
  while earlier ones load, and one `LoadEarlier` run per page. Screenshots taken
  during a drag showed the lifted card, the dimmed source, the column highlight
  and the line. Android ran its board, reading-place and drag fixtures on the
  JVM and compiled against an Android API jar. UIKit compiled for the simulator
  and ran positional drops, the early placement and its undo, moves without
  dragging, the reading place and `reveal` in the macOS UIKit CI job. The
  preview was run in Chromium for the missing assets, the scaled frame and
  leaving a saved form.
  In the native gallery on an iPhone 17 simulator (iOS 26.5) cards moved within
  a column and to another one, a refused move went back with its message,
  `/lists/history` opened at entry 100 and loaded earlier rows, and
  `/lists/thread` opened at its end, kept the reading place while older messages
  loaded, and centered a message found with `ScrollTo`.
- **NOT RUN**: anything on an Android emulator or a phone. On the simulator:
  haptics, edge scrolling and the insertion line while a card is held, and
  cancelling on a call, rotation or background. Everywhere: VoiceOver and
  TalkBack, WKWebView and Android WebView (only Chromium ran), and right-to-left
  layouts.
  On native Android a node placed early keeps its old spacing until the next
  tree arrives.
- **Files straight between devices** (`extension/rtc/files`): a Go library that
  sends files between the devices of a `battery/rtc` room over WebRTC data
  channels, in the format browsers already speak. Files of up to 4 GiB by
  default, many at once and to several devices, with constant memory, a
  SHA-256 check on both sides, safe names in a private folder, limits against
  flooding peers, a relay when no direct path exists, and calls for an app that
  goes to the background or changes its network. See
  [sending files straight between devices](../rtc-files.md).
- **`files.NewHandle`** (`device/files`): a handle for a file the app already
  has, so a received file can be shared or sent on without a second copy.
- **Verification of `extension/rtc/files`**: on Linux with the race detector,
  two and three rooms against a `battery/rtc` server in the process, a hostile
  peer written by hand, a TURN relay in the process, and Chromium speaking the
  format in plain JavaScript in both directions with mDNS addresses. 1 GiB over
  loopback took 10.0 s (102 MiB/s) with 20.6 MiB of heap in use at most. A 2 GiB
  file went in through the file bridge as a picked file, over the channel, and
  out as an export. The package compiles for darwin, windows, linux, android
  and ios with CGO off.
  In an app on an iPhone 17 simulator (iOS 26.5) a 5 MB file arrived from
  another process on the Mac with the same SHA-256, and two photos from the
  system picker arrived there.
- **NOT RUN** for `extension/rtc/files`: an Android emulator and physical
  phones, so also not the system stopping an app in the background, a real move
  between Wi-Fi and mobile data, the iOS local network prompt, Android 17 and
  the share sheet.
- **Screen sharing in calls** (`extension/rtc`): `Session.ScreenShare` adds a
  share control. Native Android shares the whole screen with
  `--android-screen-share`, UIKit shares the app itself, and the WebView adapter
  uses `getDisplayMedia`. The screen takes the camera's place on the wire and
  the status is the one `battery/rtc` browsers send. All three adapters show a
  screen someone else shares whole, large and named, with zoom. Whole-screen
  sharing on iOS is not built. See [Screen sharing](../rtc.md#screen-sharing).
  Checked: Go, JVM and node tests, the Android sources compiled against the
  Android API, and both engine pages and the WebView adapter in two Chromium
  pages against a `battery/rtc` server, where picture and sound arrived.
  In an app on an iPhone 17 simulator (iOS 26.5) sharing started with ReplayKit
  and showed its banner. Nobody else was in the call to see the picture.
  NOT RUN: an Android emulator or a phone, so MediaProjection, the foreground
  service and the background call, and TalkBack and VoiceOver.
- **Choosing the microphone** (`extension/rtc`): with `Session.MicrophoneChoice`
  the stage lists microphones by
  name, switches during a call without dropping it or unmuting, remembers the
  choice and falls back to the default when it disappears. See
  [Choosing the microphone](../rtc.md#choosing-the-microphone). Checked in
  Chromium with fake devices and in JVM and node tests. NOT RUN on a phone:
  Bluetooth, wired and USB headsets on Android and iOS.

Pictures and tables in the block editor (`extension/blockeditor`), on UIKit,
native Android and WebView:

- **Two new block kinds.** A picture alone in its paragraph and a GitHub style
  pipe table are blocks of their own. Their blocks hold the Markdown as written,
  so an untouched one is stored byte for byte and only an edited one is written
  in its clean form.
- **Pictures through Go.** `RegisterPictures` binds a loader and an optional
  uploader to an opaque `Document.PictureSession`. Editors ask Go for a picture
  by its address and never fetch an address themselves. Without a session a
  picture shows as its alt text.
- **Adding pictures.** With an uploader the editors take a photo from the
  system picker, from the camera on UIKit and on phones in a WebView, and from
  paste. The picture is turned the right way up, shrunk to 2048 pixels and sent
  as a JPEG. Go drops its Exif, XMP, IPTC and comment segments.
- **Tables.** Cells are edited in place in a grid that scrolls sideways inside
  its block, with buttons for rows, columns and alignment.
- **Checked on Linux:** the Go codec, picture sessions and
  `WebViewPictureHandler`, with `FuzzMarkdownKeepsText` run for a minute. The
  Java codec, table operations and memory rule on the JVM, and the JavaScript
  codec, against the same vectors as Go. The WebView editor in a fake page
  (`TestWebViewPicturesAndTables`) and in headless Chromium at 390 by 844:
  loading near the screen, 200 pictures with 24 kept, a refresh without a
  reload, the large view, uploads with cancel, failure and paste, a save during
  an upload, and table editing with the keyboard. The Android sources compile
  with `javac -Xlint:all -Werror` against a framework jar.
- **Checked on macOS CI:** the Swift codec against the same vectors
  (`TestIOSFoundationMarkdownAndDecode`), the UIKit sources against the iOS
  Simulator SDK, and `TestUIKitEditorPicturesAndTables` under Mac Catalyst.
- **Checked in an app on an iPhone 17 simulator (iOS 26.5):** a photo from the
  system picker was uploaded and saved, and a table was added, typed in and
  saved as Markdown. The cell being typed in stayed above the keyboard, and the
  block menu, the photo choice and the alt text alert were dark in a dark app.
- **NOT RUN:** an Android emulator, a physical phone, the camera on any device,
  HEIC photos, a WKWebView or
  Android WebView host, VoiceOver, TalkBack, a hardware keyboard on a device,
  rotation, and input method composition in a table cell.

## v0.16.0

- **Joining a call that someone is already in** (`extension/rtc`, UIKit, Android):
  the embedded adapters connect signaling after the call page has loaded and the
  microphone is ready or refused. The room's first messages were lost before.
- **`Session.JoinToken`** (`extension/rtc`): one tap in the app starts or answers a
  call. A token works once on a device, for one call, for two minutes, and not
  after the app restarts or was in the background since the tap. On WebView it
  needs `localStorage`.
- **`Session.Outgoing`** (`extension/rtc`): the viewer started the call, so the
  stage never offers Answer and Decline while it rings.
- **Microphone after a lost connection** (`extension/rtc`): the stage releases it
  whenever signaling closes for good, also when reconnecting gave up. On WebView a
  relayed call goes on after a failed request, for up to ten seconds.
- **Block editor**: with words added or removed on both sides of the paragraph
  someone types in, the cursor stays at its word. Where that would be a guess, a new
  paragraph takes what they type, as before.
- **Button padding** (`render/ios`): a view button reacts on all of its background.
- **Failed actions** (`render/ios`): a failure with code `internal` no longer blocks
  the screen. Only an unknown or pending outcome does.
- **Verification**: an app on an iPhone 17 Pro simulator, with WebKit's test
  microphone and camera. As the second person it connected in 7 of 7 joins, against
  0 of 8 before. A call stayed connected for two minutes. Declined and unanswered
  calls ended by themselves and closing them did not ring again. The other side was
  a terminal app, then Chromium. Android compiled and passed its JVM tests.
- **NOT RUN**: calls in an Android app, on a physical phone, and against Firefox or
  Safari.

## v0.15.0

- **Voice calls without a WebView** (`extension/rtc/voice`): a Go program on
  Windows, macOS or Linux joins the same rooms as `extension/rtc`, with the
  default microphone and speaker. Voice only, at 8 kHz. When both sides lose
  the media path, peers that support replacement can negotiate a new connection.
  Existing browser and mobile peers receive an ICE restart. The microphone closes
  when the call ends, even when the speaker does not answer.
- **Editing in the composer** (`nativeui`, UIKit, Android, WebView): `Composer.Edit`
  shows existing text and brings the unsent draft back afterwards. A send carries
  the active edit ID, with an empty ID for a new message. The draft is in memory
  only, and a WebView page that is replaced loses it.
- **Sending without text**: `Composer.AllowEmpty` lets a message be only the
  attachments its header shows.
- **Composer length** (UIKit, Android): counted in code points, as in Go. Text over
  the limit stays and Send is off.
- **Composer header** (`render/android`): it no longer paints the page background
  behind itself.
- **Opening at the newest content** (`render/ios`): an `AutoScroll` view screen is at
  the bottom in its first frame, during the push too, and stays there while its
  content arrives, until the reader scrolls.
- **Simulator apps with secure storage** (`cmd/gofastr-native`): the Keychain and
  App Group entitlements are linked into the executable's
  `__TEXT,__entitlements` section, with push and Associated Domains, and left out
  of the ad hoc signature. On macOS 27.2.1 the earlier signature stopped the app
  from starting ("adhoc signed but contains restricted entitlements").
- **Local time** (`internal/localzone`, imported by `nativeui`): `time.Local` is the
  phone's zone on iOS and Android, read once at process start. Go leaves it at UTC.
- **Verification, voice**: a microphone and speaker on Windows, and calls with
  Chromium. On macOS `TestSystemAudio` passed with a real microphone and speaker,
  without a call. On Linux it passed with PulseAudio and a null sink. Losing the
  media path is tested on loopback, including against a peer that keeps its
  original connection. The same outage with Chrome, 3 and 30 seconds long, passed on
  Windows with its camera never on, turned on once and turned on twice. A speaker
  that hangs is tested with a test device, and was also run on Linux by killing PulseAudio 5 to
  500 ms into a call: `Close` returned after 3 seconds. Real audio devices on
  Linux, Firefox, Safari and calls with the phone extension are **NOT RUN**.
- **Verification, local time**: `internal/localzone` tests on the host. In an app on
  an Android emulator (API 34) and an iPhone 17 Pro simulator (iOS 26.5, New York),
  chat times showed in the device's zone. On iOS a time picked in a form reached Go
  as that local time. An empty iOS date or time field starts at the local ones:
  checked by `render/ios` tests for three zones, **NOT RUN** in an app.
- **Verification, composer**: `TestComposerEditAndAllowEmpty` (Go),
  `TestWebViewComposerBrowserEdit` (Chromium), `TestAndroidComposerHelpersJVM` and
  `TestUIKitComposerRuntime` (Mac Catalyst). In an app on an Android emulator
  (API 34): editing a sent message with a draft waiting, a message of only
  attachments, and the header. In an app on an iPhone 17 Pro simulator: the same,
  files uploading in the header, and opening a chat from a list and from a link.
  Physical devices are **NOT RUN**.
- **Verification, simulator entitlements**:
  `TestIOSSimulatorHostEntitlementsAreLinkedNotSigned` checks the build plan. On an
  iPhone 17 Pro simulator with iOS 26.5, `examples/devicefeatures` started, stored
  a secret, read it after a relaunch and deleted it, and published a widget summary
  to its App Group container. Showing that summary in a Home Screen widget, the
  Share extension, biometric secrets and a physical iPhone are **NOT RUN**.

## v0.14.0

- **Live updates after a dialog** (`render/ios`): live reads wait while anything
  is presented and go on within half a second of its closing.
  `TestUIKitLiveReadsResumeAfterADialog` covers it under Mac Catalyst.
- **Cursor in a changed paragraph** (`extension/blockeditor`): the cursor follows
  the text around it on UIKit, native Android and WebView. Inside a replaced
  passage it keeps its offset.
- **Suggestions in a changed text** (`extension/blockeditor`): an open list stays
  open while the cursor is still behind its prefix, on all three.
- **Typing beside newer text** (`extension/blockeditor`): a space or line break at
  either end of the text and a new empty paragraph no longer hold newer text
  back. The block being typed in keeps them, on all three. Markdown no longer
  stores spaces around a block's text, which reading it back dropped anyway.
- **Failed saves** (`extension/blockeditor`): with `Document.AutoSave`, the same
  text is tried again after 5, 10, 20 and 40 seconds and then every minute, on
  all three. While newer text is waiting the editor does not try.
- **Lost answers** (`extension/blockeditor`): every editor names itself in its
  saves, so Go can tell a save that worked without an answer from someone else's.
  It sends the unconfirmed text once more before the new one. Saves are
  numbered, so one that arrives late does not replace a newer one.
- **Older documents** (`extension/blockeditor`): each editor process remembers
  the last save and the unsent text of up to 64 documents. A document read before
  that save shows the saved text, and the next editor takes unsent text over. The
  text is in memory only.
- **Replaced paragraphs** (`extension/blockeditor`): the cursor goes to the
  paragraph most like the one that is gone, or else to an empty one.
- **WebView labels** (`extension/blockeditor`): edits are worked out from the
  cursor before and after them, so one key press changes no more than one label.
- **Undo**: on UIKit a deleted label can be undone. Android and WebView have no
  such undo.
- **Verification**: the UIKit editor tests cover the cursor, undo, the toolbar's
  tint, the background, suggestions, typed spaces and keeping the typed line in
  view. CI runs them from here on. Its iOS extension job skipped every
  `TestUIKitEditor` test before. The WebView tests cover suggestions and typed
  spaces. The WebView, Java and UIKit tests cover failed saves. The Go, WebView,
  Java and Swift tests cover lost answers, older documents, unsent text and
  replaced paragraphs, which are **NOT RUN** in an app. Labels were also checked
  with real key presses in Chromium and Firefox. WebKit is **NOT RUN**. The cursor,
  suggestions and typed spaces were checked in an app on an Android emulator
  (API 34). These, failed saves and the other fixes were checked in the same app on
  an iPhone 17 Pro simulator (iOS 26.5), in dark mode. In an app, line breaks at
  the end of a text and spaces in headings, lists and quotes are **NOT RUN**, as
  are light mode and physical devices.

## v0.13.0

Block editor revisions (`extension/blockeditor`), on UIKit, native Android and
WebView:
- **Newer text**: with `Document.Revision` set, an editor without unsaved
  changes shows newer text from a refresh while it is focused, and keeps the
  cursor in its block. Before, a focused editor ignored the refresh. UIKit keeps
  the rows of unchanged blocks. Android and WebView build every row again, so
  a field's undo history ends there.
- **Unsaved changes**: the editor keeps its text and the revision it started
  from, shows "Newer version available", and sends that old revision with the
  save, so the app can refuse to overwrite newer text.
- **Without a revision**: a focused editor still ignores new text.
- **During a save**: a refresh is judged once the save has ended, so a late
  answer neither moves the editor back to an older revision nor hides that the
  save was undone elsewhere.
- **Saving without the Save button**: with `Document.AutoSave` set, an editor
  saves a second after the last change, when the app goes to the background and
  when the editor closes. A failed save after closing can come back as
  `Document.Draft`. Without it, closing an editor still drops unsaved text.
- **Stored links as labels**: links listed in `Document.Tokens` show as their
  label. Other links still show as Markdown.
- **UIKit suggestions**: the inline list for `@` and other triggers sits below
  the block being typed in instead of below the whole document. A composable
  view now ends above the keyboard, so the list can scroll into view.

Navigation during a live refresh (`render/android`):
- **`OpenGate`** decides which open may still change the screen. A tap replaces
  a refresh that opens its screen again, leaving a screen cancels its refresh,
  and a tab is selected once its first screen arrives. `TestAndroidOpenGateJVM`
  covers the order of events.
- **Still open**: when Android recreates the activity, for example after it
  ended the app in the background, only the last route comes back. That screen
  has no Back button.
- **Verification**: `TestRevisionTravelsWithTheText` and the Java and WebView editor tests cover the
  revision, the text kept or replaced, and the cursor's block. `TestUIKitEditorRevisions` and
  `TestUIKitEditorKeepsTypingAcrossRevisions` drive the UIKit editor through the same cases, and
  through half-typed text, mentions, undo, open menus and scrolling, under Mac Catalyst.
  `TestUIKitEditorSavesByItself`, `TestWebViewSavesByItself` and `TestAndroidCoreOnJVM` cover
  `AutoSave`. `TestWebViewShowsKnownLinksAsLabels` and the Java and UIKit tests
  cover stored links as labels.
  The same cases ran in an app on an Android emulator (API 34) and on iPhone 17
  Pro and Pro Max simulators (iOS 26.5). A refresh during a save ran in tests
  only. Physical devices are **NOT RUN**.

## v0.12.1

View trees and live reads, on iOS (`render/ios`) unless noted:
- **Tall sheets**: an overlay panel taller than its limit now scrolls. The
  panel's height constraint outranked label compression resistance, so the text
  was squashed instead. A `MaxHeight` scroll inside the panel still shrinks
  before the panel scrolls.
- **Returning to a covered screen**: a screen disposes its view tree when another
  screen covers it and mounts it again on return. The tree now restores the
  offset of each scroll node, and a chat left at the newest message returns to
  the newest message. Before, every return landed at the top. An open overlay
  panel's own scroll offset is not restored.
- **Reading again after an action navigates**: an action that opens another
  screen can also change the one it came from, such as closing its menu. The
  view tree now reads its screen again on return, and keeps its overlays closed
  until that read settles. An overlay that is still open then shows again.
- **Refused live reads**: Go retires a screen's instance when another opens, and
  refuses to watch it afterwards. The view tree now opens a new instance, once.
  Before, it patched the retired instance and watched it again without a limit.
- **Android**: a returning screen no longer watches its old instance while the
  new one opens. The refusal was harmless but its message stayed on the screen.
  A view picker's labels follow the screen's theme instead of the phone's.
  A closed menu picker's arrow still follows the phone theme.
- **Desktop**: `render/desktop` caps a sheet at 90% of the window height but its
  panel does not scroll, so content past the cap is unreachable. It also drops
  scroll offsets when a view host is replaced. Both predate this change.
- **Verification**: `TestUIKitViewPrimitiveControls` covers the sheet, the nested
  list, the restored offsets and the held overlays. `TestUIKitComposerRuntime`
  covers a chat left at the bottom or in history, recovery from a refused live
  read, and the controller's overlay hold and release during a read on return.
  Both need macOS. Checked on an iPhone 17
  Pro simulator with a live chat: a nine-row sheet shows every row in full and
  scrolls; a chat comes back at the newest message, or at its place in history,
  after a thread, an edit and a tab change; a closed menu stayed closed in all
  2,515 recorded frames of ten returns; the app held two or three connections
  after each return, where it had passed 3,000; and a message sent, edited,
  reacted to or deleted elsewhere showed up in under 0.7 s. On an API 34
  emulator the leftover refusal message showed on five of five returns before
  the change and on none of five after. On an API 24 emulator a file picked in the
  composer was sent, and sends, edits, reactions and deletes from another client
  arrived after returning from a thread. The nested list on a simulator and a
  physical device are **NOT RUN**. `TestAndroidThemeFormControlsJVM` checks
  stored picker label colors on light and dark screens with the opposite system
  theme. On the API 34 emulator in light mode, a dark screen's unselected segment
  was black before the change and light after it. A light screen on a phone in
  dark mode, the menu picker's colors and a physical phone are **NOT RUN**.

## v0.12.0

Native Android composer `AutoScroll` (`render/android`):
- **Nested scroll target**: when a `Screen.View` puts a vertical `ViewScroll`
  inside the screen's own scroll, the inner one is laid out at its full content
  height and cannot move. The renderer now pins whichever of the two has
  content past its height, so a chat screen opens at the newest message instead
  of the oldest.
- **Late layout**: the bottom pin repeats on each layout pass for 1.5 s after a
  screen opens or a send lands, and stops as soon as the reader scrolls away.
- **Live view patches**: a `viewPatch` from the live watch now follows the bottom
  when the reader is near it, matching a full refresh. A reader scrolled up into
  history stays put.
- **Verification**: `TestAndroidComposerContracts` and
  `TestAndroidComposerHelpersJVM` cover the new helpers and the patch path. Checked
  by hand on an API 34 emulator with a 30-message channel: opens at the newest
  message, a live message while at the bottom comes into view, a live message
  while scrolled to the top leaves the reader there, a send from the top lands
  at the bottom. `scripts/android_smoke.py --services` passed all 13 checks on
  the same API 34 emulator. API 24 on an emulator or device is **NOT RUN**.
- **Sheet surface**: an overlay panel without its own background takes its
  colour from the screen theme's canvas, as text inputs already did, instead of
  the system `colorBackground`. A dark-themed app on a phone in light mode no
  longer shows a white frame around its sheets. Checked on the API 34 emulator
  in light mode.

iOS App Store distribution packaging (`cmd/gofastr-native`):
- **Provisioning and signing (`ios_provisioning.go`, `ios_release.go`,
  `doctor_ios_device.go`)**: `--platform ios-device --profile release` now
  accepts App Store distribution profiles (`app-store`, no `ProvisionedDevices`,
  `get-task-allow=false`) alongside ad hoc profiles, requires explicit
  non-wildcard App IDs, enforces one distribution kind across app and extension
  profiles, enables `beta-reports-active` when granted by the profile, signs
  device bundles offline with `codesign --timestamp=none`, refuses `run` on App Store
  profiles, and prints `xcrun altool` validation/upload commands without
  contacting Apple. `doctor --platform ios-device` keeps refusing App Store
  profiles for direct device installation.
- **Asset-catalog icon, privacy manifest, and `DT*` metadata
  (`ios_appstore.go`, `buildflags.go`, `templates/ios/`)**: `--icon` now
  accepts square opaque PNGs (`>= 1024x1024`) on `ios-sim` and `ios-device`
  (required for App Store profiles), writes a 1024x1024 24-bit RGB PNG without
  alpha, compiles `Assets.car` and legacy icon PNGs with `xcrun actool`, and
  merges `actool`'s partial plist into `Info.plist`. Every iOS app and
  extension embeds `PrivacyInfo.xcprivacy` (defaulting to runtime
  `UserDefaults`, `FileTimestamp`, and `SystemBootTime` declarations, with
  `--ios-privacy-manifest` override). Device builds populate Xcode/SDK `DT*`
  keys, `ITSAppUsesNonExemptEncryption` (default `false`;
  `--ios-non-exempt-encryption` sets `true`), and four-orientation
  `UISupportedInterfaceOrientations~ipad`.
- **Verification**: `TestIOSAppStoreRealActoolAndBundleVerification` passed
  on `acee6656`, exercising `xcrun actool`, `plutil -lint`, and
  `verifyAppStoreBundle` with the Xcode 26.6 `iphoneos` SDK.
  Real Apple Distribution certificate signing, `xcrun altool --validate-app`,
  App Store Connect / TestFlight upload, and ad hoc installation on a
  registered device are **NOT RUN**.
  [macOS iOS extensions CI](https://github.com/DonaldMurillo/gofastr-native/actions/runs/50696288721/job/156434934375)

## v0.11.0

Zero-modal `Screen.Composer` dictation, native action menus, `IconAdd`, and
`Result.ComposerInsert`:
- **`IconAdd` across all renderers (`nativeui`, UIKit, Android, Desktop, GTK,
  Win32, macOS, WebView)**: registers semantic `"add"` icon cleanly so `+`
  composer buttons render as native platform icons matching `mic`/`compose`.
- **Inline composer dictation (`nativeui`, UIKit, WebView)**: adds
  `ComposerAction.Dictate` (`*ComposerDictation`) so UIKit streams live partial
  and final speech recognition transcripts directly into `MobileComposerBar` on
  the active screen without presenting a modal controller.
- **Native composer action menus and trigger activation (`nativeui`, UIKit,
  Android, WebView)**: adds `ComposerAction.Menu` (`UIMenu` / `PopupMenu` /
  popover) and `ActivateTrigger` so `+` menus can invoke route actions or open
  inline `ComposerTrigger` pickers directly above the composer.
- **Direct composer insertion (`nativeui`, UIKit, Android, WebView)**: adds
  `Result.ComposerInsert` so route actions and file/photo continuations can
  insert plain text or styled inline tokens straight into the active composer.

## v0.10.0

Composable `Component.Actions`, `Screen.Composer` headers/triggers/tokens,
`extension/blockeditor` triggers/toolbar actions/tokens, and `tui/widget`
`TextArea` boundary arrow polish:
- **Component route actions (`extension`, `nativeui`, `extension/rtc`, UIKit,
  Android, WebView)**: adds `Component.Actions` (disjoint from `Destinations`,
  validated against declared route actions) and `rtc.BlockWithActions` so
  component events like `leave_call` and `end_all_call` can trigger route
  actions (including `Navigation{Kind: "pop"}`) directly.
- **Composer headers, triggers, and inline tokens (`nativeui`, UIKit, Android,
  WebView)**: adds `Composer.Header *View` (reconciled without wiping draft
  text), `Composer.Triggers` (`popover`, `sheet`, `action`, local `Items` or
  debounced `QueryAction`), and styled inline tokens with atomic deletion and
  wire `InsertText` serialization on submit.
- **BlockEditor triggers, toolbar actions, and inline tokens
  (`extension/blockeditor`, UIKit, Android, WebView)**: adds `BlockWithActions`,
  `Document.Triggers`, custom `Document.ToolbarActions` (`TriggerPrefix`,
  `InsertText`, or `Event`), and styled inline tokens with wire serialization on
  save.
- **Terminal (`tui/v0.10.0`)**: `widget.TextArea` moves the cursor to line end
  on `Down` at the last line and line start on `Up` at the first line.

## v0.9.0

Multiline `Screen.Composer`, accessory action rails (`LeadingActions`,
`TrailingActions`), and keyboard/growth scroll pinning across UIKit, native
Android, and WebView:
- **Go (`nativeui/screen.go`, `nativeui/app.go`, `nativeui/components.go`)**:
  adds `ComposerAction` (`ID`, `Label`, `Icon`, `Disabled`) and `Multiline`,
  `LeadingActions`, and `TrailingActions` on `Composer` (capped at
  `MaxComposerActions` = 3 per side). Validates action tokens, declared route
  handlers, plain-text labels (<= 64 bytes), known icons, duplicates against
  `Composer.Action` and sibling accessory actions, and conflicts with
  `List.ReorderAction` and `FileDropAction`. Admits enabled accessory actions
  as non-committing actions, refuses disabled actions and actions on a disabled
  composer, preserves embedded `\n` newlines in multiline submissions, and
  rejects empty or whitespace-only multiline bodies before the handler runs.
- **UIKit (`render/ios/GofastrNative.swift`, `render/ios/GofastrViewTree.swift`)**:
  renders a rounded `22pt` card with an auto-growing `UITextView` (up to ~5
  lines, `returnKeyType = .default` so Return inserts a newline, `Cmd+Return`
  shortcut submits, aligned placeholder label, `maxLength`, `markedTextRange`
  IME guard, and protected-screen autocorrect opt-out), bottom accessory rail
  (`native.composer.action.<id>` icon/text buttons respecting `disabled`/`busy`/`sending`),
  and circular `34pt` accent `arrow.up` send button. Exposes
  `MobileViewTreeHost.primaryVerticalScrollView`,
  `MobileScrollView.onBoundsHeightChange`, and `MobileComposerScrollPolicy`
  (`pinnedOffsetOnViewportResize`), and observes viewport resizes,
  `keyboardWillChangeFrameNotification`, `keyboardWillHideNotification`, and
  multiline height changes so the active scroll container keeps the final
  message pinned above the composer only when already near the bottom (even
  when `AutoScroll` is true, and never double-counting `keyboardLayoutGuide`
  overlap or jumping a scrolled-up reader).
- **Native Android (`render/android/GofastrActivity.java`, `ViewTree.java`,
  `Appearance.java`)**: renders a `22dp` rounded card with an auto-growing
  multiline `EditText` (`maxLines = 5`, `TYPE_TEXT_FLAG_MULTI_LINE`,
  `IME_ACTION_NONE` so Enter inserts a newline, Ctrl/Meta+Enter submits),
  bottom accessory rail with `contentDescription` and `native.composer.action.<id>`
  tags, and circular `↑` send button. Exposes
  `ViewTree.primaryVerticalScrollView()` and attaches an
  `OnLayoutChangeListener` that pins the bottom message on viewport shrink
  (soft keyboard or composer growth) only when already near the bottom, without
  jumping a scrolled-up reader on focus or viewport shrink even when
  `AutoScroll` is set.
- **WebView (`render/webview/webview.go`, `webview.js`, `webview.css`)**:
  renders a `22px` rounded card with an auto-growing `<textarea>` (plain Enter
  inserts `\n`, Cmd/Ctrl+Enter submits) or single-line `<input>` with a
  non-tabbable `aria-hidden` default Send submit button ahead of the accessory
  rail plus keydown Enter-to-Send handling so Return never triggers an accessory
  button, bottom accessory rail with progressive-enhancement `formaction`
  buttons (`data-gfw-composer-action-btn`) and circular `↑` send button,
  in-place accessory rail reconciliation on refresh while preserving the live
  input and focus (plus clean navigation if `Multiline` toggles), and
  `visualViewport` resize + textarea-growth scroll pinning for `ViewScroll` and
  `.gfm-main` containers.
- **Renderer gaps**: Desktop GPU, AppKit, Linux GTK, Win32, `nativeframe`, and
  the TUI continue to ignore `Screen.Composer`.
- **Verification**: `gofmt`, `go mod tidy -diff`, `go vet`,
  `internal/repocheck`, `nativeui` Go tests, `render/webview` Go/SSR/Chromium
  and Node DOM tests (`render/webview/*.test.cjs`), `render/android` Go/JVM
  unit tests and Android SDK compilation
  (`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`,
  `TestAndroidViewTreeSwipeAndTapMultiply`), and `render/ios` source-contract,
  `-O` UIKit simulator compile/link, and Mac Catalyst UIKit runtime checks
  (`TestUIKitComposerRuntime`, `TestUIKitFormAndProgressRuntime`). Physical
  iOS/Android devices, iOS Simulator, Android emulator, VoiceOver, TalkBack,
  and on-device IME composition are **NOT RUN**.

Searchable `combobox` fields (`nativeui.FieldCombobox`, `Kind: "combobox"`) and
refined form chrome across UIKit, native Android, and WebView:
- **Go (`nativeui/screen.go`, `nativeui/components.go`)**: accepts
  `Kind: "combobox"` on form and filter fields with up to
  `nativeui.MaxComboboxOptions` (500) options (`select` keeps its 256 limit),
  plain-text bounds (256 bytes, no control characters) on field labels,
  placeholders, and option labels, safe-token option values, disabled-option
  protection, and optional empty values (or required empty values when an
  enabled empty-value option is declared). `nativeui.Outline` reports the field
  kind and option count.
- **UIKit (`render/ios/GofastrNative.swift`, `GofastrFieldControl.swift`,
  `GofastrFormControls.swift`, `GofastrComponents.swift`,
  `GofastrViewTreeControls.swift`, `GofastrViewTree.swift`,
  `GofastrNavigation.swift`)**: `MobileFormChrome` derives elevated input
  surfaces (`+8%` dark / `-3%` light, `#1f2127` on `#0b0e14`, `#f7f7f7` on
  `#ffffff`), `0.75pt` hairline borders (`+16%` dark / `-18%` light, `#32353a`
  on `#0b0e14`, `#d1d1d1` on `#ffffff`), `12pt` continuous corners, and `1.5pt`
  accent focus borders on focused inputs, inferring `.dark`/`.light`
  `interfaceStyle` and `keyboardAppearance` from `solidHex` luminance when
  `appearance` is omitted and falling back to `.secondarySystemBackground` and
  `.separator`. `MobileTypedControl` sets `UIButton.Configuration.cornerStyle = .fixed`
  so iOS 26 does not render picker buttons as capsules and appends
  `" (required)"` to required `select`/`combobox` `accessibilityLabel` values.
  Non-compact form field labels display localized uppercase text while keeping
  natural-case `accessibilityLabel` text for VoiceOver, and non-document
  multiline inputs use a `100pt` minimum height (down from `120pt`).
  Non-document forms group consecutive compact controls (`select`, `combobox`,
  `toggle`, `date`, `time`) into a `MobileGroupedCardView` (`12pt` radius,
  `0.5pt` inset dividers, leading `.subheadline` label, trailing value +
  chevron, `48pt` min row height, press highlight); `combobox` taps present a
  `MobileComboboxPickerController` sheet (`.medium()`/`.large()` detents with
  grabber, `UISearchTextField`, themed `.insetGrouped` `UITableView`, accent
  checkmark, `.notEnabled` traits on disabled options, `"No matching options"`
  empty state with a VoiceOver `.announcement`, selection haptic, and optional
  `Clear`). Draft-recovery unavailable notices appear only when the form
  declares a `Draft`. Document-style forms (`form.style == "document"`) retain
  borderless prose styling. `applyTheme()` scopes shared `navigationController`,
  `tabBarController`, and `view.window` updates to the active, visible,
  non-modal top controller, avoids clobbering a host app's pre-existing
  container `overrideUserInterfaceStyle`, and resets control `tintColor` to
  `nil` when `accentHex` is absent.
- **Native Android (`render/android/Appearance.java`, `GofastrActivity.java`,
  `ViewTree.java`)**: `Appearance`, `GofastrActivity`, and `ViewTree`
  `TextInputControl` derive elevated surfaces (`+8%` dark / `-3%` light) and
  refined borders (`+16%` dark / `-18%` light) with `12dp` radius for form
  inputs, composable `text-input` nodes (persisting themed chrome across mount,
  patch, and theme or night-mode updates), composer bars, and theme-derived
  selected tab pills. `Kind: "combobox"` renders a clickable picker row with
  RTL-safe trailing chevron that opens a themed bottom-sheet modal `Dialog`
  (dismissed when the screen is disposed) with live search `EditText` + clear
  button, case-insensitive label/value filtering, accent checkmark with
  `selected` state and selected-state `contentDescription` on the chosen option,
  optional `"Clear selection"` row, and `"No matches"` empty state with
  `ACCESSIBILITY_LIVE_REGION_POLITE`. `adoptEditor` restores option display
  labels rather than raw value tokens on `select` and `combobox` buttons.
  `onAccent()` compares WCAG 2.1 relative-luminance contrast ratios, modal
  sheets refresh only their own subtree, and borderless prose fields
  (`title`/`body`/`multiline`) apply only when `form.style == "document"`.
- **WebView (`render/webview/webview.go`, `components.go`, `components.js`,
  `webview.css`, `webview.js`)**: emits `data-gfw-themed`,
  `data-gfw-appearance`, and CSP-safe `data-gfw-vstyle` custom properties
  (`--gfw-screen-bg`, `--gfw-input-surface` at `+8%`/`-3%`,
  `--gfw-input-border` at `+16%`/`-18%`, `--gfw-accent`, `--color-primary`,
  `--gfm-accent`, and WCAG-derived `--gfw-composer-send-fg`) on
  `[data-gfw-screen]`, adds dark `--color-danger`, and synchronizes screen theme
  attributes and custom properties across `state.live.refresh`.
  `Kind: "combobox"` renders an accessible `role="combobox"` search input paired
  with a `role="listbox"` dropdown, live case-insensitive filtering with an
  `aria-live="polite"` status region, `ArrowUp`/`ArrowDown`/`Enter`/`Escape`
  keyboard selection, blur and document outside-click restoration, IME
  composition guards, optional clear button (`×`), `"No matches"` empty state,
  and a hidden `<input>` carrying the committed option value across draft
  restore, editor restore, discard, and `applyEditor` paths. Interactive
  filtering and option selection in WebView require JavaScript; without script,
  form submission posts only the initial hidden value.
- **Contrast and renderer gaps**: derived hairline borders (`+16%` dark
  `#32353a` / `-18%` light `#d1d1d1`) measure ~1.57:1 (dark) and ~1.53:1
  (light) against `#0b0e14`/`#ffffff` canvases and ~1.31:1–1.43:1 against
  `#1f2127`/`#f7f7f7` input surfaces (below WCAG 3:1 non-text UI boundary
  guidance, trading passive outline prominence for elevated surface contrast
  plus accent focus borders). Placeholder ink uses platform muted defaults:
  WebView (`#9ca3af`) and Android (`#a8a49c`) reach 6.34:1 and 6.48:1 on
  `#1f2127` dark surfaces and 5.35:1 on `#f7f7f7` light surfaces, while UIKit
  `.placeholderText` (30% alpha) measures ~2.49:1 on `#1f2127` dark and ~1.71:1
  on `#f7f7f7` light; mid-tone canvases (luma ~0.4–0.6) can drop both input
  text (~3.5:1–4.2:1) and placeholders (~1.3:1–1.7:1) below 4.5:1.
  High-contrast preferences (`prefers-contrast: more`, iOS Increase Contrast,
  and Windows `forced-colors`) are not yet handled. Twin renderers — Desktop
  GPU, AppKit, Win32, Linux GTK, and the TUI (through `nativeframe`) — fall
  back to their existing `select` picker for `Kind: "combobox"` without live
  search filtering, and do not yet render inset-grouped form styling or
  `Screen.Theme` form chrome.
- **Verification**: `gofmt`, `go mod tidy -diff`, `go vet`,
  `internal/repocheck`, `nativeui` Go tests, `render/webview` Go and Node DOM
  tests, `render/desktop`, `render/nativeframe`, `render/tui`, `render/android`
  Go/JVM unit tests and Android SDK compilation
  (`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`,
  `TestAndroidViewTreeSwipeAndTapMultiply`), and `render/ios` source-contract,
  Foundation wire, `-O` UIKit simulator compile/link, and Mac Catalyst UIKit
  runtime checks (`TestUIKitFormAndProgressRuntime` and
  `TestUIKitComposerRuntime`). Physical iOS/Android device runs, Android
  emulator runs, TalkBack, VoiceOver, Dynamic Type at accessibility sizes, RTL
  layout, IME behavior, and live browser visual checks are **NOT RUN**.

`Screen.Composer` (`nativeui.Composer`) pins an inline text composer bar to the
bottom of a screen so users can submit text to a declared route action without
navigating away. Authoring rules are in [inline text composer](../composer.md).
- Go defaults `ValueKey` to `"body"`, `SendLabel` to `"Send"` and `MaxLength`
  to 2000 code points (hard cap 8192), validates token syntax, reserved value
  keys (`row`, `_csrf`, `_gfw_selection`), plain-text bounds, and conflicts
  with `List.ReorderAction` and `FileDropAction`, rejects over-long or
  non-UTF-8 text with a `validation` error before the handler runs, and admits
  non-disabled composer actions as committing actions in `availableAction`.
- **UIKit (`render/ios/GofastrNative.swift`, `render/ios/GofastrNavigation.swift`)**:
  renders `MobileComposerBar` on every screen kind anchored to
  `view.keyboardLayoutGuide.topAnchor` with accessibility IDs
  `native.composer.input` and `native.composer.send`, stops input at
  `maxLength`, blocks mid-send edits without dropping keyboard focus, disables
  autocorrection/spellcheck/inline prediction on protected screens, dispatches
  `{valueKey: trimmedText}` through `perform`, clears text only on confirmed
  success, hides/disables the bar when a refresh removes `composer`, supports
  polite `AutoScroll`, and sets initial navigation and tab placeholder titles
  during init so bar titles appear without a post-layout flash.
- **UIKit revealed-screen refresh (behaviour change for existing screens)**: a
  pop or dismiss returned by a committing action (`commit: true` or a composer
  send) now marks revealed screens stale, so revealed lists (including
  `skipRefreshOnAppear` lists), tables, rich text and view trees re-read; a
  non-committing pop or dismiss such as Cancel does not. Plain text screens
  with component views re-read the full screen with `render-screen` instead of
  `render-media` on re-appear or resume, but only after such a mutation; file
  preview screens keep `render-media`.
- **Native Android (`render/android/GofastrActivity.java`)**: renders a
  bottom-pinned composer bar (`EditText` `native.composer.input` with
  `IME_ACTION_SEND`, a length filter and a TalkBack label, and `Button`
  `native.composer.send`) inside the frame root while preserving live input
  text and focus across in-place `update()` refreshes, dispatches
  `{valueKey: trimmedText}` via `mutate`, clears only after `complete` confirms
  the send, keeps text when the handler rejects it, hides the bar immediately
  on Picture-in-Picture entry and restores it on exit, and supports polite
  programmatic `AutoScroll` without stealing input focus. The tab row stays
  between the composer and the keyboard while typing; UIKit places the bar
  above its tab bar.
- **WebView (`render/webview/webview.go`, `webview.js`, `webview.css`)**:
  renders a sticky bottom `<form data-gfw-composer>` with `maxlength`,
  progressive-enhancement POST support and in-place protocol submission
  (including IME composition guards) that preserves the live input node and
  runtime instance across text/list/table/view-patch refreshes, sets refreshed
  `Screen.Text` as text, keeps `form.action` and `maxlength` synchronized,
  clears input on success, retains input on validation error, and supports
  polite `AutoScroll`.
- **Not rendered**: Desktop GPU (`render/desktop`), AppKit (`render/macos`),
  Linux GTK (`render/linux`), Win32 (`render/windows`), `nativeframe`, and the
  TUI (`render/tui` and the `tui` module) ignore `Screen.Composer`. No
  capability signals this and there is no fallback, so the composer action is
  unreachable on those renderers unless the screen also exposes it another way.
- **Verification**: Go unit and runtime round-trip tests (`nativeui`); the Mac
  Catalyst runtime check `TestUIKitComposerRuntime` (send enabling,
  accessibility labels, length limit, clear-on-success, keep-on-rejection,
  hide on removal, composer commit, revealed-screen refresh policy), which the
  macOS UIKit CI job runs, plus source-contract and `-O` simulator compilation
  checks (`render/ios`); Android source-contract and a JVM fixture of the
  composer helpers fed with runtime replies (`render/android`), and Android
  SDK `javac` compilation against generated bindings (`cmd/gofastr-native`);
  WebView SSR/protocol Go tests and a headless Chromium `browsersim` test
  (send, rejection, refreshed text set as text, `maxlength` resync, IME
  composition) (`render/webview`). The composer wire-decode precondition in
  `TestComponentsWireRoutesAndState` is not in the macOS CI job's list and is
  **NOT RUN** in CI. Live iOS Simulator, Android emulator, hardware device,
  keyboard/IME composition on a device, VoiceOver, and TalkBack runs are
  **NOT RUN**.

Compiled block rich-text editor (`extension/blockeditor`,
`gofastr.blockeditor/v1`) provides a generic Notion-style block editor
component across UIKit, native Android, and mobile WebView. Documents support
a stable ID, title, subtitle, badge, Markdown body, read-only mode, custom
placeholder, an optional `Revision`, and an optional Go-owned opaque `SaveSession` token (`blk-...`)
from `RegisterSave`. Component payloads carry zero raw URLs, HTTP headers, or
credentials. `ParseMarkdown` and `RenderMarkdown` round-trip thirteen block kinds
(`heading1`, `heading2`, `heading3`, `paragraph`, `todo`, `bullet`, `numbered`,
`quote`, `code`, `callout`, `divider`, `picture`, `table`), including empty heading/list markers
and dynamic backtick fences, bounded to `MaxBlocks` (2000). Native iOS and
Android adapters save and cancel through `blockeditorbind` (`IOSBlockEditorBridge`
wired by `cmd/gofastr-native` on iOS; `blockeditorbind.Blockeditorbind` on
Android), and WebView posts same-origin JSON (`credentials: 'same-origin'`,
`redirect: 'manual'`) to `WebViewHandler` at `/_blockeditor/save` (with
`keepalive: true` cancel reporting). Adapters disable saving when read-only or
when `SaveSession` is empty (never faking `"Saved"`), guard duplicate in-flight
saves, generation-fence completion callbacks, preserve active editing and
in-flight save state across same-ID updates, cancel in-flight saves on document
switch, read-only transition, session change, suspend, or dispose (with
`Document.AutoSave` they save unsaved text at those moments instead, and after
each pause in typing), preserve
pre-existing soft line breaks on Android edits without dropping trailing text
at `MaxBlocks`, and expose platform accessibility labels, heading traits/roles,
and live status announcements. Desktop GPU (`render/desktop`), AppKit
(`render/macos`), Linux GTK (`render/linux`), Win32 (`render/windows`),
`nativeframe`, and the TUI (`render/tui` and the `tui` module) do not render
`gofastr.blockeditor/v1` and treat it as unsupported with no silent fallback.
See [block rich-text editor](../blockeditor.md).

Verification of `extension/blockeditor`: Linux CI (`test-extensions`) runs Go
unit tests (Markdown round-trip, `Document`/`ContentBlock`/destination bounds,
`MaxComponentPayload` cap, `RegisterSave`/`Save`/`Cancel`/`Status` session cap
and cancellation, `WebViewHandler` 405/400/413/404/200 and cancel reporting,
`extensionlint.Static`, and `extensiontest.Check`), Node WebView adapter tests
(`TestWebViewAdapterRuns`: mount, accessibility attributes, read-only/no-session
guards, dirty-state preservation, Shift+Enter vs Enter split, slash menu,
same-origin/manual-redirect save, duplicate-save guard, generation fences on
resolve and reject, and `keepalive` cancel reporting), and host JVM tests
(`TestAndroidCoreOnJVM`: Java Markdown codec, `DocumentData` validation,
`parseSaveOk`, Enter-split soft-newline and `MAX_BLOCKS` text preservation, and
mock-bridge `SaveCoordinator` lifecycle/fencing/cancel). macOS CI
(`macos-extensions`) runs `TestIOSAdapterCompilesAgainstSDK` (typechecking
`GofastrBlockEditor.swift` and `IOSBlockEditorBridge` wiring against the iOS
Simulator SDK and `render/ios`) and `TestIOSFoundationMarkdownAndDecode`
(running Swift Foundation decode, Markdown codec, and mock-bridge
`GofastrBlockEditorSaveCoordinator` save/error/duplicate-guard/fence/cancel
tests). `cmd/gofastr-native` tests (`TestIOSBlockEditorExtensionPackaging`)
verify `IOSBlockEditorBinding` discovery and `NativeApp.swift.tmpl` bridge
generation, and `TestAndroidAdapterCompilesAgainstSDK` compiles
`BlockEditorCore.java`, `BlockEditorMedia.java` and `GofastrBlockEditor.java` with
`javac --release 11 -Xlint:all -Werror` against the Android SDK and
`render/android` API 2 seams when `android.jar` is present. Live iOS Simulator,
Android emulator, physical device, keyboard/IME composition, VoiceOver, and
TalkBack runs are **NOT RUN**.

Android, UIKit, and WebView match each automatic RTC join to the originating
foreground request. A later unrelated action cannot authorize a delayed join.
See [joining a call](../rtc.md#joining-without-a-second-tap).

Compiled WebRTC voice/video call and multi-party huddle stage (`extension/rtc`,
`gofastr.rtc/v1`) provides a generic call stage component across UIKit, native
Android, and mobile WebView speaking GoFastr's `battery/rtc` `/rtc/signal`
WebSocket wire protocol (`snapshot`, `roster`, `join`, `leave`, `signal`
`offer`/`answer`/`ice`, `status`, `iceServers`). Go provides `Session`,
`Participant`, `BuildSignalWSURL`, `Validate`, `Block`, `RegisterSignaling`,
`Connect`, `Send`, `Poll`, `Close`, and `WebViewHandler` (`/_rtc/signal`),
backed by a standard-library RFC 6455 WebSocket client (`internal/wsclient`) with zero
external dependencies. Component payloads and WebSocket URLs carry zero bearer
tokens or credential query parameters; `RegisterSignaling` refuses cleartext
`ws://` whenever an `AuthToken` is set and sends `Authorization: Bearer` in the
upgrade header from Go process memory behind an opaque `rtc-<hex>` token
(`rtcbind` on native iOS/Android via `IOSRTCBinding` / `rtcbind.Rtcbind`, and
same-origin `POST /_rtc/signal` on WebView). All three adapters require an
explicit user **Answer** / **Answer Video** / **Join Call** / **Join Huddle**
action before calling `getUserMedia` or connecting signaling, enforce bounded
queues/messages/peers/retries (resetting retries only after receiving a valid
server message and stopping immediately on terminal close codes `1000`, `4003`,
`4401`, `4403`, `4404`, `4409`, `4410`), and expose platform accessibility
labels, live status/notice announcements, and `accessibilityViewIsModal = true`
on UIKit's full-screen overlay. Both native adapters isolate their hidden WebRTC
engine WebView on the opaque `https://rtc.gofastr.local/` origin (never
`serverUrl`), preserve pre-load mute taps into engine `CFG`, and release all
media tracks, peer connections, signaling, and audio routing on suspend/background
and `dispose`. WebView omits the Speaker/Earpiece control because browser
WebViews do not expose native audio route switching. Desktop GPU
(`render/desktop`), AppKit (`render/macos`), Linux GTK (`render/linux`), Win32
(`render/windows`), `nativeframe`, and the TUI (`render/tui` and the `tui`
module) do not render `gofastr.rtc/v1` and treat it as unsupported with no
silent fallback. See [WebRTC call and huddle stage](../rtc.md).

Verification of `extension/rtc`: Linux CI (`test-extensions`) runs Go unit and
race tests (`BuildSignalWSURL` scheme/host-hijack/fragment/credential-param
checks, `Block` and `Validate` bounds and destination allowlists,
`RegisterSignaling` / `wsclient` TLS `wss://` with `Authorization: Bearer` and
ping/pong/close/terminal-code/retry-cap tests against local test servers,
`WebViewHandler` 405/400/413/404/200 and relay flow, `extensionlint.Static`, and
`extensiontest.Check`), Node WebView adapter tests (`TestWebViewAdapterRuns`:
explicit Answer/Join gate, zero auto-capture on mount, same-origin `/_rtc/signal`
relay and `keepalive` close, direct credential-free `wsUrl` offer/answer/ICE,
late-stream and fallback `stopStream`, camera-off `old.stop()`, same-session
`ended` teardown, mute track enable, signal generation and `camOpSeq` fences,
peer cap, terminal close codes, bounded retries, destination check before
`open`, negative timestamp rejection, `audioEl.remove()`, `aria-live="polite"`,
and no Speaker button), embedded engine JS syntax checks
(`TestEmbeddedEngineJSSyntax`), and host JVM tests (`TestAndroidCoreOnJVM`:
`RTCCore` opaque-origin check, `RECORD_AUDIO`/`CAMERA` permission list,
explicit Join/Answer gate, `suspend()` releasing media and calling
`bridge.close(session)`, pre-load mute preserved, payload/URL/credential-param
validation, and mock `RTCCore.Bridge` signaling relay). macOS CI
(`macos-extensions`) runs `TestIOSAdapterCompilesAgainstSDK` (typechecking
`GofastrRTC.swift` and `IOSRTCBridge` wiring against the iOS Simulator SDK and
`render/ios`) and `TestIOSFoundationDecodeAndHelpers` (running Swift Foundation
decode, opaque-origin and `hasPurpose` permission gate checks,
`awaitingSystemPermission` lifecycle, explicit Join/Answer gate, pre-load mute
in `CFG`, and mock `IOSRTCBridge` connect/send/poll/close tests).
`cmd/gofastr-native` tests (`TestIOSRTCExtensionPackaging`) verify
`IOSRTCBinding` discovery and `NativeApp.swift.tmpl` bridge generation, and
`TestAndroidAdapterCompilesAgainstSDK` compiles `RTCCore.java` and
`GofastrRTC.java` with `javac --release 11 -Xlint:all -Werror` against the
Android SDK, `rtcbind` stub, and `render/android` API 2 seams when
`android.jar` is present. Live iOS Simulator, Android emulator, physical device,
camera/microphone prompts, live WebRTC media, VoiceOver, and TalkBack runs are
**NOT RUN**.

`extension/rtc/voice` joins the same rooms from a Go program without a WebView,
with voice only. Go tests connect up to three participants through a real
`battery/rtc` server over real WebRTC connections and measure the tones each one
hears. They cover muting, leaving, a missing microphone, joining from a second
device, refused and finished rooms, and a dropped signaling connection.
`TestCallWithChrome` runs a call with Chrome in both join orders, checks sound in
both directions, and turns the browser's camera on twice; it is skipped where
Chrome is not installed. `TestSystemAudio` opens the real microphone and speaker
and runs only with `VOICE_DEVICE_TEST=1`. It passed on Windows 10. Device runs on
macOS and Linux, and calls with Safari, Firefox and the phone adapters, are
**NOT RUN**.

## v0.8.0

`ViewGestures.OnMultiTap` (`MultiTapAction`, `View.OnMultiTap`) dispatches
an action or local mutation on a simultaneous 2–4 finger tap (default 2) on
UIKit and native Android without adding delay to single-finger `OnTap`. It
fires on the last lift within 450 ms when no finger moved past the slop and
no hold fired. A second finger cancels any pending single-finger tap or hold
on the same node. It works beside `Draggable`, `Motion` and `OnScrub`: a
touch that has started a drag is never a multi-tap, and on Android a second
finger that lands before a drag or scrub starts makes the touch a multi-tap.
Beside `OnTap` or `OnHold`, enabled nodes expose a VoiceOver or TalkBack
custom action named `AccessibilityLabel`, or `<N>-finger tap`. A node with
only `OnMultiTap` has no custom action; default activation dispatches it.
Android ignores `Haptic` and plays its key-press feedback. WebView, desktop
GPU, and `nativeframe` ignore the field.

Verification of `OnMultiTap`: Go tests cover validation (including
`LocalMutation` keys and ops), patches and copies. Android JVM fixtures
drive the tap and hold, scrub, drag and wrapped-listener touch paths (finger
count, clamp, 450 ms window, slop, hold-fired, cooldown, click activation)
and the TalkBack actions, `hasPrimaryGesture` and local-mutation scoping.
The Motion wiring is checked by source contract only. UIKit runtime checks
in the macOS CI job drive `MobileMultiTapTracker` with plain identifiers,
points and times, and mount real views for the VoiceOver actions, default
activation, the style-patch multi-touch flag and its removal. The UIKit
`touchesBegan`/`touchesEnded` wiring around the tracker is checked by source
contract only, since the checks cannot create `UITouch` values. Live device,
simulator gesture, emulator, VoiceOver, and TalkBack runs are **NOT RUN**.

`DragSource.HoldDelayMs` and `DragSource.ExtractFromID` (`DragHoldDelay`,
`DragExtractFrom`) lift a drag after a still press and dim the named node
during it, on UIKit and native Android; see `docs/view-authoring.md`. Go
tests cover the 0 and 50–3000 ms bounds and the wire keys. The Android JVM
fixture runs the real timer, slop, clamp, extract and restore code: a quick
tap, 15 dp of movement, CANCEL, a rebind of the node's gestures and a
rebuild each cancel the pending lift, while 13 dp of movement, a second
finger and a rebind of another node do not; a timer from a cancelled press
cannot start the next press's drag; a CANCEL during the drag restores the
node; a drag that starts during the restore animation keeps the node's
resting values, and a second node extracted during it returns to its own.
`clearLayout` and the
gesture rebind are also checked by source contract. UIKit runtime checks in
the macOS CI job read the hold recognizer's press duration and allowed
movement, and begin, end and cancel a drag through the shared drag handler
to check the extracted node's alpha and transform. The checks cannot create
`UITouch` values, so the long press itself is not driven. Simulator,
emulator, device, VoiceOver, and TalkBack runs are **NOT RUN**.

## v0.7.0

Composable views (`view/v1` and `view-patch/v1`) add `ViewImage`,
`ViewTextInput`, `ViewSlider`, `ViewPicker`, `ViewGrid` (fixed and adaptive
`MinItemWidth`), `ViewOverlay` (`sheet`, `center`, `popover`, `fullscreen`),
`AspectRatio`, `WidthFraction`, `HeightFraction`, `ClipShape`, and patch ops
`set-image`, `set-value`, `set-slider`, `set-picker`, and `set-open` across
UIKit, native Android, WebView, and the desktop GPU renderer.
- The runtime drops the `value` a `Secure` `ViewTextInput` sends from action
  receipts and continuation receipts. A retry of the same request identity is
  matched against an HMAC of the whole submission, keyed per `Runtime`.
  Respond, file-result and service-result handlers do not receive the
  earlier action's secure `value`. While the view has a secure text input,
  the runtime also drops `value` from those continuation commands and from
  checkpoints; a continuation of an ordinary input's action still gets that
  input's `value` from its receipt. A view screen has no `Form`, so no draft
  holds a view input's value. A secure `Value` that the app echoes back into
  the tree stays in the retained screen, as every other node field does.
- A secure text input is a password field on every renderer: `type=password`
  on WebView, from the Go markup, the script builder and a `set-value`
  patch; `TYPE_TEXT_VARIATION_PASSWORD` or `TYPE_NUMBER_VARIATION_PASSWORD`
  with `IME_FLAG_NO_PERSONALIZED_LEARNING` on Android; `isSecureTextEntry`
  on UIKit. The WebView Node suite and the Android JVM fixture
  (`TestAndroidViewSecureInputUsesPasswordTypes`) check this.
- Every renderer fits typed and pasted text-input text by the same rules
  (`uitext.FitInput`). A line break becomes `\n` in a multiline field and a
  space in a single-line field. A tab stays only in a multiline field. Other
  control characters and lone surrogates are dropped. The text stops at
  `MaxLength` runes and at `nativeui.MaxTextInputBytes` (8192) UTF-8 bytes.
  WebView enforces `MaxLength` in script from `data-gfw-max-length`, not the
  `maxlength` attribute, which counts UTF-16 units.
  `nativeui/testdata/text_input_fit.json` holds the shared cases.
  `TestTextInputFitContract` checks them against Go and checks each
  renderer's byte cap. The desktop, WebView and Android tests run the same
  cases.
- UIKit `view/v1` images refuse a `data:` source over 512 KiB. A download
  stops once it passes 8 MiB, by its `Content-Length` or as it streams in.
  An image whose header reports a side over 16,384 px or more than
  4096 × 4096 pixels is refused before decoding. Other images decode through
  ImageIO to at most 4096 px a side. Image requests use an ephemeral session
  with no cookies, stored credentials or URL cache, follow only HTTPS
  redirects, and the decoded-image cache has a 128 MiB cost limit. For formats
  other than JPEG, ImageIO may decode the full source before scaling it.
- Android `view/v1` images stop reading at 8 MiB and decode with
  `inSampleSize` so no side passes 4096 px; the desktop refuses a `data:`
  image whose decoded payload is over 512 KiB (base64 text up to about
  683 KiB) and a header side over 4096 px before decoding.
  `TestAndroidViewImageDecodeIsBounded` (JVM, with a stand-in for
  `BitmapFactory`) and `TestViewImageDecodeIsBounded` check these bounds.
- `TestUIKitViewPrimitivePatchRoundTrip` and `TestUIKitViewPrimitiveControls`
  run in the macOS UIKit CI job. Hardware device acceptance, IME composition and
  screen-reader walkthroughs are **NOT RUN**.

Known open limitations of these primitives:
- Android's HTTPS `Content-Length` refusal, the `BitmapFactory` decode
  itself, and every image bound on a device are **NOT RUN**: the JVM test
  replaces the Android framework.
- A secure `Value` that the app puts in the tree is written to the WebView
  input's `value` attribute, where attribute-selector CSS or DOM
  serialization can read it. Apps should not echo a secure value back.
- When Android's text filter trims an insertion at a limit, it returns plain
  text and drops composing spans; some keyboards may duplicate text there.
- Length caps count runes and can split a grapheme cluster, on every
  renderer, as Go does.
- Untested guards: the Android kept-bytes subtraction when a selection is
  replaced near the 8192-byte cap (the field trims more than it must), and
  the WebView `compositionend` `disabled` check.

Go screens can also be authored with copy-on-write fluent modifiers and
contrast-checked `DesignTokens` (`DarkTokens`, `LightTokens`) in
`nativeui/view_builder.go`; see [view authoring](../view-authoring.md).

UIKit, native Android, WebView, and the desktop GPU renderer support
client-side `LocalState`, `LocalMutation`, and `ViewBindings` (optimistic
toggles, counters, template text, visibility, active styles, and overlays on
the UI thread) plus chained `ViewAnimation.Sequence` steps with `OnComplete`,
`OnCompleteAction`, `TriggerKey`, and Reduce Motion handling. Known open
limitations:
- Client-side `LocalState` is UI-only and never gates Go action authorization:
  Go authorizes actions inside a closed `OpenKey` overlay, nodes hidden by a
  `Visible` binding, and `OnCompleteAction` on a `Disabled` node. App code
  must enforce authorization and state checks in Go action handlers.
- A local-state scope or a `preserve` value on a node without an `ID` is
  keyed by the node's position, so a sibling Go inserts or removes before it
  moves the value to another node. Give such nodes an `ID`. A sibling that a
  `Visible` binding hides keeps its position and moves nothing.
- The WebView, in every `view/v1` tree, and native Android and UIKit, in
  trees with local state or a sequence, match an unkeyed node to its element
  or view by its index among its unkeyed siblings in Go's tree, hidden ones
  counted. Keyed siblings are not counted, so a keyed sibling Go inserts or
  removes, such as an error message above a text input, leaves the input
  its element, focus and unsent text. A control that hides itself loses its
  element; the next unkeyed sibling keeps its own, so it never inherits the
  hidden control's focus or rebinds its handlers. Elements or views built
  before these keys existed (a server-rendered WebView DOM, or an Android
  or UIKit plain tree before its first local one) are adopted by index. In Android and
  UIKit plain trees, unkeyed views still match by index: Android among
  unkeyed children, UIKit among all children, so on UIKit a keyed sibling
  Go inserts or removes before an unkeyed text input rebuilds it. The
  desktop renderer keys unkeyed items by their index among all siblings,
  so there a keyed sibling Go inserts or removes shifts the keys, and the
  focus, of the unkeyed items after it. Give a text input an `ID` to keep
  it in these cases.
- If a control that hides itself had keyboard focus, the WebView moves
  focus to the view
  container (`[data-gfw-view]`, given `tabindex="-1"`) and native Android to
  the open overlay that held it or else to the view's root, which is then
  focusable in touch mode. Neither has an action, so a second Enter or a
  held Enter's key repeat sends nothing until focus moves to another
  control. UIKit and the desktop renderer
  remove the control and leave focus to the platform (desktop clears its
  focus key); screen-reader focus on every renderer is left to the platform.
- Verification covers Go validation/store/patch tests, WebView DOM tests,
  Android JVM fixtures of `LocalStore`, `SeqRunner`, the value controls,
  `reconcileChildList` and the focus hand-off, and desktop GPU tests.
  WebView DOM tests and a desktop test press a focused control that hides
  itself twice and check that nothing reaches Go for the sibling. WebView
  DOM tests, an Android JVM fixture and the UIKit Catalyst check remove and
  insert a keyed sibling before an unkeyed text input with typed text and
  check that it keeps its element or view and text (and, in the WebView and
  the Android fixture, focus); a WebView test checks that the first patch on
  a server-rendered DOM keeps a focused input. Every
  renderer also reads a control's action and values before its
  `LocalMutation` re-renders the tree. `TestUIKitViewLocalStateAndSequences`
  (including an unkeyed button that hides itself) and
  `TestUIKitViewPrimitiveControls` run in the macOS UIKit CI job.
  The WebView focus tests use the repository's fake DOM, not a browser.
  Live simulator/emulator animation, real key repeat, Reduce Motion on
  devices, TalkBack and VoiceOver acceptance are **NOT RUN**.

Compiled Android extensions can include Kotlin sources, and
`gofastr-native extension gen --lang kotlin` generates Kotlin types from Go
schemas. Swift and Kotlin adapters can use typed helpers, and Go apps can
receive registered extension events through `AppEvents.SubscribeExtension`.
See the [extension API](../extension-api.md).

UIKit, native Android, WebView and the desktop GPU renderer report window
size and orientation through `viewport/v1` after negotiation. Go screens
receive the viewport in `Request.Viewport`. A settled resize refreshes a
composable view while retaining the screen instance. Verification covers
Go runtime and desktop tests, WebView DOM tests and an Android JVM fixture.
The UIKit viewport contract test uses Mac Catalyst. Rotation,
split-screen and foldable posture on simulators, emulators and devices,
live desktop window resizing, and screen-reader checks are **NOT RUN**.

Composable views (`view/v1`) also add `ViewGestures.OnScrub` (`ScrubAction`)
for press-and-hold vertical value scrubbing with optional `MinValue`/`MaxValue`
clamping (bounded to ±1,000,000,000), optional horizontal `CenterFraction`
band, and deadzone `TapHoldAction` fallback. Renderer coverage:
- **UIKit (`render/ios/GofastrViewTree.swift`)**: press-and-hold gauge track,
  live delta readout, haptic ticks, disabled/dispose cancellation, and VoiceOver
  `±Step`, `±FastStep`, and exact-entry custom actions.
- **Native Android (`render/android/ViewTree.java`)**: UI-thread scrub loop with
  floating vertical gauge overlay (`ScrubGaugeOverlay` hosted on a roomy
  ancestor for compact controls), live value/delta/speed readout, `InstantDrag`
  immediate touch-drag scrub that preserves quick `OnTap`, haptic ticks,
  `cancelScrub`/`cancelAllScrubs` teardown, and TalkBack `±Step` / `±FastStep` /
  `Set exact` actions.
- **WebView (`render/webview/view.go`, `render/webview/webview.js`)**: pointer
  press-and-hold gauge mounted on `document.body`, live readout, disconnect and
  disabled cleanup, and keyboard-reachable actions-bar buttons.
- **Desktop GPU (`render/desktop`) and `nativeframe`**: `OnScrub` is ignored.
- **Verification**: Go validation/patch/builder tests (`nativeui`), UIKit
  iOS Simulator SDK typecheck and source-contract tests (`render/ios`), Android
  SDK compile (`javac` against `android-35`) plus JVM touch and TalkBack action
  fixtures (`cmd/gofastr-native`), and WebView Go + Node DOM tests
  (`render/webview`). Hardware device, simulator, emulator, VoiceOver, and
  TalkBack runs for `OnScrub` are **NOT RUN**.

UIKit and native Android also implement three optional `view/v1` gesture fields.

- `ViewGestures.OnSwipe` dispatches a directional swipe with one to four
  fingers (rotation-aware on Android) and exposes a VoiceOver or TalkBack custom
  action on enabled nodes. It can dispatch a Go action, apply a local mutation,
  or do both.
- `ScrubAction.InstantDrag` starts a scrub on touch-drag and preserves a quick
  tap. For compact controls the floating gauge appears on a roomier ancestor.
- `DragSource.TapMultiply` increases the drop count on additional finger
  touchdowns and displays it on the drag preview. Draggable nodes with `OnTap`
  preserve quick taps below drag slop. UIKit and native Android view-tree
  buttons suppress activation during a drag or scrub and for 240 ms after a
  drag, scrub, or swipe.

WebView, desktop GPU, and `nativeframe` ignore the three fields. A swipe-only
action needs a separate supported control for access on those renderers. WebView
keeps press-and-hold scrubbing when `InstantDrag` is set. Where drag is
supported, extra finger taps leave the ordinary drop count unchanged. Other
supported count gestures, such as swirl, retain their behavior.

Verification includes Go validation and patch tests, UIKit source contracts and
a Mac Catalyst fixture, plus Android SDK `javac` compilation and JVM gesture
and TalkBack fixtures (`cmd/gofastr-native`). Simulator, emulator, device,
VoiceOver, and TalkBack runs for these gestures are **NOT RUN**.

`ViewGestures.OnDraw` (`DrawAction`, `View.OnDraw`) collects freehand
strokes on UIKit and native Android and sends normalized points and a
bounding-box center to the registered action after the commit delay.
`DrawAction.MinTouches` accepts 0–5. With 0 or 1, simultaneous fingers
draw separate strokes. Values of 2–5 preserve single-finger input for the
content and track a single multi-finger centroid stroke per gesture.
WebView, desktop GPU, and `nativeframe` ignore the gesture. UIKit and Android
provide no screen-reader action for it, so applications need a separate
accessible control for any operation that would otherwise require drawing.

Go tests cover action validation and view-patch round-trips. The Android
JVM fixture covers mounting, stroke limits, dispatch, and cancellation, and
the renderer compiles against Android SDK 35.
The macOS CI job runs a Mac Catalyst fixture for stroke commits and overlay
lifecycle. Interactive simulator, Android emulator, physical-device,
VoiceOver, and TalkBack runs for drawing are **NOT RUN**.

UIKit and native Android scroll nodes and overlay panels hand drags from
controls such as buttons, switches, text fields, and pickers to the scroll
view while preserving slider tracking and yielding when a touch hits an
interactive drawing surface (respecting `MinTouches` on Android). On Android,
scroll views also abort any active fling before yielding to a slider or
drawing surface or shrinking back to fit. On both platforms, the outer
overlay scroll view enables scrolling only while its content overflows the
panel and resets its scroll offset when shrinking back to fit; on Android,
nested vertical scroll views inside an overflowing overlay also yield to the
outer scroll view at their scroll boundaries. Android behavior is covered by
a JVM fixture, Android SDK compilation, and a 13/13 `scripts/android_smoke.py
--services` pass on an isolated Android 15 emulator; interactive emulator
runs specifically exercising `view/v1` drawing/slider/nested-scroll gestures,
physical-device runs, and TalkBack runs are **NOT RUN**.

## v0.6.0 renderer coverage

These are implementation boundaries, not hardware acceptance results. See
[verification](#what-has-been-verified), [remaining checks](#not-verified-yet)
and the [implementation log](agent-notes.md).

The v0.6.0 release notes credit iOS Simulator, Android emulator and Chromium
preview runs of these features. No such run is recorded: they are **NOT RUN**.
What ran was Go tests, WebView Node tests, and UIKit compilation for the iOS
Simulator SDK. The CI log does not show whether the Android `view/v1` JVM
fixtures ran or skipped. The CHANGELOG's "Corrections to v0.6.0
notes" lists each claim and the v0.6.0 issues fixed since.

| Renderer | Added in v0.6.0 |
|---|---|
| UIKit, native Android, and WebView | Composable Go view trees (`view/v1`, up to 1024 nodes, `ViewVector`, `ViewSlot`, animations, press/scroll/shadow parity), keyed in-place reconciliation, `view-patch/v1` incremental refreshes, UI-thread `ViewMotion` bindings and spring snap points, long-lived action receipt reclamation past 64 actions, `gofastr.canvas/v1`, `gofastr.haptics/v1`, and `gofastr.qr/v1`. |
| UIKit and native Android | Bounded serial queuing (128 entries) of `view/v1` actions during settlement. Queued actions are not de-duplicated: a second tap on a control that stays on screen queues the action again. |
| UIKit | Live watch for `view/v1` screens, safe-area layout, content-sized scroll regions, directional tap guards, simultaneous holds, drag banners/snapshots, `MultiTouch` content pass-through, iOS Bonjour adapter for `gofastr.nearby/v1`, and CLI/extension Info.plist merging (`--ios-bonjour-services`, `--ios-local-network-usage`). |
| CLI (`cmd/gofastr-native`) | `gofastr-native extension gen` (Swift and Java codegen from Go schemas, with `--check`). |

### v0.5.0 renderer coverage

- iOS UIKit, native Android, macOS AppKit, Win32, Windows GPU, Linux GTK 4
  and WebView support numeric and secure fields, sliders, progress, rich text,
  sortable tables, sectioned lists, grids and list reordering.
- The [terminal renderer](#terminal-nativeui-renderer-rendertui) supports the
  same set except grids. It is separate from the standalone
  terminal library. The Windows-specific GPU controls are not part of the
  common macOS and Linux GPU profile.
- UIKit, native Android, WebView, Win32, GTK 4, GPU and TUI advertise
  `live/v1`. AppKit does not. Check the negotiated operations for services
  such as [file import](../files-services.md#import-multiple-files); a
  renderer name alone does not guarantee a picker or provider.

| Renderer | Added in v0.5.0 |
|---|---|
| UIKit and native Android | [Speech policies and provider status](../speech.md#processing-policy), an [independent chart component](#independent-native-chart), [mixed photo and video picking](../media-library.md#core-photosv1-pick-media-android-and-ios-uikit) (`photos/v1` `pick-media`), foreground audio route selection (`audio/v1` `select-route`), and [typed clipboard file transfers](device-services.md#reading-and-copying-clipboard-files). |
| UIKit | Opt-in [camera controls](../camera-controls.md), [read-only HealthKit](../health.md), [in-process transfers](../resumable-transfers.md), [Apple Pay](../wallet-payments.md), [PhotoKit and system picker access](../media-library.md), [WatchConnectivity](../watch-companion.md), [CarPlay templates](../car-templates.md), opt-in [passkeys](../passkeys.md), [persistent document bookmarks](../files-services.md), [bounded folder import](#ios-uikit-bounded-folder-import) (`files/v1` `folder-import`), and [notification actions, inline replies, badge counts, and rich image attachments](#ios-uikit-notification-actions-inline-replies-badge-counts-and-attachments). |
| iOS WKWebView | [Origin and navigation checks](../webview-hosting.md#ios-simulator-verification) for calls to Go. |
| Native Android | [Folder import](#android-folder-import) with a system tree picker, [inline replies, per-notification badge counts, and rich image attachments](#android-local-reminder-actions), [streamed outgoing file shares](#android-streamed-outgoing-file-shares) (`sharing/v1` `stream-files`, up to 64 MiB combined), opt-in [video Picture-in-Picture](../video.md), foreground [NFC NDEF writes](../nfc.md), opt-in [step counter](../motion.md), and opt-in [background location](../location.md). |
| Linux GTK 4 | [Attachment cards and previews](#gtk-attachment-cards-and-previews), [single-file drops](#gtk-file-drops) and [secondary windows](#gtk-secondary-windows). |
| macOS and Linux GPU | [Screen shortcuts](desktop-renderers.md#keyboard-shortcuts-for-screen-actions). [Linux GPU](#linux-gpu-window) also imports folders with portal FileChooser version 3 or later. |
| Win32 and Windows GPU | [Clipboard files](device-services.md#reading-and-copying-clipboard-files) in batches of up to four documents and 1 MiB total, [persistent document bookmarks](#windows-persistent-document-bookmarks), [streamed outgoing file shares](#windows-streamed-outgoing-file-shares) (`sharing/v1` `stream-files`, up to 64 MiB combined), Windows OS media transport controls (`media-controls/v1`), and Windows GPU independent secondary windows. |
| macOS AppKit | [Typed clipboard file transfers](device-services.md#reading-and-copying-clipboard-files), [persistent document bookmarks](#macos-appkit-persistent-document-bookmarks) (`files/v1` `bookmarks`), and bounded folder import (`files/v1` `folder-import`) with `O_NOFOLLOW` descriptor streaming and rollback on teardown. |

On Windows, private file writes retry sharing violations during atomic
replacement. Tests hold a file open and check recovery after release,
cancellation and preservation of the original file under a persistent lock.

The CLI can [rebuild on one Android phone](../developer-workflow.md#develop-on-an-android-phone)
or [share a single build on the local network](../running-on-devices.md#share-builds-on-your-local-network).
It can also [preview an app in a browser](../developer-workflow.md#preview-in-a-browser)
on 127.0.0.1, rebuilding and reloading after each change. The preview draws
screens with the WebView renderer, so it does not stand in for a UIKit or
Android check. Mobile and macOS builds [reuse cached gomobile and gobind
binaries](../developer-workflow.md#build-caching) and rewrite only host
sources whose content changed.

## Composable views, reusable native primitives, and extension codegen

- **Composable Go views (`view/v1`)**: `nativeui` (`nativeui/view.go`), iOS
  UIKit (`render/ios/GofastrViewTree.swift`, `render/ios/GofastrNative.swift`),
  native Android (`render/android/ViewTree.java`, `render/android/GofastrActivity.java`),
  and WebView (`render/webview/view.go`) support Go-authored composable layout
  stacks (`vstack`, `hstack`, `zstack`, `scroll`, `box`, `spacer`), visual
  styling tokens (solid/linear/radial gradients, blur, borders, shadows,
  padding, flex sizing, rotation/scale transforms, typography), compiled
  component slots (`ViewSlot`), `OffsetX`/`OffsetY`, and ZStack edge and corner
  alignment. The tree limit is 1024 nodes. `ViewVector` uses a 24×24 viewBox
  and accepts absolute SVG `M`, `L`, `Q`, `C`, and `Z` with decimal
  coordinates between −1024 and 1024. Vector-only tap, hold, and drag nodes
  require an `AccessibilityLabel`.

  | Feature | UIKit | Android | WebView |
  | --- | --- | --- | --- |
  | Node animations | `spring`, `ease-out`, `fade-out`, `pulse`, `spin`, `flip-y`; keyed one-shot animations do not replay while mounted | Same | Same |
  | `DelayMs` for `ease-out` and `fade-out` | Applied. With Reduce Motion, `fade-out` hides the view after the delay without a transition. | Applied. With system animations disabled, `fade-out` hides the view after the delay without a transition. | Applied. With reduced motion, `fade-out` hides the view after the delay without a transition. |
  | `GuardInset`, `GuardInsets`, tap, hold, and drag and drop | Touch | Touch | Pointer |
  | Concurrent holds on separate touches | Supported | Single active hold | Single active hold |
  | `FlashHex` press wash | Supported | Supported | Supported |
  | `ExcludeTargetID` | Supported | Supported | Supported |
  | Disabled drop targets | Skipped by accessibility actions | Skipped by touch and TalkBack | Skipped by pointer and keyboard |
  | Drop target highlight | Supported | Overlay tint from `PreviewTintHex` or `HighlightTintHex` | Outline in the same tint |
  | `DropBanner`, `RemoveBanner` | Supported | Ignored (shows target `DropZone.Banner` and floating drag puck) | Ignored |
  | `SafeArea`, scroll shrink-to-content up to `MaxHeight` | Supported | `SafeArea` ignored; scroll supports `MaxHeight`/`MaxWidth` | Ignored |
  | `ShowsIndicator` | Supported | Supported | Browser scrollbar behavior |
  | Nested scroll offsets | Preserved in place on retained scroll views; restored when replaced | Preserved in place on retained scroll views; restored when replaced | Preserved in place on reconciled DOM; restored on full replacement |
  | `TextStyle.Shadow` | Supports radius, offsets, color, and opacity | Supports radius, offsets, color, and opacity | Supports radius, offsets, color, and opacity |
  | Keyed in-place reconciliation & `view-patch/v1` (`refresh-view`) | Supported (reuses keyed views/slots; falls back to full screen) | Supported (reuses keyed views/slots; falls back to full screen) | Supported (reuses keyed DOM/slots; falls back to full refresh) |
  | `ViewMotion` (pan/press, bounds, rubber-band, snap points, cross-node bindings) | UIKit main-thread pan/press + spring settle | Android UI-thread `VelocityTracker` pan/press + spring settle | Pointer pan/press + rAF spring settle |
  | `ViewGestures.OnScrub` (press-and-hold vertical scrub gauge) | Floating gauge + live readout + haptics + VoiceOver `±Step` / `±FastStep` / exact actions | Floating gauge + live readout + haptics + TalkBack `±Step` / `±FastStep` / exact actions | Floating `document.body` gauge + live readout + keyboard actions-bar `±Step` / `±FastStep` / exact buttons |
  | `ViewGestures.OnSwipe` | Directional swipe with one to four fingers and a VoiceOver custom action | Directional swipe with one to four fingers and a TalkBack custom action | Ignored |
  | `ScrubAction.InstantDrag` | Immediate touch-drag scrub | Immediate touch-drag scrub | Press-and-hold scrub |
  | `DragSource.TapMultiply` | Extra finger touchdowns increase the drop count | Extra finger touchdowns increase the drop count | Ignored |
  | `DragSource.HoldDelayMs` / `ExtractFromID` | Press-and-hold drag lift (50–3000 ms; 14 pt of movement first cancels it); the extracted node dims, shrinks and moves toward the finger, its image lifts into a circular preview, and its own opacity and transform return when the drag ends; skipped with `SnapshotSource` | Press-and-hold drag lift (50–3000 ms; 14 dp of movement first cancels it); the extracted node dims and shrinks in place, without an image preview, and returns to its resting opacity and scale; a pending lift is cancelled when the node's gestures are rebound or the layout is rebuilt | `HoldDelayMs`: a still touch lifts the node and a mouse drags after 6 px; `ExtractFromID` ignored |
  | `DropZone.Positions` (a place among items, insertion line, early placement) | Supported | Supported | Supported |
  | `DragSource.EdgeScroll` | Supported | Supported | Supported |
  | Move, Drop before and Drop after without dragging | VoiceOver actions | TalkBack actions | Actions bar |
  | `Screen.ScrollTo`, reading place kept on refresh, `Screen.LoadEarlier` | Supported | Supported | Supported |
  | `ViewGestures.OnDraw` | Freehand multi-stroke drawing | Freehand multi-stroke drawing | Ignored |
  | `ViewGestures.OnMultiTap` | Simultaneous 2–4 finger tap; a VoiceOver custom action beside `OnTap`/`OnHold`, default activation alone | Simultaneous 2–4 finger tap; a TalkBack custom action beside `OnTap`/`OnHold`, default activation alone | Ignored |

  UIKit and native Android also implement `ScreenTheme`, full-bleed screens, and responsive
  `"center"` overlay max-width caps (620pt/dp in wide/regular layouts, 420pt/dp in compact).
  UIKit also implements live watch on view-only screens. A view read dropped because the screen
  disappeared or the app was suspended is read again when the screen returns, and the watch then
  resumes (`TestUIKitViewRefreshSurvivesDisappear` pins this in the Swift source; a run against a live
  app is **NOT RUN**). UIKit also implements
  bounded `UIFontMetrics` Dynamic Type scaling (`size >= 36 ? size * 1.15 : min(size * 1.45, 40)`) in
  `applyTypography`. Each
  renderer also offers drag and drop and snap points as accessibility actions (VoiceOver and TalkBack
  custom actions, WebView buttons), described below. Renderers acknowledge the mounted
  view revision on refresh. A missing or stale revision triggers a full snapshot instead of an incremental
  patch. A WebView snap action stays tied to the screen that started the gesture. Verification for `view-patch/v1`,
  keyed in-place reconciliation, and `ViewMotion` covers Go unit/runtime tests (`nativeui`), Swift Foundation
  patch round-trips and malformed-patch refusals (`render/ios`, in the macOS UIKit CI job) and iOS Simulator SDK
  typechecking, Android SDK compilation (`javac` against `android-35`) and JVM unit tests for patches,
  malformed-patch refusals and motion math (`cmd/gofastr-native`, `render/android`), and Node DOM + Go tests
  (`render/webview`) for patches, malformed patches, in-flight reply fences, `ViewMotion` bounds and the
  snap fence on a release after the screen changed.
  Interactive simulator, emulator, physical-device 120Hz motion, iPad/Dynamic Type visual checks, and
  VoiceOver/TalkBack runs are **NOT RUN**.

  UIKit VoiceOver behavior for `view/v1`:
  - A node with a tap, hold, drag source, or pan motion with snap points is one element when it has no
    nested controls. Its label is the explicit `AccessibilityLabel`, or else the visible text of its
    children, read when VoiceOver asks, so text updates stay current. A node that also contains buttons,
    switches, scroll views, or slots stays a container: a proxy element carries the node's own actions
    and static text, followed by each nested control, so nothing is hidden or read twice.
  - Tap and hold nodes have the button trait. A `Disabled` node has the not-enabled trait and sends no
    tap or hold from touch or VoiceOver; a `Checked` node has the selected trait. `view/v1` has no heading
    role, so no node gets the header trait.
  - Custom actions: **Hold** when a node has both tap and hold; **Drop on** *target* for each enabled drop
    target, plus **Remove from** *target* when the source allows two-finger removal (`ExcludeTargetID` and
    disabled targets are skipped); **Move to** *snap point* for each snap point. These send the same
    action values as the finger path, with a count of 1 or −1.
  - The press flash, drop highlight, drop banner, drag puck, drag snapshot, and unlabeled vectors are
    hidden from VoiceOver. A labeled vector is an image. A styled button or text passes its label to the
    control itself.
  - Reduce Motion: snap and press springs settle at once, drag puck bounces are skipped, and `spin`,
    `flip-y`, and `pulse` stop or resume when the setting changes while mounted. The press flash and the
    drop highlight remain short opacity fades.

  Verification: `TestUIKitViewAccessibilityContracts` mounts a tree in UIKit on Mac Catalyst and checks
  elements, labels, traits, custom actions, the values they send, and Reduce Motion changes.
  `TestUIKitViewAccessibilitySourceContracts` pins the decoration and Reduce Motion rules. VoiceOver runs
  on a simulator or device are **NOT RUN**.

  Android TalkBack, Switch Access, and keyboard behavior for `view/v1` (`render/android/ViewTree.java`):
  - A switch takes its `AccessibilityLabel`, or else its visible label, as the `Switch` content
    description. The label text is hidden from TalkBack, so the name and the on or off state are read
    once.
  - Tap and hold nodes report the `Button` class. A labeled vector reports `ImageView`; an unlabeled
    vector, a divider, and a spacer are not important for accessibility. The press flash and the drop
    highlight are view overlays, which TalkBack never reads. An explicit label replaces the text TalkBack
    reads, and removing it in a patch restores the text. `AccessibilityHint` becomes the hint text on
    API 26 and later; API 24 and 25 read no hint.
  - A `Disabled` node with a gesture is a disabled view: it keeps its touches, so a tappable parent does
    not act on them, and it sends no tap, hold, drag, or snap from touch, keys, TalkBack, or Switch
    Access. A `Checked` node is reported as selected.
  - Nodes with nested buttons, switches, slots, or scroll views never hide their descendants, so each
    nested control stays its own TalkBack and keyboard stop. Drag sources and pan motions with snap
    points are focusable even without a tap.
  - Actions: a node with both tap and hold relabels the long-click action **Hold**; a hold-only node sends
    its hold on click. Drag sources get **Drop on** *target* for each enabled drop target other than
    itself and its `ExcludeTargetID`, plus **Remove from** *target* when `MultiTouchRemove` is set. Names
    come from the target's `Banner`, then its `AccessibilityLabel`, then its ID with `_` and `-` read as
    spaces. These send `dragPayload`, `dropTarget`, `count` (1 or −1), and `remove` through the same code
    as a finger drop. Pan motions get **Move to** *snap point*, which moves at once and sends `OnSnap`
    with the finger path's `snapId`, `x`, and `y`.
  - Reduce Motion: with the animator duration scale at 0, `spin`, `flip-y`, and `pulse` do not start,
    a `fade-out` node hides after its delay without a transition, and snap settles are instant. On
    API 33 and later, a change to the scale stops or restarts the repeating animations of the mounted
    tree.

  WebView screen-reader and keyboard behavior for `view/v1` (`render/webview/view.go`,
  `render/webview/webview.js`):
  - A tap or hold node with no nested controls and no other actions is one `role="button"` with
    `tabindex="0"`, `aria-pressed="true"` when `Checked`, and `aria-description` from
    `AccessibilityHint`. A node that holds buttons, switches, slots, scroll regions, or other gestured
    nodes, or that offers hold beside tap, a drag source, or snap points, is a `role="group"` host
    instead, so no control nests inside a `role="button"`. The runtime gives each host an actions bar of
    real buttons as its first child. The bar is visually hidden until it holds focus. Its buttons are
    the node's own action (named by its label or its visible text), **Hold**, **Drop on**, **Remove
    from**, and **Move to**, with the same skipping rules, names, and values as Android; a drop target with no
    banner, label, or ID is named by its visible text. Nested controls
    keep their own Tab stops after the bar. Keyed updates keep the bar and a focused button in place.
  - A switch is an `<input type="checkbox" role="switch">` named by its `AccessibilityLabel` or visible
    label; the visible text is `aria-hidden`. An unlabeled vector, divider, and spacer are
    `aria-hidden`; a labeled vector is `role="img"`. The press wash is `aria-hidden` and the drop
    highlight is CSS only.
  - A `Disabled` node with a gesture has `aria-disabled="true"` on its button or group and sends no tap,
    hold, drag, or snap from pointer, keyboard, or its actions bar; it keeps its pointer input, so an
    actionable parent does not act on it. A disabled drop target only drops out of drag and drop.
  - `prefers-reduced-motion: reduce` stops `spin`, `pulse`, `flip-y`, `ease-out`, and `spring`, hides a
    `fade-out` node after its delay without a transition, and makes `ViewMotion` snap settles instant.
    The press wash stays a short opacity fade.

  Verification: `TestAndroidViewTreeAccessibilityActions` runs the Android drop and snap actions on the
  JVM against Go-built JSON and checks titles, skipped targets, and every value they send;
  `TestAndroidViewTreeAccessibilitySourceContracts` pins the switch naming, disabled handling, roles,
  hint, focusability, and animator-scale listener; `TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`
  compiles the renderer against `android-35`. `TestWebViewViewAccessibilityMarkup` checks the Go markup,
  and Node DOM tests in `render/webview/view.test.cjs` check the JavaScript builder's ARIA output, actions
  bar labels and values, disabled blocking, `ExcludeTargetID`, focus retention across a keyed patch, and
  reduced-motion snaps. `TestAndroidViewTreeTapHoldUsesOnlyOneTouchPath` runs the Android reduced-motion
  `fade-out` on the JVM, and `TestWebViewReducedMotionFadeOutWaitsForDelay` (`internal/simtest`) samples
  a delayed `fade-out` in headless Chromium with and without reduced motion; it skips when no Chromium
  is installed. TalkBack, Switch Access, and hardware keyboard runs on an emulator or device, and
  VoiceOver, NVDA, Narrator, and Orca runs against WebView, are **NOT RUN**.
- **Composable views in the GPU desktop window (`view/v1`, `view-patch/v1`)**:
  `render/desktop` advertises both capabilities on Windows, macOS and Linux
  and draws a screen's view tree in one view host node (`render/desktop/view_*.go`),
  with the shared controller (`render/nativeframe/view.go`) refreshing it in place.

  | Feature | GPU desktop window |
  | --- | --- |
  | Layout | `vstack`, `hstack`, `zstack` (edge and corner alignment), `box`, `spacer`, `scroll` (vertical and horizontal, shrink to content up to `MaxHeight`), `grid` (fixed `Columns` and adaptive `MinItemWidth`), `overlay` (`sheet`, `center`, `popover`, `fullscreen`); `Spacing`, `Align`, `Justify` (including `equal` and `space-between`), padding, `Flex`, fixed, minimum and maximum sizes, `AspectRatio`, `WidthFraction`, `HeightFraction`, `ClipShape` |
  | Leaves | `text` (size, weight, color, alignment, `MaxLines`, `AdjustsToFit`, shadow), `button` (action, destination, icon), `badge`, `switch` (sends `checked`), `divider`, `vector` (24×24 `M`/`L`/`Q`/`C`/`Z`, fill or round-capped stroke), `slot`, `image`, `text-input`, `slider`, `picker` |
  | Slots | A slot naming a shared media component draws that component's cards in place; any other slot draws only its own style |
  | Styles | Solid, linear and radial gradient fills, border width, color, gradient and radius, drop shadow with blur, `Opacity`, `OffsetX`/`OffsetY`, `RotationDeg`, `Scale`, `ClipToBounds`, `ShowsIndicator`, `ScreenTheme` background, accent and appearance. `Blur` draws a translucent tint without blurring what is behind it. Opacity multiplies down the tree per node rather than as a group. |
  | Input | Mouse taps with `GuardInset`/`GuardInsets` and the `FlashHex` wash, holds with delay, repeat and `DragCancelPt`, drag and drop with hover highlight, preview, `ExcludeTargetID`, swirl counts and Alt for `MultiTouchRemove`, wheel scrolling, Tab, arrow keys, Enter and Space over the view's targets, and accessibility elements with invoke, toggle and focus actions |
  | `LocalState` | Client-side `LocalState`, `LocalMutation`, and `ViewBindings` (visibility, text templates, switch/picker/overlay bindings, active styles) updated on the window thread |
  | `ViewMotion` | `x`, `y`, `both` and `press` drivers on the window thread, bounds, rubber-banding, velocity-projected spring snapping with `OnSnap`, and cross-node bindings to opacity, scale, rotation and offsets |
  | Animations | `spring`, `ease-out`, `fade-out`, `pulse`, `spin`, `flip-y` with duration, delay, repeat count and auto-reverse, plus chained `ViewAnimation.Sequence` with `OnComplete`, `OnCompleteAction`, `TriggerKey`, and system Reduce Motion handling (`render/desktop/view_sequence.go`); the window draws every frame only while one runs |
  | `view-patch/v1` | After an action and on a live update of a view screen, `refresh-view` patches the tree in the same screen instance. Nodes of the same kind retain scroll offsets, motion positions and started animations when they keep their ID or, for unkeyed nodes, their position under the same parent. A kind change starts with fresh state. A stale revision takes the runtime's full snapshot in place; a refused refresh opens the screen again. |
  | Ignored | `SafeArea`, `MultiTouch`, haptics, `DropBanner`, `RemoveBanner`, `SnapshotSource`, `HoldDelayMs`, `ExtractFromID`, `Tabular`, `AccessibilityID`, system Reduce Motion for single-shot view animations and `ViewMotion` springs (`ViewAnimation.Sequence` honors Reduce Motion) |

  Drag and drop and `ViewMotion` gestures require a pointer. Controls with a
  tap or hold action also support keyboard and accessibility activation.

  Verification: Go tests for layout, patches, motion, input, rasterized fills,
  gradients, shadows and vectors, accessibility and the controller's
  `refresh-view` handling (`render/desktop`, `render/nativeframe`); an opt-in
  Windows DirectX fixture (`GOFASTR_DESKTOP_VIEW_TEST=1`) read a solid box, a
  gradient, a rotated box, a filled vector and text back from the frame and
  pressed a view button through the window's input path. macOS and Linux GPU
  runs, touch or pen input, interactive use and screen-reader acceptance are
  **NOT RUN**.
- **2D vector canvas (`extension/canvas`, `gofastr.canvas/v1`)**: declarative
  Go scenes with layers, shapes (`rect`, `roundrect`, `circle`, `ellipse`,
  `line`, `arc`, `polygon`, `polyline`, `path`, `text`), gradients, shadows,
  dashed strokes (`LineDash` accepts up to four dash/gap pairs), native frame-clock animations (`spin`,
  `flip-y`, `pulse`, `spring`, `stroke`, and text or opacity `cycle`),
  and accessible hit regions across UIKit, Android, and WebView. Canvas
  animations support delay and easing, with optional peak scale for rotation
  and optional idle rotation after a finite spin. Reduced motion displays the
  final cycle frame.

  Canvas accessibility: a scene with hit regions exposes its optional
  `AccessibilityLabel` as an image, then one button per hit region placed over
  the fitted region. UIKit uses `UIButton` elements wired to
  `.primaryActionTriggered` and `accessibilityActivate()`, reuses them across
  updates, keeps subviews in declaration z-order for overlapping touches, and
  orders `accessibilityElements` in visual reading order (top-to-bottom,
  leading-to-trailing) so VoiceOver and Full Keyboard Access Tab order agree;
  Android uses focusable, clickable views in declaration order reported as
  `android.widget.Button` for TalkBack, Switch Access, and keyboards; WebView
  uses native `<button>` elements in declaration order with `aria-label`, so
  Tab, Enter, and Space work. WebView keeps each region's button across updates,
  so keyboard focus survives the re-render a tap causes, and draws the focus
  ring inside the clipped stage. A scene without hit regions is one labeled
  image. Reduced motion: UIKit reads Reduce Motion and redraws when it changes;
  Android reads the system animator scale and, on API 33 and later, redraws
  when it changes; WebView follows `prefers-reduced-motion`.

  Verification: `TestCanvasUIKitAccessibility` mounts the UIKit adapter on Mac
  Catalyst and checks elements, traits, frames after resize, activation, and
  Reduce Motion changes. `TestWebViewAdapterRuns` checks region buttons,
  labels, focus retention across updates, and image semantics in a Node DOM
  mock. `TestCanvasAccessibilitySourceContracts` pins the Android node roles
  and animator-scale listener; the Android adapter compiles against
  `android-35`. VoiceOver, TalkBack, and browser screen-reader runs are
  **NOT RUN**.
- **Reusable platform extensions**:
  - `extension/haptics` (`gofastr.haptics/v1`): typed impact/selection/notification
    haptics on UIKit, Android, and WebView.
  - `extension/qr` (`gofastr.qr/v1`): deterministic Go-encoded QR matrices
    rendered crisply on UIKit, Android, and WebView.
  - `extension/nearby` (`gofastr.nearby/v1`): adds an iOS `NetServiceBrowser` /
    `NetService` adapter alongside the existing Android `NsdManager` adapter.
- **Extension manifests and typed codegen**:
  - `extension.IOS` supports optional `bonjourServices` and allowlisted
    `usageDescriptions` in `gofastr-native.extension.json`, merged into the
    generated iOS `Info.plist` by `cmd/gofastr-native` with explicit CLI flags
    taking precedence. Camera and microphone access require app-supplied
    purpose text. Builds report additions from extensions.
  - `extension/extgen` and `gofastr-native extension gen` generate Swift
    `Codable`/`Equatable` and Java JSON DTOs (plus optional adapter skeletons)
    directly from Go structs, with `--check` for CI drift detection.

The Go suites cover validation, renderer contracts, extension checks, and
repository checks. WebView JavaScript fixtures run with Node. Simulator SDK
typechecking and Android host compilation require Xcode or an Android SDK,
respectively. Physical-device haptics, LAN discovery, and VoiceOver and
TalkBack checks are NOT RUN.

## Android streamed outgoing file shares

Native Android (`render/android`, `render/android/streambind`, `nativeui`, and
`cmd/gofastr-native`) supports streamed outgoing file shares under `sharing/v1`
(`stream-files`), achieving parity with the shared Go contract used by Win32 and
Windows GPU. `GofastrActivity` advertises `text`, `files`, and `stream-files`
under `sharing/v1` when `StreamFiles.Bridge` (`streambind`) and the private
`TransferProvider` are available, and selectively strips only `stream-files`
during `hello` if an older Go runtime rejects it while preserving `text` and
`files`.

`render/android/streambind` exposes a bounded, one-shot, read-only Go stream
bridge (`OpenShare`, `ShareFileName`, `ShareFileMediaType`, `ShareFileSize`,
`ReadShareChunk`, `CheckShareActive`, `CloseShare`) keyed by the opaque
`ServiceID` (`sharebridge.Take`) without exposing raw OS paths or handle
pointers to Java. It streams each snapshot in `<= 32 KiB` chunks while enforcing
declared byte lengths, `files.MaxStreamBytes` (64 MiB combined), and live
source-handle revocation watchers (`filebridge.HandleOnRevoke`). Off the main
UI thread, `StreamShare.java` stages files into private read-only per-index
subdirectories under `TransferProvider` (`sh-<uuid>/<index>/<name>`) so
duplicate filenames never collide, re-checks source-handle revocation right
before launching `Intent.createChooser` (`Intent.ACTION_SEND` for 1 file,
`Intent.ACTION_SEND_MULTIPLE` for 2–4 files, `ClipData`,
`FLAG_GRANT_READ_URI_PERMISSION`, and a package-scoped, nonce-matched one-shot
`PendingIntent` callback registered with `RECEIVER_NOT_EXPORTED` on Android 13+
so choosing a target settles `completed` while dismissing settles `cancelled`,
without claiming recipient delivery), immediately removes the staging directory
and closes the Go bridge on any error, user/Back cancellation, `onPause` during
staging, owner loss, privacy lock, activity destroy, or source-handle
revocation, and sweeps expired/excess share staging directories safely after
handoff. Non-form same-query refreshes use `render-screen` in place so active
session snapshot handles survive post-import and post-dialog refreshes. See
[Streamed file sharing on Windows and Android](device-services.md#streamed-file-sharing-on-windows).

Go checks (`GOWORK=off`) cover `nativeui` `"android"` admission/refusal/forged-
and-revoked-handle rejection/file-drop and continuation refusal/privacy-lock/
close/disconnect revocation/non-form `render-screen` handle ownership
preservation, `render/android/streambind` multi-MiB (> 1 MiB)
chunked streaming, combined `MaxStreamBytes` enforcement, replay rejection, and
mid-copy/post-copy revocation cleanup, `cmd/gofastr-native` `inspect` profile
parity, cross-OS Linux/macOS compilation, and full Android SDK + `gobind`
generated-binding compilation (`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`).
Controlled JVM checks cover `StreamShare.java`, `TransferProvider.java`,
`GofastrActivity.refresh`, and `GofastrActivity.connect` across discovery, > 1 MiB
single-file and multi-file duplicate-filename isolation, chooser target
selection (`completed` on `RESULT_CANCELED` with target chosen before or during
main-thread drain) vs dismissal (`cancelled` with receiver/PendingIntent
cleanup), `TransferProvider` read-only enforcement, mid-stream and pre-chooser
source-handle revocation cleanup, `onPause`/cancel/owner-loss/dispose cleanup,
error/validation mapping, bounded cache sweeping, non-form in-place
`render-screen` refresh, and selective legacy `hello` downgrade. Live Android
share sheet presentation, recipient app URI handoff, and TalkBack checks are
**NOT RUN**.

## Windows streamed outgoing file shares

`device/sharing`, `nativeui`, `render/nativeframe`, `render/internal/winhost`,
Win32 (`render/windows`), and Windows GPU (`render/desktop`) support streamed
outgoing file shares under `sharing/v1` (`stream-files`). `sharing.Request`
adds bounded `StreamFiles []sharing.StreamFile` (`json:"streamFiles,omitempty"`)
built from live `*files.Handle` snapshots (`sharing.StreamFileFromHandle`), up
to `sharing.MaxFiles` (4) non-duplicate files and `files.MaxStreamBytes`
(64 MiB combined), rejecting mixed inline `Files` and `StreamFiles` as well as
arbitrary OS paths or remote URLs.

`nativeui` validates `sharing/v1` operations in `Negotiate` while preserving
legacy renderers, strips `stream-files` during `hello` on renderers other than
`android`, `win32`, and `gpu`, withholds streamed shares behind `actionService` and
`complete`, requires an explicit non-committing screen action, verifies every
requested handle belongs to the current session's active snapshot table before
admission, passes validated handles once in process through `internal/sharebridge`
without leaking OS paths or bytes onto JSON, enforces one-shot settlement with
replay rejection, and cancels/revokes active claims on privacy lock, close,
draft superseding, or disconnect. Non-Windows GPU (Linux and macOS) omits
`stream-files`. On Windows, `winhost.StreamFileSharer` streams snapshots off
the UI thread in 32 KiB chunks into hardened, pinned, fixed-drive staging
subdirectories (`gofastr-native-outgoing/share-<rand>/<index>/<name>`),
hands them to `IDataTransferManagerInterop` (`DataPackage.SetStorageItems`),
and removes staged files cleanly on completion (in tests), cancellation,
failure, revocation, privacy lock, or window teardown without leaking file
handles. See [Streamed file sharing on Windows](device-services.md#streamed-file-sharing-on-windows).

Go checks (`GOWORK=off`) cover `device/sharing` validation and JSON wire
round-trips, `nativeui` negotiation/stripping/ownership/admission/revocation
tests, `render/nativeframe` lifecycle and legacy `hello` downgrade,
`render/internal/winhost` > 1 MiB chunked staging, WinRT `DataPackage`
round-trip, cancellation, and teardown cleanup, `render/windows` and
`render/desktop` end-to-end multi-MiB streaming and cleanup, non-Windows GPU
omission, cross-OS Linux/macOS compilation, and `cmd/gofastr-native` inspect
profile parity. Live Windows Share UI picker presentation, recipient app
handoff, and Narrator/UI Automation checks are **NOT RUN**.

## Independent native chart

The [Trail rides module](../../examples/customcomponent/README.md) provides
an interactive UIKit and native Android chart through the existing API 2
component factories. Selection uses declared navigation keys. The Go-only
demo changes weeks and reuses the same chart ID. Both platform catalogs
include the library sources. Local checks covered the Android build,
Go protocol and JVM lifecycle tests. Swift compilation, simulator and
emulator interaction, screen readers, physical devices and device performance
were NOT RUN locally.

## iOS UIKit notification actions, inline replies, badge counts, and attachments

Native iOS UIKit advertises `notification-actions/v1` and `notifications/v1`
operations `status`, `schedule`, `cancel`, `inline-reply`, `badge-count`, and
`attachment` (with selective legacy `hello` downgrade when an older Go runtime
rejects `notification-actions/v1`, `attachment`, `inline-reply`, `badge-count`,
or `notifications/v1` operations). iOS WKWebView hosts omit
`notification-actions/v1` and `attachment` and refuse reminders with actions,
badge counts, or image attachments as `unsupported` before decoding, staging, or
prompting.

Scheduled reminders register up to three actions on a per-reminder
`UNNotificationCategory` using `UNTextInputNotificationAction` for inline
replies and `UNNotificationAction` for regular buttons while preserving
unrelated host and sibling reminder categories. `BadgeCount` (`0..9999`) sets
`UNMutableNotificationContent.badge` (including `0` to clear); UIKit reminder
scheduling requests `.badge` alongside `.alert` and `.sound` even for plain
reminders (leaving `badge` unset when `BadgeCount` is omitted) and checks
`badgeSetting` when `BadgeCount` is set so later badged reminders do not
silently lose badge permission. Scheduled reminders also accept one bounded
inline PNG or JPEG image (`notifications.Attachment`, at most 1 MiB decoded,
2048x2048 / 4M pixels, validated with container checks and ImageIO decode off
the main thread before requesting permission), staged atomically in a private
backup-excluded `0700` directory with `0600` unique `<hash>-<uuid>.(png|jpg)`
files and attached via `UNNotificationAttachment` with an explicit `UTType`
hint; failed or cancelled schedules and startup/maintenance sweeps clean up
unmoved or orphaned staging files while preserving any prior active reminder.
Warm and cold-launch inline replies are verified against
notification metadata and a durable app-private claim store before queuing
`notification-reply` events to `AppEvents.SubscribeNotificationReplies` and
opening the action route, preventing double delivery across duplicate
delegate/scene callbacks, reconnects, and relaunches, and rejecting stale,
malformed, or oversized replies whole without emitting invalid Go events. See
[UIKit reminders and inline replies](../../render/ios/docs/services.md#reminders-actions-inline-replies-and-badge-counts).

Go checks cover `device/notifications` validation, `nativeui` UIKit admission
(including `attachment` admission and refusal when omitted) and
`notification-reply` delivery with redaction, CLI scene hook wiring, and
`inspect` profile parity. Executable macOS Swift checks cover
`UNTextInputNotificationAction` and regular action category registration and
preservation, `badgeCount` (`nil`, `0`, positive, disabled `badgeSetting`, and
out-of-range rejection), bounded PNG/JPEG attachment validation, atomic private
staging, `UNNotificationAttachment` construction and cleanup, orphan sweeps,
warm and cold inline-reply delivery, durable deduplication,
stale/oversized/malformed/corrupt-store rejection, serialized category updates
and rollback, failed/pre-`add`-cancelled reschedule preservation, WebView
attachment refusal, mid-flight cancellation rollback after runner/task
deallocation (via Mac Catalyst UIKit), and legacy `hello` downgrade; full iOS
Simulator SDK compilation passes. Live APNs/banner interaction, live iOS
Simulator notification banner thumbnail rendering, interactive iOS Simulator
notification replies, physical iPhone testing, and VoiceOver checks are
**NOT RUN**.

## iOS push inbox

iOS native apps can opt into `push/v1` with `--push` for explicit APNs
registration, token delivery to Go, no-prompt status, and unregistration.
`next` and `acknowledge` operate on a 32-entry inbox of remote alerts
observed in foreground delivery and default warm or cold taps. Executable
Swift checks cover callback observations, retention, privacy and
acknowledgement. See [APNs inbox](../../render/ios/docs/services.md#apns-inbox).
Validated remote notification routes share local reminders' pending/cold-tap
path; foreground pushes do not navigate. Notes exposes push settings and a
push-tap destination. See [iOS services](../../render/ios/docs/services.md).
Before the inbox change, simulated delivery on iOS 26.5 displayed a banner,
and foreground delivery did not navigate. A warm default tap opened push
settings in the same process after renderer resume. Local reminder taps share that
resume retry; their warm lifecycle is covered by executable Swift checks, not
a simulator reminder tap.
Status displayed authorized/registered state without an observed device token;
Notes labels that as the OS registration flag with no token received.
On an iOS 27.0 simulator, a cold-launch default tap (new process) opened the
routed note, and a payload with a missing or external route opened the Notes
list without navigating to it.
Simulator and physical-device runs with the inbox, APNs token issuance and
real APNs delivery: **NOT RUN**.

## UIKit bounded PDF attachment previews and system printing

UIKit advertises `pdf-preview/v1` and `print/v1` (with operation `pdf` when
`UIPrintInteractionController.isPrintingAvailable` is true, or `unavailable`
otherwise), downgrading cleanly in `hello` when an older Go runtime rejects
`pdf-preview/v1`, `print/v1`, `lifecycle/v1`, or `operations`. Local
link admission uses the returned contract or the successful request when a
legacy reply omits the contract. **Preview PDF** on either
attachment surface opens the window's single viewer. It renders one bounded
CoreGraphics page at a time, and a cancelled draw holds its worker slot until
it returns. A retained direct viewer refreshes the PDF on the existing screen
instance before resuming and preserves its page only for the same document.
UIKit sends the current buffer revision so older runtimes can reach the
explicit unknown-command reply after a checkpoint and trigger the legacy
route render.
`GofastrPrint.swift` validates PDF snapshots in memory before presenting
`UIPrintInteractionController` through an injectable `MobilePrintPresenter`
seam, enforces a single active print task and single settlement, and cancels
cleanly on screen departure, sheet close, or backgrounding. See
[PDF previews and printing on UIKit](../files-services.md#pdf-previews-and-printing-on-uikit)
and [UIKit typed files adapter](../../render/ios/docs/files.md#pdf-previews-and-system-printing).

Executable macOS Swift/CoreGraphics checks cover multi-page parsing and pixel
output, the 2,048 px cap, page navigation boundaries, encrypted/corrupt/oversized/
>1,000-page/>16,384-point refusal, worker cancellation and timeout, print
presenter outcomes/concurrency/cancellation/single settlement, and legacy
`hello` downgrade; iOS Simulator SDK compilation links the full UIKit library
and `gofastr.media/v1`; Go tests cover `nativeui` UIKit admission and `inspect`
profiles. Mounted simulator tests cover direct and media controls, controller
suspension and return with changed and removed snapshots, ordinary attachment
updates after editor checkpoints on a downgraded runtime, and link preflight
when Go disables draft support.
Interactive iOS Simulator PDF preview and system print
sheet, physical iOS device PDF preview and AirPrint, and VoiceOver checks are
**NOT RUN**.

## Foreground settlement and privacy lock

Locking a protected editor during service authorization expires the reply and
clears the retained editor, even when authorization fails. Android dismisses
the locked frame's presentation without sending a choice. UIKit cancels a
streamed picker if the scene suspended after dispatch but resumed before the
initial reply. The runtime preserves unsettled and foreground-task receipts
and reserves a slot for the final file or presentation result. It can reclaim
older settled plain receipts at admission and still refuses recently reclaimed
request IDs. See the [runtime receipt limits](../mobile-runtime.md).

Go command tests, an Android JVM dialog fixture and a Mac Catalyst command
test cover these cases. Interactive device and accessibility checks for these
changes: **NOT RUN**.

## UIKit multi-select mixed photo and video picking

Native iOS UIKit advertises `photos/v1` `pick-media` when `GofastrIOSFileStreams`
(`files/v1` `stream`) is wired (preserving `library` alongside `pick-media` when
`extension/photos` is installed), with selective legacy `hello` downgrade that
strips only `pick-media` against older Go runtimes and runtime gating via
`MobileHost.supportsMediaPick`. iOS WKWebView hosts and builds without streamed
files never advertise `pick-media`. `GofastrMediaPicker.swift` uses
`PHPickerViewController` (`selection = .ordered`, `selectionLimit = maxItems`,
kind-filtered) behind an injectable presenter seam, reads and streams provider
temporary files off the main thread before `loadFileRepresentation`'s completion
handler returns, enforces 1:1 ISO-BMFF `ftyp` and EBML WebM validation parity
with `device/photos/media.go`, streams videos in bounded chunks directly from
`O_NOFOLLOW`-validated regular-file descriptors into `iosfilebind`, validates
photo headers and dimensions unconditionally (even with `MaxImageDimension ==
0`), converts HEIC/HEIF photos and normalizes JPEG/PNG photos via ImageIO to
strip EXIF/GPS/camera metadata, rolls back the whole batch on any failure,
cancellation, backgrounding, owner loss, or privacy lock, and keeps OS paths
and `PHAsset` identifiers off the wire. See
[UIKit mixed photo and video picking](../../render/ios/docs/files.md#mixed-photo-and-video-picking-photosv1-pick-media).

Go checks cover `nativeui` `"uikit"` admission and renderer gating,
continuation/file-drop refusal, `revokedExport.settle` media rejection, forged
item rejection, and `inspect` profile parity. Executable macOS Swift and Mac
Catalyst UIKit checks cover `hello` downgrade, ISO-BMFF/EBML parity,
unconditional photo validation, HEIC-to-JPEG normalization with metadata
stripping, ordered mixed multi-chunk streaming through real `iosfilebind` and
`nativeui.Runtime`, byte/count bounds, cancellation/background/owner-loss/
privacy-lock scratch cleanup, and zero-warning iOS Simulator SDK compilation.
Interactive iOS Simulator and physical iPhone `PHPickerViewController` runs,
iCloud Photos downloads, HEIC/ProRes camera roll assets, and VoiceOver checks
are **NOT RUN**.

## UIKit multi-file streamed import

Native iOS UIKit advertises `multi-import` alongside `stream` under `files/v1`
when the generated host binds `render/ios/iosfilebind`, with selective legacy
`hello` downgrade back to `["stream"]` against older Go runtimes. `MultiPick`
presents `UIDocumentPickerViewController` with `allowsMultipleSelection = true`
and `UTType` allowlists from `Extensions`, preserves picker selection order,
pairs `startAccessingSecurityScopedResource()` /
`stopAccessingSecurityScopedResource()` for every selected URL, revalidates
leaf filenames, lowercase extensions, regular files (`O_NOFOLLOW`, `S_IFREG`),
file count (`1..MaxFiles`), per-file `MaxBytes`, and combined `MaxTotalBytes`
before and during 32 KiB chunked streaming, and rejects invalid batches whole
by cleaning up all scratch files without calling `FinishMultiImport`. User
cancellation and scene backgrounding stop transfers before submission.
A submitted result keeps its ticket through admission or settles as cancellation
if revocation wins. On owner loss, UIKit retires the Go instance after command
settlement. Streamed export starts reading only after folder selection.
When a protected exporter locks during publication, its editor and ticket
are revoked immediately, and its worker can still settle the move outcome.
The retired export releases the screen slot and a new Files task can run
while the old provider finishes. The lock screen can open at `MaxSessions=1`,
and the separate receipt reserve reclaims settled entries before pending ones.
Selected paths stay in UIKit. See
[typed file services](../files-services.md#import-multiple-files-on-uikit) and
[UIKit typed files adapter](../../render/ios/docs/files.md).

Go checks cover `render/ios/iosfilebind` single-file and `FinishMultiImport`
lifecycles, unfinished-file rejection (`FinishMultiImport` fails while a file
is open, settlement rejects with `validation` and zero continuation calls, and
scratch cleanup removes temporary files), per-file/total byte and count limits,
`nativeui` `"uikit"` admission and forged/unfinished result rejection, CLI
ObjC binding header checks, and `inspect` profile parity. Executable Swift
checks cover `hello` advertisement and selective legacy downgrade of
`multi-import`, ordered chunked multi-file streaming, extension filtering,
per-file and total byte caps, empty/over-count rejection, symlink/non-regular
refusal, security-scoped start/stop pairing on success/failure/cancel,
mid-stream cancellation cleanup, zero OS paths on the wire, delegate ordering
for cancellation, owner loss, and a second picker importing while the locked
owner's export move is blocked, and optimized UIKit simulator object
compilation. Interactive Files picker checks on an iOS Simulator or physical
device, iCloud and third-party file providers, and VoiceOver are **NOT RUN**.

## UIKit store review handoff

Native iOS UIKit screens can request an explicit, foreground
[store review handoff](../store-review.md) through `device/storereview` and
`store-review/v1` (`request`). UIKit advertises `store-review/v1` as
`available` with `["request"]` (with selective legacy `hello` downgrade for
older Go runtimes), while iOS WebView hosts omit it and refuse requests as
`unsupported`. Admission requires a direct, non-committing screen action
(`Commit: false`) and refuses continuations and file drops. On the main
thread, `GofastrStoreReview.swift` calls
`SKStoreReviewController.requestReview(in: windowScene)` only when the action
is admitted, the app is active in the foreground, and a `foregroundActive`
`UIWindowScene` is attached; otherwise it settles as `cancelled` without
calling StoreKit. A completed outcome reports `{ "handedOff": true }`, which
confirms only that iOS accepted the handoff and never proves prompt display
or review submission.

Go checks cover `device/storereview` validation and acceptance, `nativeui`
capability discovery, non-committing action, continuation and file-drop
refusal, UIKit admission and unsupported/fallback gating, extra-field
rejection, and settlement/replay. Executable Swift checks cover `hello`
advertisement and selective legacy downgrade, admitted foreground handoff
round-tripping through Go's validator, unadmitted/background/missing-scene
cancellation with zero StoreKit calls, unknown-operation refusal, and WebView
refusal. Optimized iOS Simulator library compilation and linking (including
`StoreKit`) passed, and inspect profiles match renderer declarations.
Interactive iOS Simulator runs, physical iOS device / TestFlight / App Store
review prompt presentation, and VoiceOver checks are **NOT RUN**.

## Android NFC NDEF tag reading and writing

Native Android builds can opt into foreground
[NFC NDEF tag reading and writing](../nfc.md) with `--android-nfc`. Capability
discovery advertises `nfc/v1` with `read-ndef` and `write-ndef` only when the
build opts in and NFC hardware is present, without prompting or requiring NFC to
be enabled in system settings; older Go runtimes that reject `write-ndef`
receive a selective `hello` downgrade that strips only `write-ndef` while
keeping `read-ndef`. Requests require an explicit, non-committing screen action
(continuations and file drops are refused), withhold write payloads from
unadmitted `action` replies, enforce bounded timeout, record count, per-record
size, and a 16 KiB combined payload cap, and keep writes non-destructive
(never locking tags read-only). Tag identifiers are opaque and scoped to the app
process.

Go checks cover `device/nfc` read and write contract bounds, strict JSON wire
decoding, capability negotiation, independent `read-ndef` and `write-ndef`
operation discovery, `Requires`, admission, non-committing action, continuation
and file-drop guards, one-shot settlement outcomes, replay rejection, and
oversized/invalid result rejection. Controlled JVM checks cover `NfcReader`,
NDEF record encoding and round-trip decoding (UTF-8 and UTF-16 Text, longest-match
URI prefix table, absolute URI, MIME, external, unknown on read), writable `Ndef`
tag writes, `NdefFormatable` format-and-write (`formatted: true`), read-only and
insufficient-capacity tag refusal, non-NDEF tag refusal, malformed and oversized
request/payload rejection, missing hardware, disabled NFC, tag I/O and format
errors, `disableReaderMode` cleanup on timeout/cancel/pause/owner-loss/dispose,
and selective legacy-hello downgrade in `GofastrActivity.connect`. Late callbacks
skip tag I/O if first delivered after retirement, even after a new request starts.
Cancellation during connect closes the connection without reading, writing, or
formatting NDEF. Every tag call boundary (`connect()`, `getNdefMessage()`,
`writeNdefMessage()`, and `format()`) is covered by JVM tests that pause the NFC
callback and verify that neither call can start after cancellation settles. The
native Android renderer compiled against the Android SDK and generated Go
bindings. Physical Android NFC tag hardware, Android emulator runtime, and
TalkBack checks are **NOT RUN**.

## Android passkeys

`device/passkeys` defines WebAuthn passkey creation (`create`) and sign-in
(`sign-in`) under `passkeys/v1`. Native Android implements the adapter using
the platform `android.credentials.CredentialManager` API on Android 14 (API 34)
and newer with no external dependencies. The feature is opt-in via
`--android-passkeys-rp-id` (one or more lowercase registrable domains, native
renderer only): `passkeys/v1` and its operations are advertised only when at
least one relying party ID is configured and the platform service is present
without prompting, and `Passkeys.java` refuses any request whose `rp.id` or
`rpId` does not match the build-time domain(s) before calling Credential
Manager. Challenge issuance and WebAuthn verification remain strictly with the
Go application. Sensitive `RequestJSON` and `ResponseJSON` payloads are
withheld from unadmitted replies, traces, error messages, and post-settlement
replay records. Credential Manager receives the original request in the full
bundle for the selected provider. Its candidate query carries the subtype,
validated relying party ID, and a fixed placeholder challenge for sign-in.
See [passkeys](../passkeys.md).

Go tests cover `device/passkeys` validation, `nativeui` request validation
wiring, discovery, non-committing action and continuation guards, and
sensitive-payload redaction across first replies and replays (`action`,
`file-result`, `respond`, and `service-result`). SDK-free CLI tests cover
`--android-passkeys-rp-id` flag validation, native activity template opt-in,
and inspect-profile alignment. Controlled JVM tests cover the activity's hello
after extension discovery, including absent configuration or Credential Manager,
API-level gating, RP ID mismatch refusal, redaction in candidate queries and
exact forwarding in full request bundles, error mapping, `CancellationSignal`
teardown and stale-callback fencing, `Services` admission gating, and
legacy-hello fallback. The native Android renderer compiled against the Android
SDK and generated Go bindings. Android 14+ device/emulator Credential Manager
UI, Digital Asset Links verification, and TalkBack checks are **NOT RUN**.

## UIKit passkeys

Native iOS UIKit builds can opt into `passkeys/v1` (`create` and `sign-in`) on
iOS 16+ with `--ios-passkeys-rp-id` (one or more comma-separated or repeated
lowercase registrable domains, native iOS renderer only). The CLI merges
`webcredentials:<domain>` entries into `com.apple.developer.associated-domains`
alongside any `applinks:<domain>` Universal Link hosts without clobbering them,
enforces provisioning-profile grants and an explicit App ID on `ios-device`,
and injects `MobilePasskeysConfiguration` into the generated UIKit host. Without
`--ios-passkeys-rp-id`, or on iOS WKWebView hosts, `passkeys/v1` is unavailable
and passkey requests are refused as `unsupported`.

`GofastrPasskeys.swift` validates WebAuthn request JSON and unpadded base64url
fields strictly (treating explicit JSON `null` on optional fields as omitted),
enforces exact build-time RP ID matching, ES256 (`-7`) algorithm compatibility,
`authenticatorAttachment` validation/platform enforcement, and iOS 17.4+
`excludeCredentials` capability gating before presenting
`ASAuthorizationController` (`ASAuthorizationPlatformPublicKeyCredentialProvider`)
on a `foregroundActive` `UIWindowScene`, reports dynamic `authenticatorAttachment`
on iOS 16.6+, encodes registration and assertion responses with unpadded
base64url and `.withoutEscapingSlashes`, maps `ASAuthorizationError` codes to
generic non-sensitive outcomes, and enforces single active flight, single
settlement, and per-flight main-thread cancellation/stale-callback fencing on
backgrounding, owner departure, protected-screen lock, and teardown. Legacy
`hello` negotiation selectively downgrades `passkeys/v1` when connecting to
older Go runtimes. Challenge issuance and cryptographic verification remain
strictly in Go. See [passkeys](../passkeys.md) and
[UIKit passkeys](../../render/ios/docs/services.md#passkeys).

Go tests cover `nativeui` UIKit `passkeys/v1` admission, continuation refusal,
and sensitive-payload redaction across replies, replays, traces, and errors;
CLI `--ios-passkeys-rp-id` flag validation, `webcredentials:` + `applinks:`
entitlement merging, WebView refusal, `ios-device` profile checks, and
`inspect` profile parity. Executable Swift Foundation tests cover configuration
gating, `hello` advertisement and selective legacy downgrade, RP ID mismatch
refusal with zero presenter calls, strict base64url and WebAuthn parsing,
registration and assertion response round-tripping through Go's
`device/passkeys` validator, error mapping with zero payload leakage, foreground
and WebView gating, concurrency refusal, and cancellation/stale-callback
fencing. Optimized iOS Simulator SDK compilation (linking
`AuthenticationServices`) passed with zero warnings in `GofastrPasskeys.swift`.
Interactive iOS Simulator and physical iPhone passkey UI, Apple AASA
`webcredentials` domain verification, and VoiceOver checks are **NOT RUN**.

## Android audio route and interruption observation

Native Android's `observe-route` operation samples selected media outputs on
API 33+ without requesting focus. It reports coarse output categories and
detects switches between outputs that remain connected. The
`observe-interruptions` operation requests permanent media audio focus while
subscribed and resumed, which can stop other apps' playback. API 26+ delivers
duck and unduck callbacks for the subscriber to handle. API 24-25 uses the
legacy focus request. Android 14+ (API 34+) also advertises `select-route`
(`audio.SelectRoute`) under `audio/v1` for explicit, non-committing foreground
handoff to Android's system media output switcher via
`MediaRouter2.showSystemOutputSwitcher()`, reporting `HandedOff: true` and an
optional coarse `Route` snapshot without requesting audio focus or exposing
hardware addresses or device names. Apps discover each operation independently
of opt-in voice-note recording under `audio/v1`, and older Go runtimes
selectively drop `select-route` during `hello` while preserving `record`,
`observe-route`, and `observe-interruptions`. Pause stops the Android
observers and revokes Go audio demand without changing app lifecycle. See
[audio route and interruption observation](../android.md#audio-route-and-interruption-observation).

Go checks cover payload validation, strict JSON unknown-field rejection,
independent operation support, `Requires`, non-committing action enforcement,
continuation and file-drop refusal, renderer gating, one-shot settlement,
replay rejection, voice-note recording compatibility, and pause/resume without
`onStop`. Subscribers added during the pause receive a fresh route after
resume. JVM checks cover API 34+ vs API 33/32/24 discovery, selective legacy
`hello` downgrade, foreground/admitted `MediaRouter2` handoff round-tripping
through Go's `device/audio` validator, `showSystemOutputSwitcher() == false`
settling `unsupported`, background/unadmitted/off-main cancellation with zero
`MediaRouter2` calls, the selected-output switch, route deduplication, the
explicit duck callback policy, the API 24 focus fallback, and observer
cleanup. The renderer compiled against Android SDK 36 and generated Go
bindings. Live Android 14+ system output switcher UI on emulator or hardware,
Android emulator service smoke, physical headset/Bluetooth route switching,
call interruption, and TalkBack checks are **NOT RUN**.

Native iOS UIKit also advertises `select-route` (`audio.SelectRoute`) under
`audio/v1` independently of opt-in `record` (`NSMicrophoneUsageDescription`),
with selective legacy `hello` downgrade that preserves `record` when configured
or downgrades `audio/v1` to `unavailable` when `select-route` was the only
operation; iOS WKWebView and desktop renderers continue to omit and refuse
`select-route`. `GofastrAudio.swift` validates `mode: "system-picker"` strictly
(rejecting unknown modes, extra fields, and `commit: true`), presents a native
UIKit `"Audio output"` sheet (`MobileAudioRoutePickerController`, `.medium()`
detent on iOS 15+) hosting a visible, VoiceOver-accessible
`AVKit.AVRoutePickerView` and live coarse output status label on an active,
admitted, non-privacy-shielded foreground window without a locked editor,
settles `completed` on `"Done"` (with `HandedOff: true` and a fresh coarse,
privacy-safe `AVAudioSession.sharedInstance().currentRoute` snapshot without
activating the audio session or exposing `portName` or `uid`) or `cancelled` on
`"Cancel"`, swipe-to-dismiss, backgrounding, owner departure, or privacy lock,
and enforces single-slot one-shot settlement. Go,
executable Swift Foundation, iOS Simulator SDK zero-warning compilation, and
Mac Catalyst UIKit end-to-end checks against `nativeui.Runtime` pass.
Interactive iOS Simulator and physical iPhone AirPlay/Bluetooth route-picker
UI, physical Bluetooth/headset route switching, and VoiceOver checks are
**NOT RUN**.

## Android geofences

`device/location`, `nativeui`, and opt-in native Android builds
(`--location --location-usage "<purpose>" --android-geofences`) support bounded
geofence registration, removal, listing, and entry/exit event delivery under
`location/v1` (`register-geofence`, `remove-geofence`, `list-geofences`,
`observe-geofences`). Builds without `--android-geofences` omit
`GeofenceReceiver`. The Android adapter uses `LocationManager` proximity
alerts with a non-exported `GeofenceReceiver` and enforces a 20-region cap.
The manifest declares coarse and fine foreground location. Registration
requires fine location. On Android 10 and later, proximity alerts should
not be expected to fire while the app is in the background or closed.
`GeofenceReceiver` re-arms stored regions on `BOOT_COMPLETED` and
`MY_PACKAGE_REPLACED` when fine location permission is held and buffers
delivered transitions in private storage (up to 64 events, 24-hour delivery
cutoff). Startup, resume and hourly foreground cleanup prune expired
transitions without a subscriber. Removing a region deletes its queued
transitions in the same write. Builds that disable `--android-geofences` or
`--location` clear stored regions and transitions and disarm the alerts on
startup. See [geofences](../location.md#geofences).

Go checks cover `device/location` geofence bounds and acceptance, `nativeui`
operation discovery, non-committing action and continuation refusal, renderer
gating, event delivery, cancel buffer drain, post-close subscription, malformed
event rejection, and teardown. Controlled JVM checks cover `Geofences.java` and
`GeofenceReceiver.java` discovery, register/list/remove, 20-region limit,
fine-location denial, `SecurityException` mapping, rollback when a failed
write changes live preferences, registration and queue removal in one write,
24-hour disk cleanup without a subscriber, disabled-startup cleanup and retry,
pause and resume during an in-flight drain, enter/exit delivery,
`admittedAction && foreground` gating, `GofastrActivity` hello eligibility,
relay lifecycle wiring across `GofastrActivity`, `Services`, and `AppEventRelay`, `Services.run`
dispatch, and `GofastrActivity.connect` legacy-hello downgrade. The native
Android renderer compiled against the Android SDK and generated Go bindings,
and inspect profiles match renderer declarations. Android emulator runtime
checks, physical-device GPS/geofence transition tests, reboot/package-replace
runtime checks, Android 10+ background delivery tests, and TalkBack checks are
**NOT RUN**.

## Android background location

`device/location`, `nativeui`, and opt-in native Android builds
(`--location --location-usage "<purpose>" --android-background-location`)
support bounded background location updates under `location/v1`
(`authorize-background`, `start-background`, `stop-background`,
`observe-background`). Default builds and foreground-only `--location` builds
omit `ACCESS_BACKGROUND_LOCATION`, `FOREGROUND_SERVICE`,
`FOREGROUND_SERVICE_LOCATION`, and `BackgroundLocationService` and do not
advertise background location operations.

The Android adapter uses standard Android `LocationManager` and a non-exported
`BackgroundLocationService` (`android:foregroundServiceType="location"`,
API 29+/34+ `ServiceInfo.FOREGROUND_SERVICE_TYPE_LOCATION`, API 26+
`NotificationChannel`) with zero Play Services dependencies. On API 29+,
`authorize-background` acquires foreground location first and requests
`ACCESS_BACKGROUND_LOCATION` in a separate step, reporting `always` only when
both are granted (or when foreground location is granted on API 24–28 in an
opted-in build). `start-background` requires `always` permission and enabled
location services, validates bounded interval (`5000`–`3600000` ms), distance
filter (`0`–`50000` m), and rationale (`<= 200` UTF-8 bytes), buffers up to 64
validated fixes in a ring buffer (dropping oldest on overflow), and delivers
fixes through `nativeui.AppEvents.SubscribeBackgroundLocation()`. Stopping,
runtime permission revocation, fatal provider disablement, or service
destruction removes `LocationManager` updates and stops the foreground service.
See [background location](../location.md#background-location-android-opt-in).

Go checks cover `device/location` bounds, fix validation, and acceptance;
`nativeui` operation negotiation, withholding across `actionService`,
`Runtime.complete`, and post-admission cleanup, non-committing explicit action
enforcement, continuation/file-drop refusal, one-shot settlement, replay
rejection, and bounded `AppEvents` delivery; and `cmd/gofastr-native` flag
validation, opt-in manifest/activity generation, permission deduplication, and
release reports. Controlled JVM checks cover `BackgroundLocation.java`,
`BackgroundLocationService.java`, `DeviceLocation.java`, `Services.run`
dispatch, and `GofastrActivity.connect` selective legacy `hello` downgrade
(dropping only background location operations while keeping foreground and
geofence operations intact), plus API 24–28 and API 29+/34+ permission flows,
foreground service lifecycle, ring-buffer overflow, revocation/provider-failure
teardown, and relay drain. All `render/android/*.java` sources compiled against
the Android SDK with API-gated nested helpers verified via `javap -v`. Live
Android device or emulator background tracking, OS permission settings
redirect, process-restart survival, and TalkBack checks are **NOT RUN**.

## Android background audio and OS media controls

Native Android builds can opt into bounded background audio and lock-screen
[media controls](../android.md#background-audio-and-media-controls) with
`--android-background-audio`. Without the flag, `media-controls/v1` is
`unavailable` and the manifest omits `FOREGROUND_SERVICE_MEDIA_PLAYBACK` and
`MediaPlaybackService`. When enabled, Go screens publish or clear bounded Now
Playing metadata and playback state through `device/mediacontrols` and receive
filtered remote lock-screen, notification, and headset transport commands
through `nativeui.AppEvents.SubscribeMediaControls()`. A completed background
publication returns a session handle that can update or clear Now Playing
and settle the Android outcome while the activity is hidden. The adapter uses
standard Android SDK `MediaSession`, `Notification.MediaStyle`, and a
non-exported `mediaPlayback` foreground service without external dependencies,
preserving `audio/v1` voice-note recording and playback unchanged.

Go checks cover `device/mediacontrols` request/event validation and acceptance,
`nativeui` capability/operation negotiation, explicit non-committing screen
action admission, continuation refusal, draft preservation, `AppEvents` demand
and background control delivery, CLI/manifest flag gating, and permission
deduplication. Controlled JVM fixtures compile unmodified `MediaControls.java`,
`MediaPlaybackService.java`, and `GofastrActivity.connect` against stubbed
Android APIs covering publish, updates, `AllowedActions` filtering, remote
callbacks, negative seek rejection, paused notification removal, owner and
session replacement, launch and promotion refusal, and hidden Pause and Stop
settlement. They also cover legacy `hello` downgrade. The native Android
renderer compiles against the Android SDK and generated Go bindings. Android
emulator runs, physical-device lock-screen media controls, Bluetooth headset
media-button handling, hardware background audio persistence, and TalkBack
checks are **NOT RUN**.

## Windows OS media transport controls (`media-controls/v1`)

Win32 (`render/windows`) and Windows GPU (`render/desktop`) advertise
`publish`, `clear`, and `observe-controls` under `media-controls/v1` when
Windows System Media Transport Controls WinRT interop is available, with
selective legacy `hello` downgrade in `render/nativeframe`. macOS and Linux GPU
omit `media-controls/v1` and refuse media-controls requests as unsupported.
`nativeui` admits `win32` and `gpu` alongside `android`, attaches `AppEvents`
media-control observation without requiring `lifecycle/v1`, preserves explicit
non-committing action admission and continuation/file-drop refusal, and returns
a `*nativeui.MediaControlsPublication` handle for live `Update` calls without
requiring Android's `BackgroundAudio` foreground-service flag (accepting both
`BackgroundAudio: false` and `true` on Windows desktop).

`render/internal/winhost` implements a pure-Go, zero-CGo WinRT COM bridge over
`ISystemMediaTransportControlsInterop::GetForWindow`,
`ISystemMediaTransportControls`, `ISystemMediaTransportControls2`,
`ISystemMediaTransportControlsDisplayUpdater`, `IMusicDisplayProperties` /
`IMusicDisplayProperties2`, and
`ISystemMediaTransportControlsTimelineProperties` (with `oleaut32.dll`
`DispCallFunc` for `put_PlaybackRate`). Each top-level primary or secondary
window binds lazily to its own `HWND`, enables only `AllowedActions`, filters
remote `ButtonPressed` and `PlaybackPositionChangeRequested` callbacks against
`AllowedActions`, rejects negative seeks and clamps seeks to published
durations, assigns strictly monotonic positive nanosecond timestamps, and
unregisters event tokens and releases COM references on `Clear` and window
teardown. See [Windows OS media transport controls](device-services.md#windows-os-media-transport-controls-media-controlsv1).

Automated Go checks (`GOWORK=off`) cover `device/mediacontrols`, `nativeui`
`win32`/`gpu` discovery, admission, file-drop/continuation refusal,
`AppEvents.SubscribeMediaControls()` delivery, live `MediaControlsPublication`
updates, and disconnect cleanup; `render/internal/winhost` unit tests plus a
real WinRT `ISystemMediaTransportControlsInterop::GetForWindow` activation,
property/rate readback, and COM delegate release smoke test against a hidden
Win32 `HWND`; `render/nativeframe` advertisement, selective legacy `hello`
downgrade, event/update relay, and shutdown cleanup; end-to-end Win32
(`render/windows`) and Windows GPU (`render/desktop`) tests including secondary
window isolation; `cmd/gofastr-native` inspect profile alignment (`win32` and
`windows-gpu` only); and `GOOS=linux` / `GOOS=darwin` cross-compilation. Live
Windows hardware media keys, lock-screen/taskbar SMTC overlay rendering,
Bluetooth headset AVRCP buttons, and Narrator/UI Automation checks are **NOT
RUN**.

## Android expanded contact selection

Native Android keeps the permission-free single-contact `ACTION_PICK` (and
Android 17+ session picker) path intact by default with zero `READ_CONTACTS`
declaration. Native Android builds can opt into `--contacts` to declare
`READ_CONTACTS` and advertise `multiple`, `phone`, `email`, `postal`, and
`organization` under `contacts/v1` when the system contacts provider is
available, without prompting during capability discovery. Single-contact
expanded requests launch a system `ACTION_PICK` activity and verify the
local contact item URI against its provider row. Multi-contact
requests scan up to 500 rows, allow up to 50 selections, and resolve each
selected lookup URI again at confirmation. Contacts whose row ID or lookup
key changed are skipped. Both flows scope `ContactsContract.Data` reads by
verified row ID and lookup key and request only the chosen MIME types plus
`StructuredName`. Both return opaque
process-scoped contact IDs, enforce explicit foreground screen action admission
(refusing continuations and file drops in Go), bound values/text/postal
lengths, and clean up on pause, Back, owner loss, protected-screen lock, and
disposal with zero logging of contact data.

Go checks cover `device/contacts` bounds, `nativeui` multi-field/multi-contact
settlement and continuation/file-drop refusal, CLI `--contacts` flag and
manifest gating, and inspect profile alignment. CI-runnable JDK fixtures
compile and run unmodified `Contacts.java` and `GofastrActivity.connect`
against controlled Android stubs, covering default permission-free mode,
opt-in discovery, permission grant/denial/policy-revocation, picker source and
URI rejection, stale selection handling, skipped rows at the scan limit,
field projection, lifecycle cleanup, and legacy `hello` downgrade. Local Android SDK compilation
(`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`, SKIPPED in CI when
the Android SDK is absent) compiled the native Android renderer against the
Android SDK and generated Go bindings. Android emulator runtime,
physical-device Contacts picker and `READ_CONTACTS` permission prompt, and
TalkBack checks are **NOT RUN**.

## Android photo-library save

Native Android 10+ (API 29+) advertises `save` under `photos/v1` for explicit,
bounded JPEG and PNG writes into the device photo library through scoped
`MediaStore` (`IS_PENDING = 1` -> stream -> `IS_PENDING = 0`) with no broad
storage permission. When the compiled photo extension is installed, Android
advertises `library` alongside `save` under `photos/v1`; without the extension,
Go refuses photo-library selection (`FileRequest.Photo` or `extension/photos`)
up front with `unsupported`. Android API 28 and earlier omits `save` and
settles as `unsupported`. See
[saving to the photo library](../photos-services.md#saving-to-the-photo-library)
and [Android photo-library save](../android.md#saving-to-the-photo-library).

Go tests cover `device/photos.SaveRequest` validation (JPEG/PNG decode, byte
and dimension bounds, filename sanitization, MIME/extension matching) and
`SaveResult` acceptance, plus `nativeui` capability/operation negotiation,
operation-gated photo-pick refusal vs admission, non-committing action gating,
continuation refusal (`invalid_request`), unsupported renderer refusal,
settlement validation, settled-record byte clearing, and trace/error payload
redaction. Controlled JVM fixture tests cover API 29+ vs API 28 discovery,
atomic `IS_PENDING` write/publish, partial-write and publish-failure deletion
of pending rows, pre-decode bounds rejection, `admittedAction && foreground`
gating, corrupt image rejection, `Services.run` dispatch, activity `dispose()`
cleanup, and `GofastrActivity.connect` legacy-hello compatibility. Synthetic inspect profiles match renderer declarations.
`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings` passed on a local
Windows host with an Android SDK and JDK installed (CI hosts do not install an
Android SDK and skip that check). Android emulator runtime checks, physical
Android gallery verification, and TalkBack checks are **NOT RUN**.

## Shared and Android mixed photo and video picker (`photos/v1` `pick-media`)

`device/photos` defines `photos.PickMedia` (`pick-media`), `MediaKind`
(`photo`, `video`), `MediaPickRequest` (bounded title, deduplicated kind
allowlist, `1..10` items, per-item up to 64 MiB, combined up to 256 MiB, and
optional `MaxImageDimension` up to 2048), `MediaItem`, and `MediaPickResult`.
`nativeui.FileRequest.MediaPick` wires `pick-media` over `filebridge` multi-file
streaming so picked photos and videos arrive in selection order as private
`files.Handle` snapshots with typed metadata (`Kind`, `Name`, `MediaType`,
`Size`, and optional validated `Width`/`Height`/`DurationMillis`), never raw OS
paths or `content://` URIs and never base64 over JSON. Negotiation requires
`files/v1` `stream` alongside `photos/v1` `pick-media`. Admission requires an
explicit, non-committing screen action (`Commit: false`), refuses continuations
and file drops, gates native Android (`android`), refuses WebView and
non-advertising renderers as `unsupported`, enforces container magic-byte and
bound validation, revokes scratch snapshots on error/cancel/owner-loss, and
enforces one-shot settlement with replay rejection.

Native Android (`render/android/MediaPicker.java`, `PhotoLibrary.java`,
`Services.java`, `GofastrActivity.java`) advertises `pick-media` under
`photos/v1` when `streambind` is wired with zero runtime storage permissions,
using `MediaStore.ACTION_PICK_IMAGES` with clamped `EXTRA_PICK_IMAGES_MAX` on
API 33+ and `Intent.ACTION_GET_CONTENT` (`CATEGORY_OPENABLE`,
`EXTRA_ALLOW_MULTIPLE = true`, `EXTRA_MIME_TYPES`) on API 24–32 (or as fallback).
Legacy `hello` downgrade strips only `pick-media` while preserving `library` and
`save`. See [Android mixed photo and video picking](../android.md#picking-multiple-photos-and-videos).

Go tests (`device/photos`, `nativeui`), controlled JVM tests
(`TestAndroidMediaPickerWiringAndManifest`,
`TestAndroidMediaPickerLegacyHelloDowngrade`,
`TestAndroidMediaPickerBehaviorJVM` including Go `Accept` cross-validation),
`TestInspectProfilesMatchRendererDeclarations`, and local Android SDK 36
compilation (`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`) pass.
Interactive Android Photo Picker / emulator UI runs, physical Android hardware,
and TalkBack checks are **NOT RUN**.

## Android foreground video player

`device/video` and `nativeui.Screen.Video` define a bounded foreground video
player contract under `video/v1` with `play-local`, `play-stream`, `seek`, and
optional `picture-in-picture` operations. Go validates single-source
exclusivity (relative app-private `.mp4`/`.webm`/`.m4v` key or credential-free
`https://` URL), label and seek bounds, opt-in `AllowPictureInPicture`, and
bounded `video.PlaybackEvent` values (including `PictureInPicture`) with safe
error codes. Go gates `open` and `render-media` on required playback/seek
operations and gracefully degrades `AllowPictureInPicture` to inline playback
when a renderer does not advertise `picture-in-picture`. Native Android
implements `render/android/VideoPlayer.java` with `MediaPlayer`, `SurfaceView`,
and `SeekBar` plus play/pause/mute and conditional Picture-in-Picture controls
with TalkBack descriptions. Opt-in `--picture-in-picture` adds
`android:supportsPictureInPicture="true"` to the generated manifest and lets
`GofastrActivity` advertise `picture-in-picture` on API 26+ devices with
`PackageManager.FEATURE_PICTURE_IN_PICTURE`, with selective legacy `hello`
downgrade, clamped aspect ratios (`[100/239, 239/100]`), chrome hide/restore,
`onPause` playback preservation during PiP, `onStop`/teardown release, and
single attached PiP owner enforcement. `GofastrActivity` drives playback
controls locally and does not yet deliver `video.PlaybackEvent` transitions
back to Go screens. See [foreground video playback](../video.md).

Go tests cover contract validation, capability/operation negotiation and
graceful PiP degradation, CLI/manifest flag gating, inspect profile parity, and
redacted outlines. Controlled JVM fixture checks compile unmodified
`VideoPlayer.java` and `GofastrActivity.java` mount/visibility/PiP/connect
wiring against stubbed Android media/view/activity classes and round-trip
Go-marshaled JSON (including `pictureInPicture: true`/`false` `PlaybackEvent`
validation) across sandbox/symlink rejection, stream URL validation,
foreground-only playback, mute preservation on unchanged `render-media`
replies, cleanup on failed updates, bounded seeks, focus-free preparation and
audio focus release on pause, late completion after suspension, surface
recreation, PiP availability gating, aspect-ratio clamping, `onPause` playback
preservation in PiP, `onStop`/dismiss/dispose teardown, detached/retired/modal/
protected-player rejection, exception safety, and selective legacy `hello`
downgrade. `TestAndroidVideoPictureInPictureCompilesAgainstSDK` and
`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings` passed against
Android SDK `android-36`; CI has no Android SDK job, so SDK compilation is
**NOT RUN** in CI. Android emulator playback, live Android PiP window
interaction on emulator or physical hardware, physical-device
codec/stream/audio-focus acceptance, and TalkBack checks: **NOT RUN**.

## Android form and status controls

Native Android advertises `number-field/v1`, `secure-text-field/v1`,
`slider/v1`, and `progress/v1` and omits them when downgrading for older Go
bindings. `render/android/FormControls.java` renders numeric `EditText` fields,
password fields with a show/hide toggle and masked accessibility text, and
`SeekBar` sliders that move one step per arrow key press and block changes
while busy or behind a modal. Password values stay out of drafts and checkpoints.
`Screen.Progress` renders as a horizontal determinate `ProgressBar`. See
[form and status controls](../android.md#form-and-status-controls).

Go tests verify capability profile alignment and Gallery inspection under the
`android` profile. Controlled JVM fixture checks compile unmodified
`render/android/FormControls.java` and round-trip real Go-marshaled Gallery and
custom `nativeui.Screen` JSON payloads, covering numeric input-type selection,
disabled/read-only states, secure masking, toggle reveal and suspend re-masking,
masked accessibility nodes and text-change events in both visibility modes,
slider snapping, keyboard steps and busy/modal gating, determinate progress
updates, and legacy-hello downgrade in `GofastrActivity.connect`. The native
Android renderer compiles against the Android SDK and generated Go bindings.
Android emulator runtime checks, physical-device keyboard/IME/slider
interaction, and TalkBack accessibility acceptance: **NOT RUN**.

## iOS UIKit bounded folder import

Native iOS UIKit (`render/ios`) advertises `folder-import` alongside `stream`,
`multi-import`, and `bookmarks` under `files/v1` when `GofastrIOSFileStreams`
(`iosfilebind`) is wired, with selective legacy `hello` downgrade in
`MobileHelloNegotiation` stripping only `folder-import` against older Go
runtimes while preserving `stream`, `multi-import`, `bookmarks`, and all other
operations. `nativeui` admits `uikit` only when `files/v1` negotiates both
`stream` and `folder-import` from an explicit, non-committing foreground action
(refusing continuations and file-drop records); iOS WKWebView (`webview`) never
advertises `folder-import` and continues refusing requests as `unsupported`.

`GofastrFolderImport.swift` presents
`UIDocumentPickerViewController(forOpeningContentTypes: [.folder])`
(`allowsMultipleSelection = false`) behind an injectable
`MobileFolderPickerPresenting` seam, pairs
`startAccessingSecurityScopedResource()` /
`stopAccessingSecurityScopedResource()` via `defer`, and runs a two-phase
descriptor-pinned scan and 32 KiB chunked copy strictly off the main thread
(`O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC` root resolution handling
`0111` execute-only ancestors, `openat` + `fdopendir` traversal up to
`files.MaxFolderDepth` 4 skipping deeper subtrees and package bundles, 8,192
scanned-entry cap, deterministic UTF-8 relative POSIX path ordering,
`NSFileCoordinator` per-file read coordination, `O_RDONLY | O_NOFOLLOW |
O_NONBLOCK | O_CLOEXEC` descriptor opens, `com.apple.FinderInfo` `kIsAlias`
xattr checks, fail-closed `entryResourceFlags` / `F_GETPATH` verification, and
pre-copy/post-EOF `fstat` `(st_dev, st_ino, st_size, st_mtimespec, st_ctimespec)`
checks before `FinishImport`). Symlinks, Finder aliases, FIFOs/devices, package
roots, empty match sets, count/byte/scan-cap overflows, mid-copy growth or
same-size in-place overwrites, permission errors (`denied`), user cancel,
swipe-to-dismiss, owner departure, privacy lock, scene backgrounding
(`didEnterBackground`), Go-side cancellation before commit, and host teardown
discard all staged scratch files whole without calling `FinishMultiImport`. Raw
OS paths never cross the wire. See
[Import a folder](../files-services.md#import-a-folder-on-windows-or-android)
and [UIKit typed files adapter](../../render/ios/docs/files.md#bounded-folder-import-filesv1-folder-import).

Automated Go, executable macOS Swift, and Mac Catalyst UIKit checks
(`GOWORK=off`) cover `device/files` validation, `nativeui` `"uikit"` admission,
continuation/file-drop refusal, and forged `file-result` rejection,
`cmd/gofastr-native` `inspect` profile parity, zero-warning iOS Simulator SDK
typechecking, flat and recursive traversal (depth bound 4, UTF-8 ordering,
0-byte exact budget, count/per-file/total/8,192-entry caps), security hardening
(symlinks, `0111` ancestor, `0000` denied file, packages, Finder aliases and
TOCTOU xattr swap, fail-closed resource flags, FIFO, mid-copy growth and
same-size overwrite, `NSFileCoordinator`/`NSFilePresenter` coordination, Go-side
cancellation before commit, security-scoped start/stop pairing), Mac Catalyst
presenter lifecycle (cancel, swipe-dismiss, concurrent busy refusal,
backgrounding, owner departure, privacy lock, selective legacy `hello`
downgrade), and end-to-end `iosfilebind` + `nativeui.Runtime` streaming.
Interactive iOS Simulator and physical iPhone `UIDocumentPickerViewController`
folder selection, iCloud and third-party File Provider folders, and VoiceOver
acceptance are **NOT RUN**.

## iOS UIKit persistent document bookmarks

Native iOS UIKit (`render/ios`) advertises `bookmarks` alongside `stream` and
`multi-import` under `files/v1` when `GofastrIOSFileStreams` (`iosfilebind`) is
wired, with selective legacy `hello` downgrade in `MobileHelloNegotiation`
stripping only `bookmarks` against older Go runtimes while preserving `stream`,
`multi-import`, and all other operations. `nativeui` admits `uikit` only when
`files/v1` negotiates both `stream` and `bookmarks`; iOS WKWebView (`webview`)
and non-advertising renderers continue to refuse bookmark requests as
unsupported.

`GofastrBookmarks.swift` persists opaque `bm-<32 hex>` identifiers (capped at
32 entries and 256 KiB) in `document_bookmarks.json` inside an app-private
`0700` directory via atomic `0600` temp file + `fsync` + `renameat`, excluded
from backups. `PickBookmark` presents `UIDocumentPickerViewController(...,
asCopy: false)` so iOS provides a live security-scoped URL, pairs
`startAccessingSecurityScopedResource()` /
`stopAccessingSecurityScopedResource()` via `defer`, opens the selected regular
file via component-wise `O_SEARCH | O_DIRECTORY | O_NOFOLLOW` traversal and
final `openat(..., O_RDONLY | O_NOFOLLOW | O_NONBLOCK)` plus `fstat`
(`S_IFREG`) and `F_GETPATH` (rejecting symlinks, ancestor symlinks,
directories, FIFOs, Finder aliases, and packages), and persists iOS
`.minimalBookmark` data (`URL.bookmarkData(options: .minimalBookmark, ...)`)
alongside canonical POSIX path and `(st_dev, st_ino)` file identity.
`ReopenBookmark` resolves the stored bookmark
(`URL(resolvingBookmarkData:options:[], ...)`), pairs security-scoped access,
coordinates reads via `NSFileCoordinator`, revalidates regular-file identity
via `O_SEARCH | O_NOFOLLOW`, refreshes stale bookmark data atomically when
`isStale` is true, and streams directly from the validated descriptor into
`iosfilebind` with `MaxBytes` enforcement. `ListBookmarks` probes live
`active`/`revoked`/`expired` status without reading file bytes;
`ForgetBookmark` removes entries atomically and is idempotent. Corrupt store
files fail closed without overwriting disk state. Newly persisted bookmarks
roll back synchronously if `PickBookmark` is cancelled (by user, backgrounding,
owner/screen loss, privacy lock, or host teardown) or rejected by Go before
settlement, and teardown drains in-flight bookmark persistence cleanly. Raw OS
paths never cross the wire. See
[persistent document bookmarks](../files-services.md#persistent-document-bookmarks)
and [UIKit typed files adapter](../../render/ios/docs/files.md#persistent-document-bookmarks).

Automated Go, executable macOS Swift, and Mac Catalyst UIKit checks
(`GOWORK=off`) cover `device/files` validation, `nativeui` `uikit` admission
and refusal, `cmd/gofastr-native` inspect profile parity, zero-warning iOS Simulator SDK
compilation (strict `-warnings-as-errors` on the standalone Foundation
bookmark/file sources and zero warnings across all bookmark-touched UIKit files
in full simulator typecheck), selective legacy `hello` downgrade, `PickBookmark` -> `ListBookmarks` -> reload -> `ReopenBookmark`
streaming through `iosfilebind` -> `ForgetBookmark` -> expired reopen, stale
bookmark atomic refresh, `O_SEARCH` traversal through execute-only (`0111`)
ancestor directories, `NSFileCoordinator` concurrent read serialization,
security-scoped resource pairing on every path, `chmod 000`/deleted/replaced-
inode/symlink/ancestor-symlink/directory/FIFO/alias/oversized/extension-
mismatch/32-entry-cap/corrupt-store handling, synchronous rollback and teardown
drain on cancel/background/owner-loss/stop/Go-rejection, and zero OS paths on
the wire. Interactive iOS Simulator Files picker runs, iCloud/third-party file
providers, physical iPhone runs, and VoiceOver accessibility checks are
**NOT RUN**.

## macOS AppKit persistent document bookmarks

Native macOS AppKit (`render/macos`) advertises `bookmarks` alongside `stream`
and `drop` under `files/v1` when `GofastrMacFileStreams` is bound, with
selective legacy `hello` downgrade stripping only `bookmarks` against older Go
runtimes while preserving `stream`, `drop`, `multi-import`, and all other
operations. `nativeui` admits `appkit` only when `files/v1` negotiates both
`stream` and `bookmarks`; WebView and non-advertising renderers continue to
refuse bookmark requests as unsupported.

`GofastrMacBookmarks.swift` persists opaque `bm-<32 hex>` identifiers (capped at
32 entries and 256 KiB) in `document_bookmarks.json` inside an app-private
`0700` directory via atomic `0600` temp file + `fsync` + `renameat`, excluded
from backups. Each entry records macOS bookmark data (`URL.bookmarkData`,
pairing `startAccessingSecurityScopedResource()` /
`stopAccessingSecurityScopedResource()` when applicable), canonical POSIX path
(`F_GETPATH`), and POSIX file identity (`st_dev`, `st_ino`). Picking and
reopening use component-wise `openat(..., O_NOFOLLOW | O_DIRECTORY)` traversal
and final `openat(..., O_RDONLY | O_NOFOLLOW | O_NONBLOCK)` plus `fstat`
(`S_IFREG`), rejecting symlinks, ancestor symlinks, directories, FIFOs,
sockets, device nodes, Finder aliases, and packages. `ReopenBookmark` resolves
the stored bookmark with `.withoutUI` and `.withoutMounting`, verifies canonical
path and `(st_dev, st_ino)` identity, streams directly from the validated file
descriptor in 32 KiB chunks into `macfilebind` behind a cancellable progress
sheet, updates stored size after in-place edits, prunes stale entries on
`EACCES`/`EPERM` (`denied`/`revoked`) or missing/identity-mismatched/symlink-
replaced targets (`failed`/`expired`), and preserves valid bookmarks on
`MaxBytes` overflow, extension mismatch, or user cancellation. Corrupt store
files fail closed without overwriting disk state. If a primary window,
secondary window, or attached sheet closes, cancels, or fails Go validation
before `PickBookmark` delivery is accepted, the newly persisted bookmark is
rolled back guaranteed-once with zero orphaned entries. Raw OS paths never cross
the wire. See
[persistent document bookmarks](../files-services.md#persistent-document-bookmarks).

Automated Go and executable macOS Swift checks (`GOWORK=off`) cover
`device/files` validation, `nativeui` `appkit` admission and refusal,
`cmd/gofastr-native` inspect profile parity, zero-warning AppKit Swift
compilation (`-warnings-as-errors`), `PickBookmark` -> store reload ->
`ReopenBookmark` multi-chunk streaming through `macfilebind` -> in-place edit
size update -> `ListBookmarks` -> `ForgetBookmark`, deleted/replaced-inode/
`chmod 000`/symlink/ancestor-symlink/directory/FIFO/alias/oversized/
extension-mismatch/forged-ID/32-entry-cap/corrupt-store handling, zero wire path
leakage, primary/sheet/secondary window teardown rollback, mid-stream reopen
cancellation, and selective legacy `hello` downgrade. Interactive `NSOpenPanel`
dialog runs and VoiceOver accessibility checks are **NOT RUN**.

## macOS AppKit bounded folder import

Native macOS AppKit (`render/macos`) advertises `folder-import` alongside
`stream`, `drop`, `bookmarks`, and `multi-import` under `files/v1` when
`GofastrMacFileStreams` provides `finishMultiImport`, with selective legacy
`hello` downgrade stripping only `folder-import` against older Go runtimes while
preserving `stream`, `drop`, `bookmarks`, `multi-import`, and all other
operations. `nativeui` admits `appkit` for `FolderPick` when `files/v1`
negotiates both `stream` and `folder-import`; downgraded or custom hosts without
`finishMultiImport` refuse `FolderPick` as `unsupported` without opening a panel.

`GofastrMacFolderImport.swift` presents `NSOpenPanel` with
`canChooseDirectories = true`, `canChooseFiles = false`,
`allowsMultipleSelection = false`, `resolvesAliases = false`, and
`treatsFilePackagesAsDirectories = false` attached to the active window or sheet,
then scans and streams off the AppKit main thread behind a cancellable progress
sheet (`"Importing Folder…"`). Root resolution uses component-wise
`openat(..., O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)` (supporting
`0111` execute-only ancestor directories while rejecting symlinked ancestors,
symlinked roots, and package roots). Subdirectories up to `files.MaxFolderDepth`
(4) are descended strictly via
`openat(..., O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)` and `fdopendir`
with deterministic UTF-8 sorting, skipping macOS package bundles
(`.app`/`.rtfd`/`.pages`) and directories beyond depth 4. Regular files are
verified by `fstatat`/`fstat` (`S_IFREG`, `(st_dev, st_ino)`, size) and streamed
in 32 KiB chunks directly from
`openat(..., O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)` descriptors into
`macfilebind`. Symlinks, Finder aliases, FIFOs, sockets, device nodes, directory
cycles, empty match sets, `MaxFiles`/`MaxBytes`/`MaxTotalBytes`/8,192-entry scan
overflows, mid-copy modifications, `EACCES`/`EPERM` (`denied`), cancellations,
and window/sheet loss abort the whole batch and release all staged scratch files
without calling `FinishMultiImport`. Raw OS paths never cross the wire. See
[Import a folder](../files-services.md#import-a-folder).

Automated Go and executable macOS Swift checks (`GOWORK=off`) cover
`device/files` validation, `nativeui` `appkit` admission and refusal,
`cmd/gofastr-native` inspect profile parity, zero-warning AppKit Swift
compilation (`-warnings-as-errors`), `hello` advertisement and selective legacy
downgrade, flat and recursive depth-bounded deterministic sorting, extension
filtering, 0-byte and multi-chunk transfers, empty/over-cap rejection, symlinked
root/ancestor/file/subdirectory refusal, macOS `.app` package bundle root refusal
and non-traversal, `0111` execute-only ancestor traversal via `O_SEARCH`, FIFO
refusal, `chmod 000` denial rollback, mid-copy growth rollback, user cancel,
mid-stream cancellation, owner-loss teardown, zero leaked file descriptors, zero
wire path leakage, and end-to-end `nativeui.Runtime` + `macfilebind` snapshot
verification. Interactive macOS `NSOpenPanel` folder picker runs, iCloud
Drive/TCC-protected folders, and VoiceOver accessibility checks are **NOT RUN**.

## Windows persistent document bookmarks

Win32 (`render/windows`) and Windows GPU (`render/desktop`) advertise
`bookmarks` alongside `stream` under `files/v1` (with selective legacy `hello`
downgrade in `render/nativeframe` when an older runtime rejects `bookmarks`).
macOS and Linux GPU omit `bookmarks` and continue to refuse bookmark requests
as unsupported. Both Windows renderers share the app-private bookmark store in
`render/internal/winhost` (`document_bookmarks.json` under the per-user app
data directory, written atomically with hardened DACLs and sharing-violation
retries via `internal/privatefile`).

`PickBookmark` opens the native `IFileOpenDialog` picker, checks leaf name,
UTF-8, extension, and `MaxBytes` bounds, opens the selected file with
`FILE_FLAG_OPEN_REPARSE_POINT` (refusing symlinks, junctions, directories,
NTFS alternate data streams, and non-disk handles), and stores an opaque random
ID (`bm-<32 hex>`, capped at 32 entries and 256 KiB) with its canonical path
and Windows file identity (`VolumeSerialNumber`, `FileIndexHigh`,
`FileIndexLow`). `ListBookmarks` probes live status (`active`, `revoked`,
`expired`) without reading file bytes. `ReopenBookmark` re-verifies canonical
path and file identity before streaming a bounded snapshot through `filebridge`
behind a cancellable progress dialog, excluding concurrent writers and renames
(`FILE_SHARE_READ`), updating stored size after in-place edits, and removing
stale entries on ACL revocation (`EffectDenied`/`revoked`) or deletion/identity
replacement (`EffectFailed`/`expired`). `ForgetBookmark` removes entries
atomically and reports `revoked`. Corrupt or tampered store files fail closed
without overwriting disk state, and raw OS paths never cross the wire. See
[persistent document bookmarks](../files-services.md#persistent-document-bookmarks).

Automated Go checks (`GOWORK=off`) cover `device/files` validation, `nativeui`
renderer and operation gating (`win32`, Windows `gpu`, and refusal on
non-advertising renderers), `render/nativeframe` advertisement, legacy `hello`
downgrade, and draft preservation, `render/internal/winhost` persistence,
restart reopen, in-place updates, deleted/replaced/directory/reparse-point/
symlink/ADS/ACL-revoked/oversized/extension-mismatch/forged-ID/corrupt-store/
capacity/concurrency cases, `render/windows` and `render/desktop` integration,
owner-loss rollback, progress cancellation, and zero wire path leakage,
`cmd/gofastr-native` inspect profile parity, and `GOOS=linux` / `GOOS=darwin`
cross-compilation. Interactive OS file picker dialog runs and Narrator
accessibility checks are **NOT RUN**.

## Android persistent document bookmarks

Native Android advertises `bookmarks` alongside `stream` under `files/v1` for
opaque persistent Storage Access Framework document bookmarks (`device/files`,
`nativeui`, and `render/android/DocumentBookmarks.java`). Explicit
non-committing screen actions can pick a document with a read-only persistable
URI grant, list stored bookmarks with live grant status without reading file
bytes, reopen a bookmarked document after an app restart as a bounded streamed
snapshot (`FileResult.Handle`), and forget a bookmark. Forgetting or pruning
the last bookmark for a URI releases its OS read grant. Host storage caps
bookmarks at 32 entries and 256 KiB, and keeps raw `content://` URIs inside the
Android adapter. Revoked grants and deleted documents report `revoked` or
`expired` without opening a partial stream. See
[persistent document bookmarks](../files-services.md#persistent-document-bookmarks)
and [Android document bookmarks](../android.md#document-bookmarks).

Go tests cover contract bounds, protocol negotiation, renderer and operation
gating, non-committing action enforcement, continuation refusal, `filebridge`
reopen streaming, revocation and expiry reporting, forget, and restart
persistence. Controlled JVM fixture tests compile unmodified
`DocumentBookmarks.java` against stubbed SAF/ContentResolver APIs and verify
pick-restart-reopen byte equality, grant revocation, deleted documents,
oversized rejection, preservation of bookmarks after failed store updates,
shared grant cleanup, picker owner loss before and after the provider result,
pause/dispose teardown, `admittedAction && foreground` gating, and legacy
`hello` downgrade. The native Android renderer compiles against the
Android SDK and generated Go bindings. The Android services smoke test was
**NOT RUN** because the installed emulator rejected a launch option.
Physical-device restart, SAF grant revocation on hardware, and TalkBack checks
are **NOT RUN**.

## Android folder import

Native Android offers [folder import](../files-services.md#import-a-folder-on-windows-or-android)
when the stream bridge is present and `ACTION_OPEN_DOCUMENT_TREE` resolves.
The worker queries at most four subdirectory levels and rejects trees over
8,192 entries. It checks each listing against the provider's row count
before copying, validates relative names and document IDs, and matches
extensions using Go's Unicode simple folding. It streams up to 32 matches
in relative name order. The private snapshot bridge enforces the requested
byte limits and discards interrupted batches. Tree URIs stay in Android.

Go tests cover Android protocol admission, receipt handling and snapshot
cleanup. JVM fixtures cover interrupted listings, Unicode extension filters,
unsafe and duplicate names, cycles, virtual documents, count and byte limits,
cancellation and late results.
The renderer compiles against the Android SDK with generated Go bindings.
Interactive emulator picker, physical Android device and TalkBack verification
are **NOT RUN**.

## Android multi-file streamed import

Native Android advertises `multi-import` alongside `stream` under `files/v1`
when `ACTION_OPEN_DOCUMENT` resolves, downgrading `multi-import` cleanly when
connecting to older Go bindings. `FileRequest.MultiPick` launches SAF
multi-selection with `EXTRA_ALLOW_MULTIPLE`, derives advisory `EXTRA_MIME_TYPES`
from `Extensions`, preserves `ClipData` picker order (with single-URI fallback),
revalidates leaf display names, extension suffixes, count, per-file byte limits,
and combined total byte budgets before and during sequential chunked streaming.
Copying starts when the activity resumes with the originating screen still
current. If the descriptor has no declared length, the importer checks the
bytes read against the provider's file size when available. An invalid or
truncated file cancels and releases the whole batch before `FinishMultiImport`.
The progress dialog supports cancellation during copy. Pausing during copy,
losing screen ownership, or disposing the activity also releases the batch. See
[import multiple files](../files-services.md#import-multiple-files).

Go tests cover `streambind.FinishMultiImport`, `nativeui` Android admission,
manifest queries, and synthetic inspect profile alignment. Controlled JDK 17
JVM checks exercise `MultiImport.java` and `StreamFiles.java`, the picker
result and resume through `Services`, and `GofastrActivity.connect` legacy
downgrade against stubbed Android APIs. The native Android renderer compiles
against the Android SDK and generated Go bindings. Android emulator runtime,
physical-device multi-file picker, and TalkBack checks are **NOT RUN**.

## Reusable camera controls component (Android and UIKit)

`extension/camera` adds the compiled `gofastr.camera/v1` component with bounded
`zoom`, `torch`, `focus`, and `exposure` controls, optional keyed navigation
actions, and a native Android Camera2 adapter (`GofastrCamera.java`,
`CameraControlState.java`, adapter API 2) without changing core packages.
Capability discovery checks `FEATURE_CAMERA_ANY` without opening camera
hardware or prompting for permissions and advertises `zoom`, `torch`, `focus`,
and `exposure`. The preview requires an exact match for the requested lens
facing. On API 30+ it uses `CONTROL_ZOOM_RATIO`, falling back to centered
`SCALER_CROP_REGION` on API 24–29. Point focus maps through the preview
texture and stream crop. Locked focus issues a one-shot trigger and reports
the result. Failed, aborted, or rejected triggers report a focus failure
while the preview keeps running. Cameras without flash report the torch as
unavailable. Exposure rounds and clamps EV compensation to hardware steps. Teardown
turns off the torch and releases Camera2 resources. A pending open keeps
its worker until Camera2 delivers the device or an error. Retired opens
cannot update the replacement preview. See [camera controls](../camera-controls.md).

Go tests cover `extensiontest.Check`, `extensionlint`, config/wire bounds, and
`nativeui` capability/operation negotiation. Controlled JVM tests verify
clamping, crop-region math, metering coordinates, EV step rounding, flash
availability, permission denial/grant, and teardown. Tests run the Camera2
adapter with controlled callbacks to cover replacement-session races, exact
lens selection, focus request sequences, and failed focus starts.
`GofastrCamera.java` and `CameraControlState.java` compiled against the
Android SDK and adapter API 2 via both `go test` and
`gofastr-native extension check --pkg ./extension/camera --java`.
Android emulator runtime execution, physical-device Camera2 preview and
zoom/torch/focus/exposure hardware verification, and TalkBack checks are
**NOT RUN**.

The UIKit adapter uses AVFoundation with the same four operations and keyed
actions. It checks the camera purpose and lens availability before requesting
permission, maps focus through the preview layer, and limits zoom, torch, and
exposure to device support. Still capture requests speed priority when the
device locks exposure. The bounded JPEG stays in memory for local review
until discard or teardown. Lens changes, scene deactivation, and
disposal retire the session and clear the preview. The macOS CI job includes
a Swift state test and an iOS SDK build with the UIKit renderer.
The iOS SDK build on Windows, iOS Simulator execution, physical iPhone camera
and lock behavior, locked low-light capture, and VoiceOver are **NOT RUN**.

## Health data service extension (`extension/health`)

`extension/health` provides the opt-in compiled `gofastr.health/v1` service
extension (adapter API 2) with per-type authorization (`status`, `authorize`),
bounded reads (`read`, <= 31 days, 1..64 records), and validated writes
(`write`) for `steps`, `heart-rate`, `weight`, and `sleep`, backed by a
zero-dependency native Android 14+ (API 34+) Health Connect adapter
(`GofastrHealth.java` and `HealthConnectPolicy.java`). The Android renderer
passes foreground action admission to the adapter before authorization.
The Android build requires an app-owned privacy policy activity and generates
the protected Health Connect alias. Capability discovery reports `unavailable`
on Android < 14 or when `HealthConnectManager` is absent.

UIKit provides read-only HealthKit access for the same four types. Apps
must supply the HealthKit entitlement and `NSHealthShareUsageDescription`.
HealthKit hides read decisions, so `status` and `authorize` report
`unavailable` for read scopes even when records are visible. Write scopes
are unavailable and writes return `unsupported`. Without an admitted action,
`authorize` settles as `cancelled` before the HealthKit prompt. See the
[HealthKit setup and read semantics](../health.md#uikit-healthkit-adapter).

Go tests verify extension contract registration (`extensiontest.Check` and
`extensionlint`), request and result validation across all four operations and
invalid bounds, and end-to-end `nativeui.NewWithExtensions` command admission.
JVM tests cover scope mapping, permission denial and revocation, write
settlement after pause, filtering heart-rate samples to the requested window,
heart-rate read dispatch across provider pages and its 16-page limit, and
builder inputs for weight and heart rate. Android SDK checks compile the adapter
and the app-owned activity and link the generated manifest.
Swift policy tests exercise request bounds, sample projection and cancellation.
A Go source contract check, which runs on any OS, covers the UIKit
admitted-action gate on `authorize`.
Go decodes the Swift results for a heart-rate point at the window start
and a sleep stage ending at the cutoff, both with fractional seconds.
The macOS job includes a HealthKit compilation check against the iOS SDK
and UIKit host. HealthKit authorization and reads on the iOS simulator and
a physical iPhone are **NOT RUN**. Android emulator runs, Health Connect
runtime, physical devices, TalkBack and VoiceOver are **NOT RUN**.

## Android USB and serial accessories extension

Apps can opt into `extension/usb` (`gofastr.usb/v1`, adapter API 2) through
`nativeui.NewWithExtensions`. The
Android `UsbManager` adapter (`GofastrUSB.java` and `USBPolicy.java`) checks
`FEATURE_USB_HOST` without prompting during discovery and exposes `discover`,
`open`, `write`, `read`, and `close`. Attached devices and open sessions use
opaque process-scoped identifiers (`usb-` and `usbs-`) rather than raw USB
serial numbers or system device paths, with bounded filters (1 to 8), devices
(up to 16), concurrent sessions (up to 4), bulk transfers (1 to 4096 bytes),
and timeouts (1 to 5000 ms, default 2000 ms). Opening requires a current
foreground action. Permission replies are tied to one request and device.
Pause closes established sessions. If pause cancels an open while Android is
opening the device, the worker closes any returned connection and skips the
interface claim. A grant received while paused waits for the requesting Activity
to resume. See
[USB and serial accessories](../usb-accessories.md).

Go tests verify the extension contract (`extensiontest.Check`,
`extensionlint.Static`), request/result validation bounds, unknown and
forbidden field rejection, and end-to-end `nativeui` admission through
`nativeuitest`. Controlled JVM tests cover the policy, permission replies and
receiver cleanup, detach delivery across rebinding, pause and resume, and
stale extension dispatch. Both adapter sources compile against the Android SDK
(`javac --release 11`) and pass `extension check --pkg ./extension/usb --java`.
Android emulator runs, physical USB OTG / serial accessory transfers, OS
permission dialogs, physical detach events, and TalkBack checks are **NOT RUN**.

## Android nearby peer discovery extension

`extension/nearby` adds an opt-in compiled service extension
(`gofastr.nearby/v1`, adapter API 2) for bounded foreground local-network
DNS-SD / mDNS peer discovery (`discover`), announcement (`advertise`), and
explicit teardown (`stop-advertise`) backed by Android `NsdManager` (API 24+,
using `registerServiceInfoCallback` on API 34+ with a serialized
`resolveService` fallback on API 24 through 33). Capability discovery checks
`NsdManager` availability without starting network discovery or advertising.
On Android 17 with target API 37 or later, discovery and advertising require
local network permission. The JVM tests cover denial, grant, screen departure
during a prompt and compatibility with older targets.
Peers use opaque process-scoped `peer-...` identifiers without exposing raw
MAC addresses or unvalidated hostnames, TXT attributes are bounded and
sanitized. Explicit actions on the current foreground screen own discovery and
advertising. Screen departure and foreground loss trigger teardown. An
advertisement stop reports success after Android confirms unregistration.
If Android reports an asynchronous unregistration failure, the stop fails and
the adapter releases the unusable listener so later screens can advertise. See
[nearby peer discovery](../nearby-peers.md).

Go tests verify `extensiontest.Check`, `extensionlint`, request and result
bounds, cross-operation field rejection, duplicate peer rejection, and
end-to-end `nativeui.NewWithExtensions` admission. JVM checks exercise the
policy and Android adapter with controlled callbacks, including stale dialog
cancellation, screen departure, late registration, unregistration retry,
recovery after Android removes a teardown listener, and service loss before
teardown. `GofastrNearby.java` and `NearbyPolicy.java`
compile against the Android SDK (`android.jar`) and renderer via `javac --release 11` and pass
`gofastr-native extension check --pkg ./extension/nearby --java`. Android
emulator runtime checks, physical-device Wi-Fi/LAN mDNS discovery and
advertising between two devices, and TalkBack and VoiceOver checks are **NOT RUN**.

## Watch companion extension (`gofastr.watch/v1`)

`extension/watch` provides an opt-in, zero-dependency compiled service
extension (`gofastr.watch/v1`, adapter API 2) for bounded watch companion
status, monotonic state-snapshot persistence, foreground messaging, and an
at-least-once 32-entry FIFO inbound inbox (`status`, `update-state`,
`send-message`, `next-message`, `acknowledge`). On iOS, `GofastrWatch.swift`
and `WatchCompanionPolicy.swift` implement `MobileServiceExtensionFactory` over
`WatchConnectivity`, checking `WCSession.isSupported()` without prompting,
persisting state and inbox entries in app-private storage, publishing bounded
state via `updateApplicationContext(_:)`, handling `WCSessionDelegate`
lifecycle and watch switches (`sessionDidDeactivate` re-activation), and
enforcing live foreground action authority for `send-message`. On Android,
`GofastrWatch.java` uses API 26+ `CompanionDeviceManager` for capability
discovery without prompting and persists state and inbox entries in app-private
`SharedPreferences`. An app transport must identify a watch before the Android
adapter reports pairing. Each send requires a live foreground screen action,
and loss of that authority cancels the send once. See
[watch companion](../watch-companion.md).

Go checks cover `extensiontest.Check`, `extensionlint.Static`, all five
operations, encoded request boundaries, payload/state/token/ID bounds, cross-operation field rejection, and
end-to-end `nativeui.NewWithExtensions` admission through `nativeuitest`.
Executable Swift tests compile and run unmodified `WatchCompanionPolicy.swift`
covering unsupported hardware, activation and reachability status, monotonic
state persistence and restart reload, `updateApplicationContext` delivery
reporting, foreground `send-message` authority, timeout and single-settlement
guards, fixed error mapping, `WCSessionDelegate` lifecycle and watch-switch
re-activation, inbound `didReceiveMessage`/`didReceiveApplicationContext`/`didReceiveUserInfo`
deduplication and 32-entry FIFO eviction, concurrent thread safety, and Go
`AcceptService` round-trip validation. Unmodified `GofastrWatch.swift` and
`WatchCompanionPolicy.swift` compile cleanly against the real Xcode iOS
Simulator SDK alongside the bundled UIKit renderer (`TestIOSWatchCompileAgainstSDK`).
Controlled JVM tests compile and run unmodified `WatchCompanionPolicy.java`
for status, monotonic state persistence and restart reload, stale-revision
rejection, reachable vs unreachable sends, timeout and single-settlement
guards, inbox peek/acknowledge/32-entry FIFO eviction, fixed transport failure
messages, and pause/owner-loss/dispose cancellation. A JVM test runs the Android
adapter with controlled Android classes to verify foreground action loss and
unconfirmed pairing for non-watch associations. Unmodified `GofastrWatch.java`
and `WatchCompanionPolicy.java` compile with `javac --release 11` against the
real Android SDK and bundled renderer, and `gofastr-native extension check --pkg ./extension/watch --java`
passes. Paired Apple Watch and watchOS Simulator live `WatchConnectivity`
delivery, physical iPhone+Watch, Android emulator watch service runs, physical
Wear OS, Wear Data Layer transport delivery, TalkBack, and VoiceOver checks
are **NOT RUN**.

## Car templates service extension (`gofastr.car/v1`)

`extension/car` provides a compiled service extension (`gofastr.car/v1`, adapter
API 2) for CarPlay and Android Auto distraction-optimized templates (`list`,
`grid`, `message`, `pane`), a 5-deep navigation stack (`status`, `set-root`,
`push`, `pop`, `pop-to-root`, `update`), session- and render-scoped callbacks,
top-template action-ID allowlist verification, opaque session/event IDs, and a
32-entry FIFO event inbox (`next-event`, `acknowledge`). On iOS,
`GofastrCar.swift` and `CarTemplatePolicy.swift` implement
`MobileServiceExtensionFactory` over Apple's `CarPlay` framework
(`CPListTemplate`, `CPGridTemplate`, `CPInformationTemplate`,
`CPInterfaceController`, `CPInterfaceControllerDelegate`, and
`GofastrCarPlaySceneDelegate` / host scene hooks) with main-thread CarPlay
dispatch, honest `unavailable` reporting when no CarPlay scene is connected,
post-disconnect inbox draining, optional action deduplication, and a permanent
`detached` tombstone on `teardown()`. Host apps supply the required
`com.apple.developer.carplay-*` entitlement and
`CPTemplateApplicationSceneSessionRoleApplication` scene configuration without
affecting non-CarPlay builds. On Android, `GofastrCar.java` and
`CarTemplatePolicy.java` compile against standard Android SDK API 24+ with zero
external dependencies and expose `GofastrCar.CarHostBridge` so host apps can
bind Android Auto's Car App Library without adding Play or Jetpack dependencies
to core. Startup discovery reads the configured bridge and `UiModeManager` to
report capability support and operation names in one snapshot. It never starts
a session or prompts. See [car templates](../car-templates.md).

Go tests cover all eight operations, all four template kinds, distraction
bounds, unknown/forbidden fields, opaque IDs, `extensiontest.Check`,
`extensionlint.Static`, and end-to-end `nativeui.NewWithExtensions` admission
via `nativeuitest`. Executable Swift tests compile and run unmodified
`CarTemplatePolicy.swift` on both macOS and Linux Swift covering capability
discovery, strict JSON request parsing, Go `unicode.IsSpace`/`unicode.IsControl`
and UTF-8 byte parity, all four template kinds, 5-deep stack transitions,
allowlist filtering and optional deduplication, head-unit back pops, 32-entry
FIFO inbox eviction, `CarPlaySessionBridge` connect/disconnect lifecycles,
reentrant disconnect/pop superseding, concurrent access, cancellation,
permanent `teardown()` tombstones, and Go `AcceptService`/`DecodeResult` wire
round-trips (`extension/car/car_test.go`, `extension/car/testdata/main.swift`).
Unmodified `GofastrCar.swift` and `CarTemplatePolicy.swift` compile cleanly
alongside the bundled UIKit renderer against the iOS Simulator SDK with
`-framework CarPlay` (`TestIOSCarCompileAgainstSDK`), and
`gofastr-native extension check --pkg ./extension/car` passes. A JVM suite runs
`CarTemplatePolicy.java` covering template validation, 5-deep stack limits,
lifecycle transitions, stale/unknown action-ID filtering, 32-entry FIFO inbox
eviction, and synchronous host disconnect and pop during stack changes. A JVM
test of the generated Android catalog covers stale callbacks with reused IDs,
bridge replacement, and exactly one terminal result when teardown supersedes
an in-flight request. The test checks that `status` passes the capability gate
outside car UI mode when projection drops before the host disconnect callback.
Go validates the returned disconnected snapshot. The catalog test also
connects projection during startup discovery. Go accepts the in-progress
handshake and a fresh handshake with all eight car operations.
`GofastrCar.java` and `CarTemplatePolicy.java` compile
against `android.jar` (`javac --release 11`)
and pass `gofastr-native extension check --pkg ./extension/car --java`.
Live CarPlay Simulator / head-unit interaction, physical iPhone+CarPlay
hardware, Android Auto Desktop Head Unit (DHU), physical Android Auto head-unit
hardware, and VoiceOver/TalkBack/rotary accessibility checks are **NOT RUN**.

## Wallet payments service extension (`gofastr.wallet/v1`)

`extension/wallet` adds an opt-in compiled service extension
(`gofastr.wallet/v1`, adapter API 2) for bounded wallet payment flows.
WebView settles as `unsupported`. UIKit uses PassKit for no-UI network
readiness and foreground Apple Pay checkout. The host must configure the
merchant ID and name in its app bundle and sign with the matching
`com.apple.developer.in-app-payments` entitlement. Swift builds exact
decimal summary items from bounded minor units. UIKit checks the initiating
action and foreground generation before presenting checkout. The host must
install `GofastrWallet.installAuthorizer` for checkout. Only processor approval
reports success to PassKit. Go receives the network and
`ProcessorAuthorized == true` after dismissal, with no reusable token.
Cancellation cannot erase an approval. On Android, `WalletPolicy.java` and
`GofastrWallet.java` compile with zero external dependencies against Android SDK
API 24+ and provide a **provider seam** (`GofastrWallet.installProvider(config, provider)`)
where the host app supplies the Google Play Services Wallet (`PaymentsClient`)
integration once before the activity starts (and must not swap it while a
payment is in flight).

Merchant, gateway, gateway parameters, and `test`/`production` environment are
fixed at registration time (`wallet.Config` in Go, `WalletPolicy.ProviderConfig`
on Android), not in runtime requests, and Android refuses a provider whose
`environment()` does not match `config.environment`. Wallet `pay` requires an
explicit foreground user action in both Go (`RequiresExplicitAction` on
`extension.Definition`, refusing continuations and file-drop replies) and
Android (`Services.run` passes `admittedAction && foreground` and screen
`owner` to `Extensions.ServiceFactory.perform`, settling unadmitted or
non-foreground `pay` requests as `cancelled`). Both Go and Java validate active
ISO 4217 currency codes with exact minor-unit exponents (`0`, `2`, `3`), format
decimal price strings deterministically (`FormatMinorAmount` /
`WalletPolicy.formatDecimalAmount`), validate ISO 3166-1 alpha-2 country codes,
and require line items to sum to `AmountMinor`. Both reject totals and line
items that Google Pay cannot represent exactly. Android gives the provider
a total price string with zero or two fractional digits. An in-flight
payment can complete after a host pause or stop. A finishing or destroyed
host, loss of the initiating screen, disposal, or timeout ends the request.
Completing Google Pay returns an opaque token for backend authorization
and capture. `Last4` is card data and apps should not persist it. See
[wallet payments](../wallet-payments.md).

Go tests cover request validation, registration, action admission, and
redaction. The JVM tests run the wallet policy and adapter against fake
providers. The adapter test runs the `Services.java` dispatch block in a
fixture with its own lifecycle methods. It checks the renderer's lifecycle
wiring in source. A separate test compiles the wallet adapter against an
installed Android SDK. Swift tests use doubles to exercise stale actions,
malformed tokens, processor approval and decline, errors, cancellation,
timeout and late replies. The macOS job compiles the adapter with the UIKit host when the
iOS simulator SDK is installed.
Android emulator runs, live Google Pay test-environment payment sheet runs,
live Apple Pay sandbox and simulator checkout, physical-device checks,
VoiceOver and TalkBack checks are
**NOT RUN**.

## Resumable file transfers extension

`extension/transfers` (`gofastr.transfers/v1`) provides an opt-in compiled
service extension (adapter API 2) for bounded, resumable in-process downloads
and uploads without modifying `nativeui` or core renderer packages. Apps select
`transfers.Definition()` explicitly and issue `enqueue`, `status`, `pause`,
`resume`, `cancel`, and `cleanup` requests bounded to 8 tracked transfers,
64 MiB per transfer, `https://`-only credential-free URLs, app-private relative
paths, and at most 8 custom headers filtered through a 13-header
forbidden-header denylist. On native Android, `GofastrTransfers.java` shares
one process-wide `TransferPolicy` per canonical storage root on two in-process
daemon worker threads while the app process is alive (not a foreground service
or system background job); work stops if the process is killed and pauses on
finishing teardown. A replacement waits for the old workers to exit before
opening the same storage root. Downloads stage into app-private `.part` files.
The adapter sends a saved strong `ETag` or qualifying `Last-Modified` as
`If-Range` only to the response URL that supplied it. A `206 Partial Content`
body must fill its declared range and reach a known total before promotion.
Downloads verify optional SHA-256 digests before atomic promotion and strip all
caller-supplied headers across cross-origin redirects. Uploads
restart cleanly from byte 0 on retry/resume because plain `PUT` has no server
offset-query protocol. `Authorization` headers are never persisted across
restarts (authenticated transfers must be re-enqueued after restart), while
non-`Authorization` headers and URLs are persisted in app-private
`checkpoints.dat`. `ConnectivityManager` metering is checked at start;
unmetered-only transfers remain `paused` until an explicit `resume` on an
eligible network. The manifest declares `INTERNET` and `ACCESS_NETWORK_STATE`.

On UIKit, `GofastrTransfers.swift` runs the same six operations on a serial
queue with ephemeral `URLSession` tasks. Downloads check actual bytes and
range boundaries, then checkpoint the verified size and SHA-256 before atomic
promotion. If interrupted during promotion, the adapter verifies the staged
file or destination against that checkpoint to finish the download. Uploads
send a verified private snapshot from byte zero. The adapter stores JSON
checkpoints under Application Support and drops authorization headers on disk.
Interrupted network requests pause for explicit resume or require a new
enqueue if they lost credentials. The macOS job includes a Swift
fixture with intercepted requests and an iOS SDK build with the UIKit host.
Live iOS Simulator and physical iPhone transfers are **NOT RUN**.
See [resumable transfers](../resumable-transfers.md).

CI-runnable Go and JDK checks verify `extensiontest.Check`,
`extensionlint.Static`, request/result validation, `nativeuitest` admission and
settlement, unmodified `TransferPolicy.java` (`TestAndroidTransferPolicyJVM`,
including short `206` bodies, changed redirect targets, byte-0 upload restart,
cross-origin header stripping, symlink confinement, and real-executor
stale-generation fence tests), and unmodified `GofastrTransfers.java` against
minimal Android stubs (`TestAndroidGofastrTransfersAdapterJVM`, including a
replacement waiting for workers during finishing teardown). The UIKit
Foundation checks cover cross-origin redirect header stripping, refused
`http://` and userinfo redirect targets, and resumed downloads of a changed
resource, including a `206` with no validator and a different total and a
`206` with a different `Last-Modified` and the same total. Android SDK
compilation (`TestAndroidTransfersCompileAgainstSDK` and
`gofastr-native extension check --pkg ./extension/transfers --java`) is
**NOT RUN**: CI installs no Android SDK. Android
emulator runtime execution, physical-device transfers, real HTTPS servers,
hardware network transitions, activity recreation on a device, and TalkBack
checks are **NOT RUN**.

## Android geocoding service extension

`extension/geocoding` provides the opt-in `gofastr.geocoding/v1` compiled
service extension for bounded `forward` and `reverse` geocoding using the
platform `android.location.Geocoder` without external dependencies or location
permissions. Forward query text and reverse coordinates are sent to the
platform geocoder backend (normally off-device over the network), so apps must
cover this in their privacy disclosures. Discovery checks `Geocoder.isPresent()`
without network access and reports `available` with `forward` and `reverse`, or
`unavailable` on devices without a geocoder backend. Lookups use API 33+
`Geocoder.GeocodeListener` on Android 13+ and `ExtensionHost.execute` on API
24–32, enforcing bounded queries and fields, finite coordinates, single active
lookup, single settlement, deadline timeouts, and late-callback suppression.
Pause, owner loss, and disposal settle the task as `cancelled` and discard late
replies. On API 24–32, the worker skips lookups that settle while queued.
`Geocoder` provides no way to recall a dispatched request. See
[geocoding](../geocoding.md).

Go checks cover `extensiontest.Check`, `extensionlint.Static`, request and
result bounds, coordinate and bounding-box validation, cross-operation field
rejection, zero-place completion, and `nativeuitest` admission. Executable JVM
checks in the Go test suite exercise unmodified `GeocodingPolicy.java` and
`GofastrGeocoding.java` across discovery, unavailable providers, request-key
validation, forward/reverse normalization, truncation, errors, timeouts,
single-settlement guards, stale-callback token fencing, and
pause/stop/destroy/activity-switch teardown. The adapter fixture also verifies
zero platform calls for API 24–32 lookups that settle before their workers run.
Unmodified `GofastrGeocoding.java` and `GeocodingPolicy.java` compiled locally
against Android SDK 36 and JDK 17 via `javac --release 11` and
`gofastr-native extension check --pkg ./extension/geocoding --java`. The root
CI log reports the package result and omits the individual SDK compile test
result. Android emulator runs, physical-device geocoding network/provider runs,
and TalkBack checks are **NOT RUN**.

## Android offline map tile packs

`extension/offlinemaps` (`gofastr.offlinemaps/v1`) provides a compiled service
extension (adapter API 2) for bounded offline raster map tile-pack storage on
native Android (`download`, `list`, `status`, `delete`, `clear`). Packs are
storage only for now: no renderer (including `extension/maps`) reads stored
packs yet. Go validation and `OfflineMapsPolicy.java` enforce opaque pack IDs
(`^mappack-[0-9a-f]{32}$`), strict credential-free HTTPS `{z}/{x}/{y}`
templates (no URL userinfo; query keys and IP/private hosts match
`extension/maps`), required attribution, deterministic Slippy Map tile counts
(`<= 512` tiles per pack, zoom `0..18`), per-tile (`<= 256 KiB`) and per-pack
(`<= 32 MiB`) byte budgets, at most 8 stored packs, PNG/JPEG/WebP magic-byte
checks, unmetered-by-default network gating, atomic `.tmp` staging serialized
with cancellation (staging cleanup runs when the worker next checks
cancellation, up to socket timeouts), deletion without following links, and
orphan `.tmp` sweeping on `clear`, including dangling symlinks.
`GofastrOfflineMaps.java` shares one process-wide `OfflineMapsPolicy` per
canonical app-private storage root, requires an admitted foreground action
(the explicit-action flag adapter API 2 passes to `perform`) and a resumed
hosting activity to start `download`, so continuations and deferred replies
settle as `cancelled`, and ties each lifecycle callback to its operation. Parsing, I/O and platform failures return fixed messages without
OS paths or tile coordinates. The adapter uses `ExtensionHost` and standard
Android API 24+ APIs. See [offline maps](../offline-maps.md).

Go tests cover manifest/lint contracts (`extensiontest.Check`,
`extensionlint.Static`), Slippy Map `TileCount` bounds, template/bounds/result
validation, all five request/result shapes, and `nativeui.NewWithExtensions`
admission through `nativeuitest`. CI-runnable JDK fixtures run unmodified
`OfflineMapsPolicy.java` (`TestAndroidOfflineMapsPolicyJVM`, including HTTPS/
no-redirect/200-only/size/cancel fetch guards, busy refusal, post-last-tile
cancel, commit-time `MAX_PACKS` recheck, metadata integrity, fixed I/O and
dependency error messages, and traversal refusal) and unmodified
`GofastrOfflineMaps.java` (`TestAndroidGofastrOfflineMapsAdapterJVM` against minimal Android stubs,
including process-wide policy sharing, resumed-activity gating, metered/offline
checks, operation-scoped pause/stop/destroy callbacks with delayed removal,
fixed messages for malformed bounds, missing keys, executor rejection and a
failed tile write (no storage path, pack ID or tile coordinate), and cleanup of
live and dangling symlinks). Local runs with Android SDK platform
`android-36` verified `TestAndroidOfflineMapsCompileAgainstSDK`
(`javac --release 11`) and `gofastr-native extension check --pkg
./extension/offlinemaps --java`. The compile test skips without an SDK
platform `android.jar`, and the package-level CI log does not show whether it
compiled or skipped. Android emulator runtime, physical-device
offline map pack downloads over real tile servers, hardware metered/unmetered
transitions, and TalkBack checks are **NOT RUN**.

## Media library extension (`gofastr.medialibrary/v1`)

The UIKit adapter supports all six read-only [media library](../media-library.md)
operations. PhotoKit reports limited access as `partial` and exposes selected
items through a synthetic album. The `--photo-library-usage` flag sets
`NSPhotoLibraryUsageDescription` for the first album prompt. Scoped multi-select
uses the system picker without a library grant. Private snapshots are bounded across
batches, and thumbnails are redrawn as JPEGs up to 512 pixels and 36 KiB.
Without an admitted action (the context the host passes to `perform`),
`pick-media` settles as `cancelled` before presenting the picker and
`list-albums` settles as `cancelled` instead of prompting; it still lists when
access is already granted. The `perform` overload without a context counts as
not admitted.
Swift policy checks cover request bounds, private copying, selection changes
while delivery is queued and retries after failed snapshot deletion. A Go
source contract check, which runs on any OS, covers the admitted-action gate.
The macOS
job compiles the adapter with the UIKit host when the iOS SDK is available.
Physical iPhone PhotoKit and limited-access testing, picker interaction and
VoiceOver are **NOT RUN**.

Native Android apps can compile in `extension/medialibrary`
([media library](../media-library.md)), an adapter API 2 service extension with
zero external Go or Android dependencies. It exposes `access-status`,
`list-albums`, `browse-album`, `thumbnail`, `pick-media`, and `release` over
standard Android API 24+ `ContentResolver` / `MediaStore` APIs, including
Android 14+ partial library access (`READ_MEDIA_VISUAL_USER_SELECTED`), without
modifying core `nativeui` or renderer packages. Raw OS paths and `content://`
URIs never cross the wire: album and item IDs use process-scoped HMAC-SHA256
opaque tokens shared process-wide across activity recreation, exported
thumbnails are bounded to 36 KiB / 512 px within `extension.MaxServiceResult`,
and I/O errors settle with fixed path-free messages. Operations require a
resumed hosting activity tracked through
`Application.ActivityLifecycleCallbacks`, and `ExtensionHost.choose` delivers
a single `Uri` per picker launch. Without an admitted action (the
explicit-action flag adapter API 2 passes to `perform`), `pick-media` settles
as `cancelled` before opening the picker and `list-albums` settles as
`cancelled` instead of prompting; read-only operations that never prompt still
run. WebView omits the adapter and settles
as `unsupported`.

Go checks cover `extensiontest.Check`, `extensionlint.Static`, request and
result validation/mutation guards, and `nativeui.NewWithExtensions` admission
through `nativeuitest`. CI-runnable standard-JDK fixtures verify unmodified
`MediaLibraryPolicy.java` and `GofastrMediaLibrary.java` (albums, pagination,
opaque ID isolation, API 24 thumbnail encoding, independent photo and video
prompts after a partial grant, permission narrowing, selected-row removal and
activity finish at final delivery, visibility check timeouts before and during
a provider query, off-thread cancellation and shared worker availability,
sticky pause cancellation, worker-only provider queries, picker failure and
cancellation, cursor and cumulative staging limits, process-wide policy
sharing, and the admitted-action gate through every `perform` overload).
Unmodified Java sources
compiled against local `android-36` `android.jar` (`--release 11`, **SKIPPED in CI** when no Android
SDK is installed) and passed `gofastr-native extension check --pkg
./extension/medialibrary --java`. Android emulator runtime, physical-device
`MediaStore` / scoped storage permissions, and TalkBack checks are **NOT RUN**.

## Terminal `nativeui` renderer (`render/tui`)

`render/tui` renders Go-authored `nativeui` screens in a terminal on top of
`render/nativeframe` and the `tui` module's retained view tree and widgets. It
speaks the versioned `nativeui` JSON command contract (`hello`, `open`,
`action`, `complete`, `checkpoint`, `leave`, `close`, `respond`,
`service-result`, `disconnect`) with renderer `"tui"`, advertises explicit
capabilities (`navigation/v1`, `editor/v1`, `drafts/v1`, `sheets/v1`,
`announcement/v1`, `presentation/v1`, `live/v1`, `table/v1`,
`sectioned-list/v1`, `list-reorder/v1`, `number-field/v1`, `secure-text-field/v1`, `slider/v1`,
`progress/v1`, `rich-text/v1`), and can retry `hello` with fewer capabilities
when the runtime recognizes `"tui"`. Runtimes that predate `"tui"` require an
app rebuild. The renderer advertises `clipboard/v1` (`write`/`read`) when host
clipboard callbacks or bounded OSC 52 writes are configured. Mouse selection
uses the same write opt-in and limits as the clipboard service. Live clipboard
operations require a terminal focus-gain report and stop on focus loss. See
[Terminal renderer](../tui-renderer.md).

Headless terminal-buffer tests in `render/tui` verified protocol negotiation,
capability advertisement, legacy downgrade, clean `disconnect`, busy gating,
focus cycling, disabled-row refusal, masked secure-text input, destructive and
multi-select presentations, clipboard/OSC 52 callbacks and background refusal,
unsupported service settlement, wide/narrow resize relayout, and end-to-end
multi-route flows on the real Notes and Gallery apps (list navigation, search,
paging, form validation, save, dirty-draft leave prompts, draft recovery across
reopen, sheets, tabs, tables, sectioned lists and row reordering). Linux PTY tests verified
clipboard focus updates through a consuming input hook, mouse copy opt-in and
focus checks, and terminal restoration before app cleanup on a disconnect
panic. Interactive real-TTY runs and screen-reader checks are **NOT RUN**.

## WebView shared collections

The WebView renderer (`render/webview`) advertises `table/v1`, `grid/v1`,
`sectioned-list/v1`, and `list-reorder/v1` as `available` in protocol `hello`
and in the synthetic `webview` inspect profile:

- **Sortable tables (`table/v1`)**: Semantic `<table>`, `<thead>`,
  `<th scope="col" aria-sort="none|ascending|descending">`, sortable header
  buttons cycling deterministic UTF-8 text and signed `int64` numeric order
  with stable source-order tie-breaks, disabled rows (`aria-disabled="true"`),
  single-row selection bound to `Selection.Key`, `Enter`/click activation for
  navigable enabled rows, empty-state messaging, and local sort/selection
  preservation across same-route refreshes (resetting on route change). A table
  refresh updates rows in place and replaces the page when the screen's content
  type, heading, or actions change.
- **Collection grids (`grid/v1`)**: Responsive CSS Grid
  (`repeat(auto-fill, minmax(...))`) bounded to the declared column limit
  (`1` to `6`), escaped plain-text tile cards with optional icon/media,
  subtitle, and badge metadata, `role="grid"` / `role="gridcell"` /
  `aria-selected`, multi-select honoring `SelectionMax` and disabled tiles,
  click/keyboard activation, and busy/modal gating.
- **Sectioned lists (`sectioned-list/v1`)**: Non-empty `List.Sections` rendered
  in declared order with semantic `<h3>` (`role="heading"`) section headings,
  empty sections omitted, flat-list rendering preserved when no sections are
  declared, and selection, row actions, disabled rows, search, and load-more
  preserved across sections.
- **List reordering (`list-reorder/v1`)**: Accessible **Move up** and **Move
  down** buttons per enabled row (no pointer-only drag dependency), disabled at
  boundaries, adjacent to disabled rows, or while busy/modal, submitting the
  exact `row` + `moveBefore`/`moveAfter` payload under `List.ReorderAction` and
  restoring focus to the moved row after refresh.

Go tests cover SSR HTML markup and escaping, HTTP JSON and form-urlencoded
action boundaries, `"webview"` protocol capability admission, Gallery routes
(`/gallery/table`, `/lists/grid`, `/lists/sections`, `/lists/reorder`), and
`inspect` profile alignment. Node tests (`node --test`) cover local table
sorting (UTF-8, full `int64` range, stable tie-breaks), `aria-sort` cycling,
same-route persistence vs route-change reset, grid selection caps and disabled
tiles, sectioned-list omission/selection, and reorder payloads, boundary/modal
gating, and focus restoration. Live WKWebView, Android WebView, and WebView2
browser runs and screen-reader (VoiceOver, TalkBack, NVDA) checks are
**NOT RUN**.

## Android store review handoff

Native Android screens can request an explicit, foreground
[store review handoff](../store-review.md) through `device/storereview` and
`store-review/v1` (`request`). Availability checks `PackageManager` for an
installed, enabled, exported store handler resolving `market://details?id=<own
package>` without prompting, and advertises `unavailable` with no operations
when no store handler is present. Admission requires a direct, non-committing
screen action (`Commit: false`) and refuses continuations. A completed outcome
reports `{ "handedOff": true }`, which confirms only that Android accepted the
store handoff and never proves prompt display or review submission.

Go checks cover `device/storereview` validation and acceptance, `nativeui`
capability discovery, non-committing action and continuation refusal, renderer
gating, sensitive/extra result rejection, and settlement/replay. Controlled
JVM checks cover `StoreReview.java` availability, own-package-only resolution,
`admittedAction && foreground` gating, launch failure handling, `Services.run`
dispatch, and `GofastrActivity.connect` legacy-hello fallback. The native
Android renderer compiled against the Android SDK and generated Go bindings,
and inspect profiles match renderer declarations. Android emulator runtime,
Play Store physical-device handoff, and TalkBack checks are **NOT RUN**.

## Android multi-page document scanning

Native Android builds can opt into multi-page camera
[document scanning](../android.md#document-scanning) with
`--android-document-scan` when camera access is enabled. The renderer
advertises `scan-document` alongside `stream` under `files/v1` when an
installed camera activity resolves `ACTION_IMAGE_CAPTURE` without requesting
camera permission during discovery. Each scan captures 1 to 8 pages through
private `TransferProvider` URIs, normalizes EXIF orientation and strips source
metadata, writes a multi-page PDF via `android.graphics.pdf.PdfDocument`, and
streams it back to Go as a bounded `files.Handle` (`scan.pdf`,
`application/pdf`, up to 16 MiB).

Go checks cover `device/files.DocumentScan` bounds and metadata validation,
`nativeui` capability/operation negotiation, explicit-action admission, PDF
header and byte-limit validation, settlement outcomes, protected-screen lock
revocation, CLI flag gating, and the Gallery demo. Controlled JVM fixtures
exercise `DocumentScan.java`, `DocumentScanPdf.java`, `Bounded.java`,
`Services.files` dispatch, and `GofastrActivity.connect` legacy-hello
compatibility, including permission prompts, multi-page capture, chunked PDF
streaming, swallowed write errors, pause, Back cancellation, owner loss, and
disposal. The native Android renderer compiles against the Android SDK and
generated Go bindings. Android emulator runtime and service smoke, physical
camera capture, device PDF rendering, and TalkBack checks are **NOT RUN**.

## Android app settings

An explicit Go screen action can open the host app's system details page.
The `app-settings/v1` capability advertises `open-app` when the Android
renderer finds a system handler. Discovery performs a package-manager query.
The typed result confirms handoff. Apps can read permission status with their
existing service operations after returning. See [app settings](../android.md#app-settings).

Go tests cover operation admission, result validation and draft preservation.
An executable Java check covers discovery, launch and failure outcomes.
The renderer compiles against the Android SDK and generated Go bindings.
The Android 14 emulator exited before boot. Emulator and physical-device
runtime checks and TalkBack acceptance: **NOT RUN**.

## Android Bluetooth LE discovery and GATT

Native Android builds can opt into [foreground BLE discovery and bounded GATT operations](../android.md#bluetooth-le-discovery)
(`scan`, `connect`, `disconnect`, `read`, `write`, and `read-notifications`) on
Android 12 and later (`--bluetooth-le`). Capability discovery does not request
permission. Device IDs (`ble-...`) and GATT session IDs (`bles-...`) are opaque
and scoped to the app process; raw Bluetooth MAC addresses never cross the
Go/Java boundary. Characteristics and notifications are capped at 512 bytes,
notification windows at 15 seconds / 32 events, and concurrent GATT sessions at
4. The renderer retires sessions when a read or write times out or is
cancelled. Notification reads hold their session until the matching CCCD
disable callback arrives, and close it if cleanup cannot be confirmed within
5 seconds. Pause and screen changes cancel pending replies from the previous
foreground session.

Go checks cover per-operation capability negotiation, the explicit GATT
capability, non-committing admission, request and result validation,
and one-shot outcomes. Controlled JVM provider checks cover filtered discovery,
API 31-32 and API 33+ GATT read/write/notify/indicate flows, `BLUETOOTH_SCAN`
and `BLUETOOTH_CONNECT` permission denial/revocation, unexpected disconnect,
timeout, cancellation, pause, owner loss, and disposal. Regressions also cover
callbacks arriving during a retry, a provider busy during CCCD writes, BLE
replies delivered after pause and resume on the same screen, and negotiation
with a scan-only peer. The renderer compiled against the Android SDK and
generated Go bindings. Android emulator runtime and service smoke, real BLE
peripheral hardware tests, physical-device acceptance, and TalkBack checks are
**NOT RUN**.

## Android local reminder actions

Native Android advertises `notification-actions/v1` alongside
`notifications/v1`. A scheduled local reminder may include up to three
`notifications.Action` buttons (matching Android's visible notification action
button limit), each with a unique token ID, plain label, and registered local
route. Actions persist across repeating deliveries and boot/update restores.
Each action opens its route through `GofastrActivity`'s guarded navigation path.
Android checks a per-delivery token before dismissing the displayed notification.
Ordinary taps use distinct immutable intents. Only inline replies use mutable
intents, pinned to an explicit launcher component and the app package. Native
renderers without `notification-actions/v1` reject reminders with actions as
`unsupported`.
The Android WebView shell also rejects reminders with actions.
See [local reminders](../android.md#local-reminders).

Native Android adds `inline-reply`, `badge-count`, and `attachment` under
`notifications/v1`.
`AppEvents.SubscribeNotificationReplies` receives the reminder ID, action ID,
registered route and bounded plain text on warm or cold entry. Android checks
the reply against the active delivery and records its token before queuing
the event. A matched submission dismisses the notification even when the
text is rejected. The custom count applies to one notification. Zero clears
that count. Launcher and channel settings determine whether a number, a dot
or no badge appears.

`notifications.Attachment` carries one bounded inline PNG or JPEG image (at
most 1 MiB, 2,048 pixels per edge, 4M pixels total) with optional plain
`AltText` (at most 200 UTF-8 bytes) for `notifications.Schedule`. `nativeui`
gates schedules with attachments on negotiated `notifications/v1` `attachment`
support (returning `unsupported` on UIKit, WebView, and desktop hosts) and
withholds image bytes until `complete` admission. Android stages validated
attachments atomically under app-private storage (`filesDir/gofastr-reminders/`)
with canonical path containment, stores only the filename reference alongside
reminder metadata, deletes obsolete files on reschedule, cancel, one-shot
delivery, and expired boot cleanup, retains staged files across repeating
occurrences and boot/update restores, and attaches `Notification.BigPictureStyle`
with bounded `inSampleSize` downsampling and API 31+ `setContentDescription`,
degrading gracefully to `BigTextStyle` if a staged file is missing or corrupt
at delivery time. Older Go runtimes downgrade `attachment` selectively during
`hello`.

Go checks cover `device/notifications` validation (including MIME/magic
mismatch, decompression-bomb dimensions, truncated images, and alt-text bounds),
`nativeui` capability and operation gating, route registration, settlement,
trace redaction, and `inspect` profile parity. Controlled JVM checks cover
`ReminderReceiver` validation, atomic staging and rollback, persistence,
reschedule/cancel/one-shot cleanup, repeating-reminder retention across
occurrences and boot/update restores, graceful missing/corrupt attachment
fallback, bounded `inSampleSize` `BigPictureStyle` delivery, API 30 vs API 31+
`setContentDescription` gating, Go-to-Java JSON wire round-trip, distinct
`PendingIntent` request codes, cold-launch (`onCreate`) and warm (`onNewIntent`)
action-route delivery, WebView attachment refusal, and `GofastrActivity.connect`
legacy-hello fallback. They also verify that external body and action intents
and taps from an older delivery cannot dismiss the current notification. Reply
fixtures check explicit intent targets, API 24 and 31 flag behavior, warm and
cold extraction, stale or altered actions, UTF-8 bounds, dismissal of rejected
submissions, duplicate delivery during delayed cancellation, recreation before
a route is saved, launches from history, badge counts and explicit zero.
The native Android renderer compiles against the Android SDK and generated Go
bindings. Live Android notification drawer rendering, Android emulator
runtime/service smoke, physical Android device scheduling, delivery, and
action-button taps, live warm and cold-launch inline replies, launcher badge
display, reboot restore on hardware, and TalkBack checks are **NOT RUN**.

## Android repeating reminders

Native Android advertises `repeating-notifications/v1`. A local reminder can
repeat every 24 hours or 7 days through the existing inexact alarm provider.
The device resolves the first local date and time. Repeats stay on that fixed
interval until the app cancels or replaces the identifier. See
[local reminders](../android.md#local-reminders).

Go checks cover request validation, capability admission and route registration.
The controlled Java checks cover permission denial, replacement, cancellation,
obsolete delivery and restore logic. The native renderer compiles against the
Android SDK and generated Go bindings. Emulator service smoke, device
scheduling and notification taps, reboot, and accessibility are **NOT RUN**.

## Android augmented reality

Native Android builds can opt into [ARCore](../android-ar.md) for a
camera-free availability check and local plane detection with one anchor.
The app can still run on an Android device without ARCore support.
Placement opens the AR screen only for an admitted action (the renderer's
`admittedAction && foreground && !disposed`); otherwise it settles as
`cancelled`. The availability check runs without one. JVM fixtures cover both
directions through every `perform` overload and the renderer's dispatch.
Place → Cancel on API 34: **NOT RUN** (ARCore could not open the camera).
An API 30 VirtualScene emulator verified Place → Cancel and intermittent
camera tracking. Successful emulator plane detection and anchor placement:
**NOT RUN**. Physical-device acceptance: **NOT RUN**.

## UIKit PNG and file clipboard

Native UIKit advertises `write`, `read-image`, `write-image`, `read-files`, and
`write-files` under `clipboard/v1`, with selective legacy `hello` downgrade
stripping rejected file operations first and then image operations for older Go
runtimes. Plain-text `read` remains unadvertised on UIKit, and iOS WKWebView
hosts remain text-write-only (omitting and refusing image and file operations as
`unsupported`). Both image operations are strictly PNG-only (`public.png`),
bounded to 1 MiB and 2048 pixels per side, validating PNG signature, chunk CRCs,
and IHDR dimensions before any ImageIO decode. `read-image` returns `unsupported`
without decoding for empty, text-only, JPEG, TIFF, HEIC, file-URL, or custom-UTI
pasteboards, and `denied` if `UIPasteboard` withholds data for a present
`public.png` item. `read-files` and `write-files` transfer 1–4 nonempty
documents up to 1 MiB combined decoded bytes using concrete `UTType` items plus
leaf-filename and media-type metadata via `UIPasteboard.general.setItems(_:options:)`
and `UIPasteboard.general.data(forPasteboardType:inItemSet:)`, without writing
or leaking OS file paths, rejecting `public.file-url`, directory, symlink,
alias, package, bundle, mixed, 0-byte, >4-item, and >1 MiB pasteboards as
`failed` and empty/plain-text/web-URL pasteboards as `unsupported` with zero
data reads. All image and file operations require an admitted foreground active
scene action (with Go refusing continuations and file drops); background or
unadmitted requests settle as `cancelled` without touching `UIPasteboard`.
Backgrounding invalidates pending admission replies and cancels an installed
image or file task. UIKit can materialize the full pasteboard representation
before the adapter applies the 1 MiB limit ahead of decoding and transfer.
Raw image and file bytes are omitted from pre-admission replies, traces, settled
action records, and write outcomes. See
[clipboard images](device-services.md#reading-and-copying-clipboard-images),
[clipboard files](device-services.md#reading-and-copying-clipboard-files), and
[UIKit services](../../render/ios/docs/services.md#sharing-and-clipboard).

Go runtime tests cover UIKit admission, unadvertised refusal, continuation and
file-drop refusal, WebView `unsupported` refusal, and binary image/file-byte
stripping across pre-admission replies, unsupported writes, settled replays, and
traces. Executable Swift fixtures cover selective and staged `hello` downgrade,
PNG and multi-file round trips verified against Go `device/sharing` contracts,
2048-pixel and 1 MiB boundaries, RFC 2045 parameter normalization, leaf-filename
sanitization and default-name synthesis (`clipboard-1.pdf` etc.), Go
`unicode.IsSpace` blank-name rejection, zero-read `unsupported` non-PNG/non-file
pasteboards, zero-read `failed` file-URL/symlink/directory/mixed/>4-item
pasteboards, non-mutating invalid write rejections, denied reads, WebView
refusal, and background/unadmitted/mid-flight cancellation against mock
pasteboard seams and Mac Catalyst UIKit lifecycle checks. Optimized iOS
Simulator library compilation/linking also passed with zero warnings in
`GofastrClipboard.swift`. Interactive iOS Simulator runs, physical iOS device
`UIPasteboard` paste-permission prompts ("Allow Paste"), cross-app paste, and
VoiceOver: **NOT RUN**.

## UIKit augmented reality service

The [UIKit AR service](../ios-ar.md) offers a camera-free ARKit availability
check and one local anchor on a detected surface. Placement opens only for an
admitted action in the foreground (the runner's `canPresent`); otherwise it
settles as `cancelled`, and the check still runs. The Swift executable checks
authorization, stale callbacks and cleanup before settlement. The example linked
with generated Go bindings for the iOS device and simulator SDKs. Interactive
iOS simulator acceptance: **NOT RUN**. Physical iOS placement, permissions,
interruption and camera reuse: **NOT RUN**. The [ARKit scene component](../arkit.md)
is available separately.

## Windows desktop renderer prototype

[Log Explorer](../../examples/logexplorer/) runs a Go-authored workspace
through the GoFastr host. The default Windows renderer draws the workspace
through DirectX. Stacks, split panes, text, buttons, select boxes, tables, and
detail panes can be nested in a Go view tree. Keys retain table scroll,
keyboard focus, and splitter positions across updates and reordering. A paint
node provides clipped custom drawing. The host offers Win32 controls for the
original workspace fields.

The DirectX renderer keeps layout in device-independent pixels and rasterizes
glyphs at the monitor's display scale. At 150% Windows scaling, the graphics
check matched the render buffer to the 1680 × 1050 client area. Windows
Graphics Capture showed sharper labels and editor text in Desktop Notes.

The deterministic model test and the Windows control test passed 500
updates with 50,000 appended rows. The Windows test checked the top row
and selected row at every update. The host test opened and closed a
window through the GoFastr lifecycle. The DirectX check drew a real
window with cgo disabled, verified the selected-row indicator by reading
the back buffer, and preserved the paused viewport as 50,000 rows arrived.
It also moved the table to the opposite pane mid-replay and verified a
custom paint node in the back buffer.

The Windows [Notes editor](../../examples/notes/) composes single-line and
multiline text fields and a checkbox. A switch is available to desktop views
through the same toggle API. Text fields support grapheme-aware movement,
selection, and clipboard actions. A Windows window check entered two lines,
toggled the pin, displayed missing-title validation, and saved through the
shared Notes service. The model test verified that edits made during a save
were preserved and recovered from the draft store. The Write and Details tabs,
Note actions menu, and discard confirmation use the shared desktop components.
The desktop command prevents two processes from opening the same data
directory. The draft store checks the expected revision before writing or
discarding a draft within the process.

The Windows amd64 DirectX window exposes its controls through UI Automation. A
separate client queried the Notes Title and Save controls, set the title using
the Value pattern, and saved the note using the Invoke pattern. A separate
cross-process check selected the Details tab and read the selection from its
tab group. It toggled Pin, expanded the Note actions menu, invoked its discard
item, and confirmed the draft discard. The dialog's cancel button received
focus and Save was absent from the modal accessibility tree. Screen-reader
speech acceptance is NOT RUN. Cross-monitor DPI transitions are NOT RUN.

The GPU renderer has a repeatable hidden-window benchmark
([logbench](../../examples/logexplorer/cmd/logbench/), cgo disabled): it
runs the real DirectX device without showing a window, so automated runs
do not disturb other GUI work. On one Windows 10 workstation, the 10 s
hidden replay drew 500 event-driven frames and measured Update+Draw p99 of
1.30 ms and fixture event to drawn frame p95 of 1.25 ms. It drew one frame
and used 0.31% process CPU over a five-second idle check. A visible replay
passed at 1,050,000 rows with an Update+Draw p99 of 3.00 ms and a fixture
event to drawn frame p95 of 2.00 ms. Readback hashes confirmed changes in the
rendered table in both runs. A separate six-second Windows Graphics Capture
sample recorded 302 distinct consecutive images with a 26.7 ms p95 interval
between image changes. Interactive mode times the focused window's input
poll through the end of Draw. A synthetic key message check produced five
input frames. Physical input-to-display latency is NOT RUN.

The opt-in `GOFASTR_DESKTOP_IME_TEST=1` check exercised synthetic Windows
messages through the real DirectX window, including commit, cancellation,
caret movement, and surrogate-pair input. Microsoft Japanese IME and Pinyin
were registered but disabled in the test account. Candidate selection with
an enabled Windows IME is NOT RUN.

## Linux GTK 4 renderer

`render/linux` draws `nativeui` screens with GTK 4 widgets in the app's
own process. This is steps 1 to 3 of the
[desktop renderers](desktop-renderers.md) plan: the build pipeline, a
window that draws lists, navigation, the title, actions and tabs,
editable forms with drafts, and list search, filters, paging, multiple
selection, sheets and presentations.
`build --platform linux --renderer native` writes the executable `<Exe>`,
and `run` starts it on a Linux computer.

GTK is reached through `purego` with no cgo. The renderer opens
`libgtk-4.so.1` with `dlopen` when the app starts, so the executable links
GTK dynamically, does not ship it, and builds with `CGO_ENABLED=0` on any
operating system. GOARCH comes from the environment. Signal handlers are
`purego` callbacks; `purego` can make only a fixed number of them, so each
kind of handler is made once and dispatches on its user data. Work that
finishes on another goroutine returns to the GTK thread through
`g_idle_add`. No cgo shim was needed. The window needs GTK 4.12 or newer
(`gtk_list_view_scroll_to`) and says so when it finds an older one.

The window, following the GNOME HIG:

- A `GtkApplicationWindow` with a `GtkHeaderBar`. The header bar shows the
  screen title, a Back button at the start, and the screen's actions at the
  end: actions with an icon are icon buttons with a tooltip and accessible
  name, a primary action without an icon is a text button with the
  `suggested-action` style, and the rest go in a `view-more-symbolic` menu
  button. Icons are freedesktop symbolic names from the Adwaita theme.
  A spinner shows while a request runs.
- Tabs in a `GtkStackSidebar` beside a `GtkStack` with a page for each
  tab. The sidebar was picked over a `GtkStackSwitcher`: a switcher takes
  the header bar's title, which shows the screen title here, and fits only
  a few short labels. The sidebar matches the macOS sidebar and the
  Windows navigation pane. It shows labels only, no icons.
- Lists as a `GtkListView` over a `GtkStringList`, with a title line and a
  dimmed detail line for each row. A single click or Enter opens a row
  (in a list with multiple selection, Enter or a double click); disabled
  rows do not. A new screen's list takes the keyboard focus on
  its first row. An empty list shows its empty text.
- Back and Alt+Left return. A shortcut controller in the capture phase
  sends Alt+Left to the `win.back` action, which the Back button uses too.
- The app ID names the `GApplication` when it is a valid one, so a second
  launch shows the running window.
- Data lives in `$XDG_DATA_HOME/<ID>`, or `~/.local/share/<ID>` when
  `XDG_DATA_HOME` is unset or relative.

`hello` names the renderer `gtk` and offers navigation, editor, drafts,
announcements, sheets, presentations, live updates, `clipboard/v1`
(`write`, plus `read` on Wayland), `open-url/v1` (`open`), `files/v1`
(with `stream` when a GTK file chooser is available),
`number-field/v1`, `secure-text-field/v1`, `slider/v1`, `progress/v1`,
`sectioned-list/v1`, `list-reorder/v1`, `table/v1`, `grid/v1`, and
`rich-text/v1` (with legacy `hello` downgrade in `render/nativeframe` when an
older Go runtime rejects the newer optional capabilities). Alerts and the leave
prompt use `GtkAlertDialog`. Steps 1 and 2 showed a dimmed notice above the screen
for what the window did not draw yet, and drew a `sheet` screen in place
of the window's screen; step 3 removed the notices and opens sheets in
their own window (see below).

### Clipboard and external URLs

`render/linux` implements `nativeframe.ServiceSurface` to advertise
`clipboard/v1` and `open-url/v1` (`open`) on the main window and modal
sheets. The synthetic `inspect --profile gtk` profile models the Wayland
operation set. X11 offers clipboard writes and URL handoffs:

- `clipboard/v1` `write` validates text (valid UTF-8, no NUL bytes, at
  most 64 KiB) before touching `GdkClipboard`, leaving the clipboard
  untouched on invalid input and clearing it via
  `gdk_clipboard_set_content(clipboard, NULL)` on an empty write.
- On Wayland, `clipboard/v1` `read` takes a GDK text stream and reads at most 64 KiB
  plus one byte, with a five-second deadline and cancellation on window or
  sheet close and shutdown. Clipboard reads and URL opens require an
  explicit screen action.
- `open-url/v1` `open` validates absolute `http://` and `https://` URLs
  with `device/links.Open.Validate()` before invoking a launcher. It
  prefers optional GTK 4.10+ `GtkUriLauncher` symbols looked up via
  `dlsym` with a 10 s deadline, and falls back to bounded `xdg-open <url>` execution (no
  shell, 10 s timeout, cancelled on owner close and shutdown) when
  `GtkUriLauncher` is absent or reports `G_IO_ERROR_NOT_SUPPORTED`.

Window and sheet close cancel a pending handoff or settle the outcome the
launcher has already reported. If the current draft is invalid, the
continuation uses the admitted values and the leave prompt can still keep
or discard the current draft.

Portable Go tests in `render/linux` and `render/nativeframe` cover the
`gtk` `hello` handshake, clipboard write/read bounds and error mapping,
external URL validation, `GtkUriLauncher` and `xdg-open` selection and
fallback, and draft preservation across main windows and modal sheets.
Close tests cover invalid drafts with the launcher still pending or after
it reports success, failure, or cancellation. Each result settles once.
Native GIO stream tests cover the byte limit, timeout, and owner cancellation.
A parser test runs the installed `xdg-open` with a stub browser. `inspect`
profile tests verify the synthetic `gtk` profile matches `render/linux`.
`go vet` and `render/linux` test builds passed for `linux/amd64` and
`linux/arm64` with `CGO_ENABLED=0`.

NOT RUN for Linux GTK 4 clipboard and external URLs:

- Live Linux Wayland and X11 GTK 4 desktop runs (copy/paste clipboard
  interoperability across applications, `GtkUriLauncher` portal/browser
  handoff, and `xdg-open` browser launch).
- Orca screen-reader checks for service status announcements and modal
  sheet focus restoration.

### Tables, collection grids and read-only rich text (GTK 4)

`render/linux` draws `table/v1`, `grid/v1` and `rich-text/v1` through purego
GTK 4 widgets (zero cgo) in both main panes and modal sheets:

- Sortable tables use a `GtkGrid` header bar with focusable sortable
  `GtkButton`s (`↑`/`↓` indicators and accessible sort-direction names) above a
  scrolled row list with single-row `GtkToggleButton` selection and Open
  buttons for navigable rows. Disabled rows are insensitive and refused; sort
  order and selection survive same-route refreshes and Back, and reset on route
  changes. Selection and sort updates keep keyboard focus on the same row or
  its Open button. Enter on a selected row opens its detail when declared.
- Collection grids use a responsive `GtkFlowBox` inside a scrolled viewport
  with plain-text title, subtitle and badge labels, optional list query
  controls, multi-select `GtkToggleButton`s bounded by `SelectionMax`, and Open
  buttons for navigable tiles. Selecting past the limit leaves the existing
  selection intact and resets the rejected toggle. Selection and refresh keep
  focus on the same tile or its Open button while the control remains available,
  including when a refresh changes the column count. Refresh also keeps focus
  in the search field when it has focus.
- Read-only rich text renders flat `TextSpan` runs in a selectable `GtkLabel`
  via `gtk_label_set_markup` after escaping XML/Pango characters so literal
  markup never injects tags and URLs are never auto-linked; text is cleared
  when absent or on teardown.

Portable unit tests in `render/linux/collections_query_test.go` and
`render/nativeframe/model_core_test.go` cover table sorting (UTF-8 text,
prefix ordering, signed `int64` numeric comparison with text fallback, stable
tie-breaks in both directions), header cycling, disabled/busy/modal gating,
grid column calculation, `SelectionMax`, stale-index safety, Pango markup
escaping, real Gallery routes (`/gallery/table`, `/lists/grid`,
`/gallery/rich-text`) through `nativeframe.Controller`, and legacy `hello`
downgrade. Synthetic inspect profiles match the renderer declaration, and
`GOOS=linux CGO_ENABLED=0` `go vet` and test binary compilation passed for both
`amd64` and `arm64`. The keyboard regression test covers Space selection in
a table and a searchable grid, a grid selection rejected at the limit,
and focus after sorting, refreshing or changing the column count. Enter
and keypad Enter each open a detail screen without tabs. Back restores
the sidebar, the active table tab and focus on the selected row.

GTK 4.14.5 crashed when the stack removed a page while the sidebar still
tracked it. The renderer now detaches the sidebar before replacing pages.
All 12 `TestGTK*` tests passed under Xvfb with an isolated AT-SPI bus and
`G_DEBUG=fatal-criticals` on Ubuntu 24.04 (GTK 4.14.5) and Debian trixie
(GTK 4.18.6), each on `amd64` and under `arm64` emulation with Cairo.
Interactive desktop runs on Wayland and X11, physical `arm64` hardware
and Orca screen-reader checks are **NOT RUN**.

Step 1 was checked in a Docker container, not on a Linux desktop: Debian trixie
(linux/arm64) with GTK 4.18.6, the Adwaita icon theme and
`librsvg2-common`, under Xvfb at 1280 × 800 with no window manager and a
D-Bus session bus. `go run ./cmd/gofastr-native build --platform linux --renderer native --pkg ./examples/notes/notesnative`
ran inside the container and built the executable. Three notes were saved
first through the controller and the command protocol. The window was
driven with `xdotool` key and mouse events and captured with
`import -window root`; the screenshots were looked at and are not
committed. They showed:

- the Notes list with three rows, the Notes, Files and Settings tabs in
  the sidebar, and the compose and info icon buttons and the More menu in
  the header bar;
- Down and Enter, and a mouse click, opened a note: the title changed to
  "Note", Back appeared, Share showed as an icon button, Done as a
  suggested text button, and the form's fields as text under the notice;
- Alt+Left and the Back button each returned to the list;
- clicking Settings and Files in the sidebar opened those tabs, and Notes
  returned; in Settings, Down and Enter opened Shared items;
- the More menu listed the screen's text actions, and its Behaviors item
  opened Behaviors;
- the info button opened About Notes, a sheet, in place with the notice
  and the sidebar disabled, and Alt+Left closed it;
- a second launch exited with status 0 and the first window stayed the
  only one;
- the window's close button ran `Stop` and the process exited with
  status 0. The app printed no GTK warnings or criticals.

Without `librsvg2-common` the Adwaita SVG icons draw as missing images;
desktop installs have it, and a minimal container does not.

The unit tests in `render/linux` map frames from the fixture app and from
hand-built frames to what the window shows, and check the data directory
and the icon names; they run on every operating system. `cmd/gofastr-native`
tests the dry-run plan, the generated main package and the refusal to run
off Linux. `go vet` for linux/amd64 and linux/arm64 passed on macOS.

An amd64 build was also checked. `GOARCH=amd64 go run ./cmd/gofastr-native build --platform linux ...`
on an arm64 Mac wrote a dynamically linked x86-64 executable. It ran in a
linux/amd64 Debian trixie container under emulation (GTK 4.18, Xvfb) with
the same three notes: the list drew, Down and Enter opened a note,
Alt+Left returned, the Settings tab opened, and closing the window exited
with status 0. Emulation is not an amd64 computer; a run on one is NOT
RUN.

NOT RUN:

- A Linux desktop session: GNOME, KDE or any window manager. The header
  bar decorations were client-side under bare Xvfb.
- Wayland. Only X11 (Xvfb) was used.
- Orca and the accessibility tree. The accessible names are set but were
  not read back.
- HiDPI scaling, dark style and high contrast.
- The Notes walkthrough on GTK older than 4.18. The 4.12 minimum comes
  from the API docs.

Known gaps: no master-detail in a wide window; Back focuses the list's
first row rather than the row that was open; no app icon, `.desktop` file
or packaging.

### Forms and drafts (step 2)

Form fields are GTK widgets, following the GNOME HIG:

- `text` is a `GtkEntry`, with the field's placeholder.
- `multiline` is a `GtkTextView` in a scrolled window. GTK has no
  placeholder for a text view, so a dimmed label over it shows the
  placeholder while it is empty. Tab leaves the text view rather than
  inserting a tab, so the Tab order follows the fields.
- `toggle` is a `GtkSwitch`, and `select` a `GtkDropDown`. A disabled
  option is listed only while it is the field's value; once the value
  moves to another option, the drop-down's list is rebuilt without it. The
  shared controller's `Edit` also refuses a select's disabled option, for
  every renderer. The runtime refuses a screen whose enabled select
  opens on a disabled option, but a kept draft can restore one that has
  been disabled since it was chosen.
- `date` and `time` are a `GtkMenuButton` showing the value, or the
  placeholder ("No date", "No time") when there is none. Its popover holds
  a `GtkCalendar` for a date, or hour and minute `GtkSpinButton`s for a
  time, a Set button, and a Clear button when the field is optional. The
  date shows in the locale's short form (`%x`); the time as 24-hour HH:MM.
  Opening and closing the popover changes nothing. Clicking a day other
  than the selected one sets the date, and changing a spin button sets the
  time. Set commits what the popover shows, which is how the day or hour
  it opened on is picked: GTK 4.18 emits no `day-selected` for a click on
  the day already selected.

A plain form has its labels in a column to the left of the controls. A
`document` form shows its title (in the `title-2` style) and body full
width with no visible label, and its detail fields in a `GtkExpander`
named by the form ("Note details" in Notes). A field's error shows in a
line under it in the `error` style, the control gets the `error` style
too, and a detail field's error opens the expander. The line under the
form shows the controller's status: the draft's state ("Unsaved changes ·
draft kept on this device", "Unsaved draft restored · tap Done to save"),
the failed action's message, or the form's own status. A disabled field is
insensitive and reports no edits.

Each control's accessible name is its label: `gtk_label_set_mnemonic_widget`
sets the labelled-by relation, a full-width field sets the label property,
and a date or time button is named "label, value". A required field sets
the required property. An error is the control's accessible description,
and the control's invalid state is set while it shows.

Every change goes to the controller's `Edit`, which checkpoints the buffer
250 ms after typing stops. The widgets are built when a form is shown, and
again only when its shape changes (fields, kinds, labels, options or
disabled states). A frame that echoes typing, a checkpoint or a failed save
updates the errors and the status line in place. Values are written into
the widgets only when the controller's form version changes, and then only
into a widget that shows something else, so the caret and an input
method's composition are left alone. A new form screen focuses its first
enabled empty text field (a new note's title), as the Win32 window does;
with none empty, its first enabled multiline field (a saved note's body),
and otherwise its first enabled field. An entry takes the focus without
selecting its text. The primary action
(Done or Save) is the header bar's suggested button. Leaving a form with
unsaved changes by Back, Alt+Left, another tab or the window's close button
asks the form's question in a `GtkAlertDialog`: Keep Editing (the default),
Keep Draft when the form keeps drafts, and Discard.

Checked in the same kind of container as step 1, not on a Linux desktop:
Debian trixie (linux/arm64), GTK 4.18, the Adwaita icon theme and
`librsvg2-common`, Xvfb at 1280 × 800 with no window manager, a D-Bus
session bus and the AT-SPI bus. `GOARCH=arm64 go run ./cmd/gofastr-native build --platform linux --renderer native --pkg ./examples/notes/notesnative`
built the executable on macOS, and it ran in the container with no saved
notes. The window was driven with `xdotool` key and mouse events and
captured with `import -window root`; the screenshots were looked at and are
not committed. The accessibility tree was read over AT-SPI with
`python3-gi` and `gir1.2-atspi-2.0`. They showed:

- New note opened an empty form with the caret in the title. Typing
  "Shopping list", four Left presses and "X" gave "Shopping Xlist": the
  caret stayed where it was while the checkpoints redrew the form. The
  status line changed to "Unsaved changes · draft kept on this device".
- Tab moved to the body. Two lines typed there, then Up, End and more text
  edited the first line in place. Tab and Space opened Note details. Space
  turned on Pinned; the Tag drop-down opened and Down, Down, Return chose
  Work; the date popover's calendar picked 24 December; the time popover's
  spin buttons set 02:45, and Clear emptied the date before it was picked
  again.
- Done saved the note: the list showed "Shopping Xlist" with "Pinned ·
  work", and the status line read "Note saved". Opening it again showed the
  saved values, including the date and time.
- With unsaved text, Alt+Left and the Back button asked "Keep your
  draft?" with Keep Editing, Keep Draft and Discard Changes. Keep Editing
  kept the text and the focus, and typing went on in the field. Keep Draft
  went back to the list, and the note then opened with the draft and
  "Unsaved draft restored · tap Done to save". Discard Changes went back,
  and the note then opened with its saved text.
- Choosing Files in the sidebar with unsaved text asked the same question.
  Keep Editing stayed on the note with Notes selected in the sidebar;
  Discard Changes opened Files.
- The window's close button with unsaved text asked the same question.
  Keep Editing left the window open. Keep Draft exited with status 0, and
  after a relaunch the note opened with the draft. Discard Changes exited
  with status 0, and after a relaunch the note opened with its saved title.
  A draft checkpointed before the process was killed was restored too.
- Done on an empty new note showed "Required." under the title, the entry
  in the error style, and the runtime's message on the status line. AT-SPI
  reported the title as a text named "Title" with the description
  "Required." and the required and invalid-entry states; the body was a
  text named "Note".
- A small app made for this check, and not committed, drew a plain form
  with every field kind and two disabled fields (a text field and a
  switch). AT-SPI named every control by its label, the date and time
  buttons "Due date, No date" and "Start time, No time", and reported both
  disabled fields without the sensitive state. Clicking the disabled field
  and typing left its value alone and the focus in the next field. Tab went
  through the enabled fields in order, then to the header bar's Save, then
  back to the first field, skipping the disabled ones. A one-character name
  showed the app's field error under the field; a valid save sent the
  disabled fields' values unchanged.
- The app printed no GTK warnings or criticals.

Under bare Xvfb, popovers have black corners where the theme's rounded
shadow would be, since there is no compositor, and the first time the date
popover opened it drew as a black square; opening it again drew the
calendar, and later empty and filled opens drew it too. Whether either
happens on a desktop with a compositor is NOT RUN.

The unit tests in `render/linux` map the fixture app's note editor and a
hand-built plain form to what the window draws: each field kind, labels,
placeholders, options, required, disabled, the document layout, field
errors and the draft notice. They edit every kind of field through the
controller and check that the form keeps its shape and version, so the
window leaves its widgets alone, and they check the focus choice and the
date and time wire format. They run on every operating system. `go vet`
for linux/amd64 and linux/arm64 passed on macOS.

After review, the date and time popovers stopped setting a value when
they open, a saved note focuses its body, and the controller refuses a
select's disabled option. These were checked again in a fresh container
of the same kind, with the small check app (a form with a draft) and
Notes:

- Opening an empty date and pressing Escape, and the same for a time,
  left both fields empty and the status line at the form's own status, so
  the form stayed clean.
- Clicking the day the calendar showed selected left the date empty. Set
  in the date popover then set it to that day and closed the popover, and
  the status line changed to "Unsaved changes". Clicking another day set
  it to that day at once.
- Set in the time popover set 00:00, the time it showed, and closed it.
- A save sent the picked date and time. The drop-down listed only the
  enabled options.
- In Notes, a saved note opened with the focus in its body (AT-SPI
  reported the focused text as "Note"), and typed text went there; a new
  note opened with the focus in its title.
- The first popover a run opened still drew as a black square under bare
  Xvfb, the drop-down's included; the next open drew it.

A select whose value is a disabled option on an enabled field was not
checked in the GTK window: the runtime refuses a screen that opens that
way ("Choose an available option."), and the run did not restore a draft
that holds one. The unit tests cover the refusal and the list the
drop-down shows.

NOT RUN for step 2:

- Typing through an input method (IBus or Fcitx) and its preedit text.
  The widgets are not touched while the person types, but no composition
  was driven.
- Orca. AT-SPI names, descriptions and states were read back, which is
  not a screen reader pass.
- A Linux desktop, Wayland, a window manager or compositor, and amd64.
  The alert dialog sat at the screen's corner because nothing placed it.
- Dark style, high contrast and HiDPI scaling of the form.

Known gaps for step 2: the form is not made insensitive while a request
runs. Return in an entry does not run the primary action, except in a
sheet (step 3). The time field
has no 12-hour display. A failed action's message on the status line is
dimmed like any other status. Typing after a leave is approved but before
the next screen opens is lost, as on macOS and Windows.

### Sheets, search and presentations (step 3)

Lists, following the GNOME HIG:

- A list with search has a `GtkSearchEntry` above it, named by the
  screen's placeholder ("Search your notes"). Every change goes to the
  controller's `Search`, which reads the list again 300 ms after typing
  stops. A frame that echoes the query writes the entry only when the
  entry does not have the focus and no typed text is waiting, so replies
  leave the text and the caret alone. Ctrl+F focuses the entry. Escape
  clears it; Escape in an empty entry moves to the list's first row, or
  closes the sheet the list is in.
- Filters sit in a bar between the search entry and the list: a select
  filter is a `GtkDropDown` after its label, which names it through the
  labelled-by relation, and a switch filter is a toggle button. A bar was
  picked over a filter popover: lists have a few filters, a bar keeps each
  current value in view and one Tab away, and a popover would hide what
  the list is filtered by.
- Paging is a Load More button under the list, insensitive while the page
  loads. The new rows are added to the end of the model, so the rows
  already there are not drawn again, and the focus goes to the first new
  row unless it moved elsewhere meanwhile. The list scrolls to that row
  again once the next frame is painted, since a scroll made before the new
  rows are laid out stops one row short.
- A list with multiple selection uses `GtkMultiSelection` with a check
  button in each row, named "Select" and the row's title. The list has the
  multi-selectable accessible property. A click on a check button or a
  Ctrl+click adds or removes a row; a plain click and the arrow keys select
  as in other GTK lists. Enter or a double click opens a row. The check
  buttons are not focusable, so Tab and the arrow keys move between rows.
  Each change goes to the controller's `Select`, which refuses a pick past
  the list's maximum and says so on the status line; the window then shows
  the controller's picks again. The list's actions receive the picked IDs.
- A list read again for a search, a filter, a sort, a page or an action
  keeps its widgets: when the new list has the same route and the same
  shape, the window updates the rows, the selection and the filter values
  in place, so the search entry and the filters keep the focus, and the
  controller keeps the picks for rows still listed. For this,
  `nativeframe.PaneView` gained a `Route` field.

Sheets:

- A `sheet` screen opens a modal `GtkWindow` with the dialog accessible
  role, transient for the main window and destroyed with it. libadwaita's
  dialogs were not used, since that would add an LGPL dependency. The
  sheet's header bar has no window buttons. At its start are the dismiss
  button (the screen's dismiss label, or Close) and Back when the sheet has
  screens of its own; at its end are the sheet's actions, the primary one
  in the `suggested-action` style. The primary action is the window's
  default, so Enter in a one-line field runs it. The content is drawn by
  the same list and form code as the main window, with a status line
  under it.
- Escape and the dismiss button close the sheet through the controller's
  `CloseSheet`, which first asks the leave question when the form has
  unsaved changes. Alt+Left goes back within the sheet. Ctrl+F focuses the
  sheet's search entry.
- The main window stays drawn behind the sheet, with the sidebar
  insensitive.
- A new sheet focuses its first empty field or its list's first row. A
  sheet with neither focuses its suggested action, else Back or the dismiss
  button, rather than its first selectable text.
- When a `GtkAlertDialog` (the leave question or an alert) is answered,
  the window that asked is presented again.

Presentations:

- A presentation opens a modal window with the alert-dialog accessible
  role over the top window. It shows the title in its header bar, the
  message, the runtime's warning in the `error` style when an answer was
  refused, the options as check buttons (multiple) or radio buttons
  (single), and a row of buttons. The cancel button comes first, as in
  GNOME dialogs. A destructive choice has the `destructive-action` style,
  and the default choice the `suggested-action` style. `GtkAlertDialog`
  was not used: it has no place for options or a warning, and one kind of
  window for every presentation keeps them alike.
- A cancellable presentation has a close button, and Escape answers it
  with the cancel choice. One that is not cancellable has neither, and
  Escape does nothing. A presentation with no safe default has no default
  button, so Enter answers nothing; the focus goes to its first enabled
  option, or to no widget when it has none. This matches the Windows
  `checkDialog`.

Checked in the same kind of container as steps 1 and 2, not on a Linux
desktop: Debian trixie (linux/arm64), GTK 4.18, the Adwaita icon theme
and `librsvg2-common`, Xvfb at 1280 × 800 with no window manager, a D-Bus
session bus and the AT-SPI bus. The executables were built on macOS with
`GOARCH=arm64 go run ./cmd/gofastr-native build --platform linux --renderer native`.
The windows were driven with `xdotool` key and mouse events and captured
with `import -window root`; the screenshots were looked at and are not
committed. The accessibility tree was read over AT-SPI with `python3-gi`
and `gir1.2-atspi-2.0`.

Notes, with 14 notes saved first through the controller:

- The list showed the search entry, the filter bar (View, Filter by tag
  and Sort), a check button in each row, Load More, and "10 notes shown ·
  Stored on this device · More available" under it.
- Ctrl+F focused the search entry. "Garden" narrowed the list to two
  notes and "Garden pl" to one. Two Left presses, "Z", a pause and "Q" gave
  "Garden ZQpl": the caret stayed put while the replies redrew the list.
  Escape cleared the entry and the list came back; a second Escape moved
  the focus to the first row.
- Sort set to Title reordered the list and kept the selected note
  selected.
- Load More showed all 14 notes, hid the button, kept the selection, and
  moved the focus to the first new row with the list scrolled to show it.
- A click on a check button selected a note and a Ctrl+click added
  another, three in all. Tag selected in the More menu opened "Tag selected
  notes": AT-SPI reported an alert that is modal, with the message, radio
  buttons for No tag, Ideas, Work and Personal, and "Shared (not
  configured)" disabled. Work and Apply tagged the three notes, the status
  line read "Notes updated · 3 changed", and the three stayed selected.
- The info button opened About Notes: a modal window with the dialog role,
  Close at the start and Done focused at the end. Nothing placed the sheet,
  so it covered the window's corner; moved aside with `xdotool`, it showed
  the list drawn behind it and the sidebar dimmed. Escape closed it and the
  focus went back to the info button.
- AT-SPI named the search entry "Search your notes" and the drop-downs
  View, Filter by tag and Sort; reported the list as multi-selectable,
  each check box as "Select" and the note's title with its checked state,
  and the focused row as focused and selected.

A small app made for this check, and not committed: a list of three items
with at most two picked, an Add item action opening a sheet with a
required Name field, and Erase, a presentation with two destructive
choices, no cancel, and a single choice among three options, one of them
disabled.

- Alpha and Beta were picked; picking Gamma was refused with "You can
  select up to 2 items." on the status line, and Gamma stayed unchecked.
  Count selected received `["alpha","beta"]`.
- Erase opened an alert with no close button, both buttons in the
  destructive style, no option picked, and the focus on the first option.
  Escape did nothing. Enter picked that option and answered nothing.
  Picking Beta and Erase answered "erase" with "b".
- Add item opened "New item", a modal window with the dialog role, Cancel
  at the start, Add as the suggested action, and the caret in Name. Add
  and Enter with Name empty each showed "Required." under the field.
- Typing a name and pressing Escape asked "Discard your changes?" with
  Keep Editing focused. Keep Editing kept the text, and further typing
  went into the field. Cancel asked the same question, and Discard Changes
  closed the sheet with the focus back on the Add item button.
- Add, and later Enter in Name, saved: the sheet closed, the new item was
  listed, the picks stayed, and the status line read "Added" and the name.

The gallery:

- Multiple selection showed check buttons with Gray disabled. Three picks
  were refused by the runtime: the dialog came back with the warning
  "behavior: choose the required number of options" and the three picks.
  Two picks answered "You chose choose. Selected: green, red." Escape
  closed the dialog when it was opened again.
- Sheet and dismiss opened a sheet with only text, and its Dismiss button
  had the focus. Enter dismissed it and the focus went back to Open sheet.
- No app printed GTK warnings or criticals.

The run found four problems, fixed and checked again before this was
written: Load More scrolled one row short of the first new row; after Keep
Editing in a sheet the keyboard went nowhere, because under bare Xvfb
nothing gave the sheet its focus back; a sheet with only text focused its
label, which selected all of the text; and Enter in a sheet's field did
not run the primary action.

The unit tests in `render/linux` map frames from the fixture app and
hand-built frames to what the window draws: the search entry and its
value, filters with their labels and values, Load More and its loading
state, multiple selection and its picks, a sheet over the list with the
sidebar locked, and presentations, including one with no safe default.
They check that a list read again for a new query keeps its shape, so the
window keeps its widgets; how new rows are spliced into the model; and
that a sheet's Next, Back, leave question and primary action go through
the controller. They run on every operating system. `go vet` for
linux/amd64 and linux/arm64 passed on macOS.

NOT RUN for step 3:

- A Linux desktop, a window manager or compositor, and Wayland. Sheets and
  dialogs sat at the screen's corner because nothing placed them; centring
  over the main window is the window manager's job and was not seen.
- Orca. AT-SPI roles, names and states were read back, which is not a
  screen reader pass.
- amd64. Step 3 ran only on linux/arm64.
- Typing in the search entry through an input method.
- Dark style, high contrast and HiDPI scaling.
- GTK older than 4.18.

Known gaps for step 3: the filter bar does not wrap, so a narrow window or
many filters clip it. Under bare Xvfb the first popover a run opens (a
drop-down's included) still draws as a black square, and the next open
draws it. Load More is a button under the list, not a row in it. The
runtime's warning shows as it comes ("behavior: …"). There is no
master-detail in a wide window.

### Streamed files (`files/v1`)

`render/linux` implements bounded (`Pick`, `Export`) and streamed (`StreamPick`,
`StreamExport`) file operations through `render/internal/hostfiles` and
`internal/filebridge`, using `purego` without cgo:

- The renderer requires GTK 4.12 or later. It binds the portal-capable
  `GtkFileDialog` and falls back to `GtkFileChooserNative` when the
  `GtkFileDialog` symbols are absent. If neither binding is available,
  `files/v1` and its `stream` and `drop` operations are omitted from `hello`.
- Dialogs and the modal cancellable copy dialog attach to the active owning
  `GtkWindow` (main window or open modal sheet). `Pick`/`StreamPick` maps
  lowercase `Extensions` to a `GtkFileFilter`; `Export`/`StreamExport` sets
  the suggested filename and writes atomically through a sibling temporary
  file before rename.
- Open checks `os.Lstat` and `O_NOFOLLOW | O_NONBLOCK` on Unix, refusing
  symlinks, non-regular files and oversized inputs before streaming; raw OS
  paths never cross command JSON or errors.
- A main window close or sheet dismissal cancels the active chooser or copy
  and settles the file result before checking for unsaved drafts. Both Save
  paths preserve the destination if cancellation wins before the final rename.
  Teardown releases the chooser references and joins the file workers. A late
  chooser callback cannot deliver an answer to a later window.
- `render/nativeframe` retries `hello` without `operations` only when the app
  rejects the command during decoding.

Portable tests in `render/linux`, `render/nativeframe`,
`render/internal/hostfiles` and `nativeui` cover file transfers and controller
close requests. Handshake tests cover legacy rejection and replies lost or
malformed after admission. A Linux test replaces the GTK bindings with test
functions and checks reference release and callbacks delivered after teardown.
`cmd/gofastr-native` checks the `gtk` synthetic profile against the renderer
declaration. Linux vet and test builds use `CGO_ENABLED=0`.

NOT RUN for Linux GTK 4 streamed files:

- Live Linux GTK 4 desktop runs (Wayland and X11, including XDG Desktop Portal
  Open and Save dialogs).
- Fallback dialogs using `GtkFileChooserNative` when a supported GTK runtime
  lacks the `GtkFileDialog` symbols.
- Orca screen-reader checks on the file dialogs and copy progress dialog.

### GTK file drops

A screen with `FileDropAction` can receive one local file on the active
pane or sheet. A copy-only `GtkDropTarget` accepts native `GdkFileList`
offers. A `GtkDropTargetAsync` reads at most 16 KiB plus one overflow byte
for `text/uri-list` and cancels the read after five seconds.
For raw `text/uri-list` offers, the renderer checks the original URI for
traversal and accepts only an empty authority or ASCII `localhost` in any
letter case. GTK delivers native `GFile` offers already normalized, so the
renderer can check only the resulting URI.
Busy windows, covered panes, unresolved saves and stale editor revisions
cannot start an import.
After the runtime admits the action and issues a `StreamPick` ticket, the
Open worker checks the regular file, extension and byte limit and copies
the input into a private snapshot. The app receives a handle.

On linux/amd64 under Xvfb, a GTK drag source delivered both formats on
Ubuntu 24.04 (GTK 4.14.5) and Debian trixie (GTK 4.18.6). The test rejected
multi-file and invalid offers, exercised the byte limit, and checked with
weak references that both controllers were released. The renderer suite
ran with Cairo, AT-SPI and fatal criticals.

External file-manager drops on Wayland and X11 desktops and Orca checks
are **NOT RUN**.

### GTK secondary windows

GTK negotiates `secondary-windows/v1`. If an older runtime rejects that
capability as invalid, GTK retries without it and opens the primary
window in single-window mode. A declared `Action.WindowRoute`
opens a separate window or brings its existing window forward. The limit
is eight secondary windows, including opens in progress. Each controller
has its own runtime connection and navigation stack. Open connections
retain their sessions across idle timeouts. Closing any window leaves the
others running, including when the primary closes first.

Portable tests cover the limit, route reuse, the negotiated capability,
draft ownership and recovery, and repeated close requests with a pending
or unconfirmed save. The full `render/linux` suite passed on linux/amd64
under Xvfb and D-Bus with Cairo, AT-SPI and `G_DEBUG=fatal-criticals` on
Ubuntu 24.04 (GTK 4.14.5) and Debian trixie (GTK 4.18.6). Neither run
emitted GTK warnings or criticals. The multi-window test edited two forms,
opened a third window and a sheet from a secondary window, and checked
Keep Editing and Discard Changes on the owning window. Weak references
confirmed release of the window, content box, four actions and both drop
controllers across repeated closes. The last close left no runtime
connections or sessions and stopped the app once.

The GTK close test clears a required URL while a simulated launcher is
running. After a successful handoff, closing settles the result once.
Keep Editing preserves the empty field and Discard Changes closes the
window on the next attempt.

Multi-window interaction with a desktop window manager on Wayland or X11
and Orca checks are **NOT RUN**.

### GTK attachment cards and previews

GTK advertises `gofastr.media/v1` in `hello.components` independently of
the file chooser. Main panes and sheets render both the shared screen
fields and registered media components. File rows show a category icon,
name, type and size. Only linked rows and thumbnails become buttons.
The controller checks the displayed pane and item key, checkpoints a
dirty editor before opening a sheet, and keeps navigation inside an
existing sheet. A media refresh leaves the editor widgets in place.

Text previews are selectable plain text. GTK loads one bounded JPEG
per idle callback and copies decoded pixels into a `GdkMemoryTexture`.
Thumbnails fit within 128 pixels per edge and the first image of a
detail preview fits within 640. If decoding fails, the visible text and
the linked button's accessible name both include the alternative text
and “preview unavailable”. Removing a panel disconnects its buttons
and cancels pending image work. PDF rendering and audio playback remain
unavailable.

The full `render/linux` suite passed on linux/amd64 under Xvfb with
an isolated D-Bus session, AT-SPI and `G_DEBUG=fatal-criticals` on Ubuntu
24.04 (GTK 4.14.5) and Debian trixie (GTK 4.18.6). Neither run emitted
GTK warnings or criticals. The attachment test checked texture dimensions,
alternative text, the accessible name after a truncated JPEG, literal
selectable text, navigation inside a sheet, editor preservation and
teardown with an image still queued. Weak notifications confirmed that
all 30 actions finalized across ten sheet open and close cycles.

Live Wayland and X11 desktop sessions and Orca checks are **NOT RUN**.

### Number, secure-text, slider, and progress controls

`render/linux` advertises `number-field/v1`, `secure-text-field/v1`,
`slider/v1`, and `progress/v1` via purego GTK 4 bindings with zero cgo:

- `number-field/v1` renders as a `GtkEntry` with a decimal-capable input
  purpose, including for ranges such as `[0, 1]`. Only a range fixed to one
  non-negative whole number requests a digits-only keyboard. Number fields
  support disabled and read-only states, inline errors, and live drafts.
- `secure-text-field/v1` uses `GtkPasswordEntry` with private input hints
  and a Show/Hide toggle. The entry buffer contains only mask characters.
  Show draws the plaintext without exposing it through AT-SPI or the
  clipboard. Returning to edit re-masks the value. Navigation, window
  hide or deactivation, action submission, and reset also re-mask it.
  Disabled and read-only fields cannot be revealed. Leaving the screen or
  closing the window clears the field. `render/nativeframe` keeps secure
  values out of checkpoints and drafts.
- `slider/v1` renders as a horizontal `GtkScale` (`gtk_scale_new_with_range`)
  paired with a formatted value readout label, deterministically clamping and
  snapping to exact step increments (ties toward Max), respecting disabled,
  busy, and modal gating, and emitting exact wire value strings.
- `progress/v1` renders `Screen.Progress` above the pane content as a
  non-focusable `GtkProgressBar` with a plain-text label and accessible name,
  clamped to `[0.0, 1.0]` for determinate progress, pulsing on a GTK timer for
  indeterminate progress, updating in place without rebuilding the pane, and
  hidden cleanly when absent.

Portable Go unit and controller tests in `render/linux` and
`render/nativeframe` verify input-purpose selection, slider clamping/snapping/
formatting/gating, progress clamping/indeterminate/clearing, secure-field
visibility/re-masking state transitions, Gallery `/gallery/number`,
`/gallery/secure-text`, `/gallery/slider`, and `/gallery/progress` screens
(including on-disk verification that secrets never leak into drafts or
checkpoints), custom read-only screens, and legacy `hello` downgrade.
Synthetic `inspect` profiles match renderer declarations and open all four
Gallery control screens under `gtk`. Cross-compiled `GOOS=linux CGO_ENABLED=0`
`go vet` and `go test -c` pass.

The GTK 4.14 regression test ran under Xvfb with an isolated AT-SPI bus.
It checked the password role, text queries and events, native copy and cut,
Unicode editing, focus, and clearing. The AT-SPI test reproduced plaintext
queries on the previous renderer.

NOT RUN for Linux GTK 4 form and status controls:

- Interactive Linux desktop runs on Wayland and X11.
- Input-method (IBus/Fcitx) composition and on-screen keyboard input.
- Orca screen-reader accessibility checks.

### Sectioned lists

Native Android, UIKit, AppKit, Win32, Windows GPU, Linux GTK 4, WebView and
TUI advertise `sectioned-list/v1`. AppKit renders
non-selectable `NSTableView` group headers, omits empty sections, and preserves
selection and keyboard focus by stable row ID across section reorders and
cross-section moves.
UIKit renders
non-empty sections in its inset-grouped table with plain-text Dynamic Type
headers (`.header` VoiceOver trait, omitting empty section headers), preserves
flat lists when no sections are declared, and keeps selection, row actions,
and scroll anchors across sections and refreshes. UIKit `hello` selectively
downgrades `sectioned-list/v1` when an older Go runtime rejects it. A pending
cold link opens only when the negotiated capabilities satisfy its requirements.
Win32 uses native
list-view groups. Windows GPU exposes read-only heading nodes and scrolls
the keyed row controls with their headers. Linux GTK 4 uses
`GtkListView` section headers with the heading accessible role and keeps
only rows in the selection model. It omits empty sections and exposes
per-row action menus (`Actions for <title>`). These desktop renderers keep selection and
focus aligned with row identity when sections reorder. AppKit and Win32 offer row actions in a
context menu; Windows GPU and Linux GTK 4 offer them next to the row.
Native Android renders declared non-empty sections in
order, marks section headers as accessibility headings on API 28+ (safe no-op on
API 24–27), keeps selection by stable row ID, prunes removed or disabled
selections, and restores keyboard and accessibility focus by row ID and control
across section reorders and moves. It offers swipe rails and a row actions menu. See the
[sectioned list contract](component-contracts.md#sectioned-lists),
[UIKit components](../../render/ios/docs/components.md), and the
Gallery's **Sectioned list**.

Gallery's **Device → Capability matrix** uses sections for the negotiated
renderer, support counts and three groups of features. Legacy connections
and renderers without section support get the same searchable rows in a
flat list. **Controls → Simulated unknown save** uses a blocking alert with
a single **Reset demo** choice. It returns to Controls so the next attempt
opens a fresh screen instance. Real unknown commits retain their existing
retry and navigation guards.

The hidden Win32 fixture read the native group names and tested keyboard
navigation and row menus. Portable GPU tests check heading roles, row actions,
keyboard boundaries, and selection and focus after a reorder. Windows GPU
reports the selected row through UI Automation's ItemStatus property. A
provider test checks that the status clears when the row is deselected.
Executable Swift fixtures cover UIKit wire decoding (including `"rows": null`
for sectioned lists and empty sections), omitted and null section headers,
empty-section omission, cross-section selection and scroll-anchor lookup, and
selective legacy `hello` downgrade. A 10,000-section fixture exercises indexed
row counts, section lookups, and row lookups. The optimized UIKit library
compiled and linked against the iOS simulator SDK.
Portable Linux GTK 4 tests cover section grouping, empty-section omission,
flat-list fallback, multi-select and Load More index mapping across sections,
row-action dispatch and modal/busy gating against Gallery `/lists/sections`,
and `CGO_ENABLED=0` Linux `amd64` and `arm64` cross-compilation (`go vet` and
`go test -c`). Controller tests cover pending opens, duplicate destinations,
modal guards, legacy `hello` downgrade, and an unsaved detail that stays open
when a row action moves its row. Controlled JVM tests compile unmodified
`render/android/SectionedLists.java` against stubbed Android views and
round-trip Go-marshaled Gallery and synthetic screens to check section order,
empty-section omission, all-empty fallback, API 28+ headings and API 24–27
fallback, selection and independent keyboard and accessibility focus across
cross-section moves and section reversal, failed keyboard focus requests,
removed/disabled ID pruning, and legacy-hello downgrade. The native Android
renderer compiled against the Android SDK and generated Go bindings.
Compiled AppKit checks decode Go-marshaled Gallery sectioned lists and verify
section header ordering, empty-section omission, empty-list display,
non-selectable headers, selection and focus preservation across section
reorders and cross-section moves, and pruning of removed or disabled IDs.
The all-profile inspection opened the Gallery demo under native Android, AppKit, UIKit,
Win32, Windows GPU, Linux GTK 4, WebView, and Android WebView. With GTK 4.18 under
Xvfb, the native selection model selected only the two rows in a range that
crossed a section header.

Interactive Gallery runs, interactive iOS Simulator runs, physical iOS
devices, Dynamic Type, end-to-end UI Automation, live Linux GTK 4 desktop
runs on Wayland or X11, Orca, Android emulator runs, physical-device layout and
interaction, TalkBack, VoiceOver, Intel Mac runtime checks, and other screen readers are **NOT RUN** for sectioned
lists.

### Application menus and keyboard shortcuts

`render/linux` projects `Screen.AppMenu` into a `GtkPopoverMenuBar` backed by
GIO `GMenu` / `GMenuItem` and a window `GSimpleAction` (`win.menu`), bound
through `purego` with no cgo. Each `MenuGroup` becomes a submenu in declared
order with literal underscores escaped and optional GTK accelerator hints
derived from declared `Action.Shortcut` chords. The menu bar hides when
`Screen.AppMenu` is empty and disables entries while a pending command, modal
sheet, presentation or alert/leave dialog owns the window. Each action target
carries its menu model's generation. The window rejects retired targets even
when a replacement screen reuses the action ID. GTK releases the model with
the menu bar when the window closes.

Focus-scoped `Action.Shortcut` dispatch runs through `GtkEventControllerKey` in
the bubble phase on both the main window and modal sheet windows. Screen
shortcuts wait while the focused editor has preedit text or the window has
a mapped popover. Find focuses the search entry when the screen leaves
`Ctrl+F` unclaimed. Standard text-editing chords
(`Ctrl+A`, `Ctrl+C`, `Ctrl+V`, `Ctrl+X`, `Ctrl+Z`, `Ctrl+Y` and control
editing keys) are never hijacked in editable text entries or views, and
shortcuts dispatch only to the active owning pane (content, detail or modal
sheet) while no busy command, presentation or modal dialog blocks input.

Portable unit tests in `render/linux/ui_views_test.go` verify wire JSON keys
(`appMenu`, `actionId`, `shortcut`), `Screen.AppMenu` projection and filtering,
GTK 4 accelerator conversion and GDK key-event matching, text-editing chord
preservation, modal/busy/stale-screen guards, and end-to-end
`nativeframe.Controller` dispatch. Cross-compilation and `go vet` passed with
`GOOS=linux CGO_ENABLED=0` for both `amd64` and `arm64`.

The opt-in GTK test activates current and retired targets through the window's
GAction group across navigation between screens that share an action ID. It
uses `xdotool` to send X11 key events to a searchable main window and sheet,
checking `Ctrl+F` ownership and suppression during GTK preedit or while a
popover is mapped. It also closes a window with a populated menu. GTK treats
critical errors as fatal during the test.
It passed under Xvfb with GTK 4.18.6 on linux/amd64.

```sh
GOWORK=off GOFASTR_GTK_MENU_TEST=1 dbus-run-session -- xvfb-run -a \
    go test ./render/linux -run '^TestGTKMenuShortcuts$'
```

NOT RUN for Linux GTK 4 application menus and keyboard shortcuts:

- Live Linux GTK 4 desktop menu-bar tracking and popover interaction.
- Physical keyboard and input-method (IBus/Fcitx) shortcut dispatch on Linux.
- Orca screen-reader checks of the menu bar and shortcut announcements.

### Live updates

The controller in `render/nativeframe` implements `live/v1`, and the
window advertises it. While a list whose screen declares `Live` is on view
and no form, sheet, presentation, question or request is open, the
controller asks the runtime to watch the list's data. A new data version
reads the list again with the same query; the selected rows stay, and the
list keeps its widgets. The same version is watched again after 150 ms.
Opening a screen, typing a search or running an action ends the watch,
and closing the window ends one in flight. The status line says "Live
updates", or "Live updates stopped." with the reason after a failed
watch; they start again when the list is next opened or read for a new
query. The controller tests and the GPU window's tests cover this on the
fixture's live list. NOT RUN in this window on Linux.

## Windows native renderer

`render/windows` draws `nativeui` screens with Win32 controls in the app's
own process. This is steps 1 to 3 of the
[desktop renderers](desktop-renderers.md) plan. `build --platform windows --renderer native` writes `<Exe>.exe`, and
`run` starts it.

The controller and the screen mapping it draws are in `render/nativeframe`,
which has no Win32 calls; its tests run on every operating system. After
the move there, `go vet` for Windows passed and the Windows test binary
compiled on macOS. The window tests ran on Windows for the file-dialog change.

The window has a navigation pane for `Tabs` and a heading and prompt for
each screen. Actions with an icon are icon buttons: Segoe Fluent Icons, or
Segoe MDL2 Assets on Windows 10. The rest go in a More options menu. A
primary action without an icon is an accent button, and Enter runs the
primary action. `List` rows draw a title line and a detail line in the
secondary text color. `Text` shows as read-only text. A list whose rows open screens sits beside the open row's
screen when the window is at least 840 effective pixels wide beside the
navigation pane. A narrower window pushes screens, and Back, Alt+Left, the
Browser Back key and the mouse back button return. Every screen opens
through the runtime's command protocol. `hello` names the renderer `win32`
and offers navigation, editor, drafts, announcements, presentations and
sheets. Actions follow push, sheet, pop, dismiss and the announcement.
Win32 and Windows GPU screens support [action keyboard
shortcuts](desktop-renderers.md#keyboard-shortcuts-for-screen-actions).
Windows tests dispatched shortcuts to the focused pane and an open sheet
and checked that actions received the current form values. They also
checked that a pending action blocked a second shortcut. Physical
keyboard input, alternate layouts, a real IME and shortcut accessibility
with UI Automation or a screen reader are NOT RUN.

Native Android, UIKit, AppKit, Win32, Windows GPU, Linux GTK 4, WebView and
TUI advertise `progress/v1` for `nativeui.Screen.Progress`.
The read-only bar has a task label and an integer range from zero to `Max`.
Action refreshes and `Live` updates keep the pane's key and the focused control.
The desktop controller pauses live updates while a form or sheet is open.
UIKit renders determinate progress with `UIProgressView` (clamped `0.0...1.0`)
and updates the bar in place across action refreshes while retaining unchanged
toolbar buttons. A failed reopen keeps the displayed progress and pauses live
reads until the screen becomes active again or an action refresh succeeds.
The Win32 private-desktop fixture checked keyboard focus and read the bar's
name, control type, current value, range and read-only state through Windows
UI Automation at zero, after an action and at completion. The Win32 bar skips
Tab traversal. Its native UI Automation proxy reports it as focusable.
The GPU fixture checked focus, element identity and the read-only range
through the provider callbacks without opening a GPU window. Both Gallery
CLI builds passed. UIKit Foundation checks decoded real Go-marshaled Gallery
progress screens before and after Advance, and the UIKit controls compiled
against the iOS Simulator SDK. A Mac Catalyst test exercises repeated busy
reopens at the Go runtime's session limit.
Interactive Gallery runs, DirectX drawing, Windows UI Automation client
queries against a running GPU window, screen reader checks, interactive iOS
Simulator UI runs, physical iOS device runs, and VoiceOver acceptance are
**NOT RUN**.

Native Android, UIKit, AppKit, Win32, Windows GPU, Linux GTK 4 and WebView
support opt-in collection grids
([desktop](desktop-renderers.md#opt-in-collection-grids),
[Android](../android.md#collection-grids))
with up to 128 tiles. Both Gallery CLI builds passed on Windows amd64.
Windows fixtures checked tile activation and kept focus and selection on the
same tile through data reorder and layout changes. The Win32 fixture queried
the system UI Automation provider for names, enabled and checked state, Toggle
and Invoke. The GPU fixture exercised the renderer's UI Automation provider
callbacks. Portable controller tests cover arrow, Home and End movement over
row and column edges and disabled tiles, column counts in narrow panes, the
grid guards under a sheet or on a blocked screen, and finding the open tile
by ID after a reorder, including an open deferred while busy. Portable GPU
tests grant the capability on a cloned renderer and cover the keyboard,
reflow and reveal, scroll height and the open tile's help text. The Windows
fixtures run only on Windows, and CI has no Windows job. Interactive
keyboard and pointer checks, live GPU UI Automation client checks, and
screen reader acceptance are NOT RUN.

Screen readers do not hear grid positions. On both renderers each tile is a
separate button, or a check box when the list has a selection. Neither
renderer gives the container a Grid pattern or a tile a GridItem row and
column, so a screen reader cannot announce a tile's position, the grid's
size or which way an arrow key moved.

UIKit (`render/ios`) also advertises `grid/v1` (downgrading cleanly on older
Go runtimes that reject the capability in `hello`) and renders up to 128 tiles
in a `UICollectionView` compositional layout whose column count adapts to the
container width, contract bounds (1–6), and accessibility Dynamic Type
categories. Tiles display icons, metadata badges, titles, subtitles, and
selection state while enforcing `Selection.Maximum`, disabled rows, busy
states, and stable-ID reconciliation across reflows. Automated checks cover
Go `RenderJSON` wire-key pinning, `nativeui.Runtime` admission for `"uikit"`,
executable Swift Foundation state/layout/selection checks, and optimized iOS
simulator dylib compilation. A Mac Catalyst check verifies that a refresh
from a preselected grid to a flat list with no selection binding displays all
129 rows and that tapping the last row pushes its destination. A
[mounted UIKit simulator test](../../render/ios/docs/presentation.md#validation)
checks that Select supplements the system Back button on a pushed grid,
interactive pop is enabled when idle, and actions, including Save, block
navigation without rewriting unchanged Back visibility or titles. Compact
and standard layouts on the iOS 26.5 simulator also cover retained sort
buttons, selection after a Dynamic Type change during Save, reorder actions
and native drag handles on reused cells after fast and delayed refreshes,
blocked moves during reads and saves, stale read cancellation, dirty draft
confirmation and checkpoint recovery.
iOS 27 runtime checks, manual edge swipes, physical iOS device checks,
VoiceOver, and Dynamic Type visual checks are **NOT RUN** for these changes.

Win32 advertises `files/v1` for documents up to 1 MiB and the `stream`
operation for one file. The active window or sheet owns the system Open
or Save As dialog and the stream's cancellable copy dialog. The host
copies bytes on a worker and reports the result through the runtime.
Paths stay in the host. Save As installs the completed export after the
source and temporary file close.

Win32 also advertises the `drop` operation. `Screen.FileDropAction` opts
the front pane or open modal sheet into a client-area drop of one file. The
declared import action receives the current draft values. The window or
sheet owns the same cancellable copy dialog used by Open. Gallery's Files
pane uses its existing streamed import and accepts files up to 64 MiB.
Win32 message fixtures checked drop registration, handle release, split
pane and sheet ownership, stale revisions, size limits, cancellation,
scratch cleanup, and draft and focus preservation. Manual Explorer drag
and drop, real keyboard input, and assistive technology acceptance for
file drops were NOT RUN.

On Windows 10, Native Notes built with `--renderer native` imported one
text file through Open and reported cancellation when Open was dismissed
with Escape. Save As wrote the current draft, and the editor still marked it
unsaved. After Keep Draft and a relaunch, the list showed the original saved
note and reopening it restored the edited body. The window regression also
checks oversized imports, destination errors, and a lost import reply.
The stream regression uses fixture paths and native windows. It imported
and exported 1,375,015 bytes with matching SHA-256 hashes, kept the
sheet's draft, and checked that cancellation and owner destruction
discard partial files. Manual use of streamed Open and Save As, and
screen-reader acceptance, were NOT RUN.

Win32 advertises the `multi-import` operation under `files/v1`. A
`FileRequest.MultiPick` sets selection, per-file and combined byte limits.
The host copies the selection into private snapshots and gives the Go
continuation ordered handles after every copy succeeds. The importing
window or sheet owns both dialogs. The Windows tests used controlled
picker results on a private desktop. They checked the import order and
bytes, copy cancellation, owner destruction, cleanup after a later file
failed, and retention of the sheet draft and focus. Manual multi-file
Open, hardware and accessibility checks were NOT RUN.

Win32 and Windows GPU advertise the `folder-import` operation alongside
`stream` under `files/v1`. A `FileRequest.FolderPick` sets file-count
(`1..32`), per-file (up to 64 MiB), and combined (up to 256 MiB) byte limits,
optional lowercase extension filters, and flat or bounded-depth recursive
traversal (up to depth 4). Native Windows folder selection uses COM
`IFileOpenDialog` (`FOS_PICKFOLDERS | FOS_FORCEFILESYSTEM | FOS_PATHMUSTEXIST | FOS_NOCHANGEDIR`)
parented to the owning window or modal sheet, then scans and copies matching
regular files off the UI thread into private snapshots sorted by sanitized
POSIX relative name without exposing OS folder paths. Portable Go tests cover
`device/files.FolderPick` validation, `nativeui` negotiation, explicit
non-committing action and continuation refusal, multi-import handle revocation,
flat vs bounded recursive walking, deterministic sort order, extension
filtering, symlink/reparse/cycle/non-regular refusal, empty and over-limit
whole-batch rejection, mid-copy rollback and cancellation, `nativeframe`
advertisement and draft preservation, and GPU screen folder import. Windows
tests cover COM dialog availability/validation, refusal of same-size writes
while a source is open for copying, and rollback when a writer already holds
a source file. Private-desktop Win32 tests cover folder import, sheet
focus/draft preservation, mid-copy cancellation, and owner destruction.
Interactive Windows folder picker UI dialogs and screen-reader checks were
**NOT RUN**. See
[import a folder](../files-services.md#import-a-folder).

Win32 advertises `read` and `write` for `clipboard/v1` and `open` for
`open-url/v1`. An explicit action can read or copy up to 64 KiB of UTF-8
clipboard text, clear the clipboard with empty text, or hand a validated
HTTP(S) URL to Windows. Clipboard reads use the originating window or
sheet. The Go service continuation receives the outcome and current
editor values. A successful URL result reports that Windows accepted
the handoff.

Win32 and Windows GPU advertise `network/v1` with the one-shot `status`
operation when Windows COM is available (no `observe` subscription). Each
snapshot queries the Windows Network List Manager (`INetworkListManager` and
`INetworkCostManager`) and the default-route interface (`GetBestInterfaceEx`
and `GetIfEntry2Ex`) off the window thread with a 5-second timeout and settles
once on the controller's thread without disturbing an open editor draft.
Portable tests cover raw flag and transport mapping, timeout and error
forwarding, `nativeui` admission, `nativeframe` settlement, late answers after
close, lost-settlement recovery, and GPU screen dispatch. Windows tests read
live snapshots from the local Windows Network List Manager (including from an
STA thread) and exercised the hidden Win32 window fixture. Manual Wi-Fi or
Ethernet toggling, metered network checks, and accessibility checks for Windows
network status: **NOT RUN**. See [network status](../network-status.md).

Win32 and Windows GPU also advertise `read-image` and `write-image` for
`clipboard/v1`. Explicit actions use the foreground window or Win32 sheet to
read or copy the registered Windows `PNG` format, up to 1 MiB and 2048 pixels
per side. Other clipboard formats are outside the image operation's support.
Windows fixtures checked PNG transfer with local memory, missing formats,
invalid data, busy access, foreground denial and owner loss. The controller
test kept the current draft and settled an image read once after an
acknowledgement was lost. Live clipboard and cross-application round trips,
hardware acceptance, screen-reader checks and other-platform runtime
acceptance for clipboard images: NOT RUN.

Win32 and Windows GPU advertise `read-files` and `write-files` under
`clipboard/v1`. An explicit foreground action transfers one to four
nonempty documents, up to 1 MiB combined, using Unicode `CF_HDROP`.
Reads accept regular files on fixed local drives. Writes use temporary
copies with the [Windows share expiry policy](device-services.md#reading-and-copying-clipboard-files).
Clipboard and share writes refuse reparse points in the staging path.
Windows tests used local memory blocks and temporary files to check shell
format recognition, ordered reads, malformed lists, size limits, owner loss,
permission denial, linked staging directories and cleanup after refused writes.
Live cross-application paste, hardware and accessibility checks for
clipboard files were NOT RUN.

On supported Windows systems, Win32 and GPU advertise `text` and `files`
for `sharing/v1`. An explicit action can hand off bounded text or up to
four app-owned documents with at most 1 MiB of combined decoded bytes.
The file operation also accepts text and a title. Win32 uses the sheet's
HWND when a modal sheet is open. GPU sheets and panes use the GPU window's
HWND. See [the Windows file sharing contract](device-services.md#sharing-files-on-windows).

Windows can report cancellation through the share package. A completed
result confirms that Windows received the package for its chooser.
Delivery is unconfirmed.
If the chooser gave no ending event, the window settles the handoff when
focus returns or after a wait of up to 30 seconds. The open editor keeps
its draft through settlement.

Tests drove a hidden Win32 window with simulated clipboard and URL
handlers. The read delivered text to the continuation, showed a status
without its contents, and kept the editor and draft. Shared controller
tests covered missing and empty text, access failures, oversized data
and lost results. Live clipboard access, browser handoff, hardware
acceptance and screen-reader checks for these actions: NOT RUN.

The Gallery's Device > System share > Share text action opened the Windows
10 Share chooser in both CLI-built renderers. Both showed the handoff
message when the chooser gave no ending event. Host tests exercised
cancellation and failure, owner loss, invalid input, repeated invocation
and release of the WinRT delegate. Chooser dismissal, actual recipient
delivery, modal sheet sharing and hardware and accessibility checks for
sharing: NOT RUN.

On Windows 10 22H2, a CLI-built file-sharing fixture opened Windows Share
from both Win32 and GPU. Each chooser showed the first fixture filename,
one additional item, and the expected total of 29 bytes. The first Win32
attempt showed the system's "Try that again" message. A repeat opened the
file summary and target list. The Windows package fixture read back the
exact filenames and bytes, including case-equivalent names and an empty
file. Controller and host fixtures covered draft preservation, cancellation
cleanup, and owner destruction. Chooser Copy could not be activated through
the test controls. Recipient, live cancellation, and modal sheet checks for
file sharing: NOT RUN.

Win32 advertises `ocr/v1` with `recognize` when the Windows OCR engine can
activate for an installed profile language without prompting. Recognition runs
off the UI thread through `winhost` while the window stays responsive and shows
a status-bar Cancel control (also triggered by Escape). Closing either
window in a two-window app cancels recognition in that window before checking
its draft. A primary close request checks the secondary window first.

The private-desktop Win32 fixture verified unavailable-recognizer gating,
controlled cancellation, late-result discard, focus and selection restoration,
draft retention across window close, modal sheet cancellation, and shutdown
revocation. The live Win32 Gallery fixture recognized `SAMPLE TEXT` from the
bundled sample image. Manual interactive UI, other Windows versions and
languages, and screen-reader checks for Win32 OCR: NOT RUN. See
[local text recognition](../files-services.md#local-text-recognition-on-windows).

Win32 apps can opt into a notification-area icon with `windows.App` or
`--notification-area-icon`. The shell receives the app name for its tooltip
and the window's icon. Open restores or activates the window or its active
modal dialog. Close follows the main window's draft guard. An approved close
stops the app and removes the icon.

The active main-window screen can add declared actions through
`NotificationAreaMenu`. Win32 restores the window before dispatch and uses
the screen's current editor values. Modal ownership and pending commands
block screen actions. Changed screens, changed menus, and re-registered
icons invalidate older selections. Native Notes exposes **Save note** from
its editor.

Win32 and Windows GPU advertise `keep-awake/v1` (`set`) and `deviceinfo/v1`
(`info`, `battery`, `locale`). Keep-awake calls `SetThreadExecutionState` on
the owning UI thread with `ES_CONTINUOUS | ES_DISPLAY_REQUIRED | ES_SYSTEM_REQUIRED`
and releases with `ES_CONTINUOUS` on explicit release, screen departure, modal
sheet coverage, split-view narrowing, minimizing or hiding the window, window
close, or shutdown; in-place refreshes and losing focus without minimizing
retain ownership, while restoring a minimized window requires a new request.
Failed automatic releases retry on the window thread. On Win32, the primary
window dispatches retries that outlive a closed secondary window and makes a
final attempt to clear the shared request before its message loop ends.
On Windows GPU, the final update retries a failed release once while the UI
thread still accepts calls. If both attempts fail, `RunScreens` returns an error.
Device-info snapshots read `RtlGetVersion`, non-placeholder SMBIOS make/model
when present, `GetSystemPowerStatus` (reporting `levelKnown=false`, `level=0`,
`state="unknown"` on no-battery desktops), `GetUserDefaultLocaleName`, and
`GetDynamicTimeZoneInformation` with `icu.dll` IANA mapping and `GMT±HH:MM`
fallback. Observation (`observe-battery`, `observe-locale`) and thermal reads
are not advertised on Windows. Portable tests cover admission, validation,
snapshot mapping, and keep-awake scoping; Windows tests exercise the real Win32
APIs and Win32/GPU host wiring. Live display-timeout observation, laptop battery
hardware checks, and accessibility checks are **NOT RUN**.

Windows tests checked the shell data layout and add failure. A live shell
probe found the icon after registration and after a synthetic
`TaskbarCreated` message. The shell reported no icon after deletion. A
private Windows desktop test sent activation callbacks to restore a
minimized window and exercised Close on a dirty sheet. Keep Editing
preserved the sheet and its text. Discard closed the app and removed the
icon. Native Notes built through the CLI with and without the icon. A
private desktop fixture checked the popup's labels, active detail screen,
submission of live editor text, and rejection after screen, owner, command,
or icon changes.
Interactive notification-area clicks and menus, Explorer restart,
keyboard input, UI Automation, and screen-reader checks were NOT RUN.

Win32 advertises `secondary-windows/v1`. Gallery's **Open draft in new
window** button uses `Action.WindowRoute` to open its draft form in a
secondary window. Both windows share one Go app lifecycle. Each window
has its own runtime connection, screen stack, and dialog owner. Closing
the secondary window ends its connection and leaves the primary
window open. A draft key can have only one window owner at a time.
The notification-area icon and its menu stay with the primary window, so a
secondary window's `NotificationAreaMenu` entries do not appear.

A private Windows desktop fixture is the only test for these Win32 window
decisions. It checks that the app opens at most one secondary window, refuses
a different route while that window is open, and restores the existing window
when asked for the same route. It checks that closing the primary window prompts
the secondary editor first, and that Keep Editing cancels the close.
The fixture also checks file chooser ownership, failed opens, draft recovery,
and app shutdown. Physical keyboard and mouse input, UI Automation, and
screen-reader checks for secondary windows were NOT RUN.

Forms use native controls: an edit for `text` and `number`, a multiline edit for
`multiline`, a check box for `toggle`, a drop-down list for `select`, and
date and time pickers for `date` and `time` (with a check box when the
value is optional). Labels sit in a column. A `document` form shows its
title and body full width, and its other fields in a collapsible group
named by the form ("Note details" in Notes). Each edit raises the screen's
revision, and the buffer is checkpointed 250 ms after typing stops. Leaving
a form with unsaved changes (another row or tab, Back, or closing the
window) sends `leave`. If the runtime cannot leave it, a task dialog asks
with the form's own words: Keep Draft, Discard and Keep Editing, or only
Discard and Keep Editing when the form keeps no draft. An action sends
`action` and then `complete`. If the revision moved meanwhile or the reply
is stale, it asks `complete` once more and then reports that the result
could not be confirmed, keeping the newer typing. Validation errors show
under their fields. A saved new item stays open with its row selected. A
row or tab chosen while a request runs opens after it.

Screens with `AppMenu` show a native menu bar for the top screen. Its
commands use the current form values, including unsaved text. A sheet, leave
prompt, or pending command disables the bar. The Notes editor offers
Save note and Export under File. Windows tests check command mapping,
draft submission, modal ownership and menu cleanup. On a private Windows
desktop, the built Notes app entered native menu mode through
`SC_KEYMENU` and ran Save note with posted Down and Enter keys.
Physical keyboard, UI Automation and screen-reader checks are NOT RUN.

Checked on Windows 10 22H2 (build 19045), on two 2560 × 1440 monitors at
150% scaling, in dark app mode:

- `go run ./cmd/gofastr-native run --platform windows --renderer native --pkg ./examples/notes/notesnative`
  built and started the app. Three notes were saved first through the
  package's `Save` function. The Notes list drew beside a placeholder.
  Selecting a note opened its fields beside the list. Done saved it, closed
  it and showed "Note saved". In a narrow window, Enter opened a note and
  Alt+Left returned. Arrow keys in the navigation pane opened Files and
  Settings. About Notes opened as a pushed screen, and its Done closed it.
  The More options menu listed the screen's eight text actions in dark
  colors, and its Behaviors item opened Behaviors. Closing the window ran
  `Stop`, and the process exited. Opening the app and closing it with
  `WM_CLOSE` five more times exited with code 0 each time and left no
  application error in the event log. The checks drove the window through MSAA
  (`oleacc`) and posted key messages, and captured it with `PrintWindow`.
  [`notes-dark.png`](../../render/windows/testdata/notes-dark.png) is the
  master-detail capture.
- MSAA reported push buttons named by their labels, list items named by
  title and detail, the notes list named by its header, and the read-only
  text named by the screen title.
- `TestWindowDrawsAndNavigates` drives the same flows in a real window
  against a fixture app, plus a synthetic `WM_DPICHANGED` at twice the DPI.
  The opt-in `TestWindowSnapshots` wrote
  [`fixture-light.png`](../../render/windows/testdata/fixture-light.png) and
  [`fixture-dark.png`](../../render/windows/testdata/fixture-dark.png) with
  the palette forced, without changing the system setting.

Forms and drafts were checked on the same PC by building
`examples/notes/notesnative` and driving it through the native UI
Automation client (`UIAutomationCore` through a type library import; the
managed client in Windows PowerShell 5.1 sees every control as a pane):

- New note opened an empty form with the title focused. Setting the title
  and body through the value pattern, toggling Pinned and choosing the
  Work tag, then invoking Done saved the note. It stayed open as the saved
  note, its row was selected, and the status read "Note saved". The first
  attempt saved an empty body, because a multiline edit sends no change
  notification for `WM_SETTEXT`. The window now reads its fields before
  each action and navigation, and `TestWindowFormsEditAndLeave` covers it.
- Note details expanded and collapsed, and its button's name read "Note
  details, expanded" and "Note details, collapsed". Pinned (check box), Tag
  (combo box), Reminder date and Reminder time had those names.
- After editing a note's title, selecting another row showed the task
  dialog "Keep your draft?" with Keep Draft (the default), Discard Changes
  and Keep Editing. Keep Editing kept the edit and the row. Discard Changes
  opened the other note, and the edited one kept its saved title. Keep
  Draft opened the other note; reopening the edited note showed the draft
  title and "Unsaved draft restored".
- Closing the window with that draft asked the same question. Keep Draft
  exited the process, and after a relaunch the note opened with its draft
  restored. Closing again, Keep Editing left the window open, and Discard
  Changes exited. After another relaunch the note showed its saved title.
- Unit tests cover the decisions against the real `nativeui` runtime: the
  checkpoint delay, each leave choice, a form without a draft, quitting and
  relaunching with a draft, a moved revision during `complete`, typing
  while a leave is in flight (the form stays open), a pop from the list
  beside a dirty form (it asks first), rows that move when the list is read
  again, Keep Editing dropping a row or tab chosen meanwhile, a stale editor
  message, validation errors, and a busy window keeping the latest open. A window
  test applies a form whose required date is empty and checks that the
  date the picker shows is the one submitted.

NOT RUN:

- The original forms run did not exercise file pickers, `Refreshable` lists
  or `Live` updates. Win32 and [AppKit](#macos-native-renderer-appkit) now
  have Open and Save As panels. Win32 also implements [live list
  updates](#live-updates-1); AppKit does not advertise `live/v1`.
- A physical phone in the Win32 devices app. This run used only the emulator.
- A screen reader (Narrator or NVDA) and a full Tab-order keyboard pass.
  The UI Automation checks above read names and states; they are not a
  screen reader pass.
- A stale `complete` in the live app. The unit test makes the revision
  move; the Notes run did not.
- A DPI change from moving the window between monitors with different
  scales. Both monitors here run at 150%.
- Windows 11: Mica in the title bar, Segoe Fluent Icons and Segoe UI
  Variable. This PC runs Windows 10, so the window used Segoe MDL2 Assets
  and Segoe UI and has no Mica.
- Switching the system app mode while the app runs, and high contrast,
  including the form controls.
- Windows on Arm and 386 builds, and Authenticode signing.

Known gaps: announcements appear in the status line but are not raised as
UI Automation notifications. Disabled rows draw in the secondary color but
MSAA does not report them as unavailable. In dark mode the date and time
pickers stay light, since the Win32 date picker has no dark theme. The
check box a date picker shows for an optional value has no accessible name.
The window does not disable a form while a request runs. Typing after a
leave is approved but before the next screen opens is lost when the form
closes. The macOS renderer has the same gap. The task dialog and the
check box dialog stay light in dark mode. The check box dialog does not
stop a pick past the maximum; the runtime refuses it, and its reason
("behavior: choose the required number of options") is the runtime's
wording.

### Sheets, search and presentations (step 3)

A list with a `SearchKey` has a search box above it, with the list's
placeholder as its cue banner and accessible name. Typing searches 300 ms
after it stops. Select and toggle `Filters` sit in a menu behind a Filter
button. `Paging` shows a Load More button below the list, disabled while a
page loads. A query change opens the list's route again with only its
query values (the filters, the search and the page key), from the first
page unless Load More asked for the next one. A newer query replaces one
still in flight, and a query asked while an action runs waits for it. A
list with a `Selection` lets the person select several rows, up to its
`Maximum`; one more shows "You can select up to N items." and keeps the
selection. The list's actions send the selected row IDs as a sorted JSON
array under the selection's key, and the selection survives the list being
read again. In a wide window one selected row opens beside the list as
before, and several show "N items selected" there. In a narrow window a
click only selects, so more rows can be added; Enter or a double-click
opens a row. While the search box has focus, a reply for the same list
does not overwrite newer typing.

`sheet` navigation opens an owned modal window over the app's window,
which is disabled until it closes. The sheet's screens push and pop inside
it. Its actions move to a bottom row: Back on the left, then the actions,
the primary action (the default button) and Cancel for a form or Close
otherwise. Escape, Cancel and the window's close button leave the sheet
with the same draft question as anywhere else. Dismissing it returns to
the screen that opened it.

A result's `Presentation` opens a task dialog owned by the window or the
sheet: the message, the choices as buttons with the cancel choice last,
and a single choice as radio buttons. A disabled choice or option is
greyed out, and an option's detail follows its label. A destructive choice
is never the default button; the cancel choice is when the first choice is
destructive. When every choice is destructive or disabled and there is
no way out, the presentation opens in a dialog built in memory instead
of a task dialog, since a task dialog always has a default button: its
options are radio buttons in one group, no button is the default, and
the focus starts off the buttons, on the first option when there is
one, so Enter answers nothing. A multiple choice opens
that dialog with check boxes, since a task dialog has none. Its buttons
wrap to more rows when they do not fit one, three to a row. The answer goes back with
`respond`. If the runtime refuses it (`validation` or `stale`), the dialog
opens again with the reason in its footer and the person's picks kept.

Checked on the same PC by building `examples/gallery/gallerynative` and
`cmd/gofastr-devices/devicesnative` with `build --platform windows
--renderer native` and driving them through the UI Automation client:

- Search, filter and page (gallery). Typing "Row 1" in the search box
  showed the ten matching rows and hid Load More. Clearing it and invoking
  Load More showed 40 rows. Choosing Even rows in the Filter menu then
  showed 20 even rows: the first page again.
- Selection (gallery). Adding three rows to the selection showed "3 items
  selected"; a fourth stayed unselected with "You can select up to 3
  items." Count answered "3 of 3 selected." and the three rows stayed
  selected after the list was read again.
- Presentations (gallery). The confirmation's focus and default were on
  Cancel, and Delete answered "You chose delete." The menu showed its
  unavailable choice disabled. Single selection showed four radio buttons
  with Blue picked and Gray disabled; picking Green answered "Selected:
  green." Multiple selection showed check boxes with Gray disabled. Red and
  Green answered "Selected: green, red." Three picks and Enter brought the
  dialog back with the runtime's reason and the three picks kept, and
  Escape cancelled it.
- Sheet and dismiss (gallery). Open sheet showed the sheet window titled
  "Sheet" over the disabled window, with Dismiss (the default) and Close.
  Dismiss closed it and returned to the screen that opened it, and the
  window was enabled again. Escape closed a second one.
- Devices (devices app). Refresh read the device list again (none at
  first). After an API 34 emulator started, the relaunched app listed it.
  Builds searched by name kept focus in the search box and showed "No
  builds match." for a name with none. On an Android build of Notes,
  Install… opened the device dialog; Install with no device picked came
  back with the runtime's reason in the footer, and picking the emulator
  installed it ("Installed Notesnative 0.1.0 (1) on Pixel_5_API_34.", and
  `adb shell pm list packages` listed it). The emulator's app list
  searched to Notesnative. Uninstall… asked with Cancel as the default;
  Cancel left the app installed, and Uninstall removed it and returned to
  the app list.

The live runs found four bugs, now fixed with tests: the task dialog's
warning icon was passed as a pointer instead of `MAKEINTRESOURCE(-1)`, and
re-asking after a refused answer crashed the app; radio buttons were never
disabled (`TDM_ENABLE_RADIO_BUTTON` had the wrong message number); search
results moved focus out of the search box; and closing a sheet without a
saved screen closed the detail that opened it. `TestTaskDialogAnswers` and
`TestCheckDialogAnswers` answer the real dialogs from a second goroutine.

Unit and window tests cover the controller and the window against the
real runtime: the search delay, a newer query replacing one in flight,
Load More then a filter starting from the first page, the selection
maximum and the JSON array an action receives, several rows beside an open
detail, the default button for each kind of choice, a refused answer asked
again, and a sheet's own stack, Cancel, Create and Dismiss. Breaking each
of these guards fails a test: a destructive default, the page reset, the
selection maximum, sending only the query values, the sheet's draft
question, focus and newer typing staying in the search box, and a click
in a narrow window only selecting.

A code review then found four more controller bugs, fixed with tests that
fail without the fix:
- A row clicked while an action opened a sheet closed the sheet as soon
  as it appeared. Rows under a sheet now stay shut.
- Selecting several rows while the detail's own action ran closed the
  detail under that action. The selection now waits for the reply, and
  the detail stays open if the reply opens a sheet over it.
- One row selected in a list inside a sheet opened that row in the sheet,
  so a second row could not be added.
- In a narrow window, saving a sheet that names a saved item closed the
  detail under the sheet.

### Sortable tables

Native Android, UIKit, AppKit, Win32, Windows GPU, Linux GTK 4, WebView and
TUI advertise `table/v1` for the shared screen
contract. AppKit uses a native `NSScrollView` and `NSTableView` with
`NSTableHeaderView`, horizontal and vertical scrolling, `↑` / `↓` header
indicators with accessible direction labels and help text, single-row
selection, Return/Enter and double-click row activation, and same-route
preservation of sort order, selection, scroll position and focus. Win32 uses a
report list view and focusable header buttons. Windows GPU uses the virtual
table and exposes sort buttons and single-row selection through its UI
Automation provider. Linux GTK 4 uses purego GTK 4 header
buttons and a scrolled row list (live Linux desktop and Orca checks are
**NOT RUN**). The active header shows an arrow and its accessible name
spells out the direction. Tab reaches the sortable headers and the row list on
Windows. Enter on a selected row opens its detail when declared.

Native Android renders tables with a `TableLayout` inside a
`HorizontalScrollView` so wide tables scroll horizontally while keeping
column headers and row cells aligned. Sortable column headers are buttons
with `↑` / `↓` direction indicators and TalkBack content descriptions
(`"Sort by <Column>"`, `"Sort by <Column>, ascending"`,
`"Sort by <Column>, descending"`). Sorting runs locally with case-sensitive
UTF-8/code-point text order, signed 64-bit integer order, and stable
source-order tie-breaking in both directions. Single-row selection updates
the screen's selection value map for declared screen actions, tapping a row
with a destination selects and opens it, disabled rows refuse selection and
activation, and empty tables show the header row with the table's empty
message. Refreshes keep the local sort while its column stays sortable, keep
the selected row ID while that row remains enabled, prune removed or disabled
selections, and preserve horizontal scroll position. The renderer restores
keyboard focus by stable tag when the table owned focus at the start of a
same-route update. Switching routes resets the table's scroll and focus state.
Refresh passes screen values to Go with only the table selection key omitted.
Table interactions are gated while commands, navigation, or modal presentations
are active. Legacy-hello fallback omits `table/v1` when an older Go binding
rejects it.
See the [table contract](component-contracts.md#sortable-tables),
[Android sortable tables](../android.md#sortable-tables), and the
Gallery's **Sortable table**.

Screen readers get a list, not a table, from Windows GPU. Its UI
Automation provider publishes the table as a list with one list item per
row. Each item's name and value are the row's cells joined with `" | "`, in
column order, without column names. The provider implements no Grid,
GridItem, Table or TableItem pattern, reports no row or column count, and
does not link a cell to its column header. The sort headers are separate
buttons before the list. Win32 hides the report list view's column header,
so whether the system list-view provider reports column headers through its
Table pattern is unverified (**NOT RUN**).

Portable tests cover definition validation at the size bounds, stable
ordering, capability refusal and action admission. Portable controller tests
cover sort, select and open while a leave prompt, file prompt or sheet is
pending, the capability checks, disabled rows, an open deferred while busy,
and the selection a refresh removes or disables. Portable GPU tests grant
the capability on a cloned renderer and cover keyboard movement that skips
disabled rows, Enter and double-click on a disabled row, and the
accessible rows' IDs, enabled, offscreen, selected and focused state. The
Windows tests exercise Win32 control messages and the GPU provider
callbacks; they run only on Windows, and CI has no Windows job. Both Windows
Gallery CLI builds succeeded. Interactive Gallery runs, external UI
Automation clients and screen-reader checks are **NOT RUN**.

UIKit (`render/ios`) also advertises `table/v1` (downgrading cleanly on older
Go runtimes) with pinned column headers, tap-to-sort cycling matching Go's
case-sensitive UTF-8 text and signed `int64` stable tie order, single-row
selection and row activation, disabled/busy gating, VoiceOver header/row
labels and traits, and sort/selection/scroll preservation across refreshes and
Back navigation. Automated checks cover Go `RenderJSON` wire-key pinning,
`nativeui.Runtime` admission for `"uikit"`, executable Swift Foundation sort,
selection, reconciliation and accessibility checks, and optimized iOS
simulator dylib compilation. Interactive iOS Simulator runs, physical iOS
device checks, VoiceOver on hardware, and Dynamic Type visual checks are
**NOT RUN**.

For native Android, controlled JDK 17 JVM fixture tests compile the unmodified
`render/android/Tables.java` against stubbed Android views and round-trip
Go-marshaled `nativeui.Screen` JSON (including the Gallery's `/gallery/table`
screen opened through `nativeui.NewRuntime`), verifying column/row parsing,
text and signed 64-bit integer sort cycling with stable ties, TalkBack content
descriptions, single-row selection, destination navigation, disabled rows,
empty states, busy/modal gating, and legacy-hello fallback when an older Go
binding rejects `table/v1`. The fixture checks that a refresh preserves focus
on a control outside the table and that a route change discards the previous
horizontal scroll and focus. A Go runtime test reopens the screen using the
Android refresh request and verifies that the screen handler receives the
warehouse value without the stale row selection. On Windows,
`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings` compiled the renderer
against the Android SDK and generated Go bindings. Android emulator runtime and service smoke checks, physical-device
keyboard focus, layout and scroll checks, and TalkBack are **NOT RUN**.

On macOS, executable AppKit tests in `render/macos` decode real Go-marshaled
`nativeui.Screen{Table: ...}` replies (including Gallery's `/gallery/table`),
verify case-sensitive UTF-8 text and signed 64-bit integer sorting with
source-order tie-breaking in both directions, non-sortable header refusal,
single-row selection syncing and refresh pruning, disabled-row refusal,
Return/Enter, VoiceOver press and programmatic row activation, empty-state text,
accessible header labels and help, scroll and focus preservation across
same-route refreshes, sort/selection/scroll preservation across Back in the
detail column and app sheets, route-change and fresh-open resets, busy and modal
sheet gating, and keeping an open detail editor's draft intact when a root table
sorts or refreshes. `gofastr-native inspect` profiles match renderer declarations
and open `/gallery/table` under `android`, `appkit`, `uikit`, `win32`, `windows-gpu`, `gtk`, `webview`,
and `android-webview` while refusing it on other profiles. Interactive macOS AppKit Gallery runs,
double-click mouse checks, VoiceOver checks, and Intel Mac runtime checks are
**NOT RUN**.

### Numeric form fields

Native Android, UIKit, AppKit, Win32, Windows GPU, Linux GTK 4, WebView and
TUI advertise `number-field/v1`.
UIKit and both Windows renderers use a single-line
edit and let Go validate on submit. The editor keeps the entered text as
the person types, including partial decimals. UIKit selects `numbersAndPunctuation`
when negative bounds are permitted, `numberPad` for non-negative integers, and
`decimalPad` when non-negative decimals are allowed. UIKit normalizes the
decimal separator for handlers and keeps the entered text in drafts after
non-committing actions. Win32 associates the error
with the edit's accessible description. Windows GPU exposes it through the
edit's UI Automation HelpText. See the [numeric field contract](component-contracts.md#numeric-form-fields)
and the Gallery's **Number field**.

Both Windows CLI builds succeeded. The Win32 window test sent character
messages without foreground input. The GPU test drove accessibility actions
through the Gallery screen. Both tests refused a partial decimal, restored
it from a draft, and saved a negative decimal, zero, and an empty value.
On an isolated Windows desktop, a UI Automation client read the Win32
labels, disabled zero, and validation description. It set values and
invoked Save for the negative decimal, zero, and empty value.
UIKit Foundation checks decoded the real Go-marshaled Gallery number screen
and verified range keyboard selection. A Mac Catalyst test checks checkpoint,
preview, completion, draft restoration after a service result replay,
validation, and save with Go-backed file drafts. Go checks that replaying a
presentation, file, or service result preserves the entered draft and invokes
the continuation once. UIKit sources compiled and linked against the iOS
Simulator SDK. Windows GPU end-to-end UI Automation, screen-reader speech,
interactive iOS Simulator and physical device UI, hardware keyboard and IME,
VoiceOver, and interactive checks on other renderers are **NOT RUN**.

A search that fires while the keep-or-discard question is open now waits
for the answer, so the list the person chose a row from is not replaced
under them.

### Read-only rich text

Native Android, UIKit, AppKit, Win32, Windows GPU, Linux GTK 4, WebView and
TUI advertise `rich-text/v1` and wrap literal text
with optional bold spans (live Linux GTK 4 desktop and Orca checks are **NOT RUN**). In the Gallery, **Controls → Rich text → Switch
hours** reloads the notice in place. See the
[rich text contract](component-contracts.md#read-only-rich-text) and
[AppKit status](#macos-native-renderer-appkit).

The Windows CLI built both Gallery executables. The Win32 fixture checked
wrapping, bold ranges after a line break and a supplementary character,
focus and selection during a refresh, and text read by a UI Automation
client. A portable GPU test enables the capability itself, so it is not
limited to Windows, and passed on Linux. It checks bold measurement, the caret after a bold run,
wrapping at two widths, filling the pane, rewrapping after a style-only
change, and focus, selection and the read-only accessible element across
a refresh. A portable controller test checks that the pane key survives
the refresh. A Windows-only GPU test checks the read-only value and the
refused write in the UI Automation provider; that test is **NOT RUN** in
its current form. No test checks which face paints a bold run.
Windows GPU exposes the text as a read-only value rather than a text
pattern, so screen-reader navigation by word or line can differ from Win32.
Manual checks, screen-reader speech, and end-to-end GPU UI Automation are
**NOT RUN**.

UIKit (`render/ios`) also advertises `rich-text/v1` (downgrading cleanly on
older Go runtimes) and renders literal text spans with optional bold emphasis
using read-only selectable `UITextView`, `NSAttributedString` with exact
UTF-16 ranges, Dynamic Type font scaling, disabled auto-detection
(`dataDetectorTypes = []`), and strict `http`/`https`-only link validation
via `MobileRichTextLinkGuard`. Automated checks cover Go `RenderJSON`
wire-key pinning, `nativeui.Runtime` admission for `"uikit"`, executable Swift
Foundation span/UTF-16 range and safe-link guard checks, and optimized iOS
simulator dylib compilation. Interactive iOS Simulator runs, physical iOS
device checks, VoiceOver on hardware, and Dynamic Type visual checks are
**NOT RUN**.

On Android, `render/android/RichText.java` formats literal spans into a
read-only, selectable `TextView` (`SpannableStringBuilder` and `StyleSpan`) with
auto-linking disabled, retains the mounted view and clamps active selection
across in-place refreshes, clears retained text when a protected screen locks,
and downgrades in `GofastrActivity.connect` against older Go runtimes that
reject `rich-text/v1`. JVM fixture checks compile unmodified `RichText.java`
against Go-marshaled `nativeui.Screen` JSON (including the Gallery notice before
and after **Switch hours**, literal HTML/RTF/URL text, supplementary Unicode
offsets, adjacent bold coalescing, the 64-span bound, and malformed inputs), and
SDK compilation checks compile the renderer against Android SDK APIs and
generated Go bindings. Android emulator runs, physical-device typography and
text selection, and TalkBack checks are **NOT RUN**.

### Secure text fields

Native Android, UIKit, AppKit, Win32, Windows GPU, Linux GTK 4, WebView and
TUI advertise `secure-text-field/v1`. Win32 and Windows
GPU mask the input and block copy, cut and reveal. UIKit masks the input by
default with an optional Show/Hide toggle that re-masks on resign-active,
background, or screen leave, blocks copy and cut, disables autocorrection and
smart punctuation, and keeps `accessibilityValue` and `accessibilityHint` nil.
The field starts empty on each open, and a successful action clears the
submitted value. UIKit preserves the entered UTF-8 bytes and also clears the
submitted revision after an admitted commit reports an unknown outcome. Rejected
input and later edits stay available. Drafts recover ordinary fields on the same
form. See the
[field contract](component-contracts.md#secure-text-fields)
and the Gallery's **Secure text field**.

Both regular Windows Gallery builds passed. The private-desktop Win32 test
checked the password style and native UI Automation value protection. Only
that Windows-only test covers the read-only style and the message filter
that blocks copy, cut, the context menu and reveal. The portable GPU tests
cover masking, copy and cut protection, the accessibility snapshot and
refusal to start a composition session. They also run the keyboard loop
with a stand-in keyboard and input method: typed characters and editing keys
reach a focused secure field without a composer update, both on a fresh
window and after an ordinary field left its composer behind. A Windows-only
provider test checks UI Automation password properties. Portable controller and runtime tests cover action admission,
clearing, draft recovery, checkpoints, file drops, and file and service
continuations. UIKit Foundation checks verified Go-marshaled Gallery and
read-only/disabled secure screens, volatile-only storage, draft/checkpoint
exclusion, re-masking, exact UTF-8 submission, and clearing on leave or after
an accepted or admitted-unknown action. The UIKit sources compiled and linked
against the iOS Simulator SDK. Manual clipboard, keyboard,
input-method and screen-reader checks, an end-to-end GPU UI Automation client
check, interactive iOS Simulator UI runs, physical iOS device runs, and
VoiceOver acceptance are **NOT RUN**.

### Sliders

Native Android, UIKit, AppKit, Win32, Windows GPU, Linux GTK 4, WebView and
TUI advertise `slider/v1` for [stepped integer sliders](component-contracts.md#sliders).
The Gallery has a gain slider and a disabled reference. UIKit uses a stepped
`UISlider` with exact integer snapping, a live value readout, VoiceOver
increment/decrement by `step`, and disabled/busy/modal gating. Win32 uses a
native trackbar with a UI Automation provider that reports the range in app
units. Windows GPU uses its existing slider and exposes the same value and step
through RangeValue.

The two Windows CLI builds succeeded. The hidden Win32 Gallery fixture sent
keyboard messages and used a UI Automation client to read the label, bounds,
step, and value and to set the gain. The GPU fixture exercised keyboard input
and the RangeValue provider without opening a window. Both restored a draft
and saved the current value through the Gallery action. Shared tests checked
validation and refusal of fallback support. UIKit Foundation checks decoded the
Go-marshaled Gallery slider screen and exercised exact step snapping and
VoiceOver stepping; UIKit sources compiled and linked against the iOS Simulator
SDK. The native Android, AppKit, UIKit, Win32, Windows GPU, Linux GTK 4, WebView and
Android WebView synthetic profiles
open the slider; other profiles refuse it.
Foreground keyboard and pointer interaction, end-to-end GPU UI Automation,
screen-reader speech, interactive iOS Simulator UI runs, physical iOS device
runs, and VoiceOver acceptance are **NOT RUN**.

### WebView form controls, progress, and rich text

`render/webview` advertises `number-field/v1`, `secure-text-field/v1`,
`slider/v1`, `progress/v1`, and `rich-text/v1` in its `hello` handshake, with a
single retry omitting those capabilities if an older Go runtime rejects them as
invalid capabilities.

- `number-field/v1` renders `<input type="text">` with `inputmode="decimal"`
  (or `numeric` for a non-negative single-integer range), preserving partial
  edits and trailing zeros across Go validation and drafts.
- `secure-text-field/v1` renders `<input type="password" autocomplete="off"
  spellcheck="false">` with an accessible Show/Hide toggle (`aria-pressed`,
  `"Show <label>"` / `"Hide <label>"`), re-masks on `visibilitychange`,
  `pagehide`, and navigation, excludes values from `sessionStorage` drafts,
  checkpoints, non-action commands, and HTML validation responses, and clears
  and re-masks when an action succeeds or its outcome cannot be confirmed.
- `slider/v1` renders `<input type="range">` with `min`, `max`, `step`,
  clamping and snapping, a live `<output>` readout, `aria-label` and
  `aria-valuetext`, and disabled/busy gating during in-flight actions.
- `progress/v1` renders a semantic `<progress>` bar (determinate with clamped
  `value`/`max` and summary text, or indeterminate with `value` omitted per the
  HTML specification). Action refreshes can add, update, or remove progress
  above an open editor while preserving its buffer.
- `rich-text/v1` renders coalesced literal text nodes and `<strong>` runs via
  DOM APIs without `innerHTML`, skips malformed span entries, and preserves
  existing DOM nodes and selection on unchanged refreshes. A full screen
  snapshot clears omitted progress and replaces the page if its content kind
  changes.
- Collection refreshes update rows, hidden values, and action controls before
  binding the new list instance. A late collection read that encounters an
  editor leaves the destination editor's draft ownership intact.

Node unit tests in `render/webview/form_controls_richtext.test.cjs`, Go
HTTP/runtime Gallery integration tests in `render/webview/webview_services_test.go`
and `render/webview/webview_test.go`, headless Chromium refresh tests in
`render/webview/webview_internal_test.go`, draft ownership tests in `nativeui`,
and synthetic profile alignment checks in `cmd/gofastr-native` cover these
behaviors. Interactive browser,
WebView2, WKWebView, Android WebView visual checks, and screen-reader checks
are **NOT RUN**.

### List reordering

Native Android, AppKit, UIKit, Win32, Windows GPU, Linux GTK 4, WebView and TUI advertise `list-reorder/v1`. An opted-in
ordinary list sends adjacent moves (`moveBefore` / `moveAfter`) through a
registered Go action. It keeps the moved row selected by ID and restores
focus to that row without stealing focus from search or filter inputs. An
open detail keeps its draft. The terminal uses Alt+Up and Alt+Down while
the list has focus.
UIKit provides edit-mode drag reordering (`Reorder` /
`Done` with adjacent-step clamping), VoiceOver `Move up` / `Move down` custom
actions, and labelled non-drag `Move up` / `Move down` entries in the row
actions menu, while keeping row order authoritative with Go on refresh or
rollback after failure and selectively downgrading `list-reorder/v1` for older
Go runtimes. See [UIKit components](../../render/ios/docs/components.md).
Linux GTK 4
renders per-row accessible Move up and Move down buttons (`Move <title> up` /
`Move <title> down`), disables invalid boundary and disabled-row moves, and
cleanly downgrades `hello` when connecting to an older Go runtime that does not
recognize `list-reorder/v1`. Native Android renders accessible **Move up** and
**Move down** buttons on reorderable rows, disables boundary moves and moves
across disabled neighbors, gates moves while commands, navigation, modal
presentations, or device services are active, and restores accessibility focus
to the same Move button after refresh when it is still enabled. The moved row
takes focus when that direction is no longer available. The renderer leaves
focus on outside controls. While an action or presentation runs, a leave
question is open, a sheet covers the list or the screen is blocked, the list
offers no moves and refuses them. See the Gallery's **Lists → Reorder a list**.

Both Windows CLI builds succeeded. Portable tests covered boundary,
disabled, stale and unavailable moves, moves while other work is pending
and the move announcement, legacy `hello` downgrade, and verified that the
original detail session kept its edits. Win32 tests checked button text,
disabled state, Enter activation and row focus. Portable GPU window tests drove
keyboard and accessibility actions, checked the button and row semantics, and
verified stable row identity and focus return after a move. Portable Linux GTK 4
tests verified per-row `moveBefore`/`moveAfter` targets, boundary and
disabled-row gating, busy/modal gating, dispatch through
`nativeframe.Controller` against Gallery `/lists/reorder`, focus target
tracking, and `CGO_ENABLED=0` Linux `amd64` and `arm64` cross-compilation. With
GTK 4.18 under Xvfb, a regression test checked that focus restoration does not
use the borrowed widget after a model splice and that the deferred scroll
resolves the moved row's position after a second refresh. Controlled JVM tests
compile unmodified `render/android/SectionedLists.java`, round-trip Gallery's
reorderable list from Go, verify boundary and disabled-neighbor disabling,
TalkBack content descriptions, busy/navigation/modal gating, Move button
activation and accessibility focus after a reorder, keyboard focus on the moved
row, outside focus preservation, and legacy-hello downgrade. The tests dispatch
Java-emitted reorder payloads back into a fresh Gallery `nativeui.Runtime`. The
native Android renderer compiled against the Android SDK and generated Go
bindings.
Compiled AppKit checks decode Go-marshaled
Gallery reorder lists, verify Move Up / Move Down button states and VoiceOver
labels, boundary and disabled-neighbor disabling, Option+Up / Option+Down
shortcuts, busy and modal gating, focus return to the moved row after refresh,
and dispatch the emitted `row`/`moveBefore`/`moveAfter` payloads back into the
Go Gallery reorder handler.
Executable Swift fixtures covered UIKit wire
decoding, Move up / Move down payload generation, drag clamping, boundary and
disabled-row guards, busy/loading/modal/unnegotiated gating, selective legacy
`hello` downgrade, and authoritative rollback/reconcile; the optimized UIKit
library compiled and linked against the iOS Simulator SDK. The all-profile inspection opened the Gallery
demo under native Android, AppKit, UIKit, Win32, Windows GPU, Linux GTK 4, WebView,
and Android WebView. Manual keyboard and pointer checks, interactive iOS Simulator runs, physical
iOS-device VoiceOver and Dynamic Type checks, interactive macOS
AppKit Gallery runs, VoiceOver, Intel Mac runtime checks, external UI Automation
clients, live Linux GTK 4 desktop runs on Wayland or X11, Orca, screen-reader
speech, Android emulator runs, physical-device layout and interaction, and
TalkBack checks are **NOT RUN**.

### Live updates

The controller in `render/nativeframe` implements `live/v1`, and the
window advertises it. While a list whose screen declares `Live` is on view
(the list itself, or the list beside a screen opened from it) and no form,
sheet, presentation, question or request is open, the controller asks the
runtime to watch the list's data. A new data version reads the list again
with the same query; the selected row and the screen open beside it stay,
and the list keeps its scroll position. The same version is watched again
after 150 ms. Opening a screen, typing a search or running an action ends
the watch, and closing the window ends one in flight. The status line
says "Live updates", or "Live updates stopped." with the reason after a
failed watch; they start again when the list is next opened or read for a
new query. The controller tests and the GPU window's tests cover this on
the fixture's live list. NOT RUN in this window on Windows.

### Foreground text-to-speech (Win32 and Windows GPU)

Win32 and Windows GPU advertise `text-to-speech/v1` with the `speak` operation
when a Windows SAPI5 voice is available; `speech-recognition/v1` remains
unadvertised and refused. An explicit screen action starts synthesis off the UI
thread through pure-Go SAPI5 COM (`ISpVoice`) with `SPF_IS_NOT_XML | SPF_ASYNC`.
The worker matches optional BCP 47 `Language` tags against installed SAPI5
voices and returns `unsupported` if no voice matches. Cancellation purges
active playback with `SPF_PURGEBEFORESPEAK` on navigation, modal sheets,
minimizing or hiding the window, window close, or shutdown. The next utterance
waits for the previous worker to release its voice. Stale completions from
inactive screens settle as `cancelled` without disturbing the current screen,
draft, selection, or focus. See
[Windows foreground speech](../speech.md#windows-win32-and-gpu).

Portable tests verify request validation, flag sanitization, purge-on-cancel,
voice language matching, runtime admission, controller foreground ownership,
and GPU dispatch/teardown. Windows tests verify real SAPI5 COM probing across
STA (`RPC_E_CHANGED_MODE`) and MTA (`S_FALSE`) apartments and controlled Win32
dispatch, Escape cancellation, and close cancellation. Audible speaker playback
and screen-reader coexistence checks are **NOT RUN**.

### Attachment cards and previews

Win32 draws `Screen.Attachments`, `Screen.Images`, `Screen.FilePreview`
and the `gofastr.media/v1` component. Linked cards open registered preview
screens in the window's owned sheet. The current editor and list stay open.
A dirty editor checkpoints its draft before opening the sheet. Escape or
Close returns focus to the card. The media section scrolls when it needs
more room, and Tab brings each card into view.

The sheet draws image previews and read-only text, including Markdown
source. Files without a supported preview show the name, type, size and
an unavailable message. A linked card exposes a named button with UI
Automation Invoke. A passive image exposes its alternative text and the
image role. The preview text exposes its name and read-only value.

Win32 advertises `pdf-preview/v1` when the Windows PDF APIs are available.
The same sheet offers **Preview PDF**, **Previous page** and **Next page**
for app-provided PDF bytes. Win32 and Windows GPU share the in-memory
decoder and [its source and raster limits](../files-services.md#pdf-previews-on-windows).
Closing the sheet or replacing its document cancels the render and drops
its result.

On Windows 10, a private-desktop fixture rendered both pages of a PDF and
checked the pixels, page buttons, editor draft, selection and focus after
closing the sheet. It also checked cancellation after closing the sheet or
owner window and verified that a late page did not reach a reopened sheet.
Interactive and assistive technology checks for Win32 PDF previews were
NOT RUN.

On Windows 10, `TestWindowAttachmentPreviews` drove an app fixture with
preloaded attachments through real Win32 controls. It checked thumbnail
and full preview pixels, a click at the edge of a thumbnail, Tab, Enter,
Space, Escape, UI Automation and a held Enter after the sheet opened.
Removing an attachment left the existing editor and its unsaved text in
place. `TestWindowAttachmentReturnsToLiveList` checked that a live refresh
after dismissal kept the query, scroll position, selection and card focus.
File dialog use and screen-reader listening for this change are NOT RUN.

## macOS native renderer (AppKit)

`build --platform macos --renderer native` turns a `nativeui` app package
into a `.app`: `gomobile bind -target=macos`, a generated Swift host plus
`render/macos` compiled with `swiftc` for this Mac's architecture, an
`Info.plist`, and an ad-hoc signature. `run` opens it. Release builds,
universal (`x86_64` plus `arm64`) builds and `--screenshot` are not
supported yet.

The renderer draws a three-column split view: tabs as a sidebar source
list with SF Symbols, the current list, and the selected row's screen in a
detail column with Back and Cmd-[. Toolbar actions with an icon are SF
Symbol buttons; the others sit in a More menu. Row actions are in a
context menu. Text screens are read-only text views.

Every screen is opened through the runtime's command protocol as the
`appkit` renderer, so forms get the same editor and draft policy as on
iOS. Field kinds text, multiline, toggle, select, date, time, number
(`number-field/v1`), secure-text (`secure-text-field/v1`) and slider
(`slider/v1`) are drawn as Mac controls, with labels in a trailing-aligned
column; a document form (a note) shows its title and text full width and its
other fields in a disclosure section. `Screen.Progress` (`progress/v1`) draws a
horizontal `NSProgressIndicator` with its label and status/percentage text
above the pane's content. Edits are checkpointed to Go 250 ms after typing
stops. Leaving a form with unsaved changes (choosing another row or tab,
Back, closing the window, quitting) asks with the form's own Keep Draft,
Keep Editing and Discard words, as a window sheet; a form without a draft
offers only Keep Editing and Discard. An edit made while a save runs is
kept: the result is read again for the newest buffer. Forms work in either
column, including an app whose root screen is a form. A saved new item stays
open beside the list and is selected there. Direct screen attachments,
JPEGs, and file previews are drawn in a scrollable media section.
AppKit also negotiates the `gofastr.media/v1` adapter used by Notes.
Other component types display an unavailable notice.

A list's search is a toolbar search field over the list, read again 0.3 s
after typing stops; the field keeps its text and focus while the list
reloads. Select and switch filters are sections of a Filter menu in the
toolbar, with the current choice checked; other filter kinds are not
offered. A search or filter change starts from the first page, and Load
More under the list reads the next one. A content table that takes a
selection allows several rows (Cmd-click, Shift-click) up to its maximum:
one row opens beside the list, several are counted in the detail column,
and the list's actions get the selected row IDs. The selection is kept by
ID across reloads. Ordinary detail and sheet lists highlight one row for
navigation, and their actions carry the full selection supplied by Go.
A `sheet` navigation opens a window sheet with its own
stack, Back, and buttons at the bottom: the primary action is the default
button, a form gets Cancel and a screen without actions Close, and Escape
cancels (asking first when a form has unsaved changes). Pop goes back in
the sheet; dismiss ends it and reloads the list. The renderer advertises
`sheets/v1`. Presentations (`presentation/v1`) are alert sheets: the first
non-cancel choice is the default button, cancel choices take Escape,
destructive ones are marked, and an option list is radio buttons or
checkboxes. Return never confirms a destructive choice. An answer Go
refuses asks again with the reason and keeps the options picked.
Context-menu actions find their row by ID when chosen, so a list that
reloads while the menu is open cannot send them to another row. Cancel on
a sheet asks about each form in it with unsaved changes, bringing a lower
one to the top first.

The generated AppKit host advertises bounded documents, single-file streams
(`stream`), pane drops (`drop`) and multi-file imports (`multi-import`) under `files/v1`. A custom
AppKit host can omit the batch finalizer to omit `multi-import`. Actions
open an Open or Save As panel on the initiating window or app sheet. Screens that declare
`Screen.FileDropAction` accept a single local file drop on the active
front pane or app sheet after negotiating both `stream` and `drop`.
Hover checks the pasteboard and pane eligibility. Busy state, covering
sheets, standalone application-modal windows, and stale screen or revision
targets block admission. After a drop, a worker resolves file references
and rejects directories, symlinks, Finder aliases, pipes and sockets,
disallowed extensions, and oversized files. The worker checks the opened
descriptor again before streaming, and paths stay inside the host.
Small documents retain
the 1 MiB ceiling, while streams use bounded chunks and enforce the
application's import limits. A single-file import yields a process-owned Go
handle, and `FileRequest.MultiPick` streams up to 32 selected files in picker
order under per-file and combined byte limits, rejecting invalid or over-limit
selections whole and releasing all snapshots on cancellation, error or owner
loss. Save As keeps the draft open and replaces the destination after the
streamed copy closes successfully. The owning window or app sheet holds the
cancellable copy sheet. See [typed file services](../files-services.md).

AppKit advertises `table/v1` for shared sortable tables (`Screen.Table`), drawn
with a native `NSScrollView` and `NSTableView` (`NSTableHeaderView`, horizontal
and vertical scrolling, `↑` / `↓` header indicators, and accessible sort labels
and help). Local sorting matches `nativeui` for case-sensitive UTF-8 text and
signed 64-bit integer columns with stable source-order tie-breaking. Single-row
selection syncs into declared screen action values, Return/Enter or double-click
opens an enabled row's destination, disabled rows refuse selection and
activation, and empty tables show the table's empty message (`"No rows."` by
default). Sort order, selected row ID (pruning removed or disabled rows), scroll
position and keyboard focus survive same-route refreshes; sort order, selected
row ID and scroll position also survive Back navigation in the detail column and
app sheets, and reset on route changes or fresh opens; interactions are gated
while requests or modal sheets are active. Interactive macOS AppKit Gallery
runs, double-click mouse checks, VoiceOver checks, and Intel Mac runtime checks
for sortable tables are **NOT RUN**.

AppKit advertises `read`, `write`, `read-image`, `write-image`, `read-files`,
and `write-files` under `clipboard/v1` (with selective `hello` downgrade when
an older Go runtime rejects the file operations), and HTTP(S) handoff `open`
under `open-url/v1`. A Go action
admitted for the active window or app sheet can read up to 64 KiB of UTF-8
text, write text, clear with an empty write, read or copy bounded PNG images
(up to 1 MiB and 2048 pixels per side, PNG-only via `public.png`, returning
`unsupported` for TIFF or other non-PNG formats, with
`NSPasteboard.data(forType: .png)` loading the pasteboard item before checking
the 1 MiB bound and foreground window enforcement), read or copy one to four
bounded files totaling at most 1 MiB (staging copies in private `0700`/`0600`
numbered slots with atomic writes, rollback on failure, prior-batch cleanup
after `NSPasteboard.writeObjects` succeeds, teardown cleanup, foreground window
enforcement, and `lstat`/`O_NOFOLLOW | O_NONBLOCK`/`fstat` regular-file local
reads), or hand a
validated link to macOS. The typed result reports the observed OS outcome. An
outcome-only continuation leaves the live editor and focus in place. See
[AppKit clipboard and external links](device-services.md#appkit-clipboard-and-external-links)
and [Reading and copying clipboard files](device-services.md#reading-and-copying-clipboard-files).

AppKit advertises `text` and `files` under `sharing/v1`. A Go-admitted action
opens the system chooser in its foreground window or app sheet. The provider
can receive up to 64 KiB of plain text, up to four bounded documents totaling
1 MiB, or both, with an optional subject. AppKit validates filenames, MIME types
and bounds before staging documents in private temporary directories (`0700`
directories, `0600` files) and deletes the staged files immediately on
completion, cancellation, failure, timeout or owner loss. AppKit reports
provider handoff, cancellation or failure through the typed continuation.
Outcome-only responses leave the draft, selection and focus in place.
See [AppKit text sharing](device-services.md#appkit-text-sharing) and
[AppKit file sharing](device-services.md#appkit-file-sharing).

AppKit advertises `print/v1` with the `pdf` operation. A non-committing Go
action admitted for the foreground window or app sheet can submit a bounded
in-memory PDF (up to 1 MiB, 64 pages, and 16,384 points per edge) through
PDFKit and a window-modal `NSPrintOperation` sheet. The adapter validates the
operation, `application/pdf` media type, canonical leaf filename, base64
payload, `%PDF-` header, and in-memory `PDFDocument` before constructing print
UI, refusing encrypted, locked, zero-page, malformed, and out-of-bounds
documents cleanly as failed without echoing raw PDF bytes. Background windows
return `denied`, concurrent requests fail without disturbing an active print
sheet, and owner loss cancels the active sheet and settles once as `cancelled`.
Outcomes leave the live editor draft, selection, and pane focus in place. See
[Print a PDF on macOS (AppKit)](../files-services.md#print-a-pdf-on-macos-appkit).

AppKit advertises `sectioned-list/v1` and `list-reorder/v1`. Sectioned lists
render non-selectable `NSTableView` group headers in declared order, omit empty
sections, display the list's empty message when every section is empty, and
keep row selection and keyboard focus on the same stable row ID across section
reorders and cross-section moves while pruning removed or disabled IDs. A
same-list refresh keeps this selection when another row's detail is open.
Reorderable lists show accessible Move Up and Move Down row buttons (with
VoiceOver labels naming the row and direction), matching context-menu items,
and Option+Up / Option+Down keyboard shortcuts. Moves disable at boundaries and
beside disabled rows, respect busy and modal/sheet guards, submit `row` with
`moveBefore` or `moveAfter`, and return focus to the moved row after refresh.
Context-menu moves expire when the list instance or the displayed move changes.
Compiled AppKit tests cover real Go-marshaled Gallery sectioned and reorderable
list screens and round-trip reorder payloads through the Go Gallery handler.
They also exercise a mounted list with another row's detail open and activate
menu items retained through changes to adjacent rows and the list instance.
Interactive macOS AppKit Gallery runs, VoiceOver checks, and Intel Mac runtime
checks are **NOT RUN**.

An attachment card or linked thumbnail opens its registered Go screen
in a sheet owned by the main window or the initiating app sheet. A
dirty editor checkpoints before the open. If typing advances while the
open is in flight, the preview is retired and the editor stays active.
Closing the preview preserves the source editor, its text selection,
and the selected list row. Actions on the preview use the regular Go
command flow. A media refresh updates the source pane without opening
its editor again. File previews present bounded JPEG data, up to 16 KiB
of selectable plain text, explicit **Preview PDF** in-memory PDF pages
(`pdf-preview/v1` via `PDFKit` off the main thread into static bitmaps, at
most one active PDF preview per renderer/window, with **Previous page** /
**Next page** controls, `Page N of M`, viewer-scoped keyboard navigation, and
cancellation on dismissal), or file metadata with an unavailable message.
Quick Look and playback remain unavailable.

AppKit advertises `secondary-windows/v1` and downgrades cleanly against older
Go runtimes that reject it. A screen action with a literal `Action.WindowRoute`
(such as Gallery's **Open draft in new window** button) opens a secondary
top-level `NSWindow` with its own `nativeui` connection, navigation stack,
draft buffer, sheets, file panels, busy state, title, and initial first
responder, capped at 8 open secondary windows. Re-invoking the same route
restores and focuses the existing secondary window. Closing a secondary window
prompts only that window's unsaved edits, sends `disconnect` for its
connection, and leaves other windows untouched. Closing the primary window or
quitting checks dirty secondary windows before the primary window and checks
all windows again after each leave decision. New edits need a leave decision.
Discard takes effect after all windows approve. Keep Editing or a busy window
cancels the close, preserves the edits and draft of any window that chose
Discard, and leaves every window and connection open. A failed draft clear
also cancels the close. AppKit re-checkpoints all attempted discards and
reports any recovery write that fails. Runtimes that advertise
`recoverableCloseDiscard` preserve the original conflict baseline during
that recovery. Older runtimes use the original choice when closing or
quitting would discard a single draft. If several drafts would be discarded
together, the close is cancelled before any draft is cleared.

AppKit synchronizes the current main window's `Screen.AppMenu` groups into
`NSApp.mainMenu` alongside the standard App, Edit, Go and Window menus, and
maps `nativeui.Action.Shortcut` (`Ctrl+` / `Ctrl+Shift+`) to Command and
Command+Shift key equivalents for the focused pane or active app sheet.
Main-menu fallback uses the same focus and key-repeat rules as the window.
Explicit selection of an enabled menu entry invokes the top screen's action.
Standard text-editing shortcuts (`Cmd+C`, `Cmd+V`, `Cmd+X`, `Cmd+A`, `Cmd+Z`,
`Cmd+Shift+Z`) and App/Window shortcuts (`Cmd+Q`, `Cmd+W`, `Cmd+H`, `Cmd+M`)
are preserved. Triggering an enabled menu item or shortcut routes through the
same action handler, live unsaved form values, list selection, and
pending-action guards as the action button. Menu items and shortcuts are
blocked while busy, under a sheet, modal presentation, or leave prompt, during
IME marked-text composition, when the window is not foreground, or after
screen replacement and window close.

AppKit registers a native menu-bar item (`NSStatusItem`) named for the app
with **Show**, the active front pane's Go screen actions (`NotificationAreaMenu`
when declared, otherwise `Screen.Actions` with primary actions first, honoring
`disabled` and capped at 32 entries), and **Close**. Screen actions disable and
refuse dispatch while busy or while a sheet or modal alert owns the window,
re-validate screen route, pane identity and eligibility before activation and
dispatch, and reconcile in-progress text edits. **Show** restores miniaturized
or hidden windows and focuses the active sheet or modal window. **Close**
reconciles the same edits and follows the window's normal unsaved-draft
prompts. Both paths preserve untouched and disabled fields' wire values.
Stop disables menu dispatch immediately and removes the item on the main
thread. Window close and teardown also remove the item.

Differences from iOS and gaps: search and the Filter menu exist only for
the list in the content column, not for a list in the detail column or a
sheet. A search or filter change in an ordinary content table keeps the
selected rows that are still listed (iOS clears the selection). An option
list is not scrolled, so a presentation with many options grows tall, and
a chosen radio button cannot be cleared. Legacy share effects and
`protection` remain unavailable.

Checked on an Apple silicon Mac (macOS 27) with `examples/notes/notesnative`
in dark mode, driven through the accessibility API:

- Tabs: Notes, Files and Settings in the sidebar; switching showed each
  list; selecting a Settings row showed it in the detail column with
  subtitles wrapping to the column.
- New note opened an editor; setting the title showed "Unsaved changes ·
  draft kept on this device"; setting the body and pressing Done saved the
  note, which appeared in the list, selected, with the editor still open.
- With an unsaved edit, switching tabs showed the "Keep your draft?" sheet.
  Keep Editing returned to the editor with the Notes tab and the note's row
  selected again. Discard switched tabs, and reopening the note showed its
  saved title. Keep Draft switched tabs, and reopening the note restored the
  draft.
- Quitting with that draft asked first; Keep Draft quit, and after a
  relaunch the note opened with the draft restored.
- Note details opened, and the Pinned switch changed.
- `examples/speech/speechnative`, whose root screen is a form: an edit to
  its text reached the form, and quitting asked to discard it with only
  Keep Editing and Discard.
- Search "renderer" left one note under "Search results"; clearing it
  brought back all three. The search field kept focus and its text while
  the list reloaded.
- The Filter menu listed View, Filter by tag and Sort as sections; Archived
  showed "Archived notes" with "No archived notes."; Active returned.
- Trash selected on two notes asked with no default button (Escape is
  Cancel); Cancel left all three notes.
- Selecting two notes showed "2 Items Selected". Archive selected asked
  "Archive 2 selected notes?"; Apply archived both and left "No
  Selection". In the Archived view, Unarchive selected brought them back.
- Tag selected showed a dialog with one radio button per tag. Apply with
  none chosen asked again with Go's message; Work tagged the note, and No
  tag cleared it.
- About opened as a window sheet with Done as its default button; Done
  ended it.
- With an unsaved edit in the open note, selecting two other notes asked
  first; Keep Editing restored the note and its selection, and Discard
  moved on to the count.

A Swift test, run by the `macOS desktop` CI job, compiles the renderer and
checks decoding, the column
decisions (sheets included), the toolbar split, the SF Symbol names,
restored draft values, the form status line, the leave prompt's words,
date round trips, a list's query values and page reset, the Filter menu,
the selection value, selection kept across a reload, the order of a
presentation's buttons and its Return default, a context menu acting
on its row after a reload, and a leave reply that arrives after more
typing keeping the form open. Go tests check that a macOS build is refused
on other hosts, that the xcframework must hold exactly one macOS slice,
and that `run --screenshot` is refused.

The AppKit media fixture exercises attachment cards, JPEG bounds and
dimensions, component event matching, plain-text and PDF fallback,
stale activation, and the Go action and media refresh path. It checks
that Escape closes an owned preview, including one over an app sheet,
and that the source view, list selection, editor focus and draft
survive. The CLI-built Notes app was also exercised on an Apple silicon
Mac (macOS 27.2.1) through the accessibility API with an isolated data
directory. The Markdown preview exposed literal, read-only source, a photo
opened as an image, and a PDF showed its metadata and unavailable message.
Closing the previews kept the selected note, unsaved body and editor focus.
Physical keyboard and VoiceOver acceptance are NOT RUN.

The AppKit PDF preview Swift fixture (`render/macos/pdf_print_test.go`) ran locally
on Apple silicon (macOS 27.2.1) and runs in the `macOS desktop` CI job
(`macos-26-arm64`). It compiles against the macOS SDK and exercises real
`PDFKit` rasterization for minimal single-page, multi-page, and rotated PDFs,
explicit **Preview PDF** activation (zero parses or bitmaps on display alone),
window/renderer-scoped single active PDF coordination across multiple PDF
previews on one screen (including cancelling an in-flight render when
activating another viewer), **Previous page** / **Next page** controls,
boundary disabling, focus handoff, viewer-scoped keyboard navigation (not
stealing keys from an `NSDatePicker` or table outside the viewer), and
`Page N of M` labels inside owned preview sheets. It verifies clean
unavailable notices for corrupt, non-PDF, empty, zero-page,
encrypted/password-locked, oversized-byte, and oversized-page inputs, and
confirms in-flight render cancellation, timeout handling, zero retained
preview state after dismissal of the preview sheet or owning window, and
preservation of source editor drafts, selections, and focus. The stalled
worker fixtures check that repeated switches replace the waiting payload,
that timeout and owner loss release it before the running render resumes,
and that only the latest waiting request reaches the decoder. Cross-platform
Go tests (including Linux CI) verify `MacPDFBounds` against the shared Go
policy in `render/internal/winhost` and `device/files.MaxBytes`, as well as
`pdf-preview/v1` alignment with the `appkit` inspect profile. Live
interactive PDF sheet viewing, VoiceOver, and Intel Mac checks are NOT RUN.

Typing that lands while a leave request is on its way keeps the form open
("You kept typing, so this form stayed open."), and typing after a leave
was approved, while the next screen opens, is checkpointed into the
draft before the form closes. Both races last as long as one in-process
call, so they were not produced in the running app; the unsaved-changes
prompt, Keep Editing and Discard were checked again after the change.

File actions were checked on Apple silicon with macOS 27.2.1 and the
macOS 27.2 SDK. The ad-hoc-signed Notes app opened the native panels
through Import note and Export. Escape cancelled both panels. An
oversized document reported failure and the next Open imported one
UTF-8 note. Save As wrote the expected Markdown bytes from the unsaved
editor. Keep Draft on quit restored that same buffer after relaunch.
A separate app using the standard native build opened both panels as
children of its app sheet and wrote the expected export bytes.
The Swift SDK test covers transfer limits, provider error mapping,
duplicate callbacks and settlement after a lost acknowledgement.
File-action VoiceOver, full keyboard-only navigation, cloud-provider
transfers and Intel runtime checks were NOT RUN.

For streams, the AppKit executable fixture on macOS 27.2.1 with the
macOS 27.2 SDK exported and re-imported 2,097,169 matching bytes through
controlled chooser callbacks. It exercised copy-sheet ownership, chooser
and copy cancellation, loss of the initiating app sheet, one result per
operation, and removal of staging files. Cancellation and an export
source error both preserved the prior destination bytes. The normal
native CLI built and signed Gallery. A fixture linked to that Go framework
exported 2,097,152 bytes and matched the saved file's SHA-256 to Gallery's
Go import continuation.

For multi-file import, the AppKit executable fixture on Apple silicon with
macOS 27.2.1 and the macOS 27.2 SDK exercised `multi-import` advertisement
alongside `stream`, multi-selection `NSOpenPanel` configuration on an owning
app sheet, ordered copying (including empty files within the combined budget),
path-free `file-result` payloads, whole-batch rejection for over-count, empty,
per-file, combined-total, missing, disallowed-extension, directory, symlink
and FIFO selections, copy cancellation, owner-sheet revocation during Open,
during copy, and after copy before settlement, and preservation of the unsaved
form draft, first responder and text selection. Go end-to-end tests through
`macfilebind` and `nativeui.Runtime` verified ordered snapshot bytes after
removing originals, scratch cleanup after handle close, limit cleanup and
pre-settlement revocation. The legacy Swift initializer advertises `stream`
and `drop` without `multi-import`. Go negotiates that same hello and checks
all three file operations.

NOT RUN for streams and multi-file import: live interactive `NSOpenPanel`
multi-selection by hand, manual Open and Save As, keyboard and VoiceOver,
cloud and sandboxed file providers, and macOS 14 or Intel runtime
acceptance. See [the remaining stream work](../files-services.md#stream-a-file).

For single-file drag and drop, the AppKit executable fixture and real
`nativeui.NewRuntime` + `macfilebind` round-trip test ran on Apple silicon
with macOS 27.2.1 and the macOS 27.2 SDK. They verified `files/v1`
`["stream", "drop"]` negotiation, legacy runtime downgrade to `["stream"]`,
disabled drops when the hello reply omits the contract, end-to-end chunked
streaming of an 80 KiB regular file into Go with matching SHA-256 and metadata, refusal of multi-file, mixed, non-file URL, directory,
symlink, Finder alias, FIFO, disallowed-extension, oversized, busy,
sheet-blocked, alert-blocked, background-pane, and stale-revision drops,
highlight clearing, and cancellation on progress Cancel, sheet dismissal,
and window close while preserving unsaved drafts. They also verified that
AppKit stays responsive during a deliberately stalled metadata lookup,
that a standalone application-modal window blocks drop registration and
admission, and that Stop releases each outstanding ticket once before
backend shutdown during both admission and copying. The checks left zero
temporary files behind.
NOT RUN for AppKit drag and drop: interactive Finder drag-and-drop runs,
VoiceOver checks, and Intel Mac runtime checks.

The clipboard and link executable fixture ran on Apple silicon with macOS
27.2.1 and the macOS 27.2 SDK. It used an isolated AppKit pasteboard and
a controlled URL handler. It checked text bounds, clear and read outcomes,
handoff acceptance and rejection, window and sheet ownership, lost result
acknowledgement, and retention of the live draft and first responder. The
image clipboard executable fixture used a private `NSPasteboard.withUniqueName()`
pasteboard and checked exact PNG `write-image` to `read-image` round trips,
2048-pixel boundary images, trailing-byte trimming after `IEND`, direct PNG
reads when `public.tiff` is also present, `unsupported` reads for empty,
text-only, TIFF-only (valid and corrupt), JPEG-only, file-URL, and custom-UTI
pasteboards, oversized and corrupt PNG failures, strict base64 and invalid
`write-image` rejections that leave the existing pasteboard untouched,
unsaved draft/selection/focus retention across a lost acknowledgement,
non-foreground `denied` rejection, and dismissed-sheet `cancelled` owner loss.
Go tests checked AppKit admission, unadvertised refusal, and stripping of binary
image and file bytes from raw action replies, traces, errors, retained action
records on admitted and refused writes, and chained `service-result` replies
and replays. The clipboard files executable fixture on Apple silicon with macOS
27.2.1 and the macOS 27.2 SDK used a private `NSPasteboard.withUniqueName()`
pasteboard and private temporary staging root to check `write-files` to
`read-files` round trips (1 and 4 files, duplicate filenames in one batch,
Unicode filenames, exact 1 MiB combined boundary, `0700`/`0600` staging
permissions, `UTType` MIME resolution and `application/octet-stream` fallback,
and Go `device/sharing.ClipboardResult` wire validation), quoted-semicolon MIME
types (`text/plain; note="a;b"`), Unicode-whitespace-only filename rejection
and `"file-1"`/`"file-2"` read fallbacks, prior-batch cleanup only after
`writeObjects` succeeds, partial-staging rollback, symlinked staging-root
rejection, teardown cleanup on `renderer.stop()`, `unsupported` reads for
empty/text-only/image-only/web-URL-only/custom-UTI pasteboards, `denied` for
unreadable files and non-foreground windows, `cancelled` for dismissed-sheet
owner loss, `failed` rejections for >4 files, >1 MiB combined, 0-byte files,
directories, symlinks, FIFOs without blocking, mixed pasteboards, and
non-`file://` or remote-host URLs, Finder file-reference URL reads, draft and
focus retention across lost acknowledgement recovery, and selective legacy
`hello` downgrades.
The normal native CLI built and ad-hoc signed Notesnative (for the text
clipboard slice). NOT RUN for clipboard and links: live Finder and cross-app
general-pasteboard copy/paste by hand, interactive browser handoff, macOS
pasteboard permission prompts, keyboard and VoiceOver verification, and Intel
Mac or other OS versions.

The text sharing fixtures on Apple silicon with macOS 27.2.1 and the macOS
27.2 SDK exercised admission, pane and sheet ownership, provider callbacks,
chooser dismissal, timeout and owner loss. They checked a byte-identical
result retry after acknowledgement loss, one Go continuation, and retention
of the live draft, text selection and first responder. A separate AppKit
probe opened the system chooser from an app sheet after an asynchronous
callback. The native CLI built and ad-hoc signed Gallery, and strict
signature verification passed.

The file sharing fixtures on Apple silicon with macOS 27.2.1 and the macOS
27.2 SDK exercised `sharing.ShareFiles` admission, file-only and text-plus-file
requests, filename and MIME validation, file-count and individual/combined
byte bounds, private `0700`/`0600` temporary staging, duplicate and
case-equivalent filename isolation, symlinked staging-root refusal, busy
rejection, pane and sheet ownership, provider callbacks, chooser dismissal,
timeout, owner loss, and immediate temporary-directory cleanup across every
terminal path and rejected request. They also checked a byte-identical result
retry after acknowledgement loss and retention of the live draft, text
selection and first responder.
NOT RUN for sharing: live interactive `NSSharingServicePicker` / AirDrop / Mail
chooser and provider interaction, recipient delivery, keyboard-only use,
VoiceOver, Intel and other macOS versions.

AppKit app-menu and shortcut fixtures ran on Apple silicon macOS through
`GOWORK=off go test -count=1 ./render/macos/...`. They checked Go wire
decoding, `NSMenu` group/item construction and ordering alongside standard
App/Edit/Go/Window menus, `Command` and `Command+Shift` key equivalent
mapping, preservation of standard Edit shortcuts (`Cmd+C`, `Cmd+V`, `Cmd+X`,
`Cmd+A`, `Cmd+Z`, `Cmd+Shift+Z`) while a text editor is first responder,
suppression during marked-text IME composition in both multiline and
single-line text inputs, live unsaved draft and multi-selection submission,
split-view focus routing and active-sheet ownership, application dispatch
of an installed detail shortcut with sidebar focus, main-menu routing of a
shared chord to the focused pane, key-repeat suppression, explicit selection
with sidebar focus, and guards for busy commands, modal presentations, leave
prompts and background state. The fixtures also checked deferred rebuilds
during menu tracking and target/item cleanup across navigation, in-place
screen replacement and window close.
NOT RUN for AppKit menus and shortcuts: live interactive macOS menu-bar
tracking, physical keyboard and IME input, VoiceOver, and Intel Mac checks.

Local AppKit PDF printing fixtures on Apple silicon with macOS 27.2.1 and the
macOS 27.2 SDK exercised `print/v1` `pdf` negotiation, request and `PDFKit`
document validation (operation, `application/pdf` media type, canonical leaf
filename, strict base64 and 1 MiB ceiling, `%PDF-` header, encrypted/locked,
zero-page, page-count and page-dimension bounds), real `NSPrintOperation`
construction (job title, print/progress panel flags, fit pagination, in-memory
`PDFDocument`), and the `didRun` bridge's distinction between confirmed
cancellation and submission failure. The Go test decoded both outcomes from
the renderer's `service-result` commands. The fixtures also exercised
completion, non-foreground `denied` rejection, concurrent busy
rejection, window and sheet ownership, owner-loss cancellation on sheet
dismissal, `windowWillClose` and `stop()` cleanup, byte-identical result retry
after acknowledgement loss, and retention of the live draft, selection and
focus. Go tests also checked `appkit` runtime admission, retained-byte clearing,
continuation restrictions, and `inspect` profile alignment.
NOT RUN for AppKit PDF printing: interactive system print dialog interaction,
physical printer output, Save-to-PDF workflow, keyboard-only dialog navigation,
VoiceOver, and Intel or other macOS versions.

AppKit advertises `number-field/v1`, `secure-text-field/v1`, `slider/v1`, and
`progress/v1`. Executable Swift checks in `render/macos` decode real
Go-marshaled Gallery screens (`/gallery/number`, `/gallery/secure-text`,
`/gallery/slider`, and `/gallery/progress`) and exercise raw numeric edits,
disabled controls, and validation errors. AppKit checks examine the active
secure input and editor for masked accessibility values and disabled Copy
and Cut. They submit byte-distinct, canonically equivalent edits and check
the exact UTF-8 bytes in the action. They also push a screen while a newer
secure edit is present, then check that Back restores the ordinary edit and
submits no hidden secure text. Secure input stays out of checkpoints and
completions, and accepted actions clear the submitted input. Tests exercise
slider min/max/step snapping and clamping, disabled and busy gating, live action
submission, determinate (0%, partial, 100%, clamped) and indeterminate progress
states, in-place refresh updates, and animation cleanup on unmount. Synthetic
`gofastr-native inspect` checks confirm the `appkit` profile matches renderer
declarations and opens all four Gallery demos.
NOT RUN for AppKit form and status controls: interactive macOS AppKit Gallery
runs, VoiceOver checks, and Intel Mac runtime checks.

AppKit also advertises `grid/v1` and `rich-text/v1`. Opt-in collection grids
(`List.Grid`, `GofastrMacGrid.swift`) lay out up to 128 equal-width tiles in
row-major order inside a scrollable container, clamping columns (1–6) to pane
width on resize, with title/subtitle/badge content, header/footer and empty
states, single and multi selection synced into screen action values, removed
and disabled ID pruning on refresh, arrow-key and Home/End focus movement
skipping disabled tiles, click/Return activation, accessible tile labels and
descriptions, stable-ID selection and focus across same-query refreshes,
reflows and Back navigation, and busy/modal interaction gating.
Read-only rich text (`Screen.RichText`, `GofastrMacRichText.swift`) decodes
literal UTF-8 spans safely (skipping malformed entries), applies bold system
font runs across coalesced UTF-16 ranges without interpreting HTML or Markdown,
mounts a read-only selectable `NSTextView` with automatic link and data detection
disabled, skips redundant re-binds on unchanged spans, and restores clamped
selection across in-place refreshes.
Checked on Apple silicon macOS in `TestRendererCompilesAndDecides`,
`TestAppKitGalleryGridAndRichTextNegotiation`, and
`TestAppKitGridCollectionRuntime`. The fixtures cover Go-marshaled Gallery
grid and rich-text screens, empty grid rows encoded as an empty array and
as null, canonical search and filter changes with overlapping IDs, paging,
push and Back, and runtime rejection of grid swipe actions. The action
payload checks cover a grid query change followed by Back in the detail
stack and ordinary detail and sheet lists with two Go-preselected IDs.
NOT RUN for AppKit collection grids and rich text: interactive macOS AppKit
Gallery runs, VoiceOver checks, and Intel Mac runtime checks.

The menu-bar status item executable fixture ran on Apple silicon with macOS
27.2.1 and the macOS 27.2 SDK using an injected `MacStatusBarHost` so automated
runs do not touch the live macOS menu bar. It checked title, tooltip and
accessibility-label setup, blank/control-character rejection, clean removal on
stop, window close and `deinit`, menu synchronization across navigation and
screen replacement, `NotificationAreaMenu` and `Screen.Actions` projection
(primary ordering, `disabled`, invalid labels and the 32-entry cap), window
restore and active-sheet focus, busy, sheet and modal-alert gating, and
stale-click rejection across route changes and transient busy states while
a menu is open. It checked that status actions and **Close** collect live
text edits and preserve empty enabled and disabled toggles. **Close** skips
draft prompts on a clean form and follows the main-window and sheet prompts
for unsaved drafts. It also checked that a worker can stop the backend while
the main thread waits, with menu clicks refused before AppKit cleanup runs.
NOT RUN for the menu-bar item: interactive macOS menu-bar UI runs against the
live system status bar, VoiceOver checks, and Intel Mac runtime checks.

The secondary-window fixtures compiled the real AppKit renderer sources and ran
both on Apple silicon with macOS 27.2.1 (macOS 27.2 SDK) and in the `macOS
desktop` CI job on `macos-26-arm64`. They exercise literal route validation,
legacy `hello` capability downgrade, independent secondary `NSWindow` sessions
against both controlled fixtures and a live `nativeui.NewRuntime` running
Gallery with `behavior.NewFileDraftStore`, same-route reuse, unique per-window
`NSToolbar` isolation across simultaneous secondary windows and toolbar
refreshes, independent busy state, sheet and file-panel ownership, attached
sheet-parent window ownership resolution, per-window unsaved-edit leave prompts
and draft recovery, bounded window-cap enforcement and slot release on
`windowWillClose`, primary-window close sequencing and `shouldTerminate()`
behavior across dirty (Keep Editing and Discard via `MacWindowHooks.replyTerminate`)
and busy secondary windows, `disconnect` cleanup across all connections, and
weak-reference deallocation without retain cycles. The Apple silicon fixtures
also check that cancellation after an earlier Discard keeps both editors dirty,
preserves the stored draft, and leaves all runtime connections and sessions
open. The live runtime fixture then fails the second of two draft clears
after unlink and checks that quit is cancelled, both editors stay dirty,
and both drafts are recoverable from the file store. A successful retry
clears both drafts. The fixtures also check that primary-window close handles
new edits and work started while the primary leave prompt is open. On Apple
silicon, the legacy AppKit fixture checks Discard Changes for a dirty primary
window on close and quit with both accepted and downgraded secondary-window
hellos. On Apple silicon, the shutdown fixture calls `stop()` with a primary
and a secondary window open. It checks that each connection disconnects once
and none remain at backend stop, both on the main thread and on a worker
while the main thread waits.
NOT RUN for secondary windows: interactive multi-window macOS UI runs,
interactive Cmd-Q termination runs, VoiceOver and keyboard-only checks, and
Intel Mac runtime checks.

NOT RUN: VoiceOver itself, light mode, keyboard-only use (Tab, arrows,
Return), typing through the keyboard and input methods (the check set
field values through accessibility), saving tag, date and time values, a
validation error from Go, a save whose outcome is unknown, row actions on
notes, an Intel Mac, Load More against a list longer than one page, a
form in a sheet, a checkbox (multiple) presentation, the selection
maximum, screenshots of sheets and alerts (the window was on another
Space, so only the accessibility tree was read).

## macOS web host (WKWebView)

`build --platform macos --renderer webview` binds a WebView app package
(`Start`, `Stop`, `Handle`, `Open`, `Bridge`, as on the phones) with
`gomobile bind -target=macos` and compiles one generated Swift file: a
window holding a WKWebView that loads `gofastr://app` through a scheme
handler into the Go app, with the same `gofastr` message bridge as the
iOS host. The window shows the page's title and reopens where it was
closed. The menus add Reload Page (Command-R), Back and Forward
(Command-[ and Command-]) and Enter Full Screen. `http`, `https` and
`mailto` links open in the default browser or mail app. A file input opens
the Open panel as a sheet; `alert`, `confirm` and `prompt` open as alert
sheets. Development builds turn on the Web Inspector. Data lives in
Application Support under the bundle identifier.

On the Mac the pages use `mobileui.MacOS` (`mobileui.ForGOOS` picks it
for `darwin`): tabs in a sidebar, a toolbar with gray icon buttons and
bordered text buttons, 13-point text and 28-point controls, compact rows
that highlight on hover, no tap feedback, the system focus ring, and a
blue accent (lighter in dark mode, with dark ink on filled controls, so
both pass WCAG AA). A document form has no focus ring around its body.
The Mac stays quiet about haptics. App text written for phones stays as
written: the Notes example still says "Tap New note". Checked on one Mac
in dark mode and, with the app forced to the light appearance, in light
mode: the list, its search field, an empty list, the editor and a saved
note. The native services the iOS host adds through `gofastrServices` (camera,
share sheet, files and the rest) are not wired, so the pages fall back as
they do in a browser.

Checked on one Mac with `examples/notes/notesmobile`, driven through
accessibility and keystrokes sent to the app's process: the notes list
loaded in dark mode; New note opened the editor; typed text showed the
unsaved-draft line; Done saved the note and it appeared in the list; the
note opened and Command-[ went back; after quitting and opening the app
again the note was still listed. Go tests check the build plan and the
generated host, including that a build that is not debuggable has neither
the Web Inspector nor the check hook.

NOT RUN: external links, the Open panel, JavaScript dialogs, streamed
responses (server-sent events), light mode, VoiceOver, an Intel Mac.

## Windows web host (WebView2)

`build --platform windows --renderer webview` compiles a WebView app
package (`Start`, `Stop`, `Handle`, `Open`, `Bridge`, as on the phones)
with a generated `main` package placed by `go build -overlay`, as
`--renderer gpu` does: no gomobile, `CGO_ENABLED=0`, `-H=windowsgui` and
the `render/windows/manifest` import. The output is
`dist/desktop/windows/<Exe>.exe`.

The host, `render/webview2`, drives WebView2 over COM from Go with
`golang.org/x/sys/windows` and no other dependency. It does not use
WebView2Loader.dll: it reads the installed Evergreen runtime's folder
from the EdgeUpdate registry key and calls `EmbeddedBrowserWebView.dll`
itself. The runtime is not shipped. When it is missing, the app says so
and offers to open Microsoft's download page.

The page loads at `https://app.gofastr.invalid/`. A `WebResourceRequested`
filter on that origin sends every request to the app's `Handle`. The
`.invalid` name never resolves on the network, and `https` makes the page
a secure context, which `crypto.randomUUID` and other APIs require. A
custom scheme would need WebView2's custom-scheme registration, which
only newer runtimes have.

Streams work differently from iOS and macOS. WebView2 reads the whole
body of an intercepted response before the page sees any of it, so an
endless Server-Sent Events answer never delivers an event. Microsoft's
documentation for `ICoreWebView2WebResourceResponse` says as much, and a
stream that handed data over as it arrived stalled the page here. The
host therefore adds a script to every document that replaces
`EventSource` for the app's own origin: it asks the host over web
messages to open the stream, the host calls `Open` and posts the body
back in chunks, and the script parses the events. Other origins get the
browser's `EventSource`. An `Accept: text/event-stream` request that
still reaches the filter gets 204. The stream ends when the page closes
it, navigates away, or the window closes. As a browser's `EventSource`
does, a source whose stream ends or cannot be opened reconnects after
the retry delay with `Last-Event-ID`, and an answer other than 200
`text/event-stream` closes it for good. Node tests run the script with
a fake `chrome.webview`: a CRLF split between chunks, a reconnect with
the last event ID and `retry` delay, `close` cancelling a reconnect, and
a 204 closing the source. The reconnect on Windows is NOT RUN.

`bridge.js` posts to `window.chrome.webview` with the same `gofastr`
message shape as iOS and macOS, and the host passes it to `Bridge`. A
native form's answer is shown as the next document. An answer for an
address with a fragment is kept under the address without it, which is
what the following request asks for; a unit test covers the key, and
the Windows re-check below showed an answer for `/native#result`. The
window shows the
page's title, reopens at its last size, position and maximized state,
and follows the Windows theme for the title bar and the background
behind the page. Ctrl+R and F5 reload, Alt+Left and Alt+Right go back
and forward, and F11 toggles full screen. `http`, `https` and `mailto`
links open in the default app; other schemes, such as `file:`, are
blocked. A link that asks for a new window opens in this one. DevTools
are on only in a development build, and desktop builds are always
development builds today. WebView2's data and the app's data live in
`%LOCALAPPDATA%\<ID>`, WebView2's under `WebView2`.

The pages use `mobileui.IOS`: `mobileui.ForGOOS("windows")` has no
Windows case and falls back to it. App text written for phones stays as
written.

Checked on one Windows 10 PC (x64, WebView2 Runtime installed, dark
mode), driven through UI Automation and keystrokes sent to the window:

- `examples/notes/notesmobile`: the notes list loaded with the page's
  title in a dark title bar; New note opened the editor; typed text
  showed the unsaved-draft line; Done saved the note and it appeared in
  the list; the note opened with its title and text; Alt+Left went back
  and Alt+Right forward; Ctrl+R reloaded; F11 filled the screen and
  returned; after closing with the title-bar X and opening the app again
  the note was still listed and the window came back at its size,
  position and maximized state. Notes' pages open no event stream.
- A throwaway test app for what Notes does not use: a `POST` body
  reached `Handle`; a 302 redirect landed on its target; a
  `target=_blank` link opened in the same window; a `file:` link was
  blocked; a bridge form answer was shown as the next page; an
  `EventSource` on the app's origin kept receiving events.

After link classification, header handling, form answers and the
`EventSource` script moved to `render/internal/webhost`, the Notes flow
above (list, New note, Done, open, Alt+Left, Alt+Right, Ctrl+R,
relaunch) passed again on the same PC, as did a new throwaway app: a
`POST` body reached `Handle`, an `EventSource` received three events, a
302 landed on its target, and a bridge form answer for `/native#result`
was shown, found by its URL without the fragment. A response with an
invalid header name and a NUL in a value still loaded.

Go tests check the build plan, the generated host (including that a
build that is not debuggable has no DevTools), link classification,
shortcuts, header handling, the saved placement, the stream messages and
the `EventSource` script.

NOT RUN: clicking an external `http` or `mailto` link (unit-tested
only), the missing-runtime message, light mode, Narrator, a high-DPI
second monitor, ARM64 and 32-bit x86, Windows 11, a release build
(desktop release builds are refused), file inputs and JavaScript
dialogs.

## Linux web host (WebKitGTK)

`build --platform linux --renderer webview` compiles a WebView app
package (`Start`, `Stop`, `Handle`, `Open`, `Bridge`, as on the phones)
with a generated `main` package placed by `go build -overlay`, as
`--renderer native` does for Linux: `GOOS=linux CGO_ENABLED=0`, so it
builds on any operating system, and GOARCH comes from the environment.
The output is `dist/desktop/linux/<Exe>`. `run` starts it on a Linux
computer and refuses elsewhere.

The host, `render/webkitgtk`, is written in Go over `purego` with no cgo.
It opens `libgtk-4.so.1` (GTK 4.10 or later) and
`libwebkitgtk-6.0.so.4` with `dlopen` when the app starts. WebKitGTK is
not shipped. When it is missing, the app names the package to install on
Debian and Ubuntu, Fedora and Arch, on stderr and in a dialog, and exits
with status 1.

The page loads at `gofastr://app`, the same origin as the iOS and macOS
hosts. `gofastr` is a URI scheme registered with the web context and
marked secure and CORS-enabled, so the page is a secure context and
`fetch` works. WebKitGTK cannot intercept `http` or `https` requests the
way WebView2 can, so a custom scheme is the only way to serve the app.
Every request on it reaches `Handle` with its method, headers and body;
a body over 64 MiB gets 413. A scheme request cannot answer with a
redirect, because WebKitGTK ignores a 3xx status there. When the app
answers a page load with a redirect, the host serves a small page that
calls `location.replace` with the target, so the target takes the
redirect's place in history.

A request with `Accept: text/event-stream` goes to `Open`, and its body
reaches the page as it arrives: the response's stream is a pipe the host
writes to as the app's stream returns data. Server-Sent Events therefore
need no replacement `EventSource`, unlike on Windows. The stream ends
when the page closes it or navigates away, or the window closes.

`bridge.js` posts to `window.webkit.messageHandlers.gofastr` with the
same `gofastr` message shape as iOS and macOS, and the host passes it to
`Bridge`. A native form's answer is shown as the next document, also
when its address has a fragment. Only the main frame reaches `Bridge`,
as on macOS and Windows. WebKitGTK does not tell a message handler
which frame sent a message, so the host registers its handler with a
reply in an isolated script world that no page script can see. Two
scripts injected into the top frame only relay between them: one in the
page's world defines `window.webkit.messageHandlers.gofastr`, the other
in the isolated world passes each message to the handler, over DOM
events on the document. A frame from another origin cannot reach that
document. The host also refuses a message unless the window's page is on
the app's origin. Node tests run the two scripts against a shared
document.

The window is a `GtkApplicationWindow` with a header bar that shows the
page's title and Back and Forward buttons, which follow the history.
Ctrl+R and F5 reload, Alt+Left and Alt+Right and the Back and Forward
keys go back and forward, F11 toggles full screen, and Ctrl+W and Ctrl+Q
close the window. It reopens at its last size and maximized state; GTK 4
cannot place a window, so the window manager picks the position. The
header bar, the pages (through `prefers-color-scheme`) and the web
view's background follow the desktop's dark style, read from the
settings portal and updated while the app runs. WebKitGTK paints a page
that sets no background in the web view's color, so in dark style such a
page shows its default black text on dark gray. `http`, `https`
and `mailto` links the user follows open in the default app; other
schemes, such as `file:`, are blocked. A link that asks for a new window
opens in this one. A valid app ID makes the app single-instance: a
second launch shows the running window. If the web process crashes, the
page reloads. DevTools are on only in a development build, and desktop
builds are always development builds today. The app's data lives in
`$XDG_DATA_HOME/<ID>`, or `~/.local/share/<ID>`, and WebKit's data and
cache under it in `WebKit`.

The pages use `mobileui.IOS`: `mobileui.ForGOOS("linux")` has no Linux
case and falls back to it. App text written for phones stays as written.

Checked in a Docker container, not on a Linux desktop: Debian trixie
(linux/arm64) with GTK 4.18.6 and WebKitGTK 2.54.3, under Xvfb at
1280 × 800 with the openbox window manager, a D-Bus session bus, and
a settings portal for the dark style. The executables
were built on an arm64 Mac with `GOARCH=arm64 go run ./cmd/gofastr-native
build --platform linux --renderer webview`. WebKit's sandbox cannot
start in an unprivileged container, so the runs set
`WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS=1`; the app does not set it.
The window was driven with `xdotool` and captured with
`import -window root`; the screenshots were looked at and are not
committed.

- `examples/notes/notesmobile`: the notes list loaded with the page's
  title in the header bar; New note opened the editor; typed text showed
  the unsaved-draft line; Done saved the note and it appeared in the
  list; the note opened; Alt+Left went back and Alt+Right forward, and
  the Forward button turned off at the end of the history; Ctrl+R
  reloaded; Ctrl+Q closed the app with status 0. After a relaunch the
  note was still listed. The app's database, WebKit's data and the saved
  window size were under the app's data directory. The app printed no
  GTK warnings or criticals.
- Dark style: the app opened dark with the desktop set to dark, and the
  header bar, the page and the background turned light and dark again
  when the setting changed while it ran, also after pages had loaded.
  `xdg-desktop-portal-gtk` with dconf supplied the setting in the first
  runs; it later stopped passing changes on, and a stand-in portal
  that answers `ReadOne` and sends `SettingChanged` drove the last runs.
  A page with no colors of its own showed black text on the dark gray
  background, hard to read.
- A throwaway test app outside the repository for what Notes does not
  use: the page was a secure context at `gofastr://app`; Ctrl+R loaded
  the page again; a `fetch` POST body and a plain HTML form's POST body
  reached `Handle`; a 302 redirect landed on its target, and Back from
  there returned to the page before it; a `target=_blank` link opened in
  the same window; a `file:` link was blocked; `https` and `mailto` links
  reached a stand-in default handler; a bridge form answer was shown as
  the next page, also for a form whose action ends in `#result`, at that
  address and without a second request to `Handle`; the main frame
  reached `Bridge`, while a `data:` frame, a sandboxed `srcdoc` frame, a
  `srcdoc` frame, a `blob:` frame and a frame on the app's origin found
  no `window.webkit` and sent nothing; an `EventSource` kept receiving
  events sent every half second, and leaving the page closed the app's
  stream; F11 hid the
  header bar and returned; the maximized state and a new size came back
  after a relaunch; a second launch exited with status 0 and left one
  window; Ctrl+W closed the window with status 0.
- With `libwebkitgtk-6.0.so.4` moved away, the app printed the message,
  showed it in a dialog and exited with status 1.

Go tests check the build plan and the generated host (including that a
build that is not debuggable has no DevTools), link classification,
shortcuts, header handling, the redirect page, the saved placement,
WebKit's directories, the dark style colors and the missing-WebKitGTK
message; they run on every operating system. `go vet` for linux/amd64
and linux/arm64 passed on macOS.

NOT RUN:

- A Linux desktop session (GNOME, KDE) and Wayland. Only X11 under Xvfb
  was used.
- amd64. The host ran only on linux/arm64.
- Orca and the accessibility tree, HiDPI scaling and high contrast.
- The host's refusal of a main-frame message from a page on another
  origin: WebKit itself blocks a top-level `data:` page, so the check
  never ran.
- File inputs and JavaScript dialogs.
- An `EventSource` reconnect after the app ends its stream, and a
  redirect answer to `fetch`.
- Recovery from a web process crash.
- A release build (desktop release builds are refused).
- GTK and WebKitGTK versions other than 4.18.6 and 2.54.3.

Known gaps: no app icon, `.desktop` file or packaging; the native
services the iOS host adds (camera, share sheet, files and the rest) are
not wired, so the pages fall back as they do in a browser.

## macOS desktop renderer

The GPU renderer's Ebitengine code builds for Windows, macOS and Linux. On macOS it
draws with Metal, uses Cmd for copy, cut, paste and select all, and copies
and pastes through `pbcopy` and `pbpaste`. The opt-in
`GOFASTR_DESKTOP_GPU_TEST=1` check opened a real Metal window on an Apple
silicon Mac with a Retina display: the back buffer matched the window at the
display scale, the custom paint node and the selected-row indicator read back
from the buffer, and the paused table kept its viewport while 20,000 rows
arrived. Log Explorer ran and drew sharp text at 2x. A clipboard round trip of
non-ASCII text without `LANG` set passed.

The window exposes its controls through NSAccessibility. Each element of
the scene's accessibility snapshot (the one the Windows UI Automation
provider reads) becomes an `NSAccessibilityElement` subclass instance, and
the content view answers for its children, hit testing and the focused
element. Roles map to their AppKit counterparts: buttons, check boxes,
pop-up buttons, text fields and areas, a table with rows, a tab group with
tab buttons, a menu button with its menu and items, a slider, headings and
static text. An attribute is settable only where the scene would keep the
change: AppKit reports settability from the element's class, so each set
of setters has its own subclass, and a field that turns read-only moves to
one without `setAccessibilityValue:`. Actions are queued and run on the UI
thread like keyboard input. Notifications are posted when a snapshot's
hash changes: focus, value, title, selected rows and children, menu
opened, element destroyed and layout; a status line change is an
announcement. Unit tests cover the role, value and frame mapping, the
refusals, the notification list, and the real Objective-C objects without
a window.

A throwaway client outside the repository read a test window through the
macOS Accessibility API (`AXUIElement`), by process, with no input sent to
the desktop. It read the tree (roles, descriptions, values, screen frames,
enabled and selected states), found AXValue settable only on the editable
field, and hit-tested a button, a check box and a table row to the right
elements. It pressed a button, a check box and a tab, set the editable
field's text, selected a row, moved the focus to a field, a check box and
a tab, opened the menu button, moved within its menu and picked an item;
each reached the view's callback. The application's focused element
followed each move, including while a text field held the focus, when
Ebitengine's text input view is the first responder. An `AXObserver`
received the focus, value, selected children, selected rows, menu opened,
layout, element destroyed and announcement notifications. The devices
companion's window read the same way: tab group, heading, Refresh, the
device table and its rows, splitter and status.

NOT RUN: a VoiceOver listening pass (it needs a person), an Intel Mac, and
text input through accessibility beyond replacing the whole value (no
selected-text or insertion-point attributes). A write to a read-only
field's value is ignored, but AppKit still reports success to the client;
the field reports AXValue as not settable.

Not on macOS: the Win32 native-control renderer (`Host.NativeControls`
returns an error), a native menu bar, and Mac text-editing shortcuts beyond
Cmd+A/C/X/V (Option and Cmd arrows). Text entry with a real input method
(Japanese, Chinese) is NOT RUN; Ebitengine's macOS text input is used but
untested here. The Notes desktop command still needs Windows for its
single-instance lock.

Views can add a `Draw` surface that takes pointer press, drag and release
events, a `Slider`, and `View.Animate` for per-frame redraws. Unit tests
drive surface events, slider click, drag and keys, and the animate frame mode
without a window. Most build for macOS, Windows and Linux; CI runs them
on macOS and on Linux. With `GOFASTR_DESKTOP_GPU_TEST=1`, the `waveform` package
animated eight 55,000-bucket waveforms for 300 frames on the same Mac:
Update+Draw p99 was 2.9-3.3 ms, and frames arrived every 8.3 ms (120 Hz).
Drawing one rectangle per pixel column was fast enough, so waveforms are not
cached as textures. The slider's UI Automation RangeValue pattern and a
Windows run of these controls are NOT RUN.

## nativeui screens in the GPU window

`desktop.RunScreens` opens a GPU window (`render/desktop`) that draws a
`nativeui` app's screens from the same `render/nativeframe` frames the
Win32 window draws, so it has the same navigation, drafts, sheets,
search and presentations. It names itself `gpu` in the runtime's
`hello`, which `nativeui` accepts, and keeps the app's data in
`%LOCALAPPDATA%\<ID>` on Windows, `~/Library/Application Support/<ID>`
on macOS and `$XDG_DATA_HOME/<ID>` on Linux (see
[Linux GPU window](#linux-gpu-window)).

- [`nativeui.Action.Shortcut`](desktop-renderers.md#keyboard-shortcuts-for-screen-actions)
  invokes actions in the focused pane or active sheet. Windows and Linux use
  Control. macOS uses Command and reserves Command+Q, Command+Shift+Q and
  Command+W. Focused fields handle select all, copy, cut and paste before
  screen actions. Both use the letter from the keyboard layout. Windows tests
  simulated US, Dvorak and AZERTY key presses and checked both modifier
  mappings, split-pane focus, submission of the current draft and sheet
  ownership. Open menus, choices, alerts and active text composition blocked
  dispatch. Interactive GPU runs on Windows, macOS and Linux, physical keyboard
  tests with alternate layouts, live input methods and screen-reader checks
  for these shortcuts were **NOT RUN**.
- On Windows, `nativeui.Screen.AppMenu` shows the top screen's native menu
  bar, including when the top screen is beside its list. A sheet, prompt
  or pending command disables the bar. Selecting an item uses the screen's
  current editor values. Notes offers Save note and Export in its File menu.
  A Windows fixture selected menu items through the system menu loop on a
  private desktop. It checked draft submission, modal ownership and release
  of replaced menu handles. An opt-in DirectX fixture at 150% display
  scaling kept the client and framebuffer sizes and editor focus through
  menu attachment, selection and removal. Interactive GPU menu use, GPU
  hardware and assistive technology acceptance: NOT RUN.
- Windows GPU apps can use `nativeframe.App.NotificationAreaIcon` or
  `--notification-area-icon` to show the same [notification-area menu as
  Win32](#windows-native-renderer). Open restores the window or focuses its
  native dialog. Close uses the GPU window's draft guard.
  `Screen.NotificationAreaMenu` uses the active main-window pane and its live
  field values. A modal sheet, prompt or pending command blocks authored
  actions. The renderer drops stale choices if the pane, menu, owner or icon
  registration changes before dispatch. Private Windows desktop tests checked
  restore, live draft submission, guarded close, stale selections, and icon
  cleanup after a synthetic `TaskbarCreated` message and window destruction.
  Notes built through the normal GPU CLI with the flag enabled. Interactive
  tray clicks and keyboard use, an actual Explorer restart, GPU hardware,
  UI Automation, screen readers and other platform runs were NOT RUN.
- Tabs are a tab strip. Each screen has a toolbar with Back, its
  heading and its actions. Actions with an icon are icon buttons, the
  rest are in a More menu, and the primary action comes last. Back and
  More are icon buttons too.
- A screen's composable view (`view/v1`) fills the pane below its toolbar,
  and a full-bleed `ScreenTheme` drops the pane's padding and, without Back
  or actions, its toolbar. Actions refresh it with `view-patch/v1` in place;
  see [Composable views in the GPU desktop window](#composable-views-reusable-native-primitives-and-extension-codegen).
- A list beside the selected item is a split view. Its rows are two
  lines, as on macOS: the title over the subtitle in a smaller, muted
  face, with the metadata (a state or a size) at the right, read by a
  screen reader as "title, subtitle, metadata". A list with
  multiple selection shows check boxes, since arrow keys in a table
  select rows. Search, select and toggle filters, and Load More work as
  on Windows. Typing in the search box is kept until the results for it
  arrive.
- Form fields are text inputs, text areas, switches and select boxes.
  Date and time fields are text inputs showing `YYYY-MM-DD` and `HH:MM`.
- A screen's text alone in a pane, such as the devices companion's app
  log, is a read-only text area: the wheel, the arrow keys and Page Up
  and Page Down scroll it, and its text can be selected and copied.
  Beside a list or a form, and in a sheet, the text is a paragraph as
  before.
- Sheets, the keep-or-discard question, presentations and alerts are
  modal dialogs. Escape cancels a sheet, keeps editing, and answers a
  dismissible presentation with its cancel choice.
- On Windows, the GPU window advertises text, PNG and file clipboard reading and writing
  and external HTTP(S) handoff, plus text sharing when the chooser is available.
  It calls the Windows APIs on the GPU window's owning thread and sends the outcome through the same Go
  service protocol as Win32. GPU screen tests with simulated handlers
  checked read, clear, handoff, rejection of an invalid URL and retention
  of the open draft. Live clipboard access, browser handoff, hardware
  acceptance and screen-reader checks for these actions: NOT RUN. On Linux,
  the GPU window advertises bounded UTF-8 `clipboard/v1` (`read`, `write`)
  and `open-url/v1` (`open`) when host display tools resolve (see
  [Linux GPU window](#linux-gpu-window)), while PNG clipboard images and
  sharing remain unavailable.
- On macOS, the GPU window advertises `clipboard/v1` (`read` and `write`, with
  empty writes clearing the clipboard) and `open-url/v1` (`open`) for direct
  screen actions. Requests check active, key and visible window ownership.
  Clipboard workers use the original UTF-8 plain-text pasteboard type with a
  64 KiB read ceiling. URL workers invoke `/usr/bin/open -- <url>` with a
  timeout. A window close request cancels pending work and runs the draft
  check after settlement. Go tests checked operation negotiation, explicit
  action admission, foreground checks, URL validation and argument separation,
  text size and validity, redaction, cancellation and draft retention. Tests
  on macOS used a private pasteboard to reject RTF-only and EPS-only data and
  verify that text with RTF or EPS headers is published as plain text. An
  empty write clears the pasteboard through AppKit. The test checks that
  the clear removes every item and subsequent reads return no text.
  Interactive macOS GPU window launch, general pasteboard access, browser
  handoff, and VoiceOver checks for these services: **NOT RUN**.
- On Windows, the GPU window also advertises `network/v1` (`status`) through
  the same Network List Manager adapter as Win32; portable GPU screen tests
  checked discovery, connected, disconnected, failure, draft preservation, and
  shutdown teardown. Manual Wi-Fi or Ethernet toggling, metered networks, and
  accessibility checks: **NOT RUN**. macOS and Linux GPU hosts leave
  `network/v1` unavailable.
- The GPU window draws `Screen.Attachments`, `Screen.Images`,
  `Screen.FilePreview` and the `gofastr.media/v1` component used in Notes.
  Cards show the filename, file type and size. Click, Enter, Space and
  accessibility Invoke open the app's registered destination in a sheet.
  Escape closes it and returns focus to the card. A dirty editor checkpoints
  before opening the sheet. Media refreshes after an action without replacing
  the open editor or its text controls. The window draws bounded JPEG previews
  and displays supplied text as plain text, including Markdown source. It
  decodes images as they come into view and keeps at most 16 preview textures.
  Files without a supported preview show their metadata and a fallback message.
  Windows Go tests checked text previews, PDF fallback, accessibility semantics,
  removal, and the retained draft and list selection. OS picker use, screen-reader
  listening, and macOS and Linux window runs of the attachment cards: NOT RUN.
- Windows GPU can render an authorized PDF from `FilePreview.PDF`. **Preview
  PDF** starts a Windows.Data.Pdf worker. The window displays one bounded
  raster page at a time and discards results after the preview closes or
  changes. The file actions remain available if a page fails to render or the
  Windows PDF runtime is unavailable. See [file previews](../files-services.md#pdf-previews-on-windows)
  for source and raster limits.
  On Windows 10, the DirectX fixture checked pixels in the photo thumbnail,
  photo detail and both pages of a PDF. It also checked focus restoration and
  release of the page texture. The Notes fixture selected a PDF through a
  controlled picker, navigated pages, closed the sheet during decoding, and
  checked the retained editor and draft. The native decoder test exercised a
  corrupt PDF, an oversized input and an oversized page. Manual UI, the OS
  picker and screen-reader testing for the Windows GPU PDF preview: NOT RUN.
- Win32 and Windows GPU advertise `print/v1` for a bounded PDF when their
  local print and PDF APIs are available. Notes exposes **More → Print PDF**
  on the attachment detail and a **Print PDF** button on Win32 attachment
  sheets. The action opens the Windows print dialog for its window or sheet.
  The shared adapter rasterizes one page at a time and reports submission
  after `EndDoc` succeeds.
  [Print a PDF on Windows](../files-services.md#print-a-pdf-on-windows)
  documents the result statuses and limits. Windows tests used a controlled
  chooser and submission to check validation, cancellation, unavailable
  providers, and confirmation. The private-desktop Win32 Notes fixture checked
  window and sheet ownership, focus, and the retained editor draft across
  cancellation, failure and simulated job acceptance. The GPU Notes fixture
  checked the open preview, focus and draft. Native print dialog UI, live
  spooler submission, physical printing, and print accessibility: NOT RUN.
- Win32 and Windows GPU advertise `ocr/v1` with `recognize` after activating
  the Windows OCR engine for a profile language without prompting. An explicit
  action supplies one private PNG or JPEG and runs recognition off the UI
  thread. Worker cancellation and owner closure revoke the image handoff. Go
  tests checked operation negotiation, byte and dimension limits, continuation
  settlement, late results, draft and selection retention, and focus
  restoration across both renderers, including Win32 private-desktop controlled
  and live Gallery fixtures. The local recognizer on Windows 10 build 19045
  with `en-US` read `SAMPLE TEXT` from the Gallery image. Manual interactive
  OCR window checks, other Windows versions and languages, and screen-reader
  testing: NOT RUN. See
  [local text recognition](../files-services.md#local-text-recognition-on-windows).
- A list whose screen declares `Live` refreshes itself (`live/v1`)
  while it is on view, alone or beside the screen opened from it, and no
  form, sheet or dialog is open. The controller watches its data through
  the runtime and reads the list again with the same query when the data
  changes, keeping the selected row, the screen beside it and the scroll
  position. The status line says "Live updates", or "Live updates
  stopped." with the reason after a failed watch.
  `TestScreensLiveListRefreshesItself` drives it without a GPU: a new row
  arrives above the open one, which stays open and selected, and a failed
  watch stops the updates and says so. On 9 Dec 2026, on one Mac, the
  devices companion (with its live device list, from #135) ran from
  source in the GPU window: booting the iOS 26.5 simulator turned its
  row from "Shut down" to "Ready" within 8 seconds without Refresh, and
  shutting it down turned it back, with "Live updates" in the status
  line. The Win32 and GTK windows on a display: NOT RUN.
- The Windows GPU host opens Windows Open and Save As dialogs for small
  `files/v1` documents up to 1 MiB. Export leaves the note draft open.
  Windows GPU and native Android also advertise `files/v1` operation
  `stream` for one file through the same picker lifecycle, and Windows GPU
  advertises `folder-import` for bounded folder selection via `IFileOpenDialog`
  (`FOS_PICKFOLDERS`) with deterministic sorted snapshots and off-thread
  chunked copies. The scan reads directory names in bounded batches. Copies
  use Windows directory handles and verify the identities recorded by the scan.
  Gallery exported
  and re-imported 2 MiB on Windows with a matching SHA-256. The native Android
  Gallery APK built for ARM64 and x86-64. Android runtime acceptance was NOT RUN.
  Interactive Windows GPU folder picker dialogs and screen-reader checks were
  NOT RUN.
  The macOS GPU host reports file requests as unavailable. The Linux GPU host
  uses XDG Desktop Portal (`org.freedesktop.portal.FileChooser`) when available
  on the session bus. Version 3 or later adds `folder-import`
  (see [Linux GPU window](#linux-gpu-window)).
- The Windows GPU host advertises `files/v1` operation `drop`.
  `Screen.FileDropAction` names a declared non-commit action that returns
  `FileRequest.StreamPick`. The pane or modal sheet receiving the drop
  runs that action at its displayed revision. Its Open button still
  opens the picker. The stream uses the request's byte limit and file
  policy. The selected path stays in the host.
  Gallery's Device > Files pane accepts one file up to 64 MiB.
  A normal CLI Windows GPU build of Gallery passed. A hidden Win32 window
  fixture checked native message delivery to either split pane and to a
  modal sheet, stale targets, invalid inputs, cancellation, and cleanup.
  Interactive Explorer drag and drop, accessibility checks for file drop,
  and non-Windows runtime checks for this change were NOT RUN.
- `desktop.Paragraph` is new: read-only text wrapped to its width. It is
  used for a screen's text. `Dialog.Focus` names the control a dialog
  focuses when it opens: the keep-or-discard question opens on Keep
  Draft or Keep Editing, never Discard, and a presentation on its
  default choice.
- In the list pane of a split, the actions go on a row under the
  heading and the filters one a row, so the heading is not squeezed
  out.
- New note focuses the empty Title, as the Win32 window does, through
  the new `View.Focus`. Opening a saved note leaves the focus on the
  list.
- The first note saved into an empty list stays open beside it. The
  controller now checks for a list to open it beside after reading the
  list again, so this also changed in the Win32 window. In a list with
  multiple selection, a saved item opened beside the list is also its
  picked row, unless several rows are picked, as picking one row opens
  it.
- Closing the window with unsaved changes asks first, through the new
  `View.Close`, as the Win32 window does; Keep Editing leaves it open.
- A row that can join a multiple selection gets a check box even when
  it opens nothing. A disabled select field takes no input, and
  `nativeframe.Controller.Edit` ignores edits to a disabled field in
  either window.
- A select lists a disabled option only while it is the field's value,
  in both windows. A form can open on one when a draft kept an option
  that has since been disabled; once the person picks another option,
  the disabled one leaves the list. Before, the Win32 combo box kept
  listing it, and picking it again showed it over the value
  `Controller.Edit` kept; the GPU window listed every disabled option
  and ignored picks on them. Go tests
  cover both windows. Checked on Windows 10 with a one-screen test app
  in both windows: a kept draft reopened on a retired option, the list
  offered it, and after picking Work it offered only No tag and Work.
  The same run on a build without the change let Down put the combo
  box back on the retired option.
- Text in inputs and text areas sits in the middle of each line, with
  the font's line box centered on it, and a single-line input centers
  its line in the box. A dialog's title is exposed to UI Automation
  once; it was exposed twice. On Windows the window asks for a dark
  title bar and repaints its caption, since Windows 10 otherwise draws
  the new colours only after the window is next activated.

`build --platform macos|windows|linux --renderer gpu` builds it from the same
bind package as `--renderer native` (`Start`, `Stop`, `Root`,
`Command`). The CLI generates a `main` package that passes those
functions to `desktop.MainScreens` and compiles it through a
`go build -overlay`, so nothing is written into the app's source tree.
macOS gets an ad-hoc signed `.app` with an `Info.plist`; Windows gets
`<Exe>.exe` with the renderer's manifest, built with `-H=windowsgui`;
Linux gets a plain `<Exe>` binary, built with `CGO_ENABLED=0` from any
operating system. `run` opens it as it does the native builds.

Unit tests lay the window out without a GPU and drive it over the test
app the Win32 tests use: tabs, rows and actions, editing a note and the
leave question, saving, search with filters and Load More, multiple
selection, a sheet's Cancel and Create, presentations and alerts.
Breaking the kept search typing fails a test.

Windows 10 build 19045, CLI-built Notes with `--renderer gpu`. Files >
Import note showed the native Open dialog with a `.txt` and `.md` filter.
Escape returned to Files with "File task cancelled". Selecting a
1,048,577-byte text file showed "File access failed". Reopening the
picker and selecting a Markdown file opened the note with its imported
title and body. More > Export opened Save As with the suggested
Markdown filename. Both cancelling and completing export kept the
unsaved edit in the editor. The saved file matched all 58 expected
UTF-8 bytes, including the edit. The desktop regression also checks
that a lost acknowledgement after import causes a completion read
without re-running the continuation.

Windows GPU advertises `multi-import` under `files/v1` when the Windows
chooser and window subclassing are available, with the same limits as
Win32. The Windows Open dialog, owned by the GPU window, returns paths to
the host, which copies them on a worker under the window's cancellable copy
dialog and reports ordered private handles after the full selection
succeeds. Destroying the window revokes an unsettled selection, and a later
pick from the window revokes an earlier unsettled one. Go tests on Windows
10 used a native window on a private desktop with controlled picker results.
They checked the order and bytes, draft and focus retention, dismissed Open,
copy cancellation, cleanup after a later file failed, and revocation when the
window was destroyed during Open, after the copy and before settlement.
Portable tests check chooser and subclass advertisement, owner-ticket
replacement and destruction, ordered copies, scratch cleanup after a later
file fails, and revocation during Open and after the copy. Manual multi-file
Open, graphics hardware, and accessibility acceptance were NOT RUN.

Windows GPU advertises `secondary-windows/v1` when its Windows multi-window
host is wired and downgrades cleanly against older Go runtimes that reject it.
Unwired single-window GPU hosts, macOS GPU and Linux GPU do not advertise
`secondary-windows/v1`. Up to eight secondary windows can be open or opening at
once via `Action.WindowRoute`. Each secondary window runs its own
`nativeframe.Controller` session, navigation stack, draft and unresolved-save
close guard, shortcuts, menu bar, file drop target and DirectX offscreen
surface presented to a Win32 window, while sharing the host keep-awake group.
Re-requesting an open route brings its existing window forward without
duplicating it. Closing one window disconnects only that window; the primary
window can close first while secondary windows stay open, and the app stops
only when the last open window closes. Go tests on Windows checked capability
advertisement and legacy `hello` downgrade, route validation and the 8-window
cap, independent drafts/sheets/close guards, retained non-dirty service errors
not trapping close, real Win32 HWND/input/DIB/file-drop/timer teardown across
reopen cycles, and a DirectX multi-window check
(`GOFASTR_DESKTOP_SECONDARY_GPU_TEST=1`) rendering a secondary surface and
keeping it alive after primary close until the last window closed. Interactive
desktop multi-window inspection, Narrator/UI Automation screen-reader
verification, and macOS/Linux GPU secondary windows were NOT RUN.

Checked on an Apple silicon Mac by running the Notes example in the
window and driving it with key events sent to its process:
- The tabs, toolbar, search box, filters and the empty list showed.
  Typing "milk" in the search box showed "No matching notes in this
  view."
- New note opened the form, which fit the window. A typed title and
  Enter saved it ("Note saved"), and the list showed it beside the
  placeholder. Its check box opened the note beside the list.
- Editing the title, then choosing the Files tab, asked "Keep your
  draft?" with focus on Keep Draft. Space kept the draft and opened
  Files. After a relaunch the note showed "Unsaved draft restored".
- About Notes opened as a dialog with its text wrapped, and Escape
  closed it.
- One launch, the first after building, stayed at "Starting…"; it did
  not happen again in later launches, six of them from fresh data.

Checked on Windows by running the Notes example in the window and
driving it through UI Automation, on the build before the fixes above:
- The list, the Notes, Files and Settings tabs, the toolbar, the search
  box and the filters showed.
- A new note's title and body, then Done, showed "Note saved" and added
  the row. Selecting the row opened the note beside the list.
- Changing the title, then picking Files, asked "Keep your draft?".
  Discard Changes moved to Files and the note kept its saved title.
- About Notes opened a dialog, and Escape closed it.
- "Packing" narrowed two notes to one. Typing "Groceries" with a pause
  mid-word, so results arrived during typing, kept every keystroke.
- Closing the window exited the app.

That run found the problems fixed above: focus on Discard, the list
pane losing its heading and a filter, text at the top of inputs, focus
left on the tab strip after New note, the first note closing, the
duplicate dialog titles and the light title bar.

The CLI-built Notes `.app` was checked on the same Mac, with the fixes
above, starting from no notes: the search placeholder sat centered in
its box; New note focused the empty Title; typing a title and Enter
saved it, and the note stayed open beside the list with "Note saved".
While the window sat behind another app, key events changed its title
but its content drew again only on a later key event once it was in
front, and letters reached it only once it was the active app.

That stale content, and the earlier "Starting…" stall, had one cause.
Ebitengine does not present frames while a macOS window is covered, and
the window draws only when its view changes, so an update that arrived
before the window was shown or uncovered stayed off screen until the
next input. The window now watches the system's occlusion notification
and draws again when it is uncovered, with two more frames after each
update, since the first frame presented after a covered stretch did not
always reach the screen. Launched in the background with `open -g`, the
Notes app stayed at "Starting…" in 3 of 3 launches before the change.
It showed its list in 2 of 5 with the notification alone, and in 9 of
9 with both.

On a Windows 10 PC, `build --platform windows --renderer gpu` built the
Notes example's `Notesnative.exe`, linked with `-H=windowsgui`, and
`run` started it and returned. No console window opened. The list
showed, a saved note went to `%LOCALAPPDATA%\dev.gofastr.notesnative`,
created on the first save, and the title-bar close button exited the
app.

Rechecked on Windows 10 at an earlier commit of the fixes, through UI
Automation: New note focused the empty Title and typing landed in it;
each dialog title appeared once as a heading; the keep-or-discard
question opened on Keep Draft; the list pane beside a note kept its
heading and all three filters; the first note saved into an empty list
stayed open beside it in both the GPU and Win32 windows. That run found
the three problems fixed last: the title bar turned dark only after the
window was activated again, input text sat a few pixels high, and the
saved note's row was not picked.

A third run on the same PC, with every fix above, passed all of it:
- The title bar was dark in the first capture after launch.
- Capital letters in the Reminder date, Search and Title inputs sat at
  most 2 screen pixels above the box's centre; in the run before they
  sat 7 above.
- The first note saved into an empty list stayed open beside it with
  its check box on. The Win32 window selected and highlighted its row.
- Closing the window with an edited title asked "Keep your draft?"
  with focus on Keep Draft. Keep Editing left the window open with the
  edit, a second close asked again, and Discard Changes exited.

NOT RUN: a screen reader and a real input method. On
macOS key events typed only with key codes; characters sent without one
did not reach Ebitengine's text input.

A form, a list with multiple selection, a sheet's content and a
presentation's options sit in a `desktop.Scroll` area under the
toolbar, so a long one scrolls instead of being cut off. Unit tests
check the area's layout and clipping, hit tests after scrolling, the
wheel, the scroll bar, Page Up and Page Down, Tab and focus requests
scrolling the control into view, and the offscreen flag and clipped
bounds in the accessibility snapshot. A screens test opens a new note
in a window 420 pixels high and tabs to its last field.
On an Apple silicon Mac the Notes example's new note, in an 820 by 432
point window, showed the scroll bar and clipped the form under the
toolbar. Key events sent to its process moved the focus with Tab from
the title to the reminder time, each field coming into view, then
through the toolbar and back to the title at the top. Page Down showed
the end of the form and Page Up its top. Wheel events sent to the
process did not scroll it: the window reads the pointer's real
position, which was outside it.

On Windows 10 at 150% scale, the same new note in a window 430 logical
pixels high (400 of client area) was driven with real mouse and key
input and read back through UI Automation:

- The mouse wheel over the form scrolled it 48 pixels a step. Over the
  note's text area, with more lines than it shows, the wheel scrolled
  the text three lines a step and left the form where it was, also
  once the text reached its top.
- Dragging the scroll bar scrolled the form to its end and back to the
  top.
- Tab walked from the note's text area through the switch, the tag
  select and both reminder fields, each one wholly in view when it
  took the focus, then round through the tabs, the list and the
  toolbar to the title. Shift+Tab walked back the same way.
- With the focus in the title, Page Down scrolled the form a page at a
  time and Page Up scrolled it back, leaving the focus in the title.
  With the focus in the text area, Page Down did not move the form.
- A field scrolled wholly out of view reported IsOffscreen true and a
  BoundingRectangle outside the area, above it under the toolbar or
  below it. A field partly in view reported IsOffscreen false and
  bounds clipped to the area.
- Typing into the title while it was scrolled partly out of view
  brought it back wholly into view.

This run found a bug, now fixed: while a text field inside a scroll
area had the focus, the wheel, the scroll bar and Page Up and Page Down
moved the area for one frame and then jumped back. Scrolling ends the
field's input session so the input method's window can follow the
caret, and the session that started again on the next frame brought
the field back into view. A new session now keeps the area where it
is. A test covers the three ways to scroll with a focused field.

Key events for Page Up and Page Down had to carry their extended scan
codes: the window reads keys by scan code, and Page Down sent without
one arrives as the keypad's 3.

NOT RUN for scrolling: a trackpad and a high-resolution wheel, Narrator
and other screen readers (Narrator was not started, to leave the
desktop alone), and a window on a second monitor at another scale.

A window narrower than 840 logical pixels shows one screen at a time,
the same width at which the Win32 window stops putting the detail
beside the list (its tab sidebar aside: the GPU window draws tabs above
the screens). The list fills the window, and an opened item replaces
it with Back. The window lays out again when its width crosses 840,
keeping the open item and the picked rows. A control the resize takes
away passes the focus on: the list's to the item's Back when the window
narrows, Back's to the list when it widens. A field that stays on
screen keeps the focus, its text and its caret. Rows of a list with
multiple selection get an Open button in a narrow window and in a
sheet, where picking a row does not open it. Screens tests cover 839
and 840 pixels, Back in a narrow window, resizing with a note open and
its row picked, a saved sheet in a narrow window, and resizing both ways
while a note has unsaved typing.

On Windows 10 at 150% scale, the Notes example's GPU build was driven
with real mouse and key input:

- At 985 logical pixels of client area, New note pushed the form.
  Narrowing the window to 805 while typing its title kept the text,
  and more typing went on at the caret.
- Done went back to the list, which showed one note with an Open
  button. Open showed the note alone with Back.
- Widening to 985 showed the note beside the list. Narrowing again
  showed it alone; Back returned to the list, and widening then showed
  the list with "Select an item to see it here."
- Picking the note's check box in the wide window opened it beside the
  list. Narrowing showed it alone, and widening again showed it beside
  the list, still checked, with the focus back on its check box.

A note opened with Open in a narrow window is not picked, so widening
shows it beside the list with its check box clear, as Enter does in
the Win32 window.

NOT RUN for the narrow layout: macOS, a window dragged across the width
with the mouse (the check resized it with MoveWindow, not by dragging
an edge), Narrator and other screen readers, and a second monitor at
another scale.

Toolbar icons and the UI font in fields:

- Back, More and every `nativeui.Icon` draw as icons. `desktop.Button`
  and `desktop.Menu` have an `Icon` field; a button or menu with an
  icon the window knows shows only the icon, in the text colour, in a
  40-pixel-wide button. Its label stays its accessible name and shows
  as a tooltip after the pointer rests on it for 0.6 s; a press hides
  the tooltip until the pointer leaves. The More menu's list is as wide
  as its longest entry and ends at the button's right edge.
- The icons are 13 Lucide icons (ISC; four of them from Feather, MIT), kept as
  their SVG files with the licence in `render/desktop/icons`. The
  window reads their paths, circles, rects and polylines into outlines
  and strokes them with Ebitengine's `vector` package at the display's
  scale, so they stay sharp at any DPI. They follow the symbols the
  other renderers pick: compose is a pen on a square, info a circled i,
  share a box with an up arrow, file a page, photo a picture, audio a
  waveform, notes a notepad, settings a gear, refresh a clockwise
  arrow, device a phone and build a package.
- Text inputs and text areas draw in Go Regular, the face the rest of
  the window uses, and every measurement follows it: the caret,
  selection, clicks and drags, horizontal scrolling, the input
  method's caret rectangle and the preedit. Up and Down in a text area
  keep the caret's x position, and moving through a shorter line does
  not lose it; they used to keep the character count, which only
  matched in a monospaced font. Text areas wrap a line wider than
  themselves after its last space that fits, or between characters in
  a longer word, and wrap again when their width changes, keeping the
  text at the top in view. Up, Down, Home and End move along the
  wrapped lines, and Page Up and Page Down move the caret a page less
  one line. Text inputs stay on one line and scroll sideways.
  `Field.Mono` keeps Go Mono for code or logs. Tables still use it.

Unit tests cover the icon mapping, the SVG reading (arcs, relative
commands, compact numbers and flags), the icon buttons' width and
accessible names in the Notes toolbar and Back, the More menu's
placement, the tooltip's delay, press and placement at the window's
edge, and, in Go Regular, the caret after each character,
click-to-position on both halves of each character and between "li"
and "ly", a drag selection, horizontal scrolling, the input method's
caret rectangle at a scale of 2, and Up and Down through a short line.
With the face switched back to Go Mono, 28 of those checks fail. The
opt-in `GOFASTR_DESKTOP_GPU_TEST=1` window check now also reads back
an icon button and finds the icon in the text colour; it passed with
Metal at a scale of 2 and with Mesa's software OpenGL at a scale of 1,
and failed on both when the icon was painted in the accent colour.

Checked on an Apple silicon Mac (macOS 27) with the CLI-built Notes
`.app`, driven by key events sent to its process and captured with
`screencapture -l`:

- The toolbar showed the compose and info icons and the More icon;
  New note's screen showed the Back, Share and More icons, and Done as
  text. The focus ring drew round an icon button. Space on More opened
  its list ending at the button's right edge.
- Typed "Wiiiiw lily MMMM" in the title: the caret sat at the end of
  the text, five Lefts put it after "lily", and four Shift+Lefts
  highlighted exactly "lily". In the note, Up from after "WWW mmm" put
  the caret after "Milk and illic", above it, and Shift+Down selected
  back to the same spot.
- With the macOS appearance dark and, through
  `-NSRequiresAquaSystemAppearance YES`, light, only the title bar
  changed. The window has one dark palette, so the icons draw in its
  light text colour either way.
- Mouse events sent to the process did not reach the window, so the
  tooltip and clicks were not checked on macOS.

Checked under Xvfb with Mesa's software OpenGL, in the container
described in the Linux section below, with xdotool: the toolbar icons
drew at a scale of 1; resting the pointer on the compose and More
buttons showed "New note" and "More" below them, inside the window; a
click at 209 pixels in "Wiiiiw lily MMMM" (the text starts at 160 and
"Wiiiiw li" is 48.2 pixels wide) and typing "X" gave "Wiiiiw liXly
MMMM"; a drag from inside the "i"s to past the end highlighted from a
character boundary to the end.

NOT RUN for icons and the field font: Windows, a screen reader, a real
input method, and a display scale other than 1 or 2.

Known gaps: buttons are sized from their label's
length, not measured. A list with multiple
selection draws its rows as check boxes, with no highlight beyond the
check. Tab icons are not drawn; tabs show their labels.

## Linux GPU window

`render/desktop` builds for linux/amd64 and linux/arm64 and draws with
OpenGL in an X11 window, under XWayland in a Wayland session.
Ebitengine v2.10.6 opens libX11, its extensions and libGL with `dlopen`
through `purego`, so the window needs no cgo, and
`build --platform linux --renderer gpu` cross-compiles from macOS or
Windows with `CGO_ENABLED=0`, as the GTK renderer does. Why that beats a
Linux-only or container build, and the libraries the binary loads, are
in [desktop renderers](desktop-renderers.md#linux-the-gpu-window).

On Linux the window keeps its data in `$XDG_DATA_HOME/<ID>` (or
`~/.local/share/<ID>`), the GTK renderer's directory. Ctrl is the
shortcut key. Copy and paste go through `wl-copy` and `wl-paste`,
`xclip` or `xsel`, whichever is installed first in that order (the
Wayland pair only in a Wayland session); with none of them copy and
paste do nothing. There is no occlusion watch, since X11's Expose event
already wakes the window to present a frame, and no dark title bar.

Checked under Xvfb (1400 by 900, 24-bit) with the openbox window
manager, in a Debian trixie linux/arm64 container with Go 1.27.4,
running on an Apple silicon Mac, with Mesa's software OpenGL
(`LIBGL_ALWAYS_SOFTWARE=1`). The container had only the X11 and GL
runtime libraries, no development headers. The Notes example
(`examples/notes/notesnative`) was built twice: inside the container,
and on macOS with `GOARCH=arm64`. Both ran. Driven with xdotool and
wmctrl, with screenshots read back after each step:

- The window opened at 1120 by 700 with the tabs, the toolbar, the
  search box, the three filters and "No notes yet."
- New note opened the form. Typing reached the title and the note's
  text, and the status line read "Unsaved changes". Done showed "Note
  saved", and the list showed the note with the note open beside it.
- The Files and Settings tabs showed their screens, and Notes came back.
- In a window 420 pixels high the form showed its scroll bar. Four
  wheel steps over it scrolled to the reminder fields. Back at the top,
  four Tabs from the title moved the focus to the reminder date and
  scrolled it into view. With the
  focus in the reminder date and the form at its top, Page Down showed
  the end of the form.
- At 760 pixels wide the open note filled the window with Back, and
  Back showed the list alone with an Open button on the row. Open
  showed the note alone again.
- Editing the title and asking the window manager to close the window
  asked "Keep your draft?" with the focus on Keep Draft. Keep Draft
  exited, and the draft file was in `$XDG_DATA_HOME`. The binary built
  on macOS, started on the same data, listed the saved note and showed
  "Unsaved draft restored" when the note opened. A second close and
  Discard Changes exited and removed the draft.
- Ctrl+A and Ctrl+C in the title put its text on the clipboard, read
  back with `xclip -o`. Text put there with `xclip` and Ctrl+V landed at
  the caret in the note.
- Minimizing the window and mapping it again redrew it: the restored
  window matched a capture from before, pixel for pixel.

The `render/desktop` tests passed in the container with cgo on and
off, and `go vet ./...` and `go test ./...` passed with cgo on, apart
from repocheck, which needs the git metadata the container's copy of
the checkout lacked. The opt-in
`GOFASTR_DESKTOP_GPU_TEST=1` check opened the window under Xvfb,
reported OpenGL as the graphics library, read back the custom paint
node and the selected-row indicator, and kept the paused table's
viewport while rows arrived. Two frame-mode unit tests now skip after
that check, since Ebitengine refuses new images once a game has ended
in the process. The `waveform` package's opt-in frame-time check failed
its 8 ms budget under software rendering: Update+Draw p50 5.7 ms, p99
11.7 ms. It says nothing about a GPU driver.

xdotool clicks needed a pause between press and release. A press and
release that both arrive inside one frame never shows as a press,
since Ebitengine reads the button once a frame. A person's click is
far longer than a frame; a scripted one may not be.

NOT RUN: a Linux desktop, Wayland (XWayland included), a GPU driver
(only Mesa's software OpenGL), linux/amd64 (it builds and vets, but
only arm64 ran), a real input method (IBus or Fcitx over XIM), Orca,
`wl-copy` and `xsel`, a display scale other than 1, and live XDG Desktop
Portal interactive file chooser runs under Wayland or X11.

### File chooser over XDG Desktop Portal

The Linux GPU host implements `files/v1` (bounded Open and Save, `stream`,
`multi-import` and `folder-import`) over `org.freedesktop.portal.FileChooser` in pure
Go using `github.com/godbus/dbus/v5` with `CGO_ENABLED=0`. Startup discovery
has a two-second budget and uses an existing local Unix session bus. A running
or activatable portal frontend must return a `FileChooser` version of at
least 1 before the renderer advertises `files/v1`. The version lookup does not
open a dialog. Version 3 or later adds `folder-import` to the advertised
operations. The `linux-gpu-portal` inspect profile models this version.
Each dialog runs off the UI thread, subscribes to
`org.freedesktop.portal.Request.Response` before calling `OpenFile` or
`SaveFile`, sanitizes `SaveFile` `current_name`, maps extension and MIME
filters to `a(sa(us))`, and decodes local `file://` URIs without exposing host
paths to Go app code. The decoder rejects UNC-style paths. The host enforces
at most one unsettled multi-import ticket per window and calls
`org.freedesktop.portal.Request.Close` when the window tears down or a transfer
ticket is cancelled. Window teardown also cancels any in-progress D-Bus
handshake. A legacy runtime that rejects the
operation map still receives the bounded file capability. Linux imports
open the selected path in nonblocking mode and check that the opened file
is regular before reading. A FIFO without a writer cannot stall teardown.

For [folder import](../files-services.md#import-a-folder), `OpenFile`
requests a single directory. The host rejects nonlocal authorities and
opens each path component relative to its parent without following links.
The scan accepts at most 8,192 entries and four subdirectory levels. It
checks file identity and size again at copy time. Each chunk counts toward
the per-file and batch budgets. Only a complete batch reaches the
continuation, sorted by relative POSIX name. A changed screen revision,
cancellation or failed copy revokes the batch. A pending or unknown save
blocks committing imports. The runtime checks before issuing a ticket
and again before handing files to the continuation. If delivery times out,
the desktop requests completion with the ticket ID. The runtime revokes an
unclaimed batch or returns the recorded result without repeating the import.

Portable unit tests (`files_bookmarks_test.go`) check prompt-free availability
discovery, `OpenFile`/`SaveFile`/`MultiPick` options and filters, race-free
response handling, mismatched portal request paths, strict `file://` URI
decoding, cancellation via `Request.Close`, ticket revocation, and end-to-end
bounded, streamed, multi-file and folder imports. Tests cover FileChooser
versions 0 through 4, Unicode extension matching and stale revisions.
If the binding times out while an import handler is running, **Check result**
reads the same receipt again. Tests hold the handler open, then verify that
it runs once and both file and folder pickers work after settlement.
Linux tests check D-Bus directory option encoding, link and special file
rejection, overflow, mid-copy growth and cancellation. They check for open
snapshot descriptors after rollback.
Linux socket tests stall D-Bus authentication and `Hello` to check startup
and window shutdown. They also verify `Request.Close` on an established
connection after cancellation. A Linux window shutdown test selects a FIFO
with no writer and checks that the bounded import fails and teardown returns.
Linux `amd64` and `arm64` passed `CGO_ENABLED=0` `go vet` and `go test -c`.
Linux `amd64` ran the portal and file transfer tests. Live XDG Desktop Portal
dialogs on Wayland and X11, Orca screen-reader checks, and Linux `arm64`
runtime checks were **NOT RUN**.

The Linux GPU host also implements typed `clipboard/v1` (`read`, `write`)
and `open-url/v1` (`open`) services through `nativeframe.Controller`.
Discovery checks `WAYLAND_DISPLAY` (`wl-paste`, `wl-copy`), `DISPLAY`
(`xclip`, `xsel`), and `gio` without prompting, advertising only
operations whose backing tools resolve. Helpers run asynchronously with
a minimal allowlisted environment (`PATH`, `HOME`, `DISPLAY`, `XAUTHORITY`,
`WAYLAND_DISPLAY`, `XDG_RUNTIME_DIR`, `DBUS_SESSION_BUS_ADDRESS`,
`XDG_CONFIG_HOME`, `XDG_CONFIG_DIRS`, `XDG_DATA_HOME`, `XDG_DATA_DIRS`,
and `XDG_CURRENT_DESKTOP`),
foreground window checks at start (plus delivery-time foreground and
cancellation checks on clipboard reads), 64 KiB UTF-8 NUL-free bounds,
validated HTTP(S) URLs passed as one argument to `gio open`, bounded timeouts,
cancellation plus worker join on window close (`runWindow`), and cancellation
on standalone `Controller.Shutdown`.
URL handoff completes when `gio open` reports success. The five-second
deadline covers dispatch.
The shared `nativeui` runtime refuses `clipboard/v1` `read` and
`open-url/v1` `open` from continuations and file-drop replies.

Portable Go tests cover Wayland, X11, partial-tool, and headless
discovery and advertisement; start-of-request and delivery-time
foreground and cancellation gating; 64 KiB + 1 truncation, NUL, invalid
UTF-8, non-HTTP(S) URL rejection, exact URL argument passing, environment
sanitization, zero secret or URL leakage in errors, `runWindow` close
cancellation and worker join, `Controller.Shutdown` cancellation, and
`nativeui` explicit-action admission. The Linux integration test with
installed GIO verifies that the configured handler receives the exact URL,
the service reports completion once, and the handler stays open past the
five-second dispatch deadline.
`GOOS=linux CGO_ENABLED=0` vet and
test-binary compilation passed. Interactive Linux GPU window runs, live
Wayland/X11 clipboard round-trips (`wl-copy`/`wl-paste`/`xclip`/`xsel`),
live browser handoff, and Orca screen-reader checks are
**NOT RUN**.

Known gaps on Linux: no dark title bar; copy and paste need one of the
command-line clipboard tools; no packaging beyond the binary.

### Screen reader access over AT-SPI

The GPU window publishes its accessibility tree on the AT-SPI2 bus, in
pure Go with `github.com/godbus/dbus/v5` (BSD-2-Clause) and no cgo or
ATK. On the first frame it asks the session bus's `org.a11y.Bus` for
the accessibility bus (or reads `AT_SPI_BUS_ADDRESS`), connects on its
own goroutine, and embeds the application through
`org.a11y.atspi.Socket.Embed`. `NO_AT_BRIDGE=1` turns it off.

The tree is the application, a frame named by the view's title, and
the snapshot `accessibility.go` builds for UI Automation, so both
platforms see the same controls, and a modal dialog hides the controls
behind it on both. Roles: push button, check box, combo box, entry,
text (a text area), list and list item (a table and its visible rows),
page tab list and page tab, menu and menu item, slider, heading, label,
status bar and separator. Each object implements `Accessible` and
`Component` (extents in screen, window and parent coordinates, hit
testing, `GrabFocus`); buttons, toggles, choices, menu items, tabs and
rows add `Action`; fields and static text add `Text`; fields add
`EditableText`, which returns false and changes nothing when the field
is read-only or disabled; lists and tab strips add `Selection`; sliders
add `Value`, whose `CurrentValue` can be set. Field
errors are the accessible description and set the invalid-entry state.
Actions are queued and run on the UI thread through the same code as
the keyboard, like the Windows bridge. Each frame the snapshot is
compared with the last one, and the bridge emits
`org.a11y.atspi.Event.Object` signals for focus, checked, expanded,
enabled, selected and showing state changes, names, children added and
removed, inserted and deleted text, caret moves in a focused field,
selection changes, and an announcement when the status line changes,
plus `Event.Window` Activate and Deactivate as the window gains and
loses the keyboard focus.

Unit tests (`platform_linux_test.go`) check roles, state sets,
interfaces, actions, the read-only refusal, slider values, text
boundaries, extents
at scales 1 and 2, tree navigation and hit testing, and the events a
change raises. They need no bus.

Checked in the same kind of container as above (Debian trixie
linux/arm64, Xvfb at 1400 by 900, Mesa's software OpenGL, no window
manager) with at-spi2-core 2.56.2 started by `dbus-run-session`. The
Notes example was built on macOS with
`GOARCH=arm64 go run ./cmd/gofastr-native build --platform linux --renderer gpu --pkg ./examples/notes/notesnative`
and read and driven from Python with `python3-gi` and
`gir1.2-atspi-2.0`:

- The desktop listed the application "Notes" with toolkit "gofastr" and
  one frame, "Notes", active. The frame's screen extents, 140,66
  1120 by 700, matched `xdotool getwindowgeometry`. Under it: the tab
  list with Notes selected and focused, the heading, New note, About
  Notes, More (collapsed, has-popup), the search entry (editable,
  single-line), three combo boxes, the labels and the status bar.
- `do_action(0)` ("click") on New note opened the form: the frame's
  name became "New note", and the Title entry was focused. Clients got
  children removed and added on the frame, a name change and inserted
  text on the heading, and focus moving from the Notes tab.
- `EditableText.set_text_contents("Shopping list")` and
  `insert_text(9, "X")` gave "Shopping Xlist", read back through
  `Text`; the word at offset 10 was "Xlist". The second edit raised one
  `text-changed:insert` of "X" at 9, and the draft label's text change
  followed.
- More's action opened its menu: More became expanded, a menu with five
  items appeared under it, and the focus moved to the first item. The
  action again closed it.
- `Selection.select_child(1)` on the tab list asked to switch to Files.
  The unsaved form asked "Keep your draft?": the tree then held only
  the dialog's heading, message and three buttons, with Keep Draft
  focused. Keep Draft's action closed it and the Files tab was
  selected.
- A hit test at the centre of the Files screen's first button returned
  that button.
- In Settings, `select_child` on the list selected "Backup and
  restore", which shows its text in a read-only text area (multi-line,
  read-only, not editable). `set_text_contents`, `insert_text` and
  `delete_text` all returned false and the text stayed the same.

Started with no session bus, the window ran as before, with no bridge.

An event whose object is gone by the time a client reads it, such as a
status line a screen change replaced, reads as "the accessible object
no longer exists". The signal's own data still carries the text.

NOT RUN: Orca listening to the window (it needs a person), a Linux
desktop session and Wayland, GNOME's accessibility inspector, a second
monitor, and a slider read or set over the bus (Notes has none, and the
`stems` example, which has, has no sound output on Linux and exits).
Known gaps: lines in `Text` break at newlines, not where a text area
wraps them; `Text` has no character extents or text attributes, and
setting its caret or selection is refused; `ScrollTo` does nothing;
and screen extents take the window's monitor as the screen origin, so
they are off on a second monitor (window extents stay right).

## Desktop multi-track audio

`device/audio/multitrack` mixes 16-bit WAV stems in memory with one shared
playhead. Unit tests check that two tracks stay sample-aligned through seeks
and pauses, that gain, mute, solo, play, pause and seek changes stay within a
10 ms ramp, that solo and mute select what is heard, that `Position` follows
a buffered output's clock, also one attached after mixing has started, and
that malformed WAV headers are rejected without large allocations. Some of
the mixer's locks are checked only by the race detector, which CI runs for
`device/audio`. `ebitenout` streams the mixer through Ebitengine audio (oto).
On an Apple silicon Mac, `playstems -check 4s` played four 316 s 16-bit
stereo stems muted: the device started 572 ms after launch, and the playhead
moved 3.438 s in 3.442 s of wall time. Listening for clicks on real speakers
and any Windows run are NOT RUN.

`examples/stems` puts the mixer and the desktop renderer together. On the
same Mac, `stems -muted` loaded four 316 s stems and drew four waveforms. The
playhead and time readout advanced 1.6 s across two screenshots taken about
1.5 s apart. A synthetic click sent through the OS accessibility API did not
reach the window, which exposes no accessibility tree on macOS. Seeking with a
real mouse, and mute, solo and gain changes heard through speakers, are NOT
RUN. Unit tests cover the waveform's press and drag seeks, the slider's
click, drag and keys, and the command's seek math, time readout and update
ticks.

## External presentation prototype

The [maps component](../maps.md) adds retained MapKit maps on iOS, keyed pins,
route-only callout navigation and purpose-gated when-in-use location. Go validation,
Foundation decoding and simulator compilation are automated; physical location,
device permission UX and VoiceOver acceptance remain NOT RUN.
Simulator XCUITest acceptance passed on iPhone 17/iOS 27.0: three labelled pins,
callout-to-detail navigation and a preauthorized simulated user-location annotation
plus first-time when-in-use authorization across renderer suspension
(four tests, zero failures). Physical-device gates remain.

The same Go map screen builds for native Android with an explicit HTTPS XYZ
raster tile provider. Without `--android-map-config`, the Android build omits the
adapter and map screens require an unavailable capability. Maps-enabled and
default Gallery APKs compiled with generated Go bindings on Windows using SDK 36.
Controlled JVM tests cover pin selection and activation, region and keyed pin
updates, location grant and denial, and cleanup. The Android 14 emulator exited
before boot. Android emulator runtime acceptance, live tiles, physical-device
location, TalkBack and hardware performance are NOT RUN.

The shared map contract accepts one optional keyed polyline of up to 2,048
points. Configured Android builds advertise the `route-overlay` operation and
draw the line with the tile projection. iOS displays the map and pins and
ignores the optional line. Go tests cover bounds and negotiation. JVM tests
cover updates, removal, and projection. The Android adapter compiled against
SDK 36 with generated Go bindings. Overlay runtime and accessibility are NOT RUN.

The WebView adapter uses the same Go map block and pin events. A configured
HTTPS XYZ provider supplies tiles through the app origin. The default host
omits the adapter and tile endpoint. WebView frames the region or pin extent
and supports pin details, including when tile requests fail. WebView location,
route overlays, geocoding, and offline tiles are unavailable.
Headless Chromium passed Gallery tests for iOS and Android styles using a
controlled provider. Real provider tiles, WKWebView, Android WebView, WebView2,
and accessibility acceptance are NOT RUN.

The iOS-only [AR component](../arkit.md) adds ARKit world tracking, plane
detection, coaching, built-in primitives fixed in space or placed on tapped
surfaces, and route-only object navigation. Go validation, Foundation decoding
and simulator compilation are automated. Simulator XCUITest acceptance passed on
iPhone 17/iOS 26.5 (four tests, zero failures): the unsupported-device status,
and with the `GOFASTR_AR_FIXTURE` surface, fixed-object navigation, tap-to-place
followed directly by reset, and placed-object navigation. Device world tracking, plane detection,
camera permission UX, the retry when the app becomes active and VoiceOver remain
NOT RUN.

The typed `browser/v1` service opens SFSafariViewController in native iOS and
trusted iOS WKWebView hosts, with optional Reader mode and dismiss label.
Native Android uses an installed
[Custom Tabs provider](../android.md#in-app-browsing) and reports availability
from package-manager queries. Starter offers **Open docs** in About and from
the item editor. Native Android also supports opt-in [OAuth sign-in](../authentication.md).
Trusted Android WebView hosts also use Custom Tabs when a provider is available.
Plain browsers advertise the browser service as unavailable.

On Android, executable Java tests with a fake package manager and activity cover
provider discovery, URL rejection, unavailable providers, backgrounding,
cancellation and stale or duplicate results. The Starter Go protocol test
checks that the draft and editor survive the browser continuation. The renderer
compiles against the Android SDK and generated Go bindings. The signed Starter
APK contains the Custom Tabs service query and declares minimum API 24. Android
browser runtime, the on-device services smoke test, physical-device and
TalkBack acceptance are NOT RUN. The emulator did not boot because its
installed binary rejected `-no-metrics`.

Go validation and Swift wire checks pass. The opt-in XCTest UI test passed three
consecutive runs on iOS 26.5: it verifies Safari presentation, Done dismissal and
the Go completed continuation screen. The test waits for hittable Safari chrome
and taps the Done control's center coordinate. Physical-device and VoiceOver
acceptance: NOT RUN.

The [typed barcode scanner](../scanner.md) offers live camera scanning and
image selection from Photos on native iOS. The device-features example shows
the modes negotiated by Go. Earlier simulator XCUITests covered the QR
fixture and cancellation. Executable Swift checks now cover the bounded
Vision decoder and picker cancellation state. Runtime acceptance for the
new picker flow, camera and accessibility is **NOT RUN**.
Native Android serves the same `scanner/v1` request through the opt-in
`extension/barcode` adapter. It decodes live camera frames, a still photo or a
selected image offline in Go, including PDF417 and Aztec. A scan opens the
mode chooser, camera, camera app or picker only for an admitted action (the
renderer's `admittedAction && foreground && !disposed`); otherwise it settles
as `cancelled`. Go fixture tests and Java lifecycle and admission tests
pass. The Android SDK compile check passed before the admission check was
added; with it, the SDK compile is **NOT RUN**. Emulator and hardware
runs are **NOT RUN**.
UIKit opens the Photos picker or live scanner only when the service runner's
`canPresent` holds (`admittedAction && isForegroundActive()`); continuations,
legacy dispatches and deferred replies are not admitted and settle as
`cancelled`. A Linux source contract test covers the gate and its wiring,
including the `admittedAction` argument the screen passes to the runner and
the foreground check the runner repeats at execution. The Mac Catalyst check
runs only in macOS CI: it runs the runner directly and sends AR placement
replies from the Go runtime through the screen controller (a continuation, an
app that leaves the foreground before execution, and a reply not admitted on
arrival). Simulator and hardware acceptance of the gate is **NOT RUN**.

WebView advertises `scanner/v1` with the operations its secure document and
browser detector support. `image` uses the local picker and bitmap APIs. `live`
requires camera APIs and opens the camera only after **Start camera** in the
Go-admitted dialog. The renderer stops the video tracks on settlement or loss
of foreground ownership. Images and frames stay on the device. A completed Go
continuation receives the value and symbology.

Headless Chromium checks on Windows used a controlled detector with real PNG
decoding and a synthetic camera stream. They covered negotiation, explicit
start, cancellation, camera denial, track cleanup and typed Go results. Native
barcode decoding, WebView2, WKWebView, WebKitGTK, Android WebView, physical
cameras and accessibility are **NOT RUN**.

The mobile Notes bindings now consume one Go screen/action package,
`notesscreens`, through UIKit, native Android or the generic WebView renderer. The latter
uses the external `mobileui` design system with iOS/Android modes, not desktop
entityui screens at phone width. These renderers support list/editor/About,
search, create/edit, explicit saves, validation, and draft recovery, with
documented platform differences.

Notes is the main application example. Its **Behaviors** screen adds
Go-authored alerts, confirmations, menus, dialogs, sheets, and single/multiple
selection through both renderers. Native/WebView packages are thin launch
adapters, not separate example products. See [Go presentation behaviors](../presentation-behaviors.md).

The same application also has **Files**: import text/Markdown notes, export a
note's current buffer, and add/export/remove private attachments on saved notes.
These use [typed Go file services](../files-services.md), with a 1 MiB limit
for inline transfers, streamed transfers on supported hosts, native iOS and
Android document pickers, and an explicit mobile-WebView fallback.
Saved-note attachments also offer **Choose photo** and **Take photo** through
[typed photo services](../photos-services.md), normalizing to bounded JPEGs
without original EXIF/GPS metadata. Native camera acceptance requires a real
device; the WebView path is an explicitly disclosed chooser fallback.
Photo acquisition is the first [compiled extension](../compiled-extensions.md):
Notes registers it in Go; its UIKit/WebView adapters belong to the library package.
Photos display inside the note and open a larger attachment preview. Both
renderers share the same Go [image preview definitions](../image-previews.md).

Notes also exposes typed reminder scheduling/status/cancellation, rich note and
attachment sharing, explicit clipboard writes, and private voice recordings.

Native Android advertises clipboard text, PNG image and bounded file operations
(`read`, `write`, `read-image`, `write-image`, `read-files` and `write-files`)
under `clipboard/v1`, with selective `hello` downgrade when an older Go runtime
rejects the file operations. Gallery's **Device → Clipboard** offers **Read
clipboard** on supported renderers. The Android host accepts one bounded
plain-text item, one bounded `content://` image item (PNG directly or static
JPEG/WebP transcoded to PNG, up to 1 MiB and 2048 pixels per side), or 1–4
bounded `content://` file URIs (1 MiB combined streaming ceiling by actual
bytes read, rejecting `file://` and intent items) after an explicit action on
the current, resumed and focused screen. Image and file writes validate
payloads before staging read-only `TransferProvider` `content://` URIs,
rolling back partial batches on failure or focus loss and deleting and revoking
prior staged files on replacement, text write/clear or disposal. Controlled JVM
tests verify that a queued read makes zero provider calls after focus loss,
skips opening streams if focus ends during metadata/type lookup or mid-batch,
and cancels delivery if focus ends after reading. They also cover discovery,
`TransferProvider` read-only staging and cleanup, partial-batch rollback,
filename sanitization, deceptive `OpenableColumns.SIZE` streaming caps,
PNG/JPEG/WebP handling, animated/corrupt/oversized rejection, UTF-8 bounds,
write/clear compatibility, Go-to-Java JSON wire round-trips and selective
legacy `hello` downgrade. Go tests cover `android` admission, inspect profile
parity, unadvertised rejection, trace/replay stripping and settlement with an
edited draft. The renderer compiled against the Android SDK and generated Go
bindings. Live Android emulator runs, service smoke, cross-app clipboard paste
on physical Android hardware, TalkBack and hardware IME are **NOT RUN**.
See [Android clipboard access](../android.md#clipboard).

Notes offers **Add to calendar** when the renderer advertises calendar
support and includes `edit` if it lists operations. Native Android supports
the editor, and iOS builds enable it with `--calendar`.
EventKitUI can confirm a save. Android reports editor
closure with the save outcome unknown. Native Android builds with `--calendar`
also offer permission status, bounded occurrence reads, writable calendar
selection and confirmed provider inserts. They can update and delete eligible
nonrecurring events in their current calendars. The generated host compiles
against the SDK and Go bindings. Controlled provider tests cover permission
grants and denial, event eligibility, single-row mutation confirmation and
activity disposal. The Android 14 emulator exited before boot on two attempts.
Current Android calendar runtime acceptance, physical device checks and
accessibility are NOT RUN. Trusted iOS WKWebView builds with `--calendar`
expose the same seven EventKit operations through `gofastrServices`; plain
browsers and Android WebView report unsupported. See
[calendar events](../calendar-events.md) for features and provider differences.
Android builds can opt into FCM [push notifications](../push.md) with
`--push-config` and `--push-libraries`. They share the iOS `device/push`
contract (`State.Provider` is `fcm`) and add a private message inbox read with
`next` and settled with `acknowledge`. Token issue and delivery through
Firebase servers are NOT RUN.
Collections now page in the owner-scoped repository beyond 200 records and
watch confirmed changes from the shared service. See [device services and
acceptance limits](mobile-services.md). Native Android uses the same Go
protocol and screens. See [Windows and Android builds and acceptance](../android.md).

[Video capture](../capture.md) records and streams Android camera video with GPS
and camera direction. Under the native renderer it keeps running in the
background through a foreground service. Under the WebView renderer the page
captures with WebCodecs and pauses in the background. Live streaming uses WHIP.
Recordings are split into segment files, with loop recording under a storage
budget and locks by hand or on an impact. A killed process loses only the
segment being written, which without segments is the whole recording.
`examples/capture` exercises both Android renderers, and
`examples/dashcam` is a dash cam on the native renderer. All have run on one
Android 14 emulator only. The WebView adapter has not recorded microphone
audio or cut segments on Android.

UIKit builds support bounded foreground [video recording](../capture.md#the-uikit-adapter)
with optional AAC audio and Core Location telemetry. The host advertises
the physical camera modes and configured optional inputs, and settles files
through the shared Go recording catalog. The example linked against the
iOS device and simulator SDKs with generated Go bindings. Interactive iOS
simulator acceptance: **NOT RUN**. Physical iPhone recording, permissions
and interruption acceptance: **NOT RUN**.

The headless Chromium recording check waits for a nonzero encoded-frame
count before stopping. On December 9, 2026, it passed 30 consecutive runs
with both saved tracks decoded by `ffprobe`; the earlier readiness check
failed once in 12 runs after stopping with zero frames. See
[capture checks](../capture.md).

The WebView renderer live-refreshes screens without a collection too: a data
change reads the screen's markup again and swaps it into place, keeping
mounted components, focus and scroll. The markup it reads goes through the
runtime's `gofastr` Trusted Types policy, as GoFastr v0.99.0's default CSP
requires; that path is checked statically by `internal/repocheck`, and has
not been run under a Trusted Types CSP, because the WebView renderer's hosts
send their own CSP without one.

Native Android implements the same [location](../location.md) contract with
`LocationManager`, opted in with `--location`: status without a prompt,
when-in-use authorization, one current fix with a deadline, and bounded
tracking. It declares coarse and fine location only and cancels when the
activity pauses, except during the permission dialog. SDK compilation against
the generated bindings is automated. Emulator runs, permission dialogs,
real providers and physical-device acceptance for Android location are NOT RUN.

[Incoming shares, secure storage with biometrics, and home-screen widgets](../device-features.md)
also use shared Go requests with Android and iOS adapters. The Go-only
`examples/devicefeatures/featuresnative` demo exercises their opt-in APIs.
Its Android build also exercises [opening web URLs and receiving Android App
Links](../android.md#opening-web-urls-and-receiving-android-app-links).

[Interactive home-screen widget actions](../widgets.md#interactive-widget-actions-and-capability-gating)
extend `widgets.Snapshot` with up to three bounded `widgets.Action` buttons
(`MaxActions = 3`) gated on `widget-actions/v1` alongside `widgets/v1`. Plain
snapshots without actions remain compatible with `widgets/v1` alone. Native
Android (`--widgets --url-scheme`) renders up to three explicit-component
`PendingIntent` buttons in `@layout/gofastr_widget` and hides unused slots.
Cold and warm launches resolve each action token against the current snapshot
before passing its route to Go. Clear and replacement retire the previous
tokens. Older Go runtimes downgrade during `hello`. iOS supports plain widget
snapshots (`widgets/v1`). Desktop renderers and WebView do not implement widgets
or widget actions.
Go tests, JDK 17 JVM fixtures running unmodified `HomeWidget.java` and
extracted `GofastrActivity` launch and handshake logic, Android SDK compilation,
and `aapt2` widget layout linking pass. Android emulator runs, physical-device
home-screen widget pinning and cold-launch taps, and TalkBack checks are
**NOT RUN**.

[Device and battery snapshots](../deviceinfo.md) use typed `deviceinfo/v1`
requests on native Android, UIKit, and trusted iOS and Android WebView hosts
without permissions or opt-in flags. The devicefeatures demo displays both
snapshots. Plain browsers report unsupported.
Android 14 emulator acceptance compared model/API with system
properties and displayed an injected 42% AC-charging battery snapshot.
Physical-device acceptance is NOT RUN.

[Location](../location.md) (`device/location`) defines typed permission, current-position and bounded
foreground tracking requests, with `location/v1` protocol negotiation. Native
CoreLocation support is opt-in through `--location --location-usage`, with
when-in-use authorization only and no background updates. Swift wire and
simulator SDK compilation checks cover the adapter. The device-features demo
shows status, authorization and position results with stable accessibility IDs.
`GOFASTR_IOS_UI=1 GOWORK=off go test -v -count=1 -timeout=20m ./internal/iosuitest`
builds and installs the demo, boots a fresh simulator, grants when-in-use
location, sets simulated coordinates and exercises all four actions through
the UI. iOS 26.5 simulator acceptance passed, including visible coordinates
for current position and duration-bounded tracking. First-use permission
prompts, denial UI and physical-device checks are NOT RUN.

The device-features example demonstrates
[Sign in with Apple and OAuth](../authentication.md) on UIKit and OAuth on
native Android. Android OAuth uses Custom Tabs with a build-time exact
callback route. Go and JVM fixtures cover callback validation, cancellation,
stale callbacks, provider availability, one-shot settlement and the retained
draft values. The opt-in renderer compiles against Android SDK 36 and generated
Go bindings. Android emulator, real OAuth provider, physical-device and
accessibility acceptance are NOT RUN. Sign in with Apple remains available on
UIKit. WebView has no sign-in adapter.

[Background refresh](../background-refresh.md) schedules periodic Go work
through `BGTaskScheduler` on iOS and a persisted periodic `JobScheduler` job on
Android. iOS simulator builds and contract tests pass; a physical-device run is
NOT RUN. The Android adapter compiles against the SDK and the generated gobind
classes, and CLI tests cover its manifest and generated service. An Android
emulator run of this adapter is NOT RUN. An earlier version, with per-job
identifiers and its own Go API, passed forced runs on an Android 14 x86-64
emulator, including one in a service-only process after `am kill` and schedule
persistence across reboot. Unforced timing, Doze, API 24 runtime behavior,
physical devices and accessibility are NOT RUN. WebView is unsupported.

[Named background jobs](../background-refresh.md#named-jobs-on-android) use a
separate native Android opt-in (`background-jobs/v1`) backed by `JobScheduler`
and app-private per-job JSON status storage. `jobs.State` exposes persisted
lifecycle phases (`idle`, `scheduled`, `running`, `succeeded`, `failed`,
`cancelled`), bounded `Progress`, `LastRunAtMillis`, monotonic `AttemptCount`,
fixed safe `LastErrorCode` tokens, and honest `Persisted` reporting, while
staying compatible with legacy `{Name, Scheduled}` states. Go contract and
`nativeui` tests cover validation, progress bounds, error-code sanitization, and
`ServiceResult.BackgroundJob` settlement. Controlled JVM scheduler fixtures
cover independent rescheduling, persisted progress updates, sibling-safe
cancellation, error-code sanitization, failed writes and atomic replacements,
and restart reconciliation for interrupted runs, schedule replacements, and
cancellations. The fixtures also cover simulated reboot, loss of a persisted
schedule, constraints, stale delivery, and legacy refresh compatibility.
Separate JVM processes reopen the adapter's status files after a worker exits
mid-run. Go checks the reported states against the named job contract. The
simulated scheduler restores persisted jobs after reboot, excludes cancelled
and non-persisted jobs, and delivers the replacement one-shot. Late progress
from one periodic attempt cannot overwrite the next attempt's progress.
The named `JobService` compiles against the Android SDK and
generated Go bindings. Android emulator runs, physical-device process restart,
reboot, scheduler delivery, Doze and TalkBack checks are **NOT RUN** for named
jobs.

[In-app purchases and subscriptions](../iap.md) use StoreKit 2 in native iOS
and pass through each transaction's `JWSRepresentation` (verified on device;
unverified in Go, which checks only its length) across `purchase`,
`entitlements`, `updates`, and `subscriptionStatus`. A JWS over 16,384 bytes is
cleared on its own transaction by the UIKit adapter and the Go runtime instead
of failing the result. Apps must verify the JWS on their server before
trusting it.
The storefront demo includes a local StoreKit catalog and simulator UI tests;
live simulator and hardware StoreKit JWS checks for `JWSRepresentation` are
**NOT RUN**.
Native Android can opt into Play Billing 9.2.1 for non-consumable one-time
products and auto-renewable subscriptions (`INAPP` and `SUBS`). It supports
catalog lookup, deterministic base-plan `offerToken` checkout, merged
owned-purchase queries (`entitlements`), client-local `subscriptionStatus`
(`subscribed` with `autoRenews`; server-side Play Developer API / RTDN is still
required for `billingRetry`, `gracePeriod`, `expired`, and `revoked`), and
explicit idempotent acknowledgement (`finish`) after durable delivery. The fake
billing client, Billing Library stub tests, and Go contract tests cover checkout
authorization through launch and one-time catalog operations with subscriptions
unavailable. Default Android and WebView report the service as unavailable.
Google Play Console test-storefront runs, emulator acceptance, physical-device
subscription purchases, and TalkBack checks are **NOT RUN**. Consumable
purchases and `consume` remain open in
[#112](https://github.com/DonaldMurillo/gofastr-native/issues/112).

[Network status](../network-status.md) and [device and battery snapshots](../deviceinfo.md)
are available in UIKit, native Android, trusted iOS WKWebView hosts, and the
generated Android WebView host.
The WebView hosts negotiate `info`, `battery`, and `status` individually
(Android requires `--network-status` and engine support for the origin-scoped
AndroidX listener; iOS reads them through `gofastrServices` without a flag).
Android checks the foreground main document and Go's issued service ID before
reading; iOS binds `gofastrServices` to the trusted app main frame and active
document generation. Controlled Swift, Java, Go, and Node checks cover
discovery, admission, cancellation, navigation revocation, and settlement.
The CLI built a debug WebView APK with both ABIs and the generated Go bindings.
The iOS 26.5 Simulator returned device, battery and network snapshots to
JavaScript in a mounted WKWebView. Android emulator, physical device and
accessibility acceptance for these WebView snapshots are **NOT RUN**. See
[WebView hosting](../webview-hosting.md#ios-native-services).

UIKit reports unknown internet validation on connected paths and unknown
battery details when the OS cannot supply them.

[App lifecycle subscriptions](../mobile-lifecycle.md#foreground-and-background-events)
use UIKit and native Android foreground and background events. The Android
`--network-status` opt-in also enables network change subscriptions. The
device-features demo reads the latest event alongside its existing snapshot
action. Go and mocked Android provider tests cover delivery and cancellation.
Android SDK compilation passes. Emulator, UIKit runtime, physical-device and
accessibility acceptance for these subscriptions are **NOT RUN**.

Native Android also advertises `deviceinfo.ObserveBattery` when the Go runtime
owns app events. `AppEvents.SubscribeBattery` reports typed snapshots and
distinct changes in the foreground. Its receiver is released on last unsubscribe,
backgrounding, activity destruction or host loss. Go and JVM tests cover
discovery, ordering and teardown. Emulator, physical battery and accessibility
acceptance for battery observation are **NOT RUN**.

[Locale and time zone](../deviceinfo.md#observe-locale-and-time-zone-changes-on-android)
snapshots are available on native Android through `deviceinfo.ReadLocale`.
`AppEvents.SubscribeLocale` receives snapshots when a visible activity has Go
subscribers. Go and JVM tests cover change delivery, unknown values, duplicate
suppression and teardown. The renderer compiles against the Android SDK and
generated Go bindings. The Android 14 emulator exited before boot. Emulator
services smoke, physical-device and accessibility checks are **NOT RUN**.

Native Android advertises [keep-awake](../android.md#keep-awake) through
`keep-awake/v1`. An explicit service action sets the foreground screen's window
flag. Releasing the request, replacing the screen, pausing, or destroying the
activity clears the renderer's flag. Go admission tests, JVM window flag
checks, and SDK compilation cover the operation. Emulator, physical-device,
and accessibility acceptance are **NOT RUN**.

[Thermal status](../deviceinfo.md#thermal-status-on-android) is available on
native Android API 29 and later through `deviceinfo.ReadThermal` and
`AppEvents.SubscribeThermal`. The listener runs while a visible activity has
Go subscribers. Controlled Go and JVM tests cover discovery, distinct changes,
and teardown. The renderer compiles with the Android SDK and generated Go
bindings. Emulator service smoke, physical thermal behavior, and accessibility
acceptance are **NOT RUN**. The emulator could not start because its installed
version rejected a launch option.

[Foreground motion sensors](../motion.md) provide typed accelerometer,
gyroscope, compass (magnetic heading), barometer (atmospheric pressure), and
opt-in step-counter (`steps` via `--android-steps`) samples on native Android.
Hardware discovery is independent for each operation under `motion/v1` without
prompting; default builds omit `ACTIVITY_RECOGNITION` and
`android.hardware.sensor.stepcounter` and never advertise `steps`, while
opted-in builds advertise `steps` only when `Sensor.TYPE_STEP_COUNTER` is
present and selectively strip only `steps` in `hello` when an older Go runtime
rejects it. Go and executable JVM checks with a fake sensor provider cover
discovery, heading normalization, singular and gravity-free matrix rejection,
pressure validation, step-count bounds and monotonicity, API 28 vs API 29+
`ACTIVITY_RECOGNITION` permission grant/denial/cancel/revocation handling,
baseline anchoring and sensor-reset clamping, independent polling, a 50 ms
delivery floor, last unsubscribe, pause, stop, destroy, owner loss and late
callbacks, plus `--android-steps` manifest/CLI gating and selective legacy
`hello` downgrade. The renderer compiles against the Android SDK and generated
Go bindings. Physical Android step-counter and motion sensor hardware, Android
emulator runtime, and TalkBack accessibility checks are **NOT RUN**.

[App orientation](../android.md#app-orientation) is available through a
foreground screen action on native Android. Go and JVM tests cover discovery,
admission, continuation limits, activity eligibility, release on pause, screen
change, loss of top-resumed state and destroy, restoring the previous
preference, and rejecting stale replies.
The renderer compiles against the Android SDK and generated Go bindings.
The Android 14 emulator exited before boot. Emulator rotation, editor focus
and services smoke, physical-device and accessibility checks are **NOT RUN**.

[App window brightness](../android.md#app-window-brightness) supports typed set
and reset on native Android. Go and JVM tests cover operation admission,
draft preservation, restoration and stale requests. The renderer compiles
against the Android SDK and generated Go bindings. The Android 14 emulator
exited before boot. Emulator services smoke, physical-device brightness and
accessibility acceptance are **NOT RUN**.

[Status-bar appearance](../android.md#status-bar-appearance) lets a native
Android screen set light or dark icons from an explicit action, or reset them
to the current app theme. The override ends on screen departure, backgrounding
or Activity teardown. Go and JVM checks cover service admission, the
explicit non-committing action rule, draft preservation, stale action
rejection and masked icon updates. A JVM fixture runs the activity's
admission and lifecycle code: actions count only from the current screen of
a foreground activity that is top-resumed on API 29 and later, and pause,
screen change, loss of top-resumed state and destroy restore the app theme
and reject earlier actions. The renderer
compiles against the Android SDK and generated Go bindings. Android emulator
acceptance and the services smoke test are **NOT RUN**. The local emulator
exited before boot because it did not support the launcher's `-no-metrics`
argument. Physical-device and accessibility acceptance are **NOT RUN**.

[Speech services](../speech.md) provide foreground text-to-speech and
single-utterance dictation on native Android and UIKit. `speech-policy/v1`
adds no-prompt provider snapshots and per-request preferred or required
local processing. UIKit requires an explicit policy for playback and
dictation. Android can discover recognizers without recording permission.
[Offline limits](../speech.md#processing-policy) depend
on the recognizer, language assets and voice. Executable Java and Swift
checks cover dispatch without remote retry; UIKit checks also read real
provider metadata under Mac Catalyst. Mobile UI, physical-device microphone,
audible playback and offline language-pack acceptance are **NOT RUN**.

The [Notes integrations](../../examples/notes/docs/device-features.md) add reviewed shared
imports, explicitly selected note widgets, and biometric-protected text notes.

[Portable Notes workflows](../../examples/notes/docs/portable-workflows.md) add reviewed backup
and restore, matching search passages, bulk selection, and guarded editor saves.

The same Notes app now exercises [mobile components](mobile-components.md):
typed toggles/selects/date/time, filters and accumulated Load more, stable-ID
multi-selection and bulk actions with undo, Notes/Files/Settings tabs, and row
swipes with labelled menu alternatives. UIKit retains a navigation stack per tab;
WebView retains each tab's last route/scroll/focus within GoFastr's shared history.
The [mobile document design](../../examples/notes/docs/design.md) keeps writing first, puts
photos/files inside the note, and gives the Files tab a real attachment library
with readable metadata and reusable previews. Styling stays in renderer libraries;
the example app still authors only Go screen definitions.
Reminder fields are metadata; scheduling is an explicit device-service action.
Notes paging is repository-backed; the Files library currently covers the 200
most recent active notes. Optional native iOS custom links use `--url-scheme notes-demo`.
UIKit also implements `open-url/v1` and packages Associated Domains with
`--app-link-hosts`. SDK compilation and executable handoff and route admission
contracts cover this path. Provisioned signing, site association, and actual
UIKit handoff and scene delivery are **NOT RUN**. See [iOS web links](../ios-web-links.md).

Existing whole-GoFastr-web-app hosting remains independent and supported.
`notesweb` preserves that handwritten web presentation. The original terminal
presenter reuses the typed service directly; `render/tui` can instead run
the shared Notes screens through the `nativeui` command contract.

The native prototype uses Go-authored `nativeui` screens and a reusable, bundled
UIKit or Android renderer selected by `--renderer native`. Apps do not write platform templates
or wire JSON.
UIKit now composes services/installation data without mounting unused web
screens. It uses `App.Run(ctx, framework.ServicesHost())` for the complete
listener-free lifecycle and waits on `App.ServicesReady()`. Shared editor
policy, durable draft storage, capabilities and observed effect receipts live in [mobile runtime services](../mobile-runtime.md).
See [the architecture, public APIs, validation, and limitations](presentation-prototype.md)
and [the native host contract](../native-presentation.md), plus
[implementation notes](agent-notes.md).

The [shared-screen implementation](../shared-mobile-screens.md) documents the
working APIs and limits. The [mobile presentation roadmap](mobile-roadmap.md)
tracks remaining shared headless task behaviors, async correctness, and explicit
platform capabilities. Sharing definitions is not yet behavior parity.

The [shared reliability layer](mobile-reliability.md) gates actions/departure
on durable drafts, guards app history Back/Forward, checkpoints on backgrounding,
and recovers retired live reads without replaying writes or replacing inputs.

## What has been verified

- **Fresh native app workflow.** On December 9, 2026, an app generated
  outside the repository with `init` built, installed and launched on an
  iOS 26.5 simulator and an Android 15/API 35 emulator. A new item's title
  and body survived saving and process restart on both. The generated
  module used its checkout replacement and pinned CLI with `GOWORK=off`.
  See [the commands and acceptance limits](../developer-workflow.md#fresh-native-starter-acceptance).

- **Shared Go definitions in real WKWebView (iOS 26.5 simulator).** Fresh bind,
  build, install, and launch; New, invalid/corrected save, retained validation
  fields, reopen, search, and About dismissal use `notesscreens` over the bridge.
  A window marker survives the flow, proving same-document client navigation.
- **Shared-screen browser acceptance, both modes.** Real in-memory host/bridge:
  validation and persistence, editable pending saves/caret retention, canonical
  create identity without duplicate records, durable Go draft reload, unsaved
  share fallback, keep/discard drafts, search, About, light/dark, and 320px/200% text. The independent
  legacy web presentation still has its existing regression coverage.
- **Real UIKit Notes (iOS 26.5 simulator).** Native list/search, validation,
  create/save/reopen, durable local draft restoration, dirty Back, system
  keyboard avoidance, user-initiated share sheet, and medium/large native sheet.
  Go command tests also open native-created data in web and terminal presenters.
- **iOS simulator (iOS 26.5, Xcode on macOS).** The CLI builds and launches
  the notes app. Driven through the eval hook in the real `WKWebView`: the
  transport is installed and finds the `gofastr` handler, client navigation
  to the create form keeps window state, a note save goes over the bridge and
  the list shows it, and a native multipart form posts over the bridge and
  its answer becomes the next document.
- **Chromium phone sim, both modes.** Handwritten mobile screens, client-side
  navigation and saves (`POST /notes/save`), editing, validation, session-draft
  restoration, search, light/dark, and 200% text at 320px. A native multipart
  form's `303` is followed in Go. In Android mode every intercepted body is
  stripped; saves and forms still work through the bridge. This is not an
  Android-device or screen-reader test.
- **Android shell compiles.** `MainActivity.java` compiles against gobind's
  generated bindings and the stubs.
- **Single-user identity.** Rows carry a per-install owner id that survives a
  restart on the same data directory.
- **Streaming.** `Host.Open` returns headers before the body ends and hands
  each flushed chunk over as it is written (Go test).

- **Extensions from another module.** A separate Go module scaffolded a
  file, a component and a service extension with `extension init`, passed
  `go test` (with `extensiontest.Check`) and `extension check --java`, and an
  app made by `init` that selects them built a native Android APK. Their
  WebView adapters ran in the Chromium preview (`cmd/preview`). See
  [extension tooling](../extension-tooling.md).
- **Plugins from another module.** A plugin scaffolded with `plugin init` in
  a separate module selected a service extension and attached an action and
  its continuation to an `init` app's list screen. The app added it with one
  line in `screens/plugins.go`, its `nativeuitest` flow passed, and the
  plugin's Java adapter compiled into a native Android APK. See
  [plugins](../plugins.md).

## Device and companion runs

- Android 14 emulator coverage is recorded in [Android builds and acceptance](../android.md).
  The Android 15/API 35 emulator also ran the fresh starter and the Chord Harp
  companion workflow described here. Neither run establishes physical-device
  or general service acceptance.
- `--platform android-device` on a phone: NOT RUN. Installing only on an
  attached phone (never booting an emulator, telling TCP-attached emulators
  apart with `getprop`), `doctor` without an emulator or AVD, and advice for
  missing, unauthorized, offline and multiple phones are covered by tests
  with recorded `adb` output. Failed, incomplete or timed-out `getprop`
  probes block installation over USB, host:port and mDNS. A simulated
  signing conflict checks that `run` leaves the installed app in place.
  Phone builds default
  to `dist/mobile/android-device` or `dist/mobile/android-device-release`.
  Debug builds reuse the previous `android-emu/work/debug.keystore` in
  place when neither the user nor the new output directory has a key.
- [Android phone development loop](../developer-workflow.md#develop-on-an-android-phone).
  Tests simulate USB, IP and mDNS serials, including loss of the pinned
  target, rechecking it before and after the checkpoint wait, reinstall,
  relaunch, logcat and screen capture. Tests also check that a pinned
  serial skips unrelated devices and a corrupt capture leaves the previous
  PNG intact. Watch tests cover a symlinked package directory and a
  screenshot directory created after startup inside an embedded tree.
  Captures leave the loop idle and source or asset edits trigger a rebuild.
  Physical USB and wireless runs, checkpoint recovery and
  measured iteration times are **NOT RUN**.
- `share` download and install on a phone: NOT RUN, on Android and over the
  air on an iPhone. Unit tests cover HTTP on loopback, HTTPS over an
  in-process connection with a verified test certificate and a bound port,
  selection from `--out`, APK metadata matched by SHA-256, iOS
  profile kinds, concurrent requests for a one-time link, path checks,
  a `--public-url` or `--base-url` path, letting a download
  in progress finish on stop, the iOS manifest's structure, and decoding the
  terminal QR code.
- **Gallery and Notes on a physical iPhone.** On December 12, 2026,
  `run --platform ios-device` built, signed, installed and launched Gallery
  1.0.0 and Notes 1.0.0 over wireless CoreDevice. A second Gallery run
  updated it in place to 1.0.1 and launched it under the same disposable
  bundle ID. No crash logs matched the three launches. The run used
  `v0.4.0` (`4a6ae08d`, `GOWORK=off`), Xcode 27.2 on macOS 27.2.1, an
  Xcode-managed wildcard development profile and an iPhone 18 Pro Max
  running iOS 27.2.1. Both signed apps passed readiness after the tunnel
  opened. See the [device checks and results](../ios-device-acceptance.md).
- **Physical iPhone: Chord Harp.** With Xcode 27.2, `run
  --platform ios-device` built, signed, installed and launched
  `examples/chordharp` on an iPhone with iOS 27.2.1, connected over the
  local network after USB pairing. `devicectl` reported the install outcome
  `success` and the launch. After the scene-lifecycle fix below, the
  phone's owner saw Chord Harp open and run on the phone and heard it play
  sound. Before this, two bugs stopped
  every device run: the signing self-check read `codesign -d` from stdout
  (it reports on stderr), and `run` required an open tunnel that `devicectl
  list devices` does not report for an idle phone.
- `internal/devicekit` lists Apple devices, iOS simulators and Android
  devices and their developer-installed apps. Its parsers are tested
  against recorded Xcode 27 `devicectl` and `simctl` reports and `adb`
  output. On one Mac it listed an iPhone on the local network (and its
  apps, `devicectl` opening the tunnel), a booted iOS 26.5 simulator and an
  API 35 emulator by its AVD name. A physical Android phone: NOT RUN. A
  paired iPhone that `devicectl` cannot reach is taken to report no
  `transportType`; that case was not observed: NOT RUN.
- Build history and `gofastr-devices`. (This run used the hand-built
  window `gofastr-devices` opened before it moved to the `devicesnative`
  screens; the run of those screens is the next item.) `run` recorded Chord Harp builds
  for the iPhone (with the development profile's team, expiry and device
  list), the iOS 26.5 simulator and an API 35 emulator. On one Mac the
  window listed all three devices and the app on the iPhone. Driven
  through the window's model against the real devices, it uninstalled
  Chord Harp, installed the latest build from the history, and launched it
  on the iPhone over the local network, the simulator and the emulator, and
  read the app's log on the simulator and the emulator. An iPhone that
  `devicectl` had not reached for a while once answered the app list with
  success and no apps; the list is now read a second time when it is empty
  or fails. Pressing the window's buttons with the mouse was checked for
  the tabs, Refresh and selecting an app; the action buttons were pressed
  through the model, not the mouse. A physical Android phone, an expired
  or App Store profile on a real build, and accessibility of the window:
  NOT RUN.
- `cmd/gofastr-devices/devicesnative`, the companion as a `nativeui` app.
  Its screens are tested through the runtime's command protocol against a
  fake device source: listing devices and their state, searching apps,
  installing the latest fitting build, the uninstall question and the
  return to the list, installing a build on a chosen device with unfit
  devices disabled, the newest 500 log lines, and an iPhone's missing log.
  Built for macOS and driven through accessibility on one Mac: the device
  list showed a paired iPhone and a shut-down simulator, the iPhone's app
  list opened, an app's screen showed Launch and a More menu with Install
  and Uninstall…, the uninstall question had no default button and
  Escape cancelled it, and the Builds tab showed Mac and Windows builds
  with their sizes. On 9 Dec 2026, built for macOS and driven through
  accessibility against an iPhone on iOS 27.2.1 over Wi-Fi, with its owner
  watching the phone: Launch started Chord Harp (`devicectl device info
  processes` listed it); Uninstall… asked, and once confirmed removed it
  from the phone and returned to an empty app list; on the Builds tab a
  search for "Chord" counted "3 of 91 builds", and Install… on the iPhone
  build offered the phone and disabled the simulator with its reason, and
  installed it; Launch then started the new copy. The window showed
  "Launched Chord Harp on <phone name>." under the app's screen. One Launch
  failed because the phone's Wi-Fi connection had dropped (devicectl's
  CoreDeviceError 4000); the same command run again a few seconds later
  worked, so iPhone actions now try once more on that error, which a unit
  test covers. The retry was not seen working against the phone. The
  same day, the same loop ran from the Mac against the iOS 26.5 simulator
  and an Android 15 emulator (API 35): Launch started Chord Harp on each
  (seen on their screens), Show Log read 393 lines on the simulator and
  32 on the emulator, Uninstall… removed it (`simctl listapps` and
  `adb shell pm list packages` no longer listed it) and showed
  "Uninstalled Chord Harp from …" on the app list it returned to, the
  install dialog for each build enabled only the device it fits and gave
  the others' reasons, Install… put it back, and Launch started the new
  copy. The
  Windows renderer drew it and installed and uninstalled a build on an
  Android emulator (see [Windows native renderer](#windows-native-renderer)).
- The companion's device list and a device's app list are `live/v1`
  screens. Their version is a hash of the screen as drawn, so a change the
  screen does not show, such as a developer disk image mounting, does not
  redraw it. Their watch reads the devices every 3 seconds and a device's
  apps every 10. An app read that fails keeps the last list and does not
  count as a change. A read cut short when the watch ends is dropped.
  Tested through the runtime's command protocol against a fake source: a
  new emulator and a new app each answer a watch as changed. Win32, GTK 4
  and GPU windows watch them; AppKit uses manual refresh (see [nativeui screens in the GPU
  window](#nativeui-screens-in-the-gpu-window)). On 9 Dec 2026 the GPU
  window followed the iOS 26.5 simulator booting and shutting down
  without Refresh. A phone plugged in or unplugged, and an app installed
  from elsewhere, while watched: NOT RUN.
- `build --platform macos --icon` makes `AppIcon.icns` with `sips` and
  `iconutil` and names it in Info.plist, for the GPU window and the
  AppKit renderer alike. `cmd/gofastr-devices/icon/icon.png` is the
  companion's icon, drawn by `gen.go` beside it. On 9 Dec 2026 the
  companion built with it on one Mac, as `Devices.app`, and opened through
  Launch Services (`open`, as the Dock does, without the shell's `PATH`).
  It listed an iPhone over Wi-Fi and a shut-down simulator. The icon in
  the Dock was not looked at: NOT RUN.
- The scene lifecycle. Built with Xcode 27.2, `examples/chordharp` had
  crashed at launch on the iOS 27.2.1 iPhone (`EXC_BREAKPOINT` in
  `_UIApplicationEvaluateRuntimeIssueForNoSceneLifecycleAdoption`, from the
  phone's crash reports). With the scene delegate it launched and was still
  running a few seconds later with no new crash report, and its owner saw it
  run and play sound. On the iOS 26.5 simulator, Chord Harp and the
  WebView Notes host drew their first screens, and native Notes opened a
  note from a deep link while running and from a cold launch, and restored
  an unsaved draft after Home and a relaunch. One warm deep link sent right
  after accepting the "Open in" prompt left the list showing; it did not
  happen again. The backend now starts from `didFinishLaunching`, so a
  launch in the background for a refresh task, which connects no scene,
  still starts it before the refresh runs. A scene that iOS disconnects and
  reconnects, and a background-refresh launch: NOT RUN.

## Not verified yet

- On iPhone, free Apple ID Personal Team signing, ad hoc release IPA
  installation, app-group sharing with extensions and widgets, Keychain
  isolation and independent launch while unplugged and offline remain
  **NOT RUN**. Every case in the [UIKit and WebView acceptance matrix](../ios-device-acceptance.md#repeatable-owner-operated-acceptance-matrix)
  also remains **NOT RUN**.
- Physical Android, TalkBack, real camera and microphone capture, and WHIP
  streaming over the public internet: **NOT RUN**. The iPhone Chord Harp run
  did not test the new UIKit services or VoiceOver.
- `TestExtensionScaffoldUIKitAdaptersTypecheck` passed on macOS with Xcode:
  Swift typechecked the generated adapter API 2 file, component and service
  adapters together with the UIKit renderer and `GofastrServiceExtensions.swift`
  against the arm64 iPhoneOS SDK. Runtime acceptance of these scaffolds on
  a simulator or device: **NOT RUN**.
- On-device secure context checks for `gofastr://app` (Web Crypto and
  service workers) and `localStorage` persistence: **NOT RUN**.

## Known gaps

- **The desktop contract does not fit a phone.** `desktop.Shell` assumes a
  process-owned event loop, windows, a tray and menus. What mobile wants is
  the OS-neutral half (the capability registry, grants, the bridge chokepoint,
  app state), and that lives inside `battery/desktop`.
- **An internal helper is copied.** `cmd/gofastr-native` copies
  `internal/fileperm.WriteOwnerOnly`.
- **The adaptive theme is opt-in.** The external Notes presentation selects
  `mobileui.Theme(platform)`; a scaffold must also choose its presentation.
- **The framework's 404 page has no styles.** On the phone it renders as bare
  HTML.
- **Service-only hosts have no HTTP transport.** UIKit mounts no unused web
  screens and uses the listener-free lifecycle. Framework HTTP routes stay
  configured but unused. WebView hosts still use in-memory `App.Serve`. See
  [Gate A and Gate B](../mobile-lifecycle.md).
- **Some async acceptance gaps remain.** App-tagged browser history and explicit
  app departure now await Go acknowledgement. Untagged history fails closed;
  immediate termination can still outrun checkpoints. Keyed list updates,
  real-device lifecycle/IME/accessibility runs and crash-safe mutation
  reconciliation remain work.

## Next steps

Desktop native renderers: the plan, AppKit on macOS, Win32 controls on
Windows and GTK 4 on Linux over the same `nativeui` screens, is in
[desktop renderers](desktop-renderers.md). macOS builds and runs, with forms and
drafts, sheets, presentations, search, filters, paging and multiple
selection (see [macOS native renderer](#macos-native-renderer-appkit)).
Windows builds and runs the same three steps (see
[Windows native renderer](#windows-native-renderer)). Linux builds and
runs the same three steps in GTK 4 (see
[Linux GTK 4 renderer](#linux-gtk-4-renderer)); it has been checked under
Xvfb in a container, not on a Linux desktop. The web hosts show WebView
app packages on all three (see
[macOS web host](#macos-web-host-wkwebview),
[Windows web host](#windows-web-host-webview2) and
[Linux web host](#linux-web-host-webkitgtk)); the Linux one has also been
checked only in a container. The GPU window runs on all three; on Linux
it has been checked under Xvfb with software OpenGL (see
[Linux GPU window](#linux-gpu-window)).

The opt-in [iOS calendar adapter](../calendar-events.md) supports prefilled
system editing, status, add/read, writable destination listing and
update/delete for modifiable nonrecurring events. Go and Swift contract checks
cover operation discovery and editor outcomes. An earlier iPhone 17 simulator
run on iOS 26.5 covered direct add, status and read with pregranted access.
Runtime acceptance for the new calendar operations, permission prompts and
hardware is **NOT RUN**.

UIKit advertises [selected-image scanning](../scanner.md) and adds live
scanning when a camera and purpose text are configured. The compiled Android
barcode adapter also advertises a still-photo mode when a system camera app
is available. Go, Java and Swift tests cover operation discovery. Runtime
acceptance for the new iOS image mode is **NOT RUN**.
`inspect` covers UIKit, native Android, WebView, AppKit, Win32, GTK and GPU
using [synthetic profiles](../debugging.md#profiles). TUI has no synthetic profile.

Follow the [milestones and acceptance gates](mobile-roadmap.md#build-order-and-acceptance-gates):

1. Finish the remaining M2 Back/IME/accessibility gates over the shared editor/runtime.
2. Preserve the tested listener-free lifecycle and WebView shutdown boundaries; do not copy framework startup.
3. Run the Android gates [Android builds and acceptance](../android.md) leaves open; preserve WebView support.
4. Expand task-shaped components/capabilities, then extensions, scaffolding, device
   signing, and measured optimization. Re-pin to framework releases as required
   public seams become available.

The [component slice](mobile-components.md) implements the first controls,
collection, tab, and swipe contracts; uncapped repository paging, richer sheets,
and complete device/accessibility acceptance remain roadmap work.

## Contact picker

The [contact picker](../contacts-services.md) works through `contacts/v1` on
iOS, native Android, and Android WebView. iOS supports explicit single or
multiple selection with requested fields only. Its native and WebView hosts
reuse the service runner. No Contacts authorization or `NSContactsUsageDescription` is needed
for the system picker. iOS native picker GUI acceptance: NOT RUN.

The Notes runtime appends selected names and phone numbers to the unsaved
body. Go tests cover completion retries, intentional deletion and draft
recovery. Injected WebView picker tests checked single and multiple selections,
cancellation and input during both completion attempts. After a checkpoint,
**Check completion** displayed the newest text and one copy of the contact.
Deleting it survived replay and reopening. With a saved 550,000-byte body,
WebView closed the picker, reported the draft storage failure and kept the
appended text editable. Physical device checks for draft insertion are **NOT RUN**.

The native Android renderer supports names-only, single, and multiple picks
through the Android 17 Contact Picker. The session can return any requested
combination of phone, email, postal and organization data. The older row
picker can return a single phone number, email address or postal address when
the matching picker resolves. Neither picker requires `READ_CONTACTS`.
Discovery reports the modes available on the device. Gallery's Device tab has
a **Choose contact** demo.

Android WebView advertises only `single-phone` when the AndroidX listener and
a matching picker are available. Go must admit the action before the user can
open the system picker. The host sends the selected contact only to the
initiating main document and drops callbacks after that document changes.
Controlled Go, Java, and WebView tests cover discovery, one-shot settlement,
denial, cancellation, and stale callbacks. Manifest tests check picker
visibility without broad contact permissions. Android WebView emulator,
provider, physical device, and accessibility acceptance are **NOT RUN**.

Synthetic picker and provider tests passed, along with SDK 36 compilation and
packaging against generated Go bindings. An earlier Android 15 arm64 run
verified the original phone picker, Back cancellation and reopening.
Updated runtime and provider acceptance are NOT RUN. The Android 14 emulator
exited before coming online, and no Android 17 system image was installed.
Physical device and accessibility acceptance are NOT RUN.

## iOS WebView native services

The trusted iOS WKWebView host exposes per-capability and per-operation
discovery through `gofastrServices`, backed by `GofastrServiceRunner`. It
advertises `browser/v1` (`open`), `network/v1` (`status`), `deviceinfo/v1`
(`info`, `battery`), `notifications/v1` (`status`, `schedule`, `cancel`),
`contacts/v1` (`single-phone`, `single-email`, `single-postal`, `session`),
`sharing/v1` (`text`, `files`), `clipboard/v1` (`write`), and opt-in
`calendar/v1` (`status`, `add`, `read`, `edit`, `calendars`, `update`,
`delete` with `--calendar --calendar-usage`), `location/v1` (`status`,
`authorize`, `current`, `track` with `--location --location-usage`), and
`audio/v1` (with `--microphone-usage`). `iap/v1` and UIKit-only services
remain explicitly refused. Every call requires the trusted app main frame, a
matching unconsumed Go-admitted `serviceId`, operation, and canonical payload
observed through `GoBridge`, and the current document generation; provisional
navigation clears pending admissions and active state, cancels the active
runner, revokes pending replies once, and discards late completions.

Executable Swift bridge tests, iOS simulator SDK typechecking (standalone and
against `GofastrServiceRunner`), Go CLI/bridge/protocol tests, and WebView Node
tests cover discovery, operation filtering, Go-admission binding (forged IDs,
replays, mismatched operations, tampered payloads, retirement, and navigation
invalidation), dispatch, cancellation, busy rejection, navigation revocation,
IAP/UIKit-only refusals, and rejected frame origins and subframes. The
executable Swift bridge tests and iOS simulator SDK typechecks run on macOS
with Swift/Xcode and do not run in CI.

Mounted WKWebView tests passed on an iPhone 17 Pro Simulator running iOS 26.5.
The generated controller and both message handlers ran with fixture Go replies
and the real UIKit runner. JavaScript exercised device and battery info,
network, calendar and location status, contact picker cancellation and browser
completion. The tests invoked the presented controllers' delegates and checked
foreground reuse, retirement and navigation revocation. Both handlers refused
a same-origin iframe and foreign host and port. `GoBridge` now checks the full
origin before calling Go and rejects stale replies before replacing a document.
Both handlers refused the outgoing page during a held same-origin load and
resumed after commit or cancellation without restoring stale admissions.
Physical iPhone, headless Chromium and VoiceOver checks for this bridge are
**NOT RUN**. See
[iOS Simulator verification](../webview-hosting.md#ios-simulator-verification).

## Android composers and dialer

Native Android advertises installed handlers individually as `mail`, `sms`,
and `dial` under `system-handoff/v1`. An explicit Go screen action opens
the corresponding system app with bounded prefill. The renderer settles
the launch once with the Go service ID. `completed` records Android accepting
the launch. Sending, placing a call, and dismissing the system app remain
outside the reported outcome.

Go tests cover validation, owner and draft settlement, and stale results.
Controlled JVM tests cover intent encoding, foreground changes, duplicate
replies, missing providers, and denied launches. Manifest tests verify the narrow visibility
queries and absence of call and SMS permissions. The renderer compiles against
the Android SDK and generated Go bindings. Emulator acceptance is NOT RUN
because the Android 14 emulator exited before coming online. Installed
provider, physical-device, and accessibility acceptance are NOT RUN.

## UIKit composers and dialer

Native UIKit advertises `mail`, `sms` and `dial` under `system-handoff/v1` for
the schemes `UIApplication.canOpenURL` confirms, and settles once from the
`UIApplication.open` callback. Generated `Info.plist` files list the three
schemes. Go and Swift read the same request samples in
`TestSystemHandoffSwiftContracts`, which covers the encoded addresses, refused
requests, both callback outcomes and the missing-app case.

On an iOS 26.5 simulator with Messages but no Mail or Phone app, the generated
features example offered only the SMS composer. Messages opened with the sample
draft and one recipient, and the screen reported the accepted handoff after the
return. That simulator draws every recipient chip as "No Name", including one
opened from a plain `sms:` address, so the visible number was not confirmed.
Mail, the dialer, a physical iPhone and VoiceOver are NOT RUN.

## Android collection grids

Native Android advertises `grid/v1` and renders `List.Grid` collections with up
to 128 tiles in row-major order using standard Android SDK views. Responsive
column calculation caps `List.Grid.Columns` (1–6) to the available width and
reflows when container width or configuration changes. Queued reflows use the
grid's width when they run. Single and multi selection sync to screen values,
prune removed or disabled IDs on refresh, and preserve focus and selection by
stable tile ID across refreshes and reflows.
Tile activation, selection, the grid `Select` toggle, and grid paging refuse
disabled tiles and are gated while commands, navigation, or modal presentations
are active. `GofastrActivity.connect` downgrades cleanly when an older Go
runtime rejects `grid/v1`. Tiles do not expose `CollectionInfo` or
`CollectionItemInfo`, so TalkBack does not announce row/column counts or tile
positions.

Controlled JDK fixture tests compile unmodified `render/android/Grids.java`
against stubbed Android views and round-trip real Go-marshaled `nativeui.Screen`
JSON including Gallery's `/lists/grid` screen, covering responsive columns,
row-major ordering, TalkBack descriptions, empty state, selection toggling
(including default unset maximum) and pruning, focus preservation, queued reflow
after rapid width changes and grid replacement, tile activation,
busy/modal/uncertain/settling gating via extracted `GofastrActivity` guards, and
legacy `hello` downgrade. Android SDK compilation
(`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`) runs outside CI
where an Android SDK is installed. Android emulator runs, physical-device
layout and rotation checks, keyboard/D-pad traversal, and TalkBack acceptance
are **NOT RUN**.

## Android WebView reminders

The trusted Android WebView advertises `status`, `schedule` and `cancel`
individually under `notifications/v1`. Go supplies each one-shot request.
The host checks the current main document before performing it and again after
any notification permission prompt. A stopped activity or replaced document
retires pending work. Both Android renderers use the same inexact alarm store.
Only WebView scheduling limits it to 64 pending reminders per app.

Go, JVM and WebView tests cover admission, discovery, denial, cancellation,
stale callbacks, interrupted permission prompts and one-shot settlement. A Go
test checks that the rendered shell routes permission results and `onStop` to
the WebView services. Manifest and SDK compilation checks
cover the Android WebView shell with generated Go bindings. Emulator acceptance,
notification delivery, restart and tap behavior on Android, physical device
and accessibility acceptance are **NOT RUN**.

## Android PDF attachment previews and system PDF printing

Native Android advertises `pdf-preview/v1` (`available`) and `print/v1`
(`available` with operation `pdf` when `PrintManager` is available; otherwise
`unavailable`), with legacy `connect()` handshake downgrade when an older Go
runtime rejects `pdf-preview/v1`, `print/v1`, `lifecycle/v1`, or `operations`.

- Bounded PDF attachment previews (`PdfPreview.java`) require explicit user
  activation via **Preview PDF** (no automatic decode or `PdfRenderer` open on
  screen render or view attach) and coordinate at most one active preview per
  activity. Opening a second preview closes the first viewer. One worker per
  activity serializes rendering and releases a retired renderer before
  starting the next one. Bounds match the shared Go policy (1 MiB source
  limit, `%PDF-` header, `/Encrypt` refusal, 1–1,000 pages, 16,384 pt max source
  edge, 2,048 px max rendered edge, and a 10-second UI deadline per page). A
  native render can run past that deadline. **Previous page**, **Next page**,
  and **Close preview** provide bounded page navigation and TalkBack
  descriptions. Close, navigation, detach, activity pause/stop, protected-screen
  lock, and disposal discard queued work and recycle the displayed bitmap.
  In-flight rendering releases the native PDF and private cache file on return.
- System PDF printing (`PdfPrint.java`) requires an explicit, non-committing
  foreground screen action (`admittedAction && foreground` on Android, and Go
  `runtime_services.go` rejects `print/v1` from continuations and file drops
  while stripping raw PDF bytes from `session.actions` on admission). Before
  opening `PrintManager`, `PdfPrint` validates the 1 MiB limit, `%PDF-` header,
  `/Encrypt` refusal, and 1–64 page limit (matching Go's `PrintPageLimit`) via
  `PdfRenderer` under a 10-second staging timeout. The adapter writes from a
  private cache file on a worker and closes the destination before reporting
  each pass. The job state and latest pass determine the single service
  settlement. Startup sweeps preserve PDF cache files with live owners.

CI-runnable Go and JDK tests cover Go negotiation/admission/continuation/file-drop
rejection and byte stripping (`nativeui`), shared Go/Java constant parity
(`render/android`), `inspect` profile matching, host wiring, legacy hello
downgrade, print retries and destination failures, overlapping activities,
and a renderer that ignores interruption. Local compilation against the
Android SDK and generated Go bindings passed
(`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`). Android emulator
runs, physical-device `PdfRenderer`, system print spooler UI, and TalkBack checks
are **NOT RUN**. See [Android PDF previews and printing](../android.md#pdf-previews-and-printing)
and [file previews and printing](../files-services.md#pdf-previews-on-android).

## Android WebView native services

The trusted Android WebView bridge (`WebViewServices`) advertises per-operation
support without prompting or reading device state during discovery for
`network/v1` (`status` with `--network-status`), `deviceinfo/v1` (`info`,
`battery`, `locale`, and API 29+ `thermal`), `contacts/v1` (`single-phone`),
`notifications/v1` (`status`, `schedule`, `cancel`), `clipboard/v1` (`read`,
`write`), `sharing/v1` (`text`), `open-url/v1` (`open`), `browser/v1` (`open`),
and `app-settings/v1` (`open-app`). `iap/v1`, `ar/v1`, `speech-recognition/v1`,
`bluetooth-le/v1`, `secure-storage/v1`, clipboard image operations, file
sharing, and unknown operations remain explicitly refused. Every execution is
bound to a Go-admitted `serviceId` and validated Go payload for the committed
top-level trusted-origin document, enforces a single active privileged request
with one-shot settlement, gates clipboard reads on the active focused foreground
window, and cancels or disposes active work on navigation, origin change, pause,
retirement, or teardown.

Go bridge/protocol/HTTP tests, controlled JVM `WebViewServices` checks against
the Android helper classes, Node WebView service tests, manifest query checks,
and Android SDK `javac` compilation of the generated WebView host with generated
Go bindings all pass. Android emulator WebView runtime runs, physical-device
WebView tests, and TalkBack checks are **NOT RUN**. See
[Android native snapshots](../webview-hosting.md#android-native-snapshots).
