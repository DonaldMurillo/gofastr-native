# Geocoding

`extension/geocoding` provides the `gofastr.geocoding/v1` compiled service
extension for bounded forward and reverse geocoding. Register
`geocoding.Definition()` with `nativeui.NewWithExtensions` and issue lookups
from Go screen actions via `nativeui.ServiceRequest{Extension: op}`.

```go
op, err := geocoding.Service(geocoding.ForwardRequest("City Hall, San Francisco"))
if err != nil {
    return nativeui.Result{}, err
}
return nativeui.Result{
    Service: &nativeui.ServiceRequest{ID: "lookup", Extension: op},
}, nil
```

In the route's `Services["lookup"]` continuation, decode completed results with
`geocoding.DecodeResult(result.Extension)`. Non-completed outcomes
(`cancelled`, `unsupported`, `failed`) reach the continuation without place
data.

## Operations and bounds

| Operation | Purpose | Required fields | Optional fields | Result limit |
| --- | --- | --- | --- | --- |
| `forward` | Resolve a text query to bounded places | `query` (non-blank trimmed UTF-8, no control characters, max 256 bytes) | `bounds` (`south`, `west`, `north`, `east`), `maxResults` (default 5, max 10), `timeoutMillis` (default 8000, max 15000) | 0 to `maxResults` places |
| `reverse` | Resolve finite coordinates to bounded places | `latitude` in `[-90, 90]`, `longitude` in `[-180, 180]` | `maxResults` (default 3, max 5), `timeoutMillis` (default 8000, max 15000) | 0 to `maxResults` places |

Cross-operation fields are rejected (`latitude`/`longitude` on `forward`,
`query`/`bounds` on `reverse`), along with unknown fields, explicit `null`
values, non-finite coordinates (`NaN`/`Inf`), out-of-range coordinates, and
bounding boxes where `south > north`.

Each returned `Place` carries finite `latitude` and `longitude`, a required
`label`, and optional `street`, `city`, `region`, `postalCode`, `country`, and
`countryCode`. Text fields are bounded to 128 UTF-8 bytes with no control
characters. `countryCode` is empty or an uppercase two-letter ISO code
(`^[A-Z]{2}$`). A completed lookup may return zero places (`{"places":[]}`).

## Native Android adapter

The Android adapter (`GofastrGeocoding.java` and `GeocodingPolicy.java`) uses
only the standard Android SDK `android.location.Geocoder` and
`android.location.Address` APIs with no external dependencies:

- **Permissions and privacy**: Declares `android.permission.INTERNET` only. No
  location permissions are declared or requested; lookups operate strictly on
  caller-supplied queries or coordinates. Forward query text and reverse
  coordinates are passed to the platform `android.location.Geocoder` backend,
  which normally resolves them over the network off the device. Apps using this
  extension must cover geocoding queries and coordinates in their own privacy
  disclosures.
- **Capability discovery**: Calls `Geocoder.isPresent()` without performing any
  network lookup. Advertises `gofastr.geocoding/v1` as `available` with
  operations `forward` and `reverse` when present, or `unavailable` when the
  device has no geocoder backend (for example, an AOSP image without a geocoder
  provider).
- **API levels**: Uses the asynchronous `Geocoder.GeocodeListener` API on
  Android 13+ (API 33+) and runs synchronous `Geocoder` lookups on
  `ExtensionHost.execute` on Android 7.0–12 (API 24–32).
- **Lifecycle and bounds**: Enforces one active lookup at a time, single
  settlement, deadline timeout, late-callback suppression, non-sensitive error
  messages, UTF-8 byte-safe field sanitization/truncation, and result capping.
  Sanitization collapses every Unicode space, no-break spaces included, so a
  provider field made only of spaces is dropped rather than failing Go
  validation of the whole result.
  On activity pause, owner loss, or disposal, the adapter settles the Go task
  as `cancelled` and discards late replies. On API 24–32, the worker skips
  dispatch if the task settles while the lookup is queued, including on timeout.
  Once dispatched, Android provides no way to recall the request. A blocking
  call on API 24–32 keeps a shared worker busy until the provider returns.

UIKit and WebView adapters are not yet included in `extension/geocoding`;
renderers without a compiled adapter settle requests as `unsupported`.

## Verification

- Go tests (`extension/geocoding`) verify `extensiontest.Check`,
  `extensionlint.Static`, manifest permissions, forward/reverse request bounds,
  NaN/Inf/out-of-range coordinates, invalid bounding boxes, oversized and
  control-character text fields, country code validation, unknown and
  cross-operation fields, zero-place completion, and end-to-end admission
  through `nativeui.NewWithExtensions` and `nativeuitest`.
- Executable JVM checks (`GeocodingPolicyTest.java` and
  `GofastrGeocodingAdapterTest.java`) in the Go test suite compile and run
  unmodified `GeocodingPolicy.java` and `GofastrGeocoding.java` against
  controlled doubles, covering capability discovery, unavailable provider
  settlement, forward (bounded and unbounded) and reverse lookups, zero-place
  results, coordinate and request-key rejection, UTF-8 truncation and
  control-character sanitization, dropping fields made only of runes that Go's
  `unicode.IsSpace` accepts, result capping, non-sensitive error mapping,
  deadline timeouts, single active lookup, single settlement, stale-callback
  token fencing across consecutive lookups, pause/stop/destroy/activity-switch
  teardown, and suppression of queued API 24–32 lookups after pause, destroy,
  or timeout.
- Local Android SDK compilation (`TestAndroidGeocodingCompilesAgainstSDK` and
  `gofastr-native extension check --pkg ./extension/geocoding --java`) compiled
  unmodified `GofastrGeocoding.java` and `GeocodingPolicy.java` locally with
  Android SDK 36 and JDK 17 (`javac --release 11`). The root CI log reports
  the package result and omits the individual SDK compile test result.
- Android emulator runs, physical-device geocoding network/provider runs, and
  TalkBack checks are **NOT RUN**.
