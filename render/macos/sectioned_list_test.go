package macos

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type emittedReorder struct {
	Action string            `json:"action"`
	Values map[string]string `json:"values"`
}

// prepareSectionedListFixtures opens the real Gallery sectioned-list and
// reorderable-list screens through nativeui.NewRuntime and writes the exact
// wire JSON replies to dir for the compiled AppKit checks to decode.
func prepareSectionedListFixtures(t *testing.T, dir string) (*nativeui.Runtime, string, string) {
	t.Helper()
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	send := func(cmd map[string]any) (string, nativeui.Reply) {
		t.Helper()
		raw, err := json.Marshal(cmd)
		if err != nil {
			t.Fatal(err)
		}
		replyJSON, err := rt.CommandJSON(context.Background(), string(raw))
		if err != nil {
			t.Fatalf("command %v: %v", cmd["kind"], err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(replyJSON), &reply); err != nil {
			t.Fatalf("decode reply: %v\n%s", err, replyJSON)
		}
		if reply.Error != nil {
			t.Fatalf("command %v failed: %+v", cmd["kind"], reply.Error)
		}
		return replyJSON, reply
	}

	_, hello := send(map[string]any{
		"version": 1,
		"kind":    "hello",
		"hello": map[string]any{
			"minimum":  1,
			"maximum":  1,
			"renderer": "appkit",
			"capabilities": map[string]string{
				"navigation/v1":     "available",
				"editor/v1":         "available",
				"sectioned-list/v1": "available",
				"list-reorder/v1":   "available",
			},
		},
	})
	conn := hello.Connection

	writeFixture := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	sectionsInitialJSON, sectionsInitial := send(map[string]any{
		"version":    1,
		"kind":       "open",
		"connection": conn,
		"route":      "/lists/sections",
	})
	writeFixture("gallery_sections_initial.json", sectionsInitialJSON)

	send(map[string]any{
		"version":    1,
		"kind":       "action",
		"connection": conn,
		"instance":   sectionsInitial.Instance,
		"requestId":  "req-reverse",
		"action":     "reverse",
		"values":     map[string]string{"selected": `["budget","venue"]`},
	})
	send(map[string]any{
		"version":    1,
		"kind":       "complete",
		"connection": conn,
		"instance":   sectionsInitial.Instance,
		"requestId":  "req-reverse",
		"values":     map[string]string{"selected": `["budget","venue"]`},
	})
	sectionsReversedJSON, sectionsReversed := send(map[string]any{
		"version":    1,
		"kind":       "open",
		"connection": conn,
		"route":      "/lists/sections",
	})
	writeFixture("gallery_sections_reversed.json", sectionsReversedJSON)

	send(map[string]any{
		"version":    1,
		"kind":       "action",
		"connection": conn,
		"instance":   sectionsReversed.Instance,
		"requestId":  "req-done",
		"action":     "done",
		"values":     map[string]string{"row": "budget", "selected": `["budget","venue"]`},
	})
	send(map[string]any{
		"version":    1,
		"kind":       "complete",
		"connection": conn,
		"instance":   sectionsReversed.Instance,
		"requestId":  "req-done",
		"values":     map[string]string{"row": "budget", "selected": `["budget","venue"]`},
	})
	sectionsMovedJSON, _ := send(map[string]any{
		"version":    1,
		"kind":       "open",
		"connection": conn,
		"route":      "/lists/sections",
	})
	writeFixture("gallery_sections_moved.json", sectionsMovedJSON)

	reorderInitialJSON, reorderInitial := send(map[string]any{
		"version":    1,
		"kind":       "open",
		"connection": conn,
		"route":      "/lists/reorder",
	})
	writeFixture("gallery_reorder_initial.json", reorderInitialJSON)

	return rt, conn, reorderInitial.Instance
}

// verifyEmittedReorders dispatches the exact row/moveBefore/moveAfter payloads
// emitted by the AppKit renderer back into the real Go Gallery reorder handler.
func verifyEmittedReorders(t *testing.T, dir string, rt *nativeui.Runtime, conn, instance string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "emitted_reorders.json"))
	if err != nil {
		t.Fatalf("read emitted_reorders.json: %v", err)
	}
	var emitted []emittedReorder
	if err := json.Unmarshal(data, &emitted); err != nil {
		t.Fatalf("decode emitted_reorders.json: %v\n%s", err, data)
	}
	if len(emitted) != 2 {
		t.Fatalf("emitted %d reorders, want 2: %+v", len(emitted), emitted)
	}

	dispatch := func(reqID string, move emittedReorder) nativeui.Reply {
		t.Helper()
		actionRaw, err := json.Marshal(map[string]any{
			"version":    1,
			"kind":       "action",
			"connection": conn,
			"instance":   instance,
			"requestId":  reqID,
			"action":     move.Action,
			"values":     move.Values,
		})
		if err != nil {
			t.Fatal(err)
		}
		replyJSON, err := rt.CommandJSON(context.Background(), string(actionRaw))
		if err != nil {
			t.Fatalf("action %s: %v", reqID, err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(replyJSON), &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Error != nil {
			t.Fatalf("Gallery rejected AppKit reorder %+v: %+v", move, reply.Error)
		}
		completeRaw, err := json.Marshal(map[string]any{
			"version":    1,
			"kind":       "complete",
			"connection": conn,
			"instance":   instance,
			"requestId":  reqID,
			"values":     move.Values,
		})
		if err != nil {
			t.Fatal(err)
		}
		completeJSON, err := rt.CommandJSON(context.Background(), string(completeRaw))
		if err != nil {
			t.Fatalf("complete %s: %v", reqID, err)
		}
		var completed nativeui.Reply
		if err := json.Unmarshal([]byte(completeJSON), &completed); err != nil {
			t.Fatal(err)
		}
		if completed.Error != nil || completed.Response == nil {
			t.Fatalf("complete %s failed: %+v", reqID, completed)
		}
		return completed
	}

	reopenOrder := func() (string, []string) {
		t.Helper()
		openRaw, _ := json.Marshal(map[string]any{
			"version":    1,
			"kind":       "open",
			"connection": conn,
			"route":      "/lists/reorder",
		})
		replyJSON, err := rt.CommandJSON(context.Background(), string(openRaw))
		if err != nil {
			t.Fatal(err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(replyJSON), &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Error != nil || reply.Screen == nil || reply.Screen.List == nil {
			t.Fatalf("reopen reorder failed: %+v", reply)
		}
		var ids []string
		for _, row := range reply.Screen.List.Rows {
			ids = append(ids, row.ID)
		}
		return reply.Instance, ids
	}

	// First move: pack moves up before plan.
	first := dispatch("appkit-move-up", emitted[0])
	if first.Response.Announcement != "Moved Pack supplies." {
		t.Fatalf("first reorder announcement = %q", first.Response.Announcement)
	}
	var ids []string
	instance, ids = reopenOrder()
	if !slices.Equal(ids, []string{"pack", "plan", "meet", "archived"}) {
		t.Fatalf("order after move up = %v, want [pack plan meet archived]", ids)
	}

	// Second move: pack moves back down after plan.
	second := dispatch("appkit-move-down", emitted[1])
	if second.Response.Announcement != "Moved Pack supplies." {
		t.Fatalf("second reorder announcement = %q", second.Response.Announcement)
	}
	instance, ids = reopenOrder()
	if !slices.Equal(ids, []string{"plan", "pack", "meet", "archived"}) {
		t.Fatalf("order after move down = %v, want [plan pack meet archived]", ids)
	}

	// Confirm the Go runtime still rejects a move into a disabled neighbor.
	badRaw, _ := json.Marshal(map[string]any{
		"version":    1,
		"kind":       "action",
		"connection": conn,
		"instance":   instance,
		"requestId":  "appkit-move-disabled",
		"action":     "move",
		"values":     map[string]string{"row": "meet", "moveAfter": "archived"},
	})
	badJSON, err := rt.CommandJSON(context.Background(), string(badRaw))
	if err != nil {
		t.Fatal(err)
	}
	var badReply nativeui.Reply
	if err := json.Unmarshal([]byte(badJSON), &badReply); err != nil {
		t.Fatal(err)
	}
	if badReply.Error == nil || badReply.Error.Code != "conflict" {
		t.Fatalf("disabled-neighbor move = %+v, want conflict error", badReply)
	}
}

const sectionedListChecks = `
func loadFixtureReply(_ name: String, in dir: URL) throws -> MacReply {
    let data = try Data(contentsOf: dir.appendingPathComponent(name))
    return try decodeReply(String(decoding: data, as: UTF8.self))
}

func paneTable(_ pane: MacPaneController) -> MacTableView {
    mediaViews(MacTableView.self, in: pane.view).first!
}

func paneEmptyMessage(_ pane: MacPaneController) -> NSTextField {
    pane.view.subviews.compactMap { $0 as? NSTextField }.first!
}

func makeOptionArrowEvent(keyCode: UInt16, window: NSWindow) -> NSEvent {
    let flags: NSEvent.ModifierFlags = [.option, .numericPad, .function]
    let chars = keyCode == 126 ? String(UnicodeScalar(NSUpArrowFunctionKey)!) : String(UnicodeScalar(NSDownArrowFunctionKey)!)
    return NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: flags, timestamp: 0,
                            windowNumber: window.windowNumber, context: nil, characters: chars,
                            charactersIgnoringModifiers: chars, isARepeat: false, keyCode: keyCode)!
}

func checkSectionedLists(in dir: URL) throws {
    let initial = try loadFixtureReply("gallery_sections_initial.json", in: dir)
    let reversed = try loadFixtureReply("gallery_sections_reversed.json", in: dir)
    let moved = try loadFixtureReply("gallery_sections_moved.json", in: dir)

    let initialList = initial.screen!.list!
    expect(initialList.rows.isEmpty, "Go-marshaled sectioned list with null rows decodes rows as empty")
    expect(initialList.sections?.map(\.id) == ["todo", "done"], "sections decode in declared order")
    expect(initialList.sections?.map(\.header) == ["To do", "Done"], "section headers decode")

    let pane = MacPaneController(column: .detail)
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 460, height: 420),
                          styleMask: [.titled, .closable], backing: .buffered, defer: false)
    window.contentView = pane.view
    pane.view.frame = window.contentLayoutRect
    defer { window.orderOut(nil) }

    pane.show(MacSession(instance: initial.instance!, screen: initial.screen!, editor: nil))
    let table = paneTable(pane)
    expect(pane.numberOfRows(in: table) == 5, "two section headers plus three rows")
    expect(pane.tableView(table, isGroupRow: 0) && pane.tableView(table, isGroupRow: 3), "section headers are group rows")
    expect(!pane.tableView(table, isGroupRow: 1) && !pane.tableView(table, isGroupRow: 2) && !pane.tableView(table, isGroupRow: 4), "data rows are not group rows")

    let firstHeader = pane.tableView(table, viewFor: nil, row: 0) as? MacSectionHeaderView
    expect(firstHeader != nil, "group row uses MacSectionHeaderView even when tableColumn is nil")
    expect(firstHeader?.textField?.stringValue == "To do" && firstHeader?.accessibilityLabel() == "To do" &&
        firstHeader?.accessibilityRoleDescription() == "section heading" && firstHeader?.accessibilityPerformPress() == false,
        "section header exposes accessible heading metadata and refuses press")

    expect(!pane.tableView(table, shouldSelectRow: 0) && !pane.tableView(table, shouldSelectRow: 3), "headers are non-selectable")
    expect(pane.tableView(table, shouldSelectRow: 1), "enabled row is selectable")
    expect(pane.tableView(table, selectionIndexesForProposedSelection: IndexSet([0, 1, 3])) == IndexSet([1]),
        "proposed selection strips section headers")

    let headerMenu = NSMenu()
    table.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    pane.menuNeedsUpdate(headerMenu)
    expect(headerMenu.items.isEmpty, "headers expose no row context menu")

    // Multi-selection follows maximum=2 and preserves stable row IDs across section reorder.
    expect(table.allowsMultipleSelection, "sectioned list with selection allows multiple selection")
    table.selectRowIndexes(IndexSet([1, 4]), byExtendingSelection: false)
    pane.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification, object: table))
    expect(pane.selectedRows.map(\.id) == ["budget", "venue"], "selected budget and venue")
    expect(pane.tableView(table, selectionIndexesForProposedSelection: IndexSet([1, 2, 4])) == IndexSet([1, 4]),
        "selection maximum caps at two tasks")
    expect(window.makeFirstResponder(table), "table accepts keyboard focus")

    // Reverse sections: Done (0) -> venue (1), To do (2) -> budget (3), agenda (4).
    pane.show(MacSession(instance: reversed.instance!, screen: reversed.screen!, editor: nil))
    expect(pane.entries.map { $0.headerTitle ?? ($0.row?.id ?? "") } == ["Done", "venue", "To do", "budget", "agenda"],
        "reversed section order matches declared sections")
    expect(table.selectedRowIndexes == IndexSet([1, 3]), "selection indexes follow stable IDs across section reorder")
    expect(pane.selectedRows.map(\.id) == ["venue", "budget"], "selected IDs stay venue and budget")
    expect(pane.focusedRowID == "budget" || pane.focusedRowID == "venue", "focused row ID survives section reorder")
    expect(window.firstResponder === table, "keyboard focus stays on table after section reorder")

    // Focus budget and run Mark done row action; cross-section move keeps selection and focus on budget.
    table.selectRowIndexes(IndexSet(integer: 3), byExtendingSelection: false)
    pane.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification, object: table))
    expect(pane.focusedRowID == "budget", "budget is focused before cross-section move")
    var actionFired: [String] = []
    pane.onRowAction = { row, action in actionFired.append((row.id ?? "") + ":" + action.id) }
    let budgetMenu = NSMenu()
    pane.menuNeedsUpdate(budgetMenu)
    let markDoneIndex = budgetMenu.items.firstIndex { $0.title == "Mark done" }!
    budgetMenu.performActionForItem(at: markDoneIndex)
    expect(actionFired == ["budget:done"], "Mark done row action fires for budget")

    pane.show(MacSession(instance: moved.instance!, screen: moved.screen!, editor: nil))
    expect(pane.entries.map { $0.headerTitle ?? ($0.row?.id ?? "") } == ["Done", "venue", "budget", "To do", "agenda"],
        "budget moved from To do into Done")
    expect(table.selectedRowIndexes == IndexSet([2]), "selection index follows budget across sections")
    expect(pane.selectedRows.map(\.id) == ["budget"], "budget stays selected after cross-section move")
    expect(pane.focusedRowID == "budget" && window.firstResponder === table, "focus follows budget across sections")

    // Omitting empty section headers, pruning removed/disabled IDs, and showing empty message when all sections are empty.
    let sparse = try decodeReply(#"{"version":1,"instance":"sp1","screen":{"route":"/sparse","title":"Sparse","list":{"empty":"No items in any section.","selection":{"key":"sel","selected":["x","y"],"maximum":3},"sections":[{"id":"empty-top","header":"Empty Top","rows":[]},{"id":"active","header":"Active","rows":[{"id":"x","title":"X"},{"id":"y","title":"Y"}]},{"id":"empty-mid","header":"Empty Mid","rows":null},{"id":"off","header":"Disabled Group","rows":[{"id":"z","title":"Z","disabled":true}]}]}}}"#)
    pane.show(MacSession(instance: "sp1", screen: sparse.screen!, editor: nil))
    expect(pane.entries.map { $0.headerTitle ?? ($0.row?.id ?? "") } == ["Active", "x", "y", "Disabled Group", "z"],
        "empty sections omit their headers")
    expect(!pane.tableView(table, shouldSelectRow: 4), "disabled row in section is non-selectable")
    expect(pane.selectedRows.map(\.id) == ["x", "y"], "initial enabled selections applied")
    expect(paneEmptyMessage(pane).isHidden, "empty message hidden when at least one section has rows")

    // Reload same route with x removed and y turned disabled: both selection and focus prune cleanly.
    let pruned = try decodeReply(#"{"version":1,"instance":"sp2","screen":{"route":"/sparse","title":"Sparse","list":{"empty":"No items in any section.","selection":{"key":"sel","maximum":3},"sections":[{"id":"active","header":"Active","rows":[{"id":"y","title":"Y","disabled":true},{"id":"w","title":"W"}]}]}}}"#)
    pane.show(MacSession(instance: "sp2", screen: pruned.screen!, editor: nil))
    expect(pane.selectedRows.isEmpty && table.selectedRowIndexes.isEmpty, "removed and disabled IDs are pruned from selection")
    expect(pane.focusedRowID == nil, "disabled focused ID is pruned cleanly")

    // All sections empty -> zero headers, empty message visible.
    let allEmpty = try decodeReply(#"{"version":1,"instance":"sp3","screen":{"route":"/sparse","title":"Sparse","list":{"empty":"No items in any section.","sections":[{"id":"a","header":"First","rows":[]},{"id":"b","header":"Second","rows":null}]}}}"#)
    pane.show(MacSession(instance: "sp3", screen: allEmpty.screen!, editor: nil))
    expect(pane.numberOfRows(in: table) == 0 && pane.entries.isEmpty, "all-empty sectioned list renders no headers")
    expect(!paneEmptyMessage(pane).isHidden && paneEmptyMessage(pane).stringValue == "No items in any section.",
        "all-empty sectioned list displays list.empty")
}

func checkSectionedRefreshSelection() throws {
    let log = FileWireLog()
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as? String {
        case "hello":
            return #"{"version":1,"connection":"sectioned-refresh"}"#
        case "open":
            if input["route"] as? String == "/detail" {
                return #"{"version":1,"instance":"detail","screen":{"route":"/detail","title":"Detail","text":"Open detail"}}"#
            }
            let detail = #"{"id":"detail","title":"Detail","destination":"/detail"}"#
            let local = #"{"id":"local","title":"Local","trailingActions":[{"id":"refresh","label":"Refresh"}]}"#
            let refreshCount = log.matching("action").count
            let rows = refreshCount == 0 ? [detail, local] : [local, detail]
            return #"{"version":1,"instance":"list-\#(refreshCount)","screen":{"route":"/","title":"Sectioned","actions":[{"id":"refresh","label":"Refresh","icon":"refresh"}],"list":{"sections":[{"id":"one","header":"One","rows":[\#(rows.joined(separator: ","))]}]}}}"#
        case "action", "complete":
            return #"{"version":1,"response":{"version":1}}"#
        default:
            return #"{"version":1}"#
        }
    })

    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: NSTemporaryDirectory(), title: "Sectioned Refresh")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        host.orderOut(nil)
        renderer.stop()
    }
    let split = host.contentViewController as! NSSplitViewController
    let content = split.splitViewItems[1].viewController as! MacPaneController
    let detail = split.splitViewItems[2].viewController as! MacPaneController
    let table = paneTable(content)

    awaitUI("sectioned content list mounted") { content.entries.count == 3 }
    table.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    awaitUI("detail opened from the first row") { detail.screen?.route == "/detail" }
    table.selectRowIndexes(IndexSet(integer: 2), byExtendingSelection: false)
    expect(host.makeFirstResponder(table), "content table accepts keyboard focus")
    expect(content.selectedRows.map(\.id) == ["local"] && content.focusedRowID == "local",
        "local row owns selection and focus while another row's detail is open")

    let refresh = host.toolbar!.items.first { $0.label == "Refresh" }!
    expect(NSApp.sendAction(refresh.action!, to: refresh.target, from: refresh), "refresh sectioned list")
    awaitUI("sectioned list reopened with swapped rows") { content.entries[1].row?.id == "local" }
    expect(table.selectedRow == 1 && content.selectedRows.map(\.id) == ["local"] &&
        content.focusedRowID == "local" && host.firstResponder === table,
        "same-list refresh preserves the selected and focused row with another detail open")
    expect(detail.screen?.route == "/detail", "refresh preserves the open detail")
}

func checkStaleMoveMenu() throws {
    func session(_ instance: String, _ rowIDs: [String]) throws -> MacSession {
        let reply = try decodeReply(#"{"version":1,"screen":{"route":"/reorder","title":"Reorder","list":{"reorderAction":"move","rows":[\#(rowIDs.map { #"{"id":"\#($0)","title":"\#($0)"}"# }.joined(separator: ","))]}}}"#)
        return MacSession(instance: instance, screen: reply.screen!, editor: nil)
    }

    let pane = MacPaneController(column: .detail)
    var emitted: [MacReorderPayload] = []
    pane.onReorder = { emitted.append($0) }
    pane.show(try session("original", ["a", "b", "c", "d", "e"]))
    paneTable(pane).selectRowIndexes(IndexSet(integer: 2), byExtendingSelection: false)

    func moveItems() -> [NSMenuItem] {
        let menu = NSMenu()
        pane.menuNeedsUpdate(menu)
        let items = menu.items.filter { $0.title == "Move Up" || $0.title == "Move Down" }
        expect(items.count == 2 && items.allSatisfy(\.isEnabled), "both directions are enabled in the move menu")
        return items
    }
    func click(_ items: [NSMenuItem]) {
        for item in items {
            expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch " + item.title)
        }
    }

    let oldItems = moveItems()
    let refreshedOrder = ["b", "a", "c", "e", "d"]
    pane.show(try session("original", refreshedOrder))
    click(oldItems)
    expect(emitted.isEmpty, "stale move items cannot cross different neighbors")

    let previousInstanceItems = moveItems()
    pane.show(try session("renewed", refreshedOrder))
    click(previousInstanceItems)
    expect(emitted.isEmpty, "move items from an old instance cannot submit an identical move")

    click(moveItems())
    expect(emitted == [
        MacReorderPayload(action: "move", rowID: "c", direction: .up, neighborID: "a"),
        MacReorderPayload(action: "move", rowID: "c", direction: .down, neighborID: "e"),
    ], "fresh move items emit both displayed neighbor IDs")
}

func checkListReordering(in dir: URL) throws {
    let initial = try loadFixtureReply("gallery_reorder_initial.json", in: dir)
    let list = initial.screen!.list!
    expect(list.reorderAction == "move", "reorderAction decoded from Go Gallery reply")
    expect(list.rows.map(\.id) == ["plan", "pack", "meet", "archived"], "Gallery reorder rows decoded")
    expect(list.rows[3].disabled == true, "archived row is disabled")

    // Section-boundary guard on macMoveNeighbor / macReorderPayload.
    let sectionedForGuard = try decodeReply(#"{"version":1,"instance":"sg","screen":{"route":"/sg","title":"Guard","list":{"reorderAction":"move","sections":[{"id":"s1","header":"One","rows":[{"id":"r1","title":"R1"},{"id":"r2","title":"R2"}]},{"id":"s2","header":"Two","rows":[{"id":"r3","title":"R3"}]}]}}}"#).screen!.list!
    let guardEntries = macListEntries(sectionedForGuard)
    expect(macMoveNeighbor(in: guardEntries, list: sectionedForGuard, rowID: "r2", direction: .down) == nil,
        "cannot reorder past section bottom boundary")
    expect(macMoveNeighbor(in: guardEntries, list: sectionedForGuard, rowID: "r3", direction: .up) == nil,
        "cannot reorder past section top boundary")
    expect(macMoveNeighbor(in: guardEntries, list: sectionedForGuard, rowID: "r2", direction: .up) == "r1",
        "can reorder within section")

    let pane = MacPaneController(column: .detail)
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 480, height: 420),
                          styleMask: [.titled, .closable], backing: .buffered, defer: false)
    window.contentView = pane.view
    pane.view.frame = window.contentLayoutRect
    defer { window.orderOut(nil) }

    var interactive = true
    pane.canInteract = { interactive }
    var emitted: [MacReorderPayload] = []
    pane.onReorder = { emitted.append($0) }

    pane.show(MacSession(instance: initial.instance!, screen: initial.screen!, editor: nil))
    let table = paneTable(pane)
    let row0 = pane.tableView(table, viewFor: table.tableColumns.first, row: 0) as! MacRowView
    let row1 = pane.tableView(table, viewFor: table.tableColumns.first, row: 1) as! MacRowView
    let row2 = pane.tableView(table, viewFor: table.tableColumns.first, row: 2) as! MacRowView
    let row3 = pane.tableView(table, viewFor: table.tableColumns.first, row: 3) as! MacRowView

    expect(!row0.reorderControls.isHidden, "reorderable rows show reorder buttons")
    expect(!row0.reorderControls.moveUpButton.isEnabled && row0.reorderControls.moveDownButton.isEnabled,
        "top boundary disables Move Up and enables Move Down")
    expect(row0.reorderControls.moveUpButton.accessibilityLabel() == "Move Plan the route up" &&
        row0.reorderControls.moveDownButton.accessibilityLabel() == "Move Plan the route down",
        "Move Up/Down VoiceOver labels name the row and direction")
    expect(row1.reorderControls.moveUpButton.isEnabled && row1.reorderControls.moveDownButton.isEnabled,
        "interior enabled row enables both Move Up and Move Down")
    expect(row2.reorderControls.moveUpButton.isEnabled && !row2.reorderControls.moveDownButton.isEnabled,
        "row above disabled neighbor disables Move Down")
    expect(!row3.reorderControls.moveUpButton.isEnabled && !row3.reorderControls.moveDownButton.isEnabled,
        "disabled row disables both Move Up and Move Down")

    // Busy/modal gating via canInteract blocks buttons, keyboard shortcuts, and context menu moves.
    interactive = false
    row1.reorderControls.moveUpButton.performClick(nil)
    table.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    pane.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification, object: table))
    table.keyDown(with: makeOptionArrowEvent(keyCode: 126, window: window))
    let blockedMenu = NSMenu()
    pane.menuNeedsUpdate(blockedMenu)
    let blockedUp = blockedMenu.items.first { $0.title == "Move Up" }
    let blockedDown = blockedMenu.items.first { $0.title == "Move Down" }
    expect(blockedUp?.isEnabled == false && blockedDown?.isEnabled == false, "context menu disables Move Up/Down when not interactive")
    expect(emitted.isEmpty, "non-interactive state blocks all reorder submissions")

    // Interactive Move Up via row button on pack -> exact moveBefore payload.
    interactive = true
    row1.reorderControls.moveUpButton.performClick(nil)
    expect(emitted.count == 1 && emitted[0] == MacReorderPayload(action: "move", rowID: "pack", direction: .up, neighborID: "plan") &&
        emitted[0].extraValues == ["row": "pack", "moveBefore": "plan"],
        "Move Up emits exact row + moveBefore payload")

    // Refresh with pack moved to index 0: selection and keyboard focus stay on pack.
    let afterUp = try decodeReply(#"{"version":1,"instance":"r2","screen":{"route":"/lists/reorder","title":"Reorder a list","list":{"reorderAction":"move","rows":[{"id":"pack","title":"Pack supplies","destination":"/lists/reorder/pack"},{"id":"plan","title":"Plan the route","destination":"/lists/reorder/plan"},{"id":"meet","title":"Arrange a meeting place","destination":"/lists/reorder/meet"},{"id":"archived","title":"Archived step","disabled":true}]}}}"#)
    pane.show(MacSession(instance: "r2", screen: afterUp.screen!, editor: nil))
    expect(table.selectedRow == 0 && pane.selectedRows.map(\.id) == ["pack"], "selection follows moved row to index 0")
    expect(pane.focusedRowID == "pack" && window.firstResponder === table, "keyboard focus returns to moved row after refresh")
    let movedRow0 = pane.tableView(table, viewFor: table.tableColumns.first, row: 0) as! MacRowView
    expect(!movedRow0.reorderControls.moveUpButton.isEnabled && movedRow0.reorderControls.moveDownButton.isEnabled,
        "after reaching top, Move Up disables and Move Down stays enabled")

    // Option+Up at top boundary is a no-op; Option+Down moves pack back after plan.
    table.keyDown(with: makeOptionArrowEvent(keyCode: 126, window: window))
    expect(emitted.count == 1, "Option+Up at top boundary emits nothing")
    table.keyDown(with: makeOptionArrowEvent(keyCode: 125, window: window))
    expect(emitted.count == 2 && emitted[1] == MacReorderPayload(action: "move", rowID: "pack", direction: .down, neighborID: "plan") &&
        emitted[1].extraValues == ["row": "pack", "moveAfter": "plan"],
        "Option+Down emits exact row + moveAfter payload")

    // Option+Down beside disabled neighbor emits nothing.
    table.selectRowIndexes(IndexSet(integer: 2), byExtendingSelection: false)
    pane.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification, object: table))
    table.keyDown(with: makeOptionArrowEvent(keyCode: 125, window: window))
    expect(emitted.count == 2, "Option+Down into disabled neighbor emits nothing")

    // Write emitted payloads so Go can dispatch them back into Gallery's real reorder handler.
    let encoded = try JSONSerialization.data(withJSONObject: emitted.map { ["action": $0.action, "values": $0.extraValues] })
    try encoded.write(to: dir.appendingPathComponent("emitted_reorders.json"))
}

func checkSectionedAndReorderRendererWiring(in dir: URL) throws {
    let log = FileWireLog()
    let releaseMove = DispatchSemaphore(value: 0)
    let stateLock = NSLock()
    var order = ["plan", "pack", "meet", "archived"]
    var holdFirstMove = true
    var moveActionsSeen = 0

    func rowJSON(_ id: String) -> [String: Any] {
        switch id {
        case "plan": return ["id": "plan", "title": "Plan the route", "destination": "/step/plan"]
        case "pack": return ["id": "pack", "title": "Pack supplies", "destination": "/step/pack"]
        case "meet": return ["id": "meet", "title": "Arrange a meeting place", "destination": "/step/meet"]
        default: return ["id": "archived", "title": "Archived step", "disabled": true]
        }
    }
    func json(_ object: [String: Any]) throws -> String {
        String(decoding: try JSONSerialization.data(withJSONObject: object), as: UTF8.self)
    }

    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: [String: Any]) throws -> String {
            try json(fields.merging(["version": 1]) { current, _ in current })
        }
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as! [String: Any]
            let caps = hello["capabilities"] as! [String: String]
            expect(caps["sectioned-list/v1"] == "available" && caps["list-reorder/v1"] == "available",
                "GofastrMacRenderer hello advertises sectioned-list/v1 and list-reorder/v1")
            return try reply(["connection": "reorder-conn"])
        case "open":
            let route = input["route"] as! String
            switch route {
            case "/":
                stateLock.lock()
                let rows = order.map(rowJSON)
                stateLock.unlock()
                return try reply([
                    "instance": "list-\(log.matching("open").count)",
                    "screen": [
                        "route": "/",
                        "title": "Reorder",
                        "actions": [["id": "open-sheet", "label": "Sheet", "icon": "info"]],
                        "list": ["reorderAction": "move", "rows": rows],
                    ],
                ])
            case "/step/plan":
                return try reply([
                    "instance": "detail-plan",
                    "screen": [
                        "route": "/step/plan",
                        "title": "Plan the route",
                        "form": [
                            "fields": [["key": "note", "label": "Note", "kind": "multiline", "value": ""]],
                            "draft": ["key": "plan-draft", "changed": "Draft saved"],
                        ],
                    ],
                ])
            case "/modal":
                return try reply([
                    "instance": "sheet-modal",
                    "screen": ["route": "/modal", "title": "Modal", "text": "Blocking sheet."],
                ])
            default:
                expect(false, "unexpected route " + route)
                return try reply([:])
            }
        case "action":
            let action = input["action"] as? String ?? ""
            if action == "move" {
                let values = input["values"] as? [String: String] ?? [:]
                stateLock.lock()
                moveActionsSeen += 1
                let shouldHold = holdFirstMove
                holdFirstMove = false
                stateLock.unlock()
                if shouldHold {
                    expect(releaseMove.wait(timeout: .now() + 10) == .success, "release blocked reorder action")
                }
                stateLock.lock()
                if let id = values["row"], let idx = order.firstIndex(of: id) {
                    if let before = values["moveBefore"], idx > 0, order[idx - 1] == before {
                        order.swapAt(idx, idx - 1)
                    } else if let after = values["moveAfter"], idx + 1 < order.count, order[idx + 1] == after {
                        order.swapAt(idx, idx + 1)
                    }
                }
                stateLock.unlock()
            }
            return try reply(["response": ["version": 1]])
        case "complete":
            let reqID = input["requestId"] as? String
            let act = log.matching("action").first { $0["requestId"] as? String == reqID }
            if act?["action"] as? String == "open-sheet" {
                return try reply(["response": ["version": 1, "navigation": ["kind": "sheet", "route": "/modal"]]])
            }
            return try reply(["response": ["version": 1, "announcement": "Moved."]])
        case "checkpoint":
            let values = input["values"] as? [String: String] ?? [:]
            return try reply(["revision": input["revision"]!, "editor": [
                "baseline": ["note": ""], "values": values, "dirty": true, "pending": false,
                "unknown": false, "restored": false, "draftStored": true, "canLeave": false,
            ]])
        default:
            return try reply([:])
        }
    })

    let renderer = GofastrMacRenderer(backend: backend)
    renderer.start(directory: dir.path, title: "Reorder Wiring")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        releaseMove.signal()
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }

    let split = host.contentViewController as! NSSplitViewController
    let content = split.splitViewItems[1].viewController as! MacPaneController
    let detail = split.splitViewItems[2].viewController as! MacPaneController
    let contentTable = paneTable(content)

    awaitUI("reorder list loaded") { content.entries.count == 4 }

    // Open plan in detail and dirty its draft.
    contentTable.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    content.tableViewSelectionDidChange(Notification(name: NSTableView.selectionDidChangeNotification, object: contentTable))
    awaitUI("plan detail form opened") { detail.screen?.route == "/step/plan" }
    detail.onFieldChange?("note", "Keep this unsaved draft")

    // Trigger Move Up on pack; while in-flight (busy), a second click and Option+Down are gated out.
    let packCell = content.tableView(contentTable, viewFor: contentTable.tableColumns.first, row: 1) as! MacRowView
    packCell.reorderControls.moveUpButton.performClick(nil)
    awaitUI("first reorder action reached backend") { log.matching("action").count == 1 }
    let firstAction = log.matching("action")[0]
    expect(firstAction["action"] as? String == "move" &&
        (firstAction["values"] as? [String: String]) == ["row": "pack", "moveBefore": "plan"],
        "renderer submits exact reorder action and values")
    packCell.reorderControls.moveDownButton.performClick(nil)
    contentTable.keyDown(with: makeOptionArrowEvent(keyCode: 125, window: host))
    expect(log.matching("action").count == 1, "busy state blocks concurrent reorder submissions")

    // Release first move -> list reloads with pack at index 0, focus returns to pack, detail draft stays intact.
    releaseMove.signal()
    awaitUI("reordered list refreshed") { content.entries.first?.row?.id == "pack" }
    expect(content.selectedRows.map(\.id) == ["pack"] && content.focusedRowID == "pack" && host.firstResponder === contentTable,
        "after reload, selection and keyboard focus stay on moved row pack")
    expect(detail.screen?.route == "/step/plan", "open detail editor stays mounted across content reorder")

    // Open a modal sheet: reorder clicks on the covered list are blocked while the sheet is active.
    let sheetButton = host.toolbar!.items.first { $0.label == "Sheet" }!
    expect(NSApp.sendAction(sheetButton.action!, to: sheetButton.target, from: sheetButton), "open modal sheet")
    awaitUI("modal sheet attached") { host.attachedSheet?.title == "Modal" }
    let coveredPack = content.tableView(contentTable, viewFor: contentTable.tableColumns.first, row: 0) as! MacRowView
    coveredPack.reorderControls.moveDownButton.performClick(nil)
    contentTable.keyDown(with: makeOptionArrowEvent(keyCode: 125, window: host))
    expect(moveActionsSeen == 1, "active modal sheet blocks reorder on covered list")

    // Dismiss modal sheet and verify Move Down now works and returns focus to pack at index 1.
    let sheetController = host.attachedSheet!.contentViewController as! MacSheetController
    sheetController.onCancel?()
    awaitUI("modal sheet dismissed") { host.attachedSheet == nil }
    let packAtTop = content.tableView(contentTable, viewFor: contentTable.tableColumns.first, row: 0) as! MacRowView
    packAtTop.reorderControls.moveDownButton.performClick(nil)
    awaitUI("pack moved back down") { content.entries.map { $0.row?.id ?? "" } == ["plan", "pack", "meet", "archived"] }
    expect(content.selectedRows.map(\.id) == ["pack"] && content.focusedRowID == "pack" && host.firstResponder === contentTable,
        "focus returns to moved row pack at index 1 after sheet dismissal")
}
`
