package desktop

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Input for composable views: taps with guard insets and press washes,
// press-and-hold with repeats, drag and drop between nodes, ViewMotion
// pan and press drivers with rubber-banding and spring snapping, wheel
// scrolling and keyboard focus. Points are in the host's logical pixels.
// Each method runs on the window's thread and reports whether it ran an
// action or opened a destination, so the window builds the view again.

const (
	// viewTapSlop is how far a press can move and still tap.
	viewTapSlop = 8
	// viewDragStart is how far a press moves before a drag or pan starts.
	viewDragStart = 4
	// viewHoldDelay and viewHoldCancel default a hold's delay and the
	// movement that cancels it, as the WebView renderer does.
	viewHoldDelay  = 380 * time.Millisecond
	viewHoldCancel = 20
	// viewFlashTime is how long a FlashHex wash takes to fade out.
	viewFlashTime = 220 * time.Millisecond
	// viewWheelPixels is how far one wheel step scrolls a view.
	viewWheelPixels = 48
)

// viewPress is one press of the pointer in a view, from down to up.
type viewPress struct {
	start, last viewPoint
	pointer     viewPoint
	lastTime    time.Time

	// tap is the key of the node a release activates, or "".
	tap string
	// hold is the key of the node whose hold is pending or repeating.
	hold       string
	holdAt     time.Time
	holdRepeat time.Duration
	holdCancel float64
	holdFired  bool

	// motion is the key of a ViewMotion driver under the press.
	motion           string
	panning          bool
	startTX, startTY float64
	vx, vy           float64

	// drag is the key of the draggable node under the press.
	drag     string
	dragging bool
	hover    string // the drop target under the pointer
	remove   bool
	count    int
	// swirl tracks circling over a target, which multiplies the count.
	swirlLast, swirlPrev viewPoint
	swirlHasLast         bool
	swirlHasPrev         bool
	swirlAngle           float64

	// slider is the key of the slider being dragged; control is the key of
	// a picker a release chooses on, with segment the segment pressed;
	// menuPick is the key of a menu picker whose open list was pressed,
	// with segment the option; scrim is the key of the overlay whose
	// backdrop was pressed.
	slider, control, menuPick, scrim string
	segment                          int
}

// viewFlash is a FlashHex wash fading out over a node.
type viewFlash struct {
	key   string
	color viewColor
	start time.Time
}

// viewInteractive reports whether a node takes the pointer. Other nodes
// let presses through to what is under them, as UIKit's labels and
// container views do.
func viewInteractive(v *nativeui.View) bool {
	if v.Disabled {
		return false
	}
	if viewIsControl(v) {
		return true
	}
	if v.Kind == nativeui.ViewOverlay {
		// An open overlay is modal: it takes every press over the host.
		return v.Open
	}
	if viewTappable(v) {
		return true
	}
	g := v.Gestures
	return g != nil && (g.OnHold != nil || g.Draggable != nil || g.Motion != nil || g.DropTarget != nil)
}

// viewTappable reports whether activating a node runs something.
func viewTappable(v *nativeui.View) bool {
	if v.Disabled {
		return false
	}
	switch v.Kind {
	case nativeui.ViewButton:
		if v.Action != "" || v.Destination != "" || v.LocalMutation != nil {
			return true
		}
	case nativeui.ViewSwitch:
		if v.Action != "" || v.LocalMutation != nil {
			return true
		}
	}
	return v.Gestures != nil && v.Gestures.OnTap != nil
}

// targetable reports whether keyboard focus can rest on a node.
func (h *viewHost) targetable(it *viewItem) bool {
	if it == nil || it.view.Disabled || h.concealed(it) {
		return false
	}
	if viewIsControl(it.view) {
		return true
	}
	return viewTappable(it.view) || it.view.Gestures != nil && it.view.Gestures.OnHold != nil
}

// viewInGuard reports whether local, in a node of size, lies in the guard
// margin of its tap.
func viewInGuard(tap *nativeui.ViewAction, local viewPoint, size viewSize) bool {
	top, leading, bottom, trailing := tap.GuardInset, tap.GuardInset, tap.GuardInset, tap.GuardInset
	if gi := tap.GuardInsets; gi != nil {
		top, leading, bottom, trailing = gi.Top, gi.Leading, gi.Bottom, gi.Trailing
	}
	return leading > 0 && local.X < leading || trailing > 0 && local.X > size.W-trailing ||
		top > 0 && local.Y < top || bottom > 0 && local.Y > size.H-bottom
}

