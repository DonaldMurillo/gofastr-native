// Package renderertest checks the shared screen contract against the
// capabilities declared by each native frame adapter, without opening a window.
package renderertest

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func Check(t *testing.T, r nativeframe.Renderer) {
	t.Helper()
	for _, capability := range []nativeui.Capability{nativeui.CapabilityNavigation, nativeui.CapabilityEditor, nativeui.CapabilityDrafts, nativeui.CapabilityPresentation} {
		if r.Capabilities[capability] != nativeui.SupportAvailable {
			t.Errorf("%s missing %s", r.Name, capability)
		}
	}
	pane := r.MapScreen(nativeui.Screen{Title: "Inbox", List: &nativeui.List{Rows: []nativeui.Row{
		{Title: "Readable", Destination: "/item", Subtitle: "Body", Metadata: "Today"},
		{Title: "Disabled", Destination: "/item", Disabled: true},
		{Title: "Heading"},
	}}})
	if pane.List == nil || len(pane.List.Rows) != 3 {
		t.Fatalf("%s missing list: %+v", r.Name, pane)
	}
	rows := pane.List.Rows
	if pane.Heading != "Inbox" || !rows[0].Enabled || rows[0].Detail != "Body · Today" || rows[1].Enabled || rows[2].Enabled {
		t.Errorf("%s lost row labels or action availability: %+v", r.Name, rows)
	}
	empty := r.MapScreen(nativeui.Screen{Title: "Inbox", List: &nativeui.List{Empty: "No mail"}})
	if empty.List == nil || empty.List.Empty != "No mail" {
		t.Errorf("%s lost empty-state text", r.Name)
	}
	editor := r.MapScreen(nativeui.Screen{Title: "Edit", Form: &nativeui.Form{Fields: []nativeui.Field{
		{Key: "name", Label: "Name", Kind: "text", Value: "Ada", Required: true},
	}}})
	if editor.Form == nil || len(editor.Form.Fields) != 1 || !editor.Form.Fields[0].Required || editor.Form.Fields[0].Value != "Ada" {
		t.Errorf("%s lost field state: %+v", r.Name, editor.Form)
	}
}
