package desktop

import (
	"sync"

	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/windows"
)

var (
	multiFileOwners   sync.Map // HWND -> transfer ID
	multiFileSubclass uintptr
)

func init() { multiFileSubclass = windows.NewCallback(multiFileOwnerProc) }

func platformFileDialogs() fileDialogs {
	if !hostfiles.ChooserAvailable() {
		return fileDialogs{}
	}
	dialogs := fileDialogs{choose: func(request nativeui.FileRequest) (path string, status nativeui.EffectStatus) {
		ebiten.RunOnMainThread(func() {
			path, status = hostfiles.Choose(findGPUWindow(), request)
		})
		return path, status
	}}
	if windowSubclassAvailable() {
		dialogs.chooseMultiple = func(id string, request nativeui.FileRequest) (paths []string, status nativeui.EffectStatus) {
			ebiten.RunOnMainThread(func() {
				paths, status = chooseMultiImport(findGPUWindow(), id, request, hostfiles.ChooseMultiple)
			})
			return paths, status
		}
	}
	return dialogs
}

// The owner's window thread keeps the subclass attached through the copy
// and runtime settlement. A later pick may reuse it for its own ticket.
func chooseMultiImport(owner uintptr, id string, request nativeui.FileRequest, choose func(uintptr, nativeui.FileRequest) ([]string, nativeui.EffectStatus)) ([]string, nativeui.EffectStatus) {
	if owner == 0 {
		return nil, nativeui.EffectFailed
	}
	if ok, _, _ := setWindowSubclass.Call(owner, multiFileSubclass, 0, 0); ok == 0 {
		return nil, nativeui.EffectFailed
	}
	if previous, replaced := multiFileOwners.Swap(owner, id); replaced && previous != id {
		filebridge.Release(previous.(string))
	}
	return choose(owner, request)
}

func multiFileOwnerProc(hwnd, message, wparam, lparam, _, _ uintptr) uintptr {
	if message == wmDestroy {
		removeWindowSubclass.Call(hwnd, multiFileSubclass, 0)
		if id, found := multiFileOwners.LoadAndDelete(hwnd); found {
			filebridge.Release(id.(string))
		}
	}
	result, _, _ := defWindowSubclass.Call(hwnd, message, wparam, lparam)
	return result
}
