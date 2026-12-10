package nativeui_test

import (
	"context"
	"encoding/json"
	"errors"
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
		{"empty group", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { m[0].Entries = nil; return m }},
		{"many groups", func(m []nativeui.MenuGroup) []nativeui.MenuGroup { return slices.Repeat(m, 9) }},
		{"many entries", func(m []nativeui.MenuGroup) []nativeui.MenuGroup {
			m[0].Entries = slices.Repeat(m[0].Entries, 33)
			return m
		}},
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
