package android

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
)

func parseJavaIntExpr(t *testing.T, source, name string) int {
	t.Helper()
	re := regexp.MustCompile(`(?m)^\s*static\s+final\s+(?:int|long)\s+` + regexp.QuoteMeta(name) + `\s*=\s*([^;]+);`)
	match := re.FindStringSubmatch(source)
	if len(match) != 2 {
		t.Fatalf("missing Java constant %s", name)
	}
	expr := strings.TrimSpace(strings.ReplaceAll(match[1], "_", ""))
	expr = strings.TrimSuffix(expr, "L")
	if left, right, ok := strings.Cut(expr, "<<"); ok {
		a, err := strconv.Atoi(strings.TrimSpace(left))
		if err != nil {
			t.Fatalf("parse %s left operand %q: %v", name, expr, err)
		}
		b, err := strconv.Atoi(strings.TrimSpace(right))
		if err != nil {
			t.Fatalf("parse %s right operand %q: %v", name, expr, err)
		}
		return a << b
	}
	val, err := strconv.Atoi(expr)
	if err != nil {
		t.Fatalf("parse %s expression %q: %v", name, expr, err)
	}
	return val
}

// TestAndroidPDFBoundsMatchSharedGoPolicy runs on every OS (including Linux CI)
// to keep PdfPreview.java and PdfPrint.java limits aligned with shared Go policy.
func TestAndroidPDFBoundsMatchSharedGoPolicy(t *testing.T) {
	previewSrc, err := Sources.ReadFile("PdfPreview.java")
	if err != nil {
		t.Fatal(err)
	}
	printSrc, err := Sources.ReadFile("PdfPrint.java")
	if err != nil {
		t.Fatal(err)
	}
	preview := string(previewSrc)
	printer := string(printSrc)

	wantTimeoutMs := int(winhost.PDFRenderTimeout / time.Millisecond)

	for name, want := range map[string]int{
		"MAX_BYTES":          files.MaxBytes,
		"MAX_PAGES":          1000,
		"MAX_PAGE_POINTS":    winhost.PDFMaxSourceEdge,
		"MAX_RENDER_EDGE":    winhost.PDFMaxPixelEdge,
		"DEFAULT_TIMEOUT_MS": wantTimeoutMs,
	} {
		if got := parseJavaIntExpr(t, preview, name); got != want {
			t.Errorf("PdfPreview.%s = %d, want %d (shared Go policy)", name, got, want)
		}
	}

	for name, want := range map[string]int{
		"MAX_PDF_BYTES":    files.MaxBytes,
		"MAX_PAGES":        winhost.PrintPageLimit,
		"PRINT_TIMEOUT_MS": wantTimeoutMs,
	} {
		if got := parseJavaIntExpr(t, printer, name); got != want {
			t.Errorf("PdfPrint.%s = %d, want %d (shared Go policy)", name, got, want)
		}
	}
}
