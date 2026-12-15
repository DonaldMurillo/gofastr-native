package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/hajimehoshi/ebiten/v2"
	"golang.org/x/sys/windows"
)

const (
	secondaryGPUClassName = "GoFastrDesktopSecondaryGPU"

	wmSecPaint         = 0x000f
	wmSecEraseBkgnd    = 0x0014
	wmSecShowWindow    = 0x0018
	wmSecGetMinMaxInfo = 0x0024
	wmSecSetCursor     = 0x0020
	wmSecSetFocus      = 0x0007
	wmSecKillFocus     = 0x0008
	wmSecKeyDown       = 0x0100
	wmSecKeyUp         = 0x0101
	wmSecChar          = 0x0102
	wmSecSysKeyDown    = 0x0104
	wmSecSysKeyUp      = 0x0105
	wmSecMouseWheel    = 0x020a
	wmSecDPIChanged    = 0x02e0

	secSizeMinimized = 1
	secHTClient      = 1
	secSRCCOPY       = 0x00cc0020
	secDIBRGBColors  = 0
	secIDCArrow      = 32512
	secIDCSizeWE     = 32644
	secSWShowNormal  = 1
	secSWRestore     = 9
	secSWPNoZOrder   = 0x0004
	secSWPNoActivate = 0x0010
)

var (
	shell32Sec            = windows.NewLazySystemDLL("shell32.dll")
	secDragAcceptFiles    = shell32Sec.NewProc("DragAcceptFiles")
	secGetDC              = user32.NewProc("GetDC")
	secReleaseDC          = user32.NewProc("ReleaseDC")
	secBeginPaint         = user32.NewProc("BeginPaint")
	secEndPaint           = user32.NewProc("EndPaint")
	secSetForeground      = user32.NewProc("SetForegroundWindow")
	secBringWindowToTop   = user32.NewProc("BringWindowToTop")
	secSetCursor          = user32.NewProc("SetCursor")
	secIsIconic           = user32.NewProc("IsIconic")
	secFillRect           = user32.NewProc("FillRect")
	secSetWindowPos       = user32.NewProc("SetWindowPos")
	secCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	secDeleteDC           = gdi32.NewProc("DeleteDC")
	secCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	secSelectObject       = gdi32.NewProc("SelectObject")
	secDeleteObject       = gdi32.NewProc("DeleteObject")
	secBitBlt             = gdi32.NewProc("BitBlt")
	secCreateSolidBrush   = gdi32.NewProc("CreateSolidBrush")

	secondaryGPUWindows sync.Map // HWND -> *secondaryGPUWindow
)

type paintStruct struct {
	HDC         uintptr
	Erase       int32
	Paint       rect
	Restore     int32
	IncUpdate   int32
	RGBReserved [32]byte
}

