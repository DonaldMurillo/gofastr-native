package ios

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func renderFixtureJSON(t *testing.T, screen nativeui.Screen) string {
	t.Helper()
	app, err := nativeui.New("/items",
		nativeui.Route{
			Path: "/items",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return screen, nil
			},
			Actions: map[string]nativeui.Handle{
				"save": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/items/{id}",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Detail", Text: "Item detail"}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := app.RenderJSON(t.Context(), "/items", "{}")
	if err != nil {
		t.Fatalf("RenderJSON: %v", err)
	}
	return wire
}

func assertJSONKeys(t *testing.T, obj map[string]any, required ...string) {
	t.Helper()
	for _, key := range required {
		if _, ok := obj[key]; !ok {
			t.Fatalf("missing exact case-sensitive JSON key %q in %v", key, obj)
		}
	}
}

func TestUIKitTableGridRichTextWireKeysAndRuntimeAdmission(t *testing.T) {
	t.Parallel()
	tableWire := renderFixtureJSON(t, nativeui.Screen{
		Title:   "Stock",
		Actions: []nativeui.Action{{ID: "save", Label: "Save"}},
		Table: &nativeui.Table{
			Columns: []nativeui.TableColumn{
				{ID: "name", Label: "Name", Sort: nativeui.TableSortText},
				{ID: "count", Label: "Count", Sort: nativeui.TableSortInteger},
				{ID: "unit", Label: "Unit"},
			},
			Rows: []nativeui.TableRow{
				{ID: "first", Cells: []string{"box", "10", "pieces"}, Destination: "/items/first"},
				{ID: "second", Cells: []string{"Tape", "-1", "rolls"}, Destination: "/items/second"},
				{ID: "third", Cells: []string{"box", "02", "pieces"}},
				{ID: "fourth", Cells: []string{"tape", "2", "rolls"}, Disabled: true},
			},
			Empty:     "Nothing in stock.",
			Order:     nativeui.TableOrder{Column: "count", Descending: true},
			Selection: &nativeui.Selection{Key: "stock", Selected: []string{"first"}, Maximum: 1},
		},
	})

	gridWire := renderFixtureJSON(t, nativeui.Screen{
		Title:   "Tiles",
		Actions: []nativeui.Action{{ID: "save", Label: "Save"}},
		List: &nativeui.List{
			Grid:      &nativeui.GridLayout{Columns: 4},
			Header:    "Inventory",
			Footer:    "Tap a tile",
			Empty:     "No tiles.",
			Selection: &nativeui.Selection{Key: "picked", Selected: []string{"alpha"}, Maximum: 2},
			Rows: []nativeui.Row{
				{ID: "alpha", Title: "Alpha", Subtitle: "First item", Metadata: "NEW", Icon: nativeui.IconFile, Destination: "/items/alpha"},
				{ID: "beta", Title: "Beta", Subtitle: "Second item", Destination: "/items/beta"},
				{ID: "gamma", Title: "Gamma", Subtitle: "Third item"},
				{ID: "locked", Title: "Locked", Subtitle: "Unavailable", Disabled: true},
			},
		},
	})

	richTextWire := renderFixtureJSON(t, nativeui.Screen{
		Title:   "Hours",
		Actions: []nativeui.Action{{ID: "save", Label: "Switch"}},
		RichText: nativeui.RichText{
			{Text: "🎉 "},
			{Text: "Saturday", Bold: true},
			{Text: "\n{\\rtf1 <b>literal</b>}\n"},
			{Text: "Café", Bold: true},
		},
	})

	// Pin exact case-sensitive wire JSON keys emitted by Go.
	var tableEnv map[string]any
	if err := json.Unmarshal([]byte(tableWire), &tableEnv); err != nil {
		t.Fatal(err)
	}
	tableScreen := tableEnv["screen"].(map[string]any)
	assertJSONKeys(t, tableScreen, "route", "title", "table", "requires")
	tableObj := tableScreen["table"].(map[string]any)
	assertJSONKeys(t, tableObj, "columns", "rows", "empty", "order", "selection")
	assertJSONKeys(t, tableObj["columns"].([]any)[0].(map[string]any), "id", "label", "sort")
	assertJSONKeys(t, tableObj["rows"].([]any)[0].(map[string]any), "id", "cells", "destination")
	assertJSONKeys(t, tableObj["rows"].([]any)[3].(map[string]any), "id", "cells", "disabled")
	assertJSONKeys(t, tableObj["order"].(map[string]any), "column", "descending")
	assertJSONKeys(t, tableObj["selection"].(map[string]any), "key", "selected", "maximum")

	var gridEnv map[string]any
	if err := json.Unmarshal([]byte(gridWire), &gridEnv); err != nil {
		t.Fatal(err)
	}
	gridScreen := gridEnv["screen"].(map[string]any)
	assertJSONKeys(t, gridScreen, "route", "title", "list", "requires")
	listObj := gridScreen["list"].(map[string]any)
	assertJSONKeys(t, listObj, "grid", "header", "footer", "empty", "selection", "rows")
	assertJSONKeys(t, listObj["grid"].(map[string]any), "columns")
	assertJSONKeys(t, listObj["rows"].([]any)[0].(map[string]any), "id", "title", "subtitle", "metadata", "icon", "destination")
	assertJSONKeys(t, listObj["rows"].([]any)[3].(map[string]any), "id", "title", "subtitle", "disabled")

	var richEnv map[string]any
	if err := json.Unmarshal([]byte(richTextWire), &richEnv); err != nil {
		t.Fatal(err)
	}
	richScreen := richEnv["screen"].(map[string]any)
	assertJSONKeys(t, richScreen, "route", "title", "richText", "requires")
	spans := richScreen["richText"].([]any)
	assertJSONKeys(t, spans[0].(map[string]any), "text")
	assertJSONKeys(t, spans[1].(map[string]any), "text", "bold")

	// Verify nativeui.Runtime admits "uikit" for all three capabilities.
	app, err := nativeui.New("/table",
		nativeui.Route{Path: "/table", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Table", Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{{ID: "name", Label: "Name", Sort: nativeui.TableSortText}},
				Rows:    []nativeui.TableRow{{ID: "r1", Cells: []string{"A"}}},
			}}, nil
		}},
		nativeui.Route{Path: "/grid", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Grid", List: &nativeui.List{
				Grid: &nativeui.GridLayout{Columns: 3},
				Rows: []nativeui.Row{{ID: "t1", Title: "Tile", Destination: "/table"}},
			}}, nil
		}},
		nativeui.Route{Path: "/rich", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Rich", RichText: nativeui.RichText{{Text: "Hello", Bold: true}}}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(t.Context(), nativeui.Command{
		Version: nativeui.ProtocolVersion,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilityTable:      nativeui.SupportAvailable,
				nativeui.CapabilityGrid:       nativeui.SupportAvailable,
				nativeui.CapabilityRichText:   nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil || hello.Connection == "" {
		t.Fatalf("uikit hello failed: %+v", hello.Error)
	}
	for _, route := range []string{"/table", "/grid", "/rich"} {
		opened := rt.Handle(t.Context(), nativeui.Command{
			Version: nativeui.ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: route,
		})
		if opened.Error != nil || opened.Screen == nil {
			t.Fatalf("uikit open %s failed: %+v", route, opened.Error)
		}
	}

	// Execute Swift Foundation checks using the actual Go RenderJSON payloads.
	requireSwift(t)
	directory := t.TempDir()
	tablePath := filepath.Join(directory, "table.json")
	gridPath := filepath.Join(directory, "grid.json")
	richPath := filepath.Join(directory, "richtext.json")
	for path, content := range map[string]string{tablePath: tableWire, gridPath: gridWire, richPath: richTextWire} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	arguments := append([]string{"-O"}, swiftSources(t, directory, Sources, rendererSourceFiles...)...)
	compileRunChecks(
		t,
		directory,
		"table-grid-richtext-checks",
		"import Foundation\n"+draftDTOs(t)+tableGridRichTextSwiftChecks,
		"table/grid/rich-text Swift checks do not compile",
		"table/grid/rich-text Swift contract regression",
		arguments,
		[]string{tablePath, gridPath, richPath},
	)
}

func TestUIKitTableGridRichTextContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`"table/v1": "available"`, `"grid/v1": "available"`, `"rich-text/v1": "available"`,
			`MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
			`retry(transportError: error.localizedDescription)`, `retry(protocolError: reply.error?.message)`,
			`reply.acceptedCapabilities(negotiation)`, `routeCapabilities = capabilities`,
			`if let grid = list.grid { buildGrid(list, grid: grid) }`,
			`else if let tableModel = screen.table { buildTable(tableModel) }`,
			`else if let richText = screen.richText, !richText.isEmpty { buildRichText(richText) }`,
			`if let definition = screen.table?.selection { values[definition.key] = tableState.wire }`,
			`self.tableState.reconcile(with: freshTable)`,
			`collectionGrid?.setBusy(value)`, `sortableTable?.setBusy(value)`,
			`else if self.screen.table != nil { self.refreshTable() }`,
			`else if self.screen.richText != nil { self.refreshRichText() }`,
		},
		"GofastrTableGridRichText.swift": {
			`final class MobileSortableTableView`, `scrollAnchor()`, `restoreScroll(`,
			`"native.table.header.\(column.id)"`, `"native.table.row.\(row.id)"`, `"native.table.select.\(row.id)"`, `"native.table.empty"`,
			`final class MobileCollectionGridView`, `UICollectionViewCompositionalLayout`,
			`MobileGridLayoutMetrics.columnCount(`, `"native.grid.tile.\(row.id)"`, `"native.select.\(row.id)"`, `"native.list-empty"`,
			`final class MobileRichTextView`, `NSMutableAttributedString`, `dataDetectorTypes = []`,
			`isEditable = false`, `isSelectable = true`, `adjustsFontForContentSizeCategory = true`,
			`preferredContentSizeCategory`, `.traitBold`, `"native.rich-text"`,
			`MobileRichTextLinkGuard.open(url)`,
		},
	}, "%s lost table/grid/rich-text UIKit contract")
}

const tableGridRichTextSwiftChecks = `
@main
enum TableGridRichTextChecks {
    static func main() throws {
        let args = CommandLine.arguments
        precondition(args.count == 4, "expected table, grid, and rich-text JSON fixture paths")
        let decoder = JSONDecoder()

        // 1. Hello capability advertisement and legacy downgrade.
        do {
            var negotiation = MobileHelloNegotiation(
                capabilities: [
                    "navigation/v1": "available",
                    "editor/v1": "available",
                    "lifecycle/v1": "available",
                    "table/v1": "available",
                    "grid/v1": "available",
                    "rich-text/v1": "available",
                ],
                operations: ["network/v1": ["status"]]
            )
            precondition(negotiation.availableCapabilities.contains("table/v1"))
            precondition(negotiation.availableCapabilities.contains("grid/v1"))
            precondition(negotiation.availableCapabilities.contains("rich-text/v1"))
            precondition(negotiation.helloPayload()["operations"] != nil)

            // Selective downgrade: only rejected capability is removed.
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"table/v1\""))
            precondition(negotiation.capabilities["table/v1"] == nil)
            precondition(negotiation.capabilities["grid/v1"] == "available")
            precondition(negotiation.capabilities["rich-text/v1"] == "available")
            precondition(negotiation.capabilities["lifecycle/v1"] == "available")
            precondition(negotiation.helloPayload()["operations"] != nil)

            // Rejecting the same capability again does not loop.
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"table/v1\""))

            // Sequential rejection of grid/v1, rich-text/v1, lifecycle/v1.
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"grid/v1\""))
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"rich-text/v1\""))
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"lifecycle/v1\""))
            precondition(negotiation.capabilities["grid/v1"] == nil)
            precondition(negotiation.capabilities["rich-text/v1"] == nil)
            precondition(negotiation.capabilities["lifecycle/v1"] == nil)
            precondition(negotiation.capabilities["navigation/v1"] == "available")

            // Non-downgradeable capability must never be stripped.
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"navigation/v1\""))
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"unknown/v1\""))
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid command"))
            precondition(negotiation.capabilities["navigation/v1"] == "available")

            // Legacy invalid command strips operations and all downgradeable capabilities once.
            var legacy = MobileHelloNegotiation(
                capabilities: [
                    "navigation/v1": "available",
                    "editor/v1": "available",
                    "lifecycle/v1": "available",
                    "table/v1": "available",
                    "grid/v1": "available",
                    "rich-text/v1": "available",
                ],
                operations: ["network/v1": ["status"]]
            )
            precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
            precondition(legacy.helloPayload()["operations"] == nil)
            precondition(legacy.capabilities["table/v1"] == nil)
            precondition(legacy.capabilities["grid/v1"] == nil)
            precondition(legacy.capabilities["rich-text/v1"] == nil)
            precondition(legacy.capabilities["lifecycle/v1"] == nil)
            precondition(legacy.capabilities["navigation/v1"] == "available")
            precondition(!legacy.downgrade(commandError: "nativeui: invalid command"), "must not retry invalid command twice")
        }

        // 2. Sortable table: wire decoding, sorting, selection, Back/refresh reconciliation, busy/disabled guards, AX.
        do {
            let tableData = try Data(contentsOf: URL(fileURLWithPath: args[1]))
            let response = try decoder.decode(MobileResponse.self, from: tableData)
            guard let table = response.screen?.table else { preconditionFailure("missing table") }
            precondition(table.columns.count == 3 && table.rows.count == 4)
            precondition(table.empty == "Nothing in stock.")
            precondition(table.order?.activeColumn == "count" && table.order?.isDescending == true)
            precondition(table.selection?.key == "stock" && table.selection?.maximum == 1)
            precondition(table.canSort("name") && table.canSort("count") && !table.canSort("unit"))

            // Initial state adopts Go order and initial enabled selection.
            var state = MobileTableState(table)
            precondition(state.order == MobileTableOrder(column: "count", descending: true))
            precondition(state.selectedID == "first" && state.wire == #"["first"]"#)

            // Descending signed integer order preserves source order on equal ties ("02" before "2").
            precondition(table.orderedRows(state.order).map(\.id) == ["first", "third", "fourth", "second"])

            // Source order when unsorted.
            precondition(table.orderedRows(MobileTableOrder()).map(\.id) == ["first", "second", "third", "fourth"])

            // Busy blocks sort, selection, toggle, and activation.
            precondition(!state.toggleSort(columnID: "name", in: table, busy: true))
            precondition(!state.selectRow(id: "second", in: table, busy: true))
            precondition(!state.toggleRowSelection(id: "second", in: table, busy: true))
            precondition(state.activationDestination(forRowID: "first", in: table, busy: true) == nil)

            // Header cycling: count desc -> count asc -> name asc -> name desc.
            precondition(state.toggleSort(columnID: "count", in: table))
            precondition(state.order.activeColumn == "count" && !state.order.isDescending)
            precondition(table.orderedRows(state.order).map(\.id) == ["second", "third", "fourth", "first"])
            let countAscHeader = state.headerDisplay(for: table.columns[1])
            precondition(countAscHeader.title == "↑ Count")
            precondition(countAscHeader.accessibilityLabel == "Count, sorted ascending")
            precondition(countAscHeader.accessibilityValue == "Sorted ascending")

            precondition(state.toggleSort(columnID: "name", in: table))
            precondition(state.order.activeColumn == "name" && !state.order.isDescending)
            // Case-sensitive UTF-8 byte ordering: "Tape" < "box" (first) == "box" (third) < "tape".
            precondition(table.orderedRows(state.order).map(\.id) == ["second", "first", "third", "fourth"])

            precondition(state.toggleSort(columnID: "name", in: table))
            precondition(state.order.activeColumn == "name" && state.order.isDescending)
            // Ties preserve source order in descending too: "box" (first) stays before "box" (third).
            precondition(table.orderedRows(state.order).map(\.id) == ["fourth", "first", "third", "second"])
            let nameDescHeader = state.headerDisplay(for: table.columns[0])
            precondition(nameDescHeader.title == "↓ Name")
            precondition(nameDescHeader.accessibilityLabel == "Name, sorted descending")

            // Unsortable column ignores taps and has plain header display.
            precondition(!state.toggleSort(columnID: "unit", in: table))
            let unitHeader = state.headerDisplay(for: table.columns[2])
            precondition(unitHeader.title == "Unit" && unitHeader.accessibilityValue == nil)

            // Row accessibility combines column labels and values.
            precondition(state.rowAccessibilityLabel(for: table.rows[0], columns: table.columns) == "Name: box, Count: 10, Unit: pieces")

            // Disabled row cannot be selected, toggled, or activated; enabled row works.
            precondition(!state.selectRow(id: "fourth", in: table))
            precondition(!state.toggleRowSelection(id: "fourth", in: table))
            precondition(state.activationDestination(forRowID: "fourth", in: table) == nil)
            precondition(state.activationDestination(forRowID: "third", in: table) == nil, "row without destination returns nil")
            precondition(state.activationDestination(forRowID: "second", in: table) == "/items/second")
            precondition(state.toggleRowSelection(id: "second", in: table))
            precondition(state.selectedID == "second" && state.wire == #"["second"]"#)
            precondition(state.toggleRowSelection(id: "second", in: table))
            precondition(state.selectedID == nil && state.wire == "[]")
            precondition(state.selectRow(id: "second", in: table))

            // Back / refresh reconciliation: preserves sort & selection while valid, clears disabled/removed row.
            let refreshedSame = try decoder.decode(MobileTable.self, from: Data(#"""
            {"columns":[{"id":"name","label":"Name","sort":"text"},{"id":"count","label":"Count","sort":"integer"}],"rows":[{"id":"second","cells":["Tape","99"]},{"id":"first","cells":["box","10"]}],"selection":{"key":"stock"}}
            """#.utf8))
            state.reconcile(with: refreshedSame)
            precondition(state.order.activeColumn == "name" && state.order.isDescending, "sort order preserved across refresh/Back")
            precondition(state.selectedID == "second", "selected enabled row preserved across refresh/Back")

            let refreshedDisabledAndUnsortable = try decoder.decode(MobileTable.self, from: Data(#"""
            {"columns":[{"id":"name","label":"Name"},{"id":"count","label":"Count","sort":"integer"}],"rows":[{"id":"second","cells":["Tape","99"],"disabled":true}],"order":{"column":"count"},"selection":{"key":"stock"}}
            """#.utf8))
            state.reconcile(with: refreshedDisabledAndUnsortable)
            precondition(state.order.activeColumn == "count" && !state.order.isDescending, "falls back when previous sort column is no longer sortable")
            precondition(state.selectedID == nil && state.wire == "[]", "clears selection when row becomes disabled")
        }

        // 3. Collection grid: wire decoding, responsive columns, selection cap, stale/disabled/busy guards, AX.
        do {
            let gridData = try Data(contentsOf: URL(fileURLWithPath: args[2]))
            let response = try decoder.decode(MobileResponse.self, from: gridData)
            guard let list = response.screen?.list, let grid = list.grid else { preconditionFailure("missing grid") }
            precondition(grid.columns == 4 && list.rows.count == 4)
            precondition(list.header == "Inventory" && list.footer == "Tap a tile" && list.empty == "No tiles.")
            precondition(list.rows[0].metadata == "NEW" && list.rows[0].icon == "file")

            // Responsive column counts & contract bounds (1..6).
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 0, declaredColumns: 4) == 1)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: -40, declaredColumns: 4) == 1)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 160, declaredColumns: 4) == 1)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 390, declaredColumns: 4) == 2)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 834, declaredColumns: 4) == 4)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 1400, declaredColumns: 6) == 6)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 1400, declaredColumns: 10) == 6, "clamped to contract maximum 6")
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 1400, declaredColumns: 0) == 1, "clamped to minimum 1")
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 834, declaredColumns: 6, isAccessibilityCategory: true) == 2, "accessibility sizes cap columns for legibility")

            // Stale / invalid index safety.
            precondition(MobileGridState.tile(at: -1, in: list.rows) == nil)
            precondition(MobileGridState.tile(at: 4, in: list.rows) == nil)
            precondition(MobileGridState.tile(at: 0, in: list.rows)?.id == "alpha")
            precondition(MobileGridState.tile(id: "missing", in: list.rows) == nil)

            // Busy / loading / disabled gating for activation and selection.
            let alpha = list.rows[0]
            let beta = list.rows[1]
            let gamma = list.rows[2]
            let locked = list.rows[3]
            precondition(MobileGridState.activationDestination(for: alpha, busy: false, loading: false) == "/items/alpha")
            precondition(MobileGridState.activationDestination(for: alpha, busy: true, loading: false) == nil)
            precondition(MobileGridState.activationDestination(for: alpha, busy: false, loading: true) == nil)
            precondition(MobileGridState.activationDestination(for: gamma, busy: false, loading: false) == nil)
            precondition(MobileGridState.activationDestination(for: locked, busy: false, loading: false) == nil)
            precondition(MobileGridState.canToggleSelection(beta, selection: list.selection, busy: false, loading: false))
            precondition(!MobileGridState.canToggleSelection(beta, selection: list.selection, busy: true, loading: false))
            precondition(!MobileGridState.canToggleSelection(locked, selection: list.selection, busy: false, loading: false))
            precondition(!MobileGridState.canToggleSelection(beta, selection: nil, busy: false, loading: false))

            // SelectionMax enforcement & reconcile after reflow/disable.
            var selection = MobileListSelectionState(list.selection)
            precondition(selection.wire == #"["alpha"]"#)
            precondition(!selection.toggle(locked, maximum: 2))
            precondition(selection.toggle(beta, maximum: 2))
            precondition(selection.wire == #"["alpha","beta"]"#)
            precondition(!selection.toggle(gamma, maximum: 2), "SelectionMax=2 blocks third tile")
            // Reflow reverses rows and disables beta -> beta is dropped, alpha survives.
            let reflowed = try decoder.decode([MobileRow].self, from: Data(#"""
            [{"id":"gamma","title":"Gamma","destination":""},{"id":"beta","title":"Beta","destination":"/items/beta","disabled":true},{"id":"alpha","title":"Alpha","destination":"/items/alpha"}]
            """#.utf8))
            selection.reconcile(reflowed)
            precondition(selection.wire == #"["alpha"]"#, "disabled tile pruned, surviving enabled tile preserved after reflow")
            precondition(selection.toggle(gamma, maximum: 2))
            precondition(selection.wire == #"["alpha","gamma"]"#)

            // Grid VoiceOver accessibility strings.
            precondition(MobileGridState.tileAccessibilityLabel(alpha) == "Alpha, NEW, First item")
            precondition(MobileGridState.tileAccessibilityValue(selected: true, selectable: true, disabled: false) == "Selected")
            precondition(MobileGridState.tileAccessibilityValue(selected: false, selectable: true, disabled: false) == "Not selected")
            precondition(MobileGridState.tileAccessibilityValue(selected: false, selectable: true, disabled: true) == "Disabled")
            precondition(MobileGridState.tileAccessibilityValue(selected: false, selectable: false, disabled: false) == nil)
        }

        // 4. Read-only rich text: wire decoding, UTF-16 ranges, literal markup, safe link guard.
        do {
            let richData = try Data(contentsOf: URL(fileURLWithPath: args[3]))
            let response = try decoder.decode(MobileResponse.self, from: richData)
            guard let spans = response.screen?.richText else { preconditionFailure("missing richText") }
            precondition(spans.count == 4)
            let doc = MobileRichTextDocument(spans)
            precondition(doc.plainText == "🎉 Saturday\n{\\rtf1 <b>literal</b>}\nCafé")
            precondition(doc.runs.count == 4)
            // "🎉 " is 3 UTF-16 code units (surrogate pair + space).
            precondition(doc.runs[0] == MobileRichTextRun(location: 0, length: 3, bold: false))
            precondition(doc.runs[1] == MobileRichTextRun(location: 3, length: 8, bold: true))
            precondition(doc.runs[2].bold == false && doc.runs[2].location == 11)
            let nsPlain = doc.plainText as NSString
            precondition(nsPlain.substring(with: doc.runs[1].nsRange) == "Saturday")
            precondition(nsPlain.substring(with: doc.runs[3].nsRange) == "Café" && doc.runs[3].bold)

            // Span count cap at 64.
            let oversized = Array(repeating: MobileTextSpan(text: "x", bold: true), count: 70)
            precondition(MobileRichTextDocument(oversized).spans.count == 64)

            // Safe link guard: allows only http/https, rejects all dangerous/non-web schemes.
            var opened: [String] = []
            for allowed in ["https://example.com/docs", "http://example.org:8080/path?q=1"] {
                let ok = MobileRichTextLinkGuard.open(URL(string: allowed)!) { url in
                    opened.append(url.absoluteString)
                    return true
                }
                precondition(ok, "expected valid web URL to be allowed: \(allowed)")
            }
            precondition(opened == ["https://example.com/docs", "http://example.org:8080/path?q=1"])

            opened.removeAll()
            for blocked in [
                "javascript:alert(1)",
                "file:///etc/passwd",
                "tel:+15551234567",
                "sms:+15551234567",
                "mailto:user@example.com",
                "data:text/html,<script>alert(1)</script>",
                "ftp://example.com/file",
                "myapp://internal/route",
                "https://user:pass@example.com/secret",
                "about:blank",
            ] {
                if let url = URL(string: blocked) {
                    let ok = MobileRichTextLinkGuard.open(url) { target in
                        opened.append(target.absoluteString)
                        return true
                    }
                    precondition(!ok, "dangerous or non-web URL must be rejected: \(blocked)")
                }
            }
            precondition(opened.isEmpty, "rejected schemes must never invoke opener")
        }
    }
}
`

func TestUIKitGridDisposalAndRefreshOwnership(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, `
import UIKit

private final class ReadBackend {
    private let lock = NSLock()
    private(set) var release = DispatchSemaphore(value: 0)
    private var started = false
    private var closed: [String] = []

    var isReading: Bool { lock.withLock { started } }
    var retired: [String] { lock.withLock { closed } }

    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        switch request["kind"] as? String {
        case "open":
            if request["route"] as? String == "/item/128" {
                return #"{"version":1,"instance":"row","screen":{"route":"/item/128","title":"Last row","text":"Details"}}"#
            }
            lock.withLock { started = true }
            precondition(release.wait(timeout: .now() + 10) == .success)
            return #"{"version":1,"instance":"refresh","screen":{"route":"/list","title":"New content","text":"Details"}}"#
        case "close":
            lock.withLock { closed.append(request["instance"] as! String) }
        default:
            preconditionFailure("Unexpected command")
        }
        return #"{"version":1}"#
    }
}

@main
enum GridOwnershipChecks {
    static func wait(_ message: String, for ready: () -> Bool) {
        let end = Date().addingTimeInterval(5)
        while !ready() && Date() < end {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        precondition(ready(), message)
    }

    static func main() throws {
        let parent = UIViewController()
        parent.loadViewIfNeeded()
        parent.view.frame = CGRect(x: 0, y: 0, width: 500, height: 500)
        weak var mounted: MobileCollectionGridView?
        autoreleasepool {
            let grid = MobileCollectionGridView(columns: 3)
            grid.frame = parent.view.bounds
            parent.view.addSubview(grid)
            grid.layoutIfNeeded()
            mounted = grid
        }
        precondition(mounted != nil, "Grid must be mounted before removal")
        autoreleasepool { mounted?.removeFromSuperview() }
        wait("Removed grid retained its layout owner") { mounted == nil }
        func listReply(_ layout: [String: Any], rows: Int) throws -> MobileReply {
            var list = layout
            list["rows"] = (0..<rows).map { index in
                ["id": "item-\(index)", "title": "Item \(index)", "destination": "/item/\(index)"]
            }
            return try JSONDecoder().decode(MobileReply.self, from: JSONSerialization.data(withJSONObject: [
                "version": 1,
                "instance": "list-source",
                "screen": ["route": "/list", "title": "Items", "list": list],
            ]))
        }
        let gridReply = try listReply([
            "grid": ["columns": 3],
            "selection": ["key": "selected", "selected": ["item-0"]],
        ], rows: 3)
        let flatReply = try listReply([:], rows: 129)
        let listBackend = ReadBackend()
        let listHost = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/list" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: listBackend.command))
        let listController = NativeScreenController(gridReply.screen!, host: listHost, reply: gridReply)
        let navigation = UINavigationController(rootViewController: listController)
        func selectionButton() -> UIBarButtonItem? {
            listController.navigationItem.leftBarButtonItems?.first { $0.accessibilityIdentifier == "native.selection-mode" }
        }
        listController.loadViewIfNeeded()
        precondition(listController.view.subviews.contains { $0 is MobileCollectionGridView })
        precondition(selectionButton()?.title == "Done", "The preselected grid must start in selection mode")
        listController.applyRefreshedList(flatReply.screen!, list: flatReply.screen!.list!, values: [:])
        let table = listController.view.subviews.compactMap { $0 as? UITableView }.first!
        precondition(table.numberOfRows(inSection: 0) == 129, "Grid-to-list refresh must display all 129 rows")
        precondition(selectionButton() == nil, "The refreshed list has no selection control")
        table.delegate?.tableView?(table, didSelectRowAt: IndexPath(row: 128, section: 0))
        wait("A flat row tap must push its destination after grid selection disappears") {
            (navigation.topViewController as? NativeScreenController)?.route == "/item/128"
        }
        navigation.popViewController(animated: false)
        precondition(!listController.view.subviews.contains { $0 is MobileCollectionGridView })
        listController.applyRefreshedList(gridReply.screen!, list: gridReply.screen!.list!, values: [:])
        precondition(table.superview == nil, "List-to-grid refresh must unmount the old table")
        precondition(listController.view.subviews.contains { $0 is MobileCollectionGridView })
        precondition(selectionButton()?.title == "Done", "The restored grid must use its own initial selection")
        var listReplyDelivered = false
        precondition(listController.openReadOnlyRefresh(keeping: \.list) { _ in listReplyDelivered = true })
        wait("List refresh was not sent") { listBackend.isReading }
        listBackend.release.signal()
        wait("Different content from a grid refresh was not closed") { listBackend.retired.contains("refresh") }
        precondition(listReplyDelivered && listController.view.subviews.contains { $0 is MobileCollectionGridView })

        for late in [false, true] {
            let backend = ReadBackend()
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/list" },
                render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
                command: backend.command))
            let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
                {"version":1,"instance":"source","screen":{"route":"/list","title":"Rich",
                 "richText":[{"text":"Original"}]}}
                """#.utf8))
            var controller: NativeScreenController? = NativeScreenController(reply.screen!, host: host, reply: reply)
            var delivered = false
            precondition(controller!.openReadOnlyRefresh(keeping: \.richText) { _ in delivered = true })
            wait("Refresh request was not sent") { backend.isReading }
            if late {
                controller!.closeSession()
                controller = nil
            }
            backend.release.signal()
            wait("Unused screen instance was not closed") { backend.retired.contains("refresh") }
            precondition(delivered != late)
        }
    }
}
`)
}
