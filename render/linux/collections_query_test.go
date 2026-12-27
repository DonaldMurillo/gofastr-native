package linux

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestTableSortingDeterminismAndTieBreaks(t *testing.T) {
	columns := []nativeui.TableColumn{
		{ID: "name", Label: "Name", Sort: nativeui.TableSortText},
		{ID: "qty", Label: "Qty", Sort: nativeui.TableSortInteger},
		{ID: "note", Label: "Note"},
	}
	rows := []nativeui.TableRow{
		{ID: "r1", Cells: []string{"boxes", "10", "a"}}, {ID: "r2", Cells: []string{"box", "-2", "b"}},
		{ID: "r3", Cells: []string{"Box", "2", "c"}}, {ID: "r4", Cells: []string{"box", "2", "d"}},
		{ID: "r5", Cells: []string{"éclair", "9223372036854775807", "e"}}, {ID: "r6", Cells: []string{"apple", "-9223372036854775808", "f"}},
	}
	rowIDs := func(in []nativeui.TableRow) []string {
		out := make([]string, len(in))
		for i, r := range in {
			out[i] = r.ID
		}
		return out
	}
	for _, tc := range []struct {
		name  string
		in    []nativeui.TableRow
		order nativeui.TableOrder
		want  []string
	}{
		{"zero", rows, nativeui.TableOrder{}, []string{"r1", "r2", "r3", "r4", "r5", "r6"}},
		{"text asc", rows, nativeui.TableOrder{Column: "name"}, []string{"r3", "r6", "r2", "r4", "r1", "r5"}},
		{"text desc", rows, nativeui.TableOrder{Column: "name", Descending: true}, []string{"r5", "r1", "r2", "r4", "r6", "r3"}},
		{"int asc", rows, nativeui.TableOrder{Column: "qty"}, []string{"r6", "r2", "r3", "r4", "r1", "r5"}},
		{"int desc", rows, nativeui.TableOrder{Column: "qty", Descending: true}, []string{"r5", "r1", "r3", "r4", "r2", "r6"}},
		{"fallback", []nativeui.TableRow{{ID: "a", Cells: []string{"x", "beta", ""}}, {ID: "b", Cells: []string{"x", "alpha", ""}}}, nativeui.TableOrder{Column: "qty"}, []string{"b", "a"}},
		{"non-sortable", rows, nativeui.TableOrder{Column: "note"}, []string{"r1", "r2", "r3", "r4", "r5", "r6"}},
	} {
		if got := rowIDs(sortTableRows(columns, tc.in, tc.order)); !slices.Equal(got, tc.want) {
			t.Fatalf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
	if order, ok := nextTableOrder(columns, nativeui.TableOrder{}, "note"); ok || order != (nativeui.TableOrder{}) {
		t.Fatalf("non-sortable column accepted: %+v %v", order, ok)
	}
	if _, ok := nextTableOrder(columns, nativeui.TableOrder{}, "missing"); ok {
		t.Fatal("unknown column accepted")
	}
	order, ok := nextTableOrder(columns, nativeui.TableOrder{}, "name")
	mustErrIf(t, !ok || order != (nativeui.TableOrder{Column: "name"}), "first click = %+v %v", order, ok)
	if label, name := tableHeaderState(columns[0], order); label != "↑ Name" || name != "Name, sorted ascending" {
		t.Errorf("asc header = %q / %q", label, name)
	}
	order, ok = nextTableOrder(columns, order, "name")
	mustErrIf(t, !ok || order != (nativeui.TableOrder{Column: "name", Descending: true}), "second click = %+v %v", order, ok)
	if label, name := tableHeaderState(columns[0], order); label != "↓ Name" || name != "Name, sorted descending" {
		t.Errorf("desc header = %q / %q", label, name)
	}
	if order, ok = nextTableOrder(columns, order, "qty"); !ok || order != (nativeui.TableOrder{Column: "qty"}) {
		t.Fatalf("switch column = %+v %v", order, ok)
	}
}

func TestTableGuardsEmptyAndRouteLifecycle(t *testing.T) {
	tv := mapTable(&nativeframe.TableView{
		Columns:  []nativeui.TableColumn{{ID: "item", Label: "Item", Sort: nativeui.TableSortText}, {ID: "unit", Label: "Unit"}},
		Rows:     []nativeui.TableRow{{ID: "ok", Cells: []string{"Boxes", "packs"}, Destination: "/detail"}, {ID: "plain", Cells: []string{"Labels", "sheets"}}, {ID: "off", Cells: []string{"Glue", "tubes"}, Destination: "/detail", Disabled: true}},
		Selected: 0,
	})
	mustErrIf(t, tv.Empty != "No rows." || !tv.Rows[0].Selected || !tv.Rows[0].Enabled || tv.Rows[1].Enabled || tv.Rows[2].Selectable || tv.Rows[2].Enabled || !strings.Contains(tv.Rows[2].Summary, "(unavailable)"),
		"mapped table = %+v", tv)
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
	mustErrLogIf(t, tableCanActivateRow(tv, "off", false, false) || tableCanActivateRow(tv, "plain", false, false) ||
		tableCanActivateRow(tv, "ok", true, false) || tableCanActivateRow(tv, "ok", false, true) || !tableCanActivateRow(tv, "ok", false, false),
		"unexpected activation guard result")
	var submitted string
	emptyMode := false
	var onRefresh func()
	tabs := []nativeui.Tab{{ID: "stock", Label: "Stock", Route: "/"}, {ID: "other", Label: "Other", Route: "/other"}}
	_, _, app := makeBoundApp(t, "Stock", "dev.gofastr.stock",
		nativeui.Route{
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
					Title: "Stock", Tabs: tabs, ActiveTab: "stock", Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}},
					Table: &nativeui.Table{
						Columns: []nativeui.TableColumn{{ID: "item", Label: "Item", Sort: nativeui.TableSortText}, {ID: "count", Label: "Count", Sort: nativeui.TableSortInteger}},
						Rows:    rows, Empty: "No stock entries.", Selection: &nativeui.Selection{Key: "picked"},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{"refresh": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				submitted = req.Values["picked"]
				if onRefresh != nil {
					onRefresh()
					onRefresh = nil
				}
				return nativeui.Result{}, nil
			}},
		},
		nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "Item details"}, nil
		}},
		nativeui.Route{Path: "/other", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Other", Tabs: tabs, ActiveTab: "other", Text: "Other tab"}, nil
		}},
	)
	c := nativeframe.NewController(renderer, app, &surface{}, inlineRun)
	c.Start(t.TempDir())
	before := mapFrame(c.Frame(false)).Content
	mustErrIf(t, before.Table == nil || len(before.Table.Rows) != 3 || before.Table.Empty != "No stock entries.", "initial table = %+v", before.Table)
	c.SortTable(before.Level, before.Key, "count")
	mustErrIf(t, c.SelectTableRow(before.Level, before.Key, "glue") || !c.SelectTableRow(before.Level, before.Key, "tape"), "unexpected table row selection guard")
	sorted := mapFrame(c.Frame(false)).Content
	if !sameShape(before, sorted) || sorted.Table.Rows[0].ID != "tape" || !sorted.Table.Rows[0].Selected {
		t.Fatalf("sorted table = %+v", sorted.Table)
	}
	c.Action(sorted.Level, "refresh")
	mustErrIf(t, submitted != `["tape"]`, "submitted Selection.Key = %q", submitted)
	refreshed := mapFrame(c.Frame(false)).Content
	mustErrIf(t, refreshed.Key != sorted.Key || refreshed.Table.Order != (nativeui.TableOrder{Column: "count"}) || !refreshed.Table.Rows[0].Selected,
		"after refresh = %+v", refreshed.Table)
	c.OpenTableRow(refreshed.Level, refreshed.Key, "tape")
	if detail := mapFrame(c.Frame(false)).Content; detail.Route != "/detail" {
		t.Fatalf("detail = %+v", detail)
	}
	c.Back()
	back := mapFrame(c.Frame(false)).Content
	mustErrIf(t, back.Table == nil || back.Table.Order != (nativeui.TableOrder{Column: "count"}) || back.Table.Selected != 0 || back.Table.Rows[0].ID != "tape",
		"after Back = %+v", back.Table)
	onRefresh = func() { emptyMode = true }
	c.Action(back.Level, "refresh")
	if empty := mapFrame(c.Frame(false)).Content.Table; empty == nil || len(empty.Rows) != 0 || empty.Empty != "No stock entries." {
		t.Fatalf("empty table = %+v", empty)
	}
	emptyMode = false
	c.OpenTab(1)
	if other := mapFrame(c.Frame(false)).Content; other.Route != "/other" || other.Table != nil {
		t.Fatalf("other tab = %+v", other)
	}
	c.OpenTab(0)
	if reset := mapFrame(c.Frame(false)).Content.Table; reset == nil || reset.Order != (nativeui.TableOrder{}) || reset.Selected != -1 || reset.Rows[0].ID != "boxes" {
		t.Fatalf("after route change reset = %+v", reset)
	}
}

