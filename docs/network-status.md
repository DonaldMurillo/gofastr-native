# Network status

UIKit and native Android support one-shot observations of the active network.
On Android, enable the service with `--network-status --renderer native`. This opt-in adds
`android.permission.ACCESS_NETWORK_STATE` to the generated manifest; it does not
request a runtime permission. Without the flag the capability is not advertised.
UIKit needs no flag or permission. WebView reports the service as unsupported.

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

There is no subscription or automatic resume query. Apps must explicitly query
again when needed, including after resuming or changing connectivity. Results
are snapshots and can become stale immediately.

The device-features demo includes a Network status screen:

```sh
GOWORK=off go run ./cmd/gofastr-native run --platform android-emu --renderer native --pkg ./examples/devicefeatures/featuresnative --network-status --device Pixel_5_API_34 --out dist/mobile/device-features
GOWORK=off go run ./cmd/gofastr-native run --platform ios-sim --renderer native --pkg ./examples/devicefeatures/featuresnative --out dist/mobile/device-features-ios
```
