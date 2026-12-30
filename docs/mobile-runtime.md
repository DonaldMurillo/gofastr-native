# Local mobile runtime and built-in services

`nativeui.NewRuntime(screens, RuntimeOptions{Drafts: store})` coordinates the
Go-authored mobile screen registry. It does not own a navigation stack, replace
GoFastr's router, or require other presentation modules to use this vocabulary.
The Notes UIKit binding and shared-definition WebView use it; legacy whole-web
hosting remains separate. See [editor policy](editor-behavior.md),
[startup ownership](mobile-lifecycle.md), and [screen setup](shared-mobile-screens.md).

## Application setup

Applications still compose Go screens and actions. Mark repository writes with
`nativeui.Action.Commit: true`; return `Result.Saved` with the canonical route,
field values and draft key after a successful save. This lets a newly created
editor adopt its saved identity without rebuilding its controls or creating a
second entity on its next save. Validation returns `ActionError` with safe
messages and optional field errors. An unclassified write error means an
**unknown outcome**, not permission to retry.

Create `behavior.NewFileDraftStore` in the installation's private directory and
pass it through `RuntimeOptions.Drafts`. For WebView, the optional third
argument to `webview.New(screens, platform, options)` supplies these options.
Nil storage means memory-only editor sessions. The negotiated draft capability
is unavailable in that case; sessionStorage is only a renderer backup.
Notes uses `mobile-drafts/` in each app's existing data directory.

## Leaving a completed form

Return `Navigation{Kind: "replace", Route: "/items/42"}` to open an item
in place of the form that created it. Back then returns to the preceding
screen. A replacement removes the current editor, so pending, unknown or
unsaved changes prevent it even when the renderer has a durable draft.

UIKit and Android advertise two operations on `navigation/v1`. With
`replace`, the host replaces only the top entry. Older command hosts get
a push instead. With `deferred-open`, Go checks the destination route during
the action and loads the screen only when the host sends `open` after
`complete`. This applies to push, sheet and replace. Destination checks
and reads still run during open. An open failure after a successful write
must never repeat that write. Direct `App.Dispatch` still returns the
rendered destination, even when called with a runtime handler's context.

When opening a replacement, send the source screen's instance in
`open.instance`. If both forms use the same draft key, the source can
still checkpoint until the host closes it or starts using the new editor.
Close the unused destination on cancellation. For an action-driven push
or sheet, send the source instance in `open.retaining` only when the
`hello` reply contains `retainingOpen: true`. Older runtimes can echo the
navigation operations while still rejecting an unknown field. The source
must still belong to this connection. A new editor cannot claim an active
draft while retaining the old screen. A failed open never returns
the source as an instance to close. If a confirmed save leaves the source
visible because the destination failed or the app went into the background,
UIKit and Android prevent another submission of the same unchanged input.
That guard distinguishes row parameters, composer edits and new drafts.
The action identity survives a confirmation, file picker or device service.

A `complete` reply with `committed: true` confirms a write by the action or
its continuation, even if the response omitted `Saved`. A later navigation
refusal or local draft storage failure can put an error in that same reply.
Report the error and keep the write receipt through the rest of the submission.
Repeating `complete` recovers the outcome without running the handler again.

Keep the original foreground generation through settlement. Count changes
to secure fields and composer text as edits. Ignore programmatic clearing
of submitted values. A destination read runs independently of later
source checkpoints so typing can reach storage while navigation waits.

## Compiled renderer protocol

`Runtime.CommandJSON(ctx, payload)` is the local gomobile boundary. Its typed
equivalent is `Runtime.Handle(ctx, Command)`. The command protocol version and
older RenderJSON/DispatchJSON envelope both currently equal 1 but are separate
contracts. Native applications export `Command(payload)` alongside the older
binding methods. WebView sends the same commands to `/_mobile/actions` with
`X-GoFastr-Mobile-Protocol: 1`; structured command outcomes use HTTP 200, while
malformed envelopes use HTTP 400. Legacy action requests retain their status
mapping. Authentication, CSRF and local-origin checks still apply.

| Command | Responsibility |
| --- | --- |
| `hello` | Negotiate version and explicit available/fallback/unavailable capabilities; issue a connection ID |
| `open` | Resolve a local route, check required capabilities, issue a screen-instance ID, restore a semantic draft |
| `render-media` | Read the current instance's attachment, image, preview and component snapshots without writing editor or draft state |
| `checkpoint` | Observe a complete local editing buffer and monotonic renderer revision; acknowledge durable storage |
| `action` | Admit a request ID once per retained screen, run its Go action off the UI thread |
| `respond` | Validate a presentation choice/selection, admit its Go continuation once per retained request, and settle with `complete` |
| `complete` | Observe the result against the newest buffer; settle save policy without executing the action again |
| `leave` | Return allow/confirm/block policy; `keep` needs a durable checkpoint; `discard` cannot bypass a pending/unknown save |
| `ack` | Record completed/cancelled/unsupported/denied/failed presentation outcomes against issued effect IDs |
| `close` | Release a detached screen after its action has finished |
| `disconnect` | Release a closing Win32 window's connection and its screens after its commands finish |

The GPU renderer lists its compiled component adapters in `hello.components`.
The runtime advertises their capabilities when the app registered the
corresponding component libraries.

A successful `hello` reply with `recoverableCloseDiscard: true` advertises
`leave` with the `discard-on-close` choice. This clears the stored draft
and retains the restored editor's original baseline for a recovery
`checkpoint` if closing is cancelled. Use `discard` when the reply omits
the flag or sets it to false. The renderer's `secondary-windows/v1`
capability is negotiated independently.

