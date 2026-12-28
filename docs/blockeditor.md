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
| `PictureSession` | `pictureSession` | Optional opaque token of `RegisterPictures` (`blp-...`, or `blu-...` when the session has an uploader). See [pictures](#pictures). |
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
JavaScript codecs) round-trip thirteen block kinds:

- `heading1`, `heading2`, `heading3` (including empty markers `#`, `##`, `###`)
- `paragraph` (preserves soft line breaks across consecutive plain lines)
- `todo` (`- [ ]`, `- [x]`, including empty items)
- `bullet` (`- `, `* `, `• `, including empty items)
- `numbered` (ASCII digits followed by `.` or `. `, renumbered canonically on render)
- `quote` (grouped `>` lines)
- `callout` (`> [!NOTE]`, `[!CALLOUT]`, `[!TIP]`, `[!INFO]`, `[!IMPORTANT]`, `[!WARNING]`, `[!CAUTION]`)
- `code` (fenced code blocks with dynamic backtick fence length >= 3 so nested triple backticks round-trip)
- `divider` (`---`, `***`, `___`)
- `picture` (a picture alone in its paragraph, see [pictures](#pictures))
- `table` (a pipe table, see [tables](#tables))

The text is Markdown that other editors also write, so a save never changes
what nobody touched. A `picture` or `table` block holds its Markdown as its
`Text`, exactly as written. It is stored as the paragraph it was in earlier
versions, and only a block someone edits is written in its clean form. An
adapter built before these kinds existed reads the same Markdown as paragraphs
and stores them unchanged.

The four codecs share one list of Markdown vectors (`codecVectors` in
`blockeditor_test.go`). The Java, JavaScript and Swift suites compare what they
make of each entry with the Go codec, and `FuzzMarkdownKeepsText` checks on
random input that an unedited document is stored as earlier versions stored it
and that no picture or table is lost.

On all three adapters, pressing Enter in a non-code block splits at the caret
without splitting pre-existing soft line breaks, and pressing Enter inside a
code block inserts a literal newline. At `MaxBlocks` (2000), Enter never drops
trailing text or the links in it.

## Pictures

A paragraph that is one picture and nothing else is a `picture` block:

```markdown
![A chart of sales](/files/chart.png)
![A chart of sales](</files/my chart (1).png> "Sales in March")
```

`ParsePicture` reads the alt text (with escaped or paired brackets), the
address (plain or in angle brackets) and an optional title in double quotes,
single quotes or parentheses. `RenderPicture` writes the clean form for an
edited block. A picture inside a line of text stays part of that text, where
`Document.Tokens` can show it as a label. A picture in a list, a quote or a
table cell is text of that block and is stored unchanged. A picture with an
empty address, or over `MaxPictureAddressBytes` (2048), `MaxPictureAltBytes`
(1024) or `MaxPictureTitleBytes` (1024), stays a paragraph.

### Loading pictures through Go

Addresses are often private. The bytes then need the app's sign-in, which only
Go has. Register a loader next to the save session:

```go
pictures, closePictures, err := blockeditor.RegisterPictures("doc-1", blockeditor.Pictures{
	Load: func(ctx context.Context, req blockeditor.PictureRequest) (blockeditor.PictureData, error) {
		if !strings.HasPrefix(req.Address, "/files/") {
			return blockeditor.PictureData{}, blockeditor.ErrNoPicture
		}
		data, err := store.ReadFile(ctx, req.DocumentID, req.Address)
		return blockeditor.PictureData{Data: data}, err
	},
})
defer closePictures()
doc.PictureSession = pictures
```

For WebView apps, also mount the picture route:

```go
app.Router().Post(blockeditor.WebViewPicturePath, blockeditor.WebViewPictureHandler())
```

- Components and pages carry only the opaque token. Addresses are resolved in
  Go, and tokens, headers and credentials never reach JavaScript, Java or Swift.
- **No session, no request.** Without `PictureSession` a picture shows as its
  alt text and nothing is fetched. A document can never make the phone call an
  outside server by itself: an editor asks Go only, and the loader decides. An
  address the loader answers with `ErrNoPicture` shows its alt text and offers
  no retry. `req.Address` comes from the document, so check it like any other
  input before fetching anything.
- `LoadPicture` accepts PNG, JPEG, GIF and WebP by their bytes, never by a name
  or a declared type, within `MaxPictureBytes` (8 MiB) and `MaxPicturePixels`
  (40 million, width times height). Anything else, SVG included, is refused.
  A loader's own error text never reaches the renderer.
- At most `MaxPictureLoads` (6) loads of a session run at once in Go, and at
  most `MaxActivePictureSessions` (64) sessions are open. A loader's context is
  cancelled after `MaxPictureLoadTime` (one minute) and an uploader's after
  `MaxPictureUploadTime` (five minutes).
- On Android, picture loads and uploads run on threads of their own, apart
  from the renderer's workers, and cancellation on a thread apart from both. A
  slow loader therefore never holds up a save.
- In the native shells the WebView adapter sends its saves and picture requests
  through `window.__gofastr_transport`, the shell's channel to Go, because a
  WebView's request interception loses request bodies. Elsewhere it uses the
  page's own requests.
- Native UIKit and Android call `blockeditorbind.LoadPicture`, `UploadPicture`
  and `CancelPicture`. `cmd/gofastr-native` wires them into
  `IOSBlockEditorBridge` on iOS.
- `WebViewPictureHandler` accepts only `POST`. A JSON body
  `{session, request, address}` is answered with the bytes of the picture. It
  refuses requests a browser marks as coming from another site, caps bodies,
  and sets `Cache-Control: no-store`, `X-Content-Type-Options: nosniff` and the
  `Gofastr-Block-Editor` header on every answer. Like `WebViewHandler` it does
  not check who is signed in: whoever has the token can load what the loader
  returns. Register one session per signed-in person and document, do not log
  the token, and close the session when access ends.

### What an editor shows

- The picture, fitted to the width of the block, keeping its shape, never
  enlarged beyond its own size and at most four fifths of the screen high. Its
  alt text is its accessible name.
- A placeholder of 16 to 9 while it loads the first time, and of the picture's
  own shape after that, so the text below does not jump.
- `Picture could not be loaded` with **Try again** when Go or the loader fails.
- A tap opens the picture large. Two fingers zoom it up to five times, a double
  tap enlarges it, and **Zoom in**, **Zoom out** and **Close picture** do the
  same without a gesture.
- Read-only documents show pictures the same way, without the edit buttons.

Everything is bounded:

| What | Bound |
| --- | --- |
| Pictures that load | Only those within about one screen of what shows. |
| Loads at once | 4 per editor. |
| Decoded size | UIKit and Android decode at most 2048 pixels on either edge. A WebView decodes what the browser decodes, within `MaxPicturePixels`. |
| Kept in memory | The pictures near the screen, plus at most 24 others, and at most 48 MiB decoded on UIKit and Android or 32 MiB of files on WebView. The ones used longest ago are freed first and load again when they come back on screen. |
| On dispose or another document | Loads are cancelled and every picture is freed. |

A refresh of the same document keeps its pictures: nothing is loaded again and
the views stay in place.

### Adding a picture

When `Pictures.Upload` is set, the session token starts with `blu-` and the
editor offers **Picture** in the block menu and, on Android and WebView, on the
insert toolbar. Without an uploader there is no such entry.

```go
pictures, closePictures, err := blockeditor.RegisterPictures("doc-1", blockeditor.Pictures{
	Load: load,
	Upload: func(ctx context.Context, up blockeditor.PictureUpload) (blockeditor.UploadedPicture, error) {
		address, err := store.AddFile(ctx, up.DocumentID, up.Name, up.Data)
		return blockeditor.UploadedPicture{Address: address}, err
	},
})
```

| Platform | Sources |
| --- | --- |
| UIKit | The system photo picker, the camera when the app was built with a camera purpose text (`--camera-usage`) and the device has one, and paste. |
| Android | The system photo picker, or the document chooser before Android 13, and paste on Android 12 and later. No camera, see [known limits](#known-limits-of-pictures-and-tables). |
| WebView | A file field for pictures, which on a phone offers the library and the camera, and paste. |

None of these needs a permission of its own. The pickers run outside the app,
the camera asks through the system when it is first used, and an app that does
not register an uploader gets no new permission and no new entry.

Before a picture is sent the editor turns it the right way up, shrinks it to at
most `MaxPictureUploadDimension` (2048 pixels on either edge), draws see-through
parts on white and writes a JPEG of at most `MaxPictureUploadBytes` (4 MiB).
HEIC photos become JPEG where the platform can read them: UIKit, Android 9 and
later, and Safari. A file over 40 MiB is not read. Go then checks that the
bytes are a complete JPEG within those bounds and drops its Exif, XMP, IPTC and
comment segments, which removes location data whatever the adapter did. The
uploader gets the bytes, a plain file name ending in `.jpg` and `image/jpeg`,
and returns the address to write into the Markdown and optionally the alt text.

While an upload runs:

- The block shows the picture with its progress and **Cancel**. A WebView page
  served over HTTP shows how far the upload is. UIKit, Android and a WebView
  inside a native shell show that it is running.
- The Markdown never holds a local path or a placeholder. A save during an
  upload stores the text without the new picture, the block keeps its place in
  the editor, and the picture is written, and saved by `AutoSave`, once Go
  returned its address.
- A refresh with newer text keeps the block where it was.
- A failure keeps the picture with **Try again** and **Remove**.
- **Leaving the document ends the upload.** Closing the editor, showing another
  document, turning read-only or changing `PictureSession` cancels the
  uploader's context, and the picture is not added. An uploader that already
  stored the file sees the cancelled context and can remove it.

A picture block has **Alt text** and **Replace**, and moves and deletes like
other blocks. Replacing keeps the old picture in the text until the new one has
its address.

## Tables

A paragraph that starts with a header row and an alignment row of as many cells
is a `table` block, in the GitHub style:

```markdown
| Item | Qty | Price |
| :--- | :---: | ---: |
| Apples \| pears | 2 | 3.50 |
```

`ParseTable` reads tables with and without outer pipes, alignment marks, pipes
escaped with a backslash (also inside inline code) and rows with too few or too
many cells: short rows are filled with empty cells and a longer row widens the
table with empty header cells, so no cell is hidden. The lines below the header
belong to the table up to the next blank line, as in GitHub. A table that
follows a line of text without a blank line stays part of that paragraph.

An untouched table is stored byte for byte. An edited one is written by
`RenderTable` in its clean form: outer pipes, one space around every cell, an
alignment row of `---`, `:---`, `:---:` or `---:`, pipes escaped, and every
cell's inline Markdown as typed.

A table over `MaxTableRows` (200, the header included), `MaxTableColumns` (20)
or `MaxTableCellBytes` (2048 per cell) stays a paragraph. The editor shows its
Markdown as text, which can be edited as text and is never cut.

In the editor:

- The table is a real grid that scrolls sideways inside its block. The page
  does not scroll sideways.
- Cells are edited in place. The keyboard's Next, Enter and Tab go to the next
  cell, Shift+Tab goes back, and Next after the last cell adds a row.
- **Add row**, **Add column**, **Delete row**, **Delete column** and the column
  alignment act on the cell that has the focus. The header row stays, and so
  does the last column. Deleting the block deletes the table. Nothing needs
  dragging.
- **Table** in the block menu inserts a table of three columns with a header
  and two rows. Android and WebView also have it on the insert toolbar.
- A cell holds its inline Markdown as text. `Document.Tokens` labels and
  triggers work in the other blocks, not in cells.
- Read-only documents show the table without fields or buttons.

### Known limits of pictures and tables

- **Camera on Android.** The Android adapter adds pictures from the photo
  picker and from paste. The renderer's camera capture belongs to its file
  tasks, which a component cannot start, so the camera is not offered there.
- **Progress on UIKit, Android and in native shells.** Go gets a picture in one
  call there, so the editor shows that an upload runs, not how far it is.
- **A picker that outlives its document.** A picture picked after the editor
  moved on to another document or picture session is dropped.
- **Undo.** Adding, replacing or deleting a picture or a table row is not on a
  field's undo history, like the editor's other block actions. Undo inside a
  cell is the field's own.
- **Focus in a changed table.** When newer text changes the table someone is
  typing in, the focus leaves the cell. An unchanged table keeps the focus and
  the cursor.
- **Typed Markdown.** A picture or table typed as Markdown into a paragraph
  becomes a block the next time the document opens.
- **WebView decoding.** A browser decodes a picture at its full size. The
  bounds on bytes, pixels and pictures kept still hold.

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

Pictures and tables on all three adapters:

- A picture's alt text is its accessible name. A picture that can be opened is
  a button named `Open picture: <alt>` on Android and WebView, and an image
  with the button trait on UIKit. Other states say what they are, such as
  `Picture: <alt>, picture could not be loaded`. An upload has a progress
  indicator named `Adding picture`. The large view is a dialog named after the
  picture, with named zoom and close buttons, and Escape closes it.
- Every cell says its place and the name of its column, such as
  `Row 2, column 3, Price`, and header cells say `Column 3 header`. WebView
  uses a real `table` with `th scope="col"`, Android reports the grid and its
  cells as a collection, and UIKit labels each field.
- Adding and deleting rows and columns, changing an alignment, and adding or
  failing to add a picture are announced.
- Text sizes follow the blocks next to them: the WebView inherits the page's
  font size, Android uses scaled pixels, and UIKit uses the editor's body font.

Live VoiceOver, TalkBack, keyboard/IME composition, simulator, emulator, and
physical device runs have not yet been executed; see
[project status](design/status.md).

## Unsupported renderers

Desktop GPU (`render/desktop`), macOS AppKit (`render/macos`), Linux GTK 4
(`render/linux`), Win32 (`render/windows`), `nativeframe` (`render/nativeframe`),
and the terminal renderer (`render/tui` and the `tui` module) do not render
`gofastr.blockeditor/v1` and treat it as an unsupported compiled component with
no silent fallback.
