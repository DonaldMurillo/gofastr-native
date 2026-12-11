# USB and serial accessories

`extension/usb` (`gofastr.usb/v1`) is a compiled `service` extension (adapter API 2)
for bounded foreground USB host discovery and bulk IN/OUT transfers on native
Android. Core renderer packages (`nativeui`, `render/android`, `render/ios`,
`render/windows`, `render/macos`, `render/linux`) are unchanged; applications
opt in explicitly by registering `usb.Definition()` with
`nativeui.NewWithExtensions`.

## Registration and usage

```go
app, err := nativeui.NewWithExtensions(
    "/usb",
    []extension.Definition{usb.Definition()},
    routes...,
)
```

An admitted screen action builds a typed operation with `usb.Service` and returns
it through `nativeui.ServiceRequest.Extension`:

```go
op, err := usb.Service(usb.Request{
    Operation: usb.Discover,
    Filters:   []usb.Filter{{VendorID: 0x0403, ProductID: 0x6001}},
})
if err != nil {
    return nativeui.Result{}, err
}
return nativeui.Result{
    Service: &nativeui.ServiceRequest{ID: "usb", Extension: op},
}, nil
```

In the route's `Services` continuation, decode completed outcomes with
`usb.DecodeResult(res.Extension)`. Non-completed outcomes (`denied`,
`cancelled`, `unsupported`, `failed`) arrive with an optional plain status
message and carry no extension payload.

## Operations and bounds

| Operation | Purpose | Bounds |
|---|---|---|
| `discover` | Enumerate attached USB devices matching 1..8 non-empty unique filters (`VendorID`, `ProductID`, `DeviceClass`). Never requests USB permission. | Up to 16 devices; sanitized `ProductName` <= 128 UTF-8 bytes without control characters. |
| `open` | Open a discovered device (`DeviceID`), request per-device Android USB permission if needed, and claim an interface exposing bulk IN and OUT endpoints. | `InterfaceIndex` 0..255; `TimeoutMillis` 1..5000 (default 2000); up to 4 concurrent open sessions. |
| `write` | Bounded bulk OUT transfer on an open `SessionID`. | `Data` 1..4096 bytes; `TimeoutMillis` 1..5000 (default 2000); returns `BytesTransferred` (1..len(Data)). |
| `read` | Bounded bulk IN transfer on an open `SessionID`. | `MaxBytes` 1..4096; `TimeoutMillis` 1..5000 (default 2000); returns `Data` (0..MaxBytes). |
| `close` | Release the claimed USB interface and close `UsbDeviceConnection` for `SessionID`. | Explicit teardown; confirms `Closed: true`. |

## Privacy and lifecycle

- **Opaque identifiers**: attached devices receive per-process HMAC-SHA256 IDs
  (`^usb-[0-9a-f]{32}$`), and opened sessions receive random opaque IDs
  (`^usbs-[0-9a-f]{32}$`). Raw USB serial numbers and `/dev/bus/usb/...` system
  device paths never cross into Go.
- **No manifest permissions**: Android `UsbManager` uses per-device runtime
  permission dialogs via an explicit package-scoped `PendingIntent`
  (`FLAG_UPDATE_CURRENT | FLAG_MUTABLE` on API 31+), with `BroadcastReceiver`
  instances registered using `Context.RECEIVER_NOT_EXPORTED` on API 33+.
- **Capability discovery**: checks `PackageManager.FEATURE_USB_HOST` and
  `Context.USB_SERVICE` without prompting or reading serial numbers, advertising
  `gofastr.usb/v1` (`discover`, `open`, `write`, `read`, `close`) when USB host
  mode is present and `unavailable` otherwise.
- **Detach and foreground cleanup**: `ACTION_USB_DEVICE_DETACHED` monitoring is
  active only while an open request or session exists. Detach, explicit `close`,
  activity pause (when not showing the system permission prompt), activity stop,
  and activity destruction release claimed interfaces, close connections,
  unregister receivers, and settle in-flight tasks at most once.

## Verification

- Go unit and contract tests (`GOWORK=off go test -count=1 ./extension/usb/...`):
  `extensiontest.Check`, `extensionlint.Static`, request/result bounds, unknown
  and forbidden fields, opaque ID validation, non-sensitive error checks, and
  end-to-end `nativeui.NewWithExtensions` admission via `nativeuitest`.
- Controlled JVM tests (`extension/usb/testdata/USBPolicyTest.java`): run
  unmodified `USBPolicy.java` covering filter matching, 16-device cap, 128-byte
  UTF-8 product name sanitization, opaque ID generation, 4-session cap,
  `discover -> open -> write -> read -> close`, permission denial and timeout,
  single-settlement, detach teardown, pause/stop/dispose cleanup, and late
  worker handle closure.
- Android SDK compilation (`javac --release 11` against `android.jar` and
  `gofastr-native extension check --pkg ./extension/usb --java`): verifies
  unmodified `GofastrUSB.java` and `USBPolicy.java` compile cleanly against
  adapter API 2.
- **NOT RUN**: Android emulator runtime runs, physical USB OTG / serial
  accessory enumeration and bulk transfers, OS USB permission dialogs, physical
  USB detach broadcasts, and TalkBack accessibility checks.
