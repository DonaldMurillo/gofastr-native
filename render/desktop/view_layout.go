package desktop

import (
	"math"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Layout of composable views (view/v1) in the GPU window. A view host
// node lays its nativeui.View tree out in logical pixels, in floating
// point, before it draws or takes input. This file holds the parts that
// need no GPU: the item tree, measuring and placing.
//
// Stacks lay their children out along one axis. Children with a Flex, and
// spacers, share the room the others leave; without them Justify places
// the children. Align places children across the axis and defaults to
// filling it, as UIKit stack views do. A z-stack overlays its children,
// filling it by default or placed at an edge or corner. A box with one
// child fills it with that child and stacks several vertically. A scroll
// area lays its children out as a stack along its axis with no limit, and
// without a Height it takes the room its parent gives it, or, with a
// MaxHeight, its content's height up to MaxHeight. A grid places its
// children in rows of equal columns. An overlay takes no room where it is
// written: it is a layer over the whole host, laid out after the tree.

type viewPoint struct{ X, Y float64 }
type viewSize struct{ W, H float64 }

// viewRect is a rectangle in logical pixels.
type viewRect struct{ X, Y, W, H float64 }

func (r viewRect) contains(p viewPoint) bool {
	return p.X >= r.X && p.Y >= r.Y && p.X < r.X+r.W && p.Y < r.Y+r.H
}

func (r viewRect) intersect(o viewRect) viewRect {
	x0, y0 := max(r.X, o.X), max(r.Y, o.Y)
	x1, y1 := min(r.X+r.W, o.X+o.W), min(r.Y+r.H, o.Y+o.H)
	if x1 <= x0 || y1 <= y0 {
		return viewRect{X: x0, Y: y0}
	}
	return viewRect{x0, y0, x1 - x0, y1 - y0}
}

func (r viewRect) empty() bool { return r.W <= 0 || r.H <= 0 }

// viewFont is a face of the window's Go fonts at a size in logical pixels.
type viewFont struct {
	size       float64
	bold, mono bool
}

func (f viewFont) lineHeight() float64 { return math.Ceil(f.size * 1.3) }

// viewTextMeasurer measures text for layout. The GPU window measures with
// its fonts; the model tests use approxViewText.
type viewTextMeasurer interface {
	advance(text string, font viewFont) float64
}

// approxViewText measures text by rune count, for layout without fonts.
type approxViewText struct{}

func (approxViewText) advance(text string, font viewFont) float64 {
	per := 0.55
	switch {
	case font.mono:
		per = 0.6
	case font.bold:
		per = 0.58
	}
	return float64(len([]rune(text))) * font.size * per
}

// viewItem is one laid-out node of a view tree.
type viewItem struct {
	view     *nativeui.View
	key      string
	parent   *viewItem
	children []*viewItem
	// index is the item's place in paint order, which is tree order; end
	// is the index after its last descendant.
	index, end int
	// frame is the item's box relative to its parent's box; a scroll
	// area's children are relative to its content, which scrolls.
	frame viewRect
	// content is a scroll area's content size, padding included.
	content viewSize
	// viewport is the part of a scroll area's frame inside its padding.
	viewport viewRect
	// lines are a text node's wrapped lines; font is the face of a node
	// with text.
	lines []string
	font  viewFont
	// vertical marks a divider between the children of a horizontal
	// stack, which draws a vertical line.
	vertical bool
	// layer marks an overlay, which covers the host above the tree; panel
	// is the box its children sit in, in its own pixels. The root keeps
	// the tree's layers in layers, in paint order.
	layer  bool
	panel  viewRect
	layers []*viewItem
}

// viewItemKey is a node's state identity: its ID when it has one,
// otherwise its parent's key and its index.
func viewItemKey(v *nativeui.View, parent string, index int) string {
	if v.ID != "" {
		return "#" + v.ID
	}
	if parent == "" {
		return "/"
	}
	if parent == "/" {
		return "/" + strconv.Itoa(index)
	}
	return parent + "/" + strconv.Itoa(index)
}

// buildViewItems makes the item tree for root and returns it with its
// items in tree order.
//
// Overlays come after the rest of the tree, as children of the root, so
// they draw over it and take presses first. They keep the keys of where
// they are written. keyOf, when not nil, gives the keys of the nodes it
// knows, so nodes keep their keys when local state hides a sibling.
func buildViewItems(root *nativeui.View, keyOf func(*nativeui.View) (string, bool)) (*viewItem, []*viewItem) {
	itemKey := func(v *nativeui.View, parent string, index int) string {
		if keyOf != nil {
			if key, ok := keyOf(v); ok {
				return key
			}
		}
		return viewItemKey(v, parent, index)
	}
	var order []*viewItem
	type pendingLayer struct {
		view *nativeui.View
		key  string
	}
	var layers []pendingLayer
	var walk func(v *nativeui.View, key string, parent *viewItem) *viewItem
	walk = func(v *nativeui.View, key string, parent *viewItem) *viewItem {
		it := &viewItem{view: v, key: key, parent: parent, index: len(order)}
		if parent != nil && v.Kind == nativeui.ViewDivider {
			p := parent.view
			it.vertical = p.Kind == nativeui.ViewHStack || p.Kind == nativeui.ViewScroll && p.Axis == "horizontal"
		}
		order = append(order, it)
		for i := range v.Children {
			child := &v.Children[i]
			if child.Kind == nativeui.ViewOverlay {
				layers = append(layers, pendingLayer{child, itemKey(child, key, i)})
				continue
			}
			it.children = append(it.children, walk(child, itemKey(child, key, i), it))
		}
		it.end = len(order)
		return it
	}
	top := walk(root, itemKey(root, "", 0), nil)
	top.layer = root.Kind == nativeui.ViewOverlay
	for len(layers) > 0 {
		next := layers[0]
		layers = layers[1:]
		layer := walk(next.view, next.key, top)
		layer.layer = true
		top.layers = append(top.layers, layer)
	}
	top.end = len(order)
	return top, order
}

func viewStyleOf(v *nativeui.View) nativeui.ViewStyle {
	if v.Style != nil {
		return *v.Style
	}
	return nativeui.ViewStyle{}
}

func viewPaddingOf(v *nativeui.View) (top, leading, bottom, trailing float64) {
	if v.Style != nil && v.Style.Padding != nil {
		p := v.Style.Padding
		return p.Top, p.Leading, p.Bottom, p.Trailing
	}
	return 0, 0, 0, 0
}

// viewFontOf is the face of a node's text: 14 pixels regular unless its
// typography says otherwise, and 11 pixels heavy for a badge.
func viewFontOf(v *nativeui.View) viewFont {
	size, weight := 14.0, ""
	if v.Kind == nativeui.ViewBadge {
		size, weight = 11, "heavy"
	}
	font := viewFont{}
	if t := v.Typography; t != nil {
		if t.Size > 0 {
			size = t.Size
		}
		if t.Weight != "" {
			weight = t.Weight
		}
		font.mono = t.Monospace
	}
	font.size = size
	font.bold = weight == "semibold" || weight == "bold" || weight == "heavy"
	return font
}

// Default insets of buttons and badges without a padding of their own.
const (
	viewButtonPadX  = 14
	viewButtonPadY  = 8
	viewButtonMinH  = 32
	viewBadgePadX   = 8
	viewBadgePadY   = 3
	viewSwitchTrack = 40
	viewSwitchKnob  = 22
	viewIconSize    = 16
	viewInputPadX   = 10
	viewInputPadY   = 7
	viewInputMinW   = 160
	viewSliderMinW  = 160
	viewSliderH     = 28
	viewSliderThumb = 18
	viewSegmentPadX = 12
	viewChevronW    = 18
	viewPanelPad    = 16
)

// wrapViewText breaks text into lines no wider than maxWidth, at spaces
// and line breaks, and ends the last kept line with an ellipsis when
// maxLines cuts it off. A word wider than maxWidth keeps its line.
func wrapViewText(m viewTextMeasurer, text string, font viewFont, maxWidth float64, maxLines int) []string {
	if text == "" {
		return nil
	}
	var out []string
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		current := ""
		for _, word := range words {
			if current == "" {
				current = word
				continue
			}
			next := current + " " + word
			if m.advance(next, font) > maxWidth+0.5 {
				out = append(out, current)
				current = word
			} else {
				current = next
			}
		}
		out = append(out, current)
	}
	if maxLines > 0 && len(out) > maxLines {
		out = out[:maxLines]
		runes := []rune(out[maxLines-1])
		last := string(runes) + "…"
		for len(runes) > 0 && m.advance(last, font) > maxWidth {
			runes = runes[:len(runes)-1]
			last = strings.TrimRight(string(runes), " ") + "…"
		}
		out[maxLines-1] = last
	}
	return out
}

