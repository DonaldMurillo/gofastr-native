# Watch companion service extension (`gofastr.watch/v1`)

`extension/watch` is an app-owned, zero-dependency compiled service extension
(`gofastr.watch/v1`, adapter API 2) for bounded watch companion messaging and
monotonic state synchronization.

Applications opt in per app through `nativeui.NewWithExtensions`.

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
| `send-message` | `topic`, optional `payload`, `timeoutMillis` (`1..10000`, default `5000`) | `messageId`, optional `replyPayload` | Sends one message from a live foreground screen action to a reachable companion. Returns `cancelled` if the action loses its screen or foreground authority. |
| `next-message` | none | `hasMessage`, optional `message` (`id`, `topic`, `payload`, `receivedAtMillis`) | Peeks the oldest unacknowledged watch-originated inbound message without removing it. |
| `acknowledge` | `messageId` | `messageId`, `pendingMessages` | Removes `messageId` from the app-private inbox after Go durably processes it. Idempotent when already removed. |

## Bounds and invariants

| Limit | Value | Notes |
| --- | --- | --- |
| `MaxStateEntries` | `32` | Maximum keys in a state snapshot |
| `MaxRequestBytes` | `8192` | Maximum bytes of the full JSON request in `ServiceOperation.Payload` |
| `MaxKeyBytes` | `64` | Non-empty valid UTF-8, no control characters |
| `MaxValueBytes` | `1024` | Valid UTF-8, no NUL bytes |
| `MaxMessageTopicBytes` | `64` | Non-empty valid UTF-8, no control characters |
| `MaxReplyBytes` | `8192` | UTF-8 bytes of `ReplyPayload`, with no NUL bytes |
| `MaxInboxPayloadBytes` | `8192` | UTF-8 bytes of inbound `Message.Payload`, with no NUL bytes |
| `MaxInboxEntries` | `32` | Bounded FIFO app-private inbox; when full, the oldest entry is evicted before storing a newer message |
| `MaxTimeoutMillis` | `10000` | Default `5000` (`DefaultTimeoutMillis`) when `0` is passed to `watch.Service` |
| Opaque message ID | `^wmsg-[0-9a-f]{32}$` | Cryptographically random per-message opaque identifier |

`Request.Validate` and `Service` measure the complete request after JSON
encoding and default timeout insertion. The operation, revision or topic,
timeout, keys, values, payload, punctuation, and JSON escaping all count toward
the 8,192-byte cap. The space available for state entries or an outbound
payload varies with those fields. Replies and inbox messages use the separate
64 KiB `extension.MaxServiceResult` envelope.

## Native iOS adapter (`WatchConnectivity`)

`GofastrWatch.swift` implements `MobileServiceExtensionFactory` using UIKit and
Apple's `WatchConnectivity` framework with zero external dependencies.

- **Pure-Foundation policy and session bridge**: `WatchCompanionPolicy.swift`
  isolates strict wire parsing, UTF-8 byte and token validation, monotonic state
  persistence in app-private storage (`Application Support/gofastr-watch/`,
  excluded from backups and written with
  `.completeFileProtectionUntilFirstUserAuthentication` on iOS, failing closed
  on corrupt or unreadable files), bounded 32-entry FIFO inbox storage with
  deduplication, single-settlement guards, and an injectable
  `WatchSessionClient` / `WatchSessionBridge` seam so policy and delegate
  lifecycle checks execute directly under both macOS Swift and Linux Swift.
- **No-prompt capability discovery**: `capabilities()` checks
  `WCSession.isSupported()` without prompting or accessing `WCSession.default`
  on unsupported hardware (such as iPad), reporting `"unavailable"` cleanly and
  settling operations as `unsupported`. When supported, it lazily activates
  `WCSession.default` and reports `paired`, `companionInstalled`, and
  `reachable` as `false` until `activationState == .activated`.
- **State updates, messaging, and `WCSessionDelegate` lifecycle**:
  `update-state` persists monotonic revisions durably and publishes plist-safe
  application context via `updateApplicationContext(_:)`, reporting
  `delivered: true` only when the watch is reachable and the update succeeds.
  Snapshots persisted before activation, while unpaired/uninstalled, or after a
  transient publish failure flush automatically once
  `activationDidCompleteWith`, `sessionWatchStateDidChange(_:)`, or
  `sessionReachabilityDidChange(_:)` observes a paired and installed watch.
  Failed initial activation clears the activation guard so subsequent calls can
  retry `activate()`. `send-message` requires a live foreground screen action
  and reachable watch, maps `WCError` failures to fixed adapter-owned messages,
  and cancels cleanly on timeout, pause/background, session deactivation, or
  `cancel()`. `sessionDidDeactivate(_:)` re-activates `WCSession.default` for
  watch switches unless the client/bridge has been detached during teardown.
  `didReceiveMessage` (with and without `replyHandler`),
  `didReceiveApplicationContext`, and `didReceiveUserInfo` validate and enqueue
  watch-originated messages into the bounded 32-entry app-private inbox with
  opaque `wmsg-` IDs.
