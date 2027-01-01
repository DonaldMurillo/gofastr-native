//go:build windows || darwin || linux

package desktop

import (
	"context"
	"errors"
	"image"
	"math"
	"sync/atomic"
	"time"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

type gpuWindow struct {
	ctx               context.Context
	view              func() View
	current           View
	dirty             atomic.Bool
	accessibilityWake chan struct{}
	// uncovered asks for a frame when the window is uncovered (macOS).
	uncovered chan struct{}
	// tooltipWake asks for the frame that shows a tooltip.
	tooltipWake chan struct{}
	// windowVisible reports whether the window is visible and not minimized.
	// When nil, Update queries Ebitengine directly.
	windowVisible func() bool
	// ownerHWND returns the native window handle on Windows. When nil, the
	// primary Ebitengine window handle is looked up.
	ownerHWND func() uintptr
	// setTitle updates the window title. When nil, uses ebiten.SetWindowTitle.
	setTitle func(string)
	// onAnimate notifies a multi-window host of animation changes instead of
	// changing Ebitengine's global FPS mode directly.
	onAnimate func(bool)
	// scheduleFrame wakes the GPU loop. When nil, uses ebiten.ScheduleFrame.
	scheduleFrame func()
	// setCursor updates the pointer cursor. When nil, uses ebiten.SetCursorShape.
	setCursor func(ebiten.CursorShapeType)
	// kbInput supplies per-window keyboard input. When nil, uses gpuKeyboard.
	kbInput     *gpuKeyboardSource
	tip         tooltipState
	scene       scene
	theme       gpuTheme
	paintTheme  gpuTheme
	deviceScale dpiScale
	layoutSize  image.Point
	// viewWidth is the width last given to the view's resize.
	viewWidth int
	// viewSize, viewScale and viewTitlebar are the last viewport values
	// given to the view's viewport hook.
	viewSize        image.Point
	viewScale       dpiScale
	viewTitlebar    nativeui.TitlebarInsets
	titlebar        nativeui.TitlebarInsets
	titlebarKnown   bool
	titlebarFull    bool
	titlebarSize    image.Point
	titlebarClick   titlebarClick
	applyTitlebar   func(fullBleed bool) nativeui.TitlebarInsets
	dragWindow      func()
	zoomWindow      func()
	visibilityKnown bool
	lastVisible     bool
	firstFrame      bool
	// visualDirty records synchronous state mutations (refresh, UIA drain,
	// native menu or file drop actions) so secondary windows repaint even
	// when no Win32 pointer/keyboard input arrived in the same frame.
	visualDirty bool
	// closing is set once the view lets the window close.
	closing    bool
	drag       string
	dragOffset int
	dragPoint  image.Point // last pointer position sent to a dragged surface or slider
	openChoice string
	openMenu   string
	status     string
	err        error
	text       gpuTextInput
	previews   previewTextures
	appMenu    gpuAppMenu
	tray       gpuNotificationArea
	drops      fileDropHost
	tableClick tableClick
	// viewText measures and draws view text; viewTex keeps view textures.
	// viewAnimating reports a view that changes over time, which keeps
	// frames coming like View.Animate. wheelX is the frame's horizontal
	// wheel movement, for views.
	viewText      *gpuViewText
	viewTex       viewTextureCache
	slotLayer     *ebiten.Image
	viewAnimating bool
	wheelX        float64
}

type tableClick struct {
	key, row string
	point    image.Point
	at       time.Time
}

type titlebarClick struct {
	point image.Point
	at    time.Time
}

func run(ctx context.Context, view func() View, updates <-chan struct{}) error {
	if view == nil {
		return errors.New("desktop: a view function is required")
	}
	if ctx.Err() != nil {
		return nil
	}
	window, err := newGPUWindow(ctx, view)
	if err != nil {
		return err
	}
	return runGPUWindow(window, updates, window)
}

func newGPUWindow(ctx context.Context, view func() View) (*gpuWindow, error) {
	theme, err := newGPUTheme()
	if err != nil {
		return nil, err
	}
	w := &gpuWindow{
		ctx: ctx, view: view, current: view(), theme: theme, paintTheme: theme,
		deviceScale: 1, firstFrame: true,
		accessibilityWake: make(chan struct{}, 1),
		uncovered:         make(chan struct{}, 1),
		tooltipWake:       make(chan struct{}, 1),
		viewText:          newGPUViewText(theme),
	}
	w.scene.viewText = w.viewText
	if err := w.scene.set(workspaceContent(w.current)); err != nil {
		return nil, err
	}
	return w, nil
}

func runGPUWindow(window *gpuWindow, updates <-chan struct{}, game ebiten.Game) error {
	ebiten.SetWindowTitle(window.current.Title)
	ebiten.SetWindowSize(1120, 700)
	ebiten.SetWindowSizeLimits(720, 400, -1, -1)
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)
	ebiten.SetWindowClosingHandled(true)
	ebiten.SetFPSMode(ebiten.FPSModeVsyncOn)

	watchOcclusion(func() {
		select {
		case window.uncovered <- struct{}{}:
		default:
		}
	})
	done := make(chan struct{})
	stopped := make(chan struct{})
	go window.watch(updates, done, stopped)
	defer func() {
		close(done)
		<-stopped
	}()
	return ebiten.RunGameWithOptions(game, &ebiten.RunGameOptions{
		GraphicsLibrary: graphicsLibrary,
	})
}

