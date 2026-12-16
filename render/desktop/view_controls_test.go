package desktop

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// viewTestPNG is a 2 by 1 PNG: an opaque black pixel and a clear one.
const viewTestPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAIAAAABCAYAAAD0In+KAAAAD0lEQVR4nGNgYGD4D8QMAAUEAQCwBUiSAAAAAElFTkSuQmCC"

func TestViewGridPlacesColumnsAndAdaptsToWidth(t *testing.T) {
	cell := func(id string) nativeui.View { return sized(nativeui.Box().WithID(id), 0, 30) }
	grid := nativeui.GridNode(3, 10, cell("a"), cell("b"), cell("c"), cell("d")).WithID("grid")
	vh := newViewHarness(t, nativeui.VStack(0, grid), 320, 400)
	// Three columns of (320-20)/3 = 100 with 10 between, rows 30 high and 10 apart.
	for key, want := range map[string]viewRect{
		"#a": {0, 0, 100, 30}, "#b": {110, 0, 100, 30}, "#c": {220, 0, 100, 30}, "#d": {0, 40, 100, 30},
	} {
		if got := vh.abs(key); !rectNear(got, want) {
			t.Errorf("%s at %+v, want %+v", key, got, want)
		}
	}
	if h := vh.item("#grid").frame.H; !viewNear(h, 70) {
		t.Errorf("grid height %v, want 70", h)
	}
	adaptive := nativeui.AdaptiveGridNode(90, 8, cell("a"), cell("b"), cell("c"), cell("d"), cell("e")).WithID("grid")
	adaptive.ColumnSpacing = 4
	vh.set(nativeui.VStack(0, adaptive), 300, 400)
	// (300+4)/(90+4) fits three columns of (300-8)/3 wide.
	if got := vh.abs("#d"); !rectNear(got, viewRect{0, 38, 292.0 / 3, 30}) {
		t.Errorf("adaptive #d at %+v", got)
	}
	vh.set(nativeui.VStack(0, adaptive), 200, 400)
	if got := vh.abs("#c"); !viewNear(got.X, 0) || !viewNear(got.Y, 38) {
		t.Errorf("a narrower grid keeps two columns: #c at %+v", got)
	}
}

func TestViewAspectRatioAndFractionsSizeNodes(t *testing.T) {
	half := nativeui.Box().WithID("half").WithStyle(nativeui.ViewStyle{WidthFraction: 0.5, AspectRatio: 2})
	wide := nativeui.Box().WithID("wide").WithStyle(nativeui.ViewStyle{AspectRatio: 4})
	root := nativeui.VStack(0, half, wide)
	vh := newViewHarness(t, root, 400, 600)
	if got := vh.abs("#half"); !rectNear(got, viewRect{0, 0, 200, 100}) {
		t.Errorf("half-width 2:1 box at %+v", got)
	}
	if got := vh.abs("#wide"); !rectNear(got, viewRect{0, 100, 400, 100}) {
		t.Errorf("full-width 4:1 box at %+v", got)
	}
	row := nativeui.HStack(0, nativeui.Box().WithID("third").WithStyle(nativeui.ViewStyle{WidthFraction: 0.25}), sized(nativeui.Box().WithID("rest"), 50, 20))
	vh.set(nativeui.VStack(0, row), 400, 600)
	if got := vh.abs("#third"); !viewNear(got.W, 100) {
		t.Errorf("quarter-width child is %v wide", got.W)
	}
	circle := sized(nativeui.Box().WithID("dot"), 40, 40).WithStyle(nativeui.ViewStyle{Width: 40, Height: 40,
		Background: nativeui.Solid("#FF0000"), ClipShape: "circle"})
	vh.set(nativeui.VStack(0, circle), 400, 600)
	for _, op := range vh.host.paintOps(vh.clock.now(), false) {
		if op.key == "#dot" && op.kind == viewOpBox && !viewNear(op.box.radius, 20) {
			t.Errorf("a circle clip draws radius %v", op.box.radius)
		}
	}
}

