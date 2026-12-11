package dev.gofastr.nativeui;

import android.content.Context;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.TextView;
import org.json.JSONArray;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

/** Controlled JVM harness exercising unmodified render/android/Grids.java against Android view stubs. */
public final class AndroidGridFixture {
    private static final class FakeHost implements Grids.Host {
        final Context ctx = new Context();
        final float density = 3.0f;
        int availableWidthDp = 320;
        boolean allowed = true;
        int selectionChanges;
        String lastStatus = "";
        final List<String> navigated = new ArrayList<>();
        final List<String> rowActions = new ArrayList<>();
        final ArrayDeque<Runnable> posted = new ArrayDeque<>();
        int menuOpens;
        List<JSONObject> lastMenuActions;
        BooleanSupplier lastMenuEnabled;
        Consumer<JSONObject> lastMenuSelect;

        @Override public Context context() { return ctx; }
        @Override public int dp(int value) { return Math.round(value * density); }
        @Override public float density() { return density; }
        @Override public int availableWidthPx() { return dp(availableWidthDp); }
        @Override public boolean interactionsAllowed() { return allowed; }
        @Override public void post(Runnable work) { posted.add(work); }
        @Override public void onSelectionChanged() { selectionChanges++; }
        @Override public void status(String message) { lastStatus = message; }
        @Override public void navigate(String destination) { navigated.add(destination); }
        @Override public void performRowAction(String rowId, String actionId) { rowActions.add(rowId + ":" + actionId); }
        @Override public void showActionMenu(View anchor, List<JSONObject> actions, BooleanSupplier enabled, Consumer<JSONObject> onSelect) {
            menuOpens++;
            lastMenuActions = new ArrayList<>(actions);
            lastMenuEnabled = enabled;
            lastMenuSelect = onSelect;
        }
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
        @Override public void styleIcon(TextView view, String iconName, boolean disabled) { view.setText("icon:" + iconName); }
        @Override public Button createActionButton(String label, String viewId, View.OnClickListener listener) {
            Button b = new Button(ctx);
            b.setContentDescription(label);
            b.setOnClickListener(listener);
            identify(b, viewId);
            return b;
        }

        void drainPosted() {
            while (!posted.isEmpty()) posted.remove().run();
        }
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static JSONObject readJSON(String path) throws Exception {
        String text = Files.readString(Path.of(path), StandardCharsets.UTF_8);
        return new JSONObject(text);
    }

    private static View findByTag(View root, String tag) {
        if (tag.equals(root.getTag())) return root;
        if (root instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) root;
            for (int i = 0; i < group.getChildCount(); i++) {
                View found = findByTag(group.getChildAt(i), tag);
                if (found != null) return found;
            }
        }
        return null;
    }

    private static List<String> tileOrder(LinearLayout gridRoot) {
        List<String> ids = new ArrayList<>();
        for (int r = 0; r < gridRoot.getChildCount(); r++) {
            LinearLayout row = (LinearLayout) gridRoot.getChildAt(r);
            for (int c = 0; c < row.getChildCount(); c++) {
                Object tag = row.getChildAt(c).getTag();
                if (tag instanceof String && ((String) tag).startsWith(Grids.TILE_TAG_PREFIX)) {
                    ids.add(((String) tag).substring(Grids.TILE_TAG_PREFIX.length()));
                }
            }
        }
        return ids;
    }

