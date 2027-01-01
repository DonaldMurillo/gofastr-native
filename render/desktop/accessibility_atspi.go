//go:build linux

package desktop

// AT-SPI2 semantics for the GPU window: how an accSnapshot maps to AT-SPI
// roles, states, interfaces, extents, text and events. This file holds no
// D-Bus code, so its tests run without an accessibility bus;
// accessibility_linux.go publishes the result over D-Bus.

import (
	"image"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// AT-SPI roles (AtspiRole in at-spi2-core's atspi-constants.h).
const (
	atspiRoleCheckBox     uint32 = 7
	atspiRoleComboBox     uint32 = 11
	atspiRoleFrame        uint32 = 23
	atspiRoleLabel        uint32 = 29
	atspiRoleImage        uint32 = 27
	atspiRoleList         uint32 = 31
	atspiRoleListItem     uint32 = 32
	atspiRoleMenu         uint32 = 33
	atspiRoleMenuItem     uint32 = 35
	atspiRolePageTab      uint32 = 37
	atspiRolePageTabList  uint32 = 38
	atspiRolePasswordText uint32 = 40
	atspiRoleProgressBar  uint32 = 42
	atspiRolePushButton   uint32 = 43
	atspiRoleSeparator    uint32 = 50
	atspiRoleSlider       uint32 = 51
	atspiRoleStatusBar    uint32 = 54
	atspiRoleText         uint32 = 61
	atspiRoleApplication  uint32 = 75
	atspiRoleEntry        uint32 = 79
	atspiRoleHeading      uint32 = 83
)

// AT-SPI states (AtspiStateType). A state set is two 32-bit words.
const (
	atspiStateActive         = 1
	atspiStateChecked        = 4
	atspiStateCollapsed      = 5
	atspiStateEditable       = 7
	atspiStateEnabled        = 8
	atspiStateExpandable     = 9
	atspiStateExpanded       = 10
	atspiStateFocusable      = 11
	atspiStateFocused        = 12
	atspiStateMultiLine      = 17
	atspiStateResizable      = 21
	atspiStateSelectable     = 22
	atspiStateSelected       = 23
	atspiStateSensitive      = 24
	atspiStateShowing        = 25
	atspiStateSingleLine     = 26
	atspiStateVisible        = 30
	atspiStateInvalidEntry   = 36
	atspiStateSelectableText = 38
	atspiStateCheckable      = 41
	atspiStateHasPopup       = 42
	atspiStateReadOnly       = 43
)

// Coordinate types for Component (AtspiCoordType).
const (
	atspiCoordScreen = 0
	atspiCoordWindow = 1
	atspiCoordParent = 2
)

// Component layers (AtspiComponentLayer).
const (
	atspiLayerWidget = 3
	atspiLayerWindow = 7
)

// Text granularities (AtspiTextGranularity) for GetStringAtOffset, and the
// older boundary types (AtspiTextBoundaryType) for GetTextAtOffset.
const (
	atspiGranularityChar = iota
	atspiGranularityWord
	atspiGranularitySentence
	atspiGranularityLine
	atspiGranularityParagraph
)

const (
	atspiBoundaryChar = iota
	atspiBoundaryWordStart
	atspiBoundaryWordEnd
	atspiBoundarySentenceStart
	atspiBoundarySentenceEnd
	atspiBoundaryLineStart
	atspiBoundaryLineEnd
)

// D-Bus interface names.
const (
	atspiAccessible   = "org.a11y.atspi.Accessible"
	atspiApplication  = "org.a11y.atspi.Application"
	atspiComponent    = "org.a11y.atspi.Component"
	atspiAction       = "org.a11y.atspi.Action"
	atspiText         = "org.a11y.atspi.Text"
	atspiEditableText = "org.a11y.atspi.EditableText"
	atspiSelection    = "org.a11y.atspi.Selection"
	atspiValue        = "org.a11y.atspi.Value"
)

// atspiRole maps an element role to an AT-SPI role.
func atspiRole(r accRole) uint32 {
	switch r {
	case accHeadingRole:
		return atspiRoleHeading
	case accStatusRole:
		return atspiRoleStatusBar
	case accButtonRole, accMenuButtonRole:
		return atspiRolePushButton
	case accToggleRole:
		return atspiRoleCheckBox
	case accComboRole:
		return atspiRoleComboBox
	case accInputRole:
		return atspiRoleEntry
	case accAreaRole:
		return atspiRoleText
	case accListRole:
		return atspiRoleList
	case accRowRole:
		return atspiRoleListItem
	case accSplitterRole:
		return atspiRoleSeparator
	case accTabRole:
		return atspiRolePageTabList
	case accTabItemRole:
		return atspiRolePageTab
	case accMenuRole:
		return atspiRoleMenu
	case accMenuItemRole:
		return atspiRoleMenuItem
	case accProgressRole:
		return atspiRoleProgressBar
	case accSliderRole:
		return atspiRoleSlider
	case accImageRole:
		return atspiRoleImage
	}
	return atspiRoleLabel
}

// atspiRoleName is the role's name as libatspi spells it.
func atspiRoleName(role uint32) string {
	switch role {
	case atspiRoleCheckBox:
		return "check box"
	case atspiRoleComboBox:
		return "combo box"
	case atspiRoleFrame:
		return "frame"
	case atspiRoleList:
		return "list"
	case atspiRoleListItem:
		return "list item"
	case atspiRoleMenu:
		return "menu"
	case atspiRoleMenuItem:
		return "menu item"
	case atspiRolePageTab:
		return "page tab"
	case atspiRolePageTabList:
		return "page tab list"
	case atspiRolePasswordText:
		return "password text"
	case atspiRoleProgressBar:
		return "progress bar"
	case atspiRolePushButton:
		return "button"
	case atspiRoleSeparator:
		return "separator"
	case atspiRoleSlider:
		return "slider"
	case atspiRoleStatusBar:
		return "status bar"
	case atspiRoleText:
		return "text"
	case atspiRoleApplication:
		return "application"
	case atspiRoleEntry:
		return "entry"
	case atspiRoleHeading:
		return "heading"
	case atspiRoleImage:
		return "image"
	}
	return "label"
}

type atspiStateSet [2]uint32

func (s *atspiStateSet) add(states ...int) {
	for _, n := range states {
		s[n/32] |= 1 << (n % 32)
	}
}

func (s atspiStateSet) has(n int) bool { return s[n/32]&(1<<(n%32)) != 0 }

// atspiStates is the element's state set.
func atspiStates(e accElement) atspiStateSet {
	var s atspiStateSet
	s.add(atspiStateVisible)
	if !e.Offscreen {
		s.add(atspiStateShowing)
	}
	if e.Enabled {
		s.add(atspiStateEnabled, atspiStateSensitive)
	}
	if e.Focusable {
		s.add(atspiStateFocusable)
	}
	if e.Focused {
		s.add(atspiStateFocused)
	}
	switch e.Role {
	case accToggleRole:
		s.add(atspiStateCheckable)
		if e.Checked {
			s.add(atspiStateChecked)
		}
	case accInputRole, accAreaRole:
		if e.Role == accAreaRole {
			s.add(atspiStateMultiLine)
		} else {
			s.add(atspiStateSingleLine)
		}
		s.add(atspiStateSelectableText)
		if e.ReadOnly || !e.Enabled {
			s.add(atspiStateReadOnly)
		} else {
			s.add(atspiStateEditable)
		}
		if e.Help != "" {
			s.add(atspiStateInvalidEntry)
		}
	case accRowRole, accTabItemRole:
		s.add(atspiStateSelectable)
		if e.Selected {
			s.add(atspiStateSelected)
		}
	case accMenuButtonRole:
		s.add(atspiStateHasPopup, atspiStateExpandable)
		if e.Expanded {
			s.add(atspiStateExpanded)
		} else {
			s.add(atspiStateCollapsed)
		}
	case accComboRole:
		s.add(atspiStateReadOnly)
	}
	return s
}

// atspiFrameStates is the window frame's state set. Active follows the
// window's keyboard focus.
func atspiFrameStates(active bool) atspiStateSet {
	var s atspiStateSet
	s.add(atspiStateEnabled, atspiStateSensitive, atspiStateShowing, atspiStateVisible, atspiStateResizable)
	if active {
		s.add(atspiStateActive)
	}
	return s
}

// atspiHasText reports whether the element exposes the Text interface:
// fields, and static text that a screen reader reviews by character.
func atspiHasText(r accRole) bool {
	switch r {
	case accInputRole, accAreaRole, accTextRole, accHeadingRole, accStatusRole:
		return true
	}
	return false
}

// atspiInterfaces lists the D-Bus interfaces the element implements.
func atspiInterfaces(e accElement) []string {
	out := []string{atspiAccessible, atspiComponent}
	if len(atspiActions(e)) > 0 {
		out = append(out, atspiAction)
	}
	if atspiHasText(e.Role) {
		out = append(out, atspiText)
	}
	if !e.Password && (e.Role == accInputRole || e.Role == accAreaRole) {
		out = append(out, atspiEditableText)
	}
	if e.Role.selectionContainer() {
		out = append(out, atspiSelection)
	}
	if e.Role.hasRange() {
		out = append(out, atspiValue)
	}
	return out
}

func atspiValueChange(old, next *accElement) (any, bool) {
	if next.Role == accProgressRole {
		return next.RangeValue, old.RangeValue != next.RangeValue || next.progressMaxChanged(old)
	}
	return next.Value, old.Value != next.Value
}

// atspiValueInfo gives the bounds, increment and current numeric value.
func atspiValueInfo(e accElement) (lo, hi, step, current float64) {
	if e.Role == accProgressRole {
		return e.Min, e.Max, 0, e.RangeValue
	}
	current, _ = strconv.ParseFloat(e.Value, 64)
	step = e.Step
	if !(step > 0) {
		step = 0
	}
	return e.Min, e.Max, step, current
}

// atspiSetValue returns the request that sets a slider's value, or false
// when it is disabled.
func atspiSetValue(e accElement, v float64) (accPending, bool) {
	if e.Role != accSliderRole || !e.Enabled || math.IsNaN(v) {
		return accPending{}, false
	}
	return accPending{verb: "setrange", key: e.Key, value: v}, true
}

// atspiActionInfo is one Action entry: its name, description and the
// queued request that performs it.
type atspiActionInfo struct {
	Name, Description string
	verb              string
}

// atspiActions lists the actions the element offers.
func atspiActions(e accElement) []atspiActionInfo {
	switch e.Role {
	case accButtonRole:
		return []atspiActionInfo{{"click", "Press the button", "invoke"}}
	case accMenuButtonRole:
		return []atspiActionInfo{{"click", "Open or close the menu", "invoke"}}
	case accMenuItemRole:
		return []atspiActionInfo{{"click", "Choose the menu item", "menu-item"}}
	case accComboRole:
		return []atspiActionInfo{{"click", "Choose the next option", "invoke"}}
	case accToggleRole:
		return []atspiActionInfo{{"toggle", "Turn on or off", "toggle"}}
	case accTabItemRole:
		return []atspiActionInfo{{"activate", "Show the tab", "select"}}
	case accRowRole:
		return []atspiActionInfo{{"activate", "Select the row", "select"}}
	}
	return nil
}

// atspiDoAction returns the request for action i, or false when the
// element is disabled or has no such action.
func atspiDoAction(e accElement, i int) (accPending, bool) {
	actions := atspiActions(e)
	if i < 0 || i >= len(actions) || !e.Enabled {
		return accPending{}, false
	}
	return accPending{verb: actions[i].verb, key: e.Key, row: e.Row}, true
}

// atspiTextContent is the text the Text interface exposes.
func atspiTextContent(e accElement) string {
	switch e.Role {
	case accInputRole, accAreaRole:
		return e.Value
	}
	if e.Value != "" {
		return e.Value
	}
	return e.Name
}

// atspiEditable reports whether EditableText may change the element.
func atspiEditable(e accElement) bool {
	return (e.Role == accInputRole || e.Role == accAreaRole) && e.Enabled && !e.ReadOnly && !e.Password
}

// atspiEdit replaces the runes [start, end) of the field's text with
// insert. It refuses a read-only or disabled field.
func atspiEdit(e accElement, start, end int, insert string) (string, bool) {
	if !atspiEditable(e) {
		return "", false
	}
	return accSplice(e.Value, start, end, insert), true
}

// atspiClampRange clamps [start, end) to [0, n]; an end of -1 or past
// the text means its end, as libatspi does.
func atspiClampRange(n, start, end int) (int, int) {
	if end < 0 || end > n {
		end = n
	}
	start = max(0, min(start, end))
	return start, end
}

// atspiSubstring returns the runes [start, end) of text.
func atspiSubstring(text string, start, end int) string {
	runes := []rune(text)
	start, end = atspiClampRange(len(runes), start, end)
	return string(runes[start:end])
}

// atspiCaret is the caret offset the Text interface reports: the field's
// caret while it is focused, else 0.
func atspiCaret(e accElement) int {
	if (e.Role == accInputRole || e.Role == accAreaRole) && e.Caret >= 0 {
		return e.Caret
	}
	return 0
}

// atspiSelectionRange is the field's selected range in runes, or false
// when nothing is selected.
func atspiSelectionRange(e accElement) (int, int, bool) {
	if e.Caret < 0 || e.Anchor < 0 || e.Caret == e.Anchor || (e.Role != accInputRole && e.Role != accAreaRole) {
		return 0, 0, false
	}
	return min(e.Caret, e.Anchor), max(e.Caret, e.Anchor), true
}

// atspiStringAt returns the unit of text at offset for a granularity, and
// its rune range. Lines break at newlines: the window wraps a text
// area's long lines when it draws them, which the text here does not
// show.
func atspiStringAt(text string, offset int, granularity uint32) (string, int, int) {
	runes := []rune(text)
	n := len(runes)
	if offset < 0 || offset > n || n == 0 {
		return "", 0, 0
	}
	start, end := offset, offset
	switch granularity {
	case atspiGranularityChar:
		if offset == n {
			return "", n, n
		}
		end = offset + 1
	case atspiGranularityWord:
		word := func(i int) bool { return atspiWordRune(runes[i]) }
		if offset == n || !word(offset) {
			// Between words: the word before the offset, if the offset
			// ends one, else nothing.
			if offset > 0 && word(offset-1) {
				start, end = offset-1, offset
			} else {
				return "", offset, offset
			}
		}
		for start > 0 && word(start-1) {
			start--
		}
		for end < n && word(end) {
			end++
		}
	case atspiGranularitySentence:
		for start > 0 && !atspiSentenceEnd(runes, start-1) {
			start--
		}
		for start < n && unicode.IsSpace(runes[start]) && start < offset {
			start++
		}
		for end < n && !atspiSentenceEnd(runes, end) {
			end++
		}
		if end < n {
			end++
		}
		for end < n && runes[end] == ' ' {
			end++
		}
	default: // line and paragraph: newline-delimited, newline included
		for start > 0 && runes[start-1] != '\n' {
			start--
		}
		for end < n && runes[end] != '\n' {
			end++
		}
		if end < n {
			end++
		}
	}
	return string(runes[start:end]), start, end
}

func atspiSentenceEnd(runes []rune, i int) bool {
	switch runes[i] {
	case '.', '!', '?', '\n':
		return i+1 == len(runes) || unicode.IsSpace(runes[i+1]) || runes[i] == '\n'
	}
	return false
}

// atspiBoundaryGranularity maps a boundary type to a granularity.
func atspiBoundaryGranularity(boundary uint32) uint32 {
	switch boundary {
	case atspiBoundaryWordStart, atspiBoundaryWordEnd:
		return atspiGranularityWord
	case atspiBoundarySentenceStart, atspiBoundarySentenceEnd:
		return atspiGranularitySentence
	case atspiBoundaryLineStart, atspiBoundaryLineEnd:
		return atspiGranularityLine
	}
	return atspiGranularityChar
}

// atspiWordRune reports whether r belongs to a word.
func atspiWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'' || r == '_'
}

