package nativeframe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// CheckpointDelay is how long after the last edit a form's buffer goes to
// the runtime, so Go sees it a few times a second rather than per key.
const CheckpointDelay = 250 * time.Millisecond

// SearchDelay is how long after the last key a search box asks for its
// results, so a word typed quickly is one query.
const SearchDelay = 300 * time.Millisecond

const fileSettlementDelay = 150 * time.Millisecond

// Surface is what the controller needs from a window. Each renderer's
// window implements it; tests use a recorder.
type Surface interface {
	// Changed asks the window to draw the controller's current Frame.
	Changed()
	Alert(message string)
	// Ask shows prompt and calls answer with "keep", "discard", or "" to
	// keep editing.
	Ask(prompt LeavePrompt, answer func(choice string))
	// After runs run on the window's thread after delay. cancel stops it
	// if it has not run.
	After(delay time.Duration, run func()) (cancel func())
	// Present shows a presentation and calls answer with the chosen
	// button's ID ("" for a plain cancel) and the selected options.
	Present(view PresentView, answer func(choice string, selected []string))
}

// FileSurface is an optional window adapter for single-document requests.
// File calls answer on the window's thread after the operation ends.
type FileSurface interface {
	File(request nativeui.FileRequest, answer func(nativeui.FileResult))
}

// StreamFileSurface receives the runtime's opaque transfer ID with each stream.
type StreamFileSurface interface {
	StreamFile(id string, request nativeui.FileRequest, answer func(nativeui.FileResult))
}

// FileCancelSurface lets a close request cancel the active file operation.
// The file adapter still answers through its original completion callback.
type FileCancelSurface interface {
	CancelFile()
}

// WindowSurface opens a declared route in a secondary top-level window.
type WindowSurface interface {
	OpenWindow(route string)
}

// Runner moves backend work off the window's thread. work runs elsewhere;
// the function it returns runs back on the window's thread.
type Runner func(work func() func())

// session is one open screen instance: the runtime's instance of it and,
// for a form, the live editing buffer. The buffer stays here; the runtime
// sees it at checkpoints, actions and leave.
type session struct {
	instance string
	screen   nativeui.Screen
	media    screenMedia
	editor   *nativeui.EditorState
	values   map[string]string
	// secure holds live input outside editor state, checkpoints and drafts.
	secure         map[string]secureInput
	secureRevision uint64
	// revision goes up on every ordinary edit; the runtime rejects commands older
	// than the newest it has seen.
	revision uint64
	// changed marks edits the runtime has not acknowledged.
	changed bool
	serial  int
	// paneSerial identifies the displayed pane across read-only refreshes.
	paneSerial int
	listKey    int // survives a refresh of the same sectioned list
	// row is the parent list row that opened this screen, or -1.
	row int
	// destination is the route of that row. Rows can move when the list
	// is read again, so row is found again from it.
	destination string
	// rowID identifies the row that opened this detail when the parent is a
	// table, or a list that is sectioned, reorderable or a grid, including
	// when two tiles open the same route.
	// selectedID is this list's selection when it supports reordering.
	rowID, selectedID string
	// Grid focus belongs to the collection session.
	gridKey   int
	gridFocus string
	// errors are field messages from the last failed action.
	errors map[string]string
	// message is shown under the form instead of its status.
	message string
	// reported is the revision a failure was reported at. The editor
	// keeps the failure's message until the next save; typing since then
	// hides it.
	reported uint64
	// version goes up when values change for a reason other than typing,
	// so the window writes them into its controls.
	version          int
	cancelCheckpoint func()
	closed           bool
	services         map[string]bool // opaque service IDs already dispatched
	retryService     func()          // settles an observed outcome after an edit or on close
	retryFile        func()          // reads a pending file receipt without resubmitting the result
	// pending is a list's query (search, filters and page) waiting to be
	// opened; nil when the shown rows match the query. It stays out of
	// values, which the runtime checks against the opened instance.
	pending map[string]string
	// loading is set while Load More reads the next page.
	loading bool
	// picked contains sorted row IDs. A table keeps at most one.
	picked     []string
	tableOrder nativeui.TableOrder
	// opened is the controller's count of opened screens when this one
	// opened. The runtime ends live reads of every screen opened before
	// the newest.
	opened uint64
	// dataVersion is the version of a live list's data on view.
	dataVersion string
	// liveStopped says why live updates stopped for this list, or "".
	liveStopped string
	// liveRecovered marks a list read again after the runtime refused to
	// watch it; liveRetries counts watches tried again in a row.
	liveRecovered bool
	liveRetries   int
	// viewRevision is the runtime's view baseline revision for a screen
	// with a view when view-patch/v1 was negotiated, or 0. viewBase is
	// that baseline, which a patch applies to; it can differ from
	// screen.View after an action replied with a screen.
	viewRevision uint64
	viewBase     *nativeui.View
}

type secureInput struct {
	value    string
	revision uint64
}

func (s *session) isForm() bool { return s.screen.Form != nil }

func (s *session) key() string { return fmt.Sprint(s.paneSerial) }

// dirty reports unsaved edits, typed or restored from a draft.
func (s *session) dirty() bool {
	return s.isForm() && (s.changed || (s.editor != nil && s.editor.Dirty))
}

// A save can still be unresolved after the form returns to its baseline.
func (s *session) unresolvedSave() bool {
	return s.editor != nil && (s.editor.Pending || s.editor.Unknown)
}

func (s *session) stopCheckpoint() {
	if s.cancelCheckpoint != nil {
		s.cancelCheckpoint()
		s.cancelCheckpoint = nil
	}
}

// initialValues are a form's field values with a restored draft over
// them, or a screen's own values.
func initialValues(screen nativeui.Screen, editor *nativeui.EditorState) map[string]string {
	values := map[string]string{}
	if screen.Form == nil {
		maps.Copy(values, screen.Values)
		return values
	}
	for _, field := range screen.Form.Fields {
		if field.Kind != nativeui.FieldSecureText {
			values[field.Key] = field.Value
		}
	}
	if editor != nil {
		for key, value := range editor.Values {
			if _, ok := values[key]; ok {
				values[key] = value
			}
		}
	}
	return values
}

// Controller keeps the navigation stack, talks to the runtime and turns
// screens into frames. Call its methods only on the window's thread.
type Controller struct {
	renderer          Renderer
	app               App
	surface           Surface
	run               Runner
	connection        string
	stack             []*session
	serial            int
	busy              bool
	filePending       bool
	fileDrop          bool
	servicePending    bool
	closeAfterService func()
	ocr               *textRecognition
	streamShare       *streamShareTask
	services          DesktopServices
	status            string
	started           bool
	failed            string
	wide              bool
	serviceCancel     context.CancelFunc
	serviceAsync      bool
	serviceOwner      *session
	speech            *speechPlayback

	keepAwakeOwner       *session
	cancelKeepAwakeRetry func() // a screen left while the host request was still active

	// viewport is the window's latest normalized size, sentViewport the
	// one the runtime has, and cancelViewport stops a pending report.
	viewport       nativeui.Viewport
	sentViewport   nativeui.Viewport
	cancelViewport func()

	mediaControlEvents   bool
	mediaControlsUpdates bool
	mediaRelay           *mediaControlsRelay

	// waiting is the latest row or tab chosen while busy. It runs when
	// the controller is free.
	waiting func()
	// fileClose resumes a close after the pending file outcome settles.
	fileClose func()
	// sheetAt is the stack index of the first screen in the sheet, or -1
	// when no sheet is open. Screens from sheetAt up are in the sheet.
	sheetAt int
	// cancelSearch stops a search waiting for typing to pause.
	cancelSearch func()
	// asking is set while the person decides whether to keep or discard
	// a form's changes. Searches wait, since they would replace the list
	// the choice was made from.
	asking bool

	// opened counts screens opened. watched is the live list being
	// watched, or nil; liveGen changes whenever watching stops, so the
	// reply to an older watch is ignored. live is the watch sent and not
	// yet answered, and livePause cancels the wait before the next one.
	opened    uint64
	watched   *session
	liveGen   uint64
	live      *liveCall
	livePause func()

	// Commands run in the order they were sent, one at a time.
	order   sync.Mutex
	turn    *sync.Cond
	tickets uint64
	serving uint64

	// The workers write appStarted and connected. Shutdown reads them after
	// calls.Wait, even if the UI thread has stopped accepting replies.
	appStarted   bool
	connected    string
	shutdown     bool
	windowHidden bool
	// calls counts backend calls scheduled and not yet returned, so
	// Shutdown never stops the app under an accepted action.
	calls sync.WaitGroup
}

// NewController returns a controller for app that draws into surface,
// a window of renderer.
func NewController(renderer Renderer, app App, surface Surface, run Runner) *Controller {
	c := &Controller{renderer: renderer, app: app, surface: surface, sheetAt: -1}
	c.turn = sync.NewCond(&c.order)
	c.run = func(work func() func()) {
		c.calls.Add(1)
		run(func() func() {
			defer c.calls.Done()
			return work()
		})
	}
	return c
}

// Start runs the app's Start in dataDir, connects to the runtime and
// opens the root route.
func (c *Controller) Start(dataDir string) {
	c.begin("Starting…")
	c.run(func() func() {
		// If Start panics, Stop can release resources acquired before the panic.
		c.appStarted = true
		if err := c.app.Start(dataDir); err != nil {
			c.appStarted = false
			return func() { c.startFailed("The app could not start: " + err.Error()) }
		}
		root := c.app.Root()
		return func() { c.hello(root, c.startFailed, func() {}) }
	})
}