func TestGridColumnsSelectionGuardsAndStaleIndexSafety(t *testing.T) {
	for _, tc := range []struct{ w, min, max, want int }{
		{1000, 1, 4, 4}, {448, 1, 6, 3}, {447, 1, 6, 2}, {100, 1, 4, 1}, {100, 2, 4, 2},
		{0, 1, 4, 1}, {-20, 2, 4, 2}, {900, 0, 0, 1}, {900, 3, 2, 3},
	} {
		if got := gridColumns(tc.w, tc.min, tc.max); got != tc.want {
			t.Errorf("gridColumns(%d,%d,%d) = %d, want %d", tc.w, tc.min, tc.max, got, tc.want)
		}
	}
	gv := mapGrid(&nativeframe.ListView{
		Grid: &nativeframe.GridView{Columns: 4, Key: 7, Focused: "c"}, Multiple: true, Maximum: 2, Chosen: []int{0}, Selected: -1,
		Rows: []nativeframe.RowView{
			{ID: "a", Title: "Alpha", Subtitle: "First", Metadata: "New", Detail: "First · New", Enabled: true, Selectable: true},
			{ID: "b", Title: "Beta", Subtitle: "Locked", Detail: "Locked"},
			{ID: "c", Title: "Gamma", Subtitle: "Third", Detail: "Third", Enabled: true, Selectable: true},
			{ID: "d", Title: "Delta", Subtitle: "Pick only", Detail: "Pick only", Selectable: true},
		},
	})
	mustErrIf(t, gv == nil || gv.MaxColumns != 4 || len(gv.Tiles) != 4 || gv.Tiles[0].Badge != "New" || !gv.Tiles[0].Chosen || !gv.Tiles[1].Disabled || !strings.Contains(gv.Tiles[1].Name, "(unavailable)") || gridFocusIndex(gv) != 2,
		"mapped grid = %+v", gv)
	if _, ok := gridTileAt(gv.Tiles, -1); ok {
		t.Error("accepted negative index")
	}
	if _, ok := gridTileAt(gv.Tiles, 99); ok {
		t.Error("accepted out-of-range index")
	}
	for _, bad := range []struct {
		idx         int
		busy, modal bool
	}{{99, false, false}, {1, false, false}, {3, false, false}, {0, true, false}, {0, false, true}} {
		if _, ok := gridCanActivateTile(gv, bad.idx, bad.busy, bad.modal); ok {
			t.Errorf("unexpected activate %+v", bad)
		}
	}
	if tile, ok := gridCanActivateTile(gv, 2, false, false); !ok || tile.ID != "c" {
		t.Fatalf("activate enabled tile = %+v, %v", tile, ok)
	}
	for _, bad := range []struct {
		idx         int
		busy, modal bool
	}{{-1, false, false}, {1, false, false}, {2, true, false}, {2, false, true}} {
		if _, ok := gridToggleTile(gv, bad.idx, bad.busy, bad.modal); ok {
			t.Errorf("unexpected toggle %+v", bad)
		}
	}
	next, ok := gridToggleTile(gv, 2, false, false)
	mustErrIf(t, !ok || !slices.Equal(next, []int{0, 2}), "add second tile = %v, %v", next, ok)
	gv.Chosen = next
	if _, ok := gridToggleTile(gv, 3, false, false); ok {
		t.Error("exceeded SelectionMax")
	}
	if next, ok = gridToggleTile(gv, 0, false, false); !ok || !slices.Equal(next, []int{2}) {
		t.Fatalf("remove chosen tile = %v, %v", next, ok)
	}
}

