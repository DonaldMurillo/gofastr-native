package desktop

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/windows"
)

var (
	multiFileOwners   multiFileOwnerBook
	multiFileSubclass uintptr
)

func init() { multiFileSubclass = windows.NewCallback(multiFileOwnerProc) }

func platformFileDialogs(ctx context.Context) fileDialogs {
	return platformFileDialogsFor(ctx, findGPUWindow)
}

func platformFileDialogsFor(_ context.Context, owner func() uintptr) fileDialogs {
	if owner == nil {
		owner = findGPUWindow
	}
	return buildWindowsFileDialogs(
		hostfiles.ChooserAvailable(),
		windowSubclassAvailable(),
		func(request nativeui.FileRequest) (path string, status nativeui.EffectStatus) {
			ebiten.RunOnMainThread(func() {
				if request.FolderPick != nil {
					if !winhost.FolderChooserAvailable() {
						status = nativeui.EffectUnsupported
						return
					}
					path, status = winhost.ChooseFolder(owner(), request)
					return
				}
				path, status = hostfiles.Choose(owner(), request)
			})
			return path, status
		},
		func(id string, request nativeui.FileRequest) (paths []string, status nativeui.EffectStatus) {
			ebiten.RunOnMainThread(func() {
				paths, status = chooseMultiImport(owner(), id, request, hostfiles.ChooseMultiple)
			})
			return paths, status
		},
	)
}

func attachMultiFileOwner(owner uintptr) bool {
	ok, _, _ := setWindowSubclass.Call(owner, multiFileSubclass, 0, 0)
	return ok != 0
}

// The owner's window thread keeps the subclass attached through the copy
// and runtime settlement. A later pick may reuse it for its own ticket.
func chooseMultiImport(owner uintptr, id string, request nativeui.FileRequest, choose func(uintptr, nativeui.FileRequest) ([]string, nativeui.EffectStatus)) ([]string, nativeui.EffectStatus) {
	return multiFileOwners.choose(owner, id, request, attachMultiFileOwner, choose)
}

func multiFileOwnerProc(hwnd, message, wparam, lparam, _, _ uintptr) uintptr {
	if message == wmDestroy {
		removeWindowSubclass.Call(hwnd, multiFileSubclass, 0)
		multiFileOwners.destroy(hwnd)
	}
	result, _, _ := defWindowSubclass.Call(hwnd, message, wparam, lparam)
	return result
}
