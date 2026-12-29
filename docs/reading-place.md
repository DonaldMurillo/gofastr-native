# Opening at an item and keeping the reading place

Three things let a screen behave like a conversation or a long history:
it can open at a chosen item, it keeps the reader's place when content
arrives above them, and it can load earlier content when they near the
top. They work on ordinary lists (`List.Rows` and `List.Sections`), on
`Composer` screens such as a chat, and on `view/v1` scroll views.

The gallery shows them at `/lists/history` (a list) and `/lists/thread`
(a composer screen), in `examples/gallery/gallery/history.go`.

## Open at an item: `Screen.ScrollTo`

```go
screen.ScrollTo = &nativeui.ScrollTo{
	ID:        "message-" + unreadID,
	Position:  nativeui.ScrollToCenter,
	Highlight: true,
}
```

`ID` is a list row ID or, on a view screen, a node ID. `Position` is
`ScrollToTop` (the default) or `ScrollToCenter`. Near either end of the
content the item lands as close as the content allows. `Highlight` tints
the item for about a second and a half; with Reduce Motion the tint appears
and leaves without a fade.

The renderer scrolls when the screen opens and again whenever `ScrollTo`
changes. The same value on a refresh moves nothing, so the reader's place
is kept. To scroll to an item the screen already scrolled to, change
`Token`. An ID that is not on the screen moves nothing, and is not tried
again when the item appears later.

On a `Composer` screen with `AutoScroll`, a new `ScrollTo` wins over
opening at the newest content.

## Keeping the place

When a screen's content is refreshed, the renderer remembers the first row
or node that starts inside the visible area and how far it is from the top
of that area, and scrolls so it is there again afterwards. Rows added above
the reader, and rows above that change height, then leave what is on
screen where it was. This needs stable IDs: list rows have them, and on a
view screen the nodes the reader sees need an `ID`.

A row that moved to another place, or was removed, is not used for this:
the reader stays with the rows that kept their order.

Two cases do not keep the place:

- At the very top of a screen without `LoadEarlier`, a new first row shows.
- At the end of an `AutoScroll` screen, the screen keeps following new
  content, as before.

The place is exact where the platform scrolls by fractions of a point.
Chromium rounds a scroll offset to a whole CSS pixel, so rows with
fractional heights can move by less than a pixel.

## Earlier content: `Screen.LoadEarlier`

`List.Paging` loads the next page at the end of a list from a button.
`LoadEarlier` loads the page before the first row without one:

```go
screen.LoadEarlier = &nativeui.LoadEarlier{
	Action: "earlier",
	Values: map[string]string{"thread": threadID},
	Page:   oldestLoadedID, // "" when nothing older is left
}
```

When the reader is within 160 points of the top of the screen's main
scroll area, the renderer runs `Action` with `Values` and `earlierPage`
set to `Page`. It runs once for each `Page` value while the screen is open:
it does not ask again until Go sends a different `Page`, and an empty `Page`
turns the hook off. Opening the screen again starts over.
Go refuses a run whose `earlierPage` is not the current `Page`.

The handler loads the page; the next screen has the older rows and the
next `Page`. Because the place is kept at the top of a screen with
`LoadEarlier`, the rows the reader was looking at stay put.

The action must be declared on the route, cannot commit, and cannot be the
composer, reorder or file drop action. A run that fails shows its error
and may run again after two seconds when the reader is still near the top.

## Older apps and libraries

`scrollTo` and `loadEarlier` are optional screen fields, left out of the
wire when unset. A renderer that does not know them ignores them: the
screen opens where it always did and no earlier page is asked for, so keep
another way to reach older content on screens such renderers show. The
desktop GPU window, AppKit, GTK, Win32, `nativeframe` and the terminal
renderer ignore both fields. A newer renderer with an older library never
receives them.

## Renderer coverage

| | UIKit | Native Android | WebView |
| --- | --- | --- | --- |
| `ScrollTo` on a list | Yes | Yes | Yes |
| `ScrollTo` on a view node | Yes | Yes | Yes |
| Place kept on a list refresh | Yes (already there) | Yes | Yes |
| Place kept in a view scroll | Yes | Yes | Yes |
| `LoadEarlier` | Yes | Yes | Yes |

See [status](design/status.md) for what was run on which platform.
