package linux

import (
	"reflect"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/ebitengine/purego"
)

// The window is a GtkApplicationWindow with a GtkHeaderBar: Back at the
// start, then a spinner while a request runs; the screen's actions at the
// end, icon buttons first, a text button for a primary action without an
// icon, and a More menu for the actions without icons. Under it a
// GtkStackSidebar lists the tabs beside a GtkStack, one page a tab. The
// screen's content box sits in the visible page and moves when the tab
// changes. A sheet is a modal window over it (sheet_linux.go), and a
// presentation a modal dialog (present_linux.go).
//
// Every GTK call runs on the thread that called Run. Signal handlers are
// purego callbacks; purego can make only a fixed number of them, so each
// kind of handler is made once. Each signal source carries the numeric
// ID of its owning window. Neither focus changes nor delayed callbacks
// can redirect events to a new window.
var windows = make(map[uintptr]*window)
var lastID uintptr

// Window and operation IDs are allocated only on the GTK thread. They
// remain unique across application runs, including after cancellation.
func nextID() uintptr {
	lastID++
	return lastID
}

func findWindow(matches func(*window) bool) *window {
	for _, w := range windows {
		if matches(w) {
			return w
		}
	}
	return nil
}

const windowKey = "gofastr-native-window"

func signalWindow(instance uintptr) *window {
	w := windows[gObjectGetData(instance, windowKey)]
	if w != nil && w.closing {
		return nil
	}
	return w
}

func (w *window) connect(instance uintptr, signal string, handler, data uintptr) uint64 {
	gObjectSetData(instance, windowKey, w.id)
	return gSignalConnectData(instance, signal, handler, data, 0, 0)
}

type window struct {
	id            uintptr
	group         *application
	route         string
	checkingClose bool
	app           App
	dir           string
	controller    *nativeframe.Controller

	gapp, win      uintptr
	back, spinner  uintptr
	actions        uintptr // box at the end of the header bar
	menuBar        uintptr
	menuAction     uintptr
	menuGeneration uint64
	appMenu        appMenu
	frame          nativeframe.Frame
	sidebar, rule  uintptr
	stack          uintptr
	status         uintptr
	backAction     uintptr
	pages          map[string]uintptr
	shownTabs      []tab
	switching      bool
	// wantTab is the tab picked in the sidebar while its route opens, or
	// -1. The sidebar keeps showing it until the request ends.
	wantTab int
	// main is the window's screen; its box moves between the stack's
	// pages. sheet is the sheet window, or nil; present is the
	// presentation dialog, or nil.
	main         *pane
	sheet        *sheetWindow
	nextSheetID  uint64
	present      *presentDialog
	files        *fileManager
	fileProgress *gtkFileProgress
	pendingDrop  *uriDrop
	shown        view
	drawn        bool
	closing      bool
	timers       map[uintptr]uint32
	afterRuns    map[uintptr]func()
	// painted runs once the next frame is painted; paintClock and
	// paintHandler are the frame clock and the after-paint handler then.
	painted       []func()
	paintClock    uintptr
	paintHandler  uint64
	dialogs       map[uintptr]func(int)
	fileDialogs   map[uintptr]*gtkFileDialogPending
	nativeDialogs map[uintptr]*gtkNativeDialogPending
	// services handles clipboard/v1, open-url/v1, and sharing/v1 requests for the
	// active window or modal sheet.
	services       *serviceManager
	clipboardReads map[uintptr]*gtkClipboardReadOp
	uriLaunches    map[uintptr]*gtkURILaunchOp
	fileShares     map[uintptr]*gtkFileShareOp
	tray           *linuxTray
	// reconciling is set while the window writes values into widgets,
	// so their signals report no edits.
	reconciling bool
	nextField   uintptr
}

// pane is one screen's widgets: the window's, or the sheet's.
type pane struct {
	index    int // paneMain or paneSheet, the handlers' user data
	box      uintptr
	drop     uintptr // GtkDropTarget owned by box
	uriDrop  uintptr // GtkDropTargetAsync owned by box
	offered  *nativeframe.FileDropTarget
	shown    content
	drawn    bool
	form     *formWidgets
	list     *listWidgets
	table    *tableWidgets
	grid     *gridWidgets
	richText *richTextWidgets
	media    *mediaWidgets
	progress *progressWidgets
}

// progressWidgets holds a pane's GtkProgressBar and its plain-text label.
type progressWidgets struct {
	box           uintptr
	label         uintptr
	bar           uintptr
	pulseTimer    uint32
	indeterminate bool
}

const (
	paneMain  = 0
	paneSheet = 1
)

// panes are the panes on screen.
func (w *window) panes() []*pane {
	if w.sheet != nil {
		return []*pane{w.main, w.sheet.pane}
	}
	return []*pane{w.main}
}

// pane returns the pane a handler's user data names, or nil.
func (w *window) pane(index uintptr) *pane {
	switch {
	case index == paneMain:
		return w.main
	case index == paneSheet && w.sheet != nil:
		return w.sheet.pane
	}
	return nil
}

// top is the window a new dialog goes over: the presentation, the sheet
// or the main window.
func (w *window) top() uintptr {
	switch {
	case w.fileProgress != nil:
		return w.fileProgress.win
	case w.present != nil:
		return w.present.win
	case w.sheet != nil:
		return w.sheet.win
	}
	return w.win
}