// settleFrames is how many frames follow the frame that drew an update.
const settleFrames = 2

func (w *gpuWindow) watch(updates <-chan struct{}, done <-chan struct{}, stopped chan<- struct{}) {
	defer close(stopped)
	var retry *time.Ticker
	var ticks <-chan time.Time
	settle := 0
	defer func() {
		if retry != nil {
			retry.Stop()
		}
	}()
	requestFrame := func() {
		settle = settleFrames
		ebiten.ScheduleFrame()
		if ticks == nil {
			if retry == nil {
				retry = time.NewTicker(time.Second / 60)
			} else {
				retry.Reset(time.Second / 60)
			}
			ticks = retry.C
		}
	}
	canceled := w.ctx.Done()
	for {
		select {
		case <-canceled:
			canceled = nil
			requestFrame()
		case <-done:
			return
		case <-w.accessibilityWake:
			w.dirty.Store(true)
			requestFrame()
		case <-w.uncovered:
			// Draw again, so the window shows its current view.
			w.dirty.Store(true)
			requestFrame()
		case <-w.tooltipWake:
			requestFrame()
		case <-ticks:
			if w.dirty.Load() || w.ctx.Err() != nil {
				// A native wakeup can be consumed before the game loop waits.
				// Retry until Update observes the pending work.
				ebiten.ScheduleFrame()
			} else if settle > 0 {
				// The first frame presented after the window was covered
				// may not reach the screen, so a few more follow it.
				settle--
				ebiten.ScheduleFrame()
			} else {
				retry.Stop()
				ticks = nil
			}
		case _, open := <-updates:
			if !open {
				updates = nil
			} else if !w.dirty.Swap(true) {
				requestFrame()
			}
		}
	}
}

// setAnimating draws every vsync while animating and otherwise only when
// input or an update schedules a frame.
func (w *gpuWindow) setAnimating(animate bool) {
	if w.onAnimate != nil {
		w.onAnimate(animate)
		return
	}
	if animate {
		ebiten.SetFPSMode(ebiten.FPSModeVsyncOn)
	} else {
		ebiten.SetFPSMode(ebiten.FPSModeVsyncOffMinimum)
	}
}

func (w *gpuWindow) setWindowTitle(title string) {
	if w.setTitle != nil {
		w.setTitle(title)
		return
	}
	ebiten.SetWindowTitle(title)
}

func (w *gpuWindow) wakeFrame() {
	if w.scheduleFrame != nil {
		w.scheduleFrame()
		return
	}
	ebiten.ScheduleFrame()
}

func (w *gpuWindow) kb() *gpuKeyboardSource {
	if w.kbInput != nil {
		return w.kbInput
	}
	return &gpuKeyboard
}

func (w *gpuWindow) Layout(width, height int) (int, int) {
	return max(1, width), max(1, height)
}

type dpiScale float64

func (s dpiScale) pixel(x, y float64) image.Point {
	return image.Pt(int(math.Round(x*float64(s))), int(math.Round(y*float64(s))))
}

func (s dpiScale) rect(r image.Rectangle) image.Rectangle {
	return image.Rectangle{
		Min: s.pixel(float64(r.Min.X), float64(r.Min.Y)),
		Max: s.pixel(float64(r.Max.X), float64(r.Max.Y)),
	}
}

func (s dpiScale) logicalPoint(x, y float64) image.Point {
	// Reverse the rounded paint edges so each pixel belongs to the control
	// that painted it, including at fractional scales.
	x = math.Ceil((math.Floor(x)+0.5)/float64(s)) - 1
	y = math.Ceil((math.Floor(y)+0.5)/float64(s)) - 1
	return image.Pt(int(x), int(y))
}

func (w *gpuWindow) LayoutF(width, height float64) (float64, float64) {
	scale := dpiScale(1)
	if monitor := ebiten.Monitor(); monitor != nil {
		scale = dpiScale(monitor.DeviceScaleFactor())
	}
	if w.deviceScale != scale {
		w.deviceScale = scale
		w.paintTheme = w.theme.scaled(float64(scale))
	}
	// Ebitengine's offscreen matches the Windows framebuffer. The view tree
	// and its input targets still use device-independent pixels.
	w.layoutSize = image.Pt(max(1, int(math.Round(width))), max(1, int(math.Round(height))))
	pixels := scale.pixel(width, height)
	return float64(max(1, pixels.X)), float64(max(1, pixels.Y))
}