func viewLinesWidth(m viewTextMeasurer, lines []string, font viewFont) float64 {
	width := 0.0
	for _, line := range lines {
		width = max(width, m.advance(line, font))
	}
	return width
}

type viewMeasureKey struct {
	item *viewItem
	w, h float64
}

// viewLayouter measures and places one view tree.
type viewLayouter struct {
	text viewTextMeasurer
	// slots are the heights of mounted components by ID.
	slots       map[string]float64
	safeAreaTop float64
	memo        map[viewMeasureKey]viewSize
}

func (l *viewLayouter) paddingOf(v *nativeui.View) (top, leading, bottom, trailing float64) {
	top, leading, bottom, trailing = viewPaddingOf(v)
	if v.Style != nil && v.Style.SafeArea && l.safeAreaTop > 0 {
		top += l.safeAreaTop
	}
	return top, leading, bottom, trailing
}

func newViewLayouter(text viewTextMeasurer, slots map[string]float64) *viewLayouter {
	if text == nil {
		text = approxViewText{}
	}
	return &viewLayouter{text: text, slots: slots, memo: map[viewMeasureKey]viewSize{}}
}

// layout places root in a box of size w by h, and its overlays over it.
func (l *viewLayouter) layout(root *viewItem, w, h float64) {
	l.place(root, w, h)
	root.frame.X, root.frame.Y = 0, 0
	for _, layer := range root.layers {
		l.place(layer, w, h)
		layer.frame.X, layer.frame.Y = 0, 0
	}
}

