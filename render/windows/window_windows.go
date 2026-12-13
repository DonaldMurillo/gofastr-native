package windows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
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

func (w *window) createControls() error {
	var made []uintptr
	keep := func(hwnd uintptr) uintptr {
		made = append(made, hwnd)
		return hwnd
	}
	w.nav = keep(w.create("LISTBOX", wsTabStop|wsVScroll|lbsNotify|lbsOwnerDrawFixed|lbsHasStrings|lbsNoIntegralHeight, ""))
	w.onBase[w.nav] = true
	hasRichEdit := richEdit.Load() == nil
	for i := range w.panes {
		p := &pane{index: i, hotRow: -1}
		if i == 0 {
			p.back = w.newButton(kindBack, GlyphBack, "Back", i, "").hwnd
		}
		// Creation order is tab order, and a control's accessible name
		// comes from the static just before it: the read-only text
		// follows the heading, the list follows its header. Icon buttons
		// are inserted after the hidden anchor, before the primary button.
		p.anchor = keep(w.create("STATIC", 0, ""))
		p.primary = w.newButton(kindAccent, 0, "", i, "")
		p.more = w.newButton(kindMore, GlyphMore, "More options", i, "")
		p.heading = keep(w.create("STATIC", ssNoPrefix|ssEndEllipsis, ""))
		p.text = keep(w.create("EDIT", wsTabStop|wsVScroll|esMultiline|esReadOnly|esAutoVScroll, ""))
		send(p.text, 0x00d3, 0x3, 0) // EM_SETMARGINS: no left or right margin
		if hasRichEdit {
			p.richText = keep(w.create("RICHEDIT50W", wsTabStop|wsVScroll|esMultiline|esReadOnly|esAutoVScroll, ""))
		}
		p.progressLabel = keep(w.create("STATIC", ssNoPrefix|ssEndEllipsis, ""))
		p.progressBar = keep(w.create("msctls_progress32", 0, ""))
		p.prompt = keep(w.create("STATIC", ssNoPrefix|ssEndEllipsis, ""))
		p.header = keep(w.create("STATIC", ssNoPrefix|ssEndEllipsis, ""))
		keep(w.createListControls(p))
		p.flatList = keep(w.newList(lvsOwnerData))
		p.groupedList = keep(w.newList(0))
		p.list = p.flatList
		p.table = keep(w.create("SysListView32", wsTabStop|lvsReport|lvsSingleSel|lvsShowSelAlways|lvsNoColumnHeader, ""))
		send(p.table, lvmSetExtendedStyle, lvsExFullRowSelect|lvsExDoubleBuffer, lvsExFullRowSelect|lvsExDoubleBuffer)
		keep(w.createGrid(p))
		p.openRow = w.newButton(kindOpenRow, 0, "Open", i, "")
		p.moveUp = w.newButton(kindMoveUp, 0, "Move up", i, "")
		p.moveDown = w.newButton(kindMoveDown, 0, "Move down", i, "")
		for _, b := range []*button{p.openRow, p.moveUp, p.moveDown} {
			keep(b.hwnd)
		}
		p.loadMore = w.newButton(kindLoad, 0, "Load more", i, "")
		p.empty = keep(w.create("STATIC", ssNoPrefix|ssCenter, ""))
		p.footer = keep(w.create("STATIC", ssNoPrefix, ""))
		for _, hwnd := range []uintptr{p.prompt, p.header, p.empty, p.footer} {
			w.secondary[hwnd] = true
		}
		w.rowImages(p)
		w.panes[i] = p
	}
	w.placeholder = keep(w.create("STATIC", ssNoPrefix|ssCenter, ""))
	w.secondary[w.placeholder] = true
	w.status = keep(w.create("STATIC", ssNoPrefix|ssEndEllipsis, ""))
	w.secondary[w.status] = true
	send(w.status, wmSetFont, w.fonts.caption, 0)
	visible(w.status, true)
	w.ocrCancel = w.newButton(kindCancelOCR, 0, "Cancel", 0, "")
	keep(w.ocrCancel.hwnd)
	for _, hwnd := range made {
		if hwnd == 0 {
			return errors.New("windows: could not create a control")
		}
	}
	setWindowSubclass.Call(w.nav, subclassProc, 1, 0)
	w.access.setName(w.nav, "Navigation")
	w.access.setName(w.ocrCancel.hwnd, "Cancel text recognition")
	w.tooltip, _, _ = createWindow.Call(0x8, uintptr(unsafe.Pointer(wide("tooltips_class32"))), 0, 0x80000000|ttsAlwaysTip|ttsNoPrefix,
		0x80000000, 0x80000000, 0x80000000, 0x80000000, w.hwnd, 0, 0, 0) // WS_EX_TOPMOST, WS_POPUP
	if w.tooltip != 0 {
		send(w.tooltip, ttmSetMaxTipWidth, 0, uintptr(w.px(400)))
		for _, b := range w.buttons {
			w.addTip(b)
		}
	}
	w.setFonts()
	return nil
}

// newButton creates an owner-drawn button. Its window text is the label,
// which is also its accessible name.
func (w *window) newButton(kind int, glyph rune, label string, paneIndex int, action string) *button {
	return w.newChildButton(w.hwnd, kind, glyph, label, paneIndex, action)
}

func (w *window) newChildButton(parent uintptr, kind int, glyph rune, label string, paneIndex int, action string) *button {
	w.nextID++
	b := &button{id: w.nextID, kind: kind, glyph: glyph, label: label, pane: paneIndex, action: action}
	name, text := wide("BUTTON"), wide(label)
	b.hwnd, _, _ = createWindow.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(text)), wsChild|wsTabStop|bsOwnerDraw,
		0, 0, 0, 0, parent, uintptr(b.id), 0, 0)
	runtime.KeepAlive(name)
	runtime.KeepAlive(text)
	if b.hwnd == 0 {
		return b
	}
	send(b.hwnd, wmSetFont, w.fonts.body, 0)
	setWindowSubclass.Call(b.hwnd, subclassProc, 1, 0)
	w.buttons[b.id], w.byHandle[b.hwnd] = b, b
	if w.tooltip != 0 {
		w.addTip(b)
	}
	return b
}

func (w *window) addTip(b *button) {
	if b.kind == kindAccent {
		return // the label is on the button
	}
	tip := b.label
	switch b.kind {
	case kindBack:
		tip = "Back (Alt+Left)"
	case kindCancelOCR:
		tip = "Cancel text recognition (Esc)"
	}
	info := toolInfo{Flags: ttfIDIsHwnd | ttfSubclass, Window: w.hwnd, ID: b.hwnd, Text: wide(tip)}
	info.Size = uint32(unsafe.Sizeof(info))
	sendPtr(w.tooltip, ttmAddTool, 0, unsafe.Pointer(&info))
	runtime.KeepAlive(info.Text)
}

func (w *window) removeButton(b *button) {
	if w.tooltip != 0 {
		info := toolInfo{Window: w.hwnd, ID: b.hwnd}
		info.Size = uint32(unsafe.Sizeof(info))
		sendPtr(w.tooltip, ttmDelTool, 0, unsafe.Pointer(&info))
	}
	if w.hot == b.hwnd {
		w.hot = 0
	}
	delete(w.buttons, b.id)
	delete(w.byHandle, b.hwnd)
	destroyWindow.Call(b.hwnd)
}

func (w *window) relabel(b *button, label string) {
	if b.label == label {
		return
	}
	b.label = label
	setText(b.hwnd, label)
	if w.tooltip != 0 && b.kind != kindAccent {
		info := toolInfo{Flags: ttfIDIsHwnd | ttfSubclass, Window: w.hwnd, ID: b.hwnd, Text: wide(label)}
		info.Size = uint32(unsafe.Sizeof(info))
		sendPtr(w.tooltip, 0x0439, 0, unsafe.Pointer(&info)) // TTM_UPDATETIPTEXTW
		runtime.KeepAlive(info.Text)
	}
}

