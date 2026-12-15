//go:build windows || darwin || linux

package desktop

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/hajimehoshi/ebiten/v2"
)

func TestGPUViewControlsTakeKeysAndReachAssistiveTechnology(t *testing.T) {
	k := useTestKeyboard(t)
	field := nativeui.TextInputNode("Name", "", "Your name", "save", nil).WithID("name")
	slider := nativeui.SliderNode("Volume", 2, 0, 10, 1, "vol", nil).WithID("vol")
	picker := nativeui.PickerNode("Size", []nativeui.ViewPickerOption{{Value: "s", Label: "Small"}, {Value: "l", Label: "Large"}}, "s", "menu", "size", nil).WithID("size")
	pin := nativeui.TextInputNode("PIN", "1234", "", "", nil).WithID("pin")
	pin.Secure = true
	root := nativeui.VStack(8, field, slider, picker, pin)
	w, _, calls := viewWindow(t, root)
	w.scene.request("before")
	w.handleKeys(keyEvents{tab: true})
	item, _ := w.scene.find("view")
	host := item.state.view
	if host.focus != "#name" {
		t.Fatalf("Tab into the view: %q", host.focus)
	}
	k.chars = []rune("Ada")
	if !w.viewTextKeys(0) {
		t.Fatal("typing into the focused field was not taken")
	}
	k.chars, k.key, k.pressed = nil, ebiten.KeyEnter, true
	w.viewTextKeys(0)
	if len(*calls) != 1 || (*calls)[0].action != "save" || (*calls)[0].values["value"] != "Ada" {
		t.Fatalf("Return: %+v", *calls)
	}
	k.pressed = false
	if w.viewTextKeys(0) {
		t.Fatal("a frame with no keys was taken, so Tab could not leave the field")
	}
	w.handleKeys(keyEvents{tab: true})
	if host.focus != "#vol" {
		t.Fatalf("Tab to the slider: %q", host.focus)
	}
	w.handleKeys(keyEvents{right: true})
	if len(*calls) != 2 || (*calls)[1].values["value"] != "3" || host.focus != "#vol" {
		t.Fatalf("Right on the slider: %+v, focus %q", *calls, host.focus)
	}

	snap := w.scene.accSnapshot()
	find := func(name string) *accElement {
		for i := range snap.Elements {
			if snap.Elements[i].Name == name {
				return &snap.Elements[i]
			}
		}
		t.Fatalf("no element %q", name)
		return nil
	}
	if e := find("Name"); e.Role != accInputRole || e.Value != "Ada" || !e.Focusable {
		t.Errorf("field %+v", e)
	}
	if e := find("Volume"); e.Role != accSliderRole || e.Max != 10 || e.RangeValue != 3 || !e.Focused {
		t.Errorf("slider %+v", e)
	}
	if e := find("Size"); e.Role != accComboRole || e.Value != "Small" {
		t.Errorf("picker %+v", e)
	}
	if e := find("PIN"); !e.Password || e.Value != "" {
		t.Errorf("secure field %+v", e)
	}
	w.accDefaultActions().SetRange(find("Volume").Key, 7)
	if len(*calls) != 3 || (*calls)[2].values["value"] != "7" {
		t.Fatalf("SetRange: %+v", *calls)
	}
	w.accDefaultActions().SetText(find("Name").Key, "Grace")
	if _, e := host.focusedEdit(); e == nil || e.value != "Grace" {
		t.Fatalf("SetText left %+v", e)
	}
	w.accDefaultActions().Invoke(find("Size").Key)
	if host.menu != "#size" {
		t.Fatal("Invoke opens a menu picker")
	}
	w.handleKeys(keyEvents{down: true})
	w.handleKeys(keyEvents{enter: true})
	if len(*calls) != 4 || (*calls)[3].action != "size" || (*calls)[3].values["value"] != "l" {
		t.Fatalf("menu keys: %+v", *calls)
	}
}

func TestGPUViewOverlayTakesFocusAndEscape(t *testing.T) {
	root := nativeui.VStack(8,
		nativeui.ButtonNode("Open", "open", nil).WithID("open"),
		nativeui.OverlayNode(true, "center", "close", nativeui.ButtonNode("Done", "done", nil).WithID("done")).WithID("dlg"),
	)
	w, clock, calls := viewWindow(t, root)
	w.scene.request("before")
	w.viewTick(clock.now())
	item, _ := w.scene.find("view")
	if w.scene.focus != "view" || item.state.view.focus != "#done" {
		t.Fatalf("an open overlay takes the window's focus: %q %q", w.scene.focus, item.state.view.focus)
	}
	w.handleKeys(keyEvents{escape: true})
	if len(*calls) != 1 || (*calls)[0].action != "close" {
		t.Fatalf("Escape: %+v", *calls)
	}
}
