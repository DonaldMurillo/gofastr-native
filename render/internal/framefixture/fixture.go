// Package framefixture is a small nativeui app for the desktop renderers'
// tests. It runs on the real runtime.
package framefixture

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Fixture is a small nativeui app: a tabbed list of notes, a note editor
// with a draft and a details group, a settings screen with a form that has
// no draft, a screen needing a capability this renderer lacks, and a list
// that declares Live, whose data and watches the test controls. It runs
// on the real runtime, with drafts in the data directory Start receives.
type Fixture struct {
	app     *nativeui.App
	runtime *nativeui.Runtime
	Started bool
	Stopped bool
	Applied map[string]string
	// Queries are the values each /rows open received; Counted is the
	// selection Count received; Answers are presentation results.
	Queries []map[string]string
	Counted string
	Answers []nativeui.PresentationResult
	Saved   []map[string]string
	Notes   map[string]string // id to title
	Order   []string
	Next    int
	// NoArchived leaves the disabled Archived row out of the notes list,
	// so a list without notes has no rows.
	NoArchived bool
	// Sections groups the Notes rows and enables a row action that reverses
	// their order.
	Sections   bool
	RowApplied string
	// OldTag adds Old to a note's tags. RetiredOldTag disables it, so a
	// draft kept with Old reopens on an option that can no longer be
	// chosen.
	OldTag, RetiredOldTag bool
	// First, when set, is the route the app opens first instead of /.
	First string
	// AppMenu supplies menu groups for the fixture's tabbed screens.
	AppMenu func(nativeui.Screen) []nativeui.MenuGroup
	// NotificationAreaMenu supplies notification-area actions for tabbed screens.
	NotificationAreaMenu func(nativeui.Screen) []nativeui.MenuEntry

	// live guards the /live list's rows, data version and watch, which
	// the runtime reads on its own goroutines.
	live        sync.Mutex
	liveRows    []string
	liveVersion string
	liveWatch   func(ctx context.Context, version string) (string, error)
	watches     []string
	progress    atomic.Int32
}

var fixtureTabs = []nativeui.Tab{
	{ID: "notes", Label: "Notes", Route: "/", Icon: nativeui.IconNotes},
	{ID: "settings", Label: "Settings", Route: "/settings", Icon: nativeui.IconSettings},
	{ID: "rows", Label: "Rows", Route: "/rows"},
}

