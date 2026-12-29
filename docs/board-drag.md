# Dragging to a place among items

A `DropZone` normally takes a drop on the target as a whole. With
`Positions` it takes a drop between its items, which is what a card board,
a playlist or a list of chips needs. This page covers that option, the
other drag options a board uses, and how they work without dragging.

The gallery has a working board at `/lists/board`
(`examples/gallery/gallery/board.go`).

## A board

```go
card := tk.Card(tk.Body(task.Title)).
	Named("card-"+task.ID).
	A11yLabel(task.Title).
	OnTap("open", nativeui.TapParam("card", task.ID)).
	Draggable(task.ID,
		nativeui.DragHoldDelay(350),
		nativeui.DragSnapshotSource(),
		nativeui.DragEdgeScroll(),
		nativeui.DragMoveLabels("Move card", "Put card back", "Card picked up."))

column := nativeui.VStack(8, tk.Headline(col.Title),
	nativeui.VStack(8, cards...).Named("cards-"+col.ID)).
	Named("column-"+col.ID).
	A11yLabel(col.Title).
	DropTarget("move",
		nativeui.DropParam("column", col.ID),
		nativeui.DropAtPositions(nativeui.DropPositions{ContainerID: "cards-" + col.ID}))

board := nativeui.ScrollView("horizontal", nativeui.HStack(12, columns...))
```

## Items and positions

The items of a positional target are the direct children, with an ID and a
`Draggable`, of the target or of the node named by `ContainerID`. Other
children, such as a heading, are not places. The target needs an ID, or a
`ContainerID`.

`Axis` is the direction the items run in: vertical by default, or
`"horizontal"`. A horizontal row follows the layout direction, so in a
right-to-left layout the first item is on the right.

While a drag hovers, the renderer draws an insertion line in the gap the
node would open, in `IndicatorHex`, or the target's `HighlightTintHex`, or
the renderer's accent. The space past the last item and an empty target
count as the end.

## What the action receives

A positional drop sends the plain drop values and two more:

| Key | Value |
| --- | --- |
| `dragPayload` | the source's `Payload` |
| `dropTarget` | the target's node ID |
| `count`, `remove` | `"1"` and `"false"` |
| `dropBefore` | node ID of the item the node landed before, or `""` at the end |
| `dropAfter` | node ID of the item it landed after, or `""` at the start |

Both are `""` in an empty target. The dragged node is never its own
neighbor. Dropping a node where it already is sends nothing.

`nativeui.DropPlacementFrom(request.Values)` reads them, and
`placement.Insert(ids, id)` returns the new order:

```go
placement := nativeui.DropPlacementFrom(request.Values)
order = placement.Insert(order, "card-"+placement.Payload)
```

## Go decides the order

After a drop the renderer shows the node in its new place at once and runs
the action. That placement is a guess about what Go will do:

- The next tree Go sends decides where the node is. The renderer puts the
  node back where the mounted tree has it and applies the new tree in the
  same frame, so a move Go accepted does not jump. If Go put the node
  somewhere else, or left it, that is where it ends up.
- When Go accepts the action and leaves the tree as it was, the node goes back.
- When the action fails or is refused, the node goes back and the error is
  shown the way any action error is.

The order may have changed in Go since the renderer drew it, for example
when another person moved a card. Treat the neighbors as hints, as `Insert`
does: before `dropBefore` when it is still there, otherwise after
`dropAfter`, otherwise at the end.

A refresh from Go during a drag does not end the drag. The insertion line
is read again from what is under the finger, and a drop names neighbors
that still exist. The drag ends without a drop when the held node leaves
the tree, is disabled, or has its gestures changed. When the hovered target
leaves, there is nothing under the finger and a release drops nothing.

## Hold to lift, and scrolling

`DragHoldDelay(ms)` lifts the node after a still press, with a short haptic
where the platform has one. Before the lift, a touch on the node scrolls
its scroll areas in both directions and a quick touch is its `OnTap`. In a
WebView a touch follows that rule and a mouse starts the drag after it
moves 6 px, so a click stays a click. Without `DragHoldDelay` a WebView
drag starts on pointer down, as before.

`DragEdgeScroll()` scrolls the scroll areas under a held drag near their
edges: faster nearer the edge, at up to 900 points per second, stopping at
the end of the content. On each axis the innermost area that the finger is
at the edge of, and that can still scroll that way, moves first. When it
reaches its end an outer area takes over. A finger just past an area's
edge still drives it, since the edge of the screen is often outside a
padded area.

`DragSnapshotSource()` drags a picture of the node. UIKit and WebView
support it; native Android shows its label puck.

A drag ends without a drop when a second finger lands (for a source with
`DragHoldDelay` that does not use `DragTapMultiply` or
`DragMultiTouchRemove`), when the app leaves the foreground or a call takes
over, on rotation or a change of width, and on navigation. In a WebView,
Escape cancels too.

## Without dragging

Every place is reachable from VoiceOver, TalkBack and the WebView actions
bar (keyboard and screen readers) in two actions:

1. **Drop on** *column* on a node drops it at the end of that column. This
   is the existing action; on a positional target it sends the position.
2. **Move** on a node picks it up. Every other item of a positional target
   then offers **Drop before** and **Drop after**, and the picked-up node
   offers **Cancel move**. In a WebView, Escape also puts it back.

The app names these actions: `DragMoveLabels(move, cancel, hint)` on the
source and `BeforeLabel` and `AfterLabel` on the positions. The hint, when
set, is announced after the pick-up. Empty names fall back to the English
defaults above. A column is named by its `Banner`, its accessibility
label, or its ID, as before.

## Older apps and libraries

All of these fields are optional and are left out of the wire when unset.

- A renderer that does not know `positions` treats the target as a plain
  drop target and sends neither `dropBefore` nor `dropAfter`.
  `DropPlacement.Positional` is false then, and `Insert` puts the node at
  the end.
- A newer renderer with an older library never receives the fields and
  behaves as it did.
- The desktop GPU window, `nativeframe` and the terminal renderer ignore
  `Positions`, `EdgeScroll` and the move labels.

## Renderer coverage

| | UIKit | Native Android | WebView |
| --- | --- | --- | --- |
| Place among items, insertion line | Yes | Yes | Yes |
| Node shown in place while the action runs, put back on failure | Yes | Yes | Yes |
| `DragHoldDelay` | Yes | Yes | Touch; a mouse drags after 6 px |
| `DragEdgeScroll` | Yes | Yes | Yes |
| Lifted preview | Snapshot or puck | Label puck | Snapshot with `DragSnapshotSource` |
| Move, Drop before, Drop after | VoiceOver actions | TalkBack actions | Actions bar |

See [status](design/status.md) for what was run on which platform.
