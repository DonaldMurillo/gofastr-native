//go:build darwin || linux

package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

// testGPUWorkspace opens a real window: it checks the graphics library,
// that the back buffer matches the window at the display's scale, a custom
// paint node, an icon button and the selected-row indicator in the back
// buffer, and that a paused table keeps its viewport while rows arrive.
func testGPUWorkspace(library ebiten.GraphicsLibrary) error {
	const initial = 100_000
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	count, selected := initial, -1
	updates := make(chan struct{}, 1)
	marker := color.RGBA{221, 123, 78, 255}
	window, err := newGPUWindow(ctx, func() View {
		table := Table{
			Key: "logs", Count: count, Follow: selected < 0, Selected: selected,
			Columns: []Column{{Title: "Message", Width: 270}},
			Cell:    func(row, _ int) string { return fmt.Sprintf("Entry %d", row+1) },
			Select:  func(row int) { selected = row },
		}
		right := VStack(4,
			Paint(func(c Canvas) { c.Fill(c.Bounds().Inset(-4), marker) }).Height(12),
			Details("details", Detail{Title: "Entry details", Text: "Paused on the selected log entry."}),
			HStack(0, PushButton("icon", Button{Label: "Share", Icon: IconShare, Press: func() {}}).Width(iconButtonWidth), Node{}),
		)
		return View{Title: library.String() + " graphics test", Content: Split("workspace", 68, right, VirtualTable("logs", table))}
	})
	if err != nil {
		return err
	}
	var failure error
	var anchor, drawn int
	fail := func(err error) { failure = err; cancel() }
	game := &gpuTestGame{gpuWindow: window, afterDraw: func(screen *ebiten.Image) {
		item, _ := window.scene.find("logs")
		v := item.state.viewport
		rows, _ := item.tableBounds()
		table := item.node.value.(Table)
		if drawn == 0 {
			var info ebiten.DebugInfo
			ebiten.ReadDebugInfo(&info)
			if info.GraphicsLibrary != library {
				fail(fmt.Errorf("expected %v, got %v", library, info.GraphicsLibrary))
				return
			}
			if want := window.deviceScale.pixel(float64(window.layoutSize.X), float64(window.layoutSize.Y)); screen.Bounds().Size() != image.Pt(want.X, want.Y) {
				fail(fmt.Errorf("back buffer %v, want %v (%v points at scale %v)", screen.Bounds().Size(), want, window.layoutSize, window.deviceScale))
				return
			}
			anchor = v.top
			window.click(rows.Min.Add(rows.Size().Div(4)))
		} else if v.top != anchor || table.Selected < 0 || window.scene.focus != "logs" {
			fail(errors.New("replay moved the paused viewport or lost selection"))
			return
		}
		drawn++
		if table.Count == initial+20_000 {
			y := rows.Min.Y + (selected-anchor)*rowHeight
			point := window.deviceScale.pixel(float64(rows.Min.X+1), float64(y+1))
			if got := color.RGBAModel.Convert(screen.At(point.X, point.Y)); got != accent {
				fail(fmt.Errorf("selected row indicator = %v, want %v", got, accent))
				return
			}
			point = window.deviceScale.pixel(2, 2)
			if got := color.RGBAModel.Convert(screen.At(point.X, point.Y)); got != marker {
				fail(fmt.Errorf("custom canvas pixel = %v, want %v", got, marker))
				return
			}
			point = window.deviceScale.pixel(2, 13)
			if got := color.RGBAModel.Convert(screen.At(point.X, point.Y)); got == marker {
				fail(errors.New("custom canvas drew outside its bounds"))
				return
			}
			if err := checkIconPixels(window, screen); err != nil {
				fail(err)
				return
			}
			cancel()
			return
		}
		if count == table.Count {
			count += 5_000
			updates <- struct{}{}
		}
	}}
	if err := runGPUWindow(window, updates, game); err != nil {
		return err
	}
	if failure != nil {
		return failure
	}
	if item, found := window.scene.find("logs"); !found || item.node.value.(Table).Count != initial+20_000 || drawn < 5 {
		return fmt.Errorf("GPU run ended at %d entries after %d draws", count, drawn)
	}
	return nil
}

// checkIconPixels checks that the icon button drew its icon in the text
// colour inside the icon's square, leaving the button's corner bare.
func checkIconPixels(window *gpuWindow, screen *ebiten.Image) error {
	item, ok := window.scene.find("icon")
	if !ok {
		return errors.New("the icon button was not placed")
	}
	box := window.deviceScale.rect(iconBox(item.controlBox()))
	inked := 0
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			// Antialiased strokes at a scale of 1 rarely reach the
			// full colour: count pixels nearer the text colour than
			// the button's or the accent.
			c := color.RGBAModel.Convert(screen.At(x, y)).(color.RGBA)
			if d := distance(c, textColor); d < distance(c, control) && d < distance(c, accent) {
				inked++
			}
		}
	}
	if inked < box.Dx() {
		return fmt.Errorf("the icon inked %d pixels of %v in the text colour", inked, box)
	}
	corner := window.deviceScale.rect(item.controlBox().Inset(2)).Min
	if got := color.RGBAModel.Convert(screen.At(corner.X, corner.Y)); got != control {
		return fmt.Errorf("icon button corner = %v, want the control colour", got)
	}
	return nil
}

func distance(a, b color.RGBA) int {
	d := func(x, y uint8) int { return (int(x) - int(y)) * (int(x) - int(y)) }
	return d(a.R, b.R) + d(a.G, b.G) + d(a.B, b.B)
}
