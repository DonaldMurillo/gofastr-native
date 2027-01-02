# Shared native device features

[Network status](network-status.md) provides snapshots on native Android and
UIKit. On Android, enable `--network-status` for snapshots and foreground
change subscriptions. The device-features demo shows the latest observed status
when you open the Network status screen.

Share-in, secure storage with biometric authentication, and home-screen widgets
use the same Go contracts on Android and iOS. The app authors requests and
handles typed outcomes in `nativeui.Route.Services`. The platform adapters own
OS prompts, storage, intents, and extension processes. All three are opt-in.

| Feature | Go request | Android adapter | iOS adapter |
| --- | --- | --- | --- |
| Device and battery information | `ServiceRequest.DeviceInfo`, `AppEvents.SubscribeBattery` | Build metadata, battery snapshots and foreground changes | Device and battery snapshots |
| Locale and time zone | `deviceinfo.ReadLocale`, `AppEvents.SubscribeLocale` | Activity language and system time zone snapshots and foreground changes | Unavailable |
| [Thermal status](deviceinfo.md#thermal-status-on-android) | `deviceinfo.ReadThermal`, `AppEvents.SubscribeThermal` | Pressure snapshot and foreground changes on API 29 and later | Unavailable |
| Keep-awake | `ServiceRequest.KeepAwake` | [Foreground window flag](android.md#keep-awake) (`keep-awake/v1`) | [`UIApplication.isIdleTimerDisabled`](../render/ios/docs/services.md#keep-awake) (`keep-awake/v1`, UIKit only) |
| Status-bar icons | `ServiceRequest.StatusBar` | [Foreground screen override](android.md#status-bar-appearance) (`status-bar/v1`) | [`preferredStatusBarStyle` hierarchy](../render/ios/docs/services.md#status-bar-appearance) (`status-bar/v1`, UIKit only) |
| Display / window brightness | `ServiceRequest.Brightness` | Window-scoped `LayoutParams.screenBrightness` (`window-brightness/v1`) | Display-wide [`UIWindowScene.screen.brightness`](../render/ios/docs/services.md#display-brightness) (`window-brightness/v1`, UIKit only, full-screen scenes with user-change preservation) |
| [Foreground video playback](video.md) | `Screen.Video` (`device/video`) | `MediaPlayer` + `SurfaceView` (`video/v1`: `play-local`, `play-stream`, `seek`, opt-in `picture-in-picture`) | [`AVPlayerViewController` + `AVPlayer`](../render/ios/docs/services.md#foreground-video-playback) (`video/v1`: `play-local`, `play-stream`, `seek`, UIKit only) |
| Media controls | `ServiceRequest.MediaControls`, `AppEvents.SubscribeMediaControls` | [MediaSession and foreground playback service](android.md#background-audio-and-media-controls) (`--android-background-audio`, `media-controls/v1`) | [`MPNowPlayingInfoCenter` and `MPRemoteCommandCenter`](../render/ios/docs/services.md#media-controls) (`media-controls/v1`, UIKit only; `BackgroundAudio` requires `UIBackgroundModes` `audio`) |
| Store review | `ServiceRequest.StoreReview` | [Foreground store handoff](store-review.md) when an app store is installed (`store-review/v1`) | `SKStoreReviewController` [foreground handoff](store-review.md) (`store-review/v1`, UIKit only) |
| In-app browser | `ServiceRequest.Browser` | [Custom Tabs](android.md#in-app-browsing) when a provider is installed (`browser/v1`) | SFSafariViewController (`browser/v1`) |
| Open web URL in another app | `ServiceRequest.OpenURL` | `ACTION_VIEW` handoff (`open-url/v1`), see [Android](android.md#opening-web-urls-and-receiving-android-app-links) | `UIApplication.open` completion (`open-url/v1`), see [iOS](ios-web-links.md) |
| Mail and message composers, dialer | `ServiceRequest.Handoff` | [`mail`, `sms`, `dial`](android.md#composers-and-dialer) per installed app (`system-handoff/v1`) | [`mail`, `sms`, `dial`](../render/ios/docs/services.md#composers-and-dialer) per installed app (`system-handoff/v1`, UIKit only) |
| Receive shares | `ServiceRequest.IncomingShare` | SEND intents and a private inbox | Share extension and App Group inbox |
| Secrets and authentication | `ServiceRequest.SecureStorage` | Keystore AES-GCM and BiometricPrompt | Keychain and LocalAuthentication |
| [Passkeys](passkeys.md) | `ServiceRequest.Passkey` | Opt-in platform `CredentialManager` (`passkeys/v1`, `create` and `sign-in`) on API 34+ with `--android-passkeys-rp-id` | Unavailable |
| Home-screen summary | `ServiceRequest.Widget` | AppWidgetProvider and RemoteViews | WidgetKit extension and App Group snapshot |
| Foreground location | `ServiceRequest.Location` | LocationManager, coarse/fine runtime permission, bounded updates | CoreLocation, when-in-use authorization, bounded updates |
| [Foreground motion sensors](motion.md) | `AppEvents.SubscribeAccelerometer`, `SubscribeGyroscope`, `SubscribeCompass`, `SubscribeBarometer`, `SubscribeSteps` | `SensorManager` (`motion/v1`, opt-in `steps` via `--android-steps`) | `CoreMotion` (`motion/v1`, UIKit only; `CMMotionManager` plus opt-in `CMAltimeter`/`CMPedometer` via `--ios-motion-usage`) |
| App orientation | `ServiceRequest.Orientation` | [Foreground activity preference](android.md#app-orientation) | [`UIWindowScene` geometry preferences](../render/ios/docs/services.md#screen-orientation) (`screen-orientation/v1`, UIKit only, iOS 16+) |
| Barcode scanner | `ServiceRequest.Scan` | Live, still camera or selected image via opt-in `extension/barcode` | Live AVFoundation or Photos picker with Vision, see [scanner](scanner.md) |
| Network status | `ServiceRequest.Network`, `AppEvents.SubscribeNetwork` | ConnectivityManager snapshots and foreground changes with `--network-status` | One-shot snapshot (`network/v1`) |
| Calendar events | `ServiceRequest.Calendar` | System editor with an unknown save outcome | EventKitUI editor and EventKit store operations (`--calendar`), see [calendar events](calendar-events.md) |
| Remote push | `ServiceRequest.Push` | Firebase Cloud Messaging and a private inbox (`--push-config`, `--push-libraries`) | APNs registration and tap routing (`--push`); no inbox |
| Repeating local reminders | `ServiceRequest.Notification` (`Repeat`) | [Inexact fixed-interval alarms](android.md#local-reminders) (`repeating-notifications/v1`) | Repeating [`UNCalendarNotificationTrigger`](../render/ios/docs/services.md#reminders-actions-inline-replies-and-badge-counts) (`repeating-notifications/v1`, UIKit only, next matching local occurrence) |
| [Speech and offline limits](speech.md#processing-policy) | `ServiceRequest.Speech` | TextToSpeech and one-utterance SpeechRecognizer; [local voices and language packs](speech.md#android) | AVSpeechSynthesizer and one-utterance SFSpeechRecognizer; [purpose strings and local assets](speech.md#uikit) |
| [NFC NDEF tags](nfc.md) | `ServiceRequest.NFC` | Foreground `NfcAdapter.enableReaderMode` (`--android-nfc`, `read-ndef` and `write-ndef`) | Foreground `CoreNFC` `NFCNDEFReaderSession` (`--ios-nfc --ios-nfc-usage`, UIKit only, `read-ndef` and `write-ndef`) |
| Background refresh | `ServiceRequest.Refresh` | Periodic JobScheduler job; see [background refresh](background-refresh.md) | BGAppRefreshTask |
| Named background jobs | `ServiceRequest.BackgroundJob` | Named one-shot and periodic JobScheduler jobs (`--android-background-jobs`); see [named jobs](background-refresh.md#named-jobs-on-android) | Named one-shot `BGTaskScheduler` jobs (`--ios-background-jobs`, `BGAppRefreshTaskRequest`/`BGProcessingTaskRequest`, UIKit only; `periodic` and `unmetered` report `unsupported`); see [named jobs on iOS](background-refresh.md#named-jobs-on-ios) |
| Bluetooth LE discovery and GATT | `ServiceRequest.BluetoothLE` (`scan`, `connect`, `disconnect`, `read`, `write`, `read-notifications`) | [Core BLE scanner and GATT](android.md#bluetooth-le-discovery) on Android 12+ (`--bluetooth-le`, `bluetooth-le/v1`, `bluetooth-le-gatt/v1`) | [CoreBluetooth `CBCentralManager` and `CBPeripheral`](../render/ios/docs/services.md#bluetooth-le) (`--bluetooth-le --bluetooth-usage`, `bluetooth-le/v1`, `bluetooth-le-gatt/v1`, UIKit only) |

On Windows, the Win32 and GPU renderers support `text-to-speech/v1` (`speak`)
when a SAPI5 voice is available. See [Windows speech](speech.md#windows-win32-and-gpu).

[Device and battery information](deviceinfo.md) requires no opt-in or permission
on Android, UIKit, Win32, or Windows GPU. The demo offers Device info and
Battery snapshot actions, plus Locale and Keep-awake where advertised. WebView
reports `deviceinfo/v1` as unsupported unless the generated Android WebView host
supplies native snapshots.

[Location](location.md) is an additional opt-in service on iOS and Android.
Build the demo with `--location --location-usage "Show nearby places in the foreground."`
to enable its Location section (`--location-usage` is required on iOS and
optional on Android). It reports permission, current position and up to five
samples over five seconds; it never requests background access.
The other three features remain shared across Android and iOS.

The browser is a user-initiated service in `device/browser`. It accepts
bounded absolute HTTP(S) URLs without credentials. Dismissal reports
`completed` and carries no page data. UIKit supports Reader mode and
Done/Close/Cancel labels. Android uses the provider's toolbar and ignores
both options. WebView reports the service unavailable.
`ServiceRequest.OpenURL` (`device/links`) is the separate external handoff:
it accepts only URLs the browser service would accept, plus stricter host and
port checks, and is implemented on native Android and iOS.
Try **About → Open docs** or open docs from a draft in the native Starter example. See the
[UIKit service notes](../render/ios/docs/services.md#in-app-browser).

The same Go-only share-in, storage and widgets demo runs on both platforms:

```powershell
go run ./cmd/gofastr-native build --platform android-emu --renderer native --pkg ./examples/devicefeatures/featuresnative --receive-shares --secure-storage --biometric-usage 'Authenticate to use the demo secret.' --widgets --url-scheme gofastr-features --out dist/mobile/device-features
```

On a Mac, use `--platform ios-sim` and add
`--app-group group.dev.example.devicefeatures`. The CLI compiles and embeds the
share and WidgetKit executables separately under `PlugIns/*.appex`, with a shared
App Group entitlement. Neither extension links the Go runtime. The host's
Keychain group stays private to the host. App Group names must match the
registered group and provisioning profiles for a physical device. The current
CLI builds simulator apps with ad-hoc signing; physical signing is still a
separate release step. A simulator app's Keychain group, App Group, push and
Associated Domains entitlements are linked into its executable, not claimed by
the signature: macOS does not start an ad hoc signed app that claims a Keychain
group.

The demo reviews or discards incoming shares. It does not import them into Notes.
For an app import, save using the stable incoming identifier for deduplication,
then acknowledge it in a separate service. A repeated read is intentionally safe.

The secure demo uses fixed test bytes and displays only the byte count.
Biometric authentication does not encrypt an existing database. Android
device-protected storage works from API 24; crypto-bound biometric operations
require API 28 or newer. No passcode fallback releases a biometric secret.

Widgets display only explicitly published public snapshots. Add the widget
through the system launcher/gallery after publishing. Updating the stored
snapshot requests a system reload; the completion does not prove that the OS
has displayed it. Clear the snapshot when signing out or removing its content.

Push uses one `device/push` contract on both platforms. `State.Provider` says
whether APNs or FCM issued the token. Android push needs a Firebase project and
libraries the owner downloads under Google's terms, and keeps received messages
in an inbox the demo's Push notifications screen reads and acknowledges. iOS
has no inbox and reports `next` and `acknowledge` unsupported. See
[push notifications](push.md).

See [share-in](share-in.md), [secure storage](secure-storage.md), and
[widgets](widgets.md) for bounds, platform behavior, and validation gates.

[Background refresh](background-refresh.md) runs the bound package's
`BackgroundRefresh` periodically on both platforms. Add `--background-refresh`
to the demo build above; that page has the iOS command. The Background refresh
screen shows when the last run wrote its timestamp; scheduling alone does not
prove that a run happened.

## Acceptance

`scripts/android_features_smoke.py` builds a small test sender and AppWidgetHost
and installs a debuggable copy of the demo on an explicitly selected emulator.
It never clears app data. Private-file inspection and deliberate corruption
apply only to the fixed demo secret in that test app. The delivered demo APK
does not enable debugging. The script checks encrypted storage, restart and
tamper handling, bounded incoming shares with real provider grants, explicit
acknowledgement, widget display, deep links, and clearing.

With a virtual fingerprint already enrolled as emulator ID 1, add
`--biometrics-only` to check crypto-bound reads and writes, cancellation, and
backgrounding. That mode does not change enrollment or lock settings. Physical
biometric hardware, enrollment invalidation, lockout, and iOS acceptance remain
separate gates.

Windows checks include the Go suite, vet, Android SDK compilation/resource
linking, actual Android 14 x86-64 behavior, and the existing WebView tests.
macOS tests compile and execute Foundation wire fixtures and compile/sign both
iOS extensions against the simulator SDK. These tests skip on Windows, so the
iOS implementation still requires a Mac build and runtime acceptance.

For location, `GOFASTR_IOS_UI=1 GOWORK=off go test -v -count=1 -timeout=20m ./internal/iosuitest`
builds the demo, boots a fresh simulator, grants location permission, sets a
simulated position and drives all four actions through the UI. iOS 26.5
simulator acceptance passed with visible current and tracking coordinates.
First-use prompts, denial UI and physical-device location checks are NOT RUN;
see [location acceptance limits](location.md#checks-and-acceptance). Android
location has SDK compilation checks only; emulator and device runs are NOT RUN.

## Contact picker

The [contact picker](contacts-services.md) works through `contacts/v1` on iOS and the
native Android renderer. iOS supports explicit single or multiple selection
with requested fields only; its native and WebView hosts reuse the service
runner. No Contacts authorization or `NSContactsUsageDescription` is needed
for the system picker. iOS native picker GUI acceptance: NOT RUN.

Android uses the permission-free row picker (or Android 17+ system contact
picker session) without `READ_CONTACTS` by default. Default builds serve single
selection of one `phone`, `email`, or `postal` field on pre-Android 17 devices;
other requests settle as `unsupported`. Native Android builds can opt in with
`--contacts` to declare `READ_CONTACTS` and advertise `multiple`, `phone`,
`email`, `postal`, and `organization` when the system contacts provider is
available, enabling multi-field single-contact selection and a bounded in-app
multi-select dialog (up to 50 contacts) while keeping the permission-free
single-field path intact. Gallery's Device tab has a **Choose contact** demo.
An earlier Android 15 arm64 emulator run passed single-phone selection and
display, Back cancellation and reopening, using a local Gallery build with the
iOS-only map screen stubbed out. Emulator runtime for expanded `--contacts`,
physical-device Contacts picker and `READ_CONTACTS` permission prompt, and
TalkBack checks are **NOT RUN**. See [contacts](contacts-services.md).

## Capability parity and real-device verification matrix

`nativeui.CapabilityMatrix()` is the single source of truth mapping every
built-in capability in `nativeui.BuiltinCapabilities()` to:

1. The renderers that provide a real implementation (checked against renderer
   declarations and `inspectcmd.InspectProfiles()` in tests).
2. The minimum verification tier (`unit`, `simulator-or-emulator`, or
   `real-device-required`).

Capabilities marked `real-device-required` — including `keep-awake/v1`,
`haptics/v1`, `camera/v1`, `scanner/v1`, `ar/v1`, `bluetooth-le/v1`, `nfc/v1`,
`motion/v1`, `location/v1`, `secure-storage/v1`, `passkeys/v1`, `push/v1`,
`background-refresh/v1`, `background-jobs/v1`, `audio/v1`,
`speech-recognition/v1`, `text-to-speech/v1`, `iap/v1`, `photos/v1`,
`widgets/v1`, `viewport/v1`, `screen-orientation/v1`, `status-bar/v1`, and `window-brightness/v1` — cannot be signed off
by unit tests or simulators alone. Running `gofastr-native inspect --pkg <pkg>`
reports every required `real-device-required` capability as
`Pending real-device check` with the hardware reason.