func (w *gpuWindow) refresh() {
	next := w.view()
	if err := w.scene.set(workspaceContent(next)); err != nil {
		w.err = err
		return
	}
	prev := w.current
	w.current = next
	w.visualDirty = true
	if prev.Title != next.Title {
		w.setWindowTitle(next.Title)
	}
	if prev.Animate != next.Animate && !w.firstFrame {
		w.setAnimating(next.Animate || w.viewAnimating)
	}
	if next.Content.kind != emptyNode || prev.Status != next.Status {
		w.status = ""
	}
	asked := next.Focus != "" && next.Focus != prev.Focus
	if _, exists := w.scene.states[w.drag]; !exists {
		w.drag = ""
	}
	w.scene.layout(w.scene.size)
	if w.text.key != "" {
		if _, ok := w.scene.find(w.text.key); !ok {
			w.confirmInput()
		}
	}
	if asked {
		w.scene.request(next.Focus)
	}
	if item, ok := w.scene.find(w.openChoice); !ok || item.node.kind != choiceNode || !item.focusable() {
		w.openChoice = ""
	} else {
		item.state.choice = min(item.state.choice, len(item.node.value.(Choice).Options)-1)
	}
	if item, ok := w.scene.find(w.openMenu); !ok || item.node.kind != menuNode || !item.focusable() {
		w.openMenu = ""
	} else {
		menu := item.node.value.(Menu)
		item.state.menu = min(item.state.menu, len(menu.Items)-1)
		if !menu.Items[item.state.menu].enabled() {
			item.state.menu = menu.firstEnabled()
		}
	}
	if dialog, ok := w.scene.topDialog(); ok {
		// Popups and drags outside a modal dialog cannot stay open behind it.
		if item, found := w.scene.find(w.openChoice); !found || item.dialog != dialog.node.key {
			w.openChoice = ""
		}
		if item, found := w.scene.find(w.openMenu); !found || item.dialog != dialog.node.key {
			w.openMenu = ""
		}
		if item, found := w.scene.find(w.drag); !found || item.dialog != dialog.node.key {
			w.drag = ""
		}
	}
	w.notificationAreaSync()
}

// closeRequested reports whether the window closes now. A request goes
// to the view's Close when it has one, and the window closes once Close
// lets it, at once or on a later frame.
func (w *gpuWindow) closeRequested(asked bool) bool {
	if asked && !w.closing {
		if w.current.Close == nil {
			return true
		}
		later := false
		w.current.Close(func() {
			w.closing = true
			if later {
				// Ask for the frame that closes the window.
				w.dirty.Store(true)
				w.wakeFrame()
			}
		})
		later = true
		if w.current.appMenu.action != nil {
			// A close request can open a prompt in the same turn as a native
			// menu selection. Rebuild the view before dispatching the selection.
			w.dirty.Store(true)
		}
	}
	return w.closing
}

func (w *gpuWindow) syncWindowVisibility(visible bool) {
	if w.visibilityKnown && w.lastVisible == visible {
		return
	}
	w.visibilityKnown = true
	w.lastVisible = visible
	if w.current.visibility != nil && w.current.visibility(visible) {
		w.dirty.Store(true)
	}
}

func (w *gpuWindow) teardownResources() error {
	var err error
	if w.tip.timer != nil {
		w.tip.timer.Stop()
		w.tip.timer = nil
	}
	if w.current.teardown != nil {
		err = w.current.teardown()
	}
	w.notificationAreaClose()
	w.appMenuClose()
	w.closeFileDrops()
	w.accessibilityClose()
	w.previews.releaseAll()
	w.viewTex.release()
	if w.slotLayer != nil {
		w.slotLayer.Deallocate()
		w.slotLayer = nil
	}
	return err
}

func (w *gpuWindow) Update() (err error) {
	defer func() {
		if err != nil {
			if teardownErr := w.teardownResources(); teardownErr != nil {
				// Ebitengine treats Termination as a successful exit.
				if errors.Is(err, ebiten.Termination) {
					err = teardownErr
				} else {
					err = errors.Join(err, teardownErr)
				}
			}
		}
	}()
	if w.ctx.Err() != nil || w.closeRequested(ebiten.IsWindowBeingClosed()) {
		w.confirmInput()
		return ebiten.Termination
	}
	if width := w.layoutSize.X; width != 0 && width != w.viewWidth {
		w.viewWidth = width
		if w.current.resize != nil && w.current.resize(width, w.scene.focus) {
			w.dirty.Store(true)
		}
	}
	w.syncWindowVisibility(w.isWindowVisible())
	if w.dirty.Swap(false) {
		w.refresh()
	}
	if w.err != nil {
		return w.err
	}
	w.syncTitlebar()
	w.reportViewport()
	w.scene.layout(w.layoutSize)
	x, y := ebiten.CursorPositionF()
	w.pointer(w.deviceScale.logicalPoint(x, y))
	w.keyboard()
	w.viewTick(time.Now())
	w.scene.layout(w.layoutSize)
	if w.err == nil && w.notificationAreaUpdate() {
		return ebiten.Termination
	}
	if w.err == nil && ebiten.IsWindowVisible() {
		w.accessibilityUpdate()
		w.appMenuUpdate()
		w.updateFileDrops()
	}
	return w.err
}