func TestViewOverlayIsALayerThatTrapsFocusAndDismisses(t *testing.T) {
	under := nativeui.ButtonNode("Under", "under", nil).WithID("under")
	ok := nativeui.ButtonNode("OK", "ok", nil).WithID("ok")
	sheet := nativeui.OverlayNode(true, "sheet", "close", sized(nativeui.Box().WithID("body"), 0, 100), ok).WithID("sheet")
	root := nativeui.VStack(0, under, sheet, nativeui.TextNode("after", nil).WithID("after"))
	vh := newViewHarness(t, root, 400, 600)
	if got := vh.abs("#after"); !viewNear(got.Y, vh.abs("#under").H) {
		t.Errorf("an overlay takes no room in its stack: after at %+v", got)
	}
	layer := vh.item("#sheet")
	if !layer.layer || layer.index < vh.item("#after").index {
		t.Fatal("the overlay is not a layer drawn after the tree")
	}
	// The sheet's panel sits at the bottom, holding its children and padding.
	if p := layer.panel; !viewNear(p.Y+p.H, 600) || !viewNear(p.W, 400) || p.H < 100+32 {
		t.Errorf("sheet panel %+v", p)
	}
	if vh.host.focus != "#ok" || !vh.host.claimFocus {
		t.Errorf("opening moves the focus in: %q", vh.host.focus)
	}
	targets := vh.host.targets()
	if len(targets) != 1 || targets[0].key != "#ok" {
		t.Errorf("focus stays inside the open overlay: %v", len(targets))
	}
	// A press on the panel does nothing; on the scrim it dismisses; nothing
	// under the overlay takes a press.
	vh.tap(vh.center("#body"))
	vh.tap(vh.center("#under"))
	if len(vh.calls) != 1 || vh.calls[0].action != "close" {
		t.Fatalf("scrim and panel presses: %+v", vh.calls)
	}
	if handled, acted := vh.host.controlKey(viewKeyEscape); !handled || !acted || vh.calls[1].action != "close" {
		t.Fatalf("Escape: %+v", vh.calls)
	}
	// Closing in place hides the layer and returns the focus.
	vh.host.focus = "#ok"
	closed := root
	closed.Children = append([]nativeui.View(nil), root.Children...)
	closed.Children[1].Open = false
	vh.set(closed, 400, 600)
	if vh.host.visualsAt(vh.clock.now())[vh.item("#sheet").index].alpha != 0 {
		t.Error("a closed overlay still shows")
	}
	if vh.host.focus != "" && vh.host.focus != "#under" {
		t.Errorf("closing left the focus on %q", vh.host.focus)
	}
	if vh.tap(vh.center("#under")); vh.calls[len(vh.calls)-1].action != "under" {
		t.Errorf("a closed overlay still takes presses: %+v", vh.calls)
	}
	if handled, _ := vh.host.controlKey(viewKeyEscape); handled {
		t.Error("Escape with no open overlay was taken")
	}
}

func TestViewOverlayRestoresTheOpenersFocus(t *testing.T) {
	open := nativeui.ButtonNode("Open", "open", nil).WithID("open")
	view := func(shown bool) nativeui.View {
		return nativeui.VStack(0, open, nativeui.OverlayNode(shown, "center", "close", nativeui.ButtonNode("Done", "done", nil).WithID("done")).WithID("dlg"))
	}
	vh := newViewHarness(t, view(false), 400, 400)
	vh.host.focus = "#open"
	vh.set(view(true), 400, 400)
	if vh.host.focus != "#done" {
		t.Fatalf("open: focus %q", vh.host.focus)
	}
	p := vh.item("#dlg").panel
	if !viewNear(p.X, (400-p.W)/2) || !viewNear(p.Y, (400-p.H)/2) {
		t.Errorf("a center panel is centered: %+v", p)
	}
	vh.set(view(false), 400, 400)
	if vh.host.focus != "#open" {
		t.Fatalf("close: focus %q, want the opener", vh.host.focus)
	}
}

