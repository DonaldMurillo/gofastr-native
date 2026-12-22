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
trailing text.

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
  `{session, revision, title, markdown}` to `/_blockeditor/save` with
  `credentials: "same-origin"` and `redirect: "manual"`. `WebViewHandler`
  accepts only `POST` (`GET` returns `405` with `Allow: POST`), caps bodies at
  2 MiB (`413` if exceeded), rejects unknown JSON fields and invalid session
  tokens (`400`), and always writes `application/json` with
  `Cache-Control: no-store`. It does not check the origin or who is signed in:
  whoever has a session ID can save with it. Register one session per signed-in
  user, do not log or cache the ID, and close the session when access ends.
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
Revision tokens can be at most 128 bytes. See the [known limits](#known-limits)
for draft refreshes and retries.

When a refresh brings new text for the same document:

- An editor with no unsaved changes shows it, even while focused. Unchanged
  blocks keep the cursor, the selection and inline tokens. If the focused block
  itself changed, the cursor moves to the block that took its place.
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
- Text equal to what the editor already shows only updates the revision.

`RegisterSave` still works for documents that never change elsewhere.

### Saving without the Save button

By default an editor saves only when someone presses Save, and closing it drops
unsaved text. Set `Document.AutoSave` to save on its own:

- One second after the last change. Text typed during a save is saved after it.
- When the app goes to the background or the page is hidden.
- When the editor closes, shows another document or becomes read-only. A save in
  flight finishes first, and the last one then starts from its revision. This
  save has `SaveRequest.Leaving` set.

A failed save is tried again after 5 seconds, then after twice as long each time
up to a minute, and at once after the next change or the next refresh of the
document. If newer text is waiting, the editor stops trying until the person
acts, because the handler would refuse the text again.

Nobody sees the error of a `Leaving` save, so its handler should keep the text
when it cannot store it. Return it as `Document.Draft` when the document opens
again, with the `Revision` from the request. Continue supplying the draft and
its revision in refreshes until it is saved or discarded. An open editor reads
`Draft` only on opening, but a refresh with unchanged stored text can still
advance its save revision.

```go
doc := blockeditor.Document{ID: "doc-1", Title: now.Title, Markdown: now.Body, Revision: now.Revision, SaveSession: session, AutoSave: true}
if kept, ok := unsaved["doc-1"]; ok {
	doc.Draft = &blockeditor.Draft{Title: kept.Title, Markdown: kept.Markdown}
	doc.Revision = kept.Revision
}
```

With `AutoSave`, a screen reader announces the first failure in a series of
save attempts.

### Known limits

- **Draft revision.** A refresh with unchanged stored text can advance the
  revision used to save a restored draft and let old edits overwrite newer
  text. While you return a `Draft`, keep `Document.Revision` at the revision the
  draft was edited from, until the draft is saved or discarded.
- **Lost save response.** If a save succeeds and its response is lost, later
  edits can wait for Save or for the editor to close and then conflict with the
  earlier write. Treat a request whose title and Markdown already match storage
  as a success and return the stored revision. Keep text from refused
  `Leaving` requests so it can be restored.
- **Merged or normalized saves.** The editor treats a successful revision as
  confirmation of the exact title and Markdown it sent. A later save can
  overwrite handler-side changes, including changes made while the editor is
  closing. Return a successful revision only for the exact submitted text.
  Refuse the save if storing it requires a merge or normalization.
- **Reopening with stale data.** An older payload can reopen an editor with
  old text after a successful save. On iOS, leaving the app for a moment can do
  this too. Fetch a fresh document before reopening and when the app returns.
  Use `RegisterRevisionSave` with `AutoSave` so the handler can reject writes
  from stale revisions.
- **Final save.** The editor stops retrying when it closes. Its final save can
  be lost if the app is unreachable, the title or block count exceeds the save
  limits, the session is closed, or `AutoSave` is turned off before closing.
  Keep the session registered until the final save arrives. The handler can
  retain failed edits only when it receives the request.
- **WebView link labels.** One key press at the edge of a label or inside it can
  delete the link and letters of the words around it. Line breaks, undo, cut and
  paste, and Enter at the block limit can turn a link into plain text. Deleting
  one of two matching labels can keep the wrong link. For documents edited in
  WebView, leave out `Document.Tokens` and also `TriggerItem.TokenLabel`, since
  a picked suggestion becomes the same kind of label. Links then show as
  Markdown.
- **Two people in one paragraph.** Typed text can go to the paragraph next to it
  when one refresh changes or deletes the paragraph being typed in and also
  adds one beside it.
- **Repeated saves.** With `AutoSave`, a save the handler always refuses, such
  as one over a limit, is sent again every minute while the editor is open.
  Without a `Revision` nothing marks newer text as waiting, so a new try
  overwrites what others saved during an outage. Give shared text a revision.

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