// atspiTextAround implements GetTextBeforeOffset (dir -1),
// GetTextAtOffset (0) and GetTextAfterOffset (+1). Before and after step
// over the unit at offset, and for words over the spaces and punctuation
// between words, to the neighbouring unit.
func atspiTextAround(text string, offset int, boundary uint32, dir int) (string, int, int) {
	g := atspiBoundaryGranularity(boundary)
	s, start, end := atspiStringAt(text, offset, g)
	runes := []rune(text)
	n := len(runes)
	gap := func(i int) bool { return g == atspiGranularityWord && !atspiWordRune(runes[i]) }
	switch {
	case dir < 0:
		i := start - 1
		if start == end {
			i = min(offset, n) - 1
		}
		for i >= 0 && gap(i) {
			i--
		}
		if i < 0 {
			return "", 0, 0
		}
		return atspiStringAt(text, i, g)
	case dir > 0:
		i := end
		for i < n && gap(i) {
			i++
		}
		if i >= n {
			return "", n, n
		}
		return atspiStringAt(text, i, g)
	}
	return s, start, end
}

// atspiExtents converts a logical box to AT-SPI coordinates. origin is
// the window client area's top-left on the screen, in physical pixels;
// parent is the parent's logical box, for parent-relative coordinates.
func atspiExtents(box, parent image.Rectangle, origin image.Point, scale float64, coord uint32) (x, y, w, h int32) {
	px := func(v int) int32 { return int32(math.Round(float64(v) * scale)) }
	x, y, w, h = px(box.Min.X), px(box.Min.Y), px(box.Dx()), px(box.Dy())
	switch coord {
	case atspiCoordScreen:
		x += int32(origin.X)
		y += int32(origin.Y)
	case atspiCoordParent:
		x -= px(parent.Min.X)
		y -= px(parent.Min.Y)
	}
	return x, y, w, h
}