// Signal and source handlers, made once.
var (
	handlersOnce        sync.Once
	onActivate          uintptr // GApplication::activate
	onCloseAsked        uintptr // GtkWindow::close-request of the main window
	onAction            uintptr // GSimpleAction::activate
	onTabChanged        uintptr // notify::visible-child-name
	onRowOpened         uintptr // GtkListView::activate
	onItem              uintptr // GtkSignalListItemFactory::setup and ::bind
	onIdle              uintptr // g_idle_add
	onTimer             uintptr // g_timeout_add
	onAnswered          uintptr // GAsyncReadyCallback of gtk_alert_dialog_choose
	onClipboardRead     uintptr // GAsyncReadyCallback of gdk_clipboard_read_async
	onClipboardBytes    uintptr // GAsyncReadyCallback of g_input_stream_read_bytes_async
	onURILaunched       uintptr // GAsyncReadyCallback of gtk_uri_launcher_launch
	onFileShared        uintptr // GAsyncReadyCallback of gtk_file_launcher_launch
	onListHeader        uintptr // GtkSignalListItemFactory for section headers
	compareListSections uintptr // GtkCustomSorter compares section keys
	// onField handles a form widget's signals with two arguments:
	// GtkEditable::changed, GtkTextBuffer::changed, GtkCalendar::day-selected,
	// GtkSpinButton::value-changed, GtkButton::clicked and GtkWidget::show.
	onField uintptr
	// onFieldNotify handles notify::active and notify::selected.
	onFieldNotify uintptr
	// onQuery handles a list's query widgets: GtkEditable::changed and
	// GtkSearchEntry::stop-search of the search entry,
	// GtkToggleButton::toggled of a toggle filter and GtkButton::clicked
	// of Load More. onQueryNotify handles a select filter's
	// notify::selected.
	onQuery       uintptr
	onQueryNotify uintptr
	// onSelection handles GtkSelectionModel::selection-changed,
	// onItemSelected a list item's notify::selected, onRowCheck a
	// row's check button's GtkCheckButton::toggled, and onRowMove a
	// row's Move up / Move down GtkButton::clicked.
	onSelection    uintptr
	onItemSelected uintptr
	onRowCheck     uintptr
	onRowMove      uintptr
	// onShortcut is the GtkShortcutFunc of the window's shortcuts that
	// are not actions.
	onShortcut uintptr
	// onClicked handles the sheet's Dismiss button and the presentation
	// dialog's buttons.
	onClicked uintptr
	// onDialogClose handles close-request of the sheet and of the
	// presentation dialog.
	onDialogClose uintptr
	// onPainted handles GdkFrameClock::after-paint for afterPaint.
	onPainted uintptr
	// onFileOpened, onFilesOpened, onFolderSelected, and onFileSaved handle
	// the separate GtkFileDialog async operations. onFileResponse handles
	// GtkNativeDialog::response for the GtkFileChooserNative fallback.
	onFileOpened     uintptr
	onFilesOpened    uintptr
	onFolderSelected uintptr
	onFileSaved      uintptr
	onFileResponse   uintptr
	// onWindowHide and onWindowActive re-mask secure fields when a window
	// hides or loses focus.
	onWindowHide   uintptr
	onWindowActive uintptr
	// onProgressPulse advances indeterminate GtkProgressBars on the GTK
	// thread.
	onProgressPulse uintptr
	// onKeyPressed handles GtkEventControllerKey::key-pressed for
	// focus-scoped screen action shortcuts.
	onKeyPressed uintptr
	// onPreeditChanged records the current composition on the text widget.
	onPreeditChanged uintptr
	// onDestroy clears borrowed handles and releases owned references.
	onDestroy uintptr
	// onCollection handles table and grid button/toggle signals.
	onCollection uintptr
	// onMediaImage fills one picture per idle iteration.
	onMediaImage uintptr
	// onTableOpen handles the Enter shortcut on a selected row toggle.
	onTableOpen uintptr
)

// Handler user data.
const (
	actionBack           = 1
	actionRun            = 2
	actionSheetBack      = 3
	actionSheetRun       = 4
	actionRowAction      = 5
	actionSheetRowAction = 6
	actionAppMenu        = 7

	destroyMain  = 1
	destroySheet = 2

	// A list factory's data is the pane (bit 0), then the phase and options.
	itemBind     = 1 << 1
	itemTeardown = 1 << 2
	itemChecks   = 1 << 3
	itemReorder  = 1 << 4

	shortcutFind          = 1
	shortcutSheetFind     = 2
	shortcutSheetBack     = 3
	shortcutSheetEscape   = 4
	shortcutPresentEscape = 5
	shortcutFileCancel    = 6

	clickDismiss    = 1
	clickFileCancel = 2
	clickPresent    = 16 // + the button's index

	closeSheet        = 1
	closePresent      = 2
	closeFileProgress = 3
)

