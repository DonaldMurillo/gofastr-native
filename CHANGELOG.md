# Changelog

This repository holds two Go modules, tagged separately:

- `github.com/DonaldMurillo/gofastr-native`, tagged `vX.Y.Z`
- `github.com/DonaldMurillo/gofastr-native/tui`, tagged `tui/vX.Y.Z`

## Unreleased

### Changed

- iOS builds without `--profile release`, on the simulator or a device, now
  compile the app's Swift code with `-Onone` instead of `-O`. They build faster
  and run slower. Use `--profile release` on a device to measure performance.
  Release and macOS builds still use `-O`.

## v0.18.0 (2026-12-31)

Full-bleed macOS title-bar chrome across AppKit, Metal GPU and WKWebView,
drag handles and anchored UIKit menu popovers, screen instance and action
request metadata, startup loading preservation across tab restore, form
component flushing on commit, UIKit tab bar hiding on push, image paste and
picture viewer upgrades, terminal list reordering, Android 17 local network
permission and launcher icon generation, and a verified capability parity
matrix. Full-bleed macOS windows were launched and visually inspected across
all three desktop renderers, and UIKit block-editor image paste ran on an iOS
26.5 simulator; mounted UIKit, Android JVM and API compilation, Chromium
WebView, Go and terminal tests ran in CI and local checks. Nothing in this
release has run on a physical phone, and Android changes have not run on an
Android emulator or device. [Status](docs/design/status.md#v0180) lists what
was checked.

### Added

- macOS full-bleed title-bar chrome (`ScreenTheme.FullBleed`,
  `Viewport.Titlebar`, `TitlebarInsets`, `render/desktop.View.FullBleed`):
  extend content into a transparent, hidden macOS title bar across AppKit
  native, Metal GPU and WKWebView, report overlaid title-bar height and
  traffic-light leading clearance, support window dragging and double-click
  zoom/minimize on empty title-bar space, and render `ViewDivider` inside
  `ViewHStack` as a vertical hairline in WebView.
- `nativeui.DragHandle` and `DragSource.HandleID`: designate a drag handle
  inside a draggable node, with UIKit transparent-handle touch delivery and
  scroll yield, and UIKit menu popovers anchored to their triggering views.
- `nativeui.Request.Instance`, `Request.ForAction`, `Request.Refresh` and
  `nativeuitest.Session.Screen`: expose the active screen instance, internal
  action-validation render context and refresh flag to screen handlers and
  tests.
- `nativeui.Composer.DraftKey`, `WithRequiredComposerDraftKey`,
  `Composer.ImagePaste` (`ComposerImagePaste`), `Command.Retaining`,
  `CommandResult.Committed` and `Capabilities.RetainingOpen`: bind unsent
  composer drafts to their destination, accept pasted images in multiline UIKit
  composers, and preserve source screens or confirmed writes across completed
  form replacement and deferred navigation.
- `nativeui.Form.ComponentsFirst` and
  `extension/blockeditor.Document.HideSaveButton`: place mounted form
  components ahead of standard fields and flush component edits before form
  commits and direct composer sends.
- `nativeui.Tab.HideBarOnPush`: hide the UIKit bottom tab bar on screens pushed
  below a tab root.
- `nativeui.CapabilityMatrix`, `CapabilityInfo`, `RealDeviceCapabilities`,
  `VerificationTier` and `CapabilitySpec`: map every built-in capability to its
  implementing renderers and verification tier (`unit`,
  `simulator-or-emulator`, `real-device-required`), cross-checked against
  renderer declarations, with `Pending real-device check` reporting in
  `gofastr-native inspect` text and JSON output.
- `device/network.Status.LocalAccessGranted` and `--android-local-network`:
  request Android 17 local network access from Go and `extension/nearby`.
- Android launcher icon generation from a square PNG (`--icon`) and a drawn
  native share symbol. See [Android icons](docs/android.md#launcher-and-screen-icons).
- `render/tui`: list reordering in the terminal renderer.
- `scripts/pr-review-findings.sh --gate` and upgraded `cmd/mergegate` checking
  paginated active `CHANGES_REQUESTED` reviews across review pages.

### Changed

- Android builds pin the default target API independently of the compile SDK
  and validate the target API against the compile SDK.
- `extension/rtc`: automatic joins bind to the foreground action that requested
  them across Android, UIKit and WebView, and Android WebViews preserve RTC
  signaling request bodies.
- UIKit and Android hold the startup loading screen across tab restoration and
  flush mounted components before form commit and direct composer sends.
- `extension/blockeditor` (UIKit): picture actions sit on the picture, and the
  full-screen viewer keeps its zoom and stays open across ordinary refreshes.
- Internal runtime, validation, renderer frame and CLI packages were split
  along clearer boundaries with enforced coverage floors, complexity baselines,
  upgrade compatibility checks and module advisory scanning in CI.

### Fixed

- UIKit and Android: view-tree announcement toasts, keyboard-anchored toasts,
  horizontal swipe-motion and spacer layout, horizontal drawer auto-close,
  tap-to-close on motion-only nodes, off-axis drag tap cancellation, clearing
  press motion when disabled, and empty-column drop indicators.
- UIKit: transparent `DragHandle` hit-testing and scroll yield, weak capture of
  popover anchor buttons, wrapping long grouped labels beside switches, and
  progress display during slow actions without overwriting the title.
- UIKit: simulator QR fixtures fall back to Core Image decoding when Vision
  barcode detection fails on simulator images.
- `gofastr-native preview`: drain oversized stdout lines without stalling
  startup and report watch setup and device probe failures.
- `nativeui`: keep queued view inputs bound per action, preserve confirmed
  writes through refused replacements and deferred navigation recovery, and
  reject non-finite inputs in service receipts.

## v0.17.0 (2026-12-28)

Card boards, screen sharing in calls, pictures and tables in the block editor,
and files sent straight between devices. The board, `ScrollTo` and `LoadEarlier`
ran in the native gallery on an iPhone 17 simulator. In an app on that
simulator, a picture and a table were added to a document and saved, files were
sent and received, and a call shared the app, without anyone else in the call to
see it. Nothing in this release has run on an Android emulator or a physical
phone. [Status](docs/design/status.md#v0170) lists what was checked.

### Upgrading

- **BREAKING:** `go.mod` requires gofastr v0.103.0. A module that imports this
  one builds with gofastr v0.103.0, whose breaking changes since v0.101.0 are
  a new `FileManager()` method on `desktop.Shell`, for apps with their own
  implementation, and entity event subscribers that no longer inherit the
  writer's context marks, such as `crud.WithServerWrites`. A `BeforeCreate`,
  `BeforeUpdate` or `BeforeDelete` hook's own HTTP status is now answered
  instead of 400 (see gofastr's CHANGELOG and run `gofastr upgrade`). Nothing in
  this repository implements `desktop.Shell`, subscribes to entity events or
  registers these hooks.
- `render/tui` requires `github.com/DonaldMurillo/gofastr-native/tui` v0.16.0.
  Since v0.7.0 only `widget.TextArea` changed: Up on the first line moves the
  cursor to its start and Down on the last line to its end.
- `go.mod` requires cdproto v0.162.7, which removes
  `page.PermissionsPolicyFeatureTools`. A module that imports `browsersim`
  builds with that version, so its own chromedp code must stop using that name.
  Nothing in this repository used it.
- With gofastr v0.103.0, the open tabs of one viewer share one event stream. In
  an app with live data, a live channel's `Join` must decide from the user, the
  tenant and the sign-in session alone, because its answer holds for every tab
  that shares.
- `extension/blockeditor`: code that switches on `ContentBlock.Kind` should treat
  `KindPicture` and `KindTable` like `KindParagraph` unless it shows them. A
  WebView app that sets `Document.PictureSession` must mount
  `blockeditor.WebViewPictureHandler()` at `blockeditor.WebViewPicturePath` for
  `POST`.
- `extension/rtc`: the Android adapter has a third source file,
  `GofastrRTCScreen.java`. Builds that list the extension's sources by hand need
  it.
- `earlierPage`, `dropBefore` and `dropAfter` are reserved value keys on the
  actions that use them.

### Added

- `DropZone.Positions` and `DropAtPositions`: a drop target takes a place among
  its items, shows an insertion line and sends `dropBefore` and `dropAfter`.
  `DropPlacementFrom` and `DropPlacement.Insert` apply it in Go. See
  [Dragging to a place among items](docs/board-drag.md).
- `DragSource.EdgeScroll` and `DragEdgeScroll`: a held drag scrolls the areas
  under it near their edges.
- `DragSource.MoveLabel`, `CancelLabel`, `MoveHint` and `DragMoveLabels`: moving a
  node to any place with VoiceOver, TalkBack or the WebView actions bar.
- `Screen.ScrollTo`: open a screen at a row or node, at the top or the center,
  with an optional highlight. See
  [Opening at an item and keeping the reading place](docs/reading-place.md).
- `Screen.LoadEarlier`: load earlier content once per page when the reader nears
  the top.
- `extension/rtc`: `Session.ScreenShare` lets the person share their screen in a
  call. Native Android shares the whole screen and needs a build with
  `--android-screen-share`, UIKit shares the app itself, and the WebView adapter
  uses `getDisplayMedia`. A screen someone else shares is shown whole and large
  with their name, and can be zoomed. See
  [Screen sharing](docs/rtc.md#screen-sharing).
- `extension/rtc`: `Session.MicrophoneChoice` adds a control that lists
  microphones by name, switches during a call and remembers the choice.
- `extension/rtc`: `MaxScreenShareEdge`, `MaxScreenShareFPS` and
  `MaxScreenShareFrameBytes`.
- `extension/blockeditor`: picture blocks. `RegisterPictures` registers a Go
  loader and an optional uploader for `Document.PictureSession`. With an
  uploader, people add pictures from the photo picker, the camera and paste.
  They are turned the right way up, shrunk to 2048 pixels, sent as JPEG and
  stripped of location data.
- `extension/blockeditor`: table blocks. GitHub style pipe tables show as a grid
  with cells edited in place, and buttons for rows, columns and alignment.
- `extension/blockeditor`: `ParsePicture`, `RenderPicture`, `ParseTable`,
  `RenderTable`, `LoadPicture`, `UploadPicture`, `CancelPicture` and
  `ErrNoPicture`.
- `extension/rtc/files`: send files straight between the devices of a
  `battery/rtc` room over WebRTC data channels, from phone apps, terminal and
  desktop programs, in the format browsers speak. See
  [Sending files straight between devices](docs/rtc-files.md).
- `files.NewHandle` (`device/files`): a handle for a file the app already has on
  disk, for sharing or sending it on without a second copy.
- Gallery screens `/lists/board`, `/lists/history` and `/lists/thread`, and the
  screen "Send a file to a device" in `examples/devicefeatures`.

### Changed

- Every renderer keeps the reading place when a refresh adds or removes rows
  above it or changes their height. A row that moved does not take the reader
  along.
- WebView: `DragSource.HoldDelayMs` is honored for touch. A touch on such a node
  scrolls and a still hold lifts it. A mouse drags after 6 px.
- `extension/blockeditor`: `ParseMarkdown` reports a picture alone in its
  paragraph as `KindPicture` and a pipe table as `KindTable`. Both were
  `KindParagraph`. Their `Text`, and what `RenderMarkdown` stores for them, are
  unchanged.
- `extension/rtc`: the status a phone sends is `{"muted","video","sharing"}`, as
  `battery/rtc` browsers send it. `screen` and `speaking` are gone.
- `extension/rtc`: with `Session.MicrophoneChoice`, on Android 12 and later a call
  with a headset connected names its device with `setCommunicationDevice`.
- WebView: a form whose edits are all undone no longer asks before a reload. It
  can still ask on a screen with components, or while a secure field is filled.

### Fixed

- WebView: the content of a horizontal `ViewScroll` keeps its own width and
  scrolls. It was squeezed to the screen.
- WebView: a `ViewImage` that loaded before the page's scripts ran is shown. It
  stayed a placeholder.
- `gofastr-native preview`: the app's own scripts and styles under
  `/__gofastr/` reach the app. They answered 404, so screens had no styling. A
  phone frame larger than the window is drawn smaller.
- UIKit: alerts, menus and sheets are dark in a dark app and light in a light
  one. They followed the phone's setting instead.
- `extension/rtc`: a call no longer keeps the last picture of someone who turned
  the camera off, and others see the camera again after it is flipped.
- WebView: the lifted copy of a dragged node with a tap flash stays under the
  pointer.
- WebView: a reload no longer asks about a form that was just saved when the
  action did not set `ClearDraft`, except on a screen with components. A reload
  does ask after someone picks another combobox option.
- WebView: when the reply to a save was lost but Go has recorded its result,
  Discard Changes restores what was saved, and the screen's actions work again.

## v0.16.0 (2026-12-23)

Calls you answer or join second now connect. Starting, answering, declining and
joining calls ran in an app on an iPhone 17 Pro simulator, with a terminal app
and Chromium as the other side and WebKit's test microphone and camera. On
Android the same change passed its compile and JVM tests and did not run in an
app. Nothing in this release has run on a physical phone.

### Added

- `rtc.Session.JoinToken` and `rtc.NewJoinToken`: join as soon as the stage
  appears, for a call the person just started or answered with a button in your
  app. They had to tap twice. A token works once, so going back to a call the
  person left does not open the microphone. It is also used up when the app was in
  the background since the tap, and when WebView can't store it. See
  [Joining without a second tap](docs/rtc.md#joining-without-a-second-tap).

- `rtc.Session.Outgoing`: the viewer started this call. While it rings, the stage
  offers Join. Without it, a caller who came back from the background saw "Incoming
  Call" with Answer and Decline.
- Android: compiled extensions can read `ExtensionHost.leftSinceAction()`, whether
  the app was paused after the person's last action.
- WebView: extensions can listen for `gofastr:action` on `document`, sent with each
  action.

### Changed

- The stage says "Ringing…" while the other person has not answered, and "You are
  no longer in this call", "This call has ended" or "This call is full" when the
  room closes the connection. It said "Signaling refused" with a code. The other
  codes say "Sign in again to join this call" or "You cannot join this call". The
  stage releases the microphone and camera then, and when reconnecting gives up,
  not only after Leave.

### Fixed

- iOS and Android: joining a call that someone is already in connects. The app
  opened signaling before its call page had loaded, so the list of people and
  their offers were lost, and the call stayed on "Connecting…". It now waits for
  the page and the microphone, as the WebView adapter does.
- iOS: a view button reacts on all of its background. Taps on its padding did
  nothing.
- iOS: an action that fails no longer blocks the screen. When a handler returned
  a plain error, or an `ActionError` with a code of its own, no button worked
  until the app was restarted. An unknown save still blocks it, as on Android.
- iOS: a failed form scrolls to its message when no field has an error. The message
  is at the form's end and stayed behind the keyboard.
- `extension/blockeditor`: when newer text adds or removes words on both sides of the
  paragraph someone types in, the cursor stays at its word. It moved to a new empty
  paragraph, and what they typed next was saved there. That still happens where the
  place would be a guess, such as a word that is there twice.
- `extension/rtc` on WebView: one failed request no longer ends a call with Go-owned
  signaling. It retries for about ten seconds.
- `extension/rtc/voice`: someone on speakers no longer sends the others the end of
  their own words. The microphone was turned up again before the last sound had
  left the buffers.

## v0.15.0 (2026-12-23)

Voice calls without a WebView and editing in the composer. Editing, sending
without text and the composer header ran in an app on an Android emulator
(API 34) and on an iPhone 17 Pro simulator, there also with files uploading.
Nothing in this release has run on a physical phone. Voice calls ran with a real
microphone and speaker on Windows and with Chromium as the other side. On macOS
the voice tests passed with a real microphone and speaker, without a call. On
Linux `TestSystemAudio` ran with PulseAudio and a null sink.

### Added

- `extension/rtc/voice`: voice calls from a Go program on Windows, macOS and
  Linux, such as a terminal app. It joins the same rooms as `extension/rtc` and
  GoFastr's browser client, uses the default microphone and speaker, and needs
  no C compiler. See [Voice calls without a WebView](docs/rtc.md#voice-calls-without-a-webview).
- `Composer.Edit`: change existing text, such as a sent message, in the composer.
  The unsent draft is set aside and comes back afterwards. Handlers must read
  `nativeui.ComposerEditValueKey` to distinguish an edit from a new message. Go
  refuses an edit the screen no longer shows. `Composer.ValueKey` cannot use
  the reserved edit key. See [Editing existing text](docs/composer.md#editing-existing-text).
- `Composer.AllowEmpty`: send a message that is only attachments. A multiline
  composer refused every send without text.
- UIKit: `ServiceRequest.Handoff` opens the mail and message composers and the
  dialer, as on Android. A host that embeds the renderer has to list `mailto`,
  `sms` and `tel` under `LSApplicationQueriesSchemes`. Generated apps do.

### Changed

- iOS and Android composers count characters the way Go does. An emoji used to
  take two of `MaxLength`. Text over the limit is no longer cut. Send stays off
  until it fits.
- A form refused for its field values says "Check the form and try again." when
  the app gives no message. It said "Check the submitted controls and records."

### Fixed

- iOS and Android: `time.Local` is the phone's time zone. Go leaves it at UTC
  there, so an app showed UTC times and read an entered time as UTC. Importing
  `nativeui` sets it when the process starts. Times from `time.Now()` now carry
  the phone's offset, also in JSON. Send `time.Now().UTC()` where a server
  expects UTC or sorts times as text. See
  [Local time in Go](docs/deviceinfo.md#local-time-in-go).
- iOS: an empty date or time field starts at the phone's date and time when
  someone taps Set. It started at the UTC ones.
- iOS: a refused form scrolls to its first field with an error, above the
  keyboard. The message uses field labels. It showed keys such as `remind_time`.
- Android: a refused form or filter opens what hides a field and scrolls to the
  first error. Toggle, select, combobox, date and time fields show their error,
  which they never did. Text fields show it below the field, not only while
  focused. TalkBack reads the errors with their labels.
- Android and WebView: the error of a field that is not on the screen is added to
  the status line.
- Android: a composer header no longer shows a rectangle in the page background
  behind rounded corners.
- iOS: a screen with composer `AutoScroll` opens at its newest content. It used to
  show the oldest until the push ended.
- iOS Simulator apps built with `--secure-storage` start again. macOS 27.2.1
  refuses to launch an app whose ad hoc signature claims Keychain groups, so the
  simulator now gets the app's entitlements from the executable's
  `__TEXT,__entitlements` section, as it already did for push. Device builds are
  signed as before.

## v0.14.0 (2026-12-22)

### Upgrading

- `RegisterRevisionSave` handlers should accept text that is already stored and
  return its revision, and return `""` when they stored something else than the
  request. Without the first rule, a lost answer still ends in a refused save.
- A revision must not come back for another text. A counter or a time works. With
  a hash of the text, going back to an earlier text now opens the wrong one and
  the next save is refused.
- Register one save session per document and keep it across screens. The editor
  finds unsent text and older documents by `ID` and `SaveSession`. Give every
  signed-in person their own sessions, because signing out clears nothing.
- A `RegisterRevisionSave` handler can be called up to four times for one save
  after failures.
- The WebView page sends a new `base` field, and the native editors add an ID and
  a number to the session. The generated code and the `blockeditor` package handle both, so
  build the app with the `gofastr-native` command from this version.

### Fixed

- UIKit: live updates go on after a sheet or alert closes. They stopped until
  someone left the screen if a read ended while one was open, such as the block
  editor's Add block sheet or the undo alert.
- Block editor: the cursor stays with its word when another device adds or
  removes text before it in the same paragraph or title. It kept its distance
  from the start of the text.
- Block editor: suggestions such as the people to mention stay open when another
  device changes the text. They closed on every change.
- Block editor: newer text shows while the cursor is beside a space or line break
  at either end of the text or in a new empty paragraph. It waited, and typing on then made a save
  from the old revision, which an app may refuse.
- Block editor: a space typed at the end of a heading, list item or quote stays
  while a refresh arrives. It was stored but dropped when the text was read back,
  so the next word joined the last one. Spaces around a block's text are no
  longer stored.
- UIKit block editor: deleting a label such as `@Alice`, or typing over one, can
  be undone. It cleared the undo history.
- UIKit block editor: the line being typed stays in view when something above it
  grows, such as a notice or another device's text.
- Block editor: with `AutoSave`, text whose save failed is tried again by itself,
  after 5 seconds and then after longer waits up to a minute. It waited for the
  next change or refresh, so text typed while a server was down could stay
  unsaved after it came back.
- UIKit block editor: the editor shows the page's background instead of black or
  white, and its toolbar uses the app's tint.
- Block editor: a save that worked but lost its answer no longer makes the
  person's next save look like a conflict. The unconfirmed text goes first, and
  the new text then starts from the revision the handler returns for it.
- Block editor: text the handler merged or changed is no longer overwritten by
  the editor's next save, also when the editor closes during a save. Handlers
  return `""` in that case.
- Block editor: a document with a `Revision` that was read before the last save
  no longer brings back the old text, or lets it be saved over the new one, when
  an editor opens again. That also holds when answers to saves arrive out of order.
- Block editor: a save that arrives late no longer replaces a newer one of the
  same editor or of the one that took its text over.
- Block editor: after a failed save, going back to the old text no longer shows
  "Saved". The failed text may have been stored, so the old one is saved again.
- Block editor: a restored draft is saved from the revision it opened with. A
  refresh with the same stored text moved it to the newer revision, so old edits
  could overwrite newer text.
- Block editor: the last text of a closing editor is kept while the app is
  unreachable, the text is over a limit, or something in front of the save route
  answers instead of the block editor. The next editor of the document with the
  same session takes it over, also when the document has a `Draft`, and a WebView
  page also keeps sending it. Text typed before `AutoSave` is turned off is saved
  too.
- Block editor: when one refresh replaces the paragraph being typed in, the
  cursor goes to the new paragraph most like it. When none is, typing goes into
  an empty paragraph and not into someone else's.
- Block editor: without a `Revision`, new tries of a failed save stop when other
  text arrives, instead of overwriting it.
- WebView block editor: one key press at a label such as `@Alice` changes no more
  than that label. It could delete letters around it. Links survive line breaks,
  undo, cut and paste within the page, Enter at the block limit, and deleting one
  of two equal labels. Backspace beside a label can be undone. Two links with the
  same label stay apart when one is undone or pasted over the other.

### Added

- `blockeditor.CloseAfterLeaving` closes a save session after the editor's last
  text has arrived. Use it when a session ends with its screen.
- Save results have `"unhandled":true` for text that never reached the handler.

### Terminal apps (`tui/v0.14.0`)

- No changes since `tui/v0.13.0`.

### Known limits

- Unsent text is kept in memory only. It is lost when the app or page is closed
  before a save works.
- Text whose save arrives after its session was closed is lost once the document
  opens with a new session.
- Without a `Revision`, pressing Save or leaving still overwrites what others
  saved, and an older document can bring back old text. Give shared text a
  revision.
- With `AutoSave`, a save the handler always refuses is sent again every minute
  while the editor is open.
- When someone else replaces more than half of the paragraph being typed in, the
  cursor moves to an empty paragraph.
- In WebView, input method text started inside a label moves behind it, which ends
  the composition.

See the [block editor guide](docs/blockeditor.md#known-limits) for details.

### Devices and verification

- The Go, Java and WebView tests ran on Windows and Linux. The UIKit tests ran
  on macOS, under Mac Catalyst.
- iPhone 17 Pro simulator, iOS 26.5, on v0.13.0, with an app that edits shared
  documents: `AutoSave`, refused and offline saves, stored links as labels and
  undo. The other faults above were found there. The same app with these fixes
  passed: live updates after sheets, alerts, menus and the share sheet, the
  cursor, suggestions, typed spaces, undoing a deleted label, the line being
  typed, new tries after a failed save, and colors in dark mode. Line breaks at
  the end of a text, spaces in headings, lists and quotes, light mode, and the
  fixes for lost, merged and unsent saves are **NOT RUN** there.
- Android emulator, API 34, with the same app and these fixes: the cursor stays
  with its word, and live updates go on while suggestions are open, behind a
  typed space and in a new empty paragraph. The closing
  suggestions and the waiting text were found there. The fixes for lost, merged
  and unsent saves are **NOT RUN** there.
- WebView labels: 37 cases of typing, deleting, Enter, undo, redo, cut, copy and
  paste were run with real key presses in Chromium and Firefox. In one, Chromium
  redid only the first of two steps, as it does in a plain text field. WebKit is
  **NOT RUN**.
- Physical devices are **NOT RUN**.

## v0.13.0 (2026-12-22)

### Upgrading

- `blockeditorbind.Save` takes the revision as its second argument, and
  `blockeditorbind.Leave` is new. The generated iOS and Android code calls
  both, so build the app with the `gofastr-native` command from the same
  version. Apps that only use the `blockeditor` package need no change.

### Added

- `blockeditor.Document.Revision` names the version of a document's text. An
  open editor with no unsaved changes shows newer text from a refresh, even
  while focused. One with unsaved changes keeps them and shows "Newer version
  available".
- `blockeditor.RegisterRevisionSave` registers a save handler that gets the
  revision the edit started from and returns the new one, so an app can refuse
  to overwrite newer text. `SaveRequest.Revision` and `SaveRevision` carry it.
- `blockeditor.Document.AutoSave` saves a second after the last change, when the
  app goes to the background and when the editor closes. Without it, closing an
  editor still drops unsaved text, and closing it during a save cancels that
  save.
- `blockeditor.Document.Tokens` names links already in the Markdown that show as
  their label, as picked mentions do. They showed as `[@Alice](/person/1)`.
- `SaveRequest.Leaving` marks the save of an editor that has closed. A handler
  that cannot store the text can return it as `blockeditor.Document.Draft`, and
  the editor opens with it as unsaved text.

### Fixed

- UIKit block editor: the suggestion list for `@` and other triggers opens right
  below the block being typed in and scrolls into view. It opened below the last
  block, under the keyboard.
- UIKit: a composable view ends above the keyboard, so its last rows can scroll
  into view while someone types. It ran on behind the keyboard.
- Android: a live refresh no longer gets in the way of a tap or Back. Tapping a
  tab during one could leave the old screen under the new tab's highlight, with
  more taps ignored. Going back during one could bring the closed screen up
  again without a Back button, and the next Back left the app.
- Android block editor: Save and the insert buttons follow the screen's theme.
  On a dark screen with the phone in light mode they were light gray.

### Terminal apps (`tui/v0.13.0`)

- No changes since `tui/v0.12.0`.

### Devices and verification

- The Go, Java and WebView tests ran on Windows and Linux. The UIKit tests
  ran on macOS, under Mac Catalyst.
- iPhone 17 Pro Max simulator, iOS 26.5, with an app that edits shared
  documents: newer text while typing, refused saves, the suggestion list above
  the keyboard, and pages with search, a composer, a form and sheets.
- Android emulator, API 34, with the same app: newer text while typing, refused
  saves, saving after a pause and on leaving, stored links as labels, and taps
  and Back during a stream of live updates.
- `AutoSave` and stored links as labels on an iOS simulator are **NOT RUN**.
- Physical devices are **NOT RUN**.

## v0.12.1 (2026-12-21)

### Fixed

- UIKit: a sheet taller than its limit scrolls. Its text was squashed to fit.
- UIKit: a composable view keeps its scroll position while another screen covers
  it, and a chat left at the newest message returns to the newest message. Both
  came back at the top.
- UIKit: a composable view reads its screen again on return when its own action
  opened the other screen, so a menu that action closed neither
  stays open nor flashes open.
- UIKit: a composable view with live updates opens its screen again when Go
  refuses to watch it, once. It used to read and watch the same retired screen
  in a loop, thousands of requests in a few seconds after a return.
- Android: returning to a screen with live updates no longer leaves "This live
  read belongs to an obsolete screen." on it.
- Android: a view picker's labels follow the screen's theme. On a dark screen
  with the phone in light mode, the unselected ones were black.

### Terminal apps (`tui/v0.12.1`)

- No changes since `tui/v0.12.0`.

### Devices and verification

- The iOS fixes were checked on an iPhone 17 Pro simulator, and the Android
  fixes on API 34 and API 24 emulators, with an app that has a live chat. The
  v0.12.1 status has the results.
- An app with these fixes was installed on a physical iPhone. Opening it there
  is **NOT RUN**, and so is a physical Android phone. A `MaxHeight` list inside a
  full sheet has a Mac Catalyst test and is **NOT RUN** on a simulator.

## v0.12.0 (2026-12-21)

### Upgrading

- **BREAKING:** `go.mod` requires gofastr v0.101.0 and Go 1.27.5. A module
  that imports this one builds with gofastr v0.101.0, whose breaking changes
  include `ui.ActionListItem.Do` renamed to `Action`, typed `ui.DataTable`
  columns, GET `ui.Form`s submitting through the client router, durable OAuth
  state storage, and `X-Forwarded-Proto` honoured only from `TrustedProxies`
  peers (see gofastr's CHANGELOG and run `gofastr upgrade`). Nothing in this
  repository used the renamed or retyped APIs.
- `render/tui` requires `github.com/DonaldMurillo/gofastr-native/tui` v0.7.0.
- `go.mod` requires cdproto v0.162.1, which removes the
  `audits.UserReidentification*` names. A module that imports `browsersim`
  builds with that version, so its own chromedp code must stop using them.
  `browsersim` did not use them.

### Added

- Build App Store IPAs with `build --platform ios-device --profile release` and
  App Store distribution profiles for the app and all bundled extensions.
- Compile iOS app icons from `--icon` with Xcode's asset catalog compiler.
- Override the default iOS privacy manifest with `--ios-privacy-manifest` and
  set the device app's export-compliance declaration with `--ios-non-exempt-encryption`.

### Changed

- Embed a default privacy manifest in iOS app and extension bundles.
- Include Xcode and SDK metadata, the export-compliance Boolean, and iPad
  supported orientations in the device app's `Info.plist`.

### Fixed

- Apps served through `mobilehost` are treated as HTTPS again. gofastr
  v0.101.0 ignores `X-Forwarded-Proto` from a peer outside `TrustedProxies`,
  and the in-memory pipe has no address to list, so the app lost HSTS, the
  `Secure` and `__Host-` CSRF cookie and `handler.IsHTTPS`. The host now
  wraps the server with `framework.App.WrapServer` and marks each request it
  serves as arriving over TLS.
- Native Android: a `Composer.AutoScroll` screen whose `Screen.View` nests a
  vertical `ViewScroll` inside the screen's scroll opens at the newest content.
  The inner scroll is laid out at its full content height and cannot move, so
  the renderer now pins whichever scroll view has content past its height, and
  keeps pinning for 1.5 s while late content lays out, until the reader
  scrolls.
- Native Android: a live `viewPatch` follows the bottom when the reader is near
  it, as a full refresh already did. A reader scrolled up stays put.
- Native Android: a `Sheet` with no background of its own takes its surface
  from the screen theme's canvas instead of the system `colorBackground`, so
  a dark-themed app on a phone in light mode no longer shows a white frame.

### Terminal apps (`tui/v0.12.0`)

- No changes since `tui/v0.11.0`.

### Devices and verification

- The Android fixes were checked by hand on an API 34 emulator with an app
  whose chat screen nests its scroll: opening at the newest message, a live
  message at the bottom, a live message while scrolled up, a send from the
  top, and the sheet surface in light mode. `scripts/android_smoke.py
  --services` passed all 13 checks on the same emulator. API 24 is **NOT RUN**.
- The App Store packaging checks are listed in the v0.12.0 status. Real Apple
  Distribution signing, `altool` validation and App Store Connect upload are
  **NOT RUN**.

## v0.11.0 (2026-12-20)

### Added

- Add `nativeui.IconAdd = "add"` across Go validation and all renderers (UIKit
  SF Symbol `plus`, Android `add`, Desktop Lucide `plus.svg`, GTK
  `list-add-symbolic`, Win32 `0xE710`, macOS `plus`, and WebView SVG).
- Extend `nativeui.ComposerAction` with inline voice-to-text `Dictate`
  (`*ComposerDictation`, streaming inline on UIKit and WebView, with a keyboard
  microphone hint on native Android), native popup `Menu` (`[]ComposerMenuItem`,
  bounded by `MaxComposerMenuItems`), and inline `ActivateTrigger` across Go,
  UIKit, native Android, and WebView so dictation and add-menus stay on the
  active screen without presenting modal sheets.
- Add `nativeui.Result.ComposerInsert` (`*ComposerInsert`) so route actions and
  file/photo continuations can insert plain text or styled inline tokens
  directly into the active screen's `Composer` input.

### Devices and verification

- `TestComposerIconAddDictationMenuAndInsert`, `TestUIKitComposerRuntime` on
  macOS Catalyst, Android `render/android` checks, Linux race tests, and
  WebView browser simtests passed in CI for PR #422.

## v0.10.0 (2026-12-20)

### Added

- Add `Actions map[string]string` to `extension.Component` (alongside
  `Destinations`) and `extension/rtc.BlockWithActions` so mounted component
  extensions can dispatch declared non-committing route actions (such as
  `Navigation{Kind: "pop"}` on `leave_call`/`end_all_call`) across Go, UIKit,
  native Android, and WebView without colliding with `Destinations`.
- Extend `nativeui.Composer` with `Header *View`, composable `Triggers`
  (`nativeui.ComposerTrigger` supporting `popover`, `sheet`, and `action`
  presentations with local `Items` or debounced `QueryAction`, bounded by
  `MaxComposerTriggers`, `MaxComposerTriggerItems`, and
  `MaxComposerTotalTriggerItems`), and styled inline tokens (`TokenLabel`,
  `Tint`, atomic deletion, wire `InsertText` serialization on submit) across
  Go, UIKit, native Android, and WebView.
- Extend `extension/blockeditor` with `BlockWithActions`, composable
  `Document.Triggers`, custom `Document.ToolbarActions` (`TriggerPrefix`,
  `InsertText`, or `Event`), and styled inline tokens with wire `InsertText`
  serialization on save across Go, UIKit, native Android, and WebView.

### Terminal apps (`tui/v0.10.0`)

- Move `widget.TextArea` cursor to end-of-line when pressing `Down` on the last
  line and to start-of-line when pressing `Up` on the first line.

### Devices and verification

- `go run ./internal/release check v0.10.0` checks `go mod tidy -diff`,
  `gofmt -l`, `go vet`, `go test` across every module (`GOWORK=off`),
  `internal/repocheck`, `node --test render/webview/*.test.cjs`, headless
  Chromium `internal/simtest` and `render/webview` browser runs, and dependency
  license compliance.
- Linux CI runs Go unit and race tests across core and extension packages
  (including `nativeui`, `render/webview`, `extension/blockeditor`, and
  `extension/rtc`), Node WebView DOM and adapter tests
  (`render/webview/*.test.cjs`, `extension/blockeditor` `TestWebViewAdapterRuns`
  and `TestWebViewTriggersActionsAndTokens`, and `extension/rtc`
  `TestWebViewAdapterRuns`), and host JVM fixtures for `render/android`,
  `extension/blockeditor` (`TestAndroidCoreOnJVM`), and `extension/rtc`
  (`TestAndroidCoreOnJVM`).
- macOS CI runs desktop GPU checks, AppKit checks, the UIKit Swift compilation
  and Mac Catalyst/Foundation runtime suites (including
  `TestUIKitComposerRuntime`, `TestUIKitFormAndProgressRuntime`, and the
  `view/v1` runtime checks), and the iOS extension simulator compile/link and
  Foundation runtime suites (`extension/blockeditor` and `extension/rtc`).
- Native Android compiles against Android SDK 35
  (`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`, plus
  `TestAndroidAdapterCompilesAgainstSDK` in `extension/blockeditor` and
  `extension/rtc` when `android.jar` is present).
- **NOT RUN** for v0.10.0 — physical Android phone acceptance, full Gallery and
  Notes physical iPhone acceptance (the recorded [physical iPhone results](docs/ios-device-acceptance.md)
  remain at **v0.4.0**), interactive Android emulator walkthroughs exercising
  `Component.Actions`, `Composer.Header`/`Triggers`, or `blockeditor` triggers,
  live WebRTC media and camera/microphone permission prompts, on-device
  keyboard/IME composition, Dynamic Type at accessibility sizes, RTL layout,
  and VoiceOver/TalkBack audits.

## v0.9.0 (2026-12-19)

### Added

- Extend `nativeui.Composer` with `Multiline`, `LeadingActions`, and
  `TrailingActions` (`nativeui.ComposerAction`, up to `nativeui.MaxComposerActions`
  3 per side) plus keyboard-aware and growth-aware bottom scroll pinning across
  UIKit, native Android, and WebView. Multiline composers render an auto-growing
  input (up to ~5 visible lines) inside a `22pt`/`22dp`/`22px` rounded card
  where Return inserts a newline on mobile/touch keyboards while Cmd/Ctrl+Enter
  or the circular `↑` Send button submits, paired with a bottom accessory rail
  for declared non-committing icon actions. Scroll pinning tracks `ViewScroll`
  containers inside `Screen.View` as well as list, table, text, and form scroll
  views so opening the keyboard or growing the composer while near the bottom
  keeps the final message visible above the bar. Desktop GPU, AppKit, Linux
  GTK, Win32, `nativeframe`, and the TUI continue to ignore `Screen.Composer`.
  See `docs/composer.md`.
- Add `nativeui.FieldCombobox` (`Kind: "combobox"`) for searchable
  single-selection form and filter fields backed by bounded `Options` (up to
  `nativeui.MaxComboboxOptions`, 500), with plain-text label/placeholder/option
  validation, optional empty clearing (and required empty acceptance when an
  enabled empty-value option is declared), and native searchable pickers across
  UIKit (inset-grouped modal sheet with live search, checkmark, empty state,
  selection haptic, and optional Clear), native Android (bottom-sheet dialog
  with live search, checkmark, optional Clear selection, and empty state), and
  WebView (`role="combobox"` + `role="listbox"` with live filtering, polite
  live-region match announcements, `ArrowUp`/`ArrowDown`/`Enter`/`Escape`
  keyboard selection, blur/outside-click restoration, optional clear button,
  and a hidden input carrying the committed value; filtering and selection in
  WebView require JavaScript, and without script the form submits only the
  initial hidden value). Desktop GPU, AppKit, Linux GTK, Win32, and the TUI
  (through `nativeframe`) fall back to their `select` picker without live
  search.
- Add `extension/rtc` (`gofastr.rtc/v1`), a compiled WebRTC voice/video call and
  multi-party huddle stage component across UIKit, native Android, and mobile
  WebView speaking GoFastr's `/rtc/signal` protocol. All adapters require an
  explicit user **Answer** or **Join** action before acquiring media or opening
  signaling, keep bearer tokens in Go memory behind opaque `SignalingSession`
  tokens (`RegisterSignaling`, `rtcbind` on native iOS/Android, and
  `WebViewHandler` at `/_rtc/signal` on WebView) with a stdlib RFC 6455
  WebSocket client, isolate native hidden WebRTC engines on the opaque
  `https://rtc.gofastr.local/` origin, release media and signaling fully on
  suspend/background/dispose, enforce bounded queues and reconnects, and expose
  platform accessibility labels and live announcements. Desktop GPU, AppKit,
  Linux GTK, Win32, `nativeframe`, and the TUI do not render it and treat it as
  unsupported with no silent fallback. See `docs/rtc.md`.
- Add `extension/blockeditor` (`gofastr.blockeditor/v1`), a compiled
  Notion-style block rich-text editor component with Markdown round-tripping
  across UIKit, native Android, and mobile WebView. Documents support 11 block
  kinds, read-only mode, `/` slash menus, Markdown shortcuts, Enter splitting,
  and Go-owned saves via opaque `SaveSession` tokens (`RegisterSave`,
  `blockeditorbind` on native iOS/Android, and `WebViewHandler` at
  `/_blockeditor/save` on WebView) with zero URLs or credentials in component
  payloads, duplicate-save guards, generation fencing, and cancellation
  reporting to Go. Desktop GPU, AppKit, Linux GTK, Win32, `nativeframe`, and
  the TUI do not render it and treat it as unsupported with no silent fallback.
  See `docs/blockeditor.md`.
- Add `Screen.Composer` (`nativeui.Composer`), an inline text composer pinned
  to the bottom of a screen that sends trimmed text to a declared route action
  under `ValueKey` (default `"body"`) without navigating away. UIKit, native
  Android and WebView draw it; Desktop GPU, AppKit, Linux GTK, Win32,
  `nativeframe` and the TUI ignore it, so its action is unreachable there.
  `MaxLength` (default `nativeui.DefaultComposerMaxLength`, 2000 code points;
  at most `nativeui.MaxComposerLength`, 8192) is enforced by Go before the
  handler runs and by each renderer's input. Composer actions are committing
  actions. Text is cleared only after Go confirms the send and is kept when the
  handler rejects it. `AutoScroll` follows new content without pulling a
  reader out of history. See `docs/composer.md`.

### Changed

- UIKit, native Android, and WebView form chrome: refine themed input surface
  (`+8%` dark / `-3%` light) and hairline border (`+16%` dark / `-18%` light)
  deltas with `12pt`/`12dp` corner radius. On UIKit, set
  `UIButton.Configuration.cornerStyle = .fixed` so iOS 26 does not render form
  picker buttons as capsules, highlight focused inputs with a `1.5pt` accent
  border, render non-compact form field labels in localized uppercase while
  preserving natural-case `accessibilityLabel` text for VoiceOver, include
  `" (required)"` in required `select` and `combobox` `accessibilityLabel`
  values, reduce non-document multiline minimum height from `120pt` to `100pt`,
  group consecutive compact picker/control fields (`select`, `combobox`,
  `toggle`, `date`, `time`) in non-document forms into a single inset-grouped
  card with `0.5pt` inset dividers, and show draft-recovery unavailable status
  notices only when a form declares a `Draft`. On native Android, `adoptEditor`
  now restores option display labels (rather than raw option value tokens) on
  `select` and `combobox` buttons.
- UIKit: a pop or dismiss returned by a committing action (`commit: true` or a
  composer send) now makes revealed lists, tables, rich text and view trees
  re-read, including lists that skip their appear refresh. Non-committing
  pops and dismissals, such as Cancel, do not. Plain text screens with images,
  attachments, progress or components now re-read the whole screen with
  `render-screen` on re-appear or resume after such a mutation, so their
  title, prompt, actions and text update too; without a mutation they keep the
  image-only refresh, and file preview screens always do.
- UIKit: navigation titles and tab placeholder titles are set when the
  controller is created, so bar titles appear without a flash after layout.

### Fixed

- Make form inputs, composer bars, composable text inputs, and navigation/tab
  chrome honor `Screen.Theme` (`appearance`, `background.solidHex`, and
  `accentHex`) across UIKit, native Android, and WebView:
  - UIKit derives input surfaces and borders from `Screen.Theme` (inferring
    dark/light interface style and keyboard appearance from `solidHex` when
    `appearance` is omitted), adds a placeholder label to multiline form fields
    and a trailing chevron to `select` buttons, resets accent tint when a
    screen has no theme, and prevents modal sheets or offscreen screens from
    mutating shared window or container chrome.
  - Native Android applies `Screen.Theme` across form inputs, `ViewTree`
    `text-input` nodes (preserving themed chrome across mount, patch, and theme
    or night-mode changes), composer bars, scoped modal sheets, and
    theme-derived selected tab pills; uses WCAG relative-luminance contrast for
    `onAccent()` ink; tints RTL-safe relative compound icons; and renders
    borderless prose fields (`title`/`body`/`multiline`) only when
    `form.style == "document"` (matching UIKit).
  - WebView emits validated `data-gfw-themed`, `data-gfw-appearance`, and
    CSP-safe `data-gfw-vstyle` variables (including dark `--color-danger` and
    WCAG-derived `--gfw-composer-send-fg`) and synchronizes them across live
    screen refreshes.
- Pin scroll position on composer keyboard appearance and multiline growth only
  when the reader is already near the bottom (even when `AutoScroll` is set)
  across UIKit, native Android, and WebView: avoid UIKit `keyboardLayoutGuide`
  overlap double-counting and viewport-resize pinning races, and remove Android
  focus-triggered auto-scroll jumps so a reader scrolled up into history stays
  in place.

### Terminal apps (`tui/v0.9.0`)

The terminal library API and behavior are unchanged since `tui/v0.5.0`.

### Devices and verification

- `go run ./internal/release check v0.9.0` checks `go mod tidy -diff`,
  `gofmt -l`, `go vet`, `go test` across every module (`GOWORK=off`),
  `internal/repocheck`, `node --test render/webview/*.test.cjs`, headless
  Chromium `internal/simtest` and `render/webview` browser runs, and dependency
  license compliance.
- Linux CI runs Go unit and race tests across core and extension packages
  (including `nativeui`, `render/webview`, `extension/blockeditor`, and
  `extension/rtc`), Node WebView DOM and adapter tests
  (`render/webview/*.test.cjs`, `extension/blockeditor` `TestWebViewAdapterRuns`,
  and `extension/rtc` `TestWebViewAdapterRuns`), and host JVM fixtures for
  `render/android`, `extension/blockeditor` (`TestAndroidCoreOnJVM`), and
  `extension/rtc` (`TestAndroidCoreOnJVM`).
- macOS CI runs desktop GPU checks, AppKit checks, the UIKit Swift compilation
  and Mac Catalyst/Foundation runtime suites (including
  `TestUIKitComposerRuntime`, `TestUIKitFormAndProgressRuntime`, and the
  `view/v1` runtime checks), and the iOS extension simulator compile/link and
  Foundation runtime suites (`extension/blockeditor` and `extension/rtc`).
- Native Android compiles against Android SDK 35
  (`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`, plus
  `TestAndroidAdapterCompilesAgainstSDK` in `extension/blockeditor` and
  `extension/rtc` when `android.jar` is present).
- **NOT RUN** for v0.9.0 — physical Android phone acceptance, full Gallery and
  Notes physical iPhone acceptance (the recorded [physical iPhone results](docs/ios-device-acceptance.md)
  remain at **v0.4.0**), interactive iOS Simulator and Android emulator
  walkthroughs exercising `Screen.Composer`, `FieldCombobox`, themed form
  chrome, `extension/blockeditor`, or `extension/rtc`, live WebRTC media and
  camera/microphone permission prompts, on-device keyboard/IME composition,
  Dynamic Type at accessibility sizes, RTL layout, and VoiceOver/TalkBack
  audits.

## v0.8.0 (2026-12-18)

### Composable views, gestures, and runtime

- Add `DragSource.HoldDelayMs` (`DragHoldDelay`) and `DragSource.ExtractFromID`
  (`DragExtractFrom`) for press-and-hold drag previews in UIKit and native
  Android. Setting `HoldDelayMs` (50–3000 ms) lifts the drag preview after a
  still hold while preserving quick taps; moving 14 pt/dp before the delay
  cancels the drag for that touch. Setting `ExtractFromID` dims and shrinks
  the referenced node during the drag, restores its own opacity and transform
  afterwards, and on UIKit lifts its image into a circular preview. A missing
  ID is a no-op. On Android a pending lift is cancelled when the node's
  gestures are rebound by a patch or the layout is rebuilt. WebView, desktop
  GPU, and `nativeframe` ignore both fields, and the VoiceOver and TalkBack
  drop actions are unchanged.

- Add `ViewGestures.OnMultiTap`, `MultiTapAction`, and `View.OnMultiTap` for
  simultaneous multi-finger taps (2–4 fingers, defaulting to 2) in UIKit and
  native Android. Multi-finger touchdowns cancel any pending single-finger
  tap or hold without adding latency to ordinary single-finger taps. Beside
  `OnTap` or `OnHold`, enabled nodes expose a VoiceOver or TalkBack custom
  action; a node with only `OnMultiTap` uses default activation instead.
  It also works on `Draggable`, `Motion` and `OnScrub` nodes. Go validates
  `MultiTapAction.LocalMutation` against declared local state. Android plays
  its key-press haptic and ignores `Haptic`. WebView, desktop GPU, and
  `nativeframe` ignore it.

- CI: add `internal/swiftcheck` content-addressed Swift object/SDK module
  caching (`GOFASTR_SWIFT_CACHE`) and parallel executable linking for UIKit,
  AppKit, extension, and CLI Swift tests; parallelize isolated Android JVM and
  UIKit Swift tests with `t.Parallel()`; add `cmd/affected` import-graph
  scoping for pull-request runs; shard `cmd/gofastr-native` CLI tests across
  three Linux runners and split Chromium `internal/simtest`, cross-vet, and
  extension jobs in parallel.

### Terminal apps (`tui/v0.8.0`)

The terminal library API and behavior are unchanged since `tui/v0.5.0`.

### Devices and verification

- `go run ./internal/release check v0.8.0` checks `go mod tidy -diff`,
  `gofmt -l`, `go vet`, `go test` across every module (`GOWORK=off`),
  `internal/repocheck`, `node --test render/webview/*.test.cjs`, headless
  Chromium `internal/simtest` WebView runs, and dependency license compliance.
- macOS CI runs desktop GPU checks, AppKit checks, and the UIKit Swift
  compilation and Catalyst/Foundation runtime suites (including
  `TestUIKitViewPrimitiveControls`, `TestUIKitViewLocalStateAndSequences`,
  `TestUIKitViewPatchAndMotionRoundTrip`, and the `MobileMultiTapTracker`,
  `DragSource.HoldDelayMs`/`ExtractFromID`, `MobileScrollView`, and `OnDraw`
  checks; UIKit touch wiring that cannot synthesize `UITouch` values is checked
  by source contract).
- Native Android compiles against Android SDK 35
  (`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`) and runs the
  Android JVM fixtures in `cmd/gofastr-native` and `render/android` (including
  the `OnMultiTap` and `DragSource.HoldDelayMs`/`ExtractFromID` touch, timer,
  slop, extract/restore, and TalkBack action fixtures).
- **NOT RUN** for v0.8.0 — physical Android phone acceptance, full Gallery and
  Notes physical iPhone acceptance (the recorded [physical iPhone results](docs/ios-device-acceptance.md)
  remain at **v0.4.0**), interactive iOS Simulator and Android emulator
  walkthroughs exercising `OnMultiTap`, `DragSource.HoldDelayMs`,
  `DragSource.ExtractFromID`, or the v0.7.0 `view/v1` gesture suite, IME
  composition checks, and VoiceOver/TalkBack audits.

## v0.7.0 (2026-12-18)

### Composable views, gestures, and runtime

- UIKit and native Android scroll views allow drags to scroll over buttons,
  switches, text fields, and pickers while preserving slider tracking and
  direct drawing (including multi-finger `OnDraw` thresholds on Android).
  Overlay panels enable outer scrolling only when their content overflows and
  reset their scroll offset when shrinking back to fit. On UIKit, center and
  popover panels also use a shape-based path for their default shadow.

- Add `ViewGestures.OnDraw`, `DrawAction`, and `View.OnDraw` for
  multi-stroke drawing in UIKit and native Android. Each finger can draw
  a simultaneous stroke. Once all fingers lift and the commit delay elapses,
  the gesture sends up to eight normalized strokes in lift order and their
  bounding-box center to the registered action. WebView, desktop GPU, and
  `nativeframe` ignore it. Provide a separate accessible control where an
  operation would otherwise require freehand input.
- Add `DrawAction.MinTouches` (0–5). The default (0 or 1) draws per finger.
  Values of 2–5 preserve single-finger input for underlying controls and
  trace one stroke along the fingers' centroid when the threshold is met.

- Fixed: the UIKit service runner opened the barcode scanner (Photos picker
  or live camera) after checking only that the app was not in the
  background, and opened the AR placement screen without any admission
  check. A continuation, legacy dispatch or deferred reply could open them
  without a current foreground user action. Both now require the runner's
  `canPresent` (`admittedAction && isForegroundActive()`), as on Android.
  Otherwise a scan settles as `cancelled` ("Barcode scanning requires a user
  action.") and AR placement settles as `cancelled` ("AR placement requires a
  user action."). AR availability checks are unchanged.
- Fixed: the native Android renderer called the core `scanner/v1` and
  `ar/v1` services without the explicit-action flag, and the barcode and
  ARCore adapters overrode only the three-argument `perform`. A scan could
  open the mode chooser, camera, camera app or image picker, and AR placement
  could open the AR screen, the ARCore install flow or the camera permission
  prompt, without a current foreground user action. The renderer now passes
  `admittedAction && foreground && !disposed` and the owner to both. Without
  an admitted action a scan settles as `cancelled` ("Barcode scanning
  requires a user action.") and AR placement settles as `cancelled` ("AR
  placement requires a user action."). The overloads without the flag count
  as not admitted. AR availability checks are unchanged.
- Fixed: the UIKit media library and HealthKit extensions implemented only
  the `perform` overload without a context, so the protocol default dropped
  the admitted-action context. `pick-media` could present the picker,
  `list-albums` could show the photo library prompt, and health `authorize`
  could show the HealthKit prompt without a current user action. Without an
  admitted action, these now settle as `cancelled` before the picker or
  prompt. `list-albums` still lists albums when access is already granted.
  The overload without a context counts as not admitted.
- CI: the render/ios UIKit Swift checks moved out of the `macOS desktop` job
  into three parallel `macOS UIKit (n/3)` jobs, each running part of the
  same test list with a 25-minute test timeout and a 35-minute job limit. As
  one step they could pass Go's 30-minute test timeout on a slow runner. The
  `macOS desktop` job's limit is now 40 minutes.
- Bring native Android (`render/android`) to parity with UIKit for `view/v1`
  gestures and layout: add `ViewGestures.OnSwipe` (1–4 finger rotation-aware
  swipes, `LocalMutation` scoping, and TalkBack custom actions on enabled
  nodes), `ScrubAction.InstantDrag` and a floating `ScrubGaugeOverlay` (hosted
  on a roomy `FrameLayout` ancestor for compact controls), `DragSource.TapMultiply`
  with floating drag puck and target `DropZone.Banner` preview, `OnTap` +
  `Draggable` coexistence, rotation-aware `findDropZone` hit-testing (preferring
  the topmost/last matching target), 240 ms monotonic-clock post-gesture button
  tap suppression, `ScreenTheme` / `FullBleed` chrome-free view-only hosting
  (including sheet dialogs, live full-bleed refresh toggling, and theme-aware
  toolbar title and `TextInput` ink), positioned `ZStack` `WRAP_CONTENT` sizing,
  cross-axis `HStack`/`VStack` alignment and `SpacerView` sizing, bounded
  `MaxHeight`/`MaxWidth` scroll views, `cover`/`fill` image bounds,
  `AdjustsToFit` display scaling (24 sp+) and single-line truncation,
  `ClipToBounds` rounded clipping, sideways `±90°` container layout, gradient
  card borders, and `"fullscreen"`/`"center"` overlay viewport fill, insets, and
  width caps (`620dp`/`420dp`, `heightShare = 0.9`).
- Fixed: the Android geocoding adapter kept provider fields made only of
  no-break spaces (U+00A0, U+2007, U+202F), because Java's
  `Character.isWhitespace` excludes them. Go's validation trims them, so one
  such field failed the whole completed lookup. The adapter now treats every
  Unicode space as whitespace, and a JVM check covers each rune that Go's
  `unicode.IsSpace` accepts.
- Fixed: the Android media library extension ignored the explicit-action
  flag, so `pick-media` could open the system picker and `list-albums` could
  show a permission prompt without a current foreground user action.
  Without an admitted action, `pick-media` now settles as `cancelled` before
  opening the picker, and `list-albums` settles as `cancelled` instead of
  prompting (it still lists albums when access is already granted).
  `access-status`, `browse-album`, `thumbnail` and `release` are unchanged.
- Fixed: UIKit `view/v1` screens kept live watch off after a view refresh
  was still in flight when the screen disappeared or the app was suspended.
  Those paths now clear the in-flight flag, and the screen reads the view
  again when it returns before the watch resumes.
- Tests: the WebView reduced-motion `fade-out` is sampled in headless
  Chromium to check that it waits for `DelayMs`, and the Android
  reduced-motion `fade-out` (first mount and keyed rebuild) runs on the JVM.
- Fixed: the runtime no longer keeps the `value` of a `Secure`
  `ViewTextInput` in action receipts or continuation receipts, and does not
  pass it to presentation, file or service continuations. Retries are
  matched against an HMAC of the whole submission, keyed per `Runtime`; the
  same hash now covers secure form fields, which used plain SHA-256.
- Fixed: UIKit `view/v1` images are bounded before decoding: `data:` sources
  at 512 KiB, HTTPS downloads at 8 MiB as they stream in, and pixel size by
  the image header (at most 16,384 px a side and 4096 × 4096 pixels, as on
  the desktop). Images decode to at most 4096 px a side. Image requests use an ephemeral session
  with no cookies or URL cache and follow only HTTPS redirects.
- Fixed: text inputs on UIKit, Android, WebView and the desktop GPU renderer
  now accept only what Go's validation does. They drop control characters,
  turn line breaks into spaces in single-line fields, and stop at
  `MaxLength` runes and the new `nativeui.MaxTextInputBytes` (8192 bytes),
  with or without `MaxLength`. An app that echoes `value` back into `Value`
  no longer fails validation. WebView sends `MaxLength` as
  `data-gfw-max-length` instead of `maxlength`. Android secure text inputs
  set `IME_FLAG_NO_PERSONALIZED_LEARNING`.
- Fixed: the desktop GPU renderer refuses a `data:` image whose decoded payload
  is over 512 KiB before decoding it, without relying on `view/v1` validation.
- Tests: `view-patch/v1` guards now have tests that fail when the guard is
  removed. Go covers the `refresh-view` capability check, editor redaction,
  stale replies for editor and protection changes, component-only updates,
  the over-budget full screen, the revision bump on `render-screen`, the
  `DiffView` remount and key rules, and more `ApplyViewPatch` bounds.
  WebView, Android and UIKit check that malformed patches are refused.
  WebView also checks its in-flight reply fences, the zero-revision and
  `pending` cases, and the `ViewMotion` bounds, binding clamp, spring floor,
  `pointercancel` and current-screen checks, including a release with no
  move after the node moved to another screen or the screen navigated. The
  Android JVM fixtures' org.json stub now throws `IndexOutOfBoundsException`
  for a negative `JSONArray.put` index, as Android's org.json does. The macOS
  CI job now runs `TestUIKitViewPatchAndMotionRoundTrip`.
- Tests: secure text inputs are checked as password fields on WebView (script
  builder and `set-value` patch) and Android (input type and IME flag), and
  the image decode bounds on Android (byte cap and `inSampleSize`) and the
  desktop (header side and byte cap) are checked with oversized inputs.
- Add `view/v1` gesture options for
  `ViewGestures.OnSwipe` (`SwipeAction` with directional and 1–4 finger touch
  counts plus VoiceOver and TalkBack actions), `ScrubAction.InstantDrag` (immediate
  touch-drag scrub that preserves quick `OnTap` and automatically hosts the
  floating gauge on a roomy ancestor for compact controls), and
  `DragSource.TapMultiply` (extra-finger taps while dragging increment the drop
  count with live puck/banner badges) in UIKit and native Android. View-tree
  buttons suppress activation during a drag or scrub and for 240 ms after a
  drag, scrub, or swipe.
- Fix `view/v1` controls that sent another control's action after a
  `LocalMutation` re-render. When a control's local change hid it, the
  WebView, native Android and UIKit renderers matched unkeyed children by
  their index among the visible children, so the next unkeyed sibling of
  the same kind took over the hidden control's element or view, with its
  focus. A second Enter, a held Enter's key repeat or a second TalkBack or
  VoiceOver activation then sent the sibling's action, such as a delete.
  These renderers now match an unkeyed child by its index among its unkeyed
  siblings in Go's tree, hidden ones counted: a hidden control's element is
  removed and the sibling keeps its own. Keyed siblings are not counted, so
  Go adding or removing a keyed sibling, such as an error message above a
  text input, still leaves the input its element, focus and unsent text.
  The WebView matches this way in every `view/v1` tree and adopts
  server-rendered elements by index on the first patch; Android and UIKit
  match this way in trees with local state or a sequence, and UIKit's first
  such tree adopts views from a plain tree by index. When the
  removed control had keyboard focus, the WebView moves focus to the view
  container and native Android to the open overlay that held it or to the
  view's root, neither of which has an action. The WebView click,
  Enter/Space, switch `change` and accessibility-hold handlers, the overlay
  dismiss values, and the Android slider commit and picker choice also read
  their action, values and node before the local change runs.
- The macOS CI job's UIKit Swift step now runs
  `TestUIKitViewLocalStateAndSequences` and `TestUIKitViewPrimitiveControls`,
  has its own 35-minute limit, and the job's limit is 55 minutes.
- Fix UIKit `view/v1` decoding stack overflows on arm64 iOS devices:
  `MobileViewNode` now stores its fields behind a pointer-sized copy-on-write
  `Storage` class and decodes non-`children` fields before recursing into
  `children`, keeping worker-thread stack frames well within iOS's 512 KB
  limit.
- Expose StoreKit 2 `JWSRepresentation` (`jwsRepresentation`) on
  `device/iap.Transaction` (bounded to 16,384 bytes in `Request.Accept` and
  omitted when absent) across iOS `purchase`, `entitlements`, `updates`, and
  `subscriptionStatus` responses.
- Improve UIKit `view/v1` iPad and Dynamic Type ergonomics: `"center"` overlays
  now widen their max-width cap from 420pt to 620pt in regular horizontal size
  classes while keeping compact layouts at 420pt, and `applyTypography` scales
  fonts with bounded `UIFontMetrics` (`size >= 36 ? size * 1.15 : min(size * 1.45, 40)`)
  and `adjustsFontForContentSizeCategory = true`.
- Add `ViewGestures.OnScrub` (`ScrubAction`) for press-and-hold vertical
  scrub gauges on `view/v1` nodes, with fluent `OnScrub` and `Scrub*` helpers
  in `nativeui/view_builder.go`. Holding inside an optional horizontal
  `CenterFraction` band arms continuous UI-thread stepping (`Step` / `FastStep`
  clamped to optional `MinValue` / `MaxValue`, bounded to ±1,000,000,000) and
  dispatches a single Go action on release with `"value"` and `"delta"` (or
  `TapHoldAction` when released inside the center deadzone with `delta == 0`).
  UIKit, native Android, and WebView show a floating gauge and live delta
  readout; the desktop GPU and `nativeframe` renderers ignore `OnScrub`.
  VoiceOver, TalkBack, and the WebView actions bar expose `±Step`, `±FastStep`,
  and exact-entry custom actions.
- Fix UIKit `view/v1` style patches, scroll sizing, keyboard dismissal, and
  startup time zone: `MobileInteractiveNodeView.applyStyle` now re-syncs
  gradient, blur, and shadow layer frames on live patches without a bounds
  change; vertical `ScrollView` nodes with `MaxHeight` keep their hug
  constraint 1pt below `UILabel` compression resistance (`749`) so overflowing
  labels scroll instead of compressing while short content still shrinks;
  software keyboards now dismiss on Return/Done, scroll drag, button taps, and
  outside taps; and `GofastrNative.start()` exports `TZ` from the device's
  current `TimeZone` before starting the Go backend.
- Add `view/v1` UI primitives and sizing/clipping tokens across UIKit, Android,
  WebView, and the desktop GPU renderer: `ViewImage`, `ViewTextInput`,
  `ViewSlider`, `ViewPicker`, `ViewGrid` (fixed `Columns` and adaptive
  `MinItemWidth`), `ViewOverlay` (`sheet`, `center`, `popover`, `fullscreen`),
  `AspectRatio`, `WidthFraction`, `HeightFraction`, and `ClipShape`, plus
  `view-patch/v1` ops `set-image`, `set-value`, `set-slider`, `set-picker`,
  and `set-open`.
- Add the copy-on-write fluent Go view builder (`nativeui/view_builder.go`),
  contrast-checked `DesignTokens` (`DarkTokens`, `LightTokens`), and
  `docs/view-authoring.md`, plus fluent local-state and animation-sequence
  helpers (`TapLocal`, `HoldLocal`, `View.WithDismissLocalMutation`,
  `AnimOnComplete`, `AnimOnCompleteAction`, `AnimTriggerKey`,
  `View.AnimateSequence`).
- Add `viewport/v1`. Renderers report the window or screen size in points,
  orientation, width size class, device class and scale in `hello`, `open`
  and a debounced `viewport` command. Screens read it from `Request.Viewport`,
  and `AppEvents.SubscribeViewport` delivers changes. A resize refreshes a
  `view/v1` screen through a view patch in place and leaves editors alone.
  `NormalizeViewport` checks and fills reported values, and
  `App.RenderWithViewport` renders for a given viewport. UIKit, Android,
  WebView and the desktop GPU renderer report it; the WebView server render
  reads it from a cookie.
- Add client-side local state to `view/v1`. A node declares typed values in
  `LocalState`; buttons, switches, pickers, sliders, taps, holds and overlay
  dismissal change them with a `LocalMutation` (toggle, set, increment,
  decrement, cycle), alone or before their Go action; and `Bindings` show
  them as visibility, text templates, checked, selected and open state, and
  active styles. A `"server"` value follows Go when its declared value
  changes; others keep local edits across patches. UIKit, Android, WebView
  and the desktop window resolve the same scopes and keys, and
  `view-patch/v1` adds `set-local-state` and `set-bindings`.
- Add sequenced `view/v1` animations: `ViewAnimation.Sequence` chains up to 16
  steps of scale, rotation, flip, offset and opacity, each with its own curve,
  delay and `OnComplete` mutation, then runs the animation's `OnComplete` and
  `OnCompleteAction`. A `TriggerKey` reruns it when a local value changes.
  With Reduce Motion a sequence ends at once and still runs every completion
  in order. `ViewAnimation` now holds a slice and a map, so compare values
  with `reflect.DeepEqual` instead of `==`.
- Accept Kotlin `.kt` sources in extension `android.sources`, mixed with Java
  and without Gradle. Builds run `kotlinc`, then `javac`, and dex the pinned
  `kotlin-stdlib` 2.1.21. The compiler is `$GOFASTR_KOTLINC`, `kotlinc` on
  `PATH`, or the pinned Kotlin 2.1.21 jars, which builds download from Maven
  Central and check by SHA-256. `gofastr-native kotlin-toolchain` fetches them
  ahead of time. `extension init --android-lang kotlin` writes Kotlin adapters.
- Add `extension check --android`, which compiles Java and Kotlin (`--java`
  stays as the older name), and `extension check --swift`, which type-checks a
  library's Swift against the UIKit renderer on macOS.
- Generate Kotlin data classes with `extension gen --lang kotlin`. `--lang` now
  takes comma lists and defaults to Swift plus the manifest's Android language.
  All three languages now map `[]byte`, `uint`, `uint32`, `uint64`,
  `json.RawMessage`, and string or integer types with constants (as enums).
  Swift skeletons use `MobileAsyncServiceExtensionFactory` and
  `MobileSwiftUIComponentView`.
- Add Swift adapter helpers: `MobileAsyncServiceExtensionFactory` for async
  services, `MobileSwiftUIComponentView` for SwiftUI components,
  `MobileServiceExtensionResult.completed(encodable:)`, and
  `MobileExtensionHost` for appearance, haptics, view identifiers and events.
  On Android, add `Extensions.ServiceResults` and the `ExtensionHost` methods
  `isPermissionGranted`, `launchForResult` and `emitExtensionEvent`.
- Let compiled extensions send events to Go: `AppEvents.SubscribeExtension`
  receives `ExtensionEvent` values that Swift and Android adapters emit.
  Add `extension.TypedService` and `extension.TypedComponent`, which build a
  library's Go callbacks from its request, result and props types.
- Extend extension manifests with `ios.frameworks` and `ios.weakFrameworks`,
  every iOS purpose-string key in `extension.IOSUsageKeys`, and
  `android.queries` and `android.features`, which builds merge into the app.
- Bring Android and WebView `view/v1` accessibility to the UIKit rules. Switches
  are named by their label, `Disabled` nodes send no tap, hold, drag, or snap,
  `Checked` and `AccessibilityHint` reach TalkBack and ARIA, and decorative
  vectors, dividers, and spacers are hidden. Drop targets and snap points become
  TalkBack custom actions on Android and keyboard-reachable buttons on WebView,
  sending the same values as a finger or pointer. WebView no longer nests
  controls inside a `role="button"` node.
- Honor `ExcludeTargetID` and skip disabled drop targets during Android and
  WebView drags, and tint the hovered target. Android restarts or stops
  repeating `view/v1` animations when the animator scale changes on API 33 and
  later. WebView's reduced-motion `fade-out` now waits for its delay.
- Make UIKit `view/v1` nodes VoiceOver-ready: drop targets and snap points become
  custom actions, nodes with nested controls keep those controls reachable, labels
  follow text changes, `Disabled` nodes stop sending taps, and decorative layers
  are hidden. Repeating animations stop or resume when Reduce Motion changes.
- Keep canvas hit-region buttons and keyboard focus across WebView updates, report
  Android canvas nodes as buttons and images, and redraw UIKit and Android canvases
  when the motion setting changes.
- Render composable `view/v1` trees in the GPU desktop window, with incremental
  `view-patch/v1` updates and `ViewMotion` gestures.
- Add `gofastr-native preview` (also `dev --platform preview`): a browser
  preview on 127.0.0.1 with iPhone, Pixel and full-window frames, editable safe
  areas and a light or dark switch. It rebuilds after a change, restarts the app
  and reloads open pages, and shows compiler errors over the last working build.
  It serves WebView bind packages, and native ones through an `InspectApp`
  export, which `init` now generates under the `gofastr_inspect` build tag.
- Cache gomobile and gobind per user, keyed by the Go toolchain and the module
  versions they build from, so mobile and macOS builds stop rebuilding them.
  `GOFASTR_NATIVE_TOOL_CACHE=off` turns the cache off.
- Rewrite generated host sources only when their content changes, so unchanged
  files keep their timestamps, and remove host sources a build no longer uses.
- Add `webhost.Options.Origin` for serving a `nativeui` app on a custom origin.

### Fixed

- `extension/offlinemaps`: the Android adapter now refuses `download` unless
  the renderer admitted it as a current foreground user action. It overrides
  the adapter API 2 `perform` overload that carries the explicit-action flag,
  so a continuation or deferred reply that arrives while the activity is
  resumed settles as `cancelled` with a fixed message and fetches no tiles.
  Direct calls without the flag count as not admitted. The resumed-activity
  check still applies.
- `extension/offlinemaps`: tests cover the admitted-action gate, a cancel
  that arrives after a pack is committed (refused, and the download stays
  completed), a failed tile write that settles with a fixed message and no
  storage path, pack ID or tile coordinate, and the separate messages for
  missing bounds, zoom or `maxBytes` keys. They also cover the earlier
  path-leak, fetch, lifecycle and shared-policy fixes.
- Docs: the offline maps, media library and status docs no longer say that
  adapter API 2 `perform` does not receive the explicit-action flag. The
  offline maps docs also say the Android SDK compile test skips without an
  SDK platform and that the CI log does not show whether it ran.
- Transfers: add checks for the resume and redirect guards that tests did not
  yet hold. A resumed Android download whose `206 Content-Range` starts before
  the staged offset, with no `Content-Length` or earlier total, now has a test
  that it fails instead of being promoted. Android redirect tests now check
  that a redirect to `http://` or to a URL with userinfo opens no second
  connection, and that headers stripped on a cross-origin hop stay stripped
  when the chain returns to the first origin. A new Android test swaps an
  upload source for a symlink out of private storage after enqueue and checks
  that the worker refuses it. A resumed download that gets a `206` with no
  `ETag` or `Last-Modified` and a `Content-Range` total different from the
  checkpoint now has a test on both Android and UIKit that it restarts from
  byte 0 instead of splicing the old prefix onto the new version. So does a
  resumed download whose stored validator is a `Last-Modified` date and that
  gets a `206` with no `ETag`, a different `Last-Modified` and the same total.
  A new Android test checks that a download paused with its whole known total
  staged restarts from byte 0 without `If-Range` instead of requesting a range
  at the end of the file. The UIKit
  Foundation checks now cover cross-origin (host and port) header stripping,
  headers staying stripped when a chain returns to the first origin, refused
  `http://` and userinfo redirect targets (asserted at the adapter's redirect
  decision instead of after a fixed wait), and a resumed download whose
  resource changed. The docs record Android SDK compilation as NOT RUN instead
  of passed.
- Document `device/iap.Transaction.JWSRepresentation` as opaque and unverified
  in Go: send it to the app's server and verify it there before trusting it,
  and do not log or persist it on the device. `docs/iap.md` no longer says the
  API sends no signed data.
- A StoreKit JWS longer than 16,384 bytes no longer fails the whole IAP result.
  The UIKit adapter (`MobileIAPTransaction.wireJWS`) and the Go runtime
  (`iap.Result.DropOversizeJWS`) clear that one transaction's
  `JWSRepresentation`, so a completed purchase still settles and other
  entitlements and updates are kept. `Request.Accept` still rejects an
  oversize JWS, and Play transactions that carry any JWS are still rejected.
- Pin the iPad `"center"` overlay max-width updates from `didMoveToSuperview`,
  `didMoveToWindow` and the size-class branch of `traitCollectionDidChange` in
  `TestUIKitIAPJWSOverlayAndDynamicTypeContracts`, and run that test in the
  macOS CI job.

### Corrections to v0.6.0 notes

The `## v0.6.0` section below is kept as it was tagged. Its "Devices and
verification" section claims runs that no commit, doc, `testdata/` file or CI
job records. Read it with these corrections:

- iOS Simulator (UIKit) runs of `view/v1` layouts, animations, gestures,
  `gofastr.canvas/v1`, keyed reconciliation, `view-patch/v1`, `ViewMotion`
  snap points and receipt reclamation past 64 taps: **NOT RUN** / not
  verified. What ran for UIKit was compilation for the iOS Simulator SDK, with
  no app launched.
- Android emulator (Pixel 5 API 34) runs of the same features: **NOT RUN** /
  not verified. What ran was Go tests. The Android `view/v1` JVM fixtures are
  in `cmd/gofastr-native` (`android_view_tree_test.go`); they skip when no
  `java` is on the runner, and the CI log is not verbose, so it does not show
  whether they ran.
- Chromium WebView preview runs of the same features: **NOT RUN** / not
  verified. What ran was the WebView Node tests (`node --test`) and Go tests
  in `render/webview`.
- iOS Simulator and Android emulator runs of queued view actions during
  settlement: **NOT RUN** / not verified.
- "Go unit, race, and contract tests ... passed in CI" overstates CI. CI ran
  `go test ./...`, `go test -race` on `./device/audio/...` only, and the
  WebView Node tests. The macOS job compiled the UIKit sources
  (`TestComponentsUIKitOptimizedCompiles`) and passed 13 other UIKit Swift
  contract checks, all for earlier features; none of the `view/v1` round-trip
  tests was among them. The CI log does not show whether
  the `render/android` tests that need an Android SDK ran or skipped.
- `docs/design/status.md` at v0.6.0 said Android SDK 36 compilation of
  `extension/transfers` passed locally. Nothing recorded it; it is **NOT RUN**
  (corrected in #386).
- Interactive simulator, emulator, physical-device, VoiceOver and TalkBack runs
  of the v0.6.0 `view/v1` and canvas features remain **NOT RUN**, as
  `docs/design/status.md` said at v0.6.0.

Known issues in v0.6.0 fixed on `main` since and shipped in v0.7.0
include the following. v0.6.0 itself does not have these fixes. Other fixes
to v0.6.0 code are in the entries above. This list does not cover v0.6.0
issues that are still open.

- WebView's reduced-motion `fade-out` hid the node at once and ignored
  `DelayMs`: the reduced-motion rule set `animation: none` and `opacity: 0`,
  and the delay was only an inline `animation-delay` (#371).
- Android `extension/offlinemaps` could start a download without an admitted
  user action (#388).
- A UIKit `view/v1` screen could stop live watch for good when it was covered
  or the app went to the background during a view refresh (#390).
- Android `extension/medialibrary` could open the picker or the permission
  prompt without an admitted user action (#392).
- Android `extension/geocoding` failed a whole lookup when a provider field
  held only no-break spaces (#393).
- UIKit `extension/medialibrary` and `extension/health` could present the
  picker, the photo library prompt or the HealthKit prompt without an
  admitted user action (#394).
- Native Android could start a barcode scan or AR placement without an
  admitted user action (#395).
- Many `view-patch/v1` and `ViewMotion` guards from #366 had no test that
  failed without them (#391). `extension/transfers` resume and redirect
  guards had the same gap (#386). These were test gaps, not behavior changes.

#382, #384 and #385 fix code added after v0.6.0 (StoreKit JWS, `view/v1`
local state, and `view/v1` text inputs and images), so they are not v0.6.0
issues.

Not determined whether v0.6.0 is affected: the UIKit `MobileViewNode` decode
stack overflow on arm64 iOS devices (#383). At v0.6.0 the struct had 27 stored
fields; just before #383 it had 55. The 512 KB stack decode check from #383
has not been run against v0.6.0 (**NOT RUN**).

### Terminal apps (`tui/v0.7.0`)

The terminal library API and behavior are unchanged since `tui/v0.5.0`.

### Devices and verification

- `go run ./internal/release check v0.7.0` checks `go mod tidy -diff`,
  `gofmt -l`, `go vet`, `go test` across every module (`GOWORK=off`),
  `internal/repocheck`, `node --test render/webview/*.test.cjs`, headless
  Chromium `internal/simtest` WebView runs, and dependency license compliance.
- macOS CI runs desktop GPU checks and the split `macOS UIKit (1/3..3/3)`
  Swift compilation and contract/round-trip suites (including
  `TestUIKitViewPrimitiveControls`, `TestUIKitViewLocalStateAndSequences`,
  `TestUIKitViewPatchAndMotionRoundTrip`,
  `TestUIKitIAPJWSOverlayAndDynamicTypeContracts`, and the `MobileScrollView`
  and `OnDraw` Catalyst fixtures).
- Native Android compiles against Android SDK 35
  (`TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings`), runs the Android
  JVM fixtures in `cmd/gofastr-native` and `render/android`, and passed a
  13/13 `scripts/android_smoke.py --services` run on an isolated Android 15
  emulator.
- **NOT RUN** for v0.7.0 — physical Android phone acceptance, full Gallery and
  Notes physical iPhone acceptance (the recorded [physical iPhone results](docs/ios-device-acceptance.md)
  remain at **v0.4.0**), interactive iOS Simulator and Android emulator
  walkthroughs specifically exercising `view/v1` `OnDraw`, `OnScrub`, `OnSwipe`,
  `TapMultiply`, slider/nested-scroll gestures, `view/v1` primitives, and
  `viewport/v1`, IME composition checks, and VoiceOver/TalkBack audits.

## v0.6.0 (2026-12-15)

### Composable views and runtime

- Add Go-authored `view/v1` layout trees, styled controls, animations, and
  compiled component slots (`ViewSlot`) for UIKit, native Android, and WebView.
  Gesture support varies by renderer.
- Add `ViewVector` icons, corner alignment, and layout offsets to `view/v1`, and
  raise the tree limit from 512 to 1024 nodes. UIKit adds live watch for view
  screens, safe-area layout, content-sized scroll regions, directional tap
  guards, simultaneous holds, and drag feedback. UIKit, Android, and WebView
  support press feedback, delayed fade-out, nested scroll-offset restoration,
  and text shadows.
- Add keyed in-place `view/v1` reconciliation, Go-side incremental view-tree
  diffing and `view-patch/v1` (`refresh-view`) patching, and UI-thread
  declarative `ViewMotion` gesture-to-property bindings (`x`, `y`, `both`,
  `press`) with bounds, rubber-banding, velocity-aware spring snap points, and
  cross-node property bindings across UIKit, native Android, and WebView.
- Keep long-lived view screens responsive past 64 actions by reclaiming settled
  plain action receipts in FIFO order while preserving unsettled, editor-commit,
  and foreground-task caps. Refuse recent duplicate request IDs even after their
  replies are reclaimed.
- Queue view inputs made during settlement on UIKit and native Android (bounded
  at 128 entries, fenced against lifecycle and navigation changes), and allow
  simultaneous touches on UIKit view content when `MultiTouch` is enabled.

### Extensions and tooling

- Add `gofastr.canvas/v1` (`extension/canvas`) for layered 2D vector scenes,
  stroke dashes, text and opacity cycles, animation timing controls, and hit
  regions across UIKit, native Android, and WebView.
- Add `gofastr.haptics/v1` (`extension/haptics`) for impact, selection, and
  notification feedback.
- Add `gofastr.qr/v1` (`extension/qr`) for rendering Go-encoded QR codes.
- Add an iOS Bonjour browsing and advertising adapter for `gofastr.nearby/v1`.
- Merge extension `bonjourServices` and allowlisted `usageDescriptions` into
  generated iOS property lists. Apps can set `--ios-bonjour-services` and
  `--ios-local-network-usage`. Camera and microphone access remain controlled
  by the app's own purpose strings.
- Add `gofastr-native extension gen` for generating Swift and Java types from
  Go schemas, with `--check` to detect generated-file drift.

### Terminal apps (`tui/v0.6.0`)

The terminal library API and behavior are unchanged since `tui/v0.5.0`.

### Devices and verification

- iOS Simulator (UIKit), Android emulator (Pixel 5 API 34), and Chromium WebView
  preview runs exercised `view/v1` layouts, animations, gestures, `gofastr.canvas/v1`,
  keyed in-place reconciliation, `view-patch/v1` incremental refreshes, `ViewMotion`
  bindings and snap points, and long-lived action receipt reclamation past 64 taps.
  iOS Simulator (UIKit) and Android emulator runs also exercised queued view
  actions during settlement.
- Go unit, race, and contract tests, `internal/repocheck`, Swift UIKit compile
  and contract checks, Android Java compilation/JVM checks, and WebView tests
  passed in CI.
- **NOT RUN** for v0.6.0 — physical Android phone acceptance, full Gallery and
  Notes physical iPhone acceptance (the recorded [physical iPhone results](docs/ios-device-acceptance.md)
  remain at **v0.4.0**), automated simultaneous multi-finger touch/hold checks
  on iOS Simulator, iOS Bonjour discovery across two physical phones,
  and VoiceOver/TalkBack accessibility audits on `view/v1` and `gofastr.canvas/v1`.

## v0.5.0 (2026-12-13)

### Shared screens and runtime

- UIKit and native Android add [speech processing policies](docs/speech.md#processing-policy)
  for dictation and playback. Check provider and language availability without
  prompting. Set an explicit policy on UIKit. `speech.PreferOnDevice` permits
  network fallback before an utterance starts. `speech.RequireOnDevice`
  returns `unsupported` if the host cannot enforce local processing, including
  on legacy dispatch.
- A completed [contact pick](docs/contacts-services.md) can return
  `nativeui.DraftAppend` to add lines to the latest multiline field without
  changing its saved baseline. Notes appends names and phone numbers once,
  even after WebView completion retries. These lines can persist in drafts.
  Notes shows **Add to calendar** only when the renderer supports the editor.
- [Gallery](docs/component-gallery.md) simplifies its prompts and makes the
  capability matrix searchable by name or ID, including `speech-policy/v1`.
  Filter by support level and open a row to see negotiated operations.
  **Reset demo** clears the simulated unknown save and returns to Controls.
  Real unconfirmed saves still block retries and navigation.
- Committing file imports check for pending or unknown saves both before
  picking and before delivery. After a timeout, the desktop controller can
  check the result again without running the import handler twice.
- [Streamed outgoing file shares](docs/design/device-services.md#streamed-file-sharing-on-windows)
  (`sharing/v1` `stream-files`) let apps share up to four live imported
  `*files.Handle` snapshots (up to 64 MiB combined) off the UI thread on Win32,
  Windows GPU and native Android, with handle-ownership verification, one-shot
  settlement and immediate cleanup on cancellation or revocation.
- [Photos](docs/photos-services.md) adds bounded multi-select mixed photo and
  video picking (`photos/v1` `pick-media`) on native Android and iOS UIKit,
  streaming selected items to private `*files.Handle` snapshots without broad
  library access.
- Foreground [audio route selection](docs/design/status.md) (`audio/v1`
  `select-route`) hands off to the system output picker on native Android
  (API 34+) and iOS UIKit without prompting on discovery.

### CLI and tooling

- Use `--platform android-device` with `doctor`, `build`, `run` and `dev`
  for an [Android phone](docs/running-on-devices.md#run-on-your-android-phone)
  without an emulator. Debug builds can reuse the previous emulator output's
  signing key. The [development loop](docs/developer-workflow.md#develop-on-an-android-phone)
  pins one USB or wireless serial across rebuilds, checkpoint attempts,
  reinstalls and launches. Use `--logs` for logcat or `--screenshot` for
  each launch. If the phone cannot be verified, installation stops.
- [Share a build on the local network](docs/running-on-devices.md#share-builds-on-your-local-network)
  with `share --out`. Serve one APK or IPA by URL and QR code. `--one-time`
  expires the link when the first app download starts. iOS requires trusted
  HTTPS and a provisioning profile that includes the phone.
- Add opt-in build flags for Android Picture-in-Picture
  (`--picture-in-picture`), Android step counter (`--android-steps`), Android
  background location (`--android-background-location`) and iOS UIKit passkeys
  (`--ios-passkeys-rp-id`), and keep `inspect` profiles aligned with all
  renderer capability and operation declarations.

### Phone apps

#### iOS UIKit and WKWebView

- UIKit keeps Back, sort buttons and unchanged rows in place during actions
  and refreshes. Grid selection leaves Back available when idle. Reused
  rows regain drag handles after a read or save. Action sheets expand when
  the last choice would be obscured.
- Dirty editors regain **Leave** after resuming during an animated pop.
  Service replies can update an unsaved draft without replacing newer typing.
- [Bounded folder import](docs/files-services.md#import-a-folder) (`files/v1`
  `folder-import`) and [persistent document bookmarks](docs/files-services.md)
  (`files/v1` `bookmarks`) add descriptor-pinned, off-main-thread folder and
  reopened-document streaming on UIKit with security-scoped resource pairing
  and rollback on cancellation or teardown.
- [Typed clipboard file transfers](docs/design/device-services.md#reading-and-copying-clipboard-files)
  (`clipboard/v1` `read-files` and `write-files`), [mixed photo and video
  picking](docs/media-library.md#core-photosv1-pick-media-android-and-ios-uikit)
  (`photos/v1` `pick-media`), foreground audio route selection (`audio/v1`
  `select-route`), opt-in [WebAuthn passkeys](docs/passkeys.md) (`passkeys/v1`
  `create` and `sign-in` on iOS 16+ via `--ios-passkeys-rp-id`), and local
  reminder inline replies, badge counts and bounded rich image attachments
  (`notifications/v1` `inline-reply`, `badge-count`, `attachment`) are now
  supported on native UIKit.
- The [WKWebView bridge](docs/webview-hosting.md#ios-simulator-verification)
  checks the full origin and main frame before calling Go. Both message
  handlers suspend during provisional navigation and reject stale replies,
  even when a cancelled load leaves the original page visible.

#### Native Android

- [Folder import](docs/files-services.md#import-a-folder) uses the Storage
  Access Framework tree picker when available. It copies up to 32 matching
  files in relative name order to private snapshots. No persistent tree
  grant is kept. An incomplete listing or failed copy discards the batch.
- [Streamed outgoing file shares](docs/design/device-services.md#streamed-file-sharing-on-windows)
  (`sharing/v1` `stream-files`) stream up to four snapshots (64 MiB combined)
  off the main thread through `streambind` and read-only `TransferProvider`
  URIs, detect chooser handoff vs dismissal, and preserve snapshot handle
  ownership across in-place non-form `render-screen` refreshes.
- [Typed clipboard file transfers](docs/design/device-services.md#reading-and-copying-clipboard-files)
  (`clipboard/v1` `read-files`, `write-files`), [mixed photo and video
  picking](docs/media-library.md#core-photosv1-pick-media-android-and-ios-uikit)
  (`photos/v1` `pick-media`), and foreground audio route selection (`audio/v1`
  `select-route`, API 34+) are now supported on native Android.
- [Local reminders](docs/android.md#inline-replies-and-badge-counts) support
  inline replies, per-notification badge counts and bounded rich image
  attachments (`notifications/v1` `inline-reply`, `badge-count`, `attachment`).
  Subscribe through `AppEvents.SubscribeNotificationReplies` at startup for
  warm and cold launches. Launcher and channel settings determine badge
  visibility.
- [Video playback](docs/video.md) adds opt-in Picture-in-Picture
  (`--picture-in-picture`, `video/v1` `picture-in-picture` on API 26+);
  [NFC](docs/nfc.md) adds bounded foreground NDEF tag writes (`nfc/v1`
  `write-ndef` under `--android-nfc`); [motion sensors](docs/motion.md) add
  opt-in foreground step counting (`motion/v1` `steps` via `--android-steps`);
  and [location](docs/location.md) adds opt-in background location updates
  (`location/v1` via `--android-background-location`).
- [Named jobs](docs/background-refresh.md#named-jobs-on-android) isolate
  progress by attempt so a late update cannot overwrite the next periodic
  run. Tests reopen job state in separate JVMs and simulate reboot recovery.

### Desktop apps

#### macOS AppKit

- Add [bounded folder import](docs/files-services.md#import-a-folder)
  (`files/v1` `folder-import`), [persistent document bookmarks](docs/files-services.md)
  (`files/v1` `bookmarks`), and [typed clipboard file transfers](docs/design/device-services.md#reading-and-copying-clipboard-files)
  (`clipboard/v1` `read-files`, `write-files`) with `O_NOFOLLOW` descriptor
  streaming, security-scoped bookmark handling and rollback on teardown.

#### Linux GTK 4

- Fix a crash on GTK 4.14 when navigation replaces tab pages while the
  sidebar is attached. [Attachment cards](docs/design/status.md#gtk-attachment-cards-and-previews)
  now show file metadata, selectable text and bounded JPEG previews in
  panes and sheets. Linked items open details.
- A pane or sheet with `FileDropAction` accepts a [single local file](docs/design/status.md#gtk-file-drops)
  by drag and drop. The copy uses the same size and extension checks as Open.
- `Action.WindowRoute` opens or focuses an [independent window](docs/design/status.md#gtk-secondary-windows)
  with its own navigation, drafts and dialogs. Up to eight secondary windows
  can be open or opening. The app stops when the last window closes.

#### Desktop GPU and Windows

- GPU windows on macOS and Linux now run [screen shortcuts](docs/design/desktop-renderers.md#keyboard-shortcuts-for-screen-actions)
  in the focused pane or sheet. macOS maps Control to Command. GPU shortcuts
  follow the keyboard layout and focused fields get editing shortcuts first.
- Linux GPU adds [folder import](docs/files-services.md#import-a-folder)
  with XDG Desktop Portal FileChooser version 3 or later. The host copies
  matching local files in sorted order and rejects links and special files.
- Windows GPU adds independent secondary windows (`Action.WindowRoute`) with
  per-window navigation, drafts and chooser settlement before disconnect.
- Win32 and Windows GPU add typed [clipboard file transfers](docs/design/device-services.md#reading-and-copying-clipboard-files)
  (`read-files`, `write-files`), [persistent document bookmarks](docs/design/status.md#windows-persistent-document-bookmarks)
  (`files/v1` `bookmarks`), [streamed outgoing file shares](docs/design/status.md#windows-streamed-outgoing-file-shares)
  (`sharing/v1` `stream-files`, up to 64 MiB combined), and Windows OS media
  transport controls (`media-controls/v1` via WinRT System Media Transport
  Controls).
- On Windows, saving a draft now retries a brief sharing conflict during
  file replacement. Cancellation or a persistent lock leaves the previous
  file intact.

### Compiled extensions

The standalone [Trail rides example](examples/customcomponent) packages an
interactive bar chart for UIKit and native Android in its own Go module.
It uses adapter API 2 to update the chart and route selections back to Go.

Seven extensions with Android adapters now also support UIKit.

- [Camera](docs/camera-controls.md) adds AVFoundation preview, zoom, torch,
  focus and exposure controls. A captured still stays in memory for review
  until discard or teardown.
- [Health](docs/health.md) reads steps, heart rate, weight and sleep with
  HealthKit. It requires the entitlement and a read purpose string. HealthKit
  hides read authorization decisions. Writes remain Android-only.
- The [transfers adapter](docs/resumable-transfers.md) uses URLSession and private
  checkpoints for HTTPS transfers. Explicitly resume paused downloads after
  restart. Uploads restart at byte zero. No background job continues the work.
- [Wallet](docs/wallet-payments.md) checks Apple Pay readiness and presents
  PassKit checkout. The host supplies merchant configuration, entitlements
  and a payment authorizer. Go receives processor approval without a
  reusable payment token.
- [Media library](docs/media-library.md) reads PhotoKit albums and items,
  handles limited access and exports bounded JPEG thumbnails. Set
  `--photo-library-usage` for album access. The system picker can stage
  multiple selections without a library grant.
- [Watch companion](docs/watch-companion.md) adds an iOS UIKit
  WatchConnectivity adapter with serialized state publishes, epoch fencing and
  bounded message handling.
- [Car templates](docs/car-templates.md) adds an iOS UIKit CarPlay template
  adapter supporting template stacks, actions and session lifecycle.

### Terminal apps (`tui/v0.5.0`)

The terminal library API and behavior are unchanged. Clipboard tests now
construct local file URLs correctly on Windows. The root module's terminal
renderer tests cover Gallery's searchable capability matrix.

### Devices and verification

- The [physical iPhone results](docs/ios-device-acceptance.md) cover
  **v0.4.0**. Gallery and Notes installed and launched on iOS 27.2.1.
  Gallery also updated in place. Those runs predate the changes above.
- Mounted iOS 26.5 Simulator runs exercised UIKit navigation and refreshes,
  the WKWebView bridge, audio route selection (`select-route`), and system
  Files folder import (`folder-import`). Android 14 (API 34) emulator runs
  exercised streamed outgoing file shares (`stream-files`) including multi-file
  receiver delivery, cancellation and non-form screen refresh. Live macOS
  AppKit runs exercised folder import through the system folder picker. GTK
  tests ran under Xvfb with GTK 4.14.5 and 4.18.6.
- **NOT RUN** for these changes — physical iPhone and Android acceptance,
  phone installs over the local network, live Apple Pay, passkeys, CarPlay,
  WatchConnectivity, NFC tag writes, step counter and background location on
  real hardware, interactive Wayland or X11 file drops and portal dialogs,
  live Windows SMTC and cross-app clipboard paste, and VoiceOver, TalkBack and
  Orca checks.

## v0.4.0 (2026-12-12)

### Upgrading

- **BREAKING:** `go.mod` requires gofastr v0.100.0, which requires
  chromedp v0.24.3 and cdproto v0.161.1. A module that imports
  `browsersim` builds with those versions, so its own chromedp code must
  move to the new API: `chromedp.Do` runs steps, `chromedp.Run` returns
  one value, selectors are typed and protocol commands go through
  `chromedp.Call` (see chromedp's `docs/MIGRATION.md`). `browsersim`
  behaves as before. Chrome now starts over a pipe, so the 60-second
  websocket start allowances are gone, and a visible window keeps its
  phone size.
- The Android SQLite overlay in `build --platform android` accepts
  `modernc.org/libc` v1.80.1, which gofastr v0.100.0 requires. Its new
  syscall entry point, the retry loop of the sleep syscalls, issues only
  `nanosleep` and `clock_nanosleep`, which the overlay passes through
  unchanged.
- Custom iOS `--host-template` hosts must define `SceneDelegate`. The built-in
  UIKit and WKWebView hosts adopt the scene lifecycle to fix launch crashes
  with the iOS 27 SDK. UIKit starts Go before a scene connects so background
  launches can start services, too.
- The shared `render/nativeframe` package now owns the Win32 controller and
  screen mapping. `nativeframe.NewController` takes a `Renderer`, frames carry
  `nativeui.Icon` rather than platform glyphs, and `windows.App` aliases
  `nativeframe.App`.

### Shared screens and runtime

- `nativeui` adds exact decimal fields, secure text excluded from drafts,
  stepped integer sliders, progress indicators and read-only rich text. Lists
  can group rows into sections, display grids and submit adjacent moves by
  stable ID. `Screen.Table` supports sortable columns and row selection.
  UIKit, native Android, WebView, AppKit, GTK 4, Win32 and Windows GPU implement
  these [screen contracts](docs/design/component-contracts.md). The
  [Gallery](docs/component-gallery.md) demonstrates them.
- The `hello` handshake can report individual operations under a capability.
  Check `Contract.OperationSupport` before offering an action. The CLI's
  [inspect profiles](docs/debugging.md#profiles) show assumed capabilities
  and operations, not live device measurements.
- [File services](docs/files-services.md) add streamed Open and Save, private
  `files.Handle` snapshots and ordered multi-import with per-file and total
  limits. Failed batches release all snapshots; the app closes every handle
  it keeps after success. Check `stream`, `multi-import`, `drop` and
  `folder-import` separately. Inline transfers retain the 1 MiB limit.
- `mobilehost.Host.Stop` waits for database connections to close before the
  data directory can be reused. The iOS and macOS web hosts cancel the Go
  request when WebKit stops a streamed response.
- Privacy lock now scrubs protected editor replies across service reauthorization
  and dismisses owned Android presentations immediately, UIKit binds streamed
  file pickers to the action's dispatch generation, and the runtime budgets
  foreground file, presentation, and service settlement before issuing a task so
  terminal results settle cleanly at action-ledger capacity.

### Phone apps

Both native phone renderers deliver foreground and background events through
`nativeui.AppEvents`. Both add streamed multi-file import, bounded PDF
attachment previews and system PDF printing, PNG clipboard operations and
[store review requests](docs/store-review.md). A successful review request
means the OS accepted the handoff, not that a prompt appeared.

#### iOS UIKit

- Read network, device and battery snapshots, speak text and opt into
  foreground dictation with both speech and microphone usage descriptions.
  Hand web links to the system or configure [Universal Links](docs/ios-web-links.md)
  with `--app-link-hosts` for cold and warm launches.
- `--push` adds a 32-entry [APNs inbox](render/ios/docs/services.md#apns-inbox)
  for foreground deliveries and default taps. Read and acknowledge entries
  explicitly. Foreground delivery does not navigate.
- [Calendar](docs/calendar-events.md) adds the prefilled system editor,
  writable calendar discovery and updates and deletion of eligible events.
  Scan an image selected from Photos without requesting camera access.
- [Capture](docs/capture.md#the-uikit-adapter) records bounded foreground video
  with optional AAC audio and location sidecars. [ARKit](docs/ios-ar.md)
  supports a camera-free availability check and single-anchor placement.
- Device builds read signing diagnostics from both output streams. A paired
  iPhone no longer needs a tunnel open before `run`; `devicectl` opens it
  during installation. `doctor` keeps the stricter check. Chord Harp pins
  the CLI as a module tool.

#### Native Android

- [File services](docs/files-services.md) add single-file streams, persistent
  document bookmarks and opt-in multi-page document scanning to PDF.
  Save a bounded photo to the system library on Android 10+. Read plain text
  from the focused clipboard and scan barcodes from a live camera, selected
  image or system camera photo with the compiled barcode adapter.
- [Contacts](docs/contacts-services.md) supports Android 17 picker sessions
  and optional `--contacts` access for expanded and multiple selections on
  older releases. The permission-free picker remains the default. Calendar
  actions can edit in the system UI or opt into provider reads and writes.
- Open app settings, prefill email, SMS or the dialer, browse with Custom Tabs
  and sign in with [OAuth](docs/authentication.md). Opt into [passkeys](docs/passkeys.md)
  on Android 14+ with a fixed relying party. The app verifies WebAuthn results.
- [Play Billing](docs/iap.md) supports non-consumable purchases and
  auto-renewable subscriptions, catalog and base-plan checkout, entitlements,
  local subscription status and explicit acknowledgement after delivery.
- One-shot and repeating local reminders support routed action buttons.
  [Widgets](docs/widgets.md) can expose up to three actions validated against
  the current snapshot. [Named jobs](docs/background-refresh.md#named-jobs-on-android)
  support one-shot and periodic schedules, network and charging constraints,
  cancellation, persisted status, bounded progress and restart reconciliation.
- Listen for network, battery, locale, time zone and thermal changes. Control
  screen orientation, status-bar icons, keep-awake and window brightness.
  [Motion](docs/motion.md) includes accelerometer, gyroscope, compass and
  barometer readings. Opt into [NFC NDEF reads](docs/nfc.md) and foreground
  [Bluetooth LE discovery and GATT](docs/android.md#bluetooth-le-discovery).
- [Maps](docs/maps.md) display configured HTTPS raster tiles, selectable pins,
  optional current position and route overlays. [Geofences](docs/location.md#geofences)
  report entry and exit without requesting background location; do not rely
  on alerts while the app is closed.
- `Screen.Video` adds [foreground playback](docs/video.md) and seeking for
  local files and HTTPS streams. Observe audio routes and interruptions;
  interruption observation requests audio focus. Opt into background audio
  and OS transport controls with `--android-background-audio`.

#### Mobile WebViews

- Trusted WKWebView pages discover browser, network, device, contacts,
  notifications, clipboard and sharing operations plus opt-in calendar and
  location services through the [iOS bridge](docs/webview-hosting.md#ios-native-services).
- The [Android bridge](docs/webview-hosting.md#android-native-snapshots) adds
  network and device snapshots, single-phone contact selection, one-shot
  reminders, text clipboard and sharing, Custom Tabs, external links and app
  settings. Builds fetch pinned AndroidX WebKit dependencies and declare
  notification and boot permissions for reminders.
- Compatible WebViews can [scan barcodes](docs/scanner.md) from selected
  images and live camera frames. Maps use an opt-in same-origin endpoint
  for tiles from one configured provider.

### Desktop apps

- `build` and `run` support `macos`, `windows` and `linux` with native, GPU
  and WebView renderers. Desktop builds go to `dist/desktop/<platform>` and
  reject phone-only and release flags. [Native windows](docs/design/desktop-renderers.md)
  draw shared screens with navigation, forms, draft recovery, search, filters,
  paging, multi-selection, sheets, presentations, app menus and shortcuts.
  Desktop web hosts use WKWebView, WebView2 or WebKitGTK. WebView2 reconnects
  event streams and handles split line endings. WebKitGTK streams server-sent
  events and restricts bridge messages to the main frame.
- Win32, GTK 4 and GPU windows watch visible `Live` lists while idle and
  preserve selection and scrolling on refresh. Disabled edits are refused,
  and disabled select options cannot be newly selected.

#### Windows

- Win32 and Windows GPU support bounded and streamed file dialogs, single-file
  drops, multi-import and [folder import](docs/files-services.md#import-a-folder-on-windows).
  Both show attachment cards and previews, print PDFs and recognize text in
  private images when the required Windows APIs are available.
- Both support text and PNG clipboard, URL handoff, text and file sharing,
  notification-area actions, network and device snapshots, keep-awake and
  foreground speech synthesis. Win32 can open registered routes in secondary
  windows. Destructive-only dialogs no longer select a default, and saving
  the first item keeps its editor open.

#### macOS

- AppKit supports attachment previews, Open and Save As panels, single-file
  streaming and drops, multi-import, PDF preview and printing, text and PNG
  clipboard, URL handoff, text and file sharing, a menu-bar status item and
  secondary windows. Edits made during a pending leave are preserved.
- Stopping AppKit from a worker now disconnects every window exactly once
  before backend shutdown, even while the main thread waits.
- GPU windows support text clipboard and external links. `build --icon`
  generates the Mac app icon from a square PNG.

#### Linux

- The native renderer loads GTK 4.12+ through `purego` without cgo. It offers
  bounded and streamed single-file dialogs, URL handoff and clipboard writes,
  with clipboard reads on Wayland.
- Linux GPU uses X11 and OpenGL. A successful XDG Desktop Portal FileChooser
  probe enables bounded Open and Save, streaming and multi-import. Text
  clipboard and URL handoff depend on available display tools.

#### GPU toolkit

- `desktop.RunScreens` and `desktop.MainScreens` draw `nativeui` apps with
  split and narrow layouts, two-line list rows, attachment cards, toolbar
  icons, scrollable forms and wrapped, pageable text. Fields use the UI font
  by default; `Field.Mono` keeps monospaced text. Read-only fields support
  selection. Scrolling follows focused controls and uncovered Mac windows redraw.
- GPU controls expose accessibility information through NSAccessibility on
  macOS and AT-SPI2 on Linux. Windows fixes include more accurate control bounds.

### Terminal apps (`tui/v0.4.0`)

- The root module's new [terminal adapter](docs/tui-renderer.md), `render/tui`,
  runs `nativeui` screens on the independent `tui` library. It supports tabs,
  keyboard navigation, resizing, split and single-pane layouts, search and
  paging, sectioned lists, sortable tables, rich text, forms, secure fields,
  numeric fields, sliders, progress, drafts, sheets, dialogs and clean disconnect. Grids and
  row reordering are not advertised.
- Clipboard callbacks and bounded OSC 52 writes require explicit opt-in and
  terminal focus. Rebuild older backends that do not recognize renderer `tui`.
  The library itself does not import `nativeui`.

### Compiled extensions

These opt-in extensions ship Android adapters. Some require an app-supplied
provider or host; registering an extension alone does not provide one.

- [Camera controls](docs/camera-controls.md): Camera2 preview with zoom,
  torch, focus and exposure.
- [Health Connect](docs/health.md): per-type authorization and bounded reads
  and writes for steps, heart rate, weight and sleep on Android 14+.
- [USB and serial accessories](docs/usb-accessories.md): filtered discovery,
  foreground permission and bounded bulk transfers.
- [Nearby peers](docs/nearby-peers.md): DNS-SD discovery and advertising.
- [Watch companion](docs/watch-companion.md): state synchronization and an
  acknowledged message inbox over an app-provided transport.
- [Car templates](docs/car-templates.md): bounded template stacks, action
  allowlists and a session inbox with an Android host bridge.
- [Wallet payments](docs/wallet-payments.md): readiness and foreground Google
  Pay requests through an app provider. The backend authorizes the token.
- [Transfers](docs/resumable-transfers.md): resumable HTTPS downloads and
  uploads while the process lives. Retried PUT uploads restart at byte zero.
- [Geocoding](docs/geocoding.md): bounded forward and reverse lookups.
- [Offline maps](docs/offline-maps.md): bounded raster tile-pack storage;
  renderers do not yet consume these packs.
- [Media library](docs/media-library.md): read-only albums, paged items,
  thumbnails and scoped picker staging with opaque IDs.

### Devices and verification

- `build` and `run` record [local build history](docs/running-on-devices.md#the-devices-window-and-build-history).
  Set `GOFASTR_NATIVE_HISTORY=off` to disable it. The CLI and devices companion
  share device discovery. `go run ./cmd/gofastr-devices` now opens one GPU
  app with live device and app lists, compatibility checks, installation,
  launch, logs and removal. Dock launches find Homebrew `adb` on macOS.
- Chord Harp built, signed, installed, launched and played sound on a physical
  iPhone running iOS 27.2.1. The companion also exercised reinstall and launch
  on that phone, an iOS 26.5 simulator and an Android 15/API 35 emulator.
  A fresh starter saved and reopened data on both virtual devices.
- **NOT RUN:** physical Android; complete physical iOS service acceptance,
  including real APNs delivery and provisioned Universal Links; live payment,
  accessory and vehicle integrations; physical printing; interactive terminal
  renderer acceptance; and full VoiceOver, TalkBack, Narrator, NVDA and Orca
  passes. Automated accessibility checks are not screen-reader listening tests.
  See [status](docs/design/status.md) for per-feature evidence and limits.

## v0.3.0 (2026-12-07)

### Phone apps (`gofastr-native`)

#### Added

- `--platform android-device` for `run`, `dev`, `build` and `doctor`. It
  builds the same APK as `android-emu`, but `run` and `dev` install only on an
  attached phone and never boot an emulator. `doctor --platform
  android-device` does not require the emulator or an AVD; it lists attached
  devices and requires a phone that has allowed USB debugging. See
  [Android phones](docs/running-on-devices.md#android-phones). Install and
  launch on a physical phone: NOT RUN; unit tests and dry runs only.
- `share --file <app.apk|app.ipa>` serves one built app to phones on the
  local network: a download page behind a random-token URL, printed with a
  terminal QR code, stopping after `--for` (default 30 minutes). IPAs need
  HTTPS (`--tls-cert`/`--tls-key` or `--base-url`) and get an over-the-air
  install manifest. See
  [Sharing a build over the local network](docs/running-on-devices.md#sharing-a-build-over-the-local-network).
  Download and install on an Android phone and over-the-air install on an
  iPhone: NOT RUN.
- iOS-only `extension/arkit` ARKit component: world tracking, horizontal and
  vertical plane detection, coaching, built-in primitives fixed in space or
  placed by tapping a surface, keyed object navigation, reset, and a gallery
  AR scene. A `GOFASTR_AR_FIXTURE` simulator scene drives XCUITest; device
  tracking and camera permission UX are NOT RUN.
- Native Android adds `ar/v1` and the typed `device/ar` package for checking
  AR availability without the camera and placing one session-local anchor.
  The `--arcore-aar` build flag opts in to the pinned Google ARCore SDK, which
  is subject to the Google APIs and ARCore Additional Terms of Service. See
  [Android AR setup and terms](docs/android-ar.md).
  **NOT RUN:** Place → Cancel on API 34 (ARCore could not open the emulator
  camera), successful emulator plane detection and anchor placement,
  physical-device AR acceptance, and building a combined Firebase + ARCore APK.

#### Changed

- Requires gofastr v0.99.0 and Go 1.27.4. GoFastr v0.99.0's default
  Content-Security-Policy requires Trusted Types, so a page that keeps it
  throws when a script hands a plain string to `innerHTML` or another HTML or
  script sink. The WebView renderer's live refresh now passes the screen
  markup it reads again through the runtime's `gofastr` policy, and
  `internal/repocheck` runs GoFastr's Trusted Types sink check over every
  JavaScript file in the repository. The policy is not widened: no other
  policy name is allowed. Hosts that set their own `ContentSecurityPolicy`
  (`render/webview/webhost`, the Notes screens and Capture examples) send it
  unchanged, without Trusted Types.
- Android `run` and `dev` print the fix for a device adb lists as
  `unauthorized`, `offline` or `no permissions`, and explain the
  install failures with a known cause (signing key mismatch, version
  downgrade, ABI, minimum Android version, install over USB blocked, storage),
  in debug and release builds. With `android-emu`, no `--device` and several
  devices attached, `run` names the one it chose (`android-device` asks for
  `--device` instead).
- `doctor --devices` warns about attached phones adb cannot use and lists a
  booting emulator as booting.
- `gofastr-native` treats SIGTERM (from `timeout`, `kill` or a service
  manager) and SIGHUP (the terminal closed) like Ctrl-C: the running command
  is cancelled and cleans up, and `share` deletes its private copy. A signal
  the process was started ignoring, such as SIGHUP under `nohup`, stays
  ignored. `share` ignores SIGPIPE, so Ctrl-C on `share | tee log` no longer
  kills it before the copy is deleted; when nothing reads its output any
  more, it stops at its next line of output and exits with status 1.
- Native Android photo capture now requests `CAMERA` before launching the
  system camera if the app declares the permission and it is not granted.
  Photo capture in apps that do not declare `CAMERA` does not request it.
- Dependency updates: `pion/webrtc/v4` v4.2.29, `pion/interceptor` v0.1.53,
  and `golang.org/x/image`, `x/mod`, `x/sys` and `x/text`. `chromedp` stays at
  v0.15.1.

Tested with Go tests, the WebView Node tests, iOS simulator UI tests for the
ARKit fixture scene, and Android emulator runs where an entry says so. An
API 30 emulator ran Place → Cancel for Android AR; on API 34 ARCore could not
open the emulator camera. `android-device`, `share` and AR had no physical
phone run: nothing in this release ran on a physical phone.

### Desktop apps (`gofastr-native`)

#### Added

- The `render/desktop` GPU renderer runs on macOS with Metal. Copy, cut,
  paste and select all use Cmd, and the clipboard goes through `pbcopy` and
  `pbpaste`, so no cgo is needed. Call `Run` or `App.Run` from the main
  goroutine. Not on macOS: VoiceOver, the Win32 native controls
  (`Host.NativeControls` returns an error) and a native menu bar. Input
  method (IME) text entry on macOS: NOT RUN. Log Explorer runs on macOS.
  `GOFASTR_DESKTOP_GPU_TEST=1` runs a Metal window check there.
- `desktop.Draw(key, Surface)`: a custom-drawn node that also receives
  pointer press, drag and release events in local coordinates, keeping
  them through a drag that leaves it.
- `desktop.Slider(key, Range)`: a horizontal slider with an optional label,
  step rounding, click and drag, and arrow, Home and End keys. Windows UI
  Automation exposes it with the slider control type; the RangeValue
  pattern is not implemented.
- `View.Animate` redraws every display refresh while true, so paint
  callbacks can follow moving state such as a playhead without rebuilding
  the view.
- `render/desktop/waveform` draws a min/max summary with a playhead as a
  Surface and seeks on press and drag. Eight 55,000-bucket waveforms with a
  moving playhead measured 2.4-2.5 ms p50 and 2.9-3.3 ms p99 Update+Draw CPU
  time per frame at 120 Hz on an Apple silicon Mac
  (`GOFASTR_DESKTOP_GPU_TEST=1 go test ./render/desktop/waveform`).
- `desktop.RunInstrumented` builds on macOS.
- `device/audio/multitrack` plays several 16-bit PCM WAV tracks of one
  recording in sync. The mixer is pure Go and needs no sound device in tests.
  It mixes to stereo float32, keeps tracks in memory as int16 (about 53 MB
  per five-minute stereo track at 44.1 kHz), and pads shorter tracks with
  silence. Gain, mute and solo ramp over 10 ms; play, pause and seek fade
  over 5 ms. `Position` follows an output's `Clock` so a playhead matches
  what is heard. `Peaks` keeps a min/max per 256 frames for waveform drawing.
- `device/audio/multitrack/ebitenout` plays a mixer through Ebitengine audio
  (Core Audio on macOS, WASAPI on Windows, no cgo) and drives its `Position`.
  Ebitengine opens the device once its game loop runs, so audio starts with a
  window. Adds `github.com/ebitengine/oto/v3` (Apache-2.0) and
  `github.com/jfreymuth/pulse` (MIT). A mixer takes one output at a time.
  Windows: NOT RUN.
- `examples/stems/cmd/playstems` plays WAV stems in a small window with
  keyboard transport, mute, solo and gain. `-check 4s` plays muted and
  reports playhead drift against the wall clock.
- `examples/stems/cmd/stems` plays WAV stems in a desktop window: a waveform
  per track with a shared playhead, Mute and Solo checkboxes, a Gain slider,
  and seeking by pressing or dragging a waveform.

#### Internal

- CI vets the root module for macOS and Windows from Linux, runs the audio
  tests under the race detector, and runs `go test ./render/desktop/...` on a
  macOS runner. Dependabot opens weekly updates for Go modules and Actions.

Tested on an Apple silicon Mac: the macOS renderer, Log Explorer, the
waveform benchmark above, `playstems -check 4s` with four 316 s 16-bit stereo
stems (playhead drift -4 ms over 3.4 s), and `stems` drawing four waveforms
with a moving playhead. NOT RUN: any Windows run of the audio output or the
stems examples, listening for clicks on speakers, seeking with a real mouse
in `stems`, VoiceOver, and IME text entry on macOS.

### Terminal apps (`tui`)

- No API changes. Requires `golang.org/x/image` v0.48.0 and
  `golang.org/x/sys` v0.50.0.

## v0.2.0 (2026-12-02)

v0.1.0 was prepared but never tagged, so this is the first release after
v0.0.1 that a module can require. It includes every change listed under
v0.1.0 below.

### Phone apps (`gofastr-native`)

#### Changed (breaking for extension libraries)

- Extension adapters target **adapter API 2**, declared as `"api": 2` in
  `gofastr-native.extension.json`. A manifest without `"api"` (API 1, what
  v0.0.1 generated) is rejected with a message naming the library and the
  supported range, by registration, `extension check` and `build`. See
  "Migrating from API 1" in [the extension API reference](docs/extension-api.md).
- Android extension factories receive `dev.gofastr.nativeui.ExtensionHost`
  instead of `GofastrActivity`. `ExtensionHost` is the supported renderer
  surface: threads, `choose`, `capturePhoto`, permissions, bounded reads,
  documents and appearance. Library Java may live in its own package; name the
  factory (and any Android service) with a qualified class.
- A library that serves a core capability (`photos/v1`, `camera/v1`,
  `scanner/v1`) must list it in the manifest's new `replaces` field.
  `extension/barcode` is now a `service` extension that replaces `scanner/v1`.
- `extension init` derives the Go package from `--out` (or `--package`) and
  the Swift type and Java class from `--name` (`acme.badge/v1` becomes
  `AcmeBadgeV1Component` in Java package `acme.badge.v1`), and refuses a
  module that does not require gofastr-native.
- `internal/browsersim` is now the public `browsersim` package.

#### Added

- `nativeui` plugins. A `nativeui.Plugin` (`Name` and `Init(*Builder)`) adds
  screens, attaches actions, continuations and screen decorations to routes
  it does not own, wraps every action with middleware, runs start and stop
  hooks in dependency order, and selects the native extensions it needs.
  `nativeui.Build` assembles an app from its routes and plugins and reports
  conflicts by owner; `App.Start` and `App.Stop` run the hooks.
  `gofastr-native plugin init` scaffolds a plugin with a test, and apps made
  by `init` list plugins in `screens/plugins.go`. See [plugins](docs/plugins.md).
- `service` extensions: a library adds a device service with a typed, bounded
  JSON request and result, sent with `nativeui.ServiceRequest.Extension` and
  read from `ServiceResult.Extension` after the library's `AcceptService`
  checks it. Adapters for native Android, the WebView and UIKit;
  `extension init --kind service` scaffolds a working time zone and locale
  reader. The UIKit side has not been compiled yet (no macOS run).
- `extension check` checks both the iOS and Android dependency graphs, the
  adapter API version, core capability use, the Swift and Java factory
  declarations and, with Node, the WebView registration. `--java` compiles a
  library's Java against the Android SDK and renderer and reports errors
  against the library's own files.
- `extension/extensiontest.Check`, `extension/extensionlint` and
  `nativeui/nativeuitest` let a library test its contract and its results
  through the real runtime with `go test`.
- `render/webview/webhost` hosts any nativeui app in the WebView renderer, and
  apps made by `init` get a `cmd/preview` command that shows it in Chromium.
- WebView registration errors name the library, its script and the problem.
- `build` stops before compiling when the bind package does not export the
  selected renderer's API and names the renderer it does serve.
- Docs: [writing an extension in your own module](docs/extension-walkthrough.md),
  [the extension API reference](docs/extension-api.md) and
  [publishing an extension](docs/extension-publishing.md).

- Opt-in Android remote push through Firebase Cloud Messaging, built with
  `--push-config` and `--push-libraries` (the owner downloads the pinned
  Firebase libraries with `push-libraries` under Google's terms). It uses the
  same `device/push` contract as iOS APNs: `push.State` gains `Provider`
  (`apns` or `fcm`), and Go rejects a token without one. Android also keeps
  received messages in a private inbox read with `next` and settled with
  `acknowledge`; iOS reports those two operations unsupported. Taps on both
  platforms open the `gofastr.route` payload key. Delivery through Firebase
  servers is NOT RUN.
- iOS-only `extension/maps` MapKit component with keyed pins, callout navigation,
  optional user location, a gallery screen and `--location --location-usage`
  opt-in purpose text.
- The native Android renderer serves `contacts/v1` through the system phone
  or email row picker, without `READ_CONTACTS`: single selection of one
  `phone` or `email` field, with the display name in `GivenName`. Other
  contact requests settle as `unsupported`. Gallery's Device tab has a
  Choose contact demo, and `scripts/android_smoke.py --contacts` drives it on
  an emulator.
- Typed foreground iOS location services in `device/location`: permission
  status, when-in-use authorization, current position and bounded tracking.
  Native builds opt in with `--location --location-usage`; no background
  modes or always-permission prompts are added. The device-features demo
  displays the results. Automated iOS 26.5 simulator UI acceptance covers
  pregranted permission and simulated current/tracking coordinates.
  First-use prompts, physical GPS and physical-device acceptance are NOT RUN.
- Native Android implements the same `device/location` contract and
  `location/v1` capability: status, authorize, current position and bounded
  tracking through `LocationManager`, opted in with `--location`
  (`--location-usage` is optional on Android). The manifest gains coarse and
  fine location only, never background location. Reads are cancelled when the
  activity pauses, except while the permission dialog is showing. SDK compile
  tests cover the adapter; emulator and physical-device runs are NOT RUN.
- Android calendar event editor through `device/calendar` and `calendar/v1`:
  a new `edit` operation opens the system calendar editor prefilled with the
  event. Android supports only `edit`; closing the editor does not confirm
  saving, so the result carries no event identifier. The iOS EventKit
  adapter and the WebView adapter report `edit` as unsupported. Gallery and
  Notes gain "Add to calendar" actions.
- Native Android text-to-speech and single-utterance speech recognition in
  `device/speech`, with `text-to-speech/v1` and `speech-recognition/v1`
  capabilities. Recognition needs `--microphone-usage` and an installed
  recognition provider, and returns one bounded transcript. Both operations
  are cancelled when the app is backgrounded. The runtime refuses speech
  requests from UIKit and WebView renderers. `examples/speech/speechnative`
  demonstrates both. Audible playback and live transcription on a device are
  NOT RUN.
- Snapshot-only device and battery reads in `device/deviceinfo`
  (`deviceinfo/v1`). Native Android implements them with no permission or
  build flag; iOS and WebView return unsupported and do not advertise the
  capability. The device-features demo has a Device and battery screen.
  Physical-device acceptance is NOT RUN.
- Native Android `open-url/v1` service (`ServiceRequest.OpenURL`,
  `device/links`) that hands an HTTP(S) URL to Android's handler, and
  opt-in verified Android App Links through `--app-link-hosts`. Inbound
  links for listed hosts open the matching Go screen. iOS does not
  implement `open-url/v1`. `scripts/android_links_smoke.py` drives them on
  an emulator; live Digital Asset Links verification is NOT RUN.
- Android `scanner/v1` through the opt-in `extension/barcode` adapter. The
  `ServiceRequest.Scan` that opens the iOS camera sheet asks Android for a
  camera photo or a selected image, which Go decodes offline with gozxing
  (MIT, a port of Apache-2.0 ZXing). Android reads QR, Data Matrix, EAN-13,
  EAN-8, UPC-E, Code 128, Code 93, Code 39 and ITF-14; PDF417 and Aztec
  report unsupported. Emulator and hardware acceptance are NOT RUN.
- Android adapter for `device/refresh` background refresh: `--background-refresh`
  now builds for the native Android renderer too. The bound package's
  `BackgroundRefresh` runs from one persisted periodic JobScheduler job, in a
  process with or without an activity. SDK compile and CLI tests pass; an
  Android emulator run of this adapter is NOT RUN.

#### Fixed

- WebView extension components outside a form now sit in the screen's
  side gutter instead of touching the screen edge.
- Java compile errors during `build` name the extension library each copied
  file came from.

#### Internal

- De-duplicated production and test code with no intended behavior change:
  one atomic private-file write and bounded-text predicates shared via
  `internal/privatefile` and `internal/uitext`; one WAV test fixture via
  `internal/fixtures`; one foreground-presented guard in `nativeui`;
  shared Swift helpers in the UIKit renderer (stack-view reconcile,
  stale-instance close, unsupported-capability failure, foreground
  coordinator); a shared bounded stream read and action menu in the
  Android renderer; shared modal-dialog and base64 helpers across the
  WebView renderer's modules; and consolidated Swift-compile, simulator
  and app-boot test harnesses in `render/ios`, `internal/simtest`,
  `examples/notes/notesnative` and `cmd/gofastr-native`.
  Two small deviations: `notesbackup.Stage` now discards its staging
  token when the final directory sync fails (callers already ignored
  it on error), and every executable Swift check in `render/ios` now
  shares one 90-second compile-and-run deadline instead of only the
  reliability check having one.

Tested with Go tests, the WebView Node tests, `javac` against the Android SDK,
Android emulator runs where an entry says so, the iOS 26.5 simulator where an
entry says so, and the Chromium phone simulator. Extension adapters built for
adapter API 2 were checked from a separate module through a native Android
APK build and a Chromium preview. The new UIKit service-extension code has
not been compiled. Nothing in this release ran on a physical phone.

### Terminal apps (`tui`)

- `widget.SurfaceBox` is exported; it was private.

## v0.1.0 (2026-11-18, not tagged)

Prepared but never tagged or published. Its changes first ship in v0.2.0.

### Phone apps (`gofastr-native`)

- `extension/capture` records and streams Android camera video with GPS,
  camera direction and acceleration. The native renderer's adapter runs in a
  foreground service and keeps recording in the background; the WebView
  adapter uses WebCodecs and pauses there. `whip.Publish` streams over WHIP.
  Recordings are split into segment files, with loop recording under a
  storage budget, locks by hand, from the notification or on an impact, and
  recovery of recordings whose process died. Checked on one Android 14
  emulator only. See [video capture](docs/capture.md).
- `examples/capture` exercises capture on both renderers, and
  `examples/dashcam` is a dash cam with loop recording, impact locks and a
  locked clips list.
- Showing or hiding the camera preview during a recording rebuilds the
  camera session, which leaves the recording without frames for 170 to
  250 ms on the emulator. Leaving the app and coming back costs two such
  pauses.
- Compiled extensions can ask for runtime permissions through
  `GofastrActivity.requestExtensionPermissions`. The answer reaches the
  extension even when Android recreates the activity while the dialog is
  open.
- `whip.Publish` adds a dependency on Pion WebRTC (MIT).
- The Android renderer no longer detaches the visible screen on each live
  refresh. Before, a camera preview on a live screen went black because its
  surface was recreated every update.
- `examples/capture` no longer reloads its Recordings screen nonstop: the
  screen's live version now matches the one its watch compares.
- `examples/chordharp` plays on iOS. The UIKit view draws the same grid,
  strumplate and rhythm bar as the Android view, follows the same touch
  rules (momentary pads, Latch, strums that pluck every zone crossed,
  repeating tempo buttons), and plays the Go synthesizer through an audio
  queue. VoiceOver reaches the bar's controls by name and can play the
  pads and strumplate directly. Checked on the iOS 26.5 simulator in
  portrait with one finger. Not yet checked: landscape, multi-touch,
  VoiceOver itself, the sound by ear, and a physical iPhone.


Capture ran on one Android 14 x86-64 emulator with its virtual scene camera
and simulated GPS and sensors, and the WebView adapter also ran in headless
Chromium. Nothing in this release ran on a physical phone or a real camera.
Paths covered by Go tests or code review only: a second Start while the
device still runs a replaced session, a permission answer after the activity
is recreated, storage write failures on the device, and late audio or camera
callbacks. See [video capture](docs/capture.md) for the full list.

### Terminal apps (`tui`)

No changes. Tagged with the phone module, as every release is.

## v0.0.1 (2026-11-08)

The first tagged release of both modules.

### Phone apps (`gofastr-native`)

- `nativeui`: screens, routes and actions defined in Go, with a runtime that
  owns drafts, saves, presentations and paging. Apps write no Swift, Java,
  HTML or CSS.
- Renderers for UIKit (`render/ios`), Android views (`render/android`) and a
  WebView (`render/webview`), all drawing the same definitions.
- Typed device services: audio, files, notifications, photos, secure storage,
  incoming shares, sharing and widgets.
- `extension`: an API for libraries that add a screen component or device
  adapter, with the built-in `media` and `photos` extensions.
- `mobilehost`: runs an existing GoFastr web app inside the phone app over an
  in-memory listener, or as a service-only host with no transport.
- The `gofastr-native` CLI: `doctor`, `init`, `dev`, `build`, `run`,
  `inspect` and `extension`. It builds with the platforms' command-line tools
  (gomobile, aapt2, apksigner, swiftc, codesign), without an Xcode project or
  Gradle. Release builds sign APKs, AABs and IPAs with keys you supply and
  write `release-report.json`.
- Examples: `starter`, `notes`, `gallery`, `devicefeatures` and `chordharp`.
- Requires gofastr v0.96.0.

Tested on the iOS 26.5 simulator, Android emulators and the Chromium phone
simulator. Not yet run on a physical iPhone or Android phone. See
[docs/design/status.md](docs/design/status.md) for what is and is not
verified.

### Terminal apps (`tui`)

- Raw mode and input decoding for Unix and Windows terminals, including
  bracketed paste, mouse, key repeat and a startup capability probe.
- A diffing cell renderer with an image layer (kitty, iTerm2 and Sixel).
- Unicode 17.0.0 grapheme and width tables (`tui/uni`).
- Layout, a retained view tree, focus handling and an app event loop.
- Widgets: text, inputs and text areas, buttons, lists, tables, tabs, scroll
  and split views, dialogs, notifications and images.
- An in-memory VT emulator for tests (`tui/vt`).
- Demos: `tui-demo` and `netmon`.

Tested against the VT emulator and real ptys on macOS. On Windows it builds
and passes vet but has not been run.

### Repository

- `internal/repocheck` runs with `go test ./...` and fails on local paths,
  tool names, credentials, stale release claims, uncredited third-party
  notices and module layout mistakes.
- `go run ./internal/release check vX.Y.Z` checks a release from a fresh clone,
  including dependency licenses. `publish vX.Y.Z` tags both modules from
  `main` after CI passes, pushes the tags, creates the GitHub release and
  checks the module proxy. See [RELEASING.md](RELEASING.md).
- `scripts/hooks/pre-commit` runs the repocheck test before each commit.
- CI on Linux runs tidy, gofmt, vet and tests for each module, and the WebView
  Node tests, on pull requests and pushes to `main`.