func clampViewSize(st nativeui.ViewStyle, w, h float64) viewSize {
	if st.MinWidth > 0 {
		w = max(w, st.MinWidth)
	}
	if st.MaxWidth > 0 {
		w = min(w, st.MaxWidth)
	}
	if st.MinHeight > 0 {
		h = max(h, st.MinHeight)
	}
	if st.MaxHeight > 0 {
		h = min(h, st.MaxHeight)
	}
	return viewSize{max(0, w), max(0, h)}
}

// measure is the size item asks for when offered aw by ah; either may be
// infinite.
func (l *viewLayouter) measure(it *viewItem, aw, ah float64) viewSize {
	key := viewMeasureKey{it, aw, ah}
	if size, ok := l.memo[key]; ok {
		return size
	}
	st := viewStyleOf(it.view)
	fixedW, fixedH := st.Width, st.Height
	if fixedW == 0 && st.WidthFraction > 0 && !math.IsInf(aw, 1) {
		fixedW = aw * st.WidthFraction
	}
	if fixedH == 0 && st.HeightFraction > 0 && !math.IsInf(ah, 1) {
		fixedH = ah * st.HeightFraction
	}
	if st.AspectRatio > 0 {
		switch {
		case fixedW > 0 && fixedH == 0:
			fixedH = fixedW / st.AspectRatio
		case fixedH > 0 && fixedW == 0:
			fixedW = fixedH * st.AspectRatio
		}
	}
	if fixedW > 0 {
		aw = fixedW
	}
	if fixedH > 0 {
		ah = fixedH
	}
	if st.MaxWidth > 0 {
		aw = min(aw, st.MaxWidth)
	}
	top, leading, bottom, trailing := l.paddingOf(it.view)
	content := l.content(it, max(0, aw-leading-trailing), max(0, ah-top-bottom))
	w, h := content.W+leading+trailing, content.H+top+bottom
	if fixedW > 0 {
		w = fixedW
	}
	if fixedH > 0 {
		h = fixedH
	}
	if st.AspectRatio > 0 && fixedW == 0 && fixedH == 0 {
		// With no size of its own, a node with an aspect ratio takes the
		// width it is offered, as a CSS block does.
		if !math.IsInf(aw, 1) {
			w = aw
		}
		h = w / st.AspectRatio
	}
	size := clampViewSize(st, w, h)
	l.memo[key] = size
	return size
}

