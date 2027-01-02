package desktop

import (
	"fmt"
	"image"
	"math"
	"time"
)

type controlState struct {
	kind     nodeKind
	viewport viewport
	split    int
	wheel    float64
	choice   int
	menu     int
	edit     *textBuffer
	// view is a view host node's laid-out tree and the state it keeps by
	// node.
	view *viewHost
	// A scroll area's position: offset is how far the content is scrolled,
	// extent the content's height and page the area's, in logical pixels.
	offset, extent, page int
}

type placedNode struct {
	node  Node
	box   image.Rectangle
	split image.Rectangle // the full split area, the dialog panel, or a scroll area's bar
	state *controlState
	// dialog names the modal layer this node belongs to. It is empty for
	// nodes outside any dialog.
	dialog string
	// scroll is the key of the scroll area the node is in, and clip that
	// area's visible box. box is where the node is after scrolling, so it
	// can lie partly or wholly outside clip. scroll is empty outside any
	// scroll area.
	scroll string
	clip   image.Rectangle
	// alpha is the inherited opacity for nodes mounted inside a view slot;
	// 0 means fully opaque.
	alpha float64
	grid  *placedGridTile
}

type scene struct {
	root      Node
	states    map[string]*controlState
	items     []placedNode
	itemIndex map[string]int
	dialogs   []placedNode
	size      image.Point
	dirty     bool
	focus     string
	restore   map[string]string // dialog key to the focus to bring back on close
	inDialog  string
	// inScroll and scrollClip describe the scroll area being placed.
	inScroll   string
	scrollClip image.Rectangle
	// inOpacity is the inherited opacity for nodes mounted inside a view
	// slot; 0 means fully opaque.
	inOpacity float64
	fileDrops []fileDropArea
	// viewText measures view text, and viewClock tells view hosts the
	// time; nil uses estimated widths and time.Now.
	viewText    viewTextMeasurer
	viewClock   func() time.Time
	safeAreaTop float64
}

