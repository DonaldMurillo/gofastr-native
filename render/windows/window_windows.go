package windows

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winmenu"
	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const windowClassName = "GoFastrNativeWindow"

// Sizes in effective (96 DPI) pixels, from the Windows spacing guidance:
// 12 px margins, 8 px between related controls, 4 px between buttons.
const (
	marginEP      = 12
	gapEP         = 8
	tightEP       = 4
	buttonEP      = 32
	navWidthEP    = 220
	navItemEP     = 36
	masterEP      = 360
	detailMinEP   = 480
	statusEP      = 32
	cornerEP      = 8
	pillWidthEP   = 3
	pillHeightEP  = 16
	minWidthEP    = 480
	minHeightEP   = 360
	startWidthEP  = 1120
	startHeightEP = 740
)

// button kinds
const (
	kindIcon = iota
	kindAccent
	kindBack
	kindMore
	kindDisclosure
	kindFilter  // a list's Filter menu
	kindPlain   // a text button: Load More, and a sheet's buttons
	kindLoad    // Load More
	kindDismiss // a sheet's Cancel or Close
	kindMedia   // a linked attachment or image preview
	kindTableSort
	kindOpenRow
	kindMoveUp
	kindMoveDown
	kindPDFPage   // a PDF preview or page button
	kindCancelOCR // cancels an active OCR request
)

// button is one owner-drawn push button.
type button struct {
	id     int
	hwnd   uintptr
	kind   int
	glyph  rune
	label  string
	pane   int
	action string
	media  *mediaControl
}

// pane holds the controls that draw one screen.
type pane struct {
	index                                                            int
	back, anchor, heading, prompt, header, list, empty, footer, text uintptr
	richText                                                         uintptr
	flatList, groupedList                                            uintptr
	groupIDs                                                         map[string]int32
	nextGroupID                                                      int32
	headerPress                                                      bool
	primary, more                                                    *button
	commands                                                         []*button
	images                                                           uintptr
	view                                                             nativeframe.PaneView
	shown                                                            bool
	bounds                                                           rect
	hotRow                                                           int
	form                                                             *formControls
	media                                                            *mediaPanel
	grid                                                             *gridPanel
	progressLabel, progressBar                                       uintptr
	// search is a list's search box; cue is its placeholder.
	search uintptr
	cue    string
	// searchRoute is the screen whose search the box holds.
	searchRoute string
	// filter opens the Filter menu; loadMore reads the next page.
	filter, loadMore          *button
	openRow, moveUp, moveDown *button
	moveTitle                 string
	// selecting is set while a selection change waits to be read.
	selecting      bool
	table          uintptr
	tableHeaders   []tableHeader
	tableSelecting bool
	// clicked is when a click last opened a row. The list view follows
	// a double-click with LVN_ITEMACTIVATE, which must not open a second
	// row from the screen the click already showed.
	clicked time.Time
}