// rowImages sets the list's row height through a blank image list, which
// a list view honors without owner-draw measuring.
func (w *window) rowImages(p *pane) {
	old := p.images
	p.images, _, _ = imageListCreate.Call(1, uintptr(w.rowHeight()), 0x20, 1, 0) // ILC_COLOR32
	for _, list := range []uintptr{p.flatList, p.groupedList} {
		send(list, lvmSetImageList, 1, p.images) // LVSIL_SMALL
	}
	if old != 0 {
		imageListDestroy.Call(old)
	}
}

func (w *window) rowHeight() int {
	return w.px(8) + w.lineHeight(w.fonts.body) + w.px(2) + w.lineHeight(w.fonts.caption) + w.px(8)
}

func (w *window) setFonts() {
	for _, p := range w.panes {
		for _, hwnd := range []uintptr{p.flatList, p.groupedList, p.table, p.text, p.empty} {
			send(hwnd, wmSetFont, w.fonts.body, 1)
		}
		if p.richText != 0 {
			send(p.richText, wmSetFont, w.fonts.body, 1)
			if p.view.RichText != nil {
				w.setRichText(p.richText, p.view.RichText, false, false)
			}
		}
		send(p.progressLabel, wmSetFont, w.fonts.body, 1)
		for _, hwnd := range []uintptr{p.prompt, p.header, p.footer} {
			send(hwnd, wmSetFont, w.fonts.caption, 1)
		}
		send(p.heading, wmSetFont, w.headingFont(p.view), 1)
		w.formFonts(p)
		w.mediaFonts(p)
		for hwnd := range p.grid.controls {
			send(hwnd, wmSetFont, w.fonts.body, 1)
		}
	}
	send(w.placeholder, wmSetFont, w.fonts.body, 1)
	send(w.status, wmSetFont, w.fonts.caption, 1)
	send(w.nav, wmSetFont, w.fonts.body, 1)
	for _, b := range w.buttons {
		send(b.hwnd, wmSetFont, w.fonts.body, 1)
	}
	if w.tooltip != 0 {
		send(w.tooltip, wmSetFont, w.fonts.body, 1)
	}
}

func (w *window) headingFont(view nativeframe.PaneView) uintptr {
	if view.LargeTitle {
		return w.fonts.title
	}
	return w.fonts.subtitle
}

func (w *window) makeBrushes() {
	for _, brush := range []uintptr{w.base, w.layer} {
		if brush != 0 {
			deleteObject.Call(brush)
		}
	}
	w.base, _, _ = createSolidBrush.Call(uintptr(w.colors.base))
	w.layer, _, _ = createSolidBrush.Call(uintptr(w.colors.layer))
}

// applyTheme reads the app mode, accent and contrast settings and redraws.
func (w *window) applyTheme() {
	w.colors = currentPalette()
	if w.forceDark != nil {
		w.colors = paletteFor(*w.forceDark, accentColor())
	}
	w.makeBrushes()
	applyFrame(w.hwnd, w.colors)
	themeControl(w.nav, w.colors)
	for _, p := range w.panes {
		for _, list := range []uintptr{p.flatList, p.groupedList} {
			themeControl(list, w.colors)
			send(list, lvmSetBkColor, 0, uintptr(w.colors.layer))
			send(list, lvmSetTextBkColor, 0, uintptr(w.colors.layer))
		}
		themeControl(p.table, w.colors)
		send(p.table, lvmSetBkColor, 0, uintptr(w.colors.layer))
		send(p.table, lvmSetTextBkColor, 0, uintptr(w.colors.layer))
		send(p.table, lvmSetTextColor, 0, uintptr(w.colors.text))
		themeControl(p.text, w.colors)
		if p.richText != 0 {
			themeControl(p.richText, w.colors)
			setRichColor(p.richText, w.colors)
		}
		if setWindowTheme.Find() == nil && p.search != 0 {
			name := "Explorer"
			if w.colors.dark {
				name = "DarkMode_CFD"
			}
			setWindowTheme.Call(p.search, uintptr(unsafe.Pointer(wide(name))), 0)
		}
		if p.form != nil {
			for _, c := range p.form.fields {
				w.themeField(c)
			}
		}
		w.themeMedia(p)
		w.themeGrid(p)
	}
	redrawWindow.Call(w.hwnd, 0, 0, 0x1|0x4|0x80|0x100) // INVALIDATE|ERASE|ALLCHILDREN|UPDATENOW
}

// Changed draws the controller's current frame.
func (w *window) Changed() {
	if w.controller == nil || w.closing {
		return
	}
	w.update()
}

// dialogOwner is the window a dialog belongs to: the sheet while one is
// open, so it stays modal over the sheet.
func (w *window) dialogOwner() uintptr {
	if w.sheet != nil {
		return w.sheet.hwnd
	}
	return w.hwnd
}

// Alert shows a message the person must acknowledge.
func (w *window) Alert(message string) {
	if w.closing {
		return
	}
	title, text := wide(w.app.Name), wide(message)
	messageBox.Call(w.dialogOwner(), uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x30) // MB_OK | MB_ICONWARNING
	runtime.KeepAlive(title)
	runtime.KeepAlive(text)
}

// After runs run on the window's thread once delay has passed, unless
// the returned function cancels it first.
func (w *window) After(delay time.Duration, run func()) func() {
	if app := w.appWindows; w.closing && app != nil && app.main != w {
		// Keep-awake cleanup may outlive the secondary HWND. The primary
		// window can still dispatch it on the same thread.
		return app.main.After(delay, run)
	}
	var cancelled atomic.Bool
	timer := time.AfterFunc(delay, func() {
		w.post(func() {
			if !cancelled.Load() {
				run()
			}
		})
	})
	return func() {
		cancelled.Store(true)
		timer.Stop()
	}
}

// post queues apply to run on the window's thread.
func (w *window) post(apply func()) {
	w.postWork(windowWork{apply: apply})
}

// postCancelable queues apply to run on the window's thread, or invokes
// onCancel if the window is already closed, closing when drained, or destroyed
// before apply executes.
func (w *window) postCancelable(apply, onCancel func()) {
	w.postWork(windowWork{apply: apply, cancel: onCancel})
}

func (w *window) postWork(item windowWork) {
	w.work.Lock()
	if w.work.closed {
		w.work.Unlock()
		if item.cancel != nil {
			item.cancel()
		}
		return
	}
	w.work.queue = append(w.work.queue, item)
	postMessage.Call(w.hwnd, wmWork, 0, 0)
	w.work.Unlock()
}

// runner runs backend work on a goroutine and its result on the window's
// thread, through the message queue.
func (w *window) runner(work func() func()) {
	go func() { w.post(work()) }()
}

func (w *window) drain() {
	for {
		w.work.Lock()
		if len(w.work.queue) == 0 {
			w.work.Unlock()
			return
		}
		item := w.work.queue[0]
		w.work.queue = w.work.queue[1:]
		w.work.Unlock()
		if !w.closing {
			if item.apply != nil {
				item.apply()
			}
		} else if item.cancel != nil {
			item.cancel()
		}
	}
}

// wide reports whether the window has room for master-detail, given how
// wide the navigation pane is.
func (w *window) wide(tabs bool) bool {
	if minimized, _, _ := isIconic.Call(w.hwnd); minimized != 0 {
		// Keep the current panes and their live controls until the window is restored.
		return w.wideNow
	}
	width := clientRect(w.hwnd).width()
	if tabs {
		width -= w.px(navWidthEP)
	}
	return width >= w.px(masterEP+detailMinEP)
}

