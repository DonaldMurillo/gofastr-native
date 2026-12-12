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

type galleryGridRichTextFixtures struct {
	GridInitial     string `json:"gridInitial"`
	GridChild       string `json:"gridChild"`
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

	gridChildWire, _ := cmd(map[string]any{
		"version":    1,
		"kind":       "open",
		"connection": conn,
		"route":      "/lists/rows/3",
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
		GridChild:       gridChildWire,
		RichTextInitial: richInitialWire,
		RichTextRevised: richRevisedWire,
	}
}

func writeGalleryGridRichTextFixtures(t *testing.T, dir string) string {
	t.Helper()
	fixtures := buildGalleryGridRichTextFixtures(t)
	data, err := json.Marshal(struct {
		galleryGridRichTextFixtures
		Collection map[string]string `json:"collection"`
	}{fixtures, buildGridCollectionFixtures(t)})
	if err != nil {
		t.Fatalf("marshal gallery fixtures: %v", err)
	}
	path := filepath.Join(dir, "gallery_grid_richtext.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write gallery fixtures: %v", err)
	}
	return path
}

// buildGridCollectionFixtures opens grid variants through the runtime and
// checks that a grid with swipe actions is refused at that same boundary.
func buildGridCollectionFixtures(t *testing.T) map[string]string {
	t.Helper()
	render := func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		query := strings.TrimSpace(request.Values["q"])
		if request.Values != nil {
			request.Values["q"] = query
		}
		stock := request.Values["stock"]
		if stock == "" {
			stock = "false"
		}
		page := request.Values["page"]
		list := &nativeui.List{
			Grid: &nativeui.GridLayout{Columns: 2}, SearchKey: "q", Empty: "No tiles here.",
			Filters:   []nativeui.Field{{Key: "stock", Label: "In stock", Kind: "toggle", Value: stock}},
			Selection: &nativeui.Selection{Key: "selected"},
			Paging:    &nativeui.Paging{Key: "page", Label: "Load More"},
		}
		if query != "none" {
			list.Rows = []nativeui.Row{{ID: "a", Title: "Alpha"}, {ID: "b", Title: "Beta", Destination: "/child"}}
		}
		if page == "" {
			list.Paging.Next = "more"
		} else {
			list.Rows = append(list.Rows, nativeui.Row{ID: "c", Title: "Gamma"})
		}
		if request.Route == "/invalid" {
			list.Rows[1].LeadingActions = []nativeui.RowAction{{ID: "pin", Label: "Pin"}}
			list.Rows[1].TrailingActions = []nativeui.RowAction{{ID: "archive", Label: "Archive"}}
		}
		return nativeui.Screen{Route: request.Route, Title: "Tiles", List: list,
			Actions: []nativeui.Action{{ID: "save", Label: "Save selection", Primary: true}}}, nil
	}
	save := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	actions := map[string]nativeui.Handle{"save": save, "pin": save, "archive": save}
	ordinaryList := func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		screen := nativeui.Screen{
			Title: "Choices",
			List: &nativeui.List{
				Rows:      []nativeui.Row{{ID: "a", Title: "Alpha"}, {ID: "b", Title: "Beta"}},
				Selection: &nativeui.Selection{Key: "selected", Selected: []string{"a", "b"}},
			},
			Actions: []nativeui.Action{{ID: "submit", Label: "Submit choices", Primary: true}},
		}
		if request.Route == "/deeper" {
			screen.Actions = []nativeui.Action{
				{ID: "inspect", Label: "Inspect rows", Primary: true},
				{ID: "show-sheet", Label: "Show choices sheet", Icon: "info"},
			}
		}
		return screen, nil
	}
	app, err := nativeui.New("/collection",
		nativeui.Route{Path: "/collection", Screen: render, Actions: actions},
		nativeui.Route{Path: "/invalid", Screen: render, Actions: actions},
		nativeui.Route{Path: "/child", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Child", Text: "Child", Actions: []nativeui.Action{
				{ID: "deeper", Label: "Open deeper", Primary: true},
			}}, nil
		}, Actions: map[string]nativeui.Handle{"deeper": save}},
		nativeui.Route{Path: "/deeper", Screen: ordinaryList, Actions: map[string]nativeui.Handle{"inspect": save, "show-sheet": save}},
		nativeui.Route{Path: "/sheet", Screen: ordinaryList, Actions: map[string]nativeui.Handle{"submit": save}},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cmd := func(command nativeui.Command) (string, nativeui.Reply) {
		t.Helper()
		command.Version = 1
		raw, err := json.Marshal(command)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := rt.CommandJSON(t.Context(), string(raw))
		if err != nil {
			t.Fatal(err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(wire), &reply); err != nil {
			t.Fatal(err)
		}
		return wire, reply
	}
	_, hello := cmd(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "appkit", Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityGrid:       nativeui.SupportAvailable,
		},
	}})
	if hello.Error != nil || hello.Connection == "" {
		t.Fatalf("hello: %+v", hello)
	}
	open := func(route string, values map[string]string) (string, nativeui.Reply) {
		return cmd(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: route, Values: values})
	}
	fixtures := make(map[string]string)
	for _, tc := range []struct {
		name   string
		route  string
		values map[string]string
	}{
		{"initial", "/collection", nil},
		{"page", "/collection", map[string]string{"page": "more"}},
		{"search", "/collection", map[string]string{"q": "  fruit  "}},
		{"filter", "/collection", map[string]string{"q": "fruit", "stock": "true"}},
		{"empty", "/collection", map[string]string{"q": "none"}},
		{"child", "/child", nil},
		{"deeper", "/deeper", nil},
		{"sheet", "/sheet", nil},
	} {
		wire, reply := open(tc.route, tc.values)
		if reply.Error != nil || reply.Screen == nil || reply.Instance == "" {
			t.Fatalf("open %s: %s", tc.name, wire)
		}
		fixtures[tc.name] = wire
		if tc.name == "deeper" || tc.name == "sheet" {
			if got := reply.Screen.Values["selected"]; got != `["a","b"]` {
				t.Fatalf("%s preselected IDs: got %q, want both IDs", tc.name, got)
			}
		}
		if tc.name == "empty" {
			if !strings.Contains(wire, `"rows":[]`) {
				t.Fatalf("runtime did not normalize empty rows: %s", wire)
			}
			// The current runtime normalizes nil slices before encoding. Marshal
			// the same Go reply with nil rows to exercise the nullable wire shape.
			reply.Screen.List.Rows = nil
			raw, err := json.Marshal(reply)
			if err != nil || !strings.Contains(string(raw), `"rows":null`) {
				t.Fatalf("marshal null rows: %v %s", err, raw)
			}
			fixtures["emptyNull"] = string(raw)
		}
	}
	wire, rejected := open("/invalid", nil)
	if rejected.Error == nil || rejected.Instance != "" || rejected.Screen != nil {
		t.Fatalf("runtime admitted swipe actions on grid rows: %s", wire)
	}
	// Feed the rejected definition to the renderer only as negative input.
	invalid, err := render(t.Context(), nativeui.Request{Route: "/invalid"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(nativeui.Reply{Version: 1, Instance: "invalid", Screen: &invalid})
	if err != nil {
		t.Fatal(err)
	}
	fixtures["rejected"] = string(raw)
	return fixtures
}

func TestAppKitGridCollectionRuntime(t *testing.T) {
	buildGridCollectionFixtures(t)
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
    let gridChild: String
    let collection: [String: String]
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
    gridPane.onOpen = { openedRows.append($0.id ?? "") }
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
    reversedSession.keepGridState(from: gridSession)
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
    prunedSession.keepGridState(from: reversedSession)
    gridPane.show(prunedSession)
    expect(gridPane.selectedRows.isEmpty, "removed (pears) and newly disabled (figs) IDs are pruned from selection")
    expect(prunedSession.values["selected"] == "[]", "pruned empty selection syncs to session values")
    expect(gridPane.gridView.focusedTileID == "lemons", "focus falls back from newly disabled apples to enabled lemons")

    // Single selection (maximum == 1), badge, header/footer, non-selectable click activation, empty state, and 128-tile cap.
    let singleGridScreen = try decodeReply(#"{"version":1,"instance":"ga1","screen":{"route":"/custom-grid","title":"Assets","list":{"grid":{"columns":2},"header":"Library","footer":"3 assets","selection":{"key":"pick","selected":["a"],"maximum":1},"rows":[{"id":"a","title":"Alpha","subtitle":"Vector","metadata":"SVG","destination":"/assets/a"},{"id":"b","title":"Beta","subtitle":"Raster","metadata":"PNG","destination":"/assets/b"},{"id":"c","title":"Gamma","disabled":true}]}}}"#).screen!
    let singleSession = MacSession(instance: "ga1", screen: singleGridScreen, editor: nil)
    gridPane.show(singleSession)
    expect(gridPane.selectedRows.map(\.id) == ["a"], "initial single selection from list.selection.selected")
    expect(singleSession.values["pick"] == #"["a"]"#, "initial single selection synced")
    expect(gridPane.gridView.tile(id: "a")!.badgeText == "SVG", "metadata badge displayed on tile")
    expect(gridPane.gridView.toggleSelection(tileID: "b"), "single selection switches from a to b")
    expect(gridPane.selectedRows.map(\.id) == ["b"] && singleSession.values["pick"] == #"["b"]"#, "single selection replaces previous choice")
    expect(gridPane.gridView.toggleSelection(tileID: "b"), "single selection toggles off on second press")
    expect(gridPane.selectedRows.isEmpty && singleSession.values["pick"] == "[]", "single selection clears to empty")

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

    // Busy / modal gating via canInteract.
    var allowGrid = false
    gridPane.canInteract = { allowGrid }
    expect(!gridPane.gridView.toggleSelection(tileID: "a"), "canInteract=false blocks selection")
    expect(!gridPane.gridView.activateTile(id: "a"), "canInteract=false blocks tile activation")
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
            switch input["route"] as? String {
            case "/lists/grid": return detailGridJSON
            case "/lists/rows/3": return fixtures.gridChild
            default: return rootListJSON
            }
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
    awaitUI("root list opens") {
        !log.matching("open").isEmpty && mediaViews(MacTableView.self, in: host.contentView!).contains { $0.numberOfRows == 1 }
    }
    let rootTable = mediaViews(MacTableView.self, in: host.contentView!).first { $0.numberOfRows == 1 }!
    rootTable.selectRowIndexes(IndexSet(integer: 0), byExtendingSelection: false)
    awaitUI("detail grid mounts") {
        mediaViews(MacGridView.self, in: host.contentView!).contains { !$0.isHidden && $0.tiles.count == 6 }
    }
    let mountedGrid = mediaViews(MacGridView.self, in: host.contentView!).first { !$0.isHidden }!
    expect(mountedGrid.toggleSelection(tileID: "pears"), "select pears in mounted detail grid")
    expect(mountedGrid.toggleSelection(tileID: "figs"), "select figs in mounted detail grid")
    expect(mountedGrid.focusTile(id: "apples"), "focus apples before opening its detail")
    mountedGrid.tile(id: "apples")!.keyDown(with: makeKeyEvent(36, characters: "\r"))
    awaitUI("child replaces the detail grid") {
        mountedGrid.isHidden && host.toolbar?.items.contains { $0.label == "Back" } == true
    }
    renderer.goBack(nil)
    awaitUI("Back shows the retained detail grid") { !mountedGrid.isHidden && mountedGrid.tiles.count == 6 }
    expect(mountedGrid.selectedIDs == ["pears", "figs"], "Back restores changed selection from the retained session")
    expect(mountedGrid.focusedTileID == "apples", "Back restores the retained session's focused tile")
    expect(host.firstResponder === mountedGrid.tile(id: "apples"), "Back restores keyboard focus to the retained tile")
    awaitUI("Reverse order toolbar item appears") { host.toolbar?.items.contains { $0.label == "Reverse order" } == true }
    let reverseItem = host.toolbar!.items.first { $0.label == "Reverse order" }!
    expect(NSApp.sendAction(reverseItem.action!, to: reverseItem.target, from: reverseItem), "invoke Reverse order")
    awaitUI("action submits detail grid selection") { !log.matching("action").isEmpty }
    let submittedValues = (log.matching("action")[0]["values"] as? [String: String]) ?? [:]
    expect(submittedValues["selected"] == #"["figs","pears"]"#, "detail grid action carries selected tile IDs")
}

func checkEmptyGrid(_ fixtures: [String: String]) throws {
    for key in ["empty", "emptyNull"] {
        let reply = try decodeReply(fixtures[key]!)
        let pane = MacPaneController(column: .detail)
        let session = MacSession(instance: reply.instance!, screen: reply.screen!, editor: nil)
        pane.show(session)
        expect(!pane.gridView.isHidden && pane.gridView.tiles.isEmpty, "Go \(key) reply renders a grid with zero tiles")
        expect(mediaViews(NSTextField.self, in: pane.view).contains {
            !$0.isHiddenOrHasHiddenAncestor && $0.stringValue == "No tiles here."
        }, "Go \(key) reply displays list.empty")
    }
}

func checkRejectedGridActions(_ fixtures: [String: String]) throws {
    let reply = try decodeReply(fixtures["rejected"]!)
    let pane = MacPaneController(column: .detail)
    let session = MacSession(instance: reply.instance!, screen: reply.screen!, editor: nil)
    pane.show(session)
    let tile = pane.gridView.tile(id: "b")!
    expect(mediaViews(NSButton.self, in: tile).isEmpty, "grid exposes no inline swipe actions")
    let menu = tile.menu!
    pane.gridView.menuNeedsUpdate(menu)
    expect(menu.items.map(\.title) == ["Open"], "grid menu offers destination activation only")
}

func collectionBackend(_ fixtures: [String: String], log: FileWireLog) -> GofastrMacBackend {
    GofastrMacBackend(start: { _ in }, stop: {}, root: { "/collection" }, command: { wire in
        let input = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as? String {
        case "hello":
            return #"{"version":1,"connection":"collection"}"#
        case "open":
            switch input["route"] as? String {
            case "/child": return fixtures["child"]!
            case "/deeper": return fixtures["deeper"]!
            case "/sheet": return fixtures["sheet"]!
            default: break
            }
            let values = (input["values"] as? [String: String]) ?? [:]
            if values["stock"] == "true" { return fixtures["filter"]! }
            if values["q"] == "  fruit  " { return fixtures["search"]! }
            if values["page"] == "more" { return fixtures["page"]! }
            return fixtures["initial"]!
        case "complete":
            let requestID = input["requestId"] as? String
            let action = log.matching("action").last { $0["requestId"] as? String == requestID }
            switch action?["action"] as? String {
            case "deeper":
                return #"{"version":1,"response":{"version":1,"navigation":{"kind":"push","route":"/deeper"}}}"#
            case "show-sheet":
                return #"{"version":1,"response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}}"#
            case "submit":
                return #"{"version":1,"response":{"version":1,"navigation":{"kind":"dismiss"}}}"#
            default:
                return #"{"version":1,"response":{"version":1}}"#
            }
        case "action":
            return #"{"version":1,"response":{"version":1}}"#
        default:
            return #"{"version":1}"#
        }
    })
}

func clickCollectionToolbarAction(_ label: String, in host: NSWindow) {
    awaitUI("toolbar action " + label) { host.toolbar?.items.contains { $0.label == label } == true }
    let item = host.toolbar!.items.first { $0.label == label }!
    expect(NSApp.sendAction(item.action!, to: item.target, from: item), "click " + label)
}

func checkGridQuery(_ fixtures: [String: String], in dir: URL) throws {
    let log = FileWireLog()
    let renderer = GofastrMacRenderer(backend: collectionBackend(fixtures, log: log))
    renderer.start(directory: dir.path, title: "Collection")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    let split = host.contentViewController as! NSSplitViewController
    let pane = split.splitViewItems[1].viewController as! MacPaneController
    let grid = pane.gridView
    awaitUI("content grid opens") { grid.tiles.count == 2 }
    expect(grid.toggleSelection(tileID: "b"), "select a tile whose destination opens in detail")
    awaitUI("selected tile opens its detail") { log.matching("open").contains { $0["route"] as? String == "/child" } }
    let more = mediaViews(NSButton.self, in: pane.view).first { $0.title == "Load More" }!
    more.performClick(nil)
    awaitUI("next page opens") { grid.tiles.count == 3 }
    expect(grid.selectedIDs == ["b"], "paging with the same search and filter preserves selection")
    let search = host.toolbar!.items.compactMap { $0 as? NSSearchToolbarItem }.first!.searchField
    search.stringValue = " "
    expect(NSApp.sendAction(search.action!, to: search.target, from: search), "submit equivalent search")
    awaitUI("equivalent search resets the page") { grid.tiles.count == 2 }
    expect(grid.selectedIDs == ["b"], "equivalent rendered query preserves selection")

    clickCollectionToolbarAction("Open deeper", in: host)
    clickCollectionToolbarAction("Inspect rows", in: host)
    awaitUI("ordinary detail list submits action") { log.matching("action").contains { $0["action"] as? String == "inspect" } }
    let inspectValues = log.matching("action").first { $0["action"] as? String == "inspect" }?["values"] as? [String: String]
    expect(inspectValues?["selected"] == #"["a","b"]"#, "ordinary detail action retains both Go-selected rows")
    awaitUI("detail action refreshes the ordinary list") {
        log.matching("open").filter { $0["route"] as? String == "/deeper" }.count == 2
    }

    search.stringValue = "  fruit  "
    expect(NSApp.sendAction(search.action!, to: search.target, from: search), "submit changed search")
    awaitUI("changed search opens") { pane.screen?.values?["q"] == "fruit" }
    expect(grid.tile(id: "b") != nil && grid.selectedIDs.isEmpty, "changed search clears overlapping selection with detail still open")
    expect(grid.focusedTileID == "a", "changed search starts focus in the new results")
    expect(grid.toggleSelection(tileID: "b"), "select the overlapping tile in the new query")

    let filter = host.toolbar!.items.compactMap { $0 as? NSMenuToolbarItem }.first { $0.label == "Filter" }!
    let choice = filter.menu.items.first { ($0.representedObject as? [String]) == ["stock", "true"] }!
    expect(NSApp.sendAction(choice.action!, to: choice.target, from: choice), "change filter")
    awaitUI("changed filter opens") { pane.screen?.values?["stock"] == "true" }
    expect(grid.tile(id: "b") != nil && grid.selectedIDs.isEmpty, "changed filter clears overlapping selection")
    renderer.goBack(nil)
    awaitUI("Back restores the first detail") { host.toolbar?.items.contains { $0.label == "Open deeper" } == true }
    expect(grid.selectedIDs.isEmpty && grid.focusedTileID == "a", "Back leaves the new query's selection and focus intact")
    let save = host.toolbar!.items.first { $0.label == "Save selection" }!
    expect(NSApp.sendAction(save.action!, to: save.target, from: save), "submit screen action after filtering")
    awaitUI("screen action submits filtered collection") { log.matching("action").contains { $0["action"] as? String == "save" } }
    let submitted = log.matching("action").first { $0["action"] as? String == "save" }?["values"] as? [String: String]
    expect(submitted?["selected"] == "[]" && submitted?["q"] == "fruit" && submitted?["stock"] == "true",
        "screen action gets the new canonical query and empty selection")
}

func checkOrdinarySheetSelection(_ fixtures: [String: String], in dir: URL) {
    let log = FileWireLog()
    let renderer = GofastrMacRenderer(backend: collectionBackend(fixtures, log: log))
    renderer.start(directory: dir.path, title: "Sheet Selection")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }
    let split = host.contentViewController as! NSSplitViewController
    let pane = split.splitViewItems[1].viewController as! MacPaneController
    let grid = pane.gridView
    awaitUI("collection opens before the sheet") { grid.tile(id: "b") != nil }
    expect(grid.activateTile(id: "b"), "open the tile detail")
    clickCollectionToolbarAction("Open deeper", in: host)
    clickCollectionToolbarAction("Show choices sheet", in: host)
    awaitUI("ordinary list sheet mounts") { host.attachedSheet != nil }

    let sheet = host.attachedSheet!.contentViewController as! MacSheetController
    let submit = mediaViews(NSButton.self, in: sheet.view).first { $0.title == "Submit choices" }!
    submit.performClick(nil)
    awaitUI("ordinary list sheet closes after submission") { host.attachedSheet == nil }
    let submitted = log.matching("action").first { $0["action"] as? String == "submit" }?["values"] as? [String: String]
    expect(submitted?["selected"] == #"["a","b"]"#, "ordinary sheet action retains both Go-selected rows")
}
`
