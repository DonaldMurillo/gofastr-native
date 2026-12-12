# Camera controls component

`extension/camera` provides the compiled `gofastr.camera/v1` rendering component
for reusable bounded camera preview controls: **zoom**, **torch**, **focus**,
and **exposure**. Register `camera.Definition()` with
`nativeui.NewWithExtensions` and include a block from `camera.Block` in
`Screen.Components`. Core packages (`nativeui` and platform renderers) stay
unchanged.

## Go API

```go
cfg := camera.DefaultConfig()
cfg.Lens = camera.LensBack
cfg.Zoom = 2.0
cfg.Torch = camera.TorchOff
cfg.Focus = camera.PointFocus(0.5, 0.5)
cfg.Exposure = camera.Exposure{
    Mode:           camera.ExposureAuto,
    CompensationEV: 0.5,
}
cfg.Label = "Document camera preview"
cfg.Actions = []camera.Action{
    {ID: "library", Label: "Photo library", Destination: "/photos"},
}

block, err := camera.Block("camera", cfg)
if err != nil {
    return nativeui.Screen{}, err
}
return nativeui.Screen{
    Title:      "Camera",
    Components: []extension.Component{block},
}, nil
```

### Bounded configuration

| Field | Rule | Default |
| --- | --- | --- |
| `Lens` | `camera.LensBack` (`"back"`) or `camera.LensFront` (`"front"`) | `"back"` |
| `Zoom` | Finite float in `[1.0, 10.0]` | `1.0` |
| `Torch` | `camera.TorchOff` (`"off"`), `camera.TorchOn` (`"on"`), or `camera.TorchAuto` (`"auto"`) | `"off"` |
| `Focus.Mode` | `camera.FocusContinuousAuto` (`"continuous-auto"`), `camera.FocusPoint` (`"point"`), or `camera.FocusLocked` (`"locked"`) | `"continuous-auto"` |
| `Focus.PointX`, `Focus.PointY` | Finite floats in `[0.0, 1.0]`, required if and only if `Focus.Mode == camera.FocusPoint` | omitted |
| `Exposure.Mode` | `camera.ExposureAuto` (`"auto"`) or `camera.ExposureLocked` (`"locked"`) | `"auto"` |
| `Exposure.CompensationEV` | Finite float in `[-4.0, 4.0]` | `0.0` |
| `AllowZoom`, `AllowTorch`, `AllowFocus`, `AllowExposure` | Each omitted or null flag disables its control | `false` (`true` in `DefaultConfig()`) |
| `HeightDP` | Bounded preview height in `[160, 640]` dp | `320` |
| `Label` | Accessible preview label, valid UTF-8, no control characters, at most 128 bytes | `"Camera preview"` in adapter |
| `Actions` | Up to 4 optional keyed navigation actions emitting opaque `action.<id>` keys | omitted |

`ValidateComponent` strictly decodes wire payloads with
`extension.DecodeComponent` (rejecting unknown fields, trailing JSON, missing
required fields, NaN/Inf, out-of-range values, oversized payloads, and forged
`Destinations`).

## Native Android Camera2 adapter

`extension/camera` ships an adapter API 2 Android component (`GofastrCamera` and
`CameraControlState`) declaring `android.permission.CAMERA` with zero external
dependencies.

- **Capability discovery**: `capabilities(host)` checks
  `PackageManager.FEATURE_CAMERA_ANY` and reports `"available"` or
  `"unavailable"` without opening camera hardware or prompting for permission.
  `operations(host)` advertises `zoom`, `torch`, `focus`, and `exposure`.
- **Lens selection.** The preview opens only a camera whose facing matches
  `Lens`. A missing front or back lens produces an unavailable status.
- **Zoom clamping and API 24–29 fallback**: On Android 11 (API 30) and later,
  requested zoom clamps to `CONTROL_ZOOM_RATIO_RANGE` intersected with Go's
  `[1.0, 10.0]` bounds and applies `CONTROL_ZOOM_RATIO`. On API 24–29 (or when
  zoom ratio is absent), requested zoom clamps to
  `[1.0, SCALER_AVAILABLE_MAX_DIGITAL_ZOOM]` and computes a centered
  `SCALER_CROP_REGION` from `SENSOR_INFO_ACTIVE_ARRAY_SIZE`.
- **Torch honesty**: Lenses without `FLASH_INFO_AVAILABLE` (such as most front
  cameras) report torch unavailable, keep `FLASH_MODE_OFF`, and disable the
  torch toggle without throwing.
- **Focus.** A tap or configured point maps through the preview texture's
  transform and stream aspect ratio. On API 24–29 the metering rectangle
  stays inside the centered zoom crop. With `CONTROL_ZOOM_RATIO`, Camera2
  uses post-zoom coordinates. Point focus requires support for AF regions
  and AF auto mode. Locked focus sends a one-shot AF start and reports the
  result. If Camera2 fails, aborts, or rejects the start request, the preview
  reports "Focus lock failed" and keeps running. Changing focus modes cancels
  a one-shot lock. Fixed-focus lenses skip the trigger.
