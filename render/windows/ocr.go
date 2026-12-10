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