func (w *gpuWindow) isWindowVisible() bool {
	if w.windowVisible != nil {
		return w.windowVisible()
	}
	return ebiten.IsWindowVisible() && !ebiten.IsWindowMinimized()
}

func (w *gpuWindow) pointer(point image.Point) {
	pressed := ebiten.IsMouseButtonPressed(ebiten.MouseButtonLeft)
	justPressed := inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonLeft)
	dx, delta := ebiten.Wheel()
	w.wheelX = dx
	w.pointerInput(point, pressed, justPressed, delta)
}

func (w *gpuWindow) pointerInput(point image.Point, pressed, justPressed bool, wheelDelta float64) {
	hit, _ := w.hit(point)
	cursor := ebiten.CursorShapeDefault
	drag, dragging := w.scene.find(w.drag)
	if (dragging && drag.node.kind == splitNode) || hit.node.kind == splitNode {
		cursor = ebiten.CursorShapeEWResize
	}
	if w.setCursor != nil {
		w.setCursor(cursor)
	} else if ebiten.CursorShape() != cursor {
		ebiten.SetCursorShape(cursor)
	}
	w.hover(hit, point, pressed, time.Now())
	w.button(point, pressed, justPressed)
	if w.openChoice == "" && w.openMenu == "" && !w.viewWheel(hit, point, w.wheelX, wheelDelta) {
		w.wheel(hit, wheelDelta)
	}
}

// wheelPixels is how far a scroll area moves for one step of the wheel.
const wheelPixels = 48

// wheel routes a vertical wheel or trackpad movement, positive upward, to
// the table or text area under the pointer when it has rows to scroll,
// and otherwise to the scroll area the pointer is over.
func (w *gpuWindow) wheel(hit placedNode, delta float64) {
	if delta == 0 || hit.state == nil {
		return
	}
	switch {
	case hit.node.kind == tableNode && hit.state.viewport.count > hit.state.viewport.page:
		hit.state.wheel -= delta * 3
		steps := int(hit.state.wheel)
		hit.state.wheel -= float64(steps)
		hit.state.viewport.scroll(steps)
		return
	case hit.node.kind == areaNode && w.wrappedLines(hit) > visibleTextLines(hit):
		b := hit.state.edit
		b.scrollLine = max(0, min(len(b.lines)-visibleTextLines(hit), b.scrollLine-int(delta*3)))
		return
	}
	key := hit.scroll
	if hit.node.kind == scrollNode {
		key = hit.node.key
	}
	area, found := w.scene.find(key)
	if !found || area.node.kind != scrollNode {
		return
	}
	area.state.wheel -= delta * wheelPixels
	pixels := int(area.state.wheel)
	area.state.wheel -= float64(pixels)
	w.scrollArea(key, area.state.offset+pixels)
}

// scrollArea scrolls an area to offset. A text field in it that is taking
// input starts a new input session, so the input method's window follows
// the caret.
func (w *gpuWindow) scrollArea(key string, offset int) {
	if !w.scene.scrollTo(key, offset) {
		return
	}
	if item, found := w.scene.find(w.text.key); found && item.scroll == key {
		w.confirmInput()
	}
}

// dragScrollBar moves a scroll area so its thumb is centered on y.
func (w *gpuWindow) dragScrollBar(area placedNode, y int) {
	state := area.state
	track := area.split.Inset(2)
	thumb := scrollAreaThumb(area)
	room := track.Dy() - thumb.Dy()
	if room > 0 && state.extent > state.page {
		at := max(0, min(room, y-track.Min.Y-thumb.Dy()/2))
		w.scrollArea(area.node.key, int(int64(at)*int64(state.extent-state.page)/int64(room)))
	}
}

// scrollAreaThumb is the thumb of a scroll area's bar, or an empty box
// when its content fits.
func scrollAreaThumb(area placedNode) image.Rectangle {
	state := area.state
	track := area.split.Inset(2)
	if state.extent <= state.page || track.Empty() {
		return image.Rectangle{}
	}
	height := min(track.Dy(), max(30, track.Dy()*state.page/state.extent))
	y := track.Min.Y + int(int64(track.Dy()-height)*int64(state.offset)/int64(state.extent-state.page))
	return image.Rect(track.Min.X, y, track.Max.X, y+height)
}

