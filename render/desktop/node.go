package desktop

import (
	"image"
	"image/color"
	"math"
)

type nodeKind uint8

const (
	emptyNode nodeKind = iota
	horizontalNode
	verticalNode
	splitNode
	panelNode
	textNode
	headingNode
	statusNode
	buttonNode
	choiceNode
	tableNode
	detailNode
	canvasNode
	inputNode
	areaNode
	checkboxNode
	switchNode
	tabsNode
	menuNode
	dialogNode
	surfaceNode
	sliderNode
	paragraphNode
	scrollNode
	mediaNode
	gridNode
	progressNode
	viewNode
)

// Node is a value that describes part of a desktop view. Build a new tree
// when application state changes. Give interactive nodes distinct keys that
// stay the same when a node moves within the window.
type Node struct {
	kind                  nodeKind
	key                   string
	width                 int
	flexWidth             bool
	height                int
	padding               int
	gap                   int
	ratio                 int
	children              []Node
	value                 any
	card                  *mediaCard
	table                 *screenTable
	accessName            string
	bold                  []textRun // bold byte ranges in a read-only text area
	dropFile              func(path string)
	help                  string
	returnFocus           string
	listRow, listSelected bool
	// Shared lists that reorder and shared tables keep accessible row
	// identities across moves and sorts.
	rowID       func(index int) string
	activateRow func(index int)
}

// HStack lays out children left to right, with a gap in logical pixels.
func HStack(gap int, children ...Node) Node {
	return Node{kind: horizontalNode, gap: max(0, gap), children: children}
}

// VStack lays out children top to bottom, with a gap in logical pixels.
func VStack(gap int, children ...Node) Node {
	return Node{kind: verticalNode, gap: max(0, gap), children: children}
}

// Split lays out two panes with a draggable divider. The initial percentage
// belongs to the first pane. The renderer retains later drag positions by key.
func Split(key string, percent int, first, second Node) Node {
	return Node{
		kind: splitNode, key: key, ratio: clampSplit(percent),
		children: []Node{first, second},
	}
}

// Scroll shows child in an area that scrolls vertically, with a scroll
// bar at its right edge while the content is taller than the area. The
// renderer keeps the scroll position by key, so give the area a key that
// changes when it shows other content, such as another record.
//
// The child is laid out at its full height: the heights its nodes ask
// for, plus gaps and padding. Stacks, rows, splits, panels and tab strips
// are measured through to their children. Inside a scroll area a child with a
// flexible height gets at least 120 logical pixels (an empty node, used
// as a spacer, gets none), and when the content is shorter than the area
// the flexible children share the room left over, as they do in a stack.
//
// The mouse wheel and the trackpad scroll the area, except over a table
// or a text area that has rows of its own to scroll; so do dragging the
// scroll bar, and Page Up and Page Down while a control inside the area
// other than a table or a text area has the focus. Moving the focus with
// Tab, Shift+Tab or View.Focus scrolls the focused control into view.
// Content is clipped to the area, for painting, clicks and accessibility.
//
// A Scroll inside another Scroll is refused, except in a dialog's panel,
// which is a separate layer.
func Scroll(key string, child Node) Node {
	return Node{kind: scrollNode, key: key, children: []Node{child}}
}

func Panel(child Node) Node {
	return Node{kind: panelNode, children: []Node{child}}
}

func Text(value string) Node { return Node{kind: textNode, value: value} }

// Paragraph draws read-only text wrapped to its width, line by line, and
// cuts it off at the bottom of its box. Its height is flexible; give it a
// Height inside a dialog, which sizes to its content.
func Paragraph(value string) Node { return Node{kind: paragraphNode, value: value} }
func Heading(value string) Node   { return Node{kind: headingNode, value: value} }
func Status(value string) Node    { return Node{kind: statusNode, value: value} }

func PushButton(key string, button Button) Node {
	return Node{kind: buttonNode, key: key, value: button}
}

func SelectBox(key string, choice Choice) Node {
	return Node{kind: choiceNode, key: key, value: choice}
}

func VirtualTable(key string, table Table) Node {
	return Node{kind: tableNode, key: key, value: table}
}

func Details(key string, detail Detail) Node {
	return Node{kind: detailNode, key: key, value: detail}
}