// Connect opens route using an already started app. The controller owns its
// renderer connection. The caller owns the app lifecycle. Call Start or
// Connect once per controller.
func (c *Controller) Connect(route string, ready func(error)) {
	c.begin("Opening…")
	c.hello(route, func(message string) {
		c.finish("")
		ready(errors.New(message))
	}, func() { ready(nil) })
}

func (c *Controller) hello(root string, failed func(string), ready func()) {
	hello := &nativeui.Hello{Minimum: nativeui.ProtocolVersion, Maximum: nativeui.ProtocolVersion, Renderer: c.renderer.Name, Capabilities: maps.Clone(c.renderer.Capabilities)}
	if c.renderer.MediaComponent != "" {
		hello.Components = []string{c.renderer.MediaComponent}
	}
	if _, ok := c.surface.(StreamFileSurface); ok && hello.Capabilities[nativeui.CapabilityFiles] == nativeui.SupportAvailable {
		hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityFiles: {nativeui.FileStreamOperation}}
		if c.renderer.FileDrop {
			hello.Operations[nativeui.CapabilityFiles] = append(hello.Operations[nativeui.CapabilityFiles], nativeui.FileDropOperation)
		}
		if c.renderer.MultiFilePick {
			hello.Operations[nativeui.CapabilityFiles] = append(hello.Operations[nativeui.CapabilityFiles], nativeui.FileMultiImportOperation)
		}
		if c.renderer.FolderPick {
			hello.Operations[nativeui.CapabilityFiles] = append(hello.Operations[nativeui.CapabilityFiles], nativeui.FileFolderImportOperation)
		}
		if c.renderer.Bookmarks {
			hello.Operations[nativeui.CapabilityFiles] = append(hello.Operations[nativeui.CapabilityFiles], nativeui.FileBookmarkOperation)
		}
	}
	if surface, ok := c.surface.(ServiceSurface); ok {
		c.services = surface.DesktopServices()
		c.services.advertise(hello)
		c.renderer.Capabilities = maps.Clone(hello.Capabilities)
	}
	c.sendHello(hello, root, failed, ready)
}

// legacyDowngradableCapabilities are additive capabilities that an
// older Go runtime may reject during hello negotiation.
var legacyDowngradableCapabilities = []nativeui.Capability{
	nativeui.CapabilityNumberField,
	nativeui.CapabilitySecureTextField,
	nativeui.CapabilitySlider,
	nativeui.CapabilityProgress,
	nativeui.CapabilityTable,
	nativeui.CapabilityGrid,
	nativeui.CapabilityRichText,
	nativeui.CapabilitySectionedList,
	nativeui.CapabilityListReorder,
	nativeui.CapabilitySecondaryWindows,
	nativeui.CapabilityMediaControls,
	nativeui.CapabilityView,
	nativeui.CapabilityViewPatch,
	nativeui.CapabilityViewport,
}

func omitLegacyCapability(hello *nativeui.Hello, reply nativeui.Reply) bool {
	if reply.Error == nil || reply.Error.Code != "protocol" {
		return false
	}
	for _, capability := range legacyDowngradableCapabilities {
		if _, advertised := hello.Capabilities[capability]; !advertised {
			continue
		}
		if reply.Error.Message == fmt.Sprintf("nativeui: invalid capability %q", capability) {
			delete(hello.Capabilities, capability)
			delete(hello.Operations, capability)
			return true
		}
	}
	return false
}

func omitLegacyOperation(hello *nativeui.Hello, reply nativeui.Reply) bool {
	if reply.Error == nil || reply.Error.Code != "protocol" {
		return false
	}
	if ops := hello.Operations[nativeui.CapabilitySharing]; slices.Contains(ops, sharing.ShareStreamFiles) {
		switch reply.Error.Message {
		case fmt.Sprintf("nativeui: invalid operation %q for capability %q", sharing.ShareStreamFiles, nativeui.CapabilitySharing),
			fmt.Sprintf("nativeui: invalid operation for capability %q", nativeui.CapabilitySharing):
			filtered := slices.DeleteFunc(slices.Clone(ops), func(op string) bool { return op == sharing.ShareStreamFiles })
			if len(filtered) == 0 {
				delete(hello.Operations, nativeui.CapabilitySharing)
			} else {
				hello.Operations[nativeui.CapabilitySharing] = filtered
			}
			return true
		}
	}
	if ops := hello.Operations[nativeui.CapabilityMediaControls]; len(ops) > 0 {
		for _, op := range ops {
			if reply.Error.Message == fmt.Sprintf("nativeui: invalid operation %q for capability %q", op, nativeui.CapabilityMediaControls) {
				delete(hello.Capabilities, nativeui.CapabilityMediaControls)
				delete(hello.Operations, nativeui.CapabilityMediaControls)
				return true
			}
		}
		if reply.Error.Message == fmt.Sprintf("nativeui: invalid operations for capability %q", nativeui.CapabilityMediaControls) ||
			reply.Error.Message == fmt.Sprintf("nativeui: invalid operation for capability %q", nativeui.CapabilityMediaControls) {
			delete(hello.Capabilities, nativeui.CapabilityMediaControls)
			delete(hello.Operations, nativeui.CapabilityMediaControls)
			return true
		}
	}
	ops := hello.Operations[nativeui.CapabilityFiles]
	if !slices.Contains(ops, nativeui.FileBookmarkOperation) {
		return false
	}
	switch reply.Error.Message {
	case fmt.Sprintf("nativeui: invalid operation for capability %q", nativeui.CapabilityFiles),
		"nativeui: document bookmarks require streamed files":
		filtered := make([]string, 0, len(ops)-1)
		for _, op := range ops {
			if op != nativeui.FileBookmarkOperation {
				filtered = append(filtered, op)
			}
		}
		if len(filtered) == 0 {
			delete(hello.Operations, nativeui.CapabilityFiles)
		} else {
			hello.Operations[nativeui.CapabilityFiles] = filtered
		}
		return true
	}
	return false
}

func (c *Controller) sendHello(hello *nativeui.Hello, root string, failed func(string), ready func()) {
	attempt := *hello
	attempt.Capabilities = maps.Clone(hello.Capabilities)
	if len(hello.Operations) > 0 {
		attempt.Operations = maps.Clone(hello.Operations)
		for capability, operations := range hello.Operations {
			attempt.Operations[capability] = slices.Clone(operations)
		}
	}
	// Older runtimes must be able to decode hello before negotiating viewport/v1.
	c.command(nativeui.Command{Kind: "hello", Hello: &attempt}, func(reply nativeui.Reply, err error) {
		// Retry only a decoding rejection. A lost or malformed reply can
		// follow a successful hello.
		if len(hello.Operations) > 0 && err != nil && err.Error() == "nativeui: invalid command" {
			hello.Operations = nil
			c.renderer.Bookmarks = false
			c.sendHello(hello, root, failed, ready)
			return
		}
		if err == nil && omitLegacyCapability(hello, reply) {
			c.renderer.Capabilities = maps.Clone(hello.Capabilities)
			c.sendHello(hello, root, failed, ready)
			return
		}
		if err == nil && omitLegacyOperation(hello, reply) {
			if _, ok := hello.Operations[nativeui.CapabilityFiles]; !ok || !slices.Contains(hello.Operations[nativeui.CapabilityFiles], nativeui.FileBookmarkOperation) {
				c.renderer.Bookmarks = false
			}
			c.renderer.Capabilities = maps.Clone(hello.Capabilities)
			c.sendHello(hello, root, failed, ready)
			return
		}
		if message := replyFailure(reply, err, "The app did not accept this window."); message != "" {
			failed(message)
			return
		}
		c.renderer.Capabilities = maps.Clone(hello.Capabilities)
		c.connection = reply.Connection
		if reply.Contract == nil || reply.Contract.Capabilities[nativeui.CapabilityViewport] != nativeui.SupportAvailable {
			delete(c.renderer.Capabilities, nativeui.CapabilityViewport)
		}
		c.fileDrop = c.renderer.FileDrop && reply.Contract != nil &&
			reply.Contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileDropOperation) == nativeui.SupportAvailable
		c.mediaControlEvents = reply.MediaControlEvents && c.services.MediaControls != nil
		c.mediaControlsUpdates = reply.MediaControlsUpdates && c.services.MediaControls != nil
		if c.mediaControlEvents {
			c.startMediaControls()
		}
		c.open(root, nil, func(s *session) {
			c.started = true
			c.stack = []*session{s}
			c.finish("")
			ready()
		}, func(message string) { failed("The first screen could not be shown: " + message) })
	})
}

func (c *Controller) startFailed(message string) {
	c.busy, c.status = false, ""
	c.failed = message
	c.changed()
	c.surface.Alert(message)
}

// Started reports whether the first screen is showing.
func (c *Controller) Started() bool { return c.started }

// Shutdown drains commands and releases a secondary-window renderer's
// connection. Only a controller that started the app runs Stop. Call it
// after Close lets the window go.
func (c *Controller) Shutdown() error {
	c.ReleaseKeepAwake()
	if c.shutdown {
		return nil
	}
	c.shutdown = true
	c.stopViewport()
	c.cancelService()
	if c.ocr != nil {
		c.closeSession(c.ocr.owner)
	}
	if c.streamShare != nil {
		c.closeSession(c.streamShare.owner)
	}
	if c.speech != nil {
		c.closeSession(c.speech.owner)
	}
	for _, s := range c.stack {
		s.stopCheckpoint()
		s.secure = nil
	}
	// A watch can wait for seconds; stopping it ends it in the runtime.
	c.stopLive()
	c.stopMediaControls()
	if c.cancelSearch != nil {
		c.cancelSearch()
		c.cancelSearch = nil
	}
	c.calls.Wait()
	var err error
	if c.connected != "" && c.renderer.Capabilities[nativeui.CapabilitySecondaryWindows] == nativeui.SupportAvailable {
		reply, callErr := call(c.app, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "disconnect", Connection: c.connected})
		if message := replyFailure(reply, callErr, "Couldn't release the window's screens."); message != "" {
			err = errors.New(message)
		}
	}
	c.stack, c.waiting, c.closeAfterService, c.fileClose = nil, nil, nil, nil
	if c.appStarted {
		err = errors.Join(err, c.app.Stop())
	}
	return err
}

