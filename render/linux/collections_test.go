package linux

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestTableSortingDeterminismAndTieBreaks(t *testing.T) {
	columns := []nativeui.TableColumn{
		{ID: "name", Label: "Name", Sort: nativeui.TableSortText},
		{ID: "qty", Label: "Qty", Sort: nativeui.TableSortInteger},
		{ID: "note", Label: "Note"},
	}
	rows := []nativeui.TableRow{
		{ID: "r1", Cells: []string{"boxes", "10", "a"}},
		{ID: "r2", Cells: []string{"box", "-2", "b"}},
		{ID: "r3", Cells: []string{"Box", "2", "c"}},
		{ID: "r4", Cells: []string{"box", "2", "d"}},
		{ID: "r5", Cells: []string{"éclair", "9223372036854775807", "e"}},
		{ID: "r6", Cells: []string{"apple", "-9223372036854775808", "f"}},
	}

	rowIDs := func(in []nativeui.TableRow) []string {
		out := make([]string, len(in))
		for i, r := range in {
			out[i] = r.ID
		}
		return out
	}

	// Zero order preserves source order.
	if got := rowIDs(sortTableRows(columns, rows, nativeui.TableOrder{})); !slices.Equal(got, []string{"r1", "r2", "r3", "r4", "r5", "r6"}) {
		t.Fatalf("zero order = %v", got)
	}

	// UTF-8 lexicographic text ascending: uppercase before lowercase, prefix "box" before "boxes",
	// ties ("box": r2 before r4) retain source order.
	ascText := sortTableRows(columns, rows, nativeui.TableOrder{Column: "name"})
	if got := rowIDs(ascText); !slices.Equal(got, []string{"r3", "r6", "r2", "r4", "r1", "r5"}) {
		t.Fatalf("text asc = %v", got)
	}

	// Text descending: "boxes" before "box", and equal "box" rows STILL retain source order (r2 before r4).
	descText := sortTableRows(columns, rows, nativeui.TableOrder{Column: "name", Descending: true})
	if got := rowIDs(descText); !slices.Equal(got, []string{"r5", "r1", "r2", "r4", "r6", "r3"}) {
		t.Fatalf("text desc = %v", got)
	}

	// Integer ascending: full signed int64 bounds and stable ties (qty=2: r3 before r4).
	ascNum := sortTableRows(columns, rows, nativeui.TableOrder{Column: "qty"})
	if got := rowIDs(ascNum); !slices.Equal(got, []string{"r6", "r2", "r3", "r4", "r1", "r5"}) {
		t.Fatalf("int asc = %v", got)
	}

	// Integer descending: stable ties keep source order (qty=2: r3 before r4).
	descNum := sortTableRows(columns, rows, nativeui.TableOrder{Column: "qty", Descending: true})
	if got := rowIDs(descNum); !slices.Equal(got, []string{"r5", "r1", "r3", "r4", "r2", "r6"}) {
		t.Fatalf("int desc = %v", got)
	}

	// Integer column falls back deterministically to text comparison if a cell is non-numeric.
	fallbackRows := []nativeui.TableRow{
		{ID: "a", Cells: []string{"x", "beta", ""}},
		{ID: "b", Cells: []string{"x", "alpha", ""}},
	}
	if got := rowIDs(sortTableRows(columns, fallbackRows, nativeui.TableOrder{Column: "qty"})); !slices.Equal(got, []string{"b", "a"}) {
		t.Fatalf("numeric fallback asc = %v", got)
	}

	// Non-sortable column leaves rows in source order and refuses cycling.
	if got := rowIDs(sortTableRows(columns, rows, nativeui.TableOrder{Column: "note"})); !slices.Equal(got, []string{"r1", "r2", "r3", "r4", "r5", "r6"}) {
		t.Fatalf("non-sortable column reordered rows: %v", got)
	}
	order, ok := nextTableOrder(columns, nativeui.TableOrder{}, "note")
	if ok || order != (nativeui.TableOrder{}) {
		t.Fatalf("non-sortable column accepted: %+v %v", order, ok)
	}
	if _, ok := nextTableOrder(columns, nativeui.TableOrder{}, "missing"); ok {
		t.Fatal("unknown column accepted")
	}

	// Sortable header cycling: asc -> desc -> asc, switching column starts asc.
	order, ok = nextTableOrder(columns, nativeui.TableOrder{}, "name")
	if !ok || order != (nativeui.TableOrder{Column: "name", Descending: false}) {
		t.Fatalf("first click = %+v %v", order, ok)
	}
	if label, name := tableHeaderState(columns[0], order); label != "↑ Name" || name != "Name, sorted ascending" {
		t.Errorf("asc header = %q / %q", label, name)
	}
	order, ok = nextTableOrder(columns, order, "name")
	if !ok || order != (nativeui.TableOrder{Column: "name", Descending: true}) {
		t.Fatalf("second click = %+v %v", order, ok)
	}
	if label, name := tableHeaderState(columns[0], order); label != "↓ Name" || name != "Name, sorted descending" {
		t.Errorf("desc header = %q / %q", label, name)
	}
	order, ok = nextTableOrder(columns, order, "qty")
	if !ok || order != (nativeui.TableOrder{Column: "qty", Descending: false}) {
		t.Fatalf("switch column = %+v %v", order, ok)
	}
}