func makeHandlers() {
	makeSecureHandlers()
	makeDropHandlers()
	onActivate = purego.NewCallback(func(app, data uintptr) {
		w := findWindow(func(w *window) bool { return w.gapp == app && !w.closing && w.route == "" })
		if w == nil {
			w = findWindow(func(w *window) bool { return w.gapp == app && !w.closing && w.controller.Started() })
		}
		if w != nil {
			w.activate()
		}
	})
	onCloseAsked = purego.NewCallback(func(win, data uintptr) uintptr {
		if w := windows[data]; w != nil {
			w.requestClose()
			return 1
		}
		return 0
	})
	onAction = purego.NewCallback(func(action, parameter, data uintptr) {
		w := signalWindow(action)
		if w == nil {
			return
		}
		switch data {
		case actionBack:
			w.goBack()
		case actionRun:
			if parameter != 0 {
				w.remaskPane(w.main)
				w.controller.Action(w.main.shown.Level, gVariantGetString(parameter, 0))
			}
		case actionSheetBack:
			w.sheetBack()
		case actionSheetRun:
			if parameter != 0 && w.sheet != nil {
				w.remaskPane(w.sheet.pane)
				w.controller.Action(w.sheet.pane.shown.Level, gVariantGetString(parameter, 0))
			}
		case actionAppMenu:
			if parameter != 0 {
				w.activateAppMenu(gVariantGetString(parameter, 0))
			}
		case actionRowAction:
			if parameter != 0 && w.sheet == nil {
				w.runRowAction(w.main, gVariantGetString(parameter, 0))
			}
		case actionSheetRowAction:
			if parameter != 0 && w.sheet != nil {
				w.runRowAction(w.sheet.pane, gVariantGetString(parameter, 0))
			}
		}
	})
	onTabChanged = purego.NewCallback(func(stack, spec, data uintptr) {
		if w := signalWindow(stack); w != nil {
			w.tabChanged()
		}
	})
	onRowOpened = purego.NewCallback(func(list, position, data uintptr) {
		w := signalWindow(list)
		if w == nil {
			return
		}
		if p := w.pane(data); p != nil && p.list != nil {
			if rowIndex, ok := activatableRowAt(p.list.items, uint32(position)); ok {
				w.controller.OpenRow(p.shown.Level, rowIndex)
			}
		}
	})
	onItem = purego.NewCallback(func(factory, item, data uintptr) {
		if w := signalWindow(factory); w != nil {
			w.item(item, data)
		}
	})
	onListHeader = purego.NewCallback(func(factory, header, phase uintptr) {
		listHeader(header, phase)
	})
	compareListSections = purego.NewCallback(func(a, b, data uintptr) int32 {
		return int32(strings.Compare(gtkStringObjectGetString(a), gtkStringObjectGetString(b)))
	})
	onField = purego.NewCallback(func(instance, data uintptr) {
		if w := signalWindow(instance); w != nil {
			w.fieldEvent(data)
		}
	})
	onFieldNotify = purego.NewCallback(func(instance, spec, data uintptr) {
		if w := signalWindow(instance); w != nil {
			w.fieldEvent(data)
		}
	})
	onQuery = purego.NewCallback(func(instance, data uintptr) {
		if w := signalWindow(instance); w != nil {
			w.queryEvent(data)
		}
	})
	onQueryNotify = purego.NewCallback(func(instance, spec, data uintptr) {
		if w := signalWindow(instance); w != nil {
			w.queryEvent(data)
		}
	})
	onSelection = purego.NewCallback(func(model, position, count, data uintptr) {
		if w := signalWindow(model); w != nil {
			w.selectionChanged(data)
		}
	})
	onItemSelected = purego.NewCallback(func(item, spec, data uintptr) {
		if w := signalWindow(item); w != nil {
			w.itemSelected(item, data)
		}
	})
	onRowCheck = purego.NewCallback(func(check, data uintptr) {
		if w := signalWindow(check); w != nil {
			w.rowChecked(check, data)
		}
	})
	onRowMove = purego.NewCallback(func(button, data uintptr) {
		if w := signalWindow(button); w != nil {
			w.rowMoved(button, data)
		}
	})
	onShortcut = purego.NewCallback(func(widget, args, data uintptr) uintptr {
		if w := signalWindow(widget); w != nil && w.shortcut(data) {
			return 1
		}
		return 0
	})
	onClicked = purego.NewCallback(func(button, data uintptr) {
		w := signalWindow(button)
		switch {
		case w == nil:
		case data == clickDismiss:
			w.controller.CloseSheet()
		case data == clickFileCancel:
			if w.fileProgress != nil && w.fileProgress.onCancel != nil {
				w.fileProgress.onCancel()
			}
		case data >= clickPresent:
			w.answerPresent(int(data - clickPresent))
		}
	})
	onDialogClose = purego.NewCallback(func(win, data uintptr) uintptr {
		w := signalWindow(win)
		switch {
		case w == nil:
			return 0
		case data == closeSheet && w.sheet != nil && w.sheet.win == win:
			w.controller.CloseSheet()
		case data == closePresent && w.present != nil && w.present.win == win:
			w.answerPresent(-1)
		case data == closeFileProgress && w.fileProgress != nil && w.fileProgress.win == win:
			if w.fileProgress.onCancel != nil {
				w.fileProgress.onCancel()
			}
		default:
			return 0
		}
		// The window closes when the frame or the answer says so.
		return 1
	})
	onPainted = purego.NewCallback(func(clock, data uintptr) {
		if w := windows[data]; w != nil {
			w.runPainted()
		}
	})
	onWindowHide = purego.NewCallback(func(win, data uintptr) {
		if w := signalWindow(win); w != nil {
			w.remaskAll()
		}
	})
	onWindowActive = purego.NewCallback(func(win, spec, data uintptr) {
		if w := signalWindow(win); w != nil && !gtkWindowIsActive(win) {
			w.remaskAll()
		}
	})
	onProgressPulse = purego.NewCallback(func(data uintptr) uintptr {
		w := windows[data>>1]
		if w == nil {
			return sourceRemove
		}
		p := w.pane(data & 1)
		if p == nil || p.progress == nil || !p.progress.indeterminate {
			return sourceRemove
		}
		gtkProgressBarPulse(p.progress.bar)
		return sourceContinue
	})
	onKeyPressed = purego.NewCallback(func(controller, keyval, keycode, state, data uintptr) uintptr {
		if w := signalWindow(controller); w != nil && w.handleKeyPressed(uint32(keyval), uint32(keycode), uint32(state), data) {
			return 1
		}
		return 0
	})
	onPreeditChanged = purego.NewCallback(func(widget uintptr, preedit *byte, data uintptr) {
		var active uintptr
		if preedit != nil && *preedit != 0 {
			active = 1
		}
		gObjectSetData(widget, preeditDataKey, active)
	})
	onDestroy = purego.NewCallback(func(widget, data uintptr) {
		if w := windows[gObjectGetData(widget, windowKey)]; w != nil {
			w.handleDestroy(widget, data)
		}
	})
	onCollection = purego.NewCallback(func(widget, data uintptr) {
		if w := signalWindow(widget); w != nil {
			w.collectionEvent(widget, data)
		}
	})
	onMediaImage = purego.NewCallback(loadMediaImage)
	onTableOpen = purego.NewCallback(func(widget, args, data uintptr) uintptr {
		if w := signalWindow(widget); w != nil && !w.reconciling {
			p := w.pane(data)
			if p != nil && p.table != nil && gtkToggleButtonGetActive(widget) && w.openTableRow(p, p.table.selectButtons[widget]) {
				return 1
			}
		}
		return 0
	})
	onIdle = purego.NewCallback(func(data uintptr) uintptr {
		runPosted()
		return sourceRemove
	})
	onTimer = purego.NewCallback(func(data uintptr) uintptr {
		if w := findWindow(func(w *window) bool { return w.afterRuns[data] != nil }); w != nil {
			run := w.afterRuns[data]
			delete(w.afterRuns, data)
			delete(w.timers, data)
			run()
		}
		return sourceRemove
	})
	onAnswered = purego.NewCallback(func(dialog, result, data uintptr) {
		var failure uintptr
		index := gtkAlertDialogChooseFinish(dialog, result, uintptr(unsafe.Pointer(&failure)))
		if failure != 0 {
			gErrorFree(failure)
			index = -1
		}
		gObjectUnref(dialog)
		if w := findWindow(func(w *window) bool { return w.dialogs[data] != nil }); w != nil {
			answer := w.dialogs[data]
			delete(w.dialogs, data)
			w.syncAppMenu()
			answer(int(index))
		}
	})
	onClipboardRead = purego.NewCallback(func(clipboard, result, data uintptr) {
		handleClipboardReadCallback(clipboard, result, data)
	})
	onClipboardBytes = purego.NewCallback(func(stream, result, data uintptr) {
		handleClipboardBytesCallback(stream, result, data)
	})
	onURILaunched = purego.NewCallback(func(launcher, result, data uintptr) {
		handleURILaunchedCallback(launcher, result, data)
	})
	onFileShared = purego.NewCallback(func(launcher, result, data uintptr) {
		handleFileSharedCallback(launcher, result, data)
	})
	onFileOpened = purego.NewCallback(func(dialog, result, data uintptr) {
		finishGTKFileDialog(dialog, result, data, gtkFileDialogOpenFinish)
	})
	onFilesOpened = purego.NewCallback(func(dialog, result, data uintptr) {
		finishGTKFileDialogMultiple(dialog, result, data)
	})
	onFolderSelected = purego.NewCallback(func(dialog, result, data uintptr) {
		finishGTKFileDialog(dialog, result, data, gtkFileDialogSelectFolderFinish)
	})
	onFileSaved = purego.NewCallback(func(dialog, result, data uintptr) {
		finishGTKFileDialog(dialog, result, data, gtkFileDialogSaveFinish)
	})
	onFileResponse = purego.NewCallback(func(native, response, data uintptr) {
		if w := signalWindow(native); w != nil {
			w.finishGTKFileChooserNative(native, int32(response), data)
		}
	})
}