func TestRichTextPangoEscapingAndClearing(t *testing.T) {
	if got := escapePangoMarkup(`<script>alert("x")</script> & <b>'y'</b>`); got != `&lt;script&gt;alert(&quot;x&quot;)&lt;/script&gt; &amp; &lt;b&gt;&apos;y&apos;&lt;/b&gt;` {
		t.Fatalf("escaped = %q", got)
	}
	rich := nativeui.RichText{{Text: "Alert <script> & 'now'", Bold: true}, {Text: "\nVisit https://example.com/?a=1&b=2 and keep <b>literal</b> \"tags\"."}}
	rv := mapRichText(rich)
	wantMarkup := `<b>Alert &lt;script&gt; &amp; &apos;now&apos;</b>` + "\n" + `Visit https://example.com/?a=1&amp;b=2 and keep &lt;b&gt;literal&lt;/b&gt; &quot;tags&quot;.`
	mustErrIf(t, rv == nil || rv.Markup != wantMarkup || strings.Contains(rv.Markup, "<a ") || strings.Contains(rv.Markup, "<script") || rv.PlainText != rich.PlainText(),
		"rich text = %+v", rv)
	mustErrLogIf(t, mapRichText(nil) != nil || mapRichText(nativeui.RichText{}) != nil || formatRichTextMarkup(nil) != "",
		"empty rich text was not cleared")

	a := content{Key: "1", Route: "/r", RichText: rv}
	mustErrLogIf(t, !sameShape(a, content{Key: "1", Route: "/r", RichText: mapRichText(nativeui.RichText{{Text: "Updated"}})}) || sameShape(a, content{Key: "2", Route: "/other"}),
		"rich text shape check failed")

}

func TestGalleryTableGridAndRichTextThroughController(t *testing.T) {
	runGallery := func(t *testing.T, root string) *nativeframe.Controller {
		t.Helper()
		s := &surface{}
		app := nativeframe.App{Name: "Gallery", ID: "dev.gofastr.gallery", Start: gallerynative.Start, Stop: gallerynative.Stop, Root: func() string { return root }, Command: gallerynative.Command}
		c := nativeframe.NewController(renderer, app, s, inlineRun)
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
		if v.Content.Table == nil || len(v.Content.Table.Columns) != 3 || len(v.Content.Table.Rows) != 3 {
			t.Fatalf("gallery table = %+v", v.Content.Table)
		}
		c.SortTable(v.Content.Level, v.Content.Key, "count")
		v = mapFrame(c.Frame(false))
		if v.Content.Table.Rows[0].ID != "labels" || v.Content.Table.Columns[1].Label != "↑ Count" {
			t.Fatalf("after count asc sort = %+v", v.Content.Table)
		}
		c.SortTable(v.Content.Level, v.Content.Key, "unit")
		if got := mapFrame(c.Frame(false)).Content.Table.Order; got != (nativeui.TableOrder{Column: "count"}) {
			t.Fatalf("unsortable column changed order: %+v", got)
		}
		mustErrIf(t, !c.SelectTableRow(v.Content.Level, v.Content.Key, "tape"), "failed to select tape")
		c.Action(v.Content.Level, "refresh")
		refreshed := mapFrame(c.Frame(false))
		if refreshed.Content.Table.Order != (nativeui.TableOrder{Column: "count"}) || refreshed.Content.Table.Selected < 0 || refreshed.Content.Table.Rows[refreshed.Content.Table.Selected].ID != "tape" {
			t.Fatalf("refresh lost order or selection: %+v", refreshed.Content.Table)
		}
		c.OpenTableRow(refreshed.Content.Level, refreshed.Content.Key, "tape")
		if detail := mapFrame(c.Frame(false)); detail.Content.Route != "/gallery/table/tape" || detail.Content.Form == nil {
			t.Fatalf("table detail = %+v", detail.Content)
		}
		c.Back()
		if back := mapFrame(c.Frame(false)).Content.Table; back == nil || back.Order != (nativeui.TableOrder{Column: "count"}) || back.Rows[back.Selected].ID != "tape" {
			t.Fatalf("after Back = %+v", back)
		}
	})
	t.Run("grid", func(t *testing.T) {
		c := runGallery(t, "/lists/grid")
		v := mapFrame(c.Frame(false))
		gv := v.Content.Grid
		if gv == nil || v.Title != "Fruit grid" || gv.MaxColumns != 4 || !gv.Multiple || gv.Maximum != 3 || len(gv.Tiles) != 6 {
			t.Fatalf("gallery grid = title=%q grid=%+v", v.Title, gv)
		}
		mustErrIf(t, c.ToggleGridItem(v.Content.Level, gv.Key, "plums"), "disabled grid tile was selected")
		for _, id := range []string{"pears", "apples", "figs"} {
			mustErrIf(t, !c.ToggleGridItem(v.Content.Level, gv.Key, id), "failed to select %q", id)
		}
		mustErrIf(t, c.ToggleGridItem(v.Content.Level, gv.Key, "lemons"), "4th tile exceeded SelectionMax=3")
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
		mustErrIf(t, !slices.Equal(chosenIDs, []string{"apples", "figs", "pears"}), "chosen IDs after reverse = %v", chosenIDs)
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
		mustErrIf(t, before.RichText == nil || !strings.HasPrefix(before.RichText.Markup, "<b>Saturday</b>\n10 a.m. to 4 p.m."), "initial rich text = %+v", before.RichText)
		c.Action(before.Level, "update")
		after := mapFrame(c.Frame(false)).Content
		mustErrIf(t, after.Key != before.Key || !sameShape(before, after) || after.RichText == nil || !strings.HasPrefix(after.RichText.Markup, "<b>Saturday</b>\nNoon to 6 p.m."),
			"updated rich text = %+v", after.RichText)
	})
}

func TestLegacyHelloDowngradeForLinuxRenderer(t *testing.T) {
	rejected := []nativeui.Capability{nativeui.CapabilityTable, nativeui.CapabilityGrid, nativeui.CapabilityRichText}
	c, attempts := runLegacyDowngrade(t, rejected,
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Legacy Home", Text: "Ready"}, nil
		}},
		nativeui.Route{Path: "/table", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Table", Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{{ID: "a", Label: "A"}}, Rows: []nativeui.TableRow{{ID: "r1", Cells: []string{"1"}}},
			}}, nil
		}},
	)
	mustErrIf(t, len(attempts) != 4, "expected 4 hello attempts, got %d", len(attempts))
	final := attempts[len(attempts)-1]
	for _, capName := range rejected {
		if _, present := final[capName]; present {
			t.Errorf("final hello still advertised %s", capName)
		}
	}
	mustErrLogIf(t, final[nativeui.CapabilityNavigation] != nativeui.SupportAvailable || final[nativeui.CapabilityEditor] != nativeui.SupportAvailable,
		"core capabilities lost during downgrade: %+v", final)
	if v := mapFrame(c.Frame(false)); v.Title != "Legacy Home" || v.Content.Text != "Ready" {
		t.Fatalf("frame after downgrade = %+v", v)
	}
}