// button routes the left mouse button: drags of the control that took the
// press, its release, and new presses. It reads no input itself, so tests
// can drive it.
func (w *gpuWindow) button(point image.Point, pressed, justPressed bool) {
	drag, dragging := w.scene.find(w.drag)
	if !pressed {
		if dragging && drag.node.kind == surfaceNode {
			w.surfacePointer(drag, PointerUp, point)
		}
		acted := false
		if dragging && drag.node.kind == viewNode && drag.state.view != nil {
			acted = drag.state.view.pointerUp(viewLocal(drag.box, point), true)
			w.viewMoved(drag.state.view)
		}
		w.drag = ""
		dragging = false
		if acted {
			w.refresh()
		}
	}
	switch {
	case dragging && drag.node.kind == viewNode:
		if point != w.dragPoint && drag.state.view != nil {
			w.dragPoint = point
			drag.state.view.pointerMove(viewLocal(drag.box, point))
			w.viewMoved(drag.state.view)
		}
	case dragging && drag.node.kind == surfaceNode:
		if point != w.dragPoint {
			w.surfacePointer(drag, PointerDrag, point)
		}
	case dragging && drag.node.kind == sliderNode:
		if point != w.dragPoint {
			w.dragPoint = point
			w.slideTo(drag, point.X)
		}
	case dragging && drag.node.kind == splitNode:
		x := point.X - drag.split.Min.X - w.dragOffset
		ratio := clampSplit(x * 100 / max(1, drag.split.Dx()-drag.box.Dx()))
		if ratio != drag.state.split {
			drag.state.split = ratio
			w.scene.dirty = true
		}
	case dragging && drag.node.kind == tableNode:
		w.scrollTo(drag, point.Y)
	case dragging && drag.node.kind == scrollNode:
		w.dragScrollBar(drag, point.Y)
	case dragging && drag.isText():
		drag.state.edit.move(w.textPosition(drag, point), true)
		w.revealCaret(drag)
	case justPressed:
		w.click(point)
	}
}

func (w *gpuWindow) hit(point image.Point) (placedNode, bool) {
	for i := len(w.scene.items) - 1; i >= 0; i-- {
		item := w.scene.items[i]
		if item.alpha > 0 && item.alpha <= 0.01 {
			continue
		}
		if point.In(item.box) && item.state != nil && (item.scroll == "" || point.In(item.clip)) {
			return item, true
		}
	}
	return placedNode{}, false
}

func (w *gpuWindow) click(point image.Point) {
	previous := w.tableClick
	w.tableClick = tableClick{}
	if item, open := w.scene.find(w.openChoice); open {
		w.openChoice = ""
		for i := range item.node.value.(Choice).Options {
			if point.In(item.optionBox(i)) {
				w.changeChoice(item, i)
				return
			}
		}
		return
	}
	if item, open := w.scene.find(w.openMenu); open {
		w.openMenu = ""
		menu := item.node.value.(Menu)
		for i := range menu.Items {
			if point.In(item.menuBox(i)) {
				w.pickMenu(item, i)
				return
			}
		}
		return
	}
	item, ok := w.hit(point)
	if !ok {
		w.handleTitlebarClick(point)
		return
	}
	w.confirmInput()
	item, ok = w.scene.find(item.node.key)
	if !ok {
		w.handleTitlebarClick(point)
		return
	}
	switch item.node.kind {
	case buttonNode:
		if point.In(item.controlBox()) {
			w.press(item)
		}
	case choiceNode:
		if point.In(item.controlBox()) {
			w.toggleChoice(item)
		}
	case tableNode:
		rows, scroll := item.tableBounds()
		switch {
		case point.In(rows):
			w.scene.focus = item.node.key
			table := item.node.value.(Table)
			row := item.state.viewport.top + (point.Y-rows.Min.Y)/table.rowHeight()
			w.selectRow(item, row)
			if screen := item.node.table; screen != nil && item.canSelectRow(row) {
				id := screen.Rows[row].ID
				now := time.Now()
				if previous.key == table.Key && previous.row == id && now.Sub(previous.at) <= 500*time.Millisecond &&
					point.In(image.Rectangle{Min: previous.point.Sub(image.Pt(4, 4)), Max: previous.point.Add(image.Pt(5, 5))}) {
					screen.activate(id)
					w.refresh()
				} else {
					w.tableClick = tableClick{table.Key, id, point, now}
				}
			}
		case point.In(scroll):
			w.scene.focus = item.node.key
			w.drag = item.node.key
			w.scrollTo(item, point.Y)
		}
	case splitNode:
		w.drag = item.node.key
		w.dragOffset = point.X - item.box.Min.X
	case scrollNode:
		if point.In(item.split) {
			w.drag = item.node.key
			w.dragScrollBar(item, point.Y)
		}
	case detailNode:
		if point.In(item.copyBox()) && item.focusable() {
			w.scene.focus = item.node.key
			w.copyMessage(item.node.value.(Detail).Copy)
		}
	case inputNode, areaNode:
		if item.focusable() && point.In(item.editBox()) {
			w.scene.focus = item.node.key
			w.drag = item.node.key
			item.state.edit.move(w.textPosition(item, point), w.kb().pressed(ebiten.KeyShift))
			w.revealCaret(item)
		}
	case checkboxNode, switchNode:
		w.pressToggle(item)
	case surfaceNode:
		if item.node.value.(Surface).Pointer != nil {
			w.drag = item.node.key
			w.surfacePointer(item, PointerDown, point)
		}
	case viewNode:
		w.clickView(item, point)
	case sliderNode:
		if item.focusable() {
			w.scene.focus = item.node.key
			w.drag = item.node.key
			w.dragPoint = point
			w.slideTo(item, point.X)
		}
	case tabsNode:
		for i := range item.node.value.(Tabs).Labels {
			if point.In(tabSegment(item, i)) {
				w.scene.focus = item.node.key
				w.selectTab(item, i)
				return
			}
		}
	case menuNode:
		if point.In(item.controlBox()) {
			w.openMenuList(item)
		}
	case dialogNode:
		if !point.In(item.split) {
			w.dismissDialog(item)
		}
	default:
		w.handleTitlebarClick(point)
	}
}

