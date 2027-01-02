package webview2

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/internal/webhost"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	registerClassEx     = user32.NewProc("RegisterClassExW")
	createWindowEx      = user32.NewProc("CreateWindowExW")
	defWindowProc       = user32.NewProc("DefWindowProcW")
	getMessage          = user32.NewProc("GetMessageW")
	translateMessage    = user32.NewProc("TranslateMessage")
	dispatchMessage     = user32.NewProc("DispatchMessageW")
	postMessage         = user32.NewProc("PostMessageW")
	postQuitMessage     = user32.NewProc("PostQuitMessage")
	showWindow          = user32.NewProc("ShowWindow")
	destroyWindow       = user32.NewProc("DestroyWindow")
	getClientRect       = user32.NewProc("GetClientRect")
	setWindowText       = user32.NewProc("SetWindowTextW")
	messageBox          = user32.NewProc("MessageBoxW")
	loadCursor          = user32.NewProc("LoadCursorW")
	loadIcon            = user32.NewProc("LoadIconW")
	getWindowPlacement  = user32.NewProc("GetWindowPlacement")
	setWindowPlacement  = user32.NewProc("SetWindowPlacement")
	monitorFromRect     = user32.NewProc("MonitorFromRect")
	monitorFromWindow   = user32.NewProc("MonitorFromWindow")
	getMonitorInfo      = user32.NewProc("GetMonitorInfoW")
	getWindowLongPtr    = user32.NewProc("GetWindowLongPtrW")
	setWindowLongPtr    = user32.NewProc("SetWindowLongPtrW")
	setWindowPos        = user32.NewProc("SetWindowPos")
	getKeyState         = user32.NewProc("GetKeyState")
	getDpiForWindow     = user32.NewProc("GetDpiForWindow")
	dwmapi              = windows.NewLazySystemDLL("dwmapi.dll")
	dwmSetAttribute     = dwmapi.NewProc("DwmSetWindowAttribute")
	gdi32               = windows.NewLazySystemDLL("gdi32.dll")
	createSolidBrush    = gdi32.NewProc("CreateSolidBrush")
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	shellExecute        = shell32.NewProc("ShellExecuteW")
	kernel32            = windows.NewLazySystemDLL("kernel32.dll")
	getModuleHandle     = kernel32.NewProc("GetModuleHandleW")
	setCurrentProcessID = kernel32.NewProc("SetCurrentProcessExplicitAppUserModelID")
)

// Window messages and styles.
const (
	wmDestroy        = 0x0002
	wmMove           = 0x0003
	wmSize           = 0x0005
	wmSetFocus       = 0x0007
	wmClose          = 0x0010
	wmSettingChange  = 0x001A
	wmGetMinMaxInfo  = 0x0024
	wmDpiChanged     = 0x02E0
	wmApp            = 0x8000
	wmRun            = wmApp + 1
	wsOverlappedWnd  = 0x00CF0000
	cwUseDefault     = 0x80000000
	gwlStyle         = ^uintptr(15) // -16
	swpNoZOrder      = 0x0004
	swpNoActivate    = 0x0010
	swpFrameChanged  = 0x0020
	swpNoOwnerZOrder = 0x0200
	swShowNormal     = 1
	swShowMaximized  = 3
	mbIconError      = 0x10
	mbIconWarning    = 0x30
	mbYesNo          = 0x04
	idYes            = 6
)

// WebView2 COM slots the host calls.
const (
	envCreateController      = 3
	envCreateResponse        = 4
	ctlPutIsVisible          = 4
	ctlPutBounds             = 6
	ctlMoveFocus             = 12
	ctlAddAcceleratorKey     = 19
	ctlNotifyPositionChanged = 23
	ctlClose                 = 24
	ctlGetCoreWebView2       = 25
	ctl2PutBackgroundColor   = 27
	wvGetSettings            = 3
	wvNavigate               = 5
	wvAddScriptOnCreated     = 27
	wvAddNavigationStarting  = 7
	wvReload                 = 31
	wvPostWebMessageAsString = 33
	wvAddWebMessageReceived  = 34
	wvGoBack                 = 40
	wvGoForward              = 41
	wvAddNewWindowRequested  = 44
	wvAddTitleChanged        = 46
	wvGetDocumentTitle       = 48
	wvAddFullScreenChanged   = 52
	wvGetContainsFullScreen  = 54
	wvAddWebResourceRequest  = 55
	wvAddWebResourceFilter   = 57
	setPutStatusBar          = 10
	setPutDevTools           = 12
	setPutContextMenus       = 14
	setPutHostObjects        = 16
)

