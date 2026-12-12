package winhost

import (
	"os"
	"path/filepath"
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

func TestShareRevokesDelegateOnRepeatAndOwnerDestruction(t *testing.T) {
	if supported, _ := shareSupport(); !supported {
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
		s := &windowShare{
			shareSettlement: shareSettlement{owner: hwnd, started: time.Now()},
			title:           "title", text: "text", answer: answer,
		}
		started := false
		defer func() {
			if !started {
				s.close()
			}
		}()
		data := activateTestSharePackage(t)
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
		if status != nativeui.EffectCancelled {
			t.Errorf("first share reported %q", status)
		}
	})
	canceledFiles, _, err := stageShareFiles(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	first.offeredDir = canceledFiles
	first.observe(nativeui.EffectCancelled)
	first.finish(nativeui.EffectCancelled)
	checkReleased(first)
	if _, err := os.Stat(filepath.Join(canceledFiles.root.Name(), canceledFiles.name)); !os.IsNotExist(err) {
		t.Fatalf("cancelled share kept staged files: %v", err)
	}
	seen := 0
	second := begin(func(status nativeui.EffectStatus) {
		seen++
		if status != nativeui.EffectFailed {
			t.Errorf("destroyed owner reported %q", status)
		}
	})
	preparingFiles, _, err := stageShareFiles(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	second.preparing = &fileSharePreparation{dir: preparingFiles}
	if ok, _, err := destroy.Call(hwnd); ok == 0 {
		t.Fatal(err)
	}
	alive = false
	checkReleased(second)
	if _, err := os.Stat(filepath.Join(preparingFiles.root.Name(), preparingFiles.name)); !os.IsNotExist(err) {
		t.Fatalf("destroyed owner kept pending files: %v", err)
	}
	second.finish(nativeui.EffectFailed)
	if seen != 1 {
		t.Fatalf("owner destruction answered %d times", seen)
	}
}