// content is the size of item's content, inside its padding.
func (l *viewLayouter) content(it *viewItem, iw, ih float64) viewSize {
	v := it.view
	font := viewFontOf(v)
	switch v.Kind {
	case nativeui.ViewText:
		lines := wrapViewText(l.text, v.Text, font, iw, v.MaxLines)
		return viewSize{viewLinesWidth(l.text, lines, font), float64(len(lines)) * font.lineHeight()}
	case nativeui.ViewButton:
		w := l.text.advance(v.Label, font)
		if v.Icon != "" {
			w += viewIconSize
			if v.Label != "" {
				w += 6
			}
		}
		if v.Style == nil || v.Style.Padding == nil {
			return viewSize{w + 2*viewButtonPadX, max(viewButtonMinH, font.lineHeight()+2*viewButtonPadY)}
		}
		return viewSize{w, font.lineHeight()}
	case nativeui.ViewBadge:
		w := l.text.advance(v.Label, font)
		if v.Style == nil || v.Style.Padding == nil {
			return viewSize{w + 2*viewBadgePadX, font.lineHeight() + 2*viewBadgePadY}
		}
		return viewSize{w, font.lineHeight()}
	case nativeui.ViewSwitch:
		w := float64(viewSwitchTrack)
		if v.Label != "" {
			w += l.text.advance(v.Label, font) + 10
		}
		return viewSize{w, max(font.lineHeight(), viewSwitchKnob+4)}
	case nativeui.ViewDivider:
		t := v.Thickness
		if t <= 0 {
			t = 1
		}
		if it.vertical {
			return viewSize{t, 0}
		}
		return viewSize{0, t}
	case nativeui.ViewVector:
		return viewSize{24, 24}
	case nativeui.ViewImage:
		if w, h, ok := viewImageBounds(v.ImageSource); ok {
			return viewSize{float64(w), float64(h)}
		}
		return viewSize{}
	case nativeui.ViewTextInput:
		shown := v.Value
		if len([]rune(v.Placeholder)) > len([]rune(shown)) {
			shown = v.Placeholder
		}
		w := max(viewInputMinW, l.text.advance(shown, font)+2*viewInputPadX)
		if v.Multiline {
			lines := max(3, strings.Count(v.Value, "\n")+1)
			return viewSize{w, float64(lines)*font.lineHeight() + 2*viewInputPadY}
		}
		return viewSize{w, max(viewButtonMinH, font.lineHeight()+2*viewInputPadY)}
	case nativeui.ViewSlider:
		return viewSize{viewSliderMinW, viewSliderH}
	case nativeui.ViewPicker:
		if v.PickerStyle == "menu" {
			w := 0.0
			for _, option := range v.Options {
				w = max(w, l.text.advance(option.Label, font))
			}
			return viewSize{w + 2*viewInputPadX + viewChevronW, max(viewButtonMinH, font.lineHeight()+2*viewInputPadY)}
		}
		w := 0.0
		for _, option := range v.Options {
			w += l.text.advance(option.Label, font) + 2*viewSegmentPadX
		}
		return viewSize{w + 4, max(viewButtonMinH, font.lineHeight()+2*viewInputPadY)}
	case nativeui.ViewGrid:
		return l.gridContent(it, iw)
	case nativeui.ViewOverlay:
		return viewSize{}
	case nativeui.ViewSlot:
		return viewSize{0, l.slots[v.ComponentID]}
	case nativeui.ViewVStack:
		return l.stackContent(it, false, iw, ih, v.Spacing)
	case nativeui.ViewHStack:
		return l.stackContent(it, true, iw, ih, v.Spacing)
	case nativeui.ViewBox:
		if len(it.children) > 1 {
			return l.stackContent(it, false, iw, ih, viewBoxSpacing(v))
		}
		return l.overlayContent(it, iw, ih)
	case nativeui.ViewZStack:
		return l.overlayContent(it, iw, ih)
	case nativeui.ViewScroll:
		if v.Axis == "horizontal" {
			return l.stackContent(it, true, math.Inf(1), ih, viewScrollSpacing(v))
		}
		return l.stackContent(it, false, iw, math.Inf(1), viewScrollSpacing(v))
	}
	return viewSize{}
}

// viewBoxSpacing and viewScrollSpacing are the gaps of a box with several
// children and of a scroll area, which default to 6 and 8 as in UIKit.
func viewBoxSpacing(v *nativeui.View) float64 {
	if v.Spacing > 0 {
		return v.Spacing
	}
	return 6
}

