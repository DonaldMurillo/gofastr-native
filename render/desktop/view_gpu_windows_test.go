package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/hajimehoshi/ebiten/v2"
)

// testDirectXView runs a composable view in a real DirectX window: it reads
// back a solid box, a gradient, a turned box, a filled vector and text
// from the back buffer, then presses a view button through the window's
// input path.
func testDirectXView() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var calls []string
	turned := sized(nativeui.Box().WithID("turned").WithStyle(nativeui.ViewStyle{Background: nativeui.Solid("#22CC44")}), 60, 60)
	turned.Style.RotationDeg = 45
	root := nativeui.VStack(10,
		sized(nativeui.Box().WithID("solid").WithStyle(nativeui.ViewStyle{Background: nativeui.Solid("#DD3311")}), 120, 60),
		sized(nativeui.Box().WithID("ramp").WithStyle(nativeui.ViewStyle{Background: nativeui.LinearGradientFill(90,
			nativeui.ColorStop{ColorHex: "#000000"}, nativeui.ColorStop{ColorHex: "#FFFFFF", Location: 1})}), 200, 40),
		turned,
		nativeui.VectorNode("M 2 2 L 22 2 L 22 22 L 2 22 Z", "#1144EE", 0, 48).WithID("vector"),
		nativeui.TextNode("MMMM", &nativeui.TextStyle{Size: 32, Weight: "bold", ColorHex: "#FFFF00"}).WithID("text"),
		nativeui.ButtonNode("Press", "press", nil).WithID("press"),
	).WithStyle(nativeui.ViewStyle{Padding: nativeui.UniformPadding(20)})
	root.Align = "leading"
	content := viewContent{root: &root, label: "View graphics test",
		dispatch: func(action string, _ map[string]string) { calls = append(calls, action) }}
	window, err := newGPUWindow(ctx, func() View {
		return View{Title: "View graphics test", Content: viewHostNode("view", content)}
	})
	if err != nil {
		return err
	}
	var failure error
	frames := 0
	fail := func(format string, args ...any) {
		if failure == nil {
			failure = fmt.Errorf(format, args...)
		}
		cancel()
	}
	game := &gpuTestGame{gpuWindow: window, afterDraw: func(screen *ebiten.Image) {
		frames++
		if frames < 3 || failure != nil || ctx.Err() != nil {
			return
		}
		var info ebiten.DebugInfo
		ebiten.ReadDebugInfo(&info)
		if info.GraphicsLibrary != ebiten.GraphicsLibraryDirectX {
			fail("expected DirectX, got %v", info.GraphicsLibrary)
			return
		}
		item, ok := window.scene.find("view")
		if !ok || item.state.view == nil {
			fail("the view was not laid out")
			return
		}
		host := item.state.view
		atHost := func(p viewPoint) color.RGBA {
			px := window.deviceScale.pixel(float64(item.box.Min.X)+p.X, float64(item.box.Min.Y)+p.Y)
			return color.RGBAModel.Convert(screen.At(px.X, px.Y)).(color.RGBA)
		}
		at := func(key string, fx, fy float64) color.RGBA {
			it := host.items[key]
			p := host.visualsAt(host.now())[it.index].m.apply(viewPoint{it.frame.W * fx, it.frame.H * fy})
			return atHost(p)
		}
		if got := at("#solid", 0.5, 0.5); got != (color.RGBA{0xDD, 0x33, 0x11, 255}) {
			fail("solid box = %v", got)
			return
		}
		if left, right := at("#ramp", 0.05, 0.5), at("#ramp", 0.95, 0.5); left.R > 40 || right.R < 215 {
			fail("gradient runs %v to %v", left, right)
			return
		}
		if got := at("#turned", 0.5, 0.5); got.G < 190 || got.R > 60 {
			fail("turned box center = %v", got)
			return
		}
		// The unturned box's corner lies outside the turned square.
		turnedItem := host.items["#turned"]
		middle := host.visualsAt(host.now())[turnedItem.index].m.apply(viewPoint{30, 30})
		if got := atHost(viewPoint{middle.X - 27, middle.Y - 27}); got.G > 150 && got.R < 60 {
			fail("the turned box still covers its corner: %v", got)
			return
		}
		if got := at("#vector", 0.5, 0.5); got.B < 220 || got.R > 40 {
			fail("vector center = %v", got)
			return
		}
		yellow := 0
		for x := 0.05; x < 1; x += 0.05 {
			for y := 0.1; y < 1; y += 0.1 {
				if c := at("#text", x, y); c.R > 200 && c.G > 200 && c.B < 80 {
					yellow++
				}
			}
		}
		if yellow < 5 {
			fail("the text drew %d yellow samples", yellow)
			return
		}
		press := host.items["#press"]
		p := host.visualsAt(host.now())[press.index].m.apply(viewPoint{press.frame.W / 2, press.frame.H / 2})
		point := item.box.Min.Add(image.Pt(int(p.X), int(p.Y)))
		window.button(point, true, true)
		window.button(point, false, false)
		if len(calls) != 1 || calls[0] != "press" {
			fail("the button press ran %v", calls)
			return
		}
		cancel()
	}}
	if err := runGPUWindow(window, nil, game); err != nil {
		return err
	}
	if failure != nil {
		return failure
	}
	if frames < 3 {
		return errors.New("the view window drew fewer than three frames")
	}
	return nil
}
