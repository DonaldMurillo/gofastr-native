package winhost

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

// setKeepAwakeWith runs SetThreadExecutionState on the owning window's thread.
// Enabling requires a live owner window (hwnd != 0). Releasing still runs on
// the owning thread when hwnd == 0 so teardown after window hide or close can
// clear the thread's execution state.
func setKeepAwakeWith(withOwner func(func(uintptr)), setExecutionState func(uint32) uint32, enabled bool) bool {
	if withOwner == nil || setExecutionState == nil {
		return false
	}
	ok := false
	withOwner(func(hwnd uintptr) {
		if enabled && hwnd == 0 {
			return
		}
		ok = setExecutionState(keepAwakeFlags(enabled)) != 0
	})
	return ok
}
