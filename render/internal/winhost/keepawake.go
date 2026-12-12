package winhost

import "sync"

const (
	esSystemRequired  uint32 = 0x00000001
	esDisplayRequired uint32 = 0x00000002
	esContinuous      uint32 = 0x80000000
)

// keepAwakeFlags returns the SetThreadExecutionState flags for enabling or
// releasing a continuous display and system keep-awake request on the owning
// UI thread.
func keepAwakeFlags(enabled bool) uint32 {
	if enabled {
		return esContinuous | esDisplayRequired | esSystemRequired
	}
	return esContinuous
}

// KeepAwakeGroup coordinates SetThreadExecutionState across windows sharing one
// UI thread. Each window binds its own KeepAwake callback via Bind; the thread
// enables keep-awake on the 0->1 active-owner transition and clears it only on
// the 1->0 transition.
type KeepAwakeGroup struct {
	mu                sync.Mutex
	setExecutionState func(uint32) uint32
	active            int
	closed            bool
}

// NewKeepAwakeGroupWith returns a KeepAwakeGroup backed by setExecutionState.
func NewKeepAwakeGroupWith(setExecutionState func(uint32) uint32) *KeepAwakeGroup {
	return &KeepAwakeGroup{setExecutionState: setExecutionState}
}

// Close clears any remaining request after the group's windows close. Call
// it on the UI thread before it stops dispatching retries. A failed close
// leaves the request available for another attempt.
func (g *KeepAwakeGroup) Close() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active != 0 && g.setExecutionState(keepAwakeFlags(false)) == 0 {
		return false
	}
	g.active, g.closed = 0, true
	return true
}

// Bind returns a KeepAwake callback for one window on the group's UI thread.
// Enabling requires a live owner window (hwnd != 0). Releasing still runs on
// the owning thread when hwnd == 0 so teardown after window hide or close can
// clear the thread's execution state once the last active owner releases.
func (g *KeepAwakeGroup) Bind(withOwner func(func(uintptr))) func(enabled bool) bool {
	var held bool
	return func(enabled bool) bool {
		if g == nil || withOwner == nil || g.setExecutionState == nil {
			return false
		}
		ok := false
		withOwner(func(hwnd uintptr) {
			g.mu.Lock()
			defer g.mu.Unlock()
			if g.closed {
				ok = !enabled
				return
			}
			if enabled {
				if hwnd == 0 {
					return
				}
				if held {
					ok = true
					return
				}
				if g.active == 0 && g.setExecutionState(keepAwakeFlags(true)) == 0 {
					return
				}
				held = true
				g.active++
				ok = true
				return
			}
			if !held {
				ok = true
				return
			}
			if g.active == 1 && g.setExecutionState(keepAwakeFlags(false)) == 0 {
				return
			}
			held = false
			g.active--
			ok = true
		})
		return ok
	}
}
