package desktop

import (
	"math"
	"reflect"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Sequenced animations of composable views and the local state they
// change, matching the WebView renderer: each step moves a pose (scale,
// rotation, rotation about the vertical axis, offset and opacity) that
// starts at rest, step completions run their LocalMutation, and the end
// of the sequence runs the animation's OnComplete and OnCompleteAction.
// With Reduce Motion a sequence ends at once, showing only its final
// opacity, and still runs every completion in order.

// viewPose is where a sequence holds a node at a moment.
type viewPose struct {
	scale, rot, rotY, x, y, opacity float64
}

func restingViewPose() viewPose { return viewPose{scale: 1, opacity: 1} }

// viewSeqState is a node's sequence run.
type viewSeqState struct {
	// spec is the animation the run follows; a changed one resets it.
	spec nativeui.ViewAnimation
	// trigger is the TriggerKey value the run last saw.
	trigger string
	start   time.Time
	// running is set from a start until every completion has fired; ran
	// keeps the final pose after it ends. reduced runs it with Reduce
	// Motion. fired counts the completions run: one per step, then the
	// animation's own.
	running, ran, reduced bool
	fired                 int
	// run counts starts, so completions owed by a replaced run are dropped.
	run int
}

func viewSeqStepDuration(step nativeui.ViewAnimationStep) time.Duration {
	if step.DurationMs > 0 {
		return time.Duration(step.DurationMs) * time.Millisecond
	}
	return 300 * time.Millisecond
}

func viewEaseInOut(t float64) float64 {
	if t < 0.5 {
		return 4 * t * t * t
	}
	return 1 - math.Pow(-2*t+2, 3)/2
}

// viewSeqSpring is a sequence step's spring from 0 to 1 over t in 0..1.
func viewSeqSpring(t, damping float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	if damping == 0 {
		damping = 0.72
	}
	zeta := max(0.1, min(1, damping))
	omega := max(12, 6/zeta)
	if zeta >= 0.999 {
		return 1 - math.Exp(-omega*t)*(1+omega*t)
	}
	wd := omega * math.Sqrt(1-zeta*zeta)
	return 1 - math.Exp(-zeta*omega*t)*(math.Cos(wd*t)+(zeta*omega/wd)*math.Sin(wd*t))
}

// viewSeqTarget is the pose step ends in, starting from from.
func viewSeqTarget(from viewPose, step nativeui.ViewAnimationStep) viewPose {
	to := from
	orDefault := func(v, d float64) float64 {
		if v == 0 {
			return d
		}
		return v
	}
	switch step.Kind {
	case "fade-out":
		to.opacity = 0
		if step.Opacity != nil {
			to.opacity = *step.Opacity
		}
	case "pulse":
	case "spin":
		to.rot += orDefault(step.RotationDeg, 360)
	case "flip-y":
		to.rotY += orDefault(step.RotationDeg, 360)
	default:
		to = viewPose{scale: orDefault(step.Scale, 1), rot: step.RotationDeg, rotY: from.rotY,
			x: step.OffsetX, y: step.OffsetY, opacity: 1}
		if step.Opacity != nil {
			to.opacity = *step.Opacity
		}
	}
	return to
}

// viewSeqSample is step's pose t of the way from from to to.
func viewSeqSample(from, to viewPose, step nativeui.ViewAnimationStep, t float64) viewPose {
	if step.Kind == "pulse" {
		out := to
		scale := step.Scale
		if scale == 0 {
			scale = 1.15
		}
		out.scale = from.scale * (1 + (scale-1)*math.Sin(math.Pi*t))
		return out
	}
	e := t
	switch step.Kind {
	case "spring":
		e = viewSeqSpring(t, step.Damping)
	case "ease-out", "fade-out":
		e = viewEaseOut(t)
	case "ease-in-out", "flip-y":
		e = viewEaseInOut(t)
	}
	lerp := func(a, b float64) float64 { return a + (b-a)*e }
	return viewPose{
		scale:   max(0, lerp(from.scale, to.scale)),
		rot:     lerp(from.rot, to.rot),
		rotY:    lerp(from.rotY, to.rotY),
		x:       lerp(from.x, to.x),
		y:       lerp(from.y, to.y),
		opacity: max(0, min(1, lerp(from.opacity, to.opacity))),
	}
}

// viewSeqPoseAt is the pose of steps elapsed after they started and how
// many steps have ended by then.
func viewSeqPoseAt(steps []nativeui.ViewAnimationStep, elapsed time.Duration) (viewPose, int) {
	pose := restingViewPose()
	var at time.Duration
	for i, step := range steps {
		start := at + time.Duration(max(0, step.DelayMs))*time.Millisecond
		end := start + viewSeqStepDuration(step)
		to := viewSeqTarget(pose, step)
		if elapsed < end {
			if elapsed <= start {
				return pose, i
			}
			return viewSeqSample(pose, to, step, float64(elapsed-start)/float64(end-start)), i
		}
		pose, at = to, end
	}
	return pose, len(steps)
}

// viewSeqFinalPose is the pose steps end in.
func viewSeqFinalPose(steps []nativeui.ViewAnimationStep) viewPose {
	pose, _ := viewSeqPoseAt(steps, time.Duration(math.MaxInt64))
	return pose
}

// seqPose is where it's sequence holds it at now.
func (h *viewHost) seqPose(it *viewItem, now time.Time) viewPose {
	state := h.states[it.key]
	if state == nil || state.seq == nil || !state.seq.ran {
		return restingViewPose()
	}
	seq := state.seq
	steps := it.view.Animation.Sequence
	if seq.reduced {
		return viewPose{scale: 1, opacity: viewSeqFinalPose(steps).opacity}
	}
	if !seq.running {
		return viewSeqFinalPose(steps)
	}
	pose, done := viewSeqPoseAt(steps, now.Sub(seq.start))
	if done < len(steps) {
		h.animating = true
	}
	return pose
}

// startSeq starts a sequence from rest, dropping the completions of a run
// it replaces.
func (h *viewHost) startSeq(seq *viewSeqState, now time.Time) {
	seq.start, seq.running, seq.ran, seq.fired = now, true, true, 0
	seq.run++
	seq.reduced = h.reduceMotion != nil && h.reduceMotion()
}

// syncSequences starts each sequence that appeared, changed or whose
// trigger moved, and leaves the others where they are. A sequence with a
// TriggerKey waits at rest for its trigger to change.
func (h *viewHost) syncSequences(now time.Time) {
	for _, it := range h.order {
		a := it.view.Animation
		if a == nil || len(a.Sequence) == 0 {
			if state := h.states[it.key]; state != nil {
				state.seq = nil
			}
			continue
		}
		trigger := ""
		if a.TriggerKey != "" && h.store != nil {
			trigger, _ = h.store.TriggerValue(it.view)
		}
		state := h.nodeState(it.key)
		seq := state.seq
		switch {
		case seq == nil:
			seq = &viewSeqState{spec: *a, trigger: trigger}
			state.seq = seq
			if a.TriggerKey == "" {
				h.startSeq(seq, now)
			}
		case !reflect.DeepEqual(seq.spec, *a):
			*seq = viewSeqState{spec: *a, trigger: trigger, run: seq.run + 1}
			if a.TriggerKey == "" {
				h.startSeq(seq, now)
			}
		case a.TriggerKey != "" && trigger != seq.trigger:
			seq.trigger = trigger
			h.startSeq(seq, now)
		}
	}
}

// viewSeqDue is a completion a sequence owes.
type viewSeqDue struct {
	key  string
	run  int
	step int // the step that ended, or len(steps) for the animation's own
}

// tickSequences runs the completions due at now, in order, and reports
// whether one sent an action and whether a sequence still runs.
func (h *viewHost) tickSequences(now time.Time) (acted, running bool) {
	var due []viewSeqDue
	for _, it := range h.order {
		state := h.states[it.key]
		if state == nil || state.seq == nil || !state.seq.running {
			continue
		}
		seq := state.seq
		steps := it.view.Animation.Sequence
		done := len(steps)
		if !seq.reduced {
			_, done = viewSeqPoseAt(steps, now.Sub(seq.start))
		}
		events := done
		if done == len(steps) {
			events++
		}
		for ; seq.fired < events; seq.fired++ {
			due = append(due, viewSeqDue{key: it.key, run: seq.run, step: seq.fired})
		}
		if seq.fired > len(steps) {
			seq.running = false
		} else {
			running = true
		}
	}
	for _, d := range due {
		// Each completion may change local state and lay the tree out
		// again, so the node is looked up afresh.
		it, state := h.items[d.key], h.states[d.key]
		if it == nil || it.view.Animation == nil || state == nil || state.seq == nil || state.seq.run != d.run {
			continue
		}
		a := it.view.Animation
		if d.step < len(a.Sequence) {
			h.local(it, a.Sequence[d.step].OnComplete, nil)
			continue
		}
		h.local(it, a.OnComplete, nil)
		if a.OnCompleteAction != "" {
			acted = h.dispatch(a.OnCompleteAction, a.OnCompleteValues) || acted
		}
	}
	return acted, running
}

// viewDeclaresLocal reports whether a tree declares local state anywhere.
func viewDeclaresLocal(v *nativeui.View) bool {
	if len(v.LocalState) > 0 {
		return true
	}
	for i := range v.Children {
		if viewDeclaresLocal(&v.Children[i]) {
			return true
		}
	}
	return false
}

// local runs m at it, a node of the laid-out tree, with control as a
// switch's, picker's or slider's new value, and lays the tree out again
// when a value changed. it and every other item are stale after a change.
func (h *viewHost) local(it *viewItem, m *nativeui.LocalMutation, control *nativeui.LocalStateVar) bool {
	if m == nil || it == nil || h.store == nil || !h.store.Apply(it.view, *m, control) {
		return false
	}
	h.relayout()
	// Mounted slots may have moved with the new layout.
	h.moved = true
	return true
}
