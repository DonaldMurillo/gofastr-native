package webview

import (
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestApplyScreenThemeAttrsRejectsMalformedHex(t *testing.T) {
	attrs := map[string]string{}
	applyScreenThemeAttrs(&nativeui.ScreenTheme{
		Background: &nativeui.Fill{SolidHex: "#0b0e14zz"},
		AccentHex:  "#6366f1;color:red",
	}, attrs)
	if attrs["data-gfw-themed"] != "true" {
		t.Fatalf("data-gfw-themed = %q, want true", attrs["data-gfw-themed"])
	}
	if got := attrs["data-gfw-vstyle"]; strings.Contains(got, "--gfw-accent") || strings.Contains(got, "color:red") || strings.Contains(got, "--color-bg") {
		t.Fatalf("malformed hex leaked into data-gfw-vstyle: %q", got)
	}
}
