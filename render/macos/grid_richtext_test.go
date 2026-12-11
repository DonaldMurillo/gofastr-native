package macos

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type galleryGridRichTextFixtures struct {
	GridInitial     string `json:"gridInitial"`
	GridReversed    string `json:"gridReversed"`
	RichTextInitial string `json:"richTextInitial"`
	RichTextRevised string `json:"richTextRevised"`
}

func buildGalleryGridRichTextFixtures(t *testing.T) galleryGridRichTextFixtures {
	t.Helper()
	ctx := context.Background()
	app, err := gallery.New()
	if err != nil {
		t.Fatalf("gallery.New: %v", err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatalf("nativeui.NewRuntime: %v", err)
	}
	cmd := func(payload map[string]any) (string, nativeui.Reply) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal command: %v", err)
		}
		wire, err := rt.CommandJSON(ctx, string(raw))
		if err != nil {
			t.Fatalf("CommandJSON(%s): %v", payload["kind"], err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(wire), &reply); err != nil {
			t.Fatalf("unmarshal reply: %v\n%s", err, wire)
		}
		if reply.Error != nil {
			t.Fatalf("command %v failed: %+v", payload["kind"], reply.Error)
		}
		return wire, reply
	}

	_, hello := cmd(map[string]any{
		"version": 1,
		"kind":    "hello",
		"hello": map[string]any{
			"minimum":  1,
			"maximum":  1,
			"renderer": "appkit",
			"capabilities": map[string]string{
				"navigation/v1":   "available",
				"editor/v1":       "available",
				"drafts/v1":       "available",
				"announcement/v1": "available",
				"presentation/v1": "available",
				"sheets/v1":       "available",
				"grid/v1":         "available",
				"rich-text/v1":    "available",
			},
		},
	})
	conn := hello.Connection

	gridInitialWire, gridOpen := cmd(map[string]any{
		"version":    1,
		"kind":       "open",
		"connection": conn,
		"route":      "/lists/grid",
	})
	cmd(map[string]any{
		"version":    1,
		"kind":       "action",
		"connection": conn,
		"instance":   gridOpen.Instance,
		"requestId":  "req-reverse",
		"action":     "reverse",
		"values":     map[string]string{"selected": "[]"},
	})
	cmd(map[string]any{
		"version":    1,
		"kind":       "complete",
		"connection": conn,
		"instance":   gridOpen.Instance,
		"requestId":  "req-reverse",
		"values":     map[string]string{"selected": "[]"},
	})
	gridReversedWire, _ := cmd(map[string]any{
		"version":    1,
		"kind":       "open",
		"connection": conn,
		"route":      "/lists/grid",
	})

	richInitialWire, richOpen := cmd(map[string]any{
		"version":    1,
		"kind":       "open",
		"connection": conn,
		"route":      "/gallery/rich-text",
	})
	cmd(map[string]any{
		"version":    1,
		"kind":       "action",
		"connection": conn,
		"instance":   richOpen.Instance,
		"requestId":  "req-hours",
		"action":     "update",
		"values":     map[string]string{},
	})
	cmd(map[string]any{
		"version":    1,
		"kind":       "complete",
		"connection": conn,
		"instance":   richOpen.Instance,
		"requestId":  "req-hours",
		"values":     map[string]string{},
	})
	richRevisedWire, _ := cmd(map[string]any{
		"version":    1,
		"kind":       "open",
		"connection": conn,
		"route":      "/gallery/rich-text",
	})

	return galleryGridRichTextFixtures{
		GridInitial:     gridInitialWire,
		GridReversed:    gridReversedWire,
		RichTextInitial: richInitialWire,
		RichTextRevised: richRevisedWire,
	}
}

func writeGalleryGridRichTextFixtures(t *testing.T, dir string) string {
	t.Helper()
	fixtures := buildGalleryGridRichTextFixtures(t)
	data, err := json.Marshal(fixtures)
	if err != nil {
		t.Fatalf("marshal gallery fixtures: %v", err)
	}
	path := filepath.Join(dir, "gallery_grid_richtext.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write gallery fixtures: %v", err)
	}
	return path
}

