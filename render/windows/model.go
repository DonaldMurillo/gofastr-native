// Package windows is the native Windows renderer for nativeui screens. It
// draws each screen with Win32 common controls and calls the app package's
// Start, Stop, Root, Render and Dispatch functions in the same process.
//
// The screen-to-control mapping in this file has no Win32 calls, so it is
// tested on every operating system. The window itself is in
// window_windows.go.
package windows

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// App holds the functions a nativeui app package exports
// (cmd/gofastr-native/scaffolds/app/bind.go.tmpl). Command is not used yet:
// forms and drafts, which need it, are the next step.
type App struct {
	// Name is the window title shown before the first screen arrives.
	Name string
	// ID names the per-user data directory, %LOCALAPPDATA%\<ID>.
	ID string

	Start    func(dataDir string) error
	Stop     func() error
	Root     func() string
	Render   func(route, values string) (string, error)
	Dispatch func(route, action, values string) (string, error)
}

func (app App) validate() error {
	if app.Start == nil || app.Stop == nil || app.Root == nil || app.Render == nil || app.Dispatch == nil {
		return errors.New("windows: App needs Start, Stop, Root, Render and Dispatch")
	}
	return nil
}

// available lists the capabilities this renderer provides. A screen that
// requires anything else shows why it cannot be drawn.
var available = map[nativeui.Capability]bool{
	nativeui.CapabilityNavigation:   true,
	nativeui.CapabilityAnnouncement: true,
}

// Frame is everything the window draws at one moment.
type Frame struct {
	Title     string // window caption
	Tabs      []TabView
	ActiveTab int // index into Tabs, or -1
	// Panes holds one pane, or two in master-detail: the list on the left
	// and the selected row's screen on the right.
	Panes []PaneView
	// Placeholder is the right-hand message when a list is shown in
	// master-detail with no row open.
	Placeholder string
	Status      string
	Busy        bool
}

// TabView is one entry in the navigation pane.
type TabView struct {
	ID    string
	Label string
	Glyph rune // 0 when the tab has no icon
}

// PaneView is one screen mapped to controls.
type PaneView struct {
	// Level is the screen's position on the navigation stack.
	Level int
	// Key changes whenever a different screen instance is shown, so the
	// window resets the list's scroll position.
	Key        string
	Heading    string
	Prompt     string
	LargeTitle bool
	CanGoBack  bool
	// Commands are icon buttons, in screen order.
	Commands []ActionView
	// Primary is the primary action when it has no icon: an accent text
	// button. A primary action with an icon is the Commands entry whose
	// Primary is set.
	Primary *ActionView
	// More holds the actions without an icon, shown in the More menu.
	More []ActionView
	List *ListView
	Text string
	// Notice says what part of the screen this window does not draw yet.
	Notice string
}

// Default is the action Enter runs in this pane, or "".
func (p PaneView) Default() string {
	if p.Primary != nil {
		return p.Primary.ID
	}
	for _, command := range p.Commands {
		if command.Primary {
			return command.ID
		}
	}
	return ""
}

// ActionView is one screen action.
type ActionView struct {
	ID      string
	Label   string
	Glyph   rune
	Primary bool
}

// ListView is one screen list.
type ListView struct {
	Header string
	Footer string
	Empty  string
	Rows   []RowView
	// Selected is the row whose screen is open beside the list, or -1.
	Selected int
}

// RowView is one list row: a title line and a secondary detail line.
type RowView struct {
	Title   string
	Detail  string
	Enabled bool
}

// Glyphs map nativeui icons to code points shared by Segoe Fluent Icons
// and Segoe MDL2 Assets.
var Glyphs = map[nativeui.Icon]rune{
	nativeui.IconCompose:  0xE70F, // Edit
	nativeui.IconInfo:     0xE946, // Info
	nativeui.IconShare:    0xE72D, // Share
	nativeui.IconFile:     0xE8A5, // Document
	nativeui.IconPhoto:    0xE91B, // Photo
	nativeui.IconAudio:    0xE8D6, // Audio
	nativeui.IconNotes:    0xE70B, // QuickNote
	nativeui.IconSettings: 0xE713, // Setting
	nativeui.IconRefresh:  0xE72C, // Refresh
	nativeui.IconDevice:   0xE8EA, // CellPhone
	nativeui.IconBuild:    0xE7B8, // Package
}