// Busy reports whether a request is in flight.
func (c *Controller) Busy() bool { return c.busy }

// ScreenState describes one open screen, for tests and diagnostics.
type ScreenState struct {
	Route string
	// Instance is the runtime's instance of the screen; it changes when
	// the screen is opened again.
	Instance string
	// Values are the screen's values; for a form, its live buffer.
	Values map[string]string
	// Dirty reports unsaved edits, typed or restored from a draft.
	Dirty bool
	// Picked are the selected row IDs of a list with multiple selection,
	// sorted.
	Picked []string
}

// State describes the screen at level of the navigation stack; ok is
// false when none is open there.
func (c *Controller) State(level int) (state ScreenState, ok bool) {
	s := c.at(level)
	if s == nil {
		return ScreenState{}, false
	}
	return ScreenState{Route: s.screen.Route, Instance: s.instance, Values: maps.Clone(s.values), Dirty: s.dirty(), Picked: slices.Clone(s.picked)}, true
}

// Depth is the number of screens on the navigation stack.
func (c *Controller) Depth() int { return len(c.stack) }

// Frame returns what to draw. wide reports whether the window has room
// for a list and a detail pane side by side.
func (c *Controller) Frame(wide bool) Frame {
	if c.wide != wide {
		// The window has room for more or fewer screens: the list on
		// view may be another one.
		c.wide = wide
		c.syncKeepAwake()
		c.updateLive()
		c.cancelSpeechIfInactive()
	}
	frame := Frame{Title: c.app.Name, ActiveTab: -1, Busy: c.busy}
	if len(c.stack) == 0 {
		frame.Panes = []PaneView{{Key: "empty", Heading: c.app.Name, Text: c.failed}}
		frame.Status = c.status
		return frame
	}
	n := c.mainLen()
	top := c.stack[n-1]
	if top.screen.Title != "" {
		frame.Title = top.screen.Title
	}
	for i, tab := range top.screen.Tabs {
		frame.Tabs = append(frame.Tabs, TabView{ID: tab.ID, Label: tab.Label, Icon: tab.Icon})
		if tab.ID == top.screen.ActiveTab {
			frame.ActiveTab = i
		}
	}
	switch {
	case wide && c.navigable(top.screen):
		frame.Panes = []PaneView{c.pane(n-1, -1)}
		frame.Placeholder = "Select an item to see it here."
		if picked := len(top.picked); picked > 1 {
			frame.Placeholder = fmt.Sprintf("%d items selected", picked)
		}
	case wide && n >= 2 && c.detailParent(c.stack[n-2].screen, top):
		frame.Panes = []PaneView{c.pane(n-2, top.row), c.pane(n-1, -1)}
		frame.Panes[1].CanGoBack = false
	default:
		frame.Panes = []PaneView{c.pane(n-1, -1)}
	}
	notice := frame.Panes[len(frame.Panes)-1].Notice
	if c.sheetAt >= 0 {
		last := len(c.stack) - 1
		pane := c.pane(last, -1)
		pane.CanGoBack = last > c.sheetAt
		dismiss := "Close"
		if c.stack[last].isForm() {
			dismiss = "Cancel"
		}
		frame.Sheet = &SheetView{Pane: pane, Dismiss: dismiss}
		notice = pane.Notice
	}
	frame.Status = joinStatus(c.status, notice, c.liveStatus())
	return frame
}

// mainLen is the number of screens in the window, under any sheet.
func (c *Controller) mainLen() int {
	if c.sheetAt >= 0 {
		return c.sheetAt
	}
	return len(c.stack)
}

func (c *Controller) pane(level, selected int) PaneView {
	s := c.stack[level]
	pane := c.renderer.mapScreen(s.screen, s.media, s.tableOrder, s.picked)
	pane.Level = level
	pane.Key = s.key()
	pane.CanGoBack = level > 0
	if s.retryFile != nil {
		pane.Commands, pane.More = nil, nil
		pane.Primary = &ActionView{ID: checkFileResult, Label: "Check result", Primary: true}
	} else if c.fileDrop && !c.busy && !c.asking && !s.unresolvedSave() && s.screen.FileDropAction != "" && c.renderer.blocked(s.screen) == "" {
		pane.FileDrop = &FileDropTarget{level: level, serial: s.serial, revision: s.revision, action: s.screen.FileDropAction}
	}
	if list := pane.List; list != nil {
		if len(s.screen.List.Sections) != 0 {
			list.Key = fmt.Sprint(s.listKey)
		}
		list.Selected = selected
		list.Loading = s.loading
		if list.Grid != nil {
			list.Grid.Key = s.gridKey
			list.Grid.Focused = s.gridFocus
		}
		if list.Reorder {
			list.Selected = rowIndex(s.screen.List, s.selectedID)
			if c.reorderList(level) == s {
				list.MoveUp = s.moveTarget(level, -1)
				list.MoveDown = s.moveTarget(level, 1)
				for _, row := range s.screen.List.Rows {
					up := s.moveTargetFor(level, row.ID, -1)
					down := s.moveTargetFor(level, row.ID, 1)
					if up != nil || down != nil {
						if list.RowMoves == nil {
							list.RowMoves = make(map[string]RowMoveTargets)
						}
						list.RowMoves[row.ID] = RowMoveTargets{Up: up, Down: down}
					}
				}
			}
		}
		// The query being typed shows instead of the opened one.
		if list.Search != nil {
			if value, ok := s.pending[list.Search.Key]; ok {
				list.Search.Value = value
			}
		}
		for i := range list.Filters {
			if value, ok := s.pending[list.Filters[i].Key]; ok {
				list.Filters[i].Value = value
			}
		}
		for i, row := range s.screen.List.OrderedRows() {
			if slices.Contains(s.picked, row.ID) {
				list.Chosen = append(list.Chosen, i)
			}
		}
	}
	if pane.Form != nil {
		pane.Form.Key = pane.Key
		pane.Form.Version = s.version
		editor := s.editor
		if editor != nil && editor.Message != "" && s.revision > s.reported {
			quiet := *editor
			quiet.Message = ""
			editor = &quiet
		}
		pane.Form.Status = formStatus(*s.screen.Form, editor, s.changed, s.message)
		for i := range pane.Form.Fields {
			field := &pane.Form.Fields[i]
			if field.Kind == nativeui.FieldSecureText {
				field.Value = s.secure[field.Key].value
			} else if value, ok := s.values[field.Key]; ok {
				field.Value = value
			}
			field.Error = s.errors[field.Key]
		}
	}
	return pane
}

// navigable reports whether a screen's collection opens details, so
// it can sit beside them in master-detail.
func (c *Controller) navigable(screen nativeui.Screen) bool {
	if c.renderer.blocked(screen) != "" {
		return false
	}
	if table := screen.Table; table != nil && c.renderer.Capabilities[nativeui.CapabilityTable] == nativeui.SupportAvailable {
		return slices.ContainsFunc(table.Rows, func(row nativeui.TableRow) bool { return !row.Disabled && row.Destination != "" })
	}
	if screen.List == nil || screen.Form != nil {
		return false
	}
	for _, row := range screen.List.OrderedRows() {
		if row.Destination != "" {
			return true
		}
	}
	return false
}

// A table refresh can remove its last navigable row while its editor
// remains open. Keep both panes until the person leaves the editor.
func (c *Controller) detailParent(parent nativeui.Screen, detail *session) bool {
	return c.navigable(parent) || parent.Table != nil && detail.rowID != "" && c.renderer.blocked(parent) == ""
}

// rowFor is the index of the row on s that opens route, or -1.
func rowFor(s *session, route, id string) int {
	if s.screen.List == nil || route == "" {
		return -1
	}
	return slices.IndexFunc(s.screen.List.OrderedRows(), func(row nativeui.Row) bool {
		return row.Destination == route && (id == "" || row.ID == id && !row.Disabled)
	})
}

// at returns the session at level, or nil.
func (c *Controller) at(level int) *session {
	if level < 0 || level >= len(c.stack) {
		return nil
	}
	return c.stack[level]
}

// OpenRow opens row index of the list on the screen at level. Screens
// above level are left first, so in master-detail the new screen replaces
// the open one once its unsaved changes are kept or discarded.
func (c *Controller) OpenRow(level, index int) {
	s := c.at(level)
	if s == nil {
		return
	}
	if s.screen.List == nil {
		return
	}
	rows := s.screen.List.OrderedRows()
	if index < 0 || index >= len(rows) {
		return
	}
	row := rows[index]
	if row.Disabled || row.Destination == "" {
		return
	}
	var rowID string
	if len(s.screen.List.Sections) != 0 || c.renderer.reorders(s.screen.List) || s.screen.List.Grid != nil {
		rowID = row.ID
	}
	if c.busy {
		// A reread can move the row before the pending open runs.
		c.waiting = func() {
			if parent := c.at(level); parent != nil && parent.listKey == s.listKey {
				if at := rowFor(parent, row.Destination, rowID); at >= 0 {
					c.OpenRow(level, at)
				}
			}
		}
		if c.speech != nil && (c.sheetAt < 0 || level >= c.sheetAt) {
			c.CancelSpeech()
		}
		return
	}
	if c.sheetAt >= 0 && level < c.sheetAt {
		return // the sheet is modal
	}
	if c.renderer.blocked(s.screen) != "" {
		return
	}
	c.openRow(level, s, index, rowID, row.Destination)
}

