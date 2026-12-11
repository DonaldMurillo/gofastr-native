package desktop

import (
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/hajimehoshi/ebiten/v2"
)

func platformFileDialog() fileDialog {
	if !hostfiles.ChooserAvailable() || !winhost.FolderChooserAvailable() {
		return nil
	}
	return func(request nativeui.FileRequest) (path string, status nativeui.EffectStatus) {
		ebiten.RunOnMainThread(func() {
			if request.FolderPick != nil {
				path, status = winhost.ChooseFolder(findGPUWindow(), request)
				return
			}
			path, status = hostfiles.Choose(findGPUWindow(), request)
		})
		return path, status
	}
}