// Work finished on other goroutines comes back to the GTK thread through
// g_idle_add, which may be called from any thread.
var (
	postMu    sync.Mutex
	postQueue []func()
	postArmed bool
)

func post(run func()) {
	postMu.Lock()
	postQueue = append(postQueue, run)
	arm := !postArmed
	postArmed = true
	postMu.Unlock()
	if arm {
		gIdleAdd(onIdle, 0)
	}
}

func runPosted() {
	postMu.Lock()
	queue := postQueue
	postQueue, postArmed = nil, false
	postMu.Unlock()
	for _, run := range queue {
		run()
	}
}

// runner runs backend work on a goroutine and its result on the GTK
// thread.
func (w *window) runner(work func() func()) {
	go func() {
		done := work()
		post(func() {
			if !w.closing {
				done()
			}
		})
	}()
}

// activate builds the window, or shows it again when the app is launched
// a second time.
func (w *window) activate() {
	if w.win != 0 {
		gtkWindowPresent(w.top())
		return
	}
	w.build()
	w.startTray()
	gtkWindowPresent(w.win)
	w.controller.Start(w.dir)
}

func (w *window) build() {
	w.win = gtkApplicationWindowNew(w.gapp)
	// Transient dialogs inherit the parent's group. A modal grab must
	// leave the other application windows interactive.
	group := gtkWindowGroupNew()
	gtkWindowGroupAddWindow(group, w.win)
	gObjectUnref(group)
	gtkWindowSetTitle(w.win, w.app.Name)
	gtkWindowSetDefaultSize(w.win, 900, 640)
	w.connect(w.win, "close-request", onCloseAsked, w.id)
	w.connect(w.win, "hide", onWindowHide, 0)
	w.connect(w.win, "notify::is-active", onWindowActive, 0)
	w.connect(w.win, "destroy", onDestroy, destroyMain)

	header := gtkHeaderBarNew()
	w.back = gtkButtonNewFromIconName(IconBack)
	label(w.back, "Back")
	gtkActionableSetActionName(w.back, "win.back")
	gtkHeaderBarPackStart(header, w.back)
	w.spinner = gtkSpinnerNew()
	gtkHeaderBarPackStart(header, w.spinner)
	w.actions = gtkBoxNew(orientationHorizontal, 6)
	gtkHeaderBarPackEnd(header, w.actions)
	gtkWindowSetTitlebar(w.win, header)

	w.backAction = gSimpleActionNew("back", 0)
	w.connect(w.backAction, "activate", onAction, actionBack)
	gActionMapAddAction(w.win, w.backAction)
	gObjectUnref(w.backAction)
	stringType := gVariantTypeNew("s")
	run := gSimpleActionNew("run", stringType)
	rowAction := gSimpleActionNew("row-action", stringType)
	w.connect(run, "activate", onAction, actionRun)
	gActionMapAddAction(w.win, run)
	gObjectUnref(run)
	w.menuAction = gSimpleActionNew("menu", stringType)
	gVariantTypeFree(stringType)
	w.connect(w.menuAction, "activate", onAction, actionAppMenu)
	gSimpleActionSetEnabled(w.menuAction, false)
	gActionMapAddAction(w.win, w.menuAction)
	gObjectUnref(w.menuAction)
	w.connect(rowAction, "activate", onAction, actionRowAction)
	gActionMapAddAction(w.win, rowAction)
	gObjectUnref(rowAction)

	// Capture Back and Find before the focused widget sees the key. Find
	// yields Ctrl+F to a screen shortcut declared on the pane.
	shortcuts := gtkShortcutControllerNew()
	gtkEventControllerSetPropagationPhase(shortcuts, phaseCapture)
	gtkShortcutControllerAddShortcut(shortcuts, gtkShortcutNew(gtkShortcutTriggerParseString("<Alt>Left"), gtkNamedActionNew("win.back")))
	addShortcut(shortcuts, "<Control>f", shortcutFind)
	gtkWidgetAddController(w.win, shortcuts)

	// Screen action shortcuts run in the bubble phase after focused
	// widgets, popovers and input methods have first chance at the key.
	keys := gtkEventControllerKeyNew()
	gtkEventControllerSetPropagationPhase(keys, phaseBubble)
	w.connect(keys, "key-pressed", onKeyPressed, paneMain)
	gtkWidgetAddController(w.win, keys)

	body := gtkBoxNew(orientationHorizontal, 0)
	w.stack = gtkStackNew()
	gtkWidgetSetHexpand(w.stack, true)
	w.sidebar = gtkStackSidebarNew()
	gtkWidgetSetSizeRequest(w.sidebar, 200, -1)
	w.rule = gtkSeparatorNew(orientationVertical)
	gtkBoxAppend(body, w.sidebar)
	gtkBoxAppend(body, w.rule)
	gtkBoxAppend(body, w.stack)
	w.connect(w.stack, "notify::visible-child-name", onTabChanged, 0)

	outer := gtkBoxNew(orientationVertical, 0)
	w.menuBar = gtkPopoverMenuBarNewFromModel(0)
	gtkWidgetSetVisible(w.menuBar, false)
	gtkBoxAppend(outer, w.menuBar)
	gtkWidgetSetVexpand(body, true)
	gtkBoxAppend(outer, body)
	w.status = statusLine()
	gtkBoxAppend(outer, w.status)
	gtkWindowSetChild(w.win, outer)

	w.main = &pane{index: paneMain, box: gObjectRefSink(gtkBoxNew(orientationVertical, 12))}
	w.Changed()
}