// openRow opens destination above level. A list row is found by index and
// a table row (index -1) by ID.
func (c *Controller) openRow(level int, s *session, index int, id, destination string) {
	if above := c.at(level + 1); len(c.stack) == level+2 &&
		(index >= 0 && above.row == index || index < 0 && above.rowID == id && above.destination == destination) {
		return // already open
	}
	serial := s.serial
	c.leaveFrom(level+1, func() {
		if c.at(level) == nil || c.stack[level].serial != serial {
			c.changed()
			return
		}
		c.begin("Opening…")
		c.open(destination, nil, func(fresh *session) {
			fresh.row, fresh.rowID, fresh.destination = index, id, destination
			c.replaceAbove(level, serial, fresh)
			c.finish("")
		}, c.openFailed)
	}, c.changed)
}

// OpenTab replaces the navigation stack with tab index's route, after
// leaving every open form.
func (c *Controller) OpenTab(index int) {
	if len(c.stack) == 0 {
		return
	}
	if c.busy {
		c.waiting = func() { c.OpenTab(index) }
		if c.speech != nil && c.sheetAt < 0 {
			c.CancelSpeech()
		}
		return
	}
	if c.sheetAt >= 0 {
		return // the sheet is modal
	}
	tabs := c.stack[len(c.stack)-1].screen.Tabs
	if index < 0 || index >= len(tabs) {
		return
	}
	tab := tabs[index]
	if len(c.stack) == 1 && c.stack[0].screen.Route == tab.Route {
		return
	}
	c.leaveFrom(0, func() {
		c.begin("Opening…")
		c.open(tab.Route, nil, func(fresh *session) {
			c.closeFrom(0)
			c.stack = []*session{fresh}
			c.finish("")
		}, c.openFailed)
	}, c.changed)
}

// Back leaves the top screen and shows the one below it, read again.
func (c *Controller) Back() {
	if len(c.stack) < 2 || len(c.stack)-1 == c.sheetAt {
		return
	}
	if c.speech != nil {
		c.waiting = func() { c.Back() }
		c.CancelSpeech()
		return
	}
	if c.busy {
		return
	}
	top := c.stack[len(c.stack)-1]
	c.leave(top, func() {
		if len(c.stack) < 2 || c.stack[len(c.stack)-1] != top {
			return
		}
		c.closeFrom(len(c.stack) - 1)
		c.status = ""
		c.reload(nil)
	}, c.changed)
}

// Close leaves every open form, top first, and calls proceed when the
// window may close. A person who keeps editing cancels it.
func (c *Controller) Close(proceed func()) {
	c.CloseWithCancel(proceed, func() {})
}

// CloseWithCancel also reports when the close was blocked or declined.
// Cancellable file operations and text recognition settle before closing.
func (c *Controller) CloseWithCancel(proceed, cancelled func()) {
	if c.ocr != nil {
		c.waiting = func() { c.CloseWithCancel(proceed, cancelled) }
		c.CancelTextRecognition()
		return
	}
	if c.streamShare != nil {
		c.waiting = func() { c.CloseWithCancel(proceed, cancelled) }
		c.CancelStreamShare()
		return
	}
	if c.speech != nil {
		c.waiting = func() { c.CloseWithCancel(proceed, cancelled) }
		c.CancelSpeech()
		return
	}
	if c.settleServiceForClose(func() { c.CloseWithCancel(proceed, cancelled) }) {
		return
	}
	if surface, ok := c.surface.(FileCancelSurface); ok && c.filePending {
		c.fileClose = func() { c.CloseWithCancel(proceed, cancelled) }
		surface.CancelFile()
		return
	}
	if c.busy || c.filePending || c.servicePending || c.asking {
		cancelled()
		return
	}
	if !c.started {
		proceed()
		return
	}
	c.leaveFrom(0, proceed, func() {
		c.changed()
		cancelled()
	})
}

// Edit records a change to field key of the form at level. A disabled
// field keeps its value, and a select refuses a disabled option: a window
// may still list one that was the value when the form opened.
func (c *Controller) Edit(level int, key string, value string) {
	s := c.at(level)
	if s == nil || s.closed || !s.isForm() {
		return
	}
	fields := s.screen.Form.Fields
	i := slices.IndexFunc(fields, func(f nativeui.Field) bool { return f.Key == key })
	if i < 0 || fields[i].Disabled || fields[i].ReadOnly {
		return
	}
	if fields[i].Kind == nativeui.FieldSecureText {
		if s.secure[key].value != value {
			s.secureRevision++
			if value == "" {
				delete(s.secure, key)
			} else {
				if s.secure == nil {
					s.secure = make(map[string]secureInput)
				}
				s.secure[key] = secureInput{value: value, revision: s.secureRevision}
			}
			delete(s.errors, key)
			s.message = ""
			c.changed()
		}
		return
	}
	if (fields[i].Kind == "select" || fields[i].Kind == nativeui.FieldCombobox) && slices.ContainsFunc(fields[i].Options, func(o nativeui.Option) bool { return o.Value == value && o.Disabled }) {
		c.changed()
		return
	}
	if field := fields[i]; field.Kind == "slider" {
		if _, err := field.Slider.Parse(value); err != nil {
			return
		}
	}
	if old, ok := s.values[key]; !ok || old == value {
		return
	}
	s.values[key] = value
	s.revision++
	s.changed = true
	s.message = ""
	s.stopCheckpoint()
	s.cancelCheckpoint = c.surface.After(CheckpointDelay, func() { c.checkpoint(s) })
	c.changed()
}

func (c *Controller) checkpoint(s *session) {
	s.cancelCheckpoint = nil
	if s.closed {
		return
	}
	revision := s.revision
	c.send(s, "checkpoint", nil, func(reply nativeui.Reply, err error) {
		if s.closed || revision != s.revision {
			return
		}
		if err == nil && reply.Error == nil && reply.Editor != nil && reply.Revision == revision {
			s.editor = reply.Editor
			s.changed = false
			c.changed()
		}
		if retry := s.retryService; retry != nil {
			s.retryService = nil
			retry()
		}
	})
}

// The prefix keeps this local command distinct from app action IDs.
const checkFileResult = "@check-file-result"

// Complete checks the topmost pending file result. It never repeats the
// picker or its continuation and does nothing if no result is pending.
func (c *Controller) Complete() {
	for _, s := range slices.Backward(c.stack) {
		if s.retryFile != nil {
			s.retryFile()
			return
		}
	}
}

// Action runs action id on the screen at level and follows its result.
func (c *Controller) Action(level int, id string) {
	if s := c.at(level); id == checkFileResult && s != nil && s.retryFile != nil {
		s.retryFile()
		return
	}
	c.action(level, id, "", nil)
}

// RowAction runs an action exposed by an enabled row in a sectioned list.
// It uses the row key directly and leaves the picked rows as they were.
func (c *Controller) RowAction(level int, rowID, id string) {
	if rowID != "" && !c.asking && (c.sheetAt < 0 || level >= c.sheetAt) {
		c.action(level, id, rowID, nil)
	}
}

// FileDropTarget identifies one displayed pane or sheet at its current revision.
type FileDropTarget struct {
	level, serial int
	revision      uint64
	action        string
}

// DropFile admits the target's action with a host stream in place of the picker.
// The selected file stays with the host until the action requests the stream.
func (c *Controller) DropFile(target FileDropTarget, stream func(string, nativeui.FileRequest, func(nativeui.FileResult))) {
	frame := c.Frame(c.wide)
	panes := frame.Panes
	if frame.Sheet != nil {
		panes = []PaneView{frame.Sheet.Pane}
	}
	for _, pane := range panes {
		if pane.FileDrop != nil && *pane.FileDrop == target {
			s := c.stack[target.level]
			c.action(target.level, target.action, "", func(id string, request nativeui.FileRequest, answer func(nativeui.FileResult)) {
				if s.revision != target.revision {
					answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
					return
				}
				stream(id, request, func(result nativeui.FileResult) {
					if s.revision != target.revision {
						result = nativeui.FileResult{Status: nativeui.EffectCancelled}
					}
					answer(result)
				})
			})
			return
		}
	}
	if !c.busy && !c.asking {
		c.status = "Drop cancelled. The screen changed."
		c.changed()
	}
}

type fileStream func(string, nativeui.FileRequest, func(nativeui.FileResult))

func (c *Controller) action(level int, id, rowID string, drop fileStream) {
	s := c.at(level)
	if s == nil || c.busy || c.asking || (c.sheetAt >= 0 && level < c.sheetAt) || c.renderer.blocked(s.screen) != "" {
		return
	}
	if rowID == "" {
		index := slices.IndexFunc(s.screen.Actions, func(a nativeui.Action) bool { return a.ID == id })
		if index < 0 {
			return
		}
		if route := s.screen.Actions[index].WindowRoute; route != "" {
			if surface, ok := c.surface.(WindowSurface); ok && drop == nil {
				surface.OpenWindow(route)
			}
			return
		}
	} else if list := s.screen.List; list == nil || len(list.Sections) == 0 || !slices.ContainsFunc(list.OrderedRows(), func(row nativeui.Row) bool {
		return row.ID == rowID && !row.Disabled && (hasRowAction(row.LeadingActions, id) || hasRowAction(row.TrailingActions, id))
	}) {
		return
	}
	var extra map[string]string
	if rowID != "" {
		extra = map[string]string{"row": rowID}
	}
	c.runAction(s, id, extra, drop)
}

