package nativeui

import (
	"maps"
	"slices"
)

// This file adds a chainable authoring layer over View. Every method takes
// View by value and returns a new View. Before a method changes a nested
// struct (Style, Typography, Gestures, Animation) or the Values map, it copies
// it, so a styled base View can be branched into variants without either
// variant changing the base:
//
//	card := nativeui.Box().Bg("#151922").Radius(16).Padding(16)
//	warn := card.Bg("#7F1D1D") // card keeps its own background
//
// Methods that would share a name with a View field use another name:
// Gap sets Spacing, AlignItems sets Align, Lines sets MaxLines, A11yLabel
// sets AccessibilityLabel and so on. The existing constructors (TextNode,
// ButtonNode, WithStyle, ...) keep working and mix freely with these methods.

// --- copy-on-write helpers ---

func (v View) editStyle(edit func(*ViewStyle)) View {
	var s ViewStyle
	if v.Style != nil {
		s = cloneViewStyle(*v.Style)
	}
	edit(&s)
	v.Style = &s
	return v
}

func (v View) editTypography(edit func(*TextStyle)) View {
	var t TextStyle
	if v.Typography != nil {
		t = cloneTextStyle(*v.Typography)
	}
	edit(&t)
	v.Typography = &t
	return v
}

func (v View) editGestures(edit func(*ViewGestures)) View {
	var g ViewGestures
	if v.Gestures != nil {
		g = cloneViewGestures(*v.Gestures)
	}
	edit(&g)
	v.Gestures = &g
	return v
}

func (v View) editBorder(edit func(*BorderStyle)) View {
	return v.editStyle(func(s *ViewStyle) {
		if s.Border == nil {
			s.Border = &BorderStyle{}
		}
		edit(s.Border)
	})
}

func mergeValues(dst map[string]string, src map[string]string) map[string]string {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]string, len(src))
	}
	maps.Copy(dst, src)
	return dst
}

// --- identity and layout ---

// Named returns a copy of v with a stable node identity. It is the same as
// WithID and reads well at the end of a chain.
func (v View) Named(id string) View { v.ID = id; return v }

// Gap returns a copy of v with the stack or grid row spacing set.
func (v View) Gap(spacing float64) View { v.Spacing = spacing; return v }

// ColGap returns a copy of a grid with the column spacing set.
func (v View) ColGap(spacing float64) View { v.ColumnSpacing = spacing; return v }

// AlignItems returns a copy of v with cross-axis alignment set: "leading",
// "center", "trailing", "fill", or a ZStack corner or edge such as
// "top-leading".
func (v View) AlignItems(align string) View { v.Align = align; return v }

// JustifyContent returns a copy of v with main-axis distribution set:
// "start", "center", "end", "space-between" or "equal".
func (v View) JustifyContent(justify string) View { v.Justify = justify; return v }

// Append returns a copy of v with children added after its current ones.
// Zero views, such as When returns for a false condition, are dropped.
func (v View) Append(children ...View) View {
	extra := CompactViews(children...)
	if len(extra) == 0 {
		return v
	}
	out := make([]View, 0, len(v.Children)+len(extra))
	out = append(out, v.Children...)
	v.Children = append(out, extra...)
	return v
}

// --- background, border and shadow ---

// Bg returns a copy of v with a solid "#RRGGBB" or "#RRGGBBAA" background.
func (v View) Bg(hex string) View {
	return v.editStyle(func(s *ViewStyle) { s.Background = Solid(hex) })
}

// BgLinear returns a copy of v with a linear gradient background. angleDeg 0
// runs bottom to top and 180 top to bottom.
func (v View) BgLinear(angleDeg float64, stops ...ColorStop) View {
	return v.editStyle(func(s *ViewStyle) {
		s.Background = LinearGradientFill(angleDeg, slices.Clone(stops)...)
	})
}

// BgRadial returns a copy of v with a radial gradient background.
func (v View) BgRadial(stops ...ColorStop) View {
	return v.editStyle(func(s *ViewStyle) {
		s.Background = RadialGradientFill(slices.Clone(stops)...)
	})
}

// Blur returns a copy of v with a material blur behind it: "dark",
// "ultra-thin-dark", "light" or "system".
func (v View) Blur(style string) View {
	return v.editStyle(func(s *ViewStyle) { s.Blur = style })
}

// Border returns a copy of v with its border replaced by a solid stroke of
// width points and corners of radius points.
func (v View) Border(hex string, width, radius float64) View {
	return v.editStyle(func(s *ViewStyle) {
		s.Border = &BorderStyle{ColorHex: hex, Width: width, Radius: radius}
	})
}

// BorderGradient returns a copy of v with its border replaced by a linear
// gradient stroke.
func (v View) BorderGradient(angleDeg, width, radius float64, stops ...ColorStop) View {
	return v.editStyle(func(s *ViewStyle) {
		s.Border = &BorderStyle{
			Gradient: &Gradient{Kind: "linear", AngleDeg: angleDeg, Stops: slices.Clone(stops)},
			Width:    width,
			Radius:   radius,
		}
	})
}

// Radius returns a copy of v with the corner radius set, keeping any border
// color and width.
func (v View) Radius(radius float64) View {
	return v.editBorder(func(b *BorderStyle) { b.Radius = radius })
}

