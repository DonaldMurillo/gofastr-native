// Package desktop draws Go views in a GPU-backed desktop window.
package desktop

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr/framework"
)

// View describes a window. Content is the GPU renderer's composable view.
// The workspace fields also support the Windows system-control renderer.
type View struct {
	Title   string
	Content Node
	Buttons []Button
	Filter  Choice
	Table   Table
	Detail  Detail
	Status  string
	// Focus names a control to move the keyboard focus to, such as the
	// first field of a form that just opened. The focus moves when Focus
	// changes from the previous view's; while it stays the same, the focus
	// moves only as the person moves it. A control behind an open dialog
	// is not focused. The native-control renderer ignores it.
	Focus string
	// Close, when set, runs when the person asks to close the window,
	// instead of closing it: call close to let the window close, or leave
	// it open by not calling it. It runs on the window's thread. The
	// native-control renderer ignores it.
	Close func(close func())
	// Animate redraws every display refresh while true, for content that
	// moves without new data, such as a playhead. Paint callbacks then run
	// each frame; the view function still runs only after input or an
	// update. While false, the window draws only when something changes.
	// The native-control renderer (Host.NativeControls) ignores it.
	Animate bool
	// FullBleed extends the GPU window canvas into the title bar behind
	// macOS window controls (traffic lights) with a transparent hidden
	// title bar. Ignored on platforms without integrated title-bar chrome.
	FullBleed bool
	// resize, when set, hears the GPU window's width in logical pixels
	// and the key of the focused control whenever the width changes. It
	// reports whether the view is drawn differently at the new width, and
	// the window then builds the view again.
	resize func(width int, focus string) bool
	// viewport, when set, hears the GPU window's logical size, display
	// scale and overlaid title-bar insets whenever any changes.
	viewport func(width, height int, scale float64, titlebar nativeui.TitlebarInsets)
	// visibility, when set, hears whether the GPU window is visible and not
	// minimized whenever that state changes. It reports whether the view
	// should be rebuilt.
	visibility func(visible bool) bool
	// shortcut is set by RunScreens and used by the Windows GPU host.
	shortcut  func(focus, dialog string, letter byte, shift bool) bool
	fileDrops bool
	// appMenu is the top screen's Windows menu bar.
	appMenu screenAppMenu
	// notificationArea describes the opt-in Windows notification-area menu.
	notificationArea screenNotificationArea
	// teardown runs on window exit while the main UI thread is still live.
	teardown func() error
}

// Button is a push button. With an Icon the GPU window knows, it shows
// the icon in place of Label, which stays its accessible name and shows
// as a tooltip.
type Button struct {
	Label    string
	Icon     Icon
	Disabled bool
	Press    func()
}

type Choice struct {
	Options  []string
	Selected int
	Change   func(int)
}

type Column struct {
	Title string
	Width int // initial width at 96 DPI
}

// Table is a virtual list. The renderer asks for individual cells as needed.
// Within one key, existing rows must retain their indices when rows are added.
// Changing Table.Key replaces the rows and resets scroll. The key passed to
// VirtualTable identifies the control independently of the current rows.
type Table struct {
	Key      string
	Columns  []Column
	Count    int
	Follow   bool
	Selected int // -1 when no row is selected
	Cell     func(row, column int) string
	Select   func(row int)
	Copy     string // optional clipboard text for the selected row
	// Subtitle and Trailing, when either is set, draw each row as a list
	// row two lines high: the first column's text over the row's
	// subtitle in a smaller, muted face, with the trailing text, such as
	// a state, at the right. The GPU renderer draws them; the Windows
	// system-control renderer shows the columns only.
	Subtitle func(row int) string
	Trailing func(row int) string
}

type Detail struct {
	Title string
	Text  string
	Copy  string
}

// Run opens a window until it closes or ctx is canceled. The renderer calls
// view and its actions on the window thread. updates coalesces data-change
// notifications from workers and may be nil for static views.
//
// The GPU renderer runs on Windows and macOS. On macOS, Run (or the App.Run
// that calls Host.Run) must be called from the main goroutine, and one
// window can be open per process.
func Run(ctx context.Context, view func() View, updates <-chan struct{}) error {
	return run(ctx, view, updates)
}

// Host runs a window after GoFastr boots the app's services.
type Host struct {
	View    func() View
	Updates <-chan struct{}
	// NativeControls selects the optional Windows system-control renderer.
	NativeControls bool
}

func (h Host) Run(ctx context.Context, _ *framework.Session) error {
	if h.NativeControls {
		return runNative(ctx, h.View, h.Updates)
	}
	return Run(ctx, h.View, h.Updates)
}

// Stop has no resources to release. GoFastr cancels the window's context
// before calling Stop.
func (Host) Stop(context.Context) error { return nil }
