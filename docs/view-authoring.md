# Writing view/v1 screens

`nativeui.View` trees can be written two ways. The struct constructors
(`TextNode`, `ButtonNode`, `WithStyle`, ...) spell out every field. The
builder methods in `nativeui/view_builder.go` chain small modifiers onto a
`View` and need no pointers or `&Struct{}` literals. Both produce the same
`View`, so they mix freely and renderers see no difference.

## Before and after

A settings card with a title, a switch, an optional warning and a save
button, first with struct literals:

```go
func settingsCard(enabled, dirty bool) nativeui.View {
	children := []nativeui.View{
		nativeui.TextNode("Sync", &nativeui.TextStyle{Size: 20, Weight: "semibold", ColorHex: "#F3F5F8"}),
		nativeui.SwitchNode("Sync over cellular", enabled, "toggle", map[string]string{"key": "cellular"}),
	}
	if dirty {
		children = append(children, nativeui.BadgeNode("Unsaved",
			&nativeui.ViewStyle{Background: nativeui.Solid("#FBBF242E"), Padding: &nativeui.EdgeInsets{Top: 4, Leading: 8, Bottom: 4, Trailing: 8}, ClipShape: "capsule"},
			&nativeui.TextStyle{Size: 13, Weight: "semibold", ColorHex: "#FBBF24"}))
	}
	save := nativeui.ButtonNode("Save", "save", nil).WithStyle(nativeui.ViewStyle{
		Background: nativeui.Solid("#6AA8FF"),
		Border:     &nativeui.BorderStyle{Radius: 10},
		Padding:    &nativeui.EdgeInsets{Top: 12, Leading: 16, Bottom: 12, Trailing: 16},
	})
	save.Typography = &nativeui.TextStyle{Size: 16, Weight: "semibold", ColorHex: "#0B1220"}
	children = append(children, save)
	return nativeui.VStack(8, children...).WithStyle(nativeui.ViewStyle{
		Background: nativeui.Solid("#1B202B"),
		Border:     &nativeui.BorderStyle{ColorHex: "#2C3443", Width: 1, Radius: 16},
		Padding:    nativeui.UniformPadding(16),
	})
}
```

The same card with the builder and design tokens:

```go
var tk = nativeui.DarkTokens()

func settingsCard(enabled, dirty bool) nativeui.View {
	return tk.Card(
		tk.Headline("Sync"),
		nativeui.Switch("Sync over cellular", enabled, "toggle").Param("key", "cellular"),
		nativeui.When(dirty, tk.Badge("Unsaved", tk.Warning)),
		tk.PrimaryButton("Save", "save"),
	)
}
```

## Modifiers return copies

Every method takes the `View` by value and returns a new one. Before it
changes `Style`, `Typography`, `Gestures`, `Animation` or the `Values` map, it
copies that part, and `Append` builds a new `Children` slice. A styled base
can be branched without either branch reaching back into it:

```go
tile := nativeui.Box().Bg(tk.SurfaceElevated).Radius(tk.RadiusLG).Padding(tk.SpaceLG)
selected := tile.Border(tk.Accent, 2, tk.RadiusLG) // tile has no border
pressed := tile.Opacity(0.6).Scale(0.98)          // tile is unchanged
```

Order matters where two methods touch the same field. `Border(hex, width,
radius)` replaces the whole border, while `Radius(r)` changes only the
radius. `Font(size, weight, color)` leaves a property alone when its argument
is zero or empty.

Methods use different names where a `View` field already has the obvious
one:

| Method | Sets |
| --- | --- |
| `Named(id)` | `ID` (same as `WithID`) |
| `Gap`, `ColGap` | `Spacing`, `ColumnSpacing` |
| `AlignItems`, `JustifyContent` | `Align`, `Justify` |
| `Lines(n)` | `MaxLines` |
| `SetDisabled(b)` | `Disabled` |
| `WithLabel`, `WithIcon`, `WithPlaceholder`, `WithKeyboard` | `Label`, `Icon`, `Placeholder`, `Keyboard` |
| `AsSecure`, `AsMultiline`, `LimitLength(n)`, `OnChange(action)` | text input fields |
| `Stepped(step)`, `AsMenu()`, `ContentFit(mode)` | `Step`, `PickerStyle`, `ContentMode` |
| `Tint`, `PlaceholderColor`, `Backdrop`, `DismissWith` | `TintHex`, `PlaceholderHex`, `BackdropHex`, `DismissAction` |
| `Param`, `Params` | `Values` |
| `Navigate(route)` | `Destination` |
| `A11y`, `A11yLabel`, `A11yHint`, `A11yID` | accessibility fields |

