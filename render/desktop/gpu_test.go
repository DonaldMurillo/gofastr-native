//go:build windows || darwin || linux

package desktop

import (
	"image"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

type gpuTestGame struct {
	*gpuWindow
	beforeDraw func()
	afterDraw  func(*ebiten.Image)
}

func (g *gpuTestGame) Draw(screen *ebiten.Image) {
	if g.beforeDraw != nil {
		g.beforeDraw()
	}
	g.gpuWindow.Draw(screen)
	g.afterDraw(screen)
}

func TestFractionalDPIPaintsAndHitsSamePixels(t *testing.T) {
	for _, scale := range []dpiScale{1, 1.25, 1.5, 2} {
		for x := 0; x < 10; x++ {
			box := image.Rect(x, 1, x+1, 2)
			pixels := scale.rect(box)
			for px := pixels.Min.X; px < pixels.Max.X; px++ {
				if got := scale.logicalPoint(float64(px), float64(pixels.Min.Y)); got != box.Min {
					t.Fatalf("scale %v: physical column %d maps to %v, want %v", scale, px, got, box.Min)
				}
			}
		}
	}
}

func TestGPUCompositionRoutesInputByNode(t *testing.T) {
	first, second, presses := 0, 0, 0
	enabled := false
	view := func() View {
		return View{Title: "Route input", Content: VStack(8,
			HStack(8,
				SelectBox("first", Choice{
					Options: []string{"All", "Error"}, Selected: first,
					Change: func(value int) { first = value },
				}),
				SelectBox("second", Choice{
					Options: []string{"Both", "Active"}, Selected: second,
					Change: func(value int) { second = value },
				}),
			).Height(34),
			PushButton("save", Button{Label: "Save", Press: func() { presses++ }}).Width(100),
			Switch("setting", Toggle{Label: "Enable", Checked: enabled, Change: func(value bool) { enabled = value }}),
		).Padding(10)}
	}
	window, err := newGPUWindow(t.Context(), view)
	if err != nil {
		t.Fatal(err)
	}
	window.scene.layout(image.Pt(720, 400))
	clickCenter := func(box image.Rectangle) { window.click(box.Min.Add(box.Size().Div(2))) }
	choice, _ := window.scene.find("second")
	clickCenter(choice.controlBox())
	if window.openChoice != "second" || window.scene.focus != "second" {
		t.Fatal("the second select box did not receive focus")
	}
	clickCenter(choice.optionBox(1))
	if first != 0 || second != 1 || window.openChoice != "" || presses != 0 {
		t.Fatal("the choice was routed to the wrong control or leaked to the button")
	}
	button, _ := window.scene.find("save")
	clickCenter(button.controlBox())
	if presses != 1 || window.scene.focus != "save" {
		t.Fatal("the button did not receive the click")
	}
	toggle, _ := window.scene.find("setting")
	clickCenter(toggle.controlBox())
	if !enabled || window.scene.focus != "setting" {
		t.Fatal("the switch did not receive the click")
	}
}
