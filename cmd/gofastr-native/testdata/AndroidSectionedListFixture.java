package dev.gofastr.nativeui;

import android.os.Build;
import android.view.View;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.TextView;
import org.json.JSONArray;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

public class AndroidSectionedListFixture {
    private static final class RecordedReorder {
        final String action;
        final Map<String, String> values;

        RecordedReorder(String action, Map<String, String> values) {
            this.action = action;
            this.values = new LinkedHashMap<>(values);
        }
    }

    private static final class FakeHost implements SectionedLists.Host {
        boolean canAct = true;
        boolean selectionMode;
        final Map<String, String> values;
        final List<RecordedReorder> reorders = new ArrayList<>();
        final List<TextView> sectionHeaders = new ArrayList<>();
        final List<String> rowOrder = new ArrayList<>();
        final Map<String, View> viewsById = new LinkedHashMap<>();
        View emptyView;
        String lastLoadedKey, lastLoadedNext;

        FakeHost(Map<String, String> values) {
            this.values = values;
        }

        void resetViews() {
            sectionHeaders.clear();
            rowOrder.clear();
            viewsById.clear();
            emptyView = null;
        }

        @Override public boolean canAct() { return canAct; }
        @Override public boolean selectionMode() { return selectionMode; }

        @Override public TextView createListHeader(String text) {
            TextView tv = new TextView();
            tv.setText(text);
            tv.setTag("native.list.header");
            return tv;
        }

        @Override public TextView createSectionHeader(String id, String text) {
            TextView tv = new TextView();
            tv.setText(text);
            tv.setTag("native.section." + id);
            sectionHeaders.add(tv);
            viewsById.put("native.section." + id, tv);
            return tv;
        }

        @Override public View createEmptyView(String emptyText) {
            TextView tv = new TextView();
            tv.setText(emptyText);
            tv.setTag("native.list.empty");
            emptyView = tv;
            return tv;
        }

        @Override public TextView createFooterView(String text) {
            TextView tv = new TextView();
            tv.setText(text);
            tv.setTag("native.list.footer");
            return tv;
        }

        @Override public Button createPagingButton(String label, Runnable onClick) {
            Button b = new Button();
            b.setText(label);
            b.setTag("native.paging");
            b.setOnClickListener(v -> onClick.run());
            viewsById.put("native.paging", b);
            return b;
        }

        @Override public CheckBox createSelectionCheckBox(String rowId, String title, boolean checked, boolean enabled) {
            CheckBox cb = new CheckBox();
            cb.setChecked(checked);
            cb.setEnabled(enabled);
            cb.setContentDescription("Select " + title);
            cb.setTag("native.selection." + rowId);
            viewsById.put("native.selection." + rowId, cb);
            return cb;
        }

        @Override public Button createReorderButton(String label, String contentDescription, String viewId, boolean enabled, Runnable onClick) {
            Button b = new Button();
            b.setText(label);
            b.setContentDescription(contentDescription);
            b.setTag(viewId);
            b.setEnabled(enabled);
            b.setOnClickListener(v -> onClick.run());
            viewsById.put(viewId, b);
            return b;
        }

        @Override public View createRowContent(JSONObject item, CheckBox checkBox, Button moveUp, Button moveDown, SectionedLists.RowHandle handle) {
            String id = item.optString("id");
            boolean disabled = item.optBoolean("disabled");
            rowOrder.add(id);
            LinearLayout line = new LinearLayout();
            if (checkBox != null) line.addView(checkBox);
            TextView labels = new TextView();
            labels.setText(item.optString("title"));
            labels.setEnabled(!disabled);
            labels.setFocusable(!disabled);
            labels.setTag("native.row." + id);
            line.addView(labels);
            viewsById.put("native.row." + id, labels);
            handle.focusView = labels;
            if (moveUp != null) line.addView(moveUp);
            if (moveDown != null) line.addView(moveDown);
            JSONArray leading = JSON.array(item, "leadingActions");
            JSONArray trailing = JSON.array(item, "trailingActions");
            if (leading.length() + trailing.length() > 0) {
                Button more = new Button();
                more.setText("Actions");
                more.setContentDescription("Actions for " + item.optString("title"));
                more.setTag("native.row.actions." + id);
                more.setEnabled(!disabled && !selectionMode);
                line.addView(more);
                viewsById.put("native.row.actions." + id, more);
                handle.actionsView = more;
            }
            return line;
        }

        @Override public void onSelectionChanged(String key, String encodedJson) {
            values.put(key, encodedJson);
        }