func TestViewTextInputEditsSubmitsAndSendsChangesAfterAPause(t *testing.T) {
	field := nativeui.TextInputNode("Name", "Ada", "Your name", "save", map[string]string{"form": "p"}).WithID("name")
	field.ChangeAction = "draft"
	field.MaxLength = 8
	vh := newViewHarness(t, nativeui.VStack(0, field), 300, 200)
	if !vh.host.pointerDown(vh.center("#name"), false) || vh.host.pointerUp(vh.center("#name"), true) {
		t.Fatal("a press on a field focuses it without an action")
	}
	if vh.host.focus != "#name" || !vh.host.editing() {
		t.Fatalf("focus %q", vh.host.focus)
	}
	_, e := vh.host.focusedEdit()
	e.caret = 3
	vh.host.typeText(" Lovelace")
	if e.value != "Ada Love" {
		t.Fatalf("MaxLength: %q", e.value)
	}
	vh.host.editKey(viewEditBackspace)
	vh.host.editKey(viewEditLeft)
	// A single-line field turns a line break into a space, within MaxLength.
	vh.host.typeText("\nx")
	if e.value != "Ada Lo v" || e.caret != 7 {
		t.Fatalf("value %q caret %d", e.value, e.caret)
	}
	if acted, _ := vh.host.tick(vh.clock.now()); acted || len(vh.calls) != 0 {
		t.Fatal("the change ran before a pause")
	}
	vh.clock.advance(viewChangeDelay)
	if acted, _ := vh.host.tick(vh.clock.now()); !acted || vh.calls[0].action != "draft" || vh.calls[0].values["value"] != e.value || vh.calls[0].values["form"] != "p" {
		t.Fatalf("change: %+v", vh.calls)
	}
	typed := e.value
	if _, acted := vh.host.editKey(viewEditEnter); !acted || vh.calls[1].action != "save" || vh.calls[1].values["value"] != typed {
		t.Fatalf("submit: %+v", vh.calls)
	}

	// A value from the app replaces the text once it is sent, but not text
	// the person is still typing in the focused field.
	vh.host.editKey(viewEditBackspace)
	server := field
	server.Value = "Grace"
	vh.set(nativeui.VStack(0, server), 300, 200)
	if _, e = vh.host.focusedEdit(); e.value != "Ada Lov" {
		t.Fatalf("a new value replaced unsent text: %q", e.value)
	}
	vh.host.editKey(viewEditSubmit)
	server.Value = "Hopper"
	vh.set(nativeui.VStack(0, server), 300, 200)
	if _, e = vh.host.focusedEdit(); e.value != "Hopper" {
		t.Fatalf("a new value after submit: %q", e.value)
	}
}

func TestViewMultilineAndSecureInputs(t *testing.T) {
	notes := nativeui.TextInputNode("Notes", "one", "", "send", nil).WithID("notes")
	notes.Multiline = true
	pin := nativeui.TextInputNode("PIN", "", "", "", nil).WithID("pin")
	pin.Secure = true
	vh := newViewHarness(t, nativeui.VStack(8, notes, pin), 300, 300)
	vh.host.focus = "#notes"
	_, e := vh.host.focusedEdit()
	vh.host.editKey(viewEditEnd)
	if _, acted := vh.host.editKey(viewEditEnter); acted {
		t.Fatal("Return in a multiline field submitted")
	}
	vh.host.typeText("two")
	vh.host.editKey(viewEditUp)
	if e.value != "one\ntwo" || e.caret != 3 {
		t.Fatalf("multiline: %q caret %d", e.value, e.caret)
	}
	if _, acted := vh.host.editKey(viewEditSubmit); !acted || vh.calls[0].values["value"] != "one\ntwo" {
		t.Fatalf("Control+Return submits: %+v", vh.calls)
	}
	vh.host.focus = "#pin"
	vh.host.typeText("1234")
	for _, op := range vh.host.paintOps(vh.clock.now(), true) {
		if op.key == "#pin" && op.kind == viewOpText && op.text.lines[0] != "••••" {
			t.Fatalf("a secure field shows %q", op.text.lines[0])
		}
	}
}

func TestViewSliderDragsSnapsAndTakesKeys(t *testing.T) {
	slider := sized(nativeui.SliderNode("Volume", 0.5, 0, 1, 0.25, "vol", map[string]string{"ch": "1"}).WithID("vol"), 218, 28)
	vh := newViewHarness(t, nativeui.VStack(0, slider), 300, 100)
	box := vh.abs("#vol")
	// The track runs from 9 to 209: 80% is 169, which snaps to 0.75.
	vh.host.pointerDown(viewPoint{box.X + 20, box.Y + 14}, false)
	vh.host.pointerMove(viewPoint{box.X + 169, box.Y + 14})
	if got := vh.host.sliderValue(vh.item("#vol")); got != 0.75 {
		t.Fatalf("dragged value %v", got)
	}
	if !vh.host.pointerUp(viewPoint{box.X + 169, box.Y + 14}, true) || vh.calls[0].action != "vol" ||
		vh.calls[0].values["value"] != "0.75" || vh.calls[0].values["ch"] != "1" {
		t.Fatalf("release: %+v", vh.calls)
	}
	if vh.host.focus != "#vol" {
		t.Fatal("a pressed slider takes the focus")
	}
	vh.set(nativeui.VStack(0, slider), 300, 100)
	if handled, acted := vh.host.controlKey(viewKeyRight); !handled || !acted || vh.calls[1].values["value"] != "0.75" {
		t.Fatalf("Right: %+v", vh.calls)
	}
	vh.host.controlKey(viewKeyEnd)
	if vh.calls[2].values["value"] != "1" {
		t.Fatalf("End: %+v", vh.calls)
	}
	if v := viewSnapSlider(&nativeui.View{Min: 0, Max: 1, Step: 0.1}, 0.30000000000000004); viewFormatNumber(v) != "0.3" {
		t.Fatalf("snap keeps float noise: %v", v)
	}
}

