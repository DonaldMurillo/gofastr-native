package windows

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// fixture is a small nativeui app: a tabbed list of notes, a note editor
// with a draft and a details group, a settings screen with a form that has
// no draft, and a screen needing a capability this renderer lacks. It runs
// on the real runtime, with drafts in the data directory Start receives.
type fixture struct {
	app     *nativeui.App
	runtime *nativeui.Runtime
	started bool
	stopped bool
	applied map[string]string
	// queries are the values each /rows open received; counted is the
	// selection Count received; answers are presentation results.
	queries []map[string]string
	counted string
	answers []nativeui.PresentationResult
	saved   []map[string]string
	notes   map[string]string // id to title
	order   []string
	next    int
}

var fixtureTabs = []nativeui.Tab{
	{ID: "notes", Label: "Notes", Route: "/", Icon: nativeui.IconNotes},
	{ID: "settings", Label: "Settings", Route: "/settings", Icon: nativeui.IconSettings},
	{ID: "rows", Label: "Rows", Route: "/rows"},
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{notes: map[string]string{"1": "Groceries", "2": "Trip"}, order: []string{"1", "2"}, next: 10}
	tabbed := func(active string, screen nativeui.Screen) nativeui.Screen {
		screen.Tabs, screen.ActiveTab = fixtureTabs, active
		return screen
	}
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			rows := []nativeui.Row{}
			for _, id := range f.order {
				row := nativeui.Row{ID: id, Title: f.notes[id], Subtitle: "Body", Destination: "/notes/" + id}
				if id == "1" {
					row.Metadata = "Pinned"
				}
				rows = append(rows, row)
			}
			rows = append(rows, nativeui.Row{ID: "x", Title: "Archived", Disabled: true, Destination: "/notes/x"})
			return tabbed("notes", nativeui.Screen{Title: "Notes", Prompt: "On this device", LargeTitle: true,
				Actions: []nativeui.Action{
					{ID: "new", Label: "New note", Icon: nativeui.IconCompose},
					{ID: "about", Label: "About", Icon: nativeui.IconInfo},
					{ID: "share", Label: "Share list"},
					{ID: "broken", Label: "Fail"},
				},
				List: &nativeui.List{Header: "All notes", Footer: fmt.Sprintf("%d notes", len(f.order)), Rows: rows}}), nil
		}, Actions: map[string]nativeui.Handle{
			"new": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/notes/new"}}, nil
			},
			"about": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/needs"}}, nil
			},
			"share": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Share: "two notes"}, nil
			},
			"broken": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: "Could not do that."}
			},
		}},
		nativeui.Route{Path: "/notes/{id}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			id := request.Params["id"]
			title, ok := f.notes[id]
			if !ok && id != "new" {
				return nativeui.Screen{}, errors.New("no such note")
			}
			return tabbed("notes", nativeui.Screen{Title: "Note",
				Actions: []nativeui.Action{{ID: "save", Label: "Done", Primary: true, Commit: true}, {ID: "copy", Label: "Copy"}, {ID: "top", Label: "Move to top"}},
				Form: &nativeui.Form{Style: "document", DetailsTitle: "Note details", Status: "Saved on this device", Fields: []nativeui.Field{
					{Key: "title", Label: "Title", Value: title, Kind: "text", Style: "title", Placeholder: "Title", Required: true},
					{Key: "body", Label: "Note", Value: "first\nsecond", Kind: "multiline", Placeholder: "Start writing"},
					{Key: "pinned", Label: "Pinned", Value: "false", Kind: "toggle", Style: "detail"},
					{Key: "tag", Label: "Tag", Value: "work", Kind: "select", Style: "detail", Options: []nativeui.Option{{Value: "", Label: "No tag"}, {Value: "work", Label: "Work"}}},
					{Key: "day", Label: "Reminder date", Value: "", Kind: "date", Style: "detail"},
					{Key: "hour", Label: "Reminder time", Value: "", Kind: "time", Style: "detail"},
				}, Draft: &nativeui.Draft{Key: "fixture.note." + id, Changed: "Unsaved changes, draft kept", Restored: "Draft restored",
					Title: "Keep this draft?", Message: "Your note has unsaved changes.", KeepEditing: "Keep Editing", KeepDraft: "Keep Draft", Discard: "Discard"}}}), nil
		}, Actions: map[string]nativeui.Handle{
			"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				title := strings.TrimSpace(request.Values["title"])
				if len(title) < 2 {
					return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Check the highlighted field.", Fields: map[string]string{"title": "Use at least two characters."}}
				}
				id := request.Params["id"]
				if id == "new" {
					id = fmt.Sprint(f.next)
					f.next++
					f.order = append(f.order, id)
				}
				f.notes[id] = title
				f.saved = append(f.saved, request.Values)
				return nativeui.Result{Announcement: "Note saved", Navigation: &nativeui.Navigation{Kind: "pop"},
					Saved: &nativeui.SavedState{Route: "/notes/" + id, Values: request.Values, DraftKey: "fixture.note." + id}}, nil
			},
			"copy": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Copied"}, nil
			},
			// top moves the note to the top of the list, so the list's
			// rows change order when it is read again.
			"top": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				id := request.Params["id"]
				f.order = append([]string{id}, slices.DeleteFunc(slices.Clone(f.order), func(other string) bool { return other == id })...)
				return nativeui.Result{Announcement: "Moved to top"}, nil
			},
		}},
		nativeui.Route{Path: "/settings", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return tabbed("settings", nativeui.Screen{Title: "Settings", Text: "Stored on this device.",
				Actions: []nativeui.Action{{ID: "rename", Label: "Rename device"}, {ID: "archive", Label: "Archive"}}}), nil
		}, Actions: map[string]nativeui.Handle{
			"archive": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/archive"}}, nil
			},
			"rename": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/settings/name"}}, nil
			},
		}},
		nativeui.Route{Path: "/settings/name", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return tabbed("settings", nativeui.Screen{Title: "Device name",
				Actions: []nativeui.Action{{ID: "apply", Label: "Apply", Primary: true, Commit: true}},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "name", Label: "Name", Value: "Desk", Kind: "text"},
					{Key: "since", Label: "In use since", Kind: "date", Required: true}}}}), nil
		}, Actions: map[string]nativeui.Handle{
			"apply": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				f.applied = request.Values
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
			},
		}},
		// /archive is a list below a tab's root: its rows open notes, and
		// its Done pops back to Settings.
		nativeui.Route{Path: "/archive", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			rows := []nativeui.Row{}
			for _, id := range f.order {
				rows = append(rows, nativeui.Row{ID: id, Title: f.notes[id], Destination: "/notes/" + id})
			}
			return tabbed("settings", nativeui.Screen{Title: "Archive", Actions: []nativeui.Action{{ID: "done", Label: "Done"}},
				List: &nativeui.List{Rows: rows}}), nil
		}, Actions: map[string]nativeui.Handle{
			"done": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
			},
		}},
		// /rows has a search, a filter, pages of two rows, and selection
		// of up to two rows. Row 5 is disabled.
		nativeui.Route{Path: "/rows", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			query, parity, page := request.Values["q"], request.Values["parity"], request.Values["page"]
			f.queries = append(f.queries, maps.Clone(request.Values))
			var rows []nativeui.Row
			for i := 1; i <= 6; i++ {
				title := fmt.Sprint("Row ", i)
				if !strings.Contains(title, query) || (parity == "even" && i%2 != 0) {
					continue
				}
				rows = append(rows, nativeui.Row{ID: fmt.Sprint("r", i), Title: title, Destination: fmt.Sprint("/row/r", i), Disabled: i == 5})
			}
			shown := 2
			if page != "" {
				shown, _ = strconv.Atoi(page)
			}
			next := ""
			if len(rows) > shown {
				rows, next = rows[:shown], fmt.Sprint(shown+2)
			}
			return tabbed("rows", nativeui.Screen{Title: "Rows", Values: map[string]string{"q": query, "parity": parity, "page": page},
				Actions: []nativeui.Action{{ID: "count", Label: "Count"}, {ID: "ask", Label: "Delete"}, {ID: "pick", Label: "Colors"}, {ID: "sheet", Label: "Open sheet"}},
				List: &nativeui.List{SearchKey: "q", SearchPlaceholder: "Search rows",
					Filters:   []nativeui.Field{{Key: "parity", Label: "Show", Kind: "select", Value: parity, Options: []nativeui.Option{{Value: "", Label: "All rows"}, {Value: "even", Label: "Even rows"}}}},
					Paging:    &nativeui.Paging{Key: "page", Next: next, Label: "Load more"},
					Selection: &nativeui.Selection{Key: "picked", Selected: []string{}, Maximum: 2}, Rows: rows}}), nil
		}, Actions: map[string]nativeui.Handle{
			"count": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				f.counted = request.Values["picked"]
				return nativeui.Result{Announcement: "Counted"}, nil
			},
			"ask": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Presentation: &nativeui.Presentation{ID: "confirm", Kind: nativeui.PresentationConfirmation, Title: "Delete the rows?",
					Choices: []nativeui.PresentationChoice{{ID: "delete", Label: "Delete", Role: "destructive"}, {ID: "keep", Label: "Keep", Role: "cancel"}}, Dismissible: true}}, nil
			},
			"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Presentation: &nativeui.Presentation{ID: "colors", Kind: nativeui.PresentationDialog, Title: "Colors",
					Choices: []nativeui.PresentationChoice{{ID: "ok", Label: "OK"}}, Dismissible: true,
					Selection: &nativeui.Selection{Options: []nativeui.SelectionOption{{ID: "red", Label: "Red"}, {ID: "green", Label: "Green"}, {ID: "gray", Label: "Gray", Detail: "Out of stock", Disabled: true}},
						Selected: []string{}, Multiple: true, Min: 1, Max: 2}}}, nil
			},
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
			},
		}, Presentations: map[string]nativeui.Respond{
			"confirm": func(_ context.Context, _ nativeui.Request, result nativeui.PresentationResult) (nativeui.Result, error) {
				f.answers = append(f.answers, result)
				return nativeui.Result{Announcement: "Deleted"}, nil
			},
			"colors": func(_ context.Context, _ nativeui.Request, result nativeui.PresentationResult) (nativeui.Result, error) {
				f.answers = append(f.answers, result)
				return nativeui.Result{Announcement: "Colors chosen"}, nil
			},
		}},
		nativeui.Route{Path: "/row/{id}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			return tabbed("rows", nativeui.Screen{Title: "Row " + request.Params["id"], Text: "One row.", Actions: []nativeui.Action{{ID: "sheet", Label: "Open sheet"}}}), nil
		}, Actions: map[string]nativeui.Handle{
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
			},
		}},
		// /sheet is a form shown in a sheet. Next pushes a second screen
		// inside the sheet; Done dismisses it.
		nativeui.Route{Path: "/sheet", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "New list",
				Actions: []nativeui.Action{{ID: "next", Label: "Next"}, {ID: "list", Label: "Rows"}, {ID: "save", Label: "Save as row 2", Commit: true}, {ID: "done", Label: "Create", Primary: true, Commit: true}},
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "name", Label: "Name", Kind: "text"}}}}, nil
		}, Actions: map[string]nativeui.Handle{
			"next": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/sheet/more"}}, nil
			},
			"list": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/rows"}}, nil
			},
			"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "dismiss"},
					Saved: &nativeui.SavedState{Route: "/row/r2", Values: request.Values, DraftKey: "fixture.sheet"}}, nil
			},
			"done": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				f.applied = request.Values
				return nativeui.Result{Announcement: "List created", Navigation: &nativeui.Navigation{Kind: "dismiss"}}, nil
			},
		}},
		nativeui.Route{Path: "/sheet/more", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "More", Text: "A second screen in the sheet.",
				Actions: []nativeui.Action{{ID: "back", Label: "Back to the form"}, {ID: "close", Label: "Close all"}}}, nil
		}, Actions: map[string]nativeui.Handle{
			"back": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
			},
			"close": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "dismiss"}}, nil
			},
		}},
		nativeui.Route{Path: "/needs", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Camera", Text: "Point at a code.", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityCamera}}}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	f.app = app
	return f
}