func (w *window) update() {
	if w.owner != nil {
		w.owner.update()
		return
	}
	narrow := w.controller.Frame(false)
	w.wideNow = w.wide(len(narrow.Tabs) > 0)
	frame := narrow
	if w.wideNow {
		frame = w.controller.Frame(true)
	}
	w.pdf.reconcile(frame)
	w.show(frame)
	w.invalidateNotificationMenu()
	w.syncFileDrops()
	w.syncAppMenu()
	w.updateSheet(frame.Sheet, frame.Status)
}

// show draws frame in this window.
func (w *window) show(frame nativeframe.Frame) {
	previousFocus := focused()
	previousGrid, previousTile := w.gridControl(previousFocus)
	previousGridKey := 0
	if previousTile != nil {
		previousGridKey = previousGrid.grid.key
	}
	oldLast := w.frame.Panes
	w.reconciling = true
	defer func() { w.reconciling = false }()
	mediaChanged := false

	caption := frame.Title
	// A sheet is a dialog: its caption is the screen alone.
	if caption != w.app.Name && w.app.Name != "" && w.owner == nil {
		caption += " - " + w.app.Name
	}
	if windowText(w.hwnd) != caption {
		setText(w.hwnd, caption)
	}
	w.updateNav(frame)
	for i, p := range w.panes {
		if i < len(frame.Panes) {
			mediaChanged = w.updatePane(p, frame.Panes[i]) || mediaChanged
		} else {
			w.hidePane(p)
		}
	}
	recognizing := w.controller != nil && w.controller.RecognizingText() && frame.Sheet == nil
	ocrChanged := recognizing != w.ocrActive
	var restoreFocus uintptr
	restoredOCR := false
	if ocrChanged {
		if recognizing {
			w.ocrActive = true
			if previousFocus != 0 && (w.ocrCancel == nil || previousFocus != w.ocrCancel.hwnd) &&
				(previousFocus == w.hwnd || isChildWindow(w.hwnd, previousFocus)) {
				w.ocrFocus = previousFocus
			}
			if w.ocrCancel != nil {
				visible(w.ocrCancel.hwnd, true)
			}
		} else {
			w.ocrActive = false
			restoreFocus, w.ocrFocus = w.ocrFocus, 0
			restoredOCR = true
			if w.ocrCancel != nil {
				visible(w.ocrCancel.hwnd, false)
			}
		}
	}
	statusText := frame.Status
	if recognizing && statusText == "" {
		statusText = "Recognizing text…"
	}
	setIfChanged(w.placeholder, frame.Placeholder)
	visible(w.placeholder, frame.Placeholder != "")
	setIfChanged(w.status, statusText)
	if w.owner != nil {
		visible(w.status, statusText != "")
	}
	relayout := mediaChanged || ocrChanged || shape(w.frame) != shape(frame)
	w.frame = frame
	if relayout {
		w.layout()
	}

	// Move focus to the new screen when it replaced the focused one, or
	// when focus was on a control that is now hidden or gone. Under a
	// sheet, focus stays in the sheet.
	if frame.Sheet != nil {
		return
	}
	if recognizing && w.ocrCancel != nil {
		if previousFocus != w.ocrCancel.hwnd {
			setFocus.Call(w.ocrCancel.hwnd)
		}
		return
	}
	last := frame.Panes[len(frame.Panes)-1]
	changed := len(oldLast) == 0 || oldLast[len(oldLast)-1].Key != last.Key
	if restoredOCR && !changed && restoreFocus != 0 &&
		(restoreFocus == w.hwnd || isChildWindow(w.hwnd, restoreFocus)) &&
		hasVisibleStyle(restoreFocus) && isWindowEnabled(restoreFocus) {
		setFocus.Call(restoreFocus)
		return
	}
	lost := previousFocus == 0 || !hasVisibleStyle(previousFocus)
	if b := w.byHandle[previousFocus]; b != nil && b.kind == kindPDFPage {
		lost = lost || !isWindowEnabled(previousFocus)
	}
	if previousTile != nil && previousGrid.grid.key == previousGridKey && previousGrid.shown && isVisible(previousGrid.grid.hwnd) {
		if p, tile := w.gridControl(previousFocus); p != nil && tile.row.GridFocusable() && !lost {
			return // focus stayed on the same native control
		}
		if w.focusGrid(previousGrid) {
			return
		}
	}
	inMaster := len(frame.Panes) == 2 && (previousFocus == w.panes[0].list || previousFocus == w.panes[0].table)
	// A search's results replace the list's screen; typing goes on.
	inSearch := false
	for _, p := range w.panes {
		inSearch = inSearch || (p.search != 0 && previousFocus == p.search)
	}
	if lost || (changed && !inMaster && !inSearch && previousFocus != w.nav) {
		w.focusPane(w.panes[len(frame.Panes)-1])
	}
}

// shape is what in a frame decides the layout. Typing changes field
// values and status lines, which do not move anything, so it does not
// lay the window out again.
func shape(frame nativeframe.Frame) string {
	frame.Status = ""
	frame.Sheet = nil // the sheet's own window lays it out
	frame.Panes = slices.Clone(frame.Panes)
	for i := range frame.Panes {
		frame.Panes[i].NotificationAreaMenu = nil
		frame.Panes[i].FileDrop = nil // changes drop admission only
		// Media reconciles its own snapshots, which can contain image bytes.
		frame.Panes[i].Media = nil
		if frame.Panes[i].Progress != nil {
			frame.Panes[i].Progress = &nativeui.Progress{} // only its presence affects layout
		}
		// Typing a search, selecting rows and loading a page move
		// nothing either.
		if list := frame.Panes[i].List; list != nil {
			copied := *list
			if copied.Search != nil {
				search := *copied.Search
				search.Value = ""
				copied.Search = &search
			}
			copied.Chosen, copied.Loading = nil, false
			if copied.Grid != nil {
				grid := *copied.Grid
				grid.Focused = ""
				copied.Grid = &grid
			}
			frame.Panes[i].List = &copied
		}
		if table := frame.Panes[i].Table; table != nil {
			copied := *table
			if len(table.Rows) > 0 {
				copied.Empty = ""
			}
			copied.Rows, copied.Order, copied.Selected = nil, nativeui.TableOrder{}, -1
			frame.Panes[i].Table = &copied
		}
		if form := frame.Panes[i].Form; form != nil {
			copied := *form
			copied.Fields = slices.Clone(form.Fields)
			for j := range copied.Fields {
				copied.Fields[j].Value = ""
			}
			copied.Status = boolText(copied.Status != "")
			copied.Version = 0
			frame.Panes[i].Form = &copied
		}
	}
	// JSON follows pointers, where %v would print their addresses.
	encoded, _ := json.Marshal(frame)
	return string(encoded)
}

func boolText(b bool) string {
	if b {
		return "yes"
	}
	return ""
}

func setIfChanged(hwnd uintptr, text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	if windowText(hwnd) != text {
		setText(hwnd, text)
	}
}

func (w *window) focusPane(p *pane) {
	if w.focusForm(p) || w.focusGrid(p) {
		return
	}
	for _, hwnd := range []uintptr{p.list, p.table, p.text, p.richText} {
		if isVisible(hwnd) {
			setFocus.Call(hwnd)
			return
		}
	}
	if p.media != nil {
		for _, item := range p.media.items {
			if item.focusable() && isVisible(item.hwnd) {
				setFocus.Call(item.hwnd)
				return
			}
		}
		if p.media.total > p.media.height && isVisible(p.media.hwnd) {
			setFocus.Call(p.media.hwnd)
			return
		}
	}
	for _, b := range p.commands {
		setFocus.Call(b.hwnd)
		return
	}
	for _, b := range []*button{p.primary, p.more} {
		if isVisible(b.hwnd) {
			setFocus.Call(b.hwnd)
			return
		}
	}
	if w.owner != nil && w.sheetDefault != nil {
		setFocus.Call(w.sheetDefault.hwnd)
		return
	}
	setFocus.Call(w.hwnd)
}