func (w *gpuWindow) clickView(item placedNode, point image.Point) {
	if !w.viewPress(item, point) {
		w.handleTitlebarClick(point)
	}
}

func (w *gpuWindow) syncTitlebar() {
	want := w.current.FullBleed
	if w.titlebarKnown && w.titlebarFull == want && (!want || w.titlebarSize == w.layoutSize) {
		return
	}
	apply := w.applyTitlebar
	if apply == nil {
		apply = applyPlatformTitlebar
	}
	insets := apply(want)
	w.titlebarKnown = true
	w.titlebarFull = want
	w.titlebarSize = w.layoutSize
	if insets != w.titlebar {
		w.titlebar = insets
		if w.scene.safeAreaTop != insets.Height {
			w.scene.safeAreaTop = insets.Height
			w.scene.dirty = true
		}
	}
}

func (w *gpuWindow) handleTitlebarClick(point image.Point) {
	if !w.current.FullBleed || w.titlebar.Height <= 0 {
		return
	}
	if _, modal := w.scene.topDialog(); modal {
		return
	}
	if point.Y < 0 || point.Y >= int(math.Ceil(w.titlebar.Height)) {
		return
	}
	now := time.Now()
	prev := w.titlebarClick
	if !prev.at.IsZero() && now.Sub(prev.at) <= 400*time.Millisecond &&
		point.In(image.Rectangle{Min: prev.point.Sub(image.Pt(4, 4)), Max: prev.point.Add(image.Pt(5, 5))}) {
		w.titlebarClick = titlebarClick{}
		if w.zoomWindow != nil {
			w.zoomWindow()
		} else {
			handlePlatformTitlebarDoubleClick()
		}
		return
	}
	w.titlebarClick = titlebarClick{point: point, at: now}
	if w.dragWindow != nil {
		w.dragWindow()
	} else {
		startPlatformWindowDrag()
	}
}

func (w *gpuWindow) scrollTo(item placedNode, y int) {
	_, scroll := item.tableBounds()
	track := scroll.Inset(2)
	thumb := scrollThumb(item)
	v := &item.state.viewport
	room := track.Dy() - thumb.Dy()
	if room > 0 && v.count > v.page {
		offset := max(0, min(room, y-track.Min.Y-thumb.Dy()/2))
		v.top = int(int64(offset) * int64(v.count-v.page) / int64(room))
	}
}

func (w *gpuWindow) selectRow(item placedNode, row int) {
	table := item.node.value.(Table)
	if item.canSelectRow(row) {
		table.Select(row)
		w.refresh()
		if next, ok := w.scene.find(item.node.key); ok && next.state == item.state &&
			next.node.value.(Table).Key == table.Key {
			next.state.viewport.reveal(row)
		}
	}
}

func (w *gpuWindow) toggleChoice(item placedNode) {
	if !item.focusable() {
		return
	}
	choice := item.node.value.(Choice)
	item.state.choice = max(0, min(choice.Selected, len(choice.Options)-1))
	w.scene.focus = item.node.key
	w.openMenu = ""
	w.openChoice = item.node.key
}

func (w *gpuWindow) changeChoice(item placedNode, i int) {
	choice := item.node.value.(Choice)
	if choice.Change != nil && i >= 0 && i < len(choice.Options) {
		choice.Change(i)
		w.refresh()
	}
}

func (w *gpuWindow) press(item placedNode) {
	if item.focusable() {
		w.scene.focus = item.node.key
		item.rememberGridFocus()
		item.node.value.(Button).Press()
		if item.node.returnFocus != "" {
			w.scene.focus = item.node.returnFocus
		}
		w.refresh()
	}
}

// keyEvents carries one frame of just-pressed keys so keyboard routing can
// run without a live event source.
type keyEvents struct {
	tab, shift, escape bool
	up, down           bool
	left, right        bool
	home, end          bool
	pageUp, pageDown   bool
	enter, space       bool
	controlC           bool
}