// TestAppKitGalleryGridAndRichTextNegotiation runs on all platforms to confirm
// the Go runtime opens Gallery's /lists/grid and /gallery/rich-text for AppKit.
func TestAppKitGalleryGridAndRichTextNegotiation(t *testing.T) {
	fixtures := buildGalleryGridRichTextFixtures(t)

	var gridInitial, gridReversed, richInitial, richRevised nativeui.Reply
	for _, pair := range []struct {
		raw string
		dst *nativeui.Reply
	}{
		{fixtures.GridInitial, &gridInitial},
		{fixtures.GridReversed, &gridReversed},
		{fixtures.RichTextInitial, &richInitial},
		{fixtures.RichTextRevised, &richRevised},
	} {
		if err := json.Unmarshal([]byte(pair.raw), pair.dst); err != nil {
			t.Fatalf("unmarshal fixture: %v", err)
		}
	}
	if gridInitial.Screen == nil || gridInitial.Screen.Title != "Fruit grid" ||
		gridInitial.Screen.List == nil || gridInitial.Screen.List.Grid == nil ||
		gridInitial.Screen.List.Grid.Columns != 4 || len(gridInitial.Screen.List.Rows) != 6 {
		t.Fatalf("unexpected initial grid screen: %+v", gridInitial.Screen)
	}
	if gridReversed.Screen == nil || gridReversed.Screen.List == nil ||
		gridReversed.Screen.List.Rows[0].ID != "lemons" || gridReversed.Screen.List.Rows[5].ID != "pears" {
		t.Fatalf("unexpected reversed grid screen: %+v", gridReversed.Screen)
	}
	if richInitial.Screen == nil || len(richInitial.Screen.RichText) != 2 ||
		!richInitial.Screen.RichText[0].Bold || richInitial.Screen.RichText[0].Text != "Saturday" {
		t.Fatalf("unexpected initial rich text screen: %+v", richInitial.Screen)
	}
	if richRevised.Screen == nil || richRevised.Screen.RichText.PlainText() == richInitial.Screen.RichText.PlainText() {
		t.Fatalf("rich text did not refresh on Switch hours: %+v", richRevised.Screen)
	}
}

