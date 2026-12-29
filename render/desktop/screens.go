package desktop

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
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
