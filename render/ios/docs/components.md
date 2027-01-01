# UIKit controls, collections, tabs, and local URLs

All application screens and handlers remain Go-authored. The optional component
DTOs extend the frozen `docs/design/mobile-components.md` wire contract without changing
`GofastrNativeBackend.init`, `makeWindow()`, or `stop()`. Ordinary `*.swift` sources
are embedded unchanged by `sources.go`; no production dependencies are added.

## Controls and list state

`GofastrComponents.swift` contains binding-independent component DTOs, stable-ID
selection state, strict local-route normalization, date/time formatting,
numeric/slider range and progress helpers, volatile secure-field state, legacy
`hello` capability downgrade logic, and bounded navigation metadata.
`GofastrFieldControl.swift` supplies `UISwitch`, `UIMenu` selection with
disabled options, and native compact `UIDatePicker`s.
`GofastrFormControls.swift` supplies native UIKit controls for `number-field/v1`
(`UITextField` with range-aware `decimalPad`, `numberPad`, or
`numbersAndPunctuation` keyboard), `secure-text-field/v1` (masked `UITextField`
with autocorrection/smart-punctuation disabled, copy/cut blocked, optional
Show/Hide toggle, volatile-only memory excluded from drafts and checkpoints,
automatic re-masking on resign-active, background, or leave, and nil
accessibility value/hint), `slider/v1`
(stepped `UISlider` with exact integer snapping, live value readout, VoiceOver
increment/decrement by `step`, and disabled/busy/modal gating), and
`progress/v1` (determinate `UIProgressView` for the shared zero-to-`Max` unit
count, updated in place across refreshes while retaining unchanged navigation
actions). Go requires a positive maximum. If reopening a live progress screen
fails, UIKit retains the last snapshot and pauses automatic reads. Returning to
the screen or foregrounding it allows another watch. A successful action
refresh can also resume live reads.

Numeric controls send Go a period for a complete localized decimal and
retain the entered separator in checkpoints and non-committing drafts.

Secure fields submit their exact UTF-8 bytes. An accepted action or an admitted
commit with an unknown outcome clears and re-masks only the submitted revision.
Edits made after submission and input rejected before admission stay available.
Leaving or unmounting the screen clears all secure values.
Date/time use a POSIX locale, Gregorian calendar, and fixed GMT formatter solely
to encode calendar strings (`yyyy-MM-dd` / `HH:mm`), not timestamps, timezones,
or notifications. Empty dates/times have explicit Set and optional Clear buttons;
required fields cannot be cleared. An empty optional toggle remains empty until
the user changes its switch; changes emit exactly `true` or `false`.

Labels and error messages use Dynamic Type. Disabled controls retain Go-authored
values even when action buttons are reenabled. Full field snapshots include all
typed controls, text, and multiline values. Inline field errors come from the
same action/complete/checkpoint policy; UIKit does not replace Go validation.
After a refused action the form scrolls to its first field with an error, in form
order. The keyboard and its field stay. The status line omits errors visible at
their field. VoiceOver, alerts and sheets give all of them by field label, without
repeating the main message. An error for an unknown field shows only its text.
Editor completion updates only a clean current buffer and never touches marked
text. Text views, caret/selection, IME, and sessions are not rebuilt by attachment
refresh or tab switching. Checkpoints remain debounced by 250ms off the UI thread.

Filters are persistent native controls in the table header. Changing search or
a filter clears the paging token and stable-ID selection, then performs the
existing debounced Go open. A selection-mode toolbar button adds accessible row
checkboxes; selected IDs are a sorted JSON array under the declared selection
key. Maximum is enforced locally for feedback and still validated by Go. Pending
actions freeze list interactions without clearing selection. Reordered snapshots
keep the same IDs; refreshed accumulated snapshots prune IDs no longer present.
Load more explicitly submits `Paging.Next` under `Paging.Key`. The returned Go
snapshot replaces rows; UIKit never appends stale query results or invents pages.

