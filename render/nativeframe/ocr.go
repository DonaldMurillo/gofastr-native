package nativeframe

import (
	"context"
	"errors"

	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/internal/ocrbridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type textRecognition struct {
	owner  *session
	id     string
	answer func(nativeui.ServiceResult)
}

func (c *Controller) recognizeText(s *session, id string, answer func(nativeui.ServiceResult)) {
	ctx, source, ok := ocrbridge.Take(id)
	if !ok || c.services.RecognizeText == nil {
		answer(ocrOutcome(ocr.Result{}, ocr.ErrUnavailable))
		return
	}
	task := &textRecognition{owner: s, id: id, answer: answer}
	c.ocr = task
	c.changed()
	c.services.RecognizeText(ctx, source, func(result ocr.Result, err error) {
		if c.ocr != task {
			return
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		c.stopTextRecognition()
		answer(ocrOutcome(result, err))
	})
}

// RecognizingText reports whether the window can cancel an active OCR request.
func (c *Controller) RecognizingText() bool { return c.ocr != nil }

// CancelTextRecognition stops the worker and settles a cancellation.
func (c *Controller) CancelTextRecognition() {
	if task := c.ocr; task != nil {
		c.stopTextRecognition()
		task.answer(ocrOutcome(ocr.Result{}, context.Canceled))
	}
}

func (c *Controller) stopTextRecognition() {
	ocrbridge.Release(c.ocr.id)
	c.ocr = nil
	c.changed()
}

func ocrOutcome(result ocr.Result, err error) nativeui.ServiceResult {
	switch {
	case errors.Is(err, context.Canceled):
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Text recognition cancelled."}
	case errors.Is(err, ocr.ErrUnavailable):
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Local text recognition is unavailable."}
	case err != nil || result.Validate() != nil:
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not recognize text in this image."}
	default:
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted, OCR: &result}
	}
}
