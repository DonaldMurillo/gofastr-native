package nativeui_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func tableScreen() nativeui.Screen {
	return nativeui.Screen{Title: "Stock", Actions: []nativeui.Action{{ID: "save", Label: "Save"}}, Table: &nativeui.Table{
		Columns: []nativeui.TableColumn{
			{ID: "name", Label: "Name", Sort: nativeui.TableSortText},
			{ID: "count", Label: "Count", Sort: nativeui.TableSortInteger},
			{ID: "unit", Label: "Unit"},
		},
		Rows: []nativeui.TableRow{
			{ID: "first", Cells: []string{"box", "10", "pieces"}},
			{ID: "second", Cells: []string{"Tape", "-1", "rolls"}},
			{ID: "third", Cells: []string{"box", "02", "pieces"}},
			{ID: "fourth", Cells: []string{"tape", "2", "rolls"}, Disabled: true},
		},
		Selection: &nativeui.Selection{Key: "stock"},
	}}
}

func TestTableOrdersStableTiesAndSignedIntegers(t *testing.T) {
	table := tableScreen().Table
	for _, tc := range []struct {
		order nativeui.TableOrder
		want  []string
	}{
		{nativeui.TableOrder{}, []string{"first", "second", "third", "fourth"}},
		{nativeui.TableOrder{Column: "count"}, []string{"second", "third", "fourth", "first"}},
		{nativeui.TableOrder{Column: "count", Descending: true}, []string{"first", "third", "fourth", "second"}},
		{nativeui.TableOrder{Column: "name"}, []string{"second", "first", "third", "fourth"}},
	} {
		var got []string
		for _, row := range table.OrderedRows(tc.order) {
			got = append(got, row.ID)
		}
		if !slices.Equal(got, tc.want) || table.Rows[0].ID != "first" {
			t.Errorf("order %+v: rows %v, source starts with %q", tc.order, got, table.Rows[0].ID)
		}
	}
}

func TestTableRejectsInvalidDefinitions(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*nativeui.Table)
	}{
		{"missing columns", func(table *nativeui.Table) { table.Columns = nil }},
		{"too many columns", func(table *nativeui.Table) { sizeTable(table, 9, 1) }},
		{"too many rows", func(table *nativeui.Table) { sizeTable(table, 1, 513) }},
		{"duplicate columns", func(table *nativeui.Table) { table.Columns[1].ID = "name" }},
		{"duplicate rows", func(table *nativeui.Table) { table.Rows[1].ID = "first" }},
		{"missing row ID", func(table *nativeui.Table) { table.Rows[1].ID = "" }},
		{"missing cells", func(table *nativeui.Table) { table.Rows[1].Cells = nil }},
		{"cell too long", func(table *nativeui.Table) { table.Rows[1].Cells[0] = strings.Repeat("A", 257) }},
		{"control in cell", func(table *nativeui.Table) { table.Rows[1].Cells[0] = "Tape\x00" }},
		{"integer overflow", func(table *nativeui.Table) { table.Rows[1].Cells[1] = "9223372036854775808" }},
		{"unknown sort", func(table *nativeui.Table) { table.Columns[1].Sort = "float" }},
		{"unsortable order", func(table *nativeui.Table) { table.Order.Column = "unit" }},
		{"invalid destination", func(table *nativeui.Table) { table.Rows[0].Destination = "/missing" }},
		{"disabled selection", func(table *nativeui.Table) { table.Selection.Selected = []string{"fourth"} }},
		{"multiple selection", func(table *nativeui.Table) { table.Selection.Maximum = 2 }},
		{"two initial rows", func(table *nativeui.Table) { table.Selection.Selected = []string{"first", "second"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				screen := tableScreen()
				tc.edit(screen.Table)
				return screen, nil
			}, func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }, nil)
			if _, err := app.Render(t.Context(), "/items", nil); err == nil {
				t.Fatal("invalid table definition accepted")
			}
		})
	}
}

// sizeTable replaces the table with valid columns and rows, so only the
// size bounds can reject it.
func sizeTable(table *nativeui.Table, columns, rows int) {
	table.Columns = make([]nativeui.TableColumn, columns)
	for i := range table.Columns {
		table.Columns[i] = nativeui.TableColumn{ID: fmt.Sprintf("c%d", i), Label: fmt.Sprintf("Column %d", i)}
	}
	table.Rows = make([]nativeui.TableRow, rows)
	for i := range table.Rows {
		table.Rows[i] = nativeui.TableRow{ID: fmt.Sprintf("r%d", i), Cells: make([]string, columns)}
	}
	table.Order, table.Selection = nativeui.TableOrder{}, &nativeui.Selection{Key: "stock"}
}

func TestTableAcceptsLargestDefinition(t *testing.T) {
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		screen := tableScreen()
		sizeTable(screen.Table, 8, 512)
		return screen, nil
	}, func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }, nil)
	screen, err := app.Render(t.Context(), "/items", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(screen.Table.Columns) != 8 || len(screen.Table.Rows) != 512 {
		t.Fatalf("table size changed: %d columns, %d rows", len(screen.Table.Columns), len(screen.Table.Rows))
	}
}