func (c *Controller) runAction(s *session, id string, extra map[string]string, drop fileStream) {
	s.stopCheckpoint()
	request := requestID()
	values := maps.Clone(s.values)
	if values == nil && len(extra) != 0 {
		values = make(map[string]string)
	}
	maps.Copy(values, extra)
	if selection := selectionFor(s.screen); selection != nil {
		values[selection.Key] = encodeSelection(s.picked)
	}
	var secure map[string]secureInput
	if drop == nil {
		secure = maps.Clone(s.secure)
	}
	c.begin("Working…")
	c.send(s, "action", func(command *nativeui.Command) {
		command.RequestID, command.Action, command.Values = request, id, maps.Clone(values)
		for key, input := range secure {
			command.Values[key] = input.value
		}
		command.FileDrop = drop != nil
	}, func(reply nativeui.Reply, err error) {
		switch {
		case err != nil:
			c.busy, c.status = false, ""
			c.report(s, &nativeui.ActionError{Code: "unknown", Message: "The outcome is unconfirmed. It was not retried; check what was saved."})
		case reply.Error != nil && reply.Response == nil:
			c.busy, c.status = false, ""
			if reply.Editor != nil {
				s.editor = reply.Editor
			}
			c.report(s, reply.Error)
		default:
			if reply.Error == nil {
				version := s.version
				for key, value := range secure {
					if s.secure[key] == value {
						delete(s.secure, key)
						s.version++
					}
				}
				if s.version != version {
					c.changed()
				}
			}
			c.complete(request, "", s, 1, values, "", drop, false)
		}
	})
}

func hasRowAction(actions []nativeui.RowAction, id string) bool {
	return slices.ContainsFunc(actions, func(action nativeui.RowAction) bool { return action.ID == id })
}

// encodeSelection is the wire form of selected row IDs: a sorted JSON
// array.
func encodeSelection(ids []string) string {
	sorted := slices.Sorted(slices.Values(ids))
	if sorted == nil {
		sorted = []string{}
	}
	encoded, _ := json.Marshal(sorted)
	return string(encoded)
}

// complete reads an action's settled result. The action never runs twice.
// An edit made while it ran makes the reply describe an older buffer, so
// complete asks again once against the newest one, and otherwise reports
// that the result could not be confirmed instead of replacing newer typing.
//
// fileID identifies the task to release if its result never arrived.
// values are what the action sent, including the list selection for any
// foreground effect it opens. complete itself sends the live buffer.
// announcement is a host outcome to show once the runtime settles it.
// keepScreen preserves the open page and editor for print outcomes.
func (c *Controller) complete(request, fileID string, s *session, retries int, values map[string]string, announcement string, drop fileStream, keepScreen bool) {
	sent := s.revision
	c.send(s, "complete", func(command *nativeui.Command) {
		command.RequestID, command.FileID = request, fileID
	}, func(reply nativeui.Reply, err error) {
		if s.closed {
			return
		}
		settlingService := c.servicePending
		if err != nil {
			if (settlingService || fileID != "") && retries > 0 {
				c.complete(request, fileID, s, retries-1, values, announcement, drop, keepScreen)
				return
			}
			c.filePending, c.servicePending = false, false
			c.busy, c.status = false, ""
			message := "The outcome is unconfirmed. It was not retried; check what was saved."
			if settlingService {
				message = serviceUnconfirmed
			}
			c.report(s, &nativeui.ActionError{Code: "unknown", Message: message})
			return
		}
		if fileID != "" && reply.FileID == fileID && reply.Error != nil && reply.Error.Code == "pending" {
			// A manual check and the timer can both be queued. Only one may
			// read this receipt, even if the next read also returns pending.
			retry := sync.OnceFunc(func() {
				s.retryFile = nil
				if s.closed || c.shutdown {
					return
				}
				c.complete(request, fileID, s, 1, values, announcement, nil, false)
			})
			cancel := c.surface.After(fileSettlementDelay, retry)
			s.retryFile = func() {
				cancel()
				retry()
			}
			c.begin("The file operation is still running.")
			return
		}
		response := reply.Response
		issuedService := reply.Error == nil && response != nil && response.Service != nil && reply.ServiceID != ""
		outdated := (reply.Error != nil && reply.Error.Code == "stale") || (reply.Error == nil && s.revision != sent)
		folder := response != nil && response.Files != nil && response.Files.FolderPick != nil
		if outdated && (drop != nil || folder) && reply.FileID != "" {
			// The admission created a transfer for a revision the editor
			// has since left. Close the task without reading from disk.
			c.file(s, values, reply.FileID, false, func(answer func(nativeui.FileResult)) {
				answer(nativeui.FileResult{Status: nativeui.EffectCancelled})
			})
			return
		}
		if outdated && !issuedService && retries > 0 {
			c.complete(request, fileID, s, retries-1, values, announcement, drop, keepScreen)
			return
		}
		c.filePending, c.servicePending = false, false
		c.busy, c.status = false, ""
		if outdated && !issuedService {
			message := "The result could not be confirmed for your newest edits. They are kept; check what was saved."
			if settlingService {
				message = joinStatus(announcement, "Your newer edits are still in the editor.")
				if reply.Error != nil {
					message = serviceUnconfirmed
				}
			}
			c.report(s, &nativeui.ActionError{Code: "unknown", Message: message})
			return
		}
		if !outdated && reply.Editor != nil {
			s.editor = reply.Editor
		}
		if reply.Error != nil {
			if s.screen.List != nil && s.screen.List.ReorderAction != "" && (values["moveBefore"] != "" || values["moveAfter"] != "") &&
				(reply.Error.Code == "conflict" || reply.Error.Code == "forbidden" || reply.Error.Code == "not_found") {
				c.status = reply.Error.Message
				c.reload(nil)
				return
			}
			if settlingService && reply.Error.Code == "pending" {
				c.report(s, &nativeui.ActionError{Code: "unknown", Message: serviceUnconfirmed})
				return
			}
			c.report(s, reply.Error)
			return
		}
		if response == nil {
			c.finish("")
			return
		}
		if response.Saved != nil && response.Saved.Route != "" {
			s.screen.Route = response.Saved.Route
		}
		if !outdated && s.isForm() && reply.Editor != nil {
			s.changed = false
			// A clean editor shows the values Go saved, which may be
			// normalized. Newer typing is never replaced.
			printing := keepScreen || issuedService && response.Service.Print != nil
			if !reply.Editor.Dirty && !printing {
				for key, value := range reply.Editor.Values {
					if _, ok := s.values[key]; ok {
						s.values[key] = value
					}
				}
				s.version++
			}
			s.errors, s.message = nil, ""
		}
		if issuedService {
			// Admission fixes the service input. Settle with the current
			// editor buffer even if it changed after admission.
			c.service(s, values, reply.ServiceID, *response.Service)
			return
		}
		if file := response.Files; file != nil && reply.FileID != "" {
			switch {
			case drop != nil:
				c.file(s, values, reply.FileID, false, func(answer func(nativeui.FileResult)) {
					drop(reply.FileID, *file, answer)
				})
				return
			case file.StreamPick != nil || file.StreamExport != nil || file.MultiPick != nil || file.FolderPick != nil ||
				file.PickBookmark != nil || file.ReopenBookmark != nil || file.ForgetBookmark != nil || file.ListBookmarks != nil:
				if surface, ok := c.surface.(StreamFileSurface); ok {
					c.file(s, values, reply.FileID, false, func(answer func(nativeui.FileResult)) {
						surface.StreamFile(reply.FileID, *file, func(result nativeui.FileResult) {
							// A folder snapshot belongs to the revision that opened the picker.
							if folder && (s.closed || s.revision != sent) {
								result = nativeui.FileResult{Status: nativeui.EffectCancelled}
							}
							answer(result)
						})
					})
					return
				}
			case file.Pick != nil || file.Export != nil:
				if surface, ok := c.surface.(FileSurface); ok {
					c.file(s, values, reply.FileID, file.Export != nil, func(answer func(nativeui.FileResult)) {
						surface.File(*file, answer)
					})
					return
				}
			}
		}
		if settlingService {
			announcement = firstNonEmpty(response.Announcement, announcement)
		} else {
			announcement = joinStatus(response.Announcement, announcement)
		}
		c.status = joinStatus(announcement, unsupportedEffect(response.Result))
		if response.Presentation != nil {
			if reply.PresentationID == "" {
				c.report(s, &nativeui.ActionError{Code: "internal", Message: "The app asked a question this window could not show."})
				return
			}
			c.busy = true
			c.present(s, values, *response.Presentation, reply.PresentationID, "", nil)
			return
		}
		if keepScreen {
			c.finish(c.status)
			return
		}
		c.apply(*response, s)
	})
}

func (c *Controller) file(s *session, values map[string]string, id string, exporting bool, run func(func(nativeui.FileResult))) {
	c.filePending = true
	c.begin(c.status)
	answered := false
	run(func(outcome nativeui.FileResult) {
		if answered {
			return
		}
		answered = true
		s.stopCheckpoint()
		submitted := maps.Clone(values)
		if s.isForm() {
			maps.Copy(submitted, s.values)
		}
		c.fileResult(s, submitted, id, outcome, exporting)
	})
}

func (c *Controller) fileResult(s *session, values map[string]string, id string, outcome nativeui.FileResult, exporting bool) {
	request := requestID()
	c.send(s, "file-result", func(command *nativeui.Command) {
		command.RequestID, command.FileID, command.FileResult, command.Values = request, id, &outcome, values
	}, func(reply nativeui.Reply, err error) {
		if err == nil && reply.Error != nil && reply.Response == nil && reply.Error.Code != "pending" {
			if reply.Error.Code == "validation" && outcome.Status == nativeui.EffectCompleted {
				// The runtime rejected the input before it ran the continuation.
				// Settle the open task as failed so the editor can be used again.
				c.fileResult(s, values, id, nativeui.FileResult{Status: nativeui.EffectFailed}, false)
				return
			}
			c.filePending = false
			if reply.Editor != nil {
				s.editor = reply.Editor
			}
			c.report(s, reply.Error)
			return
		}
		announcement := ""
		if exporting && outcome.Status == nativeui.EffectCompleted {
			announcement = "File saved"
		}
		// Read completion even if the acknowledgement was lost. Never resubmit
		// an outcome that might already have run the continuation.
		c.complete(request, id, s, 1, values, announcement, nil, false)
	})
}