func viewScrollSpacing(v *nativeui.View) float64 {
	if v.Spacing > 0 {
		return v.Spacing
	}
	return 8
}

func (l *viewLayouter) overlayContent(it *viewItem, iw, ih float64) viewSize {
	size := viewSize{}
	for _, child := range it.children {
		s := l.measure(child, iw, ih)
		size.W, size.H = max(size.W, s.W), max(size.H, s.H)
	}
	return size
}

// viewFlex is a child's share of a stack's free room along the stack, or 0
// for a child that keeps its own size: its Flex, 1 for a spacer, and 1 for
// a scroll area along the stack with no size or MaxHeight of its own.
func viewFlex(child *viewItem, horizontal bool) float64 {
	v := child.view
	st := viewStyleOf(v)
	if st.Flex > 0 {
		return st.Flex
	}
	switch v.Kind {
	case nativeui.ViewSpacer:
		return 1
	case nativeui.ViewScroll:
		if horizontal == (v.Axis == "horizontal") {
			if horizontal && st.Width == 0 && st.MaxWidth == 0 || !horizontal && st.Height == 0 && st.MaxHeight == 0 {
				return 1
			}
		}
	}
	return 0
}

func viewMinMain(child *viewItem, horizontal bool) float64 {
	st := viewStyleOf(child.view)
	if horizontal {
		return st.MinWidth
	}
	return st.MinHeight
}

func viewClampMain(child *viewItem, horizontal bool, size float64) float64 {
	st := viewStyleOf(child.view)
	lo, hi := st.MinHeight, st.MaxHeight
	if horizontal {
		lo, hi = st.MinWidth, st.MaxWidth
	}
	if hi > 0 {
		size = min(size, hi)
	}
	return max(size, lo)
}

// stackMains is the size along the stack of each child: its own size, or
// its least size for a flexible child. A horizontal stack whose children
// are wider than its room shrinks them in proportion, so text wraps.
func (l *viewLayouter) stackMains(it *viewItem, horizontal bool, iw, ih, spacing float64) (mains, flex []float64) {
	n := len(it.children)
	mains, flex = make([]float64, n), make([]float64, n)
	if !horizontal {
		for i, child := range it.children {
			if f := viewFlex(child, false); f > 0 {
				flex[i], mains[i] = f, viewMinMain(child, false)
				continue
			}
			if frac := viewStyleOf(child.view).HeightFraction; frac > 0 && !math.IsInf(ih, 1) {
				mains[i] = l.measure(child, iw, ih).H
				continue
			}
			mains[i] = l.measure(child, iw, math.Inf(1)).H
		}
		return mains, flex
	}
	natural := 0.0
	for i, child := range it.children {
		if f := viewFlex(child, true); f > 0 {
			flex[i], mains[i] = f, viewMinMain(child, true)
			continue
		}
		if frac := viewStyleOf(child.view).WidthFraction; frac > 0 && !math.IsInf(iw, 1) {
			mains[i] = l.measure(child, iw, ih).W
		} else {
			mains[i] = l.measure(child, math.Inf(1), ih).W
		}
		natural += mains[i]
	}
	room := iw - spacing*float64(max(0, n-1))
	fixed := 0.0
	for i := range mains {
		if flex[i] > 0 {
			fixed += mains[i]
		}
	}
	room -= fixed
	if !math.IsInf(iw, 1) && natural > room && natural > 0 {
		scale := max(0, room) / natural
		for i, child := range it.children {
			if flex[i] == 0 {
				mains[i] = max(viewMinMain(child, true), mains[i]*scale)
			}
		}
	}
	return mains, flex
}

func (l *viewLayouter) stackContent(it *viewItem, horizontal bool, iw, ih, spacing float64) viewSize {
	n := len(it.children)
	if n == 0 {
		return viewSize{}
	}
	mains, _ := l.stackMains(it, horizontal, iw, ih, spacing)
	main, cross := spacing*float64(n-1), 0.0
	for i, child := range it.children {
		main += mains[i]
		if horizontal {
			cross = max(cross, l.measure(child, mains[i], ih).H)
		} else {
			cross = max(cross, l.measure(child, iw, math.Inf(1)).W)
		}
	}
	if horizontal {
		return viewSize{main, cross}
	}
	return viewSize{cross, main}
}