func (w *window) updateNav(frame nativeframe.Frame) {
	same := len(frame.Tabs) == len(w.frame.Tabs)
	for i := 0; same && i < len(frame.Tabs); i++ {
		same = frame.Tabs[i] == w.frame.Tabs[i]
	}
	if !same {
		send(w.nav, lbResetContent, 0, 0)
		for _, tab := range frame.Tabs {
			sendPtr(w.nav, lbAddString, 0, unsafe.Pointer(wide(tab.Label)))
		}
	}
	if int(int32(send(w.nav, lbGetCurSel, 0, 0))) != frame.ActiveTab {
		send(w.nav, lbSetCurSel, uintptr(frame.ActiveTab), 0)
	}
	visible(w.nav, len(frame.Tabs) > 0)
}

func (w *window) updatePane(p *pane, view nativeframe.PaneView) bool {
	old := p.view
	p.view, p.shown = view, true
	reset := old.Key != view.Key
	setIfChanged(p.heading, view.Heading)
	send(p.heading, wmSetFont, w.headingFont(view), 1)
	setIfChanged(p.prompt, view.Prompt)
	visible(p.heading, true)
	visible(p.prompt, view.Prompt != "")
	if p.back != 0 {
		visible(p.back, view.CanGoBack)
	}
	w.updateCommands(p, view)
	if view.Primary != nil {
		w.relabel(p.primary, view.Primary.Label)
		p.primary.action = view.Primary.ID
	}
	visible(p.primary.hwnd, view.Primary != nil)
	visible(p.more.hwnd, len(view.More) > 0)

	list := view.List
	w.updateGrid(p)
	visible(p.header, list != nil && list.Header != "")
	visible(p.footer, list != nil && list.Footer != "")
	activeList := p.flatList
	if list != nil && list.Key != "" {
		activeList = p.groupedList
	}
	if p.list != activeList {
		visible(p.list, false)
		p.list = activeList
		reset = true
	}
	w.updateListControls(p, list)
	if list == nil {
		visible(p.list, false)
		if view.Table == nil {
			visible(p.empty, false)
			setIfChanged(p.empty, "")
		}
		for _, hwnd := range []uintptr{p.header, p.footer} {
			setIfChanged(hwnd, "")
		}
	} else {
		setIfChanged(p.header, list.Header)
		setIfChanged(p.footer, list.Footer)
		setIfChanged(p.empty, list.Empty)
		visible(p.list, list.Grid == nil && len(list.Rows) > 0)
		visible(p.empty, len(list.Rows) == 0)
		switch {
		case list.Grid != nil:
			// updateGrid draws the tiles; the list view stays hidden.
		case p.list == p.groupedList:
			w.updateGroupedList(p, old.List, list)
		default:
			flags := uintptr(0)
			if !reset {
				flags = 0x2 // LVSICF_NOSCROLL
			}
			send(p.list, lvmSetItemCount, uintptr(len(list.Rows)), flags)
			if reset {
				p.hotRow = -1
				send(p.list, lvmEnsureVisible, 0, 0)
			}
			if list.Multiple {
				w.chooseRows(p, list.Chosen)
			} else {
				w.selectRow(p, list.Selected, reset)
			}
		}
		invalidateRect.Call(p.list, 0, 1)
	}
	w.updateTable(p, old.Table, reset)
	setIfChanged(p.text, view.Text)
	visible(p.text, view.Text != "")
	w.updateRichText(p, old)
	w.updateForm(p, view.Form)
	w.updateProgress(p, old.Progress, view.Progress)
	return w.updateMedia(p, old) || view.Table != nil && old.Table != nil && len(old.Table.Rows) != len(view.Table.Rows)
}

func (w *window) selectRow(p *pane, row int, reset bool) {
	current := int(int32(send(p.list, lvmGetNextItem, ^uintptr(0), lvisSelected)))
	if current == row && !reset {
		return
	}
	clear := listItem{StateMask: lvisSelected}
	sendPtr(p.list, lvmSetItemState, ^uintptr(0), unsafe.Pointer(&clear))
	if row >= 0 {
		set := listItem{State: lvisSelected | lvisFocused, StateMask: lvisSelected | lvisFocused}
		sendPtr(p.list, lvmSetItemState, uintptr(row), unsafe.Pointer(&set))
		send(p.list, lvmEnsureVisible, uintptr(row), 0)
	} else if reset {
		// Focus the first row without selecting it, so arrow keys start there.
		set := listItem{State: lvisFocused, StateMask: lvisFocused}
		sendPtr(p.list, lvmSetItemState, 0, unsafe.Pointer(&set))
	}
}

// updateCommands recreates the icon buttons when the screen's icon
// actions change, keeping them in tab order after the heading.
func (w *window) updateCommands(p *pane, view nativeframe.PaneView) {
	same := len(p.commands) == len(view.Commands)
	for i := 0; same && i < len(view.Commands); i++ {
		b, c := p.commands[i], view.Commands[i]
		same = b.action == c.ID && b.label == c.Label && b.glyph == Glyphs[c.Icon]
	}
	if same {
		return
	}
	for _, b := range p.commands {
		w.removeButton(b)
	}
	p.commands = p.commands[:0]
	after := p.anchor
	for _, c := range view.Commands {
		b := w.newButton(kindIcon, Glyphs[c.Icon], c.Label, p.index, c.ID)
		setWindowPos.Call(b.hwnd, after, 0, 0, 0, 0, 0x0001|0x0002|0x0010) // NOSIZE|NOMOVE|NOACTIVATE
		visible(b.hwnd, true)
		after = b.hwnd
		p.commands = append(p.commands, b)
	}
}

func (w *window) hidePane(p *pane) {
	p.shown = false
	for _, header := range p.tableHeaders {
		visible(header.hwnd, false)
	}
	for _, hwnd := range []uintptr{p.back, p.heading, p.prompt, p.header, p.list, p.table, p.empty, p.footer, p.text, p.richText, p.primary.hwnd, p.more.hwnd, p.search, p.filter.hwnd, p.loadMore.hwnd, p.openRow.hwnd, p.moveUp.hwnd, p.moveDown.hwnd} {
		if hwnd != 0 {
			visible(hwnd, false)
		}
	}
	for _, b := range p.commands {
		w.removeButton(b)
	}
	p.commands = nil
	w.removeForm(p)
	w.removeMedia(p)
	w.updateProgress(p, p.view.Progress, nil)
	p.view = nativeframe.PaneView{}
	w.updateGrid(p)
}

func (w *window) layout() {
	if len(w.frame.Panes) == 0 {
		return
	}
	area := clientRect(w.hwnd)
	statusHeight := w.px(statusEP)
	buttonHeight := 0
	if w.owner != nil {
		buttonHeight = w.px(buttonEP) + 2*w.px(marginEP)
		if w.frame.Status == "" && !w.ocrActive {
			statusHeight = 0
		}
	}
	contentBottom := int32(max(0, area.height()-statusHeight-buttonHeight))
	if w.owner != nil {
		w.layoutSheetButtons(area, int(contentBottom)+statusHeight)
	}
	w.navWidth = 0
	if len(w.frame.Tabs) > 0 {
		w.navWidth = w.px(navWidthEP)
		move(w.nav, w.px(tightEP), w.px(gapEP), w.navWidth-w.px(gapEP), int(contentBottom)-w.px(gapEP))
	}
	statusLeft := w.navWidth + w.px(marginEP)
	statusWidth := area.width() - w.navWidth - w.px(marginEP*2)
	if w.ocrActive && w.ocrCancel != nil {
		cancelWidth := max(w.px(72), w.textWidth(w.ocrCancel.label, w.fonts.body)+w.px(24))
		cancelHeight := min(statusHeight-w.px(4), w.px(buttonEP-4))
		cancelX := area.width() - w.px(marginEP) - cancelWidth
		cancelY := int(contentBottom) + (statusHeight-cancelHeight)/2
		move(w.ocrCancel.hwnd, cancelX, cancelY, cancelWidth, cancelHeight)
		statusWidth = max(0, cancelX-w.px(gapEP)-statusLeft)
	}
	move(w.status, statusLeft, int(contentBottom), statusWidth, statusHeight)
	content := rect{Left: int32(w.navWidth), Top: 0, Right: area.Right, Bottom: contentBottom}
	w.divider = -1
	if len(w.frame.Panes) == 2 || w.frame.Placeholder != "" {
		master := content
		master.Right = master.Left + int32(w.px(masterEP))
		detail := content
		detail.Left = master.Right + 1
		w.divider = int(master.Right)
		w.layoutPane(w.panes[0], master)
		if len(w.frame.Panes) == 2 {
			w.layoutPane(w.panes[1], detail)
		}
		height := w.textHeight(w.placeholder, w.fonts.body, detail.width()-w.px(marginEP*2))
		move(w.placeholder, int(detail.Left)+w.px(marginEP), int(detail.Top)+(detail.height()-height)/2, detail.width()-w.px(marginEP*2), height)
	} else {
		w.layoutPane(w.panes[0], content)
	}
	redrawWindow.Call(w.hwnd, 0, 0, 0x1|0x4|0x80) // INVALIDATE|ERASE|ALLCHILDREN
}

