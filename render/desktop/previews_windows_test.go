package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

func testDirectXPreviews() error {
	dir, err := os.MkdirTemp("", "gofastr-attachment-test-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	app, err := previewFixture(true)
	if err != nil {
		return err
	}
	w := newScreens(app, dir, func(work func() func()) { work()() }, nil, nil)
	w.view()
	defer w.controller.Shutdown()
	w.controller.OpenRow(0, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	window, err := newGPUWindow(ctx, w.view)
	if err != nil {
		return err
	}
	const thumb = "pane1-media/component/files/image/park"
	const detail = "pane2-media/component/files/image/park"
	var failure error
	step := 0
	game := &gpuTestGame{gpuWindow: window, afterDraw: func(screen *ebiten.Image) {
		var info ebiten.DebugInfo
		ebiten.ReadDebugInfo(&info)
		if info.GraphicsLibrary != ebiten.GraphicsLibraryDirectX {
			failure = fmt.Errorf("expected DirectX, got %v", info.GraphicsLibrary)
			cancel()
			return
		}
		key := thumb
		if step == 1 {
			key = detail
		}
		item, found := window.scene.find(key)
		if !found {
			failure = fmt.Errorf("preview %s is missing", key)
			cancel()
			return
		}
		point := image.Pt(item.box.Min.X+item.box.Dx()/2, item.box.Min.Y+(item.box.Dy()-28)/2)
		pixel := window.deviceScale.pixel(float64(point.X), float64(point.Y))
		got := color.RGBAModel.Convert(screen.At(pixel.X, pixel.Y)).(color.RGBA)
		near := func(a, b uint8) bool { return math.Abs(float64(a)-float64(b)) <= 4 }
		if !near(got.R, previewInk.R) || !near(got.G, previewInk.G) || !near(got.B, previewInk.B) {
			failure = fmt.Errorf("preview %s pixel is %v, want %v", key, got, previewInk)
			cancel()
			return
		}
		switch step {
		case 0:
			// Click the edge of the full-height photo control.
			window.click(image.Pt(item.box.Min.X+10, item.box.Max.Y-5))
		case 1:
			found := false
			for _, el := range window.scene.accSnapshot().Elements {
				if el.Key == detail {
					found = el.Name == "A green park" && accControlType(el.Role) == accCtlImage && !el.Focusable
					break
				}
			}
			if !found {
				failure = errors.New("the detail image was not exposed as a named, noninteractive image")
				cancel()
				return
			}
			window.handleKeys(keyEvents{escape: true})
		case 2:
			if window.scene.focus != thumb || len(window.previews.items) != 1 {
				failure = fmt.Errorf("closing preview left focus %q and %d textures", window.scene.focus, len(window.previews.items))
			}
			cancel()
		}
		step++
	}}
	if err := runGPUWindow(window, w.updates, game); err != nil {
		return err
	}
	if failure != nil {
		return failure
	}
	if step < 3 {
		return errors.New("the attachment fixture did not finish")
	}
	return nil
}
