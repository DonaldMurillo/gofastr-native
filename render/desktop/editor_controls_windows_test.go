package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winrange"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
)

var (
	imeUser32          = syscall.NewLazyDLL("user32.dll")
	imeKernel32        = syscall.NewLazyDLL("kernel32.dll")
	imeSetFocus        = imeUser32.NewProc("SetFocus")
	imeSetForeground   = imeUser32.NewProc("SetForegroundWindow")
	imeGetForeground   = imeUser32.NewProc("GetForegroundWindow")
	imeEnumWindows     = imeUser32.NewProc("EnumWindows")
	imeIsWindowVisible = imeUser32.NewProc("IsWindowVisible")
	imeWindowThread    = imeUser32.NewProc("GetWindowThreadProcessId")
	imeCurrentThread   = imeKernel32.NewProc("GetCurrentThreadId")
	imeAttachInput     = imeUser32.NewProc("AttachThreadInput")
)

const (
	imeWMNull    = 0x0000
	imeWMKeyDown = 0x0100
	imeWMKeyUp   = 0x0101
	imeWMChar    = 0x0102
	imeWMImeEnd  = 0x0110
	imeVKBack    = 0x08
	imeVKReturn  = 0x0d
	imeVKControl = 0x11
	imeVKLeft    = 0x25
)

func imePost(hwnd uintptr, msg uint32, wParam uintptr) { imePostL(hwnd, msg, wParam, 0) }

func imePostL(hwnd uintptr, msg uint32, wParam, lParam uintptr) {
	postMessage.Call(hwnd, uintptr(msg), wParam, lParam)
}

func imeType(hwnd uintptr, units ...rune) {
	for _, unit := range units {
		imePost(hwnd, imeWMChar, uintptr(unit))
	}
}

func imeFocusWindow() (uintptr, error) {
	pid := uintptr(os.Getpid())
	found := uintptr(0)
	enumerate := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var owner uintptr
		imeWindowThread.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
		if owner != pid {
			return 1
		}
		if visible, _, _ := imeIsWindowVisible.Call(hwnd); visible == 0 {
			return 1
		}
		found = hwnd
		return 0
	})
	deadline := time.Now().Add(8 * time.Second)
	for found == 0 {
		imeEnumWindows.Call(enumerate, 0)
		if time.Now().After(deadline) {
			return 0, errors.New("the DirectX window never appeared")
		}
		time.Sleep(50 * time.Millisecond)
	}
	us, _, _ := imeCurrentThread.Call()
	thread, _, _ := imeWindowThread.Call(found, 0)
	fore, _, _ := imeGetForeground.Call()
	foreThread, _, _ := imeWindowThread.Call(fore, 0)
	imeAttachInput.Call(us, foreThread, 1)
	imeAttachInput.Call(us, thread, 1)
	imeSetForeground.Call(found)
	imeSetFocus.Call(found)
	imeAttachInput.Call(us, thread, 0)
	imeAttachInput.Call(us, foreThread, 0)
	return found, nil
}

