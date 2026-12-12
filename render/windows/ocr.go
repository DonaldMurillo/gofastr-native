package windows

import (
	"context"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/ocr"
)

// ocrService returns a DesktopServices.RecognizeText handler when available
// reports a local recognizer without prompting. The handler runs recognize off
// the window thread and posts the result back through post.
func ocrService(available func() bool, parent context.Context, workers *sync.WaitGroup, post func(func()), recognize func(context.Context, ocr.Request) (ocr.Result, error)) func(context.Context, ocr.Request, func(ocr.Result, error)) {
	if post == nil || recognize == nil || available == nil || !available() {
		return nil
	}
	return func(ctx context.Context, request ocr.Request, answer func(ocr.Result, error)) {
		if workers != nil {
			workers.Add(1)
		}
		go func() {
			if workers != nil {
				defer workers.Done()
			}
			runCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			if parent != nil {
				stop := context.AfterFunc(parent, cancel)
				defer stop()
			}
			result, err := recognize(runCtx, request)
			post(func() { answer(result, err) })
		}()
	}
}

type ocrCanceller interface {
	RecognizingText() bool
	CancelTextRecognition()
}

// ocrEscapeKey cancels active OCR on a non-repeating Escape keydown (WM_KEYDOWN 0x1b).
func ocrEscapeKey(c ocrCanceller, lParam uintptr) bool {
	if c == nil || !c.RecognizingText() {
		return false
	}
	if lParam&(1<<30) == 0 {
		c.CancelTextRecognition()
	}
	return true
}

// ocrCommandCancel cancels active OCR on a dialog/window IDCANCEL command.
func ocrCommandCancel(c ocrCanceller, control uintptr, id, cancelID int) bool {
	if control != 0 || id != cancelID || c == nil || !c.RecognizingText() {
		return false
	}
	c.CancelTextRecognition()
	return true
}

// ocrButtonCancel handles a click on the OCR Cancel button (kindCancelOCR).
func ocrButtonCancel(c ocrCanceller, isCancelButton bool) bool {
	if !isCancelButton {
		return false
	}
	if c != nil {
		c.CancelTextRecognition()
	}
	return true
}

// stopOCRWorkers cancels the window OCR lifetime context and waits for all OCR workers to finish.
func stopOCRWorkers(cancel context.CancelFunc, workers *sync.WaitGroup) {
	if cancel == nil {
		return
	}
	cancel()
	if workers != nil {
		workers.Wait()
	}
}
