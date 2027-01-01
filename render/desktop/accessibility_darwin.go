package desktop

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
	"structs"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/hajimehoshi/ebiten/v2"
)

// NSAccessibility bridge for the GPU window on macOS.
//
// The window's content view is Ebitengine's own NSView, which paints with
// Metal and has no accessible children. The bridge gives it some: each
// element of the scene's accSnapshot becomes an instance of an
// NSAccessibilityElement subclass whose getters read the published
// snapshot, and the content view is moved to a runtime subclass that
// answers accessibilityChildren, accessibilityFocusedUIElement and
// accessibilityHitTest: from the same snapshot. Closing the bridge moves
// the view back to its own class.
//
// AppKit calls the getters and actions on the main thread. Actions are
// queued and run on the game thread from Update, like keyboard input.
// Publish runs on the main thread and posts notifications for what changed.

// cgPoint, cgSize and cgRect match CoreGraphics' CGPoint, CGSize and CGRect
// (NSPoint, NSSize and NSRect on 64-bit macOS).
type cgPoint struct{ X, Y float64 }
type cgSize struct{ W, H float64 }
type cgRect struct {
	Origin cgPoint
	Size   cgSize
}

// The Objective-C type encodings of the methods that take or return a
// struct. They are spelled out because objc.RegisterClass would derive the
// struct names from the Go types.
const (
	axEncFrame   = "{CGRect={CGPoint=dd}{CGSize=dd}}16@0:8"
	axEncHitTest = "@32@0:8{CGPoint=dd}16"
)

var (
	selAlloc               = objc.RegisterName("alloc")
	selInit                = objc.RegisterName("init")
	selRelease             = objc.RegisterName("release")
	selSharedApplication   = objc.RegisterName("sharedApplication")
	selWindows             = objc.RegisterName("windows")
	selCount               = objc.RegisterName("count")
	selObjectAtIndex       = objc.RegisterName("objectAtIndex:")
	selIsKindOfClass       = objc.RegisterName("isKindOfClass:")
	selContentView         = objc.RegisterName("contentView")
	selSubviews            = objc.RegisterName("subviews")
	selSuperview           = objc.RegisterName("superview")
	selDidAddSubview       = objc.RegisterName("didAddSubview:")
	selBounds              = objc.RegisterName("bounds")
	selIsFlipped           = objc.RegisterName("isFlipped")
	selConvertRectToView   = objc.RegisterName("convertRect:toView:")
	selConvertPointFrom    = objc.RegisterName("convertPoint:fromView:")
	selConvertRectToScreen = objc.RegisterName("convertRectToScreen:")
	selConvertPointScreen  = objc.RegisterName("convertPointFromScreen:")
	selStringWithUTF8      = objc.RegisterName("stringWithUTF8String:")
	selUTF8String          = objc.RegisterName("UTF8String")
	selNumberWithBool      = objc.RegisterName("numberWithBool:")
	selNumberWithDouble    = objc.RegisterName("numberWithDouble:")
	selArrayWithObjects    = objc.RegisterName("arrayWithObjects:count:")
	selArray               = objc.RegisterName("array")
	selDictWithObjects     = objc.RegisterName("dictionaryWithObjects:forKeys:count:")

	selAXRole             = objc.RegisterName("accessibilityRole")
	selAXSubrole          = objc.RegisterName("accessibilitySubrole")
	selAXRoleDescription  = objc.RegisterName("accessibilityRoleDescription")
	selAXLabel            = objc.RegisterName("accessibilityLabel")
	selAXTitle            = objc.RegisterName("accessibilityTitle")
	selAXValue            = objc.RegisterName("accessibilityValue")
	selAXMinValue         = objc.RegisterName("accessibilityMinValue")
	selAXMaxValue         = objc.RegisterName("accessibilityMaxValue")
	selAXSetValue         = objc.RegisterName("setAccessibilityValue:")
	selAXHelp             = objc.RegisterName("accessibilityHelp")
	selAXIdentifier       = objc.RegisterName("accessibilityIdentifier")
	selAXParent           = objc.RegisterName("accessibilityParent")
	selAXChildren         = objc.RegisterName("accessibilityChildren")
	selAXWindow           = objc.RegisterName("accessibilityWindow")
	selAXTopLevel         = objc.RegisterName("accessibilityTopLevelUIElement")
	selAXFrame            = objc.RegisterName("accessibilityFrame")
	selAXIsElement        = objc.RegisterName("isAccessibilityElement")
	selAXEnabled          = objc.RegisterName("isAccessibilityEnabled")
	selAXFocused          = objc.RegisterName("isAccessibilityFocused")
	selAXSetFocused       = objc.RegisterName("setAccessibilityFocused:")
	selAXSelected         = objc.RegisterName("isAccessibilitySelected")
	selAXSetSelected      = objc.RegisterName("setAccessibilitySelected:")
	selAXExpanded         = objc.RegisterName("isAccessibilityExpanded")
	selAXSetExpanded      = objc.RegisterName("setAccessibilityExpanded:")
	selAXPress            = objc.RegisterName("accessibilityPerformPress")
	selAXIncrement        = objc.RegisterName("accessibilityPerformIncrement")
	selAXDecrement        = objc.RegisterName("accessibilityPerformDecrement")
	selAXRows             = objc.RegisterName("accessibilityRows")
	selAXVisibleRows      = objc.RegisterName("accessibilityVisibleRows")
	selAXSelectedRows     = objc.RegisterName("accessibilitySelectedRows")
	selAXSetSelectedRows  = objc.RegisterName("setAccessibilitySelectedRows:")
	selAXSelectedChildren = objc.RegisterName("accessibilitySelectedChildren")
	selAXTabs             = objc.RegisterName("accessibilityTabs")
	selAXIndex            = objc.RegisterName("accessibilityIndex")
	selAXSelectorAllowed  = objc.RegisterName("isAccessibilitySelectorAllowed:")
	selAXFocusedUIElement = objc.RegisterName("accessibilityFocusedUIElement")
	selAXHitTest          = objc.RegisterName("accessibilityHitTest:")
)