type minMaxInfo struct {
	Reserved     point
	MaxSize      point
	MaxPosition  point
	MinTrackSize point
	MaxTrackSize point
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

var initSecondaryGPUClass = sync.OnceValues(func() (uintptr, error) {
	instance, _, err := getModule.Call(0)
	if instance == 0 {
		return 0, err
	}
	cursor, _, _ := loadCursor.Call(0, secIDCArrow)
	class := windowClass{
		Proc:     windows.NewCallback(secondaryGPUWndProc),
		Instance: instance,
		Cursor:   cursor,
		Name:     wide(secondaryGPUClassName),
	}
	class.Size = uint32(unsafe.Sizeof(class))
	if ok, _, err := registerClass.Call(uintptr(unsafe.Pointer(&class))); ok == 0 {
		return 0, fmt.Errorf("register secondary GPU window: %w", err)
	}
	runtime.KeepAlive(class.Name)
	return instance, nil
})

func runPlatformScreens(ctx context.Context, app nativeframe.App, dir string) error {
	host, err := newWindowsGPUHost(ctx, app, dir)
	if err != nil {
		return err
	}
	runErr := runGPUWindow(host.primary, host.primaryScreens.updates, host)
	cleanupErr := host.finish()
	return errors.Join(runErr, cleanupErr)
}

// gpuMultiWindowHost coordinates the primary Ebitengine GPU window and up to
// maxSecondaryWindows independent Windows secondary GPU windows sharing one
// DirectX device and main UI thread.
type gpuMultiWindowHost struct {
	ctx context.Context
	app nativeframe.App
	dir string

	sessions        gpuWindowSessions
	keepAwake       *winhost.KeepAwakeGroup
	keepAwakeClosed bool

	primaryFileCancel context.CancelFunc
	primaryScreens    *screens
	primary           *gpuWindow
	primaryClosed     bool

	nextID    uintptr
	secondary []*secondaryGPUWindow

	shuttingDown bool
	err          error

	// Hooks for tests to run without creating real Win32 windows or calling
	// Ebitengine main-thread primitives.
	runMain   func(func())
	hideMain  func()
	setFPS    func(ebiten.FPSModeType)
	wake      func()
	newWindow func(title string) (*secondaryGPUWindow, error)
	onFocus   func(*secondaryGPUWindow)
	runner    nativeframe.Runner
	after     func(time.Duration, func()) func() bool
}

type windowsGPUHostOptions struct {
	runMain   func(func())
	hideMain  func()
	setFPS    func(ebiten.FPSModeType)
	wake      func()
	newWindow func(title string) (*secondaryGPUWindow, error)
	onFocus   func(*secondaryGPUWindow)
	runner    nativeframe.Runner
	after     func(time.Duration, func()) func() bool
	keepAwake *winhost.KeepAwakeGroup
}

func newWindowsGPUHost(ctx context.Context, app nativeframe.App, dir string) (*gpuMultiWindowHost, error) {
	return newWindowsGPUHostWithOptions(ctx, app, dir, windowsGPUHostOptions{})
}

func newWindowsGPUHostWithOptions(ctx context.Context, app nativeframe.App, dir string, opts windowsGPUHostOptions) (*gpuMultiWindowHost, error) {
	h := &gpuMultiWindowHost{
		ctx:       ctx,
		app:       app,
		dir:       dir,
		keepAwake: opts.keepAwake,
		runMain:   opts.runMain,
		hideMain:  opts.hideMain,
		setFPS:    opts.setFPS,
		wake:      opts.wake,
		newWindow: opts.newWindow,
		onFocus:   opts.onFocus,
		runner:    opts.runner,
		after:     opts.after,
	}
	if h.keepAwake == nil {
		h.keepAwake = winhost.NewKeepAwakeGroup()
	}
	if h.runMain == nil {
		h.runMain = ebiten.RunOnMainThread
	}
	if h.hideMain == nil {
		h.hideMain = func() { ebiten.SetWindowVisible(false) }
	}
	if h.setFPS == nil {
		h.setFPS = ebiten.SetFPSMode
	}
	if h.wake == nil {
		h.wake = ebiten.ScheduleFrame
	}
	fileCtx, cancelFiles := context.WithCancel(ctx)
	h.primaryFileCancel = cancelFiles
	wrappedApp := h.sessions.controllerApp(app)
	w := newScreensWithHost(wrappedApp, dir, h.runner, h.after, platformFileDialogsFor(fileCtx, findGPUWindow), platformPDFDecoder(), screensHostOptions{
		openWindow: func(route string) { h.openSecondary(wScreensRef(h), route) },
		ownerHWND:  findGPUWindow,
		keepAwake:  h.keepAwake,
	})
	w.bindServices = func(serviceCtx context.Context) {
		w.services = w.platformServices(serviceCtx)
	}
	w.startServices(ctx)
	h.primaryScreens = w
	primary, err := newGPUWindow(ctx, w.view)
	if err != nil {
		cancelFiles()
		_ = w.stopServices()
		_ = h.sessions.stopApp()
		return nil, err
	}
	primary.onAnimate = func(bool) { h.syncFPSMode() }
	primary.scheduleFrame = h.wake
	h.primary = primary
	return h, nil
}

func wScreensRef(h *gpuMultiWindowHost) *screens {
	return h.primaryScreens
}

func (h *gpuMultiWindowHost) Layout(width, height int) (int, int) {
	return h.primary.Layout(width, height)
}

func (h *gpuMultiWindowHost) LayoutF(width, height float64) (float64, float64) {
	return h.primary.LayoutF(width, height)
}

func (h *gpuMultiWindowHost) syncFPSMode() {
	if h.setFPS == nil {
		return
	}
	if !h.primaryClosed && (h.primary.firstFrame || h.primary.current.Animate) {
		h.setFPS(ebiten.FPSModeVsyncOn)
		return
	}
	for _, sec := range h.secondary {
		if !sec.closing && sec.shown && sec.win.current.Animate {
			h.setFPS(ebiten.FPSModeVsyncOn)
			return
		}
	}
	h.setFPS(ebiten.FPSModeVsyncOffMinimum)
}

func (h *gpuMultiWindowHost) openSecondary(requester *screens, route string) {
	if h.shuttingDown || h.ctx.Err() != nil {
		return
	}
	for _, existing := range slices.Clone(h.secondary) {
		if !existing.closing && existing.destroyed.Load() {
			h.closeSecondary(existing)
		}
	}
	h.nextID++
	id := h.nextID
	owner, err := h.sessions.reserve(route, id)
	if err != nil {
		if requester != nil {
			requester.Alert(err.Error())
		}
		return
	}
	if owner != id {
		for _, existing := range h.secondary {
			if existing.id == owner {
				if !existing.closing && existing.screens.controller.Started() {
					if h.onFocus != nil {
						h.onFocus(existing)
					} else {
						existing.focusWindow(h.runMain)
					}
				}
				return
			}
		}
		return
	}

	var sec *secondaryGPUWindow
	if h.newWindow != nil {
		sec, err = h.newWindow(h.app.Name)
		if err == nil {
			sec.id = id
			sec.route = route
			sec.host = h
			if sec.destroyedWake == nil {
				sec.destroyedWake = make(chan struct{}, 1)
			}
		}
	} else {
		sec, err = h.createSecondaryHWND(id, route, h.app.Name)
	}
	if err != nil {
		h.sessions.release(route)
		if requester != nil {
			requester.Alert("Could not open the window. " + err.Error())
		}
		return
	}

	fileCtx, cancelFiles := context.WithCancel(h.ctx)
	sec.fileCancel = cancelFiles

	secScreens := newScreensWithHost(h.sessions.controllerApp(h.app), h.dir, h.runner, h.after,
		platformFileDialogsFor(fileCtx, sec.windowHandle), platformPDFDecoder(), screensHostOptions{
			openWindow: func(target string) { h.openSecondary(sec.screens, target) },
			ownerHWND:  sec.windowHandle,
			keepAwake:  h.keepAwake,
			secondary:  true,
		})
	secScreens.bindServices = func(serviceCtx context.Context) {
		secScreens.services = secScreens.platformServices(serviceCtx)
	}
	secScreens.startServices(h.ctx)
	sec.screens = secScreens

	win, err := newGPUWindow(h.ctx, secScreens.view)
	if err != nil {
		cancelFiles()
		_ = secScreens.stopServices()
		sec.destroyNative(h.runMain)
		h.sessions.release(route)
		if requester != nil {
			requester.Alert("Could not open the window. " + err.Error())
		}
		return
	}
	win.ownerHWND = sec.windowHandle
	win.setTitle = func(title string) { sec.setWindowTitle(h.runMain, title) }
	win.windowVisible = sec.input.isVisible
	win.onAnimate = func(bool) { h.syncFPSMode() }
	win.scheduleFrame = h.wake
	win.setCursor = sec.input.setCursor
	win.kbInput = sec.input.keyboard()
	sec.win = win
	sec.done = make(chan struct{})
	sec.watcherDone = make(chan struct{})
	go sec.watch(h.wake)

	h.secondary = append(h.secondary, sec)
	secScreens.controller.Connect(route, func(connectErr error) {
		if connectErr != nil {
			sec.connectFailed = true
			if requester != nil && !requester.isClosed() {
				requester.Alert("Could not open the window. " + connectErr.Error())
			}
			return
		}
		sec.pendingShow = true
	})
	h.wake()
}

func (h *gpuMultiWindowHost) createSecondaryHWND(id uintptr, route, title string) (*secondaryGPUWindow, error) {
	sec := &secondaryGPUWindow{
		id:            id,
		route:         route,
		host:          h,
		destroyedWake: make(chan struct{}, 1),
	}
	var createErr error
	var clientPx image.Point
	var dpi uint32 = 96
	h.runMain(func() {
		instance, err := initSecondaryGPUClass()
		if err != nil {
			createErr = err
			return
		}
		className, winTitle := wide(secondaryGPUClassName), wide(title)
		const defaultPosition = 0x80000000
		const overlappedWindow = 0x00cf0000
		hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(winTitle)),
			overlappedWindow, defaultPosition, defaultPosition, 1120, 700, 0, 0, instance, 0)
		runtime.KeepAlive(className)
		runtime.KeepAlive(winTitle)
		if hwnd == 0 {
			createErr = fmt.Errorf("create secondary GPU window: %w", err)
			return
		}
		if getDPI.Find() == nil {
			if d, _, _ := getDPI.Call(hwnd); d > 0 {
				dpi = uint32(d)
			}
		}
		var area rect
		getClientRect.Call(hwnd, uintptr(unsafe.Pointer(&area)))
		clientPx = image.Pt(max(1, int(area.Right-area.Left)), max(1, int(area.Bottom-area.Top)))
		sec.input = newSecondaryInput(clientPx, dpi)
		sec.hwnd.Store(hwnd)
		secondaryGPUWindows.Store(hwnd, sec)
		darkTitleBar(hwnd)
		if platformFileDropsAvailable() && secDragAcceptFiles.Find() == nil {
			secDragAcceptFiles.Call(hwnd, 1)
		}
	})
	if createErr != nil {
		return nil, createErr
	}
	if sec.hwnd.Load() == 0 {
		return nil, errors.New("create secondary GPU window: main thread unavailable")
	}
	return sec, nil
}

