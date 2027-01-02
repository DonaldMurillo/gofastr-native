package dev.gofastr.nativeui;

import android.os.Build;
import android.view.View;
import android.view.ViewGroup;
import android.view.ViewParent;
import android.view.accessibility.AccessibilityNodeInfo;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.TextView;
import org.json.JSONArray;
import org.json.JSONObject;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

/** Shared sectioned-list and list-reorder rendering, selection pruning, and focus preservation. */
final class SectionedLists {
    static final String CAPABILITY_SECTIONED = "sectioned-list/v1";
    static final String CAPABILITY_REORDER = "list-reorder/v1";

    enum FocusKind { ROW, SELECTION, ACTIONS, MOVE_UP, MOVE_DOWN }

    static final class FocusTarget {
        final String rowId;
        final FocusKind kind;

        FocusTarget(String rowId, FocusKind kind) {
            this.rowId = rowId;
            this.kind = kind;
        }
    }

    private static final class RowViews {
        final View rowView;
        final CheckBox selectionView;
        final View actionsView;
        final Button moveUpView;
        final Button moveDownView;
        final boolean enabled;

        RowViews(View rowView, CheckBox selectionView, View actionsView, Button moveUpView, Button moveDownView, boolean enabled) {
            this.rowView = rowView;
            this.selectionView = selectionView;
            this.actionsView = actionsView;
            this.moveUpView = moveUpView;
            this.moveDownView = moveDownView;
            this.enabled = enabled;
        }
    }

    private static final class ReorderControl {
        final Button button;
        final boolean available;

        ReorderControl(Button button, boolean available) {
            this.button = button;
            this.available = available;
        }
    }

    static final class RowHandle {
        View focusView;
        View actionsView;
    }

    static final class RenderResult {
        final boolean hadFocusInsideList;
        final View restoredFocus;

        RenderResult(boolean hadFocusInsideList, View restoredFocus) {
            this.hadFocusInsideList = hadFocusInsideList;
            this.restoredFocus = restoredFocus;
        }
    }

    interface Host {
        boolean canAct();
        boolean selectionMode();
        TextView createListHeader(String text);
        TextView createSectionHeader(String id, String text);
        View createEmptyView(String emptyText);
        TextView createFooterView(String text);
        Button createPagingButton(String label, Runnable onClick);
        CheckBox createSelectionCheckBox(String rowId, String title, boolean checked, boolean enabled);
        Button createReorderButton(String label, String contentDescription, String viewId, boolean enabled, Runnable onClick);
        View createRowContent(JSONObject item, CheckBox checkBox, Button moveUp, Button moveDown, RowHandle handle);
        void onSelectionChanged(String key, String encodedJson);
        void onReorder(String action, Map<String, String> values);
        void onLoadMore(String key, String next);
        void addListChild(LinearLayout container, View child, boolean rowSpacing);
    }

    static final class FlatItem {
        static final int KIND_SECTION = 0;
        static final int KIND_ROW = 1;

        final int kind;
        final String sectionId;
        final String sectionHeader;
        final JSONObject row;
        final String rowId;
        final String upNeighbor;
        final String downNeighbor;

        private FlatItem(int kind, String sectionId, String sectionHeader,
                         JSONObject row, String rowId, String upNeighbor, String downNeighbor) {
            this.kind = kind;
            this.sectionId = sectionId;
            this.sectionHeader = sectionHeader;
            this.row = row;
            this.rowId = rowId;
            this.upNeighbor = upNeighbor;
            this.downNeighbor = downNeighbor;
        }

        static FlatItem section(String id, String header) {
            return new FlatItem(KIND_SECTION, id, header, null, "", "", "");
        }

        static FlatItem row(JSONObject row, String id, String upNeighbor, String downNeighbor) {
            return new FlatItem(KIND_ROW, "", "", row, id, upNeighbor, downNeighbor);
        }
    }

    private final Map<String, RowViews> renderedRows = new LinkedHashMap<>();
    private final Map<View, FocusTarget> viewToFocus = new java.util.IdentityHashMap<>();
    private final List<ReorderControl> reorderControls = new ArrayList<>();
    private String pendingFocusRowId;

