# Terminal renderer (`render/tui`)

`render/tui` renders Go-authored `nativeui` screens in a terminal using the
[`tui`](../tui/README.md) module's retained view tree and widgets. It lives in
the root module beside `render/linux`, `render/windows` and `render/desktop`,
so `github.com/DonaldMurillo/gofastr-native/tui` keeps no dependency on
`nativeui`.

## Protocol and capabilities

Every screen, edit, checkpoint, draft, action, sheet, presentation and device
service flows through the versioned `nativeui` JSON command contract
([runtime and built-in services](mobile-runtime.md)) via `render/nativeframe`:

- `hello` identifies the renderer as `"tui"` and advertises `navigation/v1`,
  `editor/v1`, `drafts/v1`, `sheets/v1`, `announcement/v1`, `presentation/v1`,
  `live/v1`, `table/v1`, `sectioned-list/v1`, `list-reorder/v1`, `number-field/v1`,
  `secure-text-field/v1`, `slider/v1`, `progress/v1` and `rich-text/v1`.
- The backend must run a `nativeui` runtime that recognizes renderer `"tui"`.
  Protocol version 1 predates that renderer ID. If the runtime rejects it,
  rebuild the app with terminal renderer support.
- If a runtime that recognizes `"tui"` rejects `operations` or newer optional
  capabilities on `hello`, `render/tui` retries with fewer capabilities.
  It drops operation-gated capabilities such as `clipboard/v1` when dropping
  their operations. An incompatible protocol version ends negotiation.
- Shutdown drains in-flight commands and sends a clean `disconnect` command
  before stopping the app. If disconnect panics, `Run` restores the terminal
  before calling `App.Stop`, including when the caller supplied the terminal.
- Unsupported capabilities and device services are not advertised and settle
  cleanly as `unsupported`.

### Clipboard and OSC 52

`clipboard/v1` is **not** advertised by default. It is advertised only when the
caller explicitly configures `Options.ClipboardWrite`, `Options.OSC52Write`,
`Options.EnableOSC52Write` (advertises `write`), or `Options.ClipboardRead`
(advertises `read`).

- Clipboard writes and OSC 52 sequences are bounded to 64 KiB
  (`MaxOSC52Bytes`), valid UTF-8, with no NUL bytes (`EncodeOSC52`).
- Live clipboard reads and writes require a terminal focus-gain report.
  Losing focus disables both until the terminal reports focus again.
- Copying a mouse selection uses the same write opt-in, text limits, and
  focus checks as a clipboard service request.

## Screen mapping

- **Navigation and tabs**: Root tabs render in a top `widget.TabBar` (locked
  while a modal or request is active). Terminals at least `SplitWidth` columns
  wide (default `100`) display a navigable list beside its detail pane using
  `widget.Split`; narrower viewports switch cleanly to single-pane layout with
  a `Back` button.
- **Lists and tables**: Virtualized `widget.List` renders flat and sectioned
  lists with section headers, search boxes (debounced with `Esc` clear),
  `select`/`toggle` filters, `Load More` paging, multi-select checkboxes
  (`Space`), disabled-row refusal, and focusable row-action buttons for
  sectioned lists. `widget.Table` renders sortable tables with selection and
  row activation.
- **Forms and drafts**: Plain and `document` forms map `text`, `date`, `time`,
  `number` and `secure-text` (masked with `•`, excluded from drafts and
  checkpoints) to `widget.Input`; `multiline` to `widget.TextArea`; `toggle` to
  checkboxes; `select` to option selectors that skip disabled options; and
  `slider` to step-validated sliders. Inline validation errors render below
  their field and auto-expand `document` detail sections. Draft recovery
  notices and unsaved status render below the form.
- **Actions, modals and busy gating**: Screen actions render in the pane header
  bar and disable while a command is in flight (`[busy]` status indicator).
  Sheets, presentations, leave prompts (`Keep Editing` / `Keep Draft` /
  `Discard`) and alerts render inside focus-trapped `widget.Modal` layers.
  Destructive presentation choices are never auto-focused, and non-cancellable
  presentations ignore `Esc`.

## Keyboard navigation

- `Tab` / `Shift+Tab`: cycle focus across enabled controls (trapped inside
  open modals/sheets, skipping disabled controls).
- Arrow keys (`Up`/`Down`/`Left`/`Right`): move list/table rows, switch tabs,
  adjust sliders/choices, and step between dialog buttons.
- `Enter`: activate the focused button or enabled row; submit single-line form
  inputs when the pane declares a default action; insert a newline in
  multiline text areas.
- `Alt+Up` and `Alt+Down` move a highlighted row on lists that declare
  a reorder action. The cursor follows the moved row. Disabled rows and
  section boundaries restrict which moves the app can accept.
- `Space`: toggle checkboxes, switches, presentation options and multi-select
  list rows.
- `Esc` / `Alt+Left`: dismiss cancellable modals/sheets, clear an active search
  query, or navigate back (opening the leave prompt when a form has unsaved
  changes).
- `Ctrl+C` / `q`: request a clean quit (guarded by the dirty-draft leave prompt
  when unsaved changes exist).

## Running and headless usage

Use `tui.Run(app, opts)` or `tui.Main(app, opts)` for a live terminal, or
`tui.NewSession(app, opts)` to drive screens headlessly through `Render`,
`Resize`, `HandleKey`, `HandleEvent`, `FlushTimers` and `ScreenText`.

## Verification

Headless terminal-buffer tests in `render/tui` exercise both synthetic fixtures
and the real [Notes](../examples/notes/notesnative/) and
[Gallery](../examples/gallery/gallerynative/) Go screens: `hello` negotiation,
capability advertisement, legacy downgrade, list navigation, search/filter/load
more, table sorting, sectioned lists, form editing, validation errors, masked
secure-text fields, dirty-draft leave prompts, draft recovery across reopen,
sheets, destructive and multi-select presentations, resize relayout, busy
gating, clipboard/OSC 52 callbacks, background focus refusal, unsupported
service settlement and clean `disconnect`. Linux PTY tests cover focus reports
consumed by the input hook and mouse selection with default and opt-in clipboard
settings. They also verify that the terminal is restored when `App.Stop` starts
after a disconnect panic.

**NOT RUN**:

- Interactive real-TTY sessions in Windows Terminal, macOS Terminal.app, or
  Linux terminal emulators.
- Screen-reader output over a terminal accessibility bridge.