// set reconciles control state by key. Reordering a node keeps its state.
// Removing a node or changing its kind retires that state.
func (s *scene) set(root Node) error {
	next := make(map[string]*controlState, len(s.states))
	var visit func(Node, bool) error
	visit = func(node Node, scrolled bool) error {
		if node.kind == scrollNode {
			if scrolled {
				return fmt.Errorf("desktop: scroll area %q is inside another scroll area", node.key)
			}
			scrolled = true
		}
		switch node.kind {
		case splitNode, buttonNode, choiceNode, tableNode, detailNode, inputNode, areaNode, checkboxNode, switchNode, tabsNode, menuNode, dialogNode, surfaceNode, sliderNode, scrollNode, mediaNode, progressNode, viewNode:
			if node.key == "" {
				return fmt.Errorf("desktop: interactive nodes require a key")
			}
			if _, found := next[node.key]; found {
				return fmt.Errorf("desktop: duplicate node key %q", node.key)
			}
			state := s.states[node.key]
			if state == nil || state.kind != node.kind {
				state = &controlState{kind: node.kind, split: node.ratio}
			}
			next[node.key] = state
		}
		for i, child := range node.children {
			// A dialog's panel is a layer of its own, outside any scroll area.
			if err := visit(child, scrolled && !(node.kind == dialogNode && i == 1)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(root, false); err != nil {
		return err
	}
	// A dialog that left the tree gives the focus back it captured on open.
	for key, back := range s.restore {
		if state := next[key]; state == nil || state.kind != dialogNode {
			delete(s.restore, key)
			if back != "" && next[back] != nil {
				s.focus = back
			}
		}
	}
	// A dialog that just appeared remembers where the focus came from.
	for key, state := range next {
		if state.kind == dialogNode && s.states[key] == nil {
			if s.restore == nil {
				s.restore = make(map[string]string)
			}
			s.restore[key] = s.focus
		}
	}
	if next[s.focus] != s.states[s.focus] {
		s.focus = ""
	}
	s.root, s.states, s.dirty = root, next, true
	return nil
}

// request focuses the control with key when it is laid out, can take
// focus and is not behind a dialog. It reports whether the focus moved.
func (s *scene) request(key string) bool {
	item, found := s.find(key)
	if !found || !item.focusable() {
		return false
	}
	layer := ""
	if dialog, ok := s.topDialog(); ok {
		layer = dialog.node.key
	}
	if item.dialog != layer {
		return false
	}
	s.focus = key
	s.reveal(key)
	item.rememberGridFocus()
	return true
}

// scrollTo moves the scroll area with key so that offset pixels of its
// content are above its top edge, within the content's bounds. The nodes
// in the area move with it, so their boxes stay where they are drawn. It
// reports whether the area moved.
func (s *scene) scrollTo(key string, offset int) bool {
	area, found := s.find(key)
	if !found || area.node.kind != scrollNode {
		return false
	}
	state := area.state
	offset = max(0, min(offset, state.extent-state.page))
	delta := image.Pt(0, offset-state.offset)
	if delta.Y == 0 {
		return false
	}
	state.offset = offset
	for i := range s.items {
		if item := &s.items[i]; item.scroll == key {
			item.box = item.box.Sub(delta)
			if !item.split.Empty() {
				item.split = item.split.Sub(delta)
			}
		}
	}
	return true
}

// scrollBy scrolls the area with key by pixels, down when positive.
func (s *scene) scrollBy(key string, pixels int) bool {
	area, found := s.find(key)
	if !found || area.node.kind != scrollNode {
		return false
	}
	return s.scrollTo(key, area.state.offset+pixels)
}

// reveal scrolls the area holding the control with key, if any, so the
// control is in view: its bottom edge, or its top when it is taller than
// the area.
func (s *scene) reveal(key string) {
	item, found := s.find(key)
	if !found || item.scroll == "" {
		return
	}
	area, found := s.find(item.scroll)
	if !found {
		return
	}
	state := area.state
	top := item.box.Min.Y - item.clip.Min.Y + state.offset
	offset := state.offset
	if bottom := top + item.box.Dy(); bottom > offset+state.page {
		offset = bottom - state.page
	}
	offset = min(offset, top)
	s.scrollTo(item.scroll, offset)
}

func (s *scene) placeDialogs(window image.Rectangle) {
	for i := 0; i < len(s.dialogs); i++ {
		item := s.dialogs[i]
		item.box, item.split = window, dialogPanelBox(window, item.node)
		// A dialog in a scroll area still covers the whole window.
		item.scroll, item.clip = "", image.Rectangle{}
		s.appendItem(item)
		// Only the top modal panel can receive a file while a dialog is open.
		clear(s.fileDrops)
		s.fileDrops = s.fileDrops[:0]
		if item.node.dropFile != nil {
			s.fileDrops = append(s.fileDrops, fileDropArea{box: item.split, drop: item.node.dropFile})
		}
		s.inDialog = item.node.key
		s.place(item.node.children[1], item.split)
	}
	s.inDialog = ""
	clear(s.dialogs)
	s.dialogs = s.dialogs[:0]
}

func (s *scene) restoreLayoutFocus(previous placedNode, wasRowVisible bool) {
	// While a dialog is open, the focus stays inside it.
	layer := ""
	if dialog, ok := s.topDialog(); ok {
		layer = dialog.node.key
	}
	focused, visible := s.find(s.focus)
	if visible && (focused.dialog != layer || focused.node.listRow && !focused.focusable()) {
		visible = false
	}
	if visible && focused.grid != nil {
		visible = focused.focusable()
		if visible && previous.grid != nil && (focused.grid.index != previous.grid.index || focused.grid.columns != previous.grid.columns || focused.clip != previous.clip) {
			s.reveal(s.focus)
		}
	}
	if visible && wasRowVisible && focused.node.listRow && !focused.box.Overlaps(focused.clip) {
		s.reveal(s.focus)
	}
	if visible {
		return
	}
	s.focus = ""
	if dialog, ok := s.topDialog(); ok {
		if key := dialog.node.value.(Dialog).Focus; key != "" {
			if item, found := s.find(key); found && item.dialog == layer && item.focusable() {
				s.focus = key
				s.reveal(key)
				return
			}
		}
	}
	for _, item := range s.items {
		if item.node.kind == tableNode && item.focusable() && item.dialog == layer {
			s.focus = item.node.key
			s.reveal(s.focus)
			return
		}
	}
	s.tab(false)
}

func (s *scene) layout(size image.Point) {
	if s.size == size && !s.dirty {
		return
	}
	previous, _ := s.find(s.focus)
	wasRowVisible := previous.node.listRow && previous.box.Overlaps(previous.clip)
	s.size, s.dirty = size, false
	clear(s.items)
	s.items = s.items[:0]
	if s.itemIndex != nil {
		clear(s.itemIndex)
	}
	clear(s.fileDrops)
	s.fileDrops = s.fileDrops[:0]
	window := image.Rectangle{Max: size}
	s.place(s.root, window)
	s.placeDialogs(window)
	s.restoreLayoutFocus(previous, wasRowVisible)
}

// topDialog reports the topmost open dialog, the last one placed.
func (s *scene) topDialog() (placedNode, bool) {
	for i := len(s.items) - 1; i >= 0; i-- {
		if s.items[i].node.kind == dialogNode {
			return s.items[i], true
		}
	}
	return placedNode{}, false
}

const dividerWidth = 12

func clampSplit(ratio int) int { return max(20, min(80, ratio)) }

func (s *scene) place(node Node, box image.Rectangle) {
	if node.kind == emptyNode || (box.Empty() && node.kind != dialogNode) {
		return
	}
	if node.width > 0 {
		box.Max.X = min(box.Max.X, box.Min.X+node.width)
	}
	if node.height > 0 {
		box.Max.Y = min(box.Max.Y, box.Min.Y+node.height)
	}
	if node.dropFile != nil && node.kind != dialogNode {
		s.fileDrops = append(s.fileDrops, fileDropArea{box: box, drop: node.dropFile})
	}
	if node.padding > 0 {
		box = box.Inset(min(node.padding, min(box.Dx(), box.Dy())/2))
	}
	if box.Empty() && node.kind != dialogNode {
		return
	}
	item := placedNode{node: node, box: box, state: s.states[node.key], dialog: s.inDialog, scroll: s.inScroll, clip: s.scrollClip, alpha: s.inOpacity}
	switch node.kind {
	case horizontalNode, verticalNode:
		s.placeStack(node, box)
	case scrollNode:
		s.placeScroll(item)
	case gridNode:
		s.placeGrid(node, box)
	case splitNode:
		gap := min(dividerWidth, box.Dx())
		x := box.Min.X + (box.Dx()-gap)*item.state.split/100
		item.box, item.split = image.Rect(x, box.Min.Y, x+gap, box.Max.Y), box
		s.place(node.children[0], image.Rect(box.Min.X, box.Min.Y, x, box.Max.Y))
		s.appendItem(item)
		s.place(node.children[1], image.Rect(x+gap, box.Min.Y, box.Max.X, box.Max.Y))
	case panelNode:
		s.appendItem(item)
		s.place(node.children[0], box)
	case tabsNode:
		s.appendItem(item)
		header := tabsHeader(item)
		s.place(node.children[0], image.Rect(box.Min.X, header.Max.Y, box.Max.X, box.Max.Y))
	case dialogNode:
		// Paint the base with its siblings and defer the window-wide overlay
		// until after all content on this layer.
		s.place(node.children[0], box)
		item.dialog = node.key
		s.dialogs = append(s.dialogs, item)
	case viewNode:
		s.placeView(item)
	default:
		if node.kind == tableNode {
			rows, _ := item.tableBounds()
			table := node.value.(Table)
			page := rows.Dy() / table.rowHeight()
			if node.table != nil {
				item.state.viewport.updateScreenTable(table, page, node.table)
			} else {
				newRows := item.state.viewport.key != table.Key
				item.state.viewport.update(table, page)
				if newRows && node.rowID != nil && table.Selected >= 0 {
					item.state.viewport.reveal(table.Selected)
				}
			}
		}
		if node.kind == inputNode || node.kind == areaNode {
			if item.state.edit == nil {
				item.state.edit = &textBuffer{}
			}
			item.state.edit.sync(node.value.(Field).Value, node.kind == areaNode)
		}
		s.appendItem(item)
	}
}

type fileDropArea struct {
	box  image.Rectangle
	drop func(path string)
}

// scrollBarWidth is the width of the bar a scroll area keeps at its right
// edge while its content overflows, the same as a table's.
const scrollBarWidth = 12

// scrollFlexMin is the least height a flexible node gets in a scroll area.
const scrollFlexMin = 120

// placeScroll lays a scroll area's child out at its full height, moved up
// by the area's offset, and clips it to the area.
func (s *scene) placeScroll(item placedNode) {
	box, state := item.box, item.state
	state.page = box.Dy()
	state.extent = max(state.page, scrollHeightAt(item.node.children[0], box.Dx()))
	view := box
	if state.extent > state.page {
		view.Max.X = max(view.Min.X, view.Max.X-scrollBarWidth)
		item.split = image.Rect(view.Max.X, box.Min.Y, box.Max.X, box.Max.Y)
		state.extent = max(state.page, scrollHeightAt(item.node.children[0], view.Dx()))
	}
	state.offset = max(0, min(state.offset, state.extent-state.page))
	s.appendItem(item)
	content := image.Rect(view.Min.X, view.Min.Y-state.offset, view.Max.X, view.Min.Y-state.offset+state.extent)
	s.inScroll, s.scrollClip = item.node.key, view
	s.place(item.node.children[0], content)
	s.inScroll, s.scrollClip = "", image.Rectangle{}
}

// scrollHeight is the height node takes in a scroll area: the height it
// asks for, or for a container what its children take: a stack's
// children with their gaps, the taller side of a row or split, a tab
// strip's header and page. A flexible node counts as scrollFlexMin and an
// empty node as zero.
func scrollHeight(node Node) int {
	return scrollHeightAt(node, 0)
}

func scrollHeightAt(node Node, width int) int {
	if node.kind == emptyNode {
		return 0
	}
	if size := node.request(false); size > 0 {
		return size
	}
	total := 0
	switch node.kind {
	case gridNode:
		total = gridExtent(node, width)
	case verticalNode:
		for _, child := range node.children {
			total += scrollHeightAt(child, width)
		}
		total += node.gap * max(0, len(node.children)-1)
	case horizontalNode, splitNode:
		// Side by side: the taller side.
		for _, child := range node.children {
			total = max(total, scrollHeightAt(child, width))
		}
	case panelNode, dialogNode:
		// A dialog's base is what lies in the area; its panel is a layer.
		total = scrollHeightAt(node.children[0], width)
	case tabsNode:
		total = tabsHeaderHeight + scrollHeightAt(node.children[0], width)
	default:
		total = scrollFlexMin
	}
	return total + 2*node.padding
}

func (s *scene) placeStack(node Node, box image.Rectangle) {
	horizontal := node.kind == horizontalNode
	total := box.Dy()
	if horizontal {
		total = box.Dx()
	}
	gap := min(node.gap, total/max(1, len(node.children)-1))
	remaining := total - gap*max(0, len(node.children)-1)
	// In a scroll area a flexible child keeps its least height first, and
	// the flexible children share only what is left after those.
	least := func(child Node) int {
		if horizontal || s.inScroll == "" {
			return 0
		}
		return scrollHeightAt(child, box.Dx())
	}
	fixed, flexible := 0, 0
	for _, child := range node.children {
		if size := child.request(horizontal); size > 0 {
			fixed += size
		} else {
			fixed += least(child)
			flexible++
		}
	}
	flexSpace := max(0, remaining-fixed)
	for _, child := range node.children {
		size := child.request(horizontal)
		if size == 0 {
			share := flexSpace / flexible
			flexSpace -= share
			flexible--
			size = least(child) + share
		}
		size = min(size, remaining)
		remaining -= size
		bounds := box
		if horizontal {
			bounds.Max.X = bounds.Min.X + size
			box.Min.X = bounds.Max.X + gap
		} else {
			bounds.Max.Y = bounds.Min.Y + size
			box.Min.Y = bounds.Max.Y + gap
		}
		s.place(child, bounds)
	}
}

func (n Node) request(horizontal bool) int {
	if horizontal {
		if n.flexWidth {
			return 0
		}
		if n.width > 0 {
			return n.width
		}
		switch n.kind {
		case dialogNode:
			return n.children[0].request(true)
		case buttonNode:
			return 160
		case choiceNode, menuNode:
			return 134
		}
		return 0
	}
	if n.height > 0 {
		return n.height
	}
	switch n.kind {
	case dialogNode:
		return n.children[0].request(false)
	case headingNode:
		return 44
	case buttonNode, choiceNode, menuNode:
		return 34
	case textNode, statusNode:
		return 28
	case inputNode:
		if n.value.(Field).Error != "" {
			return 80
		}
		return 58
	case checkboxNode, switchNode, sliderNode:
		return 30
	case progressNode:
		return 38
	}
	return 0
}

func (p placedNode) tableBounds() (rows, scroll image.Rectangle) {
	r := p.box
	y := min(r.Max.Y, r.Min.Y+30)
	right := max(r.Min.X, r.Max.X-tableScrollWidth)
	height := rowHeight
	if t, ok := p.node.value.(Table); ok {
		height = t.rowHeight()
		if p.node.table != nil {
			y = r.Min.Y // shared table headers are separate focusable controls
		}
	}
	bottom := y + (r.Max.Y-y)/height*height
	return image.Rect(r.Min.X, y, right, bottom), image.Rect(right, y, r.Max.X, r.Max.Y)
}

func (p placedNode) controlBox() image.Rectangle {
	if p.grid != nil {
		return p.box
	}
	r := p.box
	if p.node.card != nil {
		return r
	}
	r.Min.Y += max(0, (r.Dy()-34)/2)
	r.Max.Y = min(r.Max.Y, r.Min.Y+34)
	return r
}

func (p placedNode) optionBox(i int) image.Rectangle {
	r := p.controlBox()
	y := r.Max.Y + 2 + i*30
	return image.Rect(r.Min.X, y, r.Max.X, y+30)
}

func (p placedNode) copyBox() image.Rectangle {
	r := p.box
	x := min(r.Max.X, r.Min.X+14)
	y := max(r.Min.Y, r.Max.Y-46)
	return image.Rect(x, y, max(x, min(r.Max.X-14, x+133)), max(y, r.Max.Y-12))
}

func (p placedNode) focusable() bool {
	if p.alpha > 0 && p.alpha <= 0.01 {
		return false
	}
	switch p.node.kind {
	case buttonNode:
		b := p.node.value.(Button)
		return b.Press != nil && !b.Disabled
	case choiceNode:
		c := p.node.value.(Choice)
		return c.Change != nil && len(c.Options) > 0
	case tableNode:
		t := p.node.value.(Table)
		return t.Select != nil || t.Copy != ""
	case detailNode:
		return p.node.value.(Detail).Copy != ""
	case inputNode, areaNode:
		f := p.node.value.(Field)
		return (f.Change != nil || f.ReadOnly) && !f.Disabled
	case checkboxNode, switchNode:
		t := p.node.value.(Toggle)
		return t.Change != nil && !t.Disabled
	case tabsNode:
		t := p.node.value.(Tabs)
		return t.Change != nil && len(t.Labels) > 0
	case menuNode:
		return p.node.value.(Menu).focusable()
	case sliderNode:
		r := p.node.value.(Range)
		return r.Change != nil && !r.Disabled && r.Max > r.Min && !math.IsInf(r.Min, 0) && !math.IsInf(r.Max, 0)
	case viewNode:
		return p.state != nil && p.state.view != nil && p.state.view.hasTargets()
	}
	return false
}

// editable reports whether the node is a text field that takes edits.
func (p placedNode) editable() bool {
	f, ok := p.node.value.(Field)
	return ok && p.isText() && f.editable()
}

func (s *scene) appendItem(item placedNode) {
	idx := len(s.items)
	s.items = append(s.items, item)
	if key := item.node.key; key != "" {
		if s.itemIndex == nil {
			s.itemIndex = make(map[string]int, max(16, len(s.states)))
		}
		if _, exists := s.itemIndex[key]; !exists {
			s.itemIndex[key] = idx
		}
	}
}

func (s *scene) find(key string) (placedNode, bool) {
	if key == "" {
		return placedNode{}, false
	}
	if s.itemIndex != nil {
		if idx, ok := s.itemIndex[key]; ok && idx < len(s.items) && s.items[idx].node.key == key {
			return s.items[idx], true
		}
		return placedNode{}, false
	}
	for _, item := range s.items {
		if item.node.key == key {
			return item, true
		}
	}
	return placedNode{}, false
}

// tab moves the focus to the next control, or the previous one, and
// scrolls it into view.
func (s *scene) tab(reverse bool) {
	s.moveFocus(reverse)
	s.reveal(s.focus)
	if item, found := s.find(s.focus); found {
		item.rememberGridFocus()
	}
}

func (s *scene) moveFocus(reverse bool) {
	// While a dialog is open, Tab cycles inside it only.
	layer := ""
	if dialog, ok := s.topDialog(); ok {
		layer = dialog.node.key
	}
	first, last, previous := "", "", ""
	found := false
	for _, item := range s.items {
		if !item.focusable() || item.dialog != layer {
			continue
		}
		key := item.node.key
		if first == "" {
			first = key
		}
		last = key
		if found && !reverse {
			s.focus = key
			return
		}
		if key == s.focus {
			if reverse && previous != "" {
				s.focus = previous
				return
			}
			found = true
		}
		previous = key
	}
	s.focus = first
	if reverse {
		s.focus = last
	}
}

func workspaceContent(view View) Node {
	if view.Content.kind != emptyNode {
		return view.Content
	}
	toolbar := make([]Node, 0, 1+len(view.Buttons))
	if len(view.Filter.Options) > 0 {
		toolbar = append(toolbar, SelectBox("filter", view.Filter))
	}
	for i, button := range view.Buttons {
		toolbar = append(toolbar, PushButton(fmt.Sprintf("button-%d", i), button))
	}
	table := view.Table
	if table.Copy == "" {
		table.Copy = view.Detail.Copy
	}
	return VStack(6,
		Heading(view.Title),
		HStack(8, toolbar...).Height(40),
		Split("workspace", 68, VirtualTable("table", table), Details("detail", view.Detail)),
		Status(view.Status),
	).Padding(12)
}
