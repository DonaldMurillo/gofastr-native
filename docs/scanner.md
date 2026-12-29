# Barcode scanner

`device/scanner` defines a one-shot `scanner/v1` device service. The native iOS
renderer scans from a live camera preview or an image selected from Photos.
The opt-in `extension/barcode` adapter on native Android also supports taking
a still photo. Compatible WebViews scan selected images and live camera frames.

```go
request := nativeui.ServiceRequest{
    ID: "scan",
    Scan: &scanner.Request{Title: "Scan selected image", Mode: scanner.ModeImage, Symbologies: []scanner.Symbology{scanner.QR}},
}
```

Return the request from an explicit action and handle its result in
`Route.Services["scan"]`. The same request and result types work across the
renderers. A completed result requires `ServiceResult.Scan`, with
`Value` and `Symbology`; cancelled, denied, unsupported and failed outcomes carry
no scanned content. Do not automatically open URLs or execute scanned text.

Go screens can query the negotiated scanner modes with `RendererContract`.
Use `scanner.ModeLive` for a live preview, `scanner.ModeImage` for image
selection, and `scanner.ModePhoto` for a still camera photo.

```go
contract, ok := nativeui.RendererContract(ctx)
canScanLive := ok && contract.OperationSupport(nativeui.CapabilityScanner, scanner.ModeLive) == nativeui.SupportAvailable
canScanImage := ok && contract.OperationSupport(nativeui.CapabilityScanner, scanner.ModeImage) == nativeui.SupportAvailable
```

Set `Request.Mode` to an advertised mode to start that operation directly.
An explicit unavailable mode returns `unsupported`. Omit `Mode` to use the
renderer default. Older renderers may advertise `scanner/v1` without listing
modes. Keep the generic scan action for them. Permission and cancellation
are reported when the action runs.

The title is required, plain UTF-8 text without control characters, at most 200
bytes. Empty symbologies means all supported formats: `qr`, `ean13`, `ean8`,
`upce`, `code39`, `code93`, `code128`, `itf14`, `pdf417`, `aztec`, `datamatrix`.
Unknown and duplicate formats are rejected. `Request.Validate` checks requests;
`Request.Accept` requires a nonempty valid UTF-8 value of at most 4096 bytes and
a requested known format. Scanned values may contain line breaks and other
control characters; treat them as untrusted data.

## WebView scanning