// present shows a presentation the action asked for and sends the answer
// with respond, then completes the respond like an action. Cancelling
// sends respond too; the runtime runs nothing for it. The controller
// stays busy throughout, so nothing else starts meanwhile.
func (c *Controller) present(s *session, values map[string]string, presentation nativeui.Presentation, id, warning string, picked []string) {
	c.changed()
	c.surface.Present(presentView(presentation, warning, picked), func(choice string, selected []string) {
		if selected == nil {
			selected = []string{}
		}
		request := requestID()
		c.send(s, "respond", func(command *nativeui.Command) {
			command.RequestID, command.PresentationID, command.Choice = request, id, choice
			command.Selected, command.Values = selected, maps.Clone(values)
		}, func(reply nativeui.Reply, err error) {
			code := ""
			if reply.Error != nil {
				code = reply.Error.Code
			}
			switch {
			case err != nil:
				c.busy, c.status = false, ""
				c.report(s, &nativeui.ActionError{Code: "unknown", Message: "The outcome is unconfirmed. It was not retried; check what was saved."})
			case code == "validation" || code == "stale":
				// Ask again, with the reason and the person's choices.
				c.present(s, values, presentation, id, reply.Error.Message, selected)
			case code != "" && code != "unknown" && code != "internal" && code != "pending":
				c.busy, c.status = false, ""
				c.report(s, reply.Error)
			default:
				c.complete(request, "", s, 1, values, "", nil, false)
			}
		})
	})
}

// apply follows an action's result from session s.
func (c *Controller) apply(response nativeui.Response, s *session) {
	level := slices.Index(c.stack, s)
	if level < 0 {
		c.reload(nil)
		return
	}
	navigation := response.Navigation
	switch {
	case navigation != nil && (navigation.Kind == "push" || navigation.Kind == "sheet"):
		route := navigation.Route
		if route == "" && response.Screen != nil {
			route = response.Screen.Route
		}
		if route == "" {
			c.reload(nil)
			return
		}
		// A sheet opens over the window and leaves its screens alone.
		if navigation.Kind == "sheet" && c.sheetAt < 0 {
			announced := c.status
			c.begin("Opening…")
			c.open(route, nil, func(fresh *session) {
				if !slices.Contains(c.stack, s) {
					c.closeSession(fresh)
					c.finish(announced)
					return
				}
				c.sheetAt = len(c.stack)
				c.stack = append(c.stack, fresh)
				c.cancelSpeechIfInactive()
				c.finish(announced)
			}, c.openFailed)
			return
		}
		// The new screen replaces whatever is open above s, which may
		// have changes to keep or discard first.
		serial := s.serial
		announced := c.status
		c.leaveFrom(level+1, func() {
			c.begin("Opening…")
			c.open(route, nil, func(fresh *session) {
				fresh.row, fresh.destination = rowFor(s, route, ""), route
				fresh.rowID = sectionRowID(s, fresh.row)
				c.replaceAbove(level, serial, fresh)
				c.finish(announced)
			}, c.openFailed)
		}, c.changed)
	case navigation != nil && (navigation.Kind == "pop" || navigation.Kind == "dismiss") &&
		c.sheetAt >= 0 && level >= c.sheetAt && (navigation.Kind == "dismiss" || level == c.sheetAt):
		// Dismissing the sheet, or popping its first screen, closes it.
		announced := c.status
		var saved string
		if response.Saved != nil {
			saved = response.Saved.Route
		}
		c.endSheet(func() {
			c.status = announced
			// savedLevel may close a clean detail to make room, so it
			// runs only when there is a saved screen to show, beside a
			// list in a wide window.
			level := -1
			if saved != "" && c.wide {
				level = c.savedLevel()
			}
			c.reloadShowing(saved, level)
		})
	case navigation != nil && (navigation.Kind == "pop" || navigation.Kind == "dismiss"):
		target := level - 1
		if navigation.Route != "" {
			for i := level - 1; i >= 0; i-- {
				if c.stack[i].screen.Route == navigation.Route {
					target = i
					break
				}
			}
		}
		if target < 0 {
			c.reload(nil)
			return
		}
		// Screens above s, such as a form beside the list that popped,
		// close too, so their unsaved changes are kept or discarded first.
		announced := c.status
		c.leaveFrom(level+1, func() {
			if slices.Index(c.stack, s) != level || c.at(target) == nil {
				c.changed()
				return
			}
			c.status = announced
			c.closeFrom(target + 1)
			// Beside a list, a saved item stays open as the item it now
			// is, with its row selected. The list is checked once it is
			// read again: the first item saved gives an empty list a row.
			if saved := response.Saved; saved != nil && c.sheetAt < 0 && (c.stack[target].screen.List != nil || c.stack[target].screen.Table != nil) {
				c.reloadShowing(saved.Route, target)
				return
			}
			c.reload(nil)
		}, c.changed)
	default:
		if response.Screen != nil && !s.isForm() {
			s.screen = *response.Screen
			s.media = c.renderer.mapMedia(s.screen)
		}
		c.reload(nil)
	}
}

// reloadShowing reads the screens on view again and, beside a list at
// level, opens saved as the item it now is, with its row selected.
func (c *Controller) reloadShowing(saved string, level int) {
	if saved == "" || !c.wide || level < 0 {
		c.reload(nil)
		return
	}
	c.reload(func() {
		parent := c.at(level)
		if parent == nil || level != c.mainLen()-1 || !c.navigable(parent.screen) {
			c.finish(c.status)
			return
		}
		serial := parent.serial
		c.begin(c.status)
		c.open(saved, nil, func(fresh *session) {
			fresh.row, fresh.destination = rowFor(parent, saved, ""), saved
			fresh.rowID = sectionRowID(parent, fresh.row)
			// In a list with multiple selection, one picked row is the
			// row that is open, as picking one opens it. Several picked
			// rows stay picked.
			if list := parent.screen.List; list != nil && list.Selection != nil && fresh.row >= 0 && len(parent.picked) <= 1 {
				parent.picked = []string{list.OrderedRows()[fresh.row].ID}
			}
			if table := parent.screen.Table; table != nil {
				match := func(row nativeui.TableRow) bool { return !row.Disabled && row.Destination == saved }
				at := slices.IndexFunc(table.Rows, func(row nativeui.TableRow) bool {
					return match(row) && slices.Contains(parent.picked, row.ID)
				})
				if at < 0 {
					at = slices.IndexFunc(table.Rows, match)
				}
				if at >= 0 {
					fresh.rowID = table.Rows[at].ID
					parent.picked = []string{fresh.rowID}
				}
			}
			c.replaceAbove(level, serial, fresh)
			c.finish(c.status)
		}, c.openFailed)
	})
}

// savedLevel is where a saved item opens after a sheet closes: the list
// at the top of the window. A list with a screen open beside it counts
// only when that screen has no unsaved changes, which closing it would
// lose.
func (c *Controller) savedLevel() int {
	n := c.mainLen()
	switch {
	case n >= 1 && c.navigable(c.stack[n-1].screen):
		return n - 1
	case n >= 2 && c.navigable(c.stack[n-2].screen) && !c.stack[n-1].dirty():
		c.closeFrom(n - 1)
		return n - 2
	}
	return -1
}

// endSheet leaves the sheet's screens, closes the sheet and runs then. A
// person who keeps editing stays in the sheet.
func (c *Controller) endSheet(then func()) {
	at := c.sheetAt
	if at < 0 {
		then()
		return
	}
	c.leaveFrom(at, func() {
		if c.sheetAt != at {
			c.changed()
			return
		}
		c.closeFrom(at)
		then()
	}, c.changed)
}

// CloseSheet closes the sheet: its Cancel or Close button, or Escape.
func (c *Controller) CloseSheet() {
	at := c.sheetAt
	if at < 0 || c.asking {
		return
	}
	if c.ocr != nil {
		c.waiting = c.CloseSheet
		c.CancelTextRecognition()
		return
	}
	if c.streamShare != nil {
		c.waiting = c.CloseSheet
		c.CancelStreamShare()
		return
	}
	if c.speech != nil {
		c.waiting = c.CloseSheet
		c.CancelSpeech()
		return
	}
	if c.settleServiceForClose(c.CloseSheet) {
		return
	}
	if surface, ok := c.surface.(FileCancelSurface); ok && c.filePending {
		if c.fileClose == nil {
			c.fileClose = func() {
				if c.sheetAt == at {
					c.CloseSheet()
				}
			}
			surface.CancelFile()
		}
		return
	}
	if c.busy {
		return
	}
	c.endSheet(c.changed)
}

func (c *Controller) settleServiceForClose(close func()) bool {
	if !c.servicePending || (c.services.CancelPending == nil && !c.serviceAsync) {
		return false
	}
	if c.closeAfterService != nil {
		return true
	}
	c.closeAfterService = close
	c.waiting = nil
	for _, s := range c.stack {
		if retry := s.retryService; retry != nil {
			s.retryService = nil
			retry()
			return true
		}
	}
	if c.services.CancelPending != nil {
		c.services.CancelPending()
	} else {
		c.serviceCancel()
	}
	return true
}