func TestTableCapabilityAndAuthorizedSelection(t *testing.T) {
	picked := ""
	remove := false
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		screen := tableScreen()
		screen.Requires = []nativeui.Requirement{{Capability: nativeui.CapabilityTable, AllowFallback: true}}
		if remove {
			screen.Table.Rows = screen.Table.Rows[1:]
		}
		return screen, nil
	}, func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		picked = req.Values["stock"]
		return nativeui.Result{}, nil
	}, nil)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	send := func(command nativeui.Command) nativeui.Reply {
		command.Version = nativeui.ProtocolVersion
		return rt.Handle(t.Context(), command)
	}
	open := func(caps map[nativeui.Capability]nativeui.Support) (nativeui.Reply, string) {
		t.Helper()
		caps[nativeui.CapabilityNavigation] = nativeui.SupportAvailable
		caps[nativeui.CapabilityEditor] = nativeui.SupportAvailable
		hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "win32", Capabilities: caps,
		}})
		if hello.Error != nil {
			t.Fatalf("hello: %+v", hello.Error)
		}
		return send(nativeui.Command{Kind: "open", Route: "/items", Connection: hello.Connection}), hello.Connection
	}
	if reply, _ := open(map[nativeui.Capability]nativeui.Support{nativeui.CapabilityTable: nativeui.SupportFallback}); reply.Error == nil || reply.Error.Code != "unsupported" {
		t.Fatalf("opened a table without available support: %+v", reply)
	}
	reply, conn := open(map[nativeui.Capability]nativeui.Support{nativeui.CapabilityTable: nativeui.SupportAvailable})
	if reply.Error != nil || reply.Screen == nil || reply.Screen.Table == nil || reply.Screen.Values["stock"] != "[]" {
		t.Fatalf("open: %+v", reply)
	}
	action := func(id string, values string) nativeui.Reply {
		return send(nativeui.Command{Kind: "action", Action: "save", Connection: conn, Instance: reply.Instance,
			RequestID: id, Values: map[string]string{"stock": values}})
	}
	for i, value := range []string{`["fourth"]`, `["absent"]`, `["first","second"]`} {
		got := action("invalid-"+string(rune('a'+i)), value)
		if got.Error == nil || got.Error.Fields["stock"] == "" {
			t.Fatalf("accepted %s: %+v", value, got)
		}
	}
	if picked != "" {
		t.Fatalf("handler received invalid selection %s", picked)
	}
	if got := action("valid", `[ "first" ]`); got.Error != nil || picked != `["first"]` {
		t.Fatalf("action: %+v, selection %q", got, picked)
	}
	remove = true
	if got := action("removed", `["first"]`); got.Error == nil || got.Error.Fields["stock"] == "" {
		t.Fatalf("selected deleted row: %+v", got)
	}
}

func TestTableConfirmationKeepsAdmittedSelection(t *testing.T) {
	var received []string
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return tableScreen(), nil
	}, func(context.Context, nativeui.Request) (nativeui.Result, error) {
		return nativeui.Result{Presentation: &nativeui.Presentation{
			ID: "confirm", Kind: nativeui.PresentationConfirmation, Title: "Save stock?", Commit: true,
			Choices: []nativeui.PresentationChoice{{ID: "yes", Label: "Save"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}},
		}}, nil
	}, func(_ context.Context, request nativeui.Request, _ nativeui.PresentationResult) (nativeui.Result, error) {
		received = append(received, request.Values["stock"])
		return nativeui.Result{}, nil
	})
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	send := func(command nativeui.Command) nativeui.Reply {
		t.Helper()
		command.Version = nativeui.ProtocolVersion
		return runtime.Handle(t.Context(), command)
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "win32",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityTable: nativeui.SupportAvailable, nativeui.CapabilityPresentation: nativeui.SupportAvailable,
		},
	}})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	action := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "save", Action: "save", Values: map[string]string{"stock": `[ "first" ]`}}
	if reply := send(action); reply.Error != nil {
		t.Fatal(reply.Error)
	}
	action.Kind = "complete"
	shown := send(action)
	if shown.Error != nil || shown.PresentationID == "" {
		t.Fatalf("expected confirmation: %+v", shown)
	}

	response := nativeui.Command{Kind: "respond", Connection: hello.Connection, Instance: opened.Instance, RequestID: "confirm", PresentationID: shown.PresentationID, Choice: "yes"}
	for _, selection := range []string{`["second"]`, "[]"} {
		response.Values = map[string]string{"stock": selection}
		reply := send(response)
		if reply.Error == nil || reply.Error.Fields["stock"] == "" || len(received) != 0 {
			t.Fatalf("confirmation accepted changed selection %s: error=%v handler=%v", selection, reply.Error, received)
		}
	}
	response.Values["stock"] = `[ "first" ]`
	if reply := send(response); reply.Error != nil || !slices.Equal(received, []string{`["first"]`}) {
		t.Fatalf("confirmation rejected admitted selection: error=%v handler=%v", reply.Error, received)
	}
}
