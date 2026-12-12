package winhost

import (
	"runtime"
	"testing"
)

func TestSetExecutionStateRealAPI(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Always restore the thread execution state even if an assertion fails.
	defer setExecutionState(esContinuous)

	if prev := setExecutionState(keepAwakeFlags(true)); prev == 0 {
		t.Fatal("SetThreadExecutionState(enable) failed")
	}
	prev := setExecutionState(keepAwakeFlags(false))
	if prev == 0 {
		t.Fatal("SetThreadExecutionState(release) failed")
	}
	if prev&(esContinuous|esDisplayRequired|esSystemRequired) != esContinuous|esDisplayRequired|esSystemRequired {
		t.Fatalf("previous state = 0x%x, expected continuous display+system flags", prev)
	}
	after := setExecutionState(esContinuous)
	if after&(esDisplayRequired|esSystemRequired) != 0 {
		t.Fatalf("execution state remained set after release: 0x%x", after)
	}
}
