# Resumable file transfers (`gofastr.transfers/v1`)

`extension/transfers` is an opt-in compiled service extension (adapter API 2)
that adds bounded, resumable in-process file downloads and uploads with durable
checkpoints, progress reporting, SHA-256 verification, cancellation, and
crash-recovery cleanup without changing `nativeui` or core renderer packages.

## Execution model and lifecycle

- **UIKit** uses ephemeral `URLSession` tasks. A serial queue owns service
  commands, delegate callbacks and checkpoint writes. Pausing or cancelling
  invalidates the task's session. After process death, the first command
  reconciles staging with the saved records and removes orphaned parts.
  Before renaming a verified download, UIKit saves its size and SHA-256.
  If interrupted at that point, it checks the staged file again before
  renaming it. If the rename already succeeded, it verifies the destination
  against the same checkpoint before reporting completion.
  Use `status` and explicitly `resume` paused transfers. There is no
  background session or automatic retry.
- **In-process worker pool**: On native Android, transfers execute on two
  bounded daemon threads inside the app process while the process is alive. This
  extension does **not** run a foreground service, `WorkManager` job, or system
  background scheduler. Work stops if the OS kills the app process.
- **Android manager per storage root**: `GofastrTransfers` maintains a
  single process-wide `TransferPolicy` per canonical storage root
  (`<filesDir>/gofastr-transfers`). Non-finishing activity recreations (such as
  configuration changes) attach to the same live manager without pinning
  destroyed activities or duplicating checkpoint writers. When the last tracked
  activity finishes (`isFinishing()`), teardown pauses active workers cleanly
  and preserves resumable checkpoints on disk.
- **Manifest permissions**: The extension manifest
  (`extension/transfers/gofastr-native.extension.json`) declares
  `android.permission.INTERNET` and `android.permission.ACCESS_NETWORK_STATE`.
- **Continuation admission**: Like other compiled service extensions, `enqueue`
  can be issued from a screen action, a continuation, or a deferred service
  reply without requiring a fresh user gesture.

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
| `enqueue` | Validates and registers a download or upload, persists its initial checkpoint, and queues work on the in-process worker pool. | `Transfer` metadata with opaque `xfer-<32 hex>` ID. |
| `status` | Queries one `TransferID` or lists all tracked transfers (at most 8 entries). | Single `Transfer` or bounded `Transfers` slice. |
| `pause` | Stops an active transfer cleanly, preserving `.part` checkpoints on downloads and resetting upload offsets to `0`. | Updated `Transfer` metadata (`paused` or terminal if already finished). |
| `resume` | Restarts a `paused` transfer. Downloads send `Range` and `If-Range` only to the URL that supplied the saved validator. Downloads without a matching validator and all uploads start at byte `0`. | Updated `Transfer` metadata. |
| `cancel` | Stops the transfer, deletes any staged `.part` file immediately, clears headers, and marks it `cancelled` (`resumable: false`). | Updated `Transfer` metadata. |
| `cleanup` | Removes terminal (`completed`, `cancelled`, `failed`) records and sweeps orphaned `.part` files left in staging. | `RemovedEntries` and `RemovedPartFiles` counts. |

## Security, integrity, and storage guarantees

- **HTTPS only and URL trust**: `URL` must be an absolute `https://` URL without
  userinfo, control characters, spaces, or backslashes (`<= 2048` bytes). The
  app owns URL host trust: loopback and private-range HTTPS hosts are not
  blocked by the extension. Malformed URL errors return a fixed message so
  query-string tokens never leak into logs or error results.
- **Cross-origin redirect header stripping**: Redirects are followed manually
  (up to 3 hops), strictly re-validated as `https://` without userinfo, and
  strip **all** caller-supplied headers (`Authorization`, `Proxy-Authorization`,
  `X-Api-Key`, custom token headers, and any other caller header) whenever the
  origin (scheme, host, or effective port) changes, and stay stripped if a later
  hop returns to the first origin. A redirect to `http://` or to a URL with
  userinfo is not followed, so no request, with or without credentials, leaves
  HTTPS. Same-origin redirects preserve validated headers.
