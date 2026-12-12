# Changelog

This repository holds two Go modules, tagged separately:

- `github.com/DonaldMurillo/gofastr-native`, tagged `vX.Y.Z`
- `github.com/DonaldMurillo/gofastr-native/tui`, tagged `tui/vX.Y.Z`


## Unreleased

### Phone apps (`gofastr-native`)

#### Added

- UIKit advertises `number-field/v1`, `secure-text-field/v1`, `slider/v1`, and
  `progress/v1` with native `UITextField` numeric and masked controls, stepped
  `UISlider` controls with VoiceOver adjustment, and determinate indicators
  with `UIProgressView`. Secure inputs preserve the entered UTF-8 bytes, stay
  in volatile memory, remain excluded from drafts and checkpoints, and block
  copy and cut. They re-mask on resign-active, background, or leave. Submitted
  values clear on acceptance or an admitted unknown commit outcome, and all
  secure values clear on unmount. Local URL preflight uses the capabilities
  accepted by the Go runtime after any compatibility retries. See
  [UIKit controls](render/ios/docs/components.md).
- UIKit (`render/ios`) now advertises `pdf-preview/v1` and `print/v1`
  (operation `pdf`, when `UIPrintInteractionController.isPrintingAvailable` is
  true), with legacy `hello` capability downgrade for older Go runtimes.
  Bounded PDF attachment previews (`FilePreview.PDF`, up to 1 MiB, 1–1,000
  pages, 16,384 pt max page edge, 2,048 px max raster edge, 10 s per-page
  timeout) start with **Preview PDF** and share a single viewer per window.
  CoreGraphics rasterizes one static page at a time. **Previous page** and
  **Next page** update `Page N of M` status, and unsupported PDFs show an
  accessible notice. Returning to a direct attachment refreshes its PDF and
  restores the page for the same document. Local links respect the negotiated
  capabilities. System PDF printing validates in-memory snapshots before
  presenting `UIPrintInteractionController`, enforces one active print task
  and one settlement, and cancels on owning screen departure or backgrounding.
  See [typed file services](docs/files-services.md#pdf-previews-and-printing-on-uikit)
  and [UIKit typed files adapter](render/ios/docs/files.md#pdf-previews-and-system-printing).
- Native iOS UIKit screens (`render/ios`) now support sortable tables
  (`table/v1`), responsive collection grids (`grid/v1`), and read-only rich
  text (`rich-text/v1`), advertising all three capabilities in `hello` with
  clean legacy downgrade for older Go runtimes and updating the `uikit`
  synthetic `inspect` profile. See [UIKit components](render/ios/docs/components.md).
- Native iOS UIKit now advertises `sectioned-list/v1` and `list-reorder/v1`
  (with selective legacy `hello` downgrade for older Go runtimes). Sectioned
  lists render non-empty groups with plain-text Dynamic Type headers (`.header`
  VoiceOver trait) while preserving selection, row actions, disabled rows,
  empty states, and scroll anchors across sections. Reorderable flat lists
  support edit-mode drag reordering, VoiceOver `Move up` / `Move down` custom
  actions, and labelled non-drag menu actions with authoritative Go refresh
  and failure rollback. See
  [UIKit components](render/ios/docs/components.md).
- Native iOS UIKit screens can explicitly read and copy bounded PNG clipboard
  images (up to 1 MiB and 2048 pixels per side) through `clipboard/v1`
  operations `read-image` and `write-image` using strict `public.png`
  pasteboard access, foreground active-scene and admitted-action gating, and
  selective legacy `hello` downgrade. Plain-text `read` remains unadvertised on
  UIKit and iOS WKWebView hosts remain text-write-only. See
  [clipboard images](docs/design/device-services.md#reading-and-copying-clipboard-images)
  and [UIKit services](render/ios/docs/services.md#sharing-and-clipboard).
- Native iOS UIKit supports bounded multi-file streamed import (`files/v1`,
  operation `multi-import`, `FileRequest.MultiPick`) alongside single-file
  `stream` transfers through `render/ios/iosfilebind` and
  `UIDocumentPickerViewController` (`allowsMultipleSelection = true`), with
  selective legacy `hello` downgrade back to `stream`, security-scoped resource
  pairing, ordered chunked streaming, whole-batch limit and regular-file
  enforcement, and cancellation cleanup on user cancel, backgrounding, owner
  loss, and disposal. See
  [typed file services](docs/files-services.md#import-multiple-files-on-uikit).
- Native iOS UIKit screens can request a [store review handoff](docs/store-review.md)
  through `device/storereview` and `store-review/v1` (`request`) from an
  explicit, non-committing foreground screen action using `StoreKit`
  (`SKStoreReviewController.requestReview(in:)`), with selective legacy `hello`
  downgrade for older Go runtimes and explicit `unsupported` refusal in iOS
  WebView hosts. `HandedOff: true` reports only OS handoff acceptance, not
  prompt display or submission.
- Shared `device/passkeys` contract (`passkeys/v1`, operations `create` and
  `sign-in`) and opt-in native Android 14+ `android.credentials.CredentialManager`
  adapter enabled with `--android-passkeys-rp-id`. Challenges and WebAuthn
  verification stay with the Go app, Java enforces the build-time relying party
  ID(s), requests require an explicit non-committing screen action, and
  sensitive request and response payloads are stripped from traces, error
  messages, and post-settlement replay records. See [passkeys](docs/passkeys.md).
- Native Android apps can subscribe to foreground audio output route changes
  and audio focus interruptions through `nativeui.AppEvents`
  (`SubscribeAudioRoute` and `SubscribeAudioInterruptions`) using
  `audio/v1` operations `observe-route` and `observe-interruptions`. Route
  observation samples the selected media outputs on Android 13+ without
  requesting focus. Interruption observation requests permanent media audio
  focus while subscribed and resumed, which can stop other apps' playback.
  Subscribe only during active playback and handle duck and unduck in the
  subscriber. Check support for the `audio.Record` operation before offering
  voice-note recording, which still requires `--microphone-usage`.
  See [audio route and interruption observation](docs/android.md#audio-route-and-interruption-observation).
- `device/location`, `nativeui`, and opt-in native Android builds
  (`--location --location-usage "..." --android-geofences`) support bounded
  geofence registration, removal, listing, and entry/exit transition delivery
  (`register-geofence`, `remove-geofence`, `list-geofences`, and
  `observe-geofences` under `location/v1`) through `LocationManager` proximity
  alerts and a non-exported `GeofenceReceiver`. The adapter declares foreground
  `ACCESS_COARSE_LOCATION` and `ACCESS_FINE_LOCATION` without
  `ACCESS_BACKGROUND_LOCATION`. On Android 10 and later, proximity alerts
  should not be expected to fire while the app is in the background or closed.
  `GeofenceReceiver` re-arms stored regions on `BOOT_COMPLETED` and
  `MY_PACKAGE_REPLACED` when fine location is granted. Queued transitions
  expire after 24 hours and are pruned when the app next runs cleanup. See
  [geofences](docs/location.md#geofences).
- Native Android builds with `--widgets --url-scheme` advertise
  `widget-actions/v1` alongside `widgets/v1` so a `widgets.Snapshot` can include
  up to three interactive `widgets.Action` buttons (`MaxActions = 3`), each
  bound to an immutable `PendingIntent`. On cold and warm launch, Android
  resolves the token against the current snapshot before handing the registered
  local route to Go. Clearing or replacing the snapshot invalidates its tokens.
  Plain snapshots without actions continue to require only `widgets/v1`.
  Interactive widget actions are not yet implemented on iOS, desktop, or
  WebView. See [home-screen widgets](docs/widgets.md).
- Native Android apps built with `--bluetooth-le` can run bounded foreground
  Bluetooth LE GATT operations (`connect`, `disconnect`, `read`, `write`, and
  `read-notifications`) alongside `scan` under `device/bluetoothle` and
  `bluetooth-le/v1` on Android 12 or later. GATT sessions use opaque
  process-scoped IDs (`bles-...`), enforce 512-byte characteristic limits,
  bound notification windows to 15 seconds / 32 events with automatic CCCD
  cleanup, and declare `BLUETOOTH_CONNECT` only when `--bluetooth-le` is
  enabled. See [Bluetooth LE discovery and GATT](docs/android.md#bluetooth-le-discovery).
- Shared bounded background audio and OS media controls contract
  (`device/mediacontrols`, capability `media-controls/v1` with `publish`,
  `clear`, and `observe-controls` operations) plus an opt-in native Android
  adapter (`--android-background-audio`) backed by standard Android SDK
  `MediaSession`, `Notification.MediaStyle`, and a non-exported
  `mediaPlayback` foreground service. Remote transport commands flow through
  `nativeui.AppEvents.SubscribeMediaControls()` across background playback
  while keeping `audio/v1` unchanged. See
  [background audio and media controls](docs/android.md#background-audio-and-media-controls).
- Native Android Google Play Billing (`iap/v1`) now supports auto-renewable
  subscriptions (`BillingClient.ProductType.SUBS`) alongside non-consumable
  one-time products, including catalog lookup (`autoRenewable`), checkout with
  validated base-plan `offerToken`, merged `INAPP` + `SUBS` `entitlements`,
  client-local `subscriptionStatus` (`subscribed` with `autoRenews`),
  idempotent `finish` acknowledgment across `INAPP` and `SUBS`, and optional
  `subscriptions` entries in `--play-billing-config`. See
  [in-app purchases](docs/iap.md#android-google-play-billing).
- Native Android builds can opt into expanded [contact selection](docs/contacts-services.md#android)
  with `--contacts` (`READ_CONTACTS`) to support multi-field single-contact
  selection (`phone`, `email`, `postal`, `organization`) and bounded in-app
  multi-contact selection (up to 50 contacts) on pre-Android 17 devices while
  keeping the default permission-free single-contact picker path intact.
- Native Android 10+ (API 29+) screens can save one bounded JPEG or PNG image
  (at most 1 MiB and 2048 pixels per edge) into the device photo library
  through `photos/v1` operation `save` (`device/photos.SaveRequest` and
  `nativeui.ServiceRequest.SavePhoto`), using scoped `MediaStore` with
  `IS_PENDING` and no broad storage permission. When a renderer lists
  operations under `photos/v1`, photo-library selection (`FileRequest.Photo`
  or `extension/photos`) also requires the `library` operation. See
  [saving to the photo library](docs/photos-services.md#saving-to-the-photo-library)
  and [Android photo-library save](docs/android.md#saving-to-the-photo-library).
- Native Android renders shared sortable tables (`table/v1`, `nativeui.Screen.Table`)
  with sortable column headers, local text and signed 64-bit integer sorting,
  single-row selection bound to screen actions, destination navigation, horizontal
  scrolling for wide tables, and empty-state rendering while preserving sort order,
  selection, scroll position, and focus across refreshes. See
  [sortable tables on Android](docs/android.md#sortable-tables).
- Native Android renders shared collection grids (`grid/v1`, `List.Grid`) with
  responsive column counts, single/multi selection, tile activation, empty
  states, and focus/selection preservation across refreshes and width reflows.
  See [collection grids](docs/android.md#collection-grids).
- Foreground video playback (`device/video`, `video/v1`) adds `Screen.Video`
  with `play-local`, `play-stream`, and `seek` operations, strict local-path
  and HTTPS-stream validation, and a native Android `VideoPlayer` adapter with
  transient audio focus, TalkBack descriptions, and deterministic fenced
  release. See [foreground video playback](docs/video.md).
- Native Android advertises `rich-text/v1` and renders read-only `Screen.RichText`
  literal spans with optional bold emphasis in a selectable `TextView` that
  updates in place on refresh. See the
  [rich text contract](docs/design/component-contracts.md#read-only-rich-text).
- Native Android renders the shared form and status controls:
  `number-field/v1`, `secure-text-field/v1`, `slider/v1`, and `progress/v1`.
  Numeric fields select signed or decimal keyboard input from field bounds.
  Secure text fields mask accessibility text even during visual reveal, re-mask
  on pause or navigation, and keep values out of drafts and checkpoints.
  Sliders move one bounded step per arrow key press. Screen progress displays
  a horizontal determinate indicator.
  See [form and status controls](docs/android.md#form-and-status-controls).
- Native Android advertises `sectioned-list/v1` and `list-reorder/v1`.
  Sectioned lists group rows under declared headers in order, omit empty
  sections, mark headers as accessibility headings on API 28+ (with a safe
  no-op on API 24–27), and preserve row selection and focus by stable ID while
  pruning removed or disabled IDs. Reorderable lists expose accessible
  **Move up** and **Move down** buttons with boundary and disabled-neighbor
  disabling, busy/navigation/modal gating, and focus return on the moved row.
  See [sectioned lists](docs/design/component-contracts.md#sectioned-lists),
  [list reordering](docs/design/component-contracts.md#list-reordering), and
  [native Android](docs/android.md#renderer-and-services).
- Native Android supports opaque persistent document bookmarks under `files/v1`
  (`bookmarks`, requiring `stream`) using Storage Access Framework read-only
  persistable URI grants (`PickBookmark`, `ReopenBookmark`, `ListBookmarks`, and
  `ForgetBookmark`). Bookmarked documents reopen as bounded streamed snapshots
  across app restarts with explicit `revoked` and `expired` grant reporting,
  capped at 32 entries without exposing raw `content://` URIs to Go. See
  [persistent document bookmarks](docs/files-services.md#persistent-document-bookmarks).
- Native Android advertises `multi-import` alongside `stream` under `files/v1`
  when Storage Access Framework document selection is available, allowing
  `FileRequest.MultiPick` to stream multiple selected files in picker order
  with bounded per-file and combined byte limits. See
  [import multiple files](docs/files-services.md#import-multiple-files).
- Native Android now supports bounded PDF attachment previews (`pdf-preview/v1`)
  and system PDF printing (`print/v1`, operation `pdf`). PDF previews require
  explicit user activation (**Preview PDF**), keep at most one preview open per
  activity at a time, enforce the shared Go bounds (1 MiB, `%PDF-`, `/Encrypt`
  refusal, 1–1,000 pages, 16,384 pt source edge, 2,048 px render edge), and use
  a 10-second UI deadline. Each activity waits for a retired native render to
  release its resources before starting the next preview. System PDF printing
  requires an explicit foreground screen action, validates the 1 MiB and 64-page
  limits before presenting Android's `PrintManager`, and handles spooler retries
  with worker writes from a private cache file. See
  [Android PDF previews and printing](docs/android.md#pdf-previews-and-printing)
  and [file services](docs/files-services.md#pdf-previews-on-android).
- The macOS GPU renderer (`render/desktop`) advertises `clipboard/v1` (`read`
  and `write`, including clearing with empty text) and `open-url/v1` (`open`)
  for explicit screen actions. Foreground operations use the system
  pasteboard's UTF-8 plain-text type or run `/usr/bin/open -- <url>` off the
  UI thread. A window close request cancels pending work before checking
  for unsaved drafts.
- Native macOS AppKit renders shared sortable tables (`Screen.Table`) and
  advertises `table/v1`. Sortable column headers cycle ascending and descending
  order locally for case-sensitive text and signed 64-bit integer columns,
  preserve sort order, single-row selection, scroll position and focus across
  same-route refreshes, and open declared row destinations on Return or
  double-click.
- macOS AppKit (`render/macos`) advertises and renders `number-field/v1`,
  `secure-text-field/v1`, `slider/v1`, and `progress/v1` for shared form and
  status screens. Secure text stays masked, preserves the exact UTF-8 bytes
  for explicit actions, and stays out of drafts and checkpoints. The renderer
  clears submitted text when an action accepts it and clears any remaining
  secure input when the form is removed.
  See [AppKit controls](docs/design/desktop-renderers.md#macos-appkit).
- AppKit (`render/macos`) advertises `grid/v1` and `rich-text/v1`. Opt-in
  collection grids (`List.Grid`) render up to 128 equal-width tiles in
  row-major order with responsive column clamping, single/multi selection
  synced to screen actions, keyboard navigation, and stable-ID selection and
  focus across same-query refreshes, reflows, and Back navigation. Read-only
  rich text (`Screen.RichText`) renders literal UTF-8 spans with bold system
  font runs in a selectable `NSTextView` with automatic link detection disabled
  and clamped selection preserved across in-place refreshes. See
  [desktop renderers](docs/design/desktop-renderers.md#macos-appkit) and
  [component contracts](docs/design/component-contracts.md#read-only-rich-text).
- macOS AppKit (`render/macos`) advertises `sectioned-list/v1` and
  `list-reorder/v1`. Sectioned lists group rows under non-selectable
  `NSTableView` group headers in declared order, omit empty section headers,
  show the list's empty message when all sections are empty, and preserve
  selection and keyboard focus by stable row ID across section reorders and
  cross-section moves, even with a different row's detail open. Reorderable
  lists provide accessible **Move Up** and **Move Down** controls,
  context-menu items, and Option+Up / Option+Down shortcuts that submit `row`
  with `moveBefore` or `moveAfter` and return focus to the moved row.
  A context-menu move expires if the list instance or the
  displayed move changes. See [desktop renderers](docs/design/desktop-renderers.md#macos-appkit).
- The macOS AppKit renderer (`render/macos`) now installs a native menu-bar
  item (`NSStatusItem`) named for the app, offering **Show**, the active front
  pane's eligible Go screen actions (honoring `Screen.NotificationAreaMenu` when
  declared or projecting `Screen.Actions` with primary actions first, respecting
  `disabled` and capped at 32 entries), and **Close**. Screen actions are
  disabled and refused while busy or while a sheet or modal alert owns the
  window, re-validate route, pane identity and eligibility before dispatch, and
  reconcile live text edits while preserving untouched and disabled field
  values. **Close** uses the same reconciliation and follows the normal
  unsaved-draft prompts. Stop disables menu dispatch immediately and removes
  the status item on the main thread, including when called from a worker.
  Window close and teardown also remove the item.
  See [macOS AppKit](docs/design/desktop-renderers.md#macos-appkit).
- The macOS AppKit renderer (`render/macos`) advertises `drop` alongside
  `stream` under `files/v1` when the file stream bridge is configured.
  Screens that declare `Screen.FileDropAction` accept a single local file
  on the front pane or app sheet after both operations are negotiated.
  Hover checks the drag payload and pane eligibility, and the cancellable
  copy validates and streams the file off the UI thread. Application-modal
  windows block admission, and stopping the renderer releases outstanding
  transfer tickets. See [typed file services](docs/files-services.md#stream-a-file)
  and [desktop renderers](docs/design/desktop-renderers.md#macos-appkit).
- AppKit (`render/macos`) now advertises `secondary-windows/v1` (downgrading
  cleanly against older Go runtimes that reject it) and supports opening
  declared literal `Action.WindowRoute` targets in independent secondary
  `NSWindow` sessions (up to 8 open secondary windows, focusing and reusing an
  existing window for the same route). Each secondary window owns its own
  `nativeui` connection, navigation stack, draft editing state, sheets, file
  panels, busy state, and unsaved-edit leave prompts. Closing the primary
  window or quitting checks all windows before closing any. A cancellation
  leaves every window and connection open. See
  [secondary windows on AppKit](docs/design/desktop-renderers.md#secondary-windows-on-appkit).
- `extension/camera` adds the compiled `gofastr.camera/v1` reusable camera
  controls component with bounded `zoom`, `torch`, `focus`, and `exposure`
  controls and a native Android Camera2 adapter (`GofastrCamera.java` and
  `CameraControlState.java`, API 24+ with `CONTROL_ZOOM_RATIO` on API 30+ and
  `SCALER_CROP_REGION` fallback on API 24–29). See
  [camera controls](docs/camera-controls.md).
- Added the compiled `extension/health` service extension (`gofastr.health/v1`,
  adapter API 2) with per-type authorization (`status`, `authorize`), bounded
  time-window queries (`read`, up to 31 days and 64 records), and validated
  record writes (`write`) for `steps`, `heart-rate`, `weight`, and `sleep`,
  backed by a zero-dependency Android 14+ Health Connect adapter
  (`GofastrHealth.java` and `HealthConnectPolicy.java`). Android extension
  manifests now also validate `android.permission.health.*` permissions. See
  [health data service extension](docs/health.md).
- Opt-in compiled service extension `extension/usb` (`gofastr.usb/v1`, adapter
  API 2) for bounded foreground USB and serial accessory discovery and bulk
  IN/OUT I/O on native Android via `UsbManager` (`GofastrUSB.java` and
  `USBPolicy.java`). Discovery matches 1 to 8 unique filters without requesting
  permission, assigns opaque process-scoped `usb-` device and `usbs-` session
  IDs without exposing raw USB serial numbers or device paths, caps open
  sessions at 4 and transfers at 4096 bytes / 5000 ms. Opening requires a
  current foreground action and uses a protected, request-specific permission
  callback. Pause closes established sessions and defers newly granted opens
  until the requesting Activity resumes. See
  [USB and serial accessories](docs/usb-accessories.md).
- Added the compiled `extension/nearby` (`gofastr.nearby/v1`) bounded
  local-network peer discovery and advertisement service extension with a
  native Android `NsdManager` (DNS-SD / mDNS) adapter (`GofastrNearby.java` and
  `NearbyPolicy.java`). Supports foreground-only `discover` (1 to 15 s, up to
  32 opaque `peer-...` IDs, bounded TXT attributes), `advertise` (opaque
  `adv-...` registration ID with OS-deduplicated name), and `stop-advertise`,
  with automatic teardown on pause, stop, owner loss, or disposal. See
  [nearby peer discovery](docs/nearby-peers.md).
- Added the `extension/watch` (`gofastr.watch/v1`) compiled service extension
  with a zero-dependency native Android adapter (`GofastrWatch.java` and
  `WatchCompanionPolicy.java`). Apps opt in through
  `nativeui.NewWithExtensions` for no-prompt companion `status`, monotonic
  app-owned `update-state` persistence, bounded foreground `send-message`, and
  an at-least-once 32-entry FIFO inbound inbox (`next-message` and
  `acknowledge`), with an injectable transport seam for Wear OS Data Layer
  bridges. See [watch companion](docs/watch-companion.md).
- Added the `extension/car` (`gofastr.car/v1`, adapter API 2) compiled service
  extension for CarPlay and Android Auto distraction-optimized templates
  (`list`, `grid`, `message`, `pane`), 5-deep stack management (`status`,
  `set-root`, `push`, `pop`, `pop-to-root`, `update`), action-ID allowlist
  enforcement, and a 32-entry FIFO session/action inbox (`next-event`,
  `acknowledge`). Includes a zero-dependency native Android adapter
  (`GofastrCar.java`, `CarTemplatePolicy.java`) compiling against standard
  Android SDK API 24+ with an injectable `CarHostBridge` seam for Car App
  Library integration. Android Auto DHU, CarPlay Simulator, physical head-unit
  hardware, and voice/rotary accessibility checks are NOT RUN. See
  [car templates](docs/car-templates.md).
- Added the `extension/wallet` (`gofastr.wallet/v1`) compiled service extension
  for bounded wallet payment flows (`can-pay` no-UI readiness and `pay`
  explicit foreground payment sheet) with registration-time merchant, gateway,
  and `test`/`production` environment configuration (`wallet.Config` /
  `WalletPolicy.ProviderConfig`), explicit foreground user-action admission in
  Go (`extension.Definition.RequiresExplicitAction`) and Android
  (`Extensions.ServiceFactory`), ISO 4217 currency/minor-unit exponent
  validation, exact Google Pay price formatting, ISO 3166-1 alpha-2 country
  validation, line-item total checks, fixed non-sensitive errors, and
  redaction helpers. Android apps supply a Google Pay provider through
  `GofastrWallet.installProvider(config, provider)`. An in-flight payment can
  complete after host pause or stop. A finishing or destroyed host, loss of
  the initiating screen, or disposal cancels the payment. iOS and WebView
  settle wallet requests as `unsupported`. Completing a wallet sheet returns
  a token for backend authorization and capture. See
  [wallet payments](docs/wallet-payments.md).
- Opt-in compiled service extension `extension/transfers` (`gofastr.transfers/v1`,
  adapter API 2) adds bounded, resumable in-process file downloads and uploads
  (`enqueue`, `status`, `pause`, `resume`, `cancel`, and `cleanup`) with a
  process-wide native Android adapter running on bounded worker threads while
  the app process is alive (not a foreground service or system background job).
  Downloads send `If-Range` only to the URL that supplied the strong validator.
  A partial response must fill its declared range and reach a known total before
  atomic promotion. Downloads verify optional SHA-256 checksums and strip all
  caller-supplied headers on cross-origin redirects. Upload retries start at
  byte 0 because plain `PUT` has no server offset-query protocol. Enforces
  at most 8 tracked transfers, 64 MiB per transfer, `https://`-only
  credential-free URLs, a 13-header forbidden-header denylist, and start-time
  metered-network checks via `ConnectivityManager`. See
  [resumable transfers](docs/resumable-transfers.md).
- Added the `extension/geocoding` compiled service extension
  (`gofastr.geocoding/v1`) for bounded forward and reverse geocoding with a
  zero-dependency native Android `android.location.Geocoder` adapter
  (`GofastrGeocoding.java` and `GeocodingPolicy.java`, API 33+ async
  `GeocodeListener` with API 24–32 background-executor fallback). Discovery
  checks `Geocoder.isPresent()` without network lookups and declares only
  `android.permission.INTERNET` (no location permissions; forward queries and
  reverse coordinates are sent to the platform geocoder backend). On API 24–32,
  lookups that settle while queued are skipped. See
  [geocoding](docs/geocoding.md).
- Added the `extension/offlinemaps` (`gofastr.offlinemaps/v1`) compiled service
  extension with a zero-dependency native Android API 24+ adapter for bounded
  offline raster map tile-pack storage (`download`, `list`, `status`, `delete`,
  and `clear`; storage only for now — no renderer reads packs yet). Enforces
  opaque pack IDs, strict HTTPS `{z}/{x}/{y}` templates without URL userinfo,
  required attribution, Slippy Map tile-count limits (up to 512 tiles and 32 MiB
  per pack, 256 KiB per tile, 8 packs), PNG/JPEG/WebP magic-byte validation,
  metered-network gating, a resumed-activity download gate, process-wide policy
  locking per storage root, path-free I/O error messages, and atomic `.tmp`
  staging cleanup. See [offline maps](docs/offline-maps.md).
- Native Android apps can compile in `extension/medialibrary`
  (`gofastr.medialibrary/v1`, adapter API 2) for bounded read-only
  `MediaStore` album and paginated item inspection, bounded thumbnail export
  (up to 36 KiB / 512 px), scoped system-picker staging (`pick-media` /
  `release`), and runtime permission status (`access-status`, including
  Android 14+ partial access) using process-scoped opaque IDs without exposing
  OS paths or `content://` URIs. iOS and WebView settle as `unsupported`. See
  [media library](docs/media-library.md).
- The Linux GTK 4 renderer (`render/linux`) advertises `clipboard/v1`
  (`write`, plus `read` on Wayland) over `GdkClipboard` and `open-url/v1`
  (`open`) over GTK 4 `GtkUriLauncher` with a bounded `xdg-open` fallback,
  on both the main window and modal sheets. See
  [desktop renderers](docs/design/desktop-renderers.md#linux-gtk-4).
- The Linux renderer (`render/linux`) supports bounded and streamed file Open
  and Save (`files/v1`, operation `stream`) on GTK 4.12 or later via `purego`
  without cgo. It uses the portal-capable `GtkFileDialog` and falls back to
  `GtkFileChooserNative` when the `GtkFileDialog` symbols are missing. The
  active window or modal sheet owns the dialogs. The renderer refuses symlinks
  and non-regular files, writes exports atomically, cancels when the owner
  closes, and supports legacy `hello` negotiation. See
  [typed file services](docs/files-services.md#stream-a-file).
- Linux GTK 4 (`render/linux`) now supports `number-field/v1`, `secure-text-field/v1`,
  `slider/v1`, and `progress/v1` through purego GTK 4 bindings with zero cgo,
  including input-purpose hints, masked password entries with accessible
  Show/Hide re-masking and buffer clearing, step-snapped sliders with value
  readouts and busy/modal gating, determinate/indeterminate progress bars,
  legacy `hello` capability downgrade in `render/nativeframe`, and aligned
  `gtk` inspect profiles.
- Linux GTK 4 (`render/linux`) supports `Screen.AppMenu` via `GtkPopoverMenuBar`
  over GIO `GMenu`/`GSimpleAction` and focus-scoped `Action.Shortcut` dispatch
  via `GtkEventControllerKey` (purego, zero cgo), preserving standard
  text-editing shortcuts in editable fields and honoring busy and modal
  sheet/presentation/dialog gating.
- Linux GPU (`render/desktop`) now advertises bounded UTF-8 `clipboard/v1`
  (`read`, `write`) and `open-url/v1` (`open`) when host display tools
  (`wl-paste`/`wl-copy`, `xclip`/`xsel`, `gio`) resolve without prompting,
  enforcing explicit-action admission for clipboard reads and URL opens,
  foreground and cancellation gating, sanitized helper environments, a single
  URL argument, worker cancellation and join on window close, and cancellation
  on standalone `Controller.Shutdown`.
- Linux GTK 4 (`render/linux`, purego without cgo) now advertises and renders
  sortable tables (`table/v1`), responsive collection grids (`grid/v1`), and
  read-only rich text (`rich-text/v1` with escaped Pango markup and no
  auto-linking) in main panes and modal sheets, with legacy `hello` capability
  downgrade in `render/nativeframe` and aligned `gtk` inspect profiles.
- Native Linux GTK 4 (`render/linux`, purego without cgo) now advertises
  `sectioned-list/v1` and `list-reorder/v1` with automatic legacy `hello`
  downgrade in `render/nativeframe`. Sectioned lists render non-activatable,
  non-selectable, non-focusable section headings with per-row action menus
  while preserving flat-row index mapping across activation, multi-select,
  search, filters, and Load More. Reorderable lists provide accessible per-row
  Move up and Move down controls with boundary, disabled-row, busy, and modal
  gating and focus restoration after refresh.
- Linux GPU (`render/desktop`) now implements `files/v1` bounded Open and Save,
  single-file `stream`, and `multi-import` through XDG Desktop Portal
  (`org.freedesktop.portal.FileChooser`) in pure Go. Startup advertises
  `files/v1` after a bounded, prompt-free FileChooser version check.
  The `linux-gpu-portal` inspect profile models a desktop with a FileChooser
  backend. Active portal requests run off the UI thread,
  subscribe to `org.freedesktop.portal.Request.Response` before opening,
  strictly decode local `file://` URIs without exposing host paths to Go app
  code, and close via `org.freedesktop.portal.Request.Close` on window teardown
  or transfer cancellation.
- `render/tui` renders Go-authored `nativeui` screens in the terminal through
  the versioned `nativeui` command contract (`renderer: "tui"`) using the `tui`
  module's retained view tree and widgets, supporting tabs, stack and
  master-detail navigation, lists, search/filters/paging, sectioned lists,
  sortable tables, forms with drafts and masked secure-text fields, modal
  sheets/presentations/alerts, keyboard navigation, terminal resize, clean
  `disconnect`, and opt-in clipboard callbacks and bounded OSC 52 writes that
  require terminal focus. Backends must recognize the `"tui"` renderer ID.
  See [Terminal renderer](docs/tui-renderer.md).
- Win32 and Windows GPU renderers support `keep-awake/v1` (`set`) and
  `deviceinfo/v1` snapshot reads (`info`, `battery`, `locale`). Keep-awake uses
  `SetThreadExecutionState` on the owning UI thread and releases when the
  owning screen leaves the foreground, closes, or the window/app exits.
  Device-info reads OS version, manufacturer and model (no serial numbers or
  hardware IDs), power/battery status (including no-battery desktops), and
  locale/time zone. Observation and thermal reads remain unadvertised on
  Windows. See [device information](docs/deviceinfo.md) and
  [Windows desktop services](docs/design/desktop-renderers.md#keep-awake-and-device-info-snapshots-on-windows).
- Win32 screens can recognize text in one app-owned PNG or JPEG through
  `ocr/v1` when Windows has a recognizer for a profile language. Recognition
  runs off the UI thread and can be cancelled from the status bar. See
  [local text recognition](docs/files-services.md#local-text-recognition-on-windows).
- Win32 and Windows GPU renderers support foreground text-to-speech through
  `text-to-speech/v1` (`speech.Speak`) using pure-Go Windows SAPI5 COM
  (`ISpVoice`). Spoken text runs off the UI thread with `SPF_IS_NOT_XML` and
  `SPF_ASYNC`, matches optional BCP 47 `Language` tags against installed SAPI5
  voices, and purges playback on cancel, navigation, modal sheets, window
  minimize, close, or shutdown. `speech-recognition/v1` remains unadvertised on
  Windows. See [foreground speech](docs/speech.md#windows-win32-and-gpu).
- Win32 and Windows GPU advertise `folder-import` alongside `stream` under
  `files/v1` for bounded folder selection (`FileRequest.FolderPick`). Go apps
  set file-count (`1..32`), per-file, and combined byte limits, optional
  lowercase extension filters, and flat or bounded-depth recursive traversal
  (up to depth 4). Native Windows folder selection uses `IFileOpenDialog` with
  `FOS_PICKFOLDERS` parented to the owning window or sheet, refuses symlinks,
  reparse points, directory cycles, non-regular files, and empty or over-limit
  batches whole, and delivers sorted private `files.Handle` snapshots without
  exposing OS folder paths. See
  [import a folder on Windows](docs/files-services.md#import-a-folder-on-windows).
- Trusted Android WebView screens now advertise and execute additional native
  Android services through the origin- and document-scoped `WebViewServices`
  channel: `deviceinfo/v1` (`locale`, plus API 29+ `thermal`), `clipboard/v1`
  (`read` gated on the focused foreground window, and bounded UTF-8 `write` up
  to 64 KiB), `sharing/v1` (`text` via `ACTION_SEND` `text/plain` chooser),
  `open-url/v1` (`open` for validated `http://`/`https://` links), `browser/v1`
  (`open` via Custom Tabs with lifecycle teardown), and `app-settings/v1`
  (`open-app` when an exported system settings handler resolves). `iap/v1`,
  `ar/v1`, `speech-recognition/v1`, `bluetooth-le/v1`, `secure-storage/v1`,
  clipboard image operations, file sharing, and unknown operations remain
  explicitly refused. See
  [Android native snapshots](docs/webview-hosting.md#android-native-snapshots).
- WebView screens now advertise and render `number-field/v1`,
  `secure-text-field/v1`, `slider/v1`, `progress/v1`, and `rich-text/v1` with
  legacy-hello compatibility for older Go runtimes. Numeric fields preserve
  exact decimal strings; secure text fields stay volatile with an accessible
  Show/Hide toggle that re-masks on hide, leave, or action completion; sliders
  clamp and snap stepped values with a live `<output>` readout; progress renders
  semantic `<progress>` bars; and rich text renders coalesced literal text and
  `<strong>` DOM nodes without `innerHTML`.
- The WebView renderer (`render/webview`) now advertises and renders shared
  collections: sortable tables (`table/v1`) with deterministic UTF-8 text and
  signed 64-bit integer sorting, stable tie-breaks, `aria-sort`, single-row
  selection, and same-route refresh persistence; responsive CSS grids
  (`grid/v1`) with bounded columns, multi-select caps, and keyboard/click
  activation; sectioned lists (`sectioned-list/v1`) with semantic section
  headings and empty-section omission; and accessible list reordering
  (`list-reorder/v1`) with Move up and Move down buttons and focus restoration.
- Native Android screens can request a [store review handoff](docs/store-review.md)
  through `device/storereview` and `store-review/v1` (`request`) from an
  explicit, non-committing foreground screen action when an enabled app store
  resolves the running app's own `market://details` listing. `HandedOff: true`
  reports only OS/store handoff acceptance, not prompt display or submission.
- Trusted iOS WKWebView screens now discover per-operation service support
  through `gofastrServices` and can invoke additional `GofastrServiceRunner`
  services: `browser/v1` (`open`), `network/v1` (`status`), `deviceinfo/v1`
  (`info`, `battery`), opt-in `calendar/v1` (`status`, `add`, `read`, `edit`,
  `calendars`, `update`, `delete`), and opt-in `location/v1` (`status`,
  `authorize`, `current`, `track`), alongside explicit operation lists for
  `notifications/v1`, `sharing/v1`, `clipboard/v1`, and `contacts/v1`. iOS
  WebView builds now accept `--calendar --calendar-usage` and
  `--location --location-usage`. `iap/v1` and UIKit-only services remain
  explicitly refused. See
  [iOS WebView native services](docs/webview-hosting.md#ios-native-services).
- Win32 and Windows GPU advertise `network/v1` with the one-shot `status`
  operation using the Windows Network List Manager and default-route interface
  metadata (`Connected`, `Transport`, `Metered`, and `Validated`). Network
  change subscriptions (`observe`) remain native Android only. See
  [network status](docs/network-status.md).
- Native Android builds can opt into multi-page camera document scanning with
  `--android-document-scan` (requires `--renderer native` and enabled camera
  access). Go screens discover `scan-document` under `files/v1`, request up to
  8 pages and 16 MiB via `files.DocumentScan`, and receive a validated PDF
  `files.Handle` through the private stream bridge. The Gallery's **Device →
  Scan document** exercises the workflow. See
  [document scanning](docs/android.md#document-scanning) and
  [typed file services](docs/files-services.md#scan-documents-on-android).
- Native Android screens can prefill the system email composer, SMS composer,
  or dialer. Go apps can discover each operation through `system-handoff/v1`. See
  [composers and dialer](docs/android.md#composers-and-dialer).
- Go-authored lists can group rows under ordered headers with stable
  section IDs. Win32 and Windows GPU support `sectioned-list/v1` and keep
  row focus and selection when sections reorder. The Gallery's **Sectioned
  list** shows how a row action can move a task between sections.
- Native Android supports explicit plain-text clipboard reads up to 64 KiB
  and bounded PNG image clipboard reads and writes (`read-image` and
  `write-image` under `clipboard/v1`, up to 1 MiB and 2048 pixels per side)
  from a focused screen. Image writes stage a private `content://` URI through
  `TransferProvider`; image reads validate PNG bytes directly or transcode
  bounded static JPEG and WebP images to PNG. Gallery's **Device → Clipboard**
  demonstrates the typed text result. See
  [Android clipboard access](docs/android.md#clipboard).
- Native Android screens can request portrait, landscape, or restoration of the
  previous [app orientation preference](docs/android.md#app-orientation).
- Native Android screens can set light or dark status-bar icons and restore
  the app theme through `status-bar/v1`. The override ends when the screen or
  Activity leaves the foreground. See [status-bar appearance](docs/android.md#status-bar-appearance).
- Android WebView screens can read `network/v1` status and
  `deviceinfo/v1` info and battery snapshots. WebView builds accept
  `--network-status` and download pinned AndroidX WebKit 1.7.0 and its seven
  supporting libraries from Google Maven. See
  [Android native snapshots](docs/webview-hosting.md#android-native-snapshots).
  Trusted Android WebView screens can also use `contacts/v1` `single-phone`
  to open the system contact picker after an explicit action.
- Trusted Android WebView screens can use `notifications/v1` `status`,
  `schedule` and `cancel` for one-shot local reminders. Go supplies the
  reminder text, device-local time and tap route; only `schedule` can ask for
  Android 13+ notification permission. The WebView app manifest now always
  declares `POST_NOTIFICATIONS` and `RECEIVE_BOOT_COMPLETED`, so the receiver
  can restore pending reminders after a restart. See
  [local reminders](docs/webview-hosting.md#local-reminders).
- Native Android advertises `repeating-notifications/v1` for local reminders
  with `notifications.RepeatEvery24Hours` or `notifications.RepeatEvery7Days`,
  and `notification-actions/v1` for up to three explicit notification action
  buttons (`notifications.Action`) that open registered local routes.
  See [local reminders](docs/android.md#local-reminders).
- Native Android screens can use `device/keepawake.Request` with the
  `keep-awake/v1` `set` operation. The display override ends when the
  app pauses or the user leaves the screen. No permission is needed.
  See [Keep-awake](docs/android.md#keep-awake).
- Native Android screens can open HTTP and HTTPS links through `browser/v1`
  when an installed browser supports Custom Tabs. See
  [in-app browsing](docs/android.md#in-app-browsing).
- Native Android apps can opt into `oauth-web-login/v1` with
  `--android-oauth-redirect-uri`. Custom Tabs return a validated authorization
  code and state to the Go continuation. See [native sign-in](docs/authentication.md).
- Native Android apps can subscribe to [foreground accelerometer, gyroscope,
  compass, and barometer samples](docs/motion.md) through `nativeui.AppEvents`
  and check each sensor's availability independently under `motion/v1`.
- Native Android apps can set and reset [app window brightness](docs/android.md#app-window-brightness).
  The override ends when the initiating screen leaves or the app loses focus.
- Android 17 supports choosing names or multiple contacts with phone, email,
  postal address, and organization fields. Older Android versions can pick a
  single postal address when a provider supports it. Go apps can query
  `contacts/v1` for the `single-phone`, `single-email`, `single-postal`,
  and `session` operations. See [contacts](docs/contacts-services.md).
- Native Android apps can opt into Google Play Billing for non-consumable
  one-time products. Use `play-billing-libraries` to prepare the dependencies
  and pass `--play-billing-config` and `--play-billing-libraries` when building.
  See [in-app purchases](docs/iap.md).
- Native Android apps can opt in to named one-shot and periodic jobs with
  independent schedule status, cancellation, persisted lifecycle phase, bounded
  progress (`jobs.UpdateProgress`), run metadata (`LastRunAtMillis`,
  `AttemptCount`), sanitized error codes (`jobs.WithErrorCode`), and honest
  boot-persistence reporting (`Persisted`), with process-restart and reboot
  reconciliation. Jobs can require a network connection, an unmetered
  connection, or charging. See
  [named background jobs](docs/background-refresh.md#named-jobs-on-android).
- Native Android apps built with `--android-nfc` can use `device/nfc` and
  `nfc/v1` (`read-ndef`) for bounded foreground NFC NDEF tag reading via
  `NfcAdapter.enableReaderMode` and `android.nfc.tech.Ndef`. Tags return an
  opaque process-scoped token and decoded NDEF records within a 16 KiB combined
  payload cap. See [NFC NDEF tag reading](docs/nfc.md).
- Native Android apps built with `--bluetooth-le` can use
  `device/bluetoothle` and `bluetooth-le/v1` to scan on Android 12 or later.
  With Nearby devices permission, a foreground scan filters up to eight service
  UUIDs and returns up to 32 opaque device IDs in at most 15 seconds.
  See [Bluetooth LE discovery](docs/android.md#bluetooth-le-discovery).
- Native Android apps built with `--calendar` can check calendar permission,
  read events within a bounded date range, list writable calendars, and add
  events directly. See [calendar events](docs/calendar-events.md).
- Native Android apps built with `--calendar` can update and delete eligible
  nonrecurring events with provider confirmation. Updates keep the event's
  current calendar. See [calendar events](docs/calendar-events.md).
- Native Android screens can open their app's system settings with
  `settings.OpenApp` through `app-settings/v1`. See [app settings](docs/android.md#app-settings).
- Native Android maps can display regions and selectable pins using an
  explicitly configured HTTPS raster provider. Builds with `--location`
  can offer a foreground position indicator. See [maps](docs/maps.md).
- Native Android maps advertise `route-overlay` under `gofastr.maps/v1`
  and can draw a route of up to 2,048 coordinates alongside pins.
  See [route overlays](docs/maps.md#route-overlays).
- WebView screens can display `gofastr.maps/v1` regions and selectable pins
  over raster tiles when the host opts in with `webhost.Options.MapTiles`, or
  with `webview.NewWithMapTiles` and `Renderer.MountMapTiles`. The page
  requests tiles from a same-origin endpoint, and Go fetches them from the one
  configured HTTPS provider, which stays out of the page. Location, route
  overlays, geocoding and offline tiles are unavailable in WebView. See
  [WebView provider setup](docs/maps.md#webview-provider-setup).
- Native iOS apps built with `--push` can read and acknowledge a 32-entry
  inbox of APNs notifications observed in the foreground or on a default
  tap. See [APNs inbox delivery rules](render/ios/docs/services.md#apns-inbox).
- UIKit implements `ar/v1` with a camera-free ARKit availability check and
  explicit local placement of one anchor on a detected surface. See
  [local augmented reality on iOS](docs/ios-ar.md).
- UIKit builds can record bounded foreground video through
  `extension/capture`, with optional AAC audio and Core Location sidecars
  in the shared Go recording catalog. See [video capture](docs/capture.md#the-uikit-adapter).
- Native iOS apps with `--calendar` can open the prefilled system event editor,
  report confirmed saves and cancellation, list writable calendars, and update
  or delete modifiable nonrecurring events. See [calendar events](docs/calendar-events.md).
- The UIKit barcode scanner can scan an image selected from Photos without
  camera or photo-library permission. Go apps can discover and request an
  explicit scan mode. See [barcode scanner](docs/scanner.md).
- WebView screens can scan barcodes in a selected JPEG or PNG through
  `scanner/v1` when the browser provides barcode detection. See
  [selected-image scanning](docs/scanner.md#webview-selected-images).
- WebView screens can request `scanner/v1` live camera scanning when the
  document supports video capture and the browser provides barcode detection.
  See [live camera scanning](docs/scanner.md#webview-live-camera).
- The UIKit renderer reads `network/v1` and `deviceinfo/v1` snapshots
  (connection, transport and metered state; device family, OS version,
  locale, app version and battery) with no permission or build flag. See
  [network status](docs/network-status.md) and
  [device info](docs/deviceinfo.md).
- `nativeui.AppEvents.SubscribeLifecycle` delivers foreground and background
  transitions from native Android and UIKit through `lifecycle/v1`.
  `SubscribeNetwork` delivers changes from Android builds that enable
  `--network-status` and advertise `network.Observe`. The Android observer runs
  while the renderer is visible and Go has a subscriber. See
  [app lifecycle](docs/mobile-lifecycle.md) and [network status](docs/network-status.md).
- `nativeui.AppEvents.SubscribeBattery` reports battery level, charge state,
  power source and battery saver changes on foregrounded native Android apps.
  Discover `deviceinfo.ObserveBattery` under `deviceinfo/v1`. See
  [battery observation](docs/deviceinfo.md#observe-battery-changes-on-android).
- Native Android exposes the activity's language and system time zone through
  `deviceinfo.ReadLocale` and `nativeui.AppEvents.SubscribeLocale`. Foreground
  subscriptions require no location access. See
  [locale and time zone](docs/deviceinfo.md#observe-locale-and-time-zone-changes-on-android).
- Native Android API 29 and later expose thermal pressure through
  `deviceinfo.ReadThermal` and `nativeui.AppEvents.SubscribeThermal`.
  Snapshots and foreground changes need no permission or build flag. See
  [thermal status](docs/deviceinfo.md#thermal-status-on-android).
- The UIKit renderer speaks text through `text-to-speech/v1` and takes one
  dictated utterance through `speech-recognition/v1` while the app is in
  the foreground. Dictation needs the new `--speech-usage` flag for
  `NSSpeechRecognitionUsageDescription` together with
  `--microphone-usage`; without both, UIKit advertises only `speak`. See
  [speech](docs/speech.md). iOS simulator and device runs: NOT RUN.
- UIKit implements `open-url/v1`, handing web URLs to the system through
  `UIApplication.open` and returning the outcome to Go. Native `ios-sim`
  and `ios-device` builds accept `--app-link-hosts` and claim `applinks:<host>`
  entries in the app's Associated Domains entitlement. Warm and cold Universal
  Link routing on a provisioned device is **NOT RUN**. See
  [iOS web links](docs/ios-web-links.md).
- `build --platform macos` takes `--icon`, a square PNG at least 512
  pixels wide. The app bundle gets an `AppIcon.icns` made from it at each
  size macOS draws.
- The devices companion has an app icon,
  `cmd/gofastr-devices/icon/icon.png`. [Running on devices](docs/running-on-devices.md#keep-it-in-the-dock)
  shows how to build it as `Devices.app` and keep it in the Dock.
- The devices companion's device list and a device's app list are live:
  a window that supports `live/v1` redraws them when a device appears,
  goes away or changes state, or an app is installed or removed. The
  companion reads the devices every 3 seconds and the apps every 10
  while such a screen shows.
- On macOS, `adb` is also found in Homebrew's `/opt/homebrew/bin` and
  `/usr/local/bin`, for an app opened from the Dock without the shell's
  `PATH`.
- `build` and `run` record each finished build in a local history
  (`builds.jsonl` in the user configuration directory; set
  `GOFASTR_NATIVE_HISTORY` to another path or `off`): app, version,
  platform, artifact path, size and SHA-256, the device, and for iPhone
  builds the signing team and provisioning profile. History starts with
  builds made by this version. See
  [the devices window and build history](docs/running-on-devices.md#the-devices-window-and-build-history).
- `build` and `run` accept `--platform macos`, `windows` and `linux` with
  `--renderer native`, writing to `dist/desktop/<platform>`. Phone-only
  flags and release flags are refused for them. See
  [desktop renderers](docs/design/desktop-renderers.md).
- `--platform macos --renderer native` builds and opens a Mac app drawn by
  `render/macos`, a new AppKit renderer: tabs in a sidebar, the list beside
  the selected item, SF Symbol toolbar buttons with the rest of the actions
  in a More menu, and row actions in a context menu. Builds are for this
  Mac's architecture and signed ad hoc.
- The macOS renderer draws forms (text, multiline, toggle, select, date
  and time fields) and keeps drafts through the runtime's command protocol:
  edits are checkpointed, and leaving or quitting with unsaved changes asks
  to keep or discard them. A saved new item stays open and selected.
  `nativeui` accepts `appkit` as a renderer name in `hello`.
- The macOS renderer draws list search (a toolbar search field), select
  and switch filters (a Filter menu), Load More paging and multiple
  selection, whose row IDs go to the list's actions. `sheet` navigation
  opens a window sheet, and presentations (confirmations and option
  dialogs) open as alert sheets.
- AppKit supports Open and Save As for `files/v1` documents up to 1 MiB.
  A panel belongs to the initiating window or sheet. Save As exports the
  submitted bytes and keeps the editor draft open. See
  [typed file services](docs/files-services.md).
- AppKit also supports single-file Open and Save As streams. The owning
  window or sheet shows a cancellable copy. Imports return a private Go
  handle, and Save As replaces the destination after the full copy succeeds.
- AppKit supports `files/v1` multi-file import with the `multi-import`
  operation when the host supplies the batch finalizer. Use `files.MultiPick`
  for up to 32 files with per-file and total byte limits. The owning window or
  sheet hosts the multi-selection Open panel and cancellable copy sheet,
  rejects over-limit or invalid selections whole, and delivers ordered opaque
  snapshots in `FileResult.Handles` after every file copies cleanly while
  keeping unsaved drafts and focus in place.
  Owner loss before settlement revokes both single-file and multi-file stream
  imports.
- AppKit draws attachment cards, JPEG images and file previews in owned
  sheets. It advertises `gofastr.media/v1` for registered card actions.
  See [desktop renderers](docs/design/desktop-renderers.md#macos-appkit).
- AppKit advertises `pdf-preview/v1` and renders bounded in-memory PDF
  attachments (`FilePreview.PDF`, up to 1 MiB) after an explicit
  **Preview PDF** action, allowing at most one active PDF preview per
  renderer/window and using `PDFKit` off the main thread. Each page
  rasterizes into a static bitmap capped at 2,048 pixels per edge with
  **Previous page** / **Next page** controls, a `Page N of M` status label,
  viewer-scoped keyboard navigation, and cancellation on viewer switch or
  sheet/window dismissal. Encrypted, password-locked, empty, zero-page,
  corrupt, or out-of-bounds PDFs show an unavailable notice.
  See [PDF previews on macOS](docs/files-services.md#pdf-previews-on-macos).
- AppKit screens can read, write, and clear clipboard text and hand off
  HTTP(S) links through explicit actions. See
  [AppKit clipboard and external links](docs/design/device-services.md#appkit-clipboard-and-external-links).
- AppKit screens can explicitly read and copy bounded PNG clipboard images
  (up to 1 MiB and 2048 pixels per side) through `clipboard/v1` operations
  `read-image` and `write-image`. Reads are PNG-only (`public.png`) and return
  `unsupported` for TIFF or other non-PNG formats. See
  [clipboard images](docs/design/device-services.md#reading-and-copying-clipboard-images)
  and [AppKit clipboard and external links](docs/design/device-services.md#appkit-clipboard-and-external-links).
- AppKit advertises `sharing/v1` `text` and `files`. An explicit action can
  open the system sharing chooser with plain text (up to 64 KiB), up to four
  bounded documents (1 MiB combined), or both, with an optional subject,
  anchored to the originating window or sheet. Shared files are validated,
  staged in private temporary files, and removed on completion, cancellation,
  failure, timeout or owner loss. Shares from continuations are refused. See
  [AppKit text sharing](docs/design/device-services.md#appkit-text-sharing) and
  [AppKit file sharing](docs/design/device-services.md#appkit-file-sharing).
- AppKit synchronizes `Screen.AppMenu` groups into `NSApp.mainMenu` alongside
  the standard App, Edit, Go and Window menus and binds
  `nativeui.Action.Shortcut` to macOS Command / Command+Shift key equivalents
  on the focused pane or active sheet, preserving standard text-editing
  shortcuts. Main-menu key equivalents follow pane focus, and an explicit
  menu selection acts on the top screen. Busy commands, modal prompts, IME
  composition, navigation, and window close guard action dispatch. See
  [desktop renderers](docs/design/desktop-renderers.md#macos-appkit).
- AppKit advertises `print/v1` with the `pdf` operation. A non-committing
  explicit action can print a bounded in-memory PDF (up to 1 MiB, 64 pages,
  and 16,384 points per edge) through an AppKit modal print sheet owned by the
  foreground window or app sheet. Encrypted, locked, zero-page, malformed, and
  oversized PDFs are rejected before constructing print UI. The print bridge
  reports confirmed cancellations and submission failures separately. Owner
  loss dismisses the active print sheet and settles once as cancelled while
  preserving the live draft and focus. See
  [Print a PDF on macOS (AppKit)](docs/files-services.md#print-a-pdf-on-macos-appkit).
- `render/windows` draws `nativeui` screens with Win32 controls:
  a navigation pane for tabs, icon buttons and a More options menu for
  actions, a virtual list beside the open row's screen in a wide window,
  Back and Alt+Left, light and dark mode, and per-monitor DPI.
  `build --platform windows --renderer native` writes `<Exe>.exe` and
  `run` starts it. See
  [status](docs/design/status.md#windows-native-renderer).
- Win32 screens can declare a native app menu with `Screen.AppMenu`. Notes
  offers Save note and Export in the editor's File menu.
- The Windows GPU renderer also shows `Screen.AppMenu` for the top screen.
  Notes uses the same File menu. Its commands use the current editor values
  and are disabled while a sheet, prompt or pending command owns the window.
- Win32 screens can use `Action.WindowRoute` to open a registered route in
  a secondary window. Gallery's **Open draft in new window** button
  demonstrates keeping a draft without closing the primary window.
- The Windows renderer draws forms (text, multiline, toggle, select, date
  and time fields) with native controls and keeps drafts through the
  runtime's command protocol: edits are checkpointed, and leaving or
  closing with unsaved changes asks in a task dialog to keep or discard
  them. A document form puts its other fields in a collapsible details
  group. A saved new item stays open and selected. `nativeui` accepts
  `win32` as a renderer name in `hello`, and `render/windows.App` takes
  `Command` in place of `Render` and `Dispatch`.
- The Win32 renderer opens Windows Open and Save As dialogs for `files/v1`
  documents up to 1 MiB. Export leaves the current draft open for editing.
- Win32 and Windows GPU can send text through the Windows Share chooser.
  The result confirms handoff to the chooser and leaves the editor draft open.
- Win32 and Windows GPU can share up to four documents through the Windows
  Share chooser via `sharing.ShareFiles`, with a combined limit of 1 MiB. Staged
  copies can stay in the user's temporary folder for up to 15 minutes after
  handoff.
- Win32 and Windows GPU support numeric form fields with inclusive bounds.
  Optional blanks stay distinct from zero, and drafts keep partial input.
- Win32 and Windows GPU support [opt-in collection grids](docs/design/desktop-renderers.md#opt-in-collection-grids).
  Tiles reflow on resize and keep focus and selection by row ID as rows move.
- Win32 and Windows GPU support read-only `Screen.RichText` with literal text
  and bold spans. See the [rich text contract](docs/design/component-contracts.md#read-only-rich-text).
- Win32 and Windows GPU support [shared sortable tables](docs/design/component-contracts.md#sortable-tables)
  with text and integer columns. Selection follows the row ID when the table
  is sorted or refreshed, and an open detail keeps its draft.
- Forms can declare a `slider` field with a bounded, whole-number
  `nativeui.SliderRange`. Win32 and Windows GPU support `slider/v1`.
  WebView and other renderers without that capability refuse those forms.
- Win32 and Windows GPU support Move up and Move down on opted-in shared
  lists. Go validates adjacent moves by stable row ID. The moved row keeps
  selection and focus, and an open detail keeps its draft. See
  [list reordering](docs/design/component-contracts.md#list-reordering).
- Win32 and Windows GPU support `nativeui.FieldSecureText` through
  `secure-text-field/v1`. Other renderers refuse these forms. Secure values
  stay out of drafts and checkpoints, and a successful action clears the input.
  Use `Field.ReadOnly` to allow focus while refusing edits.
- Win32 also supports `files/v1` streams for one file. The copy dialog offers
  Cancel, and Save As replaces an existing file only after the copy succeeds.
- Win32 and Windows GPU support `files/v1` multi-file import with the
  `multi-import` operation.
  Use `files.MultiPick` for up to 32 files with per-file and total byte limits.
  The continuation receives ordered opaque snapshots in `FileResult.Handles`
  after every selected file copies successfully.
- `nativeui.Action.Shortcut` binds Ctrl+letter or Ctrl+Shift+letter to
  a named action in the focused pane or sheet on Windows Win32 and GPU, and
  maps to Command+letter or Command+Shift+letter on macOS AppKit.
  Notes uses Ctrl+S for Done. See [keyboard shortcuts for screen
  actions](docs/design/desktop-renderers.md#keyboard-shortcuts-for-screen-actions).
- `render/linux` draws `nativeui` screens with GTK 4, reached through
  purego without cgo: a header bar with the title, Back, icon buttons and
  a More menu for actions, tabs in a stack sidebar, and lists in a
  `GtkListView` whose rows open the next screen. Back and Alt+Left
  return. `build --platform linux --renderer native` writes the
  executable from any operating system with `CGO_ENABLED=0`, and `run`
  starts it on Linux. It needs GTK 4.12 or newer at run time. `nativeui`
  accepts `gtk` as a renderer name in `hello`. See
  [status](docs/design/status.md#linux-gtk-4-renderer).
- The Linux renderer draws forms with GTK widgets: an entry for text, a
  text view for multiline text, a switch, a drop-down, and a menu button
  with a calendar or hour and minute popover for dates and times. Labels,
  placeholders, disabled fields and field errors show, and each control's
  accessible name is its label, with its error as the description. Edits
  go to the shared controller, which checkpoints drafts; leaving or closing
  with unsaved changes asks to keep or discard them. A new form focuses its
  first empty text field, or a saved note's body. The renderer now offers
  drafts in `hello`. The shared controller refuses a select's disabled
  option in `Edit`, for every renderer.
- The Linux renderer draws list search (a `GtkSearchEntry`; Ctrl+F
  focuses it and Escape clears it), select and toggle filters in a bar
  above the list, a Load More button, and multiple selection with a check
  button in each row, whose row IDs go to the list's actions. A list read
  again for a search, filter or action keeps its widgets, focus and picks.
  `sheet` navigation opens a modal window with the dialog role and its own
  header bar; Escape closes it, asking first when the form has unsaved
  changes, and Enter in a field runs its primary action. Presentations
  open as a modal alert window with check or radio buttons; one with no
  safe default has no default button. The renderer now offers sheets and
  presentations in `hello`, and the notices for what it did not draw are
  gone. `nativeframe.PaneView` has a new `Route` field.
- The Windows renderer draws list search (a search box), select and
  toggle filters (a Filter menu), Load More paging and multiple selection,
  whose row IDs go to the list's actions. `sheet` navigation opens an
  owned modal window with a bottom button row, and presentations open as
  task dialogs: choices as buttons, a single choice as radio buttons, a
  multiple choice as a check box dialog. A destructive choice is never
  the default. `cmd/gofastr-devices/devicesnative` builds and runs on
  Windows with `--renderer native`.
- `cmd/gofastr-devices`, a macOS window on `render/desktop` that lists the
  devices, simulators and emulators this computer reaches, the apps on
  each, and the build history, and launches, installs (the latest fitting
  build), uninstalls (after asking) and reads the log of an app.
  `internal/devicekit` gains `Launch`, `Install`, `Uninstall` and `Logs`.
- `cmd/gofastr-devices/devicesnative`, the same companion as a `nativeui`
  app, so each desktop renderer draws it natively. It has Devices and
  Builds tabs, a searchable app list per device, an app screen with
  Launch, Install, Show Log and Uninstall…, and a dialog that installs a
  build on a device it fits, with the devices it does not fit disabled and
  the reason shown. Build it with
  `build --platform macos --renderer native --pkg ./cmd/gofastr-devices/devicesnative`.
- `build --platform macos --renderer webview` builds a Mac app that shows
  a WebView app's pages in a WKWebView window, served by the Go app in
  the same process as on iOS. Links to the web open in the browser, file
  inputs open the Open panel, and development builds allow the Web
  Inspector. See
  [status](docs/design/status.md#macos-web-host-wkwebview).
- `mobileui.MacOS`, the web pages' Mac presentation: tabs in a sidebar, a
  toolbar, Mac type and control sizes, hover feedback and the system
  focus ring, with a blue accent that passes WCAG AA in light and dark
  mode. `mobileui.ForGOOS` picks the presentation for a build's
  `runtime.GOOS`; the Notes and Capture examples use it.
- `nativeui` adds the `refresh`, `device` and `build` icons, drawn on iOS,
  Android, macOS and Windows. Action icons are checked against the same
  list as tab icons.
- The macOS renderer opens a row when accessibility presses it, and puts a
  row's metadata at its trailing edge.

- `desktop.RunScreens` and `desktop.MainScreens` draw a `nativeui` app's
  screens in the GPU window (`render/desktop`), from the same frames the
  Win32 window draws: tabs, a toolbar per screen, the list beside the
  selected item, forms, search, filters, Load More, multiple selection,
  and sheets, presentations, alerts and the keep-or-discard question as
  modal dialogs. `nativeui` accepts `gpu` as a renderer name in `hello`.
  `desktop.Paragraph` draws wrapped read-only text, `Dialog.Focus`
  names the control a dialog focuses when it opens, and `View.Focus`
  moves the focus to a control once, such as a new note's title.
  `View.Close` lets the view keep the window open, so closing with
  unsaved changes asks first. See
  [status](docs/design/status.md#nativeui-screens-in-the-gpu-window).
- The GPU window draws attachment cards, photo thumbnails and plain-text
  previews from shared screens and `gofastr.media/v1`, which Notes uses.
  Cards open a preview sheet and return focus when it closes. Files without
  a supported preview still show their name, type and size.
- Windows GPU screens can preview pages of bounded PDF attachments.
  Notes uses the `pdf-preview/v1` capability to supply PDF bytes through
  `nativeui.FilePreview.PDF` and shows the attachment in an owned sheet.
- Win32 screens advertise `pdf-preview/v1` when the Windows PDF APIs are
  available. Attachment sheets offer **Preview PDF**, then show one page at
  a time with **Previous page** and **Next page**. Each page renders off the
  window thread with a 10-second deadline, and closing or changing the
  preview cancels it. See
  [PDF previews on Windows](docs/files-services.md#pdf-previews-on-windows).
- Windows GPU screens can recognize text in one app-owned PNG or JPEG through
  `ocr/v1` when Windows has a recognizer for a profile language. See
  [local text recognition](docs/files-services.md#local-text-recognition-on-windows).
- Windows GPU screens can open the system print dialog for a PDF through
  `print/v1`. Notes offers Print PDF on eligible attachments.
- Win32 screens advertise `print/v1` with the `pdf` operation when the
  Windows print and PDF APIs are available. Notes offers **Print PDF** on
  Win32 attachment sheets and in **More** on the attachment detail; the print
  dialog belongs to the window or sheet that asked. See
  [Print a PDF on Windows](docs/files-services.md#print-a-pdf-on-windows).
- Win32 and Windows GPU screens draw read-only `nativeui.Screen.Progress`
  indicators through `progress/v1`. The Gallery includes a progress demo.
- The Win32 window draws attachment cards, image thumbnails and read-only
  text previews from shared screens and `gofastr.media/v1`. Cards open an
  owned sheet over the current screen and regain focus when it closes.
  Unsupported files show their name, type, size and a preview notice.
- `build` and `run --platform macos|windows --renderer gpu` build a
  `nativeui` app for the GPU window from the same bind package as
  `--renderer native`: a signed `.app` on macOS, `<Exe>.exe` on Windows.
- Win32 and Windows GPU screens can opt into single-file drops for an existing
  import action. Win32 accepts a file on the front pane or open sheet and offers
  Cancel during the copy. Gallery's Files screen uses the same streamed import
  for a drop and for the Open button.
- Win32 and Windows GPU windows handle explicit `nativeui` clipboard writes
  and HTTP(S) links. Go receives the outcome of the copy, clear, or handoff
  to the system URL handler while the editor keeps its draft.
- Win32 and Windows GPU screens can request clipboard text through
  `sharing.ClipboardRead`. The `inspect` command offers a `windows-gpu`
  profile for Windows GPU capabilities.
- Win32 and Windows GPU screens can explicitly read and copy PNG clipboard
  images up to 1 MiB and 2048 pixels per side. Apps can discover image
  operations separately from text. See
  [clipboard images](docs/design/device-services.md#reading-and-copying-clipboard-images).
- Win32 and Windows GPU apps can opt into a notification-area icon with
  `--notification-area-icon`. Its menu opens the window or requests a normal
  close through the app's existing draft and dialog checks. Screens can add
  actions to the menu through `Screen.NotificationAreaMenu`. Notes offers
  Save note.
- The GPU window (`render/desktop`) runs on Linux, drawing with OpenGL in
  an X11 or XWayland window, and `build` and `run --platform linux
  --renderer gpu` build it into a plain `<Exe>` binary. Ebitengine opens
  X11 and OpenGL with `dlopen`, so the build needs no cgo and
  cross-compiles from macOS and Windows. Data goes to
  `$XDG_DATA_HOME/<ID>`; copy and paste use `wl-clipboard`, `xclip` or
  `xsel`. Checked under Xvfb with software OpenGL only. See
  [status](docs/design/status.md#linux-gpu-window).
- On Linux the GPU window publishes its controls over AT-SPI2, so Orca
  and other assistive tools can read and drive them: names, roles,
  states and screen extents, actions on buttons, toggles, menus, tabs
  and rows, text and editable text (refused for read-only fields),
  list and tab selection, slider values, and focus, text, state and
  children-changed events. It is pure Go over
  `github.com/godbus/dbus/v5` (BSD-2-Clause), with no cgo;
  `NO_AT_BRIDGE=1` turns it off. Read and driven through AT-SPI under
  Xvfb; Orca listening: NOT RUN. See
  [status](docs/design/status.md#screen-reader-access-over-at-spi).
- `build` and `run --platform windows --renderer webview` build a WebView
  app package into `<Exe>.exe`, which shows its pages in a Microsoft Edge
  WebView2 window at `https://app.gofastr.invalid`, served by the Go app
  in the same process. The new `render/webview2` package talks to WebView2
  over COM in pure Go, with no cgo and no WebView2Loader.dll, and asks the
  user to install the WebView2 Runtime when it is missing. Ctrl+R reloads,
  Alt+Left and Alt+Right go back and forward, F11 toggles full screen, web
  and mail links open in the default app, and development builds allow
  DevTools. Server-Sent Events reach the page over web messages, because
  WebView2 does not stream an intercepted response. `bridge.js` also
  talks to `window.chrome.webview`. See
  [status](docs/design/status.md#windows-web-host-webview2).
- `build` and `run --platform linux --renderer webview` build a WebView
  app package into `<Exe>`, which shows its pages in a WebKitGTK 6.0
  window at `gofastr://app`, served by the Go app in the same process.
  The new `render/webkitgtk` package opens GTK 4 and WebKitGTK with
  `dlopen` in pure Go, with no cgo, and names the package to install when
  WebKitGTK is missing. Server-Sent Events stream to the page as the app
  sends them, `bridge.js` uses the same message handler as on iOS and
  macOS, reachable from the main frame only, and a redirect answer to a page load lands on its target. The
  header bar shows the page's title with Back and Forward buttons; Ctrl+R
  and F5 reload, Alt+Left and Alt+Right go back and forward, F11 toggles
  full screen, the window follows the desktop's dark style and reopens at
  its last size, web and mail links open in the default app, and
  development builds allow DevTools. Data lives in `$XDG_DATA_HOME/<ID>`.
  See [status](docs/design/status.md#linux-web-host-webkitgtk).
- `desktop.Table` takes `Subtitle` and `Trailing`, which draw each row
  as a two-line list row in the GPU window. The screens window uses them
  for `nativeui` lists: the title over the subtitle, with the metadata at
  the right, instead of a monospace table that cut the subtitle and
  dropped the metadata. `nativeframe.RowView` carries `Subtitle` and
  `Metadata` beside the joined `Detail`.
- `desktop.Field.ReadOnly` makes a text input or area that takes the
  focus, selects, copies and scrolls but refuses typing, input methods,
  cut, paste and deletion; screen readers hear it as read-only. The
  screens window draws a screen's text alone in a pane as a read-only
  area, so a text longer than the window, such as an app's log in the
  devices companion, scrolls instead of being cut off.
- Text areas in the GPU window wrap long lines to their width, at the
  last space that fits, and keep the same text at the top when the
  window is resized. Page Up and Page Down move the caret a page in a
  text area; they did nothing there before.
- `desktop.Scroll` is a vertical scroll area for the GPU window, with a
  scroll bar while its content overflows. The wheel, the trackpad, the
  bar, and Page Up and Page Down scroll it, and Tab or a focus request
  scrolls the focused control into view. The screens window puts forms,
  lists with multiple selection, sheets and presentation options in one,
  so a long form is no longer cut off at the bottom.
- On macOS the GPU window (`render/desktop`) exposes its controls to
  VoiceOver through NSAccessibility, as it already did to Windows UI
  Automation: roles, names, values, screen frames, the focused element,
  press, settable text (not on read-only fields), row and tab selection,
  menus, and notifications when focus, values, selection or the layout
  change. A status line change is announced. The bridge uses the
  Objective-C runtime without cgo. See
  [status](docs/design/status.md#macos-desktop-renderer).
- The GPU screens window shows one screen at a time when it is narrower
  than 840 logical pixels, the Win32 window's list width plus its
  narrowest detail: the list, or the opened item alone with Back. It
  switches layout as the window crosses that width, keeping the open
  item, the picked rows and a field's typing and caret. In a list with
  multiple selection, a narrow window or a sheet gives each row an Open
  button, since picking a row there does not open it.
- The GPU screens window draws toolbar actions with a `nativeui.Icon`,
  Back and More as icon buttons. The label stays the accessible name and
  shows as a tooltip when the pointer rests on the button.
  `desktop.Button` and `desktop.Menu` have a new `Icon` field. The icons
  are 13 Lucide SVG icons (ISC), stroked with Ebitengine's `vector`
  package at the display's scale. See
  [status](docs/design/status.md#nativeui-screens-in-the-gpu-window).
- The GPU screens window, the Windows renderer and the Linux renderer
  advertise `live/v1`. A list whose screen declares `Live` refreshes
  itself while it is on view and no form, sheet or dialog is open: the
  `render/nativeframe` controller watches its data through the runtime
  and reads the list again with the same query when it changes, keeping
  the selection and the scroll position. The status line says "Live
  updates", or "Live updates stopped." with the reason after a failed
  watch.

#### Fixed

- The Mac app shows what an action reports, such as "Launched Chord Harp
  on <phone name>.", under the screen that ran it. Before, only VoiceOver
  said it, so Launch and Install showed no sign of working.
- A Mac dialog that asks for a choice shows why an option is unavailable
  under it, not only in a tooltip.
- The devices companion tries an iPhone action once more when the phone's
  Wi-Fi connection has dropped, and says to unlock the phone when the
  second try fails too, instead of showing devicectl's error. Its device
  screen labels its button Refresh Apps, so it differs from the device
  list's Refresh beside it. A searched list counts "3 of 91 builds", and
  a build that cannot install names its platform in words ("built for the
  iOS Simulator").
- The devices companion shows a started simulator as Ready, like a phone
  that takes installs, and a shut-down one as "Shut down". An app the
  device names only by its ID shows that ID once.
- In the GPU window, the wheel, the scroll bar and Page Up and Page Down
  no longer jump back while a text field in the scrolled form has the
  focus.
- A select in the Win32 and GPU windows lists a disabled option only while
  it is the field's value. A form that reopened from a draft on a
  since-disabled option kept offering it after another was picked.
- On macOS the GPU window could keep showing "Starting…" or an older
  screen when its view changed while it was covered or not yet shown,
  until the next input. It now draws again when it is uncovered.
- In the Win32 window, a presentation whose choices are all destructive
  or disabled, with no way out, made its first destructive choice the
  default button, so Enter chose it. It now opens with no default
  button and the focus on none of them.
- In a wide Win32 window, the first note saved into an empty list closed
  instead of staying open beside the list.
- `nativeframe.Controller.Edit` changed a field the app marked disabled.
- The GPU toolkit centers a single-line input's text in its box, exposes
  a dialog's title to UI Automation once instead of twice, and asks
  Windows for a dark title bar to match its dark theme.
- The GPU window reported a button's and a select's accessible bounds as
  their whole layout cell, which can be much taller than the drawn
  control. They now match the control.
- On macOS, typing into a form while leaving it was on its way kept the
  older buffer's approval and could close the form; the form now stays
  open and says so. Typing after the leave was approved, while the next
  screen opened, now reaches the draft before the form closes.
- The iOS and macOS web hosts close a streamed response's Go request when
  WebKit stops its task, instead of leaving the read blocked.
- iOS apps built with Xcode 27 (the iOS 27 SDK) crashed at launch on iOS 27
  with `EXC_BREAKPOINT` in
  `_UIApplicationEvaluateRuntimeIssueForNoSceneLifecycleAdoption`: iOS 27
  requires the UIScene lifecycle from apps built with its SDK. The generated
  `Info.plist` now declares `UIApplicationSceneManifest`, and both built-in
  hosts create their window in a `SceneDelegate`; deep links arrive through
  the scene's connection options and `scene(_:openURLContexts:)`, and the
  native host checkpoints from `sceneDidEnterBackground`. The UIKit renderer
  adds `makeWindow(scene:)`, which reuses its window when iOS reconnects a
  scene, and `start()`, which the native host calls from
  `didFinishLaunching` so a background launch without a scene (a refresh
  task) still starts the Go backend first. A `--host-template` host must now
  define `SceneDelegate`.
- `build` and `run --platform ios-device` failed every correctly signed
  build with "self-check non-ad-hoc team signature failed": the self-check
  read `codesign -d` from stdout, and `codesign` prints `TeamIdentifier=`
  to stderr. It now reads both.
- `run --platform ios-device` refused a ready iPhone as "not a connected,
  paired iPhone with Developer Mode on" unless another tool had its tunnel
  open. It now requires a paired physical device with Developer Mode on and
  lets `devicectl device install` open the tunnel and mount the developer
  disk image. `doctor --platform ios-device` keeps the stricter check.
- `examples/chordharp` lists the CLI as a module `tool`, so its README
  commands (now `go tool gofastr-native`) build again; `go run` of the CLI
  from that module failed on a missing `go.sum` entry.
- `mobilehost.Host.Stop` waits until no connection to `Config.Data`'s
  database is in use or still opening, and returns an error naming them
  if its context ends first. `sql.DB.Close` does not wait for those
  connections, and GoFastr's erasure-retention sweep runs a query on a
  goroutine the app's shutdown does not join. A sweep that opened its
  connection after Stop could create `app.db` again in a data directory
  the caller was deleting.

#### Changed

- **BREAKING:** `go.mod` requires gofastr v0.100.0, which requires
  chromedp v0.24.3 and cdproto v0.161.1. A module that imports
  `browsersim` builds with those versions, so its own chromedp code must
  move to the new API: `chromedp.Do` runs steps, `chromedp.Run` returns
  one value, selectors are typed and protocol commands go through
  `chromedp.Call` (see chromedp's `docs/MIGRATION.md`). `browsersim`
  behaves as before. Chrome now starts over a pipe, so the 60-second
  websocket start allowances are gone, and a visible window keeps its
  phone size.
- The Android SQLite overlay in `build --platform android` accepts
  `modernc.org/libc` v1.80.1, which gofastr v0.100.0 requires. Its new
  syscall entry point, the retry loop of the sleep syscalls, issues only
  `nanosleep` and `clock_nanosleep`, which the overlay passes through
  unchanged.
- `go run ./cmd/gofastr-devices` opens the companion's `nativeui` screens
  (`devicesnative`) in the GPU window instead of a separate hand-built
  window, so there is one companion, and it runs from source on Windows
  and Linux as well as macOS. Its Devices tab opens a device's apps and an
  app's actions as screens rather than Apps and Log tabs. Refresh keeps the
  apps already read, so a read that fails still lists them.
- The CLI reads devices through the new `internal/devicekit` package, which
  also lists simulators, Android devices and the apps on each. It reads
  Xcode 27's `devicectl` `properties` block, falling back to the deprecated
  blocks Xcode 27 still writes, so it keeps working when a later Xcode drops
  them. `doctor --platform ios-device` prints each device as `kind=`,
  `paired=` and `tunnel=` instead of `pairing=`.
- Text inputs and text areas in the GPU window use the window's
  proportional font, Go Regular, in place of Go Mono. The caret,
  selection, clicks, scrolling and the input method's caret rectangle
  are measured in it. Up and Down in a text area keep the caret's x
  position instead of its character count. The new `Field.Mono` keeps
  the monospaced font for code or logs.
- The Windows renderer's controller and screen mapping moved to
  `render/nativeframe`, so other desktop renderers can draw the same
  frames. `nativeframe.NewController` takes a `Renderer` (its name in
  `hello`, a label for messages, and its capabilities), and frames carry
  `nativeui.Icon` values in place of Segoe glyphs; `render/windows` maps
  them. `windows.App` is now an alias of `nativeframe.App`.

## v0.3.0 (2026-12-07)

### Phone apps (`gofastr-native`)

#### Added

- `--platform android-device` for `run`, `dev`, `build` and `doctor`. It
  builds the same APK as `android-emu`, but `run` and `dev` install only on an
  attached phone and never boot an emulator. `doctor --platform
  android-device` does not require the emulator or an AVD; it lists attached
  devices and requires a phone that has allowed USB debugging. See
  [Android phones](docs/running-on-devices.md#android-phones). Install and
  launch on a physical phone: NOT RUN; unit tests and dry runs only.
- `share --file <app.apk|app.ipa>` serves one built app to phones on the
  local network: a download page behind a random-token URL, printed with a
  terminal QR code, stopping after `--for` (default 30 minutes). IPAs need
  HTTPS (`--tls-cert`/`--tls-key` or `--base-url`) and get an over-the-air
  install manifest. See
  [Sharing a build over the local network](docs/running-on-devices.md#sharing-a-build-over-the-local-network).
  Download and install on an Android phone and over-the-air install on an
  iPhone: NOT RUN.
- iOS-only `extension/arkit` ARKit component: world tracking, horizontal and
  vertical plane detection, coaching, built-in primitives fixed in space or
  placed by tapping a surface, keyed object navigation, reset, and a gallery
  AR scene. A `GOFASTR_AR_FIXTURE` simulator scene drives XCUITest; device
  tracking and camera permission UX are NOT RUN.
- Native Android adds `ar/v1` and the typed `device/ar` package for checking
  AR availability without the camera and placing one session-local anchor.
  The `--arcore-aar` build flag opts in to the pinned Google ARCore SDK, which
  is subject to the Google APIs and ARCore Additional Terms of Service. See
  [Android AR setup and terms](docs/android-ar.md).
  **NOT RUN:** Place → Cancel on API 34 (ARCore could not open the emulator
  camera), successful emulator plane detection and anchor placement,
  physical-device AR acceptance, and building a combined Firebase + ARCore APK.

#### Changed

- Requires gofastr v0.99.0 and Go 1.27.4. GoFastr v0.99.0's default
  Content-Security-Policy requires Trusted Types, so a page that keeps it
  throws when a script hands a plain string to `innerHTML` or another HTML or
  script sink. The WebView renderer's live refresh now passes the screen
  markup it reads again through the runtime's `gofastr` policy, and
  `internal/repocheck` runs GoFastr's Trusted Types sink check over every
  JavaScript file in the repository. The policy is not widened: no other
  policy name is allowed. Hosts that set their own `ContentSecurityPolicy`
  (`render/webview/webhost`, the Notes screens and Capture examples) send it
  unchanged, without Trusted Types.
- Android `run` and `dev` print the fix for a device adb lists as
  `unauthorized`, `offline` or `no permissions`, and explain the
  install failures with a known cause (signing key mismatch, version
  downgrade, ABI, minimum Android version, install over USB blocked, storage),
  in debug and release builds. With `android-emu`, no `--device` and several
  devices attached, `run` names the one it chose (`android-device` asks for
  `--device` instead).
- `doctor --devices` warns about attached phones adb cannot use and lists a
  booting emulator as booting.
- `gofastr-native` treats SIGTERM (from `timeout`, `kill` or a service
  manager) and SIGHUP (the terminal closed) like Ctrl-C: the running command
  is cancelled and cleans up, and `share` deletes its private copy. A signal
  the process was started ignoring, such as SIGHUP under `nohup`, stays
  ignored. `share` ignores SIGPIPE, so Ctrl-C on `share | tee log` no longer
  kills it before the copy is deleted; when nothing reads its output any
  more, it stops at its next line of output and exits with status 1.
- Native Android photo capture now requests `CAMERA` before launching the
  system camera if the app declares the permission and it is not granted.
  Photo capture in apps that do not declare `CAMERA` does not request it.
- Dependency updates: `pion/webrtc/v4` v4.2.29, `pion/interceptor` v0.1.53,
  and `golang.org/x/image`, `x/mod`, `x/sys` and `x/text`. `chromedp` stays at
  v0.15.1.

Tested with Go tests, the WebView Node tests, iOS simulator UI tests for the
ARKit fixture scene, and Android emulator runs where an entry says so. An
API 30 emulator ran Place → Cancel for Android AR; on API 34 ARCore could not
open the emulator camera. `android-device`, `share` and AR had no physical
phone run: nothing in this release ran on a physical phone.

### Desktop apps (`gofastr-native`)

#### Added

- The `render/desktop` GPU renderer runs on macOS with Metal. Copy, cut,
  paste and select all use Cmd, and the clipboard goes through `pbcopy` and
  `pbpaste`, so no cgo is needed. Call `Run` or `App.Run` from the main
  goroutine. Not on macOS: VoiceOver, the Win32 native controls
  (`Host.NativeControls` returns an error) and a native menu bar. Input
  method (IME) text entry on macOS: NOT RUN. Log Explorer runs on macOS.
  `GOFASTR_DESKTOP_GPU_TEST=1` runs a Metal window check there.
- `desktop.Draw(key, Surface)`: a custom-drawn node that also receives
  pointer press, drag and release events in local coordinates, keeping
  them through a drag that leaves it.
- `desktop.Slider(key, Range)`: a horizontal slider with an optional label,
  step rounding, click and drag, and arrow, Home and End keys. Windows UI
  Automation exposes it with the slider control type; the RangeValue
  pattern is not implemented.
- `View.Animate` redraws every display refresh while true, so paint
  callbacks can follow moving state such as a playhead without rebuilding
  the view.
- `render/desktop/waveform` draws a min/max summary with a playhead as a
  Surface and seeks on press and drag. Eight 55,000-bucket waveforms with a
  moving playhead measured 2.4-2.5 ms p50 and 2.9-3.3 ms p99 Update+Draw CPU
  time per frame at 120 Hz on an Apple silicon Mac
  (`GOFASTR_DESKTOP_GPU_TEST=1 go test ./render/desktop/waveform`).
- `desktop.RunInstrumented` builds on macOS.
- `device/audio/multitrack` plays several 16-bit PCM WAV tracks of one
  recording in sync. The mixer is pure Go and needs no sound device in tests.
  It mixes to stereo float32, keeps tracks in memory as int16 (about 53 MB
  per five-minute stereo track at 44.1 kHz), and pads shorter tracks with
  silence. Gain, mute and solo ramp over 10 ms; play, pause and seek fade
  over 5 ms. `Position` follows an output's `Clock` so a playhead matches
  what is heard. `Peaks` keeps a min/max per 256 frames for waveform drawing.
- `device/audio/multitrack/ebitenout` plays a mixer through Ebitengine audio
  (Core Audio on macOS, WASAPI on Windows, no cgo) and drives its `Position`.
  Ebitengine opens the device once its game loop runs, so audio starts with a
  window. Adds `github.com/ebitengine/oto/v3` (Apache-2.0) and
  `github.com/jfreymuth/pulse` (MIT). A mixer takes one output at a time.
  Windows: NOT RUN.
- `examples/stems/cmd/playstems` plays WAV stems in a small window with
  keyboard transport, mute, solo and gain. `-check 4s` plays muted and
  reports playhead drift against the wall clock.
- `examples/stems/cmd/stems` plays WAV stems in a desktop window: a waveform
  per track with a shared playhead, Mute and Solo checkboxes, a Gain slider,
  and seeking by pressing or dragging a waveform.

#### Internal

- CI vets the root module for macOS and Windows from Linux, runs the audio
  tests under the race detector, and runs `go test ./render/desktop/...` on a
  macOS runner. Dependabot opens weekly updates for Go modules and Actions.

Tested on an Apple silicon Mac: the macOS renderer, Log Explorer, the
waveform benchmark above, `playstems -check 4s` with four 316 s 16-bit stereo
stems (playhead drift -4 ms over 3.4 s), and `stems` drawing four waveforms
with a moving playhead. NOT RUN: any Windows run of the audio output or the
stems examples, listening for clicks on speakers, seeking with a real mouse
in `stems`, VoiceOver, and IME text entry on macOS.

### Terminal apps (`tui`)

- No API changes. Requires `golang.org/x/image` v0.48.0 and
  `golang.org/x/sys` v0.50.0.

## v0.2.0 (2026-12-02)

v0.1.0 was prepared but never tagged, so this is the first release after
v0.0.1 that a module can require. It includes every change listed under
v0.1.0 below.

### Phone apps (`gofastr-native`)

#### Changed (breaking for extension libraries)

- Extension adapters target **adapter API 2**, declared as `"api": 2` in
  `gofastr-native.extension.json`. A manifest without `"api"` (API 1, what
  v0.0.1 generated) is rejected with a message naming the library and the
  supported range, by registration, `extension check` and `build`. See
  "Migrating from API 1" in [the extension API reference](docs/extension-api.md).
- Android extension factories receive `dev.gofastr.nativeui.ExtensionHost`
  instead of `GofastrActivity`. `ExtensionHost` is the supported renderer
  surface: threads, `choose`, `capturePhoto`, permissions, bounded reads,
  documents and appearance. Library Java may live in its own package; name the
  factory (and any Android service) with a qualified class.
- A library that serves a core capability (`photos/v1`, `camera/v1`,
  `scanner/v1`) must list it in the manifest's new `replaces` field.
  `extension/barcode` is now a `service` extension that replaces `scanner/v1`.
- `extension init` derives the Go package from `--out` (or `--package`) and
  the Swift type and Java class from `--name` (`acme.badge/v1` becomes
  `AcmeBadgeV1Component` in Java package `acme.badge.v1`), and refuses a
  module that does not require gofastr-native.
- `internal/browsersim` is now the public `browsersim` package.

#### Added

- `nativeui` plugins. A `nativeui.Plugin` (`Name` and `Init(*Builder)`) adds
  screens, attaches actions, continuations and screen decorations to routes
  it does not own, wraps every action with middleware, runs start and stop
  hooks in dependency order, and selects the native extensions it needs.
  `nativeui.Build` assembles an app from its routes and plugins and reports
  conflicts by owner; `App.Start` and `App.Stop` run the hooks.
  `gofastr-native plugin init` scaffolds a plugin with a test, and apps made
  by `init` list plugins in `screens/plugins.go`. See [plugins](docs/plugins.md).
- `service` extensions: a library adds a device service with a typed, bounded
  JSON request and result, sent with `nativeui.ServiceRequest.Extension` and
  read from `ServiceResult.Extension` after the library's `AcceptService`
  checks it. Adapters for native Android, the WebView and UIKit;
  `extension init --kind service` scaffolds a working time zone and locale
  reader. The UIKit side has not been compiled yet (no macOS run).
- `extension check` checks both the iOS and Android dependency graphs, the
  adapter API version, core capability use, the Swift and Java factory
  declarations and, with Node, the WebView registration. `--java` compiles a
  library's Java against the Android SDK and renderer and reports errors
  against the library's own files.
- `extension/extensiontest.Check`, `extension/extensionlint` and
  `nativeui/nativeuitest` let a library test its contract and its results
  through the real runtime with `go test`.
- `render/webview/webhost` hosts any nativeui app in the WebView renderer, and
  apps made by `init` get a `cmd/preview` command that shows it in Chromium.
- WebView registration errors name the library, its script and the problem.
- `build` stops before compiling when the bind package does not export the
  selected renderer's API and names the renderer it does serve.
- Docs: [writing an extension in your own module](docs/extension-walkthrough.md),
  [the extension API reference](docs/extension-api.md) and
  [publishing an extension](docs/extension-publishing.md).

- Opt-in Android remote push through Firebase Cloud Messaging, built with
  `--push-config` and `--push-libraries` (the owner downloads the pinned
  Firebase libraries with `push-libraries` under Google's terms). It uses the
  same `device/push` contract as iOS APNs: `push.State` gains `Provider`
  (`apns` or `fcm`), and Go rejects a token without one. Android also keeps
  received messages in a private inbox read with `next` and settled with
  `acknowledge`; iOS reports those two operations unsupported. Taps on both
  platforms open the `gofastr.route` payload key. Delivery through Firebase
  servers is NOT RUN.
- iOS-only `extension/maps` MapKit component with keyed pins, callout navigation,
  optional user location, a gallery screen and `--location --location-usage`
  opt-in purpose text.
- The native Android renderer serves `contacts/v1` through the system phone
  or email row picker, without `READ_CONTACTS`: single selection of one
  `phone` or `email` field, with the display name in `GivenName`. Other
  contact requests settle as `unsupported`. Gallery's Device tab has a
  Choose contact demo, and `scripts/android_smoke.py --contacts` drives it on
  an emulator.
- Typed foreground iOS location services in `device/location`: permission
  status, when-in-use authorization, current position and bounded tracking.
  Native builds opt in with `--location --location-usage`; no background
  modes or always-permission prompts are added. The device-features demo
  displays the results. Automated iOS 26.5 simulator UI acceptance covers
  pregranted permission and simulated current/tracking coordinates.
  First-use prompts, physical GPS and physical-device acceptance are NOT RUN.
- Native Android implements the same `device/location` contract and
  `location/v1` capability: status, authorize, current position and bounded
  tracking through `LocationManager`, opted in with `--location`
  (`--location-usage` is optional on Android). The manifest gains coarse and
  fine location only, never background location. Reads are cancelled when the
  activity pauses, except while the permission dialog is showing. SDK compile
  tests cover the adapter; emulator and physical-device runs are NOT RUN.
- Android calendar event editor through `device/calendar` and `calendar/v1`:
  a new `edit` operation opens the system calendar editor prefilled with the
  event. Android supports only `edit`; closing the editor does not confirm
  saving, so the result carries no event identifier. The iOS EventKit
  adapter and the WebView adapter report `edit` as unsupported. Gallery and
  Notes gain "Add to calendar" actions.
- Native Android text-to-speech and single-utterance speech recognition in
  `device/speech`, with `text-to-speech/v1` and `speech-recognition/v1`
  capabilities. Recognition needs `--microphone-usage` and an installed
  recognition provider, and returns one bounded transcript. Both operations
  are cancelled when the app is backgrounded. The runtime refuses speech
  requests from UIKit and WebView renderers. `examples/speech/speechnative`
  demonstrates both. Audible playback and live transcription on a device are
  NOT RUN.
- Snapshot-only device and battery reads in `device/deviceinfo`
  (`deviceinfo/v1`). Native Android implements them with no permission or
  build flag; iOS and WebView return unsupported and do not advertise the
  capability. The device-features demo has a Device and battery screen.
  Physical-device acceptance is NOT RUN.
- Native Android `open-url/v1` service (`ServiceRequest.OpenURL`,
  `device/links`) that hands an HTTP(S) URL to Android's handler, and
  opt-in verified Android App Links through `--app-link-hosts`. Inbound
  links for listed hosts open the matching Go screen. iOS does not
  implement `open-url/v1`. `scripts/android_links_smoke.py` drives them on
  an emulator; live Digital Asset Links verification is NOT RUN.
- Android `scanner/v1` through the opt-in `extension/barcode` adapter. The
  `ServiceRequest.Scan` that opens the iOS camera sheet asks Android for a
  camera photo or a selected image, which Go decodes offline with gozxing
  (MIT, a port of Apache-2.0 ZXing). Android reads QR, Data Matrix, EAN-13,
  EAN-8, UPC-E, Code 128, Code 93, Code 39 and ITF-14; PDF417 and Aztec
  report unsupported. Emulator and hardware acceptance are NOT RUN.
- Android adapter for `device/refresh` background refresh: `--background-refresh`
  now builds for the native Android renderer too. The bound package's
  `BackgroundRefresh` runs from one persisted periodic JobScheduler job, in a
  process with or without an activity. SDK compile and CLI tests pass; an
  Android emulator run of this adapter is NOT RUN.

#### Fixed

- WebView extension components outside a form now sit in the screen's
  side gutter instead of touching the screen edge.
- Java compile errors during `build` name the extension library each copied
  file came from.

#### Internal

- De-duplicated production and test code with no intended behavior change:
  one atomic private-file write and bounded-text predicates shared via
  `internal/privatefile` and `internal/uitext`; one WAV test fixture via
  `internal/fixtures`; one foreground-presented guard in `nativeui`;
  shared Swift helpers in the UIKit renderer (stack-view reconcile,
  stale-instance close, unsupported-capability failure, foreground
  coordinator); a shared bounded stream read and action menu in the
  Android renderer; shared modal-dialog and base64 helpers across the
  WebView renderer's modules; and consolidated Swift-compile, simulator
  and app-boot test harnesses in `render/ios`, `internal/simtest`,
  `examples/notes/notesnative` and `cmd/gofastr-native`.
  Two small deviations: `notesbackup.Stage` now discards its staging
  token when the final directory sync fails (callers already ignored
  it on error), and every executable Swift check in `render/ios` now
  shares one 90-second compile-and-run deadline instead of only the
  reliability check having one.

Tested with Go tests, the WebView Node tests, `javac` against the Android SDK,
Android emulator runs where an entry says so, the iOS 26.5 simulator where an
entry says so, and the Chromium phone simulator. Extension adapters built for
adapter API 2 were checked from a separate module through a native Android
APK build and a Chromium preview. The new UIKit service-extension code has
not been compiled. Nothing in this release ran on a physical phone.

### Terminal apps (`tui`)

- `widget.SurfaceBox` is exported; it was private.

## v0.1.0 (2026-11-18, not tagged)

Prepared but never tagged or published. Its changes first ship in v0.2.0.

### Phone apps (`gofastr-native`)

- `extension/capture` records and streams Android camera video with GPS,
  camera direction and acceleration. The native renderer's adapter runs in a
  foreground service and keeps recording in the background; the WebView
  adapter uses WebCodecs and pauses there. `whip.Publish` streams over WHIP.
  Recordings are split into segment files, with loop recording under a
  storage budget, locks by hand, from the notification or on an impact, and
  recovery of recordings whose process died. Checked on one Android 14
  emulator only. See [video capture](docs/capture.md).
- `examples/capture` exercises capture on both renderers, and
  `examples/dashcam` is a dash cam with loop recording, impact locks and a
  locked clips list.
- Showing or hiding the camera preview during a recording rebuilds the
  camera session, which leaves the recording without frames for 170 to
  250 ms on the emulator. Leaving the app and coming back costs two such
  pauses.
- Compiled extensions can ask for runtime permissions through
  `GofastrActivity.requestExtensionPermissions`. The answer reaches the
  extension even when Android recreates the activity while the dialog is
  open.
- `whip.Publish` adds a dependency on Pion WebRTC (MIT).
- The Android renderer no longer detaches the visible screen on each live
  refresh. Before, a camera preview on a live screen went black because its
  surface was recreated every update.
- `examples/capture` no longer reloads its Recordings screen nonstop: the
  screen's live version now matches the one its watch compares.
- `examples/chordharp` plays on iOS. The UIKit view draws the same grid,
  strumplate and rhythm bar as the Android view, follows the same touch
  rules (momentary pads, Latch, strums that pluck every zone crossed,
  repeating tempo buttons), and plays the Go synthesizer through an audio
  queue. VoiceOver reaches the bar's controls by name and can play the
  pads and strumplate directly. Checked on the iOS 26.5 simulator in
  portrait with one finger. Not yet checked: landscape, multi-touch,
  VoiceOver itself, the sound by ear, and a physical iPhone.


Capture ran on one Android 14 x86-64 emulator with its virtual scene camera
and simulated GPS and sensors, and the WebView adapter also ran in headless
Chromium. Nothing in this release ran on a physical phone or a real camera.
Paths covered by Go tests or code review only: a second Start while the
device still runs a replaced session, a permission answer after the activity
is recreated, storage write failures on the device, and late audio or camera
callbacks. See [video capture](docs/capture.md) for the full list.

### Terminal apps (`tui`)

No changes. Tagged with the phone module, as every release is.

## v0.0.1 (2026-11-08)

The first tagged release of both modules.

### Phone apps (`gofastr-native`)

- `nativeui`: screens, routes and actions defined in Go, with a runtime that
  owns drafts, saves, presentations and paging. Apps write no Swift, Java,
  HTML or CSS.
- Renderers for UIKit (`render/ios`), Android views (`render/android`) and a
  WebView (`render/webview`), all drawing the same definitions.
- Typed device services: audio, files, notifications, photos, secure storage,
  incoming shares, sharing and widgets.
- `extension`: an API for libraries that add a screen component or device
  adapter, with the built-in `media` and `photos` extensions.
- `mobilehost`: runs an existing GoFastr web app inside the phone app over an
  in-memory listener, or as a service-only host with no transport.
- The `gofastr-native` CLI: `doctor`, `init`, `dev`, `build`, `run`,
  `inspect` and `extension`. It builds with the platforms' command-line tools
  (gomobile, aapt2, apksigner, swiftc, codesign), without an Xcode project or
  Gradle. Release builds sign APKs, AABs and IPAs with keys you supply and
  write `release-report.json`.
- Examples: `starter`, `notes`, `gallery`, `devicefeatures` and `chordharp`.
- Requires gofastr v0.96.0.

Tested on the iOS 26.5 simulator, Android emulators and the Chromium phone
simulator. Not yet run on a physical iPhone or Android phone. See
[docs/design/status.md](docs/design/status.md) for what is and is not
verified.

### Terminal apps (`tui`)

- Raw mode and input decoding for Unix and Windows terminals, including
  bracketed paste, mouse, key repeat and a startup capability probe.
- A diffing cell renderer with an image layer (kitty, iTerm2 and Sixel).
- Unicode 17.0.0 grapheme and width tables (`tui/uni`).
- Layout, a retained view tree, focus handling and an app event loop.
- Widgets: text, inputs and text areas, buttons, lists, tables, tabs, scroll
  and split views, dialogs, notifications and images.
- An in-memory VT emulator for tests (`tui/vt`).
- Demos: `tui-demo` and `netmon`.

Tested against the VT emulator and real ptys on macOS. On Windows it builds
and passes vet but has not been run.

### Repository

- `internal/repocheck` runs with `go test ./...` and fails on local paths,
  tool names, credentials, stale release claims, uncredited third-party
  notices and module layout mistakes.
- `go run ./internal/release check vX.Y.Z` checks a release from a fresh clone,
  including dependency licenses. `publish vX.Y.Z` tags both modules from
  `main` after CI passes, pushes the tags, creates the GitHub release and
  checks the module proxy. See [RELEASING.md](RELEASING.md).
- `scripts/hooks/pre-commit` runs the repocheck test before each commit.
- CI on Linux runs tidy, gofmt, vet and tests for each module, and the WebView
  Node tests, on pull requests and pushes to `main`.
