# Implementation notes

## 2026-12-12 - Streaming a short checkpoint response on macOS
- Scope: [UIKit transfers](../resumable-transfers.md#platform-support-and-verification), `TestIOSTransfersSwiftPolicy`.
- Trigger: the intercepted `/checkpoint` response waits for three bytes to be saved before finishing, but Foundation buffered the untyped body until completion.
- Approach: set `Content-Type: application/octet-stream` on that response so the test can block the next manifest write after progress is saved.
- Evidence: on macOS, the untyped response and data callbacks arrived only after `urlProtocolDidFinishLoading`. With the header, the running checkpoint recorded three bytes before completion.
- Next time: check the response type before increasing a timeout for a held `URLProtocol` response.

## 2026-12-12 - WKWebView provisional navigation
- Scope: [iOS WebView bridge](../webview-hosting.md#ios-simulator-verification).
- Trigger: the previous page can still send messages after provisional start, even when the URL already matches the destination.
- Approach: revoke early, suspend both handlers and reopen with a fresh generation only for the matching navigation's commit or failure.
- Evidence: holding `/hold` in `TestWKWebViewServicesMounted` exposed both `delayed-form` and `info` reaching the fixture before the fix. Neither reached it with the gate in place.
- Next time: send messages while the response is held, check a page-global marker after commit and verify the surviving page after cancellation.

## 2026-12-12 - Speech provider selection
- Scope: [speech policy](../speech.md#processing-policy), native Android and UIKit.
- Trigger: legacy speech adapters can ignore a new request field; a supported locale may still need a download.
- Approach: negotiate `speech-policy/v1` before dispatching required-local work. Select a provider before sharing input and never replay a started utterance.
- Evidence: `TestSpeechPolicyUIKit` returned `hi-IN-translit` on Mac Catalyst. Provider inventories need bounded tag syntax independent of the stricter request registry. `TestSpeechProviderPolicy` distinguishes installed, downloadable and network voices.
- Next time: exercise both unavailable assets and late callbacks, and verify the selected route rather than treating a successful utterance as proof of locality.

## 2026-12-12 - Releasing both modules together
- Scope: [release checks](../../RELEASING.md#cutting-a-release) and `render/tui`.
- Trigger: the root module now imports the separate terminal library.
- Approach: keep the published `tui` requirement in both the root and Chord Harp modules until the new tag resolves.
- Evidence: `go.mod` resolves `tui` from a published version with `GOWORK=off`; only Chord Harp replaces it with the local tree.
- Next time: check the committed candidate with `GOWORK=off go run ./internal/release check vX.Y.Z` before publishing either tag.

## 2026-12-12 - Foreground admission and privacy lock
- Scope: [runtime receipts](../mobile-runtime.md), [Android dialogs](../android.md) and [UIKit files](../../render/ios/docs/files.md).
- Trigger: reauthorization releases the session lock. A privacy lock can revoke an active editor before the authorization result is known.
- Approach: check revocation before handling either result, retire dialogs by frame identity, and carry the dispatch generation through recovery reads. Budget a result before issuing a task, not when the result arrives.
- Evidence: `TestLockDuringProtectedServiceAdmission`, `TestAndroidPrivacyLockDismissesOwnedPresentation`, `TestUIKitSuspensionBeforeStreamActionReply` and `TestForegroundSettlementAtActionLimit` exercise these boundaries.
- Next time: hold the initial reply across suspension and test both cancellation and replay at ledger capacity.

## 2026-12-11 - AppKit Gallery table readiness
- Scope: `checkTableRendererWiring` in `render/macos/views_collections_test.go`.
- Trigger: the backend logs `open` before AppKit mounts the list. Selecting a row at that point can fail before the detail screen opens.
- Approach: wait for the visible table to contain its row and for the renderer to be idle. Select the row in that same table.
- Evidence: `TestRendererCompilesAndDecides` passed with `GOWORK=off go test -count=1 ./render/macos/...` on Apple silicon.
- Next time: wait for the control being exercised, not just the request log.

## 2026-12-12 - UIKit navigation during requests
- Scope: [mounted navigation checks](../../render/ios/docs/presentation.md#validation).
- Trigger: a clean Save briefly installed Leave and rewrote Back visibility even though the final navigation item looked correct.
- Approach: lock the top bar and pop gestures independently of Back visibility. Reuse menus, unchanged rows and sort buttons instead of rebuilding them for a busy transition.
- Reuse: derive selection and reorder actions from row data and negotiated capabilities. Guard activation separately. Track the loading footer by read revision, independently of row equality.
- Drag handles: UIKit omits native grips on cells configured while moves are blocked. Track that reuse and reload after unlocking, not on every title change. A true `canMoveRowAt` after settlement does not prove the grip is mounted.
- Evidence: `TestNavigationAndSheetsUIKitMounted` observes item writes and checks control identity, Dynamic Type during Save, row reuse during refresh and stale cancellation in compact and standard layouts.
- Next time: enter Reorder before refreshing, scroll 0 → 70 → 0 with layout at each stop, and count the first cell's native grip after both fast and delayed replies.

## 2026-12-11 - UIKit reorder toolbar identity
- Scope: [UIKit list controls](../../render/ios/docs/components.md).
- Trigger: caching only declared actions and selection mode left the Reorder button unchanged in edit mode.
- Approach: include reorder availability and mode in the toolbar cache key. Preserve unchanged buttons during progress refreshes.
- Evidence: `TestUIKitReorderKeepsBackOnPushedList` checks Reorder, Done and Reorder again with the system Back button present.
- Next time: include each renderer-provided button in the cache key, not just declared actions.
- Status: active.

## 2026-12-11 - UIKit negotiation and protected exports
- Scope: [UIKit route preflight](../../render/ios/docs/components.md) and [streamed exports](../../render/ios/docs/files.md).
- Trigger: older runtimes can reject several capabilities in sequence. A protected editor can also lock while an export is being published.
- Approach: retry from the last offer, preserving unrelated operations. Check both the pending and freshly rendered route against the accepted contract. Keep normalized values and raw numeric drafts out of revoked export receipts.
- Evidence: `TestFileStreamsSwiftContracts` checks mixed capability rejection, `TestSectionedListAndReorderSwiftContracts` checks strict and optional fallback on cold links, and `TestRevokedExportRejectsNumericDrafts` checks that a rejected draft does not consume the receipt.
- Next time: exercise selective rejection and the old command format separately; only the latter drops the operations map.
- Status: active.

## 2026-12-11 - UIKit numeric drafts and progress recovery
- Scope: UIKit form settlement and live progress.
- Trigger: localized numeric submissions share a wire command with draft snapshots, and a failed progress reopen leaves the old live version in place.
- Approach: send entered number text separately from normalized submission values. Pause progress watches when a reopen fails and keep the last rendered values.
- Replay rule: compare entered number text in foreground result identities before updating the editor revision or snapshot.
- Evidence: `TestUIKitForegroundReplayPreservesRawNumericDraft` covers all three result commands. `TestUIKitFormAndProgressRuntime` checks file-backed draft restoration after a service replay and watch recovery with a full session table.
- Next time: settle a replay without resending form values so completion exposes any draft changes. Test immediate change notifications against a runtime that repeatedly rejects opens.
- Status: active.

## 2026-12-11 - UIKit form settlement and route preflight
- Scope: UIKit secure fields, progress, and local URLs.
- Trigger: Swift string equality can hide byte-distinct edits, and a runtime can accept a commit with an unknown outcome or downgrade capabilities during `hello`.
- Approach: compare secure values by UTF-8 bytes and clear only the submitted revision when a reply confirms admission and reports success or an unknown outcome. Use the accepted capability contract for route preflight and keep progress determinate.
- Evidence: `TestFormAndProgressControlsSwiftContracts` uses real Go replies for settlement and route admission. `TestUIKitSecureSettlementAndNegotiatedPreflight` exercises the UIKit controller and host on Mac Catalyst.
- Next time: test both `action` and `complete` replies and compare URL preflight with runtime `open`. Invoke the registered UIKit editing target directly when testing without `UIApplicationMain`.
## 2026-12-11 - UIKit PDF preview ownership
- Scope: UIKit PDF attachment controls, foreground reads, and route admission.
- Trigger: a draw can outlive its preview, legacy runtimes can check the editor revision before rejecting `render-media`, and Go can change capability support during `hello`.
- Approach: keep the viewer and worker on the window. Refresh on the screen instance with the current buffer revision and compare PDF snapshots before resuming. Use a route render on an explicit unknown-command reply and read link capabilities from the returned contract.
- Evidence: [mounted UIKit PDF checks](../../render/ios/docs/files.md#pdf-previews-and-system-printing) cover ownership, retained snapshots, a legacy attachment refresh after checkpoints, and a Go contract with drafts disabled.
- Next time: checkpoint edited text before exercising legacy media fallback in a mounted controller.
- Status: active.
## 2026-12-11 - UIKit streamed file ownership
Backgrounding or screen removal can race a queued result or its read-only
completion. Preserve submitted tickets across suspension and retire a removed
owner after command settlement. A revoked queued success settles as cancellation.
Deliver picker callbacks before admitting the Go result, then verify another
screen can acquire the foreground slot. Count source reads before the export
folder picker returns. See [UIKit file verification](../../render/ios/docs/files.md#verification-and-next-time).

## 2026-12-11 - Android service and UI fixtures
- Scope: Android renderer lifecycle and hello negotiation.
- Trigger: JVM fixtures compile selected activity and service methods. A new collaborator can break a fixture even when the full activity compiles against the SDK.
- Approach: keep the shared hello fixture peers in sync with the activity and model `Extensions.discover` as one snapshot of capabilities and operations.
- Evidence: `TestAndroidNFCHelloOperationAdvertisement`, `TestAndroidMultiImportBehavior` and `TestAndroidGeofencesHelloEligibilityAndLifecycleWiring` pass with the combined service and UI wiring.
- Next time: run the focused JVM fixtures alongside `TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`.

## 2026-12-11 - Shared control and print inspection profiles
- Scope: `cmd/gofastr-native` synthetic renderer profiles.
- Trigger: shared controls and PDF printing have different renderer sets. `TestInspect` alone misses `TestPrintInspectProfiles`.
- Approach: compare `inspectSupportsSharedControls` with the capabilities in `inspectProfiles`, then check the `pdf` operation separately.
- Evidence: the Gallery inspection and print profile tests accept both native Android and AppKit; WebView opens the shared controls without advertising PDF printing.
- Next time: run `GOWORK=off go test -count=1 ./cmd/gofastr-native -run 'TestInspect|TestPrintInspectProfiles'` after combining renderer changes.

## 2026-12-11 - AppKit window ownership and shutdown
- Scope: AppKit menus, draft capture and transfer tickets.
- Trigger: windows share a backend and application menu but have independent command queues and form controls.
- Approach: route menu ownership on main-window changes. Keep secure input outside draft values. Drain all window queues and release unclaimed admissions without cancelling a copy that never started.
- Evidence: `TestRendererCompilesAndDecides` checks background menu refresh and secure status-item Close; `TestFileDropRoundTripWithRuntime` distinguishes stop during admission from stop during copy.
- Next time: check both legacy hello rejection orders and block the main thread during worker shutdown. Wait for the sheet to detach on the main queue after worker stop returns, and for populated rows rather than an open request before selecting a row.

## 2026-12-11 - AppKit menu key equivalents
- Scope: AppKit application menus and pane focus.
- Trigger: after the window declines a chord, AppKit can try the same chord against the installed main menu.
- Approach: override key-equivalent dispatch in managed submenus and reuse the window's shortcut handler. Keep the menu item target for explicit selection.
- Evidence: `GOWORK=off go test -run 'TestRendererCompilesAndDecides/app-menu' ./render/macos` exercises application dispatch, main-menu fallback and explicit selection.
- Next time: send a chord displayed in the installed menu through `NSApp.sendEvent` with another pane focused.
- Status: active.

## 2026-12-11 - AppKit file operation negotiation
- Scope: AppKit file streams and the Go renderer contract.
- Trigger: a custom host can use the stream bridge without a batch finalizer.
- Approach: advertise `multi-import` only when the bridge has a batch finalizer.
- Evidence: `GOWORK=off go test ./render/macos -run TestRendererCompilesAndDecides` checks the legacy and batch-capable Swift hellos and negotiates the legacy hello in Go.
- Next time: test optional host callbacks through the emitted hello.
- Status: active.

## 2026-12-11 - AppKit PDF request lifetime

PDFKit can hold the renderer's worker past the preview deadline. Keep waiting
bytes in one replaceable slot and release the matching slot on cancellation.
In `GOWORK=off go test ./render/macos`, gate the running render and check
that the waiting payload's deallocator fires before opening the gate.

## 2026-12-11 - AppKit print callback outcomes
- Scope: AppKit PDF printing and service settlement.
- Trigger: AppKit returns `success == false` for both cancellation and print submission errors.
- Approach: use the operation's cancelled job disposition to confirm cancellation and keep owner-loss settlement independent.
- Evidence: programmatic dismissal of an AppKit print sheet returned `NSPrintCancelJob` on macOS 27.2.1. `GOWORK=off go test ./render/macos` drives both outcomes through the bridge and checks the Go commands.
- Next time: drive the production `didRun` callback when testing outcome classification.
- Status: active.

## 2026-12-11 - macOS GPU clipboard types and window close
- Scope: macOS GPU clipboard and URL services.
- Trigger: the pasteboard can synthesize UTF-8 from RTF, and returning from the window loop bypasses the normal close request. The legacy `NSPasteboard.types` assertion also failed intermittently after a clear, with follow-up checks showing zero items.
- Approach: use Pasteboard Manager flavor flags to require original plain text. Bind workers to the window context in `screens.runWindow`; cancel the active operation separately before resuming the draft check.
- Evidence: the private pasteboard test covers RTF-only and EPS-only reads, plain-text writes with both headers, and an AppKit clear followed by an item count of zero and a failed read. The GPU view close test blocks a URL runner and checks cancellation and draft retention.
- Next time: verify clears against the pasteboard item count and the subsequent read. Exercise the view's close handler while the service is still running.
- Status: active.

## 2026-12-11 - AppKit secure form input
- Scope: AppKit password fields, action payloads, and form removal.
- Trigger: A plaintext editor can expose the value, Swift string equality can skip byte-distinct edits, and Back can reuse the session behind a blank field.
- Approach: Keep one native secure editor, compare UTF-8 bytes, and clear the mounted form's secure buffer on removal.
- Evidence: `GOWORK=off go test ./render/macos/...` checks the focused field editor, exact action bytes, and a push and Back with a newer secure edit in flight.
- Next time: Check the active editor's accessibility value and Copy and Cut validation, then inspect the next action after a form remount.
- Status: active.

## 2026-12-11 - AppKit selection and detail navigation
- Scope: AppKit collection grids and ordinary detail and sheet lists.
- Trigger: Back can revisit a destination after the content grid changes query. Ordinary detail and sheet tables display one highlighted row even when Go supplies several selected IDs.
- Approach: keep grid selection with the grid session. Apply detail-route synchronization only to table rows and preserve Go's selection values for ordinary detail and sheet actions.
- Evidence: `GOWORK=off go test ./render/macos -run TestRendererCompilesAndDecides` checks the outgoing selection after Back and on the first detail and sheet actions.
- Next time: use overlapping row IDs across queries and assert the submitted action payload alongside the visible selection.

## 2026-12-11 - AppKit list refresh and move menus

- **Scope** — Mounted list selection and context-menu moves.
- **Trigger** — Refresh can leave a detail open for another row or change a move item's neighbor.
- **Approach** — Keep the pane's reconciled selection. At dispatch, match the move item's displayed instance and full payload against the mounted list.
- **Evidence** — `GOWORK=off go test ./render/macos -run TestRendererCompilesAndDecides` covers both cases. See [AppKit verification](status.md#macos-native-renderer-appkit).
- **Next time** — Refresh through the mounted renderer with a different detail open, and activate the original menu item after refreshing.
- **Status** — Active.

## 2026-12-11 - AppKit status-menu edits and shutdown
- Scope: AppKit status-menu actions, Close and renderer stop.
- Trigger: an unset toggle displays off, and a host can wait on shutdown from the main thread.
- Approach: reconcile pending editable text against the last displayed or reported text. Let each switch, menu and picker report its own edits. Invalidate menu dispatch before queueing AppKit cleanup from a worker.
- Evidence: `GOWORK=off go test ./render/macos -run 'TestRendererCompilesAndDecides/status'` checks action and leave payloads, clean Close, and worker shutdown with pending main-thread cleanup.
- Next time: test both enabled and disabled empty controls at the wire boundary and hold the main thread during worker shutdown.
- Status: active.

## 2026-12-11 - AppKit file-drop admission and stop
- Scope: AppKit drop callbacks and stream tickets.
- Trigger: file providers can stall metadata lookups, and a transfer ticket can arrive after the renderer starts stopping.
- Approach: require both negotiated operations, keep hover on pasteboard shape, validate on the worker, and track tickets on receipt before dispatching the reply to AppKit.
- Evidence: `GOWORK=off go test ./render/macos/...` checks an omitted contract, a stalled lookup, application-modal admission, and ticket release before backend shutdown. See [AppKit verification](status.md#macos-native-renderer-appkit).
- Next time: block the backend reply and the copy worker independently. Assert a single release per issued ticket and check that no result command reaches the stopped backend.

## 2026-12-11 - AppKit discard with older runtimes
- Scope: AppKit close and quit protocol compatibility.
- Trigger: a dirty primary window stays open when an older runtime treats `discard-on-close` as a plain leave check.
- Approach: use the runtime's explicit `recoverableCloseDiscard` hello reply flag to choose between `discard-on-close` and `discard`.
- Evidence: `TestRendererCompilesAndDecides` checks primary close and quit with both legacy hello variants.
- Next time: test older runtimes that accept the renderer capabilities as well as runtimes that require a downgrade.
- Status: active.

## 2026-12-11 - AppKit draft recovery after a quit error
- Scope: AppKit multi-window close and local drafts.
- Trigger: an earlier discard succeeds and a later draft clear fails during quit.
- Approach: re-checkpoint all attempted discards before replying to AppKit. A clear can unlink the draft before directory sync reports an error.
- Evidence: `TestAppKitSecondaryWindowsWithNativeUIRuntime` injects a second-clear error after unlink and checks both dirty editors, both stored drafts, the cancelled quit, and a successful retry.
- Next time: inject the failure through the draft store so the fixture exercises the runtime's real discard and checkpoint paths.
- Status: active.

## 2026-12-10 - AppKit clipboard and URL settlement
- Scope: AppKit typed clipboard and external links.
- Trigger: an action reply can precede admission, and a service result acknowledgement can be lost after its OS call.
- Approach: use the opaque ID from `complete`, keep the originating row or selection and current editor values, and recover with the service-result request ID. Preserve focus by keeping outcome-only continuations on the mounted pane.
- Evidence: `GOWORK=off go test ./render/macos/...` checks a named pasteboard, controlled link handoff, a dismissed owner and a lost acknowledgement. See [AppKit verification](status.md#macos-native-renderer-appkit).
- Next time: use a named pasteboard and a controlled URL handler for tests. Verify the pasteboard bytes directly because AppKit's string accessor removes an initial UTF-8 BOM.
- Status: active.

## 2026-12-10 - AppKit streamed file ownership
- Scope: AppKit file panels, cancellation and settlement.
- Trigger: the picker returns before the worker closes its files, and the owning app sheet can end during the copy.
- Approach: retain the file reservation through the copy, cancel via the opaque transfer ID, and settle before retiring a dismissed sheet's Go instance. Stage exports beside the destination so the final rename is atomic.
- Evidence: `GOWORK=off go test ./render/macos/...` checks the owner, partial-export cleanup and an import/export round-trip. See [AppKit verification](status.md#macos-native-renderer-appkit).
- Next time: compile the generated host with the binary bridge and use Gallery's SHA-256 report to check the Go handoff.
- Status: active.

## 2026-12-10 - AppKit media preview ownership
- Scope: AppKit attachments, sheets, and editor focus.
- Trigger: a component attachment opens while its source editor owns a draft and may itself be in an app sheet.
- Approach: attach the preview to the source window, keep its pane mounted, and update its media through `render-media` on the existing instance.
- Evidence: `GOWORK=off go test ./render/macos` checks native button activation, a nested preview, stale opens, and focus and draft retention.
- Next time: recover the field editor's owning control before restoring its text selection and test native accessibility press separately from a click.
- Status: active.

## 2026-12-09 - AppKit bounded file panels
- Scope: AppKit, file providers and editor drafts.
- Trigger: the chooser can return before file I/O and settlement finish. A provider's coordination can also block on a non-regular item.
- Approach: check the selected file before coordinating, bound the read of the opened object, and keep the originating screen busy through result completion.
- Evidence: `GOWORK=off go test ./render/macos` exercises the panel configuration, callbacks, bounded transfers and command wiring.
- Next time: check window and sheet ownership and distinguish accessibility API driving from VoiceOver coverage.
- Status: active.

## 2026-12-09 - UIKit push inbox observation
- Scope: UIKit push callbacks and app-private storage.
- Trigger: a default tap can arrive through scene connection and the notification-center delegate, including after an earlier foreground delivery.
- Approach: share the callback projection, deduplicate by a digest of system request identity and delivery date, and serialize reads and atomic writes off the main thread.
- Evidence: `TestPushInboxSwiftCallbacks` runs the projection, routing queue, persistent inbox and Go result validation.
- Next time: run the [APNs verification checks](../../render/ios/docs/services.md#verification) and record simulator and provisioned-device delivery separately.
- Status: active.

## 2026-12-09 - UIKit one-shot AR placement
- Scope: UIKit services and ARKit.
- Trigger: the permission alert can make the scene inactive, and ARKit can deliver callbacks after camera teardown.
- Approach: wait for an active scene after authorization, match the current session and anchor, and pause and detach before reporting.
- Evidence: `TestARServiceSwiftContract` exercises delayed authorization, stale callbacks and cleanup order. `TestIOSARCompilesAgainstDeviceSDKAndGoBindings` links the example without a device run.
- Next time: run the [AR verification commands](../ios-ar.md#verification) and record camera reuse after cancellation and interruption on hardware.
- Status: active.

## 2026-12-09 - UIKit capture permission and writer lifetime
- Scope: UIKit, capture, compiled extensions.
- Trigger: camera, audio and location permission alerts can deactivate the scene before delivering their callbacks.
- Approach: retain the authorizing component across inactivity, stop on background or removal, and finalize the last Go segment without opening another sidecar.
- Evidence: the executable Swift contract covers stale authorization and repeat settlement. The iOS device SDK build links the generated capture bindings without running the app.
- Next time: run `GOWORK=off go test ./extension/capture ./cmd/gofastr-native -run IOSCapture` and verify prompts, interruption and playback on a physical iPhone.
- Status: active.

## 2026-12-09 - Calendar editor and selected-image scanner outcomes
- Scope: UIKit services and typed device contracts.
- Trigger: system editor dismissal and picker cancellation use different provider signals.
- Approach: preserve the EventKitUI delegate action, leave uncertain editor closes explicit, and read bounded Photos provider file bytes inside the callback before decoding off the main thread.
- Evidence: `GOWORK=off go test ./render/ios -run 'Test(Calendar|Scanner)SwiftContract'` covers outcome mapping, mode discovery, cancellation and Vision decoding on macOS.
- Next time: exercise the Go service continuation alongside the provider-independent Swift cases. See [UIKit services](../../render/ios/docs/services.md).
- Status: active.

## 2026-12-09 - Fresh native starter uses its pinned CLI
- Scope: scaffolding, build, mobile.
- Trigger: validating a generated app independently of existing example setup.
- Approach: generate outside the repository, keep the checkout replacement, use `go tool gofastr-native` with `GOWORK=off`, and pass `--renderer native` explicitly.
- Evidence: iOS 26.5 simulator and Android 15 emulator both built, installed, launched and retained a saved item after process restart. See [fresh starter acceptance](../developer-workflow.md#fresh-native-starter-acceptance).
- Next time: verify saved data after a process restart and uninstall only the disposable verification app after recording the result.
- Status: active.

## 2026-12-09 - Capture startup is not encoded-media readiness
- Scope: WebView, capture, e2e.
- Trigger: `TestCaptureWebViewRecords` intermittently stopped a session with zero frames and no saved segment after the recording status and location fix appeared.
- Approach: wait for a nonzero frame count on the live screen before stopping; keep the screen/preview identity and saved-track decoding assertions.
- Evidence: the unchanged test failed once in 12 runs with a stopped session, zero frames and no bridge errors; the corrected test passed 30 runs with both saved tracks decoded by `ffprobe`. See [capture checks](../capture.md).
- Next time: synchronize recording acceptance with encoded-media output, not the start acknowledgement, location or a fixed delay.
- Status: active.

## 2026-12-09 - Speech authorization and foreground lifecycle
- Scope: UIKit services.
- Trigger: iOS permission prompts can temporarily deactivate the scene before delivering an authorization callback.
- Approach: continue authorization only when the scene becomes active. Cancel on backgrounding even during a prompt, and release audio before dismissing and settling the service.
- Evidence: `GOWORK=off go test ./render/ios -run TestDeviceSnapshotsAndSpeechSwiftContract` exercises a permission callback received while inactive and late callbacks after cancellation.
- Next time: test the prompt, active capture, and background transitions independently. See [UIKit services](../../render/ios/docs/services.md).
- Status: active.

## 2026-12-02 - Extensions an outside module can ship
- Scope: extension, nativeui, render/android, render/ios, render/webview, CLI, docs.
- Trigger: an evaluation from a separate module found that a device service needed a fork, Java adapters reached renderer internals, nothing versioned the adapter contract, `extension check` passed broken JavaScript, Java and Swift, and the WebView adapter could only be previewed with `internal/browsersim`.
- Approach: adapter API 2, declared by the manifest's `"api"` and rejected out of range by registration, `extension check` and `build`; a `service` kind with a bounded JSON request and result through `ServiceRequest.Extension`; a public `ExtensionHost` Java interface and qualified factory classes; `replaces` for intentional core capabilities; `extensionlint`, `extensiontest` and `nativeuitest`; public `browsersim` and `webhost`; `init` emits `cmd/preview`; scaffolds for all three kinds with names derived from the identity.
- Evidence: Go, Node and `javac` regressions listed in [extension tooling](../extension-tooling.md); an outside module scaffolded all three kinds, passed `extension check --java` and built a native Android APK; the WebView adapters rendered in headless Chromium. Swift (UIKit service dispatch, generated service adapter) was NOT RUN: no macOS here. No device or emulator run.
- Next time: change `extension.APIVersion` with any breaking change to `ExtensionHost`, the factory interfaces, the Swift protocols or the WebView registration, and keep `MinAPIVersion` honest.
- Status: active.

## 2026-11-05 - Compiled rendering and acquisition extensions
- Scope: extension, render/ios, render/webview, CLI.
- Trigger: imported packages can contain acquisition and rendering adapters.
- Approach: discover statically, split the generated registries, keep `webassets.Register` at package init plus explicit per-app selection.
- Evidence: `go test ./...` and `go vet ./...` passed, including executable Swift lifecycle regressions, core-only and media-enabled UIKit checks, and Chromium photo/file/device-service acceptance; race checks passed for extension, nativeui, media, Notes and the WebView renderer. A UIKit product build launched on an iPhone 17 Pro simulator with both catalogs. Interactive native workflows were NOT RUN (the UI automation tool could not attach); physical-iPhone readiness was BLOCKED (no device or signed build).
- Next time: inspect the current renderer protocol before changing scaffolds; never infer hardware availability or app registration from static discovery.
- Status: superseded by the 2026-12-02 note for the adapter contract.

## 2026-11-08 - Minimal CI on Linux
- Scope: build, tooling.
- Trigger: the no-CI policy was lifted for v0.0.1; the module checks should run on every PR, not only before a release.
- Approach: one GitHub Actions workflow, a job per module on `ubuntu-latest` with `GOWORK=off`: `go mod tidy -diff`, gofmt, vet, `go test ./...` (repocheck and the Chromium simulator tests included), and the WebView Node tests in the root job.
- Evidence: all three modules vet for linux/amd64; the first PR run is the first Linux test run.
- Next time: keep CI to checks that need no simulator, emulator, Xcode or Android SDK; those stay local and keep their NOT RUN gates.
- Status: active.

## 2026-11-07 - Service-only lifecycle without transport
- Scope: mobilehost, native, lifecycle.
- Trigger: gofastr v0.96.0 adds `App.Run`, `ServicesHost` and `ServicesReady`; the old listener-free Gate B status is superseded.
- Approach: run services on `context.Background()` and let the first Host.Stop own Shutdown's deadline; do not cancel the bridge context as Run's lifetime or register OnReady.
- Evidence: `mobilehost/host_test.go` covers no transport, stop during boot, concurrent Start/Stop, rollback once and waiting past Run completion; HTTP drain/ownership assertions use WebView hosts.
- Details: [lifecycle contract and regression checks](../mobile-lifecycle.md). Run can return nil before a pending Shutdown finishes; pre-boot refusal still needs composition cleanup.
- Next time: read the pinned `framework/host.go` with `GOWORK=off`; preserve the Stop owner and use recorder-based handlers for unused-route checks, not service-only Do/Open.
- Status: active.

## 2026-11-07 - macOS aliases and extension entry points
- Scope: release safety, scaffolding, UIKit share inbox, build.
- Trigger: `248d14e` introduced host-independent Windows test paths and partial symlink resolution; `66f1ec7` introduced URL-based inbox deduplication and a Share executable without an entry point.
- Approach: use host-native scaffold fixtures; check lexical and resolved containment through missing suffixes, failing closed on resolution errors; deduplicate inbox items by filename; link Share with `_NSExtensionMain` while preserving Widget `@main`.
- Evidence: exact five regression tests pass with `GOWORK=off`; added missing-path/alias/outward/dangling-link checks and executable Swift checks through a symlinked parent. Compiler logs and Swift assertion call-site lines now survive failures.
- Details: [release containment](../release.md), [incoming shares](../share-in.md). macOS Foundation directory listings canonicalize `/var`/`/tmp` aliases; URL equality is not item identity.
- Next time: run the executable macOS checks and full `GOWORK=off go test -count=1 ./...`; resolve both paths consistently before trusting release containment, and keep Windows backslash fixtures on Windows.
- Status: active.

## 2026-11-06 - Keep validation local, without CI
- Scope: build, tooling, terminal.
- Trigger: repository policy excludes CI; the desktop Notes command also cannot link as a CGO-disabled iOS executable.
- Approach: keep no CI workflows; run Go tests/vet, Node tests and mobile-library cross-builds locally.
- Evidence: README documents local commands; `go list -f '{{if ne .Name "main"}}{{.ImportPath}}{{end}}' ./mobilehost/... ./examples/...` selects portable library packages.
- Next time: validate the public pin locally, leave executable checks to gomobile, and keep generated app bundles outside Git.
- Status: superseded on 2026-11-08 by minimal CI; the local checks still apply to simulators and devices.

## 2026-11-05 - Rendering extensions use keyed snapshots, not another command loop
- Scope: extensions, nativeui, Notes, UIKit, WebView.
- Trigger: file acquisition proved package ownership but did not let libraries render screen content.
- Approach: `Screen.Components` carries bounded library payloads and an opaque destination map; per-app validation checks identity, routes and mandatory renderer support. Notes uses `extension/media` instead of legacy media slots.
- Evidence: `go test ./extension/... ./nativeui ./extensions/media ./examples/notes/...` covers strict policy, component-only screens, missing adapters and actual Notes attachment wire/persistence.
- Next time: reconcile by component ID, retain dirty form/IME state, and route only declared event keys through existing guards. Keep derived attachment metadata round-trippable and reject forged `icon`/`detail` fields.
- Details: [rendering extensions](../rendering-extensions.md); physical-device acceptance remains a separate gate.
- Status: active.

## 2026-11-05 - Keep native build, launch and interaction evidence separate
- Scope: UIKit, simulator, acceptance.
- Trigger: the fresh compiled-component app built and launched, but the UI automation tool could not attach to the simulator.
- Approach: install over `dev.gofastr.designqa` without wiping data; use a simulator capture to verify startup and record interactive workflows as NOT RUN.
- Evidence: full Go tests/vet, 143 Node tests, targeted race/public-pin suites, optimized gomobile/UIKit build and `simctl launch` pass; device doctor correctly fails unavailable hardware.
- Next time: retry native workflow acceptance only with a working UI control surface; never promote compilation, a launch screenshot or cached device records to provider/VoiceOver/IME acceptance.
- Details: [rendering verification](../rendering-extensions.md#verification-and-honest-limits); [physical gate](../ios-device-acceptance.md).
- Status: active.

## 2026-11-05 - Decoded image dimensions do not prove painted previews
- Scope: WebView, rendering extensions, visual acceptance.
- Trigger: the photo-detail screenshot was blank even though Chromium reported the expected `naturalWidth`.
- Approach: await `img.decode()` and animation frames, then sample the fixture's actual screenshot pixels and require usable dimensions.
- Evidence: `SIM_SHOTS=/tmp/gfn-component-shots go test ./internal/simtest -run TestNotesVisualHierarchyWebView -count=1` passes both styles and schemes, including painted photo details.
- Next time: inspect saved screenshots and preserve detail-gallery containment; do not substitute DOM presence or image metadata for visible content.
- Status: active.

## 2026-11-05 - Compiled adapters register before host manifests seal
- Scope: extensions, packaging, webview, UIKit.
- Trigger: registering extension JS in `webview.New` panicked when a legacy host had already sealed GoFastr's registry.
- Approach: library package init uses `extension/webassets.Register`; per-app `NewWithExtensions` still controls authorization/loading. CLI discovers manifests only in compiled iOS dependencies and copies Swift unchanged.
- Evidence: the legacy-builder coexistence suite catches the sealed-manifest case; Notes photo E2E covers both WebView styles, and CLI/UIKit tests cover core-only and extension-enabled sources.
- Next time: separate static asset publication from runtime registration; preserve opaque `file-result -> complete`, current authorization, cancellation and unknown-write locks instead of adding another task lifecycle.
- Details: [compiled extension authoring and limits](../compiled-extensions.md). Native Android and physical camera/provider/VoiceOver/IME acceptance remain deferred.
- Status: active.

## 2026-11-05 - Swipe snap-back must not animate open action targets
- Scope: webview, gestures, acceptance.
- Trigger: bounded real-pointer traces showed a summary hit on pointerdown and its row link on pointerup; stage 11 then began offscreen and left the menu open.
- Approach: end snap-back when the row disclosure opens; keep the animation for closed menus and capture at most 80 interaction events on E2E failure.
- Evidence: stationary-target regression failed in both styles before the CSS fix; `go test ./internal/simtest -run '^TestMobileComponentsWebView$' -count=30 -timeout=8m` then passed.
- Next time: inspect down/up targets and computed geometry before blaming browser timing or changing event delivery.
- Status: active; this proves the stage 11 cause, not the cause of every earlier stage 8 timeout.

## 2026-11-05 - Rename branding without renaming compatibility contracts
- Scope: repository, module, cli, compatibility.
- Approach: use `github.com/DonaldMurillo/gofastr-native`, `cmd/gofastr-native`, and matching docs; retain mobile package names, bridge hello/path, simulator debug variables, app IDs, and data locations.
- Evidence: [rename migration](project-rename.md), CLI help/dry-run checks, 127 Node tests, fresh complete workspace/public-pin Go suites and vet, and a full UIKit simulator build/install preserving its notes. Earlier stage 8 timeouts did not recur after the separately proven stage 11 menu fix.
- Next time: treat repository/module/CLI names separately from wire/storage identity; check both workspace and public-pin builds after import changes. A repository rename does not publish uncommitted source.
- Status: active; native Android stays deferred and WebView stays supported.

## 2026-11-05 - History departure needs the router's pre-navigation seam
- Scope: webview, reliability, navigation.
- Trigger: browser Back bypassed durable Keep, and capture-phase `popstate` interception did not stop the actual router despite passing DOM mocks.
- Approach: compose `_interceptPopstate`, repair the tagged source entry, await Go leave/Keep, then replay with revision-bound permission. Reuse history lineage after reload; untagged history fails closed.
- Evidence: `internal/simtest/services_reliability_test.go` holds real acknowledgement, cancels/retries, types during Keep, and recovers Forward without sessionStorage. Wait for dialog removal, not just `open=false`, before another traversal.
- Acceptance waits: synchronize with committed screen route and instance, not URL alone or outgoing fields. Preserve query strings when checking a return from About; its destination may still be a filtered Notes list.
- Next time: prove interception against the real bridge/router before trusting mocked event ordering; never build another navigator or replay a write to repair history.
- Status: active; termination, foreign-history and actual OS/IME limits are in [mobile reliability](mobile-reliability.md).

## 2026-11-05 - Durable acknowledgement and lifecycle fencing
- Scope: nativeui, ios, drafts, lifecycle.
- Trigger: failed checkpoints could admit writes/departure, and same-revision native replies could undo mutation state.
- Approach: gate action/leave/effects on storage success, preserve buffers on failed cleanup, persist canonical keys first. Fence replies in both adapters, defer completion/leave/discard checkpoints, sequence short native calls, and bound background batches.
- Evidence: Notes Stop/Start and ENOTDIR faults, wire/storage regressions, Foundation execution, and optimized UIKit linking. Details: [runtime](../../nativeui/docs/agent-notes.md), [UIKit](../../render/ios/docs/reliability.md).
- Next time: keep long saves out of the checkpoint dependency chain; test unknown restart locks and newer text separately from clean completion.
- Status: active; no crash exactly-once guarantee or native Android implementation.

## 2026-11-05 - Retained controllers do not reactivate retired live sessions
- Scope: lifecycle, ios, webview, live
- Trigger: native tab restoration/reuse could display Retry because opening any other screen intentionally retires earlier watches on the connection.
- Approach: recover only stale/expired watch instances with one read-only reopen, preserving collection controls/selection/scroll; retain visible errors on repeated failure or revoked authorization.
- Cancellation race: the preceding worker may still be stopping after local abort; allow at most three 150ms `pending`/`cancelled` watch retries, never a mutation retry or unbounded reopen.
- Evidence: `internal/simtest/services_reliability_test.go` reproduced the real-bridge failure in both platform modes; renderer tests cover bounded recovery, permanent errors, and suspended results. See [mobile reliability](mobile-reliability.md).
- Next time: distinguish retained UI identity from active runtime identity; never auto-retry a save/device effect or reset the recovery budget during its own reopen.
- Validation caveat: full race runs can hit a stale browser-node handle in `internal/simtest/files_media_test.go`; it also reproduces on untouched checkpoint `16786d5`. The recovery/editor/component race flows passed three repeats separately.
- Component acceptance also intermittently times out at menu/touch stages 8/11; eight isolated final-code runs and the final public-pin suite passed. Failure output now includes the action index. Keep this caveat distinct from the three-repeat recovery race results.
- Status: active

## 2026-11-05 - Checkpoint source without deleting app data
- Scope: build, cleanup, verification
- Trigger: feature work accumulated alongside multiple generated simulator builds.
- Approach: commit shared Go definitions, both renderer libraries, tests, and docs together; keep `dist/` and local `go.work*` ignored. Remove only older `dist/mobile/*/work` intermediates, preserving app bundles and the latest design build.
- Evidence: the approved design build is `dist/mobile/ios-design-qa/Notesnative.app`; simulator data is separate from these rebuildable intermediates.
- Next time: inspect ignored outputs before cleanup; never use a blanket clean or remove simulator containers to tidy a source checkpoint. Run `GOWORK=off go test ./...` as well as workspace tests to verify the public pin.
- Status: active

## 2026-11-05 - Serve exit must not compete with host shutdown
- Scope: mobilehost, lifecycle, live
- Trigger: a ten-second live watch drained successfully, but Stop returned the Serve goroutine's five-second follower timeout.
- Approach: atomically claim the existing stop completion channel under the host mutex; only that owner invokes App.Shutdown. Cancel Host-owned bridge calls before drain, while direct Do/Open keep caller contexts.
- Evidence: `TestStopDrainsLongRequestWithOneShutdownOwner` and `TestStopCancelsOutstandingBridgeRequestsBeforeClosingStorage` exercise real in-memory HTTP, concurrent stops, and storage ordering.
- Next time: distinguish listener termination from completed request drain; do not fix this by increasing test timeouts or dropping shutdown errors.
- Status: active

## 2026-11-05 - Live collections must refresh action state as well as rows
- Scope: webview, live, undo, verification
- Trigger: an archive succeeded but live refresh left Undo invisible and omitted its new opaque receipt; old sharing tests still expected the retired text-only fallback.
- Approach: reconcile selection-toolbar actions and hidden values from the same authorized snapshot; wait for renderer instance readiness before clicking freshly hydrated list rows.
- Evidence: the toolbar/opaque-value Node regression, existing archive/undo browser workflow, and updated real service-sharing workflow.
- Next time: test mutation → visible Undo → confirmed restore, not only new list rows; update acceptance selectors when a deliberate capability replaces the old UI.
- Status: active

## 2026-11-05 - Browser audio needs narrow host-policy opt-ins
- Scope: webview, audio, security, verification
- Trigger: real MediaRecorder failed with microphone denied; after capture worked, private Blob playback remained blocked by the default CSP.
- Approach: opt only the shared-screen presentation into `microphone=(self)` and `media-src 'self' blob:`; preserve camera/geolocation denial and default script/form/frame restrictions. Pass framework options through UI-free application composition.
- Evidence: `TestLegacyBuildersKeepWebPresentationAndSharedService` checks actual headers; `TestNotesAudioRecordingBrowser` records a synthetic Chromium microphone through the real bridge, persists it, and loads the audio for decoding.
- Next time: test a real MediaRecorder and playback under the shipped response headers; a fake service result cannot expose browser policy failures, and a separate Service instance does not emit this composition's live invalidations.
- Status: active; synthetic capture is not physical-device microphone acceptance.

## 2026-11-05 - Native device services need a separate trusted host seam
- Scope: ios, webview, capabilities, packaging
- Trigger: sharing a Go service contract must not make browser fallbacks look like OS reminders or require app-authored JavaScript/templates.
- Approach: reuse the binding-independent Swift service runner through `mobilehost/ios`; accept only the exact app origin/main frame/current document, bound JSON, and never replay a lost OS action. Keep default-host wiring tiny and copy library sources verbatim.
- Evidence: microphone-purpose packaging, source-copy/dry-run checks, optimized Swift origin-policy execution, and binding-independent WebKit adapter typechecking pass. Full service acceptance is tracked separately in `mobile-services-plan.md`.
- Next time: exercise real hosted WKWebView services in addition to fake-adapter browser protocol tests; confirm missing microphone purpose text leaves recording unavailable.
- Status: active

## 2026-11-05 - Collection navigation can retain the screen DOM root
- Scope: webview, collections, navigation
- Trigger: after Load more, new rows appeared but selecting a checkbox immediately reset it and disabled the remaining controls.
- Evidence: Chromium confirmed the same `[data-gfw-screen]` element survived while its config and descendants changed; its previous query-pending state remained live.
- Approach: adapter initialization must recognize changed screen config/form identity, not only WeakMap membership. Retire stale async state before reopening the current screen instance.
- Next time: run `go test ./internal/simtest -run TestMobileComponentsWebView -count=1` and test interaction after navigation, not merely the new row count. Keep rendered-instance readiness separate from URL and DOM-root identity.
- Status: fixed; retained-root Node regressions and real browser selection/cancel/apply/undo flows pass. Full component acceptance also drives real CDP touch events.

## 2026-11-05 - Touch capture transfers emit descendant loss events
- Scope: webview, gestures, acceptance
- Trigger: a real full swipe reset after one frame; after that fix, a suppression marker swallowed the next intentional menu-close tap.
- Approach: transferring touch capture from the starting anchor emits a bubbled `lostpointercapture`; cancel only when the row loses capture. Clear the old click-suppression marker at the next pointerdown, preserving suppression of the swipe's synthetic click only.
- Evidence: `internal/simtest/screens_components_test.go` drives CDP TouchStart/Move/End and verifies full-swipe unpin, trailing reveal without mutation, immediate menu-close taps, and vertical-scroll cancellation in three runs of both styles.
- Next time: start gesture acceptance on the row link, not its checkbox/menu, and include real pointer capture rather than only state-machine inputs.
- Status: active.

## 2026-11-05 - Empty native tables can hide filter accessibility
- Scope: ios, collections, accessibility
- Trigger: a background empty label overlapped filters; moving it to a zero-row table footer avoided overlap but the AX tree still hid header controls.
- Approach: represent the empty message as a non-action cell, bounds-check all row lookup paths, and keep footer sizing/targets Dynamic-Type aware. Map all public semantic tab icons to valid SF Symbols with a fallback.
- Evidence: fresh iOS 26.5 bind/link/run shows separate empty message and filters in both pixels and AX; selection and dirty tab-context checks succeed.
- Next time: inspect empty-state pixels and accessibility children, not just nonempty lists or successful compilation.
- Status: active.

## 2026-11-05 - File storage needs visible cards and dirty-navigation coverage
- Scope: files, native, webview, navigation
- Trigger: ordinary attachments were stored but invisible; dirty-editor Attachments pushes were silently suppressed, and WebView leave confirmation lacked a retry callback.
- Approach: emit `Screen.Attachments`, refresh metadata on return without replacing controls, allow non-save forward navigation only with a durable draft, and resume asynchronous leave guards explicitly.
- Evidence: binding restart tests, three repeated file/photo browser E2E runs, downloaded-byte checks, and a fresh bound iOS build's accessibility card/text-preview navigation. The native fixture used public Go settlement, not OS picking; current picker/export GUI retest is blocked by `noWindowsAvailable`/missing toolbar AX items.
- Next time: test the dirty note → Add file → visible card → detail → Back flow, not only storage or a clean attachment screen; distinguish protocol evidence from actual provider GUI acceptance.
- Status: active; public API and verification limits are in `docs/files-services.md`.

## 2026-11-05 - URL changes precede committed screen controls
- Scope: webview, navigation, e2e
- Trigger: repeated file/photo tests clicked old editor actions or Back links after URL history changed but before the destination DOM committed.
- Approach: wait for the rendered `data-gfw-config` route or destination-only controls, not only `location.pathname`, before the next click.
- Evidence: `internal/simtest/files_media_test.go` now uses `waitForFileScreen`; repeated file/photo E2E passes for both platform styles without arbitrary sleeps.
- Next time: synchronize navigation acceptance with committed screen identity, especially when old/new screens share an Add file or Back control.
- Status: active

## 2026-11-05 - Stored photos are not visible photos
- Scope: photos, ios, webview, verification
- Trigger: acquisition/storage/export tests passed while the note displayed no photos, and automatic UIKit overflow hid or reordered Done/Add file.
- Approach: add bounded `Screen.Images`, render actual image views in note/detail, refresh only native galleries on return, and use explicit primary-plus-More action composition.
- Evidence: browser regression first failed on missing decoded pixels; photo E2E covers Back, dirty text, 200% text and removal. Simulator displayed existing flower/fixture images and correctly labelled menus.
- Next time: assert loaded image pixels in the editor, not attachment metadata; test primary visibility and actual menu selection with large native text. Keep Swift executable checks as well as typechecking (initialization errors can escape `-typecheck`).
- Status: active; API and acceptance details in `docs/image-previews.md`.

## 2026-11-04 - Photo services reuse bounded file settlement
- Scope: photos, native, webview, protocol
- Trigger: Go-authored photo tasks need native acquisition without another modal stack, app platform code, or accidental write retries.
- Approach: add optional `FileRequest.Photo`, negotiate `photos/v1` and `camera/v1` independently of `files/v1`, normalize in each adapter, and validate the complete bounded JPEG again in Go.
- Evidence: full workspace/public-pin tests and vet, race tests, 48 Node tests, and three Chromium runs of photo/file/presentation workflows passed. Real UIKit selected the generated 3000×1800 fixture into a 2048×1229, 40,805-byte JPEG; cancel kept one attachment and note text unchanged.
- Next time: run `SIM_SHOTS=/tmp/gofastr-photo-qa go test ./internal/simtest -run 'TestNotesPhotosWebView|TestNotesFilesWebView|TestNotesBehavior' -count=3`; keep physical-camera and actual WebView chooser acceptance separate.
- Status: active; public contract and limits are in `docs/photos-services.md`.

## 2026-11-04 - Simulator camera availability is not capture evidence
- Scope: ios, camera, verification
- Trigger: iOS 26.5 simulator returned camera availability and displayed a permission prompt despite this slice requiring real-device capture acceptance.
- Approach: make `MobilePhotoPlatform.cameraAvailable` return false for simulator builds before any permission call; retain purpose-key and actual hardware checks on devices.
- Evidence: rebuilt/bound UIKit app reports camera unavailable without another prompt, while library selection still succeeds. Both simulator and device Swift branches typecheck.
- Next time: test camera permission/capture on physical hardware; never equate a simulator availability API or browser capture hint with verified native capture.
- Status: active.

## 2026-11-04 - File tasks share presentation ownership
- Scope: files, native, webview, protocol
- Trigger: a picker needs a typed Go continuation without introducing app Swift/JS or a competing modal stack.
- Approach: issue `fileId` only on settlement, reuse the connection foreground slot, validate bounds/filename policy again in Go, and run mutating continuations outside UI/session locks.
- Evidence: native binding/storage tests plus `go test ./internal/simtest -run TestNotesFilesWebView -count=3` pass; a fresh iOS 26.5 simulator build exported an unsaved buffer and imported the saved Markdown through the real Files picker. API/limits and acceptance gaps are in `docs/files-services.md`.
- Next time: keep transfers at 1 MiB until streaming exists, never equate download initiation with durable external save, and never retry an uncertain file mutation.
- Status: active

## 2026-11-04 - A modal guard can cancel its own download
- Scope: webview, files, verification
- Trigger: the file dialog reported completion, but Chromium never saved the Blob download because the modal's before-unload guard cancelled it.
- Approach: exempt only the library-generated download activation, delay Blob URL revocation, and verify the actual downloaded bytes rather than trusting the result announcement.
- Evidence: `internal/simtest/files_media_test.go` verifies unsaved Markdown bytes and passes three repeated runs for both platform styles; `render/webview/files.test.cjs` covers the guard and cleanup.
- Next time: keep ordinary navigation blocked while a file task is open, and distinguish download initiation from verified external persistence.
- Status: active

## 2026-11-04 - Shared-screen acceptance needs the real bridge
- Scope: mobile, webview, verification
- Trigger: the same Go screen package must work through Chromium's Android-body constraints and actual WKWebView, not only adapter unit tests.
- Approach: test create/validation/save/drafts/share/search with the in-memory bridge; use the simulator eval hook for WKWebView and retain a window marker across navigation.
- Evidence: `TestSharedMobileScreensWebView`; real iOS 26.5 flow returned `ok:true` with `same document`; screenshot inspected locally.
- Next time: click GoFastr's dirty-leave HTML dialog explicitly; delay the test MessagePort rather than replacing the read-only transport, and normalize visually transformed text in predicates.
- Status: active

## 2026-11-04 - Renderer source is not an application template
- Scope: native, ios, packaging
- Trigger: a generic renderer inside a large `.tmpl` still obscured the intended reusable-library boundary.
- Approach: keep ordinary UIKit source in `render/ios/`, inject `GofastrNativeBackend` closures, and generate only the small app entry plus binding glue.
- Evidence: CLI tests check copied source bytes and separate compilation inputs; `render/ios/GofastrNative.swift` imports no application binding.
- Next time: extend ordinary renderer source, never add screen behavior or application routes to the bootstrap template.
- Status: active

## 2026-11-04 - Shared mobile definitions do not replace WebView hosting
- Scope: architecture, mobile, native, webview, planning
- Trigger: the experiment needs native and WebView as first-class renderers, with reusable headless behaviors rather than another universal UI framework.
- Approach: use one mobile screen set with UIKit and WebView adapters; keep interaction/navigation renderer-owned and preserve independent whole-web-app hosting.
- Evidence: `render/webview`, `examples/notes/notesscreens`, and `docs/shared-mobile-screens.md`; both mobile bindings consume the same definitions.
- Next time: extend shared `behavior.Editor`/`nativeui.Runtime`; keep browser-Back, keyed collection and listener-free lifecycle gaps explicit.
- Status: lifecycle gap superseded by the 2026-11-07 service-only lifecycle entry; other gaps remain separate

## 2026-11-04 - External presentation boundary
- Scope: presentation, mobile, terminal
- Trigger: native-looking mobile screens must not turn GoFastr into a cross-platform widget framework.
- Approach: keep application services typed and UI-free; let external packages own screens, CSS, and behavior through public registry APIs.
- Evidence: `go test ./examples/notes/notesapp -run 'TestTerminalAndWebSharePersistedNotes|TestPresentationCoreDoesNotImportWeb'`; `render/webview/mobileui/`; `docs/design/presentation-prototype.md`.
- Next time: inspect `go.work` before surveying GoFastr, and run `GOWORK=off go test ./mobileui ./examples/notes/...` to verify the public pin too.
- Status: active

## 2026-11-04 - Go-defined native UI verification
- Scope: native, ios, verification
- Trigger: Go API tests alone cannot prove the library's Swift decoder and UIKit composition.
- Approach: build with `--renderer native`, then exercise validation/save/search, draft restart, system share UI without sending, and Go-defined sheet dismissal.
- Evidence: iPhone 17 Pro / iOS 26.5; largest accessibility text and standard keyboard spot-checked in local screenshots.
- Next time: run the actual generated/bound host and inspect rendered pixels; keep physical-device, VoiceOver, haptics, and native Android claims separate.
- Status: active

## 2026-11-04 - Simulator child environment and real saves
- Scope: mobile, ios, verification
- Trigger: setting `GOFASTR_MOBILE_EVAL` on the parent CLI does not forward it into the simulator app.
- Approach: launch with `SIMCTL_CHILD_GOFASTR_MOBILE_EVAL` and use the existing simulator-only async evaluation hook.
- Evidence: real WKWebView list navigation and Done-save retained a window marker; screenshots inspected locally.
- Next time: verify a component-submitted save through the native bridge, not just a direct transport call or Chromium emulation.
- Status: active

## 2026-11-04 - Native rendering is not a headless lifecycle
- Scope: host, lifecycle, native, terminal
- Trigger: UIKit/terminal share Notes behavior, but `mobilehost.Init` still requires a mounted `UIHost`.
- Approach: superseded by `notesapp/application.Open` plus `mobilehost.ServiceOnly`: UIKit mounts no unused UIHost but retains in-memory Serve for the complete lifecycle.
- Evidence: `examples/notes/notesnative/notesnative.go`, `docs/native-presentation.md`.
- Next time: read `docs/mobile-lifecycle.md`; do not replace complete Serve with InitPlugins or claim listener-free Gate B.
- Status: superseded by the 2026-11-07 service-only lifecycle entry; the old listener-free Gate B status no longer applies

## 2026-11-04 - Presentations are typed Go continuations
- Scope: behavior, native, webview, examples
- Trigger: transient UI must share decisions without adding a JS behavior runtime or another example app.
- Approach: Go validates presentation instance/choice/selection; adapters submit respond then read-only complete. Cancel never invokes product code.
- Evidence: `behavior/presentation.go`, `nativeui/runtime_presentation_test.go`, Notes `showcase.go`, `internal/simtest/screens_components_test.go`.
- Next time: extend the single Notes Behaviors screen and test stale/duplicate/cancel outcomes; do not run an action from a client-provided handler name.
- Status: active

## 2026-11-04 - Showcase limits must not look like component limits
- Scope: examples, selection, usability
- Trigger: The Notes multi-select demo rejected all three enabled tags because its sample imposed Max: 2.
- Approach: Leave Max unset for the normal showcase, keep Shared disabled, and explain the nonempty-selection rule inside the presentation.
- Evidence: Native command and browser showcase tests apply Ideas, Work, and Personal together; policy tests retain bounded-selection coverage.
- Next time: Keep validation stress cases in tests and make intentional product limits explicit in the Go-authored presentation message.
- Status: active

## 2026-11-04 - UIKit alert delegates are not replaceable
- Scope: native, ios, presentations
- Trigger: Opening an alert crashed despite successful Swift typechecking.
- Approach: Leave UIAlertController's presentation delegate alone; coordinate our own sheets through adaptive dismissal and system menus through supported callbacks.
- Evidence: `render/ios/GofastrPresentationController.swift`; fresh iOS 26.5 simulator alert, chaining, and selection-result checks passed.
- Next time: Exercise actual UIKit alerts after compiling; also verify visible status feedback, not only accessibility announcements.
- Status: active

## 2026-11-04 - WebView overlays must inherit screen tokens
- Scope: webview, presentation, verification
- Trigger: Modal controls lost platform fonts and Android's 48px target because the runtime wrapper surrounds the themed section.
- Approach: Mount the HTML dialog inside `[data-gfm-platform]`; showModal supplies top-layer placement without reparenting to body.
- Evidence: `internal/simtest/screens_components_test.go` checks computed targets, 200% text, selection recovery, and focus; actual WKWebView chaining/cancel also passed.
- Next time: Verify computed inherited tokens in a real browser; DOM-fixture tests cannot prove styling.
- Status: active

## 2026-11-04 - Shared editor protocol must preserve zero values
- Scope: native, webview, protocol, async
- Trigger: omitted revision zero caused repeated WebView completion reads; omitted restored=false made Swift reject an otherwise valid editor.
- Approach: serialize required false/zero fields; finish actions through read-only `complete` using the latest local buffer, then adopt saved route identity in place.
- Evidence: `TestReplyAlwaysEncodesZeroRevisionAndEditorFlags`, delayed-create E2E, real UIKit validation/restart/save/reopen.
- Next time: exercise actual cross-language decoding/navigation, not just Go marshaling or Swift typechecking; never retry a write to recover its response.
- Status: active

## 2026-11-04 - Draft ownership belongs above file storage
- Scope: behavior, persistence, lifecycle
- Trigger: delayed work from an older screen can overwrite a newer screen's semantic-key draft even when each file write is atomic.
- Approach: Runtime grants one active owner per draft key, rejects superseded checkpoints, and conditionally clears with snapshot.DraftRevision including its token.
- Evidence: `TestRuntimeNewEditorOwnsSemanticDraft`, file-store races and binding restart recovery.
- Next time: keep ownership runtime-local explicit; do not claim cross-process or crash-safe mutation deduplication from file locks and request IDs.
- Status: active

## 2026-11-04 - Caller-owned native host and gomobile names
- Scope: native, ios, binding
- Trigger: a native presenter must not implement HTTP/HTML just to satisfy the default WebView shell.
- Approach: select trusted compiled source with `--host-template`; keep plist/manifest/build defaults; inspect generated Objective-C names before writing Swift (`Note.ID` binds as `id_`).
- Evidence: checkpoint `82e936f`; the current app-owned template is removed in favor of Go definitions and the bundled renderer.
- Next time: compile/link/run the real bound host; string-template tests alone cannot prove the Swift/Go contract.
- Status: superseded

## 2026-11-04 - First native startup needs a data directory
- Scope: native, storage, startup
- Trigger: `localapp.LoadOrMint` fails on a first-launch directory that does not exist yet.
- Approach: validate an absolute path and create it with `0700` before loading installation identity; run commands off the native UI thread.
- Evidence: `TestNativeCommandsPersistAcrossRestarts` starts in a nested nonexistent path; the real simulator reproduced the original error.
- Next time: test a fresh installation path, not only `t.TempDir()` or an already-running simulator's data directory.
- Status: active

## 2026-11-04 - Missing shared Go build-cache files
- Scope: build, gomobile, verification
- Trigger: gomobile/link/vet reported missing `~/Library/Caches/go-build/*-d` files during repeated builds.
- Approach: use an isolated cache (`GOCACHE="$(mktemp -d /tmp/gofastr-native-build-cache.XXXXXX)"`) instead of changing dependencies or clearing the global cache.
- Evidence: the real UIKit framework/Swift build completed with an isolated cache.
- Next time: isolate `GOCACHE` for the command and rerun before attributing missing-cache errors to source changes.
- Status: active

## 2026-11-04 - App screens are Go, platform rendering is library-owned
- Scope: native, architecture, ios
- Trigger: application-owned Swift screens violated the intended GoFastr-like authoring model.
- Approach: compose `nativeui` Go definitions/actions in `examples/notes/notesscreens`; select the reusable UIKit renderer with `--renderer native`.
- Evidence: `TestGoDefinedNativeScreenFlow`, `TestNotesApplicationHasNoPlatformScreenSource`, `TestBundledGoNativeRenderer`; checkpoint `82e936f` preserves the earlier implementation.
- Next time: add reusable native primitives to the library and app composition in Go; never introduce app Swift/Java templates or force mobile definitions onto web/TUI/canvas.
- Status: active

## 2026-11-05 - Verify the complete mobile document hierarchy
- Scope: mobile, design, renderer, acceptance
- Trigger: accumulated feature controls and attachment metadata made Notes look like an API demonstration rather than a document app.
- Approach: follow [mobile document design](../../examples/notes/docs/design.md); keep document/detail/file-preview semantics in Go and reusable styling in the adapters. Update SSR, live replacement rows, and refreshed attachment cards together.
- Evidence: `internal/simtest/phone_harness_test.go`, `internal/simtest/screens_components_test.go`, and `internal/simtest/files_media_test.go` exercise real host screens, metadata, previews, and menu bounds. Isolate browser state per scheme: root navigation can restore the last tab route.
- Next time: inspect screenshots in light/dark and large text; center offscreen rows before real menu clicks, assert menus clear fixed tabs, and suppress compatibility taps after cancelled/vertical drags too. Keep Swift wire DTOs Foundation-only, separate from UIKit views.
- Status: active

## 2026-11-06 - Trace and inspect without changing settlement
- Scope: nativeui, diagnostics, cli, sim
- Trigger: debugging native-renderer apps needed command traces, a live snapshot and a capability walk without leaking user data or changing replies.
- Approach: `RuntimeOptions.Observer` gets a redacted `TraceEvent` after the reply is final and all locks are released; `Runtime.Inspect` try-locks sessions; `gofastr-native inspect` builds a harness through `go build -overlay` that can send only hello, open and close. It suppresses app stdout/stderr and reports opaque screen IDs, adding registered patterns only through `InspectApp`. See [debugging](../debugging.md) and [component gallery](../component-gallery.md).
- Evidence: `nativeui/trace_settlement_test.go` compares replies with nil, recording and panicking observers; `examples/notes/notesnative/debugtrace_privacy_test.go` (tag `gofastr_debugtrace`) checks canaries; `cmd/gofastr-native/inspect_command_test.go` checks allowed kinds, cleanup and an untouched module; `internal/simtest/screens_components_test.go` walks the gallery in headless Chromium.
- Next time: the WebView's first paint renders outside a Runtime, so `RendererContract` is false there. Runtime pre-validation answers "Required." before the action handler runs, so assert on the field-error key, not the handler's message. Go's `-overlay` accepts a file in a directory that does not exist on Go 1.27. The Windows file draft store tests flake about 1 in 6 full `nativeui` runs, also at 88e0a85.
- Status: active