func TestTableGuardsEmptyAndRouteLifecycle(t *testing.T) {
	tv := mapTable(&nativeframe.TableView{
		Columns: []nativeui.TableColumn{
			{ID: "item", Label: "Item", Sort: nativeui.TableSortText},
			{ID: "unit", Label: "Unit"},
		},
		Rows: []nativeui.TableRow{
			{ID: "ok", Cells: []string{"Boxes", "packs"}, Destination: "/detail"},
			{ID: "plain", Cells: []string{"Labels", "sheets"}},
			{ID: "off", Cells: []string{"Glue", "tubes"}, Destination: "/detail", Disabled: true},
		},
		Selected: 0,
	})
	if tv.Empty != "No rows." || !tv.Rows[0].Selected || !tv.Rows[0].Enabled || tv.Rows[1].Enabled || tv.Rows[2].Selectable || tv.Rows[2].Enabled {
		t.Fatalf("mapped table = %+v", tv)
	}
	if !strings.Contains(tv.Rows[2].Summary, "(unavailable)") {
		t.Errorf("disabled row summary = %q", tv.Rows[2].Summary)
	}
	// Disabled row and busy/modal gating.
	if _, ok := tableSelectRow(tv, "off", false, false); ok {
		t.Error("selected disabled row")
	}
	if _, ok := tableSelectRow(tv, "ok", true, false); ok {
		t.Error("selected row while busy")
	}
	if _, ok := tableSelectRow(tv, "ok", false, true); ok {
		t.Error("selected row behind modal")
	}
	if got, ok := tableSelectRow(tv, "plain", false, false); !ok || got != "plain" {
		t.Errorf("select enabled row = %q, %v", got, ok)
	}
	if got, ok := tableSelectRow(tv, "", false, false); !ok || got != "" {
		t.Errorf("clear selection = %q, %v", got, ok)
	}
	if tableCanActivateRow(tv, "off", false, false) || tableCanActivateRow(tv, "plain", false, false) ||
		tableCanActivateRow(tv, "ok", true, false) || tableCanActivateRow(tv, "ok", false, true) ||
		!tableCanActivateRow(tv, "ok", false, false) {
		t.Error("unexpected activation guard result")
	}

	// Verify full route lifecycle via nativeframe.Controller:
	// sort/selection preserved on same-route refresh & Back, reset on route change,
	// single-row selection submitted under Selection.Key, custom empty message shown.
	var submitted string
	emptyMode := false
	var onRefresh func()
	ui, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			rows := []nativeui.TableRow{
				{ID: "boxes", Cells: []string{"Boxes", "10"}, Destination: "/detail"},
				{ID: "tape", Cells: []string{"Tape", "2"}, Destination: "/detail"},
				{ID: "glue", Cells: []string{"Glue", "5"}, Destination: "/detail", Disabled: true},
			}
			if emptyMode {
				rows = nil
			}
			return nativeui.Screen{
				Title: "Stock",
				Tabs: []nativeui.Tab{
					{ID: "stock", Label: "Stock", Route: "/"},
					{ID: "other", Label: "Other", Route: "/other"},
				},
				ActiveTab: "stock",
				Actions:   []nativeui.Action{{ID: "refresh", Label: "Refresh"}},
				Table: &nativeui.Table{
					Columns: []nativeui.TableColumn{
						{ID: "item", Label: "Item", Sort: nativeui.TableSortText},
						{ID: "count", Label: "Count", Sort: nativeui.TableSortInteger},
					},
					Rows:      rows,
					Empty:     "No stock entries.",
					Selection: &nativeui.Selection{Key: "picked"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"refresh": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				submitted = req.Values["picked"]
				if onRefresh != nil {
					onRefresh()
					onRefresh = nil
				}
				return nativeui.Result{}, nil
			},
		},
	}, nativeui.Route{
		Path: "/detail",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "Item details"}, nil
		},
	}, nativeui.Route{
		Path: "/other",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Other",
				Tabs: []nativeui.Tab{
					{ID: "stock", Label: "Stock", Route: "/"},
					{ID: "other", Label: "Other", Route: "/other"},
				},
				ActiveTab: "other",
				Text:      "Other tab",
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	app := nativeframe.App{
		Name: "Stock", ID: "dev.gofastr.stock",
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root:    func() string { return "/" },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) },
	}
	c := nativeframe.NewController(renderer, app, &surface{}, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	before := mapFrame(c.Frame(false)).Content
	if before.Table == nil || len(before.Table.Rows) != 3 || before.Table.Empty != "No stock entries." {
		t.Fatalf("initial table = %+v", before.Table)
	}

	// Sort by count asc -> tape (2), glue (5), boxes (10); select tape; refuse disabled glue.
	c.SortTable(before.Level, before.Key, "count")
	if c.SelectTableRow(before.Level, before.Key, "glue") {
		t.Fatal("controller selected disabled row")
	}
	if !c.SelectTableRow(before.Level, before.Key, "tape") {
		t.Fatal("controller refused enabled row")
	}
	sorted := mapFrame(c.Frame(false)).Content
	if !sameShape(before, sorted) {
		t.Error("sorting/selecting changed table shape")
	}
	if sorted.Table.Rows[0].ID != "tape" || !sorted.Table.Rows[0].Selected {
		t.Fatalf("sorted table = %+v", sorted.Table)
	}

	// Same-route refresh submits Selection.Key and keeps sort order & selection.
	c.Action(sorted.Level, "refresh")
	if submitted != `["tape"]` {
		t.Fatalf("submitted Selection.Key = %q, want [\"tape\"]", submitted)
	}
	refreshed := mapFrame(c.Frame(false)).Content
	if refreshed.Key != sorted.Key || refreshed.Table.Order != (nativeui.TableOrder{Column: "count"}) || !refreshed.Table.Rows[0].Selected {
		t.Fatalf("after refresh = %+v", refreshed.Table)
	}

	// Open detail and return Back: sort order & selection stay intact.
	c.OpenTableRow(refreshed.Level, refreshed.Key, "tape")
	if detail := mapFrame(c.Frame(false)).Content; detail.Route != "/detail" {
		t.Fatalf("detail = %+v", detail)
	}
	c.Back()
	back := mapFrame(c.Frame(false)).Content
	if back.Table == nil || back.Table.Order != (nativeui.TableOrder{Column: "count"}) || back.Table.Selected != 0 || back.Table.Rows[0].ID != "tape" {
		t.Fatalf("after Back = %+v", back.Table)
	}

	// Empty state after refresh preserves custom empty message.
	onRefresh = func() { emptyMode = true }
	c.Action(back.Level, "refresh")
	if empty := mapFrame(c.Frame(false)).Content.Table; empty == nil || len(empty.Rows) != 0 || empty.Empty != "No stock entries." {
		t.Fatalf("empty table = %+v", empty)
	}
	emptyMode = false

	// Route change (switch tab away and back) resets sort order and selection.
	c.OpenTab(1)
	if other := mapFrame(c.Frame(false)).Content; other.Route != "/other" || other.Table != nil {
		t.Fatalf("other tab = %+v", other)
	}
	c.OpenTab(0)
	reset := mapFrame(c.Frame(false)).Content
	if reset.Table == nil || reset.Table.Order != (nativeui.TableOrder{}) || reset.Table.Selected != -1 || reset.Table.Rows[0].ID != "boxes" {
		t.Fatalf("after route change reset = %+v", reset.Table)
	}
}