// atspiPoint converts a point in AT-SPI coordinates to a logical point in
// the window.
func atspiPoint(x, y int32, origin image.Point, scale float64, coord uint32) image.Point {
	fx, fy := float64(x), float64(y)
	if coord == atspiCoordScreen {
		fx -= float64(origin.X)
		fy -= float64(origin.Y)
	}
	if scale <= 0 {
		scale = 1
	}
	return image.Pt(int(math.Floor(fx/scale)), int(math.Floor(fy/scale)))
}

// atspiAttributes are the element's object attributes.
func atspiAttributes(e accElement) map[string]string {
	attrs := map[string]string{"toolkit": "gofastr"}
	if e.Key != "" && !e.static {
		attrs["id"] = e.Key
	}
	switch e.Role {
	case accStatusRole:
		attrs["live"] = "polite"
		attrs["container-live"] = "polite"
	case accHeadingRole:
		attrs["level"] = "1"
	case accRowRole:
		attrs["posinset"] = strconv.Itoa(e.Row + 1)
	}
	return attrs
}

// ---- tree ----

// atspiNode identifies an object in the published tree: the application
// root, the window frame, or an element by its stable id.
type atspiNode struct {
	kind uint8 // atspiRootNode, atspiFrameNode, atspiElementNode
	id   uint32
}

