# Network status

UIKit, trusted [iOS WKWebView hosts](webview-hosting.md#ios-native-services),
native Android, Win32, and the Windows GPU renderer support one-shot
observations of the active network.
The generated [Android WebView host](webview-hosting.md#android-native-snapshots)
also supports snapshots when its engine supports the AndroidX listener.
Enable the Android snapshot with `--network-status`. The flag adds
`android.permission.ACCESS_NETWORK_STATE` to the generated manifest, which
Android grants at install. iOS, Win32, and Windows GPU need no flag or
permission.
Network change subscriptions require the native Android renderer.

## One-shot snapshot

Return a `nativeui.ServiceRequest` with a `Network` request from an admitted
action and register a `nativeui.ServiceRespond` under the same service ID:

```go
nativeui.ServiceRequest{ID: "device", Network: &network.Request{Operation: network.Status}}
```

The completed result's `Network` contains `Connected`, `Transport`, `Metered`,
`Validated`, and the optional `ValidationUnknown` flag. Disconnected results
use `none` and false flags. A connected path can still lack internet access.

- Android reports `wifi`, `cellular`, `ethernet`, `vpn`, or `other`.
  VPN takes precedence over its underlying transport. `Metered` and `Validated`
  reflect Android's network capabilities.
- UIKit reads the first update from a short-lived `NWPathMonitor`. A satisfied
  path counts as connected, and `Metered` reflects Apple's `isExpensive` flag.
  It reports Wi-Fi, cellular, or wired Ethernet when visible in that order and
  uses `other` for remaining interfaces. Network.framework does not expose a
  VPN indicator or internet validation. Connected iOS results set
  `ValidationUnknown=true` and leave `Validated=false`. If the first path update
  never arrives, the operation returns `failed`.
- Win32 (`win32`) and Windows GPU (`gpu` on Windows) query the Windows Network
  List Manager off the window thread with a five-second timeout. Connectivity
  flags distinguish disconnected, local or subnet connectivity, and internet
  reachability (`Validated=true`, `ValidationUnknown=false`). When connected,
  the default route interface (`GetBestInterfaceEx` and `GetIfEntry2Ex`) maps
  to `wifi`, `cellular`, `vpn` (PPP, tunnel, and proprietary virtual adapters),
  `ethernet`, or `other` (VPN adapters that present as Ethernet report
  `ethernet`). `INetworkCostManager::GetCost` maps fixed, variable,
  over-data-limit, and roaming flags to `Metered=true`; missing route or cost
  information falls back to `other` and unmetered rather than failing the
  snapshot. macOS and Linux desktop renderers leave `network/v1` unavailable.

Results are snapshots and can become stale immediately. UIKit and Windows apps
can request another snapshot when needed.

## Observe network changes on Android

Share the app's [event owner](mobile-lifecycle.md#foreground-and-background-events)
with the runtime and call `events.SubscribeNetwork()` to get a
`<-chan network.Result` and a cancellation function. From a screen or action,
use `nativeui.RendererContract(ctx)` and check
`contract.OperationSupport(nativeui.CapabilityNetwork, network.Observe)` for
`nativeui.SupportAvailable`. UIKit, Win32, and Windows GPU advertise
`network.Status` alone. Discovery
reads the negotiated contract and starts no OS observer or permission prompt.

Android registers one default-network callback per visible activity while at
least one Go subscriber exists. The first observation and each distinct
change use the same fields as the one-shot snapshot. New subscribers receive
the latest observed status when available. A slow reader gets the newest
pending status. After an interval with no observer, including when the app
goes to the background, the next observation starts with a fresh snapshot.
Cancellation discards pending deliveries and closes the Go channel.

The device-features demo's Network status screen shows the latest event each
time it opens. **Check network status** takes a new one-shot snapshot.

Go tests and a fake Android provider exercise negotiation, delivery and
cancellation. Android SDK compilation covers the renderer and generated
bindings. The opt-in demo builds as a debug APK for x86-64 and ARM64.
Android emulator, physical-device and accessibility checks are **NOT RUN**.
UIKit runtime checks for the new lifecycle events are **NOT RUN**.

On Windows, portable Go tests cover raw Windows flag and interface mapping,
timeout and error forwarding, `nativeui` admission, `nativeframe` settlement,
and GPU screen dispatch; Windows tests exercise live Network List Manager
snapshots (including from an STA thread) and the hidden Win32 window fixture.
Manual adapter toggling (Wi-Fi/Ethernet), metered-network verification, and
accessibility checks on Windows are **NOT RUN**.

```sh
GOWORK=off go run ./cmd/gofastr-native run --platform android-emu --renderer native --pkg ./examples/devicefeatures/featuresnative --network-status --device Pixel_5_API_34 --out dist/mobile/device-features
GOWORK=off go run ./cmd/gofastr-native run --platform ios-sim --renderer native --pkg ./examples/devicefeatures/featuresnative --out dist/mobile/device-features-ios
```