// addShortcut adds a shortcut that calls onShortcut with kind.
func addShortcut(controller uintptr, trigger string, kind uintptr) {
	gtkShortcutControllerAddShortcut(controller, gtkShortcutNew(gtkShortcutTriggerParseString(trigger), gtkCallbackActionNew(onShortcut, kind, 0)))
}

// statusLine is the dimmed line under a window's content.
func statusLine() uintptr {
	status := gtkLabelNew("")
	gtkLabelSetXalign(status, 0)
	gtkLabelSetWrap(status, true)
	gtkWidgetAddCSSClass(status, "dim-label")
	gtkWidgetAddCSSClass(status, "caption")
	margins(status, 6, 12)
	gtkWidgetSetVisible(status, false)
	return status
}

// Changed draws the controller's current frame. It is the Surface method
// the controller calls after every change.
func (w *window) Changed() {
	if w.closing || w.win == 0 {
		return
	}
	frame := w.controller.Frame(false)
	w.frame = frame
	v := mapFrame(frame)
	gtkWindowSetTitle(w.win, v.Title)
	gtkWidgetSetVisible(w.back, v.Back)
	gSimpleActionSetEnabled(w.backAction, v.Back)
	gtkSpinnerSetSpinning(w.spinner, v.Busy)
	gtkWidgetSetVisible(w.spinner, v.Busy)
	gtkWidgetSetSensitive(w.sidebar, !v.TabsLocked)
	if !w.drawn || !reflect.DeepEqual(v.Buttons, w.shown.Buttons) || !reflect.DeepEqual(v.Menu, w.shown.Menu) {
		setActions(w.actions, "win.run", v.Buttons, v.Menu)
	}
	active := v.ActiveTab
	if w.wantTab >= 0 && v.Busy {
		active = w.wantTab
	} else {
		w.wantTab = -1
	}
	if !w.drawn || !reflect.DeepEqual(v.Tabs, w.shownTabs) {
		w.setTabs(v.Tabs, active)
	} else {
		w.showTab(active)
	}
	back := uintptr(0)
	if v.Back {
		back = w.back
	}
	w.drawPane(w.main, v.Content, w.win, back)
	gtkLabelSetText(w.status, v.Status)
	gtkWidgetSetVisible(w.status, v.Status != "")
	w.shown, w.drawn = v, true
	w.updateSheet(v.Sheet, v.Status)
	w.syncFileDrops()
	w.syncAllSliders()
	w.syncAppMenu()
}

