# Shared Go component contracts

`docs/design/mobile-components.md` remains the frozen cross-agent contract. This file
documents the shared Go implementation in `nativeui` and `behavior`; it does not
claim that a renderer implements a control, gesture, or accessibility behavior.

## Additive API and wire shape

- `nativeui.Field` adds `Required bool`, `Disabled bool`, and `Options []Option`.
  `Option` has `Value string`, `Label string`, and `Disabled bool`. Field kinds
  are `text`, `multiline`, `toggle`, `select`, `combobox` (`nativeui.FieldCombobox`), `date`, `time`, `number`, and `slider`. Any mixture and
  order is supported, including multiple multiline fields before other controls.
  `combobox` accepts up to `nativeui.MaxComboboxOptions` (500) options (`select`
  keeps its 256 limit) and requires bounded plain-text field labels,
  placeholders, and option labels (up to 256 bytes, no control characters).
  UIKit, native Android, and WebView render `combobox` as a searchable picker;
  Desktop GPU, AppKit, Linux GTK, Win32, and the TUI (through `nativeframe`)
  fall back to their `select` picker.
  Numeric form fields require `Number *nativeui.NumberRange`. On the wire,
  `number` contains numeric `min` and `max` bounds. Go automatically adds a
  strict `number-field/v1` requirement. Native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView
  advertise it. Negotiated renderers without that capability refuse these
  screens.
  Slider fields require `Slider *nativeui.SliderRange`. On the wire,
  `slider` contains numeric `min`, `max`, and `step`. Go adds a strict
  `slider/v1` requirement. Native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView advertise it.
- `nativeui.List` adds `Filters []Field`, `Selection *Selection`, and
  `Paging *Paging`. `Paging` has `Key`, `Next`, and `Label` strings.
- `nativeui.Screen.Table` is a read-only collection with declared columns,
  stable row IDs and optional single-row selection binding. Go adds a strict
  `table/v1` requirement. Native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView advertise it
  independently of form and navigation capabilities.