// Search asks for a list's results once typing in its search box pauses.
func (c *Controller) Search(level int, text string) {
	s := c.at(level)
	if s == nil || s.screen.List == nil || s.screen.List.SearchKey == "" {
		return
	}
	if c.cancelSearch != nil {
		c.cancelSearch()
	}
	route, key := s.screen.Route, s.screen.List.SearchKey
	c.cancelSearch = c.surface.After(SearchDelay, func() {
		c.cancelSearch = nil
		// The list may have been read again meanwhile; search the one
		// now at its place.
		if now := c.at(level); now != nil && now.screen.Route == route {
			c.Query(level, key, text)
		}
		c.updateLive()
	})
	// Typing stops watching the list; its results are watched instead.
	c.updateLive()
}

// LoadMore reads a list's next page.
func (c *Controller) LoadMore(level int) {
	s := c.at(level)
	if s == nil || s.screen.List == nil || s.screen.List.Paging == nil || s.screen.List.Paging.Next == "" || s.loading {
		return
	}
	s.loading = true
	c.Query(level, s.screen.List.Paging.Key, s.screen.List.Paging.Next)
}

// Query sets one of a list's query values, a filter, its search or its
// page, and opens the list again with the query. A search or filter
// change starts again from the first page. Only the newest query is
// opened: one set while another is read waits, and replaces any older
// one waiting.
func (c *Controller) Query(level int, key, value string) {
	s := c.at(level)
	if s == nil || s.screen.List == nil || !slices.Contains(queryKeys(s.screen), key) {
		return
	}
	query := maps.Clone(s.pending)
	if query == nil {
		query = queryValues(s.screen, s.screen.Values)
	}
	if query[key] == value && s.pending == nil {
		return
	}
	query[key] = value
	if paging := s.screen.List.Paging; paging != nil && key != paging.Key {
		query[paging.Key] = ""
	}
	s.pending = query
	c.changed()
	c.requery(s)
}

// requery opens list s again with its pending query and puts the new
// instance in its place. While busy it waits for finish.
func (c *Controller) requery(s *session) {
	if c.busy || c.asking || s.pending == nil {
		return
	}
	sent := maps.Clone(s.pending)
	c.begin("")
	c.open(s.screen.Route, sent, func(fresh *session) {
		at := slices.Index(c.stack, s)
		if at < 0 {
			c.closeSession(fresh)
			c.finish("")
			return
		}
		c.adopt(s, fresh)
		if !maps.Equal(sent, s.pending) {
			fresh.pending = s.pending // newer typing, opened next
		}
		c.stack[at] = fresh
		c.closeSession(s)
		c.finish("")
	}, func(message string) {
		s.pending, s.loading = nil, false
		c.finish("")
		c.surface.Alert(message)
	})
}

// adopt carries what the person chose on old over to fresh, the same
// list read again: its place in the parent list, and the selected rows
// that are still there. The screen above, opened from one of fresh's
// rows, finds its row again.
func (c *Controller) adopt(old, fresh *session) {
	if c.keepAwakeOwner == old {
		c.keepAwakeOwner = fresh
	}
	fresh.row, fresh.destination, fresh.rowID, fresh.listKey = old.row, old.destination, old.rowID, old.listKey
	if rowIndex(fresh.screen.List, old.selectedID) >= 0 {
		fresh.selectedID = old.selectedID
	}
	adoptTable(old, fresh)
	if fresh.screen.List != nil && fresh.screen.List.Grid != nil && old.screen.List != nil && old.screen.List.Grid != nil {
		fresh.gridKey, fresh.gridFocus = old.gridKey, old.gridFocus
	}
	if list := fresh.screen.List; list != nil && list.Selection != nil && old.screen.List != nil && old.screen.List.Selection != nil {
		fresh.picked = nil
		for _, row := range list.OrderedRows() {
			if !row.Disabled && slices.Contains(old.picked, row.ID) {
				fresh.picked = append(fresh.picked, row.ID)
			}
		}
		slices.Sort(fresh.picked)
	}
	if at := slices.Index(c.stack, old); at >= 0 {
		if above := c.at(at + 1); above != nil && above.destination != "" {
			above.row = rowFor(fresh, above.destination, above.rowID)
		}
	}
}

func sectionRowID(s *session, index int) string {
	if index >= 0 && s.screen.List != nil && len(s.screen.List.Sections) != 0 {
		return s.screen.List.OrderedRows()[index].ID
	}
	return ""
}