// drawPane shows c in p, whose widgets are in the window owner. A new
// screen, or a change of shape, builds the widgets again; otherwise they
// are updated in place, so typing, the caret and the focus stay. back is
// the button that takes the focus when the content had it and has
// nothing else to give it to, or 0.
func (w *window) drawPane(p *pane, c content, owner, back uintptr) {
	newScreen := !p.drawn || c.Key != p.shown.Key
	requery := newScreen && p.drawn && c.requeries(p.shown)
	if newScreen && p.drawn && !requery && w.files != nil {
		if p.index == paneSheet && w.sheet != nil {
			w.files.ownerLost(fileOwner{sheet: true, id: w.sheet.id})
		} else if p.index == paneMain {
			w.files.ownerLost(fileOwner{sheet: false, id: 1})
		}
	}
	if (newScreen && !requery) || !sameShape(c, p.shown) {
		w.rebuild(p, c, owner, back, newScreen && !requery)
		return
	}
	// Only values changed: typing, a checkpoint, a failed save, a
	// selection, progress, or the list/table/grid/rich-text read again. The widgets stay.
	previous := p.shown
	p.shown = c
	w.updateMedia(p, previous)
	w.updateProgress(p, c.Progress)
	if c.Form != nil {
		w.updateForm(p, c.Form)
	}
	if c.List && c.Grid == nil && p.list != nil {
		w.updateList(p, c, owner)
	}
	if c.Grid != nil && p.grid != nil {
		w.updateGrid(p, c, owner)
	}
	if c.Table != nil && p.table != nil {
		w.updateTable(p, c.Table, owner)
	}
	if c.RichText != nil && p.richText != nil {
		w.updateRichText(p, c.RichText)
	}
}

// rebuild builds p's widgets for c and places the focus. fresh is set
// for a new screen.
func (w *window) rebuild(p *pane, c content, owner, back uintptr, fresh bool) {
	// Clear the focus first if it is in the old content, so GTK does not
	// pass it to the next focusable widget, such as a selectable label,
	// which would select all its text.
	focus := gtkWindowGetFocus(owner)
	focusInside := focus != 0 && gtkWidgetIsAncestor(focus, p.box)
	field := w.focusedField(p, focus)
	query := focusedQuery(p, focus)
	var tileFocus gridTileFocus
	if !fresh {
		tileFocus = p.grid.focusedTile(focus)
	}
	if focusInside {
		gtkWindowSetFocus(owner, 0)
	}
	p.shown, p.drawn = c, true
	w.setContent(p, c)
	// A new screen's list takes the focus on its first row, so the arrow
	// keys and Enter work at once. A new form focuses its first empty
	// text field; a form drawn again keeps the focused field, and a list
	// drawn again its focused search entry or filter. A screen without
	// any of these gives the focus to back, when there is one; a new
	// sheet does too, since nothing in its window has the focus yet.
	switch {
	case !fresh && query >= 0 && focusQuery(p, query):
	case p.grid.restoreTileFocus(tileFocus):
	case p.form != nil && fresh && w.focusForm(p, c.Form.focusField()):
	case p.form != nil && focusInside && w.focusForm(p, field):
	case p.list != nil && len(p.list.items) > 0 && (fresh || focusInside):
		gtkListViewScrollTo(p.list.view, 0, listScrollFocus, 0)
		gtkWidgetGrabFocus(p.list.view)
	case p.grid != nil && c.Grid != nil && len(c.Grid.Tiles) > 0 && (fresh || focusInside) && w.focusGrid(p):
	case p.table != nil && c.Table != nil && len(c.Table.Rows) > 0 && (fresh || focusInside) && w.focusTable(p):
	case (focusInside || fresh && p.index == paneSheet) && back != 0:
		gtkWidgetGrabFocus(back)
	}
}

// setActions fills box, at the end of a header bar, with buttons in
// screen order, then the More menu. Buttons and menu items activate
// action with the action's ID.
//
// It returns the suggested action's button, or 0.
func setActions(box uintptr, action string, buttons, menu []button) (suggested uintptr) {
	removeChildren(box)
	for _, b := range buttons {
		var widget uintptr
		if b.Icon != "" {
			widget = gtkButtonNewFromIconName(b.Icon)
			label(widget, b.Label)
		} else {
			widget = gtkButtonNewWithLabel(b.Label)
		}
		if b.Suggested {
			gtkWidgetAddCSSClass(widget, "suggested-action")
			suggested = widget
		}
		gtkActionableSetActionName(widget, action)
		gtkActionableSetActionTargetValue(widget, gVariantNewString(b.ID))
		gtkBoxAppend(box, widget)
	}
	if len(menu) == 0 {
		return suggested
	}
	model := gMenuNew()
	for _, item := range menu {
		entry := gMenuItemNew(item.Label, nil)
		gMenuItemSetActionValue(entry, action, gVariantNewString(item.ID))
		gMenuAppendItem(model, entry)
		gObjectUnref(entry)
	}
	more := gtkMenuButtonNew()
	gtkMenuButtonSetIconName(more, IconMore)
	gtkMenuButtonSetMenuModel(more, model)
	gObjectUnref(model)
	label(more, "More")
	gtkBoxAppend(box, more)
	return suggested
}

// noTab names the stack's one page when the screen has no tabs.
const noTab = "\x00screen"

// setTabs replaces the stack's pages, one a tab, and moves the content
// box into the active one.
func (w *window) setTabs(tabs []tab, active int) {
	w.switching = true
	defer func() { w.switching = false }()
	// GTK 4.14's sidebar borrows GtkStackPage pointers. Disconnect it
	// while the pages are alive: gtk_stack_remove releases the page
	// before notifying the sidebar that the model changed.
	gtkStackSidebarSetStack(w.sidebar, 0)
	w.detachContent()
	for _, page := range w.pages {
		gtkStackRemove(w.stack, page)
	}
	w.pages = map[string]uintptr{}
	add := func(name, title string) {
		page := gtkBoxNew(orientationVertical, 0)
		gtkStackAddTitled(w.stack, page, name, title)
		w.pages[name] = page
	}
	if len(tabs) == 0 {
		add(noTab, "")
	}
	for _, t := range tabs {
		add(t.ID, t.Label)
	}
	w.shownTabs = tabs
	if len(tabs) > 0 {
		gtkStackSidebarSetStack(w.sidebar, w.stack)
	}
	gtkWidgetSetVisible(w.sidebar, len(tabs) > 0)
	gtkWidgetSetVisible(w.rule, len(tabs) > 0)
	w.showTab(active)
}

