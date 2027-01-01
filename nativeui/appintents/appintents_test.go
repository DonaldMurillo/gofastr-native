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

func TestManifestEnumsEntitiesControlsAndResolve(t *testing.T) {
	manifest := appintents.Manifest{
		Enums: []appintents.Enum{{
			ID: "priority", Title: "Priority",
			Cases: []appintents.EnumCase{
				{ID: "low", Title: "Low", SystemImage: "arrow.down"},
				{ID: "high", Title: "High", SystemImage: "exclamationmark.circle"},
			},
		}},
		Entities: []appintents.Entity{{
			ID: "task", Title: "Task", PluralTitle: "Tasks",
			SystemImage: "checkmark.circle", DefaultRoute: "/tasks", SpotlightIndexed: true,
		}},
		Shortcuts: appintents.Shortcuts{
			{
				ID: "quick-add", Title: "Quick Add Task", ShortTitle: "Quick Add",
				SystemImage: "plus.circle", Mode: appintents.ModeBackground, Action: "create",
				TargetRoute: "/tasks/new", Dialog: "Added {title} ({priority}) in {app}.",
				ParameterSummary: "Add {title} with {priority} priority",
				Phrases:          []string{"Add a {$priority} task in {app}", "Quick add in {app}"},
				Parameters: []appintents.Parameter{
					{ID: "title", Title: "Title"},
					{ID: "priority", Title: "Priority", Type: appintents.ParamEnum, EnumID: "priority", Default: "low"},
					{ID: "urgent", Title: "Urgent", Type: appintents.ParamBool, Optional: true},
					{ID: "estimate", Title: "Minutes", Type: appintents.ParamInt, Optional: true},
					{ID: "parent", Title: "Parent", Type: appintents.ParamEntity, EntityID: "task", Optional: true},
				},
			},
			{
				ID: "open-inbox", Title: "Open Inbox", SystemImage: "tray",
				Phrases: []string{"Open inbox in {app}"}, TargetRoute: "/inbox",
			},
		},
		Controls: []appintents.Control{
			{ID: "inbox-btn", Kind: appintents.ControlButton, Title: "Inbox", SystemImage: "tray", IntentID: "open-inbox"},
			{ID: "new-btn", Kind: appintents.ControlButton, Title: "New Task", SystemImage: "plus", TargetRoute: "/tasks/new"},
			{ID: "focus-toggle", Kind: appintents.ControlToggle, Title: "Focus Mode", SystemImage: "moon", ValueLabel: "Focusing", StateKey: "focus_mode", TargetRoute: "/focus"},
		},
	}
	var buf bytes.Buffer
	if err := manifest.Write(&buf); err != nil {
		t.Fatalf("manifest write failed: %v", err)
	}
	parsed, err := appintents.Parse(buf.Bytes())
	if err != nil || !reflect.DeepEqual(parsed, manifest) {
		t.Fatalf("Parse(manifest) mismatch: %+v err=%v", parsed, err)
	}
	var legacyBuf bytes.Buffer
	if err := (appintents.Shortcuts{create()}).Write(&legacyBuf); err != nil {
		t.Fatal(err)
	}
	if legacy, err := appintents.Parse(legacyBuf.Bytes()); err != nil || len(legacy.Shortcuts) != 1 {
		t.Fatalf("Parse(legacy) failed: %+v err=%v", legacy, err)
	}
	res, err := manifest.Shortcuts[0].Resolve(map[string]string{"title": "Ship", "urgent": "true", "estimate": "15", "parent": "task-1"}, "Starter")
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if res.Mode != appintents.ModeBackground || res.Action != "create" || res.Values["priority"] != "low" || res.Dialog != "Added Ship (low) in Starter." {
		t.Fatalf("unexpected resolution: %+v", res)
	}
	for name, badVals := range map[string]map[string]string{
		"bad bool":   {"title": "Ship", "urgent": "maybe"},
		"bad int":    {"title": "Ship", "estimate": "ten"},
		"bad entity": {"title": "Ship", "parent": "bad/id"},
	} {
		if _, err := manifest.Shortcuts[0].Resolve(badVals, "Starter"); err == nil {
			t.Fatalf("%s: accepted invalid values", name)
		}
	}
	for name, mutate := range map[string]func(*appintents.Manifest){
		"bg missing action": func(m *appintents.Manifest) { m.Shortcuts[0].Action = "" },
		"open with action":  func(m *appintents.Manifest) { m.Shortcuts[1].Action = "run" },
		"unknown enum":      func(m *appintents.Manifest) { m.Shortcuts[0].Parameters[1].EnumID = "missing" },
		"unknown entity":    func(m *appintents.Manifest) { m.Shortcuts[0].Parameters[4].EntityID = "missing" },
		"bad phrase param":  func(m *appintents.Manifest) { m.Shortcuts[0].Phrases[0] = "Add {$title} in {app}" },
		"bad dialog token":  func(m *appintents.Manifest) { m.Shortcuts[0].Dialog = "Added {nope}" },
		"bad summary token": func(m *appintents.Manifest) { m.Shortcuts[0].ParameterSummary = "Add {app}" },
		"control req param": func(m *appintents.Manifest) { m.Controls[0].IntentID = "quick-add" },
		"control bg intent": func(m *appintents.Manifest) {
			m.Shortcuts[0].Parameters = nil
			m.Shortcuts[0].Dialog = "Done in {app}."
			m.Shortcuts[0].ParameterSummary = ""
			m.Shortcuts[0].Phrases = []string{"Quick add in {app}"}
			m.Controls[0].IntentID = "quick-add"
		},
		"control bad route":    func(m *appintents.Manifest) { m.Controls[1].TargetRoute = "https://example.com" },
		"toggle no state key":  func(m *appintents.Manifest) { m.Controls[2].StateKey = "" },
		"button with statekey": func(m *appintents.Manifest) { m.Controls[0].StateKey = "x" },
	} {
		t.Run(name, func(t *testing.T) {
			cp := manifest
			cp.Shortcuts = append(appintents.Shortcuts(nil), manifest.Shortcuts...)
			cp.Shortcuts[0].Parameters = append([]appintents.Parameter(nil), manifest.Shortcuts[0].Parameters...)
			cp.Shortcuts[0].Phrases = append([]string(nil), manifest.Shortcuts[0].Phrases...)
			cp.Controls = append([]appintents.Control(nil), manifest.Controls...)
			mutate(&cp)
			if err := cp.Validate(); err == nil {
				t.Fatal("accepted invalid manifest")
			}
		})
	}
}