// Shadow returns a copy of v with a drop shadow or glow. opacity is 0..1 and
// dx, dy offset it in points.
func (v View) Shadow(hex string, radius, opacity, dx, dy float64) View {
	return v.editStyle(func(s *ViewStyle) {
		s.Shadow = &ShadowStyle{ColorHex: hex, Radius: radius, Opacity: opacity, DX: dx, DY: dy}
	})
}

// --- padding and size ---

// Padding returns a copy of v with equal padding on all four sides.
func (v View) Padding(all float64) View {
	return v.editStyle(func(s *ViewStyle) { s.Padding = UniformPadding(all) })
}

// PaddingXY returns a copy of v with horizontal padding on the leading and
// trailing sides and vertical padding on the top and bottom.
func (v View) PaddingXY(horizontal, vertical float64) View {
	return v.editStyle(func(s *ViewStyle) {
		s.Padding = &EdgeInsets{Top: vertical, Leading: horizontal, Bottom: vertical, Trailing: horizontal}
	})
}

// PaddingEdges returns a copy of v with per-edge padding, in EdgeInsets
// order: top, leading, bottom, trailing.
func (v View) PaddingEdges(top, leading, bottom, trailing float64) View {
	return v.editStyle(func(s *ViewStyle) {
		s.Padding = &EdgeInsets{Top: top, Leading: leading, Bottom: bottom, Trailing: trailing}
	})
}

// Flex returns a copy of v that takes a share f of the free space in its stack.
func (v View) Flex(f float64) View {
	return v.editStyle(func(s *ViewStyle) { s.Flex = f })
}

// Width returns a copy of v with a fixed width in points.
func (v View) Width(w float64) View {
	return v.editStyle(func(s *ViewStyle) { s.Width = w })
}

// Height returns a copy of v with a fixed height in points.
func (v View) Height(h float64) View {
	return v.editStyle(func(s *ViewStyle) { s.Height = h })
}

// Size returns a copy of v with a fixed width and height in points.
func (v View) Size(w, h float64) View {
	return v.editStyle(func(s *ViewStyle) { s.Width, s.Height = w, h })
}

// MinSize returns a copy of v with a minimum width and height. Pass 0 to
// leave a dimension unbounded.
func (v View) MinSize(w, h float64) View {
	return v.editStyle(func(s *ViewStyle) { s.MinWidth, s.MinHeight = w, h })
}

// MaxSize returns a copy of v with a maximum width and height. Pass 0 to
// leave a dimension unbounded.
func (v View) MaxSize(w, h float64) View {
	return v.editStyle(func(s *ViewStyle) { s.MaxWidth, s.MaxHeight = w, h })
}

// WidthFrac returns a copy of v sized to a share (0 < f <= 1) of its
// parent's width.
func (v View) WidthFrac(f float64) View {
	return v.editStyle(func(s *ViewStyle) { s.WidthFraction = f })
}

// HeightFrac returns a copy of v sized to a share (0 < f <= 1) of its
// parent's height.
func (v View) HeightFrac(f float64) View {
	return v.editStyle(func(s *ViewStyle) { s.HeightFraction = f })
}

// AspectRatio returns a copy of v that keeps width/height at r.
func (v View) AspectRatio(r float64) View {
	return v.editStyle(func(s *ViewStyle) { s.AspectRatio = r })
}

// --- transforms ---

// Opacity returns a copy of v drawn at opacity 0..1.
func (v View) Opacity(o float64) View {
	return v.editStyle(func(s *ViewStyle) { s.Opacity = &o })
}

// Rotate returns a copy of v rotated by deg degrees (-360..360).
func (v View) Rotate(deg float64) View {
	return v.editStyle(func(s *ViewStyle) { s.RotationDeg = deg })
}

// Scale returns a copy of v scaled by factor (0.05..10).
func (v View) Scale(factor float64) View {
	return v.editStyle(func(s *ViewStyle) { s.Scale = factor })
}

// Offset returns a copy of v moved by x, y points after layout.
func (v View) Offset(x, y float64) View {
	return v.editStyle(func(s *ViewStyle) { s.OffsetX, s.OffsetY = x, y })
}

// --- container behavior and clipping ---

// SafeArea returns a copy of v whose content stays inside the safe area.
func (v View) SafeArea() View {
	return v.editStyle(func(s *ViewStyle) { s.SafeArea = true })
}

// ScrollIndicator returns a copy of a scroll view that shows or hides its
// scroll indicator.
func (v View) ScrollIndicator(show bool) View {
	return v.editStyle(func(s *ViewStyle) { s.ShowsIndicator = show })
}

// ClipToBounds returns a copy of v that clips its content to its bounds.
func (v View) ClipToBounds() View {
	return v.editStyle(func(s *ViewStyle) { s.ClipToBounds = true })
}

// ClipCircle returns a copy of v clipped to a circle (half its shorter side).
func (v View) ClipCircle() View {
	return v.editStyle(func(s *ViewStyle) { s.ClipShape = "circle" })
}

// ClipCapsule returns a copy of v clipped to a capsule with fully rounded ends.
func (v View) ClipCapsule() View {
	return v.editStyle(func(s *ViewStyle) { s.ClipShape = "capsule" })
}

// ClipRounded returns a copy of v clipped to a rounded rectangle of radius
// points. It also sets the border radius, which the clip shape uses.
func (v View) ClipRounded(radius float64) View {
	return v.editStyle(func(s *ViewStyle) {
		s.ClipShape = "rounded-rect"
		if s.Border == nil {
			s.Border = &BorderStyle{}
		}
		s.Border.Radius = radius
	})
}