// showTab shows tab index's page, or the first, with the content in it.
func (w *window) showTab(index int) {
	name := noTab
	switch {
	case index >= 0 && index < len(w.shownTabs):
		name = w.shownTabs[index].ID
	case len(w.shownTabs) > 0:
		name = w.shownTabs[0].ID
	}
	w.switching = true
	gtkStackSetVisibleChildName(w.stack, name)
	w.switching = false
	w.placeContent(name)
}

// placeContent moves the content box into page name.
func (w *window) placeContent(name string) {
	page := w.pages[name]
	if page == 0 || gtkWidgetGetFirstChild(page) == w.main.box {
		return
	}
	w.detachContent()
	gtkBoxAppend(page, w.main.box)
}

// detachContent takes the content box out of its page. The window holds
// its own reference to the box, so it lives on between pages.
func (w *window) detachContent() {
	for _, page := range w.pages {
		if gtkWidgetGetFirstChild(page) == w.main.box {
			gtkBoxRemove(page, w.main.box)
		}
	}
}

// tabChanged follows a click in the sidebar: the content moves to the
// new page at once and the controller opens the tab's route. If the
// controller does not change tabs, the next draw shows the old one again.
func (w *window) tabChanged() {
	if w.switching {
		return
	}
	name := gtkStackGetVisibleChildName(w.stack)
	for i, t := range w.shownTabs {
		if t.ID == name {
			w.placeContent(name)
			if i != w.shown.ActiveTab {
				w.wantTab = i
				w.controller.OpenTab(i)
				// A tab the controller does not open, or one waiting on a
				// question, shows the current tab again.
				if !w.controller.Busy() {
					post(w.Changed)
				}
			}
			return
		}
	}
}

// setContent rebuilds p's content box for c.
func (w *window) setContent(p *pane, c content) {
	w.teardownPane(p)
	removeChildren(p.box)
	margins(p.box, 12, 12)
	if c.Prompt != "" {
		gtkBoxAppend(p.box, wrapped(c.Prompt))
	}
	if c.Progress != nil {
		w.buildProgress(p, c.Progress)
	}
	if c.List && c.Grid == nil {
		w.buildList(p, c)
	}
	if c.Grid != nil {
		w.buildGrid(p, c)
	}
	if c.Table != nil {
		w.buildTable(p, c.Table)
	}
	if c.RichText != nil {
		w.buildRichText(p, c)
	}
	if c.Text != "" {
		text := wrapped(c.Text)
		gtkLabelSetSelectable(text, true)
		gtkWidgetSetValign(text, alignStart)
		if !c.List && c.Table == nil && c.RichText == nil && c.Form == nil {
			scroller := gtkScrolledWindowNew()
			gtkScrolledWindowSetPolicy(scroller, policyNever, policyAutomatic)
			gtkScrolledWindowSetChild(scroller, text)
			gtkWidgetSetVexpand(scroller, true)
			gtkBoxAppend(p.box, scroller)
		} else {
			gtkBoxAppend(p.box, text)
		}
	}
	if c.Form != nil {
		box := gtkBoxNew(orientationVertical, 12)
		w.buildForm(p, box, c.Form)
		scroller := gtkScrolledWindowNew()
		gtkScrolledWindowSetPolicy(scroller, policyNever, policyAutomatic)
		gtkScrolledWindowSetChild(scroller, box)
		gtkWidgetSetVexpand(scroller, true)
		gtkBoxAppend(p.box, scroller)
	}
	w.updateMedia(p, content{})
}

// goBack is the Back button and Alt+Left. The sheet has its own.
func (w *window) goBack() {
	if !w.shown.Back || w.sheet != nil {
		return
	}
	w.controller.Back()
}

// shortcut runs a shortcut that is not an action and reports whether it
// did anything; a shortcut that does nothing lets the key go on to the
// focused widget.
func (w *window) shortcut(kind uintptr) bool {
	switch kind {
	case shortcutFind:
		return w.findShortcut(paneMain)
	case shortcutSheetFind:
		return w.findShortcut(paneSheet)
	case shortcutSheetBack:
		return w.sheetBack()
	case shortcutSheetEscape:
		if w.sheet != nil {
			w.controller.CloseSheet()
			return true
		}
	case shortcutPresentEscape:
		if w.present != nil {
			w.answerPresent(-1)
			return true
		}
	case shortcutFileCancel:
		if w.fileProgress != nil && w.fileProgress.onCancel != nil {
			w.fileProgress.onCancel()
			return true
		}
	}
	return false
}

// Alert shows message in a dialog over the window.
func (w *window) Alert(message string) {
	w.choose(message, "", []string{"OK"}, 0, 0, nil)
}

// Ask shows the question asked before leaving unsaved changes.
func (w *window) Ask(prompt nativeframe.LeavePrompt, answer func(choice string)) {
	labels, choices := []string{prompt.KeepEditing}, []string{""}
	if prompt.KeepDraft != "" {
		labels, choices = append(labels, prompt.KeepDraft), append(choices, "keep")
	}
	labels, choices = append(labels, prompt.Discard), append(choices, "discard")
	w.choose(prompt.Title, prompt.Message, labels, 0, 0, func(index int) {
		if index < 0 || index >= len(choices) {
			index = 0
		}
		answer(choices[index])
	})
}