func TestGridColumnsSelectionGuardsAndStaleIndexSafety(t *testing.T) {
	// Responsive column calculation clamped to [minCols, maxCols].
	for _, tc := range []struct{ width, minCols, maxCols, want int }{
		{1000, 1, 4, 4},
		{448, 1, 6, 3},
		{447, 1, 6, 2},
		{100, 1, 4, 1},
		{100, 2, 4, 2},
		{0, 1, 4, 1},
		{-20, 2, 4, 2},
		{900, 0, 0, 1},
		{900, 3, 2, 3},
	} {
		if got := gridColumns(tc.width, tc.minCols, tc.maxCols); got != tc.want {
			t.Errorf("gridColumns(%d, %d, %d) = %d, want %d", tc.width, tc.minCols, tc.maxCols, got, tc.want)
		}
	}

	lv := &nativeframe.ListView{
		Grid:     &nativeframe.GridView{Columns: 4, Key: 7, Focused: "c"},
		Multiple: true,
		Maximum:  2,
		Chosen:   []int{0},
		Selected: -1,
		Rows: []nativeframe.RowView{
			{ID: "a", Title: "Alpha", Subtitle: "First", Metadata: "New", Detail: "First · New", Enabled: true, Selectable: true},
			{ID: "b", Title: "Beta", Subtitle: "Locked", Detail: "Locked", Enabled: false, Selectable: false},
			{ID: "c", Title: "Gamma", Subtitle: "Third", Detail: "Third", Enabled: true, Selectable: true},
			{ID: "d", Title: "Delta", Subtitle: "Pick only", Detail: "Pick only", Enabled: false, Selectable: true},
		},
	}
	gv := mapGrid(lv)
	if gv == nil || gv.MaxColumns != 4 || len(gv.Tiles) != 4 {
		t.Fatalf("mapped grid = %+v", gv)
	}
	if gv.Tiles[0].Badge != "New" || !gv.Tiles[0].Chosen || !gv.Tiles[1].Disabled || !strings.Contains(gv.Tiles[1].Name, "(unavailable)") {
		t.Fatalf("tiles = %+v", gv.Tiles)
	}
	if got := gridFocusIndex(gv); got != 2 {
		t.Errorf("focus index = %d, want 2", got)
	}

	// Stale index safety.
	if _, ok := gridTileAt(gv.Tiles, -1); ok {
		t.Error("accepted negative index")
	}
	if _, ok := gridTileAt(gv.Tiles, 99); ok {
		t.Error("accepted out-of-range index")
	}
	if _, ok := gridCanActivateTile(gv, 99, false, false); ok {
		t.Error("activated stale index")
	}
	if _, ok := gridToggleTile(gv, -1, false, false); ok {
		t.Error("toggled stale index")
	}

	// Disabled and non-navigable tile refusal, plus busy/modal gating.
	if _, ok := gridCanActivateTile(gv, 1, false, false); ok {
		t.Error("activated disabled tile")
	}
	if _, ok := gridCanActivateTile(gv, 3, false, false); ok {
		t.Error("activated non-navigable tile")
	}
	if _, ok := gridCanActivateTile(gv, 0, true, false); ok {
		t.Error("activated tile while busy")
	}
	if _, ok := gridCanActivateTile(gv, 0, false, true); ok {
		t.Error("activated tile behind modal")
	}
	if tile, ok := gridCanActivateTile(gv, 2, false, false); !ok || tile.ID != "c" {
		t.Fatalf("activate enabled tile = %+v, %v", tile, ok)
	}

	// Multi-select respects SelectionMax and refuses disabled tiles and busy/modal states.
	if _, ok := gridToggleTile(gv, 1, false, false); ok {
		t.Error("toggled disabled tile")
	}
	if _, ok := gridToggleTile(gv, 2, true, false); ok {
		t.Error("toggled tile while busy")
	}
	if _, ok := gridToggleTile(gv, 2, false, true); ok {
		t.Error("toggled tile behind modal")
	}
	next, ok := gridToggleTile(gv, 2, false, false)
	if !ok || !slices.Equal(next, []int{0, 2}) {
		t.Fatalf("add second tile = %v, %v", next, ok)
	}
	gv.Chosen = next
	if _, ok := gridToggleTile(gv, 3, false, false); ok {
		t.Error("exceeded SelectionMax")
	}
	// Deselecting an already-chosen tile still succeeds at SelectionMax.
	next, ok = gridToggleTile(gv, 0, false, false)
	if !ok || !slices.Equal(next, []int{2}) {
		t.Fatalf("remove chosen tile = %v, %v", next, ok)
	}
}

