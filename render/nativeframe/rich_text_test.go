package nativeframe

import (
	"maps"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestRichTextReloadKeepsPaneKey(t *testing.T) {
	app := App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: func() string { return "/gallery/rich-text" }, Command: gallerynative.Command}
	renderer := testRenderer
	renderer.Capabilities = maps.Clone(renderer.Capabilities)
	renderer.Capabilities[nativeui.CapabilityRichText] = nativeui.SupportAvailable
	c := NewController(renderer, app, &recorder{}, inline)
	t.Cleanup(func() { _ = c.Shutdown() })
	c.Start(t.TempDir())
	before := c.Frame(false).Panes[0]
	if len(before.RichText) == 0 || !before.RichText[0].Bold || !strings.Contains(before.RichText.PlainText(), "10 a.m. to 4 p.m.") {
		t.Fatalf("initial pane = %+v", before)
	}
	c.Action(0, "update")
	after := c.Frame(false).Panes[0]
	if after.Key != before.Key || c.Depth() != 1 || len(after.RichText) == 0 ||
		!strings.Contains(after.RichText.PlainText(), "Noon to 6 p.m.") {
		t.Fatalf("after the reload: pane = %+v, depth = %d, want key %q", after, c.Depth(), before.Key)
	}
}
