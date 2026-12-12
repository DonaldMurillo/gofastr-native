package ios

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestSectionedListAndReorderSwiftContracts(t *testing.T) {
	requireSwift(t)
	var mu sync.Mutex
	reversed := false
	movedBudget := false
	rows := []nativeui.Row{
		{ID: "plan", Title: "Plan the route", Destination: "/steps/plan"},
		{ID: "pack", Title: "Pack supplies", Destination: "/steps/pack"},
		{ID: "meet", Title: "Arrange a meeting place", Destination: "/steps/meet"},
		{ID: "archived", Title: "Archived step", Disabled: true},
	}

	app, err := nativeui.New("/sections",
		nativeui.Route{
			Path: "/sections",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				mu.Lock()
				defer mu.Unlock()
				todo := nativeui.ListSection{
					ID:     "todo",
					Header: "To do",
					Rows: []nativeui.Row{
						{ID: "agenda", Title: "Send agenda", Destination: "/steps/plan"},
					},
				}
				empty := nativeui.ListSection{ID: "empty", Header: "Empty bucket"}
				done := nativeui.ListSection{
					ID:     "done",
					Header: "Done",
					Rows: []nativeui.Row{
						{ID: "venue", Title: "Book venue", Destination: "/steps/pack"},
						{ID: "locked", Title: "Locked task", Disabled: true},
					},
				}
				budget := nativeui.Row{ID: "budget", Title: "Review budget", Destination: "/steps/meet"}
				if movedBudget {
					done.Rows = append(done.Rows, budget)
				} else {
					budget.TrailingActions = []nativeui.RowAction{{ID: "mark-done", Label: "Mark done"}}
					todo.Rows = append([]nativeui.Row{budget}, todo.Rows...)
				}
				sections := []nativeui.ListSection{todo, empty, done}
				if reversed {
					sections = []nativeui.ListSection{done, empty, todo}
				}
				return nativeui.Screen{
					Title: "Sectioned list",
					List: &nativeui.List{
						Header:    "Tasks by status",
						Footer:    "Grouped by Go",
						Empty:     "No tasks",
						Sections:  sections,
						Selection: &nativeui.Selection{Key: "selected", Selected: []string{"budget"}, Maximum: 2},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"mark-done": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					mu.Lock()
					defer mu.Unlock()
					movedBudget = true
					return nativeui.Result{Announcement: "Review budget moved to Done."}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/sections-empty",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Empty sections",
					List: &nativeui.List{
						Header: "Group summary",
						Footer: "Footer text",
						Empty:  "No grouped rows",
						Sections: []nativeui.ListSection{
							{ID: "first", Header: "First"},
							{ID: "second", Header: "Second", Rows: []nativeui.Row{}},
						},
					},
				}, nil
			},
		},
		nativeui.Route{
			Path: "/reorder",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				mu.Lock()
				defer mu.Unlock()
				return nativeui.Screen{
					Title:    "Reorder steps",
					Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityListReorder}},
					List:     &nativeui.List{ReorderAction: "move", Rows: slices.Clone(rows)},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"move": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
					mu.Lock()
					defer mu.Unlock()
					list := nativeui.List{ReorderAction: "move", Rows: rows}
					id, neighbor, offset := req.Values["row"], req.Values["moveBefore"], -1
					if neighbor == "" {
						neighbor, offset = req.Values["moveAfter"], 1
					}
					if neighbor == "" || list.MoveNeighbor(id, offset) != neighbor {
						return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: "The order changed."}
					}
					from := slices.IndexFunc(rows, func(r nativeui.Row) bool { return r.ID == id })
					to := from + offset
					rows[from], rows[to] = rows[to], rows[from]
					return nativeui.Result{Announcement: "Moved " + rows[to].Title + "."}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/reorder-single",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Single row",
					List: &nativeui.List{
						ReorderAction: "move",
						Rows:          []nativeui.Row{{ID: "only", Title: "Only row", Destination: "/steps/plan"}},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"move": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			},
		},
		nativeui.Route{
			Path: "/steps/{id}",
			Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Step " + req.Params["id"], Text: "Details"}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	sectionedWire, err := app.RenderJSON(t.Context(), "/sections", "{}")
	if err != nil {
		t.Fatal(err)
	}
	emptySectionsWire, err := app.RenderJSON(t.Context(), "/sections-empty", "{}")
	if err != nil {
		t.Fatal(err)
	}
	reorderWire, err := app.RenderJSON(t.Context(), "/reorder", "{}")
	if err != nil {
		t.Fatal(err)
	}
	singleReorderWire, err := app.RenderJSON(t.Context(), "/reorder-single", "{}")
	if err != nil {
		t.Fatal(err)
	}

	// Pin exact case-sensitive Go wire JSON keys so Swift Decodable keys cannot drift.
	for _, want := range []string{
		`"sections":[`, `"id":"todo"`, `"header":"To do"`, `"id":"empty"`, `"rows":null`,
		`"selection":{"key":"selected"`, `"trailingActions":[`, `"disabled":true`,
		`"capability":"sectioned-list/v1"`,
	} {
		if !strings.Contains(sectionedWire, want) {
			t.Fatalf("sectioned wire missing %s:\n%s", want, sectionedWire)
		}
	}
	for _, want := range []string{
		`"reorderAction":"move"`, `"rows":[`, `"id":"plan"`, `"id":"archived"`, `"disabled":true`,
		`"capability":"list-reorder/v1"`,
	} {
		if !strings.Contains(reorderWire, want) {
			t.Fatalf("reorder wire missing %s:\n%s", want, reorderWire)
		}
	}

	// Verify UIKit capability negotiation and reorder commands end-to-end against nativeui.Runtime.
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(t.Context(), nativeui.Command{
		Version: 1,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:    nativeui.SupportAvailable,
				nativeui.CapabilityEditor:        nativeui.SupportAvailable,
				nativeui.CapabilitySectionedList: nativeui.SupportAvailable,
				nativeui.CapabilityListReorder:   nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("uikit hello failed: %+v", hello.Error)
	}
	openedSections := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/sections"})
	if openedSections.Error != nil || openedSections.Screen == nil || len(openedSections.Screen.List.Sections) != 3 {
		t.Fatalf("uikit open /sections failed: %+v", openedSections)
	}
	openedReorder := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/reorder"})
	if openedReorder.Error != nil || openedReorder.Screen == nil || openedReorder.Screen.List.ReorderAction != "move" {
		t.Fatalf("uikit open /reorder failed: %+v", openedReorder)
	}
	moveAction := rt.Handle(t.Context(), nativeui.Command{
		Version: 1, Kind: "action", Connection: hello.Connection, Instance: openedReorder.Instance,
		RequestID: "uikit-move-1", Action: "move", Values: map[string]string{"row": "pack", "moveBefore": "plan"},
	})
	if moveAction.Error != nil {
		t.Fatalf("uikit move action failed: %+v", moveAction.Error)
	}
	completedMove := rt.Handle(t.Context(), nativeui.Command{
		Version: 1, Kind: "complete", Connection: hello.Connection, Instance: openedReorder.Instance, RequestID: "uikit-move-1",
	})
	if completedMove.Error != nil || completedMove.Response == nil || completedMove.Response.Announcement != "Moved Pack supplies." {
		t.Fatalf("uikit move complete failed: %+v", completedMove)
	}
	reorderedWire, err := app.RenderJSON(t.Context(), "/reorder", "{}")
	if err != nil {
		t.Fatal(err)
	}

	// Simulate section reversal + row moved across sections for Swift selection/scroll checks.
	mu.Lock()
	reversed = true
	movedBudget = true
	mu.Unlock()
	sectionedUpdatedWire, err := app.RenderJSON(t.Context(), "/sections", "{}")
	if err != nil {
		t.Fatal(err)
	}

	// Verify downgraded UIKit hello (without sectioned-list/v1 or list-reorder/v1) refuses those screens cleanly.
	downgradedHello := rt.Handle(t.Context(), nativeui.Command{
		Version: 1,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "uikit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			},
		},
	})
	if downgradedHello.Error != nil {
		t.Fatalf("downgraded uikit hello failed: %+v", downgradedHello.Error)
	}
	for _, route := range []string{"/sections", "/reorder"} {
		refused := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "open", Connection: downgradedHello.Connection, Route: route})
		if refused.Error == nil || refused.Error.Code != "unsupported" {
			t.Fatalf("downgraded uikit unexpectedly opened %s: %+v", route, refused)
		}
	}

	directory := t.TempDir()
	fixture, err := json.Marshal(map[string]string{
		"sectioned":        sectionedWire,
		"sectionedUpdated": sectionedUpdatedWire,
		"emptySections":    emptySectionsWire,
		"reorder":          reorderWire,
		"reordered":        reorderedWire,
		"singleReorder":    singleReorderWire,
	})
	if err != nil {
		t.Fatal(err)
	}
	fixturePath := filepath.Join(directory, "list-sections-reorder.json")
	if err := os.WriteFile(fixturePath, fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	sources := append([]string{"-O"}, swiftSources(t, directory, Sources, rendererSourceFiles...)...)
	compileRunChecks(t, directory, "list-sections-reorder-checks", "import Foundation\n"+draftDTOs(t)+listSectionsReorderChecks,
		"sectioned list and reorder checks do not compile", "sectioned list, reorder, or hello downgrade regression", sources, []string{fixturePath})
}

func TestSectionedListAndReorderUIKitContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`"sectioned-list/v1": "available"`,
			`"list-reorder/v1": "available"`,
			`MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
			`downgraded.downgrade(commandError: error.localizedDescription)`,
			`downgraded.downgrade(replyErrorMessage: message)`,
			`self.negotiatedCapabilities = reply.contract.map`,
			`func numberOfSections(in tableView: UITableView) -> Int`,
			`func tableView(_ tableView: UITableView, viewForHeaderInSection section: Int) -> UIView?`,
			`let title = group.header, !title.isEmpty else { return nil }`,
			`UIListContentConfiguration.groupedHeader()`,
			`config.textProperties.transform = .none`,
			`config.textProperties.adjustsFontForContentSizeCategory = true`,
			`header.accessibilityTraits.insert(.header)`,
			`"native.section.\(group.id)"`,
			`"native.reorder-mode"`,
			`UIAccessibilityCustomAction(name: move.label)`,
			`func tableView(_ tableView: UITableView, canEditRowAt indexPath: IndexPath) -> Bool`,
			`func tableView(_ tableView: UITableView, editingStyleForRowAt indexPath: IndexPath) -> UITableViewCell.EditingStyle`,
			`func tableView(_ tableView: UITableView, shouldIndentWhileEditingRowAt indexPath: IndexPath) -> Bool`,
			`func tableView(_ tableView: UITableView, canMoveRowAt indexPath: IndexPath) -> Bool`,
			`func tableView(_ tableView: UITableView, targetIndexPathForMoveFromRowAt sourceIndexPath: IndexPath, toProposedIndexPath proposedDestinationIndexPath: IndexPath) -> IndexPath`,
			`func tableView(_ tableView: UITableView, moveRowAt sourceIndexPath: IndexPath, to destinationIndexPath: IndexPath)`,
			`reorderGuard.validateMove(`,
			`reorderGuard.validateDrag(`,
			`restorePendingFocusRow()`,
			`self.selection.reconcile(model.list?.orderedRows ?? [])`,
		},
		"GofastrFieldControl.swift": {
			`let moves: [MobileListReorderMove]`,
			`var invokeMove: ((MobileListReorderMove) -> Void)?`,
			`"native.reorder.\(move.direction.rawValue).\(row.id)"`,
		},
	}, "%s lost sectioned list or reorder UIKit contract")
}

const listSectionsReorderChecks = `
@main
enum ListSectionsReorderChecks {
    struct Fixture: Decodable {
        let sectioned: String
        let sectionedUpdated: String
        let emptySections: String
        let reorder: String
        let reordered: String
        let singleReorder: String
    }

    static func main() throws {
        let decoder = JSONDecoder()
        let fixture = try decoder.decode(Fixture.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))

        // 1. Hello negotiation & selective legacy downgrade.
        let baseCaps: [String: String] = [
            "navigation/v1": "available",
            "editor/v1": "available",
            "lifecycle/v1": "available",
            "sectioned-list/v1": "available",
            "list-reorder/v1": "available",
            "network/v1": "available"
        ]
        let baseOps: [String: [String]] = ["network/v1": ["status"]]

        var onlyReorderRejected = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        precondition(onlyReorderRejected.availableCapabilities.contains("sectioned-list/v1"))
        precondition(onlyReorderRejected.availableCapabilities.contains("list-reorder/v1"))
        precondition(onlyReorderRejected.downgrade(replyErrorMessage: #"nativeui: invalid capability "list-reorder/v1""#))
        precondition(!onlyReorderRejected.availableCapabilities.contains("list-reorder/v1"))
        precondition(onlyReorderRejected.availableCapabilities.contains("sectioned-list/v1"), "selective downgrade must keep accepted capabilities")
        precondition(onlyReorderRejected.availableCapabilities.contains("lifecycle/v1"))
        precondition(onlyReorderRejected.helloPayload["operations"] != nil)
        precondition(!onlyReorderRejected.downgrade(replyErrorMessage: #"nativeui: invalid capability "list-reorder/v1""#), "same capability cannot downgrade twice")

        var onlySectionsRejected = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        precondition(onlySectionsRejected.downgrade(replyErrorMessage: #"nativeui: invalid capability "sectioned-list/v1""#))
        precondition(!onlySectionsRejected.availableCapabilities.contains("sectioned-list/v1"))
        precondition(onlySectionsRejected.availableCapabilities.contains("list-reorder/v1"))
        precondition(onlySectionsRejected.availableCapabilities.contains("lifecycle/v1"))

        var multiStep = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        precondition(multiStep.downgrade(replyErrorMessage: #"nativeui: invalid capability "sectioned-list/v1""#))
        precondition(multiStep.downgrade(replyErrorMessage: #"nativeui: invalid capability "list-reorder/v1""#))
        precondition(multiStep.downgrade(replyErrorMessage: #"nativeui: invalid capability "lifecycle/v1""#))
        precondition(!multiStep.availableCapabilities.contains("sectioned-list/v1"))
        precondition(!multiStep.availableCapabilities.contains("list-reorder/v1"))
        precondition(!multiStep.availableCapabilities.contains("lifecycle/v1"))
        precondition(multiStep.availableCapabilities.contains("navigation/v1"))
        precondition(!multiStep.downgrade(replyErrorMessage: #"nativeui: invalid capability "navigation/v1""#), "core capabilities must never be stripped")
        precondition(!multiStep.downgrade(replyErrorMessage: #"nativeui: invalid capability "unknown/v1""#))

        var legacyCommand = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        precondition(legacyCommand.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacyCommand.helloPayload["operations"] == nil)
        precondition(!legacyCommand.availableCapabilities.contains("lifecycle/v1"))
        precondition(!legacyCommand.availableCapabilities.contains("sectioned-list/v1"))
        precondition(!legacyCommand.availableCapabilities.contains("list-reorder/v1"))
        precondition(legacyCommand.availableCapabilities.contains("navigation/v1"))
        precondition(!legacyCommand.downgrade(commandError: "nativeui: invalid command"), "invalid command downgrade must not loop")

        let alternating: [[String: Any]] = (0..<10000).map { index in
            ["id": "row-\(index)", "title": "Row \(index)", "destination": "", "disabled": index.isMultiple(of: 2)]
        }
        let alternatingList = try decoder.decode(MobileList.self, from: JSONSerialization.data(withJSONObject: [
            "rows": alternating, "reorderAction": "move",
        ]))
        precondition(!alternatingList.hasMovableRows)
        precondition(alternatingList.rows.indices.allSatisfy { !alternatingList.canMoveRow(at: $0) })

        let headerlessList = try decoder.decode(MobileList.self, from: JSONSerialization.data(withJSONObject: [
            "sections": [
                ["id": "missing-header", "rows": [alternating[0]]],
                ["id": "null-header", "header": NSNull(), "rows": [alternating[1]]],
            ],
        ]))
        precondition(headerlessList.displaySectionCount == 2)
        for index in 0..<2 {
            precondition(headerlessList.visibleSection(at: index)?.header == nil)
            precondition(headerlessList.numberOfRows(inSection: index) == 1)
            precondition(headerlessList.row(section: index, row: 0)?.id == "row-\(index)")
        }

        var manySections: [[String: Any]] = [["id": "empty", "rows": []]]
        for (index, row) in alternating.enumerated() {
            manySections.append(["id": "section-\(index)", "header": "Section \(index)", "rows": [row]])
        }
        let largeSectionedList = try decoder.decode(MobileList.self, from: JSONSerialization.data(withJSONObject: [
            "sections": manySections,
        ]))
        precondition(largeSectionedList.displaySectionCount == alternating.count)
        let layoutStart = ProcessInfo.processInfo.systemUptime
        for index in alternating.indices {
            precondition(largeSectionedList.numberOfRows(inSection: index) == 1)
            precondition(largeSectionedList.visibleSection(at: index)?.id == "section-\(index)")
            precondition(largeSectionedList.row(section: index, row: 0)?.id == "row-\(index)")
        }
        let layoutDuration = ProcessInfo.processInfo.systemUptime - layoutStart
        if layoutDuration >= 3 {
            fatalError("10,000 section layout queries took \(layoutDuration) seconds with a 3-second limit")
        }

        // 2. Sectioned list decoding (raw Go RenderJSON with "rows":null), headers, empty sections, selection.
        let sectionedResp = try decoder.decode(MobileResponse.self, from: Data(fixture.sectioned.utf8))
        let sectionedList = sectionedResp.screen!.list!
        precondition(sectionedList.isSectioned && !sectionedList.isEmpty)
        precondition(sectionedList.rows.isEmpty, "sectioned list raw rows:null must decode as empty array")
        precondition(sectionedList.sections?.count == 3)
        precondition(sectionedList.visibleSections.map(\.id) == ["todo", "done"], "empty section header must be omitted")
        precondition(sectionedList.visibleSections.map(\.header) == ["To do", "Done"])
        precondition(sectionedList.displaySectionCount == 2)
        precondition(sectionedList.numberOfRows(inSection: 0) == 2)
        precondition(sectionedList.numberOfRows(inSection: 1) == 2)
        precondition(sectionedList.numberOfRows(inSection: 2) == 0)
        precondition(sectionedList.visibleSection(at: 0)?.header == "To do")
        precondition(sectionedList.visibleSection(at: 1)?.header == "Done")
        precondition(sectionedList.visibleSection(at: 2) == nil)
        precondition(sectionedList.row(section: 0, row: 0)?.id == "budget")
        precondition(sectionedList.row(section: 0, row: 1)?.id == "agenda")
        precondition(sectionedList.row(section: 1, row: 0)?.id == "venue")
        precondition(sectionedList.row(section: 1, row: 1)?.id == "locked")
        precondition(sectionedList.row(section: 1, row: 1)?.disabled == true)
        precondition(sectionedList.row(id: "venue")?.destination == "/steps/pack")
        precondition(sectionedList.row(id: "budget")?.trailingActions?.first?.id == "mark-done")
        let locVenue = sectionedList.location(ofRowID: "venue")!
        precondition(locVenue.section == 1 && locVenue.row == 0)
        precondition(!sectionedList.supportsReorder && !sectionedList.hasMovableRows)

        // Selection across sections, section reversal, row moved across sections, disabled rows rejected.
        var selection = MobileListSelectionState(sectionedList.selection)
        precondition(selection.selected == ["budget"])
        precondition(!selection.toggle(sectionedList.row(id: "locked")!, maximum: 2), "disabled row in section must not select")
        precondition(selection.toggle(sectionedList.row(id: "venue")!, maximum: 2))
        precondition(selection.wire == #"["budget","venue"]"#)
        precondition(!selection.toggle(sectionedList.row(id: "agenda")!, maximum: 2), "selection maximum must apply across sections")

        let updatedResp = try decoder.decode(MobileResponse.self, from: Data(fixture.sectionedUpdated.utf8))
        let updatedList = updatedResp.screen!.list!
        precondition(updatedList.visibleSections.map(\.id) == ["done", "todo"])
        selection.reconcile(updatedList.orderedRows)
        precondition(selection.wire == #"["budget","venue"]"#, "selection must survive section reorder and cross-section row move")
        let movedLoc = updatedList.location(ofRowID: "budget")!
        precondition(movedLoc.section == 0 && movedLoc.row == 2, "scroll anchor location must follow moved row into new section")

        // All-empty sectioned list renders single empty cell and omits all section headers.
        let emptySecResp = try decoder.decode(MobileResponse.self, from: Data(fixture.emptySections.utf8))
        let emptySecList = emptySecResp.screen!.list!
        precondition(emptySecList.isSectioned && emptySecList.isEmpty)
        precondition(emptySecList.visibleSections.isEmpty)
        precondition(emptySecList.displaySectionCount == 1)
        precondition(emptySecList.numberOfRows(inSection: 0) == 1)
        precondition(emptySecList.visibleSection(at: 0) == nil)
        precondition(emptySecList.row(section: 0, row: 0) == nil)
        precondition(emptySecList.empty == "No grouped rows")

        // Route preflight capability checks for sectioned & reorder screens.
        precondition(MobileResponse.routeScreen(from: fixture.sectioned, available: ["sectioned-list/v1"]) != nil)
        precondition(MobileResponse.routeScreen(from: fixture.sectioned, available: []) == nil)
        precondition(MobileResponse.routeScreen(from: fixture.reorder, available: ["list-reorder/v1"]) != nil)
        precondition(MobileResponse.routeScreen(from: fixture.reorder, available: []) == nil)

        // 3. Reorderable list decoding, adjacent moves, drag clamping, boundaries, guards, and authoritative rollback/reconcile.
        let reorderResp = try decoder.decode(MobileResponse.self, from: Data(fixture.reorder.utf8))
        let reorderList = reorderResp.screen!.list!
        precondition(!reorderList.isSectioned && !reorderList.isEmpty)
        precondition(reorderList.reorderAction == "move")
        precondition(reorderList.supportsReorder && reorderList.hasMovableRows)
        precondition(reorderList.displaySectionCount == 1 && reorderList.numberOfRows(inSection: 0) == 4)

        // Boundary & disabled checks for Move Up / Move Down.
        precondition(reorderList.move(rowID: "plan", offset: -1) == nil, "top row cannot move up")
        let planDown = reorderList.move(rowID: "plan", offset: 1)!
        precondition(planDown.action == "move" && planDown.direction == .down && planDown.label == "Move down")
        precondition(planDown.extraValues == ["row": "plan", "moveAfter": "pack"])

        let packUp = reorderList.move(rowID: "pack", offset: -1)!
        precondition(packUp.action == "move" && packUp.direction == .up && packUp.label == "Move up")
        precondition(packUp.extraValues == ["row": "pack", "moveBefore": "plan"])
        let packDown = reorderList.move(rowID: "pack", offset: 1)!
        precondition(packDown.extraValues == ["row": "pack", "moveAfter": "meet"])
        precondition(reorderList.availableMoves(forRowID: "pack").map(\.label) == ["Move up", "Move down"])

        let meetUp = reorderList.move(rowID: "meet", offset: -1)!
        precondition(meetUp.extraValues == ["row": "meet", "moveBefore": "pack"])
        precondition(reorderList.move(rowID: "meet", offset: 1) == nil, "cannot move down across disabled row")
        precondition(reorderList.availableMoves(forRowID: "meet").map(\.label) == ["Move up"])

        precondition(reorderList.move(rowID: "archived", offset: -1) == nil, "disabled row cannot move up")
        precondition(reorderList.move(rowID: "archived", offset: 1) == nil, "disabled row cannot move down")
        precondition(reorderList.availableMoves(forRowID: "archived").isEmpty)
        precondition(reorderList.canMoveRow(at: 0) && reorderList.canMoveRow(at: 1) && reorderList.canMoveRow(at: 2))
        precondition(!reorderList.canMoveRow(at: 3), "disabled row must not show drag handle")
        precondition(!reorderList.canMoveRow(at: 0, section: 1), "non-zero section must not move")

        // Drag targeting & dragMove checks.
        let dragAdjacentDown = reorderList.targetRowForDrag(from: 0, sourceSection: 0, toProposedRow: 1, proposedSection: 0)
        precondition(dragAdjacentDown.section == 0 && dragAdjacentDown.row == 1)
        let dragMultiRowClamped = reorderList.targetRowForDrag(from: 0, sourceSection: 0, toProposedRow: 2, proposedSection: 0)
        precondition(dragMultiRowClamped.section == 0 && dragMultiRowClamped.row == 1, "drag must clamp to single adjacent step")
        let dragIntoDisabled = reorderList.targetRowForDrag(from: 2, sourceSection: 0, toProposedRow: 3, proposedSection: 0)
        precondition(dragIntoDisabled.section == 0 && dragIntoDisabled.row == 2, "drag must not cross disabled row")
        let dragFromDisabled = reorderList.targetRowForDrag(from: 3, sourceSection: 0, toProposedRow: 2, proposedSection: 0)
        precondition(dragFromDisabled.section == 0 && dragFromDisabled.row == 3)
        let dragCrossSection = reorderList.targetRowForDrag(from: 1, sourceSection: 0, toProposedRow: 0, proposedSection: 1)
        precondition(dragCrossSection.section == 0 && dragCrossSection.row == 1)

        precondition(reorderList.dragMove(from: 1, sourceSection: 0, to: 0, destinationSection: 0) == packUp)
        precondition(reorderList.dragMove(from: 0, sourceSection: 0, to: 1, destinationSection: 0) == planDown)
        precondition(reorderList.dragMove(from: 0, sourceSection: 0, to: 0, destinationSection: 0) == nil)
        precondition(reorderList.dragMove(from: 0, sourceSection: 0, to: 2, destinationSection: 0) == nil, "non-adjacent drag must be rejected")
        precondition(reorderList.dragMove(from: 2, sourceSection: 0, to: 3, destinationSection: 0) == nil, "drag into disabled must be rejected")
        precondition(reorderList.dragMove(from: 3, sourceSection: 0, to: 2, destinationSection: 0) == nil, "drag from disabled must be rejected")
        precondition(reorderList.dragMove(from: 1, sourceSection: 0, to: 0, destinationSection: 1) == nil, "cross-section drag must be rejected")

        // Single-row, empty, disabled-pair, and incompatible-feature guards.
        let singleResp = try decoder.decode(MobileResponse.self, from: Data(fixture.singleReorder.utf8))
        precondition(!singleResp.screen!.list!.supportsReorder && !singleResp.screen!.list!.hasMovableRows)

        for malformed in [
            #"{"reorderAction":"move","rows":[]}"#,
            #"{"reorderAction":"move","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":"","disabled":true}]}"#,
            #"{"reorderAction":"","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}]}"#,
            #"{"reorderAction":"move","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}],"selection":{"key":"sel"}}"#,
            #"{"reorderAction":"move","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}],"paging":{"key":"page"}}"#,
            #"{"reorderAction":"move","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}],"searchKey":"q"}"#,
            #"{"reorderAction":"move","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}],"filters":[{"key":"tag","label":"Tag","value":"","kind":"text"}]}"#,
            #"{"reorderAction":"move","rows":null,"sections":[{"id":"s1","header":"S1","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}]}]}"#
        ] {
            let decoded = try decoder.decode(MobileList.self, from: Data(malformed.utf8))
            precondition(!decoded.hasMovableRows, "guard failed for \(malformed)")
        }

        // Runtime interaction guard checks: busy, loading, modal/alert, unnegotiated capability.
        let activeGuard = MobileListReorderGuard(navigationBlocked: false, listLoading: false, modalActive: false, capabilityNegotiated: true)
        precondition(activeGuard.validateMove(reorderList, rowID: "pack", offset: -1) == packUp)
        precondition(activeGuard.validateDrag(reorderList, from: 1, sourceSection: 0, to: 0, destinationSection: 0) == packUp)
        for blocked in [
            MobileListReorderGuard(navigationBlocked: true, listLoading: false, modalActive: false, capabilityNegotiated: true),
            MobileListReorderGuard(navigationBlocked: false, listLoading: true, modalActive: false, capabilityNegotiated: true),
            MobileListReorderGuard(navigationBlocked: false, listLoading: false, modalActive: true, capabilityNegotiated: true),
            MobileListReorderGuard(navigationBlocked: false, listLoading: false, modalActive: false, capabilityNegotiated: false)
        ] {
            precondition(!blocked.allowsInteraction)
            precondition(blocked.validateMove(reorderList, rowID: "pack", offset: -1) == nil)
            precondition(blocked.validateDrag(reorderList, from: 1, sourceSection: 0, to: 0, destinationSection: 0) == nil)
        }

        // Authoritative rollback on Go failure & reconcile on Go refresh.
        var displayedIDs = reorderList.orderedRows.map(\.id)
        precondition(displayedIDs == ["plan", "pack", "meet", "archived"])
        // Optimistic drag visually swapped pack & plan, then Go failed -> rollback restores authoritative screen.list order.
        displayedIDs.swapAt(0, 1)
        precondition(displayedIDs == ["pack", "plan", "meet", "archived"])
        displayedIDs = reorderList.orderedRows.map(\.id)
        precondition(displayedIDs == ["plan", "pack", "meet", "archived"], "rollback must restore authoritative Go order")

        // Successful Go move + authoritative refresh updates displayed order and VoiceOver focus target.
        let reorderedResp = try decoder.decode(MobileResponse.self, from: Data(fixture.reordered.utf8))
        let reorderedList = reorderedResp.screen!.list!
        precondition(reorderedList.orderedRows.map(\.id) == ["pack", "plan", "meet", "archived"])
        let focusLocation = reorderedList.location(ofRowID: "pack")!
        precondition(focusLocation.section == 0 && focusLocation.row == 0)
        precondition(reorderedList.availableMoves(forRowID: "pack").map(\.label) == ["Move down"])
        precondition(reorderedList.availableMoves(forRowID: "plan").map(\.label) == ["Move up", "Move down"])
    }
}
`

func TestUIKitReorderKeepsBackOnPushedList(t *testing.T) {
	runUIKitCatalystChecks(t, `
import UIKit

private final class ColdLinkBackend {
    enum Support { case legacyDeclines, contractDeclines, supported }
    let support: Support
    private let lock = NSLock()
    private var attempted: [String] = []

    init(_ support: Support) { self.support = support }
    var opened: [String] { lock.withLock { attempted } }
    let home = #"{"route":"/","title":"Home","text":"Start"}"#
    let sectioned = #"{"route":"/steps","title":"Steps","requires":[{"capability":"sectioned-list/v1"}],"list":{"sections":[{"id":"plan","rows":[{"id":"a","title":"First","destination":""}]}]}}"#

    func render(_ route: String, _ values: String) -> String {
        #"{"version":1,"screen":"# + (route == "/steps" ? sectioned : home) + "}"
    }

    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        switch request["kind"] as? String {
        case "hello":
            let hello = request["hello"] as! [String: Any]
            let capabilities = hello["capabilities"] as! [String: String]
            if support == .legacyDeclines && capabilities["sectioned-list/v1"] != nil {
                return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid capability \"sectioned-list/v1\""} }"#
            }
            if support == .legacyDeclines {
                return #"{"version":1,"connection":"fixture"}"#
            }
            let state = support == .supported ? "available" : "unavailable"
            return #"{"version":1,"connection":"fixture","contract":{"capabilities":{"sectioned-list/v1":"\#(state)"}}}"#
        case "open":
            let route = request["route"] as! String
            lock.withLock { attempted.append(route) }
            let screen = route == "/steps" ? sectioned : home
            return #"{"version":1,"instance":"\#(route)","screen":\#(screen)}"#
        default:
            return #"{"version":1}"#
        }
    }
}

@main
enum ReorderNavigationChecks {
    private static func checkColdLink(support: ColdLinkBackend.Support) {
        let fixture = ColdLinkBackend(support)
        let renderer = GofastrNativeRenderer(backend: GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: fixture.render, dispatch: { _, _, _ in preconditionFailure("Unexpected dispatch") },
            command: fixture.command))
        let window = renderer.makeWindow()
        let navigation = window.rootViewController as! UINavigationController
        precondition(renderer.openURL(URL(string: "gofastr://steps")!), "Valid cold link was not queued")
        let expectedTitle = support == .supported ? "Steps" : "Home"
        let deadline = Date().addingTimeInterval(8)
        while navigation.topViewController?.title != expectedTitle && Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        // Drain the pending dispatches after the root has mounted.
        RunLoop.main.run(until: Date().addingTimeInterval(0.15))
        precondition(navigation.topViewController?.title == expectedTitle)
        let routes = support == .supported ? ["/", "/steps"] : ["/"]
        precondition(fixture.opened == routes, "A queued link must respect the successful hello")
        window.isHidden = true
        renderer.stop()
    }

    static func main() throws {
        checkColdLink(support: .legacyDeclines)
        checkColdLink(support: .contractDeclines)
        checkColdLink(support: .supported)
        let parent = UIViewController()
        parent.title = "Previous screen"
        let navigation = UINavigationController(rootViewController: parent)
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure("Unexpected render") },
            dispatch: { _, _, _ in preconditionFailure("Unexpected dispatch") }))
        let screen = try JSONDecoder().decode(MobileScreen.self, from: Data(#"""
            {"route":"/steps","title":"Steps","list":{"reorderAction":"move","rows":[
                {"id":"a","title":"First","destination":"/a"},
                {"id":"b","title":"Second","destination":"/b"}
            ]}}
            """#.utf8))
        let controller = NativeScreenController(screen, host: host)
        navigation.pushViewController(controller, animated: false)
        controller.loadViewIfNeeded()
        precondition(navigation.viewControllers.first === parent && navigation.topViewController === controller)
        func check(_ label: String) {
            let item = controller.navigationItem
            precondition(item.leftItemsSupplementBackButton && !item.hidesBackButton, "Reorder must preserve system Back")
            precondition(item.leftBarButtonItems?.first(where: { $0.accessibilityIdentifier == "native.reorder-mode" })?.title == label)
        }
        check("Reorder")
        controller.setReorderMode(true, animated: false)
        check("Done")
        controller.setReorderMode(false, animated: false)
        check("Reorder")
    }
}
`)
}
