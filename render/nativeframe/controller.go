package nativeframe

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"time"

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