// New returns the fixture app; t fails if it does not build.
func New(t testing.TB) *Fixture {
	t.Helper()
	f := &Fixture{Notes: map[string]string{"1": "Groceries", "2": "Trip"}, Order: []string{"1", "2"}, Next: 10,
		liveRows: []string{"Alpha", "Beta"}, liveVersion: "v1"}
	tabbed := func(active string, screen nativeui.Screen) nativeui.Screen {
		screen.Tabs, screen.ActiveTab = fixtureTabs, active
		if f.AppMenu != nil {
			screen.AppMenu = f.AppMenu(screen)
		}
		if f.NotificationAreaMenu != nil {
			screen.NotificationAreaMenu = f.NotificationAreaMenu(screen)
		}
		return screen
	}
	grid := gridRoute(f)
	app, err := nativeui.New("/",
		grid,
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			rows := []nativeui.Row{}
			for _, id := range f.Order {
				row := nativeui.Row{ID: id, Title: f.Notes[id], Subtitle: "Body", Destination: "/notes/" + id}
				if id == "1" {
					row.Metadata = "Pinned"
				}
				rows = append(rows, row)
			}
			if !f.NoArchived {
				rows = append(rows, nativeui.Row{ID: "x", Title: "Archived", Disabled: true, Destination: "/notes/x"})
			}
			list := &nativeui.List{Header: "All notes", Footer: fmt.Sprintf("%d notes", len(f.Order)), Rows: rows}
			if f.Sections {
				for i := range rows {
					rows[i].TrailingActions = []nativeui.RowAction{{ID: "reverse", Label: "Reverse"}}
				}
				first := min(1, len(rows))
				list.Rows = nil
				list.Sections = []nativeui.ListSection{
					{ID: "first", Header: "First", Rows: rows[:first]},
					{ID: "rest", Header: "Rest", Rows: rows[first:]},
				}
			}
			return tabbed("notes", nativeui.Screen{Title: "Notes", Prompt: "On this device", LargeTitle: true,
				Actions: []nativeui.Action{
					{ID: "new", Label: "New note", Icon: nativeui.IconCompose, Shortcut: "Ctrl+N"},
					{ID: "about", Label: "About", Icon: nativeui.IconInfo},
					{ID: "share", Label: "Share list", Shortcut: "Ctrl+S"},
					{ID: "broken", Label: "Fail"},
				},
				List: list}), nil
		}, Actions: map[string]nativeui.Handle{
			"reverse": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				f.RowApplied = request.Values["row"]
				slices.Reverse(f.Order)
				return nativeui.Result{}, nil
			},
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
			title, ok := f.Notes[id]
			if !ok && id != "new" {
				return nativeui.Screen{}, errors.New("no such note")
			}
			tags := []nativeui.Option{{Value: "", Label: "No tag"}, {Value: "work", Label: "Work"}}
			if f.OldTag {
				tags = append(tags, nativeui.Option{Value: "old", Label: "Old", Disabled: f.RetiredOldTag})
			}
			return tabbed("notes", nativeui.Screen{Title: "Note",
				Actions: []nativeui.Action{{ID: "save", Label: "Done", Primary: true, Commit: true, Shortcut: "Ctrl+S"}, {ID: "copy", Label: "Copy"}, {ID: "top", Label: "Move to top"}},
				Form: &nativeui.Form{Style: "document", DetailsTitle: "Note details", Status: "Saved on this device", Fields: []nativeui.Field{
					{Key: "title", Label: "Title", Value: title, Kind: "text", Style: "title", Placeholder: "Title", Required: true},
					{Key: "body", Label: "Note", Value: "first\nsecond", Kind: "multiline", Placeholder: "Start writing"},
					{Key: "pinned", Label: "Pinned", Value: "false", Kind: "toggle", Style: "detail"},
					{Key: "tag", Label: "Tag", Value: "work", Kind: "select", Style: "detail", Options: tags},
					{Key: "day", Label: "Reminder date", Value: "", Kind: "date", Style: "detail"},
					{Key: "hour", Label: "Reminder time", Value: "", Kind: "time", Style: "detail"},
				}, Draft: &nativeui.Draft{Key: "Fixture.note." + id, Changed: "Unsaved changes, draft kept", Restored: "Draft restored",
					Title: "Keep this draft?", Message: "Your note has unsaved changes.", KeepEditing: "Keep Editing", KeepDraft: "Keep Draft", Discard: "Discard"}}}), nil
		}, Actions: map[string]nativeui.Handle{
			"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				title := strings.TrimSpace(request.Values["title"])
				if len(title) < 2 {
					return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Check the highlighted field.", Fields: map[string]string{"title": "Use at least two characters."}}
				}
				id := request.Params["id"]
				if id == "new" {
					id = fmt.Sprint(f.Next)
					f.Next++
					f.Order = append(f.Order, id)
				}
				f.Notes[id] = title
				f.Saved = append(f.Saved, request.Values)
				return nativeui.Result{Announcement: "Note saved", Navigation: &nativeui.Navigation{Kind: "pop"},
					Saved: &nativeui.SavedState{Route: "/notes/" + id, Values: request.Values, DraftKey: "Fixture.note." + id}}, nil
			},
			"copy": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Copied"}, nil
			},
			// top moves the note to the top of the list, so the list's
			// rows change order when it is read again.
			"top": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				id := request.Params["id"]
				f.Order = append([]string{id}, slices.DeleteFunc(slices.Clone(f.Order), func(other string) bool { return other == id })...)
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
				f.Applied = request.Values
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
			},
		}},
		// /archive is a list below a tab's root: its rows open notes, and
		// its Done pops back to Settings.
		nativeui.Route{Path: "/archive", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			rows := []nativeui.Row{}
			for _, id := range f.Order {
				rows = append(rows, nativeui.Row{ID: id, Title: f.Notes[id], Destination: "/notes/" + id})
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
			f.Queries = append(f.Queries, maps.Clone(request.Values))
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
				Actions: []nativeui.Action{{ID: "count", Label: "Count", Shortcut: "Ctrl+S"}, {ID: "ask", Label: "Delete"}, {ID: "pick", Label: "Colors"}, {ID: "sheet", Label: "Open sheet", Shortcut: "Ctrl+Shift+S"}},
				List: &nativeui.List{SearchKey: "q", SearchPlaceholder: "Search rows",
					Filters:   []nativeui.Field{{Key: "parity", Label: "Show", Kind: "select", Value: parity, Options: []nativeui.Option{{Value: "", Label: "All rows"}, {Value: "even", Label: "Even rows"}}}},
					Paging:    &nativeui.Paging{Key: "page", Next: next, Label: "Load more"},
					Selection: &nativeui.Selection{Key: "picked", Selected: []string{}, Maximum: 2}, Rows: rows}}), nil
		}, Actions: map[string]nativeui.Handle{
			"count": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				f.Counted = request.Values["picked"]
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
				f.Answers = append(f.Answers, result)
				return nativeui.Result{Announcement: "Deleted"}, nil
			},
			"colors": func(_ context.Context, _ nativeui.Request, result nativeui.PresentationResult) (nativeui.Result, error) {
				f.Answers = append(f.Answers, result)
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
				Actions: []nativeui.Action{{ID: "next", Label: "Next"}, {ID: "list", Label: "Rows"}, {ID: "save", Label: "Save as row 2", Commit: true}, {ID: "done", Label: "Create", Primary: true, Commit: true, Shortcut: "Ctrl+S"}},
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
					Saved: &nativeui.SavedState{Route: "/row/r2", Values: request.Values, DraftKey: "Fixture.sheet"}}, nil
			},
			"done": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				f.Applied = request.Values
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
		nativeui.Route{Path: "/progress", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			value := f.progress.Load()
			screen := nativeui.Screen{Title: "Copy files", Progress: &nativeui.Progress{Label: "Files copied", Value: value, Max: 8},
				Live: &nativeui.Live{Version: strconv.Itoa(int(value))}, Actions: []nativeui.Action{{ID: "advance", Label: "Advance", Primary: true}}}
			if request.Values["form"] == "yes" {
				screen.Form = &nativeui.Form{Fields: []nativeui.Field{{Key: "folder", Kind: "text", Label: "Folder"}}}
			}
			return screen, nil
		}, Watch: func(context.Context, nativeui.Request, string) (string, error) {
			return strconv.Itoa(int(f.progress.Load())), nil
		}, Actions: map[string]nativeui.Handle{"advance": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			f.progress.Add(1)
			return nativeui.Result{}, nil
		}}},
		// /live is a list that declares Live: a search, rows that open
		// /row/{id}, an action that opens a sheet and one that pushes a
		// form. SetLive changes its rows and data version; Watch decides
		// what a watch answers.
		nativeui.Route{Path: "/live", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			f.live.Lock()
			titles, version := slices.Clone(f.liveRows), f.liveVersion
			f.live.Unlock()
			query := request.Values["q"]
			rows := []nativeui.Row{}
			for _, title := range titles {
				if strings.Contains(title, query) {
					rows = append(rows, nativeui.Row{ID: title, Title: title, Destination: "/row/" + title})
				}
			}
			return nativeui.Screen{Title: "Live", Values: map[string]string{"q": query}, Live: &nativeui.Live{Version: version},
				Actions: []nativeui.Action{{ID: "sheet", Label: "Open sheet"}, {ID: "rename", Label: "Rename"}},
				List:    &nativeui.List{SearchKey: "q", Rows: rows}}, nil
		}, Watch: func(ctx context.Context, _ nativeui.Request, version string) (string, error) {
			f.live.Lock()
			f.watches = append(f.watches, version)
			watch, current := f.liveWatch, f.liveVersion
			f.live.Unlock()
			if watch != nil {
				return watch(ctx, version)
			}
			return current, nil
		}, Actions: map[string]nativeui.Handle{
			"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
			},
			"rename": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "push", Route: "/settings/name"}}, nil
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