// MultiTouch returns a copy of v that accepts several simultaneous touches.
func (v View) MultiTouch() View {
	return v.editStyle(func(s *ViewStyle) { s.MultiTouch = true })
}

// --- typography ---

// Font returns a copy of v with text size, weight and color set. A zero size
// or an empty weight or color leaves that property as it was.
func (v View) Font(size float64, weight, colorHex string) View {
	return v.editTypography(func(t *TextStyle) {
		if size != 0 {
			t.Size = size
		}
		if weight != "" {
			t.Weight = weight
		}
		if colorHex != "" {
			t.ColorHex = colorHex
		}
	})
}

// FontSize returns a copy of v with the text size set in points (6..200).
func (v View) FontSize(size float64) View {
	return v.editTypography(func(t *TextStyle) { t.Size = size })
}

// FontWeight returns a copy of v with the text weight set: "light",
// "regular", "medium", "semibold", "bold" or "heavy".
func (v View) FontWeight(weight string) View {
	return v.editTypography(func(t *TextStyle) { t.Weight = weight })
}

// TextColor returns a copy of v with the text color set.
func (v View) TextColor(hex string) View {
	return v.editTypography(func(t *TextStyle) { t.ColorHex = hex })
}

// TextAlign returns a copy of v with text alignment set: "leading",
// "center" or "trailing".
func (v View) TextAlign(align string) View {
	return v.editTypography(func(t *TextStyle) { t.Align = align })
}

// Tabular returns a copy of v that draws digits at equal widths.
func (v View) Tabular() View {
	return v.editTypography(func(t *TextStyle) { t.Tabular = true })
}

// Monospace returns a copy of v drawn in the platform monospace font.
func (v View) Monospace() View {
	return v.editTypography(func(t *TextStyle) { t.Monospace = true })
}

// AdjustsToFit returns a copy of v whose text shrinks to fit its width.
func (v View) AdjustsToFit() View {
	return v.editTypography(func(t *TextStyle) { t.AdjustsToFit = true })
}

// TextShadow returns a copy of v with a shadow under its glyphs.
func (v View) TextShadow(hex string, radius, opacity, dx, dy float64) View {
	return v.editTypography(func(t *TextStyle) {
		t.Shadow = &ShadowStyle{ColorHex: hex, Radius: radius, Opacity: opacity, DX: dx, DY: dy}
	})
}

// Lines returns a copy of a text node limited to n lines (0 is unlimited).
func (v View) Lines(n int) View { v.MaxLines = n; return v }

// --- controls ---

// SetDisabled returns a copy of v that is disabled when disabled is true.
// A disabled control cannot dispatch its action.
func (v View) SetDisabled(disabled bool) View { v.Disabled = disabled; return v }

// WithLabel returns a copy of v with Label set. A text input, slider or
// picker uses it as its accessible name.
func (v View) WithLabel(label string) View { v.Label = label; return v }

// WithIcon returns a copy of v with a symbol shown beside its label.
func (v View) WithIcon(icon Icon) View { v.Icon = icon; return v }

// WithPlaceholder returns a copy of a text input with hint text shown while
// it is empty.
func (v View) WithPlaceholder(placeholder string) View { v.Placeholder = placeholder; return v }

// AsSecure returns a copy of a text input that hides what is typed.
func (v View) AsSecure() View { v.Secure = true; return v }

// AsMultiline returns a copy of a text input that accepts several lines.
func (v View) AsMultiline() View { v.Multiline = true; return v }

// WithKeyboard returns a copy of a text input with a keyboard layout:
// "email", "number", "decimal", "phone", "url" or "search".
func (v View) WithKeyboard(keyboard string) View { v.Keyboard = keyboard; return v }

// LimitLength returns a copy of a text input that accepts at most n
// characters.
func (v View) LimitLength(n int) View { v.MaxLength = n; return v }

// OnChange returns a copy of a text input that runs action as its text
// changes, with "value" merged into Values.
func (v View) OnChange(action string) View { v.ChangeAction = action; return v }

// Stepped returns a copy of a slider that snaps to multiples of step.
func (v View) Stepped(step float64) View { v.Step = step; return v }

// AsMenu returns a copy of a picker shown as a menu instead of a segmented row.
func (v View) AsMenu() View { v.PickerStyle = "menu"; return v }

// ContentFit returns a copy of an image with a content mode: "contain",
// "cover", "fill" or "center".
func (v View) ContentFit(mode string) View { v.ContentMode = mode; return v }

// Tint returns a copy of v with TintHex set: a divider's or vector's color,
// a template image's tint, or a control's accent.
func (v View) Tint(hex string) View { v.TintHex = hex; return v }

// PlaceholderColor returns a copy of an image with the color that fills its
// box while it loads or when it fails.
func (v View) PlaceholderColor(hex string) View { v.PlaceholderHex = hex; return v }

// Backdrop returns a copy of an overlay with its scrim color set.
func (v View) Backdrop(hex string) View { v.BackdropHex = hex; return v }

// DismissWith returns a copy of an overlay that runs action when its scrim is
// tapped or Escape or Back is pressed.
func (v View) DismissWith(action string) View { v.DismissAction = action; return v }

// Param returns a copy of v with key=value added to the values its action
// sends.
func (v View) Param(key, value string) View {
	v.Values = maps.Clone(v.Values)
	if v.Values == nil {
		v.Values = make(map[string]string, 1)
	}
	v.Values[key] = value
	return v
}

