# Health data service extension (`gofastr.health/v1`)

`extension/health` is an opt-in compiled service extension (`gofastr.health/v1`,
adapter API 2) for scoped health data access with per-type authorization and a
native Android Health Connect adapter. Applications import `extension/health`
and register `health.Definition()` with `nativeui.NewWithExtensions`.

Other renderers (iOS UIKit, WebView, desktop) do not currently ship an adapter
and settle `gofastr.health/v1` requests as `unsupported`.

## Registration and usage

```go
import (
    "github.com/DonaldMurillo/gofastr-native/extension"
    "github.com/DonaldMurillo/gofastr-native/extension/health"
    "github.com/DonaldMurillo/gofastr-native/nativeui"
)

app, err := nativeui.NewWithExtensions(
    "/health",
    []extension.Definition{health.Definition()},
    routes...,
)
```

Build typed operations with `health.Service` and decode completed
`ServiceResult.Extension` payloads with `health.DecodeResult`:

```go
op, err := health.Service(health.Request{
    Operation: health.Status,
    Scopes: []health.Scope{
        {Type: health.Steps, Access: health.AccessRead},
        {Type: health.Weight, Access: health.AccessWrite},
    },
})
if err != nil {
    return nativeui.Result{}, err
}
return nativeui.Result{
    Service: &nativeui.ServiceRequest{ID: "health", Extension: op},
}, nil
```

## Supported record types and units

| Record type (`RecordType`) | Canonical unit (`Unit`) | Bounds |
| --- | --- | --- |
| `steps` | `count` | Whole number count, `1..1,000,000` on write (`0..1,000,000` on read); `EndTime > StartTime` on write |
| `heart-rate` | `bpm` | Whole beats per minute, `1..300` on write with `EndTime >= StartTime`. Reads return individual samples in `0..300` BPM. |
| `weight` | `kg` | Finite kilograms, `(0, 1000]` on write (`0..1000` on read). Writes require equal start and end instants. |
| `sleep` | `min` | Finite duration in minutes, `(0, 44640]` on write (`0..44640` on read); `EndTime > StartTime` and write value matches `EndTime - StartTime` within 1 minute |

## Operations

All operations enforce strict JSON decoding (unknown fields and trailing content
rejected) and per-operation required/forbidden field checks:

- `status`: Checks authorization state (`granted`, `denied`, or `unavailable`)
  for 1 to 8 distinct `(Type, Access)` scopes without prompting the user.
- `authorize`: Requests only missing declared permissions for 1 to 8 distinct
  `(Type, Access)` scopes and returns the resulting per-scope status. Return
  this request from a direct screen action. Android cancels authorization from
  other requests or from an action whose screen or foreground session has ended.
- `read`: Queries one `RecordType` over an RFC3339 time window (`EndTime >
  StartTime`, at most 31 days) with `MaxRecords` between 1 and 64. Returns
  bounded records with opaque IDs (no OS paths or exception text), finite
  non-negative values, and canonical units. Refuses with `denied` if the
  required read permission is missing or revoked; never prompts implicitly.
  Heart-rate results use equal start and end timestamps for each sample. A
  sample counts toward `MaxRecords` only if its timestamp is at or after
  `StartTime` and before `EndTime`, even when its source record spans the boundary.
  For heart-rate reads, Android follows Health Connect page tokens until it
  collects `MaxRecords` samples, exhausts the results, or reads 16 provider pages.
  At the page limit, the read completes with the samples collected so far, even
  if more are available.
- `write`: Inserts one validated record (no caller-supplied `ID`) and returns
  `written: true` with an opaque `recordId`. Refuses with `denied` if the
  required write permission is missing or revoked; never prompts implicitly.

## Android privacy policy activity

Build with Android SDK API 34 or newer. Supply the app's privacy policy screen
as a Java source file with a public
`dev.gofastr.nativeui.HealthPermissionsRationaleActivity` class that extends
`android.app.Activity` and has a public no-argument constructor. The activity
must show how the app uses the requested health data and display the same
privacy policy the app supplies in Google Play Console.
[Health Connect integration guide](https://developer.android.com/health-and-fitness/health-connect/get-started#show-your-apps-privacy-policy-dialog)

```sh
go run ./cmd/gofastr-native build --platform android --renderer native \
  --pkg ./healthapp --android-health-rationale ./android/HealthPermissionsRationaleActivity.java
```

The build compiles that source and declares the activity as private. The
exported `.ViewHealthPermissionUsage` alias handles
`android.intent.action.VIEW_PERMISSION_USAGE` with category
`android.intent.category.HEALTH_PERMISSIONS` and requires
`android.permission.START_VIEW_PERMISSION_USAGE`. A native Android build
that declares Health Connect permissions requires the activity source.

## Native Android Health Connect adapter

`GofastrHealth.java` and `HealthConnectPolicy.java` implement
`Extensions.ServiceFactory` using the Android 14 (API 34+) platform
`android.health.connect.HealthConnectManager` with zero external libraries:

- **Capability discovery**: Never checks or requests permissions. Reports
  `available` (with operations `status`, `authorize`, `read`, `write`) only on
  Android 14+ when `Context.HEALTHCONNECT_SERVICE` is present, and
  `unavailable` otherwise.
- **API < 34 safety**: Platform Health Connect types are isolated behind a
  `Build.VERSION.SDK_INT >= 34` guard and settle cleanly as `unsupported` on
  Android 7 through 13 (API 24 through 33).
- **Manifest permissions**: The extension manifest declares the eight scoped
  Health Connect permissions (`android.permission.health.READ_*` and
  `android.permission.health.WRITE_*` for `STEPS`, `HEART_RATE`, `WEIGHT`, and
  `SLEEP`), which `gofastr-native` merges into the generated Android manifest
  when an app imports `extension/health`.
- **Lifecycle and single settlement**: A pause cancels an in-flight read and
  leaves an open permission dialog or a submitted write pending. A submitted
  write settles once with the provider's result. If the activity is destroyed
  before the result reaches the app, the write outcome may be unknown. Check
  Health Connect for the record before retrying an unknown write.

## Verification

Host tests cover request and result validation, foreground authorization,
pause followed by a successful insert, sample filtering before the record
limit, and the Android record builder arguments. The JVM tests use stand-ins
for the provider and Android record builders. SDK checks compile the adapters
and the app-supplied activity and link the generated manifest with `aapt2`.

Not executed:

- Android emulator runtime and service smoke: **NOT RUN**
- Health Connect permission dialogs and record reads and writes on Android:
  **NOT RUN**
- Physical-device checks: **NOT RUN**
- TalkBack and VoiceOver accessibility checks: **NOT RUN**