func (w *window) layoutPane(p *pane, b rect) {
	p.bounds = b
	view := p.view
	m, g := w.px(marginEP), w.px(gapEP)
	left, right, y := int(b.Left)+m, int(b.Right)-m, int(b.Top)+m
	headingHeight := w.lineHeight(w.headingFont(view))
	rowHeight := max(w.px(buttonEP), headingHeight)
	x := left
	if view.CanGoBack && p.back != 0 {
		move(p.back, x, y+(rowHeight-w.px(buttonEP))/2, w.px(buttonEP), w.px(buttonEP))
		x += w.px(buttonEP) + g
	}
	edge := right
	place := func(hwnd uintptr, width int) {
		edge -= width
		move(hwnd, edge, y+(rowHeight-w.px(buttonEP))/2, width, w.px(buttonEP))
		edge -= w.px(tightEP)
	}
	if len(view.More) > 0 {
		place(p.more.hwnd, w.px(buttonEP))
	}
	if view.Primary != nil {
		place(p.primary.hwnd, max(w.px(80), w.textWidth(view.Primary.Label, w.fonts.body)+w.px(24)))
	}
	for i := len(p.commands) - 1; i >= 0; i-- {
		place(p.commands[i].hwnd, w.px(buttonEP))
	}
	move(p.heading, x, y+(rowHeight-headingHeight)/2, edge-g-x+w.px(tightEP), headingHeight)
	y += rowHeight
	if view.Prompt != "" {
		line := w.lineHeight(w.fonts.caption)
		move(p.prompt, left, y, right-left, line)
		y += line
	}
	y += g
	bottom := int(b.Bottom) - m
	width := right - left
	y = w.layoutProgress(p, left, y, width)
	y = w.layoutMedia(p, left, y, width, bottom)
	if list := view.List; list != nil {
		caption := w.lineHeight(w.fonts.caption)
		if list.Header != "" {
			move(p.header, left, y, width, caption)
			y += caption + w.px(tightEP)
		}
		y = w.layoutQuery(p, left, y, width)
		if list.Footer != "" {
			height := min(w.textHeight(p.footer, w.fonts.caption, width), caption*3)
			bottom -= height
			move(p.footer, left, bottom, width, height)
			bottom -= w.px(tightEP)
		}
		if list.More != "" {
			height := w.px(buttonEP)
			bottom -= height
			move(p.loadMore.hwnd, left, bottom, max(w.px(120), w.textWidth(list.More, w.fonts.body)+w.px(32)), height)
			bottom -= w.px(tightEP)
		}
		if list.Reorder && len(list.Rows) > 0 {
			height := w.px(buttonEP)
			bottom -= height
			x := left
			for _, b := range []*button{p.openRow, p.moveUp, p.moveDown} {
				width := w.textWidth(b.label, w.fonts.body) + w.px(28)
				move(b.hwnd, x, bottom, width, height)
				x += width + w.px(tightEP)
			}
			bottom -= w.px(tightEP)
		}
		if view.Text != "" {
			height := min(w.textHeight(p.text, w.fonts.body, width)+w.px(4), (bottom-y)*2/5)
			w.placeText(p, left, y, width, height)
			y += height + g
		}
		if list.Grid != nil {
			w.layoutGrid(p, left, y, width, bottom-y)
		} else {
			// The list spans the pane; rows draw their own 12 px inset.
			move(p.list, int(b.Left), y, b.width(), bottom-y)
			send(p.list, lvmSetColumnWidth, 0, uintptr(clientRect(p.list).width()))
		}
		height := w.textHeight(p.empty, w.fonts.body, width)
		move(p.empty, left, y+(bottom-y-height)/2, width, height)
	} else if view.Table != nil {
		w.layoutTable(p, left, y, width, bottom)
	} else if view.Form != nil {
		if view.Text != "" {
			height := min(w.textHeight(p.text, w.fonts.body, width)+w.px(4), (bottom-y)/3)
			w.placeText(p, left, y, width, height)
			y += height + g
		}
		w.layoutForm(p, left, y, width, bottom)
	} else if view.Text != "" {
		w.placeText(p, left, y, width, bottom-y)
	} else if view.RichText != nil {
		move(p.richText, left, y, width, bottom-y)
	}
}

// placeText moves the read-only text and shows its scroll bar only when
// the text is taller than the control.
func (w *window) placeText(p *pane, x, y, width, height int) {
	move(p.text, x, y, width, height)
	need := w.textHeight(p.text, w.fonts.body, width-w.px(20)) > height
	showScrollBar.Call(p.text, 1, boolArg(need)) // SB_VERT
}

func (w *window) lineHeight(font uintptr) int {
	_, height := w.measure("Ag", font)
	return height
}

func (w *window) textWidth(text string, font uintptr) int {
	width, _ := w.measure(text, font)
	return width
}

func (w *window) measure(text string, font uintptr) (int, int) {
	dc, _, _ := getDC.Call(w.hwnd)
	defer releaseDC.Call(w.hwnd, dc)
	old, _, _ := selectObject.Call(dc, font)
	defer selectObject.Call(dc, old)
	encoded := utf16.Encode([]rune(text))
	if len(encoded) == 0 {
		encoded = []uint16{' '}
	}
	var extent size
	getTextExtent.Call(dc, uintptr(unsafe.Pointer(&encoded[0])), uintptr(len(encoded)), uintptr(unsafe.Pointer(&extent)))
	return int(extent.CX), int(extent.CY)
}

// textHeight is the height control's text needs at width.
func (w *window) textHeight(control, font uintptr, width int) int {
	text := windowText(control)
	if text == "" {
		return w.lineHeight(font)
	}
	dc, _, _ := getDC.Call(w.hwnd)
	defer releaseDC.Call(w.hwnd, dc)
	old, _, _ := selectObject.Call(dc, font)
	defer selectObject.Call(dc, old)
	area := rect{Right: int32(max(1, width))}
	drawText.Call(dc, uintptr(unsafe.Pointer(wide(text))), ^uintptr(0), uintptr(unsafe.Pointer(&area)), dtCalcRect|dtWordBreak|dtNoPrefix)
	return area.height()
}

func windowProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	w := windowsByHandle[hwnd]
	if msg == winhost.DropFilesMessage {
		w.receiveFileDrop(winhost.ShellDrop(wparam))
		return 0
	}
	if w == nil {
		result, _, _ := defWindowProc.Call(hwnd, uintptr(msg), wparam, lparam)
		return result
	}
	if w.notificationIcon != nil && w.notificationIconMessage(msg, lparam) {
		return 0
	}
	switch msg {
	case wmClose:
		if w.owner != nil {
			w.act().CloseSheet()
			return 0
		}
		w.requestClose()
		return 0
	case wmDestroy:
		w.pdf.clear()
		w.removeNotificationIcon()
		if w == active {
			postQuitMessage.Call(0)
		}
		return 0
	case wmEnable:
		if wparam == 0 {
			w.invalidateNotificationMenu()
		}
	case wmShowWindow:
		if w.owner == nil && w.controller != nil && !w.closing {
			minimized, _, _ := isIconic.Call(w.hwnd)
			applyWindowShowVisibility(w.controller, wparam != 0, minimized != 0)
		}
	case wmSize:
		if w.owner != nil {
			if wparam == sizeMinimized {
				applyWindowSizeVisibility(w.act(), wparam)
			}
			w.layout()
			return 0
		}
		if w.controller != nil && !w.closing {
			applyWindowSizeVisibility(w.controller, wparam)
			if w.wide(len(w.frame.Tabs) > 0) != w.wideNow {
				w.update()
			} else {
				w.layout()
			}
		}
		return 0
	case wmEraseBackground:
		return 1
	case wmPaint:
		w.paint()
		return 0
	case wmGetMinMaxInfo:
		if lparam != 0 {
			info := *(**minMaxInfo)(unsafe.Pointer(&lparam))
			info.MinTrack = point{int32(w.px(minWidthEP)), int32(w.px(minHeightEP))}
		}
		return 0
	case wmDPIChanged:
		w.dpiChanged(int(uint16(wparam)), lparam)
		return 0
	case wmSettingChange:
		if lparam != 0 && windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&lparam))) == "ImmersiveColorSet" {
			w.applyTheme()
		}
	case wmThemeChanged, 0x0015: // WM_SYSCOLORCHANGE
		w.applyTheme()
	case wmWork:
		w.drain()
		return 0
	case dmGetDefID:
		if b := w.defaultButton(); b != nil {
			return 0x534b<<16 | uintptr(b.id) // DC_HASDEFID
		}
		return 0
	case wmCommand:
		w.command(int(uint16(wparam)), uint16(wparam>>16), lparam)
		return 0
	case wmHScroll:
		if lparam != 0 && w.sliderScroll(lparam) {
			return 0
		}
	case winmenu.WMMenuCommand:
		w.menuCommand(lparam, wparam)
		return 0
	case winmenu.WMEnterLoop:
		if w.menu.Handle() != 0 && wparam == 0 { // the menu bar, outside TrackPopupMenu
			w.menuTracking = true
		}
	case winmenu.WMExitLoop:
		if wparam == 0 && w.menuTracking {
			w.menuTracking = false
			w.post(w.syncAppMenu)
		}
	case wmNotify:
		if lparam != 0 {
			return w.notify(*(**notification)(unsafe.Pointer(&lparam)), lparam)
		}
		return 0
	case wmMeasureItem:
		if lparam != 0 {
			item := *(**measureItem)(unsafe.Pointer(&lparam))
			if item.ControlType == odtListBox {
				item.ItemHeight = uint32(w.px(navItemEP))
				return 1
			}
		}
	case wmDrawItem:
		if lparam != 0 {
			item := *(**drawItem)(unsafe.Pointer(&lparam))
			switch item.ControlType {
			case odtButton:
				w.drawButton(item)
				return 1
			case odtListBox:
				w.drawNavItem(item)
				return 1
			}
		}
	case wmCtlColorStatic, wmCtlColorEdit, wmCtlColorList:
		return w.controlColor(wparam, lparam)
	}
	result, _, _ := defWindowProc.Call(hwnd, uintptr(msg), wparam, lparam)
	return result
}

func (w *window) controlColor(dc, control uintptr) uintptr {
	color, background, brush := w.colors.text, w.colors.layer, w.layer
	if w.onBase[control] {
		background, brush = w.colors.base, w.base
	}
	if w.secondary[control] {
		color = w.colors.secondary
	}
	if w.danger[control] {
		color = w.colors.critical
	}
	setTextColor.Call(dc, uintptr(color))
	setBkColor.Call(dc, uintptr(background))
	return brush
}

func (w *window) defaultButton() *button {
	if w.ocrActive && w.ocrCancel != nil {
		return w.ocrCancel
	}
	if w.owner != nil {
		return w.sheetDefault
	}
	if len(w.frame.Panes) == 0 {
		return nil
	}
	p := w.panes[len(w.frame.Panes)-1]
	id := p.view.Default()
	if id == "" {
		return nil
	}
	if p.view.Primary != nil && p.view.Primary.ID == id {
		return p.primary
	}
	for _, b := range p.commands {
		if b.action == id {
			return b
		}
	}
	return nil
}

func (w *window) command(id int, code uint16, control uintptr) {
	if control != 0 && (w.formCommand(control, code) || w.listCommand(control, code)) {
		return
	}
	if ocrCommandCancel(w.controller, control, id, idCancel) {
		return
	}
	if control == 0 && id == idCancel && w.owner != nil {
		w.act().CloseSheet()
		return
	}
	if control == w.nav {
		if code == lbnSelChange && !w.reconciling {
			index := int(int32(send(w.nav, lbGetCurSel, 0, 0)))
			if index != w.frame.ActiveTab {
				w.act().OpenTab(index)
			}
		}
		return
	}
	b := w.buttons[id]
	if b == nil || code != 0 { // BN_CLICKED
		return
	}
	if ocrButtonCancel(w.controller, b.kind == kindCancelOCR) {
		return
	}
	p := w.panes[b.pane]
	if !p.shown {
		return
	}
	switch b.kind {
	case kindBack:
		w.act().Back()
	case kindMore:
		w.showMore(p, b)
	case kindFilter:
		w.showFilter(p, b)
	case kindDismiss:
		w.act().CloseSheet()
	case kindLoad:
		w.act().LoadMore(p.view.Level)
	case kindTableSort:
		if b.hwnd == control {
			w.act().SortTable(p.view.Level, p.view.Key, b.action)
		}
	case kindOpenRow, kindMoveUp, kindMoveDown:
		if control == b.hwnd && !w.reconciling && w.sheet == nil {
			w.reorderCommand(p, b.kind)
		}
	case kindMedia:
		if b.hwnd == control && w.sheet == nil && !w.reconciling && !w.controller.Busy() {
			setFocus.Call(b.hwnd)
			controller := w.act()
			if w.owner == nil {
				w.sheetFocus = b.hwnd
			}
			controller.OpenMedia(p.view.Level, p.view.Key, b.action)
			if !controller.Busy() && w.sheet == nil {
				w.sheetFocus = 0
			}
		}
	case kindPDFPage:
		if b.hwnd == control && !w.reconciling && isWindowEnabled(control) {
			w.openPDF(p, b.media)
		}
	default:
		w.acting().Action(p.view.Level, b.action)
	}
}

func (w *window) showMore(p *pane, b *button) {
	menu, _, _ := createPopupMenu.Call()
	if menu == 0 {
		return
	}
	defer destroyMenu.Call(menu)
	for i, action := range p.view.More {
		label := wide(strings.ReplaceAll(action.Label, "&", "&&"))
		appendMenu.Call(menu, 0, uintptr(i+1), uintptr(unsafe.Pointer(label)))
		runtime.KeepAlive(label)
	}
	at := screenRect(b.hwnd)
	choice, _, _ := trackPopupMenu.Call(menu, 0x0100|0x0008|0x0002, uintptr(at.Right), uintptr(at.Bottom), 0, w.hwnd, 0) // RETURNCMD|RIGHTALIGN|RIGHTBUTTON
	if index := int(choice) - 1; index >= 0 && index < len(p.view.More) {
		w.acting().Action(p.view.Level, p.view.More[index].ID)
	}
}