        @Override public void onReorder(String action, Map<String, String> extra) {
            reorders.add(new RecordedReorder(action, extra));
        }

        @Override public void onLoadMore(String key, String next) {
            lastLoadedKey = key;
            lastLoadedNext = next;
        }

        @Override public void addListChild(LinearLayout container, View child, boolean rowSpacing) {
            container.addView(child);
        }
    }

    private static JSONObject loadList(Path dir, String name) throws Exception {
        String raw = Files.readString(dir.resolve(name), StandardCharsets.UTF_8);
        JSONObject screen = new JSONObject(raw);
        return screen.optJSONObject("list");
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    public static void main(String[] args) throws Exception {
        Path dir = Paths.get(args[0]);
        testSectionsEmptyAndApiLevels(dir);
        testGallerySectionedSelectionFocusAndPruning(dir);
        testGalleryReorderBoundaryGatingAndFocus(dir);
    }

    private static void testSectionsEmptyAndApiLevels(Path dir) throws Exception {
        // API 28+ sets accessibility heading flag on section headers and omits empty sections.
        Build.VERSION.SDK_INT = 28;
        LinearLayout container = new LinearLayout();
        Map<String, String> values = new LinkedHashMap<>();
        FakeHost host = new FakeHost(values);
        SectionedLists renderer = new SectionedLists();
        JSONObject withEmpty = loadList(dir, "sections_with_empty.json");
        renderer.render(container, withEmpty, values, host);

        check(host.sectionHeaders.size() == 2, "expected 2 non-empty section headers, got " + host.sectionHeaders.size());
        check("Primary".equals(host.sectionHeaders.get(0).getText()), "first header mismatch: " + host.sectionHeaders.get(0).getText());
        check("Secondary".equals(host.sectionHeaders.get(1).getText()), "second header mismatch: " + host.sectionHeaders.get(1).getText());
        check("native.section.primary".equals(host.sectionHeaders.get(0).getTag()), "first header id");
        check("native.section.secondary".equals(host.sectionHeaders.get(1).getTag()), "second header id");
        check(host.sectionHeaders.get(0).isAccessibilityHeading() && host.sectionHeaders.get(1).isAccessibilityHeading(),
                "API 28+ section headers must be marked as accessibility headings");
        check(host.rowOrder.equals(List.of("a", "b", "c")), "row order mismatch: " + host.rowOrder);
        check(!host.viewsById.get("native.row.c").isEnabled() && !host.viewsById.get("native.row.c").isFocusable(),
                "disabled row must be non-enabled and non-focusable");
        check(host.viewsById.get("native.section.empty") == null, "empty section header must be omitted");

        // API 24-27 safe fallback: heading setter is skipped safely.
        Build.VERSION.SDK_INT = 27;
        host.resetViews();
        renderer.render(container, withEmpty, values, host);
        check(host.sectionHeaders.size() == 2, "API 27 header count");
        check(!host.sectionHeaders.get(0).isAccessibilityHeading() && !host.sectionHeaders.get(1).isAccessibilityHeading(),
                "API 24-27 must not call setAccessibilityHeading");

        // All sections empty shows list empty state and zero section headers.
        Build.VERSION.SDK_INT = 28;
        host.resetViews();
        renderer.render(container, loadList(dir, "sections_all_empty.json"), values, host);
        check(host.sectionHeaders.isEmpty() && host.rowOrder.isEmpty(), "all-empty sections must emit no headers or rows");
        check(host.emptyView != null && "Nothing here\nAdd a task.".equals(((TextView) host.emptyView).getText()),
                "all-empty sectioned list must show empty view");
    }

    private static void testGallerySectionedSelectionFocusAndPruning(Path dir) throws Exception {
        Build.VERSION.SDK_INT = 34;
        LinearLayout container = new LinearLayout();
        Map<String, String> values = new LinkedHashMap<>();
        values.put("selected", "[]");
        FakeHost host = new FakeHost(values);
        host.selectionMode = true;
        SectionedLists renderer = new SectionedLists();

        // 1. Initial Gallery sectioned list.
        renderer.render(container, loadList(dir, "sections_initial.json"), values, host);
        check(host.sectionHeaders.size() == 2, "Gallery sectioned list header count");
        check("To do".equals(host.sectionHeaders.get(0).getText()) && "Done".equals(host.sectionHeaders.get(1).getText()),
                "Gallery initial section order");
        check(host.rowOrder.equals(List.of("budget", "agenda", "venue")), "Gallery initial row order: " + host.rowOrder);

        // Select "budget" and focus its row.
        CheckBox budgetCheck = (CheckBox) host.viewsById.get("native.selection.budget");
        budgetCheck.setChecked(true);
        check("[\"budget\"]".equals(values.get("selected")), "selection did not record budget: " + values.get("selected"));
        check(host.viewsById.get("native.row.budget").requestFocus(), "could not focus budget row");
        check(container.findFocus() == host.viewsById.get("native.row.budget"), "budget row did not gain focus");

        // 2. Refresh after "Mark done" moves "budget" from To do -> Done.
        host.resetViews();
        SectionedLists.RenderResult moved = renderer.render(container, loadList(dir, "sections_moved.json"), values, host);
        check(host.rowOrder.equals(List.of("agenda", "venue", "budget")), "Gallery moved row order: " + host.rowOrder);
        check(((CheckBox) host.viewsById.get("native.selection.budget")).isChecked(), "budget selection lost after moving sections");
        check("[\"budget\"]".equals(values.get("selected")), "values selection changed unexpectedly: " + values.get("selected"));
        check(moved.hadFocusInsideList && moved.restoredFocus == host.viewsById.get("native.row.budget"),
                "focus did not follow budget across section move");
        check(container.findFocus() == host.viewsById.get("native.row.budget"), "container focus not on moved budget row");

        // Focus budget's checkbox, then reverse sections (Done above To do).
        check(host.viewsById.get("native.selection.budget").requestFocus(), "could not focus budget checkbox");
        host.resetViews();
        SectionedLists.RenderResult reversed = renderer.render(container, loadList(dir, "sections_reversed.json"), values, host);
        check("Done".equals(host.sectionHeaders.get(0).getText()) && "To do".equals(host.sectionHeaders.get(1).getText()),
                "reversed section order mismatch");
        check(host.rowOrder.equals(List.of("venue", "budget", "agenda")), "reversed row order: " + host.rowOrder);
        check(((CheckBox) host.viewsById.get("native.selection.budget")).isChecked(), "budget selection lost after reversing sections");
        check(reversed.restoredFocus == host.viewsById.get("native.selection.budget"),
                "checkbox focus did not follow budget across section reversal");

        // 3. Prune removed/disabled selected IDs and clear focus cleanly when focused row disappears.
        values.put("selected", "[\"budget\",\"agenda\",\"venue\",\"todo\"]");
        check(host.viewsById.get("native.row.budget").requestFocus(), "focus budget before prune");
        host.resetViews();
        SectionedLists.RenderResult pruned = renderer.render(container, loadList(dir, "sections_pruned.json"), values, host);
        check("[\"venue\"]".equals(values.get("selected")),
                "removed/disabled/section IDs were not pruned cleanly: " + values.get("selected"));
        check(((CheckBox) host.viewsById.get("native.selection.venue")).isChecked(), "venue should remain checked");
        check(!((CheckBox) host.viewsById.get("native.selection.agenda")).isChecked(), "disabled agenda must not be checked");
        check(pruned.hadFocusInsideList && pruned.restoredFocus == null && container.findFocus() == null,
                "focus must be cleared cleanly when focused row is removed, not shifted to another row");
    }

    private static void testGalleryReorderBoundaryGatingAndFocus(Path dir) throws Exception {
        Build.VERSION.SDK_INT = 34;
        LinearLayout container = new LinearLayout();
        Map<String, String> values = new LinkedHashMap<>();
        FakeHost host = new FakeHost(values);
        SectionedLists renderer = new SectionedLists();

        JSONObject initial = loadList(dir, "reorder_initial.json");
        renderer.render(container, initial, values, host);
        check(host.rowOrder.equals(List.of("plan", "pack", "meet", "archived")), "initial reorder rows: " + host.rowOrder);

        Button planUp = (Button) host.viewsById.get("native.row.moveUp.plan");
        Button planDown = (Button) host.viewsById.get("native.row.moveDown.plan");
        Button packUp = (Button) host.viewsById.get("native.row.moveUp.pack");
        Button packDown = (Button) host.viewsById.get("native.row.moveDown.pack");
        Button meetUp = (Button) host.viewsById.get("native.row.moveUp.meet");
        Button meetDown = (Button) host.viewsById.get("native.row.moveDown.meet");
        Button archivedUp = (Button) host.viewsById.get("native.row.moveUp.archived");
        Button archivedDown = (Button) host.viewsById.get("native.row.moveDown.archived");

        // Boundary and disabled-neighbor disabling.
        check(!planUp.isEnabled() && planDown.isEnabled(), "first row boundary mismatch");
        check(packUp.isEnabled() && packDown.isEnabled(), "middle row boundary mismatch");
        check(meetUp.isEnabled() && !meetDown.isEnabled(), "row above disabled item must disable Move down");
        check(!archivedUp.isEnabled() && !archivedDown.isEnabled(), "disabled row must disable Move up and Move down");

        // TalkBack content descriptions.
        check("Move Plan the route up".equals(planUp.getContentDescription()), "plan up content description");
        check("Move Plan the route down".equals(planDown.getContentDescription()), "plan down content description");
        check("Move Pack supplies up".equals(packUp.getContentDescription()), "pack up content description");
        check("Move Pack supplies down".equals(packDown.getContentDescription()), "pack down content description");

        // Busy/modal/navigation gating disables controls and refuses clicks.
        host.canAct = false;
        renderer.setInteractive(false);
        check(!planDown.isEnabled() && !packUp.isEnabled() && !packDown.isEnabled() && !meetUp.isEnabled(),
                "setInteractive(false) must disable all reorder buttons");
        packUp.fireClickUnchecked();
        check(host.reorders.isEmpty(), "reorder action dispatched while gated");

        // Re-rendering while gated keeps all reorder buttons disabled.
        host.resetViews();
        renderer.render(container, initial, values, host);
        check(!((Button) host.viewsById.get("native.row.moveUp.pack")).isEnabled(),
                "rendering while gated must keep Move up disabled");

        // Re-enabling restores only valid non-boundary moves.
        host.canAct = true;
        renderer.setInteractive(true);
        planUp = (Button) host.viewsById.get("native.row.moveUp.plan");
        planDown = (Button) host.viewsById.get("native.row.moveDown.plan");
        packUp = (Button) host.viewsById.get("native.row.moveUp.pack");
        meetDown = (Button) host.viewsById.get("native.row.moveDown.meet");
        check(!planUp.isEnabled() && planDown.isEnabled() && packUp.isEnabled() && !meetDown.isEnabled(),
                "setInteractive(true) must preserve boundary disabling");

        // Trigger Move down on plan (recorded for Go verification).
        planDown.performClick();
        check(host.reorders.size() == 1, "expected 1 reorder after planDown");
        RecordedReorder downPayload = host.reorders.get(0);
        check("move".equals(downPayload.action) &&
                downPayload.values.equals(Map.of("row", "plan", "moveAfter", "pack")),
                "unexpected Move down payload: " + downPayload.action + " " + downPayload.values);
        renderer.clearPendingFocus();

        // Trigger Move up on pack, then render the updated order and verify focus preservation on pack.
        packUp.performClick();
        check(host.reorders.size() == 2, "expected 2 reorders after packUp");
        RecordedReorder upPayload = host.reorders.get(1);
        check("move".equals(upPayload.action) &&
                upPayload.values.equals(Map.of("row", "pack", "moveBefore", "plan")),
                "unexpected Move up payload: " + upPayload.action + " " + upPayload.values);

        host.resetViews();
        SectionedLists.RenderResult afterMove = renderer.render(container, loadList(dir, "reorder_after_pack_up.json"), values, host);
        check(host.rowOrder.equals(List.of("pack", "plan", "meet", "archived")), "reordered row order: " + host.rowOrder);
        check(afterMove.hadFocusInsideList && afterMove.restoredFocus == host.viewsById.get("native.row.pack"),
                "focus must land on moved row pack after refresh");
        check(container.findFocus() == host.viewsById.get("native.row.pack"), "container focus must be on pack");
        check(!((Button) host.viewsById.get("native.row.moveUp.pack")).isEnabled(), "pack at index 0 must disable Move up");
        check(((Button) host.viewsById.get("native.row.moveDown.pack")).isEnabled(), "pack at index 0 must enable Move down");

        // Export Java-emitted reorder actions for Go to dispatch into Gallery's real nativeui.Runtime.
        JSONArray exported = new JSONArray();
        for (RecordedReorder r : host.reorders) {
            JSONObject vals = new JSONObject();
            for (Map.Entry<String, String> e : r.values.entrySet()) vals.put(e.getKey(), e.getValue());
            exported.put(JSON.object("action", r.action, "values", vals));
        }
        Files.writeString(dir.resolve("emitted_reorders.json"), exported.toString(), StandardCharsets.UTF_8);
    }
}