// Field is a controlled text field. Change receives committed text. Submit
// runs on Enter in TextInput or Ctrl+Enter in TextArea. Text is drawn in
// the window's proportional UI font; Mono draws it in the monospaced font
// instead, for code, logs or columns of figures.
type Field struct {
	Label, Value, Placeholder, Error string
	Disabled                         bool
	Mono                             bool
	// ReadOnly fields take the focus, select, copy and scroll, but refuse
	// every edit: typing, input methods, cut, paste, Backspace, Delete and
	// Enter. Change is not called. A read-only TextArea is how a long
	// passage, such as a log, scrolls without a Scroll container.
	ReadOnly bool
	secure   bool
	Change   func(string)
	Submit   func()
}

// editable reports whether the field takes edits.
func (f Field) editable() bool { return f.Change != nil && !f.Disabled && !f.ReadOnly }

func TextInput(key string, field Field) Node {
	return Node{kind: inputNode, key: key, value: field}
}

func TextArea(key string, field Field) Node {
	return Node{kind: areaNode, key: key, value: field}
}

type Toggle struct {
	Label             string
	Checked, Disabled bool
	Change            func(bool)
}

func Checkbox(key string, toggle Toggle) Node {
	return Node{kind: checkboxNode, key: key, value: toggle}
}

func Switch(key string, toggle Toggle) Node {
	return Node{kind: switchNode, key: key, value: toggle}
}

// Canvas draws within the node's local bounds. Drawing is clipped to the node.
// The canvas is valid only while the Paint callback runs.
type Canvas interface {
	Bounds() image.Rectangle
	Fill(rect image.Rectangle, ink color.Color)
	Text(at image.Point, value string, ink color.Color)
}

func Paint(draw func(Canvas)) Node {
	return Node{kind: canvasNode, value: draw}
}

// PointerPhase says where a pointer event falls in a press.
type PointerPhase uint8

const (
	PointerDown PointerPhase = iota // the button went down inside the surface
	PointerDrag                     // the pointer moved while the button stays down
	PointerUp                       // the button was released
)

// PointerEvent is a mouse press, drag or release on a Surface. At is in the
// surface's local coordinates, like Canvas.Bounds. During a drag the
// pointer can leave the surface, so At can fall outside Size.
type PointerEvent struct {
	Phase PointerPhase
	At    image.Point
	Size  image.Point
}

// Surface is a custom-drawn area that also takes pointer input. Paint runs
// on every drawn frame; Pointer runs on the window thread, and the view is
// rebuilt after it returns. Label names the surface for accessibility.
type Surface struct {
	Label   string
	Paint   func(Canvas)
	Pointer func(PointerEvent)
}

// Draw makes a keyed Surface node. The surface keeps receiving drag and
// release events after a press, until the button is released. If the press
// removes the surface or opens a dialog, the drag ends without a release
// event.
func Draw(key string, surface Surface) Node {
	return Node{kind: surfaceNode, key: key, value: surface}
}

// Range is a controlled slider value between Min and Max. A finite Step
// above zero rounds values to a multiple of Step above Min, so the slider
// reaches Max only when Step divides the range; otherwise any value is
// allowed. Arrow keys move by such a Step, and otherwise by a twentieth of
// the range. A range with Max not above Min, or a bound that is NaN or
// infinite, is disabled.
type Range struct {
	Label           string
	Value, Min, Max float64
	Step            float64
	Disabled        bool
	Change          func(float64)
}

// Slider makes a horizontal slider. Click or drag on the track to set the
// value; when focused, arrow keys, Home and End change it.
func Slider(key string, r Range) Node {
	return Node{kind: sliderNode, key: key, value: r}
}

// Width sets the requested width in logical pixels. Zero uses the default.
func (n Node) Width(pixels int) Node { n.width = max(0, pixels); return n }

// Height sets the requested height in logical pixels. Zero uses the default.
func (n Node) Height(pixels int) Node { n.height = max(0, pixels); return n }

// Padding insets a node's contents on all four sides.
func (n Node) Padding(pixels int) Node { n.padding = max(0, pixels); return n }

// sliderValue clamps v to the range and rounds it to the step.
func sliderValue(r Range, v float64) float64 {
	if math.IsNaN(r.Min) || math.IsNaN(r.Max) {
		return 0
	}
	if math.IsNaN(v) {
		v = r.Min
	}
	if r.Step > 0 && !math.IsInf(r.Step, 1) {
		v = r.Min + math.Round((v-r.Min)/r.Step)*r.Step
	}
	return max(r.Min, min(r.Max, v))
}
