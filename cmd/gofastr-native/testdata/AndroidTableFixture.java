package dev.gofastr.nativeui;

import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.RadioButton;
import android.widget.TableLayout;
import android.widget.TableRow;
import android.widget.TextView;
import org.json.JSONArray;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

public class AndroidTableFixture {
    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    static JSONObject loadScreen(String path) throws Exception {
        String raw = Files.readString(Paths.get(path), StandardCharsets.UTF_8);
        return new JSONObject(raw);
    }

    static List<String> displayedRowIDs(Tables tables) {
        List<String> ids = new ArrayList<>();
        TableLayout layout = findFirst(tables.view(), TableLayout.class);
        check(layout != null, "missing TableLayout");
        for (int i = 0; i < layout.getChildCount(); i++) {
            View child = layout.getChildAt(i);
            if (child instanceof TableRow && child.getTag() instanceof String) {
                String tag = (String) child.getTag();
                if (tag.startsWith("native.table.row.")) {
                    ids.add(tag.substring("native.table.row.".length()));
                }
            }
        }
        return ids;
    }

    @SuppressWarnings("unchecked")
    static <T extends View> T findFirst(View root, Class<T> kind) {
        if (kind.isInstance(root)) return (T) root;
        if (root instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) root;
            for (int i = 0; i < group.getChildCount(); i++) {
                T found = findFirst(group.getChildAt(i), kind);
                if (found != null) return found;
            }
        }
        return null;
    }

    static List<String> rowIDs(List<Tables.Row> rows) {
        List<String> ids = new ArrayList<>(rows.size());
        for (Tables.Row r : rows) ids.add(r.id);
        return ids;
    }

    public static void main(String[] args) throws Exception {
        if (args[0].equals("refresh")) {
            GofastrActivity host = new GofastrActivity();
            GofastrActivity.Frame frame = new GofastrActivity.Frame();
            frame.screen = loadScreen(args[1]);
            frame.values = JSON.values(frame.screen.optJSONObject("values"));
            Map<String, String> originalValues = new LinkedHashMap<>(frame.values);
            host.current = frame;
            host.refreshCurrent();
            check(frame.values.equals(originalValues), "refresh changed the live screen values");
            System.out.println(host.openRequest);
            return;
        }
        if (args[0].equals("route-change")) {
            verifyNewRouteResetsViewState(loadScreen(args[1]));
            return;
        }

        JSONObject stockScreen = loadScreen(args[0]);
        JSONObject refreshedScreen = loadScreen(args[1]);
        JSONObject disabledSelectedScreen = loadScreen(args[2]);
        JSONObject removedSelectedScreen = loadScreen(args[3]);
        JSONObject unsortableScreen = loadScreen(args[4]);
        JSONObject emptyCustomScreen = loadScreen(args[5]);
        JSONObject emptyDefaultScreen = loadScreen(args[6]);
        JSONObject wideScreen = loadScreen(args[7]);
        JSONObject unicodeScreen = loadScreen(args[8]);
        JSONObject galleryScreen = loadScreen(args[9]);

        verifySortSelectionNavigationAndGuards(stockScreen, refreshedScreen, disabledSelectedScreen, removedSelectedScreen, unsortableScreen);
        verifyEmptyStates(emptyCustomScreen, emptyDefaultScreen);
        verifyWideHorizontalScrollAndFocus(wideScreen);
        verifyUnicodeAndInt64Sorting(unicodeScreen);
        verifyGalleryScreenRoundTrip(galleryScreen);
    }

    static void verifySortSelectionNavigationAndGuards(
            JSONObject stockScreen,
            JSONObject refreshedScreen,
            JSONObject disabledSelectedScreen,
            JSONObject removedSelectedScreen,
            JSONObject unsortableScreen) {
        GofastrActivity host = new GofastrActivity();
        Tables tables = new Tables(host);
        Map<String, String> values = JSON.values(stockScreen.optJSONObject("values"));
        List<String> navigated = new ArrayList<>();
        int[] changes = {0};
        boolean[] allowed = {true};

        tables.bind(
                stockScreen.optString("route"),
                stockScreen.optJSONObject("table"),
                values,
                () -> allowed[0],
                navigated::add,
                () -> changes[0]++);

        // Initial order from Go Screen.Table JSON (source order) and initial selection ("boxes").
        check(displayedRowIDs(tables).equals(List.of("first", "second", "third", "fourth")),
                "initial row order = " + displayedRowIDs(tables));
        check("[\"first\"]".equals(values.get("stock")), "initial selection value = " + values.get("stock"));
        check("first".equals(tables.state.selectedRowId), "initial selectedRowId = " + tables.state.selectedRowId);

        // Non-sortable header ("unit") is a TextView, not a clickable Button, and ignores sort.
        View unitHeader = tables.view().findViewWithTag("native.table.header.unit");
        check(unitHeader instanceof TextView && !(unitHeader instanceof Button), "non-sortable header must be plain TextView");
        check("Unit".equals(unitHeader.getContentDescription()), "unit header description = " + unitHeader.getContentDescription());
        check(!tables.state.sort("unit", () -> true), "non-sortable column accepted sort");

        // Sortable header ("count") cycles unsorted -> ascending -> descending -> ascending.
        Button countHeader = (Button) tables.view().findViewWithTag("native.table.header.count");
        check("Count".equals(countHeader.getText()), "unsorted label = " + countHeader.getText());
        check("Sort by Count".equals(countHeader.getContentDescription()), "unsorted desc = " + countHeader.getContentDescription());

        countHeader.requestFocus();
        countHeader.performClick();
        // Signed integer sort ascending: -1 (second), 02 (third), 2 (fourth - tie preserves third before fourth), 10 (first).
        check(displayedRowIDs(tables).equals(List.of("second", "third", "fourth", "first")),
                "count asc order = " + displayedRowIDs(tables));
        countHeader = (Button) tables.view().findViewWithTag("native.table.header.count");
        check("\u2191 Count".equals(countHeader.getText()), "asc label = " + countHeader.getText());
        check("Sort by Count, ascending".equals(countHeader.getContentDescription()), "asc desc = " + countHeader.getContentDescription());
        // Focus follows the header across rebuild.
        check(countHeader.isFocused(), "count header lost focus after ascending sort");
        // Selection follows stable row ID "first" even though it moved to index 3.
        check("first".equals(tables.state.selectedRowId) && "[\"first\"]".equals(values.get("stock")),
                "selection did not survive sort");

        // Tap count header again -> descending. Tie (02 and 2) MUST still keep third before fourth!
        countHeader.performClick();
        check(displayedRowIDs(tables).equals(List.of("first", "third", "fourth", "second")),
                "count desc order = " + displayedRowIDs(tables));
        countHeader = (Button) tables.view().findViewWithTag("native.table.header.count");
        check("\u2193 Count".equals(countHeader.getText()), "desc label = " + countHeader.getText());
        check("Sort by Count, descending".equals(countHeader.getContentDescription()), "desc desc = " + countHeader.getContentDescription());

        // Tap count header a third time -> toggles back to ascending.
        countHeader.performClick();
        check(displayedRowIDs(tables).equals(List.of("second", "third", "fourth", "first")),
                "count toggle back to asc = " + displayedRowIDs(tables));

        // Tap name header -> switches to name ascending (case-sensitive: Tape < box < box < tape, tie keeps first before third).
        Button nameHeader = (Button) tables.view().findViewWithTag("native.table.header.name");
        nameHeader.performClick();
        check(displayedRowIDs(tables).equals(List.of("second", "first", "third", "fourth")),
                "name asc order = " + displayedRowIDs(tables));
        countHeader = (Button) tables.view().findViewWithTag("native.table.header.count");
        check("Count".equals(countHeader.getText()) && "Sort by Count".equals(countHeader.getContentDescription()),
                "previous sort header did not reset");

        // Selection radio toggle: tap already-selected first -> clears selection to [].
        RadioButton firstRadio = (RadioButton) tables.view().findViewWithTag("native.table.selection.first");
        check(firstRadio.isChecked() && "Select box".equals(firstRadio.getContentDescription()), "first radio state");
        firstRadio.performClick();
        check("".equals(tables.state.selectedRowId) && "[]".equals(values.get("stock")),
                "tapping selected radio did not clear selection: " + values.get("stock"));

        // Tap row without destination ("third") -> selects it without navigating.
        TableRow thirdRow = (TableRow) tables.view().findViewWithTag("native.table.row.third");
        thirdRow.performClick();
        check("third".equals(tables.state.selectedRowId) && "[\"third\"]".equals(values.get("stock")) && navigated.isEmpty(),
                "row without destination failed toggle-select");
        thirdRow = (TableRow) tables.view().findViewWithTag("native.table.row.third");
        check(thirdRow.isSelected() && thirdRow.getContentDescription().toString().contains(", selected"),
                "selected row description = " + thirdRow.getContentDescription());

        // Disabled row ("fourth") cannot be clicked, selected, or opened.
        TableRow fourthRow = (TableRow) tables.view().findViewWithTag("native.table.row.fourth");
        RadioButton fourthRadio = (RadioButton) tables.view().findViewWithTag("native.table.selection.fourth");
        check(!fourthRow.isEnabled() && !fourthRow.isClickable() && !fourthRadio.isEnabled(), "disabled row must not be clickable");
        check(fourthRow.getContentDescription().toString().endsWith(", unavailable"), "disabled row description = " + fourthRow.getContentDescription());
        check(!tables.state.selectRow("fourth", false, values, () -> true), "disabled row accepted selection");
        check("".equals(tables.state.activateRow("fourth", values, () -> true)), "disabled row activated");
        check("third".equals(tables.state.selectedRowId), "disabled row mutated selection");

        // Enabled row with destination ("second") selects it and navigates without deselecting on repeat tap.
        TableRow secondRow = (TableRow) tables.view().findViewWithTag("native.table.row.second");
        secondRow.performClick();
        check("second".equals(tables.state.selectedRowId) && "[\"second\"]".equals(values.get("stock")),
                "row tap did not select before navigating");
        check(navigated.equals(List.of("/items/second")), "navigated = " + navigated);
        secondRow = (TableRow) tables.view().findViewWithTag("native.table.row.second");
        secondRow.performClick();
        check("second".equals(tables.state.selectedRowId) && navigated.equals(List.of("/items/second", "/items/second")),
                "second tap on destination row deselected instead of keeping selection");

        // Busy / modal gate blocks all table interactions and disables interactive controls.
        allowed[0] = false;
        tables.syncInteractive();
        Button busyName = (Button) tables.view().findViewWithTag("native.table.header.name");
        TableRow busyRow = (TableRow) tables.view().findViewWithTag("native.table.row.first");
        RadioButton busyRadio = (RadioButton) tables.view().findViewWithTag("native.table.selection.first");
        check(!busyName.isEnabled() && !busyRow.isEnabled() && !busyRadio.isEnabled(), "busy gate must disable controls");
        check(!tables.state.sort("count", () -> allowed[0]), "busy gate allowed sort");
        check(!tables.state.selectRow("first", false, values, () -> allowed[0]), "busy gate allowed selection");
        check("".equals(tables.state.activateRow("first", values, () -> allowed[0])), "busy gate allowed row activation");
        check("second".equals(tables.state.selectedRowId) && "[\"second\"]".equals(values.get("stock")),
                "busy gate mutated selection");
        allowed[0] = true;
        tables.syncInteractive();

        // Sort by count descending, focus row "second", then refresh on the same route with updated cell values.
        Button countBtn = (Button) tables.view().findViewWithTag("native.table.header.count");
        countBtn.performClick(); // count asc
        countBtn = (Button) tables.view().findViewWithTag("native.table.header.count");
        countBtn.performClick(); // count desc
        TableRow focusTarget = (TableRow) tables.view().findViewWithTag("native.table.row.second");
        focusTarget.requestFocus();

        // The Go response starts with an empty selection. The mounted table retains its valid local selection.
        Map<String, String> refreshedValues = JSON.values(refreshedScreen.optJSONObject("values"));
        check("[]".equals(refreshedValues.get("stock")), "refreshed server values should start empty");
        tables.bind(
                refreshedScreen.optString("route"),
                refreshedScreen.optJSONObject("table"),
                refreshedValues,
                () -> allowed[0],
                navigated::add,
                () -> changes[0]++);
        // Sort order (count desc) AND selection ("second") AND focus on "second" MUST survive refresh!
        check(new Tables.Order("count", true).equals(tables.state.order), "refresh lost sort order");
        check("second".equals(tables.state.selectedRowId) && "[\"second\"]".equals(refreshedValues.get("stock")),
                "refresh lost selected row ID: " + refreshedValues.get("stock"));
        // In refreshedScreen, "second" count changed from -1 to 25, so descending puts "second" first!
        check(displayedRowIDs(tables).equals(List.of("second", "first", "third", "fourth")),
                "refreshed sorted order = " + displayedRowIDs(tables));
        View refocused = tables.view().findViewWithTag("native.table.row.second");
        check(refocused != null && refocused.isFocused(), "refresh lost focus on stable row ID");

        // Refresh where previously selected row becomes disabled -> selection is pruned.
        Map<String, String> disabledValues = JSON.values(disabledSelectedScreen.optJSONObject("values"));
        tables.bind(disabledSelectedScreen.optString("route"), disabledSelectedScreen.optJSONObject("table"),
                disabledValues, () -> true, navigated::add, () -> changes[0]++);
        check("".equals(tables.state.selectedRowId) && "[]".equals(disabledValues.get("stock")),
                "disabled row selection was not pruned: " + disabledValues.get("stock"));

        // Re-select "first", then refresh where "first" is removed -> selection is pruned.
        check(tables.state.selectRow("first", false, disabledValues, () -> true), "could not re-select first");
        Map<String, String> removedValues = JSON.values(removedSelectedScreen.optJSONObject("values"));
        tables.bind(removedSelectedScreen.optString("route"), removedSelectedScreen.optJSONObject("table"),
                removedValues, () -> true, navigated::add, () -> changes[0]++);
        check("".equals(tables.state.selectedRowId) && "[]".equals(removedValues.get("stock")),
                "removed row selection was not pruned: " + removedValues.get("stock"));

        // Re-select "third", then refresh where sorted column "count" is no longer sortable -> resets order, keeps valid selection.
        check(tables.state.selectRow("third", false, removedValues, () -> true), "could not select third");
        Map<String, String> unsortableValues = JSON.values(unsortableScreen.optJSONObject("values"));
        tables.bind(unsortableScreen.optString("route"), unsortableScreen.optJSONObject("table"),
                unsortableValues, () -> true, navigated::add, () -> changes[0]++);
        check(Tables.Order.NONE.equals(tables.state.order), "unsortable column kept stale sort order");
        check("third".equals(tables.state.selectedRowId) && "[\"third\"]".equals(unsortableValues.get("stock")),
                "valid selection was dropped when sort column became unsortable");
    }

    static void verifyEmptyStates(JSONObject emptyCustomScreen, JSONObject emptyDefaultScreen) {
        GofastrActivity host = new GofastrActivity();
        Tables tables = new Tables(host);
        tables.bind(emptyCustomScreen.optString("route"), emptyCustomScreen.optJSONObject("table"),
                new LinkedHashMap<>(), () -> true, d -> {}, () -> {});
        View emptyBox = tables.view().findViewWithTag("native.table.empty");
        check(emptyBox != null && emptyBox.getVisibility() == View.VISIBLE, "custom empty state not visible");
        TextView emptyLabel = findFirst(emptyBox, TextView.class);
        check(emptyLabel != null && "No stock records yet.".equals(emptyLabel.getText()),
                "custom empty message = " + (emptyLabel == null ? null : emptyLabel.getText()));
        check(tables.view().findViewWithTag("native.table.header.name") != null, "headers missing on empty table");

        tables.bind(emptyDefaultScreen.optString("route"), emptyDefaultScreen.optJSONObject("table"),
                new LinkedHashMap<>(), () -> true, d -> {}, () -> {});
        emptyBox = tables.view().findViewWithTag("native.table.empty");
        emptyLabel = findFirst(emptyBox, TextView.class);
        check(emptyLabel != null && "No rows.".equals(emptyLabel.getText()),
                "default empty message = " + (emptyLabel == null ? null : emptyLabel.getText()));
    }

    static void verifyWideHorizontalScrollAndFocus(JSONObject wideScreen) {
        GofastrActivity host = new GofastrActivity();
        Tables tables = new Tables(host);
        LinearLayout screen = host.column();
        Button outside = host.button("Outside", "outside", v -> {});
        screen.addView(outside);
        screen.addView(tables.view());
        String route = wideScreen.optString("route");
        JSONObject table = wideScreen.optJSONObject("table");
        tables.bind(route, table, new LinkedHashMap<>(), null, null, null);

        HorizontalScrollView scroller = findFirst(tables.view(), HorizontalScrollView.class);
        TableLayout layout = findFirst(tables.view(), TableLayout.class);
        check(scroller != null && scroller.isFillViewport(), "HorizontalScrollView must fill viewport");
        check(layout != null, "TableLayout missing");
        for (int c = 0; c < 8; c++) {
            check(layout.isColumnStretchable(c), "data column " + c + " must be stretchable");
            check(!layout.isColumnShrinkable(c), "data column " + c + " must not be shrinkable");
        }

        // Scroll horizontally and focus column c3 header, then sort and verify both scrollX and focus persist.
        scroller.scrollTo(240, 0);
        Button col3 = (Button) tables.view().findViewWithTag("native.table.header.c3");
        col3.requestFocus();
        col3.performClick();
        check(scroller.getScrollX() == 240, "horizontal scroll lost after sort: " + scroller.getScrollX());
        View refocused = tables.view().findViewWithTag("native.table.header.c3");
        check(refocused != null && refocused.isFocused(), "header focus lost after sort");

        // Refresh preserves scroll but leaves focus with the now-focused sibling control.
        outside.requestFocus();
        check(screen.findFocus() == outside, "sibling did not take focus before refresh");
        tables.bind(route, table, new LinkedHashMap<>(), null, null, null);
        check(scroller.getScrollX() == 240, "horizontal scroll lost after refresh: " + scroller.getScrollX());
        check(screen.findFocus() == outside, "refresh took focus from the sibling control");
    }

    static void verifyNewRouteResetsViewState(JSONObject wideScreen) {
        Tables tables = new Tables(new GofastrActivity());
        JSONObject table = wideScreen.optJSONObject("table");
        tables.bind(wideScreen.optString("route"), table, new LinkedHashMap<>(), null, null, null);
        HorizontalScrollView scroller = findFirst(tables.view(), HorizontalScrollView.class);
        scroller.scrollTo(240, 0);
        tables.view().findViewWithTag("native.table.header.c3").requestFocus();
        // Reusing the same view for a new route resets scroll and discards the old focus tag,
        // even when that tag also exists on the incoming table.
        tables.bind("/another-table", table, new LinkedHashMap<>(), null, null, null);
        check(scroller.getScrollX() == 0, "new route inherited the previous horizontal scroll position");
        check(!tables.view().findViewWithTag("native.table.header.c3").isFocused(),
                "new route restored the previous header focus");
    }

    static void verifyUnicodeAndInt64Sorting(JSONObject unicodeScreen) {
        Tables.State state = new Tables.State();
        state.apply(unicodeScreen.optString("route"), unicodeScreen.optJSONObject("table"), new LinkedHashMap<>());

        // Signed 64-bit extremes.
        check(state.sort("num", () -> true), "num sort asc failed");
        check(rowIDs(state.orderedRows()).equals(List.of("min", "neg", "zero", "pos", "max")),
                "int64 asc = " + rowIDs(state.orderedRows()));
        check(state.sort("num", () -> true), "num sort desc failed");
        check(rowIDs(state.orderedRows()).equals(List.of("max", "pos", "zero", "neg", "min")),
                "int64 desc = " + rowIDs(state.orderedRows()));

        // Unicode code point order matches Go UTF-8 strings.Compare:
        // U+FF01 (fullwidth '!') < U+1F600 (grinning face, surrogate pair in UTF-16).
        check(state.sort("txt", () -> true), "txt sort asc failed");
        List<String> txtOrder = rowIDs(state.orderedRows());
        check(txtOrder.indexOf("pos") < txtOrder.indexOf("max"),
                "BMP U+FF01 must sort before supplementary U+1F600 to match UTF-8: " + txtOrder);
    }

    static void verifyGalleryScreenRoundTrip(JSONObject galleryScreen) {
        GofastrActivity host = new GofastrActivity();
        Tables tables = new Tables(host);
        Map<String, String> values = JSON.values(galleryScreen.optJSONObject("values"));
        List<String> navigated = new ArrayList<>();
        tables.bind(galleryScreen.optString("route"), galleryScreen.optJSONObject("table"),
                values, () -> true, navigated::add, () -> {});
        check("/gallery/table".equals(tables.state.route), "gallery route = " + tables.state.route);
        check(displayedRowIDs(tables).equals(List.of("boxes", "labels", "tape")),
                "gallery rows = " + displayedRowIDs(tables));
        check("[]".equals(values.get("item")), "gallery initial selection = " + values.get("item"));
        Button countHeader = (Button) tables.view().findViewWithTag("native.table.header.count");
        countHeader.performClick();
        check(displayedRowIDs(tables).equals(List.of("labels", "tape", "boxes")),
                "gallery count asc = " + displayedRowIDs(tables));
        TableRow tapeRow = (TableRow) tables.view().findViewWithTag("native.table.row.tape");
        tapeRow.performClick();
        check("[\"tape\"]".equals(values.get("item")) && navigated.equals(List.of("/gallery/table/tape")),
                "gallery row tap failed: values=" + values + " navigated=" + navigated);
    }
}
