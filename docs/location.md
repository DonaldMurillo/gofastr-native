# Foreground location on iOS and Android

`device/location` defines typed foreground location requests through
`nativeui.ServiceRequest.Location`. The native iOS (CoreLocation), trusted iOS
WKWebView, and native Android (`LocationManager`) adapters are opt-in and
advertise `location/v1` only when built with `--location`. Plain browsers and
Android WebView do not implement this service.
A capability is not a permission grant or a promise that system location
services are enabled.

## Build and try the demo

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform ios-sim --renderer native \
  --pkg ./examples/devicefeatures/featuresnative --id dev.gofastr.locationdemo \
  --name "Location Demo" --location \
  --location-usage "Show your position in the foreground location demo." \
  --out dist/mobile/location-demo
```

`--location` is supported on iOS (`--renderer native` and `--renderer webview`)
and native Android (`--renderer native`).
On iOS, `--location-usage` is required, must be nonblank, and is limited to
512 UTF-8 bytes without control characters. It writes
`NSLocationWhenInUseUsageDescription`; it never requests always authorization
or adds background modes. On Android `--location-usage` is optional and
unused: the system permission dialog shows no app-supplied text. Supplying
purpose text without `--location` fails on both.

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform android-emu --renderer native \
  --pkg ./examples/devicefeatures/featuresnative --id dev.gofastr.locationdemo \
  --name "Location Demo" --location --out dist/mobile/location-demo-android
```

The Android build adds `ACCESS_COARSE_LOCATION` and `ACCESS_FINE_LOCATION` to
the manifest. It never declares `ACCESS_BACKGROUND_LOCATION` and uses no Play
Services dependency.

Open **Location** in the device-features demo. **Current position** is the
primary action; **More actions** contains **Location status**, **Authorize
location**, and **Track 5 samples**. Results remain visible, and tapping a
result opens its full text. Tracking stops at five samples or five seconds,
whichever comes first. A stationary simulator may return fewer than five
samples at the duration bound. Results live only in process memory.

## Request contract

```go
nativeui.ServiceRequest{
    ID: "nearby",
    Location: &location.Request{
        Operation: location.Track,
        Accuracy: location.Balanced,
        MaxSamples: 5,
        DurationMillis: 5000,
        DistanceFilterMeters: 10,
    },
}
```

Register a matching `nativeui.Route.Services["nearby"]` continuation to consume
the observed `nativeui.ServiceResult`. Declare `nativeui.CapabilityLocation`
as a screen requirement when the screen cannot work without location.

| Operation | Behavior | Accepted arguments |
| --- | --- | --- |
| `status` | No prompt; observes permission, services enabled, and precise/reduced accuracy | None |
| `authorize` | Requests when-in-use only if permission is not determined | Optional `Reason` |
| `current` | Prompts if needed, then returns one fix | Optional `Accuracy`, `TimeoutMillis`, `Reason` |
| `track` | Prompts if needed, then collects a bounded list of updates | Required `MaxSamples` and `DurationMillis`; optional `Accuracy`, `DistanceFilterMeters`, `Reason` |

`Validate()` rejects unknown operations, invalid bounds, nonfinite distance
filters, and arguments unrelated to the operation. `Reason` is at most 200
UTF-8 bytes without control characters. It is application context, not a
replacement for the build-time iOS purpose string: CoreLocation displays the
Info.plist purpose, not this per-request reason.

- `Accuracy`: `best` (default), `balanced`, or `coarse`, mapped to
  `kCLLocationAccuracyBest`, `kCLLocationAccuracyHundredMeters`, and
  `kCLLocationAccuracyKilometer`. This is a requested accuracy, not a guarantee.
- `TimeoutMillis`: current only; zero/omitted means 15000, maximum 60000.
  The current-position deadline includes time spent waiting for authorization.
- `MaxSamples`: track only; 1–100, required.
- `DurationMillis`: track only; 1000–120000, required. Its timer begins when
  authorized updates start. There is no separate tracking authorization timer.
- `DistanceFilterMeters`: track only; finite and nonnegative. Omission means
  no distance filter; zero is accepted. It does not guarantee a sample cadence.

Each operation owns a new location manager on the main thread. Cancellation
and entering the background stop updates, invalidate the timer, detach the
delegate and settle once. Late callbacks cannot settle a subsequent operation.
`authorize` waits for a permission outcome unless cancelled or backgrounded.

### Android behavior