// Params returns a copy of v with every entry of values added to the values
// its action sends.
func (v View) Params(values map[string]string) View {
	v.Values = mergeValues(maps.Clone(v.Values), values)
	return v
}

// Navigate returns a copy of a button that opens the route at destination
// instead of running an action. A button cannot set both.
func (v View) Navigate(destination string) View { v.Destination = destination; return v }

// --- accessibility ---

// A11y returns a copy of v with its accessibility label, hint and identifier
// set. Empty arguments leave that property as it was.
func (v View) A11y(label, hint, id string) View {
	if label != "" {
		v.AccessibilityLabel = label
	}
	if hint != "" {
		v.AccessibilityHint = hint
	}
	if id != "" {
		v.AccessibilityID = id
	}
	return v
}

// A11yLabel returns a copy of v with the name assistive technology reads.
func (v View) A11yLabel(label string) View { v.AccessibilityLabel = label; return v }

// A11yHint returns a copy of v with the hint assistive technology reads after
// the label.
func (v View) A11yHint(hint string) View { v.AccessibilityHint = hint; return v }

// A11yID returns a copy of v with an identifier for UI tests.
func (v View) A11yID(id string) View { v.AccessibilityID = id; return v }

// --- gestures ---

// TapOption configures a tap gesture added with View.OnTap.
type TapOption func(*ViewAction)

// TapHaptic plays feedback on tap: "light", "medium", "heavy", "rigid",
// "soft", "selection", "success", "warning" or "error".
func TapHaptic(haptic string) TapOption { return func(a *ViewAction) { a.Haptic = haptic } }

// TapFlash washes the node in hex on touch down, fading out over 220ms.
func TapFlash(hex string) TapOption { return func(a *ViewAction) { a.FlashHex = hex } }

// TapGuard ignores taps within pt points of every edge.
func TapGuard(pt float64) TapOption { return func(a *ViewAction) { a.GuardInset = pt } }

// TapGuardEdges ignores taps within per-edge points (top, leading, bottom,
// trailing).
func TapGuardEdges(top, leading, bottom, trailing float64) TapOption {
	return func(a *ViewAction) {
		a.GuardInsets = &EdgeInsets{Top: top, Leading: leading, Bottom: bottom, Trailing: trailing}
	}
}

// TapParams adds values to what the tap action sends.
func TapParams(values map[string]string) TapOption {
	return func(a *ViewAction) { a.Values = mergeValues(a.Values, values) }
}

// TapParam adds key=value to what the tap action sends.
func TapParam(key, value string) TapOption {
	return TapParams(map[string]string{key: value})
}

// TapLocal applies m to client-side local state on tap before Action runs.
// With a local mutation, Action may be empty.
func TapLocal(m LocalMutation) TapOption {
	return func(a *ViewAction) { a.LocalMutation = cloneLocalMutation(&m) }
}

// OnTap returns a copy of v that runs action when tapped.
func (v View) OnTap(action string, opts ...TapOption) View {
	tap := ViewAction{Action: action}
	for _, opt := range opts {
		opt(&tap)
	}
	return v.editGestures(func(g *ViewGestures) { g.OnTap = &tap })
}

// HoldOption configures a press-and-hold gesture added with View.OnHold.
type HoldOption func(*HoldAction)

// HoldDelay waits ms milliseconds (0..5000) before the first firing.
func HoldDelay(ms int) HoldOption { return func(a *HoldAction) { a.DelayMs = ms } }

// HoldRepeat fires again every ms milliseconds (0..5000) while held.
func HoldRepeat(ms int) HoldOption { return func(a *HoldAction) { a.RepeatMs = ms } }

// HoldDragCancel cancels the hold when the pointer moves more than pt points.
func HoldDragCancel(pt float64) HoldOption { return func(a *HoldAction) { a.DragCancelPt = pt } }

// HoldHaptic plays feedback each time the hold fires.
func HoldHaptic(haptic string) HoldOption { return func(a *HoldAction) { a.Haptic = haptic } }

// HoldParams adds values to what the hold action sends.
func HoldParams(values map[string]string) HoldOption {
	return func(a *HoldAction) { a.Values = mergeValues(a.Values, values) }
}

// HoldParam adds key=value to what the hold action sends.
func HoldParam(key, value string) HoldOption {
	return HoldParams(map[string]string{key: value})
}

// HoldLocal applies m to client-side local state each time the hold fires.
// With a local mutation, Action may be empty.
func HoldLocal(m LocalMutation) HoldOption {
	return func(a *HoldAction) { a.LocalMutation = cloneLocalMutation(&m) }
}

// OnHold returns a copy of v that runs action on press and hold.
func (v View) OnHold(action string, opts ...HoldOption) View {
	hold := HoldAction{Action: action}
	for _, opt := range opts {
		opt(&hold)
	}
	return v.editGestures(func(g *ViewGestures) { g.OnHold = &hold })
}

// OnMultiTap returns a copy of v that runs an action on a simultaneous
// multi-finger tap (2..4 fingers; 0 defaults to 2).
func (v View) OnMultiTap(mt MultiTapAction) View {
	cp := mt
	cp.Values = maps.Clone(mt.Values)
	cp.LocalMutation = cloneLocalMutation(mt.LocalMutation)
	return v.editGestures(func(g *ViewGestures) { g.OnMultiTap = &cp })
}