The same route can have distinct instances. Reusing a request ID with different
input is rejected. Stale revisions and foreign connection/instance IDs are
rejected. A newer editor on the same window connection takes ownership of its
semantic draft key. A Win32 window keeps that ownership across connections
until its editor closes. Obsolete checkpoints cannot overwrite a draft.
Full snapshots are used; there is no general tree-diff, streaming patch
protocol, or remote UI loading.

When a `hello` reply advertises `draftNumbers: true`, the renderer can include
a `draftNumbers` map on `action`, `respond`, `file-result`, `service-result`,
and `complete`. Each entry carries the entered text for an editable number
field also present in `values`. Go validates the normalized `values` for
dispatch and uses the entered text for non-committing draft snapshots.
An admitted save still settles against its normalized submission. A repeated
foreground result must include the original entered values. It cannot update
the editor or advance its revision.

## Threading and storage guarantees

Typing, IME, selection, focus and scrolling remain renderer-local. Both adapters
debounce Go checkpoints by 250ms and send full buffers at save/explicit-leave
boundaries, not synchronously per keystroke. UIKit uses up to four background
operations so a save does not block checkpoints; Go serializes commit actions
and never holds the screen mutex while executing application business code.

A successful save establishes a canonical baseline. Newer edits remain dirty,
stay on the same editor and suppress that save's automatic navigation. Non-save
actions may push/present another screen while dirty only after durable draft
storage, with no pending/unknown save; they never clear the draft. Unsafe
forward navigation returns `unsaved_changes` rather than silently succeeding.
Dirty pop/replace still follows the existing leave policy. Unchanged buffers
can normalize to server-confirmed values and leave normally. File drafts use
private modes, atomic synced writes, and token/revision-conditional cleanup.
They are not encrypted, cloud-synced, or committed repository records.

With configured draft storage, failed admission checkpoints return `draft`
without executing the action. Failed completion persistence blocks navigation
and effects; read-only completion retry never reruns the mutation. Discard waits
for conditional cleanup, clean residue does not override fresh repository data,
and canonical draft-key migration stores the new key first. See
[reliability guarantees and fault coverage](design/mobile-reliability.md).

The default runtime retains at most 128 connections/screens and expires idle
sessions after 30 minutes. Each screen bounds its action receipt ledger to 64
records, with one reserved slot for the last file or presentation result,
including cancellation. Reclamation removes the oldest settled plain actions
until 32 receipts remain or every remaining receipt must be kept. Unsettled,
unknown, editor-commit, and foreground-task receipts stay in the ledger. If they
fill it, the screen must reopen before another task can start. Services require
room for their result within the 64 records before admission. JSON commands are
capped at 8 MiB.

The runtime retains the last 1,024 reclaimed request IDs per screen instance.
An action or completion using one of those IDs receives `conflict`. A retained
receipt still supports replay of the cached reply. Once an ID ages out of both
windows, resubmitting it can execute the action again. The windows live in
memory and end when the session closes. A write can also run twice across a
process crash. A recovered pending save remains uncertain. Inspect saved data
before resubmitting it. There is no built-in conflict
resolver or mutation ledger yet. Storage ownership is process/runtime-local,
not cross-process coordination for a shared draft directory.

While a non-editor `view/v1` screen is busy, UIKit and Android buffer up to
128 further view inputs. Each buffered input is a separate action with its
own request ID. Both hosts dispatch the inputs in order after successful
settlement and refresh the view after the queue drains. A double tap can run
the same action twice if the button stays available. If the preceding action
removed it, the runtime refuses the queued tap with "This action is no longer
available." Actions that must run only once need an application-level guard.
A failed action, navigation, screen replacement, or a foreground
task discards the queued inputs. UIKit clears the queue on suspend. Android
discards input from an earlier foreground generation. WebView dispatches
view actions only when the screen is ready.

## Honest adapter limits

Retained live collections use [bounded read-only recovery](design/mobile-reliability.md)
when their watch instance is retired or expired. This does not retry mutations
or silently renegotiate an expired renderer connection.

- UIKit has real navigation, sheets, keyboard controls and share cancellation
  callbacks. Existing controllers/inputs are retained during saves; collection
  refresh still reloads its table rather than using keyed row reconciliation.
- WebView keeps GoFastr navigation/history. App links and app-tagged browser/OS
  Back/Forward wait for Go leave/checkpoint acknowledgement. Untagged history
  fails closed with an in-app navigation fallback. Background events initiate
  immediate checkpoints; hard reload/termination can still outrun that work.
- Older route-navigation WebView sheets are full pages; shared Go presentations
  now use actual overlays. Sharing may use copy fallback; haptics may be
  unavailable. Fallbacks and observed receipts are explicit. Issuing a haptic
  or announcement does not prove a user physically perceived it.
- UIKit sequences checkpoints, fences obsolete replies, and offers bounded
  background batches; see its [lifecycle contract](../render/ios/docs/reliability.md).
- Receipts are best-effort observations, not transactional OS effects. Actual OS
  suspension/termination, full IME/VoiceOver/TalkBack and physical-device
  deep-link/restoration/tab acceptance remain work. Native Android runs the same
  runtime; see [Android](android.md) for what ran on an emulator.

## Verification

`go test ./...` includes binding lifecycle/draft restart, pure editor fault tests,
protocol flags, and real-transport browser flows. The shared-screen E2E delays
a create request, types while it is pending, checks caret/input retention,
adopts the created route, saves again, and verifies only one record exists.
It clears sessionStorage and reloads to verify Go draft recovery independently
of the browser backup. Native compilation/typechecking and actual simulator
interaction are separate evidence, not substitutes for physical-device testing.