func (h *gpuMultiWindowHost) Update() (err error) {
	defer func() {
		if err != nil {
			h.shutdownAll()
		}
	}()
	if h.ctx.Err() != nil {
		return ebiten.Termination
	}
	if !h.primaryClosed {
		if h.primary.closeRequested(ebiten.IsWindowBeingClosed()) {
			h.closePrimary()
		} else {
			if updateErr := h.updatePrimaryBody(); updateErr != nil {
				if errors.Is(updateErr, ebiten.Termination) {
					h.closePrimary()
				} else {
					h.err = errors.Join(h.err, updateErr)
					return h.err
				}
			}
		}
	} else {
		// Prevent primary's watch goroutine from re-scheduling idle frames.
		h.primary.dirty.Store(false)
	}

	// Update a snapshot of secondary windows so opening or closing one during
	// Update never mutates the slice being iterated.
	for _, sec := range slices.Clone(h.secondary) {
		if sec.closing {
			continue
		}
		if updateErr := sec.update(); updateErr != nil {
			if errors.Is(updateErr, ebiten.Termination) {
				h.closeSecondary(sec)
			} else {
				h.err = errors.Join(h.err, updateErr)
				h.closeSecondary(sec)
			}
		}
	}

	if h.primaryClosed && len(h.secondary) == 0 {
		return ebiten.Termination
	}
	return nil
}

