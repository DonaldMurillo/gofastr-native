# Inline text composer

`Screen.Composer` pins a text field and a send button to the bottom of a
screen. Sending runs a route action with the typed text and keeps the user on
the same screen, which suits chat threads, comment lists and quick notes.

```go
nativeui.Route{
	Path: "/chat/{id}",
	Screen: func(ctx context.Context, req nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{
			Title: "#launch",
			Text:  transcript(req.Params["id"]),
			Composer: &nativeui.Composer{
				Action:      "send",
				Placeholder: "Message #launch",
				AutoScroll:  true,
			},
		}, nil
	},
	Actions: map[string]nativeui.Handle{
		"send": func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
			body := req.Values["body"]
			if body == "" {
				return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Type a message."}
			}
			if err := store(ctx, req.Params["id"], body); err != nil {
				return nativeui.Result{}, err
			}
			return nativeui.Result{Announcement: "Message sent"}, nil
		},
	},
}
```

## Fields

| Field | Default | Rules |
| --- | --- | --- |
| `Action` | none | Required. Must name a handler declared on the route. It cannot be the screen's `List.ReorderAction` or `FileDropAction`. |
| `DraftKey` | empty | Optional safe token that binds unsent input to a [destination](#keeping-a-draft-with-its-destination). |
| `ValueKey` | `"body"` | The key the text arrives under in `Request.Values`. A safe token; `row`, `_csrf` and `_gfw_selection` are reserved and rejected. |
| `InitialText` | empty | UIKit multiline text used once when the bar mounts. |
| `PersistDraft` | false | Recover [unsent text](#saving-inline-drafts-on-uikit) from the runtime draft store. Requires multiline and a stable draft key. |
| `Placeholder` | empty | Plain text, at most 256 bytes. Renderers also use it as the field's accessibility label, or `"Message"` when it is empty. |
| `SendLabel` | `"Send"` | Plain text, at most 64 bytes. UIKit always draws an icon-only send button and uses `SendLabel` as its VoiceOver label; Android and WebView show `SendLabel` as button text in plain single-line mode and use it as the accessible label (`contentDescription` / `aria-label` and `title`) on the circular `↑` button when `Multiline` or accessory actions are present. |
| `Disabled` | `false` | Shows the bar but refuses input, and Go rejects the action. |
| `AutoScroll` | `false` | See [AutoScroll and keyboard pinning](#autoscroll-and-keyboard-pinning). |
| `MaxLength` | `2000` (`nativeui.DefaultComposerMaxLength`) | Unicode code points, `0`–`8192` (`nativeui.MaxComposerLength`). Anything else fails screen validation. |
| `Multiline` | `false` | When `true`, renders an auto-growing multiline input (up to roughly 5 visible lines) inside a rounded card where Return inserts a newline on mobile/touch keyboards while Cmd/Ctrl+Enter or the Send button submits. When `false`, retains single-line Return-to-send behavior. |
| `ImagePaste` | `nil` | Enable [image paste](#pasting-an-image) in a multiline UIKit composer through the system Paste command. |
| `LeadingActions` | empty | Up to 3 (`nativeui.MaxComposerActions`) `ComposerAction` buttons on the bottom-left of the composer card's accessory rail. |
| `TrailingActions` | empty | Up to 3 (`nativeui.MaxComposerActions`) `ComposerAction` buttons on the bottom-right of the accessory rail beside the circular Send button. |
| `Header` | `nil` | Optional composable `*nativeui.View` tree rendered inside the top of the composer card above the text input (for quote/reply banners, attached chips, or context cards). Validated with the standard view tree validator, shares the screen's `maxViewNodes` budget, and reconciles on live refreshes without clearing the user's draft text. Button actions and destinations inside `Header` are admitted as non-committing actions and refused when `Composer.Disabled` is `true`. |
| `Triggers` | empty | Up to 8 (`nativeui.MaxComposerTriggers`) app-defined `ComposerTrigger` entries activated as the user types a 1–2 character printable ASCII prefix (such as `"@"`, `"#"`, `"[["`, `"/"`, or `":"`). |
| `Edit` | `nil` | Existing text to change in the composer. See [Editing existing text](#editing-existing-text). |
| `AllowEmpty` | `false` | Send works without text and the handler receives `""`. Set it while `Header` shows attachments that can go on their own. |

Each `ComposerAction` declares `ID`, plain-text `Label` (non-empty, at most 64 bytes), optional semantic `Icon` (validated against the same icon set as `Action.Icon`), and optional `Disabled`. Each `ID` must be a safe token naming a declared route action, cannot duplicate `Composer.Action` or another `ComposerAction.ID`, and cannot conflict with `List.ReorderAction` or `FileDropAction`. Enabled accessory actions run as non-committing actions so they may open pickers, presentations, or services; disabled actions (or any accessory action while `Composer.Disabled` is `true`) are refused by Go.

### Keeping a draft with its destination

If one route can point to different accounts or recipients, set `DraftKey`
to a stable, opaque, non-secret token for that account and recipient. Keep
it unchanged through typing, editing and live updates. A different key,
including adding or removing one, requires a new screen instance. The
runtime refuses a refresh, action or continuation that would carry the old
input to a different destination. The key does not save the text to disk.

Handlers receive the key from the admitted screen in `Request.ComposerDraftKey`.
Check that the destination still belongs to the active account before
staging an attachment or sending. The key itself grants no access.

### Saving inline drafts on UIKit

Give the runtime a `behavior.DraftStore` through `RuntimeOptions.Drafts` and
return a keyed composer on the room screen. For example,

```go
screen.Composer = &nativeui.Composer{
    Action: "send", Multiline: true, AutoScroll: true,
    DraftKey: roomDraftKey, PersistDraft: true,
}
```

Choose a different opaque key for every account, workspace and room. Reserve
`composer/v1/<DraftKey>` in the store for these snapshots. Do not reuse that
namespace for form drafts. Protected screens reject persistence. A runtime
without a store, or a host without the UIKit `composer` operation on `drafts/v1`,
keeps input transient. Existing keyed composers remain transient by default.

A fresh open restores plain text, including whitespace and token wire text.
If the store has no entry, UIKit uses `InitialText`. Omit that field to start
empty after a send. Live renders leave the selection and buffer alone. While
editing an existing message, the new-message draft stays separate.

UIKit checkpoints committed input after 300 ms of inactivity and flushes on
blur, departure and suspension. An empty buffer clears the stored revision.
Successful sends clear it only when no newer edit has arrived. Failed sends
keep it. This saves text only. Manage staged attachments in the app and apply
the app's retention policy to local drafts when signing out.

### Pasting an image

Set `ImagePaste` on a multiline composer to accept an image when the reader
chooses **Paste** in the text field. This adds no button or menu item.
Pasting text still replaces the selected text. Pasting an image keeps the
draft and selection intact.

```go
composer.Multiline = true
composer.ImagePaste = &nativeui.ComposerImagePaste{
	Action: "attach",
	Values: map[string]string{"draft": draftID},
}
```

Declare `attach` as a non-committing route action distinct from Send, list
reorder and file drop. Its values follow the same limits as a composer menu
item. Return the following service and register its ID in `Route.Services`.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
	ID:        "composer_paste_image",
	Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles},
}}, nil
```

In the continuation, check the draft ID in `Request.ServiceValues` against
the active draft before staging the file from a completed read. Go omits
`ImagePaste` for disabled composers, existing-message edits and connections
without UIKit's `clipboard/v1` `read-files` support. See the
[UIKit image limits and cancellation rules](../render/ios/docs/components.md#pasting-an-image-into-a-multiline-composer).

### Triggers and inline tokens

Each `ComposerTrigger` declares:

- `Prefix`: 1–2 non-whitespace printable ASCII bytes, unique per composer. Standard prefixes (`@`, `#`, `:`, `/`, `$`, etc.) match at the start of a line or after whitespace; `[[` allows spaces inside the query until `]]` or a newline.
- `Label`: optional plain text, at most 64 bytes.
- `Presentation`: `""` / `"popover"` (floating suggestion tray directly above the composer card), `"sheet"` (searchable modal sheet picker), or `"action"` (immediately dispatches `Action` with `{"trigger": prefix}` without opening a picker).
- `Action`: declared route action, required when `Presentation == "action"`, optional otherwise.
- `QueryAction`: optional declared route action dispatched (debounced) with `{"trigger": prefix, "query": query}` for live Go-backed search. When Go refreshes the screen with updated `Items`, open pickers update in place without clearing the draft.
- `Items`: up to 250 (`nativeui.MaxComposerTriggerItems`) `ComposerTriggerItem` entries per trigger, and at most 500 (`nativeui.MaxComposerTotalTriggerItems`) total across a composer.

Each `ComposerTriggerItem` declares a unique `ID` (safe token), plain-text `Label` (<= 128 bytes), optional `Subtitle` (<= 160 bytes), `Badge` (<= 32 bytes), known `Icon`, optional `#RRGGBB` `Tint`, `Keywords` (<= 160 bytes, used alongside `Label`, `Subtitle`, and `Badge` for local filtering), `InsertText` (<= 512 bytes), `TokenLabel` (<= 96 bytes), `Action` (optional declared route action), and bounded `Values` (`map[string]string`).

- When both `TokenLabel` and `InsertText` are set, renderers display a styled inline token labeled `TokenLabel` (with atomic deletion on backspace) and serialize each token to its exact `InsertText` wire value when the user sends.
- When `Action` is set on an item, selecting it dispatches `Action` with `Values` plus `"trigger"` and `"itemId"`. If `InsertText` is empty, the trigger query is removed cleanly from the input buffer.
- Every referenced `Action`, `QueryAction`, and `Item.Action` must be declared on the route, cannot collide with `Composer.Action`, `List.ReorderAction`, or `FileDropAction`, and runs as a non-committing action refused when `Composer.Disabled` is `true`.

`App.Render` fills in the defaults, so the screen your app receives back and
the screen renderers decode both carry `ValueKey`, `SendLabel` and
`MaxLength` explicitly.

## What the handler receives

- Renderers trim leading and trailing whitespace and never send empty or
  whitespace-only text unless `AllowEmpty` is set. When `Multiline` is `true`, embedded `\n` newlines are
  preserved and Go rejects empty or whitespace-only text with a `validation`
  error on `ValueKey` before the handler runs. In single-line mode, do not rely
  on client trimming alone: a plain form POST to the WebView action endpoint
  can carry anything, so check for empty text yourself.
- Go rejects text longer than `MaxLength` code points, or text that is not
  valid UTF-8, with a `validation` error on the `ValueKey` field before your
  handler runs. Renderers stop input at the limit. iOS and Android count code
  points like Go. The WebView's `maxlength` counts UTF-16 units, which is never
  fewer. Text that is longer anyway, such as a restored draft after the limit
  got smaller, stays complete. iOS and Android turn Send off until it fits.
- The composer action is a committing action, like an `Action` with
  `Commit: true`. On the runtime protocol an unexpected handler error is an
  unknown outcome that is never retried, and the action takes the runtime's
  mutation lock. Results that need a non-committing action (printing, photo
  save, status-bar appearance and similar services) are refused.

## When the text is cleared

The field clears only after Go confirms the send. If the handler returns an
error, including a `validation` `ActionError`, the text stays in the field so
the user can fix it and send again. While a send is in flight, the field and
the button are disabled, so the same text cannot be sent twice.

After a confirmed send with no navigation, text, list, table, rich-text and
view screens refresh in place from Go. The live input element and its focus
survive that refresh. On UIKit a pop or dismiss returned by a committing
action, including a composer send, also makes the revealed screen re-read
itself; a non-committing action such as Cancel does not.

## Editing existing text

Set `Edit` to change a message where the reader writes new ones:

```go
if editing != nil {
	composer.Edit = &nativeui.ComposerEdit{
		ID:      fmt.Sprintf("message-%d", editing.ID),
		Content: []nativeui.ComposerInsert{{Text: editing.Body}},
	}
	composer.SendLabel = "Save"
	composer.Header = editingBanner(editing) // names the message and has a Cancel button
}
```

- The first screen with an `ID` sets the unsent draft aside, shows `Content` and
  focuses the field. Later screens with the same `ID` keep what the reader typed,
  even when `Content` changes. Another `ID` replaces the text.
- `Content` joins plain text and tokens exactly as given, without added spaces. A
  part with a `TokenLabel` shows as a token and is sent as its `Text`. A
  single-line composer shows a line break as a space.
- The draft comes back when a screen has no `Edit`. It also comes back as soon as
  a send is confirmed, and the same `ID` then stays closed until a screen
  without it.
- `ID` is plain text of at most 128 bytes. `Content` has at most
  256 (`nativeui.MaxComposerEditParts`) parts, and its text has to fit
  `MaxLength`. For longer text, open a form.
- In a WebView, a screen that replaces the whole page loses the draft.

Read `nativeui.ComposerEditValueKey` in the send handler. An empty ID means a
new message, even if the previous edit is still in the app's screen state.
Use the app's own storage and authorization checks to save the identified edit.
Return an error for an expired or unauthorized edit so the text stays in the
composer. This example uses the default `ValueKey`, `body`.

```go
send := func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
	body := req.Values["body"]
	if id := req.Values[nativeui.ComposerEditValueKey]; id != "" {
		return nativeui.Result{}, saveAuthorizedEdit(ctx, id, body)
	}
	return nativeui.Result{}, postNewMessage(ctx, body)
}
```

## AutoScroll and keyboard pinning

With `AutoScroll` set, the content scrolls to the bottom:

- when the screen first opens. On UIKit a view screen then stays there while its
  content arrives, until the reader scrolls;
- after a confirmed send, but not after saving an `Edit`, which can be far from
  the newest message;
- on a refresh, only if the reader was already near the bottom, so a reader
  scrolled up into history is not moved;
- on UIKit, when the reader comes back from a screen that covered it, only if
  they left it near the bottom.

Across UIKit, native Android, and WebView, scrollable content (including
vertical `ViewScroll` containers inside `Screen.View`) also pins the bottom
message above the composer when the soft keyboard appears or when a multiline
composer grows taller, only while the reader is already near the bottom. A
reader scrolled up into history keeps their scroll position across keyboard
show/hide, composer focus, and composer growth, even when `AutoScroll` is set.

The scroll never moves keyboard focus.

To open a conversation at a chosen message, keep the reader's place while
older messages load above them, and load those messages near the top, see
[Opening at an item and keeping the reading place](reading-place.md).

## Renderer coverage

| Renderer | Composer |
| --- | --- |
| UIKit (`render/ios`) | Drawn at the bottom of every screen kind, above the keyboard. |
| Native Android (`render/android`) | Drawn below the content of every screen kind. Hidden in Picture-in-Picture. |
| WebView (`render/webview`, and the WebKitGTK and WebView2 hosts that show it) | A sticky `<form>` that also works as a plain POST without JavaScript. |
| Desktop GPU (`render/desktop`), AppKit (`render/macos`), Linux GTK (`render/linux`), Win32 (`render/windows`), `nativeframe`, TUI (`render/tui` and the `tui` module) | Ignored. |

On a renderer that ignores the composer, nothing draws its field or button,
and no capability tells the screen so. The composer action is then
unreachable from that renderer. If a screen must work there too, also expose
the same handler through a form or a screen `Action`.

## Accessibility identifiers

UIKit and Android use `native.composer.input`, `native.composer.send`,
`native.composer.action.<id>`, `native.composer.header`,
`native.composer.trigger.popover`, `native.composer.trigger.sheet`,
`native.composer.trigger.sheet.search`, and `native.composer.trigger.item.<id>`.
The WebView marks the elements with `data-gfw-composer-input`,
`data-gfw-composer-send`, `data-gfw-composer-action-btn="<id>"`,
`data-gfw-composer-header`, `data-gfw-composer-popover`,
`data-gfw-composer-sheet`, `data-gfw-composer-sheet-search`,
`data-gfw-composer-trigger-item="<id>"`, and `data-gfw-composer-tokens`.

## Verification

Go tests cover defaults, validation, multiline newline and whitespace checks,
accessory action bounds/duplicates/disabled refusal, `Header` view validation,
shared `maxViewNodes` budget enforcement, `Triggers` and `ComposerTriggerItem`
bounds/collisions/non-committing admission/disabled refusal, the length limit,
commit semantics and runtime round trips (`nativeui`). The WebView has SSR and
protocol tests (including `Header` rendering, trigger metadata, and single-line
default Send submission ahead of accessory buttons), Node DOM tests covering
multiline `<textarea>` auto-grow, Enter newline vs Cmd/Ctrl+Enter submit,
single-line Return-to-send with enabled and disabled accessories, in-place
accessory rail and header reconciliation on refresh, trigger detection
(`popover`, `sheet`, `action`, debounced `queryAction`), keyboard navigation
(`ArrowUp`/`ArrowDown`/`Enter`/`Escape`), inline token serialization on submit,
`Multiline` toggle refresh handling, accessory dispatch, XSS safety and
`visualViewport` scroll pinning (`render/webview/composer.test.cjs`), plus a
headless Chromium test of sending, rejection, refreshed text set as text,
`maxlength` and IME composition (`render/webview`). Android has source checks,
SDK compilation checks, and a JVM fixture of its multiline, accessory, header,
trigger detection/filtering, token serialization, and viewport-shrink
scroll-pinning helpers fed with runtime replies (`render/android`). UIKit has a
Mac Catalyst runtime check, `TestUIKitComposerRuntime` (`render/ios`), covering
single-line and multiline `UITextView` input, accessory actions, composer
`Header` views and actions, `Triggers` (`popover`, `sheet`, `action`, debounced
`queryAction`), styled inline tokens with custom `NSAttributedString.Key`,
atomic backspace deletion, wire `insertText` serialization, and keyboard/growth
scroll pinning on `ViewScroll`. The Chromium, JVM and Catalyst tests also cover
starting, cancelling and sending an edit and the draft that comes back.

NOT RUN: iOS Simulator, Android emulator, physical hardware devices, real
keyboards and IME composition on a device, VoiceOver and TalkBack.