var iidController2 = windows.GUID{Data1: 0xc979903e, Data2: 0xd4ca, Data3: 0x4228, Data4: [8]byte{0x92, 0xeb, 0x47, 0xee, 0x3f, 0xa9, 0x6e, 0xab}}

// maxRequestBody caps a request body the host reads for Handle.
const maxRequestBody = 64 << 20

// Main runs app in a window until the window closes and returns the
// process exit code. A generated main package calls it.
func Main(app App) int {
	err := Run(app)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errNoRuntime):
		text, title := wide(missingRuntime(app.Name)), wide(app.Name)
		answer, _, _ := messageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), mbYesNo|mbIconWarning)
		runtime.KeepAlive(text)
		runtime.KeepAlive(title)
		if answer == idYes {
			openExternal(0, runtimeDownload)
		}
	default:
		showError(0, app.Name, err.Error())
	}
	return 1
}

// Run opens the window, starts the app with its data in DataDir(app.ID)
// and returns when the window closes, after the app's Stop.
func Run(app App) error {
	if err := app.Validate(); err != nil {
		return err
	}
	if _, err := runtimeDLL(); err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	coInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
	dir, err := DataDir(app.ID)
	if err != nil {
		return err
	}
	h := &host{app: app, dir: dir, answers: map[string]webhost.BridgeAnswer{}, streams: map[string]*pageStream{}}
	if err := h.open(); err != nil {
		return err
	}
	if err := createEnvironment(userDataDir(dir), h.environmentReady); err != nil {
		destroyWindow.Call(h.hwnd)
		return err
	}
	go func() {
		err := app.Start(dir, Origin)
		h.post(func() { h.appStarted(err) })
	}()
	h.loop()
	h.closeStreams()
	return app.Stop()
}

// DataDir is the app's private data directory, %LOCALAPPDATA%\<id>,
// created if missing.
func DataDir(id string) (string, error) {
	root, err := os.UserCacheDir() // %LOCALAPPDATA% on Windows
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, id)
	return dir, os.MkdirAll(dir, 0o700)
}

// host is the one window and its web view. Its fields are used on the
// window's thread only, except the queue.
type host struct {
	app        App
	dir        string
	hwnd       uintptr
	env        uintptr
	controller uintptr
	webview    uintptr
	started    bool // app.Start returned nil
	navigated  bool
	// answers holds native form answers until the web view loads them.
	answers map[string]webhost.BridgeAnswer
	// streams are the open EventSource streams, by eventsource.js ID.
	streams map[string]*pageStream

	fullScreen bool
	saved      windowPlacement // the placement before full screen
	savedStyle uintptr

	mu    sync.Mutex
	queue []func()
}

// theHost is the window's host; the program has one window.
var theHost *host

// windowPlacement is WINDOWPLACEMENT: 44 bytes, which SetWindowPlacement
// checks.
type windowPlacement struct {
	length, flags, showCmd uint32
	minPos, maxPos         [2]int32
	normal                 rect
}

type rect struct{ left, top, right, bottom int32 }

type msg struct {
	hwnd           uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	pt             [2]int32
	private        uint32
}

type wndClassEx struct {
	size, style                   uint32
	wndProc                       uintptr
	clsExtra, wndExtra            int32
	instance, icon, cursor, brush uintptr
	menuName, className           *uint16
	iconSm                        uintptr
}

type monitorInfo struct {
	size          uint32
	monitor, work rect
	flags         uint32
}

var wndProcCallback = windows.NewCallback(func(hwnd, message, wParam, lParam uintptr) uintptr {
	if h := theHost; h != nil && h.hwnd == hwnd {
		if r, ok := h.handle(uint32(message), wParam, lParam); ok {
			return r
		}
	}
	r, _, _ := defWindowProc.Call(hwnd, message, wParam, lParam)
	return r
})

