# Watch companion service extension (`gofastr.watch/v1`)

`extension/watch` is an app-owned, zero-dependency compiled service extension
(`gofastr.watch/v1`, adapter API 2) for bounded watch companion messaging and
monotonic state synchronization.

Applications remain Go-authored and explicitly opt in per app through
`nativeui.NewWithExtensions`. Core packages and renderers are unchanged.

## Registration and typed Go usage

Register the extension definition when constructing the app:

```go
app, err := nativeui.NewWithExtensions(
	"/watch",
	[]extension.Definition{watch.Definition()},
	routes...,
)
```

Issue operations from screen actions using `watch.Service`:

```go
op, err := watch.Service(watch.Request{
	Operation: watch.UpdateState,
	Revision:  5,
	Entries:   map[string]string{"workout": "active", "zone": "2"},
})
if err != nil {
	return nativeui.Result{}, err
}
return nativeui.Result{
	Service: &nativeui.ServiceRequest{ID: "watch", Extension: op, Commit: true},
}, nil
```

Decode completed results in the route's `Services` continuation with
`watch.DecodeResult(result.Extension)` after checking `result.Status == nativeui.EffectCompleted`.
`watch.Definition()` validates both outbound requests (`ValidateService`) and
completed results (`AcceptService`) at the runtime boundary, rejecting unknown
fields, cross-operation fields, oversized payloads, invalid message IDs, and
control characters.

## Operations

| Operation | Request fields | Completed result fields | Semantics |
| --- | --- | --- | --- |
| `status` | none | `paired`, `companionInstalled`, `reachable`, `stateRevision`, `pendingMessages` | Read-only availability and queue snapshot. Never prompts or pairs. `reachable` requires both `paired` and `companionInstalled`. |
| `update-state` | `revision` (`>= 1`), optional `entries` | `acceptedRevision`, `delivered` | Persists the snapshot durably in app-private storage if `revision` strictly advances past the stored revision; rejects equal or regressing revisions cleanly. Reports `delivered: false` when queued while unreachable or unconfirmed by transport. |
| `send-message` | `topic`, optional `payload`, `timeoutMillis` (`1..10000`, default `5000`) | `messageId`, optional `replyPayload` | Sends one bounded foreground message to a reachable companion. Fails cleanly when unreachable instead of claiming delivery. |
| `next-message` | none | `hasMessage`, optional `message` (`id`, `topic`, `payload`, `receivedAtMillis`) | Peeks the oldest unacknowledged watch-originated inbound message without removing it. |
| `acknowledge` | `messageId` | `messageId`, `pendingMessages` | Removes `messageId` from the app-private inbox after Go durably processes it. Idempotent when already removed. |

## Bounds and invariants

| Limit | Value | Notes |
| --- | --- | --- |
| `MaxStateEntries` | `32` | Maximum keys in a state snapshot |
| `MaxStateBytes` | `16384` | Maximum serialized JSON bytes for `Entries` in the domain model and Android policy; single `ServiceOperation` wire payloads are also bounded by `extension.MaxPayload` (`8192` bytes) |
| `MaxKeyBytes` | `64` | Non-empty valid UTF-8, no control characters |
| `MaxValueBytes` | `1024` | Valid UTF-8, no NUL bytes |
| `MaxMessageTopicBytes` | `64` | Non-empty valid UTF-8, no control characters |
| `MaxMessageBytes` | `8192` | Valid UTF-8, no NUL bytes (applies to outbound `Payload`, `ReplyPayload`, and inbound `Message.Payload`; `ServiceOperation` wire envelopes are bounded by `extension.MaxPayload` = `8192` bytes, while results use `extension.MaxServiceResult` = `64 KiB`) |
| `MaxInboxEntries` | `32` | Bounded FIFO app-private inbox; when full, the oldest entry is evicted before storing a newer message |
| `MaxTimeoutMillis` | `10000` | Default `5000` (`DefaultTimeoutMillis`) when `0` is passed to `watch.Service` |
| Opaque message ID | `^wmsg-[0-9a-f]{32}$` | Cryptographically random per-message opaque identifier |

## Native Android adapter

`GofastrWatch.java` implements `Extensions.ServiceFactory` using only
`ExtensionHost` and standard Android SDK APIs (API 24+, with
`android.companion.CompanionDeviceManager` guarded on API 26+ and
`getMyAssociations()` guarded on API 33+). It declares no broad Android
permissions and has zero external dependencies.

- **Pure-Java policy**: `WatchCompanionPolicy.java` isolates monotonic revision
  enforcement, JSON persistence, 32-entry FIFO inbox retention, reachability
  gating, single-settlement guards, and lifecycle cancellation so it executes
  directly on a host JVM.
- **No-prompt capability discovery**: `capabilities(host)` checks an installed
  `WatchCompanionPolicy.Transport` or API 26+ `CompanionDeviceManager`
  availability without prompting or initiating pairing, advertising
  `supportedOperations` (`status`, `update-state`, `send-message`,
  `next-message`, `acknowledge`) only when available.
- **Pluggable transport seam**: Apps integrating Wear OS Data Layer or another
  companion bridge can install a `WatchCompanionPolicy.Transport` via
  `GofastrWatch.installTransport(transport)` and enqueue watch-originated
  messages via `GofastrWatch.deliverInboundMessage(context, topic, payload, receivedAtMillis)`.
  Without a custom transport, `GofastrWatch` uses read-only
  `CompanionDeviceManager` association checks, queues state updates durably in
  app-private `SharedPreferences` with `delivered: false`, and fails
  `send-message` honestly because no live watch transport is reachable.
- **Lifecycle cleanup**: `GofastrWatch` registers activity lifecycle callbacks
  on the hosting `Application` and cancels pending foreground `send-message`
  waits on pause, stop (owner loss), and destroy (dispose) with
  single-settlement guarantees.

## Verification status

Verified:
- Go contract tests, `extensiontest.Check`, `extensionlint.Static`, bounds,
  forbidden cross-operation field rejection, opaque ID validation, and
  `nativeui.NewWithExtensions` end-to-end admission through `nativeuitest`.
- Pure-JVM tests compiling and running unmodified `WatchCompanionPolicy.java`
  for discovery, monotonic state persistence and restart reload, stale-revision
  rejection, reachable vs unreachable `send-message`, timeout and
  single-settlement guards, 32-entry FIFO inbox peek/acknowledge/eviction, and
  pause/owner-loss/dispose cancellation.
- Real Android SDK `javac --release 11` compilation of unmodified
  `GofastrWatch.java` and `WatchCompanionPolicy.java` against the bundled
  Android renderer (`go test ./extension/watch/...` and
  `gofastr-native extension check --pkg ./extension/watch --java`).

**NOT RUN**:
- Android emulator runtime execution
- Physical Wear OS / watch pairing
- Wear Data Layer transport delivery
- TalkBack accessibility checks