Style modifiers cover background (`Bg`, `BgLinear`, `BgRadial`, `Blur`),
border and shadow (`Border`, `BorderGradient`, `Radius`, `Shadow`), padding
(`Padding`, `PaddingXY`, `PaddingEdges` in top, leading, bottom, trailing
order), size (`Flex`, `Width`, `Height`, `Size`, `MinSize`, `MaxSize`,
`WidthFrac`, `HeightFrac`, `AspectRatio`), transforms (`Opacity`, `Rotate`,
`Scale`, `Offset`) and clipping (`ClipToBounds`, `ClipCircle`, `ClipCapsule`,
`ClipRounded`). Text modifiers are `Font`, `FontSize`, `FontWeight`,
`TextColor`, `TextAlign`, `Tabular`, `Monospace`, `AdjustsToFit` and
`TextShadow`.

## Gestures and animation

Gestures and animations take functional options instead of struct pointers.
Adding one gesture keeps the others on the node.

```go
row := tk.Card(tk.Body(task.Title)).
	Named("task-"+task.ID).
	OnTap("open", nativeui.TapParam("id", task.ID), nativeui.TapFlash("#FFFFFF22")).
	OnHold("menu", nativeui.HoldDelay(400), nativeui.HoldHaptic("medium")).
	Draggable(task.ID, nativeui.DragPreview(task.Title, tk.Accent)).
	Animate("spring", 300, nativeui.AnimDamping(0.8))

trash := nativeui.Box(tk.Caption("Drop to delete")).
	Padding(tk.SpaceLG).
	DropTarget("delete", nativeui.DropHighlight(tk.Danger+"33"), nativeui.DropBanner("Deleted"))
```

The options are `TapHaptic`, `TapFlash`, `TapGuard`, `TapGuardEdges`,
`TapParam(s)`; `HoldDelay`, `HoldRepeat`, `HoldDragCancel`, `HoldHaptic`,
`HoldParam(s)`; `DragPreview`, `DragMultiTouchRemove`, `DragSwirl`,
`DragBanners`, `DragExcludeTarget`, `DragSnapshotSource`, `DragHoldDelay`,
`DragExtractFrom`, `DragEdgeScroll`, `DragMoveLabels`; `DropHighlight`,
`DropBanner`, `DropParam(s)`, `DropAtPositions`; and
`AnimDelay`, `AnimDamping`, `AnimRepeat`, `AnimInfinite`, `AnimAutoReverse`.
`WithMotion` still attaches a motion driver next to them, and
`OnScrub(ScrubAction{...})` attaches a press-and-hold vertical scrub gauge.

### Hold-to-drag and extracted previews (`DragHoldDelay`, `DragExtractFrom`)

`DragHoldDelay(ms)` sets `DragSource.HoldDelayMs`. It accepts 50–3000 ms, and
0 (the default) turns it off; Go rejects other values. With a delay, UIKit
and native Android start the drag only after a still press of that length,
so a quick touch on the same node stays an `OnTap`. Pan-to-drag is off: a
finger that moves more than 14 points (dp on Android) before the delay ends
cancels the drag for that touch.

Beside `OnHold` on UIKit, both can fire. If `HoldDelayMs` is shorter than
the hold's delay, the drag starts first and cancels the pending hold. If it
is longer, the hold fires and the drag still starts when `HoldDelayMs` ends.
On Android a touch on a draggable node does not start its `OnHold`, with or
without `HoldDelayMs`; the hold stays reachable through TalkBack's long-press
action. On Android
a second finger that lands before the delay does not start the drag early;
`TapMultiply` and `MultiTouchRemove` count fingers once it has started. On
UIKit the hold recognizer expects one finger, and a second finger before the
delay is not verified.

`DragExtractFrom(id)` sets `DragSource.ExtractFromID` to the id of another
node, usually an image. While the drag runs, that node dims to 26% of its own
opacity and shrinks (UIKit also pulls it toward the finger and lifts its
image into a circular drag preview). When the drag ends or is cancelled the
node returns to its own opacity and transform, including a style `Opacity`
below 1. Go checks only that the id is a safe token: an id that is not in the
tree is a silent no-op. With `DragSnapshotSource`, UIKit drags the snapshot
and skips the extraction, while Android, which has no snapshot preview, still
dims and shrinks the node. UIKit also skips it when the node has no image and
cannot be rendered (zero size).

WebView honors `HoldDelayMs` for touch: a still press lifts the node, and a
touch that moves first scrolls. A mouse starts the drag after it moves 6 px.
WebView ignores `ExtractFromID`. Desktop GPU and `nativeframe` ignore both
fields, so drags there still start on pointer move. The VoiceOver and
TalkBack "Drop on" custom actions ignore both fields.

### A place among items (`DropAtPositions`)

