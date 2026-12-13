package windows

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// DesktopServices exposes the capabilities of the Win32 window.
func (w *window) DesktopServices() nativeframe.DesktopServices { return w.services }

func (w *window) platformServices() nativeframe.DesktopServices {
	withOwner := func(use func(uintptr)) {
		// The message loop already runs on the window thread.
		if w.closing {
			use(0)
			return
		}
		use(w.dialogOwner())
	}
	services := winhost.Services(withOwner, w.post)
	if services.ShareStreamFiles != nil {
		shareCtx, cancelShare := context.WithCancel(context.Background())
		w.cancelShare = cancelShare
		services.ShareStreamFiles = winhost.StreamFileSharer(shareCtx, withOwner, w.post, winhost.ShareStreamOptions{
			Workers: &w.shareWorkers,
		})
	}
	if w.keepAwake != nil {
		services.KeepAwake = w.keepAwake.Bind(withOwner)
	}
	if winhost.PrintAvailable() {
		ctx, cancel := context.WithCancel(context.Background())
		w.cancelPrint = cancel
		services.PrintPDF = w.pdfPrinter(ctx, winhost.ChoosePDFPrinter)
	}
	ocrCtx, cancelOCR := context.WithCancel(context.Background())
	if recognize := ocrService(winhost.OCRAvailable, ocrCtx, &w.ocrWorkers, w.post, winhost.RecognizeText); recognize != nil {
		w.cancelOCR = cancelOCR
		services.RecognizeText = recognize
	} else {
		cancelOCR()
	}
	if winhost.SpeechAvailable() {
		ctx, cancel := context.WithCancel(context.Background())
		w.cancelSpeech = cancel
		services.SpeakText = winhost.SpeechSpeaker(ctx, &w.speechWorkers, w.post)
	}
	if winhost.MediaControlsAvailable() {
		w.mediaControls = winhost.NewMediaControls(winhost.MediaControlsOptions{
			WithOwner: func(use func(uintptr)) {
				if w.closing {
					use(0)
					return
				}
				use(w.hwnd)
			},
			RunOnThread: func(fn func()) { fn() },
		})
		services.MediaControls = w.mediaControls
	}
	return services
}

func (w *window) pdfPrinter(ctx context.Context, choose func(uintptr, uint32) (winhost.SubmitPDF, nativeui.EffectStatus)) func(nativeui.PrintRequest, func(nativeui.EffectStatus)) {
	return func(request nativeui.PrintRequest, answer func(nativeui.EffectStatus)) {
		owner := w.dialogOwner()
		target := windowsByHandle[owner]
		print := winhost.PDFPrinter(ctx, w.runner, &w.printWorkers, func(count uint32) (winhost.SubmitPDF, nativeui.EffectStatus) {
			if !printOwnerCurrent(owner, w.dialogOwner(), target, windowsByHandle[owner], w.closing, target != nil && target.closing) {
				return nil, nativeui.EffectCancelled
			}
			focus := focused()
			submit, status := choose(owner, count)
			// Windows can return focus to the top-level owner after the dialog.
			if active, _, _ := getActiveWindow.Call(); active == owner && isWindowEnabled(owner) && isVisible(focus) && isWindowEnabled(focus) {
				if child, _, _ := isChild.Call(owner, focus); child != 0 {
					setFocus.Call(focus)
				}
			}
			return submit, status
		})
		print(request, answer)
	}
}