// OnSwipe returns a copy of v that runs a directional single- or multi-finger swipe action.
func (v View) OnSwipe(swipe SwipeAction) View {
	cp := swipe
	cp.Values = maps.Clone(swipe.Values)
	cp.LocalMutation = cloneLocalMutation(swipe.LocalMutation)
	return v.editGestures(func(g *ViewGestures) { g.OnSwipe = &cp })
}

// OnScrub returns a copy of v with a press-and-hold vertical scrub gauge gesture.
func (v View) OnScrub(scrub ScrubAction) View {
	cp := scrub
	cp.Values = maps.Clone(scrub.Values)
	cp.TapHoldValues = maps.Clone(scrub.TapHoldValues)
	if scrub.MinValue != nil {
		mv := *scrub.MinValue
		cp.MinValue = &mv
	}
	if scrub.MaxValue != nil {
		mv := *scrub.MaxValue
		cp.MaxValue = &mv
	}
	return v.editGestures(func(g *ViewGestures) { g.OnScrub = &cp })
}

// OnDraw returns a copy of v with a freehand multi-stroke drawing surface.
func (v View) OnDraw(draw DrawAction) View {
	cp := draw
	cp.Values = maps.Clone(draw.Values)
	return v.editGestures(func(g *ViewGestures) { g.OnDraw = &cp })
}

// DragOption configures a drag source added with View.Draggable.
type DragOption func(*DragSource)

// DragPreview shows label tinted tintHex under the finger while dragging.
func DragPreview(label, tintHex string) DragOption {
	return func(d *DragSource) { d.PreviewLabel, d.PreviewTintHex = label, tintHex }
}

// DragMultiTouchRemove lets a second finger on the source drag a removal.
func DragMultiTouchRemove() DragOption { return func(d *DragSource) { d.MultiTouchRemove = true } }

// DragSwirl multiplies the dragged count by circling, up to maxCount (0..99).
func DragSwirl(maxCount int) DragOption {
	return func(d *DragSource) { d.SwirlMultiply, d.SwirlMax = true, maxCount }
}

// DragTapMultiply increments the dragged count on extra finger taps while dragging, up to maxCount (0..99).
func DragTapMultiply(maxCount int) DragOption {
	return func(d *DragSource) { d.TapMultiply, d.SwirlMax = true, maxCount }
}

// DragBanners sets the feedback text shown on a drop and on a removal.
func DragBanners(drop, remove string) DragOption {
	return func(d *DragSource) { d.DropBanner, d.RemoveBanner = drop, remove }
}

// DragExcludeTarget skips the drop target with this view ID.
func DragExcludeTarget(id string) DragOption { return func(d *DragSource) { d.ExcludeTargetID = id } }

// DragSnapshotSource drags a snapshot of the source view as the preview.
func DragSnapshotSource() DragOption { return func(d *DragSource) { d.SnapshotSource = true } }

// DragHoldDelay requires holding for ms milliseconds (50..3000) before lifting the drag preview.
func DragHoldDelay(ms int) DragOption { return func(d *DragSource) { d.HoldDelayMs = ms } }

// DragHandle names a descendant node ID whose pan starts dragging this node
// immediately without waiting for HoldDelayMs.
func DragHandle(id string) DragOption { return func(d *DragSource) { d.HandleID = id } }

// DragExtractFrom lifts the image/visual layer of node id into a circular drag preview
// while animating that node inward and dimmed for the duration of the drag.
func DragExtractFrom(id string) DragOption { return func(d *DragSource) { d.ExtractFromID = id } }

// DragEdgeScroll scrolls the scroll areas under a held drag near their edges.
func DragEdgeScroll() DragOption { return func(d *DragSource) { d.EdgeScroll = true } }

// DragMoveLabels names the actions that move the node without dragging:
// move picks it up, cancel puts it back, and hint (optional) is announced
// after the pick-up. Empty names keep "Move" and "Cancel move".
func DragMoveLabels(move, cancel, hint string) DragOption {
	return func(d *DragSource) { d.MoveLabel, d.CancelLabel, d.MoveHint = move, cancel, hint }
}

// Draggable returns a copy of v that can be dragged onto a drop target,
// which receives payload as "dragPayload".
func (v View) Draggable(payload string, opts ...DragOption) View {
	drag := DragSource{Payload: payload}
	for _, opt := range opts {
		opt(&drag)
	}
	return v.editGestures(func(g *ViewGestures) { g.Draggable = &drag })
}

// DropOption configures a drop target added with View.DropTarget.
type DropOption func(*DropZone)

// DropHighlight tints the target hex while a drag hovers over it.
func DropHighlight(hex string) DropOption { return func(d *DropZone) { d.HighlightTintHex = hex } }

// DropBanner shows text when something is dropped on the target.
func DropBanner(text string) DropOption { return func(d *DropZone) { d.Banner = text } }

// DropParams adds values to what the drop action sends.
func DropParams(values map[string]string) DropOption {
	return func(d *DropZone) { d.Values = mergeValues(d.Values, values) }
}

// DropParam adds key=value to what the drop action sends.
func DropParam(key, value string) DropOption {
	return DropParams(map[string]string{key: value})
}

// DropAtPositions lets the target take a drop between its items; see
// DropPositions. A zero value uses the target's own children, top to bottom.
func DropAtPositions(positions DropPositions) DropOption {
	return func(d *DropZone) { d.Positions = &positions }
}