func galleryController(t *testing.T) (*nativeframe.Controller, *recorder, *nativeui.App) {
	t.Helper()
	app, err := gallery.New()
	mustErr(t, err)
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	rec := &recorder{}
	binding := nativeframe.App{
		Name:    "Gallery",
		ID:      "dev.gofastr.gallery",
		Root:    app.Root,
		Start:   func(string) error { return nil },
		Stop:    func() error { return nil },
		Command: func(payload string) (string, error) { return runtime.CommandJSON(t.Context(), payload) },
	}
	c := nativeframe.NewController(renderer, binding, rec, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	if !c.Started() || len(rec.alerts) != 0 {
		t.Fatalf("gallery start: started=%v alerts=%v", c.Started(), rec.alerts)
	}
	return c, rec, app
}

func TestSectionedListGroupingAndFlatFallback(t *testing.T) {
	flat := &nativeframe.ListView{Rows: []nativeframe.RowView{{ID: "a", Title: "Alpha", Enabled: true}, {ID: "b", Title: "Beta", Enabled: false}}}
	sections, items := buildListItems(flat, false)
	mustErrIf(t, len(sections) != 0 || len(items) != 2, "flat list: sections=%+v items=%+v", sections, items)
	mustErrIf(t, items[0].RowIndex != 0 || items[1].RowIndex != 1, "flat items: %+v", items)
	sectioned := &nativeframe.ListView{
		Key:      "1",
		Multiple: true,
		Rows: []nativeframe.RowView{
			{ID: "r0", Title: "First", Enabled: true, Selectable: true},
			{ID: "r1", Title: "Disabled", Enabled: false, Selectable: false},
			{ID: "r2", Title: "Third", Enabled: true, Selectable: true},
		},
		Sections: []nativeframe.SectionView{
			{ID: "empty-leading", Header: "Empty", Start: 0, End: 0},
			{ID: "s1", Header: "Group A", Start: 0, End: 2},
			{ID: "empty-middle", Header: "Skipped", Start: 2, End: 2},
			{ID: "s2", Header: "Group B", Start: 2, End: 3},
			{ID: "oob", Header: "Out of range", Start: 10, End: 12},
		},
		RowActions: map[string][]nativeui.RowAction{"r0": {{ID: "archive", Label: "Archive"}}},
	}
	sections, items = buildListItems(sectioned, false)
	mustErrIf(t, len(sections) != 2 || sections[0].ID != "s1" || sections[1].ID != "s2", "sections = %+v", sections)
	mustErrIf(t, len(items) != 3, "items len = %d, want 3: %+v", len(items), items)
	if items[0].Section != 0 || items[1].Section != 0 || items[0].Header != "Group A" || items[1].Header != "Group A" {
		t.Errorf("group A: %+v", items[:2])
	}
	if items[2].Section != 1 || items[2].Header != "Group B" {
		t.Errorf("group B: %+v", items[2])
	}
	if items[0].RowIndex != 0 || items[1].RowIndex != 1 || items[2].RowIndex != 2 {
		t.Errorf("row index mapping: %d, %d, %d", items[0].RowIndex, items[1].RowIndex, items[2].RowIndex)
	}
	if items[1].interactive() {
		t.Errorf("disabled row should not be interactive: %+v", items[1])
	}
	if !items[0].ActionsOK || len(items[0].Actions) != 1 || items[0].Actions[0].ID != "archive" {
		t.Errorf("row actions on r0: %+v", items[0])
	}
	for _, pos := range []uint32{1, 3, 99, 0xffffffff} {
		if idx, ok := activatableRowAt(items, pos); ok || idx != -1 {
			t.Errorf("activatableRowAt(%d) = (%d, %v), want (-1, false)", pos, idx, ok)
		}
		mustErrLogIf(t, selectableItemPosition(items, pos), "selectableItemPosition(%d) = true, want false", pos)
	}
	for _, pos := range []uint32{0, 2} {
		if idx, ok := activatableRowAt(items, pos); !ok || idx != int(pos) {
			t.Errorf("activatableRowAt(%d) = (%d, %v), want (%d, true)", pos, idx, ok, pos)
		}
		mustErrLogIf(t, !selectableItemPosition(items, pos), "row %d should be selectable", pos)
	}
	gotSelected := selectedRowIndices(items, func(int) bool { return true })
	mustErrLogIf(t, !slices.Equal(gotSelected, []int{0, 2}), "selectedRowIndices = %v, want [0 2]", gotSelected)
	for pos, item := range items {
		want := pos == 0 || pos == 2
		if got := wantItemSelected(item, []int{0, 2}); got != want {
			t.Errorf("wantItemSelected(pos=%d) = %v, want %v", pos, got, want)
		}
	}
	if pos := itemPositionForRow(items, 2); pos != 2 {
		t.Errorf("itemPositionForRow(2) = %d, want 2", pos)
	}
	if pos := itemPositionForRow(items, -1); pos != -1 {
		t.Errorf("itemPositionForRow(-1) = %d, want -1", pos)
	}
	if pos := itemPositionForRowID(items, "r2"); pos != 2 {
		t.Errorf("itemPositionForRowID(r2) = %d, want 2", pos)
	}
	_, busyItems := buildListItems(sectioned, true)
	if busyItems[0].ActionsOK || canRunRowAction(busyItems, "r0", "archive") {
		t.Errorf("busy sectioned list allowed row action: %+v", busyItems[0])
	}
	mustErrLogIf(t, !canRunRowAction(items, "r0", "archive") || canRunRowAction(items, "r0", "unknown") || canRunRowAction(items, "r1", "archive"),
		"canRunRowAction did not match declared actions")
}

func TestGallerySectionedListThroughController(t *testing.T) {
	c, _, _ := galleryController(t)
	c.OpenTab(1)
	lists := mapFrame(c.Frame(false)).Content
	secIdx := slices.IndexFunc(lists.Items, func(item listItem) bool { return item.RowID == "sections" })
	if secIdx < 0 {
		t.Fatalf("Gallery Lists tab missing sections row: %+v", lists.Items)
	}
	rowIdx, ok := activatableRowAt(lists.Items, uint32(secIdx))
	mustErrIf(t, !ok, "sections row not activatable")
	c.OpenRow(lists.Level, rowIdx)
	v := mapFrame(c.Frame(false))
	before := v.Content
	mustErrIf(t, !before.List || !before.Multiple || len(before.Sections) != 2 || len(before.Items) != 3, "Gallery sectioned list: %+v", before)
	if before.Items[0].Header != "To do" || before.Items[0].RowID != "budget" || before.Items[1].Header != "To do" || before.Items[1].RowID != "agenda" ||
		before.Items[2].Header != "Done" || before.Items[2].RowID != "venue" {
		t.Fatalf("unexpected visual items: %+v", before.Items)
	}
	if len(before.Items[0].Actions) != 1 || before.Items[0].Actions[0].ID != "done" || !before.Items[0].ActionsOK {
		t.Fatalf("budget row actions: %+v", before.Items[0])
	}
	if rowActionsLabel(before.Items[0].Title) != "Actions for Review budget" {
		t.Errorf("rowActionsLabel = %q", rowActionsLabel(before.Items[0].Title))
	}
	mustErrIf(t, !c.Select(before.Level, []int{0, 2}), "selecting across sections refused")
	selected := mapFrame(c.Frame(false)).Content
	if !slices.Equal(selected.Chosen, []int{0, 2}) || !sameShape(selected, before) {
		t.Fatalf("after select: chosen=%v sameShape=%v", selected.Chosen, sameShape(selected, before))
	}
	c.Action(before.Level, "reverse")
	reversed := mapFrame(c.Frame(false)).Content
	mustErrIf(t, !sameShape(reversed, before) || !reversed.requeries(before), "reverse changed shape or lost requery identity")
	if reversed.Items[0].Header != "Done" || reversed.Items[0].RowID != "venue" || reversed.Items[1].Header != "To do" || reversed.Items[1].RowID != "budget" {
		t.Fatalf("reversed visual items: %+v", reversed.Items)
	}
	mustErrIf(t, !slices.Equal(reversed.Chosen, []int{0, 1}), "selection after reverse = %v, want [0 1]", reversed.Chosen)
	mustErrIf(t, !wantItemSelected(reversed.Items[0], reversed.Chosen) || !wantItemSelected(reversed.Items[1], reversed.Chosen) ||
		wantItemSelected(reversed.Items[2], reversed.Chosen),
		"selection did not follow the moved rows")
	target := encodeRowActionTarget("budget", "done")
	rowID, actionID, ok := decodeRowActionTarget(target)
	mustErrIf(t, !ok || rowID != "budget" || actionID != "done" || !canRunRowAction(reversed.Items, rowID, actionID), "row action target decode/guard failed: %q", target)
	c.RowAction(reversed.Level, rowID, actionID)
	afterAction := mapFrame(c.Frame(false))
	mustErrIf(t, !sameShape(afterAction.Content, reversed), "row action changed list shape")
	mustErrLogIf(t, !strings.Contains(afterAction.Status, "Review budget moved to Done."), "status = %q, want announcement", afterAction.Status)
	budgetPos := itemPositionForRowID(afterAction.Content.Items, "budget")
	if budgetPos != 1 || len(afterAction.Content.Items[budgetPos].Actions) != 0 {
		t.Fatalf("budget after Mark done: pos=%d item=%+v", budgetPos, afterAction.Content.Items)
	}
}

func TestSectionedListSearchFilterAndLoadMore(t *testing.T) {
	app, err := nativeui.New("/items", nativeui.Route{
		Path: "/items",
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			q := strings.ToLower(req.Values["q"])
			onlyOpen := req.Values["open"] == "true"
			page := req.Values["page"]
			openRows := []nativeui.Row{{ID: "a", Title: "Alpha task", Destination: "/items/a"}, {ID: "b", Title: "Beta task", Destination: "/items/b"}}
			closedRows := []nativeui.Row{{ID: "c", Title: "Closed task", Disabled: true}}
			if page == "2" {
				closedRows = append(closedRows, nativeui.Row{ID: "d", Title: "Delta archived", Destination: "/items/d"})
			}
			filter := func(in []nativeui.Row) []nativeui.Row {
				var out []nativeui.Row
				for _, r := range in {
					if q == "" || strings.Contains(strings.ToLower(r.Title), q) {
						out = append(out, r)
					}
				}
				return out
			}
			sections := []nativeui.ListSection{{ID: "open", Header: "Open", Rows: filter(openRows)}}
			if !onlyOpen {
				sections = append(sections, nativeui.ListSection{ID: "closed", Header: "Closed", Rows: filter(closedRows)})
			}
			var paging *nativeui.Paging
			if page != "2" && q == "" && !onlyOpen {
				paging = &nativeui.Paging{Key: "page", Next: "2", Label: "Load More"}
			}
			return nativeui.Screen{
				Title: "Tasks",
				List: &nativeui.List{
					SearchKey: "q",
					Empty:     "No matching tasks.",
					Filters:   []nativeui.Field{{Key: "open", Label: "Open only", Kind: "toggle", Value: req.Values["open"]}},
					Paging:    paging,
					Sections:  sections,
				},
			}, nil
		},
	}, nativeui.Route{
		Path: "/items/{id}",
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: req.Params["id"], Text: "Detail"}, nil
		},
	})
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	rec := &recorder{}
	c := nativeframe.NewController(renderer, nativeframe.App{
		Name: "Tasks", ID: "dev.gofastr.tasks", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) },
	}, rec, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	initial := mapFrame(c.Frame(false)).Content
	mustErrIf(t, len(initial.Sections) != 2 || len(initial.Rows) != 3 || len(initial.Items) != 3, "initial sectioned list: %+v", initial)
	oldCount := len(initial.Rows)
	c.LoadMore(initial.Level)
	paged := mapFrame(c.Frame(false)).Content
	mustErrIf(t, !sameShape(paged, initial) || !paged.requeries(initial), "Load More changed sectioned list shape")
	if len(paged.Rows) != 4 || itemPositionForRow(paged.Items, oldCount) != 3 || paged.Items[3].Section != 1 {
		t.Fatalf("Load More visual position = %d, items = %+v", itemPositionForRow(paged.Items, oldCount), paged.Items)
	}
	c.Query(paged.Level, "open", "true")
	filtered := mapFrame(c.Frame(false)).Content
	mustErrIf(t, !sameShape(filtered, paged) || len(filtered.Sections) != 1 || filtered.Sections[0].ID != "open" || len(filtered.Items) != 2, "filtered sectioned list: %+v", filtered)
	c.Search(filtered.Level, "zzzz")
	rec.flush()
	empty := mapFrame(c.Frame(false)).Content
	mustErrIf(t, !sameShape(empty, filtered) || len(empty.Sections) != 0 || len(empty.Items) != 0 || empty.Empty != "No matching tasks.", "empty search sectioned list: %+v", empty)
}