// axRuntime holds the classes and AppKit functions the bridge registers
// once per process.
var axRuntime struct {
	once sync.Once
	err  error
	// element is the base element class; classes holds its subclasses by
	// the setters they add, and setters the methods that add them.
	element objc.Class
	mu      sync.Mutex
	classes map[axCaps]objc.Class
	setters map[axCaps]objc.MethodDef
	// hosts maps the content view's own class, and its subviews', to the
	// subclass that answers for their accessibility.
	hosts map[axHostKey]objc.Class

	post         func(element, name objc.ID)
	postInfo     func(element, name, info objc.ID)
	roleDesc     func(role, subrole objc.ID) objc.ID
	setClass     func(obj objc.ID, class objc.Class) objc.Class
	sendSuper    func(super *axSuper, sel objc.SEL) objc.ID
	sendSuper1   func(super *axSuper, sel objc.SEL, arg objc.ID) objc.ID
	className    func(class objc.Class) string
	selectorName func(sel objc.SEL) string
}

// axNodes maps each live element object to its node, and axHosts each
// content view with a bridge to its provider.
var axNodes, axHosts sync.Map // objc.ID -> *axNode, objc.ID -> *axProvider

func axLoadRuntime() error {
	axRuntime.once.Do(func() {
		appKit, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			axRuntime.err = fmt.Errorf("desktop: load AppKit: %w", err)
			return
		}
		libobjc, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			axRuntime.err = fmt.Errorf("desktop: load the Objective-C runtime: %w", err)
			return
		}
		purego.RegisterLibFunc(&axRuntime.post, appKit, "NSAccessibilityPostNotification")
		purego.RegisterLibFunc(&axRuntime.postInfo, appKit, "NSAccessibilityPostNotificationWithUserInfo")
		purego.RegisterLibFunc(&axRuntime.roleDesc, appKit, "NSAccessibilityRoleDescription")
		purego.RegisterLibFunc(&axRuntime.setClass, libobjc, "object_setClass")
		purego.RegisterLibFunc(&axRuntime.sendSuper, libobjc, "objc_msgSendSuper2")
		purego.RegisterLibFunc(&axRuntime.sendSuper1, libobjc, "objc_msgSendSuper2")
		purego.RegisterLibFunc(&axRuntime.className, libobjc, "class_getName")
		purego.RegisterLibFunc(&axRuntime.selectorName, libobjc, "sel_getName")
		axRuntime.hosts = map[axHostKey]objc.Class{}
		axRuntime.classes = map[axCaps]objc.Class{}
		axRuntime.element, axRuntime.setters, axRuntime.err = axRegisterElementClass()
	})
	return axRuntime.err
}

// ---- pure mapping from the snapshot to NSAccessibility ----

func axRole(r accRole) string {
	switch r {
	case accHeadingRole:
		return "AXHeading"
	case accButtonRole:
		return "AXButton"
	case accToggleRole:
		return "AXCheckBox"
	case accComboRole:
		return "AXPopUpButton"
	case accInputRole:
		return "AXTextField"
	case accAreaRole:
		return "AXTextArea"
	case accListRole:
		return "AXTable"
	case accRowRole:
		return "AXRow"
	case accSplitterRole:
		return "AXSplitter"
	case accTabRole:
		return "AXTabGroup"
	case accTabItemRole:
		return "AXRadioButton"
	case accMenuButtonRole:
		return "AXMenuButton"
	case accMenuRole:
		return "AXMenu"
	case accMenuItemRole:
		return "AXMenuItem"
	case accProgressRole:
		return "AXProgressIndicator"
	case accSliderRole:
		return "AXSlider"
	case accImageRole:
		return "AXImage"
	}
	return "AXStaticText" // text and status
}

func axSubrole(e accElement) string {
	if e.Password {
		return "AXSecureTextField"
	}
	switch e.Role {
	case accTabItemRole:
		return "AXTabButton"
	case accRowRole:
		return "AXTableRow"
	}
	return ""
}

// axTextRole reports roles whose name is the text itself, read as the
// value rather than as a label.
func axTextRole(e accElement) bool {
	return e.Role == accStatusRole || (e.Role == accTextRole && e.Value == "")
}

// axLabel is the element's AXDescription.
func axLabel(e accElement) string {
	switch {
	case axTextRole(e), e.Role == accHeadingRole, e.Role == accComboRole:
		return "" // the text is the title or the value
	}
	return e.Name
}

// axTitle is the element's AXTitle: the text of a heading.
func axTitle(e accElement) string {
	if e.Role == accHeadingRole {
		return e.Name
	}
	return ""
}

type axValueKind uint8

const (
	axNoValue axValueKind = iota
	axStringValue
	axBoolValue
	axNumberValue
)

// axValue is the element's AXValue: text for fields, the selected option
// for pop-up buttons, 0 or 1 for check boxes and tab buttons, a number for
// sliders.
func axValue(e accElement) (axValueKind, string, float64) {
	switch {
	case e.Password:
		return axNoValue, "", 0
	case axTextRole(e):
		return axStringValue, e.Name, 0
	case e.Role == accTextRole, e.Role == accInputRole, e.Role == accAreaRole, e.Role == accComboRole:
		return axStringValue, e.Value, 0
	case e.Role == accToggleRole:
		return axBoolValue, "", axBool(e.Checked)
	case e.Role == accTabItemRole:
		return axBoolValue, "", axBool(e.Selected)
	case e.Role == accProgressRole:
		return axNumberValue, "", e.RangeValue
	case e.Role == accSliderRole:
		v, err := strconv.ParseFloat(e.Value, 64)
		if err != nil {
			return axNoValue, "", 0
		}
		return axNumberValue, "", v
	}
	return axNoValue, "", 0
}

