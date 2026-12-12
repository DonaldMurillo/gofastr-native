//go:build windows || darwin || linux

package desktop

import "testing"

func TestGPUWindowSyncWindowVisibilityRoutesToView(t *testing.T) {
	var events []bool
	w := &gpuWindow{current: View{
		visibility: func(visible bool) bool {
			events = append(events, visible)
			return !visible
		},
	}}

	w.syncWindowVisibility(true)
	if w.dirty.Load() || len(events) != 1 || !events[0] {
		t.Fatalf("initial visible sync: dirty=%t events=%v", w.dirty.Load(), events)
	}
	// Repeated unchanged state must not re-fire the callback.
	w.syncWindowVisibility(true)
	if len(events) != 1 {
		t.Fatalf("duplicate visible sync fired callback: events=%v", events)
	}
	// Transition to iconified/hidden fires callback and marks the window dirty when requested.
	w.syncWindowVisibility(false)
	if !w.dirty.Load() || len(events) != 2 || events[1] {
		t.Fatalf("hide sync did not mark dirty: dirty=%t events=%v", w.dirty.Load(), events)
	}
	w.dirty.Store(false)
	w.syncWindowVisibility(false)
	if w.dirty.Load() || len(events) != 2 {
		t.Fatalf("duplicate hide sync fired callback: dirty=%t events=%v", w.dirty.Load(), events)
	}
	w.syncWindowVisibility(true)
	if len(events) != 3 || !events[2] {
		t.Fatalf("restore sync did not fire callback: events=%v", events)
	}
}