- **Exposure**: `compensationEV` rounds and clamps to
  `CONTROL_AE_COMPENSATION_RANGE` using `CONTROL_AE_COMPENSATION_STEP` and sets
  `CONTROL_AE_EXPOSURE_COMPENSATION`. `CONTROL_AE_LOCK` is applied only when
  `CONTROL_AE_LOCK_AVAILABLE` is true.
- **Permissions and cleanup**: `Manifest.permission.CAMERA` is checked before
  calling `CameraManager.openCamera`. When permission is missing or denied, or
  when camera hardware is unavailable, the component renders a non-crashing
  status view and an explicit **Enable camera** button. On view detach, surface
  destruction, screen leave, activity pause/suspend, lens switch, or component
  disposal, the adapter sends `FLASH_MODE_OFF`, stops repeating requests, closes
  `CameraCaptureSession` and `CameraDevice`, and releases the preview `Surface`.
  An in-flight open keeps its callback thread until Camera2 delivers the
  device or an error. Only the current camera open can update the view or
  submit controls.

## UIKit and AVFoundation

The generated UIKit host sets `NSCameraUsageDescription` from
`-camera-usage`. Give it a purpose that describes the preview and stills.
An empty purpose, the iOS Simulator, or a device without a supported camera
makes the component unavailable. Discovery checks for a built-in wide-angle
camera without opening a session or requesting access. WebView has no adapter.

Tap **Enable camera** to request access. Denied and restricted access have
separate messages. Updating `Lens` switches the session to the exact facing
requested. The preview reports a missing lens without substituting another.

Zoom and exposure buttons step by 0.5 within the intersection of the Go and
device ranges. The adapter checks torch availability and mode support before
switching the light. It applies supported focus and exposure locks. Configured
points and taps use the preview layer's device coordinate conversion. VoiceOver
activation of a focusable preview targets the center. The four `Allow` flags
control interaction. Configured settings still apply when buttons are hidden.

On cameras supporting JPEG capture, **Take temporary photo** shows a local
review image. When the device has locked exposure, the adapter requests
`.speed` to preserve ISO and exposure duration in low light. Otherwise it
leaves the photo quality setting at its default.

The adapter re-encodes the oriented raster to a JPEG of at most 2048 pixels
on its longest side and 1 MiB. The review stays in memory. **Discard photo**,
a lens change, deactivation, and disposal clear it. The component writes
neither a temporary file nor a Photos asset. Only declared `action.<id>` keys
reach Go. For a photo result in Go, use the
[photo file extension](photos-services.md).

Session startup, configuration, capture processing, and shutdown run on a
serial queue. Removing the preview, leaving the screen, or locking the device
retires the session and turns off the torch. Late callbacks cannot update a
replacement preview.

## Verification

- `GOWORK=off go test -count=1 ./extension/camera -run '^TestIOSCamera'`
  compares the Swift fixture to a Go snapshot. With Swift installed, it also
  exercises decoding, control limits, allow flags, exposure priority, and
  in-memory still size limits.
  With Xcode on macOS, it compiles and links the embedded camera sources with
  the UIKit renderer against the iOS SDK.
- **NOT RUN** for iOS Simulator execution, physical iPhone preview, permission
  prompts, controls, locked low-light capture, background and lock behavior,
  and VoiceOver.

- `GOWORK=off go test -count=1 ./extension/camera/... ./extension/extensionlint ./extension/extensiontest ./internal/repocheck`:
  covers manifest and adapter API 2 checks (`extensiontest.Check` and
  `extensionlint`), Go config and strict wire JSON validation, `nativeui`
  capability/operation negotiation and refusal, the pure-Java
  `CameraControlState` JVM fixture (API 30+ zoom ratio clamping, API 24–29
  `SCALER_CROP_REGION` math, rotated/mirrored `MeteringRectangle` mapping, EV
  step clamping, flash unavailability, permission grant/denial, lens switching,
  and teardown), JVM tests of the adapter with controlled Camera2 callbacks
  and capture requests, and `javac --release 11` compilation of
  `GofastrCamera.java` and `CameraControlState.java` against the
  Android SDK (`android.jar`) and `Extensions` / `ExtensionHost`.
- `GOWORK=off go run ./cmd/gofastr-native extension check --pkg ./extension/camera --java`:
  confirms dependency-graph discovery and SDK/renderer Java compilation.
- `GOWORK=off go vet ./extension/camera/...` and
  `GOWORK=off GOOS=linux CGO_ENABLED=0 go vet ./extension/camera/...`: pass.

**NOT RUN**: Android emulator runtime execution, physical-device Camera2
preview, live zoom/torch/focus/exposure hardware behavior, and TalkBack
accessibility checks.