func (h *gpuMultiWindowHost) updatePrimaryBody() error {
	w := h.primary
	if width := w.layoutSize.X; width != 0 && width != w.viewWidth {
		w.viewWidth = width
		if w.current.resize != nil && w.current.resize(width, w.scene.focus) {
			w.dirty.Store(true)
		}
	}
	w.reportViewport()
	w.syncWindowVisibility(w.isWindowVisible())
	if w.dirty.Swap(false) {
		w.refresh()
	}
	if w.err != nil {
		return w.err
	}
	w.scene.layout(w.layoutSize)
	x, y := ebiten.CursorPositionF()
	w.pointer(w.deviceScale.logicalPoint(x, y))
	w.keyboard()
	w.viewTick(time.Now())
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

func (h *gpuMultiWindowHost) closePrimary() {
	if h.primaryClosed {
		return
	}
	h.primaryClosed = true
	h.primary.confirmInput()
	h.primary.dirty.Store(false)
	h.err = errors.Join(h.err, h.primary.teardownResources())
	if h.primaryFileCancel != nil {
		h.primaryFileCancel()
	}
	h.err = errors.Join(h.err, h.primaryScreens.stopServices())
	if len(h.secondary) > 0 && h.hideMain != nil {
		h.hideMain()
	}
	h.syncFPSMode()
}

func (h *gpuMultiWindowHost) closeSecondary(sec *secondaryGPUWindow) {
	if sec.closing {
		return
	}
	sec.closing = true
	sec.win.confirmInput()
	h.err = errors.Join(h.err, sec.win.teardownResources())
	if sec.surface != nil {
		sec.surface.Deallocate()
		sec.surface = nil
	}
	sec.rgba = nil
	if sec.done != nil {
		close(sec.done)
		<-sec.watcherDone
	}
	if sec.fileCancel != nil {
		sec.fileCancel()
	}
	h.err = errors.Join(h.err, sec.screens.stopServices())
	sec.destroyNative(h.runMain)
	h.sessions.release(sec.route)
	h.secondary = slices.DeleteFunc(h.secondary, func(item *secondaryGPUWindow) bool { return item == sec })
	h.syncFPSMode()
}

func (h *gpuMultiWindowHost) shutdownAll() {
	h.shuttingDown = true
	for _, sec := range slices.Clone(h.secondary) {
		h.closeSecondary(sec)
	}
	if !h.primaryClosed {
		h.closePrimary()
	}
	h.closeKeepAwake(h.runMain)
}

func (h *gpuMultiWindowHost) closeKeepAwake(runMain func(func())) {
	if h.keepAwake == nil || h.keepAwakeClosed {
		return
	}
	ran := false
	if runMain != nil {
		runMain(func() {
			ran = true
			if h.keepAwake.Close() {
				h.keepAwakeClosed = true
			}
		})
	}
	if !ran && h.keepAwake.Close() {
		h.keepAwakeClosed = true
	}
}

func (h *gpuMultiWindowHost) finish() error {
	h.shutdownAll()
	return errors.Join(h.err, h.sessions.stopApp())
}

func (h *gpuMultiWindowHost) Draw(screen *ebiten.Image) {
	if !h.primaryClosed {
		h.primary.Draw(screen)
	}
	for _, sec := range h.secondary {
		sec.draw()
	}
}

type secondaryGPUWindow struct {
	id            uintptr
	route         string
	host          *gpuMultiWindowHost
	hwnd          atomic.Uintptr
	repaint       atomic.Bool
	destroyed     atomic.Bool
	destroyedWake chan struct{}
	hasDIB        atomic.Bool
	screens       *screens
	win           *gpuWindow
	input         *secondaryInput
	fileCancel    context.CancelFunc
	done          chan struct{}
	watcherDone   chan struct{}
	shown         bool
	pendingShow   bool
	connectFailed bool
	closing       bool
	needsDraw     bool
	renderedOnce  bool

	// GPU offscreen texture & pixel readback buffer (game-loop goroutine only).
	surface *ebiten.Image
	rgba    []byte

	// Win32 top-down DIB backing store (main UI thread only).
	dibDC     uintptr
	dibBitmap uintptr
	dibOldObj uintptr
	dibPixels []byte
	dibSize   image.Point
}

func (s *secondaryGPUWindow) windowHandle() uintptr {
	return s.hwnd.Load()
}

func (s *secondaryGPUWindow) watch(wake func()) {
	defer close(s.watcherDone)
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
		wake()
		if ticks == nil {
			if retry == nil {
				retry = time.NewTicker(time.Second / 60)
			} else {
				retry.Reset(time.Second / 60)
			}
			ticks = retry.C
		}
	}
	updates := s.screens.updates
	for {
		select {
		case <-s.done:
			return
		case <-s.win.accessibilityWake:
			s.win.dirty.Store(true)
			requestFrame()
		case <-s.win.tooltipWake:
			s.repaint.Store(true)
			requestFrame()
		case <-s.destroyedWake:
			requestFrame()
		case <-ticks:
			if s.win.dirty.Load() || s.repaint.Load() || s.destroyed.Load() {
				wake()
			} else if settle > 0 {
				settle--
				wake()
			} else {
				retry.Stop()
				ticks = nil
			}
		case _, open := <-updates:
			if !open {
				updates = nil
			} else if !s.win.dirty.Swap(true) {
				requestFrame()
			}
		}
	}
}