// App returns the functions a generated main package would pass. Start
// opens the runtime with drafts kept under dataDir, as the Notes example
// does, so a second fixture on the same directory restores them.
func (f *fixture) App() App {
	ctx := context.Background()
	return App{
		Name: "Fixture", ID: "dev.example.fixture",
		Start: func(dataDir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dataDir, "drafts"))
			if err != nil {
				return err
			}
			f.runtime, err = nativeui.NewRuntime(f.app, nativeui.RuntimeOptions{Drafts: drafts})
			f.started = err == nil
			return err
		},
		Stop: func() error { f.stopped = true; return nil },
		Root: f.app.Root,
		Command: func(payload string) (string, error) {
			return f.runtime.CommandJSON(ctx, payload)
		},
	}
}

// recorder is a Surface that keeps what the controller asked for. Prompts
// are answered with answer; timers wait for fire.
type recorder struct {
	changes int
	alerts  []string
	prompts []LeavePrompt
	answer  string
	timers  []*fakeTimer
	// presented are the presentations shown; choose answers each one,
	// or cancels with "" when nil.
	// asking runs while a leave prompt is open, as window messages do
	// in its modal loop.
	asking    func()
	presented []PresentView
	choose    func(PresentView) (string, []string)
}

func (r *recorder) Present(view PresentView, answer func(string, []string)) {
	r.presented = append(r.presented, view)
	if r.choose == nil {
		answer("", nil)
		return
	}
	answer(r.choose(view))
}

type fakeTimer struct {
	delay time.Duration
	run   func()
	done  bool
}

func (r *recorder) Changed()             { r.changes++ }
func (r *recorder) Alert(message string) { r.alerts = append(r.alerts, message) }

func (r *recorder) Ask(prompt LeavePrompt, answer func(string)) {
	r.prompts = append(r.prompts, prompt)
	if r.asking != nil {
		r.asking()
	}
	answer(r.answer)
}

func (r *recorder) After(delay time.Duration, run func()) func() {
	timer := &fakeTimer{delay: delay, run: run}
	r.timers = append(r.timers, timer)
	return func() { timer.done = true }
}

// pending counts timers that have neither run nor been cancelled.
func (r *recorder) pending() int {
	n := 0
	for _, timer := range r.timers {
		if !timer.done {
			n++
		}
	}
	return n
}

// fire runs every pending timer.
func (r *recorder) fire() {
	for _, timer := range r.timers {
		if !timer.done {
			timer.done = true
			timer.run()
		}
	}
}

// inline runs backend work at once, on the caller's goroutine.
func inline(work func() func()) { work()() }

var errStart = errors.New("disk full")
