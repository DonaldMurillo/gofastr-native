package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestAndroidGridActivityWiring(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	assertContainsAll(t, "hello", androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);"),
		`caps.put(Grids.CAPABILITY, "available");`)
	assertContainsAll(t, "connect", androidJavaSection(t, activity, "private JSONObject connect(", "private JSONObject request("),
		`omitUnknownCapability(hello, Grids.CAPABILITY, message)`, `advertised.remove(Grids.CAPABILITY);`)
	assertContainsAll(t, "update", androidJavaSection(t, activity, "void update() {", "private boolean componentsVisible;"),
		`list.optJSONObject("grid")!=null`, `Grids.render(gridHost(),rows,list,values,selectionMode,gridState);`)
	assertContainsAll(t, "interactionsAllowed", androidJavaSection(t, activity, "private boolean interactionsAllowed(Frame f)", "private void action("),
		"!destroyed", "f == current", "!f.retired", "!f.busy", "!f.settling", "!f.uncertain", "!navigationPending", "presentation == null", "!services.busy()")
}

func TestAndroidGridConnectLegacyHelloDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "GridLegacyHelloChecks", "", `
    void verify(int wc, boolean wg, boolean wo) throws Exception {
        JSONObject acc = connect(avail("navigation/v1", "editor/v1", Grids.CAPABILITY), Map.of("keep-awake/v1", List.of("set")));
        check(calls == wc && acc.getJSONObject("capabilities").has(Grids.CAPABILITY) == wg && acc.has("operations") == wo, "calls=" + calls + " acc=" + acc);
    }
    public static void main(String[] args) throws Exception {
        new GridLegacyHelloChecks().verify(1, true, true);
        new GridLegacyHelloChecks().rc(Grids.CAPABILITY).verify(2, false, true);
        new GridLegacyHelloChecks().ro().rc(Grids.CAPABILITY).verify(2, false, false);
    }`)
}

func TestAndroidGridRendererBehavior(t *testing.T) {
	t.Parallel()
	rt, conn := newGalleryAndroidSession(t, nativeui.CapabilityGrid)
	openGrid := func() nativeui.Reply {
		r := openNativeScreen(t, rt, conn, "/lists/grid", nil)
		if r.Screen.List == nil || r.Screen.List.Grid == nil {
			t.Fatalf("gallery /lists/grid open missing grid: %+v", r)
		}
		return r
	}
	opened := openGrid()
	runNativeAction(t, rt, conn, opened.Instance, 0, "req-reverse-1", "reverse", opened.Screen.Values, false)
	reversed := openGrid()

	itemRoute := nativeui.Route{
		Path: "/item/{id}",
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: req.Params["id"], Text: "Detail"}, nil
		},
	}
	singleSelect := renderNativeTestScreen(t, "/grid", nativeui.Screen{
		Title: "Catalog",
		List: &nativeui.List{
			Grid: &nativeui.GridLayout{Columns: 3}, Header: "Catalog Header", Footer: "Catalog Footer",
			Selection: &nativeui.Selection{Key: "selected", Maximum: 1},
			Rows: []nativeui.Row{
				{ID: "a", Title: "Alpha", Subtitle: "First detail", Metadata: "#1", Icon: nativeui.IconPhoto, Destination: "/item/a"},
				{ID: "b", Title: "Beta", Subtitle: "Second detail", Metadata: "#2", Icon: nativeui.IconFile, Destination: "/item/b"},
				{ID: "c", Title: "Gamma", Subtitle: "Unavailable item", Disabled: true},
			},
		},
	}, itemRoute)
	pruned := renderNativeTestScreen(t, "/grid", nativeui.Screen{
		Title: "Catalog",
		List: &nativeui.List{
			Grid: &nativeui.GridLayout{Columns: 3}, Selection: &nativeui.Selection{Key: "selected", Maximum: 3},
			Rows: []nativeui.Row{
				{ID: "b", Title: "Beta", Subtitle: "Now unavailable", Disabled: true},
				{ID: "c", Title: "Gamma", Subtitle: "Available", Destination: "/item/c"},
			},
		},
	}, itemRoute)
	empty := renderNativeTestScreen(t, "/grid", nativeui.Screen{
		Title: "Empty Grid",
		List: &nativeui.List{
			Grid: &nativeui.GridLayout{Columns: 2}, Empty: "No tiles yet.\nAdjust filters to see items.",
			Selection: &nativeui.Selection{Key: "selected", Maximum: 2}, Rows: []nativeui.Row{},
		},
	}, itemRoute)
	defaultMax := nativeui.Screen{
		Route: "/grid", Title: "Default Maximum",
		List: &nativeui.List{
			Grid: &nativeui.GridLayout{Columns: 2}, Selection: &nativeui.Selection{Key: "selected"},
			Rows: []nativeui.Row{{ID: "x", Title: "X-ray", Destination: "/item/x"}, {ID: "y", Title: "Yankee", Destination: "/item/y"}, {ID: "z", Title: "Zulu", Destination: "/item/z"}},
		},
	}
	_ = renderNativeTestScreen(t, "/grid", defaultMax, itemRoute)
	cappedRows := make([]map[string]any, 130)
	for i := range cappedRows {
		cappedRows[i] = map[string]any{"id": fmt.Sprintf("t%d", i), "title": fmt.Sprintf("Tile %d", i)}
	}
	capped := map[string]any{"route": "/capped", "title": "Capped", "list": map[string]any{"grid": map[string]any{"columns": 6}, "rows": cappedRows}}

	dir := t.TempDir()
	jsonArgs := []string{
		writeJSONFile(t, dir, "gallery_initial.json", opened.Screen),
		writeJSONFile(t, dir, "gallery_reversed.json", reversed.Screen),
		writeJSONFile(t, dir, "single_select.json", singleSelect),
		writeJSONFile(t, dir, "pruned.json", pruned),
		writeJSONFile(t, dir, "empty.json", empty),
		writeJSONFile(t, dir, "capped.json", capped),
		writeJSONFile(t, dir, "default_max.json", defaultMax),
	}
	classes := compileAndroidJavac(t, androidFiles(
		androidStubs("json", "os", "views"),
		androidRenderSources(t, "Grids.java", "JSON.java"),
		map[string]string{"dev/gofastr/nativeui/AndroidGridFixture.java": readTestdata(t, "AndroidGridFixture.java")},
	))
	t.Run("render_and_interact", func(t *testing.T) {
		runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidGridFixture", jsonArgs...)
	})
	t.Run("queued_reflow_uses_latest_width", func(t *testing.T) {
		runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidGridFixture", "queued-reflow", jsonArgs[0])
	})
}

