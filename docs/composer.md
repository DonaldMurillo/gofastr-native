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
| `ValueKey` | `"body"` | The key the text arrives under in `Request.Values`. A safe token; `row`, `_csrf` and `_gfw_selection` are reserved and rejected. |
| `Placeholder` | empty | Plain text, at most 256 bytes. Renderers also use it as the field's accessibility label, or `"Message"` when it is empty. |
| `SendLabel` | `"Send"` | Plain text, at most 64 bytes. UIKit draws an icon-only send button and uses `SendLabel` only as its VoiceOver label; Android and WebView show it as the button text. |
| `Disabled` | `false` | Shows the bar but refuses input, and Go rejects the action. |
| `AutoScroll` | `false` | See [AutoScroll](#autoscroll). |
| `MaxLength` | `2000` (`nativeui.DefaultComposerMaxLength`) | Unicode code points, `0`–`8192` (`nativeui.MaxComposerLength`). Anything else fails screen validation. |

`App.Render` fills in the defaults, so the screen your app receives back and
the screen renderers decode both carry `ValueKey`, `SendLabel` and
`MaxLength` explicitly.

## What the handler receives

- Renderers trim leading and trailing whitespace and never send empty or
  whitespace-only text. Do not rely on that: a plain form POST to the WebView
  action endpoint can carry anything, so check for empty text yourself.
- Go rejects text longer than `MaxLength` code points, or text that is not
  valid UTF-8, with a `validation` error on the `ValueKey` field before your
  handler runs. Renderers stop input at the limit. They count UTF-16 units,
  which is never fewer than Go's code points, so text a renderer accepts always
  fits.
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

## AutoScroll

With `AutoScroll` set, the content scrolls to the bottom:

- when the screen first opens;
- after a confirmed send;
- on a refresh, only if the reader was already within about 80 points or
  pixels of the bottom, so a reader scrolled up into history is not moved.

The scroll never moves keyboard focus.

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

UIKit and Android use `native.composer.input` and `native.composer.send`. The
WebView marks the elements with `data-gfw-composer-input` and
`data-gfw-composer-send`.

## Verification

Go tests cover defaults, validation, the length limit, commit semantics and
runtime round trips (`nativeui`). The WebView has SSR and protocol tests plus a
headless Chromium test of sending, rejection, refreshed text set as text,
`maxlength` and IME composition (`render/webview`). Android has source checks
and a JVM fixture of its composer helpers fed with runtime replies
(`render/android`). UIKit has a Mac Catalyst runtime check,
`TestUIKitComposerRuntime` (`render/ios`).

NOT RUN: iOS Simulator, Android emulator, hardware devices, real keyboards and
IME composition on a device, VoiceOver and TalkBack.
