# Health data service extension (`gofastr.health/v1`)

`extension/health` is an opt-in compiled service extension (`gofastr.health/v1`,
adapter API 2) for scoped health data access with per-type authorization and a
native Android Health Connect adapter. Core packages (`nativeui/` and
`render/*`) are unchanged; applications import `extension/health` and register
`health.Definition()` with `nativeui.NewWithExtensions`.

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
| `heart-rate` | `bpm` | Finite beats per minute, `1..300` on write (`0..300` on read); `EndTime >= StartTime` |
| `weight` | `kg` | Finite kilograms, `(0, 1000]` on write (`0..1000` on read); `EndTime >= StartTime` |
| `sleep` | `min` | Finite duration in minutes, `(0, 44640]` on write (`0..44640` on read); `EndTime > StartTime` and write value matches `EndTime - StartTime` within 1 minute |

## Operations

All operations enforce strict JSON decoding (unknown fields and trailing content
rejected) and per-operation required/forbidden field checks:

- `status`: Checks authorization state (`granted`, `denied`, or `unavailable`)
  for 1 to 8 distinct `(Type, Access)` scopes without prompting the user.
- `authorize`: Requests only missing declared permissions for 1 to 8 distinct
  `(Type, Access)` scopes and returns the resulting per-scope status.
- `read`: Queries one `RecordType` over an RFC3339 time window (`EndTime >
  StartTime`, at most 31 days) with `MaxRecords` between 1 and 64. Returns
  bounded records with opaque IDs (no OS paths or exception text), finite
  non-negative values, and canonical units. Refuses with `denied` if the
  required read permission is missing or revoked; never prompts implicitly.
- `write`: Inserts one validated record (no caller-supplied `ID`) and returns
  `written: true` with an opaque `recordId`. Refuses with `denied` if the
  required write permission is missing or revoked; never prompts implicitly.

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
  Android 7–13 (API 24–33).
- **Manifest permissions**: The extension manifest declares the eight scoped
  Health Connect permissions (`android.permission.health.READ_*` and
  `android.permission.health.WRITE_*` for `STEPS`, `HEART_RATE`, `WEIGHT`, and
  `SLEEP`), which `gofastr-native` merges into the generated Android manifest
  when an app imports `extension/health`.
- **Lifecycle and single settlement**: Enforces single settlement per request,
  fences late async `OutcomeReceiver` callbacks, cancels in-flight read/write
  operations on activity pause while keeping an active `authorize` permission
  dialog alive across pause, and cancels all work on owner loss or disposal.

## Verification

Verified on host with `GOWORK=off`:

- `go test -count=1 ./internal/repocheck ./extension ./extension/health/... ./extension/extensionlint ./extension/extensiontest`
- `go vet ./extension/...` and `GOOS=linux CGO_ENABLED=0 go vet ./extension/health/...`
- `go run ./cmd/gofastr-native extension check --pkg ./extension/health --java`
- Controlled JVM fixture (`extension/health/testdata/HealthConnectPolicyTest.java`)
  exercising unmodified `HealthConnectPolicy.java` across discovery, scope
  mapping, per-type `status`/`authorize`/`read`/`write`, denied/revoked
  refusal, 64-record capping, opaque ID sanitization, API < 34 handling, and
  single-settlement cancellation cleanup.
- Real Android SDK compilation (`javac --release 11`) of unmodified
  `GofastrHealth.java` and `HealthConnectPolicy.java` against `android.jar`
  (API 34 and API 36) and the bundled native Android renderer.

Not executed:

- Android emulator runtime and service smoke: **NOT RUN**
- Physical-device Health Connect permission dialogs and record read/write runs:
  **NOT RUN**
- TalkBack accessibility checks: **NOT RUN**