func TestAndroidGridActivityGating(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	interactionsAllowed := androidJavaSection(t, activity, "    private boolean interactionsAllowed(Frame f)", "    private void action(")
	selectBtnStmt := androidJavaSection(t, activity, `                if(list.has("selection"))tools.addView(button("Select"`, `                if(list.optBoolean("refreshable"))`)
	gridBranch := androidJavaSection(t, activity, `            if(list!=null && list.optJSONObject("grid")!=null) {`, `            } else {`)

	itemRoute := nativeui.Route{
		Path: "/item/{id}",
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: req.Params["id"], Text: "Detail"}, nil
		},
	}
	paged := renderNativeTestScreen(t, "/grid", nativeui.Screen{
		Title: "Paged Grid",
		List: &nativeui.List{
			Grid: &nativeui.GridLayout{Columns: 2}, Selection: &nativeui.Selection{Key: "selected", Maximum: 2},
			Paging: &nativeui.Paging{Key: "cursor", Next: "page-2", Label: "Load more"},
			Rows:   []nativeui.Row{{ID: "p1", Title: "Page One", Destination: "/item/p1"}, {ID: "p2", Title: "Page Two", Destination: "/item/p2"}},
		},
	}, itemRoute)
	screenPath := writeJSONFile(t, t.TempDir(), "paged_grid.json", paged)

	files := androidFiles(
		androidStubs("json", "os", "views"),
		androidRenderSources(t, "Grids.java", "JSON.java"),
		map[string]string{"dev/gofastr/nativeui/GridActivityGatingChecks.java": `package dev.gofastr.nativeui;
import android.content.Context; import android.view.*; import android.widget.*; import org.json.JSONObject;
import java.nio.charset.StandardCharsets; import java.nio.file.*; import java.util.*;
public final class GridActivityGatingChecks {
    static final class ServicesStub { boolean isBusy; boolean busy() { return isBusy; } }
    final Context ctx = new Context(); final ServicesStub services = new ServicesStub();
    boolean destroyed, navigationPending; Object presentation; Frame current;
    final List<String> navigated = new ArrayList<>(); int refreshCalls;
    void navigate(String route) { navigated.add(route); }
    void refresh(Frame f) { refreshCalls++; }
    Button button(String label, String viewId, View.OnClickListener l) {
        Button b = new Button(ctx); b.setText(label); b.setTag(viewId); b.setOnClickListener(l); return b;
    }
` + interactionsAllowed + `
    final class Frame {
        JSONObject screen; Map<String, String> values = new LinkedHashMap<>();
        long revision; boolean busy, settling, uncertain, selectionMode, retired;
        final LinearLayout tools = new LinearLayout(ctx), rows = new LinearLayout(ctx);
        final Grids.State gridState = new Grids.State(); int updateCalls;
        private Grids.Host gridHost() {
            return new Grids.Host() {
                @Override public Context context() { return ctx; }
                @Override public int dp(int v) { return v * 2; }
                @Override public float density() { return 2f; }
                @Override public int availableWidthPx() { return 1200; }
                @Override public boolean interactionsAllowed() { return GridActivityGatingChecks.this.interactionsAllowed(Frame.this); }
                @Override public void post(Runnable work) { work.run(); }
                @Override public void onSelectionChanged() { revision++; }
                @Override public void status(String m) {}
                @Override public void navigate(String d) { GridActivityGatingChecks.this.navigate(d); }
                @Override public void identify(View v, String id) { v.setTag(id); }
                @Override public void styleHeader(TextView v) {}
                @Override public void styleFooter(TextView v) {}
                @Override public void styleEmptyContainer(LinearLayout c) {}
                @Override public void styleEmptyTitle(TextView v) {}
                @Override public void styleEmptyHint(TextView v) {}
                @Override public void styleTile(LinearLayout t, boolean s, boolean d) {}
                @Override public void styleTitle(TextView v, boolean d) {}
                @Override public void styleSubtitle(TextView v, boolean d) {}
                @Override public void styleMetadata(TextView v, boolean d) {}
                @Override public void styleCheckBox(CheckBox b) {}
                @Override public void styleIcon(TextView v, String n, boolean d) {}
            };
        }
        void buildTools() { JSONObject list = screen.optJSONObject("list"); ` + selectBtnStmt + ` }
        void update() { updateCalls++; JSONObject list = screen.optJSONObject("list"); ` + gridBranch + ` } }
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    void assertBlocked(Frame f, String reason) {
        check(!interactionsAllowed(f), reason + ": interactionsAllowed must be false");
        Button sel = (Button) f.tools.findViewWithTag("native.select"), pg = (Button) f.rows.findViewWithTag("native.paging");
        View tile = f.rows.findViewWithTag("native.grid.tile.p1"); CheckBox cb = (CheckBox) f.rows.findViewWithTag("native.grid.select.p1");
        check(sel != null && pg != null && tile != null && cb != null, reason + ": missing controls");
        boolean m0 = f.selectionMode; String l0 = sel.getText().toString(), s0 = f.values.get("selected"), c0 = f.values.get("cursor");
        long r0 = f.revision; int u0 = f.updateCalls, rf0 = refreshCalls, n0 = navigated.size();
        sel.performClick(); check(f.selectionMode == m0 && l0.equals(sel.getText().toString()) && f.revision == r0 && f.updateCalls == u0, reason + ": Select");
        pg.performClick(); check(Objects.equals(f.values.get("cursor"), c0) && f.revision == r0 && refreshCalls == rf0, reason + ": paging");
        tile.performClick(); check(navigated.size() == n0 && Objects.equals(f.values.get("selected"), s0) && f.revision == r0, reason + ": tile");
        cb.performClick(); check(!cb.isChecked() && Objects.equals(f.values.get("selected"), s0) && f.revision == r0, reason + ": checkbox");
    }
    public static void main(String[] args) throws Exception {
        JSONObject screen = new JSONObject(Files.readString(Path.of(args[0]), StandardCharsets.UTF_8));
        GridActivityGatingChecks h = new GridActivityGatingChecks(); Frame f = h.new Frame();
        f.screen = screen; f.values = JSON.values(screen.optJSONObject("values")); h.current = f; f.buildTools(); f.update();
        check(h.interactionsAllowed(f), "baseline interactionsAllowed");
        Button sel = (Button) f.tools.findViewWithTag("native.select");
        sel.performClick(); check(f.selectionMode && "Done".equals(sel.getText().toString()), "Select enters selectionMode");
        f.rows.findViewWithTag("native.grid.tile.p1").performClick(); check("[\"p1\"]".equals(f.values.get("selected")), "tile selects p1");
        sel.performClick(); check(!f.selectionMode && "Select".equals(sel.getText().toString()) && "[]".equals(f.values.get("selected")), "Done clears selection");
        f.rows.findViewWithTag("native.grid.tile.p1").performClick(); check(h.navigated.equals(List.of("/item/p1")), "tile navigates");
        f.rows.findViewWithTag("native.paging").performClick(); check("page-2".equals(f.values.get("cursor")) && h.refreshCalls == 1, "paging refreshes");
        f.values.remove("cursor");
        h.destroyed = true; h.assertBlocked(f, "destroyed"); h.destroyed = false;
        h.current = h.new Frame(); h.assertBlocked(f, "non-current"); h.current = f;
        f.retired = true; h.assertBlocked(f, "retired"); f.retired = false;
        f.busy = true; h.assertBlocked(f, "busy"); f.busy = false;
        f.settling = true; h.assertBlocked(f, "settling"); f.settling = false;
        f.uncertain = true; h.assertBlocked(f, "uncertain"); f.uncertain = false;
        h.navigationPending = true; h.assertBlocked(f, "navigationPending"); h.navigationPending = false;
        h.presentation = new Object(); h.assertBlocked(f, "presentation"); h.presentation = null;
        h.services.isBusy = true; h.assertBlocked(f, "services.busy"); h.services.isBusy = false;
        check(h.interactionsAllowed(f), "recovers when flags clear");
    }
}`},
	)
	runAndroidJavac(t, files, "dev.gofastr.nativeui.GridActivityGatingChecks", screenPath)
}

