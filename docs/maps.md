# Maps

`extension/maps` provides the `gofastr.maps/v1` capability. Register
`maps.Definition()` with `nativeui.NewWithExtensions`. The same Go screen
uses MapKit on iOS. Native Android and WebView use raster tiles when the host
configures a provider. The capability is unavailable on native desktop and in
Android or WebView builds without a provider. The runtime requires the capability
on screens that include the map component.

```go
content := maps.Content{
    Region: &maps.Region{Latitude: 37.78, Longitude: -122.42,
        LatitudeDelta: 0.08, LongitudeDelta: 0.08},
    Pins: []maps.Pin{{ID: "hall", Title: "City Hall", Subtitle: "San Francisco",
        Latitude: 37.7793, Longitude: -122.4193, Destination: "/places/hall"}},
    ShowsUserLocation: true,
}
block, err := maps.Block("places", content)
```

Put the block in `Screen.Components` and handle `err`. A region or at least one
pin is required. Coordinates must be finite, latitude within [-90,90], longitude
within [-180,180]. Region deltas are (0,180] and (0,360]. There may be at most
200 pins, each with a unique `behavior.SafeToken` ID of at most 64 bytes, so the
prefixed event key fits the generic destination-key limit. Titles and subtitles are
plain UTF-8 without controls, at most 256 and 1024 bytes respectively. Destinations
require a nonempty title for the pin callout and are ordinary
registered local routes, validated by the screen runtime.

## Wire and lifecycle

The component payload is a JSON string containing `region` (optional), `pins`,
and `showsUserLocation`. Region uses `latitude`, `longitude`, `latitudeDelta`,
`longitudeDelta`; pins use `id`, `title`, `subtitle`, `latitude`, `longitude`,
and optional `destination`. Only the component's exact `pin.<id>` destination
allowlist authorizes navigation. The adapters emit the key and the host
opens the matching Go route. Select a pin, then open its detail callout.
Pins without destinations can display a title and subtitle.

### Route overlays

Set `Content.Route` to draw one caller-supplied polyline. Give the route a
`behavior.SafeToken` ID of at most 64 bytes and 2 to `maps.MaxRoutePoints`
(2,048) ordered points. Each point has finite `latitude` and `longitude`
within the same bounds as pins. Keep the ID to update a line in place.
Use a new ID to replace it or omit the route to remove it. The region
or pins still frame the map. The line has no tap or navigation events.

```go
if contract, ok := nativeui.RendererContract(ctx); ok &&
    contract.OperationSupport(maps.Name, maps.RouteOverlayOperation) == nativeui.SupportAvailable {
    content.Route = &maps.Route{ID: "city-hall-to-ferry", Points: []maps.Coordinate{
        {Latitude: 37.7793, Longitude: -122.4193},
        {Latitude: 37.7906, Longitude: -122.4008},
        {Latitude: 37.7955, Longitude: -122.3937},
    }}
}
block, err := maps.Block("places", content)
```

On the wire, `route` is an optional object with `id` and `points`.
Android builds with a map provider advertise `route-overlay` under
`gofastr.maps/v1`. The line uses the same Web Mercator projection as tiles
and pins. Each segment takes the shortest horizontal path around the
world, including across the antimeridian. iOS and WebView display
the map and pins and ignore the optional route. Gallery includes an overlay
when the operation is available.

### iOS

The 360-point map is retained on updates. Annotations reconcile by ID; callbacks
rebind to the fresh emitter and revoke the old generation. Disposal removes
annotations and view delegates and disables user location. A process-lifetime
authorization owner retains the permission request across view disposal when
the system alert suspends the renderer. Re-created maps read the current grant
and resume showing user location. Accessibility identifiers
are `native.map` and `native.map.pin.<id>`; pin labels use their titles.

### iOS location permission

Build with `--location --location-usage "Show your position on the map."` to add
`NSLocationWhenInUseUsageDescription`. Location is opt-in; both flags are required
and supported only with the native iOS renderer. Omitting both disables this
permission. The map requests when-in-use authorization on main only while
attached to a window, only if `ShowsUserLocation` is true and nonempty purpose
text exists. Without permission or purpose text, pins and the map still render.
No background location is requested; location is not sent to Go.