`DropAtPositions` lets a target take a drop between its items and send
`dropBefore` and `dropAfter`; `DragEdgeScroll` scrolls the areas under a
held drag; `DragMoveLabels` names the actions that move a node without
dragging. See [Dragging to a place among items](board-drag.md).

### Press-and-hold scrub (`OnScrub`)

`OnScrub` sends `Action` once on release with `Values` merged with `"value"`
and `"delta"` (overwriting any keys of those names in `Values`). Both numbers
are computed on the client from the last `InitialValue` it received and are not
re-clamped by Go on dispatch, so the Go handler should clamp `"value"` against
its own bounds and decide whether to apply `"value"` or `"delta"` if another
update arrived during the gesture. When `TapHoldAction` is set and the user
releases inside the center deadzone with `delta == 0`, the renderer dispatches
`TapHoldAction` with `TapHoldValues`. `InitialValue`, `MinValue` and `MaxValue`
must stay within ±1e9 (`MinValue <= InitialValue <= MaxValue` when set). UIKit
and WebView show a trailing vertical gauge and readout; Android emits haptic
ticks without a visual gauge; desktop and `nativeframe` ignore `OnScrub`.

### Freehand drawing (`OnDraw`)

Use `view.OnDraw(nativeui.DrawAction{Action: "draw"})` on a drawing surface
and register the action on its route. Native UIKit and Android collect
multiple strokes and dispatch after the quiet period set by `CommitDelayMs`
(380 ms by default). The action receives a JSON string in `strokes` with at
most eight strokes and up to 32 sampled points per stroke. Each coordinate
and the bounding-box center in `cx` and `cy` are normalized to 0–1000
within the view. These three fields take precedence over keys in `Values`.

`MinTouches` accepts 0–5. With 0 or 1, simultaneous fingers draw separate
strokes in lift order and the quiet period starts after all fingers lift.
Use 2–5 to keep single-finger input available to the underlying content.
Each recognized multi-finger gesture traces one stroke along the centroid
of the fingers. Points before the required finger count are skipped. Android
starts on the threshold finger-down and ends the stroke when the count
drops below the threshold. UIKit starts once the pan recognizes movement
and skips samples below the threshold while the pan remains active.

WebView, desktop GPU, and `nativeframe` ignore this gesture. UIKit and
Android have no VoiceOver or TalkBack action for freehand drawing. Provide a
separate accessible control when drawing is the only way to invoke an
operation.

### Multi-finger tap (`OnMultiTap`)

Use `view.OnMultiTap(nativeui.MultiTapAction{Action: "undo", Touches: 2})`
and register the action on its route. The fields are:

- `Action` and `Values`: the route action and its values. `Action` may be
  empty when `LocalMutation` is set.
- `Touches`: the finger count, 2–4. 0 means 2. Go rejects other values.
- `Haptic`: played by UIKit. Android plays its standard key-press feedback,
  as it does for `OnTap`.
- `FlashHex`: a press wash shown when the multi-tap fires.
- `AccessibilityLabel`: the name of the screen-reader action (see below), at
  most 120 bytes.
- `LocalMutation`: a client-side local-state change, validated against the
  declared local state like `OnTap`'s.

UIKit and native Android fire the action when the last finger lifts, if at
least `Touches` fingers landed, the touch lasted at most 450 ms, and no
finger moved more than 24 points (or `OnHold`'s `DragCancelPt` when that is
larger). A second finger cancels any pending `OnTap` or `OnHold` on the same
node, so one touch never triggers both. If the hold fired before the second
finger landed, the multi-tap does not fire. A touch during a gesture
cooldown does not fire. Single-finger taps keep their timing: `OnTap` fires
on lift as before.

With `Draggable` or `Motion`, fingers that land and lift without dragging
make a multi-tap, and a touch that has started a drag never does. On Android
a second finger that lands before the drag starts makes the touch a
multi-tap, so a drag that uses `TapMultiply` or `MultiTouchRemove` must start
with one finger on a node that also has `OnMultiTap`. On Android a second
finger also ends a pending `OnScrub`.

Beside `OnTap` or `OnHold`, the multi-tap is a VoiceOver or TalkBack custom
action named `AccessibilityLabel`, or `<N>-finger tap` when that is empty.
Without `OnTap` and `OnHold` there is no custom action: VoiceOver
activation, TalkBack, keyboard and Switch Access activation dispatch the
multi-tap, and `AccessibilityLabel` is unused. A disabled node offers
neither.

WebView, desktop GPU, and `nativeframe` ignore `OnMultiTap`. See
`docs/design/status.md` for what has been verified.

## Conditions and lists