const (
	atspiRootNode uint8 = iota
	atspiFrameNode
	atspiElementNode
)

// atspiTree is the bridge's view of the window: the latest snapshot, a
// stable id for each element identity, and the screen transform. It is
// not safe for concurrent use; the bridge guards it with its mutex.
type atspiTree struct {
	snap     accSnapshot
	children [][]int // element index -> child element indexes
	top      []int   // window-level element indexes
	ids      map[accKey]uint32
	index    map[uint32]int // id -> element index
	nextID   uint32
	origin   image.Point
	scale    float64
	active   bool
}

func newATSPITree() *atspiTree {
	return &atspiTree{ids: map[accKey]uint32{}, index: map[uint32]int{}, scale: 1}
}

// set installs a snapshot, keeping ids for identities that survive.
func (t *atspiTree) set(snap accSnapshot) {
	ids := make(map[accKey]uint32, len(snap.Elements))
	index := make(map[uint32]int, len(snap.Elements))
	t.children = make([][]int, len(snap.Elements))
	t.top = t.top[:0]
	for i := range snap.Elements {
		e := &snap.Elements[i]
		key := e.identity()
		id, ok := t.ids[key]
		if !ok || t.snap.Elements[t.index[id]].Role != e.Role {
			t.nextID++
			id = t.nextID
		}
		ids[key], index[id] = id, i
		if e.Parent >= 0 && e.Parent < len(snap.Elements) {
			t.children[e.Parent] = append(t.children[e.Parent], i)
		} else {
			t.top = append(t.top, i)
		}
	}
	t.snap, t.ids, t.index = snap, ids, index
}