func TestAndroidTableWiring(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	assertContainsAll(t, "hello", androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);"), `caps.put("table/v1", "available");`)
	assertContainsAll(t, "connect", androidJavaSection(t, activity, "private JSONObject connect(", "    private JSONObject request("),
		`if (omitUnknownCapability(hello, "table/v1", message)) continue;`, `advertised.remove("table/v1");`)
	assertContainsAll(t, "toolbar", androidJavaSection(t, activity, "    private void toolbar() {", "    private Button actionButton("),
		"if (f.tableView != null) f.tableView.syncInteractive();")
	assertContainsAll(t, "update", androidJavaSection(t, activity, "        void update() {", "        private boolean componentsVisible;"),
		`table=screen.optJSONObject("table")`, `tableView=new Tables(GofastrActivity.this)`, `tableView.bind(`,
		`this==current && !retired && !busy && !settling && !uncertain && !navigationPending && presentation==null && !services.busy()`, `destination->navigate(destination)`)
}

func TestAndroidTableHelloLegacyFallback(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "TableHelloFallbackChecks", "", `
    void run(int wc, boolean wt, boolean wl, boolean wo) throws Exception {
        JSONObject acc = connect(avail("navigation/v1", "editor/v1", "lifecycle/v1", "table/v1"), Map.of("deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        JSONObject gc = acc.getJSONObject("capabilities");
        check(calls == wc && gc.has("table/v1") == wt && gc.has("lifecycle/v1") == wl && gc.has("navigation/v1") && (acc.optJSONObject("operations") != null) == wo, "calls=" + calls + " acc=" + acc);
    }
    public static void main(String[] args) throws Exception {
        new TableHelloFallbackChecks().run(1, true, true, true);
        new TableHelloFallbackChecks().rc("table/v1").run(2, false, true, true);
        new TableHelloFallbackChecks().rc("lifecycle/v1").run(2, false, false, true);
        new TableHelloFallbackChecks().ro().run(2, false, false, false);
    }`)
}

func TestAndroidTableFixtureFromRealGoScreenJSON(t *testing.T) {
	t.Parallel()
	stockBase := func() nativeui.Screen {
		return nativeui.Screen{
			Route: "/items", Title: "Stock", Values: map[string]string{"stock": `["first"]`, "warehouse": "north"},
			Actions: []nativeui.Action{{ID: "refresh", Label: "Refresh"}},
			Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{{ID: "name", Label: "Name", Sort: nativeui.TableSortText}, {ID: "count", Label: "Count", Sort: nativeui.TableSortInteger}, {ID: "unit", Label: "Unit"}},
				Rows: []nativeui.TableRow{
					{ID: "first", Cells: []string{"box", "10", "pieces"}},
					{ID: "second", Cells: []string{"Tape", "-1", "rolls"}, Destination: "/items/second"},
					{ID: "third", Cells: []string{"box", "02", "pieces"}},
					{ID: "fourth", Cells: []string{"tape", "2", "rolls"}, Destination: "/items/fourth", Disabled: true},
				},
				Selection: &nativeui.Selection{Key: "stock", Selected: []string{"first"}, Maximum: 1},
			},
		}
	}
	stockScreen := stockBase()
	var countDescIDs []string
	for _, row := range stockScreen.Table.OrderedRows(nativeui.TableOrder{Column: "count", Descending: true}) {
		countDescIDs = append(countDescIDs, row.ID)
	}
	if !slices.Equal(countDescIDs, []string{"first", "third", "fourth", "second"}) {
		t.Fatalf("Go OrderedRows count desc = %v", countDescIDs)
	}
	variant := func(edit func(*nativeui.Screen)) nativeui.Screen {
		s := stockBase()
		s.Values = map[string]string{"stock": "[]"}
		s.Table.Selection.Selected = []string{}
		edit(&s)
		return s
	}
	wideCols := make([]nativeui.TableColumn, 8)
	wide1, wide2 := make([]string, 8), make([]string, 8)
	for i := range wideCols {
		wideCols[i] = nativeui.TableColumn{ID: fmt.Sprintf("c%d", i), Label: fmt.Sprintf("Col %d", i), Sort: nativeui.TableSortText}
		wide1[i], wide2[i] = fmt.Sprintf("B-%d", i), fmt.Sprintf("A-%d", i)
	}
	rt, conn := newGalleryAndroidSession(t, nativeui.CapabilityTable)
	openReply := openNativeScreen(t, rt, conn, "/gallery/table", nil)
	if openReply.Screen.Table == nil {
		t.Fatalf("gallery /gallery/table missing table: %+v", openReply)
	}
	runNativeAction(t, rt, conn, openReply.Instance, 0, "refresh-1", "refresh", map[string]string{"item": `["tape"]`}, false)

	screens := []nativeui.Screen{
		stockScreen,
		variant(func(s *nativeui.Screen) { s.Table.Rows[1].Cells = []string{"Tape", "25", "rolls"} }),
		variant(func(s *nativeui.Screen) { s.Table.Rows[1].Disabled = true }),
		variant(func(s *nativeui.Screen) { s.Table.Rows = s.Table.Rows[1:] }),
		variant(func(s *nativeui.Screen) { s.Table.Columns[1].Sort = "" }),
		{Route: "/empty-custom", Title: "Empty", Table: &nativeui.Table{Columns: []nativeui.TableColumn{{ID: "name", Label: "Name", Sort: nativeui.TableSortText}}, Rows: []nativeui.TableRow{}, Empty: "No stock records yet."}},
		{Route: "/empty-default", Title: "Empty", Table: &nativeui.Table{Columns: []nativeui.TableColumn{{ID: "name", Label: "Name"}}, Rows: []nativeui.TableRow{}}},
		{Route: "/wide", Title: "Wide", Table: &nativeui.Table{Columns: wideCols, Rows: []nativeui.TableRow{{ID: "r1", Cells: wide1}, {ID: "r2", Cells: wide2}}}},
		{Route: "/unicode", Title: "Unicode", Table: &nativeui.Table{
			Columns: []nativeui.TableColumn{{ID: "num", Label: "Number", Sort: nativeui.TableSortInteger}, {ID: "txt", Label: "Text", Sort: nativeui.TableSortText}},
			Rows: []nativeui.TableRow{
				{ID: "max", Cells: []string{"9223372036854775807", "\U0001F600"}}, {ID: "neg", Cells: []string{"-42", "beta"}},
				{ID: "min", Cells: []string{"-9223372036854775808", "Alpha"}}, {ID: "pos", Cells: []string{"7", "\uFF01"}}, {ID: "zero", Cells: []string{"0", "gamma"}},
			},
		}},
		*openReply.Screen,
	}
	dir := t.TempDir()
	jsonPaths := make([]string, len(screens))
	for i, s := range screens {
		jsonPaths[i] = writeJSONFile(t, dir, fmt.Sprintf("screen-%d.json", i), s)
	}
	refresh := androidJavaSection(t, readAndroidSource(t, "GofastrActivity.java"), "    private void refresh(Frame f) {", "    private boolean interactionsAllowed(")
	classes := compileAndroidJavac(t, androidFiles(
		androidStubs("json", "os", "r", "views"),
		androidRenderSources(t, "Tables.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/AndroidTableFixture.java": readTestdata(t, "AndroidTableFixture.java"),
			"dev/gofastr/nativeui/GofastrActivity.java": `package dev.gofastr.nativeui;
import android.view.View; import android.widget.*; import org.json.JSONObject;
import java.util.*; import java.util.concurrent.Executor; import java.util.function.Consumer;
public class GofastrActivity {
    static class Frame { boolean busy, recovered, retired; long revision, viewRevision; String instance = "stock", dataVersion = ""; JSONObject screen; Map<String, String> values; void update() {} void status(String m) {} }
    static class Backend { String render(String r, String v) { throw new AssertionError("unexpected form refresh"); } }
    static class Handler { void post(Runnable r) { r.run(); } }
    boolean foreground = true, destroyed, navigationPending; int privacyGeneration; String connection = "c1"; Frame current; JSONObject openRequest;
    final Backend backend = new Backend(); final Executor workers = Runnable::run; final Handler main = new Handler(); final Appearance appearance = new Appearance();
    private void shortCall(JSONObject req, Consumer<JSONObject> done) { done.accept(JSON.object("error", JSON.object("code", "stale"))); }
    private void stopWatch() {} private void watch(Frame f) {} void toolbar() {}
    private void open(String r, Map<String, String> v, String kind, Frame reuse) {
        if (!kind.equals("refresh") || reuse != current) throw new AssertionError("expected to reopen the current frame");
        openRequest = JSON.object("kind", "open", "route", r, "values", new JSONObject(v));
    }
    private boolean tryRefreshView(Frame f, String r, Map<String, String> q, String i, long rev, int g) { return false; }
    void refreshCurrent() { refresh(current); }
` + refresh + `
    public int dp(int s) { return s; } public boolean dark() { return false; }
    public int ink() { return 0xff24231f; } public int muted() { return 0xff69665f; } public int accent() { return 0xff925500; }
    public LinearLayout column() { return new LinearLayout(this); }
    public TextView text(String s, int sz) { TextView t = new TextView(this); t.setText(s); return t; }
    public Button button(String l, String id, View.OnClickListener fn) { Button b = new Button(this); b.setText(l); b.setOnClickListener(fn); identify(b, id); return b; }
    public static void identify(View v, String id) { v.setTag(id); }
}`,
		},
	))
	t.Run("render", func(t *testing.T) {
		runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidTableFixture", jsonPaths...)
	})
	t.Run("route change", func(t *testing.T) {
		runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidTableFixture", "route-change", jsonPaths[7])
	})
	t.Run("refresh values", func(t *testing.T) {
		var request nativeui.Command
		must(t, json.Unmarshal(runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidTableFixture", "refresh", jsonPaths[0]), &request))
		verifyAndroidTableRefresh(t, request)
	})
}

func verifyAndroidTableRefresh(t *testing.T, request nativeui.Command) {
	t.Helper()
	app := mustVal(nativeui.New("/items", nativeui.Route{
		Path: "/items",
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			warehouse := req.Values["warehouse"]
			if warehouse == "" {
				return nativeui.Screen{}, fmt.Errorf("warehouse is required")
			}
			return nativeui.Screen{Title: "Stock", Table: &nativeui.Table{
				Columns:   []nativeui.TableColumn{{ID: "warehouse", Label: "Warehouse"}},
				Rows:      []nativeui.TableRow{{ID: "remaining", Cells: []string{warehouse}}},
				Selection: &nativeui.Selection{Key: "stock", Maximum: 1},
			}}, nil
		},
	}))(t)
	rt, conn := newAndroidSession(t, app, nativeui.CapabilityTable)
	request.Version, request.Connection = nativeui.ProtocolVersion, conn
	reply := rt.Handle(t.Context(), request)
	if reply.Error != nil || reply.Screen == nil || reply.Screen.Table == nil {
		t.Fatalf("reopen with values %v: %+v", request.Values, reply.Error)
	}
	if _, ok := request.Values["stock"]; ok {
		t.Fatalf("refresh forwarded stale selection: %v", request.Values)
	}
	if rows := reply.Screen.Table.Rows; len(rows) != 1 || !slices.Equal(rows[0].Cells, []string{"north"}) {
		t.Fatalf("refreshed warehouse rows: %+v", rows)
	}
}

