package desktop

import (
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/hostfiles"
	"github.com/hajimehoshi/ebiten/v2"
)

func platformFileDialog() fileDialog {
	if !hostfiles.ChooserAvailable() {
		return nil
	}
	return func(request nativeui.FileRequest) (path string, status nativeui.EffectStatus) {
		ebiten.RunOnMainThread(func() {
			path, status = hostfiles.Choose(findGPUWindow(), request)
		})
		return path, status
	}
}