// element returns the element for an id.
func (t *atspiTree) element(id uint32) (accElement, int, bool) {
	i, ok := t.index[id]
	if !ok {
		return accElement{}, -1, false
	}
	return t.snap.Elements[i], i, true
}

func (t *atspiTree) nodeOf(i int) atspiNode {
	return atspiNode{kind: atspiElementNode, id: t.ids[t.snap.Elements[i].identity()]}
}

// parent returns a node's parent; the root's parent is the desktop,
// which the bridge supplies.
func (t *atspiTree) parent(n atspiNode) (atspiNode, bool) {
	switch n.kind {
	case atspiRootNode:
		return atspiNode{}, false
	case atspiFrameNode:
		return atspiNode{kind: atspiRootNode}, true
	}
	e, _, ok := t.element(n.id)
	if !ok {
		return atspiNode{}, false
	}
	if e.Parent >= 0 && e.Parent < len(t.snap.Elements) {
		return t.nodeOf(e.Parent), true
	}
	return atspiNode{kind: atspiFrameNode}, true
}

// childIndexes returns the element indexes of a node's children.
func (t *atspiTree) childIndexes(n atspiNode) []int {
	switch n.kind {
	case atspiFrameNode:
		return t.top
	case atspiElementNode:
		if _, i, ok := t.element(n.id); ok {
			return t.children[i]
		}
	}
	return nil
}

