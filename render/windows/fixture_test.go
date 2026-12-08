package windows

import (
	"context"
	"errors"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// fixture is a small nativeui app: a tabbed list of notes, a note screen
// with a form, a settings list and a screen needing a capability this
// renderer lacks. It goes through the real JSON contract.
type fixture struct {
	app     *nativeui.App
	started bool
	stopped bool
	saved   []map[string]string
	titles  map[string]string
}

var fixtureTabs = []nativeui.Tab{
	{ID: "notes", Label: "Notes", Route: "/", Icon: nativeui.IconNotes},
	{ID: "settings", Label: "Settings", Route: "/settings", Icon: nativeui.IconSettings},
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{titles: map[string]string{"1": "Groceries", "2": "Trip"}}
	tabbed := func(active string, screen nativeui.Screen) nativeui.Screen {
		screen.Tabs, screen.ActiveTab = fixtureTabs, active
		return screen
	}
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return tabbed("notes", nativeui.Screen{Title: "Notes", Prompt: "On this device", LargeTitle: true,
				Actions: []nativeui.Action{
					{ID: "new", Label: "New note", Icon: nativeui.IconCompose},
					{ID: "about", Label: "About", Icon: nativeui.IconInfo},
					{ID: "share", Label: "Share list"},
					{ID: "broken", Label: "Fail"},
				},
				List: &nativeui.List{Header: "All notes", Footer: "2 notes", Rows: []nativeui.Row{
					{ID: "1", Title: f.titles["1"], Subtitle: "Milk", Metadata: "Pinned", Destination: "/notes/1"},
					{ID: "2", Title: f.titles["2"], Subtitle: "Lisbon", Destination: "/notes/2"},
					{ID: "3", Title: "Archived", Disabled: true, Destination: "/notes/3"},
				}}}), nil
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
			return tabbed("notes", nativeui.Screen{Title: "Note",
				Actions: []nativeui.Action{{ID: "save", Label: "Done", Primary: true, Commit: true}, {ID: "copy", Label: "Copy"}},
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "title", Label: "Title", Value: f.titles[id], Kind: "text"},
					{Key: "body", Label: "Note", Value: "first\nsecond", Kind: "multiline"},
					{Key: "pinned", Label: "Pinned", Value: "true", Kind: "toggle"},
					{Key: "tag", Label: "Tag", Value: "work", Kind: "select", Options: []nativeui.Option{{Value: "", Label: "No tag"}, {Value: "work", Label: "Work"}}},
				}}}), nil
		}, Actions: map[string]nativeui.Handle{
			"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				f.saved = append(f.saved, request.Values)
				f.titles[request.Params["id"]] = request.Values["title"] + " (saved)"
				return nativeui.Result{Announcement: "Note saved", Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
			},
			"copy": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Copied"}, nil
			},
		}},
		nativeui.Route{Path: "/settings", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return tabbed("settings", nativeui.Screen{Title: "Settings", Text: "Stored on this device."}), nil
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

// App returns the functions a generated main package would pass.
func (f *fixture) App() App {
	ctx := context.Background()
	return App{
		Name: "Fixture", ID: "dev.example.fixture",
		Start: func(string) error { f.started = true; return nil },
		Stop:  func() error { f.stopped = true; return nil },
		Root:  f.app.Root,
		Render: func(route, values string) (string, error) {
			return f.app.RenderJSON(ctx, route, values)
		},
		Dispatch: func(route, action, values string) (string, error) {
			return f.app.DispatchJSON(ctx, route, action, values)
		},
	}
}

// recorder is a Surface that keeps what the controller asked for.
type recorder struct {
	changes int
	alerts  []string
}

func (r *recorder) Changed()             { r.changes++ }
func (r *recorder) Alert(message string) { r.alerts = append(r.alerts, message) }

// inline runs backend work at once, on the caller's goroutine.
func inline(work func() func()) { work()() }

var errStart = errors.New("disk full")