// open creates the window where it was last closed and shows it.
func (h *host) open() error {
	instance, _, _ := getModuleHandle.Call(0)
	className := wide("GofastrWebView2Window")
	cursor, _, _ := loadCursor.Call(0, 32512) // IDC_ARROW
	icon, _, _ := loadIcon.Call(0, 32512)     // IDI_APPLICATION
	brush, _, _ := createSolidBrush.Call(backgroundRGB(darkMode()))
	wc := wndClassEx{style: 0x0003, wndProc: wndProcCallback, instance: instance, icon: icon, cursor: cursor, brush: brush, className: className, iconSm: icon}
	wc.size = uint32(unsafe.Sizeof(wc))
	if atom, _, err := registerClassEx.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return fmt.Errorf("webview2: register the window class: %w", err)
	}
	title := wide(h.app.Name)
	theHost = h
	hwnd, _, err := createWindowEx.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWnd, cwUseDefault, cwUseDefault, cwUseDefault, cwUseDefault, 0, 0, instance, 0)
	runtime.KeepAlive(className)
	runtime.KeepAlive(title)
	if hwnd == 0 {
		return fmt.Errorf("webview2: create the window: %w", err)
	}
	h.hwnd = hwnd
	h.applyTheme()
	show := uintptr(swShowNormal)
	if p, ok := loadPlacement(h.dir); ok && onScreen(p) {
		wp := windowPlacement{showCmd: swShowNormal, normal: rect{int32(p.X), int32(p.Y), int32(p.X + p.W), int32(p.Y + p.H)}}
		wp.length = uint32(unsafe.Sizeof(wp))
		if p.Maximized {
			wp.showCmd, show = swShowMaximized, swShowMaximized
		}
		setWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp)))
	}
	showWindow.Call(hwnd, show)
	return nil
}

// onScreen reports whether a saved placement still lands on a monitor.
func onScreen(p placement) bool {
	r := rect{int32(p.X), int32(p.Y), int32(p.X + p.W), int32(p.Y + p.H)}
	m, _, _ := monitorFromRect.Call(uintptr(unsafe.Pointer(&r)), 0) // MONITOR_DEFAULTTONULL
	return m != 0
}

