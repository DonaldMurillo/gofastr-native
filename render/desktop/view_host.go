package desktop

import (
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// viewContent is what a view host node shows: a screen's view tree and
// how its nodes reach the app. It is the node's value; the window keeps a
// viewHost for it in the node's control state, by the node's key.
type viewContent struct {
	root  *nativeui.View
	theme *nativeui.ScreenTheme
	// slots maps a slot's component ID to the index of the node mounted
	// for it in the host node's children. A slot without one draws only
	// its own style.
	slots map[string]int
	// dispatch runs a node's action with its values; navigate opens a
	// button's destination. Either may be nil, which disables the nodes
	// that need it.
	dispatch func(action string, values map[string]string)
	navigate func(destination string)
	// label names the view for assistive technology.
	label string
}

// ViewHost is how screens shows a composable view: a keyed node that lays
// the tree out, draws it and takes its input. Slot nodes, in content's
// slot order, are placed where the tree's slots are.
func viewHostNode(key string, content viewContent, slotNodes ...Node) Node {
	return Node{kind: viewNode, key: key, value: content, children: slotNodes, accessName: content.label}
}

// viewNodeState is what the window keeps for one node of a view tree
// across layouts and patches, by the node's key.
type viewNodeState struct {
	scrollX, scrollY float64
	motion           *viewMotionState
	// animStart is when the node's animation started; animSpec is the
	// animation it started, so a changed animation starts again and a
	// patch that keeps it does not replay it.
	animStart time.Time
	animSpec  nativeui.ViewAnimation
	hasAnim   bool
	// edit is a text input's text as the person edits it.
	edit *viewEdit
	// slide is a slider's value while it is dragged (sliding) or sent and
	// not yet back from the app (slidePending); pick is a picker's choice
	// in the same wait.
	slide                 float64
	sliding, slidePending bool
	pick                  string
	pickPending           bool
	// wasOpen is whether an overlay was open in the last tree; opener is
	// the key that had the focus when it opened.
	wasOpen bool
	opener  string
	// seq is the node's animation sequence run.
	seq *viewSeqState
}

// viewMotionState is a ViewMotion driver's translation and its settling.
type viewMotionState struct {
	tx, ty   float64
	pressed  bool
	settling bool
	// The settle runs from from to to over duration, starting at start,
	// and reports snap when it ends.
	fromX, fromY, toX, toY float64
	start                  time.Time
	duration               time.Duration
	damping                float64
	snap                   string
	commit                 bool
}

// viewHost is the window's state for one view host node.
type viewHost struct {
	content viewContent
	now     func() time.Time
	text    viewTextMeasurer

	// laid out: the tree, its items in tree order, by key, and the size
	// and inputs of the layout.
	root        *viewItem
	order       []*viewItem
	items       map[string]*viewItem
	size        viewSize
	safeAreaTop float64
	laidRoot    *nativeui.View
	laidSafeTop float64
	slotSizes   map[string]float64
	visuals     []viewVisual
	animating   bool

	states map[string]*viewNodeState
	// store keeps the local state of a tree that declares any; the tree
	// laid out is the one it resolves from laidRoot. Nil otherwise.
	store *nativeui.LocalStore
	// reduceMotion reports the system's Reduce Motion setting when a
	// sequence starts.
	reduceMotion func() bool

	focus string // key of the focused target, or ""
	// menu is the key of the menu picker whose list is open, with the
	// option the keyboard highlights.
	menu      string
	menuIndex int
	// claimFocus asks the window to give the host its focus, because an
	// overlay opened or closed and moved the view's focus.
	claimFocus bool
	press      *viewPress
	flashes    []viewFlash
	// moved reports a scroll or a gesture that moves mounted slots, so
	// the scene places them again.
	moved bool
}

func newViewHost(now func() time.Time, text viewTextMeasurer) *viewHost {
	if now == nil {
		now = time.Now
	}
	if text == nil {
		text = approxViewText{}
	}
	return &viewHost{now: now, text: text, states: map[string]*viewNodeState{}, reduceMotion: platformReduceMotion}
}

func (h *viewHost) nodeState(key string) *viewNodeState {
	state := h.states[key]
	if state == nil {
		state = &viewNodeState{}
		h.states[key] = state
	}
	return state
}

func (h *viewHost) motionState(it *viewItem) *viewMotionState {
	state := h.nodeState(it.key)
	if state.motion == nil {
		state.motion = &viewMotionState{}
		if m := it.view.Gestures.Motion; m.InitialSnapID != "" {
			for _, snap := range m.SnapPoints {
				if snap.ID == m.InitialSnapID {
					state.motion.tx, state.motion.ty = snap.X, snap.Y
				}
			}
		}
	}
	return state.motion
}

func (h *viewHost) setSafeAreaTop(top float64) {
	if top < 0 {
		top = 0
	}
	h.safeAreaTop = top
}

func (h *viewHost) paddingOf(v *nativeui.View) (top, leading, bottom, trailing float64) {
	top, leading, bottom, trailing = viewPaddingOf(v)
	if v.Style != nil && v.Style.SafeArea && h.safeAreaTop > 0 {
		top += h.safeAreaTop
	}
	return top, leading, bottom, trailing
}

// update takes the node's content and size and lays the tree out again
// when the tree, the size or a mounted slot's height changed. Keyed state
// follows nodes that keep their keys and kinds.
func (h *viewHost) update(content viewContent, size viewSize, slotSizes map[string]float64) {
	h.content = content
	if content.root == nil {
		h.root, h.order, h.items, h.laidRoot = nil, nil, nil, nil
		h.press, h.focus, h.menu = nil, "", ""
		h.flashes, h.visuals, h.animating = nil, nil, false
		h.store = nil
		clear(h.states)
		return
	}
	if content.root == h.laidRoot && size == h.size && h.safeAreaTop == h.laidSafeTop && maps.Equal(slotSizes, h.slotSizes) {
		return
	}
	if content.root != h.laidRoot {
		switch {
		case viewDeclaresLocal(content.root):
			if h.store == nil {
				h.store = nativeui.NewLocalStore()
			}
			h.store.Sync(content.root)
		default:
			h.store = nil
		}
	}
	h.laidRoot, h.size, h.laidSafeTop, h.slotSizes = content.root, size, h.safeAreaTop, maps.Clone(slotSizes)
	h.relayout()
}

// relayout lays out the tree the store resolves from laidRoot, or laidRoot
// itself, again, after a new tree or a local-state change.
func (h *viewHost) relayout() {
	tree, keyOf := h.laidRoot, (func(*nativeui.View) (string, bool))(nil)
	if h.store != nil {
		tree, keyOf = h.store.Resolve(h.laidRoot), h.store.Key
	}
	size := h.size
	h.root, h.order = buildViewItems(tree, keyOf)
	l := newViewLayouter(h.text, h.slotSizes)
	l.safeAreaTop = h.safeAreaTop
	l.layout(h.root, size.W, size.H)
	previous := h.items
	h.items = make(map[string]*viewItem, len(h.order))
	now := h.now()
	for _, it := range h.order {
		h.items[it.key] = it
		if old := previous[it.key]; old != nil && old.view.Kind != it.view.Kind {
			delete(h.states, it.key)
		}
		state := h.states[it.key]
		if a := it.view.Animation; a != nil && len(a.Sequence) == 0 {
			state = h.nodeState(it.key)
			if !state.hasAnim || !reflect.DeepEqual(state.animSpec, *a) {
				state.animStart, state.animSpec, state.hasAnim = now, *a, true
			}
		} else if state != nil {
			state.hasAnim = false
		}
	}
	for key, state := range h.states {
		it := h.items[key]
		if it == nil {
			delete(h.states, key)
			continue
		}
		if state.motion != nil && (it.view.Gestures == nil || it.view.Gestures.Motion == nil) {
			state.motion = nil
		}
		limitX, limitY := it.scrollLimit()
		state.scrollX, state.scrollY = max(0, min(state.scrollX, limitX)), max(0, min(state.scrollY, limitY))
	}
	retained := func(key string) *viewItem {
		old, current := previous[key], h.items[key]
		if old == nil || current == nil || old.view.Kind != current.view.Kind {
			return nil
		}
		return current
	}
	h.flashes = slices.DeleteFunc(h.flashes, func(flash viewFlash) bool { return retained(flash.key) == nil })
	before := h.focus
	if h.focus != "" && !h.targetable(retained(h.focus)) {
		h.focus = ""
	}
	if p := h.press; p != nil {
		// Revalidate each retained target against the gesture it still needs.
		if it := retained(p.tap); it == nil || !viewTappable(it.view) {
			p.tap = ""
		}
		if it := retained(p.hold); it == nil || it.view.Disabled || it.view.Gestures == nil || it.view.Gestures.OnHold == nil {
			p.hold = ""
		}
		if it := retained(p.motion); it == nil || it.view.Disabled || it.view.Gestures == nil || it.view.Gestures.Motion == nil {
			if it != nil {
				if st := h.states[it.key]; st != nil && st.motion != nil {
					st.motion.pressed = false
				}
			}
			p.motion, p.panning = "", false
		}
		source := retained(p.drag)
		if source == nil || source.view.Disabled || source.view.Gestures == nil || source.view.Gestures.Draggable == nil {
			p.drag, p.dragging, p.hover = "", false, ""
			p.count, p.swirlAngle, p.swirlHasLast, p.swirlHasPrev = 1, 0, false, false
		} else {
			drag := source.view.Gestures.Draggable
			p.remove = p.remove && drag.MultiTouchRemove
			target := retained(p.hover)
			if target == nil || target == source || target.view.Disabled ||
				target.view.Gestures == nil || target.view.Gestures.DropTarget == nil ||
				(drag.ExcludeTargetID != "" && target.view.ID == drag.ExcludeTargetID) {
				p.hover, p.count, p.swirlAngle = "", 1, 0
				p.swirlHasLast, p.swirlHasPrev = false, false
			}
		}
		if it := retained(p.slider); it == nil || it.view.Disabled {
			p.slider = ""
		}
		if it := retained(p.control); it == nil || !h.targetable(it) {
			p.control = ""
		}
		if it := retained(p.menuPick); it == nil || !h.targetable(it) {
			p.menuPick = ""
		}
		if it := retained(p.scrim); it == nil || !it.view.Open {
			p.scrim = ""
		}
	}
	h.syncControls(before)
	h.syncSequences(now)
}

// viewSlotFrame is a visible mounted slot's box, clip and inherited
// opacity, in host pixels.
type viewSlotFrame struct {
	box   viewRect
	clip  viewRect
	alpha float64
}

// slotFrames are the boxes of the tree's visible mounted slots, in host
// pixels, with each slot's visible clip and inherited opacity. Fully
// hidden or clipped-away slots are omitted.
func (h *viewHost) slotFrames(now time.Time) map[string]viewSlotFrame {
	if len(h.content.slots) == 0 || len(h.order) == 0 {
		return nil
	}
	visuals := h.visualsAt(now)
	out := map[string]viewSlotFrame{}
	for _, it := range h.order {
		if it.view.Kind != nativeui.ViewSlot {
			continue
		}
		if _, mounted := h.content.slots[it.view.ComponentID]; !mounted {
			continue
		}
		v := visuals[it.index]
		if v.alpha <= 0.003 || v.clip.empty() {
			continue
		}
		box := v.m.bounds(it.frame.W, it.frame.H)
		top, leading, bottom, trailing := h.paddingOf(it.view)
		box = viewRect{box.X + leading, box.Y + top, max(0, box.W-leading-trailing), max(0, box.H-top-bottom)}
		out[it.view.ComponentID] = viewSlotFrame{box: box, clip: v.clip, alpha: v.alpha}
	}
	return out
}

// hasSlots reports whether the tree mounts a component node.
func (h *viewHost) hasSlots() bool { return len(h.content.slots) > 0 }