// viewRubberBand resists movement past min and max when rubber is set,
// and stops it there otherwise.
func viewRubberBand(value, lo, hi float64, rubber bool) float64 {
	switch {
	case value < lo:
		if !rubber {
			return lo
		}
		return lo - (1-1/(1+(lo-value)/120))*72
	case value > hi:
		if !rubber {
			return hi
		}
		return hi + (1-1/(1+(value-hi)/120))*72
	}
	return value
}

func (h *viewHost) dispatch(action string, values map[string]string) bool {
	if action == "" || h.content.dispatch == nil {
		return false
	}
	h.content.dispatch(action, maps.Clone(values))
	return true
}

// pointerDown starts a press at p and reports whether the view took it.
// alt holds the modifier that turns a MultiTouchRemove drag into removal.
func (h *viewHost) pointerDown(p viewPoint, alt bool) bool {
	if len(h.order) == 0 {
		return false
	}
	now := h.now()
	visuals := h.visualsAt(now)
	if h.menu != "" {
		return h.menuPress(visuals, p)
	}
	hit := h.itemAt(visuals, p, func(it *viewItem) bool { return viewInteractive(it.view) })
	if hit == nil {
		return false
	}
	if h.controlDown(hit, visuals, p, now) {
		return true
	}
	press := &viewPress{start: p, last: p, pointer: p, lastTime: now, count: 1}
	for it := hit; it != nil; it = it.parent {
		v := it.view
		if v.Disabled {
			continue
		}
		g := v.Gestures
		if press.drag == "" && g != nil && g.Draggable != nil {
			press.drag = it.key
			press.remove = alt && g.Draggable.MultiTouchRemove
		}
		if press.motion == "" && g != nil && g.Motion != nil {
			press.motion = it.key
		}
		if press.hold == "" && g != nil && g.OnHold != nil {
			press.hold = it.key
		}
		if press.tap == "" && viewTappable(v) {
			press.tap = it.key
		}
	}
	guarded := func(key string) bool {
		it := h.items[key]
		if it == nil || it.view.Gestures == nil || it.view.Gestures.OnTap == nil {
			return false
		}
		return viewInGuard(it.view.Gestures.OnTap, h.localPoint(visuals, it, p), viewSize{it.frame.W, it.frame.H})
	}
	if press.tap != "" && guarded(press.tap) {
		press.tap = ""
	}
	if press.hold != "" && guarded(press.hold) {
		press.hold = ""
	}
	if press.tap != "" {
		if g := h.items[press.tap].view.Gestures; g != nil && g.OnTap != nil && g.OnTap.FlashHex != "" {
			if c, ok := parseViewColor(g.OnTap.FlashHex); ok {
				h.flashes = append(h.flashes, viewFlash{key: press.tap, color: c, start: now})
			}
		}
		h.focus = press.tap
	}
	if press.drag != "" {
		press.hold, press.motion = "", ""
	}
	if press.hold != "" {
		hold := h.items[press.hold].view.Gestures.OnHold
		delay := viewHoldDelay
		if hold.DelayMs > 0 {
			delay = time.Duration(max(50, hold.DelayMs)) * time.Millisecond
		}
		press.holdAt = now.Add(delay)
		press.holdRepeat = time.Duration(hold.RepeatMs) * time.Millisecond
		press.holdCancel = viewHoldCancel
		if hold.DragCancelPt > 0 {
			press.holdCancel = hold.DragCancelPt
		}
	}
	if press.motion != "" {
		ms := h.motionState(h.items[press.motion])
		if ms.settling {
			ms.settling = false
		}
		ms.pressed = true
		press.startTX, press.startTY = ms.tx, ms.ty
		h.moved = true
	}
	h.press = press
	return true
}

