# Block rich-text editor

`extension/blockeditor` (`gofastr.blockeditor/v1`) provides a compiled
block-based rich-text editor with Markdown round-tripping across UIKit,
native Android, and mobile WebView.

```go
session, closeSave, err := blockeditor.RegisterSave("doc-1", func(ctx context.Context, req blockeditor.SaveRequest) error {
	return store.Save(ctx, req.DocumentID, req.Title, req.Markdown)
})
if err != nil {
	return err
}
defer closeSave()

comp, err := blockeditor.Block("editor", blockeditor.Document{
	ID:          "doc-1",
	Title:       "Project Notes",
	Subtitle:    "Updated just now",
	Badge:       "SPEC",
	Markdown:    "# Overview\n\n- [ ] Ship v1",
	Placeholder: "Type '/' for commands...",
	SaveSession: session,
}, nil)
```

Register `blockeditor.Definition()` with `nativeui.NewWithExtensions`. For
WebView apps, mount `blockeditor.WebViewHandler()` at `blockeditor.WebViewPath`
(`/_blockeditor/save`) for `POST` requests next to the renderer's action route:

```go
app.Router().Post(blockeditor.WebViewPath, blockeditor.WebViewHandler())
```

## Schema and bounds

`Document` fields carried in `extension.Component.Payload`:

| Field | JSON key | Rules |
| --- | --- | --- |
| `ID` | `id` | Required safe token (`behavior.SafeToken`), at most 128 bytes. |
| `Revision` | `revision` | Optional safe token, at most 128 bytes, naming the version of `Title` and `Markdown`. See [revisions](#revisions). |
| `Title` | `title` | Plain single-line UTF-8, no control characters, at most 512 bytes. |
| `Subtitle` | `subtitle` | Plain single-line UTF-8, no control characters, at most 512 bytes. |
| `Badge` | `badge` | Plain single-line UTF-8, no control characters, at most 64 bytes. |
| `Markdown` | `markdown` | Valid UTF-8 without NUL bytes, at most 1 MiB and at most 2000 parsed blocks (`MaxBlocks`). |
| `ReadOnly` | `readOnly` | Disables editing, hides the insert toolbar and save button, and shows `"Read only"`. |
| `Placeholder` | `placeholder` | Plain single-line UTF-8, no control characters, at most 256 bytes. |
| `SaveSession` | `saveSession` | Optional opaque Go save session token (`blk-...`, validated as `behavior.SafeToken`). |
| `Triggers` | `triggers` | Optional slice of up to 8 (`MaxTriggers`) app-defined `Trigger` entries activated as the user types a 1–2 byte printable ASCII prefix (such as `"@"`, `"#"`, `"[["`, `":"`, or `">"`). |
| `ToolbarActions` | `toolbarActions` | Optional slice of up to 8 (`MaxToolbarActions`) custom `ToolbarAction` buttons rendered on the editor's formatting toolbar strip. |

`Block(id, doc, destinations)` validates the component identity, `Document`,
optional destination map entries (safe token keys, non-empty routes up to 4096
bytes, at most 200 entries), and the 2 MiB component payload cap
(`extension.MaxComponentPayload`). `BlockWithActions(id, doc, destinations,
actions)` additionally binds component events to declared route action IDs in
`extension.Component.Actions` (at most 200 entries, safe token keys and action
IDs). Every event referenced by `Trigger.Event`, `TriggerItem.Event`, or
`ToolbarAction.Event` must be bound in either `destinations` or `actions` (never
both, and never unbound), and every key in `actions` must be referenced by the
document. Unknown JSON fields are rejected on decode.

## Triggers, toolbar actions, and inline tokens

Each `Trigger` declares:

- `Prefix`: 1–2 printable non-whitespace ASCII bytes, unique per `Document`.
  Standard prefixes (`@`, `#`, `:`, `>`, etc.) match at the start of a line or
  after whitespace; `[[` allows spaces inside the query until `]]` or a newline.
- `Label`: optional plain single-line UTF-8, at most 64 bytes.
- `Presentation`: `""` / `"popover"` (floating suggestion tray), `"sheet"`
  (searchable modal picker), or `"action"` (removes the typed prefix and emits
  `Event` immediately).
- `Event`: optional safe token (`<= 128` bytes), required when `Presentation == "action"`.
- `Items`: up to 250 (`MaxTriggerItems`) `TriggerItem` entries per trigger and
  at most 500 (`MaxTotalTriggerItems`) total across a `Document`.

Each `TriggerItem` declares a unique `ID` (safe token), non-empty plain-text
`Label` (`<= 128` bytes), optional `Subtitle` (`<= 160` bytes), `Badge` (`<= 32`
bytes), `#RRGGBB` `Tint`, `Keywords` (`<= 160` bytes, matched alongside label,
subtitle, and badge during local filtering), `InsertText` (multiline UTF-8, `<=
1024` bytes, supporting inline references or multi-line blockquote citations),
`TokenLabel` (`<= 96` bytes), and optional `Event` (safe token).

- When both `TokenLabel` and `InsertText` are set, UIKit, native Android, and
  WebView display a styled inline token labeled `TokenLabel` with atomic
  deletion on backspace and serialize every token to its exact `InsertText`
  value in Markdown on save.
- When `Event` is set on a selected item, the adapter emits that event key
  through the component bridge after applying any text insertion.

Each `ToolbarAction` declares a unique `ID` (safe token), non-empty plain-text
`Label` (`<= 32` bytes), optional `Icon` (safe token such as `"at"`, `"hash"`,
`"doc"`, `"quote"`, `"plus"`, `"link"`), optional `TriggerPrefix` (must match a
declared `Trigger.Prefix`), optional `InsertText` (`<= 1024` bytes), and
optional `Event` (safe token). Tapping a toolbar action activates the matching
trigger picker at the active block's caret, inserts `InsertText`, and/or emits
`Event` through the component bridge.

### Stored links as labels

An item picked from a trigger shows as its `TokenLabel` and is saved as its
`InsertText`. For links that are already in the Markdown, list them in
`Document.Tokens`, at most 500:

```go
doc.Tokens = []blockeditor.Token{{Label: "@Alice", Text: "[@Alice](/person/1)"}}
```

Every occurrence of `Text` outside a code block shows as `Label`, is deleted as
a whole and is saved unchanged. Other links stay visible as Markdown.

Send the list together with the text. An editor reads it when it shows a text,
so a later change to `Tokens` alone does not redraw what is on screen.

## Markdown codec

`ParseMarkdown` and `RenderMarkdown` (and the matching Swift, Java, and
JavaScript codecs) round-trip eleven block kinds:

- `heading1`, `heading2`, `heading3` (including empty markers `#`, `##`, `###`)
- `paragraph` (preserves soft line breaks across consecutive plain lines)
- `todo` (`- [ ]`, `- [x]`, including empty items)
- `bullet` (`- `, `* `, `• `, including empty items)
- `numbered` (ASCII digits followed by `.` or `. `, renumbered canonically on render)
- `quote` (grouped `>` lines)
- `callout` (`> [!NOTE]`, `[!CALLOUT]`, `[!TIP]`, `[!INFO]`, `[!IMPORTANT]`, `[!WARNING]`, `[!CAUTION]`)
- `code` (fenced code blocks with dynamic backtick fence length >= 3 so nested triple backticks round-trip)
- `divider` (`---`, `***`, `___`)

On all three adapters, pressing Enter in a non-code block splits at the caret
without splitting pre-existing soft line breaks, and pressing Enter inside a
code block inserts a literal newline. At `MaxBlocks` (2000), Enter never drops
trailing text or the links in it.

## Go-owned save contract

Renderers never receive raw save URLs, HTTP headers, or credentials. Snapshots
and component payloads carry only an opaque `SaveSession` token (`blk-<hex>`).

- `RegisterSave(documentID, handler)` binds a Go `SaveHandler` to a random
  opaque token and returns `(sessionID, close, err)`. At most 64 active save
  sessions (`MaxActiveSaveSession`) may be registered concurrently. Calling
  `close` is idempotent, cancels any in-flight save context, and unregisters
  the session.
- **Native iOS and Android (`extension/blockeditor/blockeditorbind`)**: bound by
  `gomobile` beside the app package (declared via `"bind": ["blockeditorbind"]`
  in `gofastr-native.extension.json`). On iOS, `cmd/gofastr-native` wires
  `GofastrBlockEditorComponent.bridge` to `BlockeditorbindSave`,
  `BlockeditorbindLeave` and `BlockeditorbindCancel`. On Android,
  `GofastrBlockEditor` calls `blockeditorbind.Blockeditorbind.save`, `leave` and
  `cancel`.
- **WebView (`WebViewPath` / `WebViewHandler`)**: the page posts JSON
  `{session, base, revision, title, markdown}` to `/_blockeditor/save` with
  `credentials: "same-origin"` and `redirect: "manual"`. `WebViewHandler`
  accepts only `POST` (`GET` returns `405` with `Allow: POST`), caps bodies at
  2 MiB (`413` if exceeded), rejects unknown JSON fields and invalid session
  tokens (`400`), and always writes `application/json` with
  `Cache-Control: no-store`. It does not check the origin or who is signed in:
  whoever has a session ID can save with it. Register one session per signed-in
  user, do not log or cache the ID, and close the session when access ends.
- **Base ID**: every editor adds a random ID to its saves, and takes a new one
  for every revision it learns. After the ID comes a number that grows with
  every save. WebView sends them as `base`, `<id>.<number>`. UIKit and Android
  add them to the session, as `blk-<hex>.<id>.<number>`. Handlers never see
  them. Go uses the ID to tell a save that got lost on the way back from someone
  else's save, and refuses a save that arrives after one with a higher number.
- **Answer header**: `WebViewHandler` sets `Gofastr-Block-Editor` on every
  answer. The page treats an answer without it, for example from a sign-in check
  or rate limit in front of the route, as if the app could not be reached: it
  keeps the text and tries again. Do not strip the header.
- **Results**: `{"ok":true}`, with `"revision"` when the handler returned one, or
  `{"ok":false,"error":"..."}`. A failure also has `"unhandled":true` when the
  text never reached the handler, for example because it is over a limit or its
  session is closed.
- **Save lifecycle and cancellation**:
  - When `ReadOnly` is true or `SaveSession` is empty, the Save button is
    hidden and disabled, and the status never claims `"Saved"`.
  - Duplicate save clicks while a save is in flight are ignored on both the
    adapter and Go sides.
  - Same-document refreshes preserve unsaved edits and an in-flight save.
    Without a `Revision`, they also leave the text alone while a field in the
    editor has focus.
  - Switching documents, transitioning to read-only, changing `SaveSession`,
    suspending/backgrounding, or disposing the component increments the save
    generation fence (ignoring any stale completion) and calls Go `Cancel`
    (or posts `{session, cancel: true}` with `keepalive: true` from WebView).
    With `AutoSave`, only a changed `SaveSession` cancels a save.
  - Go cancels the handler's `context.Context` and records `SaveCancelled`,
    inspectable via `Status(session)` alongside `SaveIdle`, `SaveInFlight`,
    `SaveSaved`, and `SaveFailed`. Unknown or closed sessions return
    `{"ok":false,"error":"unknown save session"}` on save and `404` on WebView
    cancel.

### Revisions

Set `Document.Revision` when the text can change while an editor is open, for
example from another device, and register the handler with
`RegisterRevisionSave`:

```go
session, closeSave, err := blockeditor.RegisterRevisionSave("doc-1", func(ctx context.Context, req blockeditor.SaveRequest) (string, error) {
	return store.SaveIfUnchanged(ctx, req.DocumentID, req.Revision, req.Title, req.Markdown)
})
```

`req.Revision` identifies the editor's save baseline. The handler should compare
it with the stored revision and write the requested title and Markdown in one
atomic operation. Refuse the save if the revisions differ. On success, return
the new revision. The editor sends that revision with its next save. If the
returned value is missing or unsafe, the editor keeps its previous revision.
Revision tokens can be at most 128 bytes.

Three rules keep text safe:

- Accept text that is already stored, whatever its revision, and return the
  stored revision. A save can work and lose its answer on the way back. The next
  save from that editor sends the unconfirmed text once more, and then the new
  text from the revision the handler returned for it. After several failures
  there can be up to four unconfirmed texts, and one save then calls the handler
  up to four times. Text the person has already deleted can be stored for a
  moment that way, and show in a version history.
- Return `""` when the stored text differs from the request, for example because
  the handler merged it. The editor's next save then keeps the old revision, so
  it cannot overwrite what the handler added.
- Give every version its own revision. A counter or a time works. A hash of the
  text does not, because the text can return to an earlier version. For 10
  seconds after a save, an open editor takes a revision it has replaced for a
  late refresh.

When a refresh brings new text for the same document:

- An editor with no unsaved changes shows it, even while focused. Unchanged
  blocks keep the cursor, the selection and inline tokens. If the focused block
  itself changed, the cursor moves to the new block whose text is most like it.
  The start and end they share must cover half of the shorter text, or one text
  is the other with words added before and after it. If no new block fits, the cursor moves to an empty paragraph in the same place, so typing
  changes nobody else's text. That paragraph is stored only once it has text.
- An editor with unsaved changes, or a save in flight, keeps its text and its
  revision and shows `"Newer version available"`. Its next save carries the old
  revision, so the handler can refuse it.
- A save drops empty paragraphs and spaces at the end of the text. The block or
  title being typed in keeps them beside the newer text, so the next word goes
  where the cursor is.
- On iOS a focused editor waits for an unfinished input method composition. On
  Android and WebView such a composition ends when newer text is shown. An open
  block menu or suggestion sheet also holds newer text back. An open suggestion
  list stays open while the cursor is still behind its prefix.
- Text that waited appears once nothing holds it back, for example after the
  edit is undone or the field loses focus.
- Text equal to what the editor already shows only updates the revision. So does
  a text the editor sent in a save that has not been confirmed.
- A document the app read before the last save shows that save's text, not the
  older one. That covers an editor that opens again, and an open editor for 10
  seconds after the save. It needs a `Revision`: without one, the editor shows
  whatever text the app sends.

`RegisterSave` still works for documents that never change elsewhere and that
the app always sends with their latest text.

### Saving without the Save button

By default an editor saves only when someone presses Save, and closing it drops
unsaved text. Set `Document.AutoSave` to save on its own:

- One second after the last change. Text typed during a save is saved after it.
- When the app goes to the background or the page is hidden.
- When the editor closes, shows another document or becomes read-only. A save in
  flight finishes first, and the last one then starts from its revision. This
  save has `SaveRequest.Leaving` set.

Text typed before `AutoSave` is turned off is still saved. When `SaveSession`
changes, the text is saved to the new session. When it is removed, the text goes
to the old one.

A failed save is tried again after 5 seconds, then after twice as long each time
up to a minute, and at once after the next change or the next refresh that
changes the document. If newer text is waiting, the editor stops trying until
the person acts, because the handler would refuse the text again. The failed
text may have been stored, so an editor whose text goes back to the old one is
still unsaved until a save works.

Nobody sees the error of a `Leaving` save, so its handler should keep the text
when it cannot store it. Return it as `Document.Draft` when the document opens
again, with the `Revision` from the request. An open editor reads `Draft` only
on opening. It saves the draft from the revision it opened with, also after
refreshes with a newer one, until the draft is saved or equals the stored text.

```go
doc := blockeditor.Document{ID: "doc-1", Title: now.Title, Markdown: now.Body, Revision: now.Revision, SaveSession: session, AutoSave: true}
if kept, ok := unsaved["doc-1"]; ok {
	doc.Draft = &blockeditor.Draft{Title: kept.Title, Markdown: kept.Markdown}
	doc.Revision = kept.Revision
}
```

With `AutoSave`, a screen reader announces the first failure in a series of
save attempts, and that a newer version is available.

If the last save never reaches the handler, the editor that opens the document
next takes the text over, shows it as unsaved and saves it. It shows that text
and not a `Draft`, because it was typed after the draft. A WebView page also
keeps sending it by itself, after 5 seconds and then after longer waits up to a
minute. This works while the app or page stays open and the document keeps its
`ID` and `SaveSession`, so register one session per document and keep it across
screens. When you must close the session with the screen, use
`CloseAfterLeaving`. It waits for the last text and for a save that is running:

```go
blockeditor.CloseAfterLeaving(session, 30*time.Second)
```

### Known limits

- **Closing the app.** Text the handler never got is kept in memory only. It is
  lost when the app or page is closed before a save works, for example while the
  server is down.
- **Closed sessions.** The next editor finds the text by `ID` and `SaveSession`,
  because another session can belong to another person. A WebView save that
  reaches Go after its session has closed is lost once the document opens with a
  new session. At most 64 sessions can be open at once, so an app with more
  documents than that needs `CloseAfterLeaving` with a long enough wait.
- **Signing out.** Nothing clears unsent text when someone signs out in the same
  page or app process. Give every signed-in person their own sessions.
- **No revision.** Without `Document.Revision` nothing says which text is newer.
  An older document the app still has can show old text again, and typing then
  saves over the newer one.
  The editor stops saving by itself when other text arrives while its saves
  fail, but pressing Save or leaving still overwrites that text. Give shared
  text a revision.
- **Repeated saves.** With `AutoSave`, a save the handler always refuses, such as
  one over a limit, is sent again every minute while the editor is open.
- **Rewritten paragraphs.** When someone else replaces more than half of the
  paragraph being typed in, the cursor moves to an empty paragraph and not into
  the new text.
- **Composing beside a link in WebView.** Input method text started inside a
  label is moved behind it, which ends the composition.

## Accessibility

- **UIKit (`GofastrBlockEditor.swift`)**: sets `accessibilityLabel` on the
  title field, block editors, toolbar actions, add/delete/save buttons, and
  status pill (`accessibilityValue` tracks status); applies `.header`
  `accessibilityTraits` to heading blocks; posts
  `UIAccessibility.post(notification: .announcement, ...)` on save success or
  failure.
- **Native Android (`GofastrBlockEditor.java`)**: sets `contentDescription` on
  the root, title field, block inputs, toolbar, insert/reorder/delete/checkbox/save
  controls; sets `setAccessibilityHeading(true)` on heading blocks on API 28+;
  sets `ACCESSIBILITY_LIVE_REGION_POLITE` on the save status view.
- **WebView (`blockeditor.js`)**: sets `aria-label` on the editor root, title,
  block inputs, toolbar, slash menu, and action buttons; sets `role="status"`
  and `aria-live="polite"` on the save status badge; sets `role="heading"` and
  `aria-level` (`1`, `2`, `3`) on heading rows.

Live VoiceOver, TalkBack, keyboard/IME composition, simulator, emulator, and
physical device runs have not yet been executed; see
[project status](design/status.md).

## Unsupported renderers

Desktop GPU (`render/desktop`), macOS AppKit (`render/macos`), Linux GTK 4
(`render/linux`), Win32 (`render/windows`), `nativeframe` (`render/nativeframe`),
and the terminal renderer (`render/tui` and the `tui` module) do not render
`gofastr.blockeditor/v1` and treat it as an unsupported compiled component with
no silent fallback.