Leading/trailing `UIContextualAction`s and the labelled row Actions menu invoke
the same registered action/complete path with the latest values and stable
`row` ID. The alternative menu is a native popover/table (a dismissible sheet on
compact devices), with labelled, individually addressable actions. Every handler
rechecks the current row ID and disabled/pending state. Full swipe is disabled
unless the first action explicitly opts in and is non-destructive; destructive
actions can never full-swipe. Go owns confirmation and undo. Successful final
no-navigation mutations refresh the current list. Other retained lists refresh
when next visible if a mutation occurred; live editors remain intact.
Read refresh submits only declared filter/search/paging keys, never selection,
row context, or undo tokens. Refreshed `Screen.Values` replaces action metadata
so the next action receives the latest undo token (or none). A refresh with the
same selection key keeps local selection and prunes IDs missing from the new
rows or now disabled. A new key initializes selection from the refreshed list.
When the binding disappears, UIKit clears selection and exits selection mode
so row taps open destinations again, including after a grid becomes a flat list.

Sectioned lists (`sectioned-list/v1`) render non-empty sections in slice order
using native `.insetGrouped` section headers with plain-text casing, Dynamic
Type, and the `.header` VoiceOver trait. Empty sections are omitted; if every
section is empty, the table renders the single `native.list-empty` cell with no
section headers. Flat lists without `sections` keep their existing single-section
behavior. Selection, row actions, disabled rows, pull-to-refresh, load-more,
and scroll-anchor restoration resolve rows by stable ID across sections.
If a response omits a section heading or provides null, UIKit still displays
the section's rows and skips the heading view.

Ordinary flat lists declaring `reorderAction` (`list-reorder/v1`) support
adjacent single-step moves through three accessible paths: edit-mode drag
reordering via the `Reorder` / `Done` toolbar button (clamped to adjacent
enabled neighbors), VoiceOver `UIAccessibilityCustomAction` entries (`Move up`
and `Move down`), and labelled non-drag `Move up` / `Move down` rows in the
row Actions menu. Move up submits `row` and `moveBefore`; Move down submits
`row` and `moveAfter`. Reordering is disabled when the list is empty or has a
single movable row, when the row or adjacent neighbor is disabled, while busy,
loading, or a modal/alert/presentation is active, when incompatible list
features (sections, selection, paging, search, filters) are present, or when
an older Go runtime downgrades `list-reorder/v1`. Go remains authoritative:
successful moves refresh and return VoiceOver focus to the moved row, and
rejected or failed moves reload the table back to the last authoritative order.
During `hello`, `MobileHelloNegotiation` selectively omits `sectioned-list/v1`,
`list-reorder/v1`, or `lifecycle/v1` when an older Go runtime rejects them.

## Tabs, restoration, and pending policy

`GofastrNavigation.swift` uses a real `UITabBarController` and one retained
`UINavigationController` per tab. Simple switching does not recreate screens,
editors, or tables; existing scroll and text selection belong to those controls.
A dirty departure requires Go to acknowledge a durable checkpoint. Pending or
unconfirmed writes, an active files/photos/presentation task, or a presented
sheet block switching and deep-link departure. All tabs share the same host and
single `MobileForegroundCoordinator`; existing Back/sheet settlement remains in
`NativeScreenController`. A newer local edit cancels delayed route application.

### Switching workspaces

In a tabbed UIKit app, check the renderer contract before changing account or
workspace state. After a successful switch return the navigation effect

```go
return nativeui.Result{Navigation: nativeui.ResetTabs()}, nil
```

The command host advertises `reset-tabs` on `navigation/v1`. The effect takes no
route. It ends every tab stack, including the current one, and removes the
saved tab selection and routes. UIKit immediately shows the loading screen
without animating the old workspace, then opens the backend root and builds
new stacks from its tabs and active selection. A failed open leaves the old
content offscreen. A root without tabs opens in a navigation controller.

