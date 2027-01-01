# Nearby peer discovery

`extension/nearby` is a compiled local-network peer discovery and advertisement
service extension, capability `gofastr.nearby/v1` (adapter API 2). It ships an
Android native adapter (`GofastrNearby.java` and `NearbyPolicy.java`) backed by
`android.net.nsd.NsdManager` (DNS-SD / mDNS) with zero external dependencies.

Register `nearby.Definition()` with `nativeui.NewWithExtensions` and issue
operations through `nearby.Service(...)` on `nativeui.ServiceRequest.Extension`.
UIKit uses the bundled Bonjour adapter. WebView and desktop renderers
return `unsupported`.

## Application API

```go
op, err := nearby.Service(nearby.Request{
    Operation:      nearby.Discover,
    ServiceType:    "_gofastr._tcp.",
    DurationMillis: 5000,
    MaxPeers:       16,
})
if err != nil {
    return nativeui.Result{}, err
}
return nativeui.Result{
    Service: &nativeui.ServiceRequest{ID: "nearby", Extension: op},
}, nil
```

In the route's `Services["nearby"]` continuation, decode completed results with
`nearby.DecodeResult(res.Extension)`:

```go
if res.Status == nativeui.EffectCompleted {
    out, err := nearby.DecodeResult(res.Extension)
    if err != nil {
        return nativeui.Result{}, err
    }
    _ = out.Peers
}
```

## Operations and bounds

| Operation | Required fields | Optional fields | Result |
| --- | --- | --- | --- |
| `discover` | `ServiceType` | `DurationMillis` (`1..15000`, default `5000`), `MaxPeers` (`1..32`, default `16`) | `Peers` (0 to `MaxPeers` entries) |
| `advertise` | `ServiceType`, `Name` (`1..63` UTF-8 bytes), `Port` (`1..65535`) | `Attributes` (up to 8 TXT entries) | `RegistrationID` (`adv-...`), OS-assigned `Name` |
| `stop-advertise` | none | `RegistrationID` (`adv-...`) | `Stopped`, optional `RegistrationID` |

- **Service type**: strict DNS-SD format `^_[a-z0-9][a-z0-9-]{0,14}\._(tcp|udp)\.$`
  (for example, `_gofastr._tcp.`).
- **Opaque identities**: discovered peers carry a process-scoped HMAC identifier
  matching `^peer-[0-9a-f]{32}$` and never expose raw MAC addresses or
  unvalidated system hostnames. Advertisements carry an opaque
  `^adv-[0-9a-f]{32}$` identifier.
- **Names and TXT metadata**: names are plain UTF-8 without control characters,
  at most 63 bytes. TXT attributes allow at most 8 entries per request or peer,
  with printable ASCII keys (`0x21..0x7E`, excluding `=`, 1 to 32 bytes) and
  plain UTF-8 values without control characters (0 to 64 bytes). Observed peer
  TXT records that violate UTF-8, control-character, or length bounds are
  dropped before reaching Go.
- **Per-operation field isolation**: unknown JSON fields, trailing content,
  cross-operation fields, duplicate peer IDs, and results exceeding the
  requested `MaxPeers` or mismatched `ServiceType` are rejected by Go validation.

## UIKit adapter and lifecycle

Include the Nearby extension in the native build and declare a local network
purpose and the Bonjour service types your app uses. For example, add these
flags to the iOS build command.

```sh
--ios-local-network-usage "Find other devices running this app." \
--ios-bonjour-services _gofastr._tcp
```

The CLI writes `NSLocalNetworkUsageDescription` and `NSBonjourServices`.
Both are required for the adapter to advertise support. Use `_gofastr._tcp.`
with the trailing dot in Go requests. Discovery and advertising reject
undeclared service types. Start each operation from a foreground action.
The adapter permits one discovery scan at a time. A new advertisement
replaces a published one. Stop it with the returned registration ID.

## Android adapter and lifecycle

`gofastr-native.extension.json` declares `android.permission.INTERNET` and
`android.permission.ACCESS_NETWORK_STATE`. For targets at API 37 or later
the build also includes its `android.permission.ACCESS_LOCAL_NETWORK` declaration.
On Android 17 and later these targets request access before discovery or
advertising. Denial returns `denied`. Leaving the screen while the prompt is
open cancels the operation. Stopping an advertisement never prompts.

- **Capability discovery**: checks `Context.NSD_SERVICE` availability and
  reports operations `discover`, `advertise`, and `stop-advertise` under
  `gofastr.nearby/v1` without starting network discovery or advertising.
- **Resolution compatibility**: uses `NsdManager.registerServiceInfoCallback` /
  `unregisterServiceInfoCallback` on Android 14+ (API 34+) and falls back to
  serialized `NsdManager.resolveService` on API 24 through 33. Service loss
  can precede a later update. The scan retains the subscription until Android
  confirms unregistration or reports that registration failed.
- **Foreground ownership**. Start operations from an explicit action on the
  current foreground screen. An action deferred across a pause returns
  `cancelled`. Leaving the screen, losing the foreground, or destroying the
  activity cancels its scan and requests advertisement teardown. Timer expiry,
  reaching `MaxPeers`, and Cancel also end the scan. Each dialog can cancel
  only its own scan.
- **Advertisement teardown**. `stop-advertise` reports `Stopped: true` after
  Android confirms unregistration. A missing or mismatched registration or a
  confirmed registration failure returns `Stopped: false`. An unregistration
  failure or timeout returns `failed`.
  While the adapter tracks an earlier registration, a replacement waits for
  its teardown. The adapter retries synchronous unregistration errors with the
  same listener. Android removes the listener before delivering an asynchronous
  teardown failure, so the adapter releases that registration and a later
  request can advertise again.

## Verification

- Go unit tests (`extension/nearby/nearby_test.go`) verify `extensiontest.Check`,
  `extensionlint`, defaults, request and result bounds for all three operations,
  unknown/cross-operation fields, duplicate peer IDs, and end-to-end
  `nativeui.NewWithExtensions` admission and unsupported-renderer settlement.
- JVM tests run `NearbyPolicy.java` and `GofastrNearby.java` with controlled
  platform callbacks. They cover scan bounds, queued dialog cancellation,
  expired authority, same-activity screen departure, late registration,
  unregistration retries, recovery after Android removes a listener on teardown
  failure, and service loss before teardown.
- SDK compilation tests (`TestAndroidNearbyCompilesAgainstSDK` and
  `gofastr-native extension check --pkg ./extension/nearby --java`) compile
  unmodified `GofastrNearby.java` and `NearbyPolicy.java` against the bundled
  Android renderer and `android.jar` (`javac --release 11`).

**NOT RUN**:

- Android emulator runtime and service smoke execution.
- Physical-device Wi-Fi/LAN mDNS discovery and advertising between two devices.
- TalkBack and interactive cancellation-dialog accessibility acceptance.