// window is the app's top-level window.
type window struct {
	app            App
	hwnd           uintptr
	controller     *nativeframe.Controller
	services       nativeframe.DesktopServices
	cancelPrint    context.CancelFunc
	printWorkers   sync.WaitGroup
	cancelOCR      context.CancelFunc
	ocrWorkers     sync.WaitGroup
	cancelSpeech   context.CancelFunc
	speechWorkers  sync.WaitGroup
	cancelShare    context.CancelFunc
	shareWorkers   sync.WaitGroup
	fileWorkers    sync.WaitGroup
	pdf            pdfViewer
	files          *fileWindow
	acceptingDrops bool
	// ask, when set, answers leave prompts instead of a task dialog.
	ask func(nativeframe.LeavePrompt) string
	// present, when set, answers presentations instead of a dialog.
	present func(nativeframe.PresentView) (string, []string)
	// rowMenu, when set, answers the list context menu without showing it.
	rowMenu func([]nativeui.RowAction) int
	// chooseFile, when set, selects a path instead of opening the system dialog.
	chooseFile   func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus)
	chooseFiles  func(uintptr, nativeui.FileRequest) ([]string, nativeui.EffectStatus)
	chooseFolder func(uintptr, nativeui.FileRequest) (string, nativeui.EffectStatus)

	dpi                          int
	fonts                        fonts
	colors                       palette
	base                         uintptr // brushes
	layer                        uintptr
	nav                          uintptr
	navHot                       int
	panes                        [2]*pane
	placeholder, status, tooltip uintptr
	ocrCancel                    *button
	ocrFocus                     uintptr
	ocrActive                    bool
	frame                        nativeframe.Frame
	wideNow                      bool
	buttons                      map[int]*button
	byHandle                     map[uintptr]*button
	nextID                       int
	hot                          uintptr
	onBase                       map[uintptr]bool // controls drawn on the base color
	secondary                    map[uintptr]bool // controls drawn in the secondary color
	danger                       map[uintptr]bool // error messages
	access                       *accessProps
	reconciling                  bool
	menu                         winmenu.Menu
	menuTracking                 bool
	menuPrompt                   bool
	divider                      int
	navWidth                     int
	closing                      bool
	checkingClose                bool
	closeErr                     error
	appWindows                   *appWindows
	keepAwake                    *winhost.KeepAwakeGroup
	mediaControls                *winhost.MediaControls
	notificationIcon             *wintray.Icon
	forceDark                    *bool // tests draw both modes without changing the setting
	// sheet is the modal window showing a sheet over this one; owner is
	// the window a sheet belongs to. sheetButtons are a sheet's bottom
	// row, and sheetDefault the one Enter presses.
	sheet, owner *window
	sheetButtons []*button
	sheetDefault *button
	sheetKey     string
	sheetFocus   uintptr

	work struct {
		sync.Mutex
		queue  []windowWork
		closed bool
	}
}

type windowWork struct {
	apply  func()
	cancel func()
}

// Only one Run owns the UI thread at a time. Win32 callbacks find each
// top-level window or sheet by HWND on that thread.
var (
	windowThread    sync.Mutex
	active          *window
	windowsByHandle = map[uintptr]*window{}
	getAncestor     = user32.NewProc("GetAncestor")
)

// windowOf is the top-level window hwnd belongs to.
func windowOf(hwnd uintptr) *window {
	if hwnd == 0 {
		return nil
	}
	root, _, _ := getAncestor.Call(hwnd, 2) // GA_ROOT
	return windowsByHandle[root]
}

var initWindowClass = sync.OnceValues(func() (uintptr, error) {
	if setDPIAwareness.Find() == nil {
		setDPIAwareness.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	}
	settings := [2]uint32{8, 0x1 | 0x4 | 0x20 | 0x100} // ICC_LISTVIEW_CLASSES | ICC_BAR_CLASSES | ICC_PROGRESS_CLASS | ICC_DATE_CLASSES
	if ok, _, err := initCommonControls.Call(uintptr(unsafe.Pointer(&settings))); ok == 0 {
		return 0, fmt.Errorf("initialize common controls: %w", err)
	}
	preferDarkMenus()
	instance, err := moduleHandle()
	if err != nil {
		return 0, err
	}
	cursor, _, _ := loadCursor.Call(0, 32512) // IDC_ARROW
	icon, _, _ := loadIcon.Call(0, 32512)     // IDI_APPLICATION
	class := windowClass{
		Proc: windows.NewCallback(windowProc), Instance: instance,
		Cursor: cursor, Icon: icon, SmallIcon: icon, Name: wide(windowClassName),
	}
	class.Size = uint32(unsafe.Sizeof(class))
	if ok, _, err := registerClass.Call(uintptr(unsafe.Pointer(&class))); ok == 0 {
		return 0, fmt.Errorf("register window class: %w", err)
	}
	runtime.KeepAlive(class.Name)
	return instance, nil
})