// Glyphs the window draws for its own buttons.
const (
	GlyphBack rune = 0xE72B
	GlyphMore rune = 0xE712
)

// Surface is what the controller needs from a window. The Win32 window
// implements it; tests use a recorder.
type Surface interface {
	// Changed asks the window to draw the controller's current Frame.
	Changed()
	Alert(message string)
}

// Runner moves backend work off the window's thread. work runs elsewhere;
// the function it returns runs back on the window's thread.
type Runner func(work func() func())

// entry is one screen on the navigation stack.
type entry struct {
	screen nativeui.Screen
	serial int
	// row is the parent list row that opened this screen, or -1.
	row int
}

// Controller keeps the navigation stack and turns screens into frames.
// Call its methods only on the window's thread.
type Controller struct {
	app     App
	surface Surface
	run     Runner
	stack   []entry
	serial  int
	busy    bool
	status  string
	started bool
	failed  string
	// pending is a row selected while a call was in flight: level, index.
	pending *[2]int
	// startDone closes when the app's Start returns; appStarted is set
	// first if it succeeded. Both are read by Shutdown.
	startDone  chan struct{}
	appStarted atomic.Bool
	// calls counts backend calls scheduled and not yet returned, so
	// Shutdown never stops the app under an accepted action.
	calls sync.WaitGroup
}

// NewController returns a controller that draws into surface.
func NewController(app App, surface Surface, run Runner) *Controller {
	c := &Controller{app: app, surface: surface}
	c.run = func(work func() func()) {
		c.calls.Add(1)
		run(func() func() {
			defer c.calls.Done()
			return work()
		})
	}
	return c
}

// Start runs the app's Start in dataDir, then opens the root route.
func (c *Controller) Start(dataDir string) {
	c.begin("Starting…")
	c.startDone = make(chan struct{})
	c.run(func() func() {
		err := c.app.Start(dataDir)
		if err == nil {
			c.appStarted.Store(true)
		}
		close(c.startDone)
		if err != nil {
			return func() {
				c.busy, c.status = false, ""
				c.failed = "The app could not start: " + err.Error()
				c.surface.Changed()
				c.surface.Alert(c.failed)
			}
		}
		screen, err := render(c.app, c.app.Root(), nil)
		return func() {
			c.started = true
			c.busy, c.status = false, ""
			if err != nil {
				c.failed = "The first screen could not be shown: " + err.Error()
				c.surface.Changed()
				c.surface.Alert(c.failed)
				return
			}
			c.push(screen, -1)
		}
	})
}

// Started reports whether the first screen is showing.
func (c *Controller) Started() bool { return c.started }

// Shutdown waits for a Start in progress and for every backend call
// already scheduled, then runs the app's Stop if Start succeeded. Call it
// once, when the window closes.
func (c *Controller) Shutdown() error {
	if c.startDone == nil {
		return nil
	}
	c.calls.Wait()
	if !c.appStarted.Load() {
		return nil
	}
	return c.app.Stop()
}

// Busy reports whether a backend call is in flight.
func (c *Controller) Busy() bool { return c.busy }

// Depth is the number of screens on the navigation stack.
func (c *Controller) Depth() int { return len(c.stack) }

// Frame returns what to draw. wide reports whether the window has room
// for a list and a detail pane side by side.
func (c *Controller) Frame(wide bool) Frame {
	frame := Frame{Title: c.app.Name, ActiveTab: -1, Busy: c.busy}
	if len(c.stack) == 0 {
		frame.Panes = []PaneView{{Key: "empty", Heading: c.app.Name, Text: c.failed}}
		frame.Status = c.status
		return frame
	}
	n := len(c.stack)
	top := c.stack[n-1]
	if top.screen.Title != "" {
		frame.Title = top.screen.Title
	}
	for i, tab := range top.screen.Tabs {
		frame.Tabs = append(frame.Tabs, TabView{ID: tab.ID, Label: tab.Label, Glyph: Glyphs[tab.Icon]})
		if tab.ID == top.screen.ActiveTab {
			frame.ActiveTab = i
		}
	}
	switch {
	case wide && navigable(top.screen):
		frame.Panes = []PaneView{c.pane(n-1, -1)}
		frame.Placeholder = "Select an item to see it here."
	case wide && n >= 2 && navigable(c.stack[n-2].screen):
		frame.Panes = []PaneView{c.pane(n-2, top.row), c.pane(n-1, -1)}
		frame.Panes[1].CanGoBack = false
	default:
		frame.Panes = []PaneView{c.pane(n-1, -1)}
	}
	frame.Status = joinStatus(c.status, frame.Panes[len(frame.Panes)-1].Notice)
	return frame
}