- **Forbidden-header denylist**: Custom headers are capped at `8` entries
  (`MaxHeaders`) and filtered through a forbidden-header denylist rejecting
  framing, routing, cookie, and range headers (`Host`, `Content-Length`,
  `Transfer-Encoding`, `Connection`, `Cookie`, `Range`, `If-Range`, `Content-Range`,
  `Keep-Alive`, `Proxy-Connection`, `TE`, `Trailer`, `Upgrade`),
  case-insensitive duplicates, and CR/LF/control characters.
- **Checkpoint persistence and credentials**: `Authorization` and
  `Proxy-Authorization` headers are never written to disk or
  returned in results; authenticated transfers therefore cannot be resumed after
  a process restart and must be re-enqueued. Non-`Authorization` custom headers
  and the full transfer URL (including any presigned query tokens) are stored in
  plain text inside app-private `<filesDir>/gofastr-transfers/checkpoints.dat`
  on Android. UIKit uses `Application Support/gofastr-transfers/checkpoints.json`
  with the same credential exclusions. UIKit marks interrupted transfers
  that lost credentials as failed so a retry cannot silently omit them.
- **App-private relative paths and symlink confinement**: `LocalPath`
  (`<= 256` bytes) must be a clean relative path without leading/trailing `/`,
  `..`, `.`, `\`, `:`, or control characters. On Android, verified files live
  under `<filesDir>/gofastr-transfers/files/<LocalPath>` and staging lives under
  `<filesDir>/gofastr-transfers/staging/<id>.part`. Upload sources and download
  promotion targets reject symlinks escaping app-private storage, and active
  transfers on the same `LocalPath` do not overwrite a file being read by an
  active upload. UIKit uses the same `files` and `staging` subdirectories
  under its Application Support root. A PUT uses a separate bounded staging
  copy so it sends the exact bytes that passed the checksum check.
  Raw OS paths never appear in results or errors.
- **Bounded capacity and size**: At most `8` tracked transfers
  (`MaxActiveTransfers`) and at most `64 MiB` per transfer (`MaxBytes`).
  Header, `Content-Range`, and stream byte limits are enforced continuously;
  exceeding `MaxBytes` or streaming bytes beyond a declared `Content-Length` or
  `Content-Range` total aborts the transfer and deletes `.part` without writing
  `LocalPath`.
- **Download resume with `If-Range`**. Downloads save a strong `ETag` and a hash
  of the final response URL. With no `ETag`, a valid `Last-Modified` at least 60
  seconds before the response's valid `Date` qualifies. The adapter sends
  `Range` and `If-Range` only to the URL that supplied the validator. A new
  redirect target, a `200 OK`, or a conflicting validator or total starts the
  download from byte `0`. Older checkpoints without a saved URL identity also
  restart from byte `0`. A `206 Partial Content` body must fill its declared
  range and reach a known total before promotion. If the server omits the total
  in `Content-Range`, the adapter keeps the total from the checkpoint. A short
  body or a range that cannot establish completion leaves the transfer paused.
  The adapter hashes the staged file and checks `ExpectedSHA256` when supplied
  before it atomically renames the file into `files/<LocalPath>`.
- **Honest upload retries**: Plain HTTP `PUT` has no server offset-query
  protocol, so client bytes written to the socket on a paused, interrupted, or
  non-2xx upload are never treated as server-acknowledged progress. Pausing,
  restarting, or resuming an upload resets `bytesTransferred` to `0` and streams
  the full local file from byte `0` without sending partial `Content-Range`
  tails.
- **Metered networks**: `AllowMetered` defaults to `false`. The Android adapter
  checks `ConnectivityManager` (`NET_CAPABILITY_INTERNET` and
  `NET_CAPABILITY_NOT_METERED`) on API 24+ when a transfer starts. Unmetered-only
  transfers started on a metered or offline network remain `paused` until the
  app issues an explicit `resume` on an eligible network; nothing auto-resumes
  them. On UIKit, `AllowMetered` controls both expensive and constrained
  network access on each session. A network error pauses the transfer.

## Platform support and verification

| Target | Status |
|---|---|
| Native Android (`GofastrTransfers`, `TransferPolicy`) | Go and JVM tests passed. Android SDK compilation: **NOT RUN** (see below). |
| UIKit (`GofastrTransfers`) | The macOS job compiles the embedded adapter with the UIKit host and runs Foundation checks using intercepted requests, including cross-origin (host and port) redirect header stripping, refused `http://` and userinfo redirect targets (checked at the adapter's redirect decision), headers staying stripped when a chain returns to the first origin, and a resumed download whose resource changed (`200 OK`, a mismatched-ETag `206`, a `206` with no validator and a different total, and a `206` with a different `Last-Modified` and the same total when the stored validator is a date). |
| WebView / Desktop | Not implemented in this package (settles as `unsupported`) |