func testIMEPipeline() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const title = "IME pipeline test"
	line, area := "", ""
	updates := make(chan struct{}, 1)
	window, err := newGPUWindow(ctx, func() View {
		return View{Title: title, Content: VStack(8, TextInput("field", Field{Value: line, Change: func(next string) { line = next }}).Width(320),
			TextArea("area", Field{Value: area, Change: func(next string) { area = next }}).Height(120),
		).Padding(10)}
	})
	if err != nil {
		return err
	}
	hwndCh := make(chan uintptr, 1)
	go func() {
		defer close(hwndCh)
		hwnd, err := imeFocusWindow()
		if err == nil {
			hwndCh <- hwnd
		}
	}()
	pacerDone := make(chan struct{})
	go func() {
		defer close(pacerDone)
		ticks := time.NewTicker(time.Second / 60)
		defer ticks.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticks.C:
				ebiten.ScheduleFrame()
			}
		}
	}()
	var failure error
	fail := func(format string, args ...any) {
		failure = fmt.Errorf(format, args...)
		cancel()
	}
	var hwnd uintptr
	node := func(key string) placedNode {
		item, _ := window.scene.find(key)
		return item
	}
	center := func(key string) image.Point {
		item := node(key)
		box := item.editBox()
		return box.Min.Add(box.Size().Div(2))
	}
	// Ebiten serves event-driven redraws without running Update, so the run
	// cannot count frames. Each step waits for an observable effect of the
	// previous one before sending the next input; key releases are timed
	// because a synthetic press has no observable "still held" state that
	// Update has not consumed yet.
	type stage struct {
		wait func() bool
		work func()
	}
	tap := func(vk, lParam uintptr) {
		imePostL(hwnd, imeWMKeyDown, vk, lParam)
		time.AfterFunc(120*time.Millisecond, func() { imePostL(hwnd, imeWMNull, 0, 0) })
		time.AfterFunc(400*time.Millisecond, func() {
			imePostL(hwnd, imeWMKeyUp, vk, lParam|0x80000000)
			time.AfterFunc(120*time.Millisecond, func() { imePostL(hwnd, imeWMNull, 0, 0) })
		})
	}
	leftDown := uintptr(0x014b0000)
	caretAt := func(want int) func() bool {
		return func() bool { return node("field").state.edit.cursor == want }
	}
	stages := []stage{
		{wait: func() bool { return ebiten.IsFocused() && hwnd != 0 }, work: func() {
			window.click(center("field"))
		}},
		{wait: func() bool { return window.text.key == "field" }, work: func() {
			imeType(hwnd, 'h', 'e', 'l', 'l', 'o')
		}},
		{wait: func() bool { return line == "hello" }, work: func() {
			tap(imeVKLeft, leftDown)
		}},
		{wait: func() bool { return caretAt(4)() && !ebiten.IsKeyPressed(ebiten.KeyArrowLeft) }, work: func() {
			tap(imeVKLeft, leftDown)
		}},
		{wait: func() bool { return caretAt(3)() && !ebiten.IsKeyPressed(ebiten.KeyArrowLeft) }, work: func() {
			imeType(hwnd, 'X')
		}},
		{wait: func() bool { return line == "helXlo" }, work: func() {
			imePost(hwnd, imeWMImeEnd, 0)
			time.AfterFunc(120*time.Millisecond, func() { imeType(hwnd, 0xd83d, 0xde00) })
		}},
		{wait: func() bool { return line == "helX😀lo" }, work: func() {
			tap(imeVKBack, 0)
		}},
		{wait: func() bool { return line == "helXlo" }, work: func() {
			window.click(center("area"))
		}},
		{wait: func() bool { return window.text.key == "area" }, work: func() {
			tap(imeVKReturn, 0)
		}},
		{wait: func() bool { return area == "\n" }, work: func() {
			time.AfterFunc(200*time.Millisecond, cancel)
		}},
	}
	var next int
	deadline := time.Now().Add(20 * time.Second)
	game := &gpuTestGame{gpuWindow: window, afterDraw: func(screen *ebiten.Image) {
		if hwnd == 0 {
			select {
			case handle, ok := <-hwndCh:
				if !ok {
					fail("the window handle was never found")
					return
				}
				hwnd = handle
			default:
			}
		}
		if failure != nil || window.err != nil || next >= len(stages) {
			if window.err != nil {
				fail("window error: %v", window.err)
			}
			return
		}
		if !stages[next].wait() {
			if time.Now().After(deadline) {
				fail("stage %d stalled: line=%q area=%q key=%q", next, line, area, window.text.key)
			}
			return
		}
		stages[next].work()
		next++
		deadline = time.Now().Add(5 * time.Second)
	}}
	err = runGPUWindow(window, updates, game)
	<-pacerDone
	if failure != nil {
		return failure
	}
	if err != nil {
		return err
	}
	if next < len(stages) {
		return fmt.Errorf("the run ended at stage %d of %d", next, len(stages))
	}
	return nil
}