func axBool(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// axEditable reports a text field that accepts a new value.
func axEditable(e accElement) bool {
	return (e.Role == accInputRole || e.Role == accAreaRole) && e.Enabled && !e.ReadOnly && !e.Password
}

func axSliderAction(direction float64) func(accElement) (accPending, bool) {
	return func(e accElement) (accPending, bool) {
		if e.Role != accSliderRole || !e.Enabled || e.ReadOnly {
			return accPending{}, false
		}
		kind, _, value := axValue(e)
		if kind != axNumberValue {
			return accPending{}, false
		}
		step := sliderKeyStep(e.Min, e.Max, e.Step)
		return accPending{verb: "setrange", key: e.Key, value: max(e.Min, min(e.Max, value+direction*step))}, true
	}
}

// axPressAction is what AXPress does on the element.
func axPressAction(e accElement) (accPending, bool) {
	if !e.Enabled {
		return accPending{}, false
	}
	switch e.Role {
	case accButtonRole, accMenuButtonRole, accComboRole:
		return accPending{verb: "invoke", key: e.Key}, true
	case accMenuItemRole:
		return accPending{verb: "menu-item", key: e.Key, row: e.Row}, true
	case accToggleRole:
		return accPending{verb: "toggle", key: e.Key}, true
	case accTabItemRole:
		return accPending{verb: "select", key: e.Key, row: e.Row}, true
	}
	return accPending{}, false
}

// axFocusAction is what setting AXFocused to true does.
func axFocusAction(e accElement) (accPending, bool) {
	if !e.Focusable {
		return accPending{}, false
	}
	switch e.Role {
	case accTabItemRole:
		return accPending{verb: "select", key: e.Key, row: e.Row}, true
	case accMenuItemRole:
		return accPending{verb: "menu-focus", key: e.Key, row: e.Row}, true
	}
	return accPending{verb: "focus", key: e.Key}, true
}

// axSelectAction is what setting AXSelected to true does. Lists and tab
// groups hold one selection, so clearing it is not an action.
func axSelectAction(e accElement) (accPending, bool) {
	if !e.Enabled {
		return accPending{}, false
	}
	switch e.Role {
	case accRowRole, accTabItemRole:
		return accPending{verb: "select", key: e.Key, row: e.Row}, true
	case accMenuItemRole:
		return accPending{verb: "menu-focus", key: e.Key, row: e.Row}, true
	}
	return accPending{}, false
}

// axAllowed answers isAccessibilitySelectorAllowed: for the selectors the
// bridge decides on. handled is false for selectors it leaves to AppKit.
// Every other setter is refused, so a client cannot rename an element or
// write a value the scene would not keep.
func axAllowed(e accElement, sel string) (allowed, handled bool) {
	switch sel {
	case "setAccessibilityValue:":
		return axEditable(e), true
	case "accessibilityPerformIncrement", "accessibilityPerformDecrement":
		_, ok := axSliderAction(1)(e)
		return ok, true
	case "accessibilityPerformPress":
		_, ok := axPressAction(e)
		return ok, true
	case "setAccessibilityFocused:":
		_, ok := axFocusAction(e)
		return ok, true
	case "setAccessibilitySelected:":
		_, ok := axSelectAction(e)
		return ok, true
	case "setAccessibilityExpanded:":
		return e.Role == accMenuButtonRole && e.Enabled, true
	case "setAccessibilitySelectedRows:":
		return e.Role == accListRole && e.Enabled, true
	}
	if strings.HasPrefix(sel, "setAccessibility") || strings.HasPrefix(sel, "accessibilityPerform") {
		return false, true
	}
	return false, false
}

// axCaps is the set of attributes a client may set on an element. AppKit
// reports an attribute as settable when the element's class implements its
// setter, whatever isAccessibilitySelectorAllowed: answers, so each set of
// capabilities gets its own subclass that implements only those setters.
type axCaps uint8

const (
	axSetValue axCaps = 1 << iota
	axSetFocused
	axSetSelected
	axSetExpanded
	axSetSelectedRows
	axAllCaps = axSetSelectedRows<<1 - 1
)

// axSetters pairs each capability with the setter it adds.
var axSetters = []struct {
	cap axCaps
	sel string
}{
	{axSetValue, "setAccessibilityValue:"},
	{axSetFocused, "setAccessibilityFocused:"},
	{axSetSelected, "setAccessibilitySelected:"},
	{axSetExpanded, "setAccessibilityExpanded:"},
	{axSetSelectedRows, "setAccessibilitySelectedRows:"},
}

func axCapsOf(e accElement) axCaps {
	var caps axCaps
	for _, s := range axSetters {
		if allowed, _ := axAllowed(e, s.sel); allowed {
			caps |= s.cap
		}
	}
	return caps
}

// axViewRect converts a box in the scene's logical pixels to the content
// view's coordinates. size is the scene's size and bounds the view's.
func axViewRect(box image.Rectangle, size image.Point, bounds cgRect, flipped bool) cgRect {
	scale := 1.0
	if size.X > 0 && bounds.Size.W > 0 {
		scale = bounds.Size.W / float64(size.X)
	}
	r := cgRect{
		Origin: cgPoint{X: bounds.Origin.X + float64(box.Min.X)*scale},
		Size:   cgSize{W: float64(box.Dx()) * scale, H: float64(box.Dy()) * scale},
	}
	if flipped {
		r.Origin.Y = bounds.Origin.Y + float64(box.Min.Y)*scale
	} else {
		r.Origin.Y = bounds.Origin.Y + bounds.Size.H - float64(box.Max.Y)*scale
	}
	return r
}

// axScenePoint converts a point in the content view's coordinates to the
// scene's logical pixels.
func axScenePoint(p cgPoint, size image.Point, bounds cgRect, flipped bool) image.Point {
	scale := 1.0
	if size.X > 0 && bounds.Size.W > 0 {
		scale = bounds.Size.W / float64(size.X)
	}
	y := p.Y - bounds.Origin.Y
	if !flipped {
		y = bounds.Size.H - y
	}
	return image.Pt(int(math.Floor((p.X-bounds.Origin.X)/scale)), int(math.Floor(y/scale)))
}

// axHit returns the index of the innermost element under the point, or -1.
// An open menu is drawn over the whole scene, so its items and the menu
// are checked first. Otherwise children follow their parents, so the last
// match is the innermost one.
func axHit(snap *accSnapshot, p image.Point) int {
	under := func(i int) bool {
		e := &snap.Elements[i]
		return !e.Offscreen && p.In(e.Box)
	}
	for _, role := range []accRole{accMenuItemRole, accMenuRole} {
		for i := len(snap.Elements) - 1; i >= 0; i-- {
			if snap.Elements[i].Role == role && under(i) {
				return i
			}
		}
	}
	for i := len(snap.Elements) - 1; i >= 0; i-- {
		if under(i) {
			return i
		}
	}
	return -1
}

// axNote is a notification to post after a publish. Index is the element
// in the new snapshot, or -1 for the window. Text is an
// announcement's message.
type axNote struct {
	Name  string
	Index int
	Text  string
}

// axNotes lists the notifications that tell assistive technology what
// changed between two snapshots. Elements are matched by identity and
// role, as the bridge reuses their objects.
func axNotes(prev, next *accSnapshot) []axNote {
	var notes []axNote
	old := make(map[accKey]int, len(prev.Elements))
	for i := range prev.Elements {
		old[prev.Elements[i].identity()] = i
	}
	layout := next.Structure != prev.Structure
	posted := map[axNote]bool{}
	add := func(n axNote) {
		if !posted[n] {
			posted[n] = true
			notes = append(notes, n)
		}
	}
	for i := range next.Elements {
		e := &next.Elements[i]
		j, ok := old[e.identity()]
		if !ok || prev.Elements[j].Role != e.Role {
			if e.Role == accMenuRole {
				add(axNote{Name: "AXMenuOpened", Index: i})
			}
			continue
		}
		was := &prev.Elements[j]
		if was.Box != e.Box || was.Offscreen != e.Offscreen {
			layout = true
		}
		if e.Role == accStatusRole && was.Name != e.Name && e.Name != "" {
			add(axNote{Name: "AXAnnouncementRequested", Index: i, Text: e.Name})
		}
		k1, s1, n1 := axValue(*was)
		k2, s2, n2 := axValue(*e)
		if k1 != k2 || s1 != s2 || n1 != n2 || e.progressMaxChanged(was) {
			add(axNote{Name: "AXValueChanged", Index: i})
		}
		if axLabel(*was) != axLabel(*e) || axTitle(*was) != axTitle(*e) {
			add(axNote{Name: "AXTitleChanged", Index: i})
		}
		if was.Selected != e.Selected && e.Role.selectionItem() && e.Parent >= 0 {
			if e.Role == accRowRole {
				add(axNote{Name: "AXSelectedRowsChanged", Index: e.Parent})
			}
			add(axNote{Name: "AXSelectedChildrenChanged", Index: e.Parent})
		}
	}
	if layout {
		notes = append([]axNote{{Name: "AXLayoutChanged", Index: -1}}, notes...)
	}
	if accFocusKey(next) != accFocusKey(prev) && next.Focus >= 0 {
		add(axNote{Name: "AXFocusedUIElementChanged", Index: next.Focus})
	}
	return notes
}

// ---- provider ----

type axNode struct {
	provider *axProvider
	id       objc.ID
	el       accElement
	caps     axCaps
	idx      int
	children []int
	dead     bool
}

type axProvider struct {
	actions accActions

	mu sync.Mutex
	// view is the content view the elements belong to, window its window.
	// Both are zero in tests that run without a window.
	view, window objc.ID
	// ownView is the view's class before the bridge moved it to a subclass.
	ownView objc.Class
	snap    accSnapshot
	nodes   []*axNode // index-aligned with snap.Elements
	top     []int     // window-level elements
	byKey   map[accKey]*axNode
	closed  bool
	queue   []accPending
}

func newAXProvider(view, window objc.ID, actions accActions) (*axProvider, error) {
	if err := axLoadRuntime(); err != nil {
		return nil, err
	}
	return &axProvider{view: view, window: window, actions: actions, byKey: map[accKey]*axNode{}}, nil
}

// axAttach finds the GPU window, gives its content view the bridge's
// accessibility, and returns the provider. Call it on the main thread.
//
// The window itself keeps its class: AppKit leaves a window whose class
// was swapped out of the application's AXWindows.
func axAttach(actions accActions) (*axProvider, error) {
	if err := axLoadRuntime(); err != nil {
		return nil, err
	}
	window := axFindWindow()
	if window == 0 {
		return nil, errors.New("desktop: the GPU window is not open yet")
	}
	view := window.Send(selContentView)
	if view == 0 {
		return nil, errors.New("desktop: the GPU window has no content view")
	}
	if _, taken := axHosts.Load(view); taken {
		return nil, errors.New("desktop: the content view already has an accessibility bridge")
	}
	ownView := view.Class()
	viewClass, err := axHostClass(ownView, false)
	if err != nil {
		return nil, err
	}
	p, err := newAXProvider(view, window, actions)
	if err != nil {
		return nil, err
	}
	p.ownView = ownView
	axHosts.Store(view, p)
	axRuntime.setClass(view, viewClass)
	subviews := view.Send(selSubviews)
	for i := uint(0); i < objc.Send[uint](subviews, selCount); i++ {
		axAdoptSubview(subviews.Send(selObjectAtIndex, i))
	}
	return p, nil
}

// axFindWindow returns Ebitengine's window: the application's first
// GLFWWindow.
func axFindWindow() objc.ID {
	glfw := objc.GetClass("GLFWWindow")
	if glfw == 0 {
		return 0
	}
	app := objc.ID(objc.GetClass("NSApplication")).Send(selSharedApplication)
	windows := app.Send(selWindows)
	n := objc.Send[uint](windows, selCount)
	for i := uint(0); i < n; i++ {
		w := windows.Send(selObjectAtIndex, i)
		if objc.Send[bool](w, selIsKindOfClass, objc.ID(glfw)) {
			return w
		}
	}
	return 0
}

// Close detaches the bridge: it tells clients the elements are gone,
// releases them and moves the content view and its subviews back to their
// own classes. Call it on the main thread.
func (p *axProvider) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	nodes := p.nodes
	p.nodes, p.top, p.byKey, p.queue = nil, nil, nil, nil
	for _, n := range nodes {
		n.dead = true
		axNodes.Delete(n.id)
	}
	p.mu.Unlock()
	for _, n := range nodes {
		axRuntime.post(n.id, axString("AXUIElementDestroyed"))
		n.id.Send(selRelease)
	}
	if p.view == 0 {
		return
	}
	axHosts.Delete(p.view)
	subviews := p.view.Send(selSubviews)
	for i := uint(0); i < objc.Send[uint](subviews, selCount); i++ {
		axRestore(subviews.Send(selObjectAtIndex, i))
	}
	axRestore(p.view)
	if p.window != 0 {
		axRuntime.post(p.window, axString("AXLayoutChanged"))
	}
}