Both WebView modes require a secure context and a working
[`BarcodeDetector`](https://developer.mozilla.org/en-US/docs/Web/API/BarcodeDetector)
that reports at least one format the scanner contract can represent. The decoder
searches the intersection of the browser's reported formats and the request.
Requests with no matching formats and still-photo requests settle as `unsupported`.
An unspecified mode uses `image` when available and `live` when it is the
only option.

### WebView selected images

The `image` operation also requires a single-file input with picker cancellation
and `createImageBitmap`.

**Choose image** opens the browser's file picker for PNG and JPEG images.
The renderer checks the file header for limits of 4096 pixels per side and
16 megapixels before decoding. It checks the decoded size again before
detecting barcodes. The file limit is 16 MiB and the whole scan has a
ten-second timeout. The renderer releases the bitmap after
settlement and discards late results after page departure. The picker may
temporarily hide the page. If it returns a selection during that time, scanning
waits for the page to become visible again. Hiding the page during decoding
cancels the scan.

Closing the picker or pressing **Cancel** settles as `cancelled`. An image
without a matching code settles as `failed` with the message "No supported code
was found in the image." Unreadable, oversized and timed-out images also settle
as `failed`. A completed scan sends only the value and symbology to the Go
continuation. The image stays on the device. Scanning requires no camera or
camera permission.

### WebView live camera

The `live` operation requires `getUserMedia` and inline video playback from a
media stream. If the browser exposes the document's camera permissions policy,
discovery checks that the policy allows camera access. Discovery makes no
permission requests. The host must allow camera capture. `webhost.Build`
blocks camera access by default. Apps that use live scanning can set
`webhost.Options.PermissionsPolicy` to `geolocation=(), microphone=(), camera=(self)`.
Android WebView builds also need a camera-enabled host. The Android shell
enables camera permission handling for extensions that declare the `camera`
WebView permission.

Return `scanner.ModeLive` from a Go action. **Start camera** in the admitted scan
dialog requests video access and prefers the rear camera. A refusal settles as
`denied`. An absent camera settles as `unsupported`. The renderer scans one
ready frame at a time and waits 100 milliseconds between attempts. The whole
attempt has 30 seconds, including the permission request. A timeout, camera
error or detector error settles as `failed`.

The first matching code stops all tracks and returns only its value and
symbology. The renderer keeps frames on the device. **Cancel**, camera track
interruption or leaving the foreground stops the camera and cancels the scan.
Document retirement releases the preview and discards late permission and
decode results. A permission grant that arrives after settlement is stopped
when it arrives.

Run the WebView fixtures with `node --test render/webview/scanner.test.cjs`
and `GOWORK=off go test ./internal/simtest -run 'Test(Live|SelectedImage)ScannerWebView'`.
The Chromium tests use a controlled detector with real PNG decoding or a
synthetic camera stream. Native live decoding, actual WebView hosts, physical
cameras and accessibility are **NOT RUN**.

## iOS permissions and lifecycle

A scan opens the picker or the live camera only for an admitted action: the
reply to the Go action the user just ran, while its screen is still the
visible, active foreground screen. A request from a continuation (the reply
to a presentation, file or service result), a legacy dispatch or a deferred
reply is not admitted. Neither is one that arrives after the app or screen
left the foreground. Such a scan settles as `cancelled` with the message
"Barcode scanning requires a user action." before any UI opens. As on
Android, this check comes before the mode check, so a non-admitted request
for a mode the device lacks also settles as `cancelled`. Android also checks
the requested code formats first and reports formats it cannot read as
`unsupported` before the admission check; iOS has no such format check.

`image` uses the system Photos picker without requesting access to the photo
library or camera. `live` is additionally available when the app has nonblank
`NSCameraUsageDescription` and the device has a camera. A request without a
mode opens live scanning when available and otherwise opens the picker.
Live scanning asks for camera permission after the sheet appears. A refusal
reports `denied`. The first accepted code stops capture before dismissal.
Cancel, backgrounding and capture interruption report `cancelled`. Capture
errors report `failed`.

The picker accepts one image. Closing it without a selection reports
`cancelled`. The adapter reads up to 16 MiB from the provider's temporary
file, rejects sources over 100 megapixels and applies the image orientation
when sampling to at most 2048 pixels per side. Vision decodes the sampled
image off the main thread. An unreadable, oversized, timed-out or
code-free image reports `failed`. Revoked access reports `denied`.
Cancellation retires the provider work and ignores late callbacks. A scan
settles once. Go receives the code and format. The app saves no image or video.

`TestUIKitScanARAdmissionSourceContract` checks the gate and the
admitted-action wiring on any OS: the admission the screen computes for a
reply, the `admittedAction` argument it passes to the foreground coordinator,
and the foreground check the runner repeats when it executes.
`TestUIKitScanARAdmissionGate` runs the UIKit service runner with Mac Catalyst
in the `macOS UIKit` CI job: it checks that no scan presents UI without
an admitted foreground action. It also drives AR placement replies from the Go
runtime through the screen controller and the foreground coordinator: a
continuation, an app that leaves the foreground between the reply and
execution, and a reply that was not admitted when it arrived all settle as
`cancelled`. That check needs macOS with Xcode and is **NOT RUN** outside CI.
Hardware and simulator acceptance of the gate is **NOT RUN**.

The CLI includes camera purpose text by default. Use an accurate purpose such
as `--camera-usage 'Scan a code when you choose Scan code.'`. An empty
`--camera-usage` leaves image scanning available.

## Android adapter

Register the adapter so Android builds compile it and bind its decoder:

```go
app, err := nativeui.NewWithExtensions(root, []extension.Definition{barcode.Definition()}, routes...)
```

`barcode` is `github.com/DonaldMurillo/gofastr-native/extension/barcode`. iOS
builds ignore it because it has no UIKit adapter. Without it, Android reports
`scanner/v1` unavailable and a scan settles as `unsupported`. The adapter
accepts no file operations; scans always go through `ServiceRequest.Scan`.

A scan without a mode opens a dialog titled with `Request.Title`. The choices
match the advertised operations. An explicit mode opens its scanner directly.

A scan opens UI only for an admitted action: a Go action the renderer runs
while the activity is in the foreground. Otherwise, for example for a request
from a continuation or a deferred reply, the scan settles as `cancelled` with
the message "Barcode scanning requires a user action." before the chooser,
camera, camera app or picker opens. A request for formats Android cannot read
still settles as `unsupported`.

- **Scan live** (`live`) opens a camera preview when the build enables the
  camera and Android reports one for preview. It prefers the rear camera.
- **Take photo** (`photo`) requires a camera-enabled build, camera hardware
  and an installed system camera app. It hands off to that app for a still
  photo.
- **Choose image** (`image`) opens the Storage Access Framework picker for one
  image and needs no storage permission.

The adapter declares `android.permission.CAMERA` and makes camera hardware
optional in the APK manifest. With an empty `--camera-usage`, only **Choose
image** appears. Operation discovery checks the build and device without
checking for a runtime grant. If a grant is needed, Android asks after the
user chooses a camera option. A refusal returns `denied`.

The live scanner decodes one frame at a time and releases the camera before
returning the first accepted result. Cancelling, leaving the activity during
the preview or losing the preview surface settles as `cancelled`. The scanner
discards late permission and decode results after settlement. Camera errors
settle as `failed`. Preview frames stay in memory.

All three modes decode offline and support the 11 formats listed above.
UPC-A codes report `ean13` with a leading zero, the value iOS reports. GS1-128
values start with the `]C1` symbology identifier and separate fields with
GS (0x1d).

Closing the chooser, camera app or picker reports `cancelled`. A photo or
image with no code in a requested format reports `failed` with the message
"No supported code was found in the image." An unreadable or oversized image
also reports `failed`, and revoked image access reports `denied`. The adapter
reads up to 16 MiB, rejects sources over 100 megapixels and samples images to
at most 2048 pixels per side. It deletes the private camera photo when the
task settles.

Go tests decode fixtures for every supported format through the scanner's
decoder and check the Aztec and PDF417 result JSON. Java tests cover operation
discovery, permission denial, cancellation, reopening, duplicate results, the
admitted-action check through every `perform` overload, and the renderer
passing the flag.
The adapter compiled against the Android SDK and generated gomobile bindings
before the admission check was added; the SDK compile with it is **NOT RUN**.
Android emulator and hardware checks are **NOT RUN**.

### Dependency and license

The Android CLI builds with gomobile, javac and Android SDK tools, with no
Gradle or Maven dependency resolution. gozxing is an MIT-licensed Go port of
ZXing core (Apache-2.0). PDF417 uses the reader from
[zxinggo](https://github.com/fabiomarini/zxinggo), another pure-Go ZXing port.
Distribute the adapter with the
[gozxing and ZXing notice](../extension/barcode/LICENSE-gozxing), the
[zxinggo notice](../extension/barcode/LICENSE-zxinggo) and the
[xerrors notice](../extension/barcode/LICENSE-xerrors).

## Simulator UI checks

The device-features example shows actions for the negotiated modes, including
**Scan code** for live scanning and **Scan selected image**. It displays the
value and symbology or the terminal status. Run on a Mac with an installed
simulator runtime:

```sh
SIMULATOR_UDID=<simulator-uuid> bash scripts/ios-ui-tests.sh
```

The script builds the native example, installs it with `simctl`, and runs the
standalone XCUITest target against `dev.example.devicefeatures`. Set `OUT` to
choose the build and test-output directory. The two tests cover completion and
cancellation. No third-party test dependencies are required.

Only simulator builds recognize launch environment `GOFASTR_SCANNER_FIXTURE`.
When set, the sheet offers **Scan test code**, renders the environment text
using `CIQRCodeGenerator`, and decodes the image using Vision's
`VNDetectBarcodesRequest`. When Vision returns no usable barcode, the simulator
tries Core Image's QR detector on the same pixels. Both decoders apply the
requested symbology and Go result validation. The fixture skips camera
permission and hardware discovery. Non-QR-only requests cannot complete from this QR fixture. The
environment hook and test button are compiled out of physical-device builds.

Executable macOS Swift checks exercise a generated QR image through the
bounded Vision decoder, format filtering, picker cancellation and duplicate
settlement. Go binding tests cover discovery and the cancellation continuation.
The new iOS picker flow, camera behavior and accessibility on simulator and
hardware are **NOT RUN**.