func TestAndroidFormControlsWiring(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	assertContainsAll(t, "hello", androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);"),
		`caps.put("number-field/v1", "available");`, `caps.put("secure-text-field/v1", "available");`,
		`caps.put("slider/v1", "available");`, `caps.put("progress/v1", "available");`)
	assertContainsAll(t, "GofastrActivity.java", activity,
		`new FormControls.ProgressControl(`, `new FormControls.NumberControl(`, `new FormControls.SecureTextControl(`, `new FormControls.SliderControl(`,
		`if(!kind.equals("secure-text")) values.put(key,value);`,
		`final Map<String,Long> sentSecure="action".equals(kind)?f.attachSecureValues(req.optJSONObject("values")):Collections.emptyMap();`,
		`f.clearSubmittedSecure(sentSecure);`, `secure.remask();`, `secure.clear();`,
		`progressControl.update(screen.optJSONObject("progress"));`, `syncSliderInteractivity();`)
}

func TestAndroidFormControlsFixture(t *testing.T) {
	t.Parallel()
	rt, conn := newGalleryAndroidSession(t, nativeui.CapabilityDrafts, nativeui.CapabilityNumberField, nativeui.CapabilitySecureTextField, nativeui.CapabilitySlider, nativeui.CapabilityProgress)
	progressReply := openNativeScreen(t, rt, conn, "/gallery/progress", nil)
	progress0 := progressReply.Screen
	advanceProgress := func(reqID string) *nativeui.Screen {
		runNativeAction(t, rt, conn, progressReply.Instance, 0, reqID, "advance", nil, true)
		progressReply = openNativeScreen(t, rt, conn, "/gallery/progress", nil)
		return progressReply.Screen
	}
	progress1, progress2 := advanceProgress("step-1"), advanceProgress("step-2")
	_ = advanceProgress("step-3")
	progress4 := advanceProgress("step-4")

	customApp := mustVal(nativeui.New("/secure",
		nativeui.Route{Path: "/secure", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Custom secure", Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "disabledSecret", Label: "Disabled secret", Kind: nativeui.FieldSecureText, Disabled: true},
				{Key: "readOnlySecret", Label: "Read-only secret", Kind: nativeui.FieldSecureText, ReadOnly: true},
			}}}, nil
		}},
		nativeui.Route{Path: "/slider", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Wide slider", Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "wide", Label: "Wide range", Kind: "slider", Value: "-32768", Slider: &nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -32768, Max: 32767}, Step: 65535}},
				{Key: "keyboard", Label: "Keyboard range", Kind: "slider", Value: "0", Slider: &nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -100, Max: 100}, Step: 2}},
			}}}, nil
		}},
	))(t)
	customRT, customConn := newAndroidSession(t, customApp, nativeui.CapabilitySecureTextField, nativeui.CapabilitySlider)

	dir := t.TempDir()
	screens := []*nativeui.Screen{
		openNativeScreen(t, rt, conn, "/gallery/number", nil).Screen,
		openNativeScreen(t, rt, conn, "/gallery/secure-text", nil).Screen,
		openNativeScreen(t, rt, conn, "/gallery/slider", nil).Screen,
		progress0, progress1, progress2, progress4,
		openNativeScreen(t, customRT, customConn, "/secure", nil).Screen,
		openNativeScreen(t, customRT, customConn, "/slider", nil).Screen,
	}
	paths := make([]string, len(screens))
	for i, s := range screens {
		paths[i] = writeJSONFile(t, dir, fmt.Sprintf("screen-%d.json", i), s)
	}
	runAndroidJavac(t, androidFiles(
		androidStubs("json", "os", "r", "views"),
		androidRenderSources(t, "FormControls.java"),
		map[string]string{"dev/gofastr/nativeui/AndroidFormControlsFixture.java": readTestdata(t, "AndroidFormControlsFixture.java")},
	), "dev.gofastr.nativeui.AndroidFormControlsFixture", paths...)
}

func TestAndroidFormControlsHelloDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "FormControlsHelloChecks", "", `
    static Map<String, String> allCaps() { return avail("navigation/v1", "editor/v1", "lifecycle/v1", "number-field/v1", "secure-text-field/v1", "slider/v1", "progress/v1"); }
    public static void main(String[] args) throws Exception {
        String[] formCaps = {"number-field/v1", "secure-text-field/v1", "slider/v1", "progress/v1"};
        Map<String, List<String>> ops = Map.of("deviceinfo/v1", List.of("info", "battery"));
        for (String cap : formCaps) {
            var c = new FormControlsHelloChecks().rc(cap); JSONObject caps = c.connect(allCaps(), ops).getJSONObject("capabilities");
            check(c.calls == 2 && !caps.has(cap), cap + " downgrade failed");
            for (String o : formCaps) if (!o.equals(cap)) check(caps.has(o), o + " missing");
        }
        var all = new FormControlsHelloChecks().rc(formCaps); JSONObject ca = all.connect(allCaps(), ops).getJSONObject("capabilities");
        check(all.calls == 5 && ca.has("navigation/v1") && ca.has("editor/v1"), "all4 calls=" + all.calls);
        for (String cap : formCaps) check(!ca.has(cap), cap + " still present");
        var life = new FormControlsHelloChecks().rc("lifecycle/v1"); JSONObject cl = life.connect(allCaps(), ops).getJSONObject("capabilities");
        check(life.calls == 2, "lifecycle calls=" + life.calls);
        for (String cap : formCaps) check(!cl.has(cap), cap + " still present after lifecycle");
        var leg = new FormControlsHelloChecks().ro().rc(formCaps); JSONObject acc = leg.connect(allCaps(), ops), cg = acc.getJSONObject("capabilities");
        check(leg.calls == 2 && !acc.has("operations") && cg.has("navigation/v1") && cg.has("editor/v1"), "legacy calls=" + leg.calls);
        for (String cap : formCaps) check(!cg.has(cap), cap + " still present after legacy");
    }`)
}

func TestAndroidSectionedListAndReorderWiring(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	assertContainsAll(t, "hello", androidJavaSection(t, activity, "Map<String,String> caps =", "Map<String,List<String>> operations ="),
		`caps.put("sectioned-list/v1", "available");`, `caps.put("list-reorder/v1", "available");`)
	assertContainsAll(t, "GofastrActivity.java", activity,
		`if (omitUnknownCapability(hello, "sectioned-list/v1", message)) continue;`,
		`if (omitUnknownCapability(hello, "list-reorder/v1", message)) continue;`,
		`f==current && !f.busy && !f.uncertain && !navigationPending && presentation==null && !services.busy()`,
		`final SectionedLists listRenderer=new SectionedLists();`, `listRenderer.render(rows,list,values,`, `listRenderer.setInteractive(canAct(`)
}

func TestAndroidSectionedListAndReorderConnectDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "SectionedListHelloChecks", "", `
    void verify(int n, boolean ws, boolean wr, boolean wo) throws Exception {
        JSONObject acc = connect(avail("navigation/v1", "editor/v1", "sectioned-list/v1", "list-reorder/v1"), Map.of("deviceinfo/v1", List.of("info", "battery")));
        JSONObject ac = acc.getJSONObject("capabilities");
        check(calls == n && ac.has("sectioned-list/v1") == ws && ac.has("list-reorder/v1") == wr && acc.has("operations") == wo, "calls=" + calls + " acc=" + acc);
    }
    public static void main(String[] args) throws Exception {
        new SectionedListHelloChecks().verify(1, true, true, true);
        new SectionedListHelloChecks().rc("list-reorder/v1").verify(2, true, false, true);
        new SectionedListHelloChecks().rc("sectioned-list/v1").verify(2, false, true, true);
        new SectionedListHelloChecks().rc("list-reorder/v1", "sectioned-list/v1").verify(3, false, false, true);
        new SectionedListHelloChecks().ro().rc("list-reorder/v1", "sectioned-list/v1").verify(2, false, false, false);
    }`)
}

func TestAndroidSectionedListAndReorderJVMFixture(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "screens")
	mustMkdir(t, dataDir)
	rt, conn := newGalleryAndroidSession(t, nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder)
	secInit := openNativeScreen(t, rt, conn, "/lists/sections", nil)
	writeJSONFile(t, dataDir, "sections_initial.json", secInit.Screen)
	runNativeAction(t, rt, conn, secInit.Instance, 1, "done-1", "done", map[string]string{"row": "budget", "selected": `["budget"]`}, true)
	secMoved := openNativeScreen(t, rt, conn, "/lists/sections", map[string]string{"selected": `["budget"]`})
	writeJSONFile(t, dataDir, "sections_moved.json", secMoved.Screen)
	runNativeAction(t, rt, conn, secMoved.Instance, 1, "rev-1", "reverse", map[string]string{"selected": `["budget"]`}, true)
	writeJSONFile(t, dataDir, "sections_reversed.json", openNativeScreen(t, rt, conn, "/lists/sections", map[string]string{"selected": `["budget"]`}).Screen)

	customScreens := map[string]nativeui.Screen{
		"sections_with_empty.json": {Title: "With empty", List: &nativeui.List{
			Selection: &nativeui.Selection{Key: "selected", Selected: []string{"b"}},
			Sections: []nativeui.ListSection{
				{ID: "primary", Header: "Primary", Rows: []nativeui.Row{{ID: "a", Title: "First"}}},
				{ID: "empty", Header: "Empty"},
				{ID: "secondary", Header: "Secondary", Rows: []nativeui.Row{{ID: "b", Title: "Second"}, {ID: "c", Title: "Third", Disabled: true}}},
			},
		}},
		"sections_all_empty.json": {Title: "All empty", List: &nativeui.List{
			Empty:    "Nothing here\nAdd a task.",
			Sections: []nativeui.ListSection{{ID: "first", Header: "First"}, {ID: "second", Header: "Second"}},
		}},
		"sections_pruned.json": {Title: "Pruned", List: &nativeui.List{
			Selection: &nativeui.Selection{Key: "selected", Maximum: 2},
			Sections: []nativeui.ListSection{
				{ID: "todo", Header: "To do", Rows: []nativeui.Row{{ID: "agenda", Title: "Send agenda", Disabled: true}}},
				{ID: "done", Header: "Done", Rows: []nativeui.Row{{ID: "venue", Title: "Book venue"}}},
			},
		}},
	}
	for file, sc := range customScreens {
		rendered := renderNativeTestScreen(t, "/sections", sc)
		writeJSONFile(t, dataDir, file, &rendered)
	}
	reorderInit := openNativeScreen(t, rt, conn, "/lists/reorder", nil)
	writeJSONFile(t, dataDir, "reorder_initial.json", reorderInit.Screen)
	runNativeAction(t, rt, conn, reorderInit.Instance, 1, "move-pack-up", "move", map[string]string{"row": "pack", "moveBefore": "plan"}, true)
	writeJSONFile(t, dataDir, "reorder_after_pack_up.json", openNativeScreen(t, rt, conn, "/lists/reorder", nil).Screen)

	classes := compileAndroidJavac(t, androidFiles(
		androidStubs("json", "os", "views"),
		androidRenderSources(t, "SectionedLists.java", "JSON.java"),
		map[string]string{"dev/gofastr/nativeui/AndroidSectionedListFixture.java": readTestdata(t, "AndroidSectionedListFixture.java")},
	))
	for _, scenario := range []string{"sections", "reorder", "outside-focus", "refused-keyboard-focus"} {
		t.Run(scenario, func(t *testing.T) {
			runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidSectionedListFixture", dataDir, scenario)
		})
	}
	if t.Failed() {
		return
	}
	var emitted []struct {
		Action string            `json:"action"`
		Values map[string]string `json:"values"`
	}
	must(t, json.Unmarshal(mustRead(t, filepath.Join(dataDir, "emitted_reorders.json")), &emitted))
	if len(emitted) != 2 {
		t.Fatalf("emitted reorders = %+v, want 2", emitted)
	}
	wantOrder := []string{"pack", "plan", "meet", "archived"}
	for i, move := range emitted {
		frt, fconn := newGalleryAndroidSession(t, nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder)
		opened := openNativeScreen(t, frt, fconn, "/lists/reorder", nil)
		done := runNativeAction(t, frt, fconn, opened.Instance, 1, "java-reorder", move.Action, move.Values, true)
		if done.Response == nil || !strings.HasPrefix(done.Response.Announcement, "Moved ") {
			t.Fatalf("move %d complete: %+v", i, done)
		}
		reopened := openNativeScreen(t, frt, fconn, "/lists/reorder", nil)
		var ids []string
		for _, row := range reopened.Screen.List.Rows {
			ids = append(ids, row.ID)
		}
		if !slices.Equal(ids, wantOrder) {
			t.Fatalf("move %d order = %v, want %v", i, ids, wantOrder)
		}
	}
}