func gridRoute(f *Fixture) nativeui.Route {
	var mu sync.Mutex
	reversed := false
	return nativeui.Route{Path: "/grid/{mode}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		rows := []nativeui.Row{
			{ID: "alpha", Title: "Alpha & Sons", Subtitle: "First tile", Destination: "/row/r1"},
			{ID: "locked", Title: "Locked tile", Disabled: true},
			{ID: "beta", Title: "Beta", Destination: "/row/r1"},
			{ID: "gamma", Title: "Gamma", Destination: "/row/r2"},
			{ID: "delta", Title: "Delta"},
			{ID: "epsilon", Title: "Epsilon"},
		}
		columns := 4
		mu.Lock()
		if reversed {
			slices.Reverse(rows)
			columns = 3
		}
		mu.Unlock()
		list := &nativeui.List{Grid: &nativeui.GridLayout{Columns: columns}, Rows: rows}
		if request.Params["mode"] == "pick" {
			list.Selection = &nativeui.Selection{Key: "picked", Maximum: 2}
		} else {
			for i := range rows {
				rows[i].Disabled = rows[i].Disabled || rows[i].Destination == ""
			}
		}
		return nativeui.Screen{Title: "Grid fixture", List: list, Actions: []nativeui.Action{
			{ID: "reflow", Label: "Reflow", Primary: true},
			{ID: "gridCount", Label: "Count"},
		}}, nil
	}, Actions: map[string]nativeui.Handle{
		"reflow": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			mu.Lock()
			reversed = !reversed
			mu.Unlock()
			return nativeui.Result{}, nil
		},
		"gridCount": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			f.Counted = request.Values["picked"]
			return nativeui.Result{}, nil
		},
	}}
}

