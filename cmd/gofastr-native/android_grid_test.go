package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidGridActivityWiring(t *testing.T) {
	raw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(raw)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	if !strings.Contains(hello, `caps.put(Grids.CAPABILITY, "available");`) {
		t.Fatal("GofastrActivity must advertise Grids.CAPABILITY in hello")
	}
	connect := androidJavaSection(t, activity, "private JSONObject connect(", "private JSONObject request(")
	for _, want := range []string{
		`omitUnknownCapability(hello, Grids.CAPABILITY, message)`,
		`advertised.remove(Grids.CAPABILITY);`,
	} {
		if !strings.Contains(connect, want) {
			t.Errorf("connect() missing legacy-hello downgrade %q", want)
		}
	}
	update := androidJavaSection(t, activity, "void update() {", "private boolean componentsVisible;")
	if !strings.Contains(update, `list.optJSONObject("grid")!=null`) || !strings.Contains(update, `Grids.render(gridHost(),rows,list,values,selectionMode,gridState);`) {
		t.Fatal("Frame.update() must route grid lists to Grids.render")
	}
	gating := androidJavaSection(t, activity, "private boolean interactionsAllowed(Frame f)", "private void action(")
	for _, guard := range []string{"!destroyed", "f == current", "!f.retired", "!f.busy", "!f.settling", "!f.uncertain", "!navigationPending", "presentation == null", "!services.busy()"} {
		if !strings.Contains(gating, guard) {
			t.Errorf("interactionsAllowed missing guard %q", guard)
		}
	}
}

func TestAndroidGridConnectLegacyHelloDowngrade(t *testing.T) {
	raw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(raw), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "GridLegacyHelloChecks", `
import java.util.*;

class GridLegacyHelloChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class Grids { static final String CAPABILITY = "grid/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { return (String) get(key); }
    }
    static class JSONArray extends ArrayList<String> {
        JSONArray(List<String> values) { super(values); }
    }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
            return result;
        }
    }

    final int mode; // 0 = reject operations ("invalid command"), 1 = reject grid/v1, 2 = accept all
    int calls;
    GridLegacyHelloChecks(int mode) { this.mode = mode; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (mode == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (mode < 2 && caps.has(Grids.CAPABILITY)) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"" + Grids.CAPABILITY + "\""));
        }
        return hello;
    }

    void verify(int wantCalls, boolean wantGrid, boolean wantOperations) throws Exception {
        JSONObject accepted = connect(
            Map.of("navigation/v1", "available", "editor/v1", "available", Grids.CAPABILITY, "available"),
            Map.of("keep-awake/v1", List.of("set")));
        JSONObject caps = accepted.getJSONObject("capabilities");
        boolean hasOps = accepted.has("operations");
        if (calls != wantCalls || caps.has(Grids.CAPABILITY) != wantGrid || hasOps != wantOperations) {
            throw new AssertionError("mode " + mode + ": calls=" + calls + " caps=" + caps + " hasOps=" + hasOps);
        }
    }

    public static void main(String[] args) throws Exception {
        new GridLegacyHelloChecks(2).verify(1, true, true);
        new GridLegacyHelloChecks(1).verify(2, false, true);
        new GridLegacyHelloChecks(0).verify(2, false, false);
    }
    `+connect+"\n}")
}

