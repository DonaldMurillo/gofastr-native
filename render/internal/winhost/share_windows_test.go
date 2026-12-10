package winhost

import (
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

func TestShareRequiresValidTextAndOwner(t *testing.T) {
	owners := 0
	services := Services(func(run func(uintptr)) {
		owners++
		run(0)
	}, func(run func()) { run() })
	if services.ShareText == nil {
		t.Skip("Windows sharing is unavailable")
	}
	calls := 0
	answer := func(status nativeui.EffectStatus) {
		calls++
		if status != nativeui.EffectFailed {
			t.Errorf("share reported %q", status)
		}
	}
	services.ShareText("title", "", answer)
	services.ShareText("bad\ntitle", "text", answer)
	services.ShareText("title", strings.Repeat("x", sharing.MaxTextBytes+1), answer)
	if owners != 0 || calls != 3 {
		t.Fatalf("invalid inputs reached the owner %d times and answered %d times", owners, calls)
	}
	services.ShareText("", strings.Repeat("x", sharing.MaxTextBytes), answer)
	if owners != 1 || calls != 4 {
		t.Fatalf("missing owner checked %d times and answered %d times", owners, calls)
	}
}

func TestSharePollsForAnObservedOutcome(t *testing.T) {
	start := time.Now()
	t.Run("no data request", func(t *testing.T) {
		s := windowShare{owner: 1, started: start}
		if status := s.poll(start.Add(shareDataDeadline), 1); status != nativeui.EffectFailed {
			t.Fatalf("no data request reported %q", status)
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		s := windowShare{owner: 1, started: start, handedOff: true, canceled: shareSubscription{source: &shareCOM{}}}
		if status := s.poll(start.Add(time.Second), 2); status != "" {
			t.Fatalf("share ended early with %q", status)
		}
		s.observe(nativeui.EffectCancelled)
		if status := s.poll(start.Add(2*time.Second), 1); status != nativeui.EffectCancelled {
			t.Fatalf("cancellation reported %q", status)
		}
	})
	t.Run("no ending event", func(t *testing.T) {
		s := windowShare{owner: 1, started: start, handedOff: true, canceled: shareSubscription{source: &shareCOM{}}}
		if status := s.poll(start.Add(shareChooserDeadline), 2); status != nativeui.EffectCompleted {
			t.Fatalf("handed-off data reported %q", status)
		}
	})
	t.Run("owner regains focus", func(t *testing.T) {
		s := windowShare{owner: 1, started: start, handedOff: true, canceled: shareSubscription{source: &shareCOM{}}}
		s.poll(start.Add(time.Second), 2)
		returned := start.Add(2 * time.Second)
		if status := s.poll(returned, 1); status != "" {
			t.Fatalf("share ended before the event grace period with %q", status)
		}
		if status := s.poll(returned.Add(shareReturnGrace), 1); status != nativeui.EffectCompleted {
			t.Fatalf("handed-off data reported %q", status)
		}
	})
}

func TestShareRevokesDelegateOnRepeatAndOwnerDestruction(t *testing.T) {
	if !ShareAvailable() {
		t.Skip("Windows sharing is unavailable")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, err := windows.UTF16PtrFromString("STATIC")
	if err != nil {
		t.Fatal(err)
	}
	create, destroy := shareUser32.NewProc("CreateWindowExW"), shareUser32.NewProc("DestroyWindow")
	hwnd, _, err := create.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 1, 1, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	alive := true
	defer func() {
		if alive {
			destroy.Call(hwnd)
		}
	}()
	begin := func(answer func(nativeui.EffectStatus)) *windowShare {
		t.Helper()
		if hr, _, _ := roInitialize.Call(0); int32(hr) < 0 {
			t.Fatalf("initialize STA: %#x", hr)
		}
		s := &windowShare{owner: hwnd, started: time.Now(), title: "title", text: "text", answer: answer}
		started := false
		defer func() {
			if !started {
				s.close()
			}
		}()
		name := newHString("Windows.ApplicationModel.DataTransfer.DataPackage")
		defer windowsDeleteString.Call(name)
		var data *shareCOM
		activate := combase.NewProc("RoActivateInstance")
		if hr, _, _ := activate.Call(name, uintptr(unsafe.Pointer(&data))); int32(hr) < 0 || data == nil {
			t.Fatalf("activate DataPackage: %#x", hr)
		}
		defer data.release()
		s.completed = s.watch(data, &iidPackageCompletion, packageAddShareCompleted, iidShareCompleted, nativeui.EffectCompleted)
		if s.completed.source == nil {
			t.Fatal("could not register ShareCompleted")
		}
		if _, busy := windowShares.LoadOrStore(hwnd, s); busy || !s.watchOwner() {
			t.Fatal("could not observe share owner")
		}
		started = true
		return s
	}
	checkReleased := func(s *windowShare) {
		t.Helper()
		if _, active := windowShares.Load(hwnd); active || !s.closed || s.completed.source != nil || s.timer != 0 ||
			s.title != "" || s.text != "" || s.answer != nil {
			t.Fatal("share held resources after it finished")
		}
		shareDelegates.Range(func(_, _ any) bool {
			t.Error("share left a WinRT delegate rooted")
			return false
		})
	}

	first := begin(func(status nativeui.EffectStatus) {
		if status != nativeui.EffectCompleted {
			t.Errorf("first share reported %q", status)
		}
	})
	first.finish(nativeui.EffectCompleted)
	checkReleased(first)
	seen := 0
	second := begin(func(status nativeui.EffectStatus) {
		seen++
		if status != nativeui.EffectFailed {
			t.Errorf("destroyed owner reported %q", status)
		}
	})
	if ok, _, err := destroy.Call(hwnd); ok == 0 {
		t.Fatal(err)
	}
	alive = false
	checkReleased(second)
	second.finish(nativeui.EffectFailed)
	if seen != 1 {
		t.Fatalf("owner destruction answered %d times", seen)
	}
}
