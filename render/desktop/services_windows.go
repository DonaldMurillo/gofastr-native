package desktop

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
)

func platformServices(post func(func())) nativeframe.DesktopServices {
	return platformServicesFor(findGPUWindow, nil, post)
}

func platformServicesFor(owner func() uintptr, keepAwake *winhost.KeepAwakeGroup, post func(func())) nativeframe.DesktopServices {
	if owner == nil {
		owner = findGPUWindow
	}
	withOwner := func(use func(uintptr)) {
		ebiten.RunOnMainThread(func() { use(owner()) })
	}
	services := winhost.Services(withOwner, post)
	if keepAwake != nil {
		services.KeepAwake = keepAwake.Bind(withOwner)
	}
	if post != nil && winhost.OCRAvailable() {
		services.RecognizeText = func(ctx context.Context, request ocr.Request, answer func(ocr.Result, error)) {
			go func() {
				result, err := winhost.RecognizeText(ctx, request)
				post(func() { answer(result, err) })
			}()
		}
	}
	if winhost.MediaControlsAvailable() {
		services.MediaControls = winhost.NewMediaControls(winhost.MediaControlsOptions{
			WithOwner:   withOwner,
			RunOnThread: runMainOrFallback,
		})
	}
	return services
}

func (w *screens) ownerWindow() uintptr {
	if w.ownerHWND != nil {
		return w.ownerHWND()
	}
	return findGPUWindow()
}

func (w *screens) platformServices(ctx context.Context) nativeframe.DesktopServices {
	services := platformServicesFor(w.ownerWindow, w.keepAwake, w.post)
	if services.ShareStreamFiles != nil {
		withOwner := func(use func(uintptr)) {
			ebiten.RunOnMainThread(func() { use(w.ownerWindow()) })
		}
		services.ShareStreamFiles = winhost.StreamFileSharer(ctx, withOwner, w.post, winhost.ShareStreamOptions{
			Workers: &w.serviceWorkers,
		})
	}
	return services
}

func platformPDFDecoder() pdfDecoder { return winhost.DecodePDF }

func (w *screens) platformPDFPrinter(ctx context.Context) func(nativeui.PrintRequest, func(nativeui.EffectStatus)) {
	if !winhost.PrintAvailable() {
		return nil
	}
	return winhost.PDFPrinter(ctx, w.run, &w.printWorkers, func(count uint32) (winhost.SubmitPDF, nativeui.EffectStatus) {
		var submit winhost.SubmitPDF
		status := nativeui.EffectUnsupported
		ebiten.RunOnMainThread(func() {
			if ctx.Err() != nil {
				status = nativeui.EffectCancelled
				return
			}
			submit, status = winhost.ChoosePDFPrinter(w.ownerWindow(), count)
		})
		return submit, status
	})
}

func (w *screens) platformSpeaker(ctx context.Context) func(context.Context, speech.Request, func(nativeui.ServiceResult)) {
	if !winhost.SpeechAvailable() {
		return nil
	}
	return winhost.SpeechSpeaker(ctx, &w.speechWorkers, w.post)
}