    void rememberRowFocus(String rowId) {
        if (rowId != null && !rowId.isEmpty()) pendingFocusRowId = rowId;
    }

    void clearPendingFocus() {
        pendingFocusRowId = null;
    }

    private java.util.function.Consumer<Boolean> interactiveListener;

    void setInteractiveListener(java.util.function.Consumer<Boolean> listener) {
        interactiveListener = listener;
    }

    void setInteractive(boolean canAct) {
        for (ReorderControl control : reorderControls) {
            control.button.setEnabled(canAct && control.available);
        }
        if (interactiveListener != null) {
            interactiveListener.accept(canAct);
        }
    }

    RenderResult render(LinearLayout container, JSONObject list, Map<String, String> values, Host host) {
        FocusTarget keyboardFocus = captureKeyboardFocus(container);
        FocusTarget accessibilityFocus = container.hasWindowFocus()
                ? matchFocus(container, findAccessibilityFocus(container)) : null;
        boolean hadKeyboardFocus = keyboardFocus != null;
        container.removeAllViews();
        renderedRows.clear();
        viewToFocus.clear();
        reorderControls.clear();
        if (list == null) return new RenderResult(hadKeyboardFocus, null);

        String headerText = list.optString("header");
        if (!headerText.isEmpty()) {
            host.addListChild(container, host.createListHeader(headerText), false);
        }

        JSONArray sections = JSON.array(list, "sections");
        boolean sectioned = sections.length() > 0;
        List<JSONObject> orderedRows = collectOrderedRows(list, sections, sectioned);

        JSONObject selection = list.optJSONObject("selection");
        LinkedHashSet<String> selected = reconcileSelection(selection, orderedRows, values);

        if (orderedRows.isEmpty() && !list.optString("empty").isEmpty()) {
            host.addListChild(container, host.createEmptyView(list.optString("empty")), false);
        }

        if (sectioned) {
            for (int i = 0; i < sections.length(); i++) {
                JSONObject section = sections.optJSONObject(i);
                if (section == null) continue;
                JSONArray sectionRows = JSON.array(section, "rows");
                if (sectionRows.length() == 0) continue;
                String sectionId = section.optString("id");
                String sectionHeader = section.optString("header");
                TextView heading = host.createSectionHeader(sectionId, sectionHeader);
                markAccessibilityHeading(heading);
                host.addListChild(container, heading, false);
                renderRows(container, sectionRows, "", selection, selected, host);
            }
        } else {
            String reorderAction = list.optString("reorderAction");
            renderRows(container, JSON.array(list, "rows"), reorderAction, selection, selected, host);
        }

        String footerText = list.optString("footer");
        if (!footerText.isEmpty()) {
            host.addListChild(container, host.createFooterView(footerText), false);
        }

        JSONObject paging = list.optJSONObject("paging");
        if (paging != null && !paging.optString("next").isEmpty()) {
            String pagingKey = paging.optString("key");
            String next = paging.optString("next");
            host.addListChild(container, host.createPagingButton(paging.optString("label"), () -> host.onLoadMore(pagingKey, next)), false);
        }

        View restored = restoreFocus(keyboardFocus, false);
        restoreFocus(accessibilityFocus, true);
        return new RenderResult(hadKeyboardFocus, restored);
    }

