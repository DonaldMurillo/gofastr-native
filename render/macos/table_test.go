package macos

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestTableCapabilityAndGalleryFixture(t *testing.T) {
	if _, err := Sources.ReadFile("GofastrMacTable.swift"); err != nil {
		t.Fatalf("missing GofastrMacTable.swift: %v", err)
	}
	source, err := Sources.ReadFile("GofastrMac.swift")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), `"table/v1": "available"`) {
		t.Fatal(`GofastrMac.swift does not advertise "table/v1": "available"`)
	}

	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(context.Background(), nativeui.Command{
		Version: nativeui.ProtocolVersion,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "appkit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilityTable:      nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello failed: %+v", hello.Error)
	}
	opened := rt.Handle(context.Background(), nativeui.Command{
		Version:    nativeui.ProtocolVersion,
		Kind:       "open",
		Connection: hello.Connection,
		Route:      "/gallery/table",
	})
	if opened.Error != nil || opened.Screen == nil || opened.Screen.Table == nil {
		t.Fatalf("open /gallery/table failed: %+v", opened)
	}
	if len(opened.Screen.Table.Columns) != 3 || len(opened.Screen.Table.Rows) != 3 {
		t.Fatalf("unexpected gallery table shape: %+v", opened.Screen.Table)
	}
}