// place gives item its size and lays its children out inside it.
func (l *viewLayouter) place(it *viewItem, w, h float64) {
	it.frame.W, it.frame.H = max(0, w), max(0, h)
	v := it.view
	top, leading, bottom, trailing := l.paddingOf(v)
	inner := viewRect{leading, top, max(0, w-leading-trailing), max(0, h-top-bottom)}
	it.font = viewFontOf(v)
	switch v.Kind {
	case nativeui.ViewText:
		it.lines = wrapViewText(l.text, v.Text, it.font, inner.W, v.MaxLines)
		if t := v.Typography; t != nil && t.AdjustsToFit && inner.W > 0 {
			if width := viewLinesWidth(l.text, it.lines, it.font); width > inner.W {
				it.font.size *= max(0.5, inner.W/width)
				it.lines = wrapViewText(l.text, v.Text, it.font, inner.W, v.MaxLines)
			}
		}
	case nativeui.ViewVStack:
		l.placeStack(it, inner, false, v.Spacing, v.Align, v.Justify)
	case nativeui.ViewHStack:
		l.placeStack(it, inner, true, v.Spacing, v.Align, v.Justify)
	case nativeui.ViewZStack:
		l.placeOverlay(it, inner, v.Align)
	case nativeui.ViewBox:
		if len(it.children) > 1 {
			l.placeStack(it, inner, false, viewBoxSpacing(v), v.Align, "")
		} else {
			l.placeOverlay(it, inner, "fill")
		}
	case nativeui.ViewScroll:
		l.placeScroll(it, inner)
	case nativeui.ViewGrid:
		l.placeGrid(it, inner)
	case nativeui.ViewOverlay:
		l.placePanel(it, w, h)
	}
}

// gridShape is a grid's column count, column width and the gap between
// columns, for an inner width iw. A grid with Columns has that many; an
// adaptive grid fits as many columns of at least MinItemWidth as iw holds.
func (l *viewLayouter) gridShape(it *viewItem, iw float64) (cols int, colW, gap float64) {
	v := it.view
	gap = v.ColumnSpacing
	if gap <= 0 {
		gap = v.Spacing
	}
	cols = v.Columns
	if cols <= 0 {
		if math.IsInf(iw, 1) || v.MinItemWidth <= 0 {
			cols = max(1, len(it.children))
		} else {
			cols = max(1, int((iw+gap)/(v.MinItemWidth+gap)))
		}
	}
	if math.IsInf(iw, 1) {
		for _, child := range it.children {
			colW = max(colW, l.measure(child, math.Inf(1), math.Inf(1)).W)
		}
		if cols > 0 && v.MinItemWidth > 0 {
			colW = max(colW, v.MinItemWidth)
		}
		return cols, colW, gap
	}
	return cols, max(0, (iw-gap*float64(cols-1))/float64(cols)), gap
}

// gridRows is the height of each row of a grid's children.
func (l *viewLayouter) gridRows(it *viewItem, cols int, colW float64) []float64 {
	rows := make([]float64, (len(it.children)+cols-1)/cols)
	for i, child := range it.children {
		rows[i/cols] = max(rows[i/cols], l.measure(child, colW, math.Inf(1)).H)
	}
	return rows
}

func (l *viewLayouter) gridContent(it *viewItem, iw float64) viewSize {
	if len(it.children) == 0 {
		return viewSize{}
	}
	cols, colW, gap := l.gridShape(it, iw)
	rows := l.gridRows(it, cols, colW)
	h := it.view.Spacing * float64(len(rows)-1)
	for _, row := range rows {
		h += row
	}
	return viewSize{colW*float64(cols) + gap*float64(cols-1), h}
}

func (l *viewLayouter) placeGrid(it *viewItem, inner viewRect) {
	if len(it.children) == 0 {
		return
	}
	cols, colW, gap := l.gridShape(it, inner.W)
	rows := l.gridRows(it, cols, colW)
	y := inner.Y
	for r, row := range rows {
		for c := 0; c < cols; c++ {
			i := r*cols + c
			if i >= len(it.children) {
				break
			}
			child := it.children[i]
			l.place(child, colW, row)
			child.frame.X, child.frame.Y = inner.X+float64(c)*(colW+gap), y
		}
		y += row + it.view.Spacing
	}
}