    private void renderRows(LinearLayout container, JSONArray items, String reorderAction,
            JSONObject selection, LinkedHashSet<String> selected, Host host) {
        boolean showSelection = selection != null && (host.selectionMode() || !selected.isEmpty());
        String selectionKey = selection == null ? "" : selection.optString("key");
        boolean reorderable = !reorderAction.isEmpty();
        boolean canAct = host.canAct();

        for (int i = 0; i < items.length(); i++) {
            JSONObject item = items.optJSONObject(i);
            if (item == null) continue;
            String id = item.optString("id");
            String title = item.optString("title");
            boolean disabled = item.optBoolean("disabled");

            CheckBox check = null;
            if (showSelection) {
                check = host.createSelectionCheckBox(id, title, selected.contains(id), !disabled);
                check.setOnCheckedChangeListener((view, checked) -> {
                    if (checked) selected.add(id);
                    else selected.remove(id);
                    host.onSelectionChanged(selectionKey, encodeSelection(selected));
                });
            }

            Button moveUp = null;
            Button moveDown = null;
            if (reorderable) {
                String upNeighbor = moveNeighbor(items, i, -1);
                String downNeighbor = moveNeighbor(items, i, 1);
                boolean canMoveUp = !upNeighbor.isEmpty();
                boolean canMoveDown = !downNeighbor.isEmpty();
                moveUp = host.createReorderButton(
                        "Move up",
                        "Move " + title + " up",
                        "native.row.moveUp." + id,
                        canAct && canMoveUp,
                        () -> submitReorder(reorderAction, id, "moveBefore", upNeighbor, host));
                moveDown = host.createReorderButton(
                        "Move down",
                        "Move " + title + " down",
                        "native.row.moveDown." + id,
                        canAct && canMoveDown,
                        () -> submitReorder(reorderAction, id, "moveAfter", downNeighbor, host));
                reorderControls.add(new ReorderControl(moveUp, canMoveUp));
                reorderControls.add(new ReorderControl(moveDown, canMoveDown));
            }

            RowHandle handle = new RowHandle();
            View rowView = host.createRowContent(item, check, moveUp, moveDown, handle);
            host.addListChild(container, rowView, true);

            if (!id.isEmpty()) {
                renderedRows.put(id, new RowViews(handle.focusView, check, handle.actionsView, moveUp, moveDown, !disabled));
                if (handle.focusView != null) viewToFocus.put(handle.focusView, new FocusTarget(id, FocusKind.ROW));
                if (check != null) viewToFocus.put(check, new FocusTarget(id, FocusKind.SELECTION));
                if (handle.actionsView != null) viewToFocus.put(handle.actionsView, new FocusTarget(id, FocusKind.ACTIONS));
                if (moveUp != null) viewToFocus.put(moveUp, new FocusTarget(id, FocusKind.MOVE_UP));
                if (moveDown != null) viewToFocus.put(moveDown, new FocusTarget(id, FocusKind.MOVE_DOWN));
            }
        }
    }

    private void submitReorder(String action, String rowId, String directionKey, String neighborId, Host host) {
        if (!host.canAct() || action.isEmpty() || rowId.isEmpty() || neighborId.isEmpty()) return;
        RowViews row = renderedRows.get(rowId);
        if (row != null) {
            View move = directionKey.equals("moveBefore") ? row.moveUpView : row.moveDownView;
            // The busy state disables the button and may clear keyboard focus before render.
            if (move != null && move.isFocused()) rememberRowFocus(rowId);
        }
        Map<String, String> extra = new LinkedHashMap<>();
        extra.put("row", rowId);
        extra.put(directionKey, neighborId);
        host.onReorder(action, extra);
    }

    FocusTarget captureKeyboardFocus(ViewGroup container) {
        String pendingRowId = pendingFocusRowId;
        pendingFocusRowId = null;
        if (container == null) {
            return pendingRowId == null ? null : new FocusTarget(pendingRowId, FocusKind.ROW);
        }
        View root = container.getRootView();
        View focused = root == null ? null : root.findFocus();
        if (focused == null) {
            return pendingRowId == null ? null : new FocusTarget(pendingRowId, FocusKind.ROW);
        }
        if (focused != container.findFocus()) return null;
        FocusTarget target = matchFocus(container, focused);
        if (target != null && target.rowId.equals(pendingRowId)) {
            return new FocusTarget(pendingRowId, FocusKind.ROW);
        }
        return target;
    }

    FocusTarget captureAccessibilityFocus(ViewGroup container) {
        if (container == null || !container.hasWindowFocus()) return null;
        return matchFocus(container, findAccessibilityFocus(container));
    }