The Android adapter follows the same table on the activity's main looper.
Each operation takes a new generation; `finish` removes the listener and
deadline, and callbacks from an older generation are ignored.

- `Accuracy` picks a provider: `best` prefers GPS (with fine permission), then
  the fused provider (API 31+), then network; `balanced` and `coarse` prefer
  network, then fused, then GPS. With no enabled provider the operation fails.
- The permission prompt asks for coarse and fine location, or coarse only for
  `coarse` accuracy. Android 12+ lets the person choose approximate; that
  reports `precise: false` and the read continues at reduced accuracy.
- The activity pauses while the system permission dialog is showing; that
  pause does not cancel. Any other pause cancels. An interrupted permission
  request (no grant results) also cancels.
- Unknown vertical accuracy, speed and bearing are reported as `-1`. Fixes
  without a horizontal accuracy or with out-of-range coordinates are skipped.

## Permissions and outcomes

Permission values are `not_determined`, `denied`, `restricted`, `when_in_use`,
and `always`. The iOS adapter can observe an existing always grant but never
asks for one. On default `--location` builds without `--android-background-location`,
Android reports `when_in_use` when coarse or fine location is granted,
`not_determined` before the app has asked, and `denied` once it has asked and
holds no grant; it then does not prompt again, so the app must point the person
to system settings. On opt-in `--android-background-location` builds, Android
reports `always` when foreground location and `ACCESS_BACKGROUND_LOCATION`
(API 29+) are granted, or when foreground location is granted on API 24–28.
Android never reports `restricted`.
Reduced accuracy is accepted; requesting `best` does not override
the person's approximate-location setting or request temporary full accuracy.

| Service status | Location content |
| --- | --- |
| `completed` | `Location` result required; status/authorize have no fixes, current exactly one, track 1–`MaxSamples` |
| `denied` | Permission denied or restricted; permission in top-level `ServiceResult.Permission`, no `Location` |
| `unsupported` | System services off (with observed permission), or capability/build opt-in absent; no `Location` |
| `failed` | Deadline without a valid fix or another OS failure; no `Location` |
| `cancelled` | Explicit cancellation or backgrounding; no `Location` |

The denied/restricted and services-off rules also apply to `status` and
`authorize`. A status observation does not prompt. When access is denied, the
app must explain how to change system settings rather than repeatedly prompt.
Only `completed` carries location content. Failed operations are not replayed.

## Results and fix units

`location.Result` contains `Permission`, `ServicesEnabled`, `Precise`, and
`Fixes`. Required wire booleans `servicesEnabled` and `precise` serialize even
when false; omitting either is a decoding error in Swift.

Each `Fix` contains:

- `Latitude` and `Longitude`: decimal degrees, within [-90, 90] and [-180, 180].
- `HorizontalAccuracyMeters`: nonnegative estimated accuracy in meters.
- `AltitudeMeters`: meters; meaningful only with known vertical accuracy.
- `VerticalAccuracyMeters`: nonnegative meters, or `-1` for unknown.
- `SpeedMetersPerSecond`: nonnegative meters per second, or `-1` for unknown.
- `CourseDegrees`: [0, 360), or `-1` for unknown.
- `TimestampMillis`: nonnegative Unix milliseconds from CoreLocation or `Location.getTime()`.

`Accept()` validates permission, operation-specific fix counts, coordinate
ranges, finite numbers, accuracy and unknown-value sentinels. Current/track
results require enabled services and an authorized permission. The adapter
skips invalid fixes but does not promise a freshly measured fix: inspect
timestamps and accuracy before using coordinates for an application decision.

## Privacy and limits

Initiate location only after an explicit person-facing action and describe its
purpose accurately. Coordinates are sensitive application data: do not put
them in route URLs, telemetry, logs, or shared storage by default. The demo
does not save or upload them. Apps consuming results own their retention,
consent and disclosure policy.

This API provides bounded foreground location fixes and, on opt-in native
Android builds, bounded proximity geofences (`--android-geofences`) and
foreground-service-backed background location updates
(`--android-background-location`). It has no heading, significant-change
monitoring, or automatic retries. Authorization, availability, and fix accuracy
can change between requests.

## Geofences

Native Android builds can opt into bounded circular geofences with
`--location --location-usage "<purpose>" --android-geofences` (`--renderer
native`). Builds without `--android-geofences` omit `GeofenceReceiver` (and
default builds without `--location` also omit location permissions). The
adapter intentionally declares only `ACCESS_FINE_LOCATION` and
`ACCESS_COARSE_LOCATION`—never `ACCESS_BACKGROUND_LOCATION`—and adds no Play
Services dependency.

