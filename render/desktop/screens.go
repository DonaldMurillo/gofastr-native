package desktop

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/internal/wintray"
	"github.com/DonaldMurillo/gofastr-native/render/internal/xdg"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// ScreensRenderer is the GPU window's name in the runtime's hello.
const ScreensRenderer = "gpu"

// screensRenderer lists what the GPU window provides. The runtime refuses
// to open a screen that requires anything else.
var screensRenderer = nativeframe.Renderer{Name: ScreensRenderer, Label: "GPU", MediaComponent: media.Name, Capabilities: map[nativeui.Capability]nativeui.Support{
	nativeui.CapabilityNavigation:   nativeui.SupportAvailable,
	nativeui.CapabilityEditor:       nativeui.SupportAvailable,
	nativeui.CapabilityDrafts:       nativeui.SupportAvailable,
	nativeui.CapabilityAnnouncement: nativeui.SupportAvailable,
	nativeui.CapabilityPresentation: nativeui.SupportAvailable,
	nativeui.CapabilitySheets:       nativeui.SupportAvailable,
	nativeui.CapabilityLive:         nativeui.SupportAvailable,
	nativeui.CapabilityView:         nativeui.SupportAvailable,
	nativeui.CapabilityViewPatch:    nativeui.SupportAvailable,
	nativeui.CapabilityViewport:     nativeui.SupportAvailable,
}}