func TestGalleryListReorderTargetsDispatchAndGating(t *testing.T) {
	c, _, _ := galleryController(t)
	c.OpenTab(1)
	lists := mapFrame(c.Frame(false)).Content
	idx := slices.IndexFunc(lists.Items, func(item listItem) bool { return item.RowID == "reorder" })
	if idx < 0 {
		t.Fatalf("Gallery Lists tab missing reorder row: %+v", lists.Items)
	}
	rowIdx, ok := activatableRowAt(lists.Items, uint32(idx))
	mustErrIf(t, !ok, "reorder row not activatable")
	c.OpenRow(lists.Level, rowIdx)
	frame := c.Frame(false)
	v := mapFrame(frame)
	before := v.Content
	mustErrIf(t, !before.List || !before.Reorder || len(before.Items) != 4, "Gallery reorder list: %+v", before)
	plan, pack, meet, archived := before.Items[0], before.Items[1], before.Items[2], before.Items[3]
	mustErrIf(t, plan.MoveUp != nil || plan.MoveDown == nil || plan.MoveDown.Key != "moveAfter" || plan.MoveDown.Neighbor != "pack",
		"plan moves: up=%+v down=%+v", plan.MoveUp, plan.MoveDown)
	mustErrIf(t, pack.MoveUp == nil || pack.MoveUp.Key != "moveBefore" || pack.MoveUp.Neighbor != "plan" ||
		pack.MoveDown == nil || pack.MoveDown.Key != "moveAfter" || pack.MoveDown.Neighbor != "meet",
		"pack moves: up=%+v down=%+v", pack.MoveUp, pack.MoveDown)
	mustErrIf(t, meet.MoveUp == nil || meet.MoveUp.Key != "moveBefore" || meet.MoveUp.Neighbor != "pack" || meet.MoveDown != nil,
		"meet moves (adjacent to disabled): up=%+v down=%+v", meet.MoveUp, meet.MoveDown)
	mustErrIf(t, archived.MoveUp != nil || archived.MoveDown != nil || archived.interactive(), "disabled row should not move or be interactive: %+v", archived)
	if moveUpLabel(pack.Title) != "Move Pack supplies up" || moveDownLabel(pack.Title) != "Move Pack supplies down" {
		t.Errorf("accessible move labels: %q / %q", moveUpLabel(pack.Title), moveDownLabel(pack.Title))
	}
	mustErrLogIf(t, moveUpLabel("") != "Move up" || moveDownLabel("") != "Move down", "empty title move label fallbacks failed")
	busyFrame := frame
	busyFrame.Busy = true
	busyView := mapFrame(busyFrame)
	for i, item := range busyView.Content.Items {
		mustErrLogIf(t, item.MoveUp != nil || item.MoveDown != nil, "busy frame row %d still offered a move: %+v", i, item)
	}
	sheetFrame := frame
	sheetFrame.Sheet = &nativeframe.SheetView{Pane: nativeframe.PaneView{Key: "s", Level: 2, Heading: "Modal", Text: "Hi"}, Dismiss: "Close"}
	sheetView := mapFrame(sheetFrame)
	for i, item := range sheetView.Content.Items {
		mustErrLogIf(t, item.MoveUp != nil || item.MoveDown != nil, "sheet-covered frame row %d still offered a move: %+v", i, item)
	}
	oldTarget := pack.MoveUp.Target
	mustErrIf(t, !c.MoveAnyRow(oldTarget), "MoveAnyRow refused pack move up")
	afterUp := mapFrame(c.Frame(false))
	mustErrIf(t, !sameShape(afterUp.Content, before) || !afterUp.Content.requeries(before), "reorder changed list shape or lost requery identity")
	mustErrLogIf(t, afterUp.Status != "Moved Pack supplies.", "status = %q, want announcement", afterUp.Status)
	if afterUp.Content.Items[0].RowID != "pack" || afterUp.Content.Items[1].RowID != "plan" {
		t.Fatalf("order after move up: %+v", afterUp.Content.Items)
	}
	if pos := itemPositionForRowID(afterUp.Content.Items, "pack"); pos != 0 {
		t.Errorf("focus position for moved row pack = %d, want 0", pos)
	}
	if afterUp.Content.Items[0].MoveUp != nil || afterUp.Content.Items[0].MoveDown == nil || afterUp.Content.Items[0].MoveDown.Neighbor != "plan" {
		t.Fatalf("pack at boundary: %+v", afterUp.Content.Items[0])
	}
	at, removed, added := spliceItems(before.Items, afterUp.Content.Items)
	mustErrLogIf(t, at != 0 || removed != 3 || len(added) != 3, "spliceItems after move = (%d, %d, len=%d), want (0, 3, 3)", at, removed, len(added))
	mustErrIf(t, c.MoveAnyRow(oldTarget), "stale move target was admitted after reload")
	mustErrIf(t, !c.MoveAnyRow(afterUp.Content.Items[0].MoveDown.Target), "MoveAnyRow refused pack move down")
	afterDown := mapFrame(c.Frame(false))
	if afterDown.Content.Items[0].RowID != "plan" || afterDown.Content.Items[1].RowID != "pack" {
		t.Fatalf("order after move down: %+v", afterDown.Content.Items)
	}
}