Check `Contract.OperationSupport(nativeui.CapabilityLocation, ...)` for
`location.RegisterGeofence` (`register-geofence`), `location.RemoveGeofence`
(`remove-geofence`), `location.ListGeofences` (`list-geofences`), and
`location.ObserveGeofences` (`observe-geofences`). Discovery checks opt-in
configuration and `LocationManager` presence without prompting or opening
providers.

- `location.Geofence` enforces `ID` (`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`),
  finite coordinates (`Latitude` in `[-90, 90]`, `Longitude` in `[-180, 180]`),
  `RadiusMeters` in `[50, 50000]`, optional `ExpirationMillis` (`0` or 1 minute
  through 7 days), at least one of `NotifyOnEntry` / `NotifyOnExit`, and a
  ceiling of `location.MaxGeofences` (20) active regions. Registering a 21st
  distinct region settles as `failed` (replacing an existing region ID at the
  cap succeeds).
- Geofence service requests require an explicit, non-committing screen action
  (`Commit: false`) and refuse continuations (`invalid_request`). Registration
  requires `ACCESS_FINE_LOCATION` and settles as `denied` without silently
  prompting when absent. If fine location permission is revoked later,
  `list-geofences` continues reporting stored regions until they are removed or
  expire, while boot/package restoration skips re-arming them.
- Subscribe to validated `location.GeofenceEvent` transitions (`enter` / `exit`)
  with `nativeui.AppEvents.SubscribeGeofences`. Because the adapter never
  declares `ACCESS_BACKGROUND_LOCATION`, on Android 10 and later proximity
  alerts should not be expected to fire while the app is in the background or
  closed. Transitions delivered to the non-exported `GeofenceReceiver` while no
  subscriber is attached are buffered in private app storage (bounded to 64
  events, with a 24-hour age limit) and drained while the app is in the
  foreground with an active subscriber. `GeofenceReceiver` also re-arms stored
  regions on `BOOT_COMPLETED` and `MY_PACKAGE_REPLACED` when fine location
  permission is still held.
- `remove-geofence` disarms the region's proximity alert and commits deletion
  of its registration and queued transitions together. At sign-out, call
  `list-geofences` and confirm that `remove-geofence` completes for every listed
  ID to clear stored regions and transitions. If a
  later build drops `--android-geofences` or `--location`, it clears stored
  regions and transitions and disarms their alerts when the activity starts.
  If the storage write fails, the app retries the cleanup when the activity
  next resumes.
- Events aged 24 hours or more are excluded from delivery. Cleanup runs when
  the activity starts or resumes and hourly while it stays resumed, even
  without a subscriber. Android can defer deletion on disk while the app is
  suspended or stopped. Cleanup runs when the app next resumes or receives
  a geofence restoration broadcast.

## Background location (Android opt-in)

Native Android builds can opt into foreground-service-backed background
location updates with `--location --location-usage "<purpose>"
--android-background-location` (`--renderer native`). Default builds and
foreground-only `--location` builds never declare `ACCESS_BACKGROUND_LOCATION`,
`FOREGROUND_SERVICE`, `FOREGROUND_SERVICE_LOCATION`, or
`BackgroundLocationService`, and never advertise the background operations.

Check `Contract.OperationSupport(nativeui.CapabilityLocation, ...)` for
`location.AuthorizeBackground` (`authorize-background`),
`location.StartBackground` (`start-background`), `location.StopBackground`
(`stop-background`), and `location.ObserveBackground` (`observe-background`).
Discovery checks opt-in configuration and `LocationManager` presence without
prompting or opening providers.

| Operation | Behavior | Accepted arguments |
| --- | --- | --- |
| `authorize-background` | Requests foreground location first, then `ACCESS_BACKGROUND_LOCATION` as a separate step on API 29+; settles `denied` with `permission: "when_in_use"` when background access is declined | Optional `Reason` (`<= 200` UTF-8 bytes, plain text) |
| `start-background` | Requires `always` permission and enabled location services; starts `BackgroundLocationService` with an ongoing notification and registers bounded `LocationManager` updates | Required `IntervalMillis` (`5000`–`3600000`); optional `Accuracy`, `DistanceFilterMeters` (`0`–`50000`), `Reason` (`<= 200` UTF-8 bytes) |
| `stop-background` | Stops `LocationManager` updates and tears down `BackgroundLocationService`; idempotent | None |