func (s *secondaryGPUWindow) update() error {
	if s.destroyed.Load() {
		return ebiten.Termination
	}
	frame := s.input.snapshot()
	if s.win.closeRequested(frame.closePending) {
		return ebiten.Termination
	}
	select {
	case <-s.win.tooltipWake:
		s.needsDraw = true
	default:
	}
	if s.repaint.Swap(false) {
		s.needsDraw = true
	}
	scale := dpiScale(float64(max(uint32(96), frame.dpi)) / 96.0)
	if s.win.deviceScale != scale {
		s.win.deviceScale = scale
		s.win.paintTheme = s.win.theme.scaled(float64(scale))
		s.needsDraw = true
	}
	logical := image.Pt(
		max(1, int(math.Round(float64(max(1, frame.clientPx.X))/float64(scale)))),
		max(1, int(math.Round(float64(max(1, frame.clientPx.Y))/float64(scale)))),
	)
	s.win.layoutSize = logical
	if width := logical.X; width != 0 && width != s.win.viewWidth {
		s.win.viewWidth = width
		if s.win.current.resize != nil && s.win.current.resize(width, s.win.scene.focus) {
			s.win.dirty.Store(true)
		}
		s.needsDraw = true
	}
	s.win.reportViewport()
	if s.shown {
		s.win.syncWindowVisibility(frame.visible)
	}
	if s.win.dirty.Swap(false) || s.pendingShow || s.connectFailed {
		s.win.refresh()
		s.needsDraw = true
	}
	if s.connectFailed {
		return ebiten.Termination
	}
	if s.pendingShow {
		s.pendingShow = false
		s.shown = true
		s.needsDraw = true
		s.input.setShown(true)
		s.showWindow(s.host.runMain)
		s.win.syncWindowVisibility(true)
		s.host.syncFPSMode()
	}
	if s.win.err != nil {
		return s.win.err
	}
	if !s.shown {
		return nil
	}
	s.win.scene.layout(s.win.layoutSize)
	if frame.hasInput || frame.resized {
		s.needsDraw = true
	}
	if frame.hasInput {
		pt := scale.logicalPoint(float64(frame.cursorPx.X), float64(frame.cursorPx.Y))
		s.win.pointerInput(pt, frame.mouseDown, frame.mouseJustPressed, frame.wheelDelta)
		s.win.keyboard()
	}
	s.win.viewTick(time.Now())
	if s.win.viewAnimating {
		s.needsDraw = true
	}
	if s.win.err == nil && s.shown && s.hwnd.Load() != 0 {
		s.win.accessibilityUpdate()
		s.win.appMenuUpdate()
		s.win.updateFileDrops()
	}
	if s.win.visualDirty {
		s.win.visualDirty = false
		s.needsDraw = true
	}
	return s.win.err
}