// DropTarget returns a copy of v that accepts draggable views and runs action
// with "dragPayload", "dropTarget", "count" and "remove" merged into Values.
func (v View) DropTarget(action string, opts ...DropOption) View {
	drop := DropZone{Action: action}
	for _, opt := range opts {
		opt(&drop)
	}
	return v.editGestures(func(g *ViewGestures) { g.DropTarget = &drop })
}

// --- animation ---

// AnimOption configures an animation added with View.Animate.
type AnimOption func(*ViewAnimation)

// AnimDelay starts the animation after ms milliseconds (0..30000).
func AnimDelay(ms int) AnimOption { return func(a *ViewAnimation) { a.DelayMs = ms } }

// AnimDamping sets spring damping (0.1..1.0).
func AnimDamping(damping float64) AnimOption { return func(a *ViewAnimation) { a.Damping = damping } }

// AnimRepeat repeats the animation n more times (0..1000).
func AnimRepeat(n int) AnimOption { return func(a *ViewAnimation) { a.RepeatCount = n } }

// AnimInfinite repeats the animation until the node goes away.
func AnimInfinite() AnimOption { return func(a *ViewAnimation) { a.RepeatCount = -1 } }

// AnimAutoReverse plays each repeat backwards after forwards.
func AnimAutoReverse() AnimOption { return func(a *ViewAnimation) { a.AutoReverse = true } }

// AnimOnComplete applies m to client-side local state when an animation
// sequence finishes. Sequence-only (rejected by validation on non-sequence
// Animate calls).
func AnimOnComplete(m LocalMutation) AnimOption {
	return func(a *ViewAnimation) { a.OnComplete = cloneLocalMutation(&m) }
}

// AnimOnCompleteAction sends action with values once when an animation
// sequence finishes. Sequence-only (rejected by validation on non-sequence
// Animate calls).
func AnimOnCompleteAction(action string, values map[string]string) AnimOption {
	return func(a *ViewAnimation) {
		a.OnCompleteAction = action
		a.OnCompleteValues = mergeValues(a.OnCompleteValues, values)
	}
}

// AnimTriggerKey restarts an animation sequence each time the named enclosing
// local-state key changes. Sequence-only (rejected by validation on
// non-sequence Animate calls).
func AnimTriggerKey(key string) AnimOption {
	return func(a *ViewAnimation) { a.TriggerKey = key }
}

// Animate returns a copy of v with an animation: kind is "spring",
// "ease-out", "fade-out", "pulse", "spin" or "flip-y".
func (v View) Animate(kind string, durationMs int, opts ...AnimOption) View {
	anim := ViewAnimation{Kind: kind, DurationMs: durationMs}
	for _, opt := range opts {
		opt(&anim)
	}
	v.Animation = &anim
	return v
}

// AnimateSequence returns a copy of v with a chained 1..16 step animation
// sequence. Configure completion mutations, actions or trigger keys with
// AnimOnComplete, AnimOnCompleteAction and AnimTriggerKey.
func (v View) AnimateSequence(steps []ViewAnimationStep, opts ...AnimOption) View {
	anim := &ViewAnimation{
		Kind:     "sequence",
		Sequence: steps,
	}
	if len(opts) != 0 {
		// Give options private steps to edit, then copy what they leave behind.
		anim = cloneViewAnimation(anim)
		for _, opt := range opts {
			opt(anim)
		}
	}
	v.Animation = cloneViewAnimation(anim)
	return v
}

// WithDismissLocalMutation returns a copy of an overlay node that mutates
// client-side local state when its scrim is tapped or Escape/Back is pressed.
func (v View) WithDismissLocalMutation(m LocalMutation) View {
	v.DismissLocalMutation = cloneLocalMutation(&m)
	return v
}

// --- composition ---

// When returns view when cond is true and a zero View otherwise. The *Compact
// containers, Append, CompactViews and MapViews drop zero views.
func When(cond bool, view View) View {
	if cond {
		return view
	}
	return View{}
}

// If returns whenTrue when cond is true and whenFalse otherwise.
func If(cond bool, whenTrue, whenFalse View) View {
	if cond {
		return whenTrue
	}
	return whenFalse
}