// pointerMove follows the press to p.
func (h *viewHost) pointerMove(p viewPoint) {
	press := h.press
	if press == nil {
		return
	}
	if h.controlMove(press, p) {
		return
	}
	now := h.now()
	dx, dy := p.X-press.start.X, p.Y-press.start.Y
	distance := math.Hypot(dx, dy)
	press.pointer = p
	if press.hold != "" && distance > press.holdCancel {
		press.hold = ""
	}
	if press.tap != "" && distance > viewTapSlop {
		press.tap = ""
	}
	if press.drag != "" {
		if !press.dragging && distance >= viewDragStart {
			press.dragging, press.tap, press.hold = true, "", ""
		}
		if press.dragging {
			h.dragOver(press, p)
		}
		press.last, press.lastTime = p, now
		return
	}
	if it := h.items[press.motion]; it != nil && !it.view.Disabled && it.view.Gestures != nil && it.view.Gestures.Motion != nil {
		m := it.view.Gestures.Motion
		if m.Axis != "press" {
			allowX, allowY := m.Axis == "x" || m.Axis == "both", m.Axis == "y" || m.Axis == "both"
			primary := math.Abs(dy)
			switch {
			case allowX && allowY:
				primary = distance
			case allowX:
				primary = math.Abs(dx)
			}
			if !press.panning && primary >= viewDragStart {
				press.panning, press.hold, press.tap = true, "", ""
			}
			if press.panning {
				seconds := max(0.004, now.Sub(press.lastTime).Seconds())
				press.vx, press.vy = (p.X-press.last.X)/seconds, (p.Y-press.last.Y)/seconds
				ms := h.motionState(it)
				if allowX {
					ms.tx = viewRubberBand(press.startTX+dx, m.MinX, m.MaxX, m.RubberBand)
				}
				if allowY {
					ms.ty = viewRubberBand(press.startTY+dy, m.MinY, m.MaxY, m.RubberBand)
				}
				h.moved = true
			}
		}
	}
	press.last, press.lastTime = p, now
}

// dragOver finds the drop target under p and counts circling over it.
func (h *viewHost) dragOver(press *viewPress, p viewPoint) {
	source := h.items[press.drag]
	if source == nil || source.view.Disabled || source.view.Gestures == nil || source.view.Gestures.Draggable == nil {
		press.drag, press.dragging, press.hover = "", false, ""
		return
	}
	drag := source.view.Gestures.Draggable
	visuals := h.visualsAt(h.now())
	target := h.itemAt(visuals, p, func(it *viewItem) bool {
		g := it.view.Gestures
		return g != nil && g.DropTarget != nil && !it.view.Disabled && it != source &&
			(drag.ExcludeTargetID == "" || it.view.ID != drag.ExcludeTargetID)
	})
	hover := ""
	if target != nil {
		hover = target.key
	}
	if hover != press.hover {
		press.hover, press.count, press.swirlAngle = hover, 1, 0
		press.swirlHasLast, press.swirlHasPrev = false, false
	}
	if !drag.SwirlMultiply || hover == "" {
		return
	}
	limit := drag.SwirlMax
	if limit <= 0 {
		limit = 20
	}
	if !press.swirlHasLast {
		press.swirlLast, press.swirlHasLast = p, true
		return
	}
	vx, vy := p.X-press.swirlLast.X, p.Y-press.swirlLast.Y
	if math.Hypot(vx, vy) < 7 {
		return
	}
	press.swirlLast = p
	if press.swirlHasPrev {
		turn := math.Atan2(press.swirlPrev.X*vy-press.swirlPrev.Y*vx, press.swirlPrev.X*vx+press.swirlPrev.Y*vy)
		switch {
		case math.Abs(turn) >= 1.8:
			press.swirlAngle *= 0.5
		case math.Abs(turn) < 0.05:
			press.swirlAngle *= 0.82
		default:
			press.swirlAngle += turn
		}
		if math.Abs(press.swirlAngle) >= 5.4 {
			press.swirlAngle = 0
			if press.count < limit {
				press.count++
			}
		}
	}
	press.swirlPrev, press.swirlHasPrev = viewPoint{vx, vy}, true
}

