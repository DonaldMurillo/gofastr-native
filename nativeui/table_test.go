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
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	for _, tc := range []struct {
		name string
		edit func(*nativeui.Table)
	}{
		{"missing columns", func(tb *nativeui.Table) { tb.Columns = nil }},
		{"too many columns", func(tb *nativeui.Table) { sizeTable(tb, 9, 1) }},
		{"too many rows", func(tb *nativeui.Table) { sizeTable(tb, 1, 513) }},
		{"duplicate columns", func(tb *nativeui.Table) { tb.Columns[1].ID = "name" }},
		{"duplicate rows", func(tb *nativeui.Table) { tb.Rows[1].ID = "first" }},
		{"missing row ID", func(tb *nativeui.Table) { tb.Rows[1].ID = "" }},
		{"missing cells", func(tb *nativeui.Table) { tb.Rows[1].Cells = nil }},
		{"cell too long", func(tb *nativeui.Table) { tb.Rows[1].Cells[0] = strings.Repeat("A", 257) }},
		{"control in cell", func(tb *nativeui.Table) { tb.Rows[1].Cells[0] = "Tape\x00" }},
		{"integer overflow", func(tb *nativeui.Table) { tb.Rows[1].Cells[1] = "9223372036854775808" }},
		{"unknown sort", func(tb *nativeui.Table) { tb.Columns[1].Sort = "float" }},
		{"unsortable order", func(tb *nativeui.Table) { tb.Order.Column = "unit" }},
		{"invalid destination", func(tb *nativeui.Table) { tb.Rows[0].Destination = "/missing" }},
		{"disabled selection", func(tb *nativeui.Table) { tb.Selection.Selected = []string{"fourth"} }},
		{"multiple selection", func(tb *nativeui.Table) { tb.Selection.Maximum = 2 }},
		{"two initial rows", func(tb *nativeui.Table) { tb.Selection.Selected = []string{"first", "second"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				s := tableScreen()
				tc.edit(s.Table)
				return s, nil
			}, noop, nil)
			if _, err := app.Render(t.Context(), "/items", nil); err == nil {
				t.Fatal("invalid table definition accepted")
			}
		})
	}
}

func sizeTable(tb *nativeui.Table, columns, rows int) {
	tb.Columns = make([]nativeui.TableColumn, columns)
	for i := range tb.Columns {
		tb.Columns[i] = nativeui.TableColumn{ID: fmt.Sprintf("c%d", i), Label: fmt.Sprintf("Column %d", i)}
	}
	tb.Rows = make([]nativeui.TableRow, rows)
	for i := range tb.Rows {
		tb.Rows[i] = nativeui.TableRow{ID: fmt.Sprintf("r%d", i), Cells: make([]string, columns)}
	}
	tb.Order, tb.Selection = nativeui.TableOrder{}, &nativeui.Selection{Key: "stock"}
}

func TestTableAcceptsLargestDefinition(t *testing.T) {
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		s := tableScreen()
		sizeTable(s.Table, 8, 512)
		return s, nil
	},
		func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }, nil)
	if screen, err := app.Render(t.Context(), "/items", nil); err != nil || len(screen.Table.Columns) != 8 || len(screen.Table.Rows) != 512 {
		t.Fatalf("table size changed: %v", err)
	}
}

func TestTableCapabilityAndAuthorizedSelection(t *testing.T) {
	picked, remove := "", false
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		s := tableScreen()
		s.Requires = []nativeui.Requirement{{Capability: nativeui.CapabilityTable, AllowFallback: true}}
		if remove {
			s.Table.Rows = s.Table.Rows[1:]
		}
		return s, nil
	}, func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
		picked = req.Values["stock"]
		return nativeui.Result{}, nil
	}, nil)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	send := func(cmd nativeui.Command) nativeui.Reply {
		cmd.Version = nativeui.ProtocolVersion
		return rt.Handle(t.Context(), cmd)
	}
	open := func(support nativeui.Support) (nativeui.Reply, string) {
		t.Helper()
		h := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "win32", Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityTable: support}}})
		if h.Error != nil {
			t.Fatalf("hello: %+v", h.Error)
		}
		return send(nativeui.Command{Kind: "open", Route: "/items", Connection: h.Connection}), h.Connection
	}
	if r, _ := open(nativeui.SupportFallback); r.Error == nil || r.Error.Code != "unsupported" {
		t.Fatalf("opened a table without available support: %+v", r)
	}
	reply, conn := open(nativeui.SupportAvailable)
	if reply.Error != nil || reply.Screen == nil || reply.Screen.Table == nil || reply.Screen.Values["stock"] != "[]" {
		t.Fatalf("open: %+v", reply)
	}
	action := func(id, values string) nativeui.Reply {
		return send(nativeui.Command{Kind: "action", Action: "save", Connection: conn, Instance: reply.Instance, RequestID: id, Values: map[string]string{"stock": values}})
	}
	for i, v := range []string{`["fourth"]`, `["absent"]`, `["first","second"]`} {
		if got := action("invalid-"+string(rune('a'+i)), v); got.Error == nil || got.Error.Fields["stock"] == "" {
			t.Fatalf("accepted %s: %+v", v, got)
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
	app := componentApp(t, func(context.Context, nativeui.Request) (nativeui.Screen, error) { return tableScreen(), nil },
		func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Presentation: &nativeui.Presentation{ID: "confirm", Kind: nativeui.PresentationConfirmation, Title: "Save stock?", Commit: true, Choices: []nativeui.PresentationChoice{{ID: "yes", Label: "Save"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}}}}, nil
		},
		func(_ context.Context, req nativeui.Request, _ nativeui.PresentationResult) (nativeui.Result, error) {
			received = append(received, req.Values["stock"])
			return nativeui.Result{}, nil
		},
	)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	send := func(cmd nativeui.Command) nativeui.Reply {
		cmd.Version = nativeui.ProtocolVersion
		return rt.Handle(t.Context(), cmd)
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "win32", Capabilities: map[nativeui.Capability]nativeui.Support{
		nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityTable: nativeui.SupportAvailable, nativeui.CapabilityPresentation: nativeui.SupportAvailable,
	}}})
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items"})
	if hello.Error != nil || opened.Error != nil {
		t.Fatalf("open: %v %v", hello.Error, opened.Error)
	}
	action := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "save", Action: "save", Values: map[string]string{"stock": `[ "first" ]`}}
	if r := send(action); r.Error != nil {
		t.Fatal(r.Error)
	}
	action.Kind = "complete"
	shown := send(action)
	if shown.Error != nil || shown.PresentationID == "" {
		t.Fatalf("expected confirmation: %+v", shown)
	}
	resp := nativeui.Command{Kind: "respond", Connection: hello.Connection, Instance: opened.Instance, RequestID: "confirm", PresentationID: shown.PresentationID, Choice: "yes"}
	for _, sel := range []string{`["second"]`, "[]"} {
		resp.Values = map[string]string{"stock": sel}
		if r := send(resp); r.Error == nil || r.Error.Fields["stock"] == "" || len(received) != 0 {
			t.Fatalf("confirmation accepted changed selection %s: error=%v handler=%v", sel, r.Error, received)
		}
	}
	resp.Values["stock"] = `[ "first" ]`
	if r := send(resp); r.Error != nil || !slices.Equal(received, []string{`["first"]`}) {
		t.Fatalf("confirmation rejected admitted selection: error=%v handler=%v", r.Error, received)
	}
}