func TestRichTextPangoEscapingAndClearing(t *testing.T) {
	// Raw HTML/Pango markup and entities must render literally and NEVER inject tags.
	if got := escapePangoMarkup(`<script>alert("x")</script> & <b>'y'</b>`); got != `&lt;script&gt;alert(&quot;x&quot;)&lt;/script&gt; &amp; &lt;b&gt;&apos;y&apos;&lt;/b&gt;` {
		t.Fatalf("escaped = %q", got)
	}

	rich := nativeui.RichText{
		{Text: "Alert <script> & 'now'", Bold: true},
		{Text: "\nVisit https://example.com/?a=1&b=2 and keep <b>literal</b> \"tags\"."},
	}
	rv := mapRichText(rich)
	if rv == nil {
		t.Fatal("mapRichText returned nil")
	}
	wantMarkup := `<b>Alert &lt;script&gt; &amp; &apos;now&apos;</b>` + "\n" + `Visit https://example.com/?a=1&amp;b=2 and keep &lt;b&gt;literal&lt;/b&gt; &quot;tags&quot;.`
	if rv.Markup != wantMarkup {
		t.Fatalf("markup:\n got %q\nwant %q", rv.Markup, wantMarkup)
	}
	// No auto-linking (<a href=...) is ever inserted.
	if strings.Contains(rv.Markup, "<a ") || strings.Contains(rv.Markup, "<script") {
		t.Errorf("unexpected tag in markup: %q", rv.Markup)
	}
	if rv.PlainText != rich.PlainText() {
		t.Errorf("plain text = %q, want %q", rv.PlainText, rich.PlainText())
	}

	// Absent or empty rich text returns nil so widgets clear cleanly on leave/lock.
	if mapRichText(nil) != nil || mapRichText(nativeui.RichText{}) != nil || formatRichTextMarkup(nil) != "" {
		t.Error("empty rich text was not cleared")
	}

	// Updating rich text keeps shape (in-place update); clearing rich text changes shape.
	a := content{Key: "1", Route: "/r", RichText: rv}
	b := content{Key: "1", Route: "/r", RichText: mapRichText(nativeui.RichText{{Text: "Updated"}})}
	c := content{Key: "2", Route: "/other"}
	if !sameShape(a, b) {
		t.Error("in-place rich text update changed shape")
	}
	if sameShape(a, c) {
		t.Error("leaving rich text screen kept shape")
	}
}