func (w *gpuWindow) keyboard() {
	kb := w.kb()
	letter, shift := shortcutChordWith(kb, shortcutKey)
	if w.viewTextKeys(letter) || w.inputKeys(letter) || w.handleScreenShortcuts(letter, shift) {
		return
	}
	just := kb.justPressed
	w.handleKeys(keyEvents{
		tab: just(ebiten.KeyTab), shift: kb.pressed(ebiten.KeyShift),
		escape: just(ebiten.KeyEscape),
		up:     just(ebiten.KeyArrowUp), down: just(ebiten.KeyArrowDown),
		left: just(ebiten.KeyArrowLeft), right: just(ebiten.KeyArrowRight),
		home: just(ebiten.KeyHome), end: just(ebiten.KeyEnd),
		pageUp: just(ebiten.KeyPageUp), pageDown: just(ebiten.KeyPageDown),
		enter: just(ebiten.KeyEnter), space: just(ebiten.KeySpace),
		controlC: letter == 'C',
	})
}

func (w *gpuWindow) handleKeys(ev keyEvents) {
	if ev.tab {
		w.confirmInput()
		w.openChoice = ""
		w.openMenu = ""
		// Tab visits a view's targets before it leaves the view.
		if item, ok := w.scene.find(w.scene.focus); ok && item.node.kind == viewNode && item.state.view != nil {
			if item.state.view.focusStep(ev.shift) {
				w.viewMoved(item.state.view)
				return
			}
		}
		w.scene.tab(ev.shift)
		if item, ok := w.scene.find(w.scene.focus); ok && item.node.kind == viewNode && item.state.view != nil {
			item.state.view.focusEdge(ev.shift)
			w.viewMoved(item.state.view)
		}
		return
	}
	activate := ev.enter || ev.space
	if item, ok := w.scene.find(w.openChoice); ok {
		switch {
		case ev.escape:
			w.openChoice = ""
		case ev.up:
			item.state.choice = max(0, item.state.choice-1)
		case ev.down:
			item.state.choice = min(len(item.node.value.(Choice).Options)-1, item.state.choice+1)
		case activate:
			w.openChoice = ""
			w.changeChoice(item, item.state.choice)
		}
		return
	}
	if item, ok := w.scene.find(w.openMenu); ok {
		w.menuKeys(item, ev, activate)
		return
	}
	if dialog, ok := w.scene.topDialog(); ok && ev.escape {
		w.dismissDialog(dialog)
		return
	}
	item, ok := w.scene.find(w.scene.focus)
	if !ok {
		return
	}
	if item.grid != nil && w.gridKeys(item, ev) {
		return
	}
	if item.node.listRow && (ev.up || ev.down || ev.home || ev.end) {
		w.scene.moveListRow(item, ev)
		return
	}
	// Page Up and Page Down scroll the area holding the focus, unless the
	// focused control pages through rows of its own.
	if (ev.pageUp || ev.pageDown) && item.scroll != "" && item.node.kind != tableNode && item.node.kind != areaNode {
		if area, found := w.scene.find(item.scroll); found {
			page := max(1, area.state.page-2*textLineHeight)
			if ev.pageUp {
				page = -page
			}
			w.scrollArea(item.scroll, area.state.offset+page)
		}
		return
	}
	switch item.node.kind {
	case tableNode:
		w.tableKeys(item, ev)
	case choiceNode:
		if activate || ev.down {
			w.toggleChoice(item)
		}
	case menuNode:
		if activate || ev.down {
			w.openMenuList(item)
		}
	case tabsNode:
		w.tabsKeys(item, ev)
	case detailNode:
		if activate {
			w.copyMessage(item.node.value.(Detail).Copy)
		}
	case buttonNode:
		if activate {
			w.press(item)
		}
	case checkboxNode, switchNode:
		if activate {
			w.pressToggle(item)
		}
	case sliderNode:
		w.sliderKeys(item, ev)
	case viewNode:
		w.viewKeys(item, ev)
	}
}

// selectTab reports a tab choice to the application. Re-selecting the active
// tab does nothing, so Enter on the focused strip is a no-op.
func (w *gpuWindow) selectTab(item placedNode, index int) {
	tabs := item.node.value.(Tabs)
	if item.focusable() && index >= 0 && index < len(tabs.Labels) && index != tabs.Selected {
		tabs.Change(index)
		w.refresh()
	}
}

func (w *gpuWindow) tabsKeys(item placedNode, ev keyEvents) {
	tabs := item.node.value.(Tabs)
	next := tabs.Selected
	switch {
	case ev.left:
		next = max(0, tabs.Selected-1)
	case ev.right:
		next = min(len(tabs.Labels)-1, tabs.Selected+1)
	case ev.home:
		next = 0
	case ev.end:
		next = len(tabs.Labels) - 1
	default:
		return
	}
	w.selectTab(item, next)
}

func (w *gpuWindow) openMenuList(item placedNode) {
	if !item.focusable() {
		return
	}
	item.state.menu = item.node.value.(Menu).firstEnabled()
	w.scene.focus = item.node.key
	w.openChoice = ""
	w.openMenu = item.node.key
}