func (c *Controller) pane(level, selected int) PaneView {
	e := c.stack[level]
	pane := MapScreen(e.screen)
	pane.Level = level
	pane.Key = fmt.Sprint(e.serial)
	pane.CanGoBack = level > 0
	if pane.List != nil {
		pane.List.Selected = selected
	}
	return pane
}

// navigable reports whether a screen's list opens screens of its own, so
// it can sit beside them in master-detail.
func navigable(screen nativeui.Screen) bool {
	if screen.List == nil || screen.Form != nil || blocked(screen) != "" {
		return false
	}
	for _, row := range screen.List.Rows {
		if row.Destination != "" {
			return true
		}
	}
	return false
}

// OpenRow opens row index of the list on the screen at level. Screens
// above level are closed first, so in master-detail the new screen
// replaces the open one.
func (c *Controller) OpenRow(level, index int) {
	if level < 0 || level >= len(c.stack) {
		return
	}
	if c.busy {
		c.pending = &[2]int{level, index}
		return
	}
	screen := c.stack[level].screen
	if screen.List == nil || index < 0 || index >= len(screen.List.Rows) || blocked(screen) != "" {
		return
	}
	row := screen.List.Rows[index]
	if row.Disabled || row.Destination == "" {
		return
	}
	if len(c.stack) == level+2 && c.stack[level+1].row == index {
		return // already open
	}
	serial := c.stack[level].serial
	c.begin("Opening…")
	c.run(func() func() {
		next, err := render(c.app, row.Destination, nil)
		return func() {
			c.busy, c.status = false, ""
			if err != nil {
				c.fail(err)
				return
			}
			// The stack may have changed; open only if level is still there.
			if level < len(c.stack) && c.stack[level].serial == serial {
				c.stack = c.stack[:level+1]
				c.push(next, index)
			} else {
				c.surface.Changed()
			}
			c.runPending()
		}
	})
}

func (c *Controller) runPending() {
	if pending := c.pending; pending != nil && !c.busy {
		c.pending = nil
		c.OpenRow(pending[0], pending[1])
	}
}

// OpenTab replaces the navigation stack with tab index's route.
func (c *Controller) OpenTab(index int) {
	if c.busy || len(c.stack) == 0 {
		return
	}
	tabs := c.stack[len(c.stack)-1].screen.Tabs
	if index < 0 || index >= len(tabs) {
		return
	}
	tab := tabs[index]
	if c.stack[0].screen.Route == tab.Route && len(c.stack) == 1 {
		return
	}
	c.begin("Opening…")
	c.run(func() func() {
		next, err := render(c.app, tab.Route, nil)
		return func() {
			c.busy, c.status = false, ""
			if err != nil {
				c.fail(err)
				return
			}
			c.stack = c.stack[:0]
			c.push(next, -1)
		}
	})
}

// Back closes the top screen and refreshes the one below it.
func (c *Controller) Back() {
	if c.busy || len(c.stack) < 2 {
		return
	}
	c.stack = c.stack[:len(c.stack)-1]
	c.status = ""
	c.refresh()
}

// Action runs action id on the screen at level and follows its result.
func (c *Controller) Action(level int, id string) {
	if c.busy || level < 0 || level >= len(c.stack) {
		return
	}
	screen := c.stack[level].screen
	if blocked(screen) != "" || !slices.ContainsFunc(screen.Actions, func(a nativeui.Action) bool { return a.ID == id }) {
		return
	}
	values := submitted(screen)
	serial := c.stack[level].serial
	c.begin("Working…")
	c.run(func() func() {
		response, err := dispatch(c.app, screen.Route, id, values)
		return func() {
			c.busy, c.status = false, ""
			if err != nil {
				c.fail(err)
				return
			}
			if level >= len(c.stack) || c.stack[level].serial != serial {
				c.refresh()
				return
			}
			c.follow(level, response)
		}
	})
}