// placePanel lays an overlay out over a w by h host: its children stack in
// a panel, at the bottom for a sheet, in the middle for center, at the top
// trailing corner for a popover, or over everything for fullscreen.
func (l *viewLayouter) placePanel(it *viewItem, w, h float64) {
	v := it.view
	st := viewStyleOf(v)
	top, leading, bottom, trailing := float64(viewPanelPad), float64(viewPanelPad), float64(viewPanelPad), float64(viewPanelPad)
	if st.Padding != nil {
		top, leading, bottom, trailing = st.Padding.Top, st.Padding.Leading, st.Padding.Bottom, st.Padding.Trailing
	}
	var pw, maxH float64
	switch v.OverlayStyle {
	case "fullscreen":
		pw, maxH = w, h
	case "center":
		pw, maxH = min(420, w-32), h-32
	case "popover":
		pw, maxH = min(320, w-24), h-24
	default:
		pw, maxH = min(720, w), h*0.9
	}
	if st.Width > 0 {
		pw = min(st.Width, w)
	}
	if st.MaxWidth > 0 {
		pw = min(pw, st.MaxWidth)
	}
	pw = max(0, pw)
	spacing := v.Spacing
	if spacing <= 0 {
		spacing = 8
	}
	innerW := max(0, pw-leading-trailing)
	ph := h
	if v.OverlayStyle != "fullscreen" {
		ph = l.stackContent(it, false, innerW, math.Inf(1), spacing).H + top + bottom
		if st.Height > 0 {
			ph = st.Height
		}
		ph = min(max(ph, st.MinHeight), max(0, maxH))
	}
	var px, py float64
	switch v.OverlayStyle {
	case "fullscreen":
	case "center":
		px, py = (w-pw)/2, (h-ph)/2
	case "popover":
		px, py = w-pw-12, 12
	default:
		px, py = (w-pw)/2, h-ph
	}
	it.panel = viewRect{px, py, pw, ph}
	l.placeStack(it, viewRect{px + leading, py + top, innerW, max(0, ph-top-bottom)}, false, spacing, v.Align, "")
}

func (l *viewLayouter) placeStack(it *viewItem, inner viewRect, horizontal bool, spacing float64, align, justify string) {
	n := len(it.children)
	if n == 0 {
		return
	}
	mainRoom, crossRoom := inner.H, inner.W
	if horizontal {
		mainRoom, crossRoom = inner.W, inner.H
	}
	mains, flex := l.stackMains(it, horizontal, inner.W, inner.H, spacing)
	flexTotal, used := 0.0, spacing*float64(n-1)
	for i := range mains {
		flexTotal += flex[i]
		used += mains[i]
	}
	extra := mainRoom - used
	gap, start := spacing, 0.0
	switch {
	case justify == "equal" && flexTotal == 0:
		each := max(0, (mainRoom-spacing*float64(n-1))/float64(n))
		for i := range mains {
			mains[i] = each
		}
	case flexTotal > 0:
		if extra > 0 {
			for i, child := range it.children {
				if flex[i] > 0 {
					mains[i] = viewClampMain(child, horizontal, mains[i]+extra*flex[i]/flexTotal)
				}
			}
		}
	case extra > 0:
		switch justify {
		case "center":
			start = extra / 2
		case "end":
			start = extra
		case "space-between":
			if n > 1 {
				gap += extra / float64(n-1)
			}
		}
	}
	pos := start
	for i, child := range it.children {
		main := mains[i]
		st := viewStyleOf(child.view)
		fixedCross := st.Width
		if horizontal {
			fixedCross = st.Height
		}
		cross, offset := crossRoom, 0.0
		place := viewCrossAlign(align)
		if child.view.Kind == nativeui.ViewDivider {
			place = "fill" // a divider spans its stack, as in the WebView renderer
		}
		switch place {
		case "fill":
			if horizontal && st.HeightFraction > 0 {
				cross = crossRoom * st.HeightFraction
			} else if !horizontal && st.WidthFraction > 0 {
				cross = crossRoom * st.WidthFraction
			}
			if fixedCross > 0 {
				cross = fixedCross
			}
			if horizontal {
				cross = clampViewSize(st, 0, cross).H
			} else {
				cross = clampViewSize(st, cross, 0).W
			}
		default:
			var natural float64
			if horizontal {
				natural = l.measure(child, main, crossRoom).H
			} else {
				natural = l.measure(child, crossRoom, main).W
			}
			cross = min(natural, crossRoom)
			switch viewCrossAlign(align) {
			case "center":
				offset = (crossRoom - cross) / 2
			case "end":
				offset = crossRoom - cross
			}
		}
		var frame viewRect
		if horizontal {
			frame = viewRect{inner.X + pos, inner.Y + offset, main, cross}
		} else {
			frame = viewRect{inner.X + offset, inner.Y + pos, cross, main}
		}
		l.place(child, frame.W, frame.H)
		child.frame.X, child.frame.Y = frame.X, frame.Y
		pos += main + gap
	}
}