func TestMain(m *testing.M) {
	if os.Getenv("GOFASTR_DESKTOP_GPU_TEST") == "1" {
		if err := testDirectXWorkspace(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("DirectX workspace rendered and preserved the paused viewport during replay")
	}
	if os.Getenv("GOFASTR_DESKTOP_MENU_TEST") == "1" {
		if err := testDirectXAppMenu(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("DirectX menu selection preserved the client area, focus and current draft")
	}
	if os.Getenv("GOFASTR_DESKTOP_IME_TEST") == "1" {
		if err := testIMEPipeline(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("IME message pipeline passed: commits, caret moves, cancel, and astral input through the real window")
	}
	if os.Getenv("GOFASTR_DESKTOP_MEDIA_TEST") == "1" {
		if err := testDirectXPreviews(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("DirectX painted attachment thumbnails, photo detail and two PDF pages, and restored focus")
	}
	if os.Getenv("GOFASTR_DESKTOP_SECONDARY_GPU_TEST") == "1" {
		if err := testDirectXSecondaryWindows(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("DirectX multi-window rendered secondary GPU surface, kept secondary alive after primary close, and exited cleanly on last window close")
	}
	if os.Getenv("GOFASTR_DESKTOP_VIEW_TEST") == "1" {
		if err := testDirectXView(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("DirectX view rendered a solid box, a gradient, a turned box, a vector and text, and took a button press")
	}
	os.Exit(m.Run())
}

func testDirectXWorkspace() error {
	const initial = 1_000_000
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	count, selected, reads := initial, -1, 0
	updates := make(chan struct{}, 1)
	marker := color.RGBA{221, 123, 78, 255}
	window, err := newGPUWindow(ctx, func() View {
		table := Table{
			Key: "logs", Count: count, Follow: selected < 0, Selected: selected,
			Columns: []Column{{Title: "Message", Width: 270}},
			Cell: func(row, _ int) string {
				reads++
				return fmt.Sprintf("Entry %d", row+1)
			},
			Select: func(row int) { selected = row },
		}
		left, right := VirtualTable("logs", table), VStack(4, Paint(func(c Canvas) { c.Fill(c.Bounds().Inset(-4), marker) }).Height(12),
			Details("details", Detail{Title: "Entry details", Text: "Paused on the selected log entry."}),
		)
		content := Split("workspace", 68, left, right)
		if count >= initial+25_000 {
			content = Split("workspace", 68, right, left)
		}
		return View{Title: "Log Explorer graphics test", Content: content}
	})
	if err != nil {
		return err
	}
	var failure error
	var checkedDPI bool
	var anchor, drawn int
	game := &gpuTestGame{gpuWindow: window, beforeDraw: func() { reads = 0 }, afterDraw: func(screen *ebiten.Image) {
		item, _ := window.scene.find("logs")
		v := item.state.viewport
		rows, _ := item.tableBounds()
		table := item.node.value.(Table)
		var info ebiten.DebugInfo
		ebiten.ReadDebugInfo(&info)
		if info.GraphicsLibrary != ebiten.GraphicsLibraryDirectX {
			failure = fmt.Errorf("expected DirectX, got %v", info.GraphicsLibrary)
			cancel()
			return
		}
		if reads < 1 || reads > v.page {
			failure = fmt.Errorf("draw requested %d cells for %d visible rows", reads, v.page)
			cancel()
			return
		}
		reads = 0
		if !checkedDPI {
			var client rect
			var dpi uintptr
			ebiten.RunOnMainThread(func() {
				if hwnd := findGPUWindow(); hwnd != 0 {
					getClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client)))
					dpi, _, _ = getDPI.Call(hwnd)
				}
			})
			if dpi != 0 {
				checkedDPI = true
				if want := image.Pt(int(client.Right-client.Left), int(client.Bottom-client.Top)); screen.Bounds().Size() != want {
					failure = fmt.Errorf("GPU buffer %v does not match the Windows client area %v", screen.Bounds().Size(), want)
					cancel()
					return
				}
				if want := window.theme.body.Size * float64(dpi) / 96; window.paintTheme.body.Size != want {
					failure = fmt.Errorf("body font size = %g physical pixels, want %g at %d DPI", window.paintTheme.body.Size, want, dpi)
					cancel()
					return
				}
			}
		}
		if drawn == 0 {
			anchor = v.top
			window.click(rows.Min.Add(rows.Size().Div(4)))
		} else if v.top != anchor || table.Selected < 0 || window.scene.focus != "logs" {
			failure = errors.New("replay moved the paused viewport or lost selection")
			cancel()
			return
		}
		drawn++
		if table.Count == initial+50_000 {
			y := rows.Min.Y + (selected-anchor)*rowHeight
			point := window.deviceScale.pixel(float64(rows.Min.X+1), float64(y+1))
			if got := color.RGBAModel.Convert(screen.At(point.X, point.Y)); got != accent {
				failure = fmt.Errorf("selected row indicator = %v, want %v", got, accent)
			}
			point = window.deviceScale.pixel(2, 2)
			if got := color.RGBAModel.Convert(screen.At(point.X, point.Y)); got != marker {
				failure = fmt.Errorf("custom canvas pixel = %v, want %v", got, marker)
			}
			point = window.deviceScale.pixel(2, 13)
			if got := color.RGBAModel.Convert(screen.At(point.X, point.Y)); got == marker {
				failure = errors.New("custom canvas drew outside its bounds")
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
	if !checkedDPI {
		return errors.New("could not read DPI for the DirectX test window")
	}
	if item, found := window.scene.find("logs"); !found || item.node.value.(Table).Count != initial+50_000 || drawn < 11 {
		return fmt.Errorf("GPU run ended at %d entries after %d draws", count, drawn)
	}
	return nil
}

func testDirectXPreviews() error {
	dir, err := os.MkdirTemp("", "gofastr-attachment-test-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	app, err := previewFixture(true, fixtures.TwoPagePDF(500, 250))
	if err != nil {
		return err
	}
	w := newScreens(app, dir, func(work func() func()) { work()() }, nil, nil, platformPDFDecoder())
	w.view()
	defer w.controller.Shutdown()
	defer w.clearPDF()
	w.controller.OpenRow(0, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	window, err := newGPUWindow(ctx, w.view)
	if err != nil {
		return err
	}
	const thumb = "pane1-media/component/files/image/park"
	const detail = "pane2-media/component/files/image/park"
	const pdfCard = "pane1-media/component/files/file/map"
	const pdfPreview = "pane2-media/component/files/preview/pdf"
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
		want := previewInk
		switch step {
		case 1:
			key = detail
		case 3, 4:
			if w.pdf != nil && w.pdf.err != nil {
				failure = w.pdf.err
				cancel()
				return
			}
			if w.pdf == nil || w.pdf.page == nil || int(w.pdf.page.index) != step-3 {
				return
			}
			key = pdfPreview + "-page"
			want = color.RGBA{R: 255, A: 255}
			if step == 4 {
				want = color.RGBA{B: 255, A: 255}
			}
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
		if !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) {
			failure = fmt.Errorf("preview %s pixel is %v, want %v", key, got, want)
			cancel()
			return
		}
		switch step {
		case 0:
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
				cancel()
				return
			}
			w.run = func(work func() func()) { go func() { w.post(work()) }() }
			window.accDefaultActions().Invoke(pdfCard)
			window.accDefaultActions().Invoke(pdfPreview + "-open")
		case 3:
			window.accDefaultActions().Invoke(pdfPreview + "-next")
		case 4:
			window.handleKeys(keyEvents{escape: true})
		case 5:
			if window.scene.focus != pdfCard || len(window.previews.items) != 1 || w.pdf != nil {
				failure = fmt.Errorf("closing PDF left focus %q and %d textures", window.scene.focus, len(window.previews.items))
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
	if step < 6 {
		return errors.New("the attachment fixture did not finish")
	}
	return nil
}

func testDirectXView() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var calls []string
	turned := sized(nativeui.Box().WithID("turned").WithStyle(nativeui.ViewStyle{Background: nativeui.Solid("#22CC44")}), 60, 60)
	turned.Style.RotationDeg = 45
	root := nativeui.VStack(10, sized(nativeui.Box().WithID("solid").WithStyle(nativeui.ViewStyle{Background: nativeui.Solid("#DD3311")}), 120, 60),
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

func TestGPUScreensSliderKeyboardUIAAndDraft(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(1100, 760))
	actions := w.accDefaultActions()
	provider := accNewTestProvider(actions)
	const gain, reference = "pane1-field-gain", "pane1-field-reference"
	open := func() {
		t.Helper()
		item, ok := w.scene.find("pane0-rows")
		mustErrIf(t, !ok, "gallery list is missing")
		item.node.value.(Table).Select(2)
		w.refresh()
	}
	assertValue := func(want int) {
		t.Helper()
		provider.Publish(w.scene.accSnapshot())
		el := provider.objs[accID(gain, -1)]
		state, _ := screens.controller.State(1)
		if el == nil || el.el.Value != strconv.Itoa(want) || state.Values["gain"] != el.el.Value {
			t.Fatalf("gain element %+v, editor %v. Want %d.", el, state.Values, want)
		}
	}
	open()
	assertValue(0)
	checkPattern := func(key, name string, readonly bool) *accElementObj {
		t.Helper()
		obj := provider.objs[accID(key, -1)]
		mustErrIf(t, obj == nil || obj.el.Role != accSliderRole || obj.el.Name != name || obj.el.Focusable == readonly, "slider element %s: %+v", key, obj)
		var pattern unsafe.Pointer
		if hr := accCbSimplePattern(unsafe.Pointer(&obj.simple), winrange.PatternID, unsafe.Pointer(&pattern)); hr != accHROk || pattern != unsafe.Pointer(&obj.rangeValue) {
			t.Fatalf("RangeValue for %s: HRESULT %#x, pattern %p", key, hr, pattern)
		}
		defer obj.rangeValue.Release()
		iid := winrange.IID
		var queried unsafe.Pointer
		if hr := accElementQueryInterface(obj, unsafe.Pointer(&iid), unsafe.Pointer(&queried)); hr != accHROk || queried != pattern {
			t.Fatalf("query RangeValue for %s: HRESULT %#x, interface %p", key, hr, queried)
		}
		defer obj.rangeValue.Release()
		for method, want := range map[int]float64{4: 0, 6: 12, 7: -12, 9: 3} {
			var value float64
			hr, _, _ := syscall.SyscallN(obj.rangeValue.VTable[method], uintptr(pattern), uintptr(unsafe.Pointer(&value)))
			mustErrIf(t, hr != accHROk || value != want, "RangeValue for %s method %d: %g, HRESULT %#x. Want %g.", key, method, value, hr, want)
		}
		var readOnlyValue int32
		hr, _, _ := syscall.SyscallN(obj.rangeValue.VTable[5], uintptr(pattern), uintptr(unsafe.Pointer(&readOnlyValue)))
		mustErrIf(t, hr != accHROk || (readOnlyValue != 0) != readonly, "RangeValue read-only for %s: %d, HRESULT %#x", key, readOnlyValue, hr)
		return obj
	}
	enabled := checkPattern(gain, "Gain (dB)", false)
	disabled := checkPattern(reference, "Reference gain (dB)", true)
	if hr := disabled.rangeValue.Set(9); hr == accHROk {
		t.Fatal("the disabled slider accepted a value")
	}
	if hr := enabled.rangeValue.Set(13); hr == accHROk {
		t.Fatal("the slider accepted a value beyond its maximum")
	}
	if runtime.GOARCH == "amd64" {
		target := float64(-5)
		hr, _, _ := syscall.SyscallN(enabled.rangeValue.VTable[3], uintptr(unsafe.Pointer(&enabled.rangeValue)), uintptr(math.Float64bits(target)))
		mustErrIf(t, hr != accHROk, "RangeValue.SetValue: HRESULT %#x", hr)
		provider.Drain()
		assertValue(-6)
	}
	actions.SetFocus(gain)
	for _, tc := range []struct {
		key  keyEvents
		want int
	}{{keyEvents{end: true}, 12}, {keyEvents{down: true}, 9}, {keyEvents{left: true}, 6},
		{keyEvents{home: true}, -12}, {keyEvents{up: true}, -9}, {keyEvents{right: true}, -6}} {
		w.handleKeys(tc.key)
		assertValue(tc.want)
	}
	screens.controller.Back()
	w.refresh()
	actions.SetRange(gain, 3)
	actions.Invoke("ask-keep")
	open()
	assertValue(-6)
	actions.SetRange(gain, 10)
	actions.Invoke("pane1-do-save")
	assertValue(9)
	if state, _ := screens.controller.State(1); state.Dirty || state.Values["reference"] != "0" {
		t.Fatalf("save did not settle the slider values: %+v", state)
	}
}

func TestGPUScreensNumberFieldEditSaveAndRestore(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: gallerynative.Command}
	inline := func(work func() func()) { work()() }
	noTimers := func(time.Duration, func()) func() bool { return func() bool { return true } }
	screens := newScreens(app, t.TempDir(), inline, noTimers, nil, nil)
	t.Cleanup(func() { _ = screens.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screens.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(1100, 760))
	actions := w.accDefaultActions()
	const offset, reference = "pane1-field-offset", "pane1-field-reference"
	open := func() {
		t.Helper()
		item, ok := w.scene.find("pane0-rows")
		mustErrIf(t, !ok, "gallery list is missing")
		item.node.value.(Table).Select(1)
		w.refresh()
	}
	element := func(key string) accElement {
		t.Helper()
		for _, el := range w.scene.accSnapshot().Elements {
			if el.Key == key {
				return el
			}
		}
		t.Fatalf("%s missing from accessibility snapshot", key)
		return accElement{}
	}
	open()
	if el := element(offset); el.Name != "Offset (mm)" || el.Role != accInputRole || el.Value != "" || !el.Enabled {
		t.Fatalf("numeric edit semantics: %+v", el)
	}
	actions.SetText(reference, "0.0")
	if el := element(reference); el.Name != "Reference (mm)" || el.Value != "0" || el.Enabled || el.Focusable {
		t.Fatalf("disabled number semantics: %+v", el)
	}
	actions.SetText(offset, "-1.")
	item, _ := w.scene.find(offset)
	item.node.value.(Field).Submit()
	w.refresh()
	if el := element(offset); el.Value != "-1." || el.Help == "" {
		t.Fatalf("submit changed editable text or omitted the error: %+v", el)
	}
	screens.controller.Back()
	w.refresh()
	if _, ok := w.accessibleControl(offset); ok {
		t.Fatal("numeric edit remained active behind the leave dialog")
	}
	actions.SetText(offset, "8")
	actions.Invoke("ask-keep")
	mustErrIf(t, screens.controller.Depth() != 1, "keeping draft did not leave the form")
	open()
	if el := element(offset); el.Value != "-1." {
		t.Fatalf("reopened numeric draft: %+v", el)
	}
	for _, value := range []string{"-1.50", "0", ""} {
		actions.SetText(offset, value)
		actions.Invoke("pane1-do-save")
		state, _ := screens.controller.State(1)
		if el := element(offset); state.Dirty || state.Values["offset"] != value || el.Value != value || el.Help != "" {
			t.Fatalf("save of %q: state %+v, element %+v", value, state, el)
		}
	}
}

func TestGPUSharedTableHeaderAndStableUIASelection(t *testing.T) {
	app := nativeframe.App{Name: "Gallery", ID: "dev.example.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop,
		Root: gallerynative.Root, Command: gallerynative.Command}
	screen := newScreens(app, t.TempDir(), func(work func() func()) { work()() },
		func(time.Duration, func()) func() bool { return func() bool { return true } }, nil, nil)
	t.Cleanup(func() { _ = screen.controller.Shutdown() })
	w, err := newGPUWindow(t.Context(), screen.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(1100, 760))
	root := screen.controller.Frame(true).Panes[0]
	for i, row := range root.List.Rows {
		if row.Title == "Sortable table" {
			screen.controller.OpenRow(root.Level, i)
			break
		}
	}
	w.refresh()
	pane := screen.controller.Frame(true).Panes[0]
	mustErrIf(t, pane.Table == nil, "table was not drawn: %+v", pane)
	tableKey := screenTableKey(pane)
	headerKey := tableKey + "-sort-count"
	provider := accNewTestProvider(w.accDefaultActions())
	provider.Publish(w.scene.accSnapshot())
	header := provider.objs[accID(headerKey, -1)]
	boxes := provider.objs[accKey{key: tableKey, rowID: "boxes"}]
	mustErrIf(t, header == nil || boxes == nil || accPropString(t, header, accPropName) != "Count", "table header or row is missing")
	var pattern unsafe.Pointer
	if hr := accCbSimplePattern(unsafe.Pointer(&header.simple), accPatInvoke, unsafe.Pointer(&pattern)); hr != accHROk || pattern != unsafe.Pointer(&header.invoke) {
		t.Fatal("sortable header has no Invoke pattern")
	}
	accCbInvoke(unsafe.Pointer(&header.invoke))
	accCbSelItemSelect(unsafe.Pointer(&boxes.selectionItem))
	provider.Drain()
	provider.Publish(w.scene.accSnapshot())
	if got := provider.objs[boxes.el.identity()]; got != boxes || got.el.Row != 2 || !got.el.Selected || !got.el.Focused {
		t.Fatalf("queued selection lost its row after sort: %+v", got)
	}
	if name := accPropString(t, header, accPropName); name != "Count, sorted ascending" {
		t.Fatalf("header name %q", name)
	}
	w.handleKeys(keyEvents{enter: true})
	const note = "pane2-field-note"
	actions := w.accDefaultActions()
	actions.SetText(note, "Unsaved note")
	if w.scene.focus != note {
		t.Fatalf("detail field not focused: %q", w.scene.focus)
	}
	screen.controller.Action(pane.Level, "refresh")
	w.refresh()
	item, ok := w.scene.find(note)
	mustErrIf(t, !ok || w.scene.focus != note || item.node.value.(Field).Value != "Unsaved note", "refresh lost the focused draft")
	view := screen.controller.Frame(true).Panes[0].Table
	mustErrIf(t, view.Selected != 2 || view.Rows[1].Cells[1] != "5", "refresh lost the selection or count update: %+v", view)
}

func TestGPUGridWindowsInputAndProvider(t *testing.T) {
	h := openScreensAt(t, "/grid/pick")
	w, err := newGPUWindow(t.Context(), h.w.view)
	mustErr(t, err)
	w.scene.layout(image.Pt(700, 460))
	h.w.resized(700, "")
	w.refresh()
	pane := h.w.controller.Frame(false).Panes[0]
	prefix := gridPrefix(pane)
	alpha, beta := prefix+"tile-alpha", prefix+"tile-beta"
	mustErrIf(t, !w.scene.request(alpha), "Alpha could not take focus")
	w.handleKeys(keyEvents{right: true})
	if w.scene.focus != beta {
		t.Fatalf("Right focused %q, want %q", w.scene.focus, beta)
	}
	w.handleKeys(keyEvents{space: true})
	p := accNewTestProvider(w.accDefaultActions())
	p.Publish(w.scene.accSnapshot())
	b := p.objs[accID(beta, -1)]
	a := p.objs[accID(alpha, -1)]
	locked := p.objs[accID(prefix+"tile-locked", -1)]
	mustErrIf(t, a == nil || b == nil || locked == nil, "UI Automation tiles are missing")
	if got := accPropString(t, a, accPropName); got != "Alpha & Sons, First tile" {
		t.Fatalf("Alpha name = %q", got)
	}
	if b.el.Role != accToggleRole || !b.el.Checked || !b.el.Focused || locked.el.Enabled || locked.el.Focusable {
		t.Fatalf("tile states: Beta %+v, Locked %+v", b.el, locked.el)
	}
	if hr := accCbToggleToggle(unsafe.Pointer(&a.toggle)); hr != accHROk {
		t.Fatalf("Toggle hr=%#x", hr)
	}
	p.Drain()
	w.scene.request(beta)
	h.w.controller.Action(0, "reflow")
	w.refresh()
	w.scene.layout(image.Pt(420, 460))
	p.Publish(w.scene.accSnapshot())
	if current := p.objs[accID(beta, -1)]; current != b || !current.el.Checked || !current.el.Focused || p.objs[accID(alpha, -1)] != a || !a.el.Checked {
		t.Fatal("resize and reorder lost UI Automation identity, focus or selection")
	}
	item, _ := w.scene.find(beta)
	if item.grid.columns != 2 || item.grid.index != 3 {
		t.Fatalf("Beta placement after resize: %+v", item.grid)
	}
	open := p.objs[accID(prefix+"open-beta", -1)]
	mustErrIf(t, open == nil || open.el.Role != accButtonRole || open.el.Name != "Open Beta", "no named Invoke control for Beta")
	if hr := accCbInvoke(unsafe.Pointer(&open.invoke)); hr != accHROk {
		t.Fatalf("Invoke hr=%#x", hr)
	}
	p.Drain()
	mustErrIf(t, h.w.controller.Frame(false).Panes[0].Route != "/row/r1", "UI Automation did not open Beta's destination")
	h.w.controller.Back()
	w.refresh()
	if w.scene.focus != beta {
		t.Fatalf("Back focused %q, want %q", w.scene.focus, beta)
	}
}

func TestProgressGPUKeepsFocusAndExposesRange(t *testing.T) {
	h := openScreensAt(t, "/progress")
	pane := h.w.controller.Frame(false).Panes[0]
	progressKey := "pane0-progress:" + pane.Key
	button := "pane0-do-advance"
	mustErrIf(t, !h.s.request(button), "couldn't focus %q", button)
	p := accNewTestProvider(accActions{})
	var original *accElementObj
	var structure uint64
	check := func(value float64) {
		t.Helper()
		if h.s.focus != button {
			t.Fatalf("focus = %q, want %q", h.s.focus, button)
		}
		snap := h.s.accSnapshot()
		p.Publish(snap)
		obj := p.objs[accID(progressKey, -1)]
		mustErrIf(t, obj == nil || obj.el.Focusable || obj.el.Focused || !obj.el.ReadOnly || accControlType(obj.role) != 50012, "unexpected progress element %+v", obj)
		if original == nil {
			original, structure = obj, snap.Structure
		} else if obj != original || snap.Structure != structure {
			t.Fatal("progress update changed the automation element or tree structure")
		}
		if name := accPropString(t, obj, accPropName); name != "Files copied" {
			t.Fatalf("progress name = %q", name)
		}
		var pattern *accIface
		if hr := accCbSimplePattern(unsafe.Pointer(&obj.simple), 10003, unsafe.Pointer(&pattern)); hr != accHROk || pattern != &obj.progressRange {
			t.Fatalf("RangeValue pattern = %p, HRESULT %#x", pattern, hr)
		}
		defer accCbSimpleRelease(unsafe.Pointer(pattern))
		for method, want := range map[int]float64{4: value, 6: 8, 7: 0, 8: math.NaN(), 9: math.NaN()} {
			var got float64
			hr, _, _ := syscall.SyscallN(pattern.vt.fns[method], uintptr(unsafe.Pointer(pattern)), uintptr(unsafe.Pointer(&got)))
			mustErrIf(t, hr != accHROk || got != want && !(math.IsNaN(got) && math.IsNaN(want)), "RangeValue method %d = %v, HRESULT %#x, want %v", method, got, hr, want)
		}
		var readOnly int32
		if hr, _, _ := syscall.SyscallN(pattern.vt.fns[5], uintptr(unsafe.Pointer(pattern)), uintptr(unsafe.Pointer(&readOnly))); hr != accHROk || readOnly != 1 {
			t.Fatalf("IsReadOnly = %d, HRESULT %#x", readOnly, hr)
		}
		if hr, _, _ := syscall.SyscallN(pattern.vt.fns[3], uintptr(unsafe.Pointer(pattern)), 0, 0); uint32(hr) != accHRInvalidOperation {
			t.Fatalf("SetValue HRESULT = %#x, want invalid operation", hr)
		}
	}
	check(0)
	h.press(button)
	check(1)
	h.f.SetProgress(8)
	h.fire()
	check(8)
}

func TestGPUScreensRichTextProvider(t *testing.T) {
	screens, w := openRichTextGallery(t)
	w.scene.layout(image.Pt(700, 600))
	pane := screens.controller.Frame(false).Panes[0]
	key := "pane0-rich-text:" + pane.Key
	item, found := w.scene.find(key)
	mustErrIf(t, !found || !w.scene.request(key), "read-only area with key %q is missing or cannot take focus", key)
	item.state.edit.move(0, false)
	item.state.edit.move(3, true)
	p := accNewTestProvider(accActions{})
	p.Publish(w.scene.accSnapshot())
	obj := p.objs[accID(key, -1)]
	mustErrIf(t, obj == nil || !obj.el.ReadOnly || !obj.el.Focused || accPropString(t, obj, accPropName) != pane.Heading ||
		accPropString(t, obj, accPropValue) != pane.RichText.PlainText(),
		"missing initial accessible text: %+v", obj)
	if hr := accCbValueSet(unsafe.Pointer(&obj.value), nil); hr != accHRFalse {
		t.Fatalf("UI Automation allowed a write to rich text: %#x", hr)
	}
	screens.controller.Action(0, "update")
	w.refresh()
	p.Publish(w.scene.accSnapshot())
	next := p.objs[accID(key, -1)]
	mustErrIf(t, w.err != nil || next != obj || !next.el.Focused || next.el.Caret != 3 || next.el.Anchor != 0 ||
		!strings.Contains(accPropString(t, next, accPropValue), "Noon to 6 p.m."),
		"refresh did not update the focused accessible element: %+v, %v", next, w.err)
}

func TestWindowsGPUSecureTextProviderWithholdsValue(t *testing.T) {
	w, _ := newIMETestWindow(t, func() Node {
		return TextInput("sample", Field{Label: "Sample", Value: "secret fixture", secure: true, Change: func(string) {}})
	})
	provider := accNewTestProvider(w.accDefaultActions())
	provider.Publish(w.scene.accSnapshot())
	object := provider.objs[accID("sample", -1)]
	mustErrIf(t, object == nil, "the secure field is absent from UI Automation")
	var flag, property accVariant
	accCbSimpleProp(unsafe.Pointer(&object.simple), accPropIsPassword, unsafe.Pointer(&flag))
	accCbSimpleProp(unsafe.Pointer(&object.simple), accPropValue, unsafe.Pointer(&property))
	var value uintptr
	mustErrIf(t, flag != accVarBool(true) || property.VT != 0 || accCbValueValue(unsafe.Pointer(&object.value), unsafe.Pointer(&value)) != accHRNotSupported || value != 0,
		"the UI Automation provider exposed a password value")
}
