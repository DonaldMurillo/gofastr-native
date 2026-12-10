package winhost

import (
	"context"
	"image"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// PDFDecode rasterizes one page of the app's document.
type PDFDecode func(context.Context, *files.Document, uint32) (image.Image, uint32, error)

// PDFOwner is the pane that may open or change a PDF page.
func PDFOwner(frame nativeframe.Frame) nativeframe.PaneView {
	if frame.Sheet != nil {
		return frame.Sheet.Pane
	}
	if len(frame.Panes) > 0 {
		return frame.Panes[len(frame.Panes)-1]
	}
	return nativeframe.PaneView{}
}

// OwnsPDF checks the pane and document identity against the current frame.
func OwnsPDF(frame nativeframe.Frame, pane string, document *files.Document) bool {
	owner := PDFOwner(frame)
	if document != nil && pane == owner.Key {
		for _, group := range owner.Media {
			if group.Preview != nil && group.Preview.PDF == document {
				return true
			}
		}
	}
	return false
}

// StartPDFPage binds a single page decode to the preview's deadline and cancel
// function. The renderer chooses when to run the work and apply its result.
func StartPDFPage(decode PDFDecode, file *files.Document, index uint32) (context.CancelFunc, func() (image.Image, uint32, error)) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	return cancel, func() (image.Image, uint32, error) {
		defer cancel()
		bitmap, total, err := decode(ctx, file, index)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return nil, 0, err
		}
		return bitmap, total, nil
	}
}