// Select records the rows selected in a list with multiple selection.
// It refuses more than the list's maximum and returns false, so the
// window puts the selection back. Beside a list, one selected row opens
// it; several close the screen beside it, which shows the count.
func (c *Controller) Select(level int, indexes []int) bool {
	s := c.at(level)
	if s == nil || s.screen.List == nil || s.screen.List.Selection == nil {
		return false
	}
	rows := s.screen.List.OrderedRows()
	var ids []string
	for _, i := range indexes {
		if i >= 0 && i < len(rows) && !rows[i].Disabled {
			ids = append(ids, rows[i].ID)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if maximum := s.screen.List.Selection.Maximum; maximum > 0 && len(ids) > maximum {
		c.status = fmt.Sprintf("You can select up to %d items.", maximum)
		c.changed()
		return false
	}
	if slices.Equal(ids, s.picked) {
		return true
	}
	previous := s.picked
	s.picked = ids
	switch {
	case s.screen.List.Grid != nil:
		c.changed()
	// One row opens beside the list. A narrow window or a sheet keeps
	// the list, so more rows can be picked; Enter or a double-click
	// opens one.
	case len(ids) == 1 && c.wide && level < c.mainLen() && rows[slices.IndexFunc(rows, func(r nativeui.Row) bool { return r.ID == ids[0] })].Destination != "":
		c.OpenRow(level, slices.IndexFunc(rows, func(r nativeui.Row) bool { return r.ID == ids[0] }))
	case len(ids) > 1 && level+1 < c.mainLen():
		c.closeBeside(level, s, previous)
	default:
		c.changed()
	}
	return true
}

// closeBeside closes the screen beside list s at level once several of
// its rows are selected. While an action runs it waits, so the screen
// the action belongs to stays open until the reply, and stays open if
// that reply opens a sheet over it.
func (c *Controller) closeBeside(level int, s *session, previous []string) {
	if c.busy {
		c.waiting = func() {
			if c.at(level) == s && len(s.picked) > 1 && c.sheetAt < 0 && level+1 < c.mainLen() {
				c.closeBeside(level, s, previous)
			}
		}
		c.changed()
		return
	}
	c.leaveFrom(level+1, func() {
		c.closeFrom(level + 1)
		c.changed()
	}, func() {
		s.picked = previous
		c.changed()
	})
}

// reload reads the screens on view again, since an action or a closed
// screen may have changed their data. Forms keep their buffers and refresh
// presentation data when supported. Other screens open again with their
// values. When set, then runs even when a read fails and must call finish.
func (c *Controller) reload(then func()) {
	var stale []*session
	n := c.mainLen()
	for _, s := range c.stack[max(0, n-2):n] {
		if !s.isForm() || c.renderer.MediaComponent != "" || s.screen.Progress != nil {
			stale = append(stale, s)
		}
	}
	if top := c.stack[len(c.stack)-1]; c.sheetAt >= 0 && (!top.isForm() || c.renderer.MediaComponent != "" || top.screen.Progress != nil) {
		stale = append(stale, top)
	}
	status := c.status
	var next func(i int)
	next = func(i int) {
		if i == len(stale) {
			if then != nil {
				then() // it ends the request itself
				return
			}
			c.finish(status)
			return
		}
		old := stale[i]
		if old.isForm() {
			c.refreshMedia(old, func() { next(i + 1) })
			return
		}
		// A view refreshes in place when the runtime can send a patch,
		// keeping the instance and the pane's key.
		if c.viewPatchable(old) {
			c.refreshView(old, func(ok bool) {
				if ok {
					next(i + 1)
				} else {
					c.reopen(old, func() { next(i + 1) })
				}
			})
			return
		}
		c.reopen(old, func() { next(i + 1) })
	}
	c.begin(status)
	next(0)
}

// reopen opens the screen of old again with its values and puts the new
// instance in its place, then runs then, also when the read fails.
func (c *Controller) reopen(old *session, then func()) {
	// A list is read again with its query and page; its selection
	// is kept here and carried over.
	values := old.screen.Values
	if old.screen.List != nil || old.screen.Table != nil {
		values = queryValues(old.screen, values)
	}
	c.open(old.screen.Route, values, func(fresh *session) {
		if at := slices.Index(c.stack, old); at >= 0 {
			c.adopt(old, fresh)
			if old.screen.RichText != nil && fresh.screen.RichText != nil ||
				old.screen.Progress != nil && fresh.screen.Progress != nil {
				fresh.paneSerial = old.paneSerial
			}
			fresh.pending = old.pending
			c.stack[at] = fresh
			c.closeSession(old)
		} else {
			c.closeSession(fresh)
		}
		then()
	}, func(string) { then() })
}

// leaveFrom leaves every session from level up, top first, then calls
// proceed. cancelled runs if one of them stays.
func (c *Controller) leaveFrom(level int, proceed, cancelled func()) {
	var next func(i int)
	next = func(i int) {
		if i < max(level, 0) {
			proceed()
			return
		}
		c.leave(c.stack[i], func() { next(i - 1) }, cancelled)
	}
	next(len(c.stack) - 1)
}

// leave asks the runtime whether s may close and runs proceed when it may:
// at once without unsaved changes, or after the person keeps or discards
// them. cancelled runs when they keep editing or leaving is refused.
func (c *Controller) leave(s *session, proceed, cancelled func()) {
	if s == nil || (!s.dirty() && !s.unresolvedSave()) {
		proceed()
		return
	}
	if c.busy {
		cancelled()
		return
	}
	cancelled = c.staying(cancelled)
	s.stopCheckpoint()
	s.revision++
	sent := s.revision
	c.begin("")
	c.send(s, "leave", nil, func(reply nativeui.Reply, err error) {
		c.busy = false
		if s.revision != sent {
			c.typedSince(s, cancelled)
			return
		}
		if message := replyFailure(reply, err, "Couldn't check the draft."); message != "" || reply.Editor == nil {
			c.notify(s, firstNonEmpty(message, "Couldn't check the draft."))
			cancelled()
			return
		}
		s.editor, s.changed = reply.Editor, false
		if reply.Editor.Pending || reply.Editor.Unknown {
			c.notify(s, firstNonEmpty(reply.Editor.Message, "Wait for the save to finish before leaving."))
			cancelled()
			return
		}
		if reply.Editor.CanLeave {
			proceed()
			c.flushQueries()
			return
		}
		c.changed()
		c.asking = true
		c.surface.Ask(leavePrompt(s.screen.Form), func(choice string) {
			c.asking = false
			if choice != "keep" && choice != "discard" {
				cancelled()
				return
			}
			c.choose(s, choice, proceed, cancelled)
		})
	})
}

func (c *Controller) choose(s *session, choice string, proceed, cancelled func()) {
	cancelled = c.staying(cancelled)
	s.revision++
	sent := s.revision
	c.begin("")
	c.send(s, "leave", func(command *nativeui.Command) { command.Choice = choice }, func(reply nativeui.Reply, err error) {
		c.busy = false
		if s.revision != sent {
			c.typedSince(s, cancelled)
			return
		}
		editor := reply.Editor
		if message := replyFailure(reply, err, ""); message != "" || editor == nil || !editor.CanLeave || editor.Pending || editor.Unknown {
			c.notify(s, firstNonEmpty(message, "The draft could not be kept. Save it or try again."))
			cancelled()
			return
		}
		s.editor = editor
		proceed()
		c.flushQueries()
	})
}

// staying wraps cancelled to also drop a row or tab chosen while the
// leave ran: the person stayed, so it must not open later.
func (c *Controller) staying(cancelled func()) func() {
	return func() {
		c.waiting = nil
		cancelled()
		c.flushQueries()
	}
}

// typedSince stays on form s when it was edited while a leave was in
// flight: the answer was for older text, and closing would lose the newer.
func (c *Controller) typedSince(s *session, cancelled func()) {
	s.changed = true
	c.notify(s, "You kept typing, so this form stayed open.")
	cancelled()
}

// report shows a failed action beside a form's fields, or as an alert.
func (c *Controller) report(s *session, failure *nativeui.ActionError) {
	if s.isForm() && slices.Contains(c.stack, s) {
		s.errors = failure.Fields
		if s.editor != nil && len(s.editor.Fields) > 0 {
			s.errors = s.editor.Fields
		}
		s.message = failure.Message
		s.reported = s.revision
		c.finish("")
		return
	}
	c.finish("")
	c.surface.Alert(failure.Message)
}

// notify shows message under an open form, or as an alert.
func (c *Controller) notify(s *session, message string) {
	if s.isForm() && slices.Contains(c.stack, s) {
		s.message = message
		s.reported = s.revision
		c.changed()
		return
	}
	c.changed()
	c.surface.Alert(message)
}

func (c *Controller) openFailed(message string) {
	c.finish("")
	c.surface.Alert(message)
}

// replaceAbove puts fresh above level, closing what was there, if the
// screen at level is still the one with serial.
func (c *Controller) replaceAbove(level, serial int, fresh *session) {
	if c.at(level) == nil || c.stack[level].serial != serial {
		c.closeSession(fresh)
		return
	}
	c.closeFrom(level + 1)
	c.stack = append(c.stack, fresh)
}

// closeFrom closes the sessions from level up and drops them.
func (c *Controller) closeFrom(level int) {
	if c.sheetAt >= 0 && level <= c.sheetAt {
		c.sheetAt = -1
	}
	for _, s := range c.stack[level:] {
		c.closeSession(s)
	}
	c.stack = c.stack[:level]
}

func (c *Controller) closeSession(s *session) {
	if s.closed {
		return
	}
	s.closed = true
	s.secure = nil
	if c.keepAwakeOwner == s {
		c.ReleaseKeepAwake()
	}
	if c.ocr != nil && c.ocr.owner == s {
		c.busy, c.servicePending = false, false
		c.stopTextRecognition()
	}
	if c.streamShare != nil && c.streamShare.owner == s {
		c.busy, c.servicePending = false, false
		c.stopStreamShare()
	}
	if c.serviceOwner == s {
		c.cancelService()
		c.busy, c.servicePending = false, false
	}
	if c.speech != nil && c.speech.owner == s {
		c.busy, c.servicePending = false, false
		c.stopSpeech()
	}
	s.stopCheckpoint()
	c.send(s, "close", nil, func(nativeui.Reply, error) {})
}

// open opens an instance of route. A failure goes to failed as a message.
func (c *Controller) open(route string, values map[string]string, done func(*session), failed func(string)) {
	command := nativeui.Command{Kind: "open", Route: route, Values: maps.Clone(values)}
	if viewport := c.reportedViewport(c.renderer.Capabilities); viewport != nil && c.connection != "" {
		command.Viewport = viewport
		c.sentViewport = *viewport
	}
	c.command(command, func(reply nativeui.Reply, err error) {
		if message := replyFailure(reply, err, "Couldn't open this screen."); message != "" {
			failed(message)
			return
		}
		if reply.Instance == "" || reply.Screen == nil {
			failed("Couldn't open this screen.")
			return
		}
		c.serial++
		c.opened++
		fresh := &session{instance: reply.Instance, screen: *reply.Screen, media: c.renderer.mapMedia(*reply.Screen), editor: reply.Editor,
			values: initialValues(*reply.Screen, reply.Editor), serial: c.serial, paneSerial: c.serial, listKey: c.serial, gridKey: c.serial, row: -1, opened: c.opened}
		if live := reply.Screen.Live; live != nil {
			fresh.dataVersion = firstNonEmpty(reply.DataVersion, live.Version)
		}
		if reply.Screen.View != nil && reply.ViewRevision != 0 {
			fresh.viewRevision, fresh.viewBase = reply.ViewRevision, reply.Screen.View
		}
		fresh.picked = initialSelection(*reply.Screen)
		fresh.tableOrder = initialTableOrder(*reply.Screen)
		done(fresh)
	})
}

// send sends a command for session s with its current buffer. change
// adds the command's own fields.
func (c *Controller) send(s *session, kind string, change func(*nativeui.Command), done func(nativeui.Reply, error)) {
	command := nativeui.Command{Kind: kind, Instance: s.instance, Revision: s.revision, Values: maps.Clone(s.values)}
	if change != nil {
		change(&command)
	}
	c.command(command, done)
}

// command sends one runtime command off the window's thread and hands its
// reply to done on it. Commands run one at a time, in the order sent.
func (c *Controller) command(command nativeui.Command, done func(nativeui.Reply, error)) {
	command.Version = nativeui.ProtocolVersion
	command.Connection = c.connection
	ticket := c.tickets
	c.tickets++
	c.run(func() func() {
		c.order.Lock()
		for c.serving != ticket {
			c.turn.Wait()
		}
		c.order.Unlock()
		defer func() {
			c.order.Lock()
			c.serving++
			c.turn.Broadcast()
			c.order.Unlock()
		}()
		reply, err := call(c.app, command)
		if command.Kind == "hello" && err == nil && reply.Error == nil {
			c.connected = reply.Connection
		}
		return func() { done(reply, err) }
	})
}

func call(app App, command nativeui.Command) (nativeui.Reply, error) {
	payload, err := json.Marshal(command)
	if err != nil {
		return nativeui.Reply{}, err
	}
	encoded, err := app.Command(string(payload))
	if err != nil {
		return nativeui.Reply{}, err
	}
	var reply nativeui.Reply
	if err := json.Unmarshal([]byte(encoded), &reply); err != nil {
		return nativeui.Reply{}, fmt.Errorf("the app's reply is not valid: %w", err)
	}
	if reply.Version != nativeui.ProtocolVersion {
		return nativeui.Reply{}, fmt.Errorf("the app replied with protocol version %d; this window reads version %d", reply.Version, nativeui.ProtocolVersion)
	}
	return reply, nil
}

// replyFailure is the message for a failed call or an error reply, or "".
func replyFailure(reply nativeui.Reply, err error, fallback string) string {
	switch {
	case err != nil:
		return err.Error()
	case reply.Error != nil:
		return firstNonEmpty(reply.Error.Message, fallback)
	}
	return ""
}

// begin marks a request in flight.
func (c *Controller) begin(status string) {
	c.busy, c.status = true, status
	c.changed()
}

// finish ends the request in flight, shows status, and runs the row or
// tab chosen meanwhile.
func (c *Controller) finish(status string) {
	c.busy, c.status = false, status
	c.changed()
	if close := c.closeAfterService; close != nil && !c.servicePending {
		c.closeAfterService = nil
		c.waiting = nil
		close()
		return
	}
	if close := c.fileClose; close != nil && !c.filePending {
		c.fileClose, c.waiting = nil, nil
		close()
		return
	}
	if next := c.waiting; next != nil {
		c.waiting = nil
		next()
	}
	c.flushQueries()
}

// flushQueries opens the queries set while busy or asking.
func (c *Controller) flushQueries() {
	for _, s := range c.stack {
		if c.busy || c.asking {
			break
		}
		if s.pending != nil {
			c.requery(s)
		}
	}
}

func requestID() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