func TestAndroidRichTextActivityWiring(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	assertContainsAll(t, "hello", androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);"), `caps.put(RichText.CAPABILITY, "available");`)
	assertContainsAll(t, "lock", androidJavaSection(t, activity, "private void lockProtectedFrames()", "private void reopenLocked()"),
		"frame.richText.clear(frame.richTextView);frame.richTextView=null;")
	assertContainsAll(t, "update", androidJavaSection(t, activity, "void update() {", "void reconcileComponents()"),
		`screen.optJSONArray("richText")`, `richTextView.setAutoLinkMask(0);`, `richTextView.setLinksClickable(false);`,
		`richTextView.setTextIsSelectable(true);`, `identify(richTextView,RichText.VIEW_ID);`, `richText.bind(richTextView,rich);`, `richText.clear(richTextView);`)
}

func TestAndroidRichTextHelloDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "RichTextHelloChecks", "", `
    void verify(int n, boolean rt, boolean life, boolean ops) throws Exception {
        JSONObject acc = connect(avail("lifecycle/v1", RichText.CAPABILITY), Map.of("deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        JSONObject caps = acc.getJSONObject("capabilities");
        check(calls == n && caps.has(RichText.CAPABILITY) == rt && caps.has("lifecycle/v1") == life && acc.has("operations") == ops, "calls=" + calls + " acc=" + acc);
    }
    public static void main(String[] args) throws Exception {
        new RichTextHelloChecks().verify(1, true, true, true);
        new RichTextHelloChecks().rc(RichText.CAPABILITY).verify(2, false, true, true);
        new RichTextHelloChecks().rc("lifecycle/v1", RichText.CAPABILITY).verify(2, false, false, true);
        new RichTextHelloChecks().ro().rc("lifecycle/v1", RichText.CAPABILITY).verify(2, false, false, false);
    }`)
}

func TestAndroidRichTextRenderingAndRefresh(t *testing.T) {
	t.Parallel()
	rt, conn := newGalleryAndroidSession(t, nativeui.CapabilityRichText)
	opened := openNativeScreen(t, rt, conn, "/gallery/rich-text", nil)
	if len(opened.Screen.RichText) == 0 {
		t.Fatalf("open /gallery/rich-text empty: %+v", opened)
	}
	runNativeAction(t, rt, conn, opened.Instance, opened.Revision, "rich-text-update-1", "update", nil, false)
	refreshed := openNativeScreen(t, rt, conn, "/gallery/rich-text", nil)
	if !strings.Contains(refreshed.Screen.RichText.PlainText(), "Noon to 6 p.m.") {
		t.Fatalf("refreshed /gallery/rich-text unexpected: %+v", refreshed)
	}
	unicode := renderNativeTestScreen(t, "/", nativeui.Screen{Title: "Literal markup", RichText: nativeui.RichText{
		{Text: "{\\rtf1 <b>literal</b>}\n"}, {Text: "\U0001F600 Café ", Bold: true}, {Text: "hours", Bold: true}, {Text: " https://example.invalid"},
	}})
	maxSpans := renderNativeTestScreen(t, "/", nativeui.Screen{Title: "Max spans", RichText: slices.Repeat(nativeui.RichText{{Text: "é", Bold: true}}, 64)})

	dir := t.TempDir()
	runAndroidJavac(t, androidFiles(
		androidStubs("json", "os", "views"),
		androidRenderSources(t, "RichText.java"),
		map[string]string{"dev/gofastr/nativeui/AndroidRichTextFixture.java": readTestdata(t, "AndroidRichTextFixture.java")},
	), "dev.gofastr.nativeui.AndroidRichTextFixture",
		writeJSONFile(t, dir, "gallery_before.json", opened.Screen),
		writeJSONFile(t, dir, "gallery_after.json", refreshed.Screen),
		writeJSONFile(t, dir, "unicode_markup.json", unicode),
		writeJSONFile(t, dir, "max_spans.json", maxSpans),
	)
}

func TestAndroidWidgetLayoutAndWiring(t *testing.T) {
	t.Parallel()
	layout := readAndroidResource(t, "resources/layout/gofastr_widget.xml")
	wellFormed(t, "gofastr_widget.xml", layout)
	assertContainsAll(t, "gofastr_widget.xml", string(layout),
		`android:id="@android:id/content"`, `android:id="@android:id/text1"`, `android:id="@android:id/text2"`,
		`android:id="@+id/gofastr_widget_actions"`, `android:id="@+id/gofastr_widget_action_1"`,
		`android:id="@+id/gofastr_widget_action_2"`, `android:id="@+id/gofastr_widget_action_3"`, `android:visibility="gone"`)
	dec := xml.NewDecoder(bytes.NewReader(layout))
	supported := map[string]bool{"LinearLayout": true, "TextView": true, "Button": true}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if start, ok := tok.(xml.StartElement); ok && !supported[start.Name.Local] {
			t.Errorf("gofastr_widget.xml uses unsupported RemoteViews element %q", start.Name.Local)
		}
	}
	a := nativeApp(t).forAndroid(34)
	a.Widgets, a.URLScheme = true, "notes-demo"
	provider := renderAndroidTemplate(t, "templates/android/widget.xml.tmpl", a)
	wellFormed(t, "widget.xml.tmpl", provider)
	assertContainsAll(t, "widget.xml.tmpl", string(provider), `android:initialLayout="@layout/gofastr_widget"`)
	assertContainsAll(t, "GofastrActivity.java", readAndroidSource(t, "GofastrActivity.java"),
		`caps.put("widgets/v1", widgetsEnabled() ? "available" : "unavailable");`,
		`caps.put("widget-actions/v1", widgetsEnabled() ? "available" : "unavailable");`,
		`if (omitUnknownCapability(hello, "widget-actions/v1", message)) continue;`, `advertised.remove("widget-actions/v1");`)
	assertContainsAll(t, "Services.java", readAndroidSource(t, "Services.java"),
		`if(!host.widgetsEnabled()){finish(outcome("unsupported","Widgets are disabled."));return;}`)
}