// loop runs the window's messages until it closes.
func (h *host) loop() {
	var m msg
	for {
		r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		translateMessage.Call(uintptr(unsafe.Pointer(&m)))
		dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// post runs fn on the window's thread.
func (h *host) post(fn func()) {
	h.mu.Lock()
	h.queue = append(h.queue, fn)
	h.mu.Unlock()
	postMessage.Call(h.hwnd, wmRun, 0, 0)
}

func (h *host) handle(message uint32, wParam, lParam uintptr) (uintptr, bool) {
	switch message {
	case wmRun:
		h.mu.Lock()
		queue := h.queue
		h.queue = nil
		h.mu.Unlock()
		for _, fn := range queue {
			fn()
		}
		return 0, true
	case wmSize:
		h.resize()
	case wmMove:
		if h.controller != 0 {
			call(h.controller, ctlNotifyPositionChanged)
		}
	case wmSetFocus:
		if h.controller != 0 {
			call(h.controller, ctlMoveFocus, 0) // COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC
		}
	case wmGetMinMaxInfo:
		dpi := h.dpi()
		info := (*[10]int32)(ptr(lParam)) // MINMAXINFO: ptMinTrackSize is the fourth point
		info[6], info[7] = int32(480*dpi/96), int32(400*dpi/96)
		return 0, true
	case wmDpiChanged:
		r := (*rect)(ptr(lParam))
		setWindowPos.Call(h.hwnd, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), swpNoZOrder|swpNoActivate)
		return 0, true
	case wmSettingChange:
		if lParam != 0 && windows.UTF16PtrToString((*uint16)(ptr(lParam))) == "ImmersiveColorSet" {
			h.applyTheme()
		}
	case wmClose:
		h.savePlacement()
		destroyWindow.Call(h.hwnd)
		return 0, true
	case wmDestroy:
		if h.controller != 0 {
			call(h.controller, ctlClose)
		}
		postQuitMessage.Call(0)
		return 0, true
	}
	return 0, false
}

func (h *host) dpi() int {
	if getDpiForWindow.Find() != nil {
		return 96
	}
	d, _, _ := getDpiForWindow.Call(h.hwnd)
	if d == 0 {
		return 96
	}
	return int(d)
}

// resize fits the web view to the window's client area.
func (h *host) resize() {
	if h.controller == 0 {
		return
	}
	var r rect
	getClientRect.Call(h.hwnd, uintptr(unsafe.Pointer(&r)))
	call(h.controller, ctlPutBounds, rectArgs(&r)...)
	runtime.KeepAlive(&r)
}

// rectArgs passes a RECT by value, as each architecture's calling
// convention does: by address on x64, in two registers on ARM64, and as
// four stack words on x86.
func rectArgs(r *rect) []uintptr {
	switch runtime.GOARCH {
	case "arm64":
		return []uintptr{uintptr(uint32(r.left)) | uintptr(uint32(r.top))<<32, uintptr(uint32(r.right)) | uintptr(uint32(r.bottom))<<32}
	case "386":
		return []uintptr{uintptr(r.left), uintptr(r.top), uintptr(r.right), uintptr(r.bottom)}
	}
	return []uintptr{uintptr(unsafe.Pointer(r))}
}

// savePlacement records where the window is, for the next launch. A
// full-screen window records where it was before.
func (h *host) savePlacement() {
	wp := h.saved
	if !h.fullScreen {
		wp = windowPlacement{}
		wp.length = uint32(unsafe.Sizeof(wp))
		if r, _, _ := getWindowPlacement.Call(h.hwnd, uintptr(unsafe.Pointer(&wp))); r == 0 {
			return
		}
	}
	n := wp.normal
	p := placement{X: int(n.left), Y: int(n.top), W: int(n.right - n.left), H: int(n.bottom - n.top), Maximized: wp.showCmd == swShowMaximized}
	if err := savePlacement(h.dir, p); err != nil {
		log.Printf("webview2: save the window placement: %v", err)
	}
}

// darkMode reports whether Windows apps use the dark theme.
func darkMode() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

// backgroundRGB is the window's color before the page paints, as a
// COLORREF: the theme's window background.
func backgroundRGB(dark bool) uintptr {
	if dark {
		return 0x00202020
	}
	return 0x00FFFFFF
}

// applyTheme darkens the title bar in dark mode and matches the web view's
// background to the theme, so no white flashes before the page paints.
func (h *host) applyTheme() {
	dark := darkMode()
	on := uint32(0)
	if dark {
		on = 1
	}
	if dwmSetAttribute.Find() == nil {
		// DWMWA_USE_IMMERSIVE_DARK_MODE: 20 since Windows 10 20H1, 19 before.
		for _, attribute := range []uintptr{20, 19} {
			if r, _, _ := dwmSetAttribute.Call(h.hwnd, attribute, uintptr(unsafe.Pointer(&on)), 4); r == 0 {
				break
			}
		}
	}
	if h.controller != 0 {
		if c2 := queryInterface(h.controller, &iidController2); c2 != 0 {
			bg := backgroundRGB(dark)
			// COREWEBVIEW2_COLOR {A, R, G, B} by value.
			color := uintptr(0xFF) | (bg&0xFF)<<8 | (bg>>8&0xFF)<<16 | (bg>>16&0xFF)<<24
			call(c2, ctl2PutBackgroundColor, color)
			release(c2)
		}
	}
}

// queryInterface returns obj's interface iid, or 0.
func queryInterface(obj uintptr, iid *windows.GUID) uintptr {
	var out uintptr
	if failed(call(obj, slotQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))) {
		return 0
	}
	return out
}

// toggleFullScreen fills the monitor with the page, without a title bar,
// or puts the window back.
func (h *host) toggleFullScreen() { h.setFullScreen(!h.fullScreen) }