// axRestore moves an object back from the bridge's subclass to its own
// class. An object something else has since moved to another subclass, as
// key-value observing does, keeps its class.
func axRestore(id objc.ID) {
	sub := id.Class()
	axRuntime.mu.Lock()
	ours := axOurs(sub)
	axRuntime.mu.Unlock()
	if ours {
		axRuntime.setClass(id, sub.SuperClass())
	}
}

func (p *axProvider) enqueue(item accPending) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.queue = append(p.queue, item)
	p.mu.Unlock()
	if p.actions.Wake != nil {
		p.actions.Wake()
	}
}

// Drain runs queued actions on the calling (UI) thread.
func (p *axProvider) Drain() {
	p.mu.Lock()
	items, closed := p.queue, p.closed
	p.queue = nil
	p.mu.Unlock()
	if closed {
		return
	}
	for _, it := range items {
		p.actions.run(it)
	}
}

// Publish installs a new snapshot, then posts notifications for what
// changed. Call it on the main thread.
func (p *axProvider) Publish(snap accSnapshot) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	prev := p.snap
	nodes := make([]*axNode, len(snap.Elements))
	byKey := make(map[accKey]*axNode, len(snap.Elements))
	for i := range snap.Elements {
		e := snap.Elements[i]
		n := p.byKey[e.identity()]
		if n == nil || n.el.Role != e.Role {
			n = &axNode{provider: p}
		}
		n.el, n.idx, n.children = e, i, nil
		nodes[i] = n
		byKey[e.identity()] = n
	}
	var top []int
	for i := range snap.Elements {
		if parent := snap.Elements[i].Parent; parent >= 0 && parent < len(nodes) {
			nodes[parent].children = append(nodes[parent].children, i)
		} else {
			top = append(top, i)
		}
	}
	var gone []*axNode
	for key, n := range p.byKey {
		if byKey[key] != n {
			n.dead = true
			gone = append(gone, n)
		}
	}
	for _, n := range nodes {
		caps := axCapsOf(n.el)
		if n.id != 0 && caps == n.caps {
			continue
		}
		class, err := axElementClass(caps)
		if err != nil {
			class, caps = axRuntime.element, 0 // readable, but nothing settable
		}
		if n.id == 0 {
			n.id = objc.ID(class).Send(selAlloc).Send(selInit)
			axNodes.Store(n.id, n)
		} else {
			// The subclasses add methods only, so the object can move
			// between them and keep its identity for the client.
			axRuntime.setClass(n.id, class)
		}
		n.caps = caps
	}
	p.snap, p.nodes, p.top, p.byKey = snap, nodes, top, byKey
	p.mu.Unlock()

	for _, n := range gone {
		axNodes.Delete(n.id)
		axRuntime.post(n.id, axString("AXUIElementDestroyed"))
		n.id.Send(selRelease)
	}
	for _, note := range axNotes(&prev, &snap) {
		// The content view is not an element itself, and AppKit drops what
		// is posted on it, so changes to the whole tree go to the window.
		target := p.window
		if note.Index >= 0 && note.Index < len(nodes) {
			target = nodes[note.Index].id
		}
		if target == 0 {
			continue
		}
		if note.Text != "" {
			// An announcement belongs to the window, so it is read even when
			// the status line is not under the VoiceOver cursor.
			if p.window != 0 {
				target = p.window
			}
			axRuntime.postInfo(target, axString(note.Name), axDictionary(
				[]objc.ID{axString("AXAnnouncementKey"), axString("AXPriorityKey")},
				[]objc.ID{axString(note.Text), axNumber(50)}, // NSAccessibilityPriorityMedium
			))
			continue
		}
		axRuntime.post(target, axString(note.Name))
	}
}

