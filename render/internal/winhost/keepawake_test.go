package winhost

import (
	"slices"
	"testing"
)

func TestKeepAwakeFlagsAndOwnerScoping(t *testing.T) {
	if got := keepAwakeFlags(true); got != esContinuous|esDisplayRequired|esSystemRequired {
		t.Fatalf("enabled flags = 0x%x", got)
	}
	if got := keepAwakeFlags(false); got != esContinuous {
		t.Fatalf("release flags = 0x%x", got)
	}

	var calls []uint32
	record := func(flags uint32) uint32 {
		calls = append(calls, flags)
		return esContinuous
	}

	if setKeepAwakeWith(nil, record, true) || setKeepAwakeWith(func(use func(uintptr)) { use(1) }, nil, true) {
		t.Fatal("nil callbacks succeeded")
	}
	if setKeepAwakeWith(func(use func(uintptr)) { use(0) }, record, true) || len(calls) != 0 {
		t.Fatalf("enabling without a live owner HWND succeeded or called Win32: calls=%v", calls)
	}
	if !setKeepAwakeWith(func(use func(uintptr)) { use(42) }, record, true) {
		t.Fatal("enabling with a live owner failed")
	}
	// Releasing during teardown may see hwnd == 0 after the window hides or begins closing.
	if !setKeepAwakeWith(func(use func(uintptr)) { use(0) }, record, false) {
		t.Fatal("releasing without an HWND failed")
	}
	if !slices.Equal(calls, []uint32{esContinuous | esDisplayRequired | esSystemRequired, esContinuous}) {
		t.Fatalf("execution state calls = %#x", calls)
	}
	if setKeepAwakeWith(func(use func(uintptr)) { use(42) }, func(uint32) uint32 { return 0 }, true) {
		t.Fatal("zero return from SetThreadExecutionState reported success")
	}
}
