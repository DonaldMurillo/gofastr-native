package desktop

import (
	"image"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestProgressGPUPublishesReadOnlyRange(t *testing.T) {
	progress := &nativeui.Progress{Label: "Files copied", Max: 8}
	pane := nativeframe.PaneView{Key: "progress-screen", Progress: progress}
	key := "pane0-progress:" + pane.Key
	window := &screens{}
	var scene scene
	var structure uint64
	check := func(value int32) {
		t.Helper()
		progress.Value = value
		if err := scene.set(VStack(8, window.bodyNodes(pane, false, false)...)); err != nil {
			t.Fatal(err)
		}
		scene.layout(image.Pt(800, 600))
		node, found := scene.find(key)
		got, valid := node.node.value.(nativeui.Progress)
		if !found || node.node.kind != progressNode || !valid || got != *progress {
			t.Fatalf("progress node = %+v", node.node)
		}
		snapshot := scene.accSnapshot()
		item := accFind(t, snapshot, key, -1)
		if item.Role != accProgressRole || item.Name != progress.Label || !item.ReadOnly || !item.Enabled || item.Focusable || item.Focused ||
			item.Min != 0 || item.Max != 8 || item.RangeValue != float64(value) {
			t.Fatalf("accessibility range = %+v", item)
		}
		if value == 0 {
			structure = snapshot.Structure
		} else if snapshot.Structure != structure {
			t.Fatal("progress update changed the accessibility tree structure")
		}
	}
	check(0)
	check(1)
	check(8)
}
