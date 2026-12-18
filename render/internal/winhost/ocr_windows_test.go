//gofastr:test-reads examples/gallery/gallery/testdata/ocr.png

package winhost

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
)

func TestWindowsOCR(t *testing.T) {
	if !OCRAvailable() {
		t.Skip("Windows OCR or an installed profile language is unavailable")
	}
	data, err := os.ReadFile("../../../examples/gallery/gallery/testdata/ocr.png")
	if err != nil {
		t.Fatal(err)
	}
	source := ocr.Request{Operation: ocr.Recognize, Image: files.Document{Name: "sample.png", MediaType: "image/png", Data: data}}
	result, err := RecognizeText(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("recognized %q", result.Text)
	if !strings.EqualFold(strings.TrimSpace(result.Text), "SAMPLE TEXT") {
		t.Fatalf("unexpected sample text %q", result.Text)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if result, err := RecognizeText(ctx, source); !errors.Is(err, context.Canceled) || result.Text != "" {
		t.Fatalf("cancelled recognition returned %+v, %v", result, err)
	}
}
