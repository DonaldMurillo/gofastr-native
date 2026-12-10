package nativeui_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestAppMenuDefinition(t *testing.T) {
	ctx := context.Background()
	valid := func() []nativeui.MenuGroup {
		return []nativeui.MenuGroup{
			{Label: "Notes & lists", Entries: []nativeui.MenuEntry{{ActionID: "bulk", Label: "Apply changes"}}},
			{Label: "View", Entries: []nativeui.MenuEntry{{ActionID: "save", Label: "Save"}}},
		}
	}
	for _, tc := range []struct {
		name string
		edit func([]nativeui.MenuGroup) []nativeui.MenuGroup
	}{
		{"blank group", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { m[0].Label = " "; return m }},
		{"duplicate group", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { m[1].Label = m[0].Label; return m }},
		{"duplicate trimmed group", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { m[0].Label = " View"; return m }},
		{"empty group", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { m[0].Entries = nil; return m }},
		{"blank entry", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { m[0].Entries[0].Label = ""; return m }},
		{"tab in entry", func(m []nativeui.MenuGroup) []nativeui.MenuGroup {
			m[0].Entries[0].Label = "Apply\tCtrl+A"
			return m
		}},
		{"NUL in group", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { m[0].Label = "List\x00"; return m }},
		{"unknown action", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { m[0].Entries[0].ActionID = "unknown"; return m }},
		{"registered only", func(m []nativeui.MenuGroup) []nativeui.MenuGroup {
			m[0].Entries[0].ActionID = "hidden"
			return m
		}},
		{"row action", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { m[0].Entries[0].ActionID = "pin"; return m }},
		{"duplicate action", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { m[1].Entries = m[0].Entries; return m }},
		{"with menu", nil},
		{"without menu", func([]nativeui.MenuGroup) []nativeui.MenuGroup { return nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			menu := valid()
			if tc.edit != nil {
				menu = tc.edit(menu)
			}
			app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				screen := componentList()
				screen.Actions = append(screen.Actions, nativeui.Action{ID: "save", Label: "Save"})
				screen.AppMenu = menu
				return screen, nil
			}, func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{}, nil
			}, nil)
			raw, err := app.RenderJSON(ctx, "/items", "")
			if tc.edit != nil && menu != nil {
				var definition *nativeui.DefinitionError
				if !errors.As(err, &definition) || definition.Part != "app-menu" || definition.Route != "/items" {
					t.Fatalf("expected app-menu definition error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if menu == nil {
				if strings.Contains(raw, `"appMenu"`) {
					t.Fatalf("unused app menu was serialized: %s", raw)
				}
				return
			}
			var response nativeui.Response
			if err := json.Unmarshal([]byte(raw), &response); err != nil {
				t.Fatal(err)
			}
			if response.Screen == nil || !slices.EqualFunc(response.Screen.AppMenu, menu, func(a, b nativeui.MenuGroup) bool {
				return a.Label == b.Label && slices.Equal(a.Entries, b.Entries)
			}) {
				t.Fatalf("menu did not round-trip: %s", raw)
			}
		})
	}
}

func TestAppMenuSizeLimits(t *testing.T) {
	for _, test := range []struct {
		name            string
		groups, entries int
		allowed         bool
	}{
		{"maximum groups", 16, 1, true},
		{"too many groups", 17, 1, false},
		{"maximum entries", 1, 32, true},
		{"too many entries", 1, 33, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var menu []nativeui.MenuGroup
			var actions []nativeui.Action
			handlers := make(map[string]nativeui.Handle)
			for i := range test.groups {
				group := nativeui.MenuGroup{Label: fmt.Sprintf("Group %d", i)}
				for j := range test.entries {
					id, label := fmt.Sprintf("action-%d-%d", i, j), fmt.Sprintf("Action %d", j)
					group.Entries = append(group.Entries, nativeui.MenuEntry{ActionID: id, Label: label})
					actions = append(actions, nativeui.Action{ID: id, Label: label})
					handlers[id] = func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
				}
				menu = append(menu, group)
			}
			app, err := nativeui.New("/", nativeui.Route{Path: "/", Actions: handlers, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Menus", Text: "Actions", Actions: actions, AppMenu: menu}, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			_, err = app.Render(t.Context(), "/", nil)
			if test.allowed {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				var definition *nativeui.DefinitionError
				if !errors.As(err, &definition) || definition.Part != "app-menu" {
					t.Fatalf("oversized app menu: %v", err)
				}
			}
		})
	}
}

func TestNotificationAreaMenuDefinition(t *testing.T) {
	newEntry := nativeui.MenuEntry{ActionID: "bulk", Label: "Apply changes"}
	saveEntry := nativeui.MenuEntry{ActionID: "save", Label: "Save"}
	handler := func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{}, nil
	}
	handlers := map[string]nativeui.Handle{"bulk": handler, "save": handler, "hidden": handler}
	actions := []nativeui.Action{{ID: "bulk", Label: "Apply changes"}, {ID: "save", Label: "Save"}}
	var entries []nativeui.MenuEntry
	for i := range 33 {
		id, label := fmt.Sprintf("action-%d", i), fmt.Sprintf("Action %d", i)
		handlers[id] = handler
		actions = append(actions, nativeui.Action{ID: id, Label: label})
		entries = append(entries, nativeui.MenuEntry{ActionID: id, Label: label})
	}
	for _, test := range []struct {
		name    string
		entries []nativeui.MenuEntry
		valid   bool
	}{
		{"omitted", nil, true},
		{"ordered actions", []nativeui.MenuEntry{newEntry, saveEntry}, true},
		{"blank label", []nativeui.MenuEntry{{ActionID: "bulk", Label: " "}}, false},
		{"control character", []nativeui.MenuEntry{{ActionID: "bulk", Label: "Apply\tCtrl+A"}}, false},
		{"undeclared screen action", []nativeui.MenuEntry{{ActionID: "hidden", Label: "Hidden"}}, false},
		{"duplicate action", []nativeui.MenuEntry{newEntry, newEntry}, false},
		{"maximum entries", entries[:32], true},
		{"too many entries", entries, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, err := nativeui.New("/items", nativeui.Route{Path: "/items", Actions: handlers, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Items", Text: "Actions", Actions: actions,
					AppMenu:              []nativeui.MenuGroup{{Label: "File", Entries: []nativeui.MenuEntry{saveEntry}}},
					NotificationAreaMenu: test.entries}, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := app.RenderJSON(t.Context(), "/items", "")
			if !test.valid {
				var definition *nativeui.DefinitionError
				if !errors.As(err, &definition) || definition.Part != "notification-area-menu" {
					t.Fatalf("expected a notification-area menu definition error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if test.entries == nil && strings.Contains(raw, `"notificationAreaMenu"`) {
				t.Fatalf("serialized an omitted notification-area menu: %s", raw)
			}
			var response nativeui.Response
			if err := json.Unmarshal([]byte(raw), &response); err != nil {
				t.Fatal(err)
			}
			if response.Screen == nil || !slices.Equal(response.Screen.NotificationAreaMenu, test.entries) {
				t.Fatalf("notification-area menu did not round-trip: %s", raw)
			}
		})
	}
}
