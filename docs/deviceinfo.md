# Device and battery snapshots

`device/deviceinfo` defines bounded, snapshot-only reads. Native Android API 24+,
UIKit, and the generated [Android WebView host](webview-hosting.md#android-native-snapshots)
implement `deviceinfo/v1` without permissions or build flags. The Android WebView
host requires engine support for the origin-scoped AndroidX listener. Both
operations run in the foreground.

Return a service from an admitted Go action and register its continuation:

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "device",
    DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo},
}}, nil
```

`Route.Services["device"]` receives a `nativeui.ServiceResult`. Only completed
outcomes carry `DeviceInfo`. Check the status before reading the snapshot.
Use `deviceinfo.ReadBattery` for the battery operation. Both requests contain
only an operation; they never trigger a prompt.

## Results

- `Result.Info`: platform (`android` or `ios`), manufacturer, model, OS version,
  API level (zero where not applicable), BCP-47 locale, and app version.
  Android reads Build metadata, the default locale and PackageManager's
  versionName. UIKit uses the device family (such as `iPhone`), OS version,
  locale (or `und` when unavailable), and app bundle's short version. iOS uses
  API level zero. App version can be empty. Text is plain and at most 128 bytes.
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
  battery reading, as it does from PowerManager on Android.

`Request.Accept` rejects missing, mixed or mismatched snapshots, invalid text,
platforms, locale shape, API levels, enum values and battery levels. Battery
state and power-save mode are independent observations, not inferred from the
percentage. A snapshot may become stale immediately.

The service exposes no serial number, installation ID, advertising ID, screen
metrics or permission state. Applications decide whether to display or retain
these observations; no telemetry is sent by the service.

## Demo and checks

`examples/devicefeatures/featuresnative` has a Device and battery screen with
Device info and Battery actions. The latter displays, for example,
`Battery: 42% charging (ac), power save off.`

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
iOS battery fields and validates the serialized result in Go. iOS simulator
and physical-device acceptance are NOT RUN.