func TestLinuxRendererLegacyHelloDowngradeKeepsRendererMapIntact(t *testing.T) {
	f := framefixture.New(t)
	var hellos int
	app := nativeframe.App{
		Name: "Fixture", ID: "dev.gofastr.fixture",
		Start: f.Start, Stop: f.Stop, Root: f.Root,
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &cmd))
			if cmd.Kind == "hello" && cmd.Hello != nil {
				hellos++
				for _, cap := range []nativeui.Capability{nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder} {
					if _, ok := cmd.Hello.Capabilities[cap]; ok {
						reply := nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: fmt.Sprintf("nativeui: invalid capability %q", cap)}}
						encoded, err := json.Marshal(reply)
						return string(encoded), err
					}
				}
			}
			return f.Command(payload)
		},
	}
	s := &surface{}
	c := nativeframe.NewController(renderer, app, s, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	t.Cleanup(func() { _ = c.Shutdown() })
	if !c.Started() || len(s.alerts) != 0 || hellos != 3 {
		t.Fatalf("legacy start: started=%v alerts=%v hellos=%d", c.Started(), s.alerts, hellos)
	}
	if renderer.Capabilities[nativeui.CapabilitySectionedList] != nativeui.SupportAvailable || renderer.Capabilities[nativeui.CapabilityListReorder] != nativeui.SupportAvailable {
		t.Fatalf("package renderer.Capabilities was mutated: %v", renderer.Capabilities)
	}
}

type recorder struct {
	alerts  []string
	timers  []func()
	asked   int
	keep    string // the answer to a leave question
	present []nativeframe.PresentView
	choose  func(nativeframe.PresentView) (string, []string)
}

func (r *recorder) Changed() {}

func (r *recorder) Alert(message string) { r.alerts = append(r.alerts, message) }

func (r *recorder) Ask(_ nativeframe.LeavePrompt, answer func(string)) {
	r.asked++
	answer(r.keep)
}