### Checks run

- **CI-runnable Go checks** (`GOWORK=off go test ./extension/transfers/...`):
  `extensiontest.Check`, `extensionlint.Static`, exhaustive request/result
  validation and `Accept` contract guards, URL error secret redaction, and
  `nativeuitest` end-to-end admission/settlement.
- **CI-runnable JDK policy tests** (`TestAndroidTransferPolicyJVM`, no Android
  SDK required): runs unmodified `TransferPolicy.java` across controlled
  scenarios including download + SHA-256 promotion, `If-Range` strong `ETag` and
  `Last-Modified` resume, version-A/version-B splice prevention (`200 OK`,
  mismatched `206`, a `206` with no validator and a different total, a `206`
  with a different `Last-Modified` and the same total, and missing/weak
  validator restart), restart from byte `0` when the whole known total is
  already staged, `Content-Range` start and body-length checks, short `206` bodies with an unknown total,
  changes in redirect target with a reused ETag, HTTP 4xx/429 handling, restart
  reconciliation branches, malformed checkpoint reload filtering, upload
  503-after-full-body byte-0 restart, symlink confinement, pure-Java
  `HttpChunkTransport` redirect re-validation and cross-origin stripping of all
  caller headers, real-executor concurrency tests for all stale-generation
  fences, static validators, and teardown.
- **CI-runnable JDK adapter tests** (`TestAndroidGofastrTransfersAdapterJVM`, no
  Android SDK required): compiles and runs unmodified `GofastrTransfers.java`
  and `TransferPolicy.java` against minimal Android stubs covering capabilities,
  single settlement, `rejectEnqueueFields`, `isNetworkAllowed`
  (offline/metered/unmetered), process-wide shared policy across recreated
  factories and non-canonical path aliases, cross-origin redirect header
  stripping, and replacement during finishing teardown while an old worker is
  still active. The JVM checks also reject references to API 26 filesystem
  classes in the transfer policy and adapter.
- **Android SDK compilation** (`TestAndroidTransfersCompileAgainstSDK` and
  `gofastr-native extension check --pkg ./extension/transfers --java`): **NOT RUN**.
  CI installs no Android SDK, so the test skips and `extension check` reports
  `NOT CHECKED: Java compilation`; no committed evidence records a pass.

### Checks NOT RUN

- Live iOS Simulator and physical iPhone transfers: **NOT RUN**
- Android emulator runtime execution: **NOT RUN**
- Physical-device transfer execution: **NOT RUN**
- Real HTTPS servers (live redirects, `If-Range`, `206`, and `PUT` behavior): **NOT RUN**
- Hardware network-drop and metered/unmetered transitions: **NOT RUN**
- Activity recreation on a device: **NOT RUN**
- TalkBack accessibility verification: **NOT RUN**