// ---- Objective-C values ----

func axString(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(selStringWithUTF8, s)
}

func axGoString(id objc.ID) (string, bool) {
	if id == 0 || !objc.Send[bool](id, selIsKindOfClass, objc.ID(objc.GetClass("NSString"))) {
		return "", false
	}
	return objc.Send[string](id, selUTF8String), true
}

func axNumber(v float64) objc.ID {
	return objc.ID(objc.GetClass("NSNumber")).Send(selNumberWithDouble, v)
}

func axBoolNumber(v bool) objc.ID {
	return objc.ID(objc.GetClass("NSNumber")).Send(selNumberWithBool, v)
}

func axArray(ids []objc.ID) objc.ID {
	array := objc.ID(objc.GetClass("NSArray"))
	if len(ids) == 0 {
		return array.Send(selArray)
	}
	return array.Send(selArrayWithObjects, unsafe.Pointer(&ids[0]), uint(len(ids)))
}

func axDictionary(keys, values []objc.ID) objc.ID {
	return objc.ID(objc.GetClass("NSDictionary")).Send(selDictWithObjects,
		unsafe.Pointer(&values[0]), unsafe.Pointer(&keys[0]), uint(len(keys)))
}

func axStringOrNil(s string) objc.ID {
	if s == "" {
		return 0
	}
	return axString(s)
}

// ---- element callbacks ----

