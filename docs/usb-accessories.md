# USB and serial accessories

`extension/usb` (`gofastr.usb/v1`) is a compiled `service` extension (adapter API 2)
for bounded foreground USB host discovery and bulk IN/OUT transfers on native
Android. Applications opt in by registering `usb.Definition()` with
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

Offer a separate screen action to open a discovered device. An `open` request
needs a current foreground action even if Android already granted USB
permission. An open replayed after a pause settles as `cancelled`.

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
- **USB permission**: Each open that needs permission has its own package-scoped,
  one-shot `PendingIntent`. The receiver accepts a reply for the active
  request and matching device, then checks the grant with `UsbManager`.
  API 33 and later use a non-exported receiver. On API 24 through 32, the
  generated app's signature permission limits who can send the callback.
- **Capability discovery**: checks `PackageManager.FEATURE_USB_HOST` and
  `Context.USB_SERVICE` without prompting or reading serial numbers, advertising
  `gofastr.usb/v1` (`discover`, `open`, `write`, `read`, `close`) when USB host
  mode is present and `unavailable` otherwise.
- **Detach and foreground cleanup**: The bound Activity monitors USB detach
  while an open request or session exists. Pause releases all established
  sessions, including while the USB permission dialog is up. A permission
  grant received during pause waits for the same Activity to resume before
  opening and claiming the interface. If pause cancels a request while Android
  is opening the device, the worker skips the interface claim and closes any
  connection Android returns. Stop and destruction cancel pending opens.

## Verification

- Go unit and contract tests (`GOWORK=off go test -count=1 ./extension/usb/...`):
  `extensiontest.Check`, `extensionlint.Static`, request/result bounds, unknown
  and forbidden fields, opaque ID validation, non-sensitive error checks, and
  end-to-end `nativeui.NewWithExtensions` admission via `nativeuitest`.
- Controlled JVM tests run the policy and adapter with fake USB devices,
  permission replies, and Activity callbacks. They cover operation bounds,
  permission reply matching and teardown, queued detach across rebinding,
  pause cleanup, cancellation while Android is opening the device, waiting for
  the Activity to resume, and stale action admission with and without an
  existing USB grant.
- Android SDK compilation (`javac --release 11` against `android.jar` and
  `gofastr-native extension check --pkg ./extension/usb --java`): verifies
  unmodified `GofastrUSB.java` and `USBPolicy.java` compile cleanly against
  adapter API 2.
- **NOT RUN**: Android emulator runtime runs, physical USB OTG / serial
  accessory enumeration and bulk transfers, OS USB permission dialogs, physical
  USB detach broadcasts, and TalkBack accessibility checks.