- Background location service requests require an explicit, non-committing
  screen action (`Commit: false`), withhold their payload until `complete`
  validates the negotiated Android contract, refuse continuations and file
  drops (`invalid_request`), reject draft commits/clears in continuations, and
  settle once.
- On Android 11+ (API 30+), `authorize-background` never combines
  `ACCESS_BACKGROUND_LOCATION` with `ACCESS_FINE_LOCATION` or
  `ACCESS_COARSE_LOCATION` in a single `requestPermissions` call. It acquires
  foreground location first, then requests `ACCESS_BACKGROUND_LOCATION` in a
  separate step. On API 24–28, foreground location grant reports `always` when
  the build opted in with `--android-background-location`.
- On Android 13+ (API 33+), `start-background` can request notification
  permission after location permission is granted. Tracking starts only when the
  app and its background location notification channel can show the ongoing
  notification. A refusal leaves the location permission grant intact.
- `start-background` promotes `BackgroundLocationService` (declared with
  `android:exported="false"` and `android:foregroundServiceType="location"`,
  using `ServiceInfo.FOREGROUND_SERVICE_TYPE_LOCATION` on API 29+/34+ and a
  low-importance `NotificationChannel` on API 26+) and registers bounded
  `LocationManager` updates with zero Play Services dependencies.
- Only one foreground service may be active or pending per activity: when an
  Android build enables both `--android-background-location` and
  `--android-background-audio`, `BackgroundLocationService` and
  `MediaPlaybackService` are mutually exclusive. Starting background location
  while background audio playback is active or pending—or starting background
  audio playback while background location is active or pending—settles as
  `failed` without launching a second foreground service until the active
  service stops.
- Subscribe to validated `location.Fix` updates with
  `nativeui.AppEvents.SubscribeBackgroundLocation()`. Validated fixes are
  buffered in a bounded 64-entry ring buffer (dropping the oldest fix on
  overflow) while disconnected or unsubscribed and drained in FIFO order once a
  Go subscriber attaches; live fixes deliver immediately while connected.
- `stop-background`, runtime background-permission revocation, fatal provider
  disablement, or service destruction cleanly removes the `LocationManager`
  listener and stops the foreground service.

## Checks and acceptance

Go tests cover request validation, result acceptance, capability negotiation
and service wire round-trips. macOS tests execute Swift wire fixtures and
compile the binding-independent library against the simulator SDK.

```sh
GOFASTR_IOS_UI=1 GOWORK=off go test -v -count=1 -timeout=20m ./internal/iosuitest
```

The gated UI test builds the real demo with `--location`, creates and boots a
fresh simulator, installs the app, grants location using `simctl privacy`,
sets `37.3349,-122.0090` using `simctl location`, launches the app and drives
all four Location actions through XCUITest. It asserts the current and
tracking coordinates in accessible on-screen rows and exports a screenshot
attachment. It shuts down and deletes its own simulator afterward. Build
logs, the result bundle and screenshots remain under
`~/artifacts/location-ui/run-*`; override the parent with
`GOFASTR_IOS_UI_ARTIFACTS`.

iOS 26.5 simulator acceptance passed with Xcode 26.6: status and authorize
reported the pregranted permission, and current and duration-bounded tracking
displayed `37.3349, -122.0090`. This does not exercise the first-use prompt.

Android: `go test ./cmd/gofastr-native` with `ANDROID_HOME` set compiles
`DeviceLocation.java`, `BackgroundLocation.java`, and
`BackgroundLocationService.java` against the SDK and the generated Go bindings,
and Go and JVM fixture tests cover the opt-in manifest, activity wiring,
selective legacy `hello` downgrade, API 24–28 and API 29+/34+ permission flows,
foreground service lifecycle, bounded 64-fix ring buffer, and event relay.
NOT RUN on Android: live device or emulator background tracking, OS permission
settings redirect, process-restart survival, permission dialogs, provider fixes,
services-off and cancellation behavior on hardware, and TalkBack.

NOT RUN on iOS: first-use permission dialogs, denial/restriction and services-off UI,
approximate-accuracy settings, cancellation/background behavior through the
UI, VoiceOver, real GPS hardware, physical-device installation, and store
distribution. See [physical-device acceptance](ios-device-acceptance.md) and
[release signing](release.md). The existing device path supports development
and ad hoc IPAs, not TestFlight/App Store distribution.