// axLookup returns the element behind an object, or false once the object
// left the tree.
func axLookup(self objc.ID) (*axNode, accElement, bool) {
	v, ok := axNodes.Load(self)
	if !ok {
		return nil, accElement{}, false
	}
	n := v.(*axNode)
	n.provider.mu.Lock()
	defer n.provider.mu.Unlock()
	if n.dead {
		return nil, accElement{}, false
	}
	return n, n.el, true
}

// related returns the objects of the elements at the indexes for which
// keep is true. Call it without the provider lock.
func (p *axProvider) related(indexes func(*axProvider) []int, keep func(accElement) bool) []objc.ID {
	p.mu.Lock()
	defer p.mu.Unlock()
	var ids []objc.ID
	for _, i := range indexes(p) {
		if i >= 0 && i < len(p.nodes) && (keep == nil || keep(p.nodes[i].el)) {
			ids = append(ids, p.nodes[i].id)
		}
	}
	return ids
}

func (n *axNode) childIDs(keep func(accElement) bool) []objc.ID {
	return n.provider.related(func(*axProvider) []int { return n.children }, keep)
}

func axRangeBound(self objc.ID, sel objc.SEL) objc.ID {
	_, e, ok := axLookup(self)
	if !ok || !e.Role.hasRange() {
		return 0
	}
	if sel == selAXMinValue {
		return axNumber(e.Min)
	}
	return axNumber(e.Max)
}

func axRegisterElementClass() (objc.Class, map[axCaps]objc.MethodDef, error) {
	str := func(get func(accElement) string) func(objc.ID, objc.SEL) objc.ID {
		return func(self objc.ID, _ objc.SEL) objc.ID {
			_, e, ok := axLookup(self)
			if !ok {
				return 0
			}
			return axStringOrNil(get(e))
		}
	}
	flag := func(get func(accElement) bool) func(objc.ID, objc.SEL) bool {
		return func(self objc.ID, _ objc.SEL) bool {
			_, e, ok := axLookup(self)
			return ok && get(e)
		}
	}
	queue := func(action func(accElement) (accPending, bool)) func(objc.ID, objc.SEL) bool {
		return func(self objc.ID, _ objc.SEL) bool {
			n, e, ok := axLookup(self)
			if !ok {
				return false
			}
			item, ok := action(e)
			if ok {
				n.provider.enqueue(item)
			}
			return ok
		}
	}
	children := func(keep func(accElement) bool) func(objc.ID, objc.SEL) objc.ID {
		return func(self objc.ID, _ objc.SEL) objc.ID {
			n, _, ok := axLookup(self)
			if !ok {
				return axArray(nil)
			}
			return axArray(n.childIDs(keep))
		}
	}
	isRow := func(e accElement) bool { return e.Role == accRowRole }
	methods := []objc.MethodDef{
		{Cmd: selAXRole, Fn: str(func(e accElement) string { return axRole(e.Role) })},
		{Cmd: selAXSubrole, Fn: str(axSubrole)},
		{Cmd: selAXRoleDescription, Fn: func(self objc.ID, _ objc.SEL) objc.ID {
			_, e, ok := axLookup(self)
			if !ok {
				return 0
			}
			return axRuntime.roleDesc(axString(axRole(e.Role)), axStringOrNil(axSubrole(e)))
		}},
		{Cmd: selAXLabel, Fn: str(axLabel)},
		{Cmd: selAXTitle, Fn: str(axTitle)},
		{Cmd: selAXHelp, Fn: str(func(e accElement) string { return e.Help })},
		{Cmd: selAXIdentifier, Fn: str(func(e accElement) string {
			if e.Row == -1 {
				return e.Key
			}
			return fmt.Sprintf("%s/%d", e.Key, e.Row)
		})},
		{Cmd: selAXMinValue, Fn: axRangeBound},
		{Cmd: selAXMaxValue, Fn: axRangeBound},
		{Cmd: selAXValue, Fn: func(self objc.ID, _ objc.SEL) objc.ID {
			_, e, ok := axLookup(self)
			if !ok {
				return 0
			}
			switch kind, s, v := axValue(e); kind {
			case axStringValue:
				return axString(s)
			case axBoolValue:
				return axBoolNumber(v != 0)
			case axNumberValue:
				return axNumber(v)
			}
			return 0
		}},
		{Cmd: selAXIsElement, Fn: func(self objc.ID, _ objc.SEL) bool {
			_, _, ok := axLookup(self)
			return ok
		}},
		{Cmd: selAXEnabled, Fn: flag(func(e accElement) bool { return e.Enabled })},
		{Cmd: selAXFocused, Fn: flag(func(e accElement) bool { return e.Focused })},
		{Cmd: selAXSelected, Fn: flag(func(e accElement) bool {
			if e.Role == accMenuItemRole {
				return e.Focused // the highlighted item
			}
			return e.Selected
		})},
		{Cmd: selAXExpanded, Fn: flag(func(e accElement) bool { return e.Expanded })},
		{Cmd: selAXPress, Fn: queue(axPressAction)},
		{Cmd: selAXIncrement, Fn: queue(axSliderAction(1))},
		{Cmd: selAXDecrement, Fn: queue(axSliderAction(-1))},
		{Cmd: selAXParent, Fn: func(self objc.ID, _ objc.SEL) objc.ID {
			n, e, ok := axLookup(self)
			if !ok {
				return 0
			}
			p := n.provider
			p.mu.Lock()
			defer p.mu.Unlock()
			if e.Parent >= 0 && e.Parent < len(p.nodes) {
				return p.nodes[e.Parent].id
			}
			return p.view
		}},
		{Cmd: selAXChildren, Fn: children(nil)},
		{Cmd: selAXRows, Fn: children(isRow)},
		{Cmd: selAXVisibleRows, Fn: children(func(e accElement) bool { return isRow(e) && !e.Offscreen })},
		{Cmd: selAXSelectedRows, Fn: children(func(e accElement) bool { return isRow(e) && e.Selected })},
		{Cmd: selAXSelectedChildren, Fn: children(func(e accElement) bool { return e.Role.selectionItem() && e.Selected })},
		{Cmd: selAXTabs, Fn: children(func(e accElement) bool { return e.Role == accTabItemRole })},
		{Cmd: selAXIndex, Fn: func(self objc.ID, _ objc.SEL) int {
			_, e, ok := axLookup(self)
			if !ok || e.Row < 0 {
				return 0
			}
			return e.Row
		}},
		{Cmd: selAXWindow, Fn: func(self objc.ID, _ objc.SEL) objc.ID {
			n, _, ok := axLookup(self)
			if !ok {
				return 0
			}
			return n.provider.window
		}},
		{Cmd: selAXTopLevel, Fn: func(self objc.ID, _ objc.SEL) objc.ID {
			n, _, ok := axLookup(self)
			if !ok {
				return 0
			}
			return n.provider.window
		}},
		{Cmd: selAXSelectorAllowed, Fn: func(self objc.ID, _ objc.SEL, sel objc.SEL) bool {
			_, e, ok := axLookup(self)
			if !ok {
				return false
			}
			if allowed, handled := axAllowed(e, axRuntime.selectorName(sel)); handled {
				return allowed
			}
			return true
		}},
	}
	setters := map[axCaps]objc.MethodDef{
		axSetValue: {Cmd: selAXSetValue, Fn: func(self objc.ID, _ objc.SEL, value objc.ID) {
			n, e, ok := axLookup(self)
			if !ok || !axEditable(e) {
				return
			}
			if text, ok := axGoString(value); ok {
				n.provider.enqueue(accPending{verb: "settext", key: e.Key, text: text})
			}
		}},
		axSetFocused: {Cmd: selAXSetFocused, Fn: func(self objc.ID, cmd objc.SEL, focused bool) {
			if focused {
				queue(axFocusAction)(self, cmd)
			}
		}},
		axSetSelected: {Cmd: selAXSetSelected, Fn: func(self objc.ID, cmd objc.SEL, selected bool) {
			if selected {
				queue(axSelectAction)(self, cmd)
			}
		}},
		axSetExpanded: {Cmd: selAXSetExpanded, Fn: func(self objc.ID, _ objc.SEL, expanded bool) {
			n, e, ok := axLookup(self)
			if !ok || e.Role != accMenuButtonRole || !e.Enabled || e.Expanded == expanded {
				return
			}
			verb := "collapse"
			if expanded {
				verb = "expand"
			}
			n.provider.enqueue(accPending{verb: verb, key: e.Key})
		}},
		axSetSelectedRows: {Cmd: selAXSetSelectedRows, Fn: func(self objc.ID, _ objc.SEL, rows objc.ID) {
			n, e, ok := axLookup(self)
			if !ok || e.Role != accListRole || !e.Enabled || rows == 0 || objc.Send[uint](rows, selCount) == 0 {
				return
			}
			if row, _, ok := axLookup(rows.Send(selObjectAtIndex, uint(0))); ok && row.el.Key == e.Key {
				if item, ok := axSelectAction(row.el); ok {
					n.provider.enqueue(item)
				}
			}
		}},
	}
	class, err := objc.RegisterClass("GofastrAccessibilityElement", objc.GetClass("NSAccessibilityElement"), nil, nil, methods)
	if err != nil {
		return 0, nil, fmt.Errorf("desktop: register the accessibility element class: %w", err)
	}
	if !class.AddMethod(selAXFrame, objc.NewIMP(axElementFrame), axEncFrame) {
		return 0, nil, errors.New("desktop: add accessibilityFrame to the accessibility element class")
	}
	return class, setters, nil
}

