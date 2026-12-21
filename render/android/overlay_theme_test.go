package android_test

import (
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestOverlayPanelFollowsScreenTheme(t *testing.T) {
	t.Parallel()
	source, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	surface := javaSectionBetween(t, string(source), "        private int surfaceColor() {", "        void setOpen(")
	theme := strings.Index(surface, "themeCanvasColor(currentTheme)")
	system := strings.Index(surface, "android.R.attr.colorBackground")
	if theme < 0 || system < 0 || theme > system {
		t.Errorf("an unstyled overlay panel must take the screen theme's canvas before the system background:\n%s", surface)
	}
}