func (s *secondaryGPUWindow) draw() {
	if s.closing || !s.shown || !s.input.isVisible() {
		return
	}
	clientPx, dpi := s.input.metrics()
	if clientPx.X <= 0 || clientPx.Y <= 0 {
		return
	}
	if !s.needsDraw && s.renderedOnce && !s.win.current.Animate {
		return
	}
	scale := dpiScale(float64(max(uint32(96), dpi)) / 96.0)
	if s.win.deviceScale != scale {
		s.win.deviceScale = scale
		s.win.paintTheme = s.win.theme.scaled(float64(scale))
	}
	logical := image.Pt(
		max(1, int(math.Round(float64(clientPx.X)/float64(scale)))),
		max(1, int(math.Round(float64(clientPx.Y)/float64(scale)))),
	)
	s.win.layoutSize = logical
	s.win.scene.layout(logical)
	if s.surface != nil && s.surface.Bounds().Size() != clientPx {
		s.surface.Deallocate()
		s.surface = nil
	}
	if s.surface == nil {
		s.surface = ebiten.NewImageWithOptions(image.Rectangle{Max: clientPx}, &ebiten.NewImageOptions{Unmanaged: true})
	}
	s.win.Draw(s.surface)
	byteLen := 4 * clientPx.X * clientPx.Y
	if cap(s.rgba) < byteLen {
		s.rgba = make([]byte, byteLen)
	} else {
		s.rgba = s.rgba[:byteLen]
	}
	s.surface.ReadPixels(s.rgba)
	if s.hwnd.Load() != 0 {
		s.host.runMain(func() {
			s.presentOnMain(s.rgba, clientPx)
		})
	}
	s.needsDraw = false
	s.renderedOnce = true
}

func (s *secondaryGPUWindow) presentOnMain(rgba []byte, size image.Point) {
	hwnd := s.hwnd.Load()
	if hwnd == 0 || size.X <= 0 || size.Y <= 0 {
		return
	}
	if !s.ensureDIB(size) {
		return
	}
	copyRGBAToBGRA(s.dibPixels, rgba)
	dc, _, _ := secGetDC.Call(hwnd)
	if dc != 0 {
		secBitBlt.Call(dc, 0, 0, uintptr(size.X), uintptr(size.Y), s.dibDC, 0, 0, secSRCCOPY)
		secReleaseDC.Call(hwnd, dc)
	}
}