// axElementClass returns the element subclass that implements the setters
// in caps, registering it the first time.
func axElementClass(caps axCaps) (objc.Class, error) {
	axRuntime.mu.Lock()
	defer axRuntime.mu.Unlock()
	if class, ok := axRuntime.classes[caps]; ok {
		return class, nil
	}
	var methods []objc.MethodDef
	for bit := axCaps(1); bit&axAllCaps != 0; bit <<= 1 {
		if caps&bit != 0 {
			methods = append(methods, axRuntime.setters[bit])
		}
	}
	name := fmt.Sprintf("GofastrAccessibilityElement%02x", uint8(caps))
	class, err := objc.RegisterClass(name, axRuntime.element, nil, nil, methods)
	if err != nil {
		return 0, fmt.Errorf("desktop: register %s: %w", name, err)
	}
	axRuntime.classes[caps] = class
	return class, nil
}

// axElementFrame is the element's frame in screen coordinates.
func axElementFrame(self objc.ID, _ objc.SEL) cgRect {
	n, e, ok := axLookup(self)
	if !ok {
		return cgRect{}
	}
	p := n.provider
	p.mu.Lock()
	size := p.snap.Size
	p.mu.Unlock()
	return p.screenRect(e.Box, size)
}

// screenRect converts a box in the scene to screen coordinates. Call it on
// the main thread, without the provider lock.
func (p *axProvider) screenRect(box image.Rectangle, size image.Point) cgRect {
	if p.view == 0 || p.window == 0 {
		return cgRect{}
	}
	bounds := objc.Send[cgRect](p.view, selBounds)
	r := axViewRect(box, size, bounds, objc.Send[bool](p.view, selIsFlipped))
	r = objc.Send[cgRect](p.view, selConvertRectToView, r, objc.ID(0))
	return objc.Send[cgRect](p.window, selConvertRectToScreen, r)
}

// ---- content view callbacks ----

// axSuper is the runtime's objc_super for objc_msgSendSuper2: the method
// lookup starts at Class's superclass.
type axSuper struct {
	_        structs.HostLayout
	receiver objc.ID
	class    objc.Class
}

func axHost(self objc.ID) *axProvider {
	if v, ok := axHosts.Load(self); ok {
		return v.(*axProvider)
	}
	return nil
}

// focusedID returns the focused element's object, or 0.
func (p *axProvider) focusedID() objc.ID {
	p.mu.Lock()
	defer p.mu.Unlock()
	if f := p.snap.Focus; f >= 0 && f < len(p.nodes) {
		return p.nodes[f].id
	}
	return 0
}