// pointerUp ends the press at p. commit is false when the press was
// cancelled, which settles a pan without snapping and drops nothing.
func (h *viewHost) pointerUp(p viewPoint, commit bool) bool {
	press := h.press
	h.press = nil
	if press == nil {
		return false
	}
	if handled, acted := h.controlUp(press, p, commit); handled {
		return acted
	}
	now := h.now()
	acted := false
	if it := h.items[press.motion]; it != nil && it.view.Gestures != nil && it.view.Gestures.Motion != nil {
		ms := h.motionState(it)
		ms.pressed = false
		h.moved = true
		if press.panning && !it.view.Disabled {
			acted = h.settle(it, ms, press, commit, now)
		}
	}
	if press.drag != "" && press.dragging {
		if commit && press.hover != "" {
			acted = h.drop(press) || acted
		}
		return acted
	}
	if press.tap != "" && commit && !press.holdFired {
		if it := h.items[press.tap]; it != nil {
			local := h.localPoint(h.visualsAt(now), it, p)
			if local.X >= 0 && local.Y >= 0 && local.X <= it.frame.W && local.Y <= it.frame.H {
				acted = h.activate(it) || acted
			}
		}
	}
	return acted
}

// drop runs the hovered target's action for the dragged node.
func (h *viewHost) drop(press *viewPress) bool {
	target, source := h.items[press.hover], h.items[press.drag]
	if target == nil || source == nil ||
		target.view.Disabled || target.view.Gestures == nil || target.view.Gestures.DropTarget == nil ||
		source.view.Disabled || source.view.Gestures == nil || source.view.Gestures.Draggable == nil {
		return false
	}
	zone := target.view.Gestures.DropTarget
	count := max(1, press.count)
	if press.remove {
		count = -count
	}
	values := maps.Clone(zone.Values)
	if values == nil {
		values = map[string]string{}
	}
	values["dragPayload"] = source.view.Gestures.Draggable.Payload
	values["dropTarget"] = target.view.ID
	values["count"] = strconv.Itoa(count)
	values["remove"] = strconv.FormatBool(press.remove)
	return h.dispatch(zone.Action, values)
}

// settle starts a pan's spring to its nearest snap point, projected along
// its release velocity, or back inside its bounds.
func (h *viewHost) settle(it *viewItem, ms *viewMotionState, press *viewPress, commit bool, now time.Time) bool {
	m := it.view.Gestures.Motion
	toX, toY := max(m.MinX, min(m.MaxX, ms.tx)), max(m.MinY, min(m.MaxY, ms.ty))
	snap := ""
	if len(m.SnapPoints) > 0 {
		projX, projY := ms.tx, ms.ty
		if commit && (m.Axis == "x" || m.Axis == "both") {
			projX += press.vx * 0.14
		}
		if commit && (m.Axis == "y" || m.Axis == "both") {
			projY += press.vy * 0.14
		}
		best, bestDistance := m.SnapPoints[0], math.Inf(1)
		for _, point := range m.SnapPoints {
			if d := math.Hypot(projX-point.X, projY-point.Y); d < bestDistance {
				best, bestDistance = point, d
			}
		}
		snap, toX, toY = best.ID, best.X, best.Y
	}
	ms.fromX, ms.fromY, ms.toX, ms.toY = ms.tx, ms.ty, toX, toY
	ms.snap, ms.commit, ms.start = snap, commit, now
	ms.duration = 280 * time.Millisecond
	if m.SpringDurationMs > 0 {
		ms.duration = time.Duration(m.SpringDurationMs) * time.Millisecond
	}
	ms.damping = 0.78
	if m.SpringDamping > 0 {
		ms.damping = m.SpringDamping
	}
	if math.Abs(toX-ms.tx) < 0.25 && math.Abs(toY-ms.ty) < 0.25 {
		ms.tx, ms.ty = toX, toY
		return h.snapped(it, ms)
	}
	ms.settling = true
	return false
}

// snapped reports a finished settle to the driver's OnSnap.
func (h *viewHost) snapped(it *viewItem, ms *viewMotionState) bool {
	m := it.view.Gestures.Motion
	if !ms.commit || ms.snap == "" || m.OnSnap == nil || it.view.Disabled ||
		!slices.ContainsFunc(m.SnapPoints, func(point nativeui.MotionSnap) bool { return point.ID == ms.snap }) {
		return false
	}
	values := maps.Clone(m.OnSnap.Values)
	if values == nil {
		values = map[string]string{}
	}
	values["snapId"] = ms.snap
	values["x"] = strconv.Itoa(int(math.Round(ms.toX)))
	values["y"] = strconv.Itoa(int(math.Round(ms.toY)))
	return h.dispatch(m.OnSnap.Action, values)
}