// MainScreens runs RunScreens until the window closes and returns the
// process exit code, printing any error.
func MainScreens(app nativeframe.App) int {
	if err := RunScreens(context.Background(), app); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// RunScreens opens a GPU window showing a nativeui app's screens, with
// its data in ScreensDataDir(app.ID), and returns when the window closes
// or ctx is canceled, after the app's Stop. The app runs in this process;
// every screen is opened through the runtime's command protocol, which
// owns form editing and drafts. On macOS call it from the main goroutine.
// On Windows system dialogs must close before the window loop can observe
// context cancellation.
func RunScreens(ctx context.Context, app nativeframe.App) error {
	if err := app.Validate(); err != nil {
		return fmt.Errorf("desktop: %w", err)
	}
	if runtime.GOOS == "windows" && app.NotificationAreaIcon && !wintray.ValidName(app.Name) {
		return errors.New("desktop: a notification-area icon requires a valid App.Name")
	}
	dir, err := ScreensDataDir(app.ID)
	if err != nil {
		return err
	}
	return runPlatformScreens(ctx, app, dir)
}

func (w *screens) startServices(ctx context.Context) {
	serviceContext, cancelServices := context.WithCancel(ctx)
	w.cancelServices = cancelServices
	if w.bindServices != nil {
		w.bindServices(serviceContext)
	}
	printContext, cancelPrint := context.WithCancel(ctx)
	w.cancelPrint = cancelPrint
	w.services.PrintPDF = w.platformPDFPrinter(printContext)
	speechContext, cancelSpeech := context.WithCancel(ctx)
	w.cancelSpeech = cancelSpeech
	newSpeaker := w.newSpeaker
	if newSpeaker == nil {
		newSpeaker = w.platformSpeaker
	}
	w.services.SpeakText = newSpeaker(speechContext)
}

func (w *screens) stopServices() error {
	w.mu.Lock()
	if w.stopping || w.closed {
		w.mu.Unlock()
		return nil
	}
	w.stopping = true
	timers := w.timers
	w.timers = nil
	cancelFiles := w.cancelFiles
	w.mu.Unlock()
	for _, cancel := range timers {
		cancel()
	}
	if cancelFiles != nil {
		cancelFiles()
	}
	if w.cancelServices != nil {
		w.cancelServices()
	}
	if w.cancelPrint != nil {
		w.cancelPrint()
	}
	if w.cancelSpeech != nil {
		w.cancelSpeech()
	}
	if w.fileDialogs.close != nil {
		w.fileDialogs.close()
	}
	w.clearPDF()
	filebridge.Release(w.fileTransfer)
	w.serviceWorkers.Wait()
	w.fileWorkers.Wait()
	w.printWorkers.Wait()
	w.speechWorkers.Wait()
	w.mu.Lock()
	w.closed = true
	pending := w.posted
	w.posted = nil
	w.mu.Unlock()
	// Workers have finished posting. Deliver picker cancellations on the
	// window's thread before disconnecting, even without another frame.
	for _, work := range pending {
		if work.cancel != nil {
			work.cancel()
		}
	}
	err := w.controller.Shutdown()
	if w.services.MediaControls != nil {
		w.services.MediaControls.Close()
	}
	return err
}

func (w *screens) runWindow(ctx context.Context, run func(context.Context, func() View, <-chan struct{}) error) error {
	w.startServices(ctx)
	err := run(ctx, w.view, w.updates)
	return errors.Join(err, w.stopServices())
}

// ScreensDataDir is the per-user data directory for app id, created if
// needed: %LOCALAPPDATA%\<id> on Windows, ~/Library/Application
// Support/<id> on macOS, $XDG_DATA_HOME/<id> (or ~/.local/share/<id>) on
// Linux, the same directory the GTK renderer uses, and the user
// configuration directory elsewhere.
func ScreensDataDir(id string) (string, error) {
	if id == "" || id != filepath.Base(id) || id == "." || id == ".." {
		return "", fmt.Errorf("desktop: app ID %q is not a directory name", id)
	}
	if runtime.GOOS == "linux" {
		dir, err := xdg.DataDir(id)
		if err != nil {
			return "", fmt.Errorf("desktop: %w", err)
		}
		return dir, nil
	}
	base := os.Getenv("LOCALAPPDATA")
	if runtime.GOOS != "windows" || base == "" {
		var err error
		if base, err = os.UserConfigDir(); err != nil {
			return "", err
		}
	}
	dir := filepath.Join(base, id)
	return dir, os.MkdirAll(dir, 0o700)
}

// screens draws a nativeframe.Controller's frames with desktop nodes. Its
// methods run on the window thread; work finished elsewhere is posted and
// runs at the start of the next view.
type screens struct {
	app            nativeframe.App
	dir            string
	controller     *nativeframe.Controller
	started        bool
	secondary      bool
	stopping       bool
	closed         bool
	checkingClose  bool
	openWindow     func(string)
	ownerHWND      func() uintptr
	keepAwake      *winhost.KeepAwakeGroup
	updates        chan struct{}
	after          func(time.Duration, func()) func() bool
	run            nativeframe.Runner
	customRun      bool
	fileDialogs    fileDialogs
	fileDrops      bool
	fileTransfer   string
	fileCtx        context.Context
	cancelFiles    context.CancelFunc
	fileWorkers    sync.WaitGroup
	printWorkers   sync.WaitGroup
	serviceWorkers sync.WaitGroup
	bindServices   func(context.Context)
	cancelServices context.CancelFunc
	cancelPrint    context.CancelFunc
	cancelSpeech   context.CancelFunc
	services       nativeframe.DesktopServices
	decodePDF      pdfDecoder
	pdf            *pdfPreview
	pdfWorking     bool
	speechWorkers  sync.WaitGroup
	newSpeaker     func(context.Context) func(context.Context, speech.Request, func(nativeui.ServiceResult))

	mu        sync.Mutex
	posted    []screensWork
	timers    map[uint64]func()
	nextTimer uint64

	alerts     []string
	asking     *screensAsk
	presenting *screensPresent
	// Track the last pane and sheet independently so closing a sheet can
	// restore focus to the same control in its pane.
	shown, shownSheet string
	// typed is the search text typed into a list's search box, by the
	// list's route, until the list shows results for it. A redraw before
	// then keeps the newer typing.
	typed map[string]string

	// width is the window's width in logical pixels, or 0 before the
	// window reports one, which draws the wide layout.
	width int
	// wide is the layout the last view drew: screens side by side, or
	// one at a time.
	wide bool
	// relaid is set when a resize changes the layout, with focused the
	// key of the control that had the focus then.
	relaid  bool
	focused string
}

type screensWork struct {
	done   func()
	cancel func()
}

type screensAsk struct {
	prompt nativeframe.LeavePrompt
	answer func(string)
}

type screensPresent struct {
	view   nativeframe.PresentView
	answer func(string, []string)
	picked []string
}

// splitWidth is the narrowest window, in logical pixels, that shows a
// list beside the item picked from it: the Win32 window's list width
// (360) plus its narrowest detail (480). The Win32 window also takes its
// tab sidebar off the width; this window draws its tabs above the
// screens, so they take none of it.
const splitWidth = 360 + 480

type screensHostOptions struct {
	openWindow func(string)
	ownerHWND  func() uintptr
	keepAwake  *winhost.KeepAwakeGroup
	secondary  bool
}

// newScreensWithFileDialogs makes the window's state. run and after default to a
// goroutine and time.AfterFunc; tests pass their own.
func newScreensWithFileDialogs(app nativeframe.App, dir string, run nativeframe.Runner, after func(time.Duration, func()) func() bool, dialogs fileDialogs, decodePDF pdfDecoder) *screens {
	return newScreensWithHost(app, dir, run, after, dialogs, decodePDF, screensHostOptions{})
}

func newScreensWithHost(app nativeframe.App, dir string, run nativeframe.Runner, after func(time.Duration, func()) func() bool, dialogs fileDialogs, decodePDF pdfDecoder, opts screensHostOptions) *screens {
	if opts.secondary {
		app.NotificationAreaIcon = false
	}
	w := &screens{
		app: app, dir: dir, secondary: opts.secondary,
		openWindow: opts.openWindow, ownerHWND: opts.ownerHWND, keepAwake: opts.keepAwake,
		updates: make(chan struct{}, 1), after: after, fileDialogs: dialogs, typed: map[string]string{}, decodePDF: decodePDF,
	}
	if w.after == nil {
		w.after = func(delay time.Duration, run func()) func() bool { return time.AfterFunc(delay, run).Stop }
	}
	customRun := run != nil
	if run == nil {
		run = func(work func() func()) {
			go func() { w.post(work()) }()
		}
	}
	w.run = run
	w.customRun = customRun
	renderer := screensRenderer
	if dialogs.choose != nil || w.decodePDF != nil || runtime.GOOS == "windows" {
		renderer.Capabilities = maps.Clone(renderer.Capabilities)
	}
	if dialogs.choose != nil {
		renderer.Capabilities[nativeui.CapabilityFiles] = nativeui.SupportAvailable
		renderer.FolderPick = dialogs.transferFolder != nil
		w.fileDrops = platformFileDropsAvailable()
		renderer.FileDrop = w.fileDrops
		renderer.MultiFilePick = dialogs.chooseMultiple != nil
		renderer.Bookmarks = dialogs.bookmarks != nil
	}
	if runtime.GOOS == "windows" {
		renderer.Capabilities[nativeui.CapabilityNumberField] = nativeui.SupportAvailable
		renderer.Capabilities[nativeui.CapabilityRichText] = nativeui.SupportAvailable
		renderer.Capabilities[nativeui.CapabilitySecureTextField] = nativeui.SupportAvailable
		renderer.Capabilities[nativeui.CapabilitySlider] = nativeui.SupportAvailable
		renderer.Capabilities[nativeui.CapabilitySectionedList] = nativeui.SupportAvailable
		renderer.Capabilities[nativeui.CapabilityGrid] = nativeui.SupportAvailable
		renderer.Capabilities[nativeui.CapabilityTable] = nativeui.SupportAvailable
		renderer.Capabilities[nativeui.CapabilityProgress] = nativeui.SupportAvailable
		renderer.Capabilities[nativeui.CapabilityListReorder] = nativeui.SupportAvailable
		if opts.openWindow != nil {
			renderer.Capabilities[nativeui.CapabilitySecondaryWindows] = nativeui.SupportAvailable
		}
	}
	if w.decodePDF != nil {
		renderer.Capabilities[nativeui.CapabilityPDFPreview] = nativeui.SupportAvailable
	}
	w.controller = nativeframe.NewController(renderer, app, w, run)
	return w
}

// post runs done on the window thread at the next view.
func (w *screens) post(done func()) {
	w.postWork(screensWork{done: done})
}

// Only workers that need shutdown cleanup post cancellation callbacks, before
// decrementing fileWorkers. Closing can therefore collect them after waiting
// for workers. Returns true when work was queued.
func (w *screens) postWork(work screensWork) bool {
	w.mu.Lock()
	if w.closed || (w.stopping && work.cancel == nil) {
		w.mu.Unlock()
		return false
	}
	w.posted = append(w.posted, work)
	stopping := w.stopping
	w.mu.Unlock()
	if !stopping {
		w.signal()
	}
	return true
}

// runFileWork runs work off the window thread (or through a custom runner) and
// keeps fileWorkers active until the completion work item is queued. If posting
// is rejected after close, onDrop runs on the worker without invoking window
// thread callbacks.
func (w *screens) runFileWork(work func() screensWork, onDrop func()) {
	w.fileWorkers.Add(1)
	if w.customRun {
		w.run(func() func() {
			defer w.fileWorkers.Done()
			return work().done
		})
		return
	}
	go func() {
		defer w.fileWorkers.Done()
		item := work()
		if !w.postWork(item) && onDrop != nil {
			onDrop()
		}
	}()
}

func (w *screens) signal() {
	select {
	case w.updates <- struct{}{}:
	default:
	}
}

// drain runs the posted work, including work posted while it runs.
func (w *screens) drain() {
	for {
		w.mu.Lock()
		next := w.posted
		w.posted = nil
		w.mu.Unlock()
		if len(next) == 0 {
			return
		}
		for _, work := range next {
			work.done()
		}
	}
}

// Changed implements nativeframe.Surface.
func (w *screens) Changed() { w.signal() }

// DesktopServices exposes the capabilities installed by RunScreens.
func (w *screens) DesktopServices() nativeframe.DesktopServices { return w.services }

func (w *screens) isClosed() bool {
	w.mu.Lock()
	closed := w.stopping || w.closed
	w.mu.Unlock()
	return closed
}

func (w *screens) fileContext() context.Context {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fileCtx == nil {
		w.fileCtx, w.cancelFiles = context.WithCancel(context.Background())
		if w.stopping || w.closed {
			w.cancelFiles()
		}
	}
	return w.fileCtx
}

// OpenWindow implements nativeframe.WindowSurface.
func (w *screens) OpenWindow(route string) {
	if w.openWindow != nil && !w.isClosed() {
		w.openWindow(route)
	}
}

// Alert implements nativeframe.Surface.
func (w *screens) Alert(message string) {
	w.alerts = append(w.alerts, message)
	w.signal()
}

// Ask implements nativeframe.Surface. The answer comes from the dialog's
// buttons.
func (w *screens) Ask(prompt nativeframe.LeavePrompt, answer func(string)) {
	w.asking = &screensAsk{prompt: prompt, answer: answer}
	w.signal()
}

// After implements nativeframe.Surface.
func (w *screens) After(delay time.Duration, run func()) func() {
	w.mu.Lock()
	if w.stopping || w.closed {
		w.mu.Unlock()
		return func() {}
	}
	w.nextTimer++
	id := w.nextTimer
	if w.timers == nil {
		w.timers = map[uint64]func(){}
	}
	cancelled := false
	var stop func() bool
	cancel := func() {
		w.mu.Lock()
		if cancelled {
			w.mu.Unlock()
			return
		}
		cancelled = true
		delete(w.timers, id)
		s := stop
		w.mu.Unlock()
		if s != nil {
			s()
		}
	}
	w.timers[id] = cancel
	w.mu.Unlock()
	s := w.after(delay, func() {
		w.post(func() {
			w.mu.Lock()
			active := !cancelled && !w.stopping && !w.closed
			if active {
				delete(w.timers, id)
			}
			w.mu.Unlock()
			if active {
				run()
			}
		})
	})
	w.mu.Lock()
	stop = s
	alreadyCancelled := cancelled
	w.mu.Unlock()
	if alreadyCancelled && s != nil {
		s()
	}
	return cancel
}

// Present implements nativeframe.Surface.
func (w *screens) Present(view nativeframe.PresentView, answer func(string, []string)) {
	w.presenting = &screensPresent{view: view, answer: answer, picked: slices.Clone(view.Picked)}
	w.signal()
}

// view starts the app on the first call, runs posted work and describes
// the window.
func (w *screens) view() View {
	if !w.started && !w.secondary {
		w.started = true
		w.controller.Start(w.dir)
	}
	w.drain()
	return w.build()
}

// resized takes the window's new width and the focused control's key. It
// reports whether the layout changes, so the window builds the view again.
func (w *screens) resized(width int, focus string) bool {
	w.width = width
	if w.wideAt() == w.wide {
		return false
	}
	w.relaid, w.focused = true, focus
	return true
}

// viewportChanged takes the window's logical size and display scale and
// passes them to the controller, which reports them to the runtime once
// the size holds still.
func (w *screens) viewportChanged(width, height int, scale float64) {
	w.controller.SetViewport(nativeui.Viewport{Width: float64(width), Height: float64(height), Scale: scale, DeviceClass: nativeui.DeviceClassDesktop})
}

// visibilityChanged updates foreground visibility when the GPU window is
// minimized, hidden, or restored, and reports whether the view changed.
func (w *screens) visibilityChanged(visible bool) bool {
	wasSpeaking := w.controller.SpeakingText()
	w.controller.SetWindowVisible(visible)
	return wasSpeaking && !w.controller.SpeakingText()
}

func (w *screens) wideAt() bool { return w.width == 0 || w.width >= splitWidth }

func (w *screens) build() View {
	w.wide = w.wideAt()
	frame := w.controller.Frame(w.wide)
	if w.pdf != nil && !winhost.OwnsPDF(frame, w.pdf.pane, w.pdf.document) {
		w.clearPDF()
	}
	w.forgetTyped(frame)
	content := w.frameNode(frame)
	if sheet := frame.Sheet; sheet != nil {
		content = DialogLayer("sheet", w.sheetDialog(*sheet), content)
		content.dropFile = w.dropFile(sheet.Pane)
	}
	if p := w.presenting; p != nil {
		content = DialogLayer("present", w.presentDialog(p), content)
	}
	if w.controller.RecognizingText() {
		content = DialogLayer("ocr", Dialog{Title: "Recognizing text", Cancel: "Cancel", OnCancel: w.controller.CancelTextRecognition}, content)
	}
	if w.controller.SpeakingText() {
		content = DialogLayer("speech", Dialog{Title: "Speaking", Cancel: "Cancel", OnCancel: w.controller.CancelSpeech}, content)
	}
	if a := w.asking; a != nil {
		content = DialogLayer("ask", w.askDialog(a), content)
	}
	if len(w.alerts) > 0 {
		dismiss := func() {
			if len(w.alerts) > 0 {
				w.alerts = w.alerts[1:]
			}
		}
		content = DialogLayer("alert", Dialog{Title: w.app.Name, Content: VStack(4, textLines(w.alerts[0])...), Confirm: "OK", OnConfirm: dismiss, OnCancel: dismiss}, content)
	}
	title := frame.Title
	if title == "" {
		title = w.app.Name
	}
	focus := w.focusRequest(frame)
	if w.relaid {
		w.relaid = false
		if focus == "" {
			focus = w.refocus(frame, content)
		}
	}
	var tray screenNotificationArea
	if !w.secondary {
		tray = w.screenNotificationArea(frame)
	}
	return View{
		Title: title, Content: content, Focus: focus, Close: w.close, resize: w.resized, viewport: w.viewportChanged, visibility: w.visibilityChanged, fileDrops: w.fileDrops,
		appMenu: w.screenAppMenu(frame), notificationArea: tray,
		teardown: w.controller.FinalizeKeepAwake,
		shortcut: func(focus, dialog string, letter byte, shift bool) bool {
			return w.pressScreenShortcut(frame, focus, dialog, letter, shift)
		},
	}
}

// refocus is where the focus goes when a resize changes the layout and
// takes away the focused control. In one screen at a time that is the
// shown screen's Back, which returns to the list the focus was in. Side
// by side, it is the list the item was picked from, since the detail
// shows no Back. A control that is still shown, such as a field being
// typed in, keeps the focus.
func (w *screens) refocus(frame nativeframe.Frame, content Node) string {
	if w.focused == "" || hasKey(content, w.focused) || len(frame.Panes) == 0 {
		return ""
	}
	var keys []string
	if w.wide {
		p := frame.Panes[0]
		key := paneKey(p)
		keys = append(keys, key+"-rows")
		if p.Table != nil {
			keys = append(keys, screenTableKey(p))
		}
		if p.List != nil {
			if p.List.Grid != nil {
				keys = append(keys, gridFocusKey(p))
			}
			chosen := 0
			if len(p.List.Chosen) > 0 {
				chosen = p.List.Chosen[0]
			}
			keys = append(keys, fmt.Sprintf("%s-pick-%d", key, chosen), key+"-search")
		}
	} else {
		keys = append(keys, paneKey(frame.Panes[len(frame.Panes)-1])+"-back")
	}
	for _, key := range keys {
		if hasKey(content, key) {
			return key
		}
	}
	return ""
}

// hasKey reports whether node or a node inside it has key.
func hasKey(node Node, key string) bool {
	if node.key == key {
		return true
	}
	for _, child := range node.children {
		if hasKey(child, key) {
			return true
		}
	}
	return false
}

// close lets the window close once every open form may be left: the
// person keeps or discards unsaved changes first, or keeps editing and
// the window stays open. A second request while the question is open
// waits for its answer.
func (w *screens) close(proceed func()) {
	if w.asking != nil || w.checkingClose {
		return
	}
	w.checkingClose = true
	w.controller.CloseWithCancel(func() {
		w.checkingClose = false
		proceed()
	}, func() {
		w.checkingClose = false
	})
}

// focusRequest is, once, the key of a newly shown form's empty title, so
// typing a new note starts in its title as it does in the Win32 window.
// Opening a saved note leaves the focus where it was, such as on the list
// the note was picked from.
func (w *screens) focusRequest(frame nativeframe.Frame) string {
	var p nativeframe.PaneView
	shown := &w.shown
	switch {
	case frame.Sheet != nil:
		p = frame.Sheet.Pane
		shown = &w.shownSheet
	case len(frame.Panes) > 0:
		w.shownSheet = ""
		p = frame.Panes[len(frame.Panes)-1]
	default:
		w.shown = ""
		return ""
	}
	key := p.Key
	if p.List != nil && p.List.Grid != nil {
		key = gridPrefix(p)
	}
	if key == *shown {
		return ""
	}
	*shown = key
	if p.List != nil && p.List.Grid != nil {
		return gridFocusKey(p)
	}
	if p.Form == nil {
		return ""
	}
	for _, field := range p.Form.Fields {
		if field.Title && field.Value == "" && !field.Disabled && field.Kind != "multiline" {
			return formFieldKey(p, field)
		}
	}
	return ""
}

// forgetTyped drops typed search text once its list shows results for it,
// or once the list is no longer on screen.
func (w *screens) forgetTyped(frame nativeframe.Frame) {
	shown := map[string]string{}
	panes := slices.Clone(frame.Panes)
	if frame.Sheet != nil {
		panes = append(panes, frame.Sheet.Pane)
	}
	for _, pane := range panes {
		if pane.List != nil && pane.List.Search != nil {
			shown[pane.List.Search.Route] = pane.List.Search.Value
		}
	}
	for route, text := range w.typed {
		if value, ok := shown[route]; !ok || value == text {
			delete(w.typed, route)
		}
	}
}

func (w *screens) frameNode(frame nativeframe.Frame) Node {
	var body Node
	switch {
	case len(frame.Panes) >= 2:
		body = Split("panes", 36, w.paneNode(frame.Panes[0], true), w.paneNode(frame.Panes[1], false))
	case len(frame.Panes) == 1 && frame.Placeholder != "":
		placeholder := VStack(0, append(append([]Node{{}}, textLines(frame.Placeholder)...), Node{})...).Padding(24)
		body = Split("panes", 36, w.paneNode(frame.Panes[0], true), Panel(placeholder))
	case len(frame.Panes) == 1:
		body = w.paneNode(frame.Panes[0], false)
	}
	main := VStack(0, body, Status(frame.Status))
	if len(frame.Tabs) == 0 {
		return main
	}
	labels := make([]string, len(frame.Tabs))
	for i, tab := range frame.Tabs {
		labels[i] = tab.Label
	}
	return TabStrip("tabs", Tabs{Labels: labels, Selected: max(0, frame.ActiveTab), Change: w.controller.OpenTab}, main)
}

// paneNode draws one screen of the window: a toolbar with Back, the
// heading and the actions, then the screen's content. In the narrow list
// pane of a split the actions go on a row of their own under the heading.
func (w *screens) paneNode(p nativeframe.PaneView, narrow bool) Node {
	key := paneKey(p)
	bar := []Node{}
	if p.CanGoBack {
		bar = append(bar, PushButton(key+"-back", Button{Label: "Back", Icon: IconBack, Press: w.controller.Back}).Width(iconButtonWidth))
	}
	bar = append(bar, Heading(p.Heading))
	rows := []Node{}
	if actions := w.actionNodes(p); narrow && len(actions) > 0 {
		rows = append(rows, HStack(8, bar...).Height(44), HStack(8, append(actions, Node{})...).Height(34))
	} else {
		rows = append(rows, HStack(8, append(bar, actions...)...).Height(44))
	}
	body := w.bodyNodes(p, false, narrow)
	if scrolls(p) {
		// The toolbar stays put while a form or a list of check boxes
		// scrolls under it.
		scrollKey := key + "-scroll:" + bodyKey(p)
		if p.List != nil && p.List.Grid != nil {
			scrollKey = gridPrefix(p) + "scroll"
		}
		body = []Node{Scroll(scrollKey, VStack(8, body...))}
	}
	pane := VStack(8, append(rows, body...)...).Padding(12)
	if p.View != nil && p.Theme != nil && p.Theme.FullBleed {
		// A full-bleed view fills the pane edge to edge, with a toolbar
		// only when it has Back or actions to offer.
		if !p.CanGoBack && len(w.actionNodes(p)) == 0 {
			rows = nil
		}
		pane = VStack(0, append(rows, body...)...)
	}
	pane.dropFile = w.dropFile(p)
	return pane
}

// viewNode shows a screen's composable view. Its actions and button
// destinations go to the controller for the screen's level; components
// with a shared media renderer are mounted in the slots that name them.
func (w *screens) viewNode(p nativeframe.PaneView, sheet bool) Node {
	level := p.Level
	content := viewContent{root: p.View, theme: p.Theme, label: p.Heading,
		dispatch: func(action string, values map[string]string) { w.controller.ViewAction(level, action, values) },
		navigate: func(destination string) { w.controller.ViewNavigate(level, destination) },
	}
	groups := map[string]nativeframe.MediaView{}
	for _, group := range p.Media {
		groups[group.Key] = group
	}
	var slots []Node
	for _, id := range viewSlotIDs(p.View) {
		group, ok := groups["component/"+id]
		if _, mounted := content.slots[id]; !ok || mounted {
			continue
		}
		if nodes := w.mediaGroupNodes(p, group); len(nodes) > 0 {
			if content.slots == nil {
				content.slots = map[string]int{}
			}
			content.slots[id] = len(slots)
			slots = append(slots, viewSlotNode(nodes))
		}
	}
	node := viewHostNode(paneKey(p)+"-view:"+p.Key, content, slots...)
	if sheet {
		// A dialog sizes to its content; the view scrolls inside this.
		node = node.Height(360)
	}
	return node
}

func (w *screens) dropFile(pane nativeframe.PaneView) func(string) {
	if pane.FileDrop == nil {
		return nil
	}
	target := *pane.FileDrop
	return func(path string) {
		if w.presenting != nil || w.asking != nil || len(w.alerts) != 0 {
			return
		}
		w.controller.DropFile(target, func(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
			w.fileTransfer = id
			if path == "" || request.StreamPick == nil {
				answer(nativeui.FileResult{Status: nativeui.EffectFailed})
				return
			}
			w.streamSelectedFile(id, path, request, answer)
		})
	}
}

// scrolls reports whether a screen's content goes in a scroll area: a
// form, media without a list, or a list drawn as check boxes.
// A list with single selection is a table, which scrolls its own rows.
func scrolls(p nativeframe.PaneView) bool {
	return p.Form != nil || (p.List != nil && (p.List.Multiple || p.List.Grid != nil || p.List.Key != "")) || (p.List == nil && p.Table == nil && len(p.Media) > 0)
}

func bodyKey(p nativeframe.PaneView) string {
	if p.List != nil && p.List.Key != "" {
		return p.List.Key
	}
	return p.Key
}

// actionNodes are a pane's actions as buttons, with the actions that have
// no icon in a More menu. An action with an icon shows the icon, with its
// label as the button's accessible name and tooltip. The primary action
// comes last.
func (w *screens) actionNodes(p nativeframe.PaneView) []Node {
	key, level := paneKey(p), p.Level
	var nodes []Node
	act := func(id string) func() { return func() { w.controller.Action(level, id) } }
	for _, command := range p.Commands {
		button := Button{Label: command.Label, Press: act(command.ID)}
		width := buttonWidth(command.Label)
		if icon, ok := screenIcons[command.Icon]; ok {
			button.Icon, width = icon, iconButtonWidth
		}
		nodes = append(nodes, PushButton(key+"-do-"+command.ID, button).Width(width))
	}
	if len(p.More) > 0 {
		items := make([]MenuItem, len(p.More))
		for i, more := range p.More {
			items[i] = MenuItem{Label: more.Label, Action: act(more.ID)}
		}
		nodes = append(nodes, MenuButton(key+"-more", Menu{Label: "More", Icon: IconMore, Items: items}).Width(iconButtonWidth))
	}
	if p.Primary != nil {
		nodes = append(nodes, PushButton(key+"-do-"+p.Primary.ID, Button{Label: p.Primary.Label, Press: act(p.Primary.ID)}).Width(buttonWidth(p.Primary.Label)))
	}
	return nodes
}

// screenIcons are the window's icons for nativeui's semantic icons. They
// follow the symbols the other renderers use: SF Symbols on macOS, Segoe
// glyphs on Windows and freedesktop names in GTK.
var screenIcons = map[nativeui.Icon]Icon{
	nativeui.IconAdd:      IconAdd,
	nativeui.IconCompose:  IconCompose,
	nativeui.IconInfo:     IconInfo,
	nativeui.IconShare:    IconShare,
	nativeui.IconFile:     IconFile,
	nativeui.IconPhoto:    IconPhoto,
	nativeui.IconAudio:    IconAudio,
	nativeui.IconNotes:    IconNotes,
	nativeui.IconSettings: IconSettings,
	nativeui.IconRefresh:  IconRefresh,
	nativeui.IconDevice:   IconDevice,
	nativeui.IconBuild:    IconBuild,
}

// bodyNodes are a screen's content under its toolbar. In a sheet the
// flexible parts get a fixed height, since a dialog sizes to its content.
func (w *screens) bodyNodes(p nativeframe.PaneView, sheet, narrow bool) []Node {
	var nodes []Node
	nodes = append(nodes, textLines(p.Prompt)...)
	nodes = append(nodes, textLines(p.Notice)...)
	if progress := p.Progress; progress != nil {
		nodes = append(nodes, Node{kind: progressNode, key: paneKey(p) + "-progress:" + p.Key, value: *progress})
	}
	if p.Text != "" {
		text := Paragraph(p.Text)
		switch {
		case !sheet && p.List == nil && p.Form == nil:
			// Text alone fills the pane, and may run past it, as a
			// log does: a read-only area scrolls it and lets it be
			// selected and copied. The placeholder, never drawn under
			// text, names the area for assistive technology.
			text = TextArea(paneKey(p)+"-text", Field{Placeholder: p.Heading, Value: p.Text, ReadOnly: true})
		case sheet:
			text = text.Height(22 * paragraphLines(p.Text, 64))
		case p.List != nil || p.Form != nil:
			text = text.Height(min(140, 22*paragraphLines(p.Text, 90)))
		}
		nodes = append(nodes, text)
	}
	if p.RichText != nil {
		text := richTextArea(paneKey(p)+"-rich-text:"+p.Key, p.Heading, p.RichText)
		if sheet {
			text = text.Height(264)
		}
		nodes = append(nodes, text)
	}
	if p.View != nil {
		nodes = append(nodes, w.viewNode(p, sheet))
	}
	if p.List != nil {
		nodes = append(nodes, w.listNodes(p, sheet, narrow)...)
	}
	if p.Table != nil {
		nodes = append(nodes, w.tableNodes(p, sheet)...)
	}
	if p.Form != nil {
		nodes = append(nodes, w.formNodes(p, sheet)...)
	}
	if media := w.mediaNodes(p); len(media) != 0 {
		if !sheet && (p.Table != nil || p.List != nil && !p.List.Multiple && p.List.Grid == nil && p.List.Key == "") {
			// The table, the list's table and viewport, and the media cards
			// scroll independently.
			stack := VStack(8, media...)
			media = []Node{Scroll(paneKey(p)+"-media-scroll:"+p.Key, stack).Height(min(192, scrollHeight(stack)))}
		}
		nodes = append(nodes, media...)
	}
	// Without a table, a lone note field or a paragraph to fill the
	// height, an empty node takes the rest of it.
	fills := p.Table != nil || (p.List != nil && (p.List.Grid != nil || len(p.List.Rows) > 0 && !p.List.Multiple && p.List.Key == "")) ||
		(p.Form != nil && multilines(p.Form) == 1) || (p.Text != "" && p.List == nil && p.Form == nil) || p.RichText != nil || p.View != nil
	if !sheet && !fills {
		nodes = append(nodes, Node{})
	}
	return nodes
}

func (w *screens) listNodes(p nativeframe.PaneView, sheet, narrow bool) []Node {
	key, level, list := paneKey(p), p.Level, p.List
	var nodes []Node
	if search := list.Search; search != nil {
		route, value := search.Route, search.Value
		if typed, ok := w.typed[route]; ok {
			value = typed
		}
		nodes = append(nodes, TextInput(key+"-search", Field{Placeholder: search.Placeholder, Value: value, Change: func(text string) {
			w.typed[route] = text
			w.controller.Search(level, text)
		}}).Height(40))
	}
	// Filters sit side by side, or one a row in a narrow pane.
	switch filters := w.filterNodes(p); {
	case len(filters) == 0:
	case narrow:
		nodes = append(nodes, filters...)
	default:
		for i := range filters {
			if filters[i].width == 0 { // a select box; a check box fits its label
				filters[i] = filters[i].Width(180)
			}
		}
		nodes = append(nodes, HStack(8, append(filters, Node{})...).Height(34))
	}
	// A table names its list in its header; other lists show it as text.
	if len(list.Rows) == 0 || list.Multiple || list.Grid != nil || list.Key != "" {
		nodes = append(nodes, textLines(list.Header)...)
	}
	switch {
	case len(list.Rows) == 0:
		nodes = append(nodes, textLines(list.Empty)...)
	case list.Grid != nil:
		nodes = append(nodes, w.gridNodes(p))
	case list.Key != "":
		nodes = append(nodes, w.sectionNodes(p, sheet)...)
	case list.Multiple:
		// Check boxes: arrow keys in a table select a row, which here
		// would add it to the selection. Side by side, picking one row
		// opens it; one screen at a time, and in a sheet, picking keeps
		// the list, so each row that leads somewhere has an Open button.
		open := sheet || !w.wide
		for i, row := range list.Rows {
			label := row.Title
			if row.Detail != "" {
				label += " · " + row.Detail
			}
			index := i
			check := Checkbox(fmt.Sprintf("%s-pick-%d", key, i), Toggle{Label: label, Checked: slices.Contains(list.Chosen, i), Disabled: !row.Selectable,
				Change: func(on bool) { w.controller.Select(level, toggled(list.Chosen, index, on)) }})
			if open && row.Enabled {
				check = HStack(8, check, PushButton(fmt.Sprintf("%s-open-%d", key, i), Button{Label: "Open", Press: func() { w.controller.OpenRow(level, index) }}).Width(buttonWidth("Open"))).Height(34)
			}
			nodes = append(nodes, check)
		}
	default:
		// A list row: the title over its subtitle, the metadata at the
		// right, as the native renderers draw it.
		rows := list.Rows
		field := func(get func(nativeframe.RowView) string) func(int) string {
			return func(row int) string {
				if row < 0 || row >= len(rows) {
					return ""
				}
				return get(rows[row])
			}
		}
		table := VirtualTable(key+"-rows", Table{Key: p.Key, Columns: []Column{{Title: firstNonEmpty(list.Header, p.Heading)}},
			Count: len(rows), Selected: list.Selected,
			Cell:     func(row, _ int) string { return field(func(r nativeframe.RowView) string { return r.Title })(row) },
			Subtitle: field(func(r nativeframe.RowView) string { return r.Subtitle }),
			Trailing: field(func(r nativeframe.RowView) string { return r.Metadata }),
			Select:   func(row int) { w.controller.OpenRow(level, row) },
		})
		if list.Reorder {
			pick := table.value.(Table)
			pick.Select = func(row int) { w.controller.PickReorderRow(level, p.Key, rows[row].ID) }
			table.value = pick
			table.rowID = func(row int) string { return p.Route + "/" + rows[row].ID }
			table.activateRow = func(row int) { w.controller.OpenReorderRow(level, p.Key, rows[row].ID) }
		}
		if sheet {
			table = table.Height(240)
		}
		nodes = append(nodes, table)
		if list.Reorder {
			nodes = append(nodes, w.reorderButtons(p))
		}
	}
	nodes = append(nodes, textLines(list.Footer)...)
	if list.More != "" {
		nodes = append(nodes, PushButton(key+"-load-more", Button{Label: list.More, Disabled: list.Loading, Press: func() { w.controller.LoadMore(level) }}).Width(buttonWidth(list.More)))
	}
	return nodes
}

func (w *screens) reorderButtons(p nativeframe.PaneView) Node {
	key, list := paneKey(p), p.List
	var row nativeframe.RowView
	if list.Selected >= 0 {
		row = list.Rows[list.Selected]
	}
	open := PushButton(key+"-row-open:"+p.Key+":"+row.ID, Button{Label: "Open", Disabled: !row.Enabled,
		Press: func() { w.controller.OpenReorderRow(p.Level, p.Key, row.ID) }}).Width(buttonWidth("Open"))
	open.help = row.Title
	move := func(id, label string, target *nativeframe.RowMoveTarget) Node {
		button := Button{Label: label, Disabled: target == nil}
		if target != nil {
			id += ":" + p.Key + ":" + target.Key()
			button.Press = func() { w.controller.MoveRow(*target) }
		}
		node := PushButton(key+id, button).Width(buttonWidth(label))
		node.help = row.Title
		node.returnFocus = key + "-rows"
		return node
	}
	return HStack(8, open, move("-move-up", "Move up", list.MoveUp), move("-move-down", "Move down", list.MoveDown), Node{}).Height(34)
}

// filterNodes are a list's filters: a select box for a choice, a check
// box for a toggle.
func (w *screens) filterNodes(p nativeframe.PaneView) []Node {
	key, level := paneKey(p), p.Level
	var nodes []Node
	for _, filter := range p.List.Filters {
		filter := filter
		switch filter.Kind {
		case "toggle":
			nodes = append(nodes, Checkbox(key+"-filter-"+filter.Key, Toggle{Label: filter.Label, Checked: filter.Value == "true", Disabled: filter.Disabled,
				Change: func(on bool) { w.controller.Query(level, filter.Key, strconv.FormatBool(on)) }}).Width(buttonWidth(filter.Label)+24))
		default:
			nodes = append(nodes, w.choiceNode(key+"-filter-"+filter.Key, filter, func(value string) { w.controller.Query(level, filter.Key, value) }))
		}
	}
	return nodes
}

// choiceNode is a select box over a field's options. It lists a disabled
// option only while it is the field's value, so a form that opens on a
// retired choice shows it without offering it again. A disabled field's
// box takes no input.
func (w *screens) choiceNode(key string, field nativeframe.FieldView, change func(string)) Node {
	var options []nativeframe.OptionView
	for _, option := range field.Options {
		if !option.Disabled || option.Value == field.Value {
			options = append(options, option)
		}
	}
	labels := make([]string, len(options))
	selected := -1
	for i, option := range options {
		labels[i] = option.Label
		if option.Value == field.Value {
			selected = i
		}
	}
	choice := Choice{Options: labels, Selected: selected}
	if !field.Disabled {
		choice.Change = func(i int) {
			if i >= 0 && i < len(options) && !options[i].Disabled {
				change(options[i].Value)
			}
		}
	}
	return SelectBox(key, choice)
}

func (w *screens) formNodes(p nativeframe.PaneView, sheet bool) []Node {
	level, form := p.Level, p.Form
	submit := func() {
		if id := p.Default(); id != "" {
			w.controller.Action(level, id)
		}
	}
	var nodes []Node
	details := false
	for _, field := range form.Fields {
		field := field
		if field.Detail && !details && form.DetailsTitle != "" {
			details = true
			nodes = append(nodes, Heading(form.DetailsTitle).Height(32))
		}
		fieldKey := formFieldKey(p, field)
		edit := func(value string) { w.controller.Edit(level, field.Key, value) }
		label := field.Label
		if field.Required {
			label += " (required)"
		}
		switch field.Kind {
		case "multiline":
			area := TextArea(fieldKey, Field{Label: label, Value: field.Value, Placeholder: field.Placeholder, Error: field.Error, Disabled: field.Disabled, Change: edit, Submit: submit})
			if sheet || multilines(form) > 1 {
				area = area.Height(140)
			}
			nodes = append(nodes, area)
		case "toggle":
			nodes = append(nodes, Switch(fieldKey, Toggle{Label: label, Checked: field.Value == "true", Disabled: field.Disabled,
				Change: func(on bool) { edit(strconv.FormatBool(on)) }}))
			if field.Error != "" {
				nodes = append(nodes, Text(field.Error))
			}
		case "select", nativeui.FieldCombobox:
			nodes = append(nodes, Text(label), w.choiceNode(fieldKey, field, edit).Width(260))
			if field.Error != "" {
				nodes = append(nodes, Text(field.Error))
			}
		case "slider":
			value, _ := field.Slider.Parse(field.Value)
			slider := Slider(fieldKey, Range{Label: field.Label, Value: float64(value),
				Min: field.Slider.Min, Max: field.Slider.Max, Step: float64(field.Slider.Step), Disabled: field.Disabled,
				Change: func(value float64) { edit(strconv.Itoa(int(value))) }})
			slider.help = field.Error
			nodes = append(nodes, HStack(8, slider, Text(field.Value).Width(60)))
			if field.Error != "" {
				nodes = append(nodes, Text(field.Error))
			}
		default: // text, secure text, date, time and number
			placeholder := field.Placeholder
			if placeholder == "" && field.Kind == "date" {
				placeholder = "YYYY-MM-DD"
			}
			if placeholder == "" && field.Kind == "time" {
				placeholder = "HH:MM"
			}
			nodes = append(nodes, TextInput(fieldKey, Field{Label: label, Value: field.Value, Placeholder: placeholder,
				Error: field.Error, Disabled: field.Disabled, ReadOnly: field.ReadOnly, secure: field.Kind == nativeui.FieldSecureText, Change: edit, Submit: submit}))
		}
	}
	nodes = append(nodes, textLines(form.Status)...)
	return nodes
}

// sheetDialog shows the sheet's screen in a modal dialog: its content,
// then Back and the actions; the primary action confirms and Cancel or
// Close dismisses.
func (w *screens) sheetDialog(sheet nativeframe.SheetView) Dialog {
	p := sheet.Pane
	key, level := paneKey(p), p.Level
	// The sheet's content scrolls when it is taller than the window has
	// room for; its buttons stay below it.
	scrollKey := "sheet-scroll:" + bodyKey(p)
	if p.List != nil && p.List.Grid != nil {
		scrollKey = gridPrefix(p) + "scroll"
	}
	content := []Node{Scroll(scrollKey, VStack(8, w.bodyNodes(p, true, false)...))}
	var row []Node
	if p.CanGoBack {
		row = append(row, PushButton(key+"-back", Button{Label: "Back", Icon: IconBack, Press: w.controller.Back}).Width(iconButtonWidth))
	}
	row = append(row, Node{})
	primary := p.Primary
	p.Primary = nil
	row = append(row, w.actionNodes(p)...)
	if len(row) > 1 {
		content = append(content, HStack(8, row...).Height(34))
	}
	dialog := Dialog{Title: p.Heading, Content: VStack(8, content...), Cancel: sheet.Dismiss, OnCancel: w.controller.CloseSheet, Width: 560}
	if primary != nil {
		id := primary.ID
		dialog.Confirm, dialog.OnConfirm = primary.Label, func() { w.controller.Action(level, id) }
	}
	return dialog
}

// presentDialog shows a presentation: its message, the runtime's reason
// for refusing an earlier answer, the options as check boxes and the
// choices as buttons.
func (w *screens) presentDialog(p *screensPresent) Dialog {
	view := p.view
	var options []Node
	options = append(options, textLines(view.Message)...)
	options = append(options, textLines(view.Warning)...)
	for i, option := range view.Options {
		id := option.ID
		options = append(options, Checkbox(fmt.Sprintf("present-option-%d", i), Toggle{Label: option.Label, Checked: slices.Contains(p.picked, id), Disabled: option.Disabled,
			Change: func(on bool) {
				switch {
				case !view.Multiple:
					p.picked = []string{id}
				case on && !slices.Contains(p.picked, id):
					p.picked = append(p.picked, id)
				case !on:
					p.picked = slices.DeleteFunc(p.picked, func(s string) bool { return s == id })
				}
			}}))
	}
	answer := func(choice string) {
		if w.presenting == p {
			w.presenting = nil
			p.answer(choice, slices.Clone(p.picked))
		}
	}
	buttons := []Node{{}}
	for i, choice := range view.Buttons {
		id := choice.ID
		buttons = append(buttons, PushButton(fmt.Sprintf("present-choice-%d", i), Button{Label: choice.Label, Disabled: choice.Disabled, Press: func() { answer(id) }}).Width(buttonWidth(choice.Label)))
	}
	// A long list of options scrolls above the buttons.
	content := []Node{Scroll("present-scroll", VStack(8, options...)), HStack(8, buttons...).Height(34)}
	focus := ""
	if view.Default >= 0 {
		focus = fmt.Sprintf("present-choice-%d", view.Default)
	}
	return Dialog{Title: view.Title, Content: VStack(8, content...), Width: 460, Focus: focus, OnCancel: func() {
		if view.Cancellable {
			answer(view.Cancel)
		}
	}}
}

// askDialog asks whether to keep or discard a form's unsaved changes.
// Escape keeps editing.
func (w *screens) askDialog(a *screensAsk) Dialog {
	answer := func(choice string) func() {
		return func() {
			if w.asking == a {
				w.asking = nil
				a.answer(choice)
			}
		}
	}
	buttons := []Node{{}, PushButton("ask-discard", Button{Label: a.prompt.Discard, Press: answer("discard")}).Width(buttonWidth(a.prompt.Discard)),
		PushButton("ask-stay", Button{Label: a.prompt.KeepEditing, Press: answer("")}).Width(buttonWidth(a.prompt.KeepEditing))}
	if a.prompt.KeepDraft != "" {
		buttons = append(buttons, PushButton("ask-keep", Button{Label: a.prompt.KeepDraft, Press: answer("keep")}).Width(buttonWidth(a.prompt.KeepDraft)))
	}
	// Focus starts on a safe choice, never on Discard.
	focus := "ask-stay"
	if a.prompt.KeepDraft != "" {
		focus = "ask-keep"
	}
	return Dialog{Title: a.prompt.Title, Content: VStack(8, append(textLines(a.prompt.Message), HStack(8, buttons...).Height(34))...), Width: 460, OnCancel: answer(""), Focus: focus}
}

// multilines counts a form's multiline fields. A lone one takes the
// height the other fields leave.
func multilines(form *nativeframe.FormView) int {
	n := 0
	for _, field := range form.Fields {
		if field.Kind == "multiline" {
			n++
		}
	}
	return n
}

// paragraphLines estimates how many lines text wraps to at perLine
// characters a line, for a Paragraph whose height must be given.
func paragraphLines(text string, perLine int) int {
	lines := 0
	for _, line := range strings.Split(text, "\n") {
		lines += max(1, (len([]rune(line))+perLine-1)/perLine)
	}
	return lines
}

// textLines is one text node a line, since a text node draws one line.
func textLines(text string) []Node {
	if text == "" {
		return nil
	}
	var nodes []Node
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		nodes = append(nodes, Text(line).Height(24))
	}
	return nodes
}

func paneKey(p nativeframe.PaneView) string { return "pane" + strconv.Itoa(p.Level) }

func formFieldKey(p nativeframe.PaneView, field nativeframe.FieldView) string {
	if field.Kind == nativeui.FieldSecureText {
		// Input method commits and accessibility actions can arrive late.
		// A new form at the same level must get a different target.
		return paneKey(p) + "-secure-field-" + p.Key + ":" + field.Key
	}
	return paneKey(p) + "-field-" + field.Key
}

// buttonWidth fits a button to its label: about 8 logical pixels a
// character at the body size, with room for the padding.
func buttonWidth(label string) int {
	return max(72, 32+8*len([]rune(label)))
}

// toggled is chosen with index added or removed, sorted.
func toggled(chosen []int, index int, on bool) []int {
	next := slices.DeleteFunc(slices.Clone(chosen), func(i int) bool { return i == index })
	if on {
		next = append(next, index)
	}
	slices.Sort(next)
	return next
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