- `nativeui.List.Sections []ListSection` groups rows in slice order. Each
  section has `ID`, `Header`, and `Rows`. See [sectioned lists](#sectioned-lists).
- `nativeui.List.Grid *GridLayout` draws the rows as tiles with up to
  `Columns` columns and requires `grid/v1`. Native Android, UIKit, AppKit, Win32, desktop
  GPU, Linux GTK 4, and WebView advertise `grid/v1`. See [collection grids](../android.md#collection-grids)
  and [opt-in collection grids](desktop-renderers.md#opt-in-collection-grids).
- `nativeui.Selection` already served presentations. Its existing
  `Options`/`Selected`/`Multiple`/`Min`/`Max` API remains intact. Additive
  collection-only fields are `Key string` and `Maximum int`. Use only
  `Key`/`Selected`/`Maximum` for a collection and the existing presentation fields
  for a presentation; mixing the two modes is rejected. No frozen name changes.
- `nativeui.Row` adds `Disabled bool`, `LeadingActions []RowAction`, and
  `TrailingActions []RowAction`. `RowAction` has `ID`, `Label`, `Role` strings and
  `FullSwipe bool`. Register its ID in that route's existing `Route.Actions` map.
- `nativeui.Screen` adds `Tabs []Tab` and `ActiveTab string`. `Tab` has
  `ID`, `Label`, `Route` strings and semantic `Icon` (`nativeui.Icon`). Tab routes
  must be distinct, literal registered roots, without queries or parameters.
- `nativeui.Screen.AppMenu []MenuGroup` declares optional groups for a native
  app menu bar. A `MenuGroup` has a `Label` and ordered `Entries []MenuEntry`.
  Each `MenuEntry` has an `ActionID` and a menu `Label`. A renderer can show
  these entries alongside its usual action controls.
- `nativeui.Screen.NotificationAreaMenu []MenuEntry` supplies up to 32 entries
  in order for an opt-in Windows notification-area icon. Each entry names a
  distinct action declared by the same screen and uses a plain-text label.
- `nativeui.Screen.RichText` holds read-only, ordered text spans with optional
  bold emphasis. Native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView advertise `rich-text/v1`.
- `nativeui.Screen.Composer` pins a bottom text composer (`Action`, `ValueKey`,
  `Placeholder`, `SendLabel`, `Disabled`, `AutoScroll`, `MaxLength`, `Multiline`,
  `LeadingActions`, and `TrailingActions`). Each accessory entry is a
  `nativeui.ComposerAction` (`ID`, `Label`, `Icon`, `Disabled`), capped at
  `nativeui.MaxComposerActions` (3) per side. UIKit, native Android, and WebView
  draw the composer; Desktop GPU, AppKit, Linux GTK, Win32, `nativeframe`, and
  the TUI ignore `Screen.Composer`. See [inline text composer](#inline-text-composer)
  and [`docs/composer.md`](../composer.md).
- `nativeui.Screen.Video` holds a bounded `*video.Player` (`device/video`) for
  foreground playback of either a relative app-private `.mp4`/`.webm`/`.m4v`
  file or a credential-free `https://` stream, with optional opt-in
  `AllowPictureInPicture`. Go adds a strict `video/v1` requirement and gates
  `open`/`render-media` on the required operation (`play-local` or
  `play-stream`, plus `seek` when `InitialPositionMillis > 0`), while
  gracefully omitting `allowPictureInPicture` on renderers that do not
  advertise `picture-in-picture`. Native Android and UIKit advertise `video/v1`
  with `play-local`, `play-stream`, and `seek`; Android also advertises opt-in
  `picture-in-picture` when built with `--picture-in-picture` on API 26+ devices
  supporting PiP. See [foreground video playback](../video.md).

JSON names are lower camel case, including `required`, `disabled`, `options`,
`filters`, `selection`, `maximum`, `paging`, `leadingActions`, `trailingActions`,
`fullSwipe`, `tabs`, `activeTab`, `appMenu`, `notificationAreaMenu`, and `actionId`. Existing presentation selection wire fields
remain present; consumers should ignore fields they do not use.

## Definition and input validation

`App.Render`/`RenderJSON` validate definitions and local destinations. Enhanced
collection rows need distinct stable IDs; legacy navigation-only rows may still
omit IDs. Rows with selection/actions (or disabled rows) may omit destinations.
Action IDs must be registered and declared on that screen or target row. A row
may expose an action ID on multiple records, but not twice on the same record.
Roles are empty or `destructive`; destructive full-swipe is always rejected.

An app menu has at most 16 groups and 1 to 32 entries per group. Group
labels must be unique after trimming whitespace. Group and entry labels are
nonblank, plain UTF-8 text without control characters. Each action ID can
appear once in the menu and must name an existing `Screen.Actions` entry.
Menu entries use the same handler, value validation, and draft rules as the
screen's other action controls.

Keys, IDs, nonempty option values, page tokens, and tab icon tokens use the shared
`behavior.SafeToken` rule: 1–128 ASCII letters, digits, `_`, `-`, `.`, or `:`,
excluding standalone `.` and `..`. Labels remain plain text. Field keys cannot
be `row`; search/filter/selection/paging keys must not collide. Forms/filters
have at most 128 fields, selects at most 256 distinct options, comboboxes at
most `nativeui.MaxComboboxOptions` (500) distinct options with bounded
plain-text labels and placeholders, rows at most 16
actions, and shells at most 16 tabs. The existing 128-value/8 MiB input limits
also apply after rendered defaults are supplied.

`App.Dispatch`/`DispatchJSON` and runtime action commands validate before invoking
handlers, including non-commit actions. Required controls reject empty/whitespace
values, except disabled controls retain their authorized baseline and a required
`combobox` accepts `""` when an enabled option with `Value: ""` is declared
(required `select` still rejects `""`). Toggle values
are exactly `true` or `false`. Selects and comboboxes reject foreign and disabled options.
Dates require a valid, positive-year `YYYY-MM-DD` date; times require `HH:MM` in
24-hour notation. No timezone is inferred. Optional empty strings are accepted.
Required controls may initially render empty for record creation. Disabled
controls cannot change through render input, action input, or editor checkpoints.
Incomplete text inputs remain checkpointable as drafts. Strict text
validation happens at action admission. The editor retains rejected text
so the person can correct it.

Invalid submitted controls, selection IDs, and row targets return
`*nativeui.ActionError{Code: "validation", Fields: ...}`. Direct Dispatch errors
also wrap `ErrInvalidValues`. Runtime exposes safe message and field data.
Application errors preserve their existing wrapping chain through Dispatch.
Only declared actions can run, even if the route registers other actions.

### Sortable tables

A table has 1 to 8 columns and up to 512 rows. Column IDs and row IDs are
unique safe tokens within their respective sets. Each row supplies one cell
per column in declaration order. Labels, cells and the empty message are
single-line UTF-8 text of at most 256 bytes each. Disabled rows remain visible
and cannot be selected or opened. An optional row destination must resolve to a
registered local route.

Set a column's `Sort` to `TableSortText` for case-sensitive lexicographic
ordering, or `TableSortInteger` for signed base-10 `int64` values. Integer
cells must parse with `strconv.ParseInt(value, 10, 64)`. Omit `Sort` for a
plain header. A zero `TableOrder` shows source order. A new sort column starts
ascending and activating the same header reverses the direction. Equal cells
keep their source order in either direction. The renderer sorts the loaded
rows locally without submitting query values or calling a Go action.

Rows support single selection. Set `Table.Selection.Key` to submit the
selection to a declared screen action as a JSON array of zero or one IDs.
`Selection.Selected` supplies an initial ID and `Selection.Maximum` may be
omitted or set to 1. The runtime checks IDs against the open screen and again
against the app's current rows before running the handler. A refresh keeps
the current sort when its column is still sortable and keeps the selected
ID while that row remains enabled. An open detail's editor and draft stay in
place when the table is sorted or refreshed.

Screen readers do not get table semantics from desktop GPU. The table is
exposed as a list whose items read the row's cells joined with `" | "`,
without column names, and the sort headers are separate buttons. Keep the
first column descriptive and avoid cells that only make sense with their
column name. See [status](status.md#sortable-tables).

### Sectioned lists

Set `List.Sections` and leave `List.Rows` empty. Give each section a stable
token ID and a nonblank, single-line header. Give each row a stable token
ID that is unique across the whole list, including when it moves to another
section. The header of an empty section is omitted. The usual list empty
message appears when there are no rows in any section.

Selection, destinations, row actions, search, filters, and paging keep
their existing contracts. Selection IDs and the `row` action value always
identify rows. AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView display headers in reading order.
AppKit, Win32, desktop GPU, TUI, and Linux GTK 4 skip them when moving through rows with the keyboard.
Native Android displays non-empty headers in declared order and marks them as
accessibility headings on API 28+. It preserves row focus and selection by
stable ID while pruning removed or disabled IDs.

Go adds a strict `sectioned-list/v1` requirement when the list declares
sections. Native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView advertise it. Other negotiated
renderers refuse the screen. An application that can offer a flat view can
return an ordinary list for those renderers.

### Numeric form fields

Set both inclusive `float64` bounds in `NumberRange{Min: -10.5, Max: 10.5}`.
Equal bounds are allowed, including `NumberRange{}` for a zero-only field.
Go rejects missing, non-finite, or inverted bounds and invalid field defaults.

A value has up to 512 bytes. Use ASCII digits, an optional leading minus, and
a period followed by digits for the decimal fraction. For example, `-1.50`
and `0` are valid. Whitespace, grouping separators, plus signs, and exponents
are invalid. Go rounds to `float64` before checking the bounds. Overflow and
nonzero values that round to zero fail validation.

`n, present, err := bounds.Parse(request.Values["offset"])` gives the typed
value. An optional empty value returns `present == false` with no error.
`"0"` returns zero with `present == true`. Form values and drafts retain the
exact string, including trailing zeros and partial edits such as `-1.`. The
action rejects a partial value. The person can correct it or, for an optional
field, clear it.

UIKit sends a complete decimal in the current locale with a period for Go
validation and dispatch. A checkpoint or a non-committing action keeps the
entered separator in the draft. For example, Preview submits `1.5` to the
handler and reopening the draft restores `1,5` in a comma-decimal locale.

Number fields are available in forms. Collection filters use the existing
field kinds. WebView renders them with `<input type="text">` and `inputmode`
(`decimal`, or `numeric` for a non-negative single-integer range) so partial
and trailing-zero edits round-trip unchanged to Go validation. `RenderJSON`
exposes the field and its requirement to definition consumers. `DispatchJSON`
applies the same Go value validation as Dispatch.

### Read-only rich text

Use `Screen.RichText` as the screen's content.

```go
nativeui.Screen{
    Title: "Reading room hours",
    RichText: nativeui.RichText{
        {Text: "Saturday", Bold: true},
        {Text: "\n10 a.m. to 4 p.m."},
    },
}
```

The wire field is `richText`, an array of objects with `text` and optional
`bold` fields. A document has 1 to 64 nonempty UTF-8 spans and up to 8 KiB of
text total. Use LF for line breaks. Other control characters are invalid.
The combined text must be nonblank. Spans concatenate without separators and
markup displays literally. The span model has no editing, links or inline media.

Go adds a strict `rich-text/v1` requirement. Renderers without that capability
refuse the screen. Keep using `Screen.Text` for a plain-text screen. A screen
can contain one of `Text`, `RichText`, `Form`, `List` or `FilePreview`.
AppKit renders `Screen.RichText` in a read-only selectable `NSTextView` with
automatic link detection disabled, bold system font runs across UTF-16 ranges,
and clamped selection preservation on in-place refreshes.
Native Android, Win32, and Windows GPU allow selection and copying and expose
the text to platform accessibility services (Android `TextView` / TalkBack and
Windows UI Automation). Linux GTK 4 renders the escaped spans in a read-only
selectable `GtkLabel` with no auto-linking. WebView renders coalesced literal text nodes and `<strong>`
elements without `innerHTML`, preserving selection when a refresh produces the
same runs. In the Gallery, open **Controls → Rich text** and choose
**Switch hours** to refresh the notice.

### Secure text fields

Use `Field{Key: "sample", Label: "Sample text", Kind: FieldSecureText}`
in a form. A secure text field starts empty and takes one line of UTF-8
text. `Required` rejects empty or whitespace-only input. Submission preserves
the exact text, including leading and trailing spaces. A disabled field is
unavailable, and a read-only field can take focus. Both refuse edits.

Go adds the strict `secure-text-field/v1` requirement. Native Android, AppKit, UIKit,
Win32, desktop GPU, Linux GTK 4, TUI, and WebView advertise it. Win32 and desktop GPU
mask committed text, allow keyboard paste and block copy, cut and reveal.
The GPU bridges identify the input as a password field and withhold its
value from assistive tools. Desktop GPU takes direct keyboard characters without
opening an input-method composition session. AppKit uses `NSSecureTextField`
to mask text in the control, editor and accessibility value and to block
copy and cut. It disables smart substitutions and spelling.
UIKit masks input by default with an optional
Show/Hide toggle that re-masks on resign-active, background, or screen leave,
disables autocorrection and smart punctuation, blocks copy and cut, and omits
the value from accessibility properties.
Linux GTK 4 uses `GtkPasswordEntry` with private input hints and an
accessible Show/Hide toggle. The entry holds only mask characters and
blocks native copy and cut. Show draws the value on screen while keeping
it out of accessibility queries and events. Returning to edit, navigation,
window hide or deactivation, action submission, and reset re-mask the
field. Leaving the screen or closing the window clears the value.
Native Android masks text by
default, disables view-state saving, autofill, and personalized keyboard
learning on API 26+, provides an accessible show/hide toggle that re-masks when
the screen suspends or pauses, and keeps entered values out of drafts,
checkpoints, continuations, and accessibility labels.
WebView renders `<input type="password" autocomplete="off"
spellcheck="false">` with an accessible Show/Hide toggle (`aria-pressed`),
re-masks on `visibilitychange`, `pagehide`, and navigation, keeps values out of
`sessionStorage` drafts, checkpoints, continuations, and HTML validation
responses, and clears the input when an action succeeds or ends with an unknown
outcome. Other renderers refuse the form.

Enter the value again when reopening the form or returning after AppKit has
removed the form from its pane. An explicit action receives the exact UTF-8
bytes in `Request.Values`. The renderer clears the submitted input when Go
accepts the action. If settlement later reports an unknown outcome, the
submitted input stays cleared. The value stays out of checkpoints, saved
baselines, drafts, inspection, traces, file-drop actions, and file, service
or presentation continuations. A draft still recovers the other fields.
Keep submitted values out of application logs, returned messages and any
application storage that should exclude them. Masking changes the display.
The live control and submitted request hold plaintext in process memory.

### Inline text composer

`Screen.Composer` pins an inline text composer bar to the bottom of a screen.
`App.Render` fills defaults for `ValueKey` (`"body"`), `SendLabel` (`"Send"`),
and `MaxLength` (`nativeui.DefaultComposerMaxLength`, 2000; hard cap
`nativeui.MaxComposerLength`, 8192).

- **Validation**: `Composer.Action` is required, must be a `behavior.SafeToken`
  naming a declared route action, and cannot conflict with `List.ReorderAction`
  or `FileDropAction`. `ValueKey` is a safe token and rejects reserved keys
  (`row`, `_csrf`, `_gfw_selection`). `Placeholder` is plain text up to 256
  bytes; `SendLabel` is plain text up to 64 bytes. `LeadingActions` and
  `TrailingActions` each hold at most `nativeui.MaxComposerActions` (3)
  `ComposerAction` entries. Each `ComposerAction` requires a safe-token `ID`
  naming a declared route action, a non-blank plain-text `Label` (at most 64
  bytes), and an optional semantic `Icon` validated against the known `nativeui.Icon`
  set; IDs cannot duplicate `Composer.Action` or another accessory action and
  cannot conflict with `List.ReorderAction` or `FileDropAction`.
- **Submission and dispatch**: `Composer.Action` is admitted as a committing
  action (`Commit: true`); enabled `ComposerAction` buttons are admitted as
  non-committing actions so they may open pickers, presentations, or services.
  Go refuses disabled accessory actions and refuses both send and accessory
  actions whenever `Composer.Disabled` is `true`. Go rejects invalid UTF-8 and
  text exceeding `MaxLength` code points before the handler runs; when
  `Multiline` is `true`, embedded `\n` newlines are preserved and empty or
  whitespace-only text is rejected with a `validation` error on `ValueKey`,
  unless `Composer.AllowEmpty` is `true`.
- **Editing**: `Composer.Edit` (`ComposerEdit{ID, Content}`) shows existing text and
  tokens while the unsent draft is set aside. One `ID` starts one edit. A screen
  without `Edit` or a confirmed send ends it and restores the draft.
- **Keyboard and scroll pinning**: When `Multiline` is `true`, mobile/touch
  Return inserts a newline while Cmd/Ctrl+Enter or the Send button submits. When
  `Multiline` is `false`, Return submits Send (never an accessory button).
  Across UIKit, native Android, and WebView, scrollable content (including
  vertical `ViewScroll` containers in `Screen.View`) pins the bottom message
  above the composer when the keyboard opens or the multiline composer grows
  only while the reader is already near the bottom; a scrolled-up reader keeps
  their scroll position across keyboard show/hide, focus, and composer growth
  even when `AutoScroll` is `true`.
- **Renderer coverage**: Drawn on UIKit, native Android, and WebView. Ignored
  on Desktop GPU, AppKit, Linux GTK, Win32, `nativeframe`, and the TUI.

### Sliders

Use `Kind: "slider"` in a form and give the field a selectable initial
`Value`, including for a disabled field. Set the inclusive bounds and step,
for example `SliderRange{NumberRange: NumberRange{Min: -12, Max: 12}, Step: 3}`.
The bounds must be whole numbers from -32768 to 32767 with Min below Max.
The step is a positive integer that divides the span evenly. The available
values start at Min and include Max. Sliders are unavailable as collection
filters or document titles.

`gain, err := bounds.Parse(request.Values["gain"])` returns the selected
integer. Use canonical decimal strings such as `"-3"` and `"0"`. Empty
strings, alternate spellings such as `"3.0"`, and values between steps fail
validation. A malformed action or checkpoint leaves the last accepted draft
values in place. If a saved draft's slider value falls outside a changed
range or step, opening the draft uses the field's current default.

The terminal uses Left or h to subtract a step and Right or l to add one.
Home and End select the endpoints.

AppKit, Win32, desktop GPU, and Linux GTK 4 display the current value. Left and Down subtract
one step. Right and Up add one step. Home and End select Min and Max. AppKit
and Win32 Page Down and Page Up also move one step. Dragging snaps to the
nearest step. AppKit exposes the slider's label, bounds, stepped value and
increment/decrement actions through AppKit accessibility, and disables
interaction while disabled or busy. UI Automation exposes the slider's name,
bounds, value, and small change in the same units as the form. Disabled sliders
expose their current value as read-only. Native Android maps the range onto a bounded `SeekBar` step count,
clamps and snaps values, displays the current value and accessible description,
and gates edits while disabled, busy, or blocked by a modal presentation.
UIKit uses a stepped `UISlider` with a live value readout and
VoiceOver `accessibilityIncrement`/`accessibilityDecrement` stepping by `step`.
Native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView advertise `slider/v1`. WebView
renders `<input type="range">` with matching `min`, `max`, and `step`, clamps
and snaps values, updates a live `<output>` readout and `aria-valuetext`, and
disables the slider while an action is in flight.

## Collection values and pure behavior

Rendered `Screen.Values` includes search/filter values, the current paging value,
and selection JSON under `Selection.Key` (including `[]` for empty selection).
Filters' declared `Field.Value` is the canonical query value; screen authors
should derive it from the request and application state. Selection arrays contain
record IDs, never indices. Duplicate, foreign, or disabled IDs are rejected.
`Maximum == 0` means 200; explicit limits must be 1–200. Rendered collection
selection communicates the effective maximum to both adapters.

Shared headless utilities, also used by definition/submission validation:

- `behavior.CollectionState{Query Values, Page string, Selected []string}` and
  `.WithQuery(query)` clone state; a changed query clears page and selection.
- `.LoadMore(next)` validates a new safe token and preserves accumulated query
  context/selection. It does not fetch records or invent a backend cursor.
- `behavior.SelectionMaximum`, `ValidateSelection`, and `DecodeSelection`
  implement the same bounded identity rules for definitions and submitted JSON.
- `behavior.MaximumSelection` is 200; `SafeToken` is deterministic and shared.

Actions must submit the query and paging context of the currently rendered list.
Changing them during a mutation is rejected: reset selection/paging and reopen
the list first. For direct `App.Dispatch`, put the rendered query/page in the
destination URL; Runtime retains its opened screen's query context. Load-more
opens the route with `Paging.Next`; the application's screen function returns
accumulated rows. Stable IDs remain selectable across those accumulated rows.
Adapters/application query transitions use `WithQuery` semantics; Go rejects
mutations that attempt to bypass that transition with a stale query/selection.

### List reordering

An ordinary list can set `List.ReorderAction` to the ID of a registered Go
handler reserved for moves. Each row needs a unique, stable ID. Use this
option on a list without search, filters, paging or multiple selection.
Native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView advertise `list-reorder/v1`. A screen
can require that capability when reordering is essential to the task. On
native Android, reorderable rows expose accessible **Move up** and **Move
down** buttons disabled at boundaries and disabled neighbors, gated while
commands, navigation, modal presentations, or services are active, and return
focus to the moved row ID after refresh.

Move up submits `row` and `moveBefore`. Move down submits `row` and
`moveAfter`. Both values are row IDs. The second identifies the adjacent
row the move will cross. The runtime checks the displayed order and
rerenders in Go to check the current order before it calls the handler.
Either row being missing or disabled, or the neighbor having changed,
refuses the move. First and last rows can only move toward the list's
interior.

The handler owns the write. Check adjacency and record access again inside
the transaction that updates the order. Return an optional announcement
and render the updated order on the next open. The Gallery's
[`reorderRoutes`](../../examples/gallery/gallery/reorder.go) uses a lock
to demonstrate the same check with in-memory state.

## Authorization and retained actions

Runtime accepts row actions through the existing `Command{Kind: "action",
Action: rowActionID, Values: map[string]string{"row": recordID}}` boundary.
`Values["row"]` is reserved for an enabled row declaring that action. It cannot
be a field, query value, or arbitrary parameter for ordinary screen actions.
The registered Go handler receives the row ID in `Request.Values["row"]`.
Runtime conservatively serializes row actions through its mutation lane.

Dispatch rerenders the current authorized definition with query context only,
not submitted form fields or row IDs, before admitting the handler. Runtime
also validates its retained definition before beginning editor/save bookkeeping.
Presentation/file continuations retain their originating action's input, bind
row/collection targets to that input, and revalidate against current screen
authorization before invoking a continuation. Cancellation/denial does not run
the continuation or require otherwise-valid form data. Existing pending,
identity/replay, unknown-outcome, effect-receipt, and draft ownership rules remain.

Partial form submissions/checkpoints retain unsupplied fields. Partial canonical
`SavedState.Values` merge over the submitted form baseline rather than dropping
added metadata. Save completion retains newer editor inputs; restored older
drafts inherit newly declared controls and current disabled values. Extra
non-control request values still reach handlers, except the reserved `row` key.

Screen functions should be read-only: authorization now intentionally rerenders
them during actions/continuations. Handlers remain authoritative and must
reauthorize records and writes transactionally in their service/repository;
membership in a rendered list is not a substitute for application authorization.
Confirmation and undo policy remain application-owned. Tabs are metadata only;
stacks, focus, scroll, gestures, and labelled non-gesture action menus remain
renderer responsibilities. No navigation replay, cursor service, JS, or Swift
application-authoring requirement is introduced.

## Verification and durable implementation note

Focused public-boundary coverage is in `nativeui/components_test.go`; deterministic
query/paging/selection coverage is in `behavior/behavior_test.go`. Existing
runtime draft, asynchronous-save, identity, presentation, files, and photos tests
remain part of the same packages. There is no new integration lane.

## 2026-11-05 - Reauthorize component inputs without losing editor baselines
- Scope: nativeui, behavior
- Trigger: typed metadata and collection targets share the existing string map.
- Approach: validate current definitions at Dispatch/continuation boundaries; merge partial form buffers and canonical saves before editor settlement.
- Evidence: `nativeui/components_test.go`, `behavior/behavior_test.go`; `go test -race ./nativeui ./behavior`.
- Next time: extend these shared validators and public command tests instead of adding renderer-specific validation or replacing partial baselines.
- Status: active