// axHostKey names a subclass the bridge makes of a view class.
type axHostKey struct {
	own     objc.Class
	subview bool
}

// axOurs reports whether class is one of the bridge's view subclasses.
// Call it with axRuntime.mu.
func axOurs(class objc.Class) bool {
	own := class.SuperClass()
	return axRuntime.hosts[axHostKey{own, false}] == class || axRuntime.hosts[axHostKey{own, true}] == class
}

// axAdoptSubview moves a subview of the content view to a subclass that
// answers accessibilityFocusedUIElement. AppKit asks the window's first
// responder for the focused element, and while a text field has the focus
// the first responder is Ebitengine's text input view, a subview.
func axAdoptSubview(subview objc.ID) {
	if subview == 0 {
		return
	}
	own := subview.Class()
	axRuntime.mu.Lock()
	adopted := axOurs(own)
	axRuntime.mu.Unlock()
	if adopted {
		return
	}
	if sub, err := axHostClass(own, true); err == nil {
		axRuntime.setClass(subview, sub)
	}
}

// axHostClass returns the runtime subclass of the content view's class, or
// of a subview's class, that answers for its accessibility, registering it
// the first time. The content view answers for the elements' tree, hit
// testing and the focused element; a subview only for the focused element.
func axHostClass(own objc.Class, subview bool) (objc.Class, error) {
	axRuntime.mu.Lock()
	defer axRuntime.mu.Unlock()
	key := axHostKey{own, subview}
	if sub, ok := axRuntime.hosts[key]; ok {
		return sub, nil
	}
	var sub objc.Class // set below, before any instance has the class
	provider := func(self objc.ID) *axProvider {
		if subview {
			self = self.Send(selSuperview)
		}
		return axHost(self)
	}
	focused := func(self objc.ID, cmd objc.SEL) objc.ID {
		if p := provider(self); p != nil {
			if id := p.focusedID(); id != 0 {
				return id
			}
		}
		return axRuntime.sendSuper(&axSuper{receiver: self, class: sub}, cmd)
	}
	methods := []objc.MethodDef{{Cmd: selAXFocusedUIElement, Fn: focused}}
	if !subview {
		methods = append(methods,
			objc.MethodDef{Cmd: selAXChildren, Fn: func(self objc.ID, _ objc.SEL) objc.ID {
				p := provider(self)
				if p == nil {
					return axArray(nil)
				}
				return axArray(p.related(func(p *axProvider) []int { return p.top }, nil))
			}},
			objc.MethodDef{Cmd: selDidAddSubview, Fn: func(self objc.ID, cmd objc.SEL, added objc.ID) {
				axRuntime.sendSuper1(&axSuper{receiver: self, class: sub}, cmd, added)
				if provider(self) != nil {
					axAdoptSubview(added)
				}
			}},
		)
	}
	name := "GofastrAccessible" + axRuntime.className(own)
	if subview {
		name = "GofastrFocusAnswering" + axRuntime.className(own)
	}
	sub, err := objc.RegisterClass(name, own, nil, nil, methods)
	if err != nil {
		return 0, fmt.Errorf("desktop: register %s: %w", name, err)
	}
	if !subview {
		hitTest := func(self objc.ID, _ objc.SEL, point cgPoint) objc.ID {
			p := provider(self)
			if p == nil || p.window == 0 {
				return self
			}
			local := objc.Send[cgPoint](p.window, selConvertPointScreen, point)
			local = objc.Send[cgPoint](self, selConvertPointFrom, local, objc.ID(0))
			bounds := objc.Send[cgRect](self, selBounds)
			flipped := objc.Send[bool](self, selIsFlipped)
			p.mu.Lock()
			defer p.mu.Unlock()
			if i := axHit(&p.snap, axScenePoint(local, p.snap.Size, bounds, flipped)); i >= 0 && i < len(p.nodes) {
				return p.nodes[i].id
			}
			return self
		}
		if !sub.AddMethod(selAXHitTest, objc.NewIMP(hitTest), axEncHitTest) {
			return 0, fmt.Errorf("desktop: add accessibilityHitTest: to %s", name)
		}
	}
	axRuntime.hosts[key] = sub
	return sub, nil
}

// ---- gpuWindow integration ----

// windowAccessibility is the per-window state for accessibilityUpdate.
type windowAccessibility struct {
	mu       sync.Mutex
	provider *axProvider
	attempts int
	// structure and state are the hashes of the last published snapshot.
	structure, state uint64
	published        bool
}

var axWindows sync.Map // *gpuWindow -> *windowAccessibility

// accessibilityUpdate attaches the bridge on the first frames that find
// the window, runs queued actions on the UI thread, and publishes the
// scene's snapshot when it changed. Call it from Update, after layout.
func (w *gpuWindow) accessibilityUpdate() {
	v, _ := axWindows.LoadOrStore(w, &windowAccessibility{})
	acc := v.(*windowAccessibility)
	acc.mu.Lock()
	defer acc.mu.Unlock()
	if acc.provider == nil && acc.attempts < 600 {
		acc.attempts++
		ebiten.RunOnMainThread(func() {
			acc.provider, _ = axAttach(w.accDefaultActions())
		})
	}
	provider := acc.provider
	if provider == nil {
		return
	}
	provider.Drain()
	snap := w.scene.accSnapshotWithMenu(w.openMenu)
	snap.Title = w.current.Title
	if acc.published && snap.Structure == acc.structure && snap.State == acc.state {
		return
	}
	acc.structure, acc.state, acc.published = snap.Structure, snap.State, true
	ebiten.RunOnMainThread(func() { provider.Publish(snap) })
}

// accessibilityClose detaches the bridge. Call it on the termination path,
// before the window is destroyed.
func (w *gpuWindow) accessibilityClose() {
	v, ok := axWindows.LoadAndDelete(w)
	if !ok {
		return
	}
	acc := v.(*windowAccessibility)
	acc.mu.Lock()
	provider := acc.provider
	acc.provider = nil
	acc.mu.Unlock()
	if provider != nil {
		ebiten.RunOnMainThread(provider.Close)
	}
}
