package files

import (
	"testing"
	"time"
)

// Freeze makes the room believe its process was stopped for d, as a phone
// does to an app in the background.
func (r *Room) Freeze(d time.Duration) {
	r.do(func() { r.lastTick = r.lastTick.Add(-d) })
}

// SafeName is the name a received file gets.
func SafeName(name string) string { return safeName(name) }

// NoHardLinks makes received files get their names the way storage without
// hard links needs it, until the returned function is called.
func NoHardLinks() func() {
	noHardLinks.Store(true)
	return func() { noHardLinks.Store(false) }
}

func TestEarlyOfferWaitsForLocalChannelOpen(t *testing.T) {
	l := &link{}
	offer := &transfer{id: "in", incoming: true, status: Waiting, link: l}
	out := &transfer{id: "out", status: Waiting}
	r := &Room{order: []*transfer{offer, out}}
	if got := r.State().Transfers; len(got) != 1 || got[0].ID != out.id {
		t.Fatalf("before open: %+v", got)
	}
	l.open = true
	if got := r.State().Transfers; len(got) != 2 || got[0].ID != offer.id || got[1].ID != out.id {
		t.Fatalf("after open: %+v", got)
	}
	l.open, offer.status = false, Failed
	if got := r.State().Transfers; len(got) != 2 || got[0].Status != Failed {
		t.Fatalf("after failure: %+v", got)
	}
}