func TestAndroidWidgetActionEntryValidatesTokens(t *testing.T) {
	t.Parallel()
	routeFrom := androidJavaSection(t, readAndroidSource(t, "GofastrActivity.java"), "    private String routeFrom(Intent intent)", "    private String localRoute(String route)")
	ordinaryView := strings.Index(routeFrom, `if(!Intent.ACTION_VIEW.equals(intent.getAction()))`)
	for _, check := range []string{
		`if(intent.hasExtra(HomeWidget.ACTION_ID_EXTRA)) return "";`,
		`if(HomeWidget.OPEN_ACTION.equals(intent.getAction())) return widgetsEnabled() ? HomeWidget.actionRoute(this, intent) : "";`,
	} {
		if index := strings.Index(routeFrom, check); index < 0 || ordinaryView < index {
			t.Errorf("widget admission must run before ordinary links: missing or misplaced %s", check)
		}
	}
}

func TestAndroidWidgetActionsJVMFixture(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	routeFrom := androidJavaSection(t, activity, "    private String routeFrom(Intent intent)", "    @Override protected void onDestroy()")
	coldRoute := androidJavaSection(t, activity, "        pendingRoute = launchRoute(state)", "        lifecycle.execute(() -> {")
	warmRoute := androidJavaSection(t, activity, "    @Override protected void onNewIntent(Intent intent)", "    private void captureIncomingShare(")
	connect := androidJavaSection(t, activity, "    private JSONObject connect(", "    private JSONObject request(")

	files := androidFiles(
		androidStubs("json", "os", "util", "r", "content-base", "views"),
		androidRenderSources(t, "HomeWidget.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/AndroidWidgetActionsFixture.java": readTestdata(t, "AndroidWidgetActionsFixture.java"),
			"dev/gofastr/nativeui/ActivityRouteHarness.java": `package dev.gofastr.nativeui;
import android.content.*; import android.os.Bundle; import java.util.*;
final class WebLinks { static String route(String v, List<String> h) { return ""; } }
final class QuickActions { static final String OPEN_ACTION = "dev.gofastr.nativeui.OPEN_QUICK_ACTION"; static String actionRoute(Context c, Intent i) { return ""; } }
class ActivityRouteBase extends Context {
    private final Context app;
    ActivityRouteBase(Context app, String scheme) { super(app.getPackageName(), scheme); this.app = app; }
    @Override public SharedPreferences getSharedPreferences(String n, int m) { return app.getSharedPreferences(n, m); }
    protected void onNewIntent(Intent i) {}
}
final class ActivityRouteHarness extends ActivityRouteBase {
    private final String scheme; private final boolean widgets;
    private Intent intent; private String pendingRoute, navigatedRoute;
    private final Object current = new Object();
    private final RouteServices services = new RouteServices();
    private static class RouteServices { boolean isOAuthCallback(Intent i) { return false; } }
    ActivityRouteHarness(Context c, String s, boolean w) { super(c, s); scheme = s; widgets = w; }
    protected String urlScheme() { return scheme; }
    protected boolean widgetsEnabled() { return widgets; }
    protected List<String> appLinkHosts() { return Collections.emptyList(); }
    protected boolean incomingSharesEnabled() { return false; }
    private String reminderRoute(Intent i) { throw new AssertionError("unexpected reminder"); }
    private Intent getIntent() { return intent; }
    private void setIntent(Intent i) { intent = i; }
    private void navigate(String r) { navigatedRoute = r; }
    private void captureIncomingShare(Intent i, Bundle s) {}
    String coldLaunchRoute(Intent i) { setIntent(i); Bundle state = null; ` + coldRoute + ` return pendingRoute; }
    String warmLaunchRoute(Intent i) { navigatedRoute = ""; onNewIntent(i); return navigatedRoute; }
` + warmRoute + routeFrom + "\n}\n",
			"dev/gofastr/nativeui/WidgetConnectHarness.java": `package dev.gofastr.nativeui;
import org.json.*; import java.util.*;
final class WidgetConnectHarness {
` + androidConnectCapabilities + `
    private final int mode; int attempts;
    WidgetConnectHarness(int m) { mode = m; }
    JSONObject command(JSONObject req) throws Exception {
        attempts++; JSONObject hello = req.getJSONObject("hello");
        if (mode == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (mode == 1 && caps.has("widget-actions/v1")) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"widget-actions/v1\""));
        if (mode == 2 && caps.has("lifecycle/v1")) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        return hello;
    }
    static void verifyDowngrades() throws Exception {
        Map<String, String> caps = new LinkedHashMap<>(Map.of("widgets/v1", "available", "widget-actions/v1", "available", "lifecycle/v1", "available"));
        Map<String, List<String>> ops = Map.of("deviceinfo/v1", List.of("info", "battery", "observe-battery"));
        WidgetConnectHarness h1 = new WidgetConnectHarness(1); JSONObject c1 = h1.connect(caps, ops).getJSONObject("capabilities");
        AndroidWidgetActionsFixture.check(h1.attempts == 2 && "available".equals(c1.optString("widgets/v1")) && !c1.has("widget-actions/v1"), "mode1: " + c1);
        WidgetConnectHarness h2 = new WidgetConnectHarness(2); JSONObject c2 = h2.connect(caps, ops).getJSONObject("capabilities");
        AndroidWidgetActionsFixture.check(h2.attempts == 2 && "available".equals(c2.optString("widgets/v1")) && !c2.has("widget-actions/v1") && !c2.has("lifecycle/v1"), "mode2: " + c2);
        WidgetConnectHarness h0 = new WidgetConnectHarness(0); JSONObject a0 = h0.connect(caps, ops), c0 = a0.getJSONObject("capabilities");
        AndroidWidgetActionsFixture.check(h0.attempts == 2 && "available".equals(c0.optString("widgets/v1")) && !c0.has("widget-actions/v1") && !a0.has("operations"), "mode0: " + a0);
    }
` + connect + "\n}\n",
			"android/net/Uri.java": `package android.net;
import java.io.ByteArrayOutputStream; import java.nio.charset.StandardCharsets;
public class Uri {
    private final String raw, scheme, authority, encodedPath, encodedQuery, fragment;
    private Uri(String r, String s, String a, String p, String q, String f) { raw=r; scheme=s; authority=a; encodedPath=p; encodedQuery=q; fragment=f; }
    public static Uri parse(String value) {
        String s = value, frag = null, scheme = null, query = null, auth = null, path = null;
        int h = s.indexOf('#'); if (h >= 0) { frag = s.substring(h + 1); s = s.substring(0, h); }
        int c = s.indexOf(':'); if (c > 0) { scheme = s.substring(0, c); s = s.substring(c + 1); }
        int q = s.indexOf('?'); if (q >= 0) { query = s.substring(q + 1); s = s.substring(0, q); }
        if (s.startsWith("//")) { String r = s.substring(2); int sl = r.indexOf('/'); auth = sl >= 0 ? r.substring(0, sl) : r; path = sl >= 0 ? r.substring(sl) : ""; }
        else if (s.startsWith("/")) path = s;
        return new Uri(value, scheme, auth, path, query, frag);
    }
    public static String decode(String v) {
        if (v == null) return null;
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        for (int i = 0; i < v.length(); i++) {
            char c = v.charAt(i);
            if (c == '%' && i + 2 < v.length()) {
                int hi = Character.digit(v.charAt(i+1), 16), lo = Character.digit(v.charAt(i+2), 16);
                if (hi >= 0 && lo >= 0) { out.write((hi << 4) | lo); i += 2; continue; }
            }
            byte[] b = String.valueOf(c).getBytes(StandardCharsets.UTF_8); out.write(b, 0, b.length);
        }
        return new String(out.toByteArray(), StandardCharsets.UTF_8);
    }
    public String getScheme() { return scheme; } public String getAuthority() { return authority; } public String getHost() { return authority; }
    public String getEncodedPath() { return encodedPath; } public String getEncodedQuery() { return encodedQuery; } public String getFragment() { return fragment; }
    @Override public String toString() { return raw; }
}`,
			"android/content/Intent.java": `package android.content;
import android.net.Uri; import java.util.*;
public class Intent {
    public static final String ACTION_MAIN = "android.intent.action.MAIN", ACTION_VIEW = "android.intent.action.VIEW";
    public static final int FLAG_ACTIVITY_NEW_TASK = 0x10000000, FLAG_ACTIVITY_SINGLE_TOP = 0x20000000,
        FLAG_ACTIVITY_CLEAR_TOP = 0x04000000, FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY = 0x00100000;
    private String action; private Uri data; private ComponentName component; private int flags;
    private final Map<String, Object> extras = new HashMap<>();
    public Intent() {} public Intent(String a) { action = a; } public Intent(String a, Uri d) { action = a; data = d; }
    public Intent(Intent o) { action=o.action; data=o.data; component=o.component; flags=o.flags; extras.putAll(o.extras); }
    public Intent setAction(String a) { action = a; return this; } public String getAction() { return action; }
    public Intent setData(Uri d) { data = d; return this; } public Uri getData() { return data; }
    public Intent setComponent(ComponentName c) { component = c; return this; } public ComponentName getComponent() { return component; }
    public Intent setFlags(int f) { flags = f; return this; } public int getFlags() { return flags; }
    public Intent putExtra(String k, String v) { extras.put(k, v); return this; }
    public boolean hasExtra(String k) { return extras.containsKey(k); }
    public String getStringExtra(String k) { Object v = extras.get(k); return v instanceof String ? (String) v : null; }
    public boolean getBooleanExtra(String k, boolean fb) { Object v = extras.get(k); return v instanceof Boolean ? (Boolean) v : fb; }
    @Override public String toString() { return "Intent{action=" + action + ", data=" + data + ", component=" + component + ", extras=" + extras + "}"; }
}`,
			"android/app/PendingIntent.java": `package android.app;
import android.content.*;
public class PendingIntent {
    public static final int FLAG_UPDATE_CURRENT = 1 << 27, FLAG_IMMUTABLE = 1 << 26;
    public final int requestCode, flags; public final Intent intent;
    private PendingIntent(int r, Intent i, int f) { requestCode = r; intent = new Intent(i); flags = f; }
    public static PendingIntent getActivity(Context c, int r, Intent i, int f) { return new PendingIntent(r, i, f); }
}`,
			"android/content/pm/PackageManager.java": `package android.content.pm;
import android.content.*;
public class PackageManager {
    public static final int GET_META_DATA = 0x80;
    public final ApplicationInfo appInfo = new ApplicationInfo(); public String packageName;
    public PackageManager(String pkg, String scheme) { packageName = pkg; appInfo.metaData.putString("dev.gofastr.nativeui.widgetScheme", scheme); }
    public ApplicationInfo getApplicationInfo(String pkg, int f) { return appInfo; }
    public ActivityInfo getReceiverInfo(ComponentName c, int f) { return new ActivityInfo(); }
    public Intent getLaunchIntentForPackage(String pkg) { return new Intent(Intent.ACTION_MAIN).setComponent(new ComponentName(pkg, pkg + ".MainActivity")); }
}`,
			"android/content/Context.java": `package android.content;
import android.content.pm.*; import android.content.res.Resources;
public class Context {
    public static final int MODE_PRIVATE = 0;
    private final String packageName; public final SharedPreferences prefs = new SharedPreferences();
    public final PackageManager pm; public final Resources resources = new Resources();
    public Context(String pkg, String scheme) { packageName = pkg; pm = new PackageManager(pkg, scheme); }
    public Context getApplicationContext() { return this; }
    public String getPackageName() { return packageName; }
    public SharedPreferences getSharedPreferences(String n, int m) { return prefs; }
    public PackageManager getPackageManager() { return pm; }
    public ApplicationInfo getApplicationInfo() { return pm.appInfo; }
    public Resources getResources() { return resources; }
}`,
			"android/widget/RemoteViews.java": `package android.widget;
import android.app.PendingIntent; import android.view.View; import java.util.*;
public class RemoteViews {
    public final String packageName; public final int layoutId;
    public final Map<Integer, String> texts = new HashMap<>(), descriptions = new HashMap<>();
    public final Map<Integer, Integer> visibilities = new HashMap<>(), textColors = new HashMap<>();
    public final Map<Integer, PendingIntent> clicks = new HashMap<>();
    public RemoteViews(String pkg, int id) { packageName = pkg; layoutId = id; }
    public void setTextViewText(int id, CharSequence t) { texts.put(id, t == null ? null : t.toString()); }
    public void setContentDescription(int id, CharSequence d) { descriptions.put(id, d == null ? null : d.toString()); }
    public void setViewVisibility(int id, int v) { visibilities.put(id, v); }
    public int visibility(int id) { return visibilities.getOrDefault(id, View.GONE); }
    public void setOnClickPendingIntent(int id, PendingIntent pi) { clicks.put(id, pi); }
    public void setTextColor(int id, int c) { textColors.put(id, c); }
    public void setInt(int id, String m, int v) {} public void setBoolean(int id, String m, boolean v) {}
}`,
			"android/appwidget/AppWidgetManager.java": `package android.appwidget;
import android.content.*; import android.os.Bundle; import android.widget.RemoteViews; import java.util.*;
public class AppWidgetManager {
    public static final String OPTION_APPWIDGET_MIN_HEIGHT = "appWidgetMinHeight";
    private static final Map<Context, AppWidgetManager> INST = new WeakHashMap<>();
    public int[] widgetIds = new int[0]; public final Map<Integer, RemoteViews> lastViews = new HashMap<>();
    public static synchronized AppWidgetManager getInstance(Context c) { return INST.computeIfAbsent(c.getApplicationContext(), k -> new AppWidgetManager()); }
    public int[] getAppWidgetIds(ComponentName p) { return widgetIds; }
    public Bundle getAppWidgetOptions(int id) { return new Bundle(); }
    public void updateAppWidget(int id, RemoteViews v) { lastViews.put(id, v); }
}`,
			"android/appwidget/AppWidgetProvider.java": `package android.appwidget;
import android.content.Context; import android.os.Bundle;
public class AppWidgetProvider {
    public void onUpdate(Context c, AppWidgetManager m, int[] ids) {}
    public void onAppWidgetOptionsChanged(Context c, AppWidgetManager m, int id, Bundle o) {}
}`,
		},
	)
	runAndroidJavac(t, files, "dev.gofastr.nativeui.AndroidWidgetActionsFixture")
}
