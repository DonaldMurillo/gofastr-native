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
| `Title` | `title` | Plain single-line UTF-8, no control characters, at most 512 bytes. |
| `Subtitle` | `subtitle` | Plain single-line UTF-8, no control characters, at most 512 bytes. |
| `Badge` | `badge` | Plain single-line UTF-8, no control characters, at most 64 bytes. |
| `Markdown` | `markdown` | Valid UTF-8 without NUL bytes, at most 1 MiB and at most 2000 parsed blocks (`MaxBlocks`). |
| `ReadOnly` | `readOnly` | Disables editing, hides the insert toolbar and save button, and shows `"Read only"`. |
| `Placeholder` | `placeholder` | Plain single-line UTF-8, no control characters, at most 256 bytes. |
| `SaveSession` | `saveSession` | Optional opaque Go save session token (`blk-...`, validated as `behavior.SafeToken`). |

`Block` validates the component identity, `Document`, optional destination map
entries (safe token keys, non-empty routes up to 4096 bytes, at most 200
entries), and the 2 MiB component payload cap (`extension.MaxComponentPayload`).
Unknown JSON fields are rejected on decode.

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
  `GofastrBlockEditorComponent.bridge` to `BlockeditorbindSave` and
  `BlockeditorbindCancel`. On Android, `GofastrBlockEditor` calls
  `blockeditorbind.Blockeditorbind.save` and `cancel`.
- **WebView (`WebViewPath` / `WebViewHandler`)**: the page posts JSON
  `{session, title, markdown}` to `/_blockeditor/save` with
  `credentials: "same-origin"` and `redirect: "manual"`. `WebViewHandler`
  accepts only `POST` (`GET` returns `405` with `Allow: POST`), caps bodies at
  2 MiB (`413` if exceeded), rejects unknown JSON fields and invalid session
  tokens (`400`), and always writes `application/json` with
  `Cache-Control: no-store`.
- **Save lifecycle and cancellation**:
  - When `ReadOnly` is true or `SaveSession` is empty, the Save button is
    hidden and disabled, and the status never claims `"Saved"`.
  - Duplicate save clicks while a save is in flight are ignored on both the
    adapter and Go sides.
  - Same-document refreshes preserve active edits and an in-flight save.
  - Switching documents, transitioning to read-only, changing `SaveSession`,
    suspending/backgrounding, or disposing the component increments the save
    generation fence (ignoring any stale completion) and calls Go `Cancel`
    (or posts `{session, cancel: true}` with `keepalive: true` from WebView).
  - Go cancels the handler's `context.Context` and records `SaveCancelled`,
    inspectable via `Status(session)` alongside `SaveIdle`, `SaveInFlight`,
    `SaveSaved`, and `SaveFailed`. Unknown or closed sessions return
    `{"ok":false,"error":"unknown save session"}` on save and `404` on WebView
    cancel.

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