// masterDetail reports whether pane 0 is a list beside a detail pane.
func (w *window) masterDetail() bool {
	return len(w.frame.Panes) == 2 || w.frame.Placeholder != ""
}

func (w *window) paneOfList(hwnd uintptr) *pane {
	for i, p := range w.panes {
		if p.list == hwnd && p.shown && i < len(w.frame.Panes) {
			return p
		}
	}
	return nil
}

func (w *window) notify(n *notification, lparam uintptr) uintptr {
	if result, handled := w.formNotify(n, lparam); handled {
		return result
	}
	if p := w.paneOfTable(n.From); p != nil {
		return w.tableNotify(p, n.Code, lparam)
	}
	p := w.paneOfList(n.From)
	if p == nil || p.view.List == nil {
		return 0
	}
	rows := p.view.List.Rows
	switch n.Code {
	case lvnGetDispInfo:
		// The rows are drawn by hand; this text is what screen readers and
		// type-to-find read.
		item := &(*(**displayInfo)(unsafe.Pointer(&lparam))).Item
		if item.Mask&lvifText != 0 && item.TextLimit > 0 && item.Text != nil && item.Index >= 0 && int(item.Index) < len(rows) {
			row := rows[item.Index]
			text := listRowText(row)
			buffer := unsafe.Slice(item.Text, int(item.TextLimit))
			end := copy(buffer[:len(buffer)-1], utf16.Encode([]rune(text)))
			if end > 0 && buffer[end-1] >= 0xd800 && buffer[end-1] <= 0xdbff {
				end--
			}
			buffer[end] = 0
		}
	case nmCustomDraw:
		draw := *(**customDraw)(unsafe.Pointer(&lparam))
		switch draw.Stage {
		case cddsPrePaint:
			return cdrfNotifyItemDraw
		case cddsItemPrePaint:
			if p.list == p.groupedList && (*(**listCustomDraw)(unsafe.Pointer(&lparam))).ItemType != 0 {
				return 0 // The common control draws native group headers.
			}
			w.drawRow(p, draw.DC, int(draw.ItemSpec))
			return cdrfSkipDefault
		}
	case lvnODStateChanged:
		if p.view.List.Multiple {
			w.selectionChanged(p)
		} else if p.view.List.Reorder {
			w.reorderSelectionChanged(p)
		}
	case lvnItemChanged:
		change := *(**listChange)(unsafe.Pointer(&lparam))
		if p.view.List.Multiple {
			if change.Changed&lvifState != 0 && (change.NewState^change.OldState)&lvisSelected != 0 {
				w.selectionChanged(p)
			}
			break
		}
		if p.view.List.Reorder {
			if change.Changed&lvifState != 0 && (change.NewState^change.OldState)&lvisSelected != 0 {
				w.reorderSelectionChanged(p)
			}
			break
		}
		if !w.reconciling && p.index == 0 && w.masterDetail() && change.Item >= 0 &&
			change.NewState&lvisSelected != 0 && change.OldState&lvisSelected == 0 {
			w.act().OpenRow(p.view.Level, int(change.Item))
		}
	case nmClick, lvnItemActivate:
		activate := *(**itemActivate)(unsafe.Pointer(&lparam))
		if activate.Item < 0 {
			break
		}
		if p.view.List.Reorder {
			if n.Code == lvnItemActivate && int(activate.Item) < len(rows) {
				controller := w.act()
				id := rows[activate.Item].ID
				if controller.PickReorderRow(p.view.Level, p.view.Key, id) {
					controller.OpenReorderRow(p.view.Level, p.view.Key, id)
				}
			}
			break
		}
		if n.Code == nmClick {
			if p.view.List.Multiple {
				break // a click selects; Enter or a double-click opens
			}
			if p.index == 0 && w.masterDetail() {
				break // selecting the row already opened it
			}
			p.clicked = time.Now()
		} else if doubleClick, _, _ := getDoubleClickTime.Call(); time.Since(p.clicked) <= time.Duration(doubleClick)*time.Millisecond {
			break // the second half of a double-click
		}
		w.act().OpenRow(p.view.Level, int(activate.Item))
	}
	return 0
}

// translate handles the window's keyboard and mouse shortcuts before
// dialog navigation sees the message.
func (w *window) translate(msg *message) bool {
	switch msg.Message {
	case wmSysKeyDown:
		if msg.WParam == 0x25 { // Alt+Left
			w.act().Back()
			return true
		}
	case wmKeyDown:
		if w.mediaKey(msg) || w.gridKey(msg) {
			return true
		}
		switch msg.WParam {
		case 0x1b: // Escape cancels OCR or speech, or dismisses a read-only multiline preview.
			if ocrEscapeKey(w.controller, msg.LParam) {
				return true
			}
			if w.act().SpeakingText() {
				if msg.LParam&(1<<30) == 0 {
					w.act().CancelSpeech()
				}
				return true
			}
			if item := w.mediaItem(msg.Window); item != nil {
				handled, dismiss := previewEscape(w.owner != nil, item.spec.kind, msg.LParam&(1<<30) != 0)
				if dismiss {
					w.act().CloseSheet()
				}
				return handled
			}
		case 0xa6: // VK_BROWSER_BACK
			w.act().Back()
			return true
		case 0x0d: // Enter activates a card or opens the focused list row.
			repeat := msg.LParam&(1<<30) != 0
			if repeat && w.owner != nil {
				return true // Held Enter may arrive after focus moves into a sheet.
			}
			if b := w.byHandle[msg.Window]; b != nil && (b.kind == kindMedia || b.kind == kindOpenRow || b.kind == kindMoveUp || b.kind == kindMoveDown || b.kind == kindPDFPage || b.kind == kindTableSort || b.kind == kindCancelOCR) {
				if !repeat {
					send(b.hwnd, bmClick, 0, 0)
				}
				return true
			}
			if p := w.paneOfTable(msg.Window); p != nil {
				if !repeat {
					w.openTableRow(p, tableRowIndex(p.table, lvisFocused))
				}
				return true
			}
			if p := w.paneOfList(msg.Window); p != nil {
				if row := int(int32(send(p.list, lvmGetNextItem, ^uintptr(0), lvisFocused))); row >= 0 {
					if list := p.view.List; list != nil && list.Reorder && row < len(list.Rows) {
						w.act().PickReorderRow(p.view.Level, p.view.Key, list.Rows[row].ID)
						w.act().OpenReorderRow(p.view.Level, p.view.Key, list.Rows[row].ID)
					} else {
						w.act().OpenRow(p.view.Level, row)
					}
				}
				return true
			}
		}
		return w.translateShortcut(msg)
	case wmXButtonUp:
		if uint16(msg.WParam>>16) == 1 { // XBUTTON1, the mouse's back button
			w.act().Back()
			return true
		}
	}
	return false
}

// subclassed tracks the pointer over buttons, list rows and navigation
// items so they can draw a hover state.
func (w *window) subclassed(hwnd uintptr, msg uint32, lparam uintptr) {
	switch msg {
	case wmMouseMove:
		track := mouseTrack{Flags: 0x2, Window: hwnd} // TME_LEAVE
		track.Size = uint32(unsafe.Sizeof(track))
		trackMouseEvent.Call(uintptr(unsafe.Pointer(&track)))
		if b := w.byHandle[hwnd]; b != nil && w.hot != hwnd {
			old := w.hot
			w.hot = hwnd
			invalidateRect.Call(hwnd, 0, 0)
			if old != 0 {
				invalidateRect.Call(old, 0, 0)
			}
		}
		pointAt := point{int32(int16(lparam)), int32(int16(lparam >> 16))}
		if hwnd == w.nav {
			index := int(int32(send(w.nav, 0x01a9, 0, uintptr(uint32(pointAt.X)&0xffff|uint32(pointAt.Y)<<16)))) // LB_ITEMFROMPOINT
			if index>>16 != 0 {
				index = -1
			} else {
				index &= 0xffff
			}
			if index != w.navHot {
				w.navHot = index
				invalidateRect.Call(w.nav, 0, 0)
			}
		}
		for _, p := range w.panes {
			if p.list == hwnd {
				test := hitTest{Point: pointAt}
				row := int(int32(sendPtr(p.list, lvmHitTest, 0, unsafe.Pointer(&test))))
				if row != p.hotRow {
					w.redrawRows(p, p.hotRow, row)
					p.hotRow = row
				}
			}
		}
	case wmMouseLeave:
		if w.hot == hwnd {
			w.hot = 0
			invalidateRect.Call(hwnd, 0, 0)
		}
		if hwnd == w.nav && w.navHot != -1 {
			w.navHot = -1
			invalidateRect.Call(w.nav, 0, 0)
		}
		for _, p := range w.panes {
			if p.list == hwnd && p.hotRow != -1 {
				old := p.hotRow
				p.hotRow = -1
				w.redrawRows(p, old, -1)
			}
		}
	}
}