// Start opens the runtime with drafts kept under dataDir, as the Notes
// example does, so a second Fixture on the same directory restores them.
func (f *Fixture) Start(dataDir string) error {
	drafts, err := behavior.NewFileDraftStore(filepath.Join(dataDir, "drafts"))
	if err != nil {
		return err
	}
	f.runtime, err = nativeui.NewRuntime(f.app, nativeui.RuntimeOptions{Drafts: drafts})
	f.Started = err == nil
	return err
}

// Stop records that the app was stopped.
func (f *Fixture) Stop() error { f.Stopped = true; return nil }

// Root is the app's first route: First, or /.
func (f *Fixture) Root() string {
	if f.First != "" {
		return f.First
	}
	return f.app.Root()
}

// SetLive gives the /live list new rows under a new data version. A
// watch that has not answered yet sees it the next time it is asked.
func (f *Fixture) SetLive(version string, rows ...string) {
	f.live.Lock()
	defer f.live.Unlock()
	f.liveVersion, f.liveRows = version, rows
}

// SetProgress changes what the /progress screen's next watch reads.
func (f *Fixture) SetProgress(value int32) { f.progress.Store(value) }

// Watch makes /live's watches call watch with the version the window
// has; nil answers at once with the current version.
func (f *Fixture) Watch(watch func(ctx context.Context, version string) (string, error)) {
	f.live.Lock()
	defer f.live.Unlock()
	f.liveWatch = watch
}

// Watches are the data versions /live's watches were asked about, in
// order.
func (f *Fixture) Watches() []string {
	f.live.Lock()
	defer f.live.Unlock()
	return slices.Clone(f.watches)
}

// Command runs one command of the runtime's protocol.
func (f *Fixture) Command(payload string) (string, error) {
	return f.runtime.CommandJSON(context.Background(), payload)
}

// Handle runs one command directly against the in-process runtime without JSON marshaling.
func (f *Fixture) Handle(ctx context.Context, command nativeui.Command) nativeui.Reply {
	return f.runtime.Handle(ctx, command)
}