func (h *host) setFullScreen(on bool) {
	if on == h.fullScreen {
		return
	}
	if on {
		h.saved = windowPlacement{}
		h.saved.length = uint32(unsafe.Sizeof(h.saved))
		getWindowPlacement.Call(h.hwnd, uintptr(unsafe.Pointer(&h.saved)))
		h.savedStyle, _, _ = getWindowLongPtr.Call(h.hwnd, gwlStyle)
		mon, _, _ := monitorFromWindow.Call(h.hwnd, 2) // MONITOR_DEFAULTTONEAREST
		mi := monitorInfo{}
		mi.size = uint32(unsafe.Sizeof(mi))
		getMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&mi)))
		setWindowLongPtr.Call(h.hwnd, gwlStyle, h.savedStyle&^wsOverlappedWnd)
		m := mi.monitor
		setWindowPos.Call(h.hwnd, 0, uintptr(m.left), uintptr(m.top), uintptr(m.right-m.left), uintptr(m.bottom-m.top), swpNoZOrder|swpNoOwnerZOrder|swpFrameChanged)
	} else {
		setWindowLongPtr.Call(h.hwnd, gwlStyle, h.savedStyle)
		setWindowPlacement.Call(h.hwnd, uintptr(unsafe.Pointer(&h.saved)))
		setWindowPos.Call(h.hwnd, 0, 0, 0, 0, 0, 0x0001|0x0002|swpNoZOrder|swpNoOwnerZOrder|swpFrameChanged) // NOSIZE|NOMOVE
	}
	h.fullScreen = on
}

// showError shows a startup failure.
func showError(hwnd uintptr, name, reason string) {
	text, title := wide(name+" couldn’t open.\n\n"+reason), wide(name)
	messageBox.Call(hwnd, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), mbIconError)
	runtime.KeepAlive(text)
	runtime.KeepAlive(title)
}

// openExternal opens a web or mail address in its default app. Callers
// pass only addresses classify sends out.
func openExternal(hwnd uintptr, address string) {
	verb, target := wide("open"), wide(address)
	shellExecute.Call(hwnd, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, swShowNormal)
	runtime.KeepAlive(verb)
	runtime.KeepAlive(target)
}

// ---- WebView2 ----------------------------------------------------------

// environmentReady creates the web view in the window.
func (h *host) environmentReady(env uintptr, err error) {
	if err != nil {
		h.fail(err)
		return
	}
	h.env = env
	done := newHandler(func(hr, controller uintptr) uintptr {
		if failed(hr) {
			h.fail(hresult("create the web view", hr))
			return 0
		}
		call(controller, slotAddRef)
		h.webViewReady(controller)
		return 0
	})
	if hr := call(env, envCreateController, h.hwnd, done); failed(hr) {
		h.fail(hresult("create the web view", hr))
	}
}

// fail shows a startup failure and closes the window.
func (h *host) fail(err error) {
	log.Printf("webview2: %v", err)
	showError(h.hwnd, h.app.Name, err.Error())
	destroyWindow.Call(h.hwnd)
}