var subclassProc = windows.NewCallback(func(hwnd, msg, wparam, lparam, id, data uintptr) uintptr {
	w := windowOf(hwnd)
	if w != nil {
		if w.sectionListMessage(hwnd, msg, lparam) {
			return 0
		}
		if msg == wmKeyDown {
			if result, handled := w.sectionListKey(hwnd, wparam, lparam); handled {
				return result
			}
		}
		w.subclassed(hwnd, uint32(msg), lparam)
	}
	result, _, _ := defSubclassProc.Call(hwnd, msg, wparam, lparam)
	return result
})

func moduleHandle() (uintptr, error) {
	var module windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &module); err != nil {
		return 0, err
	}
	return uintptr(module), nil
}

// newWindow creates the window and its controls, hidden.
func newWindow(app App) (*window, error) {
	if !windowThread.TryLock() {
		return nil, errors.New("windows: an app is already running in this process")
	}
	instance, err := initWindowClass()
	if err != nil {
		windowThread.Unlock()
		return nil, err
	}
	w, err := newTopLevel(app, nil, instance, 0)
	if err != nil {
		windowThread.Unlock()
		return nil, err
	}
	active = w
	w.keepAwake = winhost.NewKeepAwakeGroup()
	w.services = w.platformServices()
	return w, nil
}

// newTopLevel creates a top-level window of the registered class, hidden:
// a regular window or a modal sheet. parent is the native owner HWND of a
// secondary window. A sheet uses its Go owner's HWND instead.
func newTopLevel(app App, owner *window, instance, parent uintptr) (*window, error) {
	class, title := wide(windowClassName), wide(app.Name)
	const useDefault = 0x80000000
	style, ex := uintptr(wsOverlapped|wsClipChildren), uintptr(wsExControlParent)
	if owner != nil {
		// A dialog frame: a caption with a close box, resizable, owned
		// by the app's window so it stays above it.
		style = 0x00C00000 | 0x00080000 | 0x00040000 | wsClipChildren // CAPTION|SYSMENU|THICKFRAME
		ex |= 0x00000001                                              // WS_EX_DLGMODALFRAME
		parent = owner.hwnd
	}
	hwnd, _, err := createWindow.Call(ex, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		style, useDefault, useDefault, useDefault, useDefault, parent, 0, instance, 0)
	runtime.KeepAlive(class)
	runtime.KeepAlive(title)
	if hwnd == 0 {
		return nil, fmt.Errorf("create window: %w", err)
	}
	w := &window{app: app, hwnd: hwnd, buttons: map[int]*button{}, byHandle: map[uintptr]*button{},
		onBase: map[uintptr]bool{}, secondary: map[uintptr]bool{}, danger: map[uintptr]bool{}, nextID: 100, navHot: -1, divider: -1, owner: owner}
	windowsByHandle[hwnd] = w
	w.dpi = w.currentDPI()
	w.fonts = newFonts(w.dpi)
	if owner != nil {
		w.access, w.forceDark = owner.access, owner.forceDark
		w.files = owner.files
	} else {
		w.access = newAccessProps()
	}
	w.colors = currentPalette()
	w.makeBrushes()
	if err := w.createControls(); err != nil {
		w.destroy()
		return nil, err
	}
	w.applyTheme()
	setWindowPos.Call(hwnd, 0, 0, 0, uintptr(w.px(startWidthEP)), uintptr(w.px(startHeightEP)), 0x0002|0x0004|0x0010) // NOMOVE|NOZORDER|NOACTIVATE
	return w, nil
}

func (w *window) currentDPI() int {
	if getDPIForWindow.Find() == nil {
		if dpi, _, _ := getDPIForWindow.Call(w.hwnd); dpi > 0 {
			return int(dpi)
		}
	}
	return 96
}

func (w *window) px(ep int) int { return (ep*w.dpi + 48) / 96 }

func (w *window) create(class string, style uintptr, text string) uintptr {
	name, label := wide(class), wide(text)
	hwnd, _, _ := createWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(label)), wsChild|style,
		0, 0, 0, 0, w.hwnd, 0, 0, 0)
	runtime.KeepAlive(name)
	runtime.KeepAlive(label)
	if hwnd != 0 {
		send(hwnd, wmSetFont, w.fonts.body, 0)
	}
	return hwnd
}