// childNodes returns a node's children.
func (t *atspiTree) childNodes(n atspiNode) []atspiNode {
	if n.kind == atspiRootNode {
		return []atspiNode{{kind: atspiFrameNode}}
	}
	idx := t.childIndexes(n)
	out := make([]atspiNode, len(idx))
	for k, i := range idx {
		out[k] = t.nodeOf(i)
	}
	return out
}

// indexInParent returns the node's position among its parent's children.
func (t *atspiTree) indexInParent(n atspiNode) int {
	switch n.kind {
	case atspiRootNode:
		return -1
	case atspiFrameNode:
		return 0
	}
	p, ok := t.parent(n)
	if !ok {
		return -1
	}
	for k, c := range t.childNodes(p) {
		if c == n {
			return k
		}
	}
	return -1
}

// box returns a node's logical box.
func (t *atspiTree) box(n atspiNode) image.Rectangle {
	if n.kind == atspiElementNode {
		e, _, _ := t.element(n.id)
		return e.Box
	}
	return image.Rectangle{Max: t.snap.Size}
}

// extents returns a node's extents in the coordinate type.
func (t *atspiTree) extents(n atspiNode, coord uint32) (x, y, w, h int32) {
	var parent image.Rectangle
	if p, ok := t.parent(n); ok {
		parent = t.box(p)
	}
	return atspiExtents(t.box(n), parent, t.origin, t.scale, coord)
}

// at returns the deepest node under a point, or false when the point is
// outside the window. An open menu is drawn over the controls and lies
// outside its button's box, so a point on it finds the menu or its item
// first.
func (t *atspiTree) at(within atspiNode, x, y int32, coord uint32) (atspiNode, bool) {
	p := atspiPoint(x, y, t.origin, t.scale, coord)
	if coord == atspiCoordParent {
		p = p.Add(t.box(within).Min)
	}
	under := func(c atspiNode) bool {
		e, _, _ := t.element(c.id)
		return c.kind == atspiElementNode && !e.Offscreen && p.In(e.Box)
	}
	if menu, ok := t.openMenuWithin(within); ok && under(menu) {
		for _, item := range t.childNodes(menu) {
			if under(item) {
				return item, true
			}
		}
		return menu, true
	}
	found := false
	var best atspiNode
	var walk func(n atspiNode)
	walk = func(n atspiNode) {
		for _, c := range t.childNodes(n) {
			if under(c) {
				best, found = c, true
				walk(c)
				return
			}
		}
	}
	walk(within)
	return best, found
}

// openMenuWithin returns the open menu among within's descendants, or
// false when none is open there.
func (t *atspiTree) openMenuWithin(within atspiNode) (atspiNode, bool) {
	var menu atspiNode
	found := false
	var walk func(n atspiNode)
	walk = func(n atspiNode) {
		for _, c := range t.childNodes(n) {
			if found {
				return
			}
			if e, _, ok := t.element(c.id); ok && c.kind == atspiElementNode && e.Role == accMenuRole {
				menu, found = c, true
				return
			}
			walk(c)
		}
	}
	walk(within)
	return menu, found
}