## Android provider setup

The Android adapter draws 256 × 256 PNG tiles from an HTTPS XYZ endpoint in
native Android views. It includes pan, zoom buttons, region framing, keyed
pins, selection and a detail callout. With no explicit region, the camera
fits the pins, including clusters across the antimeridian. Coordinates
beyond the Web Mercator latitude limits render at the projection edges.
An unchanged camera request preserves the user's pan and zoom. A changed
region or fitted pin extent reframes the view.

Create a local provider JSON file. This example uses Stadia Maps Alidade
Smooth. Use a mobile API key from your own Stadia Maps account, or substitute
an HTTPS tile endpoint and attribution you control. The adapter displays
the attribution text and opens its HTTPS credits page on tap.
[Stadia Maps raster tiles](https://docs.stadiamaps.com/raster/) ·
[Authentication](https://docs.stadiamaps.com/authentication/) ·
[Attribution requirements](https://stadiamaps.com/attribution/)

```json
{
  "tiles": "https://tiles.stadiamaps.com/tiles/alidade_smooth/{z}/{x}/{y}.png?api_key=YOUR_PUBLIC_CLIENT_KEY",
  "maxZoom": 20,
  "attribution": "© Stadia Maps © OpenMapTiles © OpenStreetMap",
  "attributionURL": "https://stadiamaps.com/attribution/"
}
```

The tile URL must include each of `{z}`, `{x}` and `{y}` in its path.
Set `maxZoom` between 1 and 22 to match your provider. Tile requests use
HTTPS without redirects. The adapter ships no default endpoint, map
imagery or provider SDK. It keeps a small, in-memory tile cache while the
view is retained. The map remains interactive if tiles fail to load.
The provider URL and any client key are readable in the APK. Keep the
local JSON out of version control and use only keys intended for mobile
clients. SDK compilation and standard tests require no live tile
endpoint or key.

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform android-emu --renderer native \
  --pkg ./examples/gallery/gallerynative --android-map-config /path/to/provider.json \
  --out dist/mobile/android-maps
```

Omit `--android-map-config` to leave the adapter out of the APK. The rest
of Gallery still builds from the same package. Configured APKs advertise
the map capability even when offline. The capability describes the
packaged view, independently of tile availability.

### Android location permission

Add `--location` to the build and set `ShowsUserLocation` on the Go
component to enable the location indicator. If neither foreground grant
is present, **Show my location** asks for approximate location. A denial
leaves the map and pins usable. A grant lets the component show the latest
position while the map is current and the activity is in the foreground.
Hiding or removing the view stops updates. The adapter sends no location
fixes to Go or to the tile provider.

Directions, geocoding and offline tile rendering remain separate follow-up work
in [issue #116](https://github.com/DonaldMurillo/gofastr-native/issues/116).
[`extension/offlinemaps`](offline-maps.md) currently provides bounded Android
offline tile-pack storage only; `extension/maps` still fetches online tiles
only and does not read stored packs yet.

## WebView provider setup

Set `webhost.Options.MapTiles` to enable the map in a WebView host. For a host
that mounts the renderer directly, use `webview.NewWithMapTiles` and call
`renderer.MountMapTiles(router)` alongside the action route and UI host. The
configuration belongs to the host. Map components keep using `maps.Block`.

The Gallery simulator accepts the same configuration as a JSON file. Replace
the example host with an HTTPS XYZ provider that serves public 256 × 256 PNG
tiles and accepts the displayed text attribution.

```json
{
  "tiles": "https://tiles.example.com/terrain/{z}/{x}/{y}.png",
  "maxZoom": 18,
  "attribution": "© Tile authors"
}
```

```sh
GOWORK=off go run ./examples/gallery/cmd/gallery-sim --webview-map-config /path/to/provider.json
```

Open **Controls**, then **Map**. The camera frames the supplied region or
fits the pins, including clusters across the antimeridian. Select a marker
or use the **Map pin** picker to show its callout. **Open pin details** appears
for pins with a declared Go destination. Pins and attribution remain usable
when tiles fail. WebView supports the base map capability. Location,
geocoding, route overlays, and offline tiles are unavailable.

Omit the provider to leave the tile endpoint and map module disabled. The
browser requests XYZ coordinates at the app origin. Go expands them into the
single configured template, which accepts no credentials, query parameters,
or redirects. Each viewport displays up to 12 tiles and starts up to four
loads at a time. The host allows up to eight concurrent requests, uses a
five-second upstream timeout, and accepts up to 512 KiB per tile. It decodes
and serves a static PNG with no persistent tile cache. Tile attempts and pin
callbacks from replaced maps cannot update the new map or navigate from it.

## Verification

Headless Chromium tests run the Gallery with iOS and Android styles against a
controlled HTTPS provider. They cover the default startup without tile
requests, configured tiles and attribution, pin navigation, and provider failure.
Go tests also cover request limits and malformed responses. Node tests cover
keyed updates, dateline framing, and cleanup after page or component replacement.
Real provider tiles, WKWebView, Android WebView, WebView2, and accessibility
acceptance are NOT RUN.

Go tests cover bounds, empty and malformed data, event allowlists, 200 pins,
and renderer negotiation with and without a compiled adapter. Android JVM
tests with controlled view and location providers cover keyed pin and
region updates, detail events, stale callbacks, grant and denial, and
cleanup. On Windows, the standard CLI built both Gallery APK variants with
SDK 36 and generated Go bindings. The configured build used a placeholder
tile endpoint. Route overlay checks cover Go payload bounds and negotiation,
JVM updates and removal, projection at the antimeridian and poles, and SDK
compilation with generated Go bindings. Android emulator UI, live provider
tiles, physical-device location and permission behavior, TalkBack, and
hardware performance are NOT RUN. The Android 14 emulator process exited
before boot.

The iOS renderer tests execute
Foundation payload decoding and compile/link the maps-enabled optimized UIKit
source set for the iOS simulator. See `examples/gallery/gallerynative` for a
Go-only map and detail routes.

Simulator XCUITest acceptance passed on iPhone 17 with iOS 27.0: four tests,
zero failures, covering all three labelled pins, City Hall callout navigation,
and the system user-location annotation after a simulated location grant.
The fourth test resets location authorization, accepts the system when-in-use
alert and verifies that the re-created map shows the user-location annotation.
The captured map showed three pins and the simulated user-position indicator.
This does not establish physical-device location or device permission behavior.

NOT RUN: physical-device location and permission UX, VoiceOver, and
hardware performance. Simulator compilation or launch is not evidence of these.

### Simulator UI acceptance

The UI-test-only project in `extension/maps/uitest` uses XCUITest against the
separately installed CLI-built gallery, not an application target or signing
team. Boot an iPhone simulator and run from the repository root:

```sh
GOFASTR_IOS_UITEST=1 \
GOFASTR_IOS_DEVICE="<booted-simulator-udid>" \
GOFASTR_IOS_UITEST_OUT="$HOME/maps-simulator/acceptance" \
GOWORK=off go test ./extension/maps -run TestGalleryMapUI -v -count=1 -timeout=20m
```

The output directory must be outside the repository and must not already contain
`Maps.xcresult`. The opt-in wrapper builds the gallery with `--location --location-usage`,
installs it, grants location with `simctl privacy`, and sets a simulated position
before launching. It runs `xcodebuild test` with the shared `MapsUITests` scheme,
serially on the specified simulator. Normal Go test runs skip UI acceptance.
The four tests check pin identifiers and labels, callout navigation to a detail
screen, a visible user-location annotation, and first-time authorization across
renderer suspension. The result bundle retains a map
screenshot attachment; the wrapper also writes `map-screen.png` on success.

To rerun only XCUITest against an already built and installed gallery:

```sh
xcodebuild test -project extension/maps/uitest/MapsUITests.xcodeproj \
  -scheme MapsUITests -destination "platform=iOS Simulator,id=<booted-simulator-udid>" \
  -parallel-testing-enabled NO -derivedDataPath "$HOME/maps-simulator/DerivedData" \
  -resultBundlePath "$HOME/maps-simulator/Maps.xcresult" CODE_SIGNING_ALLOWED=NO
```