// choose shows a modal GtkAlertDialog over the top window and calls
// answer with the chosen button's index, or -1 when it is dismissed.
func (w *window) choose(message, detail string, labels []string, cancel, preferred int, answer func(int)) {
	w.finishURIRead("")
	dialog := gtkAlertDialogNew(alertText(message))
	if detail != "" {
		gtkAlertDialogSetDetail(dialog, detail)
	}
	array, first := cStrings(labels)
	gtkAlertDialogSetButtons(dialog, first)
	runtime.KeepAlive(array)
	gtkAlertDialogSetCancelButton(dialog, int32(cancel))
	gtkAlertDialogSetDefaultButton(dialog, int32(preferred))
	id := nextID()
	parent := w.top()
	w.dialogs[id] = func(index int) {
		// Without a window manager nothing gives the keyboard back to the
		// window that asked, so present it again while it is still the top
		// window.
		if w.top() == parent {
			gtkWindowPresent(parent)
		}
		if answer != nil {
			answer(index)
		}
	}
	w.syncAppMenu()
	gtkAlertDialogChoose(dialog, parent, 0, onAnswered, id)
}

// afterPaint runs run once widget's next frame has been laid out and
// painted, so it sees the sizes of widgets changed just now. An idle
// callback can run before that frame.
func (w *window) afterPaint(widget uintptr, run func()) {
	w.painted = append(w.painted, run)
	if w.paintHandler != 0 {
		return
	}
	if w.paintClock = gtkWidgetGetFrameClock(widget); w.paintClock == 0 {
		w.runPainted()
		return
	}
	// The surface can release its clock before the window emits destroy.
	gObjectRef(w.paintClock)
	w.paintHandler = gSignalConnectData(w.paintClock, "after-paint", onPainted, w.id, 0, 0)
}

func (w *window) disconnectPaint() {
	if w.paintHandler != 0 {
		gSignalHandlerDisconnect(w.paintClock, w.paintHandler)
		gObjectUnref(w.paintClock)
		w.paintHandler, w.paintClock = 0, 0
	}
}

func (w *window) runPainted() {
	w.disconnectPaint()
	runs := w.painted
	w.painted = nil
	for _, run := range runs {
		run()
	}
}

// After runs run on the GTK thread after delay.
func (w *window) After(delay time.Duration, run func()) (cancel func()) {
	id := nextID()
	w.afterRuns[id] = run
	w.timers[id] = gTimeoutAdd(uint32(max(0, delay.Milliseconds())), onTimer, id)
	return func() {
		if source, ok := w.timers[id]; ok {
			delete(w.timers, id)
			delete(w.afterRuns, id)
			gSourceRemove(source)
		}
	}
}

// label sets an icon button's tooltip and accessible name.
func label(widget uintptr, text string) {
	gtkWidgetSetTooltipText(widget, text)
	gtkAccessibleUpdateProperty(widget, accessibleLabel, text, -1)
}

func wrapped(text string) uintptr {
	l := gtkLabelNew(text)
	gtkLabelSetWrap(l, true)
	gtkLabelSetXalign(l, 0)
	return l
}

func margins(widget uintptr, vertical, horizontal int32) {
	gtkWidgetSetMarginTop(widget, vertical)
	gtkWidgetSetMarginBottom(widget, vertical)
	gtkWidgetSetMarginStart(widget, horizontal)
	gtkWidgetSetMarginEnd(widget, horizontal)
}

// removeChildren removes every child of a box.
func removeChildren(box uintptr) {
	for child := gtkWidgetGetFirstChild(box); child != 0; child = gtkWidgetGetFirstChild(box) {
		gtkBoxRemove(box, child)
	}
}

// inside reports whether widget is focus or holds it.
func inside(focus, widget uintptr) bool {
	return focus != 0 && widget != 0 && (focus == widget || gtkWidgetIsAncestor(focus, widget))
}

func (w *window) isPaneModalBlocked(p *pane) bool {
	if p == nil {
		return true
	}
	if w.present != nil {
		return true
	}
	return p.index == paneMain && w.sheet != nil
}

func (w *window) syncAllSliders() {
	for _, p := range w.panes() {
		w.syncSliders(p)
	}
}

func (w *window) buildProgress(p *pane, v *progressView) {
	pw := &progressWidgets{
		box:   gtkBoxNew(orientationVertical, 4),
		label: wrapped(""),
		bar:   gtkProgressBarNew(),
	}
	gtkProgressBarSetShowText(pw.bar, false)
	gtkWidgetSetFocusable(pw.bar, false)
	gtkWidgetSetHexpand(pw.bar, true)
	gtkBoxAppend(pw.box, pw.label)
	gtkBoxAppend(pw.box, pw.bar)
	gtkBoxAppend(p.box, pw.box)
	p.progress = pw
	w.updateProgress(p, v)
}

func (w *window) updateProgress(p *pane, v *progressView) {
	if p == nil || p.progress == nil {
		return
	}
	pw := p.progress
	if v == nil {
		w.stopProgressPulse(p)
		gtkWidgetSetVisible(pw.box, false)
		return
	}
	gtkWidgetSetVisible(pw.box, true)
	gtkLabelSetText(pw.label, v.Label)
	gtkWidgetSetVisible(pw.label, v.Label != "")
	if v.Label != "" {
		gtkAccessibleUpdateProperty(pw.bar, accessibleLabel, v.Label, -1)
	} else {
		gtkAccessibleResetProperty(pw.bar, accessibleLabel)
	}
	if v.Indeterminate {
		pw.indeterminate = true
		gtkProgressBarPulse(pw.bar)
		if pw.pulseTimer == 0 {
			pw.pulseTimer = gTimeoutAdd(120, onProgressPulse, w.id<<1|uintptr(p.index))
		}
		return
	}
	w.stopProgressPulse(p)
	gtkProgressBarSetFraction(pw.bar, v.Fraction)
}

func (w *window) stopProgressPulse(p *pane) {
	if p == nil || p.progress == nil {
		return
	}
	if p.progress.pulseTimer != 0 {
		gSourceRemove(p.progress.pulseTimer)
		p.progress.pulseTimer = 0
	}
	p.progress.indeterminate = false
}