// selected returns the selected child indexes (within the container's
// children) of a list or tab list.
func (t *atspiTree) selected(n atspiNode) []int {
	var out []int
	for k, i := range t.childIndexes(n) {
		if e := t.snap.Elements[i]; e.Role.selectionItem() && e.Selected {
			out = append(out, k)
		}
	}
	return out
}

// selectChild returns the request that selects the container's k-th
// child, or false when it cannot be selected.
func (t *atspiTree) selectChild(n atspiNode, k int) (accPending, bool) {
	idx := t.childIndexes(n)
	if k < 0 || k >= len(idx) {
		return accPending{}, false
	}
	e := t.snap.Elements[idx[k]]
	if !e.Role.selectionItem() || !e.Enabled {
		return accPending{}, false
	}
	return accPending{verb: "select", key: e.Key, row: e.Row}, true
}

// ---- events ----

// atspiEvent is one signal to emit: interface Event.<Class>, member Kind.
type atspiEvent struct {
	node   atspiNode
	class  string // "Object" or "Window"
	member string // e.g. "StateChanged"
	minor  string // e.g. "focused"
	d1, d2 int32
	// value is the any_data payload: a string, an int32, or a node for
	// children-changed.
	value any
}

// diff lists the events that take the tree from its current snapshot to
// next, then installs next. The first snapshot raises no events.
func (t *atspiTree) diff(next accSnapshot, active bool) []atspiEvent {
	first := t.snap.Elements == nil && t.snap.Size == (image.Point{})
	prev := t.snap
	prevIDs := t.ids
	prevActive := t.active
	prevNode := func(i int) atspiNode {
		return atspiNode{kind: atspiElementNode, id: prevIDs[prev.Elements[i].identity()]}
	}
	t.set(next)
	t.active = active
	if first {
		return nil
	}
	var events []atspiEvent
	emit := func(n atspiNode, member, minor string, d1, d2 int32, value any) {
		events = append(events, atspiEvent{node: n, class: "Object", member: member, minor: minor, d1: d1, d2: d2, value: value})
	}
	frame := atspiNode{kind: atspiFrameNode}
	if prev.Title != next.Title {
		emit(frame, "PropertyChange", "accessible-name", 0, 0, next.Title)
	}
	// Removed elements leave their old parent first. The removed object
	// is already gone from the bus, so it raises nothing itself.
	parentOf := func(snap *accSnapshot, i int, node func(int) atspiNode) atspiNode {
		if p := snap.Elements[i].Parent; p >= 0 {
			return node(p)
		}
		return frame
	}
	// Only the top of a removed or added subtree is reported: its
	// descendants come and go with it.
	if prev.Structure != next.Structure {
		removed := make([]bool, len(prev.Elements))
		for i := range prev.Elements {
			key := prev.Elements[i].identity()
			if id, ok := t.ids[key]; ok && id == prevIDs[key] {
				continue
			}
			removed[i] = true
			if p := prev.Elements[i].Parent; p >= 0 && p < i && removed[p] {
				continue
			}
			emit(parentOf(&prev, i, prevNode), "ChildrenChanged", "remove", int32(atspiSiblingIndex(&prev, i)), 0, prevNode(i))
		}
	}
	prevByID := make(map[uint32]int, len(prev.Elements))
	for i := range prev.Elements {
		prevByID[prevIDs[prev.Elements[i].identity()]] = i
	}
	added := make([]bool, len(next.Elements))
	for i := range next.Elements {
		e := &next.Elements[i]
		n := t.nodeOf(i)
		j, existed := prevByID[n.id]
		if !existed {
			added[i] = true
			if p := e.Parent; p < 0 || p >= i || !added[p] {
				emit(parentOf(&next, i, t.nodeOf), "ChildrenChanged", "add", int32(t.indexInParent(n)), 0, n)
			}
			continue
		}
		old := &prev.Elements[j]
		if old.Name != e.Name {
			emit(n, "PropertyChange", "accessible-name", 0, 0, e.Name)
		}
		if old.Help != e.Help {
			emit(n, "PropertyChange", "accessible-description", 0, 0, e.Help)
		}
		if atspiHasText(e.Role) {
			if before, after := atspiTextContent(*old), atspiTextContent(*e); before != after {
				events = append(events, atspiTextChanges(n, before, after)...)
				if e.Role == accStatusRole && after != "" {
					emit(n, "Announcement", "", 1, 0, after) // 1: polite
				}
			}
		} else if value, changed := atspiValueChange(old, e); changed {
			emit(n, "PropertyChange", "accessible-value", 0, 0, value)
		}
		state := func(minor string, before, after bool) {
			if before != after {
				emit(n, "StateChanged", minor, b2i(after), 0, int32(0))
			}
		}
		state("checked", old.Checked, e.Checked)
		state("expanded", old.Expanded, e.Expanded)
		state("enabled", old.Enabled, e.Enabled)
		state("sensitive", old.Enabled, e.Enabled)
		state("showing", !old.Offscreen, !e.Offscreen)
		state("selected", old.Selected, e.Selected)
		state("read-only", old.ReadOnly || !old.Enabled, e.ReadOnly || !e.Enabled)
		if old.Selected != e.Selected && e.Selected && e.Role.selectionItem() {
			if p, ok := t.parent(n); ok {
				emit(p, "SelectionChanged", "", 0, 0, int32(0))
			}
		}
		if e.Focused && (e.Role == accInputRole || e.Role == accAreaRole) && e.Caret >= 0 && (old.Caret != e.Caret || !old.Focused) {
			emit(n, "TextCaretMoved", "", int32(e.Caret), 0, int32(0))
		}
	}
	// Focus moves last, so a screen reader reads the new element with
	// its new name and state.
	if accFocusKey(&prev) != accFocusKey(&next) {
		if prev.Focus >= 0 && prev.Focus < len(prev.Elements) {
			if _, ok := t.index[prevNode(prev.Focus).id]; ok {
				emit(prevNode(prev.Focus), "StateChanged", "focused", 0, 0, int32(0))
			}
		}
		if next.Focus >= 0 && next.Focus < len(next.Elements) {
			emit(t.nodeOf(next.Focus), "StateChanged", "focused", 1, 0, int32(0))
		}
	}
	if prevActive != active {
		member := "Deactivate"
		if active {
			member = "Activate"
		}
		emit(frame, "StateChanged", "active", b2i(active), 0, int32(0))
		events = append(events, atspiEvent{node: frame, class: "Window", member: member, value: next.Title})
		if active && next.Focus >= 0 && next.Focus < len(next.Elements) {
			emit(t.nodeOf(next.Focus), "StateChanged", "focused", 1, 0, int32(0))
		}
	}
	return events
}