func writeTableFixtures(t *testing.T, dir string) {
	t.Helper()
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(context.Background(), nativeui.Command{
		Version: nativeui.ProtocolVersion,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "appkit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilityTable:      nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	galleryReply, err := rt.CommandJSON(context.Background(), `{"version":1,"kind":"open","connection":"`+hello.Connection+`","route":"/gallery/table"}`)
	if err != nil {
		t.Fatalf("open /gallery/table: %v", err)
	}

	edgeScreen := nativeui.Screen{
		Route: "/edge-table",
		Title: "Edge Cases",
		Values: map[string]string{
			"pick": `["r_zero"]`,
		},
		Actions: []nativeui.Action{{ID: "apply", Label: "Apply", Primary: true}},
		Table: &nativeui.Table{
			Columns: []nativeui.TableColumn{
				{ID: "name", Label: "Name", Sort: nativeui.TableSortText},
				{ID: "count", Label: "Count", Sort: nativeui.TableSortInteger},
				{ID: "unit", Label: "Unit"},
			},
			Order: nativeui.TableOrder{Column: "count", Descending: true},
			Selection: &nativeui.Selection{
				Key:      "pick",
				Selected: []string{"r_zero"},
				Maximum:  1,
			},
			Rows: []nativeui.TableRow{
				{ID: "r_max", Cells: []string{"box", "9223372036854775807", "u"}, Destination: "/item/max"},
				{ID: "r_neg10", Cells: []string{"Tape", "-10", "u"}, Destination: "/item/neg10"},
				{ID: "r_tie1", Cells: []string{"box", "02", "u"}},
				{ID: "r_min", Cells: []string{"e\u0301", "-9223372036854775808", "u"}, Destination: "/item/min"},
				{ID: "r_disabled", Cells: []string{"Beta", "10", "u"}, Destination: "/item/disabled", Disabled: true},
				{ID: "r_tie2", Cells: []string{"\u00e9", "2", "u"}, Destination: "/item/tie2"},
				{ID: "r_zero", Cells: []string{"alpha", "0", "u"}, Destination: "/item/zero"},
				{ID: "r_neg2", Cells: []string{"tape", "-2", "u"}},
			},
		},
	}
	edgeBytes, err := json.Marshal(nativeui.Reply{
		Version:  nativeui.ProtocolVersion,
		Instance: "edge-1",
		Screen:   &edgeScreen,
	})
	if err != nil {
		t.Fatal(err)
	}

	emptyDefaultBytes, err := json.Marshal(nativeui.Reply{
		Version:  nativeui.ProtocolVersion,
		Instance: "empty-default",
		Screen: &nativeui.Screen{
			Route: "/empty-default",
			Title: "Empty Default",
			Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{{ID: "item", Label: "Item", Sort: nativeui.TableSortText}},
				Rows:    nil,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	emptyCustomBytes, err := json.Marshal(nativeui.Reply{
		Version:  nativeui.ProtocolVersion,
		Instance: "empty-custom",
		Screen: &nativeui.Screen{
			Route: "/empty-custom",
			Title: "Empty Custom",
			Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{{ID: "item", Label: "Item"}},
				Rows:    []nativeui.TableRow{},
				Empty:   "No stock records.",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	fixtures := map[string][]byte{
		"gallery_table_reply.json": []byte(galleryReply),
		"edge_table_reply.json":    edgeBytes,
		"empty_default_reply.json": emptyDefaultBytes,
		"empty_custom_reply.json":  emptyCustomBytes,
	}
	for name, content := range fixtures {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

const tableChecks = `
func loadTableFixture(_ name: String, in dir: URL) throws -> String {
    try String(contentsOf: dir.appendingPathComponent(name), encoding: .utf8)
}

func makeKeyEvent(keyCode: UInt16, characters: String = "") -> NSEvent {
    NSEvent.keyEvent(
        with: .keyDown,
        location: .zero,
        modifierFlags: [],
        timestamp: 0,
        windowNumber: 0,
        context: nil,
        characters: characters,
        charactersIgnoringModifiers: characters,
        isARepeat: false,
        keyCode: keyCode
    )!
}

func checkTableDecodingAndSorting(in dir: URL) throws {
    // 1. Real Go-marshaled Gallery /gallery/table reply.
    let galleryReply = try decodeReply(loadTableFixture("gallery_table_reply.json", in: dir))
    let galleryScreen = galleryReply.screen!
    let galleryTable = galleryScreen.table!
    expect(galleryScreen.route == "/gallery/table" && galleryScreen.title == "Stock counts", "decoded gallery table screen")
    expect(galleryTable.columns.map(\.id) == ["item", "count", "unit"], "gallery table column IDs")
    expect(galleryTable.columns.map(\.sort) == ["text", "integer", nil], "gallery table column sort kinds")
    expect(galleryTable.rows.map(\.id) == ["boxes", "labels", "tape"], "gallery table row IDs")
    expect(galleryTable.selection?.key == "item", "gallery table selection key")
    expect(galleryTable.effectiveOrder == .none, "gallery table starts in source order")
    expect(galleryTable.orderedRows(for: MacTableOrder(column: "count", descending: false)).map(\.id) == ["labels", "tape", "boxes"],
           "gallery count sorts numerically (2 < 4 < 10), not lexicographically")
    expect(galleryTable.orderedRows(for: MacTableOrder(column: "count", descending: true)).map(\.id) == ["boxes", "tape", "labels"],
           "gallery count sorts descending numerically")

    // 2. Real Go-marshaled edge-case table (Int64.min/max, negatives, ties, UTF-8 text).
    let edgeReply = try decodeReply(loadTableFixture("edge_table_reply.json", in: dir))
    let edgeTable = edgeReply.screen!.table!
    expect(edgeTable.effectiveOrder == MacTableOrder(column: "count", descending: true), "initial descending order decoded")
    expect(edgeTable.initialSelectedID() == "r_zero", "initial enabled selection decoded")

    let intAsc = edgeTable.orderedRows(for: MacTableOrder(column: "count", descending: false)).map(\.id)
    expect(intAsc == ["r_min", "r_neg10", "r_neg2", "r_zero", "r_tie1", "r_tie2", "r_disabled", "r_max"],
           "Int64 ascending preserves Int64.min/max, signed negatives, and source-order tie (r_tie1 before r_tie2)")

    let intDesc = edgeTable.orderedRows(for: MacTableOrder(column: "count", descending: true)).map(\.id)
    expect(intDesc == ["r_max", "r_disabled", "r_tie1", "r_tie2", "r_zero", "r_neg2", "r_neg10", "r_min"],
           "Int64 descending preserves source-order tie (r_tie1 before r_tie2)")

    let textAsc = edgeTable.orderedRows(for: MacTableOrder(column: "name", descending: false)).map(\.id)
    expect(textAsc == ["r_disabled", "r_neg10", "r_zero", "r_max", "r_tie1", "r_min", "r_neg2", "r_tie2"],
           "case-sensitive UTF-8 ascending orders ASCII uppercase before lowercase, decomposed e+combining before composed e-acute, and preserves ties (r_max before r_tie1)")

    let textDesc = edgeTable.orderedRows(for: MacTableOrder(column: "name", descending: true)).map(\.id)
    expect(textDesc == ["r_tie2", "r_neg2", "r_min", "r_max", "r_tie1", "r_zero", "r_neg10", "r_disabled"],
           "case-sensitive UTF-8 descending preserves source-order tie (r_max before r_tie1)")

    expect(edgeTable.nextOrder(clicking: "unit", current: .none) == nil, "non-sortable column refuses sort")
    let firstClick = edgeTable.nextOrder(clicking: "name", current: .none)!
    expect(firstClick == MacTableOrder(column: "name", descending: false), "first click sorts ascending")
    let secondClick = edgeTable.nextOrder(clicking: "name", current: firstClick)!
    expect(secondClick == MacTableOrder(column: "name", descending: true), "second click flips descending")
    let thirdClick = edgeTable.nextOrder(clicking: "name", current: secondClick)!
    expect(thirdClick == MacTableOrder(column: "name", descending: false), "third click cycles back to ascending")
    let switchCol = edgeTable.nextOrder(clicking: "count", current: secondClick)!
    expect(switchCol == MacTableOrder(column: "count", descending: false), "switching to another column starts ascending")

    // Integer column text fallback if malformed non-integer cells arrive.
    let fallbackTable = MacTable(
        columns: [MacTableColumn(id: "n", label: "N", sort: "integer")],
        rows: [
            MacTableRow(id: "a", cells: ["beta"]),
            MacTableRow(id: "b", cells: ["Alpha"]),
            MacTableRow(id: "c", cells: ["Alpha"]),
        ]
    )
    expect(fallbackTable.orderedRows(for: MacTableOrder(column: "n", descending: false)).map(\.id) == ["b", "c", "a"],
           "integer column falls back to case-sensitive UTF-8 with stable ties")
    expect(fallbackTable.orderedRows(for: MacTableOrder(column: "n", descending: true)).map(\.id) == ["a", "b", "c"],
           "integer column fallback descending keeps source tie order")

    // 3. Empty tables (nil/null rows and custom message).
    let emptyDefault = try decodeReply(loadTableFixture("empty_default_reply.json", in: dir)).screen!.table!
    expect(emptyDefault.rows.isEmpty && emptyDefault.emptyMessage == "No rows.", "nil Go slice decodes as empty table with default message")
    let emptyCustom = try decodeReply(loadTableFixture("empty_custom_reply.json", in: dir)).screen!.table!
    expect(emptyCustom.rows.isEmpty && emptyCustom.emptyMessage == "No stock records.", "custom empty message preserved")
}

func checkTableViewBehavior(in dir: URL) throws {
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 460, height: 320),
                          styleMask: [.titled, .resizable], backing: .buffered, defer: false)
    let pane = MacPaneController(column: .detail)
    window.contentViewController = pane
    window.orderFront(nil)
    defer { window.orderOut(nil) }

    var openedDestinations: [String] = []
    var selectionEvents: [[String]] = []
    var interactive = true
    pane.canInteractTable = { interactive }
    pane.onOpenTableRow = { openedDestinations.append($0) }
    pane.onTableSelectionChange = { selectionEvents.append($0) }

    let edgeReply = try decodeReply(loadTableFixture("edge_table_reply.json", in: dir))
    let edgeSession = MacSession(instance: "e1", screen: edgeReply.screen!, editor: nil)
    pane.show(edgeSession)
    pane.view.layoutSubtreeIfNeeded()

    let ctrl = pane.dataTable
    let tv = ctrl.tableView
    expect(tv.headerView != nil, "table uses native NSTableHeaderView")
    expect(ctrl.scrollView.hasVerticalScroller && ctrl.scrollView.hasHorizontalScroller,
           "table scroll view supports vertical and horizontal scrolling")
    expect(ctrl.emptyLabel.isHidden, "non-empty table hides empty label")
    expect(ctrl.selectedRowID == "r_zero" && pane.selectedTableRowIDs == ["r_zero"], "initial selection applied")
    expect(edgeSession.values["pick"] == #"["r_zero"]"#, "initial selection synced to session values")

    // Accessible headers reflect initial sort (count descending).
    let nameCol = tv.tableColumns[0]
    let countCol = tv.tableColumns[1]
    let unitCol = tv.tableColumns[2]
    expect(nameCol.title == "Name" && nameCol.headerCell.accessibilityLabel() == "Name" &&
           nameCol.headerCell.accessibilityHelp() == "Click to sort ascending", "unsorted sortable header metadata")
    expect(countCol.title == "↓ Count" && countCol.headerCell.accessibilityLabel() == "Count, sorted descending" &&
           countCol.headerCell.accessibilityHelp() == "Click to sort ascending", "descending sorted header metadata")
    expect(unitCol.title == "Unit" && unitCol.headerCell.accessibilityLabel() == "Unit" &&
           unitCol.headerCell.accessibilityHelp() == nil, "non-sortable header metadata")

    // Clicking count flips to ascending, keeping r_zero selected at its new display index.
    ctrl.tableView(tv, didClick: countCol)
    expect(ctrl.order == MacTableOrder(column: "count", descending: false), "clicking active header toggles ascending")
    expect(countCol.title == "↑ Count" && countCol.headerCell.accessibilityLabel() == "Count, sorted ascending" &&
           countCol.headerCell.accessibilityHelp() == "Click to sort descending", "ascending sorted header metadata")
    expect(ctrl.selectedRowID == "r_zero", "sorting keeps selected row ID")
    expect(tv.selectedRow == ctrl.displayedRows.firstIndex(where: { $0.id == "r_zero" }),
           "NSTableView selection follows row ID after sort")

    // Clicking non-sortable unit header does nothing.
    ctrl.tableView(tv, didClick: unitCol)
    expect(ctrl.order == MacTableOrder(column: "count", descending: false), "non-sortable column click ignored")
    expect(unitCol.title == "Unit", "non-sortable column gets no sort arrow")

    // Disabled row refuses selection and keeps prior selection.
    let disabledIdx = ctrl.displayedRows.firstIndex(where: { $0.id == "r_disabled" })!
    expect(!ctrl.tableView(tv, shouldSelectRow: disabledIdx), "shouldSelectRow refuses disabled row")
    let proposedDisabled = ctrl.tableView(tv, selectionIndexesForProposedSelection: IndexSet(integer: disabledIdx))
    expect(proposedDisabled == tv.selectedRowIndexes, "proposing disabled row keeps current valid selection")
    expect(!ctrl.selectRow(at: disabledIdx, userInitiated: true), "selectRow refuses disabled row")
    expect(!ctrl.activateRow(at: disabledIdx), "activateRow refuses disabled row even with destination")
    expect(openedDestinations.isEmpty, "disabled row never navigates")

    // Keyboard Down skips disabled row (order count asc: r_min, r_neg10, r_neg2, r_zero, r_tie1, r_tie2, r_disabled, r_max).
    expect(ctrl.selectRow(id: "r_tie2", userInitiated: true), "select row before disabled row")
    tv.keyDown(with: makeKeyEvent(keyCode: 125))
    expect(ctrl.selectedRowID == "r_max", "Down arrow skips disabled row r_disabled to r_max")
    tv.keyDown(with: makeKeyEvent(keyCode: 126))
    expect(ctrl.selectedRowID == "r_tie2", "Up arrow skips disabled row r_disabled back to r_tie2")

    // Row activation via Return and keypad Enter.
    tv.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    tv.keyDown(with: makeKeyEvent(keyCode: 76, characters: "\r"))
    expect(openedDestinations == ["/item/tie2", "/item/tie2"], "Return and keypad Enter navigate to selected row destination")

    // Row without destination does not navigate.
    expect(ctrl.selectRow(id: "r_tie1", userInitiated: true), "select enabled row without destination")
    tv.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    expect(openedDestinations.count == 2, "row without destination does not navigate")

    // VoiceOver press on cell activates enabled row and refuses disabled row.
    let maxIdx = ctrl.displayedRows.firstIndex(where: { $0.id == "r_max" })!
    let maxCell = ctrl.tableView(tv, viewFor: nameCol, row: maxIdx) as! MacDataTableCellView
    expect(maxCell.accessibilityPerformPress(), "VO press activates enabled row with destination")
    expect(openedDestinations.last == "/item/max", "VO press navigates to row destination")
    let disabledCell = ctrl.tableView(tv, viewFor: nameCol, row: disabledIdx) as! MacDataTableCellView
    expect(!disabledCell.accessibilityPerformPress(), "VO press refuses disabled row")

    // Busy/modal gating via canInteract.
    interactive = false
    let orderBeforeBlock = ctrl.order
    let selectedBeforeBlock = ctrl.selectedRowID
    let openedBeforeBlock = openedDestinations.count
    ctrl.tableView(tv, didClick: nameCol)
    expect(ctrl.order == orderBeforeBlock, "canInteract=false blocks sorting")
    expect(!ctrl.tableView(tv, shouldSelectRow: 0), "canInteract=false blocks shouldSelectRow")
    expect(ctrl.tableView(tv, selectionIndexesForProposedSelection: IndexSet(integer: 0)) == tv.selectedRowIndexes,
           "canInteract=false blocks selection change")
    tv.keyDown(with: makeKeyEvent(keyCode: 125))
    tv.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    expect(ctrl.selectedRowID == selectedBeforeBlock, "canInteract=false blocks keyboard selection")
    expect(openedDestinations.count == openedBeforeBlock, "canInteract=false blocks row activation")
    expect(!ctrl.activateRow(at: maxIdx), "canInteract=false blocks double-click / programmatic activation")
    interactive = true

    // Same-route preservation: sort order, selection, scroll position, and focus across refreshes.
    func makeTallTable(route: String, countSortable: Bool = true, disableID: String? = nil, omitID: String? = nil) -> MacScreen {
        var rows: [MacTableRow] = []
        for i in 1...40 {
            let id = "r\(i)"
            if id == omitID { continue }
            rows.append(MacTableRow(id: id, cells: ["Item \(i)", "\(i * 3)", "pcs"],
                                    destination: "/tall/\(id)", disabled: id == disableID))
        }
        let table = MacTable(
            columns: [
                MacTableColumn(id: "name", label: "Name", sort: "text"),
                MacTableColumn(id: "count", label: "Count", sort: countSortable ? "integer" : nil),
                MacTableColumn(id: "unit", label: "Unit", sort: nil),
            ],
            rows: rows,
            selection: MacListSelection(key: "picked", selected: ["r5"], maximum: 1)
        )
        return MacScreen(route: route, title: "Tall", prompt: nil, text: nil, richText: nil, actions: nil, appMenu: nil, list: nil, table: table,
                         form: nil, tabs: nil, activeTab: nil, values: nil, notificationAreaMenu: nil, fileDropAction: nil, filePreview: nil, images: nil,
                         attachments: nil, components: nil)
    }

    let tall1 = MacSession(instance: "tall-1", screen: makeTallTable(route: "/tall"), editor: nil)
    pane.show(tall1)
    pane.view.layoutSubtreeIfNeeded()
    expect(ctrl.order == .none && ctrl.selectedRowID == "r5", "navigating to new route resets order and adopts initial selection")
    expect(ctrl.scrollView.contentView.bounds.origin == .zero, "navigating to new route resets scroll to origin")

    ctrl.sortByColumn(id: "count")
    ctrl.sortByColumn(id: "count") // descending
    expect(ctrl.selectRow(id: "r20", userInitiated: true), "select r20")
    expect(window.makeFirstResponder(tv), "focus table view")
    ctrl.scrollView.contentView.scroll(to: NSPoint(x: 0, y: 180))
    ctrl.scrollView.reflectScrolledClipView(ctrl.scrollView.contentView)
    let scrolledY = ctrl.scrollView.contentView.bounds.origin.y
    expect(scrolledY >= 150, "scrolled down before refresh")

    // Refresh on same route keeps sort order, selection, scroll position, and focus.
    let tall2 = MacSession(instance: "tall-2", screen: makeTallTable(route: "/tall"), editor: nil)
    pane.show(tall2)
    expect(ctrl.order == MacTableOrder(column: "count", descending: true), "same-route refresh preserves sort order")
    expect(ctrl.selectedRowID == "r20" && tall2.values["picked"] == #"["r20"]"#, "same-route refresh preserves selected ID")
    expect(abs(ctrl.scrollView.contentView.bounds.origin.y - scrolledY) < 1.0, "same-route refresh preserves scroll position")
    expect(window.firstResponder === tv, "same-route refresh preserves keyboard focus")

    // Refresh where selected row becomes disabled prunes selection.
    let tallDisabled = MacSession(instance: "tall-3", screen: makeTallTable(route: "/tall", disableID: "r20"), editor: nil)
    pane.show(tallDisabled)
    expect(ctrl.selectedRowID == nil && tv.selectedRow == -1 && tallDisabled.values["picked"] == "[]",
           "same-route refresh prunes newly disabled row")

    // Refresh where selected row is removed prunes selection.
    expect(ctrl.selectRow(id: "r21", userInitiated: true), "select r21")
    let tallRemoved = MacSession(instance: "tall-4", screen: makeTallTable(route: "/tall", omitID: "r21"), editor: nil)
    pane.show(tallRemoved)
    expect(ctrl.selectedRowID == nil && tv.selectedRow == -1 && tallRemoved.values["picked"] == "[]",
           "same-route refresh prunes removed row")

    // Refresh where sorted column is no longer sortable resets order cleanly.
    let tallUnsortable = MacSession(instance: "tall-5", screen: makeTallTable(route: "/tall", countSortable: false), editor: nil)
    pane.show(tallUnsortable)
    expect(ctrl.order == .none, "losing sortability on active column falls back cleanly")

    // Navigating to a different route resets order, selection, and scroll.
    ctrl.sortByColumn(id: "name")
    expect(ctrl.selectRow(id: "r1", userInitiated: true), "select r1 before route change")
    ctrl.scrollView.contentView.scroll(to: NSPoint(x: 0, y: 120))
    ctrl.scrollView.reflectScrolledClipView(ctrl.scrollView.contentView)
    let otherRoute = MacSession(instance: "tall-6", screen: makeTallTable(route: "/other-tall"), editor: nil)
    pane.show(otherRoute)
    expect(ctrl.order == .none && ctrl.selectedRowID == "r5" && ctrl.scrollView.contentView.bounds.origin == .zero,
           "different route resets order, selection, and scroll")

    // Empty states.
    let emptyDefScreen = try decodeReply(loadTableFixture("empty_default_reply.json", in: dir)).screen!
    pane.show(MacSession(instance: "ed", screen: emptyDefScreen, editor: nil))
    expect(!ctrl.emptyLabel.isHidden && ctrl.emptyLabel.stringValue == "No rows.", "empty table shows default message")

    let emptyCustScreen = try decodeReply(loadTableFixture("empty_custom_reply.json", in: dir)).screen!
    pane.show(MacSession(instance: "ec", screen: emptyCustScreen, editor: nil))
    expect(!ctrl.emptyLabel.isHidden && ctrl.emptyLabel.stringValue == "No stock records.", "empty table shows custom message")

    // Wide 8-column table exceeds viewport width for horizontal scrolling.
    let wideCols = (1...8).map { MacTableColumn(id: "c\($0)", label: "Column Header \($0)", sort: "text") }
    let wideRow = MacTableRow(id: "w1", cells: (1...8).map { "Wide cell value number \($0)" })
    let wideScreen = MacScreen(route: "/wide", title: "Wide", prompt: nil, text: nil, richText: nil, actions: nil, appMenu: nil, list: nil,
                               table: MacTable(columns: wideCols, rows: [wideRow]), form: nil, tabs: nil,
                               activeTab: nil, values: nil, notificationAreaMenu: nil, fileDropAction: nil, filePreview: nil, images: nil, attachments: nil, components: nil)
    pane.show(MacSession(instance: "w1", screen: wideScreen, editor: nil))
    pane.view.layoutSubtreeIfNeeded()
    expect(tv.frame.width > ctrl.scrollView.contentView.bounds.width,
           "wide multi-column table overflows clip view width so horizontal scrolling activates")
}

func checkTableRendererWiring(in dir: URL) throws {
    let log = FileWireLog()
    let galleryJSON = try loadTableFixture("gallery_table_reply.json", in: dir)
    let galleryBase = (try JSONSerialization.jsonObject(with: Data(galleryJSON.utf8)) as! [String: Any])["screen"] as! [String: Any]
    let holdRefresh = DispatchSemaphore(value: 0)
    var refreshCount = 0
    var actionKinds: [String: String] = [:]

    func galleryTableScreen(tapeCount: Int) -> [String: Any] {
        var screen = galleryBase
        var table = screen["table"] as! [String: Any]
        var rows = table["rows"] as! [[String: Any]]
        rows[2]["cells"] = ["Tape", "\(tapeCount)", "rolls"]
        table["rows"] = rows
        screen["table"] = table
        return screen
    }

    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            let data = try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { a, _ in a })
            return String(decoding: data, as: UTF8.self)
        }
        switch input["kind"] as! String {
        case "hello":
            let caps = (input["hello"] as? [String: Any])?["capabilities"] as? [String: String]
            expect(caps?["table/v1"] == "available", "AppKit hello advertises table/v1 as available")
            return try reply(["connection": "tbl-conn"])
        case "open":
            let route = input["route"] as! String
            switch route {
            case "/":
                let root: [String: Any] = [
                    "route": "/", "title": "Gallery",
                    "actions": [["id": "sheet", "label": "Open Sheet", "icon": "info"]],
                    "list": ["rows": [["id": "tbl", "title": "Sortable table", "destination": "/gallery/table"]]],
                ]
                return try reply(["instance": "root-1", "screen": root])
            case "/gallery/table":
                return try reply(["instance": "tbl-\(refreshCount)", "screen": galleryTableScreen(tapeCount: 4 + refreshCount)])
            case "/gallery/table/boxes":
                let form: [String: Any] = [
                    "route": "/gallery/table/boxes", "title": "Boxes",
                    "form": ["fields": [["key": "note", "label": "Stock note", "kind": "multiline", "value": ""]]],
                ]
                return try reply(["instance": "boxes-1", "screen": form])
            case "/sheet":
                return try reply(["instance": "sheet-1", "screen": ["route": "/sheet", "title": "Modal Sheet", "text": "Busy sheet"]])
            default:
                expect(false, "unexpected table route \(route)")
                return try reply()
            }
        case "action":
            let req = input["requestId"] as! String
            let action = input["action"] as! String
            actionKinds[req] = action
            if action == "refresh" {
                expect((input["values"] as? [String: String])?["item"] == #"["boxes"]"#,
                       "screen action receives table selection under selection.key")
                expect(holdRefresh.wait(timeout: .now() + 5) == .success, "release refresh action")
                refreshCount += 1
            }
            return try reply(["response": ["version": 1]])
        case "complete":
            let req = input["requestId"] as! String
            if actionKinds[req] == "sheet" {
                return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet"]]])
            }
            return try reply(["response": ["version": 1]])
        default:
            return try reply()
        }
    })

    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: dir.path, title: "Table Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        holdRefresh.signal()
        host.orderOut(nil)
        renderer.stop()
    }

    func toolbarItem(_ label: String) -> NSToolbarItem? {
        host.toolbar?.items.first { $0.label == label }
    }
    func clickToolbar(_ label: String) {
        let item = toolbarItem(label)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "click toolbar \(label)")
    }

    func galleryList() -> MacTableView? {
        mediaViews(MacTableView.self, in: host.contentView!).first { !$0.isHiddenOrHasHiddenAncestor && $0.numberOfRows == 1 }
    }
    awaitUI("root gallery list opens") {
        log.matching("open").count == 1 && !renderer.isBusy && galleryList() != nil
    }
    // Select the Sortable table row in the content list to open /gallery/table in detail.
    let listView = galleryList()!
    listView.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("gallery table opens in detail") { toolbarItem("Refresh counts") != nil }

    let dataTableView = mediaViews(MacDataTableView.self, in: host.contentView!).first { !$0.isHiddenOrHasHiddenAncestor }!
    let ctrl = dataTableView.delegate as! MacTableController
    expect(ctrl.displayedRows.map(\.id) == ["boxes", "labels", "tape"], "initial table order mounted")

    // Sort by Count ascending, select boxes, and focus the table.
    ctrl.tableView(dataTableView, didClick: dataTableView.tableColumns[1])
    expect(ctrl.displayedRows.map(\.id) == ["labels", "tape", "boxes"], "sorted count ascending")
    expect(ctrl.selectRow(id: "boxes", userInitiated: true), "select boxes row")
    expect(host.makeFirstResponder(dataTableView), "focus data table")

    // Trigger Refresh counts and verify busy gating while action is in flight.
    clickToolbar("Refresh counts")
    awaitUI("refresh action reached backend") { log.matching("action").count == 1 }
    expect(dataTableView.canInteract?() == false, "busy action gates table interactions")
    ctrl.tableView(dataTableView, didClick: dataTableView.tableColumns[0])
    expect(ctrl.order == MacTableOrder(column: "count", descending: false), "busy state blocks sorting")
    expect(!ctrl.selectRow(id: "labels", userInitiated: true), "busy state blocks selection")
    dataTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    expect(log.matching("open").count == 2, "busy state blocks Return activation")

    holdRefresh.signal()
    awaitUI("refresh reloads table screen") {
        log.matching("open").filter { $0["route"] as? String == "/gallery/table" }.count == 2 &&
            ctrl.table?.row(id: "tape")?.cells[1] == "5"
    }
    expect(ctrl.order == MacTableOrder(column: "count", descending: false), "refresh preserves local sort order")
    expect(ctrl.selectedRowID == "boxes", "refresh preserves selected row ID")
    expect(host.firstResponder === dataTableView, "refresh preserves keyboard focus on table")

    // Modal sheet gates table interactions on underlying pane.
    clickToolbar("Open Sheet")
    awaitUI("modal sheet attaches") { host.attachedSheet != nil }
    expect(dataTableView.canInteract?() == false, "modal sheet gates underlying table interactions")
    ctrl.tableView(dataTableView, didClick: dataTableView.tableColumns[0])
    expect(ctrl.order == MacTableOrder(column: "count", descending: false), "modal sheet blocks sorting")
    dataTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    expect(log.matching("open").filter { $0["route"] as? String == "/gallery/table/boxes" }.isEmpty,
           "modal sheet blocks row activation")
    host.endSheet(host.attachedSheet!)
    awaitUI("modal sheet dismissed") { host.attachedSheet == nil }
    expect(dataTableView.canInteract?() == true, "interaction resumes after sheet dismissal")

    // Pressing Return on selected boxes row navigates to /gallery/table/boxes.
    dataTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    awaitUI("Return opens row detail route") {
        log.matching("open").contains { $0["route"] as? String == "/gallery/table/boxes" }
    }
}

func checkRootTableKeepsDetailDraft(in dir: URL) throws {
    let log = FileWireLog()
    let galleryJSON = try loadTableFixture("gallery_table_reply.json", in: dir)
    let galleryBase = (try JSONSerialization.jsonObject(with: Data(galleryJSON.utf8)) as! [String: Any])["screen"] as! [String: Any]
    var refreshCount = 0

    func rootTableScreen() -> [String: Any] {
        var screen = galleryBase
        screen["route"] = "/gallery/table"
        var table = screen["table"] as! [String: Any]
        var rows = table["rows"] as! [[String: Any]]
        rows[2]["cells"] = ["Tape", "\(4 + refreshCount)", "rolls"]
        table["rows"] = rows
        screen["table"] = table
        return screen
    }

    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/gallery/table" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            let data = try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { a, _ in a })
            return String(decoding: data, as: UTF8.self)
        }
        switch input["kind"] as! String {
        case "hello":
            return try reply(["connection": "root-tbl"])
        case "open":
            let route = input["route"] as! String
            if route == "/gallery/table" {
                return try reply(["instance": "rt-\(refreshCount)", "screen": rootTableScreen()])
            }
            let form: [String: Any] = [
                "route": route, "title": "Boxes",
                "form": [
                    "fields": [["key": "note", "label": "Stock note", "kind": "multiline", "value": ""]],
                    "draft": ["key": "stock-note-boxes", "changed": "Draft kept"],
                ],
            ]
            return try reply(["instance": "detail-boxes", "screen": form])
        case "checkpoint":
            let values = input["values"] as! [String: String]
            return try reply(["revision": input["revision"]!, "editor": [
                "baseline": ["note": ""], "values": values, "dirty": true, "pending": false,
                "unknown": false, "restored": false, "draftStored": true, "canLeave": false,
            ]])
        case "action":
            if input["action"] as? String == "refresh" {
                expect((input["values"] as? [String: String])?["item"] == #"["boxes"]"#,
                       "content-column table action sends selected row ID")
                refreshCount += 1
            }
            return try reply(["response": ["version": 1]])
        case "complete":
            return try reply(["response": ["version": 1]])
        default:
            return try reply()
        }
    })

    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: dir.path, title: "Root Table Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }

    awaitUI("root table mounts in content column") {
        mediaViews(MacDataTableView.self, in: host.contentView!).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    let dataTableView = mediaViews(MacDataTableView.self, in: host.contentView!).first { !$0.isHiddenOrHasHiddenAncestor }!
    let ctrl = dataTableView.delegate as! MacTableController
    expect(ctrl.selectRow(id: "boxes", userInitiated: true), "select boxes in root table")
    dataTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    awaitUI("detail editor opens beside root table") {
        mediaViews(MacTextView.self, in: host.contentView!).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    let noteEditor = mediaViews(MacTextView.self, in: host.contentView!).first { !$0.isHiddenOrHasHiddenAncestor }!
    noteEditor.string = "Keep this unsaved stock note"
    noteEditor.didChangeText()

    // Sort and refresh the root table while the detail editor is dirty.
    ctrl.tableView(dataTableView, didClick: dataTableView.tableColumns[1])
    expect(ctrl.displayedRows.map(\.id) == ["labels", "tape", "boxes"], "root table sorted while detail open")
    let refreshItem = host.toolbar!.items.first { $0.label == "Refresh counts" }!
    expect(NSApp.sendAction(refreshItem.action!, to: refreshItem.target, from: refreshItem), "click root refresh")
    awaitUI("root table refreshes") {
        log.matching("open").filter { $0["route"] as? String == "/gallery/table" }.count == 2 &&
            ctrl.table?.row(id: "tape")?.cells[1] == "5"
    }
    expect(ctrl.order == MacTableOrder(column: "count", descending: false) && ctrl.selectedRowID == "boxes",
           "root table keeps sort and selection across refresh")
    expect(noteEditor.string == "Keep this unsaved stock note" && !noteEditor.isHiddenOrHasHiddenAncestor,
           "sorting and refreshing the table keeps the open detail editor and draft intact")
}

func checkTableDetailAndSheetBackPreservation(in dir: URL) throws {
    let log = FileWireLog()
    var actionKinds: [String: String] = [:]
    var actionValues: [String: [String: String]] = [:]

    func makeTallTableScreen(route: String, title: String, prefix: String, actionID: String, actionLabel: String, actionIcon: String?, primary: Bool) -> [String: Any] {
        var rows: [[String: Any]] = []
        for i in 1...40 {
            let id = "\(prefix)\(i)"
            rows.append([
                "id": id,
                "cells": ["Item \(i)", "\(i * 3)", "pcs"],
                "destination": "\(route)/item/\(id)",
            ])
        }
        var action: [String: Any] = ["id": actionID, "label": actionLabel]
        if let actionIcon { action["icon"] = actionIcon }
        if primary { action["primary"] = true }
        return [
            "route": route,
            "title": title,
            "actions": [action],
            "values": ["item": #"["\#(prefix)5"]"#],
            "table": [
                "columns": [
                    ["id": "name", "label": "Name", "sort": "text"],
                    ["id": "count", "label": "Count", "sort": "integer"],
                    ["id": "unit", "label": "Unit"],
                ],
                "order": ["column": "name", "descending": false],
                "selection": ["key": "item", "selected": ["\(prefix)5"], "maximum": 1],
                "rows": rows,
            ],
        ]
    }

    var openSeq = 0
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            let data = try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { a, _ in a })
            return String(decoding: data, as: UTF8.self)
        }
        switch input["kind"] as! String {
        case "hello":
            return try reply(["connection": "back-tbl"])
        case "open":
            openSeq += 1
            let route = input["route"] as! String
            switch route {
            case "/":
                let root: [String: Any] = [
                    "route": "/", "title": "Gallery",
                    "actions": [["id": "open-sheet", "label": "Open Table Sheet", "icon": "compose"]],
                    "list": ["rows": [
                        ["id": "tall", "title": "Tall table", "destination": "/tall-table"],
                        ["id": "other", "title": "Other screen", "destination": "/other"],
                    ]],
                ]
                return try reply(["instance": "root-\(openSeq)", "screen": root])
            case "/tall-table":
                return try reply([
                    "instance": "tall-\(openSeq)",
                    "screen": makeTallTableScreen(route: "/tall-table", title: "Tall Table", prefix: "r",
                                                  actionID: "check-detail", actionLabel: "Check Detail",
                                                  actionIcon: "info", primary: false),
                ])
            case "/tall-table/item/r20":
                let form: [String: Any] = [
                    "route": route, "title": "Item r20",
                    "form": ["fields": [["key": "note", "label": "Stock note", "kind": "multiline", "value": ""]]],
                ]
                return try reply(["instance": "detail-form-\(openSeq)", "screen": form])
            case "/other":
                return try reply(["instance": "other-\(openSeq)", "screen": ["route": "/other", "title": "Other", "text": "Plain text"]])
            case "/sheet/table":
                return try reply([
                    "instance": "sheet-tbl-\(openSeq)",
                    "screen": makeTallTableScreen(route: "/sheet/table", title: "Sheet Table", prefix: "s",
                                                  actionID: "check-sheet", actionLabel: "Check Sheet",
                                                  actionIcon: nil, primary: true),
                ])
            case "/sheet/table/item/s20":
                let form: [String: Any] = [
                    "route": route, "title": "Sheet Item s20",
                    "form": ["fields": [["key": "note", "label": "Sheet note", "kind": "multiline", "value": ""]]],
                ]
                return try reply(["instance": "sheet-form-\(openSeq)", "screen": form])
            default:
                expect(false, "unexpected back-preservation route \(route)")
                return try reply()
            }
        case "action":
            let req = input["requestId"] as! String
            let action = input["action"] as! String
            actionKinds[req] = action
            if let values = input["values"] as? [String: String] {
                actionValues[action] = values
            }
            return try reply(["response": ["version": 1]])
        case "complete":
            let req = input["requestId"] as! String
            if actionKinds[req] == "open-sheet" {
                return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/sheet/table"]]])
            }
            return try reply(["response": ["version": 1]])
        default:
            return try reply()
        }
    })

    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: dir.path, title: "Table Back Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }

    func toolbarItem(_ label: String) -> NSToolbarItem? {
        host.toolbar?.items.first { $0.label == label }
    }
    func clickToolbar(_ label: String) {
        let item = toolbarItem(label)!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "click toolbar \(label)")
    }
    func button(titled title: String, in view: NSView) -> NSButton? {
        mediaViews(NSButton.self, in: view).first { $0.title == title && !$0.isHiddenOrHasHiddenAncestor }
    }

    // --- Part A: Detail-column push and Back ---
    awaitUI("root list opens for back test") {
        log.matching("open").count == 1 && renderer.shouldTerminate() == .terminateNow
    }
    let listView = mediaViews(MacTableView.self, in: host.contentView!).first!
    listView.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("tall table opens in detail column") {
        toolbarItem("Check Detail") != nil && renderer.shouldTerminate() == .terminateNow
    }

    let detailTableView = mediaViews(MacDataTableView.self, in: host.contentView!).first { !$0.isHiddenOrHasHiddenAncestor }!
    let detailCtrl = detailTableView.delegate as! MacTableController
    expect(detailCtrl.order == MacTableOrder(column: "name", descending: false), "detail table initial sort order")
    expect(detailCtrl.selectedRowID == "r5", "detail table initial selection")

    // Sort count descending, select r20, and scroll down.
    detailCtrl.tableView(detailTableView, didClick: detailTableView.tableColumns[1])
    detailCtrl.tableView(detailTableView, didClick: detailTableView.tableColumns[1])
    expect(detailCtrl.order == MacTableOrder(column: "count", descending: true), "detail table sorted count descending")
    expect(detailCtrl.displayedRows.first?.id == "r40" && detailCtrl.displayedRows.last?.id == "r1", "detail table rows ordered count descending")
    expect(detailCtrl.selectRow(id: "r20", userInitiated: true), "select r20 in detail table")
    detailCtrl.scrollView.contentView.scroll(to: NSPoint(x: 0, y: 180))
    detailCtrl.scrollView.reflectScrolledClipView(detailCtrl.scrollView.contentView)
    let detailScrolledY = detailCtrl.scrollView.contentView.bounds.origin.y
    expect(detailScrolledY >= 150, "detail table scrolled down before pushing row detail")

    // Press Return to push /tall-table/item/r20 onto the detail stack.
    detailTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    awaitUI("detail row form mounts over table") {
        detailTableView.isHiddenOrHasHiddenAncestor &&
            mediaViews(MacTextView.self, in: host.contentView!).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    expect(toolbarItem("Back") != nil, "detail toolbar shows Back on pushed form")

    // Call goBack and verify sort order, selection, scroll position, and values[selectionKey] are restored.
    renderer.goBack(nil)
    awaitUI("detail table reappears on Back") {
        !detailTableView.isHiddenOrHasHiddenAncestor && toolbarItem("Check Detail") != nil
    }
    expect(detailCtrl.order == MacTableOrder(column: "count", descending: true),
           "detail Back restores sort order")
    expect(detailCtrl.displayedRows.first?.id == "r40" && detailCtrl.displayedRows.last?.id == "r1",
           "detail Back restores sorted row order")
    expect(detailTableView.tableColumns[1].title == "↓ Count",
           "detail Back restores column sort indicator")
    expect(detailCtrl.selectedRowID == "r20",
           "detail Back restores selected row ID")
    expect(detailTableView.selectedRow == detailCtrl.displayedRows.firstIndex(where: { $0.id == "r20" }),
           "detail Back restores NSTableView selected row index")
    expect(abs(detailCtrl.scrollView.contentView.bounds.origin.y - detailScrolledY) < 1.0,
           "detail Back restores scroll position")

    clickToolbar("Check Detail")
    awaitUI("detail action after Back reaches backend and settles") {
        actionValues["check-detail"] != nil &&
            log.matching("open").filter { $0["route"] as? String == "/tall-table" }.count == 2 &&
            detailTableView.canInteract?() == true &&
            renderer.shouldTerminate() == .terminateNow
    }
    expect(actionValues["check-detail"]?["item"] == #"["r20"]"#,
           "detail Back preserves values[selectionKey] for screen actions")

    // Navigating away and reopening the table route starts fresh.
    listView.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    awaitUI("navigated away to /other") {
        log.matching("open").contains { $0["route"] as? String == "/other" } &&
            detailTableView.isHiddenOrHasHiddenAncestor &&
            renderer.shouldTerminate() == .terminateNow
    }
    listView.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("reopened fresh /tall-table") {
        log.matching("open").filter { $0["route"] as? String == "/tall-table" }.count == 3 &&
            !detailTableView.isHiddenOrHasHiddenAncestor &&
            detailTableView.canInteract?() == true &&
            renderer.shouldTerminate() == .terminateNow
    }
    expect(detailCtrl.order == MacTableOrder(column: "name", descending: false),
           "fresh detail table open resets sort order")
    expect(detailCtrl.selectedRowID == "r5",
           "fresh detail table open resets selection")
    expect(detailCtrl.scrollView.contentView.bounds.origin == .zero,
           "fresh detail table open resets scroll position")

    // --- Part B: App-sheet push and Back ---
    clickToolbar("Open Table Sheet")
    awaitUI("table sheet opens") {
        guard let sheetWin = host.attachedSheet, let content = sheetWin.contentView else { return false }
        return mediaViews(MacDataTableView.self, in: content).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    let sheetWin = host.attachedSheet!
    let sheetContent = sheetWin.contentView!
    let sheetTableView = mediaViews(MacDataTableView.self, in: sheetContent).first { !$0.isHiddenOrHasHiddenAncestor }!
    let sheetCtrl = sheetTableView.delegate as! MacTableController
    expect(sheetCtrl.order == MacTableOrder(column: "name", descending: false), "sheet table initial sort order")
    expect(sheetCtrl.selectedRowID == "s5", "sheet table initial selection")

    // Sort count descending, select s20, and scroll down in the sheet.
    sheetCtrl.tableView(sheetTableView, didClick: sheetTableView.tableColumns[1])
    sheetCtrl.tableView(sheetTableView, didClick: sheetTableView.tableColumns[1])
    expect(sheetCtrl.order == MacTableOrder(column: "count", descending: true), "sheet table sorted count descending")
    expect(sheetCtrl.selectRow(id: "s20", userInitiated: true), "select s20 in sheet table")
    sheetCtrl.scrollView.contentView.scroll(to: NSPoint(x: 0, y: 180))
    sheetCtrl.scrollView.reflectScrolledClipView(sheetCtrl.scrollView.contentView)
    let sheetScrolledY = sheetCtrl.scrollView.contentView.bounds.origin.y
    expect(sheetScrolledY >= 150, "sheet table scrolled down before pushing row detail")

    // Press Return to push /sheet/table/item/s20 inside the sheet.
    sheetTableView.keyDown(with: makeKeyEvent(keyCode: 36, characters: "\r"))
    awaitUI("sheet row form mounts over sheet table") {
        sheetTableView.isHiddenOrHasHiddenAncestor &&
            mediaViews(MacTextView.self, in: sheetContent).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    expect(button(titled: "Back", in: sheetContent) != nil, "sheet shows Back button on pushed form")

    // Go back inside the sheet and verify sort order, selection, scroll position, and values[selectionKey].
    renderer.goBack(nil)
    awaitUI("sheet table reappears on Back") {
        !sheetTableView.isHiddenOrHasHiddenAncestor && button(titled: "Check Sheet", in: sheetContent) != nil
    }
    expect(sheetCtrl.order == MacTableOrder(column: "count", descending: true),
           "sheet Back restores sort order")
    expect(sheetCtrl.displayedRows.first?.id == "s40" && sheetCtrl.displayedRows.last?.id == "s1",
           "sheet Back restores sorted row order")
    expect(sheetTableView.tableColumns[1].title == "↓ Count",
           "sheet Back restores column sort indicator")
    expect(sheetCtrl.selectedRowID == "s20",
           "sheet Back restores selected row ID")
    expect(sheetTableView.selectedRow == sheetCtrl.displayedRows.firstIndex(where: { $0.id == "s20" }),
           "sheet Back restores NSTableView selected row index")
    expect(abs(sheetCtrl.scrollView.contentView.bounds.origin.y - sheetScrolledY) < 1.0,
           "sheet Back restores scroll position")

    let checkSheetBtn = button(titled: "Check Sheet", in: sheetContent)!
    checkSheetBtn.performClick(nil)
    awaitUI("sheet action after Back reaches backend and settles") {
        actionValues["check-sheet"] != nil &&
            log.matching("open").filter { $0["route"] as? String == "/sheet/table" }.count == 2 &&
            sheetTableView.canInteract?() == true &&
            renderer.shouldTerminate() == .terminateNow
    }
    expect(actionValues["check-sheet"]?["item"] == #"["s20"]"#,
           "sheet Back preserves values[selectionKey] for screen actions")

    // Dismissing the sheet and reopening it starts fresh.
    host.endSheet(sheetWin)
    awaitUI("sheet dismissed") { host.attachedSheet == nil }
    clickToolbar("Open Table Sheet")
    awaitUI("fresh table sheet reopens") {
        guard let nextSheet = host.attachedSheet, let nextContent = nextSheet.contentView else { return false }
        return mediaViews(MacDataTableView.self, in: nextContent).contains { !$0.isHiddenOrHasHiddenAncestor }
    }
    let freshSheetTable = mediaViews(MacDataTableView.self, in: host.attachedSheet!.contentView!).first { !$0.isHiddenOrHasHiddenAncestor }!
    let freshSheetCtrl = freshSheetTable.delegate as! MacTableController
    expect(freshSheetCtrl.order == MacTableOrder(column: "name", descending: false),
           "fresh sheet table open resets sort order")
    expect(freshSheetCtrl.selectedRowID == "s5",
           "fresh sheet table open resets selection")
    expect(freshSheetCtrl.scrollView.contentView.bounds.origin == .zero,
           "fresh sheet table open resets scroll position")
    host.endSheet(host.attachedSheet!)
    awaitUI("fresh sheet dismissed") { host.attachedSheet == nil }
}

func checkTables(in dir: URL) throws {
    try checkTableDecodingAndSorting(in: dir)
    try checkTableViewBehavior(in: dir)
    try checkTableRendererWiring(in: dir)
    try checkRootTableKeepsDetailDraft(in: dir)
    try checkTableDetailAndSheetBackPreservation(in: dir)
}
`