func (s *secondaryGPUWindow) ensureDIB(size image.Point) bool {
	if s.dibDC != 0 && s.dibBitmap != 0 && s.dibSize == size {
		return true
	}
	s.freeDIB()
	dc, _, _ := secCreateCompatibleDC.Call(0)
	if dc == 0 {
		return false
	}
	info := bitmapInfo{
		Header: bitmapInfoHeader{
			Size:     uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			Width:    int32(size.X),
			Height:   -int32(size.Y), // top-down DIB
			Planes:   1,
			BitCount: 32,
		},
	}
	var bits unsafe.Pointer
	bmp, _, _ := secCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&info)), secDIBRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		secDeleteDC.Call(dc)
		return false
	}
	oldObj, _, _ := secSelectObject.Call(dc, bmp)
	s.dibDC = dc
	s.dibBitmap = bmp
	s.dibOldObj = oldObj
	s.dibSize = size
	s.dibPixels = unsafe.Slice((*byte)(bits), 4*size.X*size.Y)
	s.hasDIB.Store(true)
	return true
}

func (s *secondaryGPUWindow) freeDIB() {
	if s.dibDC != 0 {
		if s.dibOldObj != 0 {
			secSelectObject.Call(s.dibDC, s.dibOldObj)
			s.dibOldObj = 0
		}
		if s.dibBitmap != 0 {
			secDeleteObject.Call(s.dibBitmap)
			s.dibBitmap = 0
		}
		secDeleteDC.Call(s.dibDC)
		s.dibDC = 0
	}
	s.dibPixels = nil
	s.dibSize = image.Point{}
	s.hasDIB.Store(false)
}

func (s *secondaryGPUWindow) paintOnMain(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := secBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	if s.dibDC != 0 && s.dibSize.X > 0 && s.dibSize.Y > 0 {
		secBitBlt.Call(hdc, 0, 0, uintptr(s.dibSize.X), uintptr(s.dibSize.Y), s.dibDC, 0, 0, secSRCCOPY)
	} else {
		var area rect
		getClientRect.Call(hwnd, uintptr(unsafe.Pointer(&area)))
		// COLORREF is 0x00BBGGRR matching background {22, 25, 30}.
		colorRef := uintptr(uint32(background.R) | uint32(background.G)<<8 | uint32(background.B)<<16)
		brush, _, _ := secCreateSolidBrush.Call(colorRef)
		if brush != 0 {
			secFillRect.Call(hdc, uintptr(unsafe.Pointer(&area)), brush)
			secDeleteObject.Call(brush)
		}
	}
	secEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
}

func (s *secondaryGPUWindow) setWindowTitle(runMain func(func()), title string) {
	if s.hwnd.Load() == 0 {
		return
	}
	runMain(func() {
		if hwnd := s.hwnd.Load(); hwnd != 0 {
			setText(hwnd, title)
		}
	})
}

func (s *secondaryGPUWindow) showWindow(runMain func(func())) {
	if s.hwnd.Load() == 0 {
		return
	}
	title := s.win.current.Title
	runMain(func() {
		hwnd := s.hwnd.Load()
		if hwnd == 0 {
			return
		}
		setText(hwnd, title)
		showWindow.Call(hwnd, secSWShowNormal)
		secBringWindowToTop.Call(hwnd)
		secSetForeground.Call(hwnd)
		setFocus.Call(hwnd)
	})
}

func (s *secondaryGPUWindow) focusWindow(runMain func(func())) {
	if s.hwnd.Load() == 0 {
		return
	}
	runMain(func() {
		activateSecondaryWindow(s.hwnd.Load())
	})
}

func activateSecondaryWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	if iconic, _, _ := secIsIconic.Call(hwnd); iconic != 0 {
		showWindow.Call(hwnd, secSWRestore)
	} else {
		showWindow.Call(hwnd, secSWShowNormal)
	}
	secBringWindowToTop.Call(hwnd)
	secSetForeground.Call(hwnd)
	setFocus.Call(hwnd)
}

func (s *secondaryGPUWindow) destroyNative(runMain func(func())) {
	if s.hwnd.Load() == 0 && !s.hasDIB.Load() {
		return
	}
	destroy := func() {
		s.freeDIB()
		if hwnd := s.hwnd.Swap(0); hwnd != 0 {
			secondaryGPUWindows.Delete(hwnd)
			destroyWindow.Call(hwnd)
		}
	}
	ran := false
	if runMain != nil {
		runMain(func() {
			ran = true
			destroy()
		})
	}
	if !ran {
		destroy()
	}
}

func secKeyHeld(vk uintptr) bool {
	state, _, _ := getKeyState.Call(vk)
	return int16(state) < 0
}

func secondaryGPUWndProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	if value, ok := secondaryGPUWindows.Load(hwnd); ok {
		s := value.(*secondaryGPUWindow)
		switch msg {
		case wmClose:
			s.input.requestClose()
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			return 0
		case wmSecEraseBkgnd:
			return 1
		case wmSecPaint:
			s.paintOnMain(hwnd)
			return 0
		case wmSize:
			w := int(int16(lparam & 0xffff))
			h := int(int16((lparam >> 16) & 0xffff))
			s.input.setSize(w, h, wparam == secSizeMinimized)
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			return 0
		case wmSecShowWindow:
			s.input.setShown(wparam != 0)
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
		case wmSecDPIChanged:
			dpi := uint32(wparam & 0xffff)
			s.input.setDPI(dpi)
			if lparam != 0 {
				// WM_DPICHANGED supplies a suggested RECT pointer valid for this callback.
				suggested := *(**rect)(unsafe.Pointer(&lparam))
				secSetWindowPos.Call(hwnd, 0,
					uintptr(suggested.Left), uintptr(suggested.Top),
					uintptr(suggested.Right-suggested.Left), uintptr(suggested.Bottom-suggested.Top),
					secSWPNoZOrder|secSWPNoActivate)
			}
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			return 0
		case wmSecGetMinMaxInfo:
			if lparam != 0 {
				// WM_GETMINMAXINFO supplies a MINMAXINFO pointer valid for this callback.
				mmi := *(**minMaxInfo)(unsafe.Pointer(&lparam))
				_, dpi := s.input.metrics()
				if dpi == 0 {
					dpi = 96
				}
				mmi.MinTrackSize.X = int32((720*int(dpi) + 48) / 96)
				mmi.MinTrackSize.Y = int32((400*int(dpi) + 48) / 96)
				return 0
			}
		case wmSecSetCursor:
			if lparam&0xffff == secHTClient {
				cursorID := uintptr(secIDCArrow)
				if s.input.cursor() == ebiten.CursorShapeEWResize {
					cursorID = secIDCSizeWE
				}
				if cursor, _, _ := loadCursor.Call(0, cursorID); cursor != 0 {
					secSetCursor.Call(cursor)
					return 1
				}
			}
		case wmMouseMove:
			x := int(int16(lparam & 0xffff))
			y := int(int16((lparam >> 16) & 0xffff))
			s.input.setMouseMove(x, y)
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			return 0
		case wmLeftDown:
			setFocus.Call(hwnd)
			setCapture.Call(hwnd)
			x := int(int16(lparam & 0xffff))
			y := int(int16((lparam >> 16) & 0xffff))
			s.input.setMouseButton(true, x, y)
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			return 0
		case wmLeftUp:
			releaseCapture.Call()
			x := int(int16(lparam & 0xffff))
			y := int(int16((lparam >> 16) & 0xffff))
			s.input.setMouseButton(false, x, y)
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			return 0
		case wmCaptureChange:
			s.input.cancelCapture()
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
		case wmSecMouseWheel:
			delta := float64(int16(wparam>>16)) / 120.0
			s.input.addWheel(delta)
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			return 0
		case wmSecSetFocus:
			s.input.setFocus(true)
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			return 0
		case wmSecKillFocus:
			s.input.setFocus(false)
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			return 0
		case wmSecKeyDown, wmSecSysKeyDown:
			s.input.keyEvent(true, uint32(wparam), lparam,
				secKeyHeld(0x11), secKeyHeld(0x10), secKeyHeld(0x12), secKeyHeld(0x5b) || secKeyHeld(0x5c))
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			if msg == wmSecKeyDown {
				return 0
			}
		case wmSecKeyUp, wmSecSysKeyUp:
			s.input.keyEvent(false, uint32(wparam), lparam,
				secKeyHeld(0x11), secKeyHeld(0x10), secKeyHeld(0x12), secKeyHeld(0x5b) || secKeyHeld(0x5c))
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			if msg == wmSecKeyUp {
				return 0
			}
		case wmSecChar:
			s.input.pushUTF16(uint16(wparam))
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
			return 0
		case wmNCDestroy:
			s.freeDIB()
			s.hwnd.Store(0)
			secondaryGPUWindows.Delete(hwnd)
			s.destroyed.Store(true)
			if s.destroyedWake != nil {
				select {
				case s.destroyedWake <- struct{}{}:
				default:
				}
			}
			if s.host != nil && s.host.wake != nil {
				s.host.wake()
			}
		}
	}
	result, _, _ := defWindowProc.Call(hwnd, uintptr(msg), wparam, lparam)
	return result
}