    private static View findAccessibilityFocus(View view) {
        if (view.isAccessibilityFocused()) return view;
        if (view instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) view;
            for (int i = 0; i < group.getChildCount(); i++) {
                View focused = findAccessibilityFocus(group.getChildAt(i));
                if (focused != null) return focused;
            }
        }
        return null;
    }

    private FocusTarget matchFocus(ViewGroup container, View focused) {
        for (View cursor = focused; cursor != null && cursor != container; ) {
            FocusTarget matched = matchRenderedView(cursor);
            if (matched != null) return matched;
            ViewParent parent = cursor.getParent();
            cursor = parent instanceof View ? (View) parent : null;
        }
        return null;
    }

    private FocusTarget matchRenderedView(View view) {
        FocusTarget direct = viewToFocus.get(view);
        if (direct != null) return direct;
        Object tag = view.getTag();
        if (!(tag instanceof String)) return null;
        String id = (String) tag;
        if (id.startsWith("native.row.moveUp.")) return new FocusTarget(id.substring("native.row.moveUp.".length()), FocusKind.MOVE_UP);
        if (id.startsWith("native.row.moveDown.")) return new FocusTarget(id.substring("native.row.moveDown.".length()), FocusKind.MOVE_DOWN);
        if (id.startsWith("native.row.actions.")) return new FocusTarget(id.substring("native.row.actions.".length()), FocusKind.ACTIONS);
        if (id.startsWith("native.selection.")) return new FocusTarget(id.substring("native.selection.".length()), FocusKind.SELECTION);
        if (id.startsWith("native.row.")) return new FocusTarget(id.substring("native.row.".length()), FocusKind.ROW);
        return null;
    }

    private View restoreFocus(FocusTarget target, boolean accessibility) {
        if (target == null) return null;
        RowViews views = renderedRows.get(target.rowId);
        if (views == null) return null;
        return restoreTarget(views.rowView, views.selectionView, views.actionsView, views.moveUpView, views.moveDownView, views.enabled, target, accessibility);
    }

    static View restoreTarget(View rowView, CheckBox selectionView, View actionsView, Button moveUpView, Button moveDownView,
                              boolean enabled, FocusTarget target, boolean accessibility) {
        if (target == null || (!accessibility && !enabled)) return null;
        View preferred = null;
        switch (target.kind) {
            case SELECTION: preferred = selectionView; break;
            case ACTIONS: preferred = actionsView; break;
            case MOVE_UP: preferred = moveUpView; break;
            case MOVE_DOWN: preferred = moveDownView; break;
            case ROW: default: preferred = rowView; break;
        }
        boolean moveControl = target.kind == FocusKind.MOVE_UP || target.kind == FocusKind.MOVE_DOWN;
        if (preferred != null && (!moveControl || preferred.isEnabled()) && requestFocus(preferred, accessibility)) {
            return preferred;
        }
        if (rowView != preferred && requestFocus(rowView, accessibility)) {
            return rowView;
        }
        return null;
    }

    private static boolean requestFocus(View view, boolean accessibility) {
        if (view == null) return false;
        if (accessibility) {
            return view.performAccessibilityAction(AccessibilityNodeInfo.ACTION_ACCESSIBILITY_FOCUS, null);
        }
        return view.isEnabled() && view.requestFocus();
    }

    static int totalRowCount(JSONObject list) {
        if (list == null) return 0;
        JSONArray sections = JSON.array(list, "sections");
        if (sections.length() > 0) {
            int count = 0;
            for (int i = 0; i < sections.length(); i++) {
                JSONObject section = sections.optJSONObject(i);
                if (section != null) count += JSON.array(section, "rows").length();
            }
            return count;
        }
        return JSON.array(list, "rows").length();
    }

    static List<FlatItem> flattenItems(JSONObject list, List<JSONObject> orderedRowsOut) {
        List<FlatItem> flat = new ArrayList<>();
        if (list == null) return flat;
        JSONArray sections = JSON.array(list, "sections");
        if (sections.length() > 0) {
            for (int i = 0; i < sections.length(); i++) {
                JSONObject section = sections.optJSONObject(i);
                if (section == null) continue;
                JSONArray sectionRows = JSON.array(section, "rows");
                if (sectionRows.length() == 0) continue;
                flat.add(FlatItem.section(section.optString("id"), section.optString("header")));
                for (int j = 0; j < sectionRows.length(); j++) {
                    JSONObject row = sectionRows.optJSONObject(j);
                    if (row == null) continue;
                    if (orderedRowsOut != null) orderedRowsOut.add(row);
                    flat.add(FlatItem.row(row, row.optString("id"), "", ""));
                }
            }
            return flat;
        }
        String reorderAction = list.optString("reorderAction");
        boolean reorderable = !reorderAction.isEmpty();
        JSONArray rows = JSON.array(list, "rows");
        for (int i = 0; i < rows.length(); i++) {
            JSONObject row = rows.optJSONObject(i);
            if (row == null) continue;
            if (orderedRowsOut != null) orderedRowsOut.add(row);
            String up = reorderable ? moveNeighbor(rows, i, -1) : "";
            String down = reorderable ? moveNeighbor(rows, i, 1) : "";
            flat.add(FlatItem.row(row, row.optString("id"), up, down));
        }
        return flat;
    }

    private static List<JSONObject> collectOrderedRows(JSONObject list, JSONArray sections, boolean sectioned) {
        List<JSONObject> ordered = new ArrayList<>();
        if (sectioned) {
            for (int i = 0; i < sections.length(); i++) {
                JSONObject section = sections.optJSONObject(i);
                if (section == null) continue;
                JSONArray sectionRows = JSON.array(section, "rows");
                for (int j = 0; j < sectionRows.length(); j++) {
                    JSONObject row = sectionRows.optJSONObject(j);
                    if (row != null) ordered.add(row);
                }
            }
            return ordered;
        }
        JSONArray rows = JSON.array(list, "rows");
        for (int i = 0; i < rows.length(); i++) {
            JSONObject row = rows.optJSONObject(i);
            if (row != null) ordered.add(row);
        }
        return ordered;
    }

    static LinkedHashSet<String> reconcileSelection(JSONObject selection, List<JSONObject> orderedRows, Map<String, String> values) {
        LinkedHashSet<String> kept = new LinkedHashSet<>();
        if (selection == null) return kept;
        Set<String> enabledIds = new LinkedHashSet<>();
        for (JSONObject row : orderedRows) {
            if (row == null || row.optBoolean("disabled")) continue;
            String id = row.optString("id");
            if (!id.isEmpty()) enabledIds.add(id);
        }
        String key = selection.optString("key");
        int maximum = selection.optInt("maximum", 0);
        JSONArray candidates = JSON.array(selection, "selected");
        if (!key.isEmpty() && values != null && values.containsKey(key)) {
            String saved = values.get(key);
            if (saved != null) {
                try { candidates = new JSONArray(saved); }
                catch (Exception ignored) {}
            }
        }
        for (int i = 0; i < candidates.length(); i++) {
            String id = candidates.optString(i);
            if (id.isEmpty() || !enabledIds.contains(id)) continue;
            if (maximum > 0 && kept.size() >= maximum && !kept.contains(id)) continue;
            kept.add(id);
        }
        if (!key.isEmpty() && values != null) {
            values.put(key, encodeSelection(kept));
        }
        return kept;
    }

    static String encodeSelection(Set<String> ids) {
        JSONArray array = new JSONArray();
        for (String id : ids) array.put(id);
        return array.toString();
    }

    static String moveNeighbor(JSONArray rows, int index, int offset) {
        if (rows == null || index < 0 || index >= rows.length() || (offset != -1 && offset != 1)) return "";
        JSONObject row = rows.optJSONObject(index);
        if (row == null || row.optBoolean("disabled") || row.optString("id").isEmpty()) return "";
        int neighborIndex = index + offset;
        if (neighborIndex < 0 || neighborIndex >= rows.length()) return "";
        JSONObject neighbor = rows.optJSONObject(neighborIndex);
        if (neighbor == null || neighbor.optBoolean("disabled") || neighbor.optString("id").isEmpty()) return "";
        return neighbor.optString("id");
    }

    static void markAccessibilityHeading(View view) {
        if (view == null) return;
        if (Build.VERSION.SDK_INT >= 28) {
            Api28.setAccessibilityHeading(view, true);
        }
    }

    // Keep the API 28 heading method behind the SDK version check.
    private static final class Api28 {
        static void setAccessibilityHeading(View view, boolean heading) {
            view.setAccessibilityHeading(heading);
        }
    }
}
