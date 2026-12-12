package desktop

import (
	"context"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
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

func platformServicesContext(_ context.Context, post func(func()), _ *sync.WaitGroup) nativeframe.DesktopServices {
	return platformServices(post)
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
			submit, status = winhost.ChoosePDFPrinter(findGPUWindow(), count)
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
