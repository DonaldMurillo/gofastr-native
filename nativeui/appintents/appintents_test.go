package appintents_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/appintents"
)

func create() appintents.Intent {
	return appintents.Intent{
		ID: "create-task", Title: "Create Task", ShortTitle: "New Task", SystemImage: "plus.circle",
		Phrases:     []string{"Create a task in {app}", "Add a to-do in {app}"},
		Parameters:  []appintents.Parameter{{ID: "title", Title: "Title"}, {ID: "note", Title: "Note", Optional: true}},
		TargetRoute: "/lists/42/new?from=shortcut",
	}
}

func TestDeclarations(t *testing.T) {
	pinned := appintents.Intent{ID: "open", Title: "Pinned", Phrases: []string{"Open pinned item in {app}"}, TargetRoute: "/pinned"}
	set := appintents.Shortcuts{create(), pinned}
	var data bytes.Buffer
	if err := set.Write(&data); err != nil {
		t.Fatal(err)
	}
	var got appintents.Shortcuts
	if err := json.Unmarshal(data.Bytes(), &got); err != nil || !reflect.DeepEqual(got, set) {
		t.Fatalf("declarations = %+v, %v", got, err)
	}
	if route, err := pinned.Route(nil); err != nil || route != "/pinned" {
		t.Fatalf("empty invocation = %q, %v", route, err)
	}
	for _, bad := range []appintents.Shortcuts{nil, make(appintents.Shortcuts, 11), {create(), create()}, {create(), {ID: "other", Title: "Other", Phrases: []string{"ADD A TO-DO IN {app}"}, TargetRoute: "/"}}} {
		data.Reset()
		if err := bad.Write(&data); err == nil || data.Len() != 0 {
			t.Fatalf("wrote invalid shortcuts %v", bad)
		}
	}
	for name, edit := range map[string]func(*appintents.Intent){
		"blank id":              func(i *appintents.Intent) { i.ID = "" },
		"unsafe id":             func(i *appintents.Intent) { i.ID = "do it" },
		"title":                 func(i *appintents.Intent) { i.Title = "  " },
		"short title":           func(i *appintents.Intent) { i.ShortTitle = "\xff" },
		"description":           func(i *appintents.Intent) { i.Description = strings.Repeat("a", 513) },
		"symbol":                func(i *appintents.Intent) { i.SystemImage = "plus\"" },
		"no phrase":             func(i *appintents.Intent) { i.Phrases = nil },
		"no placeholder":        func(i *appintents.Intent) { i.Phrases[0] = "Create" },
		"repeated placeholder":  func(i *appintents.Intent) { i.Phrases[0] = "{app} {app}" },
		"unknown placeholder":   func(i *appintents.Intent) { i.Phrases[0] = "{title} in {app}" },
		"control":               func(i *appintents.Intent) { i.Phrases[0] = "Create\nin {app}" },
		"duplicate key":         func(i *appintents.Intent) { i.Parameters[1].ID = "title" },
		"fixed key":             func(i *appintents.Intent) { i.Parameters[1].ID = "from" },
		"bad key":               func(i *appintents.Intent) { i.Parameters[0].ID = "a&b" },
		"reserved key":          func(i *appintents.Intent) { i.Parameters[0].ID = "row" },
		"blank parameter title": func(i *appintents.Intent) { i.Parameters[0].Title = " " },
		"parameter limit":       func(i *appintents.Intent) { i.Parameters = make([]appintents.Parameter, 11) },
	} {
		i := create()
		edit(&i)
		if (appintents.Shortcuts{i}).Validate() == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestShortcutRoutes(t *testing.T) {
	for _, route := range []string{"", "items", "//host", "https://example.org", "/a//b", "/a/..", "/%2E%2e", "/%2fhost", "/%5c", "/x#y", "/%ff", "/?bad%20key=v", "/?x=%0A", "/?a=1;a=2", "/?x=1&x=2", "/?%74itle=override", "/?x=%zz"} {
		i := create()
		i.TargetRoute = route
		if _, err := i.Route(map[string]string{"title": "ok"}); err == nil {
			t.Errorf("accepted route %q", route)
		}
	}
	for _, values := range []map[string]string{nil, {"title": " "}, {"title": "\xff"}, {"title": "a\nb"}, {"title": "ok", "action": "delete"}, {"title": strings.Repeat("?", 700)}} {
		if _, err := create().Route(values); err == nil {
			t.Errorf("accepted inputs %v", values)
		}
	}
	calls := 0
	app, err := nativeui.New("/lists/42/new", nativeui.Route{Path: "/lists/{id}/new",
		Screen: func(_ context.Context, r nativeui.Request) (nativeui.Screen, error) {
			calls++
			return nativeui.Screen{Title: r.Params["id"], Text: r.Values["title"]}, nil
		},
		Actions: map[string]nativeui.Handle{"delete": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			t.Fatal("unexpected write")
			return nativeui.Result{}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	const title = "A+B & #/日本語?x=3%&action=delete"
	for _, values := range []map[string]string{{"title": title}, {"title": title, "note": "🚀"}} {
		route, err := create().Route(values)
		if err != nil || !strings.HasPrefix(route, "/lists/42/new?from=shortcut&") {
			t.Fatalf("route = %q, %v", route, err)
		}
		screen, err := app.Render(context.Background(), route, nil)
		if err != nil || screen.Title != "42" || screen.Text != title || screen.Values["from"] != "shortcut" || screen.Values["note"] != values["note"] || len(screen.Values) != len(values)+1 {
			t.Fatalf("render = %+v, %v", screen, err)
		}
	}
	if _, err := app.Render(context.Background(), "/missing", nil); !errors.Is(err, nativeui.ErrScreenNotFound) || calls != 2 {
		t.Fatalf("unregistered route: %v, %d renders", err, calls)
	}
}