// webViewReady configures the new web view and loads the app if it has
// started.
func (h *host) webViewReady(controller uintptr) {
	h.controller = controller
	h.webview = getObject(controller, ctlGetCoreWebView2)
	if h.webview == 0 {
		h.fail(errors.New("the web view has no CoreWebView2"))
		return
	}
	if settings := getObject(h.webview, wvGetSettings); settings != 0 {
		s := settingsFor(h.app.DevTools)
		call(settings, setPutDevTools, boolArg(s.DevTools))
		call(settings, setPutStatusBar, boolArg(s.StatusBar))
		call(settings, setPutHostObjects, boolArg(s.HostObjects))
		call(settings, setPutContextMenus, boolArg(s.ContextMenus))
		release(settings)
	}
	var token int64
	script := wide(documentScript())
	call(h.webview, wvAddScriptOnCreated, uintptr(unsafe.Pointer(script)), newHandler(func(hr, _ uintptr) uintptr {
		if failed(hr) {
			log.Printf("webview2: %v", hresult("add the EventSource script", hr))
		}
		return 0
	}))
	runtime.KeepAlive(script)
	filter := wide(Origin + "/*")
	call(h.webview, wvAddWebResourceFilter, uintptr(unsafe.Pointer(filter)), 0) // COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL
	runtime.KeepAlive(filter)
	call(h.webview, wvAddWebResourceRequest, newHandler(func(_, args uintptr) uintptr { h.resourceRequested(args); return 0 }), uintptr(unsafe.Pointer(&token)))
	call(h.webview, wvAddWebMessageReceived, newHandler(func(_, args uintptr) uintptr { h.messageReceived(args); return 0 }), uintptr(unsafe.Pointer(&token)))
	call(h.webview, wvAddNavigationStarting, newHandler(func(_, args uintptr) uintptr { h.navigationStarting(args); return 0 }), uintptr(unsafe.Pointer(&token)))
	call(h.webview, wvAddNewWindowRequested, newHandler(func(_, args uintptr) uintptr { h.newWindowRequested(args); return 0 }), uintptr(unsafe.Pointer(&token)))
	call(h.webview, wvAddTitleChanged, newHandler(func(_, _ uintptr) uintptr { h.titleChanged(); return 0 }), uintptr(unsafe.Pointer(&token)))
	call(h.webview, wvAddFullScreenChanged, newHandler(func(_, _ uintptr) uintptr {
		h.setFullScreen(getInt(h.webview, wvGetContainsFullScreen) != 0)
		return 0
	}), uintptr(unsafe.Pointer(&token)))
	call(controller, ctlAddAcceleratorKey, newHandler(func(_, args uintptr) uintptr { h.acceleratorKey(args); return 0 }), uintptr(unsafe.Pointer(&token)))
	h.applyTheme()
	h.resize()
	call(controller, ctlPutIsVisible, 1)
	call(controller, ctlMoveFocus, 0)
	h.navigateFirst()
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// appStarted records the app's start and loads its first page once the
// web view is ready too.
func (h *host) appStarted(err error) {
	if err != nil {
		h.fail(fmt.Errorf("start: %w", err))
		return
	}
	h.started = true
	h.navigateFirst()
}

func (h *host) navigateFirst() {
	if h.navigated || !h.started || h.webview == 0 {
		return
	}
	h.navigated = true
	h.navigate(Origin + "/")
}

func (h *host) navigate(uri string) {
	u := wide(uri)
	call(h.webview, wvNavigate, uintptr(unsafe.Pointer(u)))
	runtime.KeepAlive(u)
}

// titleChanged shows the page's title in the title bar.
func (h *host) titleChanged() {
	title := getString(h.webview, wvGetDocumentTitle)
	if strings.TrimSpace(title) == "" {
		title = h.app.Name
	}
	t := wide(title)
	setWindowText.Call(h.hwnd, uintptr(unsafe.Pointer(t)))
	runtime.KeepAlive(t)
}

// acceleratorKey runs the window's shortcuts before the page sees them.
func (h *host) acceleratorKey(args uintptr) {
	kind := getInt(args, 3) // KEY_DOWN 0, KEY_UP 1, SYSTEM_KEY_DOWN 2, SYSTEM_KEY_UP 3
	if kind != 0 && kind != 2 {
		return
	}
	vk := uint32(getInt(args, 4))
	down := func(key uintptr) bool { r, _, _ := getKeyState.Call(key); return int16(r) < 0 }
	k := shortcut(vk, down(0x11), kind == 2 || down(0x12), down(0x10)) // VK_CONTROL, VK_MENU, VK_SHIFT
	switch k {
	case keyNone:
		return
	case keyReload:
		call(h.webview, wvReload)
	case keyBack:
		call(h.webview, wvGoBack)
	case keyForward:
		call(h.webview, wvGoForward)
	case keyFullScreen:
		h.toggleFullScreen()
	}
	call(args, 8, 1) // put_Handled
}

// navigationStarting keeps the app's pages in the window and sends a web
// or mail link to its default app.
func (h *host) navigationStarting(args uintptr) {
	uri := getString(args, 3)
	switch classify(uri) {
	case webhost.Allow:
		// The page that opened the streams is going away.
		h.closeStreams()
		return
	case webhost.External:
		if getInt(args, 4) != 0 { // get_IsUserInitiated
			openExternal(h.hwnd, uri)
		}
	}
	call(args, 8, 1) // put_Cancel
}

// newWindowRequested opens a link meant for a new window in this one, or
// a web page in the browser.
func (h *host) newWindowRequested(args uintptr) {
	uri := getString(args, 3)
	call(args, 6, 1) // put_Handled: no new window
	switch {
	case ours(uri):
		h.navigate(uri)
	case classify(uri) == webhost.External:
		openExternal(h.hwnd, uri)
	}
}

// ---- requests ----------------------------------------------------------

// resourceRequested answers a request for the app's origin from the Go
// app, off the window's thread.
func (h *host) resourceRequested(args uintptr) {
	req := getObject(args, 3)
	if req == 0 {
		return
	}
	defer release(req)
	uri := getString(req, 3)
	method := getString(req, 5)
	headers := requestHeaders(req)
	var body []byte
	if content := getObject(req, 7); content != 0 {
		b, err := readStream(content, maxRequestBody)
		release(content)
		if err != nil {
			h.respond(args, 0, Response{Status: 413, Headers: "Content-Type: text/plain; charset=utf-8\n", Body: []byte(err.Error())}, nil)
			return
		}
		body = b
	}
	if answer, ok := h.answers[webhost.DocumentKey(uri)]; ok && method == "GET" {
		// A native form's answer, shown as the next document.
		delete(h.answers, webhost.DocumentKey(uri))
		b, _ := base64.StdEncoding.DecodeString(answer.Body)
		h.respond(args, 0, Response{Status: answer.Status, Headers: webhost.HeaderLines(answer.Headers), Body: b}, nil)
		return
	}
	if webhost.WantsStream(headers) {
		// An event stream never ends, and WebView2 waits for the end of a
		// body; eventsource.js carries the app's streams instead. 204
		// tells a browser EventSource not to reconnect.
		h.respond(args, 0, Response{Status: 204}, nil)
		return
	}
	deferral := getObject(args, 6)
	call(args, slotAddRef)
	go func() {
		resp, err := h.app.Handle(method, uri, headers, body)
		h.post(func() { h.respond(args, deferral, resp, err) })
	}()
}

// requestHeaders reads a request's headers as "Name: value\n" lines.
func requestHeaders(req uintptr) string {
	headers := getObject(req, 9)
	if headers == 0 {
		return ""
	}
	defer release(headers)
	it := getObject(headers, 8) // GetIterator
	if it == 0 {
		return ""
	}
	defer release(it)
	var b strings.Builder
	for getInt(it, 4) != 0 { // get_HasCurrentHeader
		var name, value uintptr
		if !failed(call(it, 3, uintptr(unsafe.Pointer(&name)), uintptr(unsafe.Pointer(&value)))) {
			b.WriteString(takeString(name))
			b.WriteString(": ")
			b.WriteString(takeString(value))
			b.WriteByte('\n')
		}
		var more int32
		if failed(call(it, 5, uintptr(unsafe.Pointer(&more)))) || more == 0 {
			break
		}
	}
	return b.String()
}

// respond hands a buffered answer to WebView2 and completes the deferral,
// if any. A failed request is a 502 with the reason, as a proxy answers.
func (h *host) respond(args, deferral uintptr, resp Response, err error) {
	if err != nil {
		resp = Response{Status: 502, Headers: "Content-Type: text/plain; charset=utf-8\n", Body: []byte(err.Error())}
	}
	stream, serr := memStream(resp.Body)
	if serr == nil {
		h.putResponse(args, stream, resp.Status, resp.Headers)
		release(stream)
	}
	h.complete(args, deferral)
}

func (h *host) putResponse(args, stream uintptr, status int, headerLines string) {
	reason, headers := wide(reasonPhrase(status)), wide(webViewHeaders(headerLines))
	var response uintptr
	hr := call(h.env, envCreateResponse, stream, uintptr(status), uintptr(unsafe.Pointer(reason)), uintptr(unsafe.Pointer(headers)), uintptr(unsafe.Pointer(&response)))
	runtime.KeepAlive(reason)
	runtime.KeepAlive(headers)
	if failed(hr) {
		log.Printf("webview2: %v", hresult("create a response", hr))
		return
	}
	call(args, 5, response) // put_Response
	release(response)
}

func (h *host) complete(args, deferral uintptr) {
	if deferral != 0 {
		call(deferral, 3) // Complete
		release(deferral)
		release(args)
	}
}

// ---- bridge ------------------------------------------------------------

// messageReceived passes a bridge.js message from the app's own page to
// the Go app and posts the reply back.
func (h *host) messageReceived(args uintptr) {
	source := getString(args, 3)
	var p uintptr
	if !ours(source) || failed(call(args, 5, uintptr(unsafe.Pointer(&p)))) { // TryGetWebMessageAsString
		return
	}
	message := takeString(p)
	if m, ok := parseStreamMessage(message); ok {
		h.streamMessage(m)
		return
	}
	go func() {
		raw := h.app.Bridge(message)
		var answer webhost.BridgeAnswer
		if json.Unmarshal([]byte(raw), &answer) != nil || !answer.Navigate || answer.Error != "" {
			h.post(func() { h.postToPage(raw) })
			return
		}
		h.post(func() {
			if !ours(answer.URL) {
				h.postToPage(webhost.ShownReply(answer.ID, errors.New("the answer is not on the app's origin")))
				return
			}
			h.answers[webhost.DocumentKey(answer.URL)] = answer
			h.navigate(answer.URL)
			h.postToPage(webhost.ShownReply(answer.ID, nil))
		})
	}()
}

func (h *host) postToPage(s string) {
	if h.webview == 0 {
		return
	}
	m := wide(s)
	call(h.webview, wvPostWebMessageAsString, uintptr(unsafe.Pointer(m)))
	runtime.KeepAlive(m)
}

// ---- streams -----------------------------------------------------------

// pageStream is one EventSource stream the page opened through
// eventsource.js.
type pageStream struct {
	closeOnce sync.Once
	closed    chan struct{}
	stream    Stream // set once Open returns
	mu        sync.Mutex
}

// stop ends the stream; the reading goroutine posts nothing after it.
func (s *pageStream) stop() {
	s.closeOnce.Do(func() {
		close(s.closed)
		s.mu.Lock()
		c := s.stream.Close
		s.mu.Unlock()
		if c != nil {
			go c()
		}
	})
}

// streamMessage opens or closes a stream for the page.
func (h *host) streamMessage(m streamMessage) {
	if m.Stream == "close" {
		if s := h.streams[m.SID]; s != nil {
			delete(h.streams, m.SID)
			s.stop()
		}
		return
	}
	if _, dup := h.streams[m.SID]; dup {
		return
	}
	if !ours(m.URL) {
		h.postToPage(streamEnded(m.SID, errors.New("the stream is not on the app's origin")))
		return
	}
	s := &pageStream{closed: make(chan struct{})}
	h.streams[m.SID] = s
	go h.pump(m.SID, m.URL, streamHeaders(m.LastEventID), s)
}

// pump opens the stream with the app's Open and posts its body to the
// page until it ends or the page closes it.
func (h *host) pump(sid, uri, headers string, s *pageStream) {
	send := func(msg string) {
		h.post(func() {
			if h.streams[sid] == s {
				h.postToPage(msg)
			}
		})
	}
	st, err := h.app.Open("GET", uri, headers, nil)
	if err != nil {
		send(streamEnded(sid, err))
		h.post(func() { h.forget(sid, s) })
		return
	}
	s.mu.Lock()
	s.stream = st
	s.mu.Unlock()
	select {
	case <-s.closed:
		st.Close()
		return
	default:
	}
	send(streamOpened(sid, st.Status, st.Headers))
	for {
		chunk, err := st.Read(streamChunk)
		if len(chunk) > 0 {
			send(streamData(sid, chunk))
		}
		if err != nil {
			select {
			case <-s.closed:
			default:
				if errors.Is(err, io.EOF) {
					err = nil
				}
				send(streamEnded(sid, err))
				st.Close()
			}
			h.post(func() { h.forget(sid, s) })
			return
		}
	}
}

// forget drops a finished stream.
func (h *host) forget(sid string, s *pageStream) {
	if h.streams[sid] == s {
		delete(h.streams, sid)
	}
}

// closeStreams ends every stream: the page is leaving or the window
// closed.
func (h *host) closeStreams() {
	for sid, s := range h.streams {
		delete(h.streams, sid)
		s.stop()
	}
}