func TestGalleryTableGridAndRichTextThroughController(t *testing.T) {
	runGallery := func(t *testing.T, root string) *nativeframe.Controller {
		t.Helper()
		s := &surface{}
		app := nativeframe.App{
			Name:    "Gallery",
			ID:      "dev.gofastr.gallery",
			Start:   gallerynative.Start,
			Stop:    gallerynative.Stop,
			Root:    func() string { return root },
			Command: gallerynative.Command,
		}
		c := nativeframe.NewController(renderer, app, s, func(work func() func()) { work()() })
		t.Cleanup(func() { _ = c.Shutdown() })
		c.Start(t.TempDir())
		if !c.Started() || len(s.alerts) != 0 {
			t.Fatalf("start %s failed: alerts=%v", root, s.alerts)
		}
		return c
	}

	t.Run("table", func(t *testing.T) {
		c := runGallery(t, "/gallery/table")
		v := mapFrame(c.Frame(false))
		tv := v.Content.Table
		if tv == nil || len(tv.Columns) != 3 || len(tv.Rows) != 3 {
			t.Fatalf("gallery table = %+v", tv)
		}
		// Sort by numeric count ascending: Labels (2), Tape (4+), Boxes (10).
		c.SortTable(v.Content.Level, v.Content.Key, "count")
		v = mapFrame(c.Frame(false))
		if v.Content.Table.Rows[0].ID != "labels" || v.Content.Table.Columns[1].Label != "↑ Count" {
			t.Fatalf("after count asc sort = %+v", v.Content.Table)
		}
		// Unsortable unit column is refused.
		c.SortTable(v.Content.Level, v.Content.Key, "unit")
		if got := mapFrame(c.Frame(false)).Content.Table.Order; got != (nativeui.TableOrder{Column: "count"}) {
			t.Fatalf("unsortable column changed order: %+v", got)
		}
		// Select tape, refresh, open detail, and return Back.
		if !c.SelectTableRow(v.Content.Level, v.Content.Key, "tape") {
			t.Fatal("failed to select tape")
		}
		c.Action(v.Content.Level, "refresh")
		refreshed := mapFrame(c.Frame(false))
		if refreshed.Content.Table.Order != (nativeui.TableOrder{Column: "count"}) ||
			refreshed.Content.Table.Selected < 0 || refreshed.Content.Table.Rows[refreshed.Content.Table.Selected].ID != "tape" {
			t.Fatalf("refresh lost order or selection: %+v", refreshed.Content.Table)
		}
		c.OpenTableRow(refreshed.Content.Level, refreshed.Content.Key, "tape")
		if detail := mapFrame(c.Frame(false)); detail.Content.Route != "/gallery/table/tape" || detail.Content.Form == nil {
			t.Fatalf("table detail = %+v", detail.Content)
		}
		c.Back()
		back := mapFrame(c.Frame(false))
		if back.Content.Table == nil || back.Content.Table.Order != (nativeui.TableOrder{Column: "count"}) ||
			back.Content.Table.Rows[back.Content.Table.Selected].ID != "tape" {
			t.Fatalf("after Back = %+v", back.Content.Table)
		}
	})

	t.Run("grid", func(t *testing.T) {
		c := runGallery(t, "/lists/grid")
		v := mapFrame(c.Frame(false))
		gv := v.Content.Grid
		if gv == nil || v.Title != "Fruit grid" || gv.MaxColumns != 4 || !gv.Multiple || gv.Maximum != 3 || len(gv.Tiles) != 6 {
			t.Fatalf("gallery grid = title=%q grid=%+v", v.Title, gv)
		}
		// Plums is disabled and refused; up to 3 enabled items can be selected.
		if c.ToggleGridItem(v.Content.Level, gv.Key, "plums") {
			t.Fatal("disabled grid tile was selected")
		}
		for _, id := range []string{"pears", "apples", "figs"} {
			if !c.ToggleGridItem(v.Content.Level, gv.Key, id) {
				t.Fatalf("failed to select %q", id)
			}
		}
		if c.ToggleGridItem(v.Content.Level, gv.Key, "lemons") {
			t.Fatal("4th tile exceeded SelectionMax=3")
		}
		// Reversing order keeps selection by stable ID and keeps shape.
		before := mapFrame(c.Frame(false)).Content
		c.Action(before.Level, "reverse")
		after := mapFrame(c.Frame(false)).Content
		if !sameShape(before, after) || after.Grid.Tiles[0].ID != "lemons" {
			t.Fatalf("after reverse = %+v", after.Grid)
		}
		var chosenIDs []string
		for _, idx := range after.Grid.Chosen {
			chosenIDs = append(chosenIDs, after.Grid.Tiles[idx].ID)
		}
		slices.Sort(chosenIDs)
		if !slices.Equal(chosenIDs, []string{"apples", "figs", "pears"}) {
			t.Fatalf("chosen IDs after reverse = %v", chosenIDs)
		}
		// Open navigable tile and return Back.
		c.OpenGridItem(after.Level, after.Grid.Key, "pears")
		if detail := mapFrame(c.Frame(false)); !detail.Back || detail.Content.Route != "/lists/rows/1" {
			t.Fatalf("grid detail = %+v", detail)
		}
		c.Back()
		if back := mapFrame(c.Frame(false)); back.Content.Grid == nil || back.Content.Route != "/lists/grid" {
			t.Fatalf("after grid Back = %+v", back.Content)
		}
	})

	t.Run("rich-text", func(t *testing.T) {
		c := runGallery(t, "/gallery/rich-text")
		before := mapFrame(c.Frame(false)).Content
		if before.RichText == nil || !strings.HasPrefix(before.RichText.Markup, "<b>Saturday</b>\n10 a.m. to 4 p.m.") {
			t.Fatalf("initial rich text = %+v", before.RichText)
		}
		c.Action(before.Level, "update")
		after := mapFrame(c.Frame(false)).Content
		if after.Key != before.Key || !sameShape(before, after) || after.RichText == nil ||
			!strings.HasPrefix(after.RichText.Markup, "<b>Saturday</b>\nNoon to 6 p.m.") {
			t.Fatalf("updated rich text = %+v", after.RichText)
		}
	})
}

