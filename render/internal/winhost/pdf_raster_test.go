package winhost

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

func TestValidatePDFDocument(t *testing.T) {
	valid := files.Document{Name: "sample.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4")}
	if err := validatePDFDocument(&valid); err != nil {
		t.Fatal(err)
	}
	tooLarge := make([]byte, files.MaxBytes+1)
	copy(tooLarge, valid.Data)
	for _, test := range []struct {
		name string
		file *files.Document
	}{
		{"missing", nil},
		{"invalid name", &files.Document{Name: "bad/sample.pdf", MediaType: valid.MediaType, Data: valid.Data}},
		{"wrong media type", &files.Document{Name: valid.Name, MediaType: "image/png", Data: valid.Data}},
		{"wrong signature", &files.Document{Name: valid.Name, MediaType: valid.MediaType, Data: []byte("not PDF")}},
		{"oversize", &files.Document{Name: valid.Name, MediaType: valid.MediaType, Data: tooLarge}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := validatePDFDocument(test.file); err == nil {
				t.Fatal("accepted an invalid PDF source")
			}
		})
	}
}

func TestPDFRasterDimensions(t *testing.T) {
	for _, test := range []struct {
		w, h          float64
		width, height uint32
	}{
		{1536, 768, 768, 384},
		{768, 1536, 384, 768},
		{321, 100, 321, 100},
		{PDFMaxSourceEdge, 1, 768, 1},
		{1, PDFMaxSourceEdge, 1, 768},
		{0, 30, 0, 0},
		{20, -1, 0, 0},
		{PDFMaxSourceEdge + 1, 1, 0, 0},
		{1, PDFMaxSourceEdge + 1, 0, 0},
		{math.NaN(), 30, 0, 0},
		{10, math.Inf(1), 0, 0},
	} {
		w, h, err := pdfRasterDimensions(test.w, test.h)
		wantErr := test.width == 0
		if w != test.width || h != test.height || (err != nil) != wantErr {
			t.Errorf("dimensions for %v x %v = %d x %d, %v", test.w, test.h, w, h, err)
		}
	}
}

func TestReadPDFRaster(t *testing.T) {
	for _, size := range []uint64{0, pdfPNGBytes + 1} {
		if _, err := readPDFRaster(size, func([]byte) error {
			t.Fatal("attempted to read a raster with an out-of-bounds size")
			return nil
		}); err == nil {
			t.Fatalf("accepted %d raster bytes", size)
		}
	}
	readErr := errors.New("test raster read")
	if _, err := readPDFRaster(1, func([]byte) error { return readErr }); !errors.Is(err, readErr) {
		t.Fatalf("lost raster read error: %v", err)
	}
	fromBytes := func(source []byte) (image.Image, error) {
		return readPDFRaster(uint64(len(source)), func(data []byte) error {
			copy(data, source)
			return nil
		})
	}
	if _, err := fromBytes([]byte("not PNG")); err == nil || !strings.Contains(err.Error(), "invalid PDF bitmap") {
		t.Fatalf("invalid PNG header: %v", err)
	}
	for _, size := range []image.Point{{X: 3, Y: 2}, {X: PDFMaxPixelEdge, Y: 1}, {X: PDFMaxPixelEdge + 1, Y: 1}, {X: 1, Y: PDFMaxPixelEdge + 1}} {
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewRGBA(image.Rectangle{Max: size})); err != nil {
			t.Fatal(err)
		}
		bitmap, err := fromBytes(data.Bytes())
		if size.X > PDFMaxPixelEdge || size.Y > PDFMaxPixelEdge {
			if err == nil || !strings.Contains(err.Error(), "dimensions") {
				t.Fatalf("accepted PNG dimensions %v: %v", size, err)
			}
		} else if err != nil || bitmap.Bounds().Size() != size {
			t.Fatalf("could not read PNG at %v: %v", size, err)
		}
	}
}

func TestWaitForPDF(t *testing.T) {
	noCancel := func() { t.Fatal("unexpected cancellation") }
	calls := 0
	if err := waitForPDF(t.Context(), func() (bool, error) {
		calls++
		return calls == 2, nil
	}, noCancel); err != nil || calls != 2 {
		t.Fatalf("wait did not poll through completion: calls=%d err=%v", calls, err)
	}
	statusErr := errors.New("test status read")
	if err := waitForPDF(t.Context(), func() (bool, error) { return false, statusErr }, noCancel); err != statusErr {
		t.Fatalf("lost status error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := 0
	finished := make(chan error, 1)
	go func() {
		polls := 0
		finished <- waitForPDF(ctx, func() (bool, error) {
			polls++
			cancel()
			return polls == 3, nil
		}, func() { canceled++ })
	}()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) || canceled != 1 {
			t.Fatalf("wait did not cancel operation once: count=%d err=%v", canceled, err)
		}
	case <-time.After(time.Second):
		t.Fatal("wait ignored a canceled context")
	}
}
