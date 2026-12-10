# Shared Go component contracts

`docs/design/mobile-components.md` remains the frozen cross-agent contract. This file
documents the shared Go implementation in `nativeui` and `behavior`; it does not
claim that a renderer implements a control, gesture, or accessibility behavior.

## Additive API and wire shape

- `nativeui.Field` adds `Required bool`, `Disabled bool`, and `Options []Option`.
  `Option` has `Value string`, `Label string`, and `Disabled bool`. Field kinds
  are `text`, `multiline`, `toggle`, `select`, `date`, `time`, and `number`. Any mixture and
  order is supported, including multiple multiline fields before other controls.
  Numeric form fields require `Number *nativeui.NumberRange`. On the wire,
  `number` contains numeric `min` and `max` bounds. Go automatically adds a
  strict `number-field/v1` requirement. Win32 and Windows GPU advertise it.
  Negotiated renderers without that capability refuse these screens.
- `nativeui.List` adds `Filters []Field`, `Selection *Selection`, and
  `Paging *Paging`. `Paging` has `Key`, `Next`, and `Label` strings.
- `nativeui.Screen.Table` is a read-only collection with declared columns,
  stable row IDs and optional single-row selection binding. Go adds a strict
  `table/v1` requirement. Win32 and Windows GPU advertise it independently of
  form and navigation capabilities.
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
have at most 128 fields, selects at most 256 distinct options, rows at most 16
actions, and shells at most 16 tabs. The existing 128-value/8 MiB input limits
also apply after rendered defaults are supplied.

`App.Dispatch`/`DispatchJSON` and runtime action commands validate before invoking
handlers, including non-commit actions. Required controls reject empty/whitespace
values, except disabled controls retain their authorized baseline. Toggle values
are exactly `true` or `false`. Selects reject foreign and disabled options.
Dates require a valid, positive-year `YYYY-MM-DD` date; times require `HH:MM` in
24-hour notation. No timezone is inferred. Optional empty strings are accepted.
Required controls may initially render empty for record creation. Disabled
controls cannot change through render input, action input, or editor checkpoints.
Incomplete enabled inputs remain checkpointable as drafts; strict validation
happens at action admission. Rejected enabled input is still retained in the
editor/draft, without starting a save or invoking the handler.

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

Number fields are available in forms. Collection filters use the existing
field kinds. The legacy WebView page and POST path report numeric forms as
unavailable. `RenderJSON` exposes the field and its requirement to definition
consumers. `DispatchJSON` applies the same Go value validation as Dispatch.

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
query/paging/selection coverage is in `behavior/collection_test.go`. Existing
runtime draft, asynchronous-save, identity, presentation, files, and photos tests
remain part of the same packages. There is no new integration lane.

## 2026-11-05 - Reauthorize component inputs without losing editor baselines
- Scope: nativeui, behavior
- Trigger: typed metadata and collection targets share the existing string map.
- Approach: validate current definitions at Dispatch/continuation boundaries; merge partial form buffers and canonical saves before editor settlement.
- Evidence: `nativeui/components_test.go`, `behavior/collection_test.go`; `go test -race ./nativeui ./behavior`.
- Next time: extend these shared validators and public command tests instead of adding renderer-specific validation or replacing partial baselines.
- Status: active
