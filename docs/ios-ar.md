# Local augmented reality on iOS

The UIKit renderer implements the typed `ar/v1` service from
[`device/ar`](../device/ar/ar.go). It checks ARKit world-tracking support and
can open a native camera screen to place one anchor on a detected surface.
Apps can also include the separate [ARKit scene component](arkit.md) to render
objects inline.

## Build the Go example

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform ios-sim --renderer native \
  --pkg ./examples/ar/arnative --name "Local AR" \
  --camera-usage "Use the camera when you choose to place an AR anchor." \
  --out dist/ios-ar
```

This builds the app for the simulator SDK. The simulator has no ARKit world
tracking. Use the [iOS device build and signing workflow](running-on-devices.md)
with the same package and purpose text to try placement on an iPhone or iPad.

## Discover support and request placement

Read `nativeui.RendererContract(ctx)` and check `nativeui.CapabilityAR`. UIKit
advertises `check` on every device and `place` only with ARKit world tracking and
a nonempty `NSCameraUsageDescription`. Use
`contract.OperationSupport(nativeui.CapabilityAR, string(ar.Place))` to decide
whether to present the placement action. The [Android adapter](android-ar.md)
can advertise the service without operation details. WebView does not expose
the service.

Return a typed service request from a Go action and register its ID in the
route's `Services` map.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "ar-check",
    AR: &ar.Request{Operation: ar.Check},
}}, nil
```

The continuation receives a completed `result.AR.Availability` of `ready`
or `unsupported`. `ready` describes device support. Placement still needs
camera purpose text and permission. App launch, capability negotiation and
`ar.Check` do not open the camera or prompt.

Use `ar.Place` in a separate explicit action. The placement screen opens
only for an admitted action: the reply to the Go action the user just ran,
while its screen is still the visible, active foreground screen. A request
from a continuation, a legacy dispatch or a deferred reply, or one that
arrives after the screen left the foreground, settles as `cancelled` with the
message "AR placement requires a user action." before the screen or the
camera permission prompt can appear. The admission check comes before the
device check, so an unadmitted placement on a device that cannot place
anchors settles as `cancelled`, not `unsupported`, as on Android. `ar.Check`
shows no UI and runs without an admitted action. On a supported device, the camera opens after permission
is granted. Move the device until it detects
a horizontal or vertical surface, then tap it or aim the reticle and choose
**Place at center**. **Done** becomes available after ARKit adds the anchor.
A completed continuation receives exactly three values in `result.AR.Position`
for x, y and z in meters in the just-ended session. The app can use these to
describe the placement. They cannot identify a location in a later session.

Cancel, backgrounding, screen departure and a session interruption return
`cancelled`. Camera denial returns `denied`. An unavailable placement returns
`unsupported`, and ARKit failures return `failed`. These outcomes contain no
anchor position. UIKit pauses the session and detaches its view before sending
a result to Go. Camera images stay within the AR view and are neither saved nor
returned. The service uses local tracking and does not create persistent or
shared anchors.

## Verification

```sh
GOWORK=off go test ./device/ar ./nativeui ./render/ios -run 'TestAR'
GOWORK=off go test ./cmd/gofastr-native -run '^TestIOSAR'
```

The executable Swift contract checks cover camera-free discovery, delayed and
stale authorization, invalid anchor data, and cleanup before one-shot settlement.
`TestUIKitScanARAdmissionSourceContract` checks the admission gate on any OS.
`TestUIKitScanARAdmissionGate` runs the service runner with Mac Catalyst in
CI and checks that `place` settles as `cancelled` without an admitted
foreground action while `check` still completes. It also sends `place`
replies from the Go runtime through the screen controller and the foreground
coordinator, and checks that a continuation, an app that leaves the
foreground between the reply and execution, and a reply that was not
admitted when it arrived each settle as `cancelled`. That check needs macOS with
Xcode and is **NOT RUN** outside CI.
The iOS device and simulator SDK builds link the example with generated Go
bindings. The source-wiring check also runs on hosts without Xcode.

Interactive iOS simulator acceptance: **NOT RUN**. Physical-device permission,
plane detection, anchor placement, cancellation, interruption and camera reuse:
**NOT RUN**. On hardware, check that returning from a permission alert starts
tracking only for the original action, that Cancel and backgrounding leave no
position, and that a subsequent attempt can open the camera.
