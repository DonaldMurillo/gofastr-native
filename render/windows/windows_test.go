package windows

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestGlyphsCoverEveryIcon(t *testing.T) {
	for _, icon := range []nativeui.Icon{nativeui.IconAdd, nativeui.IconCompose, nativeui.IconInfo, nativeui.IconShare, nativeui.IconFile, nativeui.IconPhoto,
		nativeui.IconAudio, nativeui.IconNotes, nativeui.IconSettings, nativeui.IconRefresh, nativeui.IconDevice, nativeui.IconBuild} {
		if glyph := Glyphs[icon]; glyph < 0xe000 || glyph > 0xf8ff {
			t.Errorf("%s: glyph %#x is not in the private use area icon fonts use", icon, glyph)
		}
	}
}

func TestRendererAdvertises(t *testing.T) {
	if renderer.Name != "win32" {
		t.Errorf("name %q", renderer.Name)
	}
	for _, capability := range []nativeui.Capability{nativeui.CapabilityNavigation, nativeui.CapabilityEditor, nativeui.CapabilityDrafts, nativeui.CapabilityAnnouncement,
		nativeui.CapabilityPresentation, nativeui.CapabilitySheets, nativeui.CapabilityLive} {
		if renderer.Capabilities[capability] != nativeui.SupportAvailable {
			t.Errorf("%s is not advertised", capability)
		}
	}
}