// CompactViews returns views without the zero views (those with no Kind).
// It always returns a new slice.
func CompactViews(views ...View) []View {
	out := make([]View, 0, len(views))
	for _, view := range views {
		if view.Kind != "" {
			out = append(out, view)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// MapViews builds one view per item and drops zero views.
func MapViews[T any](items []T, build func(int, T) View) []View {
	out := make([]View, 0, len(items))
	for i, item := range items {
		if view := build(i, item); view.Kind != "" {
			out = append(out, view)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// VStackCompact is VStack without zero views among its children.
func VStackCompact(spacing float64, views ...View) View {
	return VStack(spacing, CompactViews(views...)...)
}

// HStackCompact is HStack without zero views among its children.
func HStackCompact(spacing float64, views ...View) View {
	return HStack(spacing, CompactViews(views...)...)
}

// ZStackCompact is ZStack without zero views among its children.
func ZStackCompact(views ...View) View { return ZStack(CompactViews(views...)...) }

// BoxCompact is Box without zero views among its children.
func BoxCompact(views ...View) View { return Box(CompactViews(views...)...) }

// GridCompact is GridNode without zero views among its children.
func GridCompact(columns int, spacing float64, views ...View) View {
	return GridNode(columns, spacing, CompactViews(views...)...)
}

// AdaptiveGridCompact is AdaptiveGridNode without zero views among its
// children.
func AdaptiveGridCompact(minItemWidth, spacing float64, views ...View) View {
	return AdaptiveGridNode(minItemWidth, spacing, CompactViews(views...)...)
}

// ScrollCompact is ScrollView without zero views among its children.
func ScrollCompact(axis string, views ...View) View {
	return ScrollView(axis, CompactViews(views...)...)
}

// Sheet returns a bottom sheet overlay shown while open. dismissAction runs
// when the scrim is tapped or Escape or Back is pressed; "" disables that.
func Sheet(open bool, dismissAction string, views ...View) View {
	return OverlayNode(open, "sheet", dismissAction, CompactViews(views...)...)
}

// CenterModal returns a centered dialog overlay shown while open.
func CenterModal(open bool, dismissAction string, views ...View) View {
	return OverlayNode(open, "center", dismissAction, CompactViews(views...)...)
}

// Popover returns a popover overlay shown while open.
func Popover(open bool, dismissAction string, views ...View) View {
	return OverlayNode(open, "popover", dismissAction, CompactViews(views...)...)
}

// FullScreenOverlay returns an overlay covering the whole screen while open.
func FullScreenOverlay(open bool, dismissAction string, views ...View) View {
	return OverlayNode(open, "fullscreen", dismissAction, CompactViews(views...)...)
}

// --- leaf constructors ---

// Text returns a text node. Style it with Font, TextColor and friends.
func Text(text string) View { return View{Kind: ViewText, Text: text} }

// Button returns a button that runs action. Use Navigate with an empty
// action for a button that opens a route.
func Button(label, action string) View {
	return View{Kind: ViewButton, Label: label, Action: action}
}

// IconButton returns an icon-only button. a11yLabel names it for assistive
// technology and is required.
func IconButton(icon Icon, a11yLabel, action string) View {
	return View{Kind: ViewButton, Icon: icon, AccessibilityLabel: a11yLabel, Action: action}
}

// Badge returns a compact capsule badge.
func Badge(label string) View { return View{Kind: ViewBadge, Label: label} }

// Switch returns a toggle that runs action when flipped.
func Switch(label string, checked bool, action string) View {
	return View{Kind: ViewSwitch, Label: label, Checked: checked, Action: action}
}

// Divider returns a hairline divider in colorHex ("" uses the platform color).
func Divider(colorHex string) View { return View{Kind: ViewDivider, TintHex: colorHex} }

// ImageView returns an image from a data URI, "asset:<name>" or an HTTPS
// URL, fitted inside its box. Without A11yLabel it is decorative.
func ImageView(source string) View {
	return View{Kind: ViewImage, ImageSource: source, ContentMode: "contain"}
}

// TextInput returns a single-line text field holding value. action runs on
// Return with "value" merged into Values. Name it with WithLabel.
func TextInput(value, action string) View {
	return View{Kind: ViewTextInput, Value: value, Action: action}
}

// Slider returns a continuous slider over [lo, hi]. action runs on commit
// with "value" merged into Values. Snap it with Stepped and name it with
// WithLabel.
func Slider(value, lo, hi float64, action string) View {
	return View{Kind: ViewSlider, SliderValue: value, Min: lo, Max: hi, Action: action}
}

// Picker returns a segmented single-choice picker. action runs on change
// with "value" merged into Values. Use AsMenu for a menu.
func Picker(options []ViewPickerOption, selected, action string) View {
	return View{Kind: ViewPicker, Options: slices.Clone(options), Selected: selected, Action: action}
}

// PickerOption returns one picker choice.
func PickerOption(value, label string) ViewPickerOption {
	return ViewPickerOption{Value: value, Label: label}
}

// Stop returns a gradient color stop at location 0..1.
func Stop(hex string, location float64) ColorStop {
	return ColorStop{ColorHex: hex, Location: location}
}

// --- design tokens ---

// DesignTokens is a small design system: a palette, a spacing scale, corner
// radii and type sizes, plus methods that build common views from them.
// Start from DarkTokens or LightTokens and override fields as needed.
type DesignTokens struct {
	// Appearance is "dark" or "light".
	Appearance string

	Canvas          string // screen background
	Surface         string // grouped content and inputs
	SurfaceElevated string // cards and sheets
	Border          string // hairlines and outlines
	TextPrimary     string
	TextSecondary   string
	TextMuted       string
	Accent          string // primary actions and tint
	AccentInk       string // text on Accent and Danger fills
	Success         string
	Warning         string
	Danger          string

	SpaceXS, SpaceSM, SpaceMD, SpaceLG, SpaceXL float64

	RadiusSM, RadiusMD, RadiusLG, RadiusPill float64

	SizeCaption, SizeBody, SizeHeadline, SizeTitle, SizeDisplay float64
}

func baseTokens() DesignTokens {
	return DesignTokens{
		SpaceXS: 4, SpaceSM: 8, SpaceMD: 12, SpaceLG: 16, SpaceXL: 24,
		RadiusSM: 6, RadiusMD: 10, RadiusLG: 16, RadiusPill: 256,
		SizeCaption: 13, SizeBody: 16, SizeHeadline: 20, SizeTitle: 28, SizeDisplay: 40,
	}
}

// DarkTokens returns a dark palette. Every text color meets WCAG AA (4.5:1)
// on Canvas, Surface and SurfaceElevated, and AccentInk meets it on Accent
// and Danger.
func DarkTokens() DesignTokens {
	t := baseTokens()
	t.Appearance = "dark"
	t.Canvas = "#0B0D12"
	t.Surface = "#141821"
	t.SurfaceElevated = "#1B202B"
	t.Border = "#2C3443"
	t.TextPrimary = "#F3F5F8"
	t.TextSecondary = "#C2C9D4"
	t.TextMuted = "#939DAD"
	t.Accent = "#6AA8FF"
	t.AccentInk = "#0B1220"
	t.Success = "#4ADE80"
	t.Warning = "#FBBF24"
	t.Danger = "#F87171"
	return t
}

// LightTokens returns a light palette with the same contrast guarantees as
// DarkTokens.
func LightTokens() DesignTokens {
	t := baseTokens()
	t.Appearance = "light"
	t.Canvas = "#F5F6F8"
	t.Surface = "#FFFFFF"
	t.SurfaceElevated = "#FFFFFF"
	t.Border = "#D6DBE3"
	t.TextPrimary = "#111827"
	t.TextSecondary = "#374151"
	t.TextMuted = "#596273"
	t.Accent = "#1D5FD6"
	t.AccentInk = "#FFFFFF"
	t.Success = "#15803D"
	t.Warning = "#A75207"
	t.Danger = "#C81E1E"
	return t
}

// ScreenTheme returns a screen theme in the tokens' appearance, canvas and
// accent. fullBleed hides the navigation chrome.
func (t DesignTokens) ScreenTheme(fullBleed bool) *ScreenTheme {
	sheet := "frosted-light"
	if t.Appearance == "dark" {
		sheet = "frosted-dark"
	}
	return &ScreenTheme{
		Appearance: t.Appearance,
		Background: Solid(t.Canvas),
		AccentHex:  t.Accent,
		FullBleed:  fullBleed,
		SheetStyle: sheet,
	}
}

// Display returns large display text, for a hero number or headline.
func (t DesignTokens) Display(text string) View {
	return Text(text).Font(t.SizeDisplay, "bold", t.TextPrimary)
}

// Title returns screen title text.
func (t DesignTokens) Title(text string) View {
	return Text(text).Font(t.SizeTitle, "bold", t.TextPrimary)
}

// Headline returns section heading text.
func (t DesignTokens) Headline(text string) View {
	return Text(text).Font(t.SizeHeadline, "semibold", t.TextPrimary)
}

// Body returns body text.
func (t DesignTokens) Body(text string) View {
	return Text(text).Font(t.SizeBody, "regular", t.TextPrimary)
}

// Caption returns small secondary text.
func (t DesignTokens) Caption(text string) View {
	return Text(text).Font(t.SizeCaption, "regular", t.TextSecondary)
}

// Muted returns body-size text in the muted color.
func (t DesignTokens) Muted(text string) View {
	return Text(text).Font(t.SizeBody, "regular", t.TextMuted)
}

// Card returns an elevated surface with a hairline border, the large radius
// and padding, stacking children with SpaceSM between them. Zero views are
// dropped.
func (t DesignTokens) Card(children ...View) View {
	return VStackCompact(t.SpaceSM, children...).
		Bg(t.SurfaceElevated).
		Border(t.Border, 1, t.RadiusLG).
		Padding(t.SpaceLG)
}

func (t DesignTokens) button(label, action, bg, ink, border string) View {
	b := Button(label, action).
		Font(t.SizeBody, "semibold", ink).
		Bg(bg).
		PaddingXY(t.SpaceLG, t.SpaceMD).
		MinSize(0, 44)
	if border != "" {
		return b.Border(border, 1, t.RadiusMD)
	}
	return b.Radius(t.RadiusMD)
}

// PrimaryButton returns a filled accent button for the main action.
func (t DesignTokens) PrimaryButton(label, action string) View {
	return t.button(label, action, t.Accent, t.AccentInk, "")
}

// SecondaryButton returns an outlined button on the elevated surface.
func (t DesignTokens) SecondaryButton(label, action string) View {
	return t.button(label, action, t.SurfaceElevated, t.TextPrimary, t.Border)
}

// DangerButton returns a filled button for a destructive action.
func (t DesignTokens) DangerButton(label, action string) View {
	return t.button(label, action, t.Danger, t.AccentInk, "")
}

// Badge returns a capsule badge with colorHex text on a faint colorHex tint.
func (t DesignTokens) Badge(label, colorHex string) View {
	tint := colorHex
	if len(colorHex) == 7 {
		tint = colorHex + "2E"
	}
	return Badge(label).
		Font(t.SizeCaption, "semibold", colorHex).
		Bg(tint).
		PaddingXY(t.SpaceSM, t.SpaceXS).
		ClipCapsule()
}

// Divider returns a hairline in the border color.
func (t DesignTokens) Divider() View { return Divider(t.Border) }

// TextInput returns a bordered text field. placeholder is also its
// accessible name.
func (t DesignTokens) TextInput(value, placeholder, action string) View {
	return TextInput(value, action).
		WithPlaceholder(placeholder).
		WithLabel(placeholder).
		Font(t.SizeBody, "", t.TextPrimary).
		Tint(t.Accent).
		Bg(t.Surface).
		Border(t.Border, 1, t.RadiusMD).
		PaddingXY(t.SpaceMD, t.SpaceSM)
}

// Sheet returns a bottom sheet holding children in a padded stack, over a
// dimmed backdrop.
func (t DesignTokens) Sheet(open bool, dismissAction string, children ...View) View {
	return Sheet(open, dismissAction,
		VStackCompact(t.SpaceMD, children...).Padding(t.SpaceLG),
	).Backdrop("#00000099")
}
