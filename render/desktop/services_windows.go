package desktop

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
)

func platformServices(post func(func())) nativeframe.DesktopServices {
	return winhost.Services(func(use func(uintptr)) {
		ebiten.RunOnMainThread(func() { use(findGPUWindow()) })
	}, post)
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
