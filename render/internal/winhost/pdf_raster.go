package winhost

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

// ErrPDFUnavailable means that the Windows PDF runtime could not be loaded.
var ErrPDFUnavailable = errors.New("Windows PDF support is unavailable")

const (
	// PDFTargetEdge is the logical display edge target in points/DIPs before display scaling.
	PDFTargetEdge = 768
	// PDFMaxPixelEdge is the maximum physical pixel edge for a rasterized PDF page bitmap.
	PDFMaxPixelEdge = 2048
	// PDFMaxSourceEdge is the maximum source PDF page edge in points/DIPs admitted for rasterization.
	PDFMaxSourceEdge = 16384
	// PDFRenderTimeout is the per-page PDF rasterization deadline.
	PDFRenderTimeout = 10 * time.Second

	pdfPNGBytes = 17 << 20 // enough for a 2048 by 2048 RGBA PNG plus framing
)

func validatePDFDocument(file *files.Document) error {
	if file == nil {
		return errors.New("invalid PDF document")
	}
	return file.ValidatePDF()
}

func pdfRasterDimensions(w, h float64) (uint32, uint32, error) {
	if !(w > 0 && h > 0 && w <= PDFMaxSourceEdge && h <= PDFMaxSourceEdge) {
		return 0, 0, errors.New("PDF page dimensions are out of bounds")
	}
	scale := min(1, PDFTargetEdge/max(w, h))
	return max(1, uint32(math.Round(w*scale))), max(1, uint32(math.Round(h*scale))), nil
}

func readPDFRaster(size uint64, read func([]byte) error) (image.Image, error) {
	if size == 0 || size > pdfPNGBytes {
		return nil, errors.New("PDF bitmap size is out of bounds")
	}
	data := make([]byte, size)
	if err := read(data); err != nil {
		return nil, err
	}
	// Windows.Data.Pdf emits PNG by default. Check its dimensions before decoding.
	info, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("invalid PDF bitmap: %w", err)
	}
	if info.Width > PDFMaxPixelEdge || info.Height > PDFMaxPixelEdge {
		return nil, fmt.Errorf("PDF bitmap dimensions %dx%d are out of bounds", info.Width, info.Height)
	}
	return png.Decode(bytes.NewReader(data))
}

// waitForPDF polls the WinRT operation on its owning thread until its
// status changes or the context ends.
func waitForPDF(ctx context.Context, done func() (bool, error), cancel func()) error {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		finished, err := done()
		if err != nil || finished {
			return err
		}
		select {
		case <-ctx.Done():
			cancel()
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
