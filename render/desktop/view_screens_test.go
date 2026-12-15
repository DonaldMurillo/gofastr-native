package desktop

import (
	"context"
	"image"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// viewScreensApp is a nativeui app whose root screen is a composable view:
// a count, a scroll area of buttons that add to it, and a detail button.
func viewScreensApp(t *testing.T) (nativeframe.App, *int) {
	t.Helper()
	var mu sync.Mutex
	count := 0
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			n := count
			mu.Unlock()
			var rows []nativeui.View
			for i := range 30 {
				rows = append(rows, nativeui.ButtonNode("Add "+strconv.Itoa(i), "add", map[string]string{"index": strconv.Itoa(i)}).WithID("add"+strconv.Itoa(i)))
			}
			root := nativeui.VStack(8,
				nativeui.TextNode("Count "+strconv.Itoa(n), nil).WithID("count"),
				nativeui.View{Kind: nativeui.ViewButton, ID: "more", Label: "More", Destination: "/detail"},
				nativeui.ScrollView("vertical", rows...).WithID("rows"),
			)
			return nativeui.Screen{Title: "Views", View: &root, Theme: &nativeui.ScreenTheme{AccentHex: "#FF8800"}}, nil
		}, Actions: map[string]nativeui.Handle{"add": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			mu.Lock()
			count++
			mu.Unlock()
			return nativeui.Result{}, nil
		}}},
		nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "More."}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	var runtime *nativeui.Runtime
	return nativeframe.App{Name: "Views", ID: "dev.example.views",
		Start: func(string) error {
			var err error
			runtime, err = nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			return err
		},
		Stop: func() error { return nil },
		Root: func() string { return "/" },
		Command: func(payload string) (string, error) {
			return runtime.CommandJSON(context.Background(), payload)
		},
	}, &count
}

func findViewItem(t *testing.T, s *scene) placedNode {
	t.Helper()
	for _, item := range s.items {
		if item.node.kind == viewNode {
			return item
		}
	}
	t.Fatal("no view on screen")
	return placedNode{}
}

func TestScreensDrawViewsAndPatchThemInPlace(t *testing.T) {
	app, count := viewScreensApp(t)
	h := &screensHarness{t: t}
	inline := func(work func() func()) { work()() }
	after := func(_ time.Duration, run func()) func() bool {
		h.timers = append(h.timers, run)
		return func() bool { return true }
	}
	h.w = newScreens(app, t.TempDir(), inline, after, nil, nil)
	h.refresh()
	item := findViewItem(t, &h.s)
	host := item.state.view
	if host == nil || host.items["#count"] == nil || host.items["#count"].view.Text != "Count 0" {
		t.Fatal("the view was not laid out")
	}
	if host.accent().key() != "ff8800ff" {
		t.Fatal("the screen theme did not reach the view")
	}
	before, _ := h.w.controller.State(0)
	// Scroll the list, then press a button deep in it.
	if !host.wheel(viewPoint{50, float64(item.box.Dy() - 20)}, 0, -3) {
		t.Fatal("the list did not scroll")
	}
	offset := host.nodeState("#rows").scrollY
	target := host.items["#add5"]
	visuals := host.visualsAt(host.now())
	p := visuals[target.index].m.apply(viewPoint{target.frame.W / 2, target.frame.H / 2})
	if !host.pointerDown(p, false) || !host.pointerUp(p, true) {
		t.Fatal("the scrolled button did not take the press")
	}
	h.refresh()
	after1, _ := h.w.controller.State(0)
	item = findViewItem(t, &h.s)
	if *count != 1 || item.state.view != host || host.items["#count"].view.Text != "Count 1" {
		t.Fatalf("count %d, same host %v, text %q, alerts %v", *count, item.state.view == host, host.items["#count"].view.Text, h.w.alerts)
	}
	if after1.Instance != before.Instance {
		t.Fatal("the action opened the screen again instead of patching it")
	}
	if host.nodeState("#rows").scrollY != offset {
		t.Fatalf("the patch moved the list from %v to %v", offset, host.nodeState("#rows").scrollY)
	}
	// The destination button pushes the detail screen.
	more := host.items["#more"]
	visuals = host.visualsAt(host.now())
	p = visuals[more.index].m.apply(viewPoint{more.frame.W / 2, more.frame.H / 2})
	host.pointerDown(p, false)
	host.pointerUp(p, true)
	h.refresh()
	if h.w.controller.Depth() != 2 {
		t.Fatalf("depth %d after the destination", h.w.controller.Depth())
	}
}

func TestScreensMountMediaComponentsInViewSlots(t *testing.T) {
	root := nativeui.VStack(8, nativeui.TextNode("Files", nil), nativeui.SlotNode("files").WithID("slot"), nativeui.SlotNode("other"))
	pane := nativeframe.PaneView{Key: "1", View: &root, Media: []nativeframe.MediaView{
		{Key: "component/files", Files: []nativeframe.MediaFileView{{Key: "component/files/file/a", Name: "a.txt", Detail: "Text"}}},
		{Key: "screen", Files: []nativeframe.MediaFileView{{Key: "screen/file/b", Name: "b.txt"}}},
	}}
	w := &screens{}
	node := w.viewNode(pane, false)
	content := node.value.(viewContent)
	if len(node.children) != 1 || content.slots["files"] != 0 {
		t.Fatalf("slots %v, children %d", content.slots, len(node.children))
	}
	if _, mounted := content.slots["other"]; mounted {
		t.Fatal("a slot without a renderable component got a node")
	}
	media := w.mediaNodes(pane)
	if len(media) != 1 || media[0].card.title != "b.txt" {
		t.Fatalf("media below the view: %+v", media)
	}
	var s scene
	if err := s.set(VStack(0, node)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(400, 300))
	item := findViewItem(t, &s)
	frames := item.state.view.slotFrames(time.Now())
	slot, ok := frames["files"]
	if !ok {
		t.Fatal("the slot has no frame")
	}
	card, found := s.find(paneKey(pane) + "-media/component/files/file/a")
	want := viewPixels(item.box.Min, slot.box)
	if !found || card.box.Min != want.Min || card.box.Dy() != 58 || card.scroll != item.node.key {
		t.Fatalf("mounted card %+v, want at %v", card.box, want)
	}
	if slot.box.H != 58 {
		t.Fatalf("slot height %v, want the card's", slot.box.H)
	}
}