func (r *recorder) After(_ time.Duration, run func()) func() {
	r.timers = append(r.timers, run)
	i := len(r.timers) - 1
	return func() { r.timers[i] = nil }
}

func (r *recorder) Present(v nativeframe.PresentView, answer func(string, []string)) {
	r.present = append(r.present, v)
	if r.choose != nil {
		answer(r.choose(v))
	}
}

func (r *recorder) flush() {
	timers := r.timers
	r.timers = nil
	for _, run := range timers {
		if run != nil {
			run()
		}
	}
}

func startedFixture(t *testing.T) (*nativeframe.Controller, *recorder, *framefixture.Fixture) {
	t.Helper()
	f := framefixture.New(t)
	r := &recorder{}
	app := nativeframe.App{Name: "Fixture", ID: "dev.gofastr.fixture", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	c := nativeframe.NewController(renderer, app, r, func(work func() func()) { work()() })
	c.Start(t.TempDir())
	if !c.Started() || len(r.alerts) != 0 {
		t.Fatalf("start: alerts %v", r.alerts)
	}
	return c, r, f
}

func titles(rows []row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Title)
	}
	return out
}

func TestListQueryKeepsWidgets(t *testing.T) {
	c, r, f := startedFixture(t)
	c.OpenTab(2)
	list := mapFrame(c.Frame(false)).Content
	mustErrIf(t, list.Route != "/rows" || list.Search == nil || list.Search.Placeholder != "Search rows" || list.More != "Load more" || !list.Multiple, "rows list: %+v", list)
	mustErrIf(t, len(list.Filters) != 1 || list.Filters[0].Kind != "select" || list.Filters[0].Label != "Show" || len(list.Filters[0].Options) != 2, "filters: %+v", list.Filters)
	if got := titles(list.Rows); !slices.Equal(got, []string{"Row 1", "Row 2"}) || !list.Rows[0].Selectable {
		t.Fatalf("first page: %+v", list.Rows)
	}
	step := func(name string) content {
		t.Helper()
		next := mapFrame(c.Frame(false)).Content
		mustErrIf(t, next.Key != list.Key && !next.requeries(list), "%s: a new screen, not the list read again: %+v", name, next)
		if !sameShape(next, list) {
			t.Fatalf("%s changed the list's shape:\n%+v\n%+v", name, next.shape(), list.shape())
		}
		list = next
		return next
	}
	c.Search(list.Level, "Row 1")
	if got := step("typing"); got.Search.Value != "" || len(got.Rows) != 2 {
		t.Fatalf("searched before the pause: %+v", got)
	}
	r.flush()
	got := step("search")
	mustErrIf(t, got.Search.Value != "Row 1" || !slices.Equal(titles(got.Rows), []string{"Row 1"}) || got.More != "", "search results: %+v", got)
	c.Search(list.Level, "")
	r.flush()
	if got = step("cleared search"); len(got.Rows) != 2 || got.More == "" {
		t.Fatalf("cleared search: %+v", got)
	}
	before := got.Rows
	c.LoadMore(list.Level)
	got = step("next page")
	mustErrIf(t, !slices.Equal(titles(got.Rows), []string{"Row 1", "Row 2", "Row 3", "Row 4"}) || got.Loading, "next page: %+v", got)
	if at, removed, added := spliceRange(before, got.Rows); at != 2 || removed != 0 || len(added) != 2 {
		t.Errorf("next page splice: %d %d %+v", at, removed, added)
	}
	mustErrIf(t, !c.Select(list.Level, []int{1, 3}), "select refused")
	if got = step("selection"); !slices.Equal(got.Chosen, []int{1, 3}) || got.Key != list.Key {
		t.Fatalf("selection: %+v", got)
	}
	mustErrLogIf(t, c.Select(list.Level, []int{0, 1, 3}), "a third row was selected beyond the maximum")
	if v := mapFrame(c.Frame(false)); !slices.Equal(v.Content.Chosen, []int{1, 3}) || !strings.Contains(v.Status, "up to 2") {
		t.Errorf("over the maximum: %+v %q", v.Content.Chosen, v.Status)
	}
	c.Query(list.Level, "parity", "even")
	got = step("filter")
	mustErrIf(t, got.Filters[0].Value != "even" || !slices.Equal(titles(got.Rows), []string{"Row 2", "Row 4"}) || !slices.Equal(got.Chosen, []int{0, 1}), "filtered: %+v", got)
	c.Action(list.Level, "count")
	mustErrLogIf(t, f.Counted != `["r2","r4"]`, "count got %q", f.Counted)
	if got = step("after the action"); !slices.Equal(got.Chosen, []int{0, 1}) {
		t.Errorf("selection after the action: %+v", got.Chosen)
	}
}

func TestSheetDrawsOverTheList(t *testing.T) {
	c, r, f := startedFixture(t)
	c.OpenTab(2)
	c.Action(0, "sheet")
	v := mapFrame(c.Frame(false))
	s := v.Sheet
	mustErrIf(t, s == nil || s.Title != "New list" || s.Dismiss != "Cancel" || s.Back || s.Content.Form == nil, "sheet: %+v", s)
	if got := ids(s.Buttons); !slices.Equal(got, []string{"done"}) || !s.Buttons[0].Suggested || !slices.Equal(ids(s.Menu), []string{"next", "list", "save"}) {
		t.Errorf("sheet actions: %+v %+v", s.Buttons, s.Menu)
	}
	mustErrLogIf(t, !v.TabsLocked || v.Content.Route != "/rows" || !v.Content.List || v.Title != "Rows", "window under the sheet: %+v", v)
	if key := s.Content.Form.focusField(); key != "name" {
		t.Errorf("sheet focus %q", key)
	}
	c.Action(s.Content.Level, "next")
	if v = mapFrame(c.Frame(false)); v.Sheet == nil || !v.Sheet.Back || v.Sheet.Title != "More" || v.Sheet.Dismiss != "Close" {
		t.Fatalf("second sheet screen: %+v", v.Sheet)
	}
	c.Back()
	if v = mapFrame(c.Frame(false)); v.Sheet == nil || v.Sheet.Back || v.Sheet.Content.Form == nil {
		t.Fatalf("back in the sheet: %+v", v.Sheet)
	}
	c.Edit(v.Sheet.Content.Level, "name", "Groceries")
	c.CloseSheet()
	if v = mapFrame(c.Frame(false)); r.asked != 1 || v.Sheet == nil || valueOf(v.Sheet.Content.Form, "name") != "Groceries" {
		t.Fatalf("kept editing: asked %d, sheet %+v", r.asked, v.Sheet)
	}
	c.Action(v.Sheet.Content.Level, "done")
	if v = mapFrame(c.Frame(false)); v.Sheet != nil || v.TabsLocked || f.Applied["name"] != "Groceries" {
		t.Fatalf("after Create: sheet %+v, applied %v", v.Sheet, f.Applied)
	}
	mustErrLogIf(t, !strings.Contains(v.Status, "List created"), "status %q", v.Status)
}

