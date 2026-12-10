package desktop

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
)

func platformServices(post func(func())) nativeframe.DesktopServices {
	services := winhost.Services(func(use func(uintptr)) {
		ebiten.RunOnMainThread(func() { use(findGPUWindow()) })
	}, post)
	if post != nil && winhost.OCRAvailable() {
		services.RecognizeText = func(ctx context.Context, request ocr.Request, answer func(ocr.Result, error)) {
			go func() {
				result, err := winhost.RecognizeText(ctx, request)
				post(func() { answer(result, err) })
			}()
		}
	}
	return services
}