// viewCrossAlign maps a stack's Align to "start", "center", "end" or
// "fill". Stacks fill across by default.
func viewCrossAlign(align string) string {
	switch align {
	case "leading", "top", "top-leading":
		return "start"
	case "center":
		return "center"
	case "trailing", "bottom", "bottom-trailing":
		return "end"
	}
	return "fill"
}

// viewEdgeAlign maps a z-stack's Align to its horizontal and vertical
// placement, -1 for the start, 0 for the center and 1 for the end.
func viewEdgeAlign(align string) (x, y int) {
	switch align {
	case "leading":
		return -1, 0
	case "trailing":
		return 1, 0
	case "top":
		return 0, -1
	case "bottom":
		return 0, 1
	case "top-leading":
		return -1, -1
	case "top-trailing":
		return 1, -1
	case "bottom-leading":
		return -1, 1
	case "bottom-trailing":
		return 1, 1
	}
	return 0, 0
}

func viewAlignAt(placement int, room, size float64) float64 {
	switch placement {
	case -1:
		return 0
	case 1:
		return room - size
	}
	return (room - size) / 2
}

func (l *viewLayouter) placeOverlay(it *viewItem, inner viewRect, align string) {
	for _, child := range it.children {
		st := viewStyleOf(child.view)
		var w, h, x, y float64
		if align == "" || align == "fill" {
			w, h = inner.W, inner.H
			if st.Width > 0 {
				w = st.Width
			}
			if st.Height > 0 {
				h = st.Height
			}
			size := clampViewSize(st, w, h)
			w, h = size.W, size.H
			x, y = viewAlignAt(0, inner.W, w), viewAlignAt(0, inner.H, h)
		} else {
			size := l.measure(child, inner.W, inner.H)
			w, h = min(size.W, inner.W), min(size.H, inner.H)
			px, py := viewEdgeAlign(align)
			x, y = viewAlignAt(px, inner.W, w), viewAlignAt(py, inner.H, h)
		}
		l.place(child, w, h)
		child.frame.X, child.frame.Y = inner.X+x, inner.Y+y
	}
}

func (l *viewLayouter) placeScroll(it *viewItem, inner viewRect) {
	v := it.view
	spacing := viewScrollSpacing(v)
	top, leading, bottom, trailing := l.paddingOf(v)
	it.viewport = inner
	if v.Axis == "horizontal" {
		natural := l.stackContent(it, true, math.Inf(1), inner.H, spacing).W
		width := max(natural, inner.W)
		l.placeStack(it, viewRect{inner.X, inner.Y, width, inner.H}, true, spacing, v.Align, v.Justify)
		it.content = viewSize{width + leading + trailing, inner.H + top + bottom}
		return
	}
	natural := l.stackContent(it, false, inner.W, math.Inf(1), spacing).H
	height := max(natural, inner.H)
	l.placeStack(it, viewRect{inner.X, inner.Y, inner.W, height}, false, spacing, v.Align, v.Justify)
	it.content = viewSize{inner.W + leading + trailing, height + top + bottom}
}

// scrollLimit is how far a scroll area's content can move along each axis.
func (it *viewItem) scrollLimit() (x, y float64) {
	if it.view.Kind != nativeui.ViewScroll {
		return 0, 0
	}
	if it.view.Axis == "horizontal" {
		return max(0, it.content.W-it.frame.W), 0
	}
	return 0, max(0, it.content.H-it.frame.H)
}