// follow applies an action's result from the screen at level: navigation,
// then its message.
func (c *Controller) follow(level int, response nativeui.Response) {
	message := response.Announcement
	if missing := unsupportedEffect(response.Result); missing != "" {
		message = joinStatus(message, missing)
	}
	c.stack = c.stack[:level+1]
	navigation := response.Navigation
	switch {
	case navigation != nil && (navigation.Kind == "push" || navigation.Kind == "sheet") && response.Screen != nil:
		c.status = message
		c.push(*response.Screen, -1)
		return
	case navigation != nil && (navigation.Kind == "pop" || navigation.Kind == "dismiss"):
		c.pop(navigation.Route)
	}
	c.status = message
	c.refresh()
}

// pop removes the top screen, or every screen above route when route is
// on the stack.
func (c *Controller) pop(route string) {
	if route != "" {
		for i := len(c.stack) - 1; i >= 0; i-- {
			if c.stack[i].screen.Route == route {
				c.stack = c.stack[:i+1]
				return
			}
		}
	}
	if len(c.stack) > 1 {
		c.stack = c.stack[:len(c.stack)-1]
	}
}

// refresh renders the top two screens again with the values they were
// shown with, since an action or a closed screen may have changed their
// data. Both can be on screen in master-detail.
func (c *Controller) refresh() {
	if len(c.stack) == 0 {
		c.surface.Changed()
		return
	}
	from := max(0, len(c.stack)-2)
	stale := slices.Clone(c.stack[from:])
	status := c.status
	c.begin(status)
	c.run(func() func() {
		screens := make([]nativeui.Screen, len(stale))
		var failure error
		for i, e := range stale {
			screens[i], failure = render(c.app, e.screen.Route, e.screen.Values)
			if failure != nil {
				break
			}
		}
		return func() {
			c.busy, c.status = false, status
			if failure != nil {
				c.fail(failure)
				return
			}
			for i, e := range stale {
				if at := from + i; at < len(c.stack) && c.stack[at].serial == e.serial {
					c.stack[at].screen = screens[i]
				}
			}
			c.surface.Changed()
			c.runPending()
		}
	})
}

func (c *Controller) push(screen nativeui.Screen, row int) {
	c.serial++
	c.stack = append(c.stack, entry{screen: screen, serial: c.serial, row: row})
	c.surface.Changed()
}

func (c *Controller) begin(status string) {
	c.busy, c.status = true, status
	c.surface.Changed()
}

func (c *Controller) fail(err error) {
	c.surface.Changed()
	c.surface.Alert(err.Error())
	c.runPending()
}

// MapScreen maps one screen to a pane.
func MapScreen(screen nativeui.Screen) PaneView {
	pane := PaneView{Heading: screen.Title, Prompt: screen.Prompt, LargeTitle: screen.LargeTitle}
	if reason := blocked(screen); reason != "" {
		pane.Text = reason
		return pane
	}
	for _, action := range screen.Actions {
		view := ActionView{ID: action.ID, Label: action.Label, Glyph: Glyphs[action.Icon], Primary: action.Primary}
		switch {
		case view.Glyph != 0:
			pane.Commands = append(pane.Commands, view)
		case action.Primary && pane.Primary == nil:
			pane.Primary = &view
		default:
			view.Primary = false
			pane.More = append(pane.More, view)
		}
	}
	if list := screen.List; list != nil {
		mapped := &ListView{Header: list.Header, Footer: list.Footer, Empty: list.Empty, Selected: -1}
		if mapped.Empty == "" {
			mapped.Empty = "Nothing here yet."
		}
		for _, row := range list.Rows {
			mapped.Rows = append(mapped.Rows, RowView{Title: row.Title, Detail: joinParts(row.Subtitle, row.Metadata), Enabled: !row.Disabled && row.Destination != ""})
		}
		pane.List = mapped
	}
	pane.Text = screen.Text
	if screen.Form != nil {
		pane.Text = joinBlocks(pane.Text, formText(*screen.Form))
		pane.Notice = "Editing is not available in this window yet."
	}
	if len(screen.Components) > 0 || len(screen.Images) > 0 || len(screen.Attachments) > 0 || screen.FilePreview != nil {
		pane.Notice = joinStatus(pane.Notice, "Some content on this screen is not shown in this window yet.")
	}
	return pane
}