func TestAndroidGridRendererBehavior(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	// Open the real Gallery grid screen through nativeui.NewRuntime as Android with grid/v1.
	galleryApp, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(galleryApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(t.Context(), nativeui.Command{
		Version: 1,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "android",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilityGrid:       nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("gallery hello failed: %+v", hello.Error)
	}
	opened := rt.Handle(t.Context(), nativeui.Command{
		Version:    1,
		Kind:       "open",
		Connection: hello.Connection,
		Route:      "/lists/grid",
	})
	if opened.Error != nil || opened.Screen == nil || opened.Screen.List == nil || opened.Screen.List.Grid == nil {
		t.Fatalf("gallery /lists/grid did not open as a grid: %+v", opened)
	}
	// Run Gallery's Reverse order action and reopen to capture genuine reversed Go wire JSON.
	act := rt.Handle(t.Context(), nativeui.Command{
		Version:    1,
		Kind:       "action",
		Connection: hello.Connection,
		Instance:   opened.Instance,
		RequestID:  "req-reverse-1",
		Action:     "reverse",
		Values:     opened.Screen.Values,
	})
	if act.Error != nil {
		t.Fatalf("gallery reverse action failed: %+v", act.Error)
	}
	reversed := rt.Handle(t.Context(), nativeui.Command{
		Version:    1,
		Kind:       "open",
		Connection: hello.Connection,
		Route:      "/lists/grid",
	})
	if reversed.Error != nil || reversed.Screen == nil || reversed.Screen.List == nil || reversed.Screen.List.Grid == nil {
		t.Fatalf("gallery /lists/grid reversed reopen failed: %+v", reversed)
	}

	// Build real Go-marshaled screens for single-select/badges, pruning, empty state, and 128-tile cap.
	singleSelectScreen := renderNativeGridScreen(t, nativeui.Screen{
		Title: "Catalog",
		List: &nativeui.List{
			Grid:      &nativeui.GridLayout{Columns: 3},
			Header:    "Catalog Header",
			Footer:    "Catalog Footer",
			Selection: &nativeui.Selection{Key: "selected", Maximum: 1},
			Rows: []nativeui.Row{
				{ID: "a", Title: "Alpha", Subtitle: "First detail", Metadata: "#1", Icon: nativeui.IconPhoto, Destination: "/item/a"},
				{ID: "b", Title: "Beta", Subtitle: "Second detail", Metadata: "#2", Icon: nativeui.IconFile, Destination: "/item/b"},
				{ID: "c", Title: "Gamma", Subtitle: "Unavailable item", Disabled: true},
			},
		},
	})
	prunedScreen := renderNativeGridScreen(t, nativeui.Screen{
		Title: "Catalog",
		List: &nativeui.List{
			Grid:      &nativeui.GridLayout{Columns: 3},
			Selection: &nativeui.Selection{Key: "selected", Maximum: 3},
			Rows: []nativeui.Row{
				{ID: "b", Title: "Beta", Subtitle: "Now unavailable", Disabled: true},
				{ID: "c", Title: "Gamma", Subtitle: "Available", Destination: "/item/c"},
			},
		},
	})
	emptyScreen := renderNativeGridScreen(t, nativeui.Screen{
		Title: "Empty Grid",
		List: &nativeui.List{
			Grid:      &nativeui.GridLayout{Columns: 2},
			Empty:     "No tiles yet.\nAdjust filters to see items.",
			Selection: &nativeui.Selection{Key: "selected", Maximum: 2},
			Rows:      []nativeui.Row{},
		},
	})
	defaultMaxSpec := nativeui.Screen{
		Route: "/grid",
		Title: "Default Maximum",
		List: &nativeui.List{
			Grid:      &nativeui.GridLayout{Columns: 2},
			Selection: &nativeui.Selection{Key: "selected"}, // Maximum == 0 (unset; omitted in JSON, defaults to 200)
			Rows: []nativeui.Row{
				{ID: "x", Title: "X-ray", Destination: "/item/x"},
				{ID: "y", Title: "Yankee", Destination: "/item/y"},
				{ID: "z", Title: "Zulu", Destination: "/item/z"},
			},
		},
	}
	// Validate the spec through nativeui.App.Render, then marshal the Go Screen struct
	// with Selection.Maximum == 0 (omitted in wire JSON) to exercise Grids.effectiveSelectionMaximum.
	_ = renderNativeGridScreen(t, defaultMaxSpec)
	defaultMaxScreen := defaultMaxSpec
	// Construct a 130-item JSON payload (2 beyond nativeui's 128 limit) to verify renderer-side bounding too.
	cappedRows := make([]map[string]any, 130)
	for i := range cappedRows {
		cappedRows[i] = map[string]any{"id": fmt.Sprintf("t%d", i), "title": fmt.Sprintf("Tile %d", i)}
	}
	cappedBytes, err := json.Marshal(map[string]any{
		"route": "/capped",
		"title": "Capped",
		"list": map[string]any{
			"grid": map[string]any{"columns": 6},
			"rows": cappedRows,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	writeJSON := func(name string, payload any) string {
		t.Helper()
		var data []byte
		if raw, ok := payload.([]byte); ok {
			data = raw
		} else {
			var err error
			data, err = json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	jsonArgs := []string{
		writeJSON("gallery_initial.json", opened.Screen),
		writeJSON("gallery_reversed.json", reversed.Screen),
		writeJSON("single_select.json", singleSelectScreen),
		writeJSON("pruned.json", prunedScreen),
		writeJSON("empty.json", emptyScreen),
		writeJSON("capped.json", cappedBytes),
		writeJSON("default_max.json", defaultMaxScreen),
	}

	// Compile unmodified render/android/Grids.java and JSON.java against Android view stubs + fixture.
	sources := map[string]string{}
	for _, name := range []string{"Grids.java", "JSON.java"} {
		data, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(data)
	}
	fixtureBytes, err := os.ReadFile(filepath.Join("testdata", "AndroidGridFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	sources["AndroidGridFixture.java"] = string(fixtureBytes)
	for name, src := range androidGridViewStubs {
		sources[name] = src
	}

	compileArgs := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir}
	for name, src := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		compileArgs = append(compileArgs, path)
	}
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android grid fixture: %v\n%s", err, output)
	}
	runFixture := func(t *testing.T, args ...string) {
		t.Helper()
		runArgs := append([]string{"-cp", dir, "dev.gofastr.nativeui.AndroidGridFixture"}, args...)
		if output, err := exec.Command(java, runArgs...).CombinedOutput(); err != nil {
			t.Fatalf("Android grid fixture failed: %v\n%s", err, output)
		}
	}
	t.Run("render_and_interact", func(t *testing.T) {
		runFixture(t, jsonArgs...)
	})
	t.Run("queued_reflow_uses_latest_width", func(t *testing.T) {
		runFixture(t, "queued-reflow", jsonArgs[0])
	})
}

func TestAndroidGridActivityGating(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	raw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(raw)
	interactionsAllowed := androidJavaSection(t, activity, "    private boolean interactionsAllowed(Frame f)", "    private void action(")
	selectButtonStmt := androidJavaSection(t, activity, `                if(list.has("selection"))tools.addView(button("Select"`, `                if(list.optBoolean("refreshable"))`)
	gridUpdateBranch := androidJavaSection(t, activity, `            if(list!=null && list.optJSONObject("grid")!=null) {`, `            } else {`)

	pagedGridScreen := renderNativeGridScreen(t, nativeui.Screen{
		Title: "Paged Grid",
		List: &nativeui.List{
			Grid:      &nativeui.GridLayout{Columns: 2},
			Selection: &nativeui.Selection{Key: "selected", Maximum: 2},
			Paging:    &nativeui.Paging{Key: "cursor", Next: "page-2", Label: "Load more"},
			Rows: []nativeui.Row{
				{ID: "p1", Title: "Page One", Destination: "/item/p1"},
				{ID: "p2", Title: "Page Two", Destination: "/item/p2"},
			},
		},
	})
	screenBytes, err := json.Marshal(pagedGridScreen)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	screenPath := filepath.Join(dir, "paged_grid.json")
	if err := os.WriteFile(screenPath, screenBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	sources := map[string]string{}
	for _, name := range []string{"Grids.java", "JSON.java"} {
		data, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(data)
	}
	for name, src := range androidGridViewStubs {
		sources[name] = src
	}
	sources["GridActivityGatingChecks.java"] = `package dev.gofastr.nativeui;

import android.content.Context;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.TextView;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.*;

public final class GridActivityGatingChecks {
    static final class ServicesStub {
        boolean isBusy;
        boolean busy() { return isBusy; }
    }

    final Context ctx = new Context();
    final ServicesStub services = new ServicesStub();
    boolean destroyed;
    boolean navigationPending;
    Object presentation;
    Frame current;
    final List<String> navigated = new ArrayList<>();
    int refreshCalls;

    void navigate(String route) { navigated.add(route); }
    void refresh(Frame f) { refreshCalls++; }
    Button button(String label, String viewId, View.OnClickListener listener) {
        Button b = new Button(ctx);
        b.setText(label);
        b.setTag(viewId);
        b.setOnClickListener(listener);
        return b;
    }

` + interactionsAllowed + `

    final class Frame {
        JSONObject screen;
        Map<String, String> values = new LinkedHashMap<>();
        long revision;
        boolean busy, settling, uncertain, selectionMode, retired;
        final LinearLayout tools = new LinearLayout(ctx);
        final LinearLayout rows = new LinearLayout(ctx);
        final Grids.State gridState = new Grids.State();
        int updateCalls;

        private Grids.Host gridHost() {
            return new Grids.Host() {
                @Override public Context context() { return ctx; }
                @Override public int dp(int value) { return value * 2; }
                @Override public float density() { return 2f; }
                @Override public int availableWidthPx() { return 1200; }
                @Override public boolean interactionsAllowed() { return GridActivityGatingChecks.this.interactionsAllowed(Frame.this); }
                @Override public void post(Runnable work) { work.run(); }
                @Override public void onSelectionChanged() { revision++; }
                @Override public void status(String message) {}
                @Override public void navigate(String destination) { GridActivityGatingChecks.this.navigate(destination); }
                @Override public void identify(View view, String id) { view.setTag(id); }
                @Override public void styleHeader(TextView view) {}
                @Override public void styleFooter(TextView view) {}
                @Override public void styleEmptyContainer(LinearLayout container) {}
                @Override public void styleEmptyTitle(TextView view) {}
                @Override public void styleEmptyHint(TextView view) {}
                @Override public void styleTile(LinearLayout tile, boolean selected, boolean disabled) {}
                @Override public void styleTitle(TextView view, boolean disabled) {}
                @Override public void styleSubtitle(TextView view, boolean disabled) {}
                @Override public void styleMetadata(TextView view, boolean disabled) {}
                @Override public void styleCheckBox(CheckBox box) {}
                @Override public void styleIcon(TextView view, String iconName, boolean disabled) {}
            };
        }

        void buildTools() {
            JSONObject list = screen.optJSONObject("list");
` + selectButtonStmt + `
        }

        void update() {
            updateCalls++;
            JSONObject list = screen.optJSONObject("list");
` + gridUpdateBranch + `
            }
        }
    }

    private static View findByTag(View root, String tag) {
        if (tag.equals(root.getTag())) return root;
        if (root instanceof ViewGroup) {
            ViewGroup g = (ViewGroup) root;
            for (int i = 0; i < g.getChildCount(); i++) {
                View found = findByTag(g.getChildAt(i), tag);
                if (found != null) return found;
            }
        }
        return null;
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private void assertBlocked(Frame f, String reason) {
        check(!interactionsAllowed(f), reason + ": interactionsAllowed must be false");

        Button selectBtn = (Button) findByTag(f.tools, "native.select");
        Button pagingBtn = (Button) findByTag(f.rows, "native.paging");
        View tileP1 = findByTag(f.rows, "native.grid.tile.p1");
        CheckBox checkP1 = (CheckBox) findByTag(f.rows, "native.grid.select.p1");
        check(selectBtn != null && pagingBtn != null && tileP1 != null && checkP1 != null, reason + ": missing controls");

        boolean modeBefore = f.selectionMode;
        String labelBefore = selectBtn.getText();
        long revBefore = f.revision;
        int updatesBefore = f.updateCalls;
        int refreshesBefore = refreshCalls;
        int navBefore = navigated.size();
        String selectedBefore = f.values.get("selected");
        String cursorBefore = f.values.get("cursor");

        selectBtn.performClick();
        check(f.selectionMode == modeBefore && labelBefore.equals(selectBtn.getText())
                && f.revision == revBefore && f.updateCalls == updatesBefore,
                reason + ": Select button was not blocked");

        pagingBtn.performClick();
        check(Objects.equals(f.values.get("cursor"), cursorBefore)
                && f.revision == revBefore && refreshCalls == refreshesBefore,
                reason + ": paging button was not blocked");

        tileP1.performClick();
        check(navigated.size() == navBefore && Objects.equals(f.values.get("selected"), selectedBefore)
                && f.revision == revBefore,
                reason + ": grid tile tap was not blocked");

        checkP1.performClick();
        check(!checkP1.isChecked() && Objects.equals(f.values.get("selected"), selectedBefore)
                && f.revision == revBefore,
                reason + ": grid checkbox toggle was not blocked");
    }

    public static void main(String[] args) throws Exception {
        JSONObject screen = new JSONObject(Files.readString(Path.of(args[0]), StandardCharsets.UTF_8));
        GridActivityGatingChecks host = new GridActivityGatingChecks();
        Frame f = host.new Frame();
        f.screen = screen;
        f.values = JSON.values(screen.optJSONObject("values"));
        host.current = f;
        f.buildTools();
        f.update();

        // Allowed baseline: interactionsAllowed is true, Select/paging/tile/checkbox all work.
        check(host.interactionsAllowed(f), "baseline interactionsAllowed must be true");
        Button selectBtn = (Button) findByTag(f.tools, "native.select");
        selectBtn.performClick();
        check(f.selectionMode && "Done".equals(selectBtn.getText()), "Select button must enter selectionMode");
        findByTag(f.rows, "native.grid.tile.p1").performClick();
        check("[\"p1\"]".equals(f.values.get("selected")), "selectionMode tile tap must select p1");
        selectBtn.performClick();
        check(!f.selectionMode && "Select".equals(selectBtn.getText()) && "[]".equals(f.values.get("selected")),
                "Done button must exit selectionMode and clear selection");

        findByTag(f.rows, "native.grid.tile.p1").performClick();
        check(host.navigated.equals(List.of("/item/p1")), "tile tap must navigate when allowed");

        findByTag(f.rows, "native.paging").performClick();
        check("page-2".equals(f.values.get("cursor")) && host.refreshCalls == 1,
                "paging button must set cursor and refresh when allowed");
        f.values.remove("cursor");

        // Exercise every single blocking condition in interactionsAllowed(Frame).
        host.destroyed = true;
        host.assertBlocked(f, "destroyed");
        host.destroyed = false;

        Frame other = host.new Frame();
        host.current = other;
        host.assertBlocked(f, "non-current frame");
        host.current = f;

        f.retired = true;
        host.assertBlocked(f, "retired");
        f.retired = false;

        f.busy = true;
        host.assertBlocked(f, "busy");
        f.busy = false;

        f.settling = true;
        host.assertBlocked(f, "settling");
        f.settling = false;

        f.uncertain = true;
        host.assertBlocked(f, "uncertain");
        f.uncertain = false;

        host.navigationPending = true;
        host.assertBlocked(f, "navigationPending");
        host.navigationPending = false;

        host.presentation = new Object();
        host.assertBlocked(f, "modal presentation");
        host.presentation = null;

        host.services.isBusy = true;
        host.assertBlocked(f, "services.busy()");
        host.services.isBusy = false;

        check(host.interactionsAllowed(f), "interactionsAllowed must recover when all flags clear");
    }
}
`

	compileArgs := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir}
	for name, src := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		compileArgs = append(compileArgs, path)
	}
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android grid activity gating checks: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.GridActivityGatingChecks", screenPath).CombinedOutput(); err != nil {
		t.Fatalf("Android grid activity gating checks failed: %v\n%s", err, output)
	}
}

func renderNativeGridScreen(t *testing.T, screen nativeui.Screen) nativeui.Screen {
	t.Helper()
	app, err := nativeui.New("/grid",
		nativeui.Route{
			Path: "/grid",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return screen, nil
			},
		},
		nativeui.Route{
			Path: "/item/{id}",
			Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: req.Params["id"], Text: "Detail"}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := app.Render(t.Context(), "/grid", nil)
	if err != nil {
		t.Fatal(err)
	}
	return rendered
}

var androidGridViewStubs = map[string]string{
	"Context.java": `package android.content;
public class Context {}`,
	"Typeface.java": `package android.graphics;
public class Typeface {
    public static final int NORMAL = 0;
    public static final int BOLD = 1;
    public static Typeface create(String family, int style) { return new Typeface(); }
}`,
	"TextUtils.java": `package android.text;
public class TextUtils {
    public enum TruncateAt { END }
}`,
	"Gravity.java": `package android.view;
public class Gravity {
    public static final int CENTER = 17;
    public static final int CENTER_VERTICAL = 16;
}`,
	"View.java": `package android.view;
import android.content.Context;
import java.util.ArrayList;
import java.util.List;

public class View {
    public static final int IMPORTANT_FOR_ACCESSIBILITY_NO = 2;
    public static final int IMPORTANT_FOR_ACCESSIBILITY_YES = 1;

    public interface OnClickListener { void onClick(View v); }
    public interface OnFocusChangeListener { void onFocusChange(View v, boolean hasFocus); }
    public interface OnLayoutChangeListener {
        void onLayoutChange(View v, int left, int top, int right, int bottom,
                            int oldLeft, int oldTop, int oldRight, int oldBottom);
    }

    ViewGroup parent;
    private ViewGroup.LayoutParams layoutParams;
    private Object tag;
    private CharSequence contentDescription;
    private boolean enabled = true;
    private boolean clickable;
    private boolean focusable;
    private boolean selected;
    private boolean focused;
    private int width;
    private int minHeight;
    private float alpha = 1f;
    private int importantForAccessibility;
    private OnClickListener clickListener;
    private OnFocusChangeListener focusListener;
    private final List<OnLayoutChangeListener> layoutListeners = new ArrayList<>();

    public View(Context context) {}

    public ViewGroup.LayoutParams getLayoutParams() { return layoutParams; }
    public void setLayoutParams(ViewGroup.LayoutParams params) { layoutParams = params; }
    public Object getTag() { return tag; }
    public void setTag(Object value) { tag = value; }
    public CharSequence getContentDescription() { return contentDescription; }
    public void setContentDescription(CharSequence desc) { contentDescription = desc; }
    public boolean isEnabled() { return enabled; }
    public void setEnabled(boolean value) { enabled = value; }
    public boolean isClickable() { return clickable; }
    public void setClickable(boolean value) { clickable = value; }
    public boolean isFocusable() { return focusable; }
    public void setFocusable(boolean value) { focusable = value; }
    public boolean isSelected() { return selected; }
    public void setSelected(boolean value) { selected = value; }
    public boolean isFocused() { return focused; }
    public int getWidth() { return width; }
    public void setMinimumHeight(int h) { minHeight = h; }
    public void setPadding(int l, int t, int r, int b) {}
    public void setAlpha(float value) { alpha = value; }
    public void setImportantForAccessibility(int mode) { importantForAccessibility = mode; }
    public void setOnClickListener(OnClickListener l) { clickListener = l; clickable = l != null; }
    public void setOnFocusChangeListener(OnFocusChangeListener l) { focusListener = l; }
    public void addOnLayoutChangeListener(OnLayoutChangeListener l) { layoutListeners.add(l); }

    public void dispatchLayoutChange(int left, int top, int right, int bottom) {
        int oldWidth = width;
        width = right - left;
        for (OnLayoutChangeListener l : new ArrayList<>(layoutListeners)) {
            l.onLayoutChange(this, left, top, right, bottom, 0, 0, oldWidth, 0);
        }
    }

    public boolean performClick() {
        if (clickListener != null) {
            clickListener.onClick(this);
            return true;
        }
        return false;
    }

    View root() {
        View cur = this;
        while (cur.parent != null) cur = cur.parent;
        return cur;
    }

    void clearFocusSubtree() {
        if (focused) {
            focused = false;
            if (focusListener != null) focusListener.onFocusChange(this, false);
        }
        if (this instanceof ViewGroup) {
            ViewGroup g = (ViewGroup) this;
            for (int i = 0; i < g.getChildCount(); i++) g.getChildAt(i).clearFocusSubtree();
        }
    }

    public boolean requestFocus() {
        if (!enabled || !focusable) return false;
        root().clearFocusSubtree();
        focused = true;
        if (focusListener != null) focusListener.onFocusChange(this, true);
        return true;
    }

    public View findFocus() {
        return focused ? this : null;
    }
}`,
	"ViewGroup.java": `package android.view;
import android.content.Context;
import java.util.ArrayList;
import java.util.List;

public class ViewGroup extends View {
    public static class LayoutParams {
        public static final int MATCH_PARENT = -1;
        public static final int WRAP_CONTENT = -2;
        public int width, height;
        public LayoutParams(int width, int height) { this.width = width; this.height = height; }
    }
    public static class MarginLayoutParams extends LayoutParams {
        public int leftMargin, topMargin, rightMargin, bottomMargin;
        private int startMargin;
        public MarginLayoutParams(int width, int height) { super(width, height); }
        public void setMarginStart(int start) { startMargin = start; leftMargin = start; }
        public int getMarginStart() { return startMargin; }
    }

    private final List<View> children = new ArrayList<>();
    public ViewGroup(Context context) { super(context); }
    public int getChildCount() { return children.size(); }
    public View getChildAt(int index) { return children.get(index); }
    public void addView(View child) { addView(child, new LayoutParams(LayoutParams.WRAP_CONTENT, LayoutParams.WRAP_CONTENT)); }
    public void addView(View child, LayoutParams params) {
        child.parent = this;
        child.setLayoutParams(params);
        children.add(child);
    }
    public void removeAllViews() {
        for (View child : children) {
            child.clearFocusSubtree();
            child.parent = null;
        }
        children.clear();
    }
    @Override public View findFocus() {
        View self = super.findFocus();
        if (self != null) return self;
        for (View child : children) {
            View found = child.findFocus();
            if (found != null) return found;
        }
        return null;
    }
}`,
	"LinearLayout.java": `package android.widget;
import android.content.Context;
import android.view.ViewGroup;

public class LinearLayout extends ViewGroup {
    public static final int HORIZONTAL = 0;
    public static final int VERTICAL = 1;
    public static class LayoutParams extends ViewGroup.MarginLayoutParams {
        public float weight;
        public LayoutParams(int width, int height) { super(width, height); }
        public LayoutParams(int width, int height, float weight) { super(width, height); this.weight = weight; }
    }
    private int orientation;
    private int gravity;
    public LinearLayout(Context context) { super(context); }
    public void setOrientation(int o) { orientation = o; }
    public int getOrientation() { return orientation; }
    public void setGravity(int g) { gravity = g; }
    public void setBaselineAligned(boolean aligned) {}
}`,
	"TextView.java": `package android.widget;
import android.content.Context;
import android.graphics.Typeface;
import android.text.TextUtils;
import android.view.View;

public class TextView extends View {
    private String text = "";
    public TextView(Context context) { super(context); }
    public void setText(CharSequence value) { text = value == null ? "" : value.toString(); }
    public String getText() { return text; }
    public void setTypeface(Typeface tf) {}
    public void setMaxLines(int max) {}
    public void setSingleLine(boolean single) {}
    public void setEllipsize(TextUtils.TruncateAt where) {}
    public void setGravity(int gravity) {}
}`,
	"Button.java": `package android.widget;
import android.content.Context;

public class Button extends TextView {
    public Button(Context context) { super(context); }
}`,
	"CheckBox.java": `package android.widget;
import android.content.Context;

public class CheckBox extends Button {
    private boolean checked;
    public CheckBox(Context context) { super(context); }
    public boolean isChecked() { return checked; }
    public void setChecked(boolean value) { checked = value; }
    @Override public boolean performClick() {
        checked = !checked;
        return super.performClick();
    }
}`,
	"JSONParser.java": `package org.json;
import java.util.*;

final class JSONParser {
    private final String src;
    private int pos;
    JSONParser(String src) { this.src = src; }

    Object parse() {
        skipWs();
        Object value = parseValue();
        skipWs();
        if (pos != src.length()) throw new IllegalArgumentException("trailing JSON at " + pos);
        return value;
    }

    private void skipWs() {
        while (pos < src.length()) {
            char c = src.charAt(pos);
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n') pos++;
            else break;
        }
    }

    private Object parseValue() {
        skipWs();
        if (pos >= src.length()) throw new IllegalArgumentException("unexpected end of JSON");
        char c = src.charAt(pos);
        if (c == '{') return parseObject();
        if (c == '[') return parseArray();
        if (c == '"') return parseString();
        if (c == 't' && src.startsWith("true", pos)) { pos += 4; return Boolean.TRUE; }
        if (c == 'f' && src.startsWith("false", pos)) { pos += 5; return Boolean.FALSE; }
        if (c == 'n' && src.startsWith("null", pos)) { pos += 4; return null; }
        return parseNumber();
    }

    private JSONObject parseObject() {
        pos++; // '{'
        JSONObject obj = new JSONObject();
        skipWs();
        if (pos < src.length() && src.charAt(pos) == '}') { pos++; return obj; }
        for (;;) {
            skipWs();
            String key = parseString();
            skipWs();
            if (pos >= src.length() || src.charAt(pos) != ':') throw new IllegalArgumentException("expected ':' at " + pos);
            pos++;
            obj.put(key, parseValue());
            skipWs();
            if (pos >= src.length()) throw new IllegalArgumentException("unclosed object");
            char next = src.charAt(pos++);
            if (next == '}') return obj;
            if (next != ',') throw new IllegalArgumentException("expected ',' or '}' at " + (pos - 1));
        }
    }

    private JSONArray parseArray() {
        pos++; // '['
        JSONArray arr = new JSONArray();
        skipWs();
        if (pos < src.length() && src.charAt(pos) == ']') { pos++; return arr; }
        for (;;) {
            arr.put(parseValue());
            skipWs();
            if (pos >= src.length()) throw new IllegalArgumentException("unclosed array");
            char next = src.charAt(pos++);
            if (next == ']') return arr;
            if (next != ',') throw new IllegalArgumentException("expected ',' or ']' at " + (pos - 1));
        }
    }

    private String parseString() {
        if (src.charAt(pos) != '"') throw new IllegalArgumentException("expected '\"' at " + pos);
        pos++;
        StringBuilder out = new StringBuilder();
        while (pos < src.length()) {
            char c = src.charAt(pos++);
            if (c == '"') return out.toString();
            if (c == '\\') {
                char esc = src.charAt(pos++);
                switch (esc) {
                    case '"': case '\\': case '/': out.append(esc); break;
                    case 'b': out.append('\b'); break;
                    case 'f': out.append('\f'); break;
                    case 'n': out.append('\n'); break;
                    case 'r': out.append('\r'); break;
                    case 't': out.append('\t'); break;
                    case 'u':
                        out.append((char) Integer.parseInt(src.substring(pos, pos + 4), 16));
                        pos += 4;
                        break;
                    default: throw new IllegalArgumentException("bad escape \\" + esc);
                }
            } else {
                out.append(c);
            }
        }
        throw new IllegalArgumentException("unclosed string");
    }

    private Number parseNumber() {
        int start = pos;
        if (src.charAt(pos) == '-') pos++;
        while (pos < src.length() && Character.isDigit(src.charAt(pos))) pos++;
        boolean floating = false;
        if (pos < src.length() && src.charAt(pos) == '.') {
            floating = true;
            pos++;
            while (pos < src.length() && Character.isDigit(src.charAt(pos))) pos++;
        }
        if (pos < src.length() && (src.charAt(pos) == 'e' || src.charAt(pos) == 'E')) {
            floating = true;
            pos++;
            if (pos < src.length() && (src.charAt(pos) == '+' || src.charAt(pos) == '-')) pos++;
            while (pos < src.length() && Character.isDigit(src.charAt(pos))) pos++;
        }
        String raw = src.substring(start, pos);
        return floating ? Double.valueOf(raw) : Long.valueOf(raw);
    }

    static String quote(String s) {
        StringBuilder out = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            switch (c) {
                case '"': out.append("\\\""); break;
                case '\\': out.append("\\\\"); break;
                case '\n': out.append("\\n"); break;
                case '\r': out.append("\\r"); break;
                case '\t': out.append("\\t"); break;
                default: out.append(c); break;
            }
        }
        return out.append('"').toString();
    }

    static String stringify(Object value) {
        if (value == null) return "null";
        if (value instanceof String) return quote((String) value);
        return value.toString();
    }
}`,
	"JSONObject.java": `package org.json;
import java.util.*;

public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();

    public JSONObject() {}
    public JSONObject(Map<?, ?> values) {
        if (values != null) {
            for (Map.Entry<?, ?> e : values.entrySet()) fields.put(String.valueOf(e.getKey()), e.getValue());
        }
    }
    public JSONObject(String json) {
        Object parsed = new JSONParser(json).parse();
        if (!(parsed instanceof JSONObject)) throw new IllegalArgumentException("not a JSON object");
        fields.putAll(((JSONObject) parsed).fields);
    }

    public JSONObject put(String key, Object value) { fields.put(key, value); return this; }
    public boolean has(String key) { return fields.containsKey(key); }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    public Object opt(String key) { return fields.get(key); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) {
        Object v = fields.get(key);
        return v == null ? fallback : String.valueOf(v);
    }
    public int optInt(String key, int fallback) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).intValue() : fallback;
    }
    public boolean optBoolean(String key) { return Boolean.TRUE.equals(fields.get(key)); }
    public JSONObject optJSONObject(String key) {
        Object v = fields.get(key);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONArray optJSONArray(String key) {
        Object v = fields.get(key);
        return v instanceof JSONArray ? (JSONArray) v : null;
    }

    @Override public String toString() {
        StringBuilder out = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> e : fields.entrySet()) {
            if (!first) out.append(',');
            first = false;
            out.append(JSONParser.quote(e.getKey())).append(':').append(JSONParser.stringify(e.getValue()));
        }
        return out.append('}').toString();
    }
}`,
	"JSONArray.java": `package org.json;
import java.util.*;

public class JSONArray {
    private final List<Object> items = new ArrayList<>();

    public JSONArray() {}
    public JSONArray(String json) {
        Object parsed = new JSONParser(json).parse();
        if (!(parsed instanceof JSONArray)) throw new IllegalArgumentException("not a JSON array");
        items.addAll(((JSONArray) parsed).items);
    }

    public int length() { return items.size(); }
    public JSONArray put(Object value) { items.add(value); return this; }
    public String optString(int index) {
        if (index < 0 || index >= items.size()) return "";
        Object v = items.get(index);
        return v == null ? "" : String.valueOf(v);
    }
    public JSONObject optJSONObject(int index) {
        if (index < 0 || index >= items.size()) return null;
        Object v = items.get(index);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }

    @Override public String toString() {
        StringBuilder out = new StringBuilder("[");
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) out.append(',');
            out.append(JSONParser.stringify(items.get(i)));
        }
        return out.append(']').toString();
    }
}`,
}