func (w *gpuWindow) pickMenu(item placedNode, index int) {
	menu := item.node.value.(Menu)
	if index >= 0 && index < len(menu.Items) && menu.Items[index].enabled() {
		w.scene.focus = item.node.key
		menu.Items[index].Action()
		w.refresh()
	}
}

func (w *gpuWindow) menuKeys(item placedNode, ev keyEvents, activate bool) {
	menu := item.node.value.(Menu)
	switch {
	case ev.escape:
		w.openMenu = ""
	case ev.up:
		item.state.menu = menu.step(item.state.menu, -1)
	case ev.down:
		item.state.menu = menu.step(item.state.menu, 1)
	case activate:
		w.openMenu = ""
		w.pickMenu(item, item.state.menu)
	}
}

// dismissDialog runs the cancel callback for Escape and outside clicks.
func (w *gpuWindow) dismissDialog(item placedNode) {
	w.confirmInput()
	if onCancel := item.node.value.(Dialog).OnCancel; onCancel != nil {
		onCancel()
		w.refresh()
	}
}

func (w *gpuWindow) pressToggle(item placedNode) {
	if item.focusable() {
		w.scene.focus = item.node.key
		item.rememberGridFocus()
		toggle := item.node.value.(Toggle)
		toggle.Change(!toggle.Checked)
		w.refresh()
	}
}

func (w *gpuWindow) gridKeys(item placedNode, ev keyEvents) bool {
	tile := item.grid
	var direction nativeframe.GridDirection
	switch {
	case ev.left:
		direction = nativeframe.GridLeft
	case ev.right:
		direction = nativeframe.GridRight
	case ev.up:
		direction = nativeframe.GridUp
	case ev.down:
		direction = nativeframe.GridDown
	case ev.home:
		direction = nativeframe.GridFirst
	case ev.end:
		direction = nativeframe.GridLast
	case ev.enter && item.node.kind == checkboxNode && tile.grid.list.Rows[tile.index].Enabled:
		for _, other := range w.scene.items {
			if other.grid != nil && other.grid.grid.list == tile.grid.list && other.grid.index == tile.index && other.grid.open {
				other.node.value.(Button).Press()
				w.refresh()
				break
			}
		}
		return true
	default:
		return false
	}
	index := nativeframe.MoveGridFocus(tile.grid.list.Rows, tile.columns, tile.index, direction)
	if index >= 0 {
		for _, other := range w.scene.items {
			if other.grid != nil && other.grid.grid.list == tile.grid.list && other.grid.index == index && !other.grid.open {
				w.scene.request(other.node.key)
				break
			}
		}
	}
	return true
}

func (w *gpuWindow) tableKeys(item placedNode, ev keyEvents) {
	table, v := item.node.value.(Table), item.state.viewport
	row := table.Selected
	if item.node.table != nil {
		w.screenTableKeys(item, table, ev)
		return
	}
	if row < 0 {
		row = v.top - 1
	}
	switch {
	case ev.up:
		w.selectRow(item, max(0, row-1))
	case ev.down:
		w.selectRow(item, row+1)
	case ev.pageUp:
		w.selectRow(item, max(0, row-v.page))
	case ev.pageDown:
		w.selectRow(item, min(table.Count-1, row+v.page))
	case ev.home:
		w.selectRow(item, 0)
	case ev.end:
		w.selectRow(item, table.Count-1)
	case ev.enter && item.node.activateRow != nil && table.Selected >= 0 && table.Selected < table.Count:
		item.node.activateRow(table.Selected)
		w.refresh()
	case ev.controlC:
		w.copyMessage(table.Copy)
	}
}

func (w *gpuWindow) screenTableKeys(item placedNode, table Table, ev keyEvents) {
	view := item.state.viewport
	row, step := table.Selected, 1
	switch {
	case ev.enter:
		if item.canSelectRow(row) {
			item.node.table.activate(item.node.table.Rows[row].ID)
			w.refresh()
		}
		return
	case ev.up, ev.pageUp:
		step = -1
		if row < 0 {
			row = min(table.Count, view.top+view.page)
		}
		jump := 1
		if ev.pageUp {
			jump = max(1, view.page)
		}
		row = max(0, row-jump)
	case ev.down, ev.pageDown:
		if row < 0 {
			row = view.top
		} else if ev.pageDown {
			row = min(table.Count-1, row+max(1, view.page))
		} else {
			row = min(table.Count-1, row+1)
		}
	case ev.home:
		row = 0
	case ev.end:
		row, step = table.Count-1, -1
	default:
		return
	}
	for ; row >= 0 && row < table.Count; row += step {
		if item.canSelectRow(row) {
			w.selectRow(item, row)
			return
		}
	}
}

func (w *gpuWindow) copyMessage(value string) {
	if value == "" {
		return
	}
	w.copyText(value)
}

func (w *gpuWindow) copyText(value string) bool {
	if w.kb().writeClipboard(value) {
		w.status = "Message copied"
		return true
	} else {
		w.status = "Could not copy the message"
	}
	return false
}
