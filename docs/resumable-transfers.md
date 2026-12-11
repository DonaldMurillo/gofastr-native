# Resumable background file transfers (`gofastr.transfers/v1`)

`extension/transfers` is a compiled service extension (adapter API 2) that adds
bounded, resumable background downloads and uploads with durable checkpoints,
progress reporting, SHA-256 verification, cancellation, and crash-recovery
cleanup without changing `nativeui` or core renderer packages.

## Registration and usage

Select `transfers.Definition()` explicitly when building the app's screen
registry:

```go
import (
    "github.com/DonaldMurillo/gofastr-native/extension"
    "github.com/DonaldMurillo/gofastr-native/extension/transfers"
    "github.com/DonaldMurillo/gofastr-native/nativeui"
)

app, err := nativeui.NewWithExtensions(
    "/transfers",
    []extension.Definition{transfers.Definition()},
    routes...,
)
```

Build service operations with `transfers.Service` and decode completed results
in the route's `Services` continuation with `transfers.DecodeResult`:

```go
op, err := transfers.Service(transfers.Request{
    Operation:      transfers.Enqueue,
    Direction:      transfers.Download,
    URL:            "https://files.example.com/archive/report.bin",
    LocalPath:      "reports/report.bin",
    MaxBytes:       4 << 20,
    ExpectedSHA256: expectedHex,
    AllowMetered:   false,
})
if err != nil {
    return nativeui.Result{}, err
}
return nativeui.Result{
    Service: &nativeui.ServiceRequest{ID: "transfer", Extension: op},
}, nil
```

## Operations

| Operation | Purpose | Result |
|---|---|---|
| `enqueue` | Validates and registers a download or upload, persists its initial checkpoint, and starts background work. | `Transfer` metadata with opaque `xfer-<32 hex>` ID. |
| `status` | Queries one `TransferID` or lists all tracked transfers (at most 8 entries). | Single `Transfer` or bounded `Transfers` slice. |
| `pause` | Stops an active transfer cleanly at a chunk boundary while keeping its `.part` file and byte offset checkpoint. | Updated `Transfer` metadata (`paused` or terminal if already finished). |
| `resume` | Continues a `paused` transfer from its persisted byte offset (`Range: bytes=<offset>-` on downloads). | Updated `Transfer` metadata. |
| `cancel` | Stops the transfer, deletes any staged `.part` file immediately, clears headers, and marks it `cancelled` (`resumable: false`). | Updated `Transfer` metadata. |
| `cleanup` | Removes terminal (`completed`, `cancelled`, `failed`) records and sweeps orphaned `.part` files left in staging. | `RemovedEntries` and `RemovedPartFiles` counts. |

## Security and storage guarantees

- **HTTPS only**: `URL` must be an absolute `https://` URL without userinfo,
  control characters, spaces, or backslashes (`<= 2048` bytes). Redirects are
  followed manually (up to 3 hops), restricted to `https://`, and strip
  `Authorization` and `Proxy-Authorization` across origins.
- **App-private relative paths**: `LocalPath` (`<= 256` bytes) must be a clean
  relative path without leading/trailing `/`, `..`, `.`, `\`, `:`, or control
  characters. On Android, files live under
  `<filesDir>/gofastr-transfers/files/<LocalPath>` and staging lives under
  `<filesDir>/gofastr-transfers/staging/<id>.part`. Raw OS paths never appear in
  results or errors.
- **Bounded capacity and size**: At most `8` tracked transfers
  (`MaxActiveTransfers`) and at most `64 MiB` per transfer (`MaxBytes`).
  Header and stream byte limits are enforced continuously; exceeding `MaxBytes`
  aborts the transfer and deletes the `.part` file without writing `LocalPath`.
- **Safe custom headers**: At most `8` custom headers (`MaxHeaders`), rejecting
  framing, routing, cookie, and range headers (`Host`, `Content-Length`,
  `Transfer-Encoding`, `Connection`, `Cookie`, `Range`, `Content-Range`,
  `Keep-Alive`, `Proxy-Connection`, `TE`, `Trailer`, `Upgrade`), case-insensitive
  duplicates, and CR/LF/control characters. `Authorization` and
  `Proxy-Authorization` are never written to the checkpoint file or returned in
  results.
- **Atomic verified promotion**: Downloads stream into `staging/<id>.part`.
  Before promotion to `files/<LocalPath>`, the full staged file is hashed with
  SHA-256 and checked against `ExpectedSHA256` when supplied. Mismatches delete
  the `.part` file immediately and never create or overwrite `LocalPath`.
- **Honest resume and restart recovery**: Resuming a download validates HTTP
  `206 Partial Content` and its `Content-Range` start offset and total size. If
  the server responds with `200 OK`, staging resets cleanly from byte 0 so bytes
  are never duplicated. On process restart, previously `running` or `queued`
  downloads reconcile to `paused` when a valid `.part` file is present, or to
  `failed` with `.part` deletion when staged data is missing or oversized.
- **Metered networks**: `AllowMetered` defaults to `false`. The Android adapter
  checks `ConnectivityManager` (`NET_CAPABILITY_INTERNET` and
  `NET_CAPABILITY_NOT_METERED`) on API 24+ and keeps unmetered-only transfers
  `paused` until eligible.

## Platform support and verification

| Target | Status |
|---|---|
| Native Android (`GofastrTransfers`, `TransferPolicy`) | Compiled against Android SDK (`javac --release 11`) and adapter API 2; pure-Java policy verified in controlled JVM tests |
| UIKit / WebView / Desktop | Not implemented in this package (settles as `unsupported`) |

### Checks run

- Go contract, validation, `extensiontest.Check`, `extensionlint.Static`, and
  `nativeuitest` end-to-end admission/settlement tests (`extension/transfers`).
- Controlled JVM tests of unmodified `TransferPolicy.java` covering full
  download + SHA-256 atomic promotion, mid-stream drop + simulated restart +
  HTTP `206` resume, abrupt crash reconciliation, HTTP `200 OK` reset without
  duplication, SHA-256 mismatch cleanup, header and chunked `MaxBytes` overflow
  cleanup, in-flight cancellation cleanup, orphan `.part` sweeping, 8-transfer
  cap, security refusals, metered-network gating, resumable upload checkpoints,
  and teardown.
- Android SDK compilation of unmodified `GofastrTransfers.java` and
  `TransferPolicy.java` against `android.jar` and `render/android` via
  `go test ./extension/transfers` and
  `gofastr-native extension check --pkg ./extension/transfers --java`.

### Checks NOT RUN

- Android emulator runtime execution: **NOT RUN**
- Physical-device background transfer execution: **NOT RUN**
- Live network-drop and resume on cellular/Wi-Fi hardware: **NOT RUN**
- TalkBack accessibility verification: **NOT RUN**