func TestPresentations(t *testing.T) {
	c, r, f := startedFixture(t)
	c.OpenTab(2)
	var shown []presentation
	r.choose = func(v nativeframe.PresentView) (string, []string) {
		p := mapPresent(v)
		shown = append(shown, p)
		if len(p.Options) > 0 {
			return p.Buttons[p.Default].ID, []string{"red"}
		}
		return p.Cancel, nil
	}
	c.Action(0, "ask")
	p := shown[0]
	mustErrIf(t, len(p.Buttons) != 2 || p.Buttons[0] != (choice{ID: "keep", Label: "Keep"}) || !p.Buttons[1].Destructive || p.Default != 0 || !p.Cancellable || p.Cancel != "keep",
		"confirmation: %+v", p)
	if button, option := p.focus(); button != 0 || option != -1 {
		t.Errorf("confirmation focus: %d %d", button, option)
	}
	c.Action(0, "pick")
	p = shown[1]
	mustErrIf(t, !p.Multiple || len(p.Options) != 3 || !p.Options[2].Disabled || p.Options[2].Label != "Gray · Out of stock", "options: %+v", p.Options)
	if got := []string{p.Buttons[0].Label, p.Buttons[1].Label}; !slices.Equal(got, []string{"Cancel", "OK"}) || p.Default != 1 || p.Buttons[0].ID != p.Cancel {
		t.Errorf("buttons: %+v default %d", p.Buttons, p.Default)
	}
	mustErrLogIf(t, len(f.Answers) != 1 || f.Answers[0].Choice != "ok" || !slices.Equal(f.Answers[0].Selected, []string{"red"}), "answers: %+v", f.Answers)
}

func TestMapPresentWithoutSafeDefault(t *testing.T) {
	v := nativeframe.PresentView{Title: "Erase which?", Default: -1, Buttons: []nativeframe.ChoiceView{
		{ID: "erase", Label: "Erase", Destructive: true}, {ID: "wipe", Label: "Wipe all", Destructive: true}},
		Options: []nativeframe.SelectionView{{ID: "a", Label: "A", Disabled: true}, {ID: "b", Label: "B"}, {ID: "c", Label: "C"}},
		Picked:  []string{"b", "c"}}
	p := mapPresent(v)
	mustErrIf(t, p.Default != -1 || p.Cancellable || len(p.Buttons) != 2 || p.Buttons[0].ID != "erase", "no safe default: %+v", p)
	if button, option := p.focus(); button != -1 || option != 1 {
		t.Errorf("focus %d %d", button, option)
	}
	if !p.Options[1].Picked || p.Options[2].Picked {
		t.Errorf("radio buttons: %+v", p.Options)
	}
	v.Multiple = true
	if p = mapPresent(v); !p.Options[1].Picked || !p.Options[2].Picked {
		t.Errorf("check buttons: %+v", p.Options)
	}
	v.Options = nil
	if button, option := mapPresent(v).focus(); button != -1 || option != -1 {
		t.Errorf("no options: focus %d %d", button, option)
	}
}

func TestSpliceRange(t *testing.T) {
	rows := func(names ...string) []row {
		var out []row
		for _, n := range names {
			out = append(out, row{Title: n})
		}
		return out
	}
	cases := []struct {
		old, next   []row
		at, removed int
		added       []string
		name        string
	}{
		{name: "same", old: rows("a", "b"), next: rows("a", "b"), at: 2},
		{name: "next page", old: rows("a", "b"), next: rows("a", "b", "c"), at: 2, added: []string{"c"}},
		{name: "one row changed", old: rows("a", "b", "c"), next: rows("a", "x", "c"), at: 1, removed: 1, added: []string{"x"}},
		{name: "new search", old: rows("a", "b"), next: rows("c"), removed: 2, added: []string{"c"}},
		{name: "emptied", old: rows("a", "b"), next: nil, removed: 2},
		{name: "first rows", old: nil, next: rows("a"), added: []string{"a"}},
		{name: "repeated row", old: rows("a", "a"), next: rows("a", "a", "a"), at: 2, added: []string{"a"}},
	}
	for _, tc := range cases {
		at, removed, added := spliceRange(tc.old, tc.next)
		if at != tc.at || removed != tc.removed || !slices.Equal(titles(added), tc.added) {
			t.Errorf("%s: %d %d %v", tc.name, at, removed, titles(added))
		}
		got := slices.Concat(tc.old[:at], added, tc.old[at+removed:])
		if !slices.Equal(got, tc.next) {
			t.Errorf("%s: splice gives %v", tc.name, titles(got))
		}
	}
}

func TestShapeOfLists(t *testing.T) {
	base := content{Key: "1", Level: 0, Route: "/rows", List: true, Header: "All", Rows: []row{{Title: "a"}},
		Search: &search{Placeholder: "Search", Value: "a"}, More: "More", Multiple: true, Chosen: []int{0},
		Filters: []field{{Key: "tag", Kind: "select", Value: "x", Options: []option{{Value: "x", Label: "X"}}}}}
	changed := base
	changed.Key, changed.Header, changed.Rows, changed.Chosen, changed.More, changed.Loading = "2", "Found", nil, nil, "", true
	changed.Search = &search{Placeholder: "Search", Value: "b"}
	changed.Filters = []field{{Key: "tag", Kind: "select", Value: "", Options: []option{{Value: "x", Label: "X"}}}}
	mustErrLogIf(t, !sameShape(base, changed) || !changed.requeries(base), "a list read again changed shape")
	mustErrLogIf(t, base.Search.Value != "a" || base.Filters[0].Value != "x", "shape changed the content it was taken from")
	other := changed
	other.Filters = []field{{Key: "view", Kind: "select"}}
	mustErrLogIf(t, sameShape(base, other), "another filter kept the shape")
	other = changed
	other.Search = nil
	mustErrLogIf(t, sameShape(base, other), "losing the search entry kept the shape")
	for name, c := range map[string]content{
		"another route": {Key: "2", Route: "/other", List: true},
		"another level": {Key: "2", Level: 1, Route: "/rows", List: true},
		"a form":        {Key: "2", Route: "/rows", List: true, Form: &form{}},
		"no route":      {Key: "2", List: true},
	} {
		was := base
		if name == "no route" {
			was.Route = ""
		}
		mustErrLogIf(t, c.requeries(was), "%s requeries", name)
	}
}