Only issue this effect after resolving pending work and any unsaved edits
that must survive. It does not delete account data or local drafts. Scope
[composer keys](../../../docs/composer.md#saving-inline-drafts-on-uikit) to the workspace.

### Tab visibility and restoration

Set `nativeui.Tab.HideBarOnPush` on each tab whose child screens need the full
height. UIKit reads this option from the initial tab definitions. It sets
`hidesBottomBarWhenPushed` before pushing a controller or restoring a stack.
Back and the interactive back gesture bring the bar back at the root. Popping
between child screens leaves it hidden. Omit the option to keep the bar visible.

UserDefaults stores only version, active tab ID, and local route arrays under
`gofastr.native.navigation.v1.<backend root>`. Storage is bounded to 64KiB,
sixteen tabs (the Go contract limit), and six routes per stack. UIKit's native
More interface handles overflow tabs, with user reordering disabled so stable
tab-to-stack identity cannot change behind the renderer. No field values, action IDs, request IDs,
effect receipts, or OS tasks are persisted in this metadata. Startup disables
interaction until reconstruction completes. Each restored destination is
read-validated, then opened through the same Go host with a fresh instance/current
saved baseline and Go draft restoration. Duplicate semantic draft keys are not
opened again; uncertain editors are retained, selected for inspection, and stop
deeper restoration. While any retained editor is pending/unknown, restoration
may open read-only roots but not speculative new editor sessions. A duplicate
canonical route is rejected even without a draft key. An unavailable saved
destination preserves the successfully restored prefix of that stack; an
unavailable tab root is disabled, with the live startup root as final fallback.
Restoration never dispatches actions, replays effects, or replaces a live pending
editor. Normal future navigation is not limited to six live screens; only persisted
route metadata is bounded.

## Exact public hookup

```swift
@discardableResult
public func openURL(_ url: URL) -> Bool
@discardableResult
public func openUniversalLink(_ activity: NSUserActivity, allowedHosts: [String]) -> Bool
public func checkpoint()
```

Keep the renderer strongly retained for the application lifetime. Apps built
with the iOS 27 SDK must use the scene lifecycle: the generated host creates
the window in its `UIWindowSceneDelegate` with `renderer.makeWindow(scene:)`,
forwards each allowlisted `UIOpenURLContext.url` from the connection options
(cold launch) and from `scene(_:openURLContexts:)` (warm delivery) with
`renderer.openURL(url)`, and calls `renderer.checkpoint()` from
`sceneDidEnterBackground`. When iOS reconnects a scene it disconnected,
`makeWindow(scene:)` moves the existing window to it rather than starting the
backend again. `makeWindow()` remains for hosts without scenes, which iOS
stops at launch once they are built with the iOS 27 SDK. The
parent owns `CFBundleURLTypes`/`--url-scheme` and delegate/scene glue.
For [Universal Links](../../../docs/ios-web-links.md), forward
`options.userActivities` and `scene(_:continue:)` to `openUniversalLink` using
the same exact domains signed into the app. That entry validates the browsing-web
activity, HTTP(S) host/port and local path/query before calling the same guarded
Go route entry as `openURL`.

`notesapp://notes/new?tag=work` normalizes to `/notes/new?tag=work`; local URLs
such as `URL(string: "/notes")` are also supported by `openURL`. HTTP(S), file and other
external-service schemes, userinfo, ports, fragments, nonlocal paths, traversal,
encoded slashes/control characters, and malformed/bounded-out input return false.
A synchronous, read-only backend render preflight checks the registered route and
current screen. Once hello succeeds it also checks the screen's requirements
against the negotiated capabilities. New destinations use `host.open` and the
existing draft and leave policy. A retained route or semantic draft reuses its
controller.

Before hello, preflight can retain one candidate URL and its requirements without
probing device capabilities. When negotiation and tab restoration finish, UIKit
checks those requirements against the successful hello, then revalidates the
current screen before opening it. A declined capability discards the candidate
and leaves the startup destination in place.

`true` accepts a URL for handling. For a cold URL, this can mean retaining a
candidate while negotiation is pending. Checkpoint, open, and OS transitions may
complete later. Malformed, unregistered, stopped, or currently blocked requests
return `false`, as do requests for a capability already known to be unavailable
and requests received while the startup slot is occupied. Both URL entry points
require the versioned command backend.

The renderer observes will-resign-active/did-enter-background to call `suspend()`,
did-become-active to call `resume()`, and will-terminate for a best-effort checkpoint.
The existing `checkpoint()` remains asynchronous and source compatible. Its new
`checkpoint(completion:)` overload holds one shared UIKit background task until
all submitted editor snapshots reply or the OS expires the task. Superseded,
failed, pending/unknown, and expired/denied checkpoints return false; a dirty legacy
UserDefaults backup is not claimed as a confirmed durable write. No hook waits
synchronously for Go or guarantees storage before immediate process termination.
`stop()` retains the existing shutdown API. See the exact lifecycle glue, sequencing
contract, and limits in [native reliability](reliability.md).

## Accessibility identifiers

- `native.field.<key>`: actual text view/text field/number field/secure field/slider/switch/select/date/time input.
- `native.field.<key>.toggle`: Show/Hide visibility toggle for an editable secure text field (`Show <label>` / `Hide <label>`).
- `native.field.<key>.value`: visual value readout beside a slider (excluded from VoiceOver duplication because the slider exposes `accessibilityValue`).
- `native.field.<key>.error`: inline field validation label.
- `native.field.<key>.set` / `.clear`: explicit date/time value controls.
- `native.progress`: read-only progress indicator container carrying task label and status/percentage value.
- `native.tab.<id>`: tab bar item.
- `native.row.<row>`: stable record cell; `native.select.<row>`: selection checkbox.
- `native.section.<id>`: plain-text section header view for a visible list section.
- `native.list-header`: optional list-level header above sectioned groups.
- `native.selection-mode`: Select/Done toolbar button.
- `native.reorder-mode`: Reorder/Done toolbar button for edit-mode drag reordering.
- `native.row-actions.<row>`: labelled non-gesture Actions menu opener.
- `native.row-action.<row>.<action>`: individual action cell in that menu.
- `native.reorder.up.<row>` / `native.reorder.down.<row>`: labelled non-drag Move up / Move down items in that menu.
- `native.load-more`: explicit paging button.
- `native.list-empty`: accessible non-action cell for an empty collection.
- `native.table.header.<column>`: table column header button or plain header label.
- `native.table.row.<row>`: table row cell; `native.table.select.<row>`: single-row selection button; `native.table.empty`: empty table cell.
- `native.grid.tile.<row>`: responsive collection grid tile cell.
- `native.rich-text`: read-only selectable rich text view.
- Existing `native.search`, `native.status`, `native.action.<id>`, and attachment/
  image identifiers retain their meanings. Native swipe labels use the declared
  action label; use the menu action cell IDs for deterministic accessibility tests.

## Sortable tables, collection grids, and read-only rich text

UIKit advertises `table/v1`, `grid/v1`, and `rich-text/v1` in `hello` and
downgrades selectively through `MobileHelloNegotiation` when an older Go
runtime rejects any of `lifecycle/v1`, `table/v1`, `grid/v1`, or `rich-text/v1`
with `nativeui: invalid capability "..."`, or rejects the `operations` field
with `nativeui: invalid command`.

- **Sortable tables (`table/v1`)**: `MobileSortableTableView` pins column
  headers above a `UITableView`. Sortable headers cycle ascending/descending
  locally with stable tie preservation matching Go's case-sensitive UTF-8
  (`text`) and signed `int64` (`integer`) order without calling a Go action.
  Headers expose sort direction via visible indicators (`↑`/`↓`), VoiceOver
  labels, values, hints, and traits. Disabled rows and busy states block
  sorting, selection, and navigation. Sort order, single-row selection, and
  scroll anchor survive refreshes and Back navigation while the column remains
  sortable and the selected row stays enabled.
- **Collection grids (`grid/v1`)**: `MobileCollectionGridView` renders up to
  128 tiles in a `UICollectionViewCompositionalLayout` whose column count is
  clamped to `1..min(6, columns)` (and at most 2 at accessibility Dynamic Type
  categories) by `MobileGridLayoutMetrics`. Tiles preserve search, filters,
  paging, refresh, selection caps (`Selection.Maximum`), and stable-ID
  reconciliation across reflows while guarding disabled rows, stale indices,
  and busy states.
- **Read-only rich text (`rich-text/v1`)**: `MobileRichTextView` renders up to
  64 literal UTF-8 spans via `NSMutableAttributedString` on a read-only,
  selectable `UITextView` (`isEditable = false`, `isSelectable = true`,
  `dataDetectorTypes = []`) with Dynamic Type font scaling (including bold
  runs and live `preferredContentSizeCategory` updates) and exact UTF-16
  ranges across line breaks and supplementary Unicode characters. Link
  interaction delegates validate strictly through `MobileRichTextLinkGuard`
  (`http`/`https` only via `MobileWebURL`), blocking arbitrary schemes.

Verification for `table/v1`, `grid/v1`, and `rich-text/v1` covers Go
`RenderJSON` wire-key pinning, `nativeui.Runtime` admission, executable Swift
Foundation checks (`controls_collections_test.go`), `inspect` profile
alignment, and optimized iOS simulator dylib compilation. A Mac Catalyst
regression checks that a refresh can replace a preselected grid with a flat
list of 129 rows and that tapping the last row pushes its destination.
Interactive iOS Simulator runs, physical iOS devices, VoiceOver, and Dynamic
Type visual checks are **NOT RUN**.

## Inline composer and revealed-screen refresh

`MobileComposerBar` draws `Screen.Composer` above `view.keyboardLayoutGuide`
on every screen kind. Authoring rules are in
[inline text composer](../../../docs/composer.md). The bar stops input at
`maxLength` UTF-16 units, sends trimmed text through `perform` as a
committing action, and clears the field only when `complete` confirms the
send; a handler validation error keeps the text.

### Pasting an image into a multiline composer

[`Composer.ImagePaste`](../../../docs/composer.md#pasting-an-image) opts a new
draft into the text view's standard **Paste** command. UIKit adds no accessory
and leaves text paste to the system. For an image, the paste delegate holds
the supplied item provider and dispatches the declared action with its values.
The edit menu checks only the system's image-availability flag, so Paste
appears even when a plain text view would omit an image-only selection.
The composer reads no pasteboard content to show the menu. The provider is consumed
once, after Go admits the `clipboard/v1` `read-files` service with ID
`composer_paste_image`.

Inside the provider callback, UIKit reads at most 20 MiB from the verified
regular-file descriptor. ImageIO and the shared media normalizer use that
snapshot for every conversion attempt. The result is one metadata-stripped
PNG or JPEG up to 2048 pixels per side and 1 MiB, named `image.png` or
`image.jpg`. A large PNG can become a JPEG. A changed draft target, disabled
or detached bar, or dismissed screen cancels the pending paste. Include a
stable draft identifier in the values and check it again in the continuation.

`TestUIKitComposerRuntime` checks text selection, direct image paste without a
menu, replaced and growing provider files, large PNGs, HEIC conversion where
available, and stale draft targets.
`TestUIKitComposerImagePasteService` uses a Catalyst scene and Go runtime to
check clipboard admission and dismissal while an item provider is loading.
Cross-app permission prompts and physical-device Photos paste are **NOT RUN**
by these checks.

### Refreshing a revealed screen

Screens without a list, table, form, view, rich text or file preview, but with
component views (plain text screens with images, attachments, progress or
components), re-read the whole screen with v1 `render-screen` instead of
`render-media`, so their title, prompt, actions, text and composer update too.
They do this only when `host.mutationRevision` has moved since they rendered:
on re-appear, on `resumeVisibleReads()`, and after their own inline action.
Without a mutation they keep the old `render-media` image refresh. File
preview screens always keep `render-media`, so their PDF preview resumes.

`host.mutationRevision` moves after an inline action with no navigation
and after a pop, dismiss or [replacement](../../../docs/mobile-runtime.md#leaving-a-completed-form)
returned by a committing action (an `Action` with `commit: true` or a
composer send). A pop, dismiss or replacement from a
non-committing action, such as Cancel, does not move it, so revealed lists
(including `skipRefreshOnAppear` lists), tables, rich text and view trees do
not reload for it. `MobileRevealRefresh` holds both decisions, and
`TestUIKitComposerRuntime` runs them on Mac Catalyst together with send
enabling, accessibility labels, the length limit and clear-on-success.

## Verification and next-time notes

Executable optimized Foundation checks cover real old/new DTO decoding, disabled
option flags, date/time round-trips, stable-ID/max selection, snapshot reorder and
deletion, full-swipe prohibition, route rejection, and metadata bounds/no-input
storage. Query projection checks reject stale selection/row/undo read state and
verify replacement/removal of authoritative undo metadata. The optimized
simulator dylib compile/link catches Swift definite-
initialization and UIKit API errors that `-typecheck` can miss. Run:

```sh
GOWORK=off go test ./cmd/gofastr-native ./render/ios ./nativeui
GOWORK=off go vet ./...
```

November 5 parent acceptance also built/bound/linked/installed/launched the app
on iOS 26.5 and exercised filters, simultaneous selection, row-menu pin,
switch/save, retained tabs and dirty editor text. Empty filters remain in the AX
tree because the empty message is a real cell; background/zero-row footer labels
did not suffice. Public compose/share tab symbols now map to actual SF Symbols.
See [measured acceptance and limits](../../../docs/design/mobile-components.md#verification).
For `number-field/v1`,
`secure-text-field/v1`, `slider/v1`, and `progress/v1`, `controls_collections_test.go`
exercises Go-marshaled Gallery screens in executable Foundation Swift checks.
It also checks byte-distinct secure edits, validation and unknown action
settlement, and preflight rejection of a route that Go refuses after a
capability downgrade. Mac Catalyst tests exercise the UIKit controller and
host preflight, plus localized draft reopening and progress watch pausing
against the Go runtime. The UIKit controls compile and link against the iOS
Simulator SDK with optimization.

Actual native swipes, cold/warm URL delivery past the OS confirmation,
interactive iOS Simulator runs for form controls, progress, sectioned lists
and list reordering, physical iOS devices, VoiceOver (including drag and
Move Up / Move Down), Dynamic Type visual checks, hardware keyboard input,
IME, and rotation are **NOT RUN**. Native Android
is deferred.

### 2026-12-11 — sectioned list decoding and layout

- Scope: UIKit sectioned lists.
- Trigger: an omitted section header failed decoding before empty sections could be filtered.
- Approach: decode the heading as optional and index non-empty sections once per snapshot.
- Evidence: `TestSectionedListAndReorderSwiftContracts` covers omitted and null headers and queries the row count, section and row for 10,000 one-row sections.
- Next time: keep section count and indexed table lookups independent of flattened rows.
- Status: active.

### 2026-12-11 — cold links and Catalyst capability discovery

- Catalyst sampling located the startup fixture timeout in `AVCaptureDevice.default(for:)` during route preflight.
- Keep capability discovery in hello and skip camera discovery when the camera usage description is absent or a scanner fixture supplies live mode.
- Run `TestSectionedListAndReorderSwiftContracts` for legacy and contract declines. Use `TestUIKitReorderKeepsBackOnPushedList` for the pushed navigation item and `TestScannerSwiftContract` for the camera probe guard.

### 2026-11-05 — component and restoration maintenance
- Scope: UIKit components/navigation.
- Trigger: optional typed controls and tab stacks extend an existing editor host.
- Approach: preserve controls, correlate by stable IDs, and persist routes only.
- Evidence: `composer_components_test.go` executes Foundation checks and compiles optimized UIKit.
- Next time: avoid naming a subclass property `tabs`; iOS 18 added `UITabBarController.tabs`.
- Status: active; actual touch/VoiceOver/IME acceptance remains unverified.

### 2026-11-05 — mutation refresh values
- Scope: UIKit collection queries/actions.
- Trigger: a no-navigation mutation removes selected rows and replaces an undo token.
- Approach: read with query keys only; replace authoritative action metadata, then reconcile IDs.
- Evidence: executable `composer_components_test.go` query/undo regression checks.
- Next time: never merge old action values over refreshed `Screen.Values`.
- Status: active; native bulk/undo touch acceptance remains parent-owned.
