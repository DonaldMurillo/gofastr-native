package nativeui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestGridDefinition(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*nativeui.List)
	}{
		{"zero columns", func(l *nativeui.List) { l.Grid.Columns = 0 }},
		{"too many columns", func(l *nativeui.List) { l.Grid.Columns = 7 }},
		{"too many tiles", func(l *nativeui.List) { l.Rows = gridRows(129) }},
		{"sections", func(l *nativeui.List) {
			l.Sections, l.Rows = []nativeui.ListSection{{ID: "all", Header: "All", Rows: l.Rows}}, nil
		}},
		{"reordering", func(l *nativeui.List) { l.ReorderAction = "save" }},
		{"missing ID", func(l *nativeui.List) { l.Rows[0].ID = "" }},
		{"unsafe ID", func(l *nativeui.List) { l.Rows[0].ID = "bad/id" }},
		{"duplicate ID", func(l *nativeui.List) { l.Rows = append(l.Rows, l.Rows[0]) }},
		{"swipe action", func(l *nativeui.List) { l.Rows[0].TrailingActions = []nativeui.RowAction{{ID: "save", Label: "Save"}} }},
		{"disabled selection", func(l *nativeui.List) {
			l.Selection = &nativeui.Selection{Key: "pick", Selected: []string{"first"}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				list := &nativeui.List{Grid: &nativeui.GridLayout{Columns: 3},
					Rows: []nativeui.Row{{ID: "first", Title: "First", Disabled: true}}}
				tc.edit(list)
				return nativeui.Screen{Title: "Tiles", List: list}, nil
			}, func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }, nil)
			if _, err := app.Render(t.Context(), "/items", nil); err == nil {
				t.Fatal("invalid grid rendered")
			}
		})
	}
}

// gridRows returns n valid, distinct tiles.
func gridRows(n int) []nativeui.Row {
	rows := make([]nativeui.Row, n)
	for i := range rows {
		rows[i] = nativeui.Row{ID: fmt.Sprint("item", i), Title: "Item", Destination: "/items/" + fmt.Sprint(i)}
	}
	return rows
}

func TestGridAcceptsLargestDefinition(t *testing.T) {
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Tiles", List: &nativeui.List{Grid: &nativeui.GridLayout{Columns: 6}, Rows: gridRows(128)}}, nil
	}, func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }, nil)
	screen, err := app.Render(t.Context(), "/items", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(screen.List.Rows) != 128 || screen.List.Grid.Columns != 6 {
		t.Fatalf("grid changed: %d tiles, %d columns", len(screen.List.Rows), screen.List.Grid.Columns)
	}
}

func TestGridNegotiationAndSelection(t *testing.T) {
	var picked string
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Tiles", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityGrid, AllowFallback: true}},
			Actions: []nativeui.Action{{ID: "save", Label: "Save"}},
			List: &nativeui.List{Grid: &nativeui.GridLayout{Columns: 6}, Selection: &nativeui.Selection{Key: "pick"},
				Rows: []nativeui.Row{{ID: "first", Title: "First"}, {ID: "locked", Title: "Locked", Disabled: true}}}}, nil
	}, func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		picked = request.Values["pick"]
		return nativeui.Result{}, nil
	}, nil)
	wire, err := app.RenderJSON(t.Context(), "/items", "{}")
	var response nativeui.Response
	if err != nil || json.Unmarshal([]byte(wire), &response) != nil || response.Screen == nil ||
		response.Screen.List.Grid == nil || response.Screen.List.Grid.Columns != 6 ||
		!slices.Equal(response.Screen.Requires, []nativeui.Requirement{{Capability: nativeui.CapabilityGrid}}) {
		t.Fatalf("grid wire definition: %v %s", err, wire)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, support := range []nativeui.Support{"", nativeui.SupportFallback, nativeui.SupportAvailable} {
		caps := map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
		}
		if support != "" {
			caps[nativeui.CapabilityGrid] = support
		}
		hello := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "hello",
			Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "win32", Capabilities: caps}})
		if hello.Error != nil {
			t.Fatal(hello.Error)
		}
		reply := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/items"})
		if support == nativeui.SupportAvailable {
			if reply.Error != nil || reply.Screen == nil || reply.Screen.List.Grid == nil {
				t.Fatalf("grid refused: %+v", reply)
			}
		} else if reply.Error == nil || reply.Error.Code != "unsupported" || reply.Instance != "" {
			t.Fatalf("grid mounted on %q support: %+v", support, reply)
		}
	}
	_, err = app.Dispatch(t.Context(), "/items", "save", map[string]string{"pick": `["locked"]`})
	assertComponentFailure(t, err, "pick")
	if picked != "" {
		t.Fatalf("invalid selection reached handler: %q", picked)
	}
	if _, err := app.Dispatch(t.Context(), "/items", "save", map[string]string{"pick": `["first"]`}); err != nil || picked != `["first"]` {
		t.Fatalf("selection = %q, %v", picked, err)
	}
}