    private static boolean containsText(View root, String wanted) {
        if (root instanceof TextView && wanted.equals(((TextView) root).getText())) return true;
        if (root instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) root;
            for (int i = 0; i < group.getChildCount(); i++) {
                if (containsText(group.getChildAt(i), wanted)) return true;
            }
        }
        return false;
    }

    public static void main(String[] args) throws Exception {
        check(args.length == 6, "expected 6 JSON fixture paths");
        JSONObject galleryInitial = readJSON(args[0]);
        JSONObject galleryReversed = readJSON(args[1]);
        JSONObject singleSelectScreen = readJSON(args[2]);
        JSONObject prunedScreen = readJSON(args[3]);
        JSONObject emptyScreen = readJSON(args[4]);
        JSONObject cappedScreen = readJSON(args[5]);

        verifyColumnMath();
        verifyGalleryRoundTripReflowAndGating(galleryInitial, galleryReversed);
        verifySingleSelectionBadgesAndRowActions(singleSelectScreen);
        verifySelectionPruningAndDisabledFocusDrop(singleSelectScreen, prunedScreen);
        verifyEmptyStateAndStaleSelectionPruning(emptyScreen);
        verifyTileCap128(cappedScreen);
    }

    private static void verifyColumnMath() {
        check(Grids.columnsForWidthDp(0, 4) == 1, "zero width must use 1 column");
        check(Grids.columnsForWidthDp(-100, 4) == 1, "negative width must use 1 column");
        check(Grids.columnsForWidthDp(100, 4) == 1, "narrow width must clamp to 1 column");
        check(Grids.columnsForWidthDp(295, 4) == 1, "just under two tiles must use 1 column");
        check(Grids.columnsForWidthDp(296, 4) == 2, "two tiles + one gap must use 2 columns");
        check(Grids.columnsForWidthDp(447, 4) == 2, "just under three tiles must use 2 columns");
        check(Grids.columnsForWidthDp(448, 4) == 3, "three tiles + two gaps must use 3 columns");
        check(Grids.columnsForWidthDp(599, 4) == 3, "just under four tiles must use 3 columns");
        check(Grids.columnsForWidthDp(600, 4) == 4, "four tiles + three gaps must use 4 columns");
        check(Grids.columnsForWidthDp(1200, 4) == 4, "wide container must honor requested columns");
        check(Grids.columnsForWidthDp(1200, 6) == 6, "max 6 columns must be honored");
        check(Grids.columnsForWidthDp(1200, 9) == 6, "columns above 6 must clamp to 6");
        check(Grids.columnsForWidthDp(1200, 0) == 1, "columns below 1 must clamp to 1");
        check(Grids.columnsForWidthDp(1200, -2) == 1, "negative columns must clamp to 1");
        check(Grids.columnsForWidthPx(960, 3.0f, 4) == 2, "320dp phone width must yield 2 columns");
        check(Grids.columnsForWidthPx(1800, 3.0f, 4) == 4, "600dp tablet/landscape width must yield 4 columns");
        check(Grids.columnsForWidthPx(0, 3.0f, 4) == 1, "zero px width must yield 1 column");
        check(Grids.columnsForWidthPx(1000, 0f, 4) == 1, "zero density must yield 1 column");
    }

    private static void verifyGalleryRoundTripReflowAndGating(JSONObject initialScreen, JSONObject reversedScreen) {
        FakeHost host = new FakeHost();
        host.availableWidthDp = 320; // portrait phone -> 2 columns for Gallery's columns=4
        LinearLayout container = new LinearLayout(host.ctx);
        Grids.State state = new Grids.State();
        Map<String, String> values = JSON.values(initialScreen.optJSONObject("values"));
        JSONObject list = initialScreen.optJSONObject("list");

        Grids.render(host, container, list, values, false, state);
        check(state.renderedColumns == 2, "portrait Gallery grid expected 2 columns, got " + state.renderedColumns);
        LinearLayout gridRoot = (LinearLayout) findByTag(container, "native.grid");
        check(gridRoot != null && gridRoot.getChildCount() == 3, "6 tiles in 2 columns must form 3 rows");
        check(tileOrder(gridRoot).equals(List.of("pears", "plums", "apples", "oranges", "figs", "lemons")),
                "unexpected initial row-major order: " + tileOrder(gridRoot));

        // Verify equal weights and spacing in row 0
        LinearLayout row0 = (LinearLayout) gridRoot.getChildAt(0);
        LinearLayout.LayoutParams col0 = (LinearLayout.LayoutParams) row0.getChildAt(0).getLayoutParams();
        LinearLayout.LayoutParams col1 = (LinearLayout.LayoutParams) row0.getChildAt(1).getLayoutParams();
        check(col0.width == 0 && col0.weight == 1f && col0.getMarginStart() == 0, "col0 layout params");
        check(col1.width == 0 && col1.weight == 1f && col1.getMarginStart() == host.dp(Grids.GAP_DP), "col1 layout params");

        // Verify TalkBack content descriptions and disabled state
        View pearsTile = findByTag(container, "native.grid.tile.pears");
        View plumsTile = findByTag(container, "native.grid.tile.plums");
        CheckBox pearsCheck = (CheckBox) findByTag(container, "native.grid.select.pears");
        CheckBox plumsCheck = (CheckBox) findByTag(container, "native.grid.select.plums");
        check("Pears, Four ripe, Not selected".equals(pearsTile.getContentDescription()),
                "pears description: " + pearsTile.getContentDescription());
        check("Plums, Out of stock, Unavailable".equals(plumsTile.getContentDescription()),
                "plums description: " + plumsTile.getContentDescription());
        check(pearsTile.isEnabled() && pearsTile.isClickable() && pearsTile.isFocusable(), "pears must be interactive");
        check(!plumsTile.isEnabled() && !plumsTile.isClickable() && !plumsTile.isFocusable(), "plums must be disabled");
        check(!plumsCheck.isEnabled() && !plumsCheck.isFocusable(), "disabled tile checkbox must be disabled");

        // Disabled tile refuses clicks and selection
        plumsTile.performClick();
        plumsCheck.performClick();
        check(host.navigated.isEmpty(), "disabled tile must not navigate");
        check("[]".equals(values.get("selected")), "disabled tile must not select: " + values.get("selected"));

        // Selection toggling, value-map syncing, and max=3 enforcement
        pearsCheck.performClick();
        check("[\"pears\"]".equals(values.get("selected")), "selected pears: " + values.get("selected"));
        check(pearsTile.isSelected() && pearsCheck.isChecked(), "pears should be selected");
        check("Pears, Four ripe, Selected".equals(pearsTile.getContentDescription()),
                "pears selected description: " + pearsTile.getContentDescription());

        ((CheckBox) findByTag(container, "native.grid.select.apples")).performClick();
        ((CheckBox) findByTag(container, "native.grid.select.oranges")).performClick();
        check("[\"pears\",\"apples\",\"oranges\"]".equals(values.get("selected")),
                "three selected: " + values.get("selected"));
        int changesAtThree = host.selectionChanges;
        CheckBox figsCheck = (CheckBox) findByTag(container, "native.grid.select.figs");
        figsCheck.performClick();
        check(!figsCheck.isChecked() && host.selectionChanges == changesAtThree, "fourth selection must be refused");
        check("You can select up to 3 items.".equals(host.lastStatus), "max selection status: " + host.lastStatus);
        check("[\"pears\",\"apples\",\"oranges\"]".equals(values.get("selected")), "selection unchanged after cap");

        // Deselect oranges -> back to pears + apples
        ((CheckBox) findByTag(container, "native.grid.select.oranges")).performClick();
        check("[\"pears\",\"apples\"]".equals(values.get("selected")), "deselected oranges: " + values.get("selected"));

        // Destination navigation when selectionMode == false
        pearsTile.performClick();
        check(host.navigated.equals(List.of("/lists/rows/1")), "tile tap should navigate: " + host.navigated);

        // Busy / modal gating blocks navigation and selection
        host.allowed = false;
        findByTag(container, "native.grid.tile.apples").performClick();
        check(host.navigated.equals(List.of("/lists/rows/1")), "busy/modal must block tile navigation");
        int beforeGatedToggle = host.selectionChanges;
        figsCheck.performClick();
        check(!figsCheck.isChecked() && host.selectionChanges == beforeGatedToggle, "busy/modal must block selection");
        check("[\"pears\",\"apples\"]".equals(values.get("selected")), "gated toggle must not mutate values");
        host.allowed = true;

        // Focus apples, then simulate rotation / width change to 600dp (4 columns)
        View applesTile = findByTag(container, "native.grid.tile.apples");
        applesTile.requestFocus();
        check(container.findFocus() == applesTile, "apples should hold focus before reflow");
        gridRoot.dispatchLayoutChange(0, 0, host.dp(600), 400);
        host.drainPosted();
        check(state.renderedColumns == 4, "landscape reflow expected 4 columns, got " + state.renderedColumns);
        check(gridRoot.getChildCount() == 2, "6 tiles in 4 columns must form 2 rows");
        LinearLayout lastRow = (LinearLayout) gridRoot.getChildAt(1);
        check(lastRow.getChildCount() == 4, "last row must pad with spacers to 4 equal slots");
        check(lastRow.getChildAt(2).getTag() == null && !lastRow.getChildAt(2).isFocusable(), "spacer must not be focusable");
        check(container.findFocus() != null && "native.grid.tile.apples".equals(container.findFocus().getTag()),
                "focus must stay on apples after reflow: " + (container.findFocus() == null ? "null" : container.findFocus().getTag()));
        check(((CheckBox) findByTag(container, "native.grid.select.pears")).isChecked()
                && ((CheckBox) findByTag(container, "native.grid.select.apples")).isChecked(),
                "selection must survive reflow");

        // Refresh with real Go-marshaled reversed Gallery screen: focus & selection follow stable IDs
        View pearsBeforeRefresh = findByTag(container, "native.grid.tile.pears");
        pearsBeforeRefresh.requestFocus();
        Grids.render(host, container, reversedScreen.optJSONObject("list"), values, false, state);
        LinearLayout reversedGrid = (LinearLayout) findByTag(container, "native.grid");
        check(tileOrder(reversedGrid).equals(List.of("lemons", "figs", "oranges", "apples", "plums", "pears")),
                "reversed row-major order: " + tileOrder(reversedGrid));
        check(container.findFocus() != null && "native.grid.tile.pears".equals(container.findFocus().getTag()),
                "focus must follow pears after reorder refresh");
        check("[\"pears\",\"apples\"]".equals(values.get("selected")), "selection preserved after reorder");
        check(((CheckBox) findByTag(container, "native.grid.select.pears")).isChecked()
                && ((CheckBox) findByTag(container, "native.grid.select.apples")).isChecked(),
                "checked boxes follow reordered tiles");

        // Cross-screen return restores focus by stable tile tag even after view rebuild
        container.findFocus();
        state.restoreFocus("native.grid.select.apples");
        check(container.findFocus() != null && "native.grid.select.apples".equals(container.findFocus().getTag()),
                "restoreFocus should restore checkbox tag");
        state.restoreFocus("native.grid.tile.pears");
        check(container.findFocus() != null && "native.grid.tile.pears".equals(container.findFocus().getTag()),
                "restoreFocus should restore tile tag");

        // Selection mode: tapping tile body toggles selection instead of navigating
        Grids.render(host, container, reversedScreen.optJSONObject("list"), values, true, state);
        int navCount = host.navigated.size();
        findByTag(container, "native.grid.tile.figs").performClick();
        check(host.navigated.size() == navCount, "selectionMode tile tap must not navigate");
        check("[\"pears\",\"apples\",\"figs\"]".equals(values.get("selected")),
                "selectionMode tile tap must toggle selection: " + values.get("selected"));
    }

    private static void verifySingleSelectionBadgesAndRowActions(JSONObject screen) throws Exception {
        FakeHost host = new FakeHost();
        host.availableWidthDp = 600;
        LinearLayout container = new LinearLayout(host.ctx);
        Grids.State state = new Grids.State();
        Map<String, String> values = JSON.values(screen.optJSONObject("values"));
        JSONObject list = new JSONObject(screen.optJSONObject("list").toString());

        // Attach explicit tile actions to row 0 (enabled) and row 2 (disabled) to verify action dispatch & gating
        JSONArray rows = list.optJSONArray("rows");
        rows.optJSONObject(0).put("actions", new JSONArray("[{\"id\":\"pin\",\"label\":\"Pin tile\"}]"));
        rows.optJSONObject(2).put("actions", new JSONArray("[{\"id\":\"pin\",\"label\":\"Pin tile\"}]"));

        Grids.render(host, container, list, values, false, state);
        check(containsText(container, "Catalog Header"), "missing grid header");
        check(containsText(container, "Catalog Footer"), "missing grid footer");
        check(containsText(container, "#1"), "missing metadata badge");
        check(containsText(container, "icon:photo"), "missing tile icon");

        View tileA = findByTag(container, "native.grid.tile.a");
        check("Alpha, First detail, #1, Not selected".equals(tileA.getContentDescription()),
                "tileA description: " + tileA.getContentDescription());

        // Single selection (maximum=1) replaces previous selection
        ((CheckBox) findByTag(container, "native.grid.select.a")).performClick();
        check("[\"a\"]".equals(values.get("selected")), "single select a: " + values.get("selected"));
        ((CheckBox) findByTag(container, "native.grid.select.b")).performClick();
        check("[\"b\"]".equals(values.get("selected")), "single select must replace a with b: " + values.get("selected"));
        check(!((CheckBox) findByTag(container, "native.grid.select.a")).isChecked(), "a must uncheck on single-select replace");
        check("Alpha, First detail, #1, Not selected".equals(tileA.getContentDescription()), "a description must revert");
        ((CheckBox) findByTag(container, "native.grid.select.b")).performClick();
        check("[]".equals(values.get("selected")), "clicking selected single-select tile must clear");

        // Explicit tile actions on enabled vs disabled tiles and busy/modal gating
        Button actionsA = (Button) findByTag(container, "native.grid.actions.a");
        Button actionsDisabled = (Button) findByTag(container, "native.grid.actions.c");
        check(actionsA != null && actionsA.isEnabled(), "enabled tile action button");
        check(actionsDisabled != null && !actionsDisabled.isEnabled(), "disabled tile action button");

        actionsDisabled.performClick();
        check(host.menuOpens == 0 && host.rowActions.isEmpty(), "disabled tile action button must refuse");

        host.allowed = false;
        actionsA.performClick();
        check(host.menuOpens == 0, "busy/modal must block opening tile action menu");

        host.allowed = true;
        actionsA.performClick();
        check(host.menuOpens == 1 && host.lastMenuEnabled.getAsBoolean(), "action menu should open when allowed");
        // Gate callback if busy/modal starts while menu is open
        host.allowed = false;
        check(!host.lastMenuEnabled.getAsBoolean(), "menu enabled supplier must track busy/modal state");
        host.lastMenuSelect.accept(host.lastMenuActions.get(0));
        check(host.rowActions.isEmpty(), "gated menu callback must refuse dispatch");

        host.allowed = true;
        host.lastMenuSelect.accept(host.lastMenuActions.get(0));
        check(host.rowActions.equals(List.of("a:pin")), "row action must dispatch with tile ID: " + host.rowActions);
    }

    private static void verifySelectionPruningAndDisabledFocusDrop(JSONObject beforeScreen, JSONObject afterScreen) {
        FakeHost host = new FakeHost();
        host.availableWidthDp = 600;
        LinearLayout container = new LinearLayout(host.ctx);
        Grids.State state = new Grids.State();
        Map<String, String> values = new LinkedHashMap<>();
        values.put("selected", "[\"a\",\"b\"]");

        // Use a multi-select variant for beforeScreen so both a and b are selected initially
        JSONObject beforeList = JSON.copy(beforeScreen.optJSONObject("list"));
        beforeList.optJSONObject("selection").put("maximum", 3);
        Grids.render(host, container, beforeList, values, false, state);
        check("[\"a\",\"b\"]".equals(values.get("selected")), "both a and b selected before refresh");
        findByTag(container, "native.grid.tile.b").requestFocus();
        check("native.grid.tile.b".equals(container.findFocus().getTag()), "b focused before refresh");

        // Refresh where 'a' is removed and 'b' became disabled
        Grids.render(host, container, afterScreen.optJSONObject("list"), values, false, state);
        check("[]".equals(values.get("selected")), "removed and disabled IDs must be pruned: " + values.get("selected"));
        check(container.findFocus() == null, "focus must drop when focused tile becomes disabled");
    }

    private static void verifyEmptyStateAndStaleSelectionPruning(JSONObject emptyScreen) {
        FakeHost host = new FakeHost();
        LinearLayout container = new LinearLayout(host.ctx);
        Grids.State state = new Grids.State();
        Map<String, String> values = new LinkedHashMap<>();
        values.put("selected", "[\"stale\"]");

        Grids.render(host, container, emptyScreen.optJSONObject("list"), values, false, state);
        View emptyView = findByTag(container, "native.grid.empty");
        check(emptyView != null, "empty state view must render");
        check(containsText(emptyView, "No tiles yet."), "empty state title");
        check(containsText(emptyView, "Adjust filters to see items."), "empty state hint");
        check("[]".equals(values.get("selected")), "empty grid must prune stale selection: " + values.get("selected"));
    }

    private static void verifyTileCap128(JSONObject cappedScreen) {
        FakeHost host = new FakeHost();
        host.availableWidthDp = 1200;
        LinearLayout container = new LinearLayout(host.ctx);
        Grids.State state = new Grids.State();
        Grids.render(host, container, cappedScreen.optJSONObject("list"), new LinkedHashMap<>(), false, state);
        LinearLayout gridRoot = (LinearLayout) findByTag(container, "native.grid");
        List<String> rendered = tileOrder(gridRoot);
        check(state.renderedColumns == 6, "wide 6-column grid expected 6 columns");
        check(rendered.size() == 128, "grid must cap at 128 tiles, got " + rendered.size());
        check("t0".equals(rendered.get(0)) && "t127".equals(rendered.get(127)), "row-major boundary tiles");
        check(gridRoot.getChildCount() == 22, "128 tiles in 6 columns must form 22 rows");
    }
}
