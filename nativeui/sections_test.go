package nativeui_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func sectionedScreen() nativeui.Screen {
	return nativeui.Screen{
		Title:    "Sectioned records",
		Requires: []nativeui.Requirement{{Capability: nativeui.CapabilitySectionedList, AllowFallback: true}},
		List: &nativeui.List{
			Selection: &nativeui.Selection{Key: "selected", Selected: []string{"b"}},
			Sections: []nativeui.ListSection{
				{ID: "primary", Header: "Primary", Rows: []nativeui.Row{{ID: "a", Title: "First", LeadingActions: []nativeui.RowAction{{ID: "save", Label: "Save"}}}}},
				{ID: "empty", Header: "Empty"},
				{ID: "secondary", Header: "Secondary", Rows: []nativeui.Row{{ID: "b", Title: "Second"}, {ID: "c", Title: "Third", Disabled: true}}},
			},
		},
	}
}

func TestSectionedListWireAndActions(t *testing.T) {
	var submitted map[string]string
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) { return sectionedScreen(), nil },
		func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			submitted = request.Values
			return nativeui.Result{}, nil
		}, nil)
	wire, err := app.RenderJSON(t.Context(), "/items", "{}")
	var response nativeui.Response
	if err != nil || json.Unmarshal([]byte(wire), &response) != nil || response.Screen == nil {
		t.Fatalf("render: %v %s", err, wire)
	}
	screen := response.Screen
	var ids []string
	for _, row := range screen.List.OrderedRows() {
		ids = append(ids, row.ID)
	}
	if !slices.Equal(ids, []string{"a", "b", "c"}) || len(screen.List.Rows) != 0 || screen.List.Sections[2].Header != "Secondary" ||
		!slices.Equal(screen.Requires, []nativeui.Requirement{{Capability: nativeui.CapabilitySectionedList}}) {
		t.Fatalf("sectioned wire definition: %s", wire)
	}
	for _, id := range []string{"primary", "empty", "b", "c", ""} {
		_, err := app.Dispatch(t.Context(), "/items", "save", map[string]string{"row": id})
		assertComponentFailure(t, err, "row")
	}
	_, err = app.Dispatch(t.Context(), "/items", "save", map[string]string{"row": "a", "selected": `["secondary"]`})
	assertComponentFailure(t, err, "selected")
	if submitted != nil {
		t.Fatal("an invalid row or selection reached the handler")
	}
	if _, err := app.Dispatch(t.Context(), "/items", "save", map[string]string{"row": "a", "selected": `["b"]`}); err != nil ||
		submitted["row"] != "a" || submitted["selected"] != `["b"]` {
		t.Fatalf("direct action: %v, values %v", err, submitted)
	}
}

func TestSectionedListDefinitionValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*nativeui.List)
	}{
		{"mixed", func(l *nativeui.List) { l.Rows = l.Sections[0].Rows }},
		{"duplicate section", func(l *nativeui.List) { l.Sections[1].ID = l.Sections[0].ID }},
		{"unsafe section id", func(l *nativeui.List) { l.Sections[0].ID = "a/b" }},
		{"missing header", func(l *nativeui.List) { l.Sections[0].Header = " " }},
		{"multiline header", func(l *nativeui.List) { l.Sections[0].Header = "Split\nheader" }},
		{"duplicate row across sections", func(l *nativeui.List) { l.Sections[2].Rows[1].ID = "a" }},
		{"unkeyed row", func(l *nativeui.List) {
			l.Selection = nil
			l.Sections = []nativeui.ListSection{{ID: "first", Header: "First", Rows: []nativeui.Row{{Title: "Unkeyed", Destination: "/items"}}}}
		}},
		{"invalid destination", func(l *nativeui.List) { l.Sections[2].Rows[0].Destination = "/missing" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				screen := sectionedScreen()
				tc.edit(screen.List)
				return screen, nil
			}, func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }, nil)
			if _, err := app.Render(t.Context(), "/items", nil); err == nil {
				t.Fatal("invalid sectioned definition rendered")
			}
		})
	}
}