// activate runs a node as a release over it, Enter or Space would: a
// button's destination or action, a switch's change with the new state in
// "checked", or the node's tap, or its hold once from the keyboard.
func (h *viewHost) activate(it *viewItem) bool {
	v := it.view
	if v.Disabled {
		return false
	}
	switch v.Kind {
	case nativeui.ViewTextInput, nativeui.ViewSlider:
		return false
	case nativeui.ViewPicker:
		if v.PickerStyle == "menu" {
			h.openMenu(it)
			return false
		}
		if n := len(v.Options); n > 0 {
			return h.pick(it, (viewPickerIndex(v, h.pickerSelected(it))+1)%n)
		}
		return false
	}
	switch {
	case v.Kind == nativeui.ViewButton && v.Destination != "":
		if h.content.navigate == nil {
			return false
		}
		h.content.navigate(v.Destination)
		return true
	case v.Kind == nativeui.ViewButton && (v.Action != "" || v.LocalMutation != nil):
		// The local change shows first; the action follows with the
		// node's values.
		local := h.local(it, v.LocalMutation, nil)
		return h.dispatch(v.Action, v.Values) || local
	case v.Kind == nativeui.ViewSwitch && (v.Action != "" || v.LocalMutation != nil):
		checked := !v.Checked
		local := h.local(it, v.LocalMutation, &nativeui.LocalStateVar{Type: "bool", Bool: checked})
		values := maps.Clone(v.Values)
		if values == nil {
			values = map[string]string{}
		}
		values["checked"] = strconv.FormatBool(checked)
		return h.dispatch(v.Action, values) || local
	case v.Gestures != nil && v.Gestures.OnTap != nil:
		return h.runViewAction(it, *v.Gestures.OnTap)
	case v.Gestures != nil && v.Gestures.OnHold != nil:
		return h.runHold(it, v.Gestures.OnHold)
	}
	return false
}

// runViewAction runs a tap's LocalMutation, then its action.
func (h *viewHost) runViewAction(it *viewItem, a nativeui.ViewAction) bool {
	local := h.local(it, a.LocalMutation, nil)
	return h.dispatch(a.Action, a.Values) || local
}

// runHold runs a hold's LocalMutation, then its action.
func (h *viewHost) runHold(it *viewItem, hold *nativeui.HoldAction) bool {
	local := h.local(it, hold.LocalMutation, nil)
	return h.dispatch(hold.Action, hold.Values) || local
}

// tick runs what is due at now: a hold's first firing and repeats, the
// end of spring settles and their OnSnap, and the end of washes. It
// reports whether it ran an action and whether the view still changes
// over time, so the window keeps drawing frames.
func (h *viewHost) tick(now time.Time) (acted, animating bool) {
	if press := h.press; press != nil && press.hold != "" && !now.Before(press.holdAt) {
		if it := h.items[press.hold]; it != nil && !it.view.Disabled && it.view.Gestures != nil && it.view.Gestures.OnHold != nil {
			press.holdFired, press.tap = true, ""
			acted = h.runHold(it, it.view.Gestures.OnHold) || acted
			if press.holdRepeat > 0 {
				press.holdAt = now.Add(press.holdRepeat)
			} else {
				press.hold = ""
			}
		} else {
			press.hold = ""
		}
	}
	settling := false
	for _, it := range h.order {
		state := h.states[it.key]
		if state == nil || state.motion == nil || !state.motion.settling {
			continue
		}
		ms := state.motion
		t := 1.0
		if ms.duration > 0 {
			t = float64(now.Sub(ms.start)) / float64(ms.duration)
		}
		e := viewSpring(t, ms.damping)
		ms.tx, ms.ty = ms.fromX+(ms.toX-ms.fromX)*e, ms.fromY+(ms.toY-ms.fromY)*e
		h.moved = true
		if t >= 1 {
			ms.tx, ms.ty, ms.settling = ms.toX, ms.toY, false
			if it.view.Gestures != nil && it.view.Gestures.Motion != nil {
				acted = h.snapped(it, ms) || acted
			}
		} else {
			settling = true
		}
	}
	kept := h.flashes[:0]
	for _, flash := range h.flashes {
		if now.Sub(flash.start) < viewFlashTime {
			kept = append(kept, flash)
		}
	}
	h.flashes = kept
	changed, waiting := h.tickControls(now)
	acted = acted || changed
	completed, sequencing := h.tickSequences(now)
	acted = acted || completed
	wasAnimating := h.animating
	h.visualsAt(now)
	if h.hasSlots() && (wasAnimating || h.animating) {
		h.moved = true
	}
	press := h.press
	animating = settling || len(h.flashes) > 0 || h.animating || waiting || sequencing ||
		press != nil && (press.hold != "" || press.dragging || press.panning || press.slider != "")
	return acted, animating
}