// blocked explains why a screen cannot be drawn, or returns "".
func blocked(screen nativeui.Screen) string {
	for _, requirement := range screen.Requires {
		if !available[requirement.Capability] {
			return fmt.Sprintf("This screen needs %s, which the Windows renderer does not provide yet.", requirement.Capability)
		}
	}
	return ""
}

// formText shows a form's fields as read-only text until the window draws
// form controls.
func formText(form nativeui.Form) string {
	var parts []string
	for _, field := range form.Fields {
		value := field.Value
		switch field.Kind {
		case "toggle":
			value = "Off"
			if field.Value == "true" {
				value = "On"
			}
		case "select":
			for _, option := range field.Options {
				if option.Value == field.Value {
					value = option.Label
				}
			}
		}
		if value == "" {
			value = "None"
		}
		if field.Kind == "multiline" {
			parts = append(parts, field.Label+"\n"+value)
		} else {
			parts = append(parts, field.Label+": "+value)
		}
	}
	return strings.Join(parts, "\n\n")
}

// unsupportedEffect names an action result this renderer cannot carry out.
func unsupportedEffect(result nativeui.Result) string {
	switch {
	case result.Presentation != nil:
		return "This action needs a dialog that this window cannot show yet."
	case result.Files != nil:
		return "This action needs a file picker that this window cannot show yet."
	case result.Service != nil:
		return "This action needs a device service that this window does not provide yet."
	case result.Share != "":
		return "Sharing is not available in this window yet."
	}
	return ""
}

// submitted is the values an action receives: the screen's values plus
// each form field's current value.
func submitted(screen nativeui.Screen) map[string]string {
	values := maps.Clone(screen.Values)
	if values == nil {
		values = map[string]string{}
	}
	if screen.Form != nil {
		for _, field := range screen.Form.Fields {
			if _, ok := values[field.Key]; !ok {
				values[field.Key] = field.Value
			}
		}
	}
	return values
}

func render(app App, route string, values map[string]string) (nativeui.Screen, error) {
	encoded, err := encodeValues(values)
	if err != nil {
		return nativeui.Screen{}, err
	}
	reply, err := app.Render(route, encoded)
	if err != nil {
		return nativeui.Screen{}, err
	}
	response, err := decode(reply)
	if err != nil {
		return nativeui.Screen{}, err
	}
	if response.Screen == nil {
		return nativeui.Screen{}, errors.New("the app returned no screen")
	}
	return *response.Screen, nil
}

func dispatch(app App, route, action string, values map[string]string) (nativeui.Response, error) {
	encoded, err := encodeValues(values)
	if err != nil {
		return nativeui.Response{}, err
	}
	reply, err := app.Dispatch(route, action, encoded)
	if err != nil {
		return nativeui.Response{}, err
	}
	return decode(reply)
}

func encodeValues(values map[string]string) (string, error) {
	if values == nil {
		values = map[string]string{}
	}
	encoded, err := json.Marshal(values)
	return string(encoded), err
}

func decode(reply string) (nativeui.Response, error) {
	var response nativeui.Response
	if err := json.Unmarshal([]byte(reply), &response); err != nil {
		return nativeui.Response{}, fmt.Errorf("the app's reply is not valid: %w", err)
	}
	if response.Version != 1 {
		return nativeui.Response{}, fmt.Errorf("the app replied with protocol version %d; this window reads version 1", response.Version)
	}
	return response, nil
}

func joinParts(parts ...string) string  { return joinNonEmpty(" · ", parts...) }
func joinStatus(parts ...string) string { return joinNonEmpty(" ", parts...) }
func joinBlocks(parts ...string) string { return joinNonEmpty("\n\n", parts...) }

func joinNonEmpty(separator string, parts ...string) string {
	var kept []string
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, separator)
}