- **Pluggable transport and teardown hooks**: Host apps can call
  `GofastrWatch.activate()`, install a custom `WatchCompanionTransport` via
  `GofastrWatch.installTransport(_:)`, enqueue inbound messages via
  `GofastrWatch.deliverInboundMessage(topic:payload:receivedAtMillis:dedupeKey:)`,
  and unregister observers and session delegates via `GofastrWatch.teardown()`.

## Native Android adapter

`GofastrWatch.java` implements `Extensions.ActionServiceFactory` using only
`ExtensionHost` and standard Android SDK APIs (API 24+, with
`android.companion.CompanionDeviceManager` guarded on API 26+).
It declares no broad Android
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
  Only an app transport can confirm watch pairing, installation, and
  reachability. The default adapter reports all three as false and saves state
  in app-private `SharedPreferences` with `delivered: false`.
  Transport failures return a fixed adapter message selected by status.
- **Foreground authorization**. The renderer binds each send to the screen
  action that requested it. A pause, loss of foreground, or screen change
  revokes that authority and cancels any pending send. A response deferred
  across a pause cannot start a send when the app resumes.

## Verification status

Verified:
- Go contract tests, `extensiontest.Check`, `extensionlint.Static`, bounds,
  exact encoded request boundaries, cross-operation field rejection, opaque ID validation, and
  `nativeui.NewWithExtensions` end-to-end admission through `nativeuitest`.
- Pure-JVM tests compiling and running unmodified `WatchCompanionPolicy.java`
  for discovery, monotonic state persistence and restart reload, stale-revision
  rejection, reachable vs unreachable `send-message`, timeout and
  single-settlement guards, 32-entry FIFO inbox peek/acknowledge/eviction, and
  pause/owner-loss/dispose cancellation, and fixed transport failure messages.
- JVM tests of `GofastrWatch.java` with controlled Android classes check stale
  action rejection, cancellation when the originating screen changes within
  an activity, and pairing status with a non-watch association.
- Real Android SDK `javac --release 11` compilation of unmodified
  `GofastrWatch.java` and `WatchCompanionPolicy.java` against the bundled
  Android renderer (`go test ./extension/watch/...` and
  `gofastr-native extension check --pkg ./extension/watch --java`).

- Executable Swift policy and wire round-trip tests compiling and running
  unmodified `WatchCompanionPolicy.swift` for unsupported hardware
  (`WCSession.isSupported() == false`), activation and retry after transient
  activation failure, honest reachability status, monotonic state persistence,
  backup exclusion, fail-closed corruption/I/O error handling, restart reload,
  slash-heavy 8 KiB `update-state` round-trips, `updateApplicationContext`
  queuing, pre-activation and `sessionWatchStateDidChange` pending-snapshot
  flush, delivery reporting, foreground `send-message` authority, timeout,
  error mapping, `WCSessionDelegate` lifecycle (`activationDidCompleteWith`,
  `sessionDidBecomeInactive`, `sessionDidDeactivate` re-activation and
  post-detach tombstone protection, `sessionWatchStateDidChange`,
  `sessionReachabilityDidChange`, `didReceiveMessage` with and without
  `replyHandler`, `didReceiveApplicationContext`, `didReceiveUserInfo`),
  deduplication, 32-entry FIFO eviction, strict request validation, thread-safe
  single settlement, and Go `AcceptService` validation of Swift-encoded results.
- Real Xcode iOS Simulator SDK compilation of unmodified `GofastrWatch.swift`
  and `WatchCompanionPolicy.swift` with the bundled UIKit renderer and
  `MobileServiceExtensions.install([GofastrWatch.self])`
  (`TestIOSWatchCompileAgainstSDK`).

**NOT RUN**:
- Paired Apple Watch / watchOS Simulator live `WatchConnectivity` delivery
- Physical iPhone and Apple Watch pairing and runtime execution
- Android emulator runtime execution
- Physical Wear OS / watch pairing
- Wear Data Layer transport delivery
- TalkBack and VoiceOver accessibility checks