func TestLegacyHelloDowngradeForLinuxRenderer(t *testing.T) {
	ui, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Legacy Home", Text: "Ready"}, nil
		},
	}, nativeui.Route{
		Path: "/table",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Table",
				Table: &nativeui.Table{
					Columns: []nativeui.TableColumn{{ID: "a", Label: "A"}},
					Rows:    []nativeui.TableRow{{ID: "r1", Cells: []string{"1"}}},
				},
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(ui, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	rejected := map[nativeui.Capability]bool{
		nativeui.CapabilityTable:    true,
		nativeui.CapabilityGrid:     true,
		nativeui.CapabilityRichText: true,
	}
	var attempts []map[nativeui.Capability]nativeui.Support
	command := func(payload string) (string, error) {
		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" && cmd.Hello != nil {
			attempts = append(attempts, maps.Clone(cmd.Hello.Capabilities))
			for _, cap := range []nativeui.Capability{nativeui.CapabilityTable, nativeui.CapabilityGrid, nativeui.CapabilityRichText} {
				if rejected[cap] {
					if _, present := cmd.Hello.Capabilities[cap]; present {
						reply := nativeui.Reply{
							Version: nativeui.ProtocolVersion,
							Error:   &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", cap)},
						}
						raw, _ := json.Marshal(reply)
						return string(raw), nil
					}
				}
			}
		}
		return rt.CommandJSON(t.Context(), payload)
	}

	origCaps := maps.Clone(renderer.Capabilities)
	s := &surface{}
	app := nativeframe.App{
		Name: "Legacy", ID: "dev.gofastr.legacy",
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Root: func() string { return "/" }, Command: command,
	}
	c := nativeframe.NewController(renderer, app, s, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	if !c.Started() || len(s.alerts) != 0 {
		t.Fatalf("legacy downgrade failed: started=%v alerts=%v", c.Started(), s.alerts)
	}
	if len(attempts) != 4 {
		t.Fatalf("expected 4 hello attempts (3 downgrades + 1 success), got %d", len(attempts))
	}
	final := attempts[len(attempts)-1]
	for cap := range rejected {
		if _, present := final[cap]; present {
			t.Errorf("final hello still advertised rejected capability %s", cap)
		}
	}
	if final[nativeui.CapabilityNavigation] != nativeui.SupportAvailable || final[nativeui.CapabilityEditor] != nativeui.SupportAvailable {
		t.Errorf("core capabilities lost during downgrade: %+v", final)
	}
	// Package-level renderer capabilities must remain unmutated.
	if !maps.Equal(renderer.Capabilities, origCaps) {
		t.Errorf("renderer.Capabilities was mutated: %+v", renderer.Capabilities)
	}
	if v := mapFrame(c.Frame(false)); v.Title != "Legacy Home" || v.Content.Text != "Ready" {
		t.Fatalf("frame after downgrade = %+v", v)
	}
}