`When(cond, view)` returns a zero `View` when `cond` is false. A zero view is
not a valid node, so put it only where zero views are dropped: the `*Compact`
containers (`VStackCompact`, `HStackCompact`, `ZStackCompact`, `BoxCompact`,
`GridCompact`, `AdaptiveGridCompact`, `ScrollCompact`), the overlays
(`Sheet`, `CenterModal`, `Popover`, `FullScreenOverlay`), `Append`,
`CompactViews` and `MapViews`. `tk.Card` and `tk.Sheet` drop them too.

```go
rows := nativeui.MapViews(tasks, func(i int, t Task) nativeui.View {
	return nativeui.When(!t.Archived, taskRow(t))
})

body := nativeui.VStackCompact(tk.SpaceLG,
	tk.Title("Tasks"),
	nativeui.If(len(rows) == 0, tk.Muted("Nothing to do."), nativeui.VStack(tk.SpaceSM, rows...)),
	nativeui.When(canEdit, tk.PrimaryButton("New task", "new")),
)
```

## Leaf constructors

`Text(s)`, `Button(label, action)`, `IconButton(icon, a11yLabel, action)`,
`Badge(label)`, `Switch(label, checked, action)`, `Divider(hex)`,
`ImageView(source)`, `TextInput(value, action)`, `Slider(value, lo, hi,
action)` and `Picker(options, selected, action)` with `PickerOption(value,
label)` cover the common controls. `ImageView` and `PickerOption` have those
names because the package already has `Image` and `Option` types. `Stop(hex,
location)` builds a gradient stop for `BgLinear`, `BgRadial` and
`BorderGradient`.

## Design tokens

`DesignTokens` holds a palette, a spacing scale (`SpaceXS` to `SpaceXL`),
corner radii (`RadiusSM`, `RadiusMD`, `RadiusLG`, `RadiusPill`) and type sizes
(`SizeCaption` to `SizeDisplay`). `DarkTokens()` and `LightTokens()` are the
presets. In both, every text color reaches a 4.5:1 contrast ratio on
`Canvas`, `Surface` and `SurfaceElevated`, and `AccentInk` reaches it on
`Accent` and `Danger`; the unit tests check this. Copy a preset and change
fields to make your own:

```go
brand := nativeui.LightTokens()
brand.Accent = "#0F766E"
```

Token methods build styled views: `Display`, `Title`, `Headline`, `Body`,
`Caption`, `Muted`, `Card`, `PrimaryButton`, `SecondaryButton`,
`DangerButton`, `Badge(label, hex)`, `Divider`, `TextInput(value,
placeholder, action)` and `Sheet(open, dismissAction, children...)`. Their
results are ordinary views, so any modifier can follow them.

`tk.ScreenTheme(fullBleed)` returns the matching `*ScreenTheme`:

```go
func screen(ctx context.Context, req nativeui.Request) (nativeui.Screen, error) {
	root := nativeui.VStackCompact(tk.SpaceLG,
		tk.Title("Settings"),
		settingsCard(prefs.Cellular, prefs.Dirty),
	).Padding(tk.SpaceLG).SafeArea()
	return nativeui.Screen{Title: "Settings", View: &root, Theme: tk.ScreenTheme(false)}, nil
}
```

On macOS (`--renderer webview`, `--renderer gpu`, and `--renderer native`),
`FullBleed: true` extends window content under a transparent, hidden title bar
alongside the traffic-light window controls. `Request.Viewport.Titlebar`
reports the overlaid title-bar band height and leading clearance (zero in
native full-screen mode or when a standard title bar is shown), so a custom top
bar can sit beside the traffic lights while `.SafeArea()` keeps lower content
below the title bar:

```go
topBar := nativeui.HStack(8,
	nativeui.Box().Width(req.Viewport.Titlebar.Leading),
	workspacePicker,
	nativeui.Spacer(1),
).Height(max(38, req.Viewport.Titlebar.Height))
```

The builder does not validate anything itself. `App.Render` validates the
finished tree as before, so an undeclared action, a bad hex color or an
out-of-range value is still reported there.

## Client-side local state and animation sequences

Nodes can declare UI-thread local state with `WithLocalState`, bind to it with
`WithBindings`, and mutate it with `WithLocalMutation`,
`WithDismissLocalMutation`, `TapLocal`, `HoldLocal`, or chained
`AnimateSequence` steps (`AnimTriggerKey`, `AnimOnComplete`,
`AnimOnCompleteAction`).

Client-side `LocalState` is strictly for UI presentation. It never gates Go
action authorization: Go authorizes actions inside a closed `OpenKey` overlay,
inside nodes hidden by a `Visible` binding, and from `OnCompleteAction` even on
a `Disabled` node. Always enforce authorization and state preconditions inside
your Go action handlers.
