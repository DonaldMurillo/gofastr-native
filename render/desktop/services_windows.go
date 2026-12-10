package desktop

import (
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
)

func platformServices(post func(func())) nativeframe.DesktopServices {
	return winhost.Services(func(use func(uintptr)) {
		ebiten.RunOnMainThread(func() { use(findGPUWindow()) })
	}, post)
}
