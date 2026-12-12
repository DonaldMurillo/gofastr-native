# Trail rides

This standalone Go module contains a [bar chart library](chart) and a
[Go-only phone app](demo/screens.go). The library owns both native adapters.
The module uses a relative replacement for the framework so a checkout
tests the same adapter API as the CLI. It needs no Go workspace.

## Build from this directory

```sh
export GOWORK=off
go test ./...
go vet ./...
go test ./chart -bench FullChart -benchmem
go tool gofastr-native extension check --pkg ./demo --java
go tool gofastr-native build --platform android-emu --renderer native --pkg ./demo --id com.example.trailrides --name "Trail rides"
go tool gofastr-native build --platform ios-sim --renderer native --pkg ./demo --id com.example.trailrides --name "Trail rides"
```

The Android build needs the SDK, NDK and JDK. The iOS build needs macOS and
Xcode. Use `run` in place of `build` to install and launch on a suitable
emulator or simulator.

## How a selection reaches Go

[The manifest](chart/gofastr-native.extension.json) names one API 2
component capability. The CLI follows the bind package's imports separately
for iOS and Android. It copies the source files unchanged and generates
`MobileComponentExtensions.install` and `Extensions.install` calls. The
app must also select `chart.Definition()` in its Go registry. If the host
omits the capability, reports it unavailable or offers only fallback, the
runtime returns `unsupported` on open. There is no WebView adapter.

Each snapshot contains 1–24 points, a unit and an event map. A button
emits only its point ID. The renderer resolves the key against the current
map and uses guarded navigation. The detail route calls a typed Go render
function with a point from the original series. Treat this as a read.
A refresh or direct route can also invoke the function. Use ordinary Go
actions for writes and enforce any access checks on the destination.

**Switch week** runs a Go action. The weekly goal uses the standard
progress screen refresh on UIKit. A component-only UIKit screen does not
automatically refresh after every action. On both platforms the new snapshot
keeps the chart ID, changes the data and destinations, reorders rows and
adds or removes a point. Retained buttons take the new emitter. Removed
buttons lose their callbacks. Android suspends a hidden chart and resumes
it on return. UIKit can dispose the view and mount it again. Neither
adapter holds global screen state.

## Publish your own chart

1. Start a module under a domain you control with `go mod init example.com/rides`
   and require a released API 2 version of `github.com/DonaldMurillo/gofastr-native`.
   Pin the CLI to the same version. For a new library use
   `gofastr-native extension init --kind component --name com.example.rides/v1 --out ./chart`.
   To adapt this example instead, copy the chart directory, update its test
   import path and choose unique manifest, Go, Swift and Java identities.
2. Embed the manifest and every declared source. Keep the Go validation
   bounded, use opaque keys and implement only the adapters you advertise.
   Check the library and a consuming app with `extension check --java`, then
   build both platforms. Keep the local framework replacement out of your
   published module. Run `go mod tidy`, review licenses and publish a
   semantic version tag in your module repository. See the
   [publishing guide](../../docs/extension-publishing.md) for versioning.
3. In a separate app run `go get example.com/rides/chart@v1.0.0` using your
   published path and version. Import the chart package and the framework's
   `extension` and `nativeui` packages. A minimal app constructor looks like this.

```go
func screens() (*nativeui.App, error) {
    rides := chart.Series{Unit: "km", Points: []chart.Point{
        {ID: "canal", Label: "Canal path", Value: 18},
        {ID: "lake", Label: "Lakeshore", Value: 22},
    }}
    block, err := rides.Block("distance", "/rides")
    if err != nil {
        return nil, err
    }
    return nativeui.NewWithExtensions("/", []extension.Definition{chart.Definition()},
        nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
            return nativeui.Screen{Title: "Distance", Components: []extension.Component{block}}, nil
        }},
        nativeui.Route{Path: "/rides/{point}", Screen: rides.OnSelect(func(_ context.Context, p chart.Point) (nativeui.Screen, error) {
            return nativeui.Screen{Title: p.Label, Text: fmt.Sprintf("%d km", p.Value)}, nil
        })})
}
```

Add a second chart with a different component ID. Give different datasets
their own route prefixes and matching callbacks. Rebuild the app to include
the adapters. The [walkthrough](../../docs/extension-walkthrough.md) covers
creating an app and testing a library before publication.

## Verification

From the repository root, `GOWORK=off go test -v ./cmd/gofastr-native -run '^TestIndependentComponent$'`
checks both dependency graphs, copied sources and generated catalogs. On
macOS it also compiles and links the UIKit renderer, catalog and chart
without the Go binding bootstrap. The module tests cover the JSON protocol,
selection and shutdown. A JVM test uses view doubles to exercise native
button text, minimum height, bar proportions, listener replacement,
suspension and disposal. The benchmark measures Go construction and
validation at the point limit.

For the iOS UI test, install the demo with the bundle ID above on a booted
simulator. Set `GOFASTR_IOS_DEVICE` to its UDID and run from this directory.

```sh
xcodebuild test -project uitest/ChartUITests.xcodeproj -scheme ChartUITests \
  -destination "platform=iOS Simulator,id=$GOFASTR_IOS_DEVICE" \
  -parallel-testing-enabled NO -derivedDataPath "$(mktemp -d)" CODE_SIGNING_ALLOWED=NO
```

On either platform, check that Canal path opens 18 km, then go back and
switch weeks. The total should change from 82 to 38, Park loop should
disappear and Canal path should open 26 km. Repeat quickly, background and
return, then rotate and enlarge text. Expect one detail per activation,
no stale rows, wrapping labels and a tappable zero-value Ridgeline. With
VoiceOver or TalkBack check that each point has one button, spoken name,
value and unit. Check frame timing and memory during repeated navigation
on hardware.

Local checks covered the Android build and Go/JVM tests. Swift compilation,
simulator and emulator interaction, physical devices, screen readers and
device performance were **NOT RUN** locally.