// wheel scrolls the innermost scroll area under p that can move, by dx
// and dy wheel steps (positive up and left), and reports whether one did.
// A vertical wheel also scrolls a horizontal area.
func (h *viewHost) wheel(p viewPoint, dx, dy float64) bool {
	if len(h.order) == 0 || dx == 0 && dy == 0 {
		return false
	}
	visuals := h.visualsAt(h.now())
	area := h.itemAt(visuals, p, func(it *viewItem) bool { return it.view.Kind == nativeui.ViewScroll })
	for ; area != nil; area = area.parent {
		if area.view.Kind != nativeui.ViewScroll {
			continue
		}
		limitX, limitY := area.scrollLimit()
		state := h.nodeState(area.key)
		if area.view.Axis == "horizontal" {
			delta := dx
			if delta == 0 {
				delta = dy
			}
			next := max(0, min(limitX, state.scrollX-delta*viewWheelPixels))
			if next != state.scrollX {
				state.scrollX, h.moved = next, true
				return true
			}
			continue
		}
		next := max(0, min(limitY, state.scrollY-dy*viewWheelPixels))
		if dy != 0 && next != state.scrollY {
			state.scrollY, h.moved = next, true
			return true
		}
	}
	return false
}

// targets are the nodes keyboard focus visits, in tree order.
func (h *viewHost) targets() []*viewItem {
	var out []*viewItem
	for _, it := range h.order {
		if h.targetable(it) {
			out = append(out, it)
		}
	}
	return out
}

func (h *viewHost) hasTargets() bool {
	for _, it := range h.order {
		if h.targetable(it) {
			return true
		}
	}
	return false
}

// focusStep moves focus to the next target, or the previous one, and
// reports false when focus leaves the view.
func (h *viewHost) focusStep(reverse bool) bool {
	targets := h.targets()
	at := -1
	for i, it := range targets {
		if it.key == h.focus {
			at = i
		}
	}
	switch {
	case at < 0:
		return h.focusEdge(reverse)
	case reverse && at > 0:
		h.focus = targets[at-1].key
	case !reverse && at+1 < len(targets):
		h.focus = targets[at+1].key
	default:
		h.focus = ""
		return false
	}
	h.reveal(h.items[h.focus])
	return true
}

// focusEdge focuses the first target, or the last one.
func (h *viewHost) focusEdge(reverse bool) bool {
	targets := h.targets()
	if len(targets) == 0 {
		h.focus = ""
		return false
	}
	it := targets[0]
	if reverse {
		it = targets[len(targets)-1]
	}
	h.focus = it.key
	h.reveal(it)
	return true
}

// activateFocus activates the focused target.
func (h *viewHost) activateFocus() bool {
	if it := h.items[h.focus]; it != nil && h.targetable(it) {
		return h.activate(it)
	}
	return false
}

// reveal scrolls the scroll areas around it so it is in view.
func (h *viewHost) reveal(it *viewItem) {
	if it == nil {
		return
	}
	x, y := it.frame.X, it.frame.Y
	for area := it.parent; area != nil; area = area.parent {
		if area.view.Kind != nativeui.ViewScroll {
			x, y = x+area.frame.X, y+area.frame.Y
			continue
		}
		state := h.nodeState(area.key)
		limitX, limitY := area.scrollLimit()
		if area.view.Axis == "horizontal" {
			if x < state.scrollX {
				state.scrollX = x
			} else if x+it.frame.W > state.scrollX+area.frame.W {
				state.scrollX = x + it.frame.W - area.frame.W
			}
			state.scrollX = max(0, min(limitX, state.scrollX))
		} else {
			if y < state.scrollY {
				state.scrollY = y
			} else if y+it.frame.H > state.scrollY+area.frame.H {
				state.scrollY = y + it.frame.H - area.frame.H
			}
			state.scrollY = max(0, min(limitY, state.scrollY))
		}
		h.moved = true
		x, y = area.frame.X+x-state.scrollX, area.frame.Y+y-state.scrollY
	}
}