func (w *window) redrawRows(p *pane, rows ...int) {
	for _, row := range rows {
		if row >= 0 {
			send(p.list, lvmRedrawItems, uintptr(row), uintptr(row))
		}
	}
}

func (w *window) dpiChanged(dpi int, lparam uintptr) {
	if dpi <= 0 {
		return
	}
	w.dpi = dpi
	old := w.fonts
	w.fonts = newFonts(dpi)
	w.setFonts()
	old.release()
	for _, p := range w.panes {
		w.rowImages(p)
	}
	send(w.nav, lbSetItemHeight, 0, uintptr(w.px(navItemEP)))
	if lparam != 0 {
		suggested := *(**rect)(unsafe.Pointer(&lparam))
		setWindowPos.Call(w.hwnd, 0, uintptr(suggested.Left), uintptr(suggested.Top), uintptr(suggested.width()), uintptr(suggested.height()), 0x0004|0x0010) // NOZORDER|NOACTIVATE
	}
	w.update()
}

// requestClose closes the window once every open form may be left: the
// person keeps or discards unsaved changes first, or keeps editing and
// the window stays open.
func (w *window) requestClose() {
	app := w.appWindows
	if app != nil && app.main == w && app.secondary != nil {
		app.requestClose()
		return
	}
	w.checkClose(w.close, func() {})
}

func (w *window) busyForClose() bool {
	// CloseWithCancel can cancel active recognition, speech, or streamed sharing and resume closing.
	return w.controller != nil && w.controller.Busy() && !w.controller.RecognizingText() && !w.controller.SpeakingText() && !w.controller.SharingStreamFiles()
}

func (w *window) checkClose(proceed, cancelled func()) {
	app := w.appWindows
	multiWindowClose := app != nil && (app.quitting || app.secondary == w)
	if w.closing || w.checkingClose || (multiWindowClose && w.busyForClose()) {
		cancelled()
		return
	}
	if w.controller == nil {
		proceed()
		return
	}
	w.checkingClose = true
	editor := w
	if w.sheet != nil {
		editor = w.sheet
	}
	editor.act().CloseWithCancel(func() {
		w.checkingClose = false
		proceed()
	}, func() {
		w.checkingClose = false
		cancelled()
	})
}

func (w *window) close() {
	if w.closing {
		return
	}
	w.closing = true
	if app := w.appWindows; app != nil && app.main == w && app.secondary != nil {
		app.secondary.close()
	}
	w.pdf.clear()
	w.removeNotificationIcon()
	showWindow.Call(w.hwnd, 0)
	if w.controller != nil {
		w.controller.ReleaseKeepAwake()
		w.closeErr = w.controller.Shutdown()
	}
	if app := w.appWindows; app != nil && app.secondary == w {
		app.secondaryErr = errors.Join(app.secondaryErr, w.closeErr)
	}
	w.destroy()
}

func (w *window) destroy() {
	if w.owner == nil && w.controller != nil {
		w.controller.ReleaseKeepAwake()
	}
	if active == w && w.keepAwake != nil && !w.keepAwake.Close() {
		w.closeErr = errors.Join(w.closeErr, errors.New("could not release keep-awake"))
	}
	w.work.Lock()
	if w.work.closed {
		w.work.Unlock()
		return
	}
	pending := w.work.queue
	w.work.closed, w.work.queue = true, nil
	w.work.Unlock()
	for _, item := range pending {
		if item.cancel != nil {
			item.cancel()
		}
	}
	releaseStreamFile(w.hwnd)
	if w.sheet != nil {
		releaseStreamFile(w.sheet.hwnd)
	}
	w.fileWorkers.Wait()
	if w.cancelPrint != nil {
		w.cancelPrint()
		w.printWorkers.Wait()
	}
	stopOCRWorkers(w.cancelOCR, &w.ocrWorkers)
	if w.cancelSpeech != nil {
		w.cancelSpeech()
		w.speechWorkers.Wait()
	}
	if w.cancelShare != nil {
		w.cancelShare()
		w.shareWorkers.Wait()
	}
	if w.mediaControls != nil {
		w.mediaControls.Close()
	}
	w.pdf.clear()
	for _, p := range w.panes {
		if p != nil {
			w.removeForm(p)
			w.removeMedia(p)
			w.clearGrid(p.grid)
			if p.grid != nil {
				w.access.clear(p.grid.hwnd)
			}
			w.access.clear(p.progressBar)
		}
	}
	if w.nav != 0 {
		w.access.clear(w.nav)
	}
	if w.ocrCancel != nil {
		w.access.clear(w.ocrCancel.hwnd)
	}
	for _, p := range w.panes {
		if p != nil {
			w.access.clear(p.search)
			w.access.clear(p.richText)
		}
	}
	if w.sheet != nil {
		w.sheet.closing = true
		w.sheet.destroy()
		w.sheet = nil
	}
	// DestroyWindow also destroys the attached menu bar and its submenus.
	w.menu = winmenu.Menu{}
	destroyWindow.Call(w.hwnd)
	delete(windowsByHandle, w.hwnd)
	if w.owner == nil {
		w.access.release()
	}
	w.fonts.release()
	for _, brush := range []uintptr{w.base, w.layer} {
		if brush != 0 {
			deleteObject.Call(brush)
		}
	}
	// The pane owns the image list shared by its two list controls.
	for _, p := range w.panes {
		if p != nil && p.images != 0 {
			imageListDestroy.Call(p.images)
			p.images = 0
		}
	}
	if active == w {
		active = nil
		windowThread.Unlock()
	}
	if app := w.appWindows; app != nil && app.secondary == w {
		app.secondary = nil
	}
}

// loop runs the message loop until the window is destroyed.
func (w *window) loop() error {
	for {
		var msg message
		pointer := unsafe.Pointer(&msg)
		ok, _, err := getMessage.Call(uintptr(pointer), 0, 0, 0)
		switch int32(ok) {
		case -1:
			return fmt.Errorf("read window message: %w", err)
		case 0:
			return nil
		}
		dispatch(&msg)
		runtime.KeepAlive(&msg)
	}
}

func isChildWindow(parent, child uintptr) bool {
	ok, _, _ := isChild.Call(parent, child)
	return ok != 0
}

func dispatch(msg *message) {
	pointer := unsafe.Pointer(msg)
	if target := windowOf(msg.Window); target != nil && !target.closing && target.sheet == nil && target.controller != nil {
		if target.translate(msg) {
			return
		}
		if handled, _, _ := isDialogMessage.Call(target.hwnd, uintptr(pointer)); handled != 0 {
			return
		}
	}
	translateMessage.Call(uintptr(pointer))
	dispatchMessage.Call(uintptr(pointer))
	runtime.KeepAlive(msg)
}

func syscallN(proc uintptr, args ...uintptr) uintptr {
	result, _, _ := syscall.SyscallN(proc, args...)
	return result
}
