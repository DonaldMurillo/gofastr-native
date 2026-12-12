# UIKit presentation adapter

`GofastrPresentation.swift` decodes the shared Go presentation model and maintains
only local selection state. `GofastrPresentationController.swift` maps alerts and
confirmations to UIKit alerts, menus to action sheets, and selection dialogs and
sheets to accessible, Dynamic Type table controllers. Sheets use medium/large
detents; dismissal and VoiceOver escape obey `dismissible` and pending state.
Action-only sheets omit the empty options section. After sizing the header,
UIKit compares the last choice's bottom edge with the table height minus its
adjusted insets, including the bottom clearance. If the choices do not fit,
the sheet expands to large once and remains scrollable for longer content.

The host's `MobileForegroundCoordinator` owns one foreground presentation or file
task per renderer connection (see `files.md`). The app's
`Presentation.id` is never an action or an instance identity. Only the opaque
`Reply.presentationId` from `complete` is returned in `respond`, with a fresh
request ID, declared choice, selected option IDs, and current values/revision.
Gesture dismissal sends an empty choice. Go validates every response and owns
continuations, cancellation, commit policy, and selection min/max limits.

`respond` is never retried automatically. A transport failure still permits the
read-only `complete` settlement lookup. Definitive validation failures are shown
inside the task; a subsequent user response gets a new request ID. Pending UI
disables choices, selection, close, and interactive dismissal. Settlement fully
dismisses the previous transient before applying navigation, sharing, or a
chained presentation. Editor views are not rebuilt, and marked/dirty text is not
replaced when a presentation opens. Input and VoiceOver focus survive chains.

Response `presentation` and reply `presentationId` are optional so older payloads
still decode. A legacy backend without versioned commands gets an explicit
`unsupported` error, never a local Swift continuation.

## Validation

With a booted iPhone simulator, run
`GOWORK=off GOFASTR_UIKIT_DEVICE="$SIMULATOR_ID" go test -count=1 -run '^TestNavigationAndSheetsUIKitMounted$' ./render/ios`.
The mounted tests exercise compact and standard layouts, including a medium
sheet and accessibility text sizes. Check the action row against both the
table and navigation safe areas, not just the sheet bounds. The same suite
checks grid Back navigation, navigation item writes during actions and
refreshes, and service completion against current and superseded drafts.

Keep the system Back button mounted during a request. The top controller
blocks navigation bar interaction, both available pop gestures and modal
dismissal instead. A dirty draft still needs its Leave button, disabled while
blocked. Pending or unknown saves and active foreground presentations can
still require hiding Back. A service without a presented controller does not.

Only the loading indicator and Cancel control wait 150 ms on a list read;
the request and interaction guards start immediately. Entering Select mode
does not shorten that delay. The footer tracks the read revision so a retained
Cancel button cannot cancel a completed read or a later one. A title or footer
change alone does not replace table row controls. In Reorder mode, UIKit omits
drag handles when it configures cells during a read or save. If that happens,
reload the table once moves are allowed again, even for equal rows. Sorting
updates the existing column buttons and their accessibility descriptions.

The mounted checks change Dynamic Type during Save on selectable tables,
scroll a reorderable list away and back during fast and delayed reads, and
invoke a retained Cancel button after settlement. They check enabled state,
accessory identity, native drag handles and custom accessibility actions, not
visual appearance or VoiceOver.

Run `go test ./cmd/gofastr-native ./render/ios`.
On macOS, this typechecks all embedded UIKit sources without Go bindings and runs
Swift Foundation JSON/selection regression checks. A fresh gomobile bind,
Swift compile/link, install, and launch passed on the iOS 26.5 simulator on
November 4, 2026. Manual checks covered alerts, disabled menu choices, chained
menu/confirmation, explicit cancellation, non-dismissible dialog policy,
dismissible sheet backdrop, single selection, and multiple-selection validation
with visible status feedback after applying a valid result. Physical-device,
VoiceOver, interactive swipe cancellation, and broader dirty-editor/IME checks
remain acceptance work; typechecking does not establish those behaviors.

## Implementation notes

- Never replace `UIAlertController.presentationController.delegate`: UIKit
  asserts at runtime for alert-style controllers. Attach adaptive dismissal
  delegates only to our own controllers; use alert actions and supported popover
  callbacks for system alerts/menus. Next time, open an actual alert after
  typechecking: compile success cannot catch this UIKit contract violation.
- Announcements on text-only screens need a visible, Dynamic Type status label
  as well as `UIAccessibility.post`. Preserve the editor's existing dirty-status
  rules rather than replacing them with transient feedback.