func TestViewPickersChooseByPressKeysAndMenu(t *testing.T) {
	options := []nativeui.ViewPickerOption{{Value: "d", Label: "Day"}, {Value: "w", Label: "Week"}, {Value: "m", Label: "Month"}}
	seg := sized(nativeui.PickerNode("Range", options, "w", "", "range", nil).WithID("seg"), 304, 32)
	menu := sized(nativeui.PickerNode("Size", options, "", "menu", "size", nil).WithID("menu"), 200, 32)
	vh := newViewHarness(t, nativeui.VStack(10, seg, menu), 400, 400)
	box := vh.abs("#seg")
	// Three segments of 100 from x 2.
	vh.tap(viewPoint{box.X + 250, box.Y + 16})
	if len(vh.calls) != 1 || vh.calls[0].values["value"] != "m" {
		t.Fatalf("segment press: %+v", vh.calls)
	}
	if vh.host.pickerSelected(vh.item("#seg")) != "m" {
		t.Fatal("the chosen segment does not show before the app answers")
	}
	vh.host.controlKey(viewKeyRight)
	if vh.calls[1].values["value"] != "d" {
		t.Fatalf("Right wraps: %+v", vh.calls)
	}
	vh.tap(vh.center("#menu"))
	if vh.host.menu != "#menu" || len(vh.calls) != 2 {
		t.Fatalf("a press opens the menu: %q", vh.host.menu)
	}
	_, list, ok := vh.host.menuBox(vh.host.visualsAt(vh.clock.now()))
	if !ok || list.Y < vh.abs("#menu").Y+32 {
		t.Fatalf("menu list %+v", list)
	}
	vh.tap(viewPoint{list.X + 20, list.Y + 4 + viewMenuRow*1.5})
	if vh.host.menu != "" || len(vh.calls) != 3 || vh.calls[2].action != "size" || vh.calls[2].values["value"] != "w" {
		t.Fatalf("menu choice: %+v", vh.calls)
	}
	vh.host.controlKey(viewKeyActivate)
	vh.host.controlKey(viewKeyDown)
	if handled, _ := vh.host.controlKey(viewKeyEscape); !handled || vh.host.menu != "" {
		t.Fatal("Escape closes the menu")
	}
}

func TestViewImageDecodesDataAndDrawsPlaceholders(t *testing.T) {
	w, h, ok := viewImageBounds(viewTestPNG)
	if !ok || w != 2 || h != 1 {
		t.Fatalf("decoded %dx%d %t", w, h, ok)
	}
	if _, _, ok := viewImageBounds("asset:logo"); ok {
		t.Fatal("an asset decodes on the desktop")
	}
	img := nativeui.ImageNode(viewTestPNG, "fill", "Dots").WithID("img")
	img.TintHex = "#FF0000"
	remote := nativeui.ImageNode("https://example.com/a.png", "", "").WithID("remote").WithStyle(nativeui.ViewStyle{Width: 20, Height: 20})
	vh := newViewHarness(t, nativeui.VStack(0, img, remote), 100, 100)
	if got := vh.abs("#img"); !viewNear(got.H, 1) {
		t.Errorf("an image's intrinsic height: %+v", got)
	}
	var tinted, placeholder bool
	for _, op := range vh.host.paintOps(vh.clock.now(), false) {
		if op.kind == viewOpImage && op.key == "#img" && op.image.tinted {
			tinted = true
		}
		if op.kind == viewOpImage && op.key == "#remote" && op.image.placeholder.A > 0 {
			placeholder = true
		}
	}
	if !tinted || !placeholder {
		t.Fatalf("image ops: tinted %t placeholder %t", tinted, placeholder)
	}
	bitmap := rasterViewImage(viewImageSpec{source: viewTestPNG, w: 2, h: 1, mode: "fill", tint: viewColor{1, 0, 0, 1}, tinted: true}, 1)
	if c := bitmap.RGBAAt(0, 0); c.R < 200 || c.A < 200 || c.G > 40 {
		t.Errorf("tinted opaque pixel %+v", c)
	}
	if c := bitmap.RGBAAt(1, 0); c.A > 40 {
		t.Errorf("tinted clear pixel %+v", c)
	}
	if bitmap.Bounds() != image.Rect(0, 0, 2, 1) {
		t.Errorf("bounds %v", bitmap.Bounds())
	}
}

