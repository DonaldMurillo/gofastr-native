package winhost

import (
	"context"
	"errors"
	"image/color"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
)

func TestWindowsPDFDecoder(t *testing.T) {
	doc := &files.Document{Name: "sample.pdf", MediaType: "application/pdf", Data: fixtures.TwoPagePDF(1536, 768)}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for index, want := range []color.RGBA{{R: 255, A: 255}, {B: 255, A: 255}} {
		bitmap, count, err := DecodePDF(ctx, doc, uint32(index))
		if errors.Is(err, ErrPDFUnavailable) {
			t.Skip(err)
		}
		if err != nil || count != 2 {
			t.Fatalf("page %d of %d: %v", index, count, err)
		}
		if size := bitmap.Bounds().Size(); size.X < 1 || size.X > PDFMaxPixelEdge || size.X != 2*size.Y {
			t.Fatalf("page %d dimensions = %v", index, size)
		}
		size := bitmap.Bounds().Size()
		t.Logf("page %d decoded at %v", index+1, size)
		if got := color.RGBAModel.Convert(bitmap.At(size.X/2, size.Y/2)); got != want {
			t.Fatalf("page %d center = %v, want %v", index, got, want)
		}
	}
	if _, _, err := DecodePDF(ctx, doc, 2); err == nil {
		t.Error("accepted a nonexistent page")
	}
	for name, data := range map[string][]byte{
		"not PDF":   []byte("not a PDF"),
		"corrupt":   []byte("%PDF-1.4\ninvalid objects\n%%EOF\n"),
		"oversize":  append([]byte("%PDF-"), make([]byte, files.MaxBytes)...),
		"huge page": fixtures.TwoPagePDF(20000, 100),
	} {
		doc.Data = data
		if _, _, err := DecodePDF(ctx, doc, 0); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	doc.Data = fixtures.TwoPagePDF(300, 300)
	cancel()
	if _, _, err := DecodePDF(ctx, doc, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled decode = %v", err)
	}
}