const gridRichTextChecks = `
private struct GalleryGridRichTextFixtures: Decodable {
    let gridInitial: String
    let gridReversed: String
    let richTextInitial: String
    let richTextRevised: String
}

func makeKeyEvent(_ keyCode: UInt16, characters: String = "") -> NSEvent {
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

func makeMouseEvent(clickCount: Int) -> NSEvent {
    NSEvent.mouseEvent(
        with: .leftMouseDown,
        location: .zero,
        modifierFlags: [],
        timestamp: 0,
        windowNumber: 0,
        context: nil,
        eventNumber: 0,
        clickCount: clickCount,
        pressure: 1.0
    )!
}

func fontIsBold(_ font: NSFont?) -> Bool {
    guard let font else { return false }
    return NSFontManager.shared.traits(of: font).contains(.boldFontMask)
}

func checkGridAndRichText(fixturesPath: String, in dir: URL) throws {
    let raw = try Data(contentsOf: URL(fileURLWithPath: fixturesPath))
    let fixtures = try JSONDecoder().decode(GalleryGridRichTextFixtures.self, from: raw)

    // 1. Real Go-marshaled Gallery /lists/grid decode, responsive layout, selection, focus, keyboard & accessibility.
    let gridReply = try decodeReply(fixtures.gridInitial)
    let reversedReply = try decodeReply(fixtures.gridReversed)
    let gridScreen = gridReply.screen!
    let reversedScreen = reversedReply.screen!
    expect(gridScreen.title == "Fruit grid", "gallery grid title decoded")
    expect(gridScreen.list?.grid?.columns == 4, "gallery grid columns decoded")
    expect(gridScreen.list?.rows.count == 6, "gallery grid rows decoded")
    expect(gridScreen.list?.rows[1].id == "plums" && gridScreen.list?.rows[1].disabled == true, "plums decoded as disabled")
    expect(gridScreen.list?.selection?.key == "selected" && gridScreen.list?.selection?.maximum == 3, "gallery selection metadata")

    // Pure column clamping checks.
    expect(macGridColumns(availableWidth: 1000, requestedColumns: 4) == 4, "wide pane respects requested columns")
    expect(macGridColumns(availableWidth: 1000, requestedColumns: 9) == 6, "requested columns clamp to 6")
    expect(macGridColumns(availableWidth: 900, requestedColumns: 6) == 5, "900pt clamps 6 requested columns to 5")
    expect(macGridColumns(availableWidth: 1000, requestedColumns: 0) == 1, "zero requested columns clamp to 1")
    expect(macGridColumns(availableWidth: 500, requestedColumns: 4) == 3, "medium pane clamps to 3 columns")
    expect(macGridColumns(availableWidth: 320, requestedColumns: 4) == 2, "narrow pane clamps to 2 columns")
    expect(macGridColumns(availableWidth: 160, requestedColumns: 4) == 1, "very narrow pane clamps to 1 column")

    let gridSession = MacSession(instance: gridReply.instance!, screen: gridScreen, editor: nil)
    let gridPane = MacPaneController(column: .detail)
    let gridWindow = NSWindow(
        contentRect: NSRect(x: 0, y: 0, width: 820, height: 500),
        styleMask: [.titled, .resizable],
        backing: .buffered,
        defer: false
    )
    gridWindow.contentViewController = gridPane
    gridWindow.setContentSize(NSSize(width: 820, height: 500))
    gridWindow.layoutIfNeeded()
    defer { gridWindow.orderOut(nil) }

    var openedRows: [String] = []
    var rowActionsRun: [String] = []
    gridPane.onOpen = { openedRows.append($0.id ?? "") }
    gridPane.onRowAction = { rowActionsRun.append(($0.id ?? "") + ":" + $1.id) }
    gridPane.show(gridSession)
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()

    expect(!gridPane.gridView.isHidden, "gridView is shown for grid screens")
    expect(gridPane.richTextView.isHidden, "richTextView is hidden for grid screens")
    expect(gridPane.gridView.currentColumns == 4, "820pt pane lays out 4 columns")
    expect(gridPane.gridView.tiles.map(\.tileID) == ["pears", "plums", "apples", "oranges", "figs", "lemons"], "row-major tile order")

    // Verify equal tile widths and row-major geometry.
    let tiles4 = gridPane.gridView.tiles
    let w0 = tiles4[0].frame.width
    expect(w0 >= MacGridMetrics.minTileWidth, "tile width meets minimum")
    for tile in tiles4 {
        expect(tile.frame.width == w0, "all tiles share equal width")
    }
    expect(tiles4[0].frame.minY == tiles4[1].frame.minY && tiles4[1].frame.minY == tiles4[3].frame.minY, "first four tiles share row 0")
    expect(tiles4[0].frame.minX < tiles4[1].frame.minX && tiles4[1].frame.minX < tiles4[2].frame.minX && tiles4[2].frame.minX < tiles4[3].frame.minX, "row 0 increases left to right")
    expect(tiles4[4].frame.minY > tiles4[0].frame.minY && tiles4[4].frame.minY == tiles4[5].frame.minY, "tiles 4 and 5 sit on row 1")
    expect(tiles4[4].frame.minX == tiles4[0].frame.minX && tiles4[5].frame.minX == tiles4[1].frame.minX, "row 1 aligns under row 0 columns")

    // Responsive reflow on resize.
    gridWindow.setContentSize(NSSize(width: 520, height: 500))
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(gridPane.gridView.currentColumns == 3, "520pt pane reflows to 3 columns")
    expect(gridPane.gridView.tiles[3].frame.minY > gridPane.gridView.tiles[0].frame.minY, "tile 3 moves to row 1 in 3 columns")

    gridWindow.setContentSize(NSSize(width: 360, height: 500))
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(gridPane.gridView.currentColumns == 2, "360pt pane reflows to 2 columns")

    gridWindow.setContentSize(NSSize(width: 220, height: 500))
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(gridPane.gridView.currentColumns == 1, "220pt pane reflows to 1 column")

    gridWindow.setContentSize(NSSize(width: 820, height: 500))
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(gridPane.gridView.currentColumns == 4, "restored width reflows back to 4 columns")

    // Accessible labels, descriptions, and disabled state.
    let pearsTile = gridPane.gridView.tile(id: "pears")!
    let plumsTile = gridPane.gridView.tile(id: "plums")!
    expect(pearsTile.accessibilityRole() == .checkBox, "selectable tile has checkBox role")
    expect((pearsTile.accessibilityLabel() ?? "").contains("Pears"), "tile accessibility label includes title")
    expect((pearsTile.accessibilityLabel() ?? "").contains("Four ripe"), "tile accessibility label includes subtitle")
    expect(!(pearsTile.accessibilityLabel() ?? "").contains("Selected"), "unselected tile label omits Selected")
    expect((pearsTile.accessibilityValue() as? Int) == 0, "unselected checkbox value is 0")
    expect(pearsTile.isAccessibilityEnabled(), "enabled tile is accessible")
    expect((plumsTile.accessibilityLabel() ?? "").contains("Plums") && (plumsTile.accessibilityLabel() ?? "").contains("Out of stock") && (plumsTile.accessibilityLabel() ?? "").contains("Unavailable"), "disabled tile label includes title, detail, Unavailable")
    expect(!plumsTile.isAccessibilityEnabled(), "disabled tile is marked unavailable")
    expect(plumsTile.accessibilityHelp() == "Unavailable", "disabled tile help explains unavailability")

    // Disabled tile refusal.
    expect(!gridPane.gridView.toggleSelection(tileID: "plums"), "disabled tile cannot be selected")
    expect(!gridPane.gridView.activateTile(id: "plums"), "disabled tile cannot be activated")
    expect(!gridPane.gridView.focusTile(id: "plums"), "disabled tile cannot take focus")
    expect(!plumsTile.accessibilityPerformPress(), "disabled tile refuses VO press")
    expect(openedRows.isEmpty, "disabled tile never triggers onOpen")

    // Multi-selection toggling, max cap (3), and session action value syncing.
    expect(gridPane.gridView.toggleSelection(tileID: "pears"), "select pears")
    expect((pearsTile.accessibilityLabel() ?? "").contains("Selected"), "selected tile label includes Selected")
    expect((pearsTile.accessibilityValue() as? Int) == 1, "selected checkbox value is 1")
    expect(gridPane.gridView.toggleSelection(tileID: "apples"), "select apples")
    expect(gridPane.gridView.toggleSelection(tileID: "figs"), "select figs")
    expect(!gridPane.gridView.toggleSelection(tileID: "lemons"), "4th selection refused above maximum 3")
    expect(gridPane.selectedRows.map(\.id) == ["pears", "apples", "figs"], "selectedRows stays in row order")
    expect(gridSession.values["selected"] == #"["apples","figs","pears"]"#, "session action values stay synced as sorted JSON array")
    expect(gridPane.gridView.toggleSelection(tileID: "apples"), "deselect apples")
    expect(gridSession.values["selected"] == #"["figs","pears"]"#, "deselection updates session action values")

    // Arrow-key, Home/End, Space, and Return navigation across tiles (skipping disabled plums).
    expect(gridPane.gridView.focusTile(id: "pears"), "focus pears")
    expect(gridWindow.firstResponder === pearsTile, "window firstResponder moves to focused tile")
    pearsTile.keyDown(with: makeKeyEvent(124)) // Right arrow skips disabled plums -> apples
    expect(gridPane.gridView.focusedTileID == "apples", "Right arrow skips disabled tile to apples")
    expect(gridWindow.firstResponder === gridPane.gridView.tile(id: "apples"), "firstResponder follows arrow navigation")
    gridPane.gridView.tile(id: "apples")!.keyDown(with: makeKeyEvent(124)) // Right -> oranges
    expect(gridPane.gridView.focusedTileID == "oranges", "Right arrow moves to oranges")
    expect(gridPane.gridView.moveFocus(.right) == nil, "Right arrow stops at row edge")
    expect(gridPane.gridView.moveFocus(.left) == "apples", "Left arrow returns to apples")
    expect(gridPane.gridView.moveFocus(.left) == "pears", "Left arrow skips disabled plums back to pears")
    expect(gridPane.gridView.moveFocus(.down) == "figs", "Down arrow moves to figs in same column")
    expect(gridPane.gridView.moveFocus(.right) == "lemons", "Right arrow moves to lemons")
    expect(gridPane.gridView.moveFocus(.up) == nil, "Up arrow refuses disabled plums directly above")
    expect(gridPane.gridView.moveFocus(.first) == "pears", "Home jumps to first enabled tile")
    expect(gridPane.gridView.moveFocus(.last) == "lemons", "End jumps to last enabled tile")

    // Return activates destination; Space toggles selection.
    let lemonsTile = gridPane.gridView.tile(id: "lemons")!
    lemonsTile.keyDown(with: makeKeyEvent(36, characters: "\r"))
    expect(openedRows == ["lemons"], "Return activates tile destination")
    lemonsTile.keyDown(with: makeKeyEvent(49, characters: " "))
    expect(gridPane.selectedRows.map(\.id) == ["pears", "figs", "lemons"], "Space toggles selection on selectable grid")
    lemonsTile.keyDown(with: makeKeyEvent(49, characters: " "))
    expect(gridPane.selectedRows.map(\.id) == ["pears", "figs"], "Second Space deselects tile")

    // Focus preservation by stable tile ID across Reverse order refresh AND resize reflow.
    expect(gridPane.gridView.focusTile(id: "apples"), "focus apples before refresh")
    let reversedSession = MacSession(instance: reversedReply.instance!, screen: reversedScreen, editor: nil)
    gridPane.show(reversedSession)
    gridWindow.layoutIfNeeded()
    expect(gridPane.gridView.tiles.map(\.tileID) == ["lemons", "figs", "oranges", "apples", "plums", "pears"], "reversed tiles render in row-major order")
    expect(gridPane.gridView.focusedTileID == "apples", "focus follows stable tile ID apples across reorder")
    expect(gridWindow.firstResponder === gridPane.gridView.tile(id: "apples"), "AppKit firstResponder stays on apples after reorder")
    expect(gridPane.selectedRows.map(\.id) == ["figs", "pears"], "selection follows stable IDs across reorder")
    expect(reversedSession.values["selected"] == #"["figs","pears"]"#, "reversed session syncs preserved selection")
    gridWindow.setContentSize(NSSize(width: 360, height: 500))
    gridWindow.layoutIfNeeded()
    gridPane.gridView.reflow()
    expect(gridPane.gridView.currentColumns == 2 && gridPane.gridView.focusedTileID == "apples" && gridWindow.firstResponder === gridPane.gridView.tile(id: "apples"), "focus survives column reflow")

    // Selection pruning of removed/disabled IDs on refresh + focus fallback when focused tile becomes disabled.
    let prunedScreen = try decodeReply(#"{"version":1,"instance":"gp1","screen":{"route":"/lists/grid","title":"Fruit grid","list":{"grid":{"columns":3},"selection":{"key":"selected","maximum":3},"rows":[{"id":"lemons","title":"Lemons","destination":"/lists/rows/6"},{"id":"figs","title":"Figs","disabled":true},{"id":"apples","title":"Apples","disabled":true}]}}}"#).screen!
    let prunedSession = MacSession(instance: "gp1", screen: prunedScreen, editor: nil)
    gridPane.show(prunedSession)
    expect(gridPane.selectedRows.isEmpty, "removed (pears) and newly disabled (figs) IDs are pruned from selection")
    expect(prunedSession.values["selected"] == "[]", "pruned empty selection syncs to session values")
    expect(gridPane.gridView.focusedTileID == "lemons", "focus falls back from newly disabled apples to enabled lemons")

    // Single selection (maximum == 1), explicit tile actions, badge, header/footer, non-selectable click activation, empty state, and 128-tile cap.
    let actionGridScreen = try decodeReply(#"{"version":1,"instance":"ga1","screen":{"route":"/custom-grid","title":"Assets","list":{"grid":{"columns":2},"header":"Library","footer":"3 assets","selection":{"key":"pick","selected":["a"],"maximum":1},"rows":[{"id":"a","title":"Alpha","subtitle":"Vector","metadata":"SVG","destination":"/assets/a","trailingActions":[{"id":"archive","label":"Archive","role":"destructive"}]},{"id":"b","title":"Beta","subtitle":"Raster","metadata":"PNG","destination":"/assets/b","leadingActions":[{"id":"pin","label":"Pin"}]},{"id":"c","title":"Gamma","disabled":true,"trailingActions":[{"id":"archive","label":"Archive"}]}]}}}"#).screen!
    let actionSession = MacSession(instance: "ga1", screen: actionGridScreen, editor: nil)
    gridPane.show(actionSession)
    expect(gridPane.selectedRows.map(\.id) == ["a"], "initial single selection from list.selection.selected")
    expect(actionSession.values["pick"] == #"["a"]"#, "initial single selection synced")
    expect(gridPane.gridView.tile(id: "a")!.badgeText == "SVG", "metadata badge displayed on tile")
    expect(gridPane.gridView.tile(id: "a")!.inlineActionButtons.count == 1, "explicit tile action button mounted")
    expect(gridPane.gridView.toggleSelection(tileID: "b"), "single selection switches from a to b")
    expect(gridPane.selectedRows.map(\.id) == ["b"] && actionSession.values["pick"] == #"["b"]"#, "single selection replaces previous choice")
    expect(gridPane.gridView.toggleSelection(tileID: "b"), "single selection toggles off on second press")
    expect(gridPane.selectedRows.isEmpty && actionSession.values["pick"] == "[]", "single selection clears to empty")

    // Header and footer visibility on grid screen.
    expect(mediaViews(NSTextField.self, in: gridPane.view).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == "Library" }, "grid header is visible")
    expect(mediaViews(NSTextField.self, in: gridPane.view).contains { !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == "3 assets" }, "grid footer is visible")

    // Single-click toggles selectable tile; double-click activates its destination.
    let tileA = gridPane.gridView.tile(id: "a")!
    tileA.mouseDown(with: makeMouseEvent(clickCount: 1))
    expect(gridPane.selectedRows.map(\.id) == ["a"], "single click selects selectable tile")
    let openedBeforeDouble = openedRows.count
    tileA.mouseDown(with: makeMouseEvent(clickCount: 2))
    expect(openedRows.count == openedBeforeDouble + 1 && openedRows.last == "a", "double click activates selectable tile destination")

    // Explicit tile actions via inline button & context menu + disabled refusal.
    let pinButton = gridPane.gridView.tile(id: "b")!.inlineActionButtons[0]
    pinButton.performClick(nil)
    expect(rowActionsRun == ["b:pin"], "inline tile action button dispatches row action")
    expect(!gridPane.gridView.triggerRowAction(tileID: "c", actionID: "archive"), "disabled tile refuses row action")
    let tileMenu = gridPane.gridView.tile(id: "a")!.menu!
    gridPane.gridView.menuNeedsUpdate(tileMenu)
    let archiveIndex = tileMenu.items.firstIndex { $0.title == "Archive" }!
    tileMenu.performActionForItem(at: archiveIndex)
    expect(rowActionsRun == ["b:pin", "a:archive"], "context menu dispatches tile action by ID")

    // Busy / modal gating via canInteract.
    var allowGrid = false
    gridPane.canInteract = { allowGrid }
    expect(!gridPane.gridView.toggleSelection(tileID: "a"), "canInteract=false blocks selection")
    expect(!gridPane.gridView.activateTile(id: "a"), "canInteract=false blocks tile activation")
    expect(!gridPane.gridView.triggerRowAction(tileID: "b", actionID: "pin"), "canInteract=false blocks tile actions")
    expect(gridPane.gridView.moveFocus(.right) == nil, "canInteract=false blocks arrow focus movement")
    expect(!gridPane.gridView.tile(id: "a")!.accessibilityPerformPress(), "canInteract=false blocks VO press")
    let blockedMenu = gridPane.gridView.tile(id: "a")!.menu!
    gridPane.gridView.menuNeedsUpdate(blockedMenu)
    expect(blockedMenu.items.isEmpty, "canInteract=false blocks context menu population")
    allowGrid = true

    // Non-selectable grid activates destination on single click and VO press.
    let navGridScreen = try decodeReply(#"{"version":1,"instance":"gn1","screen":{"route":"/nav-grid","title":"Destinations","list":{"grid":{"columns":2},"rows":[{"id":"d1","title":"One","destination":"/one"}]}}}"#).screen!
    gridPane.show(MacSession(instance: "gn1", screen: navGridScreen, editor: nil))
    let d1 = gridPane.gridView.tile(id: "d1")!
    expect(d1.accessibilityRole() == .button, "non-selectable tile uses button role")
    let openedBeforeNav = openedRows.count
    d1.mouseDown(with: makeMouseEvent(clickCount: 1))
    expect(openedRows.count == openedBeforeNav + 1 && openedRows.last == "d1", "single click activates non-selectable tile destination")
    expect(d1.accessibilityPerformPress(), "non-selectable tile activates destination on VO press")
    expect(openedRows.count == openedBeforeNav + 2 && openedRows.last == "d1", "VO press dispatches onOpen")

    // Empty grid state.
    let emptyGridScreen = try decodeReply(#"{"version":1,"instance":"ge1","screen":{"route":"/empty-grid","title":"Empty","list":{"grid":{"columns":3},"empty":"No tiles here.","rows":[]}}}"#).screen!
    gridPane.show(MacSession(instance: "ge1", screen: emptyGridScreen, editor: nil))
    expect(gridPane.gridView.tiles.isEmpty, "empty grid has zero tiles")
    expect(mediaViews(NSTextField.self, in: gridPane.view).contains { !$0.isHidden && $0.stringValue == "No tiles here." }, "empty grid displays list.empty")

    // 128-tile cap.
    let manyRows = (0..<140).map { #"{"id":"t\#($0)","title":"Tile \#($0)"}"# }.joined(separator: ",")
    let cappedGridScreen = try decodeReply(#"{"version":1,"instance":"gc1","screen":{"route":"/capped","title":"Many","list":{"grid":{"columns":6},"rows":["# + manyRows + "]}}}").screen!
    gridPane.show(MacSession(instance: "gc1", screen: cappedGridScreen, editor: nil))
    expect(gridPane.gridView.tiles.count == 128, "grid caps rendered tiles at 128")

    // 2. Real Go-marshaled Gallery /gallery/rich-text decode, bold spans, unchanged re-bind skip & clamped selection preservation.
    let richReply = try decodeReply(fixtures.richTextInitial)
    let richRevisedReply = try decodeReply(fixtures.richTextRevised)
    let richScreen = richReply.screen!
    let richRevisedScreen = richRevisedReply.screen!
    expect(richScreen.title == "Reading room hours", "gallery rich text title decoded")
    expect(richScreen.richText?.spans.count == 2, "gallery rich text spans decoded")
    expect(richScreen.richText?.spans[0] == MacTextSpan(text: "Saturday", bold: true), "first gallery span is bold Saturday")
    expect(richScreen.richText?.spans[1].isBold == false, "second gallery span is normal weight")

    let richPane = MacPaneController(column: .detail)
    richPane.view.frame = NSRect(x: 0, y: 0, width: 500, height: 400)
    richPane.show(MacSession(instance: richReply.instance!, screen: richScreen, editor: nil))
    let rtv = richPane.richTextView.textView
    expect(!richPane.richTextView.isHidden, "richTextView is shown for rich text screens")
    expect(richPane.gridView.isHidden, "gridView is hidden for rich text screens")
    expect(!rtv.isEditable, "rich text view is non-editable")
    expect(rtv.isSelectable, "rich text view is selectable")
    expect(!rtv.isAutomaticLinkDetectionEnabled, "automatic link detection is disabled")
    expect(!rtv.isAutomaticDataDetectionEnabled, "automatic data detection is disabled")
    expect(rtv.string.hasPrefix("Saturday\n10 a.m. to 4 p.m."), "rich text renders exact literal Gallery text")
    expect(richPane.richTextView.bindCount == 1, "initial render binds once")

    let storage = rtv.textStorage!
    var boldRange = NSRange()
    let firstFont = storage.attribute(.font, at: 0, effectiveRange: &boldRange) as? NSFont
    expect(fontIsBold(firstFont) && boldRange == NSRange(location: 0, length: 8), "Saturday is bold across exact UTF-16 range 0..<8")
    let newlineFont = storage.attribute(.font, at: 8, effectiveRange: nil) as? NSFont
    expect(!fontIsBold(newlineFont), "newline and body after Saturday are not bold")

    // Unchanged content skips redundant re-bind and preserves exact selection.
    rtv.setSelectedRange(NSRange(location: 2, length: 6))
    richPane.show(MacSession(instance: "rt-same", screen: richScreen, editor: nil))
    expect(richPane.richTextView.bindCount == 1, "unchanged rich text skips redundant re-bind")
    expect(rtv.selectedRange() == NSRange(location: 2, length: 6), "selection survives unchanged re-bind")

    // In-place refresh (Gallery Switch hours) preserves selection and clamps if text shrinks.
    let initialUTF16Len = (rtv.string as NSString).length
    rtv.setSelectedRange(NSRange(location: initialUTF16Len - 5, length: 5))
    richPane.show(MacSession(instance: richRevisedReply.instance!, screen: richRevisedScreen, editor: nil))
    let revisedUTF16Len = (rtv.string as NSString).length
    expect(richPane.richTextView.bindCount == 2, "changed rich text re-binds once")
    expect(revisedUTF16Len < initialUTF16Len, "revised Gallery hours text is shorter to exercise clamping")
    expect(rtv.string.hasPrefix("Saturday\nNoon to 6 p.m."), "Switch hours updated literal text")
    let clamped = rtv.selectedRange()
    expect(clamped.location == initialUTF16Len - 5 && clamped.location + clamped.length == revisedUTF16Len, "selection at end is clamped cleanly to new UTF-16 length")

    // Selection inside preserved prefix survives intact across refresh.
    rtv.setSelectedRange(NSRange(location: 1, length: 5))
    richPane.show(MacSession(instance: "rt-back", screen: richScreen, editor: nil))
    expect(rtv.selectedRange() == NSRange(location: 1, length: 5), "in-bounds selection is preserved verbatim on refresh")

    // UTF-16 emoji surrogate pairs, adjacent bold coalescing, literal HTML/Markdown/URL, and malformed span skipping.
    let emojiSpans = [
        MacTextSpan(text: "😀 ", bold: nil),
        MacTextSpan(text: "<b>Bold", bold: true),
        MacTextSpan(text: " & Café</b>", bold: true),
        MacTextSpan(text: " https://example.com **md**", bold: false),
    ]
    let boldRanges = macRichTextBoldRanges(emojiSpans)
    expect(boldRanges == [NSRange(location: 3, length: 18)], "adjacent bold runs coalesce after 2-unit UTF-16 emoji surrogate pair")
    let attr = macRichTextAttributedString(emojiSpans)
    expect(attr.string == "😀 <b>Bold & Café</b> https://example.com **md**", "HTML, Markdown, and URLs stay literal")
    var eff = NSRange()
    let emojiFont = attr.attribute(.font, at: 0, effectiveRange: &eff) as? NSFont
    expect(!fontIsBold(emojiFont) && eff == NSRange(location: 0, length: 3), "emoji + space stay normal font")
    let coalescedFont = attr.attribute(.font, at: 3, effectiveRange: &eff) as? NSFont
    expect(fontIsBold(coalescedFont) && eff == NSRange(location: 3, length: 18), "coalesced bold run spans exact UTF-16 range 3..<21")
    let trailingFont = attr.attribute(.font, at: 21, effectiveRange: &eff) as? NSFont
    expect(!fontIsBold(trailingFont) && attr.attribute(.link, at: 22, effectiveRange: nil) == nil, "URL gets no link attribute and stays normal font")

    // Malformed richText entries are skipped safely without breaking screen decoding.
    let malformed = try decodeReply(#"{"version":1,"instance":"rm1","screen":{"route":"/rt","title":"Notice","richText":[{"text":"Keep","bold":true},{"bold":true},42,null,{"text":""},{"text":"Bad\u0000NUL"},{"text":"Bad\tTab"},{"text":"Bad\rCR"},{"text":"WrongBold","bold":"yes"},{"text":"Valid"}]}}"#).screen!
    expect(malformed.richText?.spans == [MacTextSpan(text: "Keep", bold: true), MacTextSpan(text: "Valid", bold: nil)], "malformed span entries are skipped safely")

    // 3. Renderer hello advertises grid/v1 and rich-text/v1 and syncs detail grid selection on action submit.
    let log = FileWireLog()
    let detailGridJSON = fixtures.gridInitial
    let rootListJSON = #"{"version":1,"instance":"root-1","screen":{"route":"/lists","title":"Lists","list":{"rows":[{"id":"grid","title":"Grid","destination":"/lists/grid"}]}}}"#
    let rendererBackend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/lists" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: [String: Any] = [:]) throws -> String {
            let data = try JSONSerialization.data(withJSONObject: fields.merging(["version": 1]) { first, _ in first })
            return String(decoding: data, as: UTF8.self)
        }
        switch input["kind"] as! String {
        case "hello":
            return try reply(["connection": "conn-grid"])
        case "open":
            if input["route"] as? String == "/lists/grid" {
                return detailGridJSON
            }
            return rootListJSON
        case "action":
            return try reply(["response": ["version": 1]])
        case "complete":
            return try reply(["response": ["version": 1, "announcement": "Order reversed."]])
        default:
            return try reply()
        }
    })
    let renderer = GofastrMacRenderer(backend: rendererBackend)
    renderer.start(directory: dir.path, title: "Grid Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    awaitUI("hello advertised grid/v1 and rich-text/v1") { !log.matching("hello").isEmpty }
    let helloCaps = ((log.matching("hello")[0]["hello"] as? [String: Any])?["capabilities"] as? [String: String]) ?? [:]
    expect(helloCaps["grid/v1"] == "available", "AppKit hello advertises grid/v1")
    expect(helloCaps["rich-text/v1"] == "available", "AppKit hello advertises rich-text/v1")

    // Open /lists/grid in detail column, select two tiles, and run Reverse order toolbar action.
    awaitUI("root list opens") { !mediaViews(MacTableView.self, in: host.contentView!).isEmpty && !log.matching("open").isEmpty }
    let rootTable = mediaViews(MacTableView.self, in: host.contentView!).first!
    rootTable.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("detail grid mounts") {
        mediaViews(MacGridView.self, in: host.contentView!).contains { !$0.isHidden && $0.tiles.count == 6 }
    }
    let mountedGrid = mediaViews(MacGridView.self, in: host.contentView!).first { !$0.isHidden }!
    expect(mountedGrid.toggleSelection(tileID: "pears"), "select pears in mounted detail grid")
    expect(mountedGrid.toggleSelection(tileID: "figs"), "select figs in mounted detail grid")
    awaitUI("Reverse order toolbar item appears") { host.toolbar?.items.contains { $0.label == "Reverse order" } == true }
    let reverseItem = host.toolbar!.items.first { $0.label == "Reverse order" }!
    expect(NSApp.sendAction(reverseItem.action!, to: reverseItem.target, from: reverseItem), "invoke Reverse order")
    awaitUI("action submits detail grid selection") { !log.matching("action").isEmpty }
    let submittedValues = (log.matching("action")[0]["values"] as? [String: String]) ?? [:]
    expect(submittedValues["selected"] == #"["figs","pears"]"#, "detail grid action carries selected tile IDs")
}
`
