# Windows and native Android

`--platform android-emu --renderer native` builds the shared Go screens with
Android controls. `notesnative` is the native binding on both platforms.
Applications supply Go definitions, actions, and typed services. The build
generates the Android host without a Gradle project. Health Connect builds
also take an [app-owned privacy policy activity](health.md#android-privacy-policy-activity).

```powershell
go run ./cmd/gofastr-native doctor --platform android-emu
go run ./cmd/gofastr-native build --platform android-emu --renderer native --pkg ./examples/notes/notesnative --microphone-usage 'Record private voice notes.' --url-scheme notes-demo --out dist/mobile/android-native
go run ./cmd/gofastr-native run --platform android-emu --renderer native --pkg ./examples/notes/notesnative --device Pixel_5_API_34 --microphone-usage 'Record private voice notes.' --url-scheme notes-demo --out dist/mobile/android-native
```

### Launcher and screen icons

Pass `--icon assets/launcher.png` to `build` or `run` for `android-emu` or
`android-device`. Use a square PNG from 512 through 4096 pixels wide, up to
16 MiB. The build generates mdpi through xxxhdpi launcher images. On API 26
and later, the adaptive icon centers the artwork on white, with padding for
launcher masks. Without the flag, the generated manifest leaves the icon unset.

The native renderer draws `nativeui.IconShare` as three linked points and
`nativeui.IconNotes` as a page. An unknown icon name draws nothing. Keep a
text label or accessibility label on controls that use icons.

### Devices and SDK

Use an installed AVD name or an attached adb serial for `--device`. The SDK can
be selected with `ANDROID_HOME` or `ANDROID_SDK_ROOT`. Windows discovery also
checks `%LOCALAPPDATA%\Android\Sdk`. The JDK comes from `JAVA_HOME` or `PATH`.
The build compiles against the newest installed SDK platform (API 33 or
newer). The target defaults to API 35 even when newer platforms are installed.
Use `--android-target-api 37` with build, run or dev to opt into Android 17
behavior. Install a compile platform at least as new as the target. With only
API 33 or 34 installed, select that target explicitly or install API 35.
The minimum runtime and lowest accepted target remain API 24.
No global tools, environment variables, SDK packages, drivers, or virtual-device
settings are changed by a build. Generated tools and compatibility sources stay
under the selected output directory. Run installs only the selected app package.

## Renderer and services

Opt-in [background refresh](background-refresh.md) runs the bound package's
`BackgroundRefresh` from a persisted periodic JobScheduler job, with or without
an activity. Enable `--background-refresh` for the native renderer. No
WorkManager, AndroidX, or Gradle dependency is added.

Use [named background jobs](background-refresh.md#named-jobs-on-android) for
independent one-shot or periodic Go handlers with persisted lifecycle status,
bounded progress, monotonic attempt counts, sanitized error codes, and honest
boot-persistence reporting. Declare their names with
`--android-background-jobs`. Emulator runs, physical-device `JobScheduler`
trigger/Doze/reboot runs, and TalkBack checks are **NOT RUN**.

- Native lists, search, collapsed filters, refresh, accumulated paging,
  stable-ID selection, row action menus, declared swipe actions, sectioned
  lists (`sectioned-list/v1`), list reordering (`list-reorder/v1`), and
  [collection grids](#collection-grids) (`grid/v1`, `List.Grid`).
  Horizontal drags reveal action rails and follow the pointer. Full swipe runs
  only a declared non-destructive action; destructive actions require a button.
  One row stays open at a time, with the action menu available as a fallback.
  Sectioned lists display declared headers in slice order, omit headers for
  empty sections, mark headers as TalkBack accessibility headings on API 28+
  (no-op on API 24–27), and keep row selection and focus by stable ID across
  reorders and cross-section moves while pruning removed or disabled IDs.
  Reorderable lists add accessible **Move up** and **Move down** row buttons
  disabled at boundaries and adjacent disabled rows, gated while commands,
  navigation, presentations, or device services are active, and restore focus
  to the moved row ID after refresh.
- [Sortable tables](#sortable-tables) (`table/v1`) render `nativeui.Screen.Table`
  with aligned columns inside a horizontal scroll container, sortable column
  headers, local text and signed 64-bit integer sorting, single-row selection,
  destination navigation, and empty states.
- Native editors keep their controls while saves, presentations, and media
  updates complete. Text, IME, and focus stay local. Go owns validation, drafts,
  save outcomes, and departure policy. Background snapshots persist through Go.
  Forms also render native [number fields, secure text fields, bounded sliders,
  and screen progress indicators](#form-and-status-controls).
- Read-only rich text (`rich-text/v1`) renders ordered literal UTF-8 spans with
  optional bold emphasis in a selectable Android `TextView`, without interpreting
  markup or auto-linking text. In-place refreshes preserve the mounted view and
  clamp any active selection, and protected screens clear the view when locked.
- Each tab retains its stack and scroll position. Media navigation checkpoints
  dirty buffers. Back and tab departure use Go's keep/discard policy. Android 13+
  Back callbacks call the same guard. Restarts reopen the current saved-state
  route when Android supplies it; durable drafts remain independent of that route.
- An action can [replace a completed form](mobile-runtime.md#leaving-a-completed-form).
  Editing after submission keeps the form open, even if the edit arrives
  during the write or its completion. This includes typing in a secure field.
  Clearing a submitted secret does not count as an edit. Draft checkpoints
  can finish while the destination loads and never include secure values.
  Leaving the foreground cancels the pending navigation, even if the app
  resumes before the screen arrives. If a confirmed save leads to a push,
  sheet or replacement that fails or is interrupted, Android blocks the
  same submission until the form changes. This also applies when a service
  confirms the save. Back and tabs still work.
- Alerts, menus, confirmations, dialogs, and task sheets use native dialogs.
  Sheets are bottom-aligned tasks. Selection bounds and continuations are
  validated in Go. A rejected result stays open for correction. Responses settle
  once, followed by read-only completion. Uncertain writes are not replayed.
  Privacy lock dismisses the protected frame's dialog even when it forbids
  user dismissal. Locking is not a choice and does not send `respond`.
- Files use Android's Storage Access Framework. Only the selected URI is read.
  Small documents stay within 1 MiB. [Streamed files](files-services.md#stream-a-file)
  use bounded binary chunks with a separate application-set import limit, and
  [multi-file import](files-services.md#import-multiple-files) advertises
  `multi-import` under `files/v1` when `ACTION_OPEN_DOCUMENT` resolves to stream
  multiple selected files sequentially in picker order with per-file and
  combined byte limits.
  [Persistent document bookmarks](#document-bookmarks) (`files/v1` `bookmarks`)
  retain read-only persistable URI grants behind opaque IDs so a document can be
  reopened after an app restart with explicit revocation and expiry reporting.
  Exports write to the destination the user chooses. The adapter requires no
  broad storage permission and keeps provider URIs inside the Android host.
- The photo library owns its Java acquisition adapter. Library selection uses a
  system chooser. Camera capture uses the system camera and a temporary private
  content URI. A worker bounds source bytes, samples decoding, applies orientation,
  and reencodes a JPEG without source metadata. Camera access can be disabled with
  `--camera-usage ''`. On Android 10+ (API 29+), the native renderer also
  advertises `save` under `photos/v1` for [explicit scoped photo-library
  writes](#saving-to-the-photo-library) without broad storage permissions, adds
  `library` under `photos/v1` when the compiled photo extension is installed, and
  advertises `pick-media` under `photos/v1` when the stream bridge is wired for
  [bounded multi-select photo and video picking](#picking-multiple-photos-and-videos).
- [Document scanning](#document-scanning) is opt-in via `--android-document-scan`
  (requires enabled camera access). It captures up to 8 pages through the
  installed camera app and streams one bounded PDF back to Go through the
  stream bridge.
- [Background audio and media controls](#background-audio-and-media-controls)
  (`media-controls/v1`) are opt-in via `--android-background-audio`. Go screens
  publish bounded Now Playing metadata and playback state, receive remote
  lock-screen/notification/headset commands through `AppEvents`, and clear the
  session explicitly. Existing `audio/v1` voice-note recording and foreground
  playback stay unchanged.
- The [barcode scanner](scanner.md) (`scanner/v1`) is the opt-in
  `extension/barcode` adapter. It reads one code offline from a system camera
  photo or a selected image.
- [Maps](maps.md) (`gofastr.maps/v1`) use online HTTPS raster tiles when
  built with `--android-map-config`. The same Go component supports regions,
  selectable pins and local detail routes on iOS and Android. Use `--location`
  alongside the map configuration to allow its foreground position indicator.
- The media library owns its compiled factory. Keyed images and attachment cards
  update without replacing editors. Local audio has play/pause/seek controls and
  releases playback on backgrounding, navigation, or component removal.
- [Foreground video playback](video.md) (`video/v1`) advertises `play-local`,
  `play-stream`, and `seek` with Android `MediaPlayer`, `SurfaceView`, and
  `SeekBar` controls, plus opt-in `picture-in-picture` when built with
  `--picture-in-picture` on Android API 26+ devices with
  `PackageManager.FEATURE_PICTURE_IN_PICTURE`. The player validates app-private
  local paths and HTTPS streams, supplies TalkBack descriptions, clamps PiP
  aspect ratios cleanly, preserves playback across `onPause` only while in PiP,
  and releases audio focus when playback pauses or the screen stops or goes
  into the background.
- [PDF previews and printing](#pdf-previews-and-printing) advertise
  `pdf-preview/v1` for explicitly activated, bounded single-page PDF previews
  backed by `PdfRenderer`, and `print/v1` (`pdf`) when `PrintManager` is
  available for explicit foreground PDF printing. No build flag or storage
  permission is required.
- [Device and battery information](deviceinfo.md) exposes model, manufacturer, OS/API,
  locale, app version, battery percentage, charging source/state and power-save
  mode through `deviceinfo/v1`. `deviceinfo.ObserveBattery` also reports battery
  changes while the activity is visible and Go has a subscriber. Reads and
  subscriptions need no permission or build flag.
- [Locale and time zone](deviceinfo.md#observe-locale-and-time-zone-changes-on-android)
  uses the activity's resource language and Android's current time zone.
  Discover `deviceinfo.ReadLocale` and `deviceinfo.ObserveLocale` under
  `deviceinfo/v1`. The time zone receiver runs while the activity is visible
  and Go has a subscriber. Neither operation requires location access or a
  permission.
- [Thermal status](deviceinfo.md#thermal-status-on-android) adds a `deviceinfo/v1`
  snapshot and foreground subscriptions on API 29 and later. Apps discover
  the two operations separately. No permission or build flag is required.
- [Network status](network-status.md) offers snapshots and advertises
  `network.Observe` under `network/v1` with `--network-status`. Changes arrive
  over `lifecycle/v1` while the activity is visible and Go has an active
  subscription.
- **Local network access** is opt-in on native Android with `--android-local-network`.
  For targets at API 37 or later this declares `android.permission.ACCESS_LOCAL_NETWORK`.
  Check `contract.OperationSupport(nativeui.CapabilityNetwork, network.RequestLocalAccess)`
  and request access from a foreground screen action before opening a LAN socket.
  Return `nativeui.ServiceRequest{ID: "lan", Network: &network.Request{Operation: network.RequestLocalAccess}}`
  through the action's service result. On completion check
  `result.Network.LocalAccessGranted`. Handle `nativeui.EffectDenied` without retrying
  or opening a socket. Older OS versions or targets complete without prompting.
  Network status and observation still require `--network-status`.
  The [Nearby extension](nearby-peers.md) handles this permission automatically.
  To exercise denial and approval in the device features example, select
  `android-local-network` in the Mobile acceptance workflow on an API 37 image.
- [Keep-awake](#keep-awake) lets an explicit screen action prevent the display
  from timing out while that screen is in the foreground.
- [Bluetooth LE discovery and GATT](#bluetooth-le-discovery) uses `--bluetooth-le`
  for foreground discovery and bounded GATT sessions (`connect`, `disconnect`,
  `read`, `write`, `read-notifications`) on Android 12+.
- [NFC NDEF tag reading and writing](#nfc-ndef-tag-reading-and-writing) uses
  `--android-nfc` for foreground NDEF tag reads and writes (`nfc/v1`,
  `read-ndef`, `write-ndef`).
- [Foreground motion sensors](motion.md) advertise accelerometer, gyroscope,
  compass, and barometer availability independently under `motion/v1` without a
  build flag or permission. Build native Android with `--android-steps` to opt
  into foreground step-counter observation (`steps` under `motion/v1`,
  `AppEvents.SubscribeSteps`), which adds `ACTIVITY_RECOGNITION` and optional
  `android.hardware.sensor.stepcounter` feature metadata only when opted in and
  checks/requests `ACTIVITY_RECOGNITION` on API 29+ only when subscribed in the
  foreground. A resumed, focused activity observes each sensor only while Go has
  an active subscription for it.
- [Status-bar icons](#status-bar-appearance) can follow the app theme or use
  light or dark colors for the current foreground screen.
- [Store review requests](store-review.md) (`store-review/v1`) hand off the
  running app's own store listing to an installed app store after an explicit,
  non-committing foreground screen action. No build flag or Play Core library
  is required.
- [App window brightness](#app-window-brightness) is a temporary override for
  the focused activity window. It needs no build flag or permission.
- [Clipboard reads and writes](#clipboard) and rich sharing require an admitted
  Go action. Sharing uses private, randomly named `TransferProvider` content
  URIs with temporary read grants; inline document shares stay within 1 MiB,
  while [streamed outgoing file shares](design/device-services.md#streamed-file-sharing-on-windows)
  (`sharing/v1` `stream-files`, advertised when `streambind` and
  `TransferProvider` are available) stream up to four imported `*files.Handle`
  snapshots (up to 64 MiB combined) off the main thread in 32 KiB chunks into
  per-index read-only staging directories with immediate cleanup on failure,
  cancellation, pause during staging, privacy lock, or source-handle revocation,
  and 15-minute bounded cache retention after chooser handoff. Selecting a
  target in the system chooser settles `completed` via the chooser
  `IntentSender` callback, while dismissing without choosing settles
  `cancelled`; Android does not confirm recipient delivery. Inline transfer
  storage is capped and old transfers expire after 24 hours. Closing the share
  sheet does not prove recipient delivery.
- Calendar `edit` requests open the installed calendar editor without calendar
  permission and report closure with the save outcome unknown. Build with
  `--calendar` for authorization status, bounded event reads, writable calendar
  discovery and confirmed provider inserts, updates and deletes. See
  [calendar events](calendar-events.md) for permissions, bounds and acceptance.
- [Contact selection](contacts-services.md#android) (`contacts/v1`) keeps
  permission-free single-contact `ACTION_PICK` (and Android 17+ session picker)
  intact by default with zero `READ_CONTACTS` permission. Build native Android
  with `--contacts` to opt into `READ_CONTACTS` for multi-field single-contact
  selection (`phone`, `email`, `postal`, `organization`) and bounded in-app
  multi-contact selection (up to 50 contacts) on pre-Android 17 devices.
- Recording requires `--microphone-usage`, then Android permission at the user's
  explicit action. AAC/M4A recording is foreground-only, bounded by the request
  and the framework's 60 second / 1 MiB ceiling. Notes requests 512 KiB. Cancelled
  or backgrounded recordings do not become attachments.
- [Audio route, interruption observation, and route selection](#audio-route-and-interruption-observation)
  reports the selected media route on Android 13+, audio focus changes on
  Android 7.0+, and foreground system output switcher handoff (`select-route`) on
  Android 14+. Observation subscriptions run through `nativeui.AppEvents` while
  the activity is resumed; route selection runs as an explicit foreground action.
- [Speech services](#speech) speak text and transcribe one utterance using
  installed Android providers. Recognition uses the same microphone opt-in
  as recording and returns text, not audio.
- [Local reminders](#local-reminders) use the app's notification channel and
  inexact alarms. Android supports one-shot, opt-in repeating schedules, up to
  three notification action buttons including inline replies, custom badge
  counts, and bounded PNG or JPEG rich image attachments.
- Foreground location uses the shared `device/location` contract and
  `location/v1` (see [location](location.md)). Enable it with `--location` on
  the native Android renderer; `--location-usage` is optional and unused for
  foreground-only Android builds. Default `--location` builds add only
  `ACCESS_COARSE_LOCATION` and `ACCESS_FINE_LOCATION`, never background
  location or Play Services. Opt-in background location updates use
  `--android-background-location` (see [Background location](#background-location)).
- [App settings](#app-settings) opens this app's system details page from an
  explicit Go action and reports the launch handoff.
- Live reads run separately from commands. They watch only the authorized query
  while the collection is visible. Retired reads can reopen once without replaying
  a write. Editors are never replaced by live-read replies.

The renderer is under `render/android/`. The activity template only supplies Go
bindings, configuration, and the compiled factory catalog. Accessibility IDs use
the same `native.field.*`, `native.action.*`, `native.row.*`, and `native.tab.*`
names as the UIKit renderer. Normal font scaling and light/dark configuration
apply to the controls.

The Android appearance library gives lists, documents, file cards, toolbar
actions, and tabs a shared light/dark palette, typography, spacing, and icons.
External links reuse a matching retained screen instead of opening another
editor for the same note. See [Notes device features](../examples/notes/docs/device-features.md)
for reviewed imports, selected-note widgets, and protected text notes.

Android native is a negotiated `android` renderer. A required extension without
an Android adapter fails packaging. Optional manifest `android` metadata supplies
`factory` and package-relative Java or Kotlin `sources`. Library code lives in its
own package, names its factory with a qualified class, and uses only
`dev.gofastr.nativeui.ExtensionHost` (adapter API 2; see
[the extension API reference](extension-api.md)). The media and photo packages
own their adapters. `extension init` creates Android scaffolds alongside Swift
and WebView assets (`--android-lang kotlin` for Kotlin), and
`extension check --android` compiles a library's Java and Kotlin against the SDK
and renderer. Kotlin needs no Gradle: the build runs `kotlinc`, then `javac`,
then dexes the pinned `kotlin-stdlib` with the app.

A library can also declare `bind`, Go packages gomobile binds beside the app so
the library's Java can call its Go, plus `permissions` and `services` that are
merged into the generated manifest. Service classes may be qualified. Services may set `foregroundServiceType`
to `camera`, `location`, `microphone`, `dataSync`, `mediaPlayback` or
`connectedDevice`, joined with `|`. A library may ship only an Android adapter.
The [capture library](capture.md) uses all of these for background video
capture, location and camera direction, with live WHIP streaming.

- Remote push is opt-in Firebase Cloud Messaging with a private message inbox;
  see [push notifications](push.md) for licensing, flags and validation.
- In-app purchases (non-consumables, consumables, and auto-renewable
  subscriptions) are opt-in via
  [Google Play Billing](iap.md#android-google-play-billing) (`iap/v1` with
  `products`, `purchase`, `entitlements`, `updates`, `subscriptionStatus`, and
  `finish`). Default APKs omit the Billing Library and its permission.
- Local plane detection and anchor placement are opt-in via
  [Google ARCore](android-ar.md). Default APKs do not bundle the ARCore SDK.

## Geofences

Build with `--renderer native --location --location-usage "<purpose>"
--android-geofences` to enable bounded circular geofences under `location/v1`
(`register-geofence`, `remove-geofence`, `list-geofences`, and
`observe-geofences`). Builds without `--android-geofences` omit
`GeofenceReceiver` (default builds without `--location` also omit location
permissions). Opt-in builds use Android's `LocationManager.addProximityAlert`
and `removeProximityAlert` with a non-exported `GeofenceReceiver`, declare only
`ACCESS_FINE_LOCATION` and `ACCESS_COARSE_LOCATION` (never
`ACCESS_BACKGROUND_LOCATION`), and add no Play Services dependency.

Because `ACCESS_BACKGROUND_LOCATION` is never declared, on Android 10 and later
proximity alerts should not be expected to fire while the app is in the
background or closed. `GeofenceReceiver` re-arms stored regions on
`BOOT_COMPLETED` and `MY_PACKAGE_REPLACED` when fine location permission is
still held, and buffers up to 64 delivered transitions in private storage.
Transitions expire after 24 hours. Cleanup runs on activity startup, resume
and hourly while resumed, even without a subscriber. Android may defer disk
cleanup while the app is suspended or stopped. Removing a region deletes its
queued transitions. Disabling `--android-geofences` or `--location` in a later
build clears stored regions and transitions and disarms the alerts on startup.

Check `Contract.OperationSupport` before showing geofence actions, require
fine location permission (`location.Authorize`) before registering regions,
and subscribe to entry/exit transitions via
`nativeui.AppEvents.SubscribeGeofences`. See
[Geofences](location.md#geofences).

## Background location

Build with `--renderer native --location --location-usage "<purpose>"
--android-background-location` to enable opt-in background location updates
under `location/v1` (`authorize-background`, `start-background`,
`stop-background`, and `observe-background`). Default builds and
foreground-only `--location` builds omit `ACCESS_BACKGROUND_LOCATION`,
`FOREGROUND_SERVICE`, `FOREGROUND_SERVICE_LOCATION`, and
`BackgroundLocationService`.

Opt-in builds use Android's standard `LocationManager` and a non-exported
`BackgroundLocationService` (`android:foregroundServiceType="location"`) with
zero Play Services dependencies. On API 29+, `authorize-background` requests
foreground location first and `ACCESS_BACKGROUND_LOCATION` in a separate step
(never combined in one `requestPermissions` call on Android 11+). Starting
background updates requires `always` permission and enabled location services,
shows an ongoing notification on a low-importance channel (API 26+), and
buffers up to 64 validated fixes in memory for FIFO drain through
`nativeui.AppEvents.SubscribeBackgroundLocation()`. Only one foreground service
may run or be pending at a time per activity: if a build enables both
`--android-background-location` and `--android-background-audio`, starting
`BackgroundLocationService` while `MediaPlaybackService` is active or pending
(or starting `MediaPlaybackService` while `BackgroundLocationService` is active
or pending) settles as `failed` without launching a second foreground service;
stop the active service first. See
[Background location](location.md#background-location-android-opt-in).

## Sortable tables

Native Android advertises `nativeui.CapabilityTable` (`table/v1`) and renders
`nativeui.Screen.Table` using standard Android views (`HorizontalScrollView`
wrapping a `TableLayout`, compatible with API 24 and later without extra
dependencies). Wide tables scroll horizontally while keeping column headers and
row cells aligned across columns; the screen's `ScrollView` handles vertical
scrolling.

Sortable columns (`TableSortText` and `TableSortInteger`) render header buttons
with `↑` and `↓` direction indicators and TalkBack content descriptions
(`"Sort by <Column>"`, `"Sort by <Column>, ascending"`, and
`"Sort by <Column>, descending"`). Sorting runs locally on the mounted table
using case-sensitive UTF-8/code-point text order, signed 64-bit base-10 integer
order, and stable source-order tie-breaking in both directions. Non-sortable
columns render as plain headings.

When `Table.Selection` is declared, each row includes a single-selection toggle
bound to `Selection.Key` as a JSON array of zero or one stable row IDs for
declared screen actions. Tapping an enabled row with a `Destination` selects
that row and navigates to its route; tapping an enabled row without a
destination toggles selection. Disabled rows remain visible, announce as
unavailable, and cannot be selected or opened. Empty tables display the column
headers with `Table.Empty` (or `"No rows."` when omitted). Same-route refreshes
retain the active sort order while that column stays sortable, keep the
selected row ID while that row remains enabled (pruning removed or disabled
selections), and preserve horizontal scroll position. When the table owns
keyboard focus, it uses the focused control's stable tag to restore focus after
the refresh. A route change resets horizontal scroll and discards the previous
focus target. The refresh sends the current screen values to Go with the table's
selection key omitted. Table taps are ignored while commands, navigation, or
modal presentations are active.

In the Component Gallery, open **Controls → Sortable table** to sort **Item**
or **Count**, select or open a stock row, and test **Refresh counts**.

## Form and status controls

Native Android advertises `number-field/v1`, `secure-text-field/v1`,
`slider/v1`, and `progress/v1` at connection time and omits any capability an
older Go runtime rejects during handshake downgrade. Controls live in
`render/android/FormControls.java` using standard Android SDK views (API 24+,
no external libraries):

- **Numeric fields (`number-field/v1`)**: single-line `EditText` using
  `TYPE_CLASS_NUMBER` with `TYPE_NUMBER_FLAG_SIGNED` and
  `TYPE_NUMBER_FLAG_DECIMAL` derived from `field.number` bounds (and optional
  integer `decimals` or `step` metadata). Disabled and read-only states refuse
  edits, validation errors appear inline and on the field, and exact user text
  propagates to Go for validation and draft recovery.
- **Secure text fields (`secure-text-field/v1`)**: single-line masked
  `EditText` (`TYPE_CLASS_TEXT | TYPE_TEXT_VARIATION_PASSWORD |
  TYPE_TEXT_FLAG_NO_SUGGESTIONS`), with view state saving disabled, autofill
  disabled, and personalized IME learning disabled on API 26+. An adjacent
  Show/Hide toggle exposes `"Show <label>"` and `"Hide <label>"` as accessible
  labels. Accessibility nodes and text-change events keep the password masked
  in both modes. The display re-masks when the screen suspends or the activity
  pauses. Entered values stay in volatile memory and are omitted from drafts,
  checkpoints, continuations, and accessibility labels. The field clears when
  Go accepts the explicit action or the screen closes.
- **Sliders (`slider/v1`)**: `SeekBar` mapped onto zero-based step increments
  for API 24 compatibility (`min`, `max`, `step`), clamping and snapping values
  to valid steps. Each arrow key press moves one step. The control displays the
  current value alongside the label and exposes `"<label>: <value>"` for TalkBack.
  It blocks edits while disabled, busy, or behind a modal.
- **Progress indicators (`progress/v1`)**: horizontal `ProgressBar` rendered
  above screen content for `Screen.Progress`, supporting determinate bounded
  progress (`value / max` and percentage) and updating the accessible description
  across refreshes.

## PDF previews and printing

Native Android advertises `pdf-preview/v1` (`available`) and `print/v1`
(`available` with operation `pdf` when Android's `PrintManager` is available;
otherwise `unavailable`). Older Go runtimes that reject `pdf-preview/v1`,
`print/v1`, `lifecycle/v1`, or the `operations` handshake field downgrade
cleanly during connection setup.

### Bounded PDF attachment previews (`pdf-preview/v1`)

When a screen includes `FilePreview.PDF`, the native media view renders a
**Preview PDF** button rather than decoding or opening the PDF automatically.
Tapping **Preview PDF** activates the viewer. Each activity has one preview
worker that uses Android's `android.graphics.pdf.PdfRenderer`. Opening a
second preview immediately closes the first viewer. The second render starts
after the worker finishes the previous render and releases its native
resources.

- Bounds match the shared Go policy: up to 1 MiB source bytes, `%PDF-` header
  and matching `application/pdf` attachment metadata, encrypted `/Encrypt`
  documents refused, up to 1,000 pages, source page dimensions up to 16,384
  points per edge, rasterized `ARGB_8888` page bitmaps capped at 2,048 pixels
  per edge on a white background. Each page has a 10-second UI deadline,
  including time waiting for the worker. Native rendering can continue past
  the deadline.
- **Previous page**, **Next page**, and **Close preview** controls step one
  page at a time with polite live-region status updates (`Page X of Y`) and
  TalkBack content descriptions.
- Closing the preview, navigating away, detaching the view, pausing or stopping
  the activity, locking a protected screen, or disposing the frame discards
  queued work and recycles the displayed bitmap. An in-flight render closes
  its `PdfRenderer` and descriptor and deletes its cache file when it returns.

### System PDF printing (`print/v1`, operation `pdf`)

Check `contract.OperationSupport(nativeui.CapabilityPrint, nativeui.PrintPDFOperation)`
for `nativeui.SupportAvailable` before offering a print action. Printing
requires an explicit, non-committing foreground screen action (continuations
and file drops are rejected, and Go strips raw PDF bytes from session action
records on admission).

- `PdfPrint` validates the leaf filename, `application/pdf` media type, `%PDF-`
  header, absence of `/Encrypt`, 1 MiB byte ceiling, and 1–64 page count
  (matching the shared Go `PrintPageLimit`) via `PdfRenderer` with a 10-second
  staging timeout before opening `PrintManager`.
- A worker streams each spooler write from an app-private cache file in 16 KiB
  chunks. It closes the destination before reporting the write result. The
  spooler can retry layout and writing on the same adapter. When the adapter
  finishes, the service settles once using the job state and latest pass.
- Back, protected-screen lock, owner loss, staging pause, and activity disposal
  retire the task. The cache file is released after its last reader finishes.
  Activity startup removes abandoned PDF cache files and preserves files
  owned by another activity or worker. Logs and errors omit PDF bytes and paths.

Go tests and CI-runnable JDK fixtures exercise capability negotiation, legacy
hello downgrade, shared policy constant alignment, explicit activation,
validation and bounds, timed-out renders that outlive the viewer, overlapping
activities, spooler retries, and blocked or failing destinations.
`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings` verifies compilation
against the Android SDK and generated Go bindings when the SDK is installed.
Android emulator runs, physical-device `PdfRenderer`, system print spooler UI,
and TalkBack checks are **NOT RUN**.

## Document scanning

Build with `--renderer native --android-document-scan` and camera access
enabled (the default unless `--camera-usage ''` is passed). Check
`contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileDocumentScanOperation)`
for `nativeui.SupportAvailable` before offering a scan action. Native Android
advertises `scan-document` alongside `stream` under `files/v1` when the build
opts in, file streaming is active, camera access is enabled, and an installed
camera app resolves `ACTION_IMAGE_CAPTURE`. Discovery does not request
`CAMERA` permission or open the camera.

Return a `nativeui.FileRequest` with `DocumentScan` from an explicit action
that preserves the screen and editor, and register its ID in `Route.Files`:

```go
return nativeui.Result{Files: &nativeui.FileRequest{
    ID: "scan",
    DocumentScan: &files.DocumentScan{MaxPages: 4, MaxBytes: files.MaxScanBytes},
}}, nil
```

`MaxPages` must be 1 through `files.MaxScanPages` (8). `MaxBytes` must be 1
through `files.MaxScanBytes` (16 MiB). Each page capture uses a private
randomly named `TransferProvider` URI with temporary URI grants that are
revoked and deleted immediately after decoding. When another compiled feature
declares `android.permission.CAMERA` in the manifest, the renderer requests it
at runtime before launching the camera; otherwise `ACTION_IMAGE_CAPTURE`
delegates capture to the system camera app without adding an unsolicited
`CAMERA` permission.

After each capture, a worker verifies the image is a bounded JPEG (up to
16 MiB and 100 megapixels), downsamples to at most 1,280 pixels on the long
edge, applies EXIF orientation, and drops source metadata. A native dialog lets
the user choose **Add page** (until `MaxPages` is reached), **Use PDF**, or
**Cancel scan**. Choosing **Use PDF** writes each page onto a white canvas with
`android.graphics.pdf.PdfDocument` (scaled to 792 points on the long edge) and
streams `scan.pdf` (`application/pdf`) back through `StreamFiles.Bridge`. Go
verifies the canonical metadata, byte limit, and `%PDF-` header before invoking
the continuation with `FileResult.Handle`.

Pausing during page reading, page selection, or PDF writing, pressing Back,
losing screen ownership, or locking a protected screen cancels the scan,
dismisses any dialog, recycles bitmaps, removes temporary captures, and
releases the stream transfer.

In native Android Gallery built with `--android-document-scan`, open
**Device → Scan document** and choose **Scan first page**. Capture one or more
pages, choose **Use PDF**, and verify the reported byte count. Emulator
runtime, physical camera capture, and TalkBack checks are **NOT RUN**.

## Background audio and media controls

Build with `--renderer native --android-background-audio` to opt into
`media-controls/v1`. Without this flag, the generated manifest declares neither
`FOREGROUND_SERVICE_MEDIA_PLAYBACK` nor `MediaPlaybackService`, and the
renderer reports `media-controls/v1` as `unavailable`. When enabled, the
manifest declares `FOREGROUND_SERVICE` (deduplicated if another compiled
extension already declares it), `FOREGROUND_SERVICE_MEDIA_PLAYBACK`, and a
non-exported `dev.gofastr.nativeui.MediaPlaybackService` with
`android:foregroundServiceType="mediaPlayback"`.

Check `contract.OperationSupport(nativeui.CapabilityMediaControls, op)` for
`nativeui.SupportAvailable` with `string(mediacontrols.Publish)`,
`string(mediacontrols.Clear)`, and `mediacontrols.ObserveControls`. Discovery
never instantiates a `MediaSession`, starts a foreground service, or requests a
permission.

Return a `nativeui.ServiceRequest` with `MediaControls` from an explicit
non-committing screen action that preserves the screen and editor:

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "media",
    MediaControls: &mediacontrols.Request{
        Operation:       mediacontrols.Publish,
        Title:           "Chapter 1",
        Artist:          "Narrator",
        State:           mediacontrols.StatePlaying,
        PositionMillis:  0,
        DurationMillis:  180000,
        PlaybackRate:    1.0,
        AllowedActions:  []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionStop, mediacontrols.ActionSeek},
        BackgroundAudio: true,
    },
}}, nil
```

Subscribe to remote lock-screen, notification, and headset transport commands
through `AppEvents.SubscribeMediaControls()`. Keep the non-nil
`ServiceResult.MediaControls` handle from the completed background publish
with the player. After Pause changes playback, call `handle.Update(ctx, request)`
with the new position, `StatePaused`, `BackgroundAudio: true`, and the actions
that now apply. After Stop, pass a `mediacontrols.Clear` request. The same
handle accepts updates after playback ends or an interruption changes its state.
`Update` waits for the Android outcome and works while the activity is hidden.
Android can refuse to promote the playback service, including on a hidden
resume. A refusal returns `failed` with a fixed message. A handle for a
cleared, replaced, or disposed session cannot start a new publication.

The Android adapter uses the
standard SDK `android.media.session.MediaSession` and `Notification.MediaStyle`
(API 24+ / API 34+, zero external dependencies), exposes only actions declared
in `AllowedActions`, rejects negative seek positions, clamps seeks to positive
durations, and delivers control events only while Go holds an active
subscription.

Sessions published with `BackgroundAudio: true` in `playing` or `buffering`
state keep their `MediaSession`, foreground `mediaPlayback` service, and remote
control relay alive across `onPause()` and `onStop()`. Publishing `paused` keeps
the session and moves an existing media notification out of the foreground.
Foreground-only sessions release on pause. A clear, a stopped publication,
or activity disposal releases the session, stops its service, and removes
its notification.

The application or its player owns audio playback and audio focus. Request
focus before starting or resuming the player, react to focus loss and other
interruptions, and release focus when playback ends. Publish the resulting
state through the same handle. The adapter publishes state and forwards
transport commands. See [Manage audio focus](https://developer.android.com/media/optimize/audio-focus).

Android emulator runs, physical-device lock-screen and Bluetooth headset media
controls, background audio persistence on hardware, and TalkBack checks are
**NOT RUN**.

## App settings

Offer an **Open app settings** action when `nativeui.RendererContract(ctx)`
reports `SupportAvailable` for `OperationSupport(nativeui.CapabilityAppSettings,
settings.OpenApp)`. The renderer queries Android for a system handler for this
app's package during connection setup. Discovery has no prompt or launch, and
the operation requires no build flag or runtime permission.

Register `app-settings` in the route's `Services` map and return this request
from the action handler. The request type comes from `device/settings`.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "app-settings",
    AppSettings: &settings.Request{Operation: settings.OpenApp},
}}, nil
```

`EffectCompleted` with `ServiceResult.AppSettings.HandedOff` confirms Android
accepted the launch. The continuation can run before the user returns. When the
user returns, read the relevant permission again. For example, send
`notifications.Request{Operation: notifications.Status, Identifier: reminderID}`
in a separate service action and read `ServiceResult.Permission`. Android reports
`authorized` or `denied` for app notifications without prompting. The Settings
handoff uses Android's [app details action](https://developer.android.com/reference/android/provider/Settings#ACTION_APPLICATION_DETAILS_SETTINGS).

## App orientation

Native Android advertises `portrait`, `landscape` and `reset` under
`nativeui.CapabilityScreenOrientation` (`screen-orientation/v1`). Use
`Contract.OperationSupport` to show only the actions the host supports.
Discovery needs no permission and does not read or set an orientation.

Return a `ServiceRequest.Orientation` from an explicit, non-committing
screen action. Register the request ID in the route's `Services` map.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "orientation",
    Orientation: &orientation.Request{Operation: orientation.Landscape},
}}, nil
```

The request type is in `device/orientation`. The continuation can announce
the outcome. The action and continuation preserve editor data and do not
open another task.

The renderer uses Android's activity orientation API, available since API 1.
It captures the activity's requested orientation before the first override.
`Reset` restores that value, which can be a manifest preference or the Android
default. The renderer also restores it when the screen loses ownership, the
activity pauses, or another activity becomes top-resumed on Android 10 and
later. A delayed reply from the previous owner cannot change orientation.
The generated activity handles rotation and size changes in place so mounted
editor controls keep their text, focus, and selection. See
[Android's activity API](https://developer.android.com/reference/android/app/Activity#setRequestedOrientation(int))
and [configuration change guidance](https://developer.android.com/topic/architecture/views/resources/runtime-changes-views).

`completed` means the renderer accepted the app preference request.
Android decides how to display the activity. It may ignore the request in
multi-window mode, on manufacturer-configured devices, or on managed virtual
displays. Android 16 and later can ignore fixed orientation requests on
displays with a smallest width of at least 600 dp for apps targeting API 36
or later. The request leaves the device's rotation setting alone. See
[Android 16 behavior changes](https://developer.android.com/about/versions/16/behavior-changes-16#adaptive-layouts)
and [multi-window support](https://developer.android.com/develop/ui/views/layout/support-multi-window-mode).

## Keep-awake

Check `contract.OperationSupport(nativeui.CapabilityKeepAwake, keepawake.Set)`
for `nativeui.SupportAvailable`. Native Android advertises the `set` operation
under `keep-awake/v1` at connection time. Discovery leaves the Android window
unchanged.

Return a service request from an explicit action and register its ID in the
route's `Services` map. Import `device/keepawake` for the request type.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "display",
    KeepAwake: &keepawake.Request{Enabled: true},
}}, nil
```

Use `Enabled: false` to release the request. A completed result reports that
the renderer accepted the setting for the current screen. If the service
reaches Android after its screen has lost foreground ownership, it returns
`cancelled`.

The renderer uses Android's `FLAG_KEEP_SCREEN_ON` on the activity or route
dialog window. In-place content refreshes retain the request. Leaving the
screen, switching tabs, pausing the activity, or destroying it releases the
request. Returning to the screen requires a fresh action. The operation needs
no build flag or permission.

In the Device features example, open **Device and battery** and choose
**Keep screen awake** or **Allow screen sleep** from the action menu.

## Passkeys

Native Android passkeys are opt-in: build with `--android-passkeys-rp-id` (one
or more comma-separated lowercase registrable domains, native renderer only).
When configured on Android 14 (API 34) and newer with
`android.credentials.CredentialManager` present, the renderer advertises
`passkeys/v1` with `create` and `sign-in`. Without `--android-passkeys-rp-id`
or on older Android versions, `passkeys/v1` is reported as `unavailable` with
no operations. Discovery checks only the build configuration and platform
service and never prompts.

Return a `device/passkeys.Request` from an explicit, non-committing screen
action and verify the returned WebAuthn JSON payload on your relying party.
`Passkeys.java` refuses any `rp.id` / `rpId` that does not match the build-time
configured domain(s) before calling Credential Manager. Each configured domain
must publish `/.well-known/assetlinks.json` authorizing the Android package and
signing certificate. No external Maven dependency is required. See
[passkeys](passkeys.md).

## App window brightness

Native Android advertises `nativeui.CapabilityWindowBrightness`
(`window-brightness/v1`) with the `set` and `reset` operations. Use
`Contract.OperationSupport` to check each operation. Discovery leaves the
window untouched. Only a Go-admitted service can start an override.

Return a `nativeui.ServiceRequest` from an explicit screen action and register
its ID in the route's `Services` map. For example, using `device/brightness`:

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "brightness",
    Brightness: &brightness.Request{Operation: brightness.Set, Percent: new(40)},
}}, nil
```

`Set` takes a whole percent from 0 to 100 inclusive. Use
`&brightness.Request{Operation: brightness.Reset}` to restore the previous
window value. `Reset` succeeds if the screen has no override. The service
returns a status and a message. `completed` means Android accepted the window
attribute, which can differ from the physical brightness of the panel.

The focused foreground activity window owns the Android attribute. The screen
that set it owns the override until reset, departure, loss of window focus,
backgrounding, or activity destruction. Setting it again on that screen keeps
the original value for reset. Returning to the screen requires a new action.
The service leaves system brightness settings, the screen's controls, and its
draft intact.

In native Android Gallery, open **Device**, then **Window brightness**. Choose
**Set to 40%**, then **Reset**, or switch tabs to release the override.

## Saving to the photo library

Native Android 10 and later (API 29+) advertises `photos.Save` (`save`) under
`nativeui.CapabilityPhotos` (`photos/v1`) without any build flag or manifest
storage permission. When the compiled photo extension (`extension/photos`) is
also installed, Android advertises `photos.PickLibrary` (`library`) alongside
`save`; without the extension, `photos/v1` lists only `["save"]` and Go refuses
photo-library selection up front with `unsupported`. Android 9 and earlier
(API 24–28) omits `save` and returns `unsupported` if invoked. Check
`contract.OperationSupport(nativeui.CapabilityPhotos, photos.Save)` for
`nativeui.SupportAvailable` before offering the action. Discovery does not
query `MediaStore` or prompt for permission.

Return a `nativeui.ServiceRequest` with `SavePhoto` (`device/photos.SaveRequest`)
from an explicit, non-committing screen action and register its ID in the
route's `Services` map; see
[saving to the photo library](photos-services.md#saving-to-the-photo-library).

- The renderer gates execution on the admitted foreground screen action
  (`admittedAction && foreground`) and rejects unadmitted or backgrounded
  requests with `cancelled`.
- Image bytes (bounded JPEG or PNG, at most 1 MiB and 2048 pixels per edge)
  are validated for filename, media type, file signature, bounds, and full
  bitmap decode off the main UI thread.
- Writes insert a pending row into `MediaStore.Images.Media.EXTERNAL_CONTENT_URI`
  under `Environment.DIRECTORY_PICTURES` with `IS_PENDING = 1`, stream the
  bytes through `ContentResolver.openOutputStream(uri)`, and publish the row
  atomically by clearing `IS_PENDING = 0`. Any write, publish, permission,
  cancellation, or activity-destroy interruption deletes the pending row via
  `ContentResolver.delete(uri, null, null)` so partial or corrupt entries are
  not left in the user's gallery.
- Settlement posts back to the main thread with `SaveResult{Saved: true}` on
  success and never returns a gallery URI or filesystem path.

## Picking multiple photos and videos

When the stream bridge (`streambind`) is wired and a system media picker
resolves, native Android (API 24+) advertises `photos.PickMedia` (`pick-media`)
under `nativeui.CapabilityPhotos` (`photos/v1`) without requiring broad storage
permissions. Check both
`contract.OperationSupport(nativeui.CapabilityPhotos, photos.PickMedia)` and
`contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation)`
for `nativeui.SupportAvailable` before offering the action. Negotiation refuses
`pick-media` without streamed file support (`files/v1` `stream`), and legacy
`hello` downgrade strips only `pick-media` while preserving `library` and `save`
when connecting to older Go runtimes.

Return a `nativeui.FileRequest` with `MediaPick` (`device/photos.MediaPickRequest`)
from an explicit, non-committing screen action (`!Action.Commit`, `Commit: false`)
and register its ID in the route's `Files` map. Continuations and file drops
cannot initiate `MediaPick`, and non-advertising renderers (including WebView
and desktop renderers) refuse it up front with `unsupported`.

- **Zero storage permissions:** On Android 13+ (API 33+), the adapter launches
  `MediaStore.ACTION_PICK_IMAGES` with `EXTRA_PICK_IMAGES_MAX` clamped to
  `MediaStore.getPickImagesMaxLimit()` and `MaxItems` (omitted for single-item
  requests), filtering `image/*` for photo-only, `video/*` for video-only, or
  leaving the type unset for mixed photo+video selections. On Android 7–12
  (API 24–32) or when `ACTION_PICK_IMAGES` has no handler, it falls back to
  `Intent.ACTION_GET_CONTENT` with `CATEGORY_OPENABLE`,
  `EXTRA_ALLOW_MULTIPLE = true`, and `EXTRA_MIME_TYPES`.
- **Streamed private snapshots:** Selected items (`ClipData` or single-URI
  fallback) are processed off the UI thread in selection order and streamed in
  bounded 32 KiB chunks into `streambind` private snapshots, never base64 over
  JSON and never exposing raw OS paths or gallery `content://` URIs.
- **Magic-byte and limit validation:** Both Android and Go verify container
  magic bytes (`image/jpeg`, `image/png`, `image/webp` for photos; `video/mp4`,
  `video/quicktime`, `video/webm` for videos), kind allowlists, item count
  (`1..10`), per-item (`<= 64 MiB`) and combined (`<= 256 MiB`) byte caps, and
  optional `MaxImageDimension` (`<= 2048`). Any invalid, oversized, disallowed,
  or cancelled item rejects the batch whole and releases all staged scratch
  files immediately.
- **Verification:** Go unit and runtime tests, controlled JVM tests covering
  API 33+ and API 24–32 intents, ordered mixed streaming, magic-byte sniffing,
  whole-batch rollback, lifecycle fencing, legacy `hello` downgrade, and local
  Android SDK 36 compilation pass. Interactive Android Photo Picker / emulator
  UI runs, physical Android hardware, and TalkBack checks are **NOT RUN**.

## Status-bar appearance

Native Android advertises `status-bar/v1` with `light-icons`, `dark-icons`,
and `reset`. Discovery needs no permission or build flag. Use
`contract.OperationSupport(nativeui.CapabilityStatusBar, string(operation))`
to decide which controls to show.

Return a `device/statusbar.Request` from an explicit, non-committing action
and register its service ID in the route's `Services` map.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "status-icons",
    StatusBar: &statusbar.Request{Operation: statusbar.LightIcons},
}}, nil
```

`LightIcons` and `DarkIcons` name the icon color. `Reset` uses the current app
theme. The continuation receives an ordinary `ServiceResult` with a status.
`completed` means the renderer applied the window appearance request. An action
reply whose screen or foreground session has ended settles as `cancelled`
if its screen still has a live continuation.

The override belongs to the current screen in its Activity window. Android
restores the latest app theme when the screen changes, the Activity loses
foreground ownership, or the Activity is destroyed. Reopening a screen or
returning to the app starts with the app theme. The service updates only the
status-bar icon appearance. Native Android uses a masked
`WindowInsetsController` update on API 30 and newer and the decor view's
status-bar icon flag on API 24 through 29.
[Android window appearance API](https://developer.android.com/reference/android/view/WindowInsetsController#setSystemBarsAppearance(int,int)) · [Android decor view flag](https://developer.android.com/reference/android/view/View#SYSTEM_UI_FLAG_LIGHT_STATUS_BAR)

## Bluetooth LE discovery

Build with `--renderer native --bluetooth-le`. Check
`contract.OperationSupport(nativeui.CapabilityBluetoothLE, operation)` before
showing a Bluetooth LE action (`bluetoothle.Scan`, `bluetoothle.Connect`,
`bluetoothle.Disconnect`, `bluetoothle.Read`, `bluetoothle.Write`, or
`bluetoothle.ReadNotifications`). Android advertises `bluetooth-le/v1` and its
supported operations when the build opts in and the device has BLE hardware on
API 31 or later. Capability discovery does not request permission or check
whether the radio is on. GATT requires both peers to recognize
`bluetooth-le-gatt/v1`. A scan-only Go runtime or renderer negotiates
`scan` under `bluetooth-le/v1`.

Return a `nativeui.ServiceRequest` from an explicit non-committing screen action
and register the matching ID in the route's `Services` map:

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "find-heart-rate-monitor",
    BluetoothLE: &bluetoothle.Request{
        Operation:      bluetoothle.Scan,
        ServiceUUIDs:   []string{"0000180d-0000-1000-8000-00805f9b34fb"},
        DurationMillis: 5000,
        MaxResults:     8,
    },
}}, nil
```

Supply 1 to 8 unique full lowercase service UUIDs, a duration from 1 to 15,000
milliseconds, and a limit from 1 to 32 devices. A device qualifies when its
advertisement lists any requested service UUID. The scan ends at the time or
device limit. A `completed` result contains a device list, which can be empty.
Each entry includes an opaque ID (`ble-...`), matching service UUIDs and signal
strength in dBm from the most recent matching observation. IDs are scoped to the
app process and can change when an accessory rotates its advertised address.
Bluetooth MAC addresses are never passed to Go.

After scanning a device, an explicit screen action can open a bounded foreground
GATT session using its opaque `DeviceID`:

- `connect` opens a GATT connection (`TimeoutMillis` up to 15,000 ms, optional
  filter of up to 8 `ServiceUUIDs`) and returns an opaque process-scoped
  `SessionID` (`bles-...`) plus up to 16 discovered services and up to 32
  characteristic UUIDs per service. At most 4 GATT sessions can remain open at
  once.
- `read` and `write` transfer a single characteristic value of at most 512 bytes
  on an active `SessionID` (`WithoutResponse` selects write-without-response).
- `read-notifications` enables notifications or indications on one
  characteristic's CCCD (`00002902-0000-1000-8000-00805f9b34fb`) for at most
  15,000 ms or 32 notifications (each up to 512 bytes with a monotonic
  `TimestampNanos`). The operation waits up to 5 seconds for the disable write
  to complete. If Android cannot confirm the write, the operation fails and
  closes the session.
- `disconnect` explicitly closes an active `SessionID` and releases OS GATT
  resources.

The build declares `BLUETOOTH_SCAN` with `neverForLocation` and
`BLUETOOTH_CONNECT` only when `--bluetooth-le` is enabled. Scan actions can
request `BLUETOOTH_SCAN`; GATT actions can request `BLUETOOTH_CONNECT`. Use this
feature only for accessory discovery and communication. Android can filter some
beacons under `BLUETOOTH_SCAN`. `unsupported` means Bluetooth LE is unavailable
on the build or device. `failed` with a radio message means Bluetooth is off or
unavailable. `denied` means the required Nearby devices permission was denied or
lost. Android cancels BLE action replies when their screen or foreground session
has ended. Back cancels the active operation and closes its GATT session. A
timed-out read or write also closes its session. Connect again before retrying
on a closed session. Backgrounding, loss of the owning screen, and activity
disposal release their GATT sessions. Unsuccessful outcomes carry no device or
characteristic data.
[Android Bluetooth permissions](https://developer.android.com/develop/connectivity/bluetooth/bt-permissions)

## NFC NDEF tag reading and writing

Build with `--renderer native --android-nfc`. Check
`contract.OperationSupport(nativeui.CapabilityNFC, nfc.ReadNDEF)` before showing
a tag-reading action and
`contract.OperationSupport(nativeui.CapabilityNFC, nfc.WriteNDEF)` before
showing a tag-writing action. Android advertises `nfc/v1` with `read-ndef` and
`write-ndef` when the build opts in and the device has NFC hardware
(`FEATURE_NFC` and `NfcAdapter.getDefaultAdapter(activity) != null`), without
prompting or requiring NFC to be switched on in system settings. Older Go
runtimes that reject `write-ndef` receive a selective `hello` downgrade that
strips only `write-ndef` while keeping `read-ndef`.

The opt-in adds `android.permission.NFC` and
`<uses-feature android:name="android.hardware.nfc" android:required="false" />`.
Return a `device/nfc.Request` from an explicit, non-committing screen action.
Android uses foreground `NfcAdapter.enableReaderMode` with
`android.nfc.tech.Ndef` and `android.nfc.tech.NdefFormatable`, rejects read-only
and undersized tags before writing, never makes tags permanently read-only, and
always calls `disableReaderMode` on completion, timeout, cancellation, owner
loss, pause, stop, or activity teardown. Hardware UIDs stay inside Android behind
a process-scoped opaque `tagId`. See [NFC NDEF tag reading and writing](nfc.md)
for request bounds, record encoding/decoding, and outcomes.

## Clipboard

Native Android advertises `read`, `write`, `read-image`, `write-image`,
`read-files` and `write-files` under `clipboard/v1` when the system clipboard
service, `ContentResolver` and private `TransferProvider` authority are
available. Discovery never inspects clipboard contents, and `hello` strips only
the file operations if an older Go runtime rejects them. Use the
[typed clipboard request](design/device-services.md#reading-clipboard-text)
from a user action on the resumed, focused screen. There is no build flag or
runtime permission prompt. Android 10 and later restrict clipboard reads to
the app with input focus or the default keyboard. The renderer requires
screen and window ownership for text reads, image reads/writes and file
reads/writes on every supported Android version. Android may show its system
clipboard access notice.
[Android copy and paste documentation](https://developer.android.com/develop/ui/views/touch-and-input/copy-paste)

Text reads return one directly supplied plain-text value of up to 64 KiB
of UTF-8. The renderer drops formatting from the text and rejects URI and
intent items. It leaves editor text, selection and focus in place.
Write with empty text to clear the clipboard on API 28 and later. API 24–27
replace the current contents with an empty plain-text item.

Image writes (`sharing.ClipboardWriteImage`) validate PNG bytes on a worker
thread (at most 1 MiB, valid PNG chunks and CRC, non-animated, at most 2048
pixels per side, decoded successfully) before staging them in a private
`TransferProvider` cache file and setting a `content://` `ClipData` URI with
`image/png` MIME type and temporary read access. `TransferProvider` serves
staged clipboard PNGs read-only. Each new image write, file write, text write,
clipboard clear or activity teardown revokes and removes previously staged
clipboard files so cache storage stays bounded.

Image reads (`sharing.ClipboardReadImage`) require the same focused screen
ownership and inspect one `content://` image item from the primary clip.
Bounded, valid static PNGs pass through unchanged; bounded static JPEG and
WebP images up to 2048 pixels per side are decoded and re-encoded to a PNG of
at most 1 MiB. Empty clipboards, text-only or non-image items, non-`content://`
URIs and animated images return `unsupported`; unreadable, corrupt or
oversized images return `failed`; lost focus or backgrounding returns
`cancelled`; and OS permission refusals return `denied`. Raw clipboard image
bytes stay out of diagnostic traces, error messages and retained replay state.

File writes (`sharing.ClipboardWriteFiles`) validate 1–4 nonempty documents
(plain UTF-8 filenames without separators, colons or control characters, valid
media types, strict base64, and at most 1 MiB combined) on a worker thread,
stage each document into a private read-only `TransferProvider` directory, and
publish an ordered multi-item `ClipData` carrying the `content://` URIs and
MIME types on the main thread. Any partial staging failure, clipboard error or
focus loss rolls back all candidate files without altering the clipboard; a
successful write revokes and deletes the prior staged batch.

File reads (`sharing.ClipboardReadFiles`) require the same focused screen
ownership and accept 1–4 `content://` URI items. Empty or text-only clipboards
return `unsupported`; non-`content://` schemes (including `file://`), intent
items, mixed clips, empty files, >4 items and streams exceeding 1 MiB combined
(enforced while streaming bytes rather than trusting `OpenableColumns.SIZE`)
return `failed`; lost focus or backgrounding returns `cancelled`; and
`SecurityException` returns `denied`. Display filenames are sanitized with safe
fallbacks and MIME types come from `ContentResolver.getType` with
`application/octet-stream` fallback.

## Local reminders

Native Android advertises `repeating-notifications/v1` and
`notification-actions/v1` alongside `notifications/v1`. Check
`nativeui.CapabilityRepeatingNotifications` before offering a repeating
reminder and `nativeui.CapabilityNotificationActions` before attaching action
buttons. The runtime rejects a repeat or action-button request with
`unsupported` if the renderer did not advertise available support for it. Plain
reminders without `Repeat`, `Actions`, `BadgeCount`, or `Attachment` continue to
require only `notifications/v1`. A Go action can return the following request after
registering its service ID and every destination route. Use a future date and
time on the device.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "reminder-schedule",
    Notification: &notifications.Request{
        Operation:  notifications.Schedule,
        Identifier: "notes:42",
        Title:      "Review your note",
        Route:      "/notes/42",
        Date:       date,
        Time:       clock,
        Repeat:     notifications.RepeatEvery7Days,
        Actions: []notifications.Action{
            {ID: "open", Label: "Open note", Route: "/notes/42"},
            {ID: "snooze", Label: "Snooze", Route: "/notes/42?action=snooze"},
        },
    },
}}, nil
```

`Actions` is optional and only valid on `notifications.Schedule` (`Cancel` and
`Status` reject non-empty actions). A reminder may include at most three
actions (`notifications.MaxActions`), matching Android's visible notification
action button limit; Android displays at most three action buttons on a
notification and may truncate long button labels depending on screen width and
font scale. Each action requires a non-empty unique token `ID` (at most 64
bytes), a non-empty plain-text `Label` (at most 48 UTF-8 bytes without control
characters), and a local `Route` registered on the Go `nativeui.App`.

The notification body and each action have a distinct `PendingIntent` data URI.
Body taps and ordinary actions are immutable. The app dismisses a reminder
only when its delivery token matches the displayed notification. The tap
opens the validated local route through the same guarded navigation path on
cold launch and warm resume.
Persisted reminder records keep their actions across repeating deliveries and
boot or app-update restores. `Cancel` removes the stored record and any displayed
notification.

`RepeatEvery24Hours` and `RepeatEvery7Days` are fixed intervals. Omit
`Repeat` for a one-shot reminder. Android interprets the first
`YYYY-MM-DD` date and `HH:MM` time in the device's current time zone and
rejects past or nonexistent times. After scheduling, the repeat stays anchored
to that first instant. Changing time zone or crossing daylight saving time can
shift the displayed local time of later occurrences.

Android uses [inexact alarms](https://developer.android.com/develop/background-work/services/alarms#set-an-inexact-alarm)
and can delay delivery. A late alarm can post once, then the provider arms the
first future occurrence in the original series. It skips any other missed
occurrences. After Android sends the boot or app-update broadcast, the provider
re-arms future reminders, skips past one-shot reminders, and advances overdue
repeats to their next future occurrence without posting a catch-up notification.
Force-stop can interrupt delivery. If Android removes the alarms, schedule the
reminder again using the same identifier.

Only a schedule can prompt for the existing notification permission. Disabling
notifications suppresses display while already-scheduled repeats keep their
cadence. The provider uses the existing boot permission and requires no
exact-alarm access. Scheduling again with the same app-owned identifier
replaces the series, including when switching between one-shot and repeating.
Cancel removes the pending schedule and its displayed notification. Status
reads stored schedule state and app notification access without requesting
permission. It cannot confirm delivery. A notification tap still opens the
registered Go route through the navigation guard.

### Inline replies and badge counts

Native Android advertises `inline-reply` and `badge-count` as optional operations
under `notifications/v1`. Check each with
`contract.OperationSupport(nativeui.CapabilityNotifications, notifications.InlineReply)`
or `notifications.BadgeCount`. A schedule using an unavailable feature returns
`unsupported`. The Android WebView shell supports neither feature.

For replies, pass an `AppEvents` owner in `nativeui.RuntimeOptions.Events` and
subscribe at app startup, before the renderer connects. A reply button counts
toward the three-action limit and also requires `notification-actions/v1`.

```go
replies, cancel := events.SubscribeNotificationReplies()
// Keep reading replies for the app lifetime. Call cancel when done.
request.Actions = append(request.Actions, notifications.Action{
    ID: "reply", Label: "Reply", Route: "/notes/42",
    Reply: &notifications.ReplyInput{Placeholder: "Write a reply", MaxBytes: 512},
})
count := 3
request.BadgeCount = &count
```

Android 7.0 (API 24) and later can offer a [direct reply](https://developer.android.com/develop/ui/views/notifications/build-notification#reply-action)
text field. The system decides when to show it. Its placeholder follows the
48-byte button label rules. Only a reply action allows Android to fill in text.
It targets an explicit launcher component in the app package and uses
`FLAG_MUTABLE` on API 31 and later. The activity checks the current delivery
token, action ID, route and byte limit against the displayed notification.
Each matching submission dismisses the notification, including blank,
malformed or oversized text and text with control characters. Rejected text
produces no event. Stale or mismatched submissions leave the current
notification untouched. Before queuing a reply, Android records the delivery
token in app-private storage so delayed cancellation or activity recreation
cannot deliver it twice. Opening the app from Recents skips notification input.
A zero or omitted `MaxBytes` selects the 1,024 UTF-8 byte maximum.

A reply launches or resumes the activity and requests the action route through
normal navigation. The event arrives independently of navigation. The runtime
resolves the registered destination before delivering a `notifications.Reply`
with `Identifier`, `ActionID`, `Route` and `Text`. The app must authorize any
write separately. Reply text stays out of routes and saved state. Delivery is
best effort. Startup and each subscriber keep at most the latest 64 replies in
memory. There is no replay after disconnect or retry after uncertain delivery.

`BadgeCount` accepts 0 through 9,999. Leaving it nil uses the system default.
On delivery, zero clears the custom count on that notification. It cannot
clear an app-wide badge or force a launcher dot to disappear. Android 8.0
(API 26) and later supports [channel badges](https://developer.android.com/develop/ui/views/notifications/badges).
User settings and launcher support determine whether a count appears in the
touch-and-hold menu, a dot appears on the icon, or nothing appears. The
number can be ignored. Cancelling the reminder removes its notification.

Controlled JVM fixtures cover warm and cold reply handling. Live Android
reply delivery, cold launches, launcher badge display, physical-device
checks and TalkBack are **NOT RUN**.

### Rich image attachments

Native Android advertises `attachment` (`notifications.RichAttachment`) as an
optional operation under `notifications/v1`, with selective legacy `hello`
downgrade when connecting to an older Go runtime that rejects `attachment`.
Check `contract.OperationSupport(nativeui.CapabilityNotifications, notifications.RichAttachment)`
before attaching an image; hosts without `attachment` support (including UIKit,
WebView, and desktop renderers) return `unsupported`.

```go
request.Attachment = &notifications.Attachment{
    MediaType: "image/png", // or "image/jpeg"
    Data:      imageBytes,  // <= 1 MiB, <= 2048x2048, <= 4M pixels
    AltText:   "Receipt preview",
}
```

`Attachment` is valid only on `notifications.Schedule` (`Cancel` and `Status`
reject it). Go validates the MIME type (`image/png` or `image/jpeg`), byte cap
(`notifications.MaxAttachmentBytes`, 1 MiB), magic header, decoded image
dimensions (at most 2,048 pixels per edge and 4,194,304 pixels total), full
image decode, and optional plain UTF-8 `AltText` (at most 200 bytes, no control
characters). `nativeui` withholds attachment bytes until `complete` admission
and clears them from retained action records afterward.

On Android, `ReminderReceiver` revalidates strict RFC 4648 base64, byte limits,
MIME/header match, `BitmapFactory.Options.inJustDecodeBounds` dimensions, and a
bounded decode before mutating any existing reminder. Valid attachments are
staged atomically via temp-file write and rename inside app-private storage
(`filesDir/gofastr-reminders/`) with canonical directory containment, while
persisted reminder metadata stores only the filename reference and optional alt
text. Failed validation, staging, alarm arming, or preference writes roll back
cleanly and preserve any existing reminder and attachment. Rescheduling with a
new attachment or without one, cancelling, one-shot delivery, and expired
one-shot boot cleanup delete obsolete staged files; repeating reminders retain
their staged image across occurrences and boot or package-replace restores until
cancelled or rescheduled.

On delivery, Android decodes the staged file with bounded `inSampleSize`
downsampling and attaches `Notification.BigPictureStyle` (with
`bigLargeIcon((Bitmap) null)` and API 31+ `setContentDescription` when `AltText`
is provided). If the staged file is missing or cannot be decoded at delivery
time, `ReminderReceiver` falls back to `Notification.BigTextStyle` and delivers
the reminder's title, body, badge count, and actions without crashing.

Go tests, controlled JVM fixtures, and Android SDK compilation cover contract
validation, operation gating, Go-to-Java JSON wire round-trip, atomic staging
and rollback, cleanup and repeat retention, graceful missing/corrupt fallback,
and legacy `hello` downgrade. Live Android notification drawer rendering,
emulator/physical device delivery, and TalkBack checks are **NOT RUN**.

## Speech

Return a `nativeui.ServiceRequest` with a `device/speech.Request` from an
explicit action. Register its ID in the route's `Services` map:

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "dictation",
    Speech: &speech.Request{Operation: speech.Recognize, Language: "en-US"},
}}, nil
```

Use `speech.Speak` with `Text` to speak without microphone access.
`Language` is an optional BCP 47 language tag. Spoken text and final
transcripts must be nonblank and at most 4,000 UTF-8 bytes. A completed
recognition returns the best final result as `ServiceResult.Transcript`.
Synthesis completes after the provider reports playback finished; it returns
no audio or transcript. Neither operation saves anything to app storage.

Native Android can discover recognizers without microphone configuration.
UIKit requires an explicit processing policy for synthesis and dictation.
Screen requirements can use
`CapabilityTextToSpeech` or `CapabilitySpeechRecognition` to require provider
availability. Availability is not a permission grant or a guarantee that a
language is installed. Recognition asks for microphone permission when invoked
and only if built with `--microphone-usage`. Both operations are cancellable and
stop when the app is backgrounded. Recognition ends after one utterance or
times out within 30 seconds of listening. Providers may use their own online
services. See [processing policy](speech.md#processing-policy) for no-prompt
status, required local recognition on API 31+, and installed voice selection.

```sh
GOWORK=off go run ./cmd/gofastr-native run --platform android-emu --renderer native \
  --pkg ./examples/speech/speechnative --device Pixel_5_API_34 \
  --microphone-usage 'Transcribe speech when the user taps Dictate.' \
  --out dist/mobile/speech
python scripts/android_speech_smoke.py --serial emulator-5554
```

## In-app browsing

Return a `nativeui.ServiceRequest` with `Browser: &browser.Request{URL: url}`
from an explicit Go action and register its ID in the route's `Services` map.
`browser/v1` is available when an installed browser can open a Custom Tab.
Discovery queries the package manager at connection time. Each open checks
again for a provider that handles the URL. It prefers the default browser if
it supports Custom Tabs and otherwise uses an installed Custom Tabs browser.
Without a provider, the request returns `unsupported`. If Android blocks the
launch, the request returns `failed`. Custom Tabs require no build flag,
runtime permission or additional SDK library. The build retains its API 24
minimum. See the [Custom Tabs intent guide](https://developer.chrome.com/docs/android/custom-tabs/howto-custom-tab-low-level-api)
and [Android package visibility guide](https://developer.android.com/training/package-visibility/use-cases#custom-tabs).

Use an absolute HTTP(S) URL of up to 2048 UTF-8 bytes, with an ASCII or
punycode host and an optional port from 1 to 65535. Credentials, whitespace
and control characters are invalid. The Android provider controls its own
toolbar. `ReaderMode` and the `done`, `close` and `cancel` values of
`DismissLabel` are accepted as portable request options. Android ignores
both options.

`completed` reports the tab activity's return after it covered the host.
Page-load success and browsing history are outside the service contract.
An immediate activity result before the host stops returns `failed`.
The task stays pending if the app is backgrounded or the tab is minimized.
If the editor is visible while the tab is pending, Android Back cancels the
service and asks the provider to close the tab. The renderer checkpoints the
draft when it pauses and keeps the editor in place. Protected editors follow
their privacy policy on pause. Activity teardown abandons the task, and stale
results cannot settle another request.

Build the native Starter example and choose **New item**, enter text, then
choose **Open docs**. Close the tab to return to the same draft. The About
screen also offers **Open docs** and shows the result on a separate screen.

```powershell
$env:GOWORK = 'off'
go run ./cmd/gofastr-native build --platform android-emu --renderer native --pkg ./examples/starter/starter --out dist/mobile/android-browser
```

`open-url/v1` is the external handoff. Use the separate
[OAuth service](authentication.md#android-oauth-setup) for authorization code
flows with a registered callback, and [store review requests](store-review.md)
(`store-review/v1`) for handing off the running app's own store listing.

## Composers and dialer

An explicit screen action can return a `nativeui.ServiceRequest` with
`Handoff: &handoff.Request{Operation: handoff.Dial, Number: "+12025550101"}`
from `device/handoff`. Register a `ServiceRespond` for the request's ID
on the same route. Use
`contract.OperationSupport(nativeui.CapabilitySystemHandoff, string(handoff.Dial))`
to check for an installed handler. The `mail`, `sms`, and `dial` operations
are discovered independently at connection time.

| Operation | Prefill |
| --- | --- |
| `mail` | One optional plain ASCII mailbox with a dotted domain, plus an optional subject and body |
| `sms` | One optional phone number and an optional body |
| `dial` | One required phone number |

Phone numbers take up to 15 ASCII digits with an optional leading `+`. The
mailbox limit is 254 bytes. The part before `@` takes up to 64 bytes and
allows letters, digits, `_`, `+`, and `-`, with periods between segments.
Subjects take up to 256 UTF-8 bytes and bodies take up to 4096 UTF-8 bytes. Control
characters, including tabs and line breaks, are invalid in subjects and
bodies. The renderer encodes mail fields in `mailto:`, passes SMS text as
an extra on `smsto:`, and uses `ACTION_DIAL` with `tel:`. These build in
without call or SMS permissions. [Android common intents](https://developer.android.com/guide/components/intents-common)

`completed` means Android accepted the handoff. The user reviews and confirms
any sending or calling in the system app. Android supplies no result for
sending, calling, or closing these apps, so closing them produces no second
outcome. A missing handler returns `unsupported` and a blocked launch
returns `denied`. If the initiating screen or draft changes before launch,
or the activity pauses, the user has to choose the action again. The
renderer uses the same Go draft and service settlement path as other device
actions.

In the native `examples/devicefeatures/featuresnative` app, **Composers and
dialer** lists the available actions with sample details. Open each installed
handler, review the fields, then return to the demo without sending a
message or placing a call.

## Home-screen widget actions

Native Android builds built with `--widgets --url-scheme <scheme>` advertise
`widget-actions/v1` alongside `widgets/v1`. Check both
`nativeui.CapabilityWidgets` and `nativeui.CapabilityWidgetActions` in the
negotiated contract before publishing a `widgets.Snapshot` with `Actions`.
Plain snapshots without `Actions` continue to require only `widgets/v1`.

Up to three actions (`widgets.MaxActions = 3`) render as bounded `Button`
controls at the bottom of `@layout/gofastr_widget`. Unused slots stay `GONE`,
and `widgets.Clear` hides all buttons and clears their labels and click
intents. Each button binds an explicit-component `PendingIntent`
(`FLAG_UPDATE_CURRENT | FLAG_IMMUTABLE`, request codes `1`–`3`) targeting the
app's launcher Activity with `scheme:/local/route` and
`gofastr.widget.actionId`. Both cold launches (`onCreate`) and warm launches
(`onNewIntent`) re-validate the scheme, action ID, and local route before
entering the guarded Go route flow, preserving registered-route checks,
departure guards, and protected-screen locking. See
[home-screen widgets](widgets.md) for limits, validation, and platform status.
Android emulator runs, physical-device home-screen widget pinning/cold-launch
taps, and TalkBack checks for widget actions are **NOT RUN**.

## Opening web URLs and receiving Android App Links

A Go action can return a `nativeui.Result` with a `ServiceRequest` whose
`OpenURL` is `&links.Open{URL: "https://example.org/help"}`
(`device/links`). Give the request an ID and register the matching
`ServiceRespond` on the route, as with the other device services. Native
Android provides `nativeui.CapabilityOpenURL` (`open-url/v1`). The
service accepts absolute HTTP(S) URLs of at most 2048 bytes without
credentials (use punycode for internationalized hosts), the same rules as
`device/browser`, and uses Android's browser or other selected handler.
A completed result means Android accepted the handoff, not that a page loaded.
No handler returns `unsupported`. Use Go navigation for destinations inside
the same app. Native iOS has its own [system handoff and Universal Link setup](ios-web-links.md).

Inbound Android App Links are separate and opt-in:

```sh
go run ./cmd/gofastr-native build --platform android-emu --renderer native \
  --pkg ./examples/devicefeatures/featuresnative --id dev.gofastr.linksdemo \
  --app-link-hosts links.example.org,links.example.net --url-scheme gofastr-links-demo
```

Use lowercase DNS hosts you control (ASCII or punycode, no wildcards, paths
or ports). Each gets an auto-verified HTTP/HTTPS intent filter. The activity
checks the configured host and standard port, then sends the path and query
to the matching Go screen. Fragments are ignored. Cold links open at that
screen, falling back to the root if it cannot open; warm links use the same
navigation guard as custom-scheme links. Unlisted hosts cannot supply routes.
Use a dedicated host if only part of a website should open in the app.
Treat incoming path and query values as untrusted. App Link verification
controls Android's default routing; it does not authorize access to a screen.

For verification, publish a Digital Asset Links statement at
`https://<host>/.well-known/assetlinks.json` on **each** configured host.
Serve it directly over HTTPS with `Content-Type: application/json`, without
redirects. Set the statement's package name to the build's `--id` and its
fingerprint to the **installed APK signer's SHA-256** (the app-signing
certificate, not the upload certificate, for Play App Signing):

```json
[{
  "relation": ["delegate_permission/common.handle_all_urls"],
  "target": {
    "namespace": "android_app",
    "package_name": "dev.gofastr.linksdemo",
    "sha256_cert_fingerprints": ["<colon-separated SHA-256 fingerprint>"]
  }
}]
```

Get the APK fingerprint with `apksigner verify --print-certs <app.apk>`.
On Android 12+, run `adb shell pm verify-app-links --re-verify <package>`,
then look for `verified` per host in `adb shell pm get-app-links <package>`.
Then open a link without an explicit component or package. On Android 11
and below, verification requires all manifest hosts to verify.
See the [Android App Links guide](https://developer.android.com/training/app-links).
For local routing tests with the demo's placeholder hosts, install its APK on
an isolated Android 12+ emulator and run
`python3 scripts/android_links_smoke.py --serial <emulator-serial>`. This uses
the user's supported-links selection, not live domain verification.

## Document bookmarks

Native Android advertises `bookmarks` alongside `stream` under `files/v1` when
streamed file transfers are wired and `ACTION_OPEN_DOCUMENT` resolves. The
manifest declares an `ACTION_OPEN_DOCUMENT` `<queries>` entry for Android 11+
package visibility and adds no external storage permission.

`DocumentBookmarks.java` uses standard Storage Access Framework APIs
(`ACTION_OPEN_DOCUMENT`, `CATEGORY_OPENABLE`,
`FLAG_GRANT_READ_URI_PERMISSION | FLAG_GRANT_PERSISTABLE_URI_PERMISSION`,
`takePersistableUriPermission`, `getPersistedUriPermissions`, and
`releasePersistableUriPermission`) with zero external dependencies on API 24+.
Mappings from opaque `bm-<32 hex>` IDs to provider URIs and canonical leaf
metadata live in app-private storage (capped at 32 entries and 256 KiB) and
never cross into Go replies or error messages. The picker publishes the grant
and bookmark only while the originating screen still owns the request.

Reopening a bookmark checks the live persisted read grant before opening the
provider stream, then copies bounded bytes off the UI thread through
`StreamFiles.Bridge`. Pause, screen departure, cancellation, or Activity
disposal aborts the in-flight stream and releases the bridge transfer. Revoked
grants report `denied` with `grantStatus: "revoked"`, deleted or missing
documents report `failed` with `grantStatus: "expired"`, and stale entries are
pruned without opening a partial snapshot. Pruning or forgetting a bookmark
releases its read grant once no bookmark refers to the same URI. Older Go
runtimes that reject the `bookmarks` operation fall back to `files/v1` `stream`
during `hello`.

Verification covers Go contract and runtime tests, controlled JVM SAF fixture
tests against unmodified `DocumentBookmarks.java`, and Android SDK compilation
with generated Go bindings. Android emulator runs, physical-device restart and
SAF grant revocation checks, and TalkBack checks are **NOT RUN**.

## Build compatibility

The pinned dependencies exposed two failures inside a real Android app sandbox:

1. The translated musl code in `modernc.org/libc` used legacy x86-64 Linux path
   syscalls. Android killed startup with `SIGSYS`, syscall 6. The build copies the
   pinned module and maps those calls to equivalent `*at` calls for Android/amd64.
   Other architectures keep their original calls.
2. GoFastr's installation identity publisher used a hard link, which Android
   denied. Its Android build copy uses `renameat2(RENAME_NOREPLACE)` on the synced
   temporary file. This preserves atomic publication and refuses to overwrite an
   existing secret or installation identity. There is no overwrite fallback.

The CLI creates a separate module from the consumer's resolved dependency graph,
preserving pins and local replacements. These copies live under
`work/android-libc/`. The original repository, `go.mod`, `go.sum`, and Go module
cache stay unchanged. Compatibility generation rejects an unexpected source shape.
These are temporary build adaptations until the upstream dependencies support
Android directly. Review them when changing the dependency pins.

Native libraries link with a 16 KiB maximum page size. The build checks every ELF
load segment before packaging. Libraries remain compressed in the APK and Android
extracts them at installation. See Android's [page-size requirements](https://developer.android.com/guide/practices/page-sizes).
Windows invokes SDK Java entry points directly instead of passing arguments
through batch-file shell parsing. Generated Go tools use `.exe` names.

Windows draft storage uses a protected per-user ACL and synced file replacement.
It does not treat Unix mode bits as a Windows permission check. Unix and Android
retain private file modes and directory sync. Windows tests also caught two
non-Android assumptions: timestamp ties in undo eviction and teardown running
after temporary-directory removal. Undo now uses insertion order; lifecycle test
teardown runs before directory cleanup.

## Audio route and interruption observation

Native Android advertises `observe-interruptions` (`audio.ObserveInterruptions`)
under `nativeui.CapabilityAudio` (`audio/v1`) when `AudioManager` is present.
Android 13 and later (API 33+) also advertises `observe-route`
(`audio.ObserveRoute`). Android 14 and later (API 34+) also advertises
`select-route` (`audio.SelectRoute`) when `MediaRouter2` is available.
Discovery requires no build flag or manifest permission and does not query
routes, request focus, or open the output switcher. The separate `record`
operation (`audio.Record`) requires `--microphone-usage`. Older Go runtimes
that reject `select-route` during `hello` downgrade selectively by omitting
only `select-route` while keeping `record`, `observe-route`, and
`observe-interruptions`.

Check each operation independently from a screen or action using
`nativeui.RendererContract(ctx)`:

- `contract.OperationSupport(nativeui.CapabilityAudio, audio.ObserveRoute)`
- `contract.OperationSupport(nativeui.CapabilityAudio, audio.ObserveInterruptions)`
- `contract.OperationSupport(nativeui.CapabilityAudio, audio.SelectRoute)`
- `contract.OperationSupport(nativeui.CapabilityAudio, audio.Record)`

Both observation operations also require the app to pass a `nativeui.AppEvents`
owner in `RuntimeOptions.Events`. Foreground route selection (`select-route`)
is an explicit, non-committing screen action (`Action.Commit: false`) via
`ServiceRequest.AudioRoute` (`&audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}`,
or empty `Mode` for the default `system-picker`) and does not require
`AppEvents`.

On Native Android (API 34+), `select-route` runs strictly on the main thread
for an admitted, foreground, resumed action and calls
`MediaRouter2.getInstance(context).showSystemOutputSwitcher()`. When Android
accepts the handoff (`true`), the service settles `completed` with
`ServiceResult.AudioRoute` containing `HandedOff: true` and an optional coarse
`Route` snapshot sampled without requesting audio focus. `HandedOff: true`
confirms only that Android accepted showing the system output switcher; it
never proves that the user changed outputs, and never exposes hardware MAC
addresses, Bluetooth names, USB serial numbers, or user-assigned device names.
When `showSystemOutputSwitcher()` returns `false` or the device is below
API 34, the service settles `unsupported` without an `audioRoute` payload.
Background, unadmitted, finishing, or off-main requests settle `cancelled`
without calling `MediaRouter2`. Live Android 14+ system output switcher UI on
an emulator or physical device, physical Bluetooth/headset route switching,
and TalkBack checks are **NOT RUN**.

Use the [app's event owner](mobile-lifecycle.md#foreground-and-background-events)
to subscribe:

- `routes, cancel := events.SubscribeAudioRoute()` delivers an initial
  `audio.Route` snapshot and samples Android's selected outputs for media
  playback once per second while resumed. A Bluetooth-to-speaker switch can
  appear even when both outputs remain connected. `Route.Outputs` contains
  bounded, deduplicated categories (`speaker`, `earpiece`, `wired-headset`,
  `wired-headphones`, `bluetooth-a2dp`, `bluetooth-sco`, `bluetooth-le`, `usb`,
  `hdmi`, `other`) along with `BluetoothActive` and `HasExternalOutput` flags.
  Hardware addresses, device IDs, and user-assigned Bluetooth device names are
  never read or reported. A slow reader receives the newest pending snapshot.
- `interruptions, cancel := events.SubscribeAudioInterruptions()` requests
  media audio focus and reports typed `audio.Interruption` focus transitions
  (`began`, `ended`, `duck`, `unduck`) with bounded reasons (`loss`,
  `transient`, `duck`, `regained`, `unknown`) and `ShouldResume` set only on
  `ended` after a transient focus loss. On API 26+, the focus request opts out
  of automatic ducking so Android delivers callbacks. Handle `duck` and
  `unduck` in the playback code.

> **Important (audio focus side effect):** Android delivers
> `OnAudioFocusChangeListener` callbacks only to an app that holds audio focus.
> While a `SubscribeAudioInterruptions` subscription is active and the activity
> is resumed, Android requests permanent media audio focus (`AUDIOFOCUS_GAIN`
> with `USAGE_MEDIA` / `CONTENT_TYPE_MUSIC` on API 26+, or legacy
> `STREAM_MUSIC` `AUDIOFOCUS_GAIN` on API 24-25), and requests it again on each
> resume. That sends permanent `AUDIOFOCUS_LOSS` to other apps and stops any
> music or podcast currently playing in the background. Hold an interruption
> subscription **only while your app is actively playing or preparing to play
> audio**, and call `cancel()` as soon as playback stops.
> `SubscribeAudioRoute()` (`observe-route`) does not request audio focus.

Each observer requires a resumed activity and at least one subscriber.
Unsubscribe, `onPause`, `onStop`, `onDestroy`, and host disconnect stop route
sampling and release held focus. Go revokes audio demand at pause, drops
pending events when audio observation stops, and waits for a fresh route
snapshot on resume. The app lifecycle can stay foreground between `onPause`
and `onStop`.

## Collection grids

Native Android advertises `grid/v1` and renders `List.Grid` collections using
standard Android SDK views with no external dependencies (minimum API 24).
Older Go runtimes that reject `grid/v1` during `hello` downgrade cleanly and
continue without advertising grids.

- **Responsive columns**: `List.Grid.Columns` (1–6) caps the column count to
  what fits the available width at a 144 dp minimum tile width with 8 dp gaps,
  reflowing automatically when width or orientation changes.
- **Tiles and states**: Up to 128 tiles render in row-major order with equal
  column widths, titles, subtitles, metadata badges, semantic icons, headers,
  footers, and `list.empty` states. Tile content descriptions include the
  title, detail, metadata, and selected or unavailable state for TalkBack.
  Tiles do not expose `CollectionInfo` or `CollectionItemInfo`, so TalkBack
  does not announce grid dimensions or tile coordinates.
- **Selection, activation, and gating**: Single and multi selection sync to
  screen values, prune removed or disabled IDs on refresh, and preserve focus
  and selection by stable tile ID across refreshes and reflows. Disabled tiles
  refuse activation and selection. Tile interactions, the grid `Select` toggle,
  and grid paging are gated while commands, navigation, or modal presentations
  are active.

Controlled JVM fixture tests cover grid rendering, reflow, selection, focus
preservation, activity interaction gating, and legacy `hello` downgrade.
Android SDK compilation verifies source compilation against generated Go
bindings where an SDK is available (not in CI). Android emulator,
physical-device layout/rotation, keyboard/D-pad focus traversal, and TalkBack
checks are **NOT RUN**.

## Release builds

`--profile release` signs with your upload keystore, takes passwords only
through environment-variable names, and leaves out WebView debugging. It
verifies the result with `zipalign -c`, `apksigner verify` and `aapt2 dump
badging` before the APK appears in `--out`. `--package aab` builds a Play
bundle with a bundletool you supply. `--abi arm64-v8a` drops the emulator
library. See [release builds](release.md) for the flags, the checks, and the
gates that stay NOT RUN.

```powershell
$env:NOTES_UPLOAD_PASS = '...'
go run ./cmd/gofastr-native build --platform android --pkg ./examples/notes/notesnative --renderer native --profile release --build-number 12 --keystore C:\keys\notes-upload.p12 --key-alias upload --keystore-pass-env NOTES_UPLOAD_PASS
```

A release APK cannot update a debug install of the same `--id`, because the two
are signed with different keys.

## Checks

```powershell
go test ./...
go vet ./...
node --test render/webview/*.test.cjs
python scripts/android_smoke.py --serial emulator-5580 --package dev.gofastr.androidqa --services
```

The Java checks compile the renderer and both extension adapters against the real
Android SDK and actual generated Go bindings when a full SDK/JDK is present.
The smoke test requires an emulator, creates its own notes, and never clears app
data. Results, screenshots, and UI XML go under `dist/android-acceptance/`.
Only one UI automation process should drive that emulator at a time.
For the devicefeatures app, use `scripts/android_smoke.py --deviceinfo` instead
of `--services`; it compares device metadata with Android properties and restores
battery simulation after checking a 42% AC-charging snapshot.

November 6, 2026 validation used Windows, JDK 17, SDK/build-tools 36, NDK 27.1,
and an isolated Android 14 x86-64 emulator. Both renderer options build as APKs.
Native checks cover creation/save/list, backgrounding and process-death recovery,
Back prompts, correction of an invalid modal selection, clipboard, and a SAF file
import/export with exact UTF-8 byte comparison and dirty-editor return.
Photo acquisition/export strips a source metadata marker and produces validated
JPEG bytes. Foreground AAC recording passes Go validation, playback stops on
background, share cancellation retains the editor, and reminder status,
future scheduling with permission, and cancellation pass in the emulator.
The real Android WebView shell also launches and saves through the Go bridge.
See the generated acceptance report for the device workflows actually run.

ARM64 libraries compile and pass ELF alignment checks; this does not prove an
ARM64 device launch. An Android 15/API 35 emulator ran the [fresh starter](developer-workflow.md#fresh-native-starter-acceptance)
and [devices companion workflow](design/status.md#device-and-companion-runs).
Full Android 7–13 and Android 15–16 runtime acceptance, physical
camera/microphone, cloud document providers, notification delivery/reboot/taps,
TalkBack, hardware IME/composition, and recipient delivery require separate device
testing. Native Android does not implement Office rendering or cloud sync.
The WebView keeps its existing disclosed browser fallbacks. Its Android shell
opens system file choosers and offers [foreground network, device and battery
snapshots](webview-hosting.md#android-native-snapshots).
A library whose `webview` adapter lists `permissions` (`camera`,
`geolocation`) adds those Android permissions to a WebView build, and the
shell answers the page's matching requests once Android grants them.
`--microphone-usage` now works for WebView builds too: it adds `RECORD_AUDIO`
and lets the page open the microphone. The [capture library](capture.md) uses
both.
