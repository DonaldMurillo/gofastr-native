# Desktop renderers

Status: the macOS, Windows and Linux native renderers (steps 1 to 3),
the macOS, Windows and Linux web hosts, and the GPU window on all three
are built; see
[status](status.md#macos-native-renderer-appkit),
[status](status.md#windows-native-renderer),
[status](status.md#linux-gtk-4-renderer),
[status](status.md#macos-web-host-wkwebview),
[status](status.md#windows-web-host-webview2),
[status](status.md#linux-web-host-webkitgtk) and
[status](status.md#nativeui-screens-in-the-gpu-window).

## Goal

A gofastr-native app runs on the desktop the way it runs on a phone: the
same Go screens, drawn by a renderer the person picks. Each desktop
operating system gets three kinds of renderer:

| Renderer | macOS | Windows | Linux |
|---|---|---|---|
| Native | AppKit (`render/macos`, Swift) | Win32 common controls (`render/windows`, Go) | GTK 4 (`render/linux`, Go) |
| Web | WKWebView | WebView2 | WebKitGTK |
| GPU | `render/desktop` (Metal) | `render/desktop` (DirectX) | `render/desktop` (OpenGL on X11) |

Native comes first. Web and GPU follow once the native renderers show
what the desktop needs from the shared screen model.

## One app definition

Desktop renderers draw `nativeui` screens, the same definitions the iOS
and Android native renderers draw. An app package exposes the functions
the phone hosts already call (`cmd/gofastr-native/scaffolds/app/bind.go.tmpl`):

| Function | Use |
|---|---|
| `Start(dir string) error` | Open the app's storage in `dir` and start its services. |
| `Stop() error` | Stop them. |
| `Root() string` | The first route. |
| `Render(route, values string) (string, error)` | One screen as JSON. |
| `Dispatch(route, action, values string) (string, error)` | Run an action; the result names the next route, a message or an error. |
| `Command(payload string) (string, error)` | The editor, draft and device-service protocol. |

A renderer advertises what it implements in `nativeui.Hello` and declares
every capability it lacks as `unavailable`; a screen that requires one
then fails with the existing unsupported error instead of half-drawing.
Desktop renderers start with navigation, editor, drafts, sheets,
clipboard, open-url and files, and add others one at a time.

The JSON contract does not fork. A desktop need the phone model cannot
express (table columns, a sidebar, menus, keyboard shortcuts, more than
one window) is added to `nativeui` as an optional field in its own small
PR, documented in `component-contracts.md`, and ignored by renderers that
do not use it. No renderer gets private fields.

## macOS: AppKit

`render/macos` is a Swift renderer over AppKit, the counterpart of
`render/ios` over UIKit. It is a separate renderer, not Mac Catalyst: it
uses Mac controls and conventions (toolbar, sidebar, menu bar, keyboard
navigation, multiple windows) rather than iPad ones.

AppKit, not SwiftUI, for the renderer core. The renderer receives a new
screen as JSON after every action and must keep focus, selection, scroll
position and an editor's undo history across it; the UIKit renderer does
this by reconciling views it owns, and AppKit allows the same. SwiftUI
rebuilds views from state and gives less control over first responder,
text editing and large tables (`NSTableView` reuses rows; a long SwiftUI
`List` on macOS does not perform as well). A SwiftUI view can still host
a single component where it is the better fit.

Build, like the iOS pipeline with no Xcode project:

1. `gomobile bind -target=macos` makes the app package an xcframework.
2. `swiftc -target arm64-apple-macos14` compiles the host and
   `render/macos` against it, for this Mac's architecture. A universal
   build (`x86_64` too, joined with `lipo`) comes with release builds.
3. The CLI writes the `.app` bundle and `Info.plist` and signs it ad hoc
   (`codesign -s -`). `run` opens it.

The window follows Apple's Human Interface Guidelines for a Mac app
built around lists, as Mail and Notes are: a sidebar, a list, and the
selected item beside the list rather than pushed over it.

| Screen part | AppKit |
|---|---|
| Window and navigation | `NSSplitViewController` with three columns: sidebar, list, detail. Selecting a row shows its destination in the detail column; a push from the detail goes deeper there, with Back in the toolbar and Cmd-[. A screen without a list takes the whole width. |
| `Title`, `Actions` | Window title and subtitle (`Prompt`) for the list; a large heading for the detail. Unified toolbar whose sections follow the columns. An action with an icon is an SF Symbol button (the label is its tooltip and accessibility name), and so is the primary action; the rest go in a More menu. With `ScreenTheme.FullBleed`, the title bar becomes transparent with hidden title text and no separator, the pane background extends edge-to-edge behind the traffic lights and toolbar while structured pane content starts flush at `safeAreaLayoutGuide.topAnchor` (clearing overlaid controls), and the toolbar switches to `.unifiedCompact` when actions are present or hides when empty. |
| `AppMenu`, `Shortcut` | Synchronizes the top main-window screen's `Screen.AppMenu` groups into `NSApp.mainMenu` alongside the standard App, Edit, Go and Window menus, displaying declared Command / Command+Shift key equivalents. Standard Edit shortcuts (`Cmd+C`, `Cmd+V`, `Cmd+X`, `Cmd+A`, `Cmd+Z`, `Cmd+Shift+Z`) and App/Window shortcuts (`Cmd+Q`, `Cmd+W`, `Cmd+H`, `Cmd+M`) remain preserved. Menu entries and screen shortcuts invoke the same action handler, live editor values, selection, and pending-action guards as clicking the action control, and are blocked while busy, under a sheet or modal alert, during IME marked-text composition, or after window close. |
| `Tabs` | Sidebar: a source list with SF Symbols, the active tab selected |
| `List` | `NSTableView`: row title and detail, row actions in a context menu. Search is a toolbar `NSSearchToolbarItem`; select and switch filters are sections of a Filter menu; Load More under the list reads the next page. A content table allows several rows up to its selection maximum and submits their IDs. Ordinary detail and sheet lists highlight one row for navigation and submit the selection supplied by Go. With `List.Grid` (`grid/v1`), up to 128 equal-width tiles lay out in row-major order, clamping columns to the pane width on resize, with single/multi selection, arrow-key and Home/End focus movement, Return/click activation, and stable-ID focus preservation. Sectioned lists (`sectioned-list/v1`) draw non-selectable `NSTableView` group headers in declared order, omit empty sections, and preserve selection and focus by stable row ID across section reorders and cross-section moves. Reorderable lists (`list-reorder/v1`) show accessible Move Up and Move Down row buttons, context-menu items, and Option+Up / Option+Down shortcuts that disable at boundaries and beside disabled rows and restore focus to the moved row after refresh. |
| `Table` | `NSScrollView` + `NSTableView` with `NSTableHeaderView` and horizontal and vertical scrolling. Sortable column headers cycle ascending and descending local order (`↑` / `↓`) with accessible direction labels for case-sensitive UTF-8 text and signed 64-bit integers. Supports single-row selection synced to screen actions, Return/Enter or double-click row activation, disabled-row refusal, empty-state messaging, and same-route preservation of sort, selection, scroll and focus. |
| `Form` fields | `NSTextField` (text and `number`, preserving raw decimal text for Go validation), `NSSecureTextField` (`secure-text`, masked with Copy and Cut disabled, cleared on form removal, and kept out of drafts and checkpoints), `NSSlider` (`slider`, snapped to `min`/`max`/`step` with a live numeric readout and disabled/busy gating), `NSTextView` (multiline), `NSSwitch`, `NSPopUpButton`, `NSDatePicker` (date, time; an optional one has a checkbox, since a picker always holds a value). Labels end in a colon in a trailing-aligned column (`NSGridView`). A `document` form shows its title and text full width and its `detail` fields in a disclosure section. |
| `Progress` | Horizontal `NSProgressIndicator` above pane content with task label and status/percentage text, supporting determinate and indeterminate states with animation cleanup on unmount. |
| Drafts | The runtime's command protocol as renderer `appkit`: checkpoints 250 ms after typing stops; leaving unsaved changes asks with the form's Keep Draft, Keep Editing and Discard words in a window sheet |
| `Text`, `RichText` | Read-only `NSTextView`. `Screen.RichText` (`rich-text/v1`) renders literal UTF-8 spans with bold system font runs, automatic link detection disabled, unchanged re-bind skipping, and clamped selection preserved across in-place refreshes. |
| Attachments and previews | Native buttons for registered attachment and thumbnail destinations. An owned sheet renders bounded JPEGs, selectable plain-text source, explicit **Preview PDF** rasterized pages with Previous/Next controls (`pdf-preview/v1`, one active preview per window), and file metadata with an explicit fallback for unsupported previews. |
| Sheets and confirmations | A `sheet` navigation is a window sheet (`beginSheet`) with its own stack and bottom buttons, the primary action as default. Presentations are `NSAlert` sheets; an option list is radio buttons or checkboxes. |
| File actions | A screen action can request one file or multiple files through `NSOpenPanel`, or export through `NSSavePanel`. The panel and cancellable stream copy sheet attach to the window or app sheet that owns the action. A screen with `FileDropAction` also accepts a single local regular file dropped onto the active front pane or modal sheet. |
| Menu-bar item | An `NSStatusItem` titled and labeled with the app name offers **Show**, the active front pane's Go screen actions (using `NotificationAreaMenu` when declared or projecting `Screen.Actions` with primary actions first, respecting `disabled` and capped at 32), and **Close**. |

Same-list refreshes preserve selection and keyboard focus by stable row ID
when another row's detail is open. AppKit's Move Up and Move Down menu items
apply only to the list instance and adjacent row shown when the menu opened.
Reopen the menu after a refresh changes the instance or the move.

The generated AppKit host advertises `files/v1` for bounded picks and
exports up to 1 MiB, `stream` for single-file imports and exports,
`drop` for pane drops when negotiated with Go, and
`multi-import` for multi-file imports of up to 32 files.
The user opens the panel through a Go-defined action. The renderer uses
the opaque admission from `complete`, performs coordinated file I/O on
a worker, submits one accepted `file-result`, and observes settlement
with `complete`. A small pick carries a filename, media type and bytes.
A streamed pick or drop yields an owned Go handle, a multi-file pick yields
ordered handles in `FileResult.Handles` after every selected file copies
cleanly, and Save As reports its outcome. Multi-file import rejects
over-limit or invalid selections whole, revokes the transfer on owner
loss before settlement, and keeps unsaved drafts and focus in place on
outcome-only results. Export leaves the editor and draft open. See
[typed file services](../files-services.md#stream-a-file).

Drop admission rejects multi-item drags, non-file URLs, directories,
symlinks, Finder aliases, special files, disallowed extensions, oversized
files, busy states, and blocked windows before starting a stream.

Use `nativeui.ServiceRequest.Clipboard` and `.OpenURL` from a registered
AppKit action. The renderer advertises `clipboard/v1` with `read`, `write`,
`read-image`, and `write-image`, and `open-url/v1` with `open`. An empty text
clipboard write clears the system pasteboard; image writes validate bounded
PNGs (up to 1 MiB and 2048 pixels per side) before clearing `NSPasteboard`,
and image reads are PNG-only (`public.png`), returning `unsupported` for TIFF
or other non-PNG formats (`NSPasteboard.data(forType: .png)` loads the
pasteboard item before checking the 1 MiB bound). The adapter starts the OS
operation after Go admits it for the current window or app sheet (requiring a
foreground window for image clipboard access). It submits the result with the
live editor buffer and retains the editor and its selection for an outcome-only
continuation. AppKit's Edit menu still routes Cut, Copy and Paste to the
first responder. See [typed device services](device-services.md#appkit-clipboard-and-external-links).

An AppKit action can share text and bounded documents through
`nativeui.ServiceRequest.Share` and `sharing/v1` operations `text` and `files`.
Go admission precedes the system chooser, which belongs to the originating pane
in the foreground window or app sheet. Up to four files totaling 1 MiB (with
optional text and subject) are validated, staged in a private temporary
directory, and deleted as soon as the sharing service finishes, fails, cancels,
times out or loses its owner. The typed result reports provider handoff,
cancellation or failure. Outcome-only responses preserve the editor, selection
and focus. See [AppKit text sharing](device-services.md#appkit-text-sharing) and
[AppKit file sharing](device-services.md#appkit-file-sharing).

An AppKit action can print a bounded local PDF through
`nativeui.ServiceRequest.Print` and `print/v1` operation `pdf`. After Go admits
a non-committing action, the adapter validates the canonical leaf filename,
`application/pdf` media type, 1 MiB decoded byte ceiling, `%PDF-` signature,
and in-memory `PDFDocument` (refusing encrypted, locked, zero-page, >64-page,
and >16,384-point pages) before building an `NSPrintOperation` sheet attached
to the foreground window or app sheet. Background owners settle as `denied`,
concurrent requests fail without disturbing an active sheet, and owner loss
cancels the sheet and settles once as `cancelled`. Print outcomes preserve the
mounted editor, live draft, selection, and pane focus. See
[Print a PDF on macOS (AppKit)](../files-services.md#print-a-pdf-on-macos-appkit).

AppKit renders the direct screen media fields and advertises the compiled
`gofastr.media/v1` adapter through the component handshake. A component
card activates its registered event. Opening a card checkpoints a dirty
editor and attaches a preview sheet to the originating window or app
sheet. The preview runs its screen's Go actions. Closing it returns to
the mounted pane and restores focus. A media refresh uses the original
screen instance and updates the media section in place.

Image previews use bounded JPEG data, plain-text previews show up to 16 KiB
of selectable UTF-8, and PDF previews (`pdf-preview/v1`) wait for an explicit
**Preview PDF** click before parsing and rasterizing one in-memory page at a
time with `PDFKit` off the main thread from `FilePreview.PDF` (shared bounds:
up to 1 MiB, source pages up to 16,384 pt per edge, logical target up to
768 pt per edge, output bitmaps up to 2,048 px per edge, 10-second page
deadline; plus an AppKit-specific 1,000-page cap). At most one PDF preview
per renderer/window stays active at a time, cancelling and clearing any prior
viewer before starting a new one. Static bitmaps avoid running PDF JavaScript
or interactive annotations/links, keyboard page navigation acts only when
focus is inside the viewer, encrypted or password-locked PDFs are refused
with an unavailable notice, and closing the preview sheet or owning window
cancels in-flight work and clears retained bitmaps while keeping the source
editor's draft, selection, and focus. Quick Look integration and audio
playback remain outside the AppKit preview support.

The AppKit renderer also registers a menu-bar item (`NSStatusItem`) through
an injectable `MacStatusBarHost` seam (backed by `NSStatusBar.system` in
production builds) using the app's plain title as its button title, tooltip
and accessibility label, and removes it on renderer stop, main window close
and teardown. `GofastrMacRenderer.stop()` disables menu dispatch immediately
and waits for the backend to stop. When called from a worker, it queues
AppKit cleanup on the main thread so a host can wait for the worker.
**Show** deminiaturizes or unhides the main window, activates
the app and focuses the frontmost window or active sheet/modal without
discarding focus or drafts. Screen actions reflect the active front pane in
the main window (the detail column when open, otherwise the content column),
disable and refuse dispatch whenever the renderer is busy or a sheet,
modal alert or leave prompt owns the window, re-validate route, pane identity
and eligibility before activation and dispatch so stale menu clicks are
refused, and reconcile in-progress text edits before dispatch. **Close**
reconciles text edits before activating the window and routing through
`performClose` / `windowShouldClose` so unsaved-draft leave prompts are honored.
Both paths preserve untouched and disabled fields' wire values.

### Secondary windows on AppKit

The application menu follows the main window. Refreshing a background
window does not replace the foreground window's menu. The single status
item continues to target the primary window.

AppKit negotiates `secondary-windows/v1` in `hello` and downgrades cleanly by
omitting `secondary-windows/v1` if an older Go runtime rejects it. A screen
action with a registered literal `Action.WindowRoute` opens a top-level
`NSWindow` with its own `nativeui` connection, navigation stack, draft editing
buffer, busy state, modal sheets, file panels, and focus (`NSWindow.title` and
`initialFirstResponder`). Up to 8 secondary windows may be open at once;
invoking the same route brings the existing window forward (deminiaturizing it
if minimized) without creating a duplicate connection. Reaching the cap or
opening an unregistered route reports an error without leaking a window or
connection.

Closing a secondary window with unsaved edits prompts only that window's leave
dialog (`Keep Draft`, `Keep Editing`, or `Discard Changes`), sends
`disconnect` for its connection on close, and leaves the primary window and
other secondary windows running. Closing the primary window (or quitting the
app) checks dirty secondary windows before checking the primary window. Each
leave decision applies to the form revision it approved. After each decision,
AppKit checks every window for new edits or work in progress because a leave
sheet only blocks input in its own window. Keep Editing or a busy window
cancels the close and leaves all windows and connections open. Discards begin
after all windows approve. AppKit uses the recoverable discard choice when
the runtime advertises `recoverableCloseDiscard` in its `hello` reply. A
single discard can use the original choice on an older connection. When
several editors would discard and any of their connections lacks the flag,
AppKit cancels the close before clearing any draft. If a recoverable draft
clear fails, AppKit cancels the close and re-checkpoints every editor whose
discard was attempted.
A failed recovery write leaves the text open and reports that the draft could
not be restored.
The Go menu's Back shortcut (`Cmd-[`) targets whichever window is currently key.

Calling `stop()` on the primary renderer disconnects every window that
negotiated `secondary-windows/v1` before stopping the backend. A worker can
finish shutdown while the main thread waits. The backend tracks connections
as `hello` replies arrive, before AppKit processes them. Shutdown waits for
pending commands and window disconnects, then disconnects the remaining IDs.
Only AppKit cleanup waits for the main thread.

## Windows: Win32 controls

`render/windows` is written in Go and calls the app package directly in
the same process; no gomobile, cgo, C# or C++. It calls Win32 through
`golang.org/x/sys/windows`, uses the common controls version 6 through a
manifest, and is per-monitor DPI aware (V2). WinUI 3 was not chosen: it
needs the Windows App SDK runtime installed beside the app and a C++ or
C# projection. It does not share code with `render/desktop`; it uses the
same techniques for DPI and theming.

The controller, which keeps the navigation stack and speaks the command
protocol, and the mapping from screens to panes, lists and forms are in
`render/nativeframe`, with no operating system calls. The Win32 window
draws its frames; the GPU renderer draws the same frames.

| Screen part | Win32 |
|---|---|
| Window and navigation | Top-level window; a Back button, Alt+Left, Browser Back and the mouse back button |
| `Title`, `Prompt` | Window caption and a heading in the pane |
| `Actions` | Icon buttons (Segoe Fluent Icons, Segoe MDL2 Assets on Windows 10) with the label as tooltip and accessible name; a More options menu for actions without an icon; an accent button for a primary action without one |
| `AppMenu` | A native menu bar for the top screen, which is the detail when a list and detail are both open. Menu entries invoke existing screen actions with current editor values. The menu is disabled while a sheet, leave prompt, or pending command owns the window. |
| `Tabs` | An owner-drawn list box as a left navigation pane |
| `List` | List view in report mode, virtual (`LVS_OWNERDATA`), drawn two lines a row; beside the open row's screen when the window is wide enough, otherwise push |
| `Form` fields | Edit (multiline for `multiline`), check box, drop-down combo box, date and time pickers (`DTS_SHOWNONE` for optional values); labels in a column; a document's details in a collapsible group |
| Leaving a dirty form | A task dialog with the form's Keep Draft, Discard and Keep Editing words |
| List queries | A search box above the list, a Filter button whose menu holds the select and toggle filters, and a Load More button below the list |
| Multiple selection | The list view without `LVS_SINGLESEL`, held to the selection's maximum; the detail pane shows the count |
| List reordering | On an opted-in list, Open, Move up and Move down buttons below the list. All three GPU hosts support the same controls. |
| Sheets | An owned modal window over the disabled main window, with a bottom row of Back, the actions, the primary action (the default) and Cancel or Close; Escape cancels |
| Presentations | A task dialog: the choices as buttons and a single choice as radio buttons; a destructive choice is never the default. A multiple choice is a small dialog of check boxes, since a task dialog has none |

Toolbars (`TOOLBARCLASSNAME`) were not used for actions: a toolbar is
one Tab stop with arrow keys inside, and buttons keep the Tab order the
other controls use. The window follows the system light or dark app mode
and accent color, darkens the title bar, and asks for Mica in the title
bar on Windows 11 build 22621 and later.

`build` makes `<Exe>.exe` with `go build -ldflags=-H=windowsgui` from a
generated main package placed through `-overlay`. The go command does not
read `.syso` files through an overlay, so the manifest is a committed
resource object per architecture in `render/windows/manifest`, which the
generated package imports. An app icon is not built yet.

Set `NotificationAreaIcon: true` and supply `Name` in `windows.App` for
Win32 or `nativeframe.App` for Windows GPU. With the CLI, add
`--notification-area-icon` to `build` or `run` with `--platform windows`
and either `--renderer native` or `--renderer gpu`. The shell uses the app
name for the icon's tooltip and the main window's icon for its image. The
default image is the Windows application icon.

Click the icon or activate it with Enter or Space to restore or bring the
current window forward. The icon's context menu offers Open and Close.
Open brings the active modal window forward when one is open. Close uses
the main window's normal draft prompts. While a system dialog is open, the
icon brings that dialog forward so it can be answered first. Closing the
main window stops the app and removes the icon. The renderer registers
the icon again when the taskbar is recreated.

Set `Screen.NotificationAreaMenu` to a list of `nativeui.MenuEntry` values
to add existing screen actions between Open and Close. The menu uses the
top screen in the main window, which is the detail when both panes are open.
The selected action restores the window and submits the same field values as
the screen's action control. A sheet, a modal dialog, or a pending command
blocks screen actions. If the active screen, its menu, or the icon
registration changes before dispatch, the renderer drops the old selection.
Native Notes adds **Save note** to its editor's notification-area menu.

Every screen opens through the `Command` protocol. `hello` names the
renderer `win32`, which `nativeui.Negotiate` accepts, and offers
navigation, editor, drafts, announcements and `files/v1` for small
documents, single-file streams, multi-file import, and bounded folder
imports (`folder-import`). The active window or sheet owns the Windows Open,
Save As, or folder chooser dialog and the stream's cancellable copy dialog.
The Windows GPU renderer also offers multi-file import and bounded folder
import (`folder-import`) via `IFileOpenDialog` (`FOS_PICKFOLDERS`) when COM
file dialogs are available, copying bounded snapshots off the UI thread and
preserving unsaved form drafts; see
[import multiple files](../files-services.md#import-multiple-files).
When a Windows OCR recognizer is installed for a profile language, `win32`
also advertises `ocr/v1` with `recognize`, runs recognition off the UI
thread with a cancellable status-bar control, and preserves drafts,
selection and focus; see
[local text recognition](../files-services.md#local-text-recognition-on-windows).

When Windows SAPI5 has an installed voice, both `win32` and Windows `gpu`
advertise `text-to-speech/v1` with `speak` and run synthesis off the UI
thread using `SPF_IS_NOT_XML` and `SPF_ASYNC`, purging playback on cancel,
navigation, modal sheets, window close, or shutdown; `speech-recognition/v1`
is not advertised. See [foreground speech](../speech.md#windows-win32-and-gpu).
Both Win32 and Windows GPU also advertise `network/v1` with the one-shot
`status` operation backed by the Windows Network List Manager and default
route table (see [network status](../network-status.md)); macOS and Linux
desktop renderers leave `network/v1` unavailable.
The renderer keeps each screen's buffer and revision, checkpoints 250 ms
after typing stops, and sends `leave` before a dirty form closes.
Commands run one at a time off
the window thread, in the order they were made.

### Secondary windows on Windows

Use a screen action with `WindowRoute` to open a registered literal route.
The action takes no Go handler. Win32, Windows GPU, AppKit and GTK show it
after negotiating `secondary-windows/v1`. macOS GPU, Linux GPU and other
renderers omit the action.

```go
nativeui.Action{ID: "draft-window", Label: "Open draft in new window", Primary: true, WindowRoute: "/gallery/draft"}
```

A Win32 app can open one secondary window at a time. Invoking the same action
brings the existing window forward. Each window has its own navigation
and editor state. If one window owns a draft, the other can open it after
that owner closes the editor. Closing the secondary window uses its
normal draft prompt and leaves the app running. Closing the primary
window closes the secondary through its draft prompt before stopping the
app. Keep Editing cancels the close. The notification-area icon and its
menu belong to the primary window, so a screen's `NotificationAreaMenu`
entries appear only while it is open there.

Windows GPU advertises `secondary-windows/v1` when its Windows multi-window
host is wired and downgrades cleanly if an older Go runtime rejects it. Up to
eight secondary windows can be open or opening at once. Invoking the same
route brings its existing window forward even after navigation, and a failed
open releases its slot and runtime connection. Each window owns an independent
`nativeframe.Controller` session (navigation stack, drafts, sheets, dialogs,
close guards, shortcuts, menu bar, file drops and GPU offscreen surface
presented to its Win32 window) and shares the host's keep-awake group. The
primary window can close first while secondary windows remain open; the app
stops only after the last open window closes. The notification-area icon stays
with the primary window.

### Reorder a list with the keyboard

On a reorderable list, use the arrow keys to select a row and Tab to reach
**Move up** or **Move down**. Enter or Space invokes the button and returns
focus to the moved row. At a boundary or beside a disabled row, the
corresponding move is disabled. Enter on a selected row or the **Open**
button opens its detail. Selecting and moving rows keeps the open detail
and its draft in place.

Win32 uses standard buttons with accessible labels and the target row as
their description. Windows GPU exposes the buttons with UI Automation's
Invoke pattern and keeps the row's identity, selection and focus when its
index changes. Linux GTK 4 places accessible Move up and Move down buttons
(`Move <title> up` / `Move <title> down`) on each row, disables invalid
boundary, disabled-row, busy, and modal moves, and returns focus to the moved
row after refresh. See the [Go contract](component-contracts.md#list-reordering).

### Keyboard shortcuts for screen actions

The AppKit, Win32, Linux GTK 4 and desktop GPU renderers run named screen actions from an
optional `nativeui.Action.Shortcut`. Notes binds `Ctrl+S` to its Done action.

```go
nativeui.Action{ID: "save", Label: "Done", Primary: true, Commit: true, Shortcut: "Ctrl+S"}
```

Use `Ctrl+S` or `Ctrl+Shift+S` with one uppercase ASCII letter in place
of S. On macOS, both AppKit and GPU map `Ctrl+` to Command (`⌘`) and
`Ctrl+Shift+` to Command+Shift (`⇧⌘`). Both reserve `Cmd+Q`, `Cmd+Shift+Q`, and `Cmd+W`
alongside standard host menu bindings. Either form reserves A, C, H, I, J, M,
V, X, Y and Z for editing and control input. Screen validation rejects
unsupported spelling and duplicate chords within one screen. Different screens
can reuse a chord. Renderers without shortcut support ignore the field and
still show the action.

The foreground window handles a fresh key press for its one visible
pane. In a split view, focus must be in the pane that owns the action.
An open sheet owns the shortcuts until it closes. Composition, menus
and popup controls take precedence. Invoking a shortcut uses the same
action handler, form values and pending-action guards as the button.
Bindings live inside the app window.

On AppKit, the main menu shows the top screen's shortcuts. Pressing
one of those chords still follows pane focus and ignores key repeat.
Explicitly choosing an enabled menu entry invokes the top screen's
action regardless of pane focus.

### Opt-in collection grids

AppKit, Win32, desktop GPU, Linux GTK 4, and WebView advertise `grid/v1`. Set
`List.Grid = &nativeui.GridLayout{Columns: 4}` to draw the list as tiles.
Columns is a maximum of 1 to 6. Tiles follow row order and reflow into fewer
columns in narrow panes. Each response can contain up to 128 tiles. Every tile
needs a unique, stable `Row.ID`. The grid uses the list's title and detail
text, destination, disabled state, query controls and selection. Screen
actions receive the same selection value as they do for a list. Swipe actions
belong to ordinary lists.

Tab moves through enabled controls. The arrow keys move through the grid
and skip disabled tiles. Home and End focus the first and last enabled
tiles. Enter opens a tile that has a destination. With collection selection,
Space toggles the focused tile and **Open** activates its destination.
Resizing or reading the same collection again keeps focus and selection on
the same IDs while those tiles remain available. On AppKit, a changed search
or filter starts with the new query’s selection and focus. Loading another
page keeps both by ID. Back restores selection and focus when it returns to a
retained grid. Back within a tile's details leaves the content grid's current
selection and focus alone.

UI Automation sees each tile as a separate button, or a check box when the
list has a selection, named by its title and detail text. Neither renderer
implements the Grid or GridItem pattern, so screen readers do not announce a
tile's row and column, the grid's size, or the direction an arrow key moved.
Put what a person needs to tell tiles apart in the title and detail text.

A grid cannot have sections or list reordering.

The screen automatically requires available `grid/v1` when it declares a
grid. To provide a regular list on other renderers, use the same list
definition and set Grid only when the negotiated renderer advertises support.

```go
if contract, ok := nativeui.RendererContract(ctx); ok &&
	contract.Capabilities[nativeui.CapabilityGrid] == nativeui.SupportAvailable {
	list.Grid = &nativeui.GridLayout{Columns: 4}
}
```

Keep Grid unset when the renderer contract is absent, including legacy
render calls. A screen that always declares a grid is refused when the
capability is absent or marked as fallback.

### Keep-awake and device-info snapshots on Windows

Win32 and Windows GPU advertise `keep-awake/v1` (`set`) and `deviceinfo/v1`
(`info`, `battery`, `locale`). Both require explicit Go-admitted service
actions and need no permissions or build flags.

Keep-awake calls `SetThreadExecutionState` on the window's owning UI thread
with `ES_CONTINUOUS | ES_DISPLAY_REQUIRED | ES_SYSTEM_REQUIRED` when enabled
and `ES_CONTINUOUS` when released. Ownership belongs to the foreground screen
that requested it: in-place screen refreshes keep the request, and deactivating
the window without minimizing or hiding it also keeps the request while the
window remains visible. Explicit release (`Enabled: false`), closing or
navigating away from the owning screen, opening a modal sheet over it,
narrowing a split view so it leaves the view, minimizing or hiding the window,
closing the window, or shutting down the app releases it. Restoring a
minimized or hidden window does not re-acquire keep-awake until a fresh action
requests it. On Win32, the primary and secondary windows share one thread
execution state and release it only when no window holds keep-awake. Stale
requests from inactive screens or a hidden window settle as `cancelled`.

Device-info snapshots are one-shot reads using `RtlGetVersion`, optional
non-placeholder SMBIOS manufacturer/product values, `GetSystemPowerStatus`
(reporting `levelKnown=false`, `level=0`, `state="unknown"` on desktops without
a system battery), `GetUserDefaultLocaleName`, and
`GetDynamicTimeZoneInformation` mapped through Windows' `icu.dll` with a
`GMT±HH:MM` fallback. Windows does not advertise `observe-battery`,
`observe-locale`, `thermal`, or `observe-thermal`. See
[device information](../deviceinfo.md).

## Linux: GTK 4

`render/linux` is written in Go over GTK 4, in the same process as the
app. It reaches GTK either through `purego` (Apache-2.0) or a small cgo
shim of our own; third-party Go binding packages are used only under MIT,
BSD, Apache-2.0 or ISC (gotk4 is MPL-2.0, so it is not). GTK is linked
dynamically and is not redistributed.

| Screen part | GTK 4 |
|---|---|
| Window and navigation | `GtkApplicationWindow` with a `GtkHeaderBar`; Back button and Alt+Left |
| Actions | Icon buttons (freedesktop symbolic names), a `suggested-action` text button for a primary action without an icon, a menu button for the rest; focus-scoped `Action.Shortcut` chords via `GtkEventControllerKey` |
| `AppMenu` | `GtkPopoverMenuBar` over GIO `GMenu` / `GSimpleAction` for the active pane, hidden when empty and disabled while a sheet, presentation, alert/leave dialog or pending command owns the window |
| `Tabs` | `GtkStackSidebar` |
| `List` | `GtkListView` over a `GtkStringList`; a `GtkSearchEntry` above it, a bar of `GtkDropDown` and toggle-button filters, a Load More button, `GtkMultiSelection` with check buttons for multiple selection, non-activatable/non-selectable/non-focusable section headings with per-row action menus (`sectioned-list/v1`), and per-row Move up / Move down buttons (`list-reorder/v1`) |
| `Table` | A `GtkGrid` header bar with focusable sortable `GtkButton`s (`↑`/`↓`) over a scrolled row list with single-row `GtkToggleButton` selection and Open buttons for navigable rows |
| `Grid` | A responsive `GtkFlowBox` inside a scrolled viewport showing plain-text title, subtitle and badge tiles, with `GtkToggleButton` multi-select up to `SelectionMax` and Open buttons for navigable tiles |
| `RichText` | A read-only selectable `GtkLabel` rendered with safely escaped Pango markup (`<b>` for bold spans, literal display for all special characters, no auto-linking) |
| Sheets and presentations | A modal `GtkWindow` with the dialog role and its own header bar for a sheet; a modal window with the alert-dialog role, check or radio buttons and a row of buttons for a presentation |
| `Form` fields | `GtkEntry` for plain text and numbers, `GtkPasswordEntry` with a Show/Hide toggle for secure text, `GtkTextView`, `GtkSwitch`, `GtkDropDown`, `GtkScale` with snapped step readout for `slider`, a calendar popover for dates, an hour and minute popover for times |
| `Progress` | `GtkProgressBar` with plain-text label above the screen content, clamped to `[0.0, 1.0]` for determinate progress, pulsing for indeterminate progress, and hidden when absent |
| Desktop services | `clipboard/v1` text (`write`, plus `read` on Wayland) and PNG images (`write-image`, plus `read-image` on Wayland) over `GdkClipboard`, `open-url/v1` open through `GtkUriLauncher` or `xdg-open`, and `sharing/v1` single-file handoff (`files`) through `GtkFileLauncher` (`always-ask`) |
| File actions | Portal-capable `GtkFileDialog` (Open, Multi-Open, Select Folder, Save), with `GtkFileChooserNative` when `GtkFileDialog` symbols are missing, plus a modal cancellable copy dialog attached to the owning window or sheet |
| Attachments and previews | Shared screen fields and `gofastr.media/v1` in a scrollable panel with file metadata, bounded JPEGs, selectable plain text and fallback notices. Linked rows and thumbnails open a sheet or navigate inside the current sheet. |
| Notification-area icon | Opt-in (`NotificationAreaIcon: true` / `--notification-area-icon`) StatusNotifierItem (`/StatusNotifierItem`) and Canonical DBusMenu (`/MenuBar`) on the session bus for the primary window, offering **Open**, the active primary pane's `Screen.NotificationAreaMenu` actions, and **Close** when a `StatusNotifierWatcher` is present. |

The renderer requires GTK 4.12 or later. It uses `purego` without cgo to open
`libgtk-4.so.1` with `dlopen` at startup and bind the functions it calls. Signal
handlers are `purego` callbacks, made once for each kind of handler because
`purego` can make only a fixed number. `GtkStackSidebar` rather than
`GtkStackSwitcher` holds the tabs: a switcher would take the header bar's
title and fits only a few short labels.

GTK advertises `secondary-windows/v1`. A screen action with a registered
literal `WindowRoute` opens a separate `GtkApplicationWindow`. Any window
can open another. Invoking the same route again presents its existing
window, even after navigation. Up to eight secondary windows can be open
or opening at once. A failed open releases its slot.

Each window has a controller, runtime connection and GTK window group.
Menus, shortcuts, sheets, draft prompts, file dialogs and drop targets
belong to that window. A draft stays with one connection until its editor
closes. Closing a window checks its own forms, including pending and
unconfirmed saves. The primary window can close first. The app stops
after the last window disconnects.

Set `NotificationAreaIcon: true` and supply a non-empty `Name` in `linux.App`
(or pass `--notification-area-icon` to `build`/`run` with `--platform linux --renderer native`)
to expose a StatusNotifierItem (`org.kde.StatusNotifierItem`) and Canonical
DBusMenu (`com.canonical.dbusmenu`) on the local session bus for the primary
window. When `org.kde.StatusNotifierWatcher` is present (and whenever a watcher
restarts and reclaims the bus name), the primary window registers itself
without blocking window startup; on headless or watcher-less sessions, it stays
idle without failing the app. Secondary windows never register a second tray
icon or replace the primary window's `NotificationAreaMenu`. **Open** (or SNI
`Activate`) presents the active window or modal dialog; **Close** presents the
window and routes through the normal unsaved-draft close guards once no file
dialog or progress window is active; screen action clicks re-validate a
monotonic item ID, pane identity, `NotificationAreaMenu` match, and modal/busy
state on the GTK thread before dispatching.

`render/linux` wires `nativeframe.DesktopServices` to advertise
`clipboard/v1` (`write`, `write-image`, plus `read` and `read-image` on Wayland),
`open-url/v1` (`open`), and `sharing/v1` (`files` when `GtkFileLauncher` symbols
resolve) on both the main window and modal sheets:

- **Clipboard (`clipboard/v1`)**: `write` validates UTF-8 text without NUL
  bytes up to 64 KiB before touching `GdkClipboard` (an empty write clears
  the clipboard with `gdk_clipboard_set_content(clipboard, NULL)`).
  `write-image` validates bounded PNG images (up to 1 MiB and 2048 pixels per
  side) before replacing the clipboard via `gdk_content_provider_new_for_bytes`.
  On Wayland, explicit screen actions can read up to 64 KiB of UTF-8 text
  (`read`) or up to 1 MiB of PNG bytes (`read-image`) through asynchronous GDK
  streams (`G_IO_ERROR_NOT_SUPPORTED` settles `read-image` as `unsupported`).
  The renderer reads at most one extra byte to detect oversized transfers and
  cancels the stream at five seconds or when the owning window or sheet closes.
- **External URLs (`open-url/v1`)**: URLs are validated against
  `device/links.Open.Validate()` (absolute `http://` and `https://` URLs
  without credentials) before invoking any launcher. When GTK 4.10+
  `GtkUriLauncher` symbols resolve via `dlsym`, the renderer uses
  `gtk_uri_launcher_launch` with the active window or sheet as transient
  parent, a `GCancellable`, and a 10 s deadline. Window and sheet close
  cancel active reads and handoffs, settle any result already received, and
  run the usual draft checks.
  When `GtkUriLauncher` symbols are absent or
  return `G_IO_ERROR_NOT_SUPPORTED`, it falls back to direct `xdg-open`
  execution (one validated URL argument, no shell, and a 10 s timeout).
  If neither launcher is available, the service
  settles as `unsupported`.
- **Single-file sharing (`sharing/v1` `files`)**: When GTK 4.12+
  `GtkFileLauncher` symbols resolve (`gtk_file_launcher_set_always_ask`), GTK
  advertises `sharing/v1` with the `files` operation only (`text` and
  `stream-files` remain unadvertised because freedesktop portals do not provide
  a universal text-share chooser or multi-file `OpenURI` call). Requests with
  more than one file or a non-empty `Text` payload settle cleanly as
  `unsupported` without staging files; `Title` is not separately forwarded by
  `GtkFileLauncher`. For a single validated document (up to 1 MiB, canonical
  leaf filename), the host verifies owner UID and `0700` permissions on the
  app's private data directory (`DataDir(app.ID)/share/`), pins it with
  `os.OpenRoot`, prunes staged copies older than 15 minutes, writes a private
  `0700`/`0600` copy, and launches `GtkFileLauncher` with `always-ask = true`
  (which routes through XDG Desktop Portal `OpenURI.OpenFile` where available)
  under a 30 s deadline. Cancellation, dismissal, failure, timeout, or owner
  loss deletes the staged copy immediately through the pinned root; completed
  handoff confirms desktop chooser handoff only (recipient delivery is
  unconfirmed) and retains the staged copy for 15 minutes so the chosen
  application can finish reading it.

`build` makes the executable from a generated main package placed
through `-overlay`, with `GOOS=linux CGO_ENABLED=0`, so it builds on any
operating system; GOARCH comes from the environment. `hello` names the
renderer `gtk` and advertises `files/v1` with `stream`, `drop`, `multi-import`,
and `folder-import` gated on the resolved GTK chooser symbols (downgrading
cleanly without `operations` if an older Go runtime rejects them). Open
(`Pick`, `StreamPick`), Multi-Open (`MultiPick`, up to 32 local files),
Select Folder (`FolderPick`, using `openat` + `O_NOFOLLOW` traversal and
rejecting over-depth trees, symlinks, cycles, and non-regular files), and Save
(`Export`, `StreamExport`) dialogs attach to the active window or modal sheet,
keep OS paths out of command JSON and errors, refuse symlinks and non-regular
files, write exports atomically through a sibling temporary file, and cancel
in-flight transfers when the owner closes, the sheet dismisses, or the person
cancels the copy dialog.
A screen opts in with `FileDropAction`. The active pane or sheet accepts
one local file through `GtkDropTarget` for native lists or
`GtkDropTargetAsync` for URI lists. Both allow only copy. The renderer checks
the screen and draft revision again at release. The action must return a
`StreamPick` before the file worker opens the input. The same byte limit,
extension filter and cancellable copy apply as for Open.
External file-manager drops, live XDG Desktop Portal choosers, desktop panel
tray icons on Wayland/X11 desktops, and Orca screen-reader checks are **NOT RUN**.
See [typed file services](../files-services.md#stream-a-file). Packaging
(a `.desktop` file, AppImage, Flatpak) comes later.

## Linux: the GPU window

`render/desktop` runs on Linux through Ebitengine's X11 backend and
draws with OpenGL. In a Wayland session the window is an X11 window
under XWayland. Ebitengine v2.10 binds libX11, its extensions and libGL
with `purego`; its only cgo file is an opt-in check of its own struct
layouts behind a build tag. So the GPU window builds with
`CGO_ENABLED=0` and needs no X11 or GL headers.

`build --platform linux --renderer gpu` therefore cross-compiles from any
operating system, as the GTK renderer does: `GOOS=linux CGO_ENABLED=0`,
GOARCH from the environment, and a plain `<Exe>` binary in the output
directory. The plan considered three ways to handle a cgo build:
building only on Linux with an error elsewhere, building inside a
container when Docker is available, and cross-compiling with zig cc or
a sysroot. All three answer a problem this Ebitengine version does not
have, and each adds a requirement (a Linux machine, Docker, a C
toolchain) that the binary does not need. If a later Ebitengine needs cgo
on Linux again, the build fails at its compile step with `CGO_ENABLED=0`
rather than producing a broken binary, and this choice gets revisited.

The binary loads these libraries at startup: `libX11.so.6`,
`libXrandr.so.2`, `libXcursor.so.1`, `libXinerama.so.1`, `libXi.so.6`,
`libXrender.so.1`, `libXext.so.6`, and `libGL.so.1` (or `libOpenGL.so.0`
with `libGLX.so.0`). On Debian and Ubuntu they come from `libx11-6`,
`libxrandr2`, `libxcursor1`, `libxinerama1`, `libxi6`, `libxrender1`,
`libxext6` and `libgl1`, which a desktop install already has.

Platform pieces, against what macOS and Windows have:

- Data in `$XDG_DATA_HOME/<ID>`, or `~/.local/share/<ID>`, through the
  helper the GTK renderer and the WebKitGTK host use
  (`render/internal/xdg`).
- Ctrl for copy, cut, paste and select all. The clipboard goes through
  `wl-copy` and `wl-paste` in a Wayland session, else `xclip` or `xsel`.
  Ebitengine has no clipboard API. Without one of those tools copy and
  paste do nothing.
- Typed device services for `clipboard/v1` (`read`, `write`) and
  `open-url/v1` (`open`) run asynchronously through those same resolved
  host tools (`wl-paste`/`wl-copy` when `WAYLAND_DISPLAY` is set, else
  `xclip` or `xsel` when `DISPLAY` is set; `gio open <url>` when a
  display session is present). URL handoff completes when GIO reports
  successful dispatch to the default handler within five seconds. Each
  operation is advertised only when its backing tool resolves without
  prompting. Headless sessions or missing tools leave the capability
  unavailable. Clipboard reads and URL opens require an explicit
  screen action (never a continuation or file-drop reply; text writes
  remain eligible from those sources), while all operations enforce a
  foreground window at start (and again right before delivering clipboard
  reads), an allowlisted environment (`PATH`, `HOME`, `DISPLAY`,
  `XAUTHORITY`, `WAYLAND_DISPLAY`, `XDG_RUNTIME_DIR`,
  `DBUS_SESSION_BUS_ADDRESS`, `XDG_CONFIG_HOME`, `XDG_CONFIG_DIRS`,
  `XDG_DATA_HOME`, `XDG_DATA_DIRS`, and `XDG_CURRENT_DESKTOP`), strict
  64 KiB UTF-8 NUL-free clipboard bounds, validated HTTP(S) URLs up to
  2048 bytes, bounded command timeouts, cancellation plus worker join on
  window close (`runWindow`), and cancellation on standalone
  `Controller.Shutdown`.
- No occlusion watch. X11 sends an Expose event when a covered part of
  the window shows again, and that event wakes Ebitengine's wait for
  events, which presents a frame. macOS needs the watch because
  Ebitengine does not present while the window is covered.
- No dark title bar. The window manager draws the title bar. GTK asks
  for a dark one through the `_GTK_THEME_VARIANT` window property, but
  Ebitengine does not expose the X11 window to set it on, so the title
  bar keeps the window manager's default.
- File Open, Save, single-file streaming, and multi-file import
  (`files/v1`, operations `stream` and `multi-import`) over XDG Desktop
  Portal (`org.freedesktop.portal.FileChooser`) using `godbus` with no
  cgo. Startup queries the `FileChooser` version on the D-Bus session bus
  without opening a dialog. A running or activatable
  `org.freedesktop.portal.Desktop` frontend must return version 1 or higher
  before the renderer advertises `files/v1`. Version 3 or later also enables
  [bounded folder import](../files-services.md#import-a-folder) through
  `OpenFile` with `directory=true`. The host walks one selected directory
  using descriptor-relative opens with `O_NOFOLLOW` and copies accepted
  regular files to private snapshots in sorted relative-path order.
  Portal requests run off the Ebitengine UI thread, subscribe to
  `org.freedesktop.portal.Request.Response` before invoking `OpenFile`
  or `SaveFile`, decode only local `file://` URIs while keeping host
  paths out of Go app code, and call `org.freedesktop.portal.Request.Close`
  on window teardown or transfer cancellation.
- Screen reader access over AT-SPI2. The window publishes its
  accessibility tree (`accessibility.go`) on the accessibility bus with
  godbus, as Windows does through UI Automation; see
  [status](status.md#screen-reader-access-over-at-spi). It needs
  at-spi2-core, which a desktop install already runs.
- Text input through Ebitengine's `exp/textinput`, which on X11 uses
  XIM. IBus and Fcitx serve XIM when `XMODIFIERS` names them
  (`@im=ibus`, `@im=fcitx`). With an input method that offers the
  on-the-spot style the window draws the composition inline; with one
  that offers only over-the-spot, the input method draws it and the
  window gets the committed text. Neither has been tried with a real
  input method.

The checks ran under Xvfb in a Debian container with Go 1.27.4 and
Mesa's software OpenGL. The module now requires Go 1.27.5, so a container
like it starts from the newer image:

```
FROM golang:1.27.5-trixie
RUN apt-get update && apt-get install -y --no-install-recommends \
    libx11-6 libxrandr2 libxcursor1 libxinerama1 libxi6 libxrender1 \
    libxext6 libgl1 libegl1 libgl1-mesa-dri \
    xvfb openbox wmctrl xdotool xclip imagemagick
```

Then, inside it, with the repository mounted at `/src`:

```
cd /src
go run ./cmd/gofastr-native build --platform linux --renderer gpu \
    --pkg ./examples/notes/notesnative --out /work/out
Xvfb :99 -screen 0 1400x900x24 & export DISPLAY=:99
openbox &
LIBGL_ALWAYS_SOFTWARE=1 /work/out/Notesnative &
import -window root shot.png
```

xdotool clicks need a pause between press and release (`mousedown 1`,
`sleep 0.15`, `mouseup 1`): Ebitengine reads the button once a frame, and
a press and release inside one frame never shows as a press. The window
manager is there so `wmctrl -c` can ask the window to close; xdotool's
`windowclose` destroys it without asking.

## Web and GPU

The macOS, Windows and Linux GPU hosts use the same Go controls for numeric
and secure fields, sliders, progress bars, rich text, sortable tables, grids,
sectioned lists and row reordering. The `gpu` inspection profile includes
all nine. Choose `macos-gpu`, `windows-gpu` or `linux-gpu-portal` to include
host services. Only Windows GPU offers secondary windows.

- Web: `render/webview` in the system web view (WKWebView, WebView2,
  WebKitGTK), the same pages the phone WebView host shows. The Windows
  host is `render/webview2` and the Linux host `render/webkitgtk`, both
  in Go with no cgo. What they share (link classification, headers, form
  answers, the `EventSource` replacement) is in `render/internal/webhost`.
  On macOS, `ScreenTheme.FullBleed` enables `.fullSizeContentView` with a
  transparent hidden title bar, publishes `--gfw-titlebar-height` and
  `--gfw-titlebar-leading` into CSS and `Viewport.Titlebar`, and supports
  window dragging and double-click zoom on non-interactive title-bar space.
- GPU: `render/desktop` nodes drawn from `render/nativeframe` frames, so
  the Ebitengine renderer draws the same app with the same navigation,
  drafts, sheets and presentations as the Win32 window. On macOS,
  `ScreenTheme.FullBleed` (or `desktop.View.FullBleed`) extends the Metal
  canvas into a transparent hidden title bar, reports live traffic-light
  insets through `Viewport.Titlebar`, offsets `View.SafeArea()` and full-bleed
  pane headers/tabs, and handles window drag and double-click zoom on empty
  title-bar space. On macOS, the GPU
  window also advertises `files/v1` (bounded Open and Save, `stream`, `drop`,
  `multi-import`, and `folder-import` via `NSOpenPanel` and `NSSavePanel` with
  alias resolution disabled and root-pinned folder import), `clipboard/v1`
  (`read`, `write`), `open-url/v1` (`open`), and `sharing/v1` (`text`, `files`
  via `NSSharingServicePicker` with private per-request file staging and
  cleanup). It also synchronizes `Screen.AppMenu` into the native macOS
  `NSApplication.mainMenu` bar while disabling entries under busy commands,
  sheets, and prompts. On Linux, the GPU window supports single-file drops
  (`drop`) whenever XDG Desktop Portal file dialogs are available, and renders
  `Screen.AppMenu` as an accessible in-window top menu bar whose entries disable
  under busy commands, sheets, and prompts. Closing the window cancels pending
  work before the draft check. Only Windows GPU currently advertises
  `secondary-windows/v1`.

## CLI

- `build` and `run --platform macos|windows|linux --renderer native`,
  `--renderer webview` and `--renderer gpu`. Output goes to `dist/desktop/<platform>`. Phone-only flags (location,
  push, widgets, URL schemes, `--device` and the rest) are refused.
- Each platform's build and run live in their own file:
  `desktopmac.go`, `desktopwin.go`, `desktoplinux.go`. Shared changes
  (`desktop.go`, `nativeui` additions) go in their own small PRs first.
- Release builds come later: Developer ID signing and notarization on
  macOS, Authenticode on Windows.
- `dev --platform macos|windows|linux` comes after `run` works.

## Evidence

Each renderer lands with unit tests for its screen-to-control mapping
and a run of `examples/notes/notesnative` on its operating system, with
what was checked written in `status.md`. A build that was not opened is
NOT RUN; a screenshot is not an accessibility check. Linux checks run on
a Linux desktop, under WSLg, or under Xvfb in a container, and the status
entry says which; a container run leaves the desktop run NOT RUN.

## Order

1. This note and the CLI plumbing.
2. In parallel, one platform per machine:
   - macOS: build pipeline and a window drawing the Notes example's
     list, navigation, title, actions and tabs (built); then forms and
     drafts (built); then sheets and search (built).
   - Windows: the same three steps (built).
   - Linux: the same, after Windows. Build pipeline and a GTK 4 window
     drawing the list, navigation, title, actions and tabs (built); then
     forms and drafts (built); then sheets and search (built).
3. `nativeui` additions the desktop needs, as they come up.
4. `gofastr-devices` rewritten as a `nativeui` app, so it runs natively
   on each desktop (built: `cmd/gofastr-devices/devicesnative`; checked
   on macOS and Windows). `go run ./cmd/gofastr-devices` draws the same
   screens in the GPU window; the hand-built `render/desktop` window it
   used to open is gone.
5. Web (built: `--platform macos|windows|linux --renderer webview`),
   then GPU
   (`desktop.RunScreens` and `build --renderer gpu` built for macOS,
   Windows and Linux).