// atspiSiblingIndex is element i's position among its parent's children.
func atspiSiblingIndex(snap *accSnapshot, i int) int {
	k := 0
	for j := 0; j < i; j++ {
		if snap.Elements[j].Parent == snap.Elements[i].Parent {
			k++
		}
	}
	return k
}

// atspiTextChanges describes a text change as a delete and an insert of
// the differing middle, in runes, so typing one character reports one
// inserted character.
func atspiTextChanges(n atspiNode, before, after string) []atspiEvent {
	a, b := []rune(before), []rune(after)
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var out []atspiEvent
	if removed := a[pre : len(a)-suf]; len(removed) > 0 {
		out = append(out, atspiEvent{node: n, class: "Object", member: "TextChanged", minor: "delete", d1: int32(pre), d2: int32(len(removed)), value: string(removed)})
	}
	if inserted := b[pre : len(b)-suf]; len(inserted) > 0 {
		out = append(out, atspiEvent{node: n, class: "Object", member: "TextChanged", minor: "insert", d1: int32(pre), d2: int32(len(inserted)), value: string(inserted)})
	}
	return out
}

func b2i(v bool) int32 {
	if v {
		return 1
	}
	return 0
}

// atspiAppName is the application's name: the window title, or the
// executable's name before the first view has a title.
func atspiAppName(title, executable string) string {
	if title != "" {
		return title
	}
	if i := strings.LastIndexByte(executable, '/'); i >= 0 {
		executable = executable[i+1:]
	}
	return executable
}
