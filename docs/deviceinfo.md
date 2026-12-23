# Device information, battery, thermal and locale status

`device/deviceinfo` defines bounded snapshot reads. Native Android API 24+,
UIKit, trusted [iOS WKWebView hosts](webview-hosting.md#ios-native-services),
the generated [Android WebView host](webview-hosting.md#android-native-snapshots),
and the Windows renderers (Win32 and Windows GPU) implement `deviceinfo/v1`
without permissions or build flags. The Android WebView host requires engine
support for the origin-scoped AndroidX listener. Snapshot reads run in the
foreground. Native Android and the Windows renderers support locale and time
zone snapshots (`deviceinfo.ReadLocale`). Native Android also supports
foreground subscriptions for battery and locale changes; the Windows renderers
advertise only the one-shot `info`, `battery` and `locale` snapshot operations.
[Thermal status](#thermal-status-on-android) requires native Android API 29 or later.

Return a service from an admitted Go action and register its continuation:

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "device",
    DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo},
}}, nil
```

`Route.Services["device"]` receives a `nativeui.ServiceResult`. Only completed
outcomes carry `DeviceInfo`. Check the status before reading the snapshot.
Use `deviceinfo.ReadBattery` for the battery operation and `deviceinfo.ReadLocale`
for a locale and time zone snapshot on native Android or Windows. These requests
take only an operation and never trigger a prompt.

## Results

- `Result.Info`: platform (`android`, `ios` or `windows`), manufacturer, model,
  OS version, API level (zero where not applicable), BCP-47 locale, and app
  version. Android reads Build metadata, the default locale and PackageManager's
  versionName. UIKit uses the device family (such as `iPhone`), OS version,
  locale (or `und` when unavailable), and app bundle's short version. Windows
  reads `RtlGetVersion` for `major.minor.build`, `GetUserDefaultLocaleName`
  (falling back to `und`), non-placeholder SMBIOS manufacturer and product name
  values from `HKLM\HARDWARE\DESCRIPTION\System\BIOS` when available, and the
  Go build module version when tagged. iOS and Windows use API level zero. App
  version, manufacturer and model can be empty. Text is plain and at most 128
  bytes.
- `Result.Battery`: `levelKnown`, integer `level` from 0 to 100, `state`,
  `powerSource`, and `powerSave`. An unknown level is zero with
  `levelKnown=false`; zero and false are always present in JSON.
- States: `charging`, `discharging`, `full`, `not_charging`, `unknown`.
  Sources: `ac`, `usb`, `wireless`, `none`, `unknown`. An absent sticky
  battery intent produces unknown level/state/source on Android. UIKit reads
  battery status with monitoring enabled for the snapshot, then restores the
  previous setting. An unplugged iOS device reports `none` for its power source.
  iOS reports `unknown` when it cannot distinguish charging sources or determine
  battery state. Low Power Mode comes from ProcessInfo independently of the
  battery reading, as it does from PowerManager on Android. Windows reads
  `GetSystemPowerStatus`: Battery Saver maps to `powerSave`, online AC maps to
  `ac`, offline maps to `none`, and a desktop with no system battery (`0x80`)
  reports `levelKnown=false`, `level=0` and `state="unknown"` alongside its
  power source.
- `Result.Locale` contains `languageTag` and `timeZone`. Android uses the first
  locale in the activity's resource configuration and the system time zone ID.
  Windows reads `GetUserDefaultLocaleName` and `GetDynamicTimeZoneInformation`,
  mapping the Windows time zone key to an IANA ID through Windows' `icu.dll`
  when available and falling back to a `GMT±HH:MM` offset from the active bias.
  The language tag uses BCP 47. The zone ID can be a name such as
  `America/New_York` or a fixed offset such as `GMT+05:30`. Each field is at
  most 128 bytes. An unknown language is `und`, and an unknown time zone is an
  empty string. Both fields appear in JSON.

`Request.Accept` rejects missing, mixed or mismatched snapshots, invalid text,
platforms, locale shape, API levels, enum values and battery levels. Battery
state and power-save mode are independent observations, not inferred from the
percentage. A snapshot may become stale immediately.

The service exposes no serial number, SMBIOS UUID, MAC address, Windows
`MachineGuid`, installation ID, advertising ID, screen metrics or permission
state. Applications decide whether to display or retain these observations; no
telemetry is sent by the service.

## Observe battery changes on Android

Use the [app's event owner](mobile-lifecycle.md#foreground-and-background-events)
to call `events.SubscribeBattery()`. It returns a `<-chan deviceinfo.Battery`
and a cancellation function. To check availability from a screen or action,
get `nativeui.RendererContract(ctx)` and check
`contract.OperationSupport(nativeui.CapabilityDeviceInfo, deviceinfo.ObserveBattery)`
for `nativeui.SupportAvailable`. The Android runtime advertises observation
when the app supplies `RuntimeOptions.Events`. UIKit advertises the snapshot
operations. Discovery reads the renderer contract without starting observation
or requesting permission.

Android registers one receiver per visible activity while at least one Go
battery subscriber exists. The first event uses the sticky battery state and
current power-save mode. Subsequent events report changes to the same fields
as the one-shot read, including unknown fields when Android supplies no reading.
Power-save changes can arrive independently of charge or power source changes.
New subscribers receive the latest observed snapshot when available. A slow
reader gets the newest pending snapshot.

The receiver is released when the last subscriber cancels, the activity stops
or is destroyed, or the host connection closes. The next foreground observation
starts with a fresh snapshot. Cancel discards pending values and closes the
Go channel. The one-shot `ReadBattery` still reads on demand.

Go and JVM tests cover discovery, receiver registration, event ordering,
duplicate suppression and cancellation. The renderer compiles against the
Android SDK and generated Go bindings. The device-features example builds as
a debug-signed APK for x86-64 and ARM64. Emulator, physical battery and
accessibility acceptance for subscriptions are **NOT RUN**.

## Local time in Go

Go sets `time.Local` to UTC on iOS and Android. `nativeui` replaces it with the
phone's time zone before any app code runs, so `time.Now()`, `t.Local()` and
`time.ParseInLocation(layout, value, time.Local)` use the phone's local time.
There is nothing to call.

- The zone is read once, when the process starts. After someone changes the time
  zone, a running app keeps the old one until it starts again. On Android,
  `SubscribeLocale` reports the change.
- When neither the phone nor Go has the zone's rules, `time.Local` has the
  current offset only, and dates on the other side of a clock change are an hour
  off. Import `time/tzdata` in the app to rule that out. It adds about 450 KB.

## Observe locale and time zone changes on Android

Check `contract.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadLocale))`
for the one-shot read and `contract.OperationSupport(nativeui.CapabilityDeviceInfo, deviceinfo.ObserveLocale)`
for subscriptions. Each operation reports `nativeui.SupportAvailable` when
supported. Observation also requires an [app event owner](mobile-lifecycle.md#foreground-and-background-events).
Discovery and one-shot reads register no listeners. Both operations work on
native Android API 24+ and need no permission, location access, or build flag.

`events.SubscribeLocale()` returns a `<-chan deviceinfo.Locale` and a cancel
function. The initial event reports the current settings. Activity configuration
changes and system time zone broadcasts refresh the snapshot. During an
observation, equal consecutive snapshots produce one event. A slow reader
gets the newest pending snapshot. A change to the clock or the offset within
the same time zone leaves the snapshot equal.

A visible activity observes the time zone while at least one Go subscriber
needs updates. The receiver stops on last unsubscribe, activity stop, teardown,
or connection close. When observation resumes, Go receives a fresh snapshot.
Cancel discards pending snapshots and closes the channel.

Portable Go and controlled JVM tests cover the wire format, unknown values,
configuration changes, broadcasts, and cleanup. Android SDK compilation checks
the renderer against generated Go bindings. Emulator acceptance, physical-device
checks, and accessibility checks are **NOT RUN**.

## Thermal status on Android

Native Android API 29 and later use `PowerManager` for overall thermal pressure.
Use `deviceinfo.ReadThermal` in a
`ServiceRequest.DeviceInfo` to read it once. A completed outcome carries
`ServiceResult.DeviceInfo.Thermal`, a `deviceinfo.Thermal` with a typed `Pressure`
field. The values are `none`, `light`, `moderate`, `severe`, `critical`,
`emergency`, `shutdown` and `unknown`. `none` means Android reports no thermal
throttling. `unknown` means the API could not supply a recognized reading.
See the [Android thermal status API](https://developer.android.com/reference/android/os/PowerManager#getCurrentThermalStatus()).

Use `nativeui.RendererContract(ctx)` to check the two operations separately
with `contract.OperationSupport(nativeui.CapabilityDeviceInfo, operation)`.
Pass `string(deviceinfo.ReadThermal)` to check the snapshot and
`deviceinfo.ObserveThermal` to check observation. The read requires API 29 or
later and the power service. An unsupported renderer declines the request
with `unsupported`. Observation also requires the app to supply
`RuntimeOptions.Events`. Discovery needs no permission, build flag or listener.

Call `snapshots, cancel := events.SubscribeThermal()` on the app's
[event owner](mobile-lifecycle.md#foreground-and-background-events).
The channel carries an initial snapshot, then distinct pressure changes. A
new subscriber receives the latest snapshot if one is available. A slow reader
gets the newest pending snapshot. A subscription without a supporting
foreground renderer waits without receiving a value. If Android rejects
listener registration, the subscription receives `unknown` and registration
can be tried again on the next foreground observation.

Android registers one listener per visible activity with active Go demand.
The last unsubscribe, backgrounding, activity destruction or owner loss
releases it. Call `cancel()` to discard pending values and close the channel.
The next foreground observation takes a fresh snapshot.

## Demo and checks

`examples/devicefeatures/featuresnative` has a Device and battery screen with
Device info and Battery actions. The latter displays, for example,
`Battery: 42% charging (ac), power save off.`

On native Android, open **Language and time zone**. The screen shows the last
observed settings when it opens. Reopen it to see updates or choose **Read
current settings** for a one-shot snapshot.

```sh
GOWORK=off go test ./device/deviceinfo ./nativeui ./examples/devicefeatures/featuresnative
GOWORK=off go test ./render/ios -run TestDeviceSnapshotsAndSpeechSwiftContract
GOWORK=off go test ./cmd/gofastr-native -run TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings
python scripts/android_smoke.py --serial emulator-5580 --package dev.gofastr.devicefeatures --deviceinfo
```

Run the last command against an installed devicefeatures APK on an isolated
emulator. It compares model/API with getprop, injects a 42% AC-charging battery
state, checks the rendered result, and resets battery simulation in a finally
block. Screenshots, XML and results go to the selected `--out` directory.
Android 14 x86-64 emulator acceptance matched model/API to system properties and
displayed the injected 42% AC-charging result. The Swift check exercises unknown
iOS battery fields and validates the serialized result in Go. The
[mounted WKWebView tests](webview-hosting.md#ios-simulator-verification)
returned device and battery snapshots to JavaScript on iOS 26.5 Simulator.
Physical-device acceptance is NOT RUN.
