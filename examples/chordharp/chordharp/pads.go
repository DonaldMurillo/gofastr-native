package chordharp

import (
	"slices"

	"github.com/DonaldMurillo/gofastr-native/examples/chordharp/harp"
)

// Pads tracks the fingers on one instrument. The most recent press or
// slide owns the chord. Lifting any other finger must not retrigger it.
// All access, including audio restarts, is serialized by the play lock.
type Pads struct {
	held []contact
}

type contact struct{ finger, kind, column int }

// NewPads starts an independent set of contacts for a mounted view.
func NewPads() *Pads { return &Pads{} }

func (p *Pads) index(id int) int {
	return slices.IndexFunc(p.held, func(c contact) bool { return c.finger == id })
}

// Press starts a chord. In latch mode another tap on that pad releases it.
func (p *Pads) Press(id, kind, column int) {
	play.Lock()
	defer play.Unlock()
	if !validPad(kind, column) || p.index(id) >= 0 {
		return
	}
	p.held = append(p.held, contact{id, kind, column})
	play.owner = p
	if play.latch && play.held && int(play.chord.Kind) == kind && play.column == column {
		release()
	} else {
		hold(kind, column)
	}
}

// Slide reports whether a finger entered a new pad. Untracked drags,
// including fingers that started on the strumplate, cannot play chords.
func (p *Pads) Slide(id, kind, column int) bool {
	play.Lock()
	defer play.Unlock()
	if play.latch || play.owner != p || !validPad(kind, column) {
		return false
	}
	i := p.index(id)
	next := contact{id, kind, column}
	if i < 0 || p.held[i] == next {
		return false
	}
	p.held = append(slices.Delete(p.held, i, i+1), next)
	hold(kind, column)
	return true
}

// Lift returns true if the finger was on a pad.
func (p *Pads) Lift(id int) bool {
	play.Lock()
	defer play.Unlock()
	i := p.index(id)
	if i < 0 {
		return false
	}
	p.held = slices.Delete(p.held, i, i+1)
	if i == len(p.held) && play.owner == p && !play.latch {
		p.restore()
	}
	return true
}

// Cancel ends momentary chords when the view loses its touches.
// A suspended view cannot release a chord on a replacement view.
func (p *Pads) Cancel() {
	play.Lock()
	defer play.Unlock()
	p.held = nil
	if play.owner == p {
		if !play.latch && play.held {
			release()
		}
		play.owner = nil
	}
}

// ToggleLatch restores a finger still down when switching to momentary play.
func (p *Pads) ToggleLatch() {
	play.Lock()
	defer play.Unlock()
	play.latch = !play.latch
	if !play.latch {
		p.restore()
	}
}

func (p *Pads) restore() {
	if len(p.held) == 0 {
		release()
		play.owner = nil
		return
	}
	c := p.held[len(p.held)-1]
	play.owner = p
	hold(c.kind, c.column)
}

func validPad(kind, column int) bool {
	return kind >= 0 && kind < harp.Kinds && column >= 0 && column < len(harp.Roots)
}