// TestViewTextInputFitsTheSharedCases runs nativeui's shared text-input
// cases through typing and assistive-technology SetText.
func TestViewTextInputFitsTheSharedCases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "nativeui", "testdata", "text_input_fit.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		MaxBytes int `json:"maxBytes"`
		Cases    []struct {
			Name      string  `json:"name"`
			Existing  [][]any `json:"existing"`
			Insert    [][]any `json:"insert"`
			Multiline bool    `json:"multiline"`
			MaxLength int     `json:"maxLength"`
			Want      [][]any `json:"want"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.MaxBytes != nativeui.MaxTextInputBytes {
		t.Fatalf("fixture caps at %d bytes, nativeui at %d", fixture.MaxBytes, nativeui.MaxTextInputBytes)
	}
	expand := func(pieces [][]any) string {
		var out strings.Builder
		for _, piece := range pieces {
			out.WriteString(strings.Repeat(piece[0].(string), int(piece[1].(float64))))
		}
		return out.String()
	}
	for _, c := range fixture.Cases {
		existing, insert, want := expand(c.Existing), expand(c.Insert), expand(c.Want)
		field := nativeui.TextInputNode("Field", existing, "", "save", nil).WithID("field")
		field.Multiline, field.MaxLength = c.Multiline, c.MaxLength
		vh := newViewHarness(t, nativeui.VStack(0, field), 300, 200)
		vh.host.focus = "#field"
		_, e := vh.host.focusedEdit()
		e.caret = utf8.RuneCountInString(existing)
		vh.host.typeText(insert)
		if e.value != want {
			t.Errorf("%s: typed %q (%d bytes), want %q (%d bytes)", c.Name, e.value, len(e.value), want, len(want))
		}
		vh.host.setText(vh.item("#field"), existing+insert)
		if e.value != want {
			t.Errorf("%s: SetText %q (%d bytes), want %q (%d bytes)", c.Name, e.value, len(e.value), want, len(want))
		}
	}
}

// TestViewImageDecodeIsBounded feeds the desktop decoder images whose header
// is over the side cap and a source over the byte cap. Each must show the
// placeholder without a full decode.
func TestViewImageDecodeIsBounded(t *testing.T) {
	encode := func(w, h int, trailing int) string {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		buf.Write(make([]byte, trailing))
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	for _, size := range [][2]int{{viewMaxImageSide, 1}, {1, viewMaxImageSide}} {
		if w, h, ok := viewImageBounds(encode(size[0], size[1], 0)); !ok || w != size[0] || h != size[1] {
			t.Fatalf("an image at the side cap: %dx%d %t", w, h, ok)
		}
	}
	for _, size := range [][2]int{{viewMaxImageSide + 1, 1}, {1, viewMaxImageSide + 1}} {
		if w, h, ok := viewImageBounds(encode(size[0], size[1], 0)); ok {
			t.Fatalf("%dx%d decoded at %dx%d; the side cap must refuse it before decoding", size[0], size[1], w, h)
		}
	}
	// A valid image padded past the byte cap: the decoders would ignore the padding.
	small := encode(2, 2, 0)
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(small, "data:image/png;base64,"))
	if !strings.HasPrefix(small, "data:image/png;base64,") || len(raw) > 1024 {
		t.Fatal("test image")
	}
	if _, _, ok := viewImageBounds(encode(2, 2, viewMaxImageBytes-len(raw))); !ok {
		t.Fatal("a source at the byte cap must decode")
	}
	if _, _, ok := viewImageBounds(encode(2, 2, viewMaxImageBytes+64-len(raw))); ok {
		t.Fatal("a source over the byte cap decoded")
	}
}
