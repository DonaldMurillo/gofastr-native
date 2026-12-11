package dev.gofastr.nativeui;

import android.content.Context;
import android.graphics.Typeface;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.LinearLayout;
import android.widget.TextView;
import org.json.JSONArray;
import org.json.JSONObject;
import java.util.ArrayList;
import java.util.Collection;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

/** Responsive native Android tile grid for shared Go collections (grid/v1). */
final class Grids {
    static final String CAPABILITY = "grid/v1";
    static final int MAX_COLUMNS = 6;
    static final int MAX_TILES = 128;
    static final int MIN_TILE_WIDTH_DP = 144;
    static final int GAP_DP = 8;
    static final int MIN_TILE_HEIGHT_DP = 84;
    static final int DEFAULT_MAX_SELECTION = 200;

    static final String TILE_TAG_PREFIX = "native.grid.tile.";
    static final String SELECT_TAG_PREFIX = "native.grid.select.";
    static final String ACTIONS_TAG_PREFIX = "native.grid.actions.";

    private Grids() {}

    interface Host {
        Context context();
        int dp(int value);
        float density();
        int availableWidthPx();
        boolean interactionsAllowed();
        void post(Runnable work);
        void onSelectionChanged();
        void status(String message);
        void navigate(String destination);
        void performRowAction(String rowId, String actionId);
        void showActionMenu(View anchor, List<JSONObject> actions, BooleanSupplier enabled, Consumer<JSONObject> onSelect);
        void identify(View view, String id);
        void styleHeader(TextView view);
        void styleFooter(TextView view);
        void styleEmptyContainer(LinearLayout container);
        void styleEmptyTitle(TextView view);
        void styleEmptyHint(TextView view);
        void styleTile(LinearLayout tile, boolean selected, boolean disabled);
        void styleTitle(TextView view, boolean disabled);
        void styleSubtitle(TextView view, boolean disabled);
        void styleMetadata(TextView view, boolean disabled);
        void styleCheckBox(CheckBox box);
        void styleIcon(TextView view, String iconName, boolean disabled);
        Button createActionButton(String label, String viewId, View.OnClickListener listener);
    }

    /** Retains focus identity and layout state for one grid across refreshes and reflows. */
    static final class State {
        String focusedTileId = "";
        String focusedControlTag = "";
        int renderedColumns;
        int requestedColumns = 1;
        int lastWidthPx;
        int generation;
        LinearLayout gridRoot;
        final Map<String, View> focusTargets = new LinkedHashMap<>();

        void clear() {
            focusedTileId = "";
            focusedControlTag = "";
            renderedColumns = 0;
            requestedColumns = 1;
            lastWidthPx = 0;
            generation++;
            gridRoot = null;
            focusTargets.clear();
        }

        boolean restoreFocus(String preferredTag) {
            if (preferredTag != null && !preferredTag.isEmpty()) {
                View exact = focusTargets.get(preferredTag);
                if (isFocusableTarget(exact)) {
                    focusedControlTag = preferredTag;
                    String tileId = tileIdFromTag(preferredTag);
                    if (!tileId.isEmpty()) focusedTileId = tileId;
                    exact.requestFocus();
                    return true;
                }
                String tileId = tileIdFromTag(preferredTag);
                if (!tileId.isEmpty()) {
                    View tile = focusTargets.get(TILE_TAG_PREFIX + tileId);
                    if (isFocusableTarget(tile)) {
                        focusedTileId = tileId;
                        focusedControlTag = TILE_TAG_PREFIX + tileId;
                        tile.requestFocus();
                        return true;
                    }
                }
            }
            if (!focusedControlTag.isEmpty()) {
                View exact = focusTargets.get(focusedControlTag);
                if (isFocusableTarget(exact)) {
                    exact.requestFocus();
                    return true;
                }
            }
            if (!focusedTileId.isEmpty()) {
                View tile = focusTargets.get(TILE_TAG_PREFIX + focusedTileId);
                if (isFocusableTarget(tile)) {
                    focusedControlTag = TILE_TAG_PREFIX + focusedTileId;
                    tile.requestFocus();
                    return true;
                }
            }
            focusedTileId = "";
            focusedControlTag = "";
            return false;
        }
    }

    private static final class TileBinding {
        final String id;
        final String title;
        final String subtitle;
        final String metadata;
        final boolean disabled;
        final LinearLayout card;
        final CheckBox checkBox;

        TileBinding(String id, String title, String subtitle, String metadata, boolean disabled,
                    LinearLayout card, CheckBox checkBox) {
            this.id = id;
            this.title = title;
            this.subtitle = subtitle;
            this.metadata = metadata;
            this.disabled = disabled;
            this.card = card;
            this.checkBox = checkBox;
        }
    }

    static int clampRequestedColumns(int requestedColumns) {
        return Math.max(1, Math.min(MAX_COLUMNS, requestedColumns));
    }

    static int columnsForWidthDp(int widthDp, int requestedColumns) {
        int maximum = clampRequestedColumns(requestedColumns);
        if (widthDp <= 0) return 1;
        int fits = Math.max(1, (widthDp + GAP_DP) / (MIN_TILE_WIDTH_DP + GAP_DP));
        return Math.min(maximum, fits);
    }

    static int columnsForWidthPx(int widthPx, float density, int requestedColumns) {
        if (widthPx <= 0 || density <= 0f) return 1;
        int widthDp = Math.round(widthPx / density);
        return columnsForWidthDp(widthDp, requestedColumns);
    }

    static int effectiveSelectionMaximum(JSONObject selection) {
        if (selection == null) return 0;
        int maximum = selection.optInt("maximum", 0);
        if (maximum <= 0) return DEFAULT_MAX_SELECTION;
        return Math.min(maximum, DEFAULT_MAX_SELECTION);
    }

    static String encodeSelection(Collection<String> selected) {
        JSONArray array = new JSONArray();
        for (String id : selected) array.put(id);
        return array.toString();
    }

    static String tileContentDescription(String title, String subtitle, String metadata,
                                         boolean selectable, boolean selected, boolean disabled) {
        StringBuilder out = new StringBuilder();
        appendPart(out, title);
        appendPart(out, subtitle);
        appendPart(out, metadata);
        if (disabled) {
            appendPart(out, "Unavailable");
        } else if (selectable) {
            appendPart(out, selected ? "Selected" : "Not selected");
        }
        return out.toString();
    }

    private static void appendPart(StringBuilder out, String part) {
        if (part == null || part.isEmpty()) return;
        if (out.length() > 0) out.append(", ");
        out.append(part);
    }

    static String tileIdFromTag(String tag) {
        if (tag == null) return "";
        if (tag.startsWith(TILE_TAG_PREFIX)) return tag.substring(TILE_TAG_PREFIX.length());
        if (tag.startsWith(SELECT_TAG_PREFIX)) return tag.substring(SELECT_TAG_PREFIX.length());
        if (tag.startsWith(ACTIONS_TAG_PREFIX)) return tag.substring(ACTIONS_TAG_PREFIX.length());
        return "";
    }

    private static boolean isFocusableTarget(View view) {
        return view != null && view.isEnabled() && view.isFocusable();
    }

    static void render(Host host, LinearLayout container, JSONObject list, Map<String, String> values,
                       boolean selectionMode, State state) {
        View currentFocus = container.findFocus();
        boolean hadFocus = captureFocus(currentFocus, state);
        container.removeAllViews();

        JSONObject grid = list.optJSONObject("grid");
        int requestedColumns = clampRequestedColumns(grid == null ? 1 : grid.optInt("columns", 1));
        state.requestedColumns = requestedColumns;
        int measuredWidth = container.getWidth();
        int initialWidth = measuredWidth > 0 ? measuredWidth : host.availableWidthPx();
        state.lastWidthPx = measuredWidth;
        int columns = columnsForWidthPx(initialWidth, host.density(), requestedColumns);
        state.renderedColumns = columns;
        final int generation = ++state.generation;

        String headerText = list.optString("header");
        if (!headerText.isEmpty()) {
            TextView header = new TextView(host.context());
            header.setText(headerText);
            host.styleHeader(header);
            container.addView(header, new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        }

        JSONArray rawItems = JSON.array(list, "rows");
        int count = Math.min(rawItems.length(), MAX_TILES);
        List<JSONObject> items = new ArrayList<>(count);
        Set<String> enabledIds = new LinkedHashSet<>();
        for (int i = 0; i < count; i++) {
            JSONObject item = rawItems.optJSONObject(i);
            if (item == null) continue;
            items.add(item);
            String id = item.optString("id");
            if (!id.isEmpty() && !item.optBoolean("disabled")) enabledIds.add(id);
        }

        JSONObject selection = list.optJSONObject("selection");
        String selectionKey = selection == null ? "" : selection.optString("key");
        int selectionMax = effectiveSelectionMaximum(selection);
        LinkedHashSet<String> selected = resolveSelection(selection, selectionKey, selectionMax, values, enabledIds);

        LinearLayout gridRoot = new LinearLayout(host.context());
        gridRoot.setOrientation(LinearLayout.VERTICAL);
        host.identify(gridRoot, "native.grid");
        state.gridRoot = gridRoot;
        container.addView(gridRoot, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        if (items.isEmpty()) {
            state.focusTargets.clear();
            String emptyText = list.optString("empty");
            if (!emptyText.isEmpty()) {
                LinearLayout empty = new LinearLayout(host.context());
                empty.setOrientation(LinearLayout.VERTICAL);
                empty.setGravity(Gravity.CENTER);
                host.styleEmptyContainer(empty);
                host.identify(empty, "native.grid.empty");
                String[] lines = emptyText.split("\n", 2);
                TextView heading = new TextView(host.context());
                heading.setText(lines[0]);
                heading.setGravity(Gravity.CENTER);
                host.styleEmptyTitle(heading);
                empty.addView(heading, new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                if (lines.length > 1) {
                    TextView hint = new TextView(host.context());
                    hint.setText(lines[1]);
                    hint.setGravity(Gravity.CENTER);
                    host.styleEmptyHint(hint);
                    empty.addView(hint, new LinearLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                }
                gridRoot.addView(empty, new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            }
        } else {
            populateGrid(host, gridRoot, items, columns, selection != null, selectionKey, selectionMax,
                    values, selected, selectionMode, state);
            gridRoot.addOnLayoutChangeListener((v, left, top, right, bottom, oldLeft, oldTop, oldRight, oldBottom) -> {
                int width = right - left;
                if (width <= 0 || width == state.lastWidthPx || state.generation != generation) return;
                state.lastWidthPx = width;
                int nextColumns = columnsForWidthPx(width, host.density(), requestedColumns);
                if (nextColumns == state.renderedColumns) return;
                host.post(() -> {
                    if (state.generation != generation || state.gridRoot != gridRoot) return;
                    reflow(host, gridRoot, items, nextColumns, selection != null, selectionKey, selectionMax,
                            values, selected, selectionMode, state);
                });
            });
        }

        String footerText = list.optString("footer");
        if (!footerText.isEmpty()) {
            TextView footer = new TextView(host.context());
            footer.setText(footerText);
            host.styleFooter(footer);
            container.addView(footer, new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        }

        if (hadFocus) {
            state.restoreFocus(state.focusedControlTag);
        } else if (!state.focusedTileId.isEmpty() && !isFocusableTarget(state.focusTargets.get(TILE_TAG_PREFIX + state.focusedTileId))) {
            state.focusedTileId = "";
            state.focusedControlTag = "";
        }
    }

    private static void reflow(Host host, LinearLayout gridRoot, List<JSONObject> items, int columns,
                               boolean selectable, String selectionKey, int selectionMax,
                               Map<String, String> values, LinkedHashSet<String> selected,
                               boolean selectionMode, State state) {
        View currentFocus = gridRoot.findFocus();
        boolean hadFocus = captureFocus(currentFocus, state);
        state.renderedColumns = columns;
        populateGrid(host, gridRoot, items, columns, selectable, selectionKey, selectionMax,
                values, selected, selectionMode, state);
        if (hadFocus) state.restoreFocus(state.focusedControlTag);
    }

    private static boolean captureFocus(View currentFocus, State state) {
        if (currentFocus == null) return false;
        Object tag = currentFocus.getTag();
        if (tag instanceof String) {
            String value = (String) tag;
            String tileId = tileIdFromTag(value);
            if (!tileId.isEmpty()) {
                state.focusedControlTag = value;
                state.focusedTileId = tileId;
                return true;
            }
        }
        return false;
    }

    private static LinkedHashSet<String> resolveSelection(JSONObject selection, String selectionKey,
                                                          int selectionMax, Map<String, String> values,
                                                          Set<String> enabledIds) {
        LinkedHashSet<String> selected = new LinkedHashSet<>();
        if (selection == null) return selected;
        JSONArray rawIds = JSON.array(selection, "selected");
        if (!selectionKey.isEmpty() && values != null) {
            String saved = values.get(selectionKey);
            if (saved != null) {
                try {
                    rawIds = new JSONArray(saved);
                } catch (Exception ignored) {
                    rawIds = new JSONArray();
                }
            }
        }
        for (int i = 0; i < rawIds.length(); i++) {
            String id = rawIds.optString(i);
            if (enabledIds.contains(id) && selected.size() < selectionMax) {
                selected.add(id);
            }
        }
        if (!selectionKey.isEmpty() && values != null) {
            String encoded = encodeSelection(selected);
            if (!encoded.equals(values.get(selectionKey))) {
                values.put(selectionKey, encoded);
            }
        }
        return selected;
    }

    private static void populateGrid(Host host, LinearLayout gridRoot, List<JSONObject> items, int columns,
                                     boolean selectable, String selectionKey, int selectionMax,
                                     Map<String, String> values, LinkedHashSet<String> selected,
                                     boolean selectionMode, State state) {
        gridRoot.removeAllViews();
        state.focusTargets.clear();
        int gapPx = host.dp(GAP_DP);
        int rowCount = (items.size() + columns - 1) / columns;
        Map<String, TileBinding> bindings = new LinkedHashMap<>();

        for (int r = 0; r < rowCount; r++) {
            LinearLayout rowLayout = new LinearLayout(host.context());
            rowLayout.setOrientation(LinearLayout.HORIZONTAL);
            rowLayout.setBaselineAligned(false);
            LinearLayout.LayoutParams rowParams = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            if (r < rowCount - 1) rowParams.bottomMargin = gapPx;

            for (int c = 0; c < columns; c++) {
                int index = r * columns + c;
                LinearLayout.LayoutParams cellParams = new LinearLayout.LayoutParams(
                        0, ViewGroup.LayoutParams.MATCH_PARENT, 1f);
                if (c > 0) cellParams.setMarginStart(gapPx);

                if (index >= items.size()) {
                    View spacer = new View(host.context());
                    spacer.setFocusable(false);
                    spacer.setClickable(false);
                    spacer.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
                    rowLayout.addView(spacer, cellParams);
                    continue;
                }

                JSONObject item = items.get(index);
                View tile = buildTile(host, item, selectable, selectionKey, selectionMax,
                        values, selected, selectionMode, state, bindings);
                rowLayout.addView(tile, cellParams);
            }
            gridRoot.addView(rowLayout, rowParams);
        }
    }

    private static View buildTile(Host host, JSONObject item, boolean selectable, String selectionKey,
                                  int selectionMax, Map<String, String> values, LinkedHashSet<String> selected,
                                  boolean selectionMode, State state, Map<String, TileBinding> bindings) {
        String id = item.optString("id");
        String title = item.optString("title");
        String subtitle = item.optString("subtitle");
        if (subtitle.isEmpty()) subtitle = item.optString("detail");
        String metadata = item.optString("metadata");
        if (metadata.isEmpty()) metadata = item.optString("badge");
        String iconName = item.optString("icon");
        String destination = item.optString("destination");
        boolean disabled = item.optBoolean("disabled");
        boolean isSelected = !disabled && selectable && selected.contains(id);
        List<JSONObject> rowActions = collectRowActions(item);

        LinearLayout card = new LinearLayout(host.context());
        card.setOrientation(LinearLayout.VERTICAL);
        card.setMinimumHeight(host.dp(MIN_TILE_HEIGHT_DP));
        int pad = host.dp(12);
        card.setPadding(pad, pad, pad, pad);
        String tileTag = TILE_TAG_PREFIX + id;
        host.identify(card, tileTag);
        host.styleTile(card, isSelected, disabled);
        card.setSelected(isSelected);
        card.setAlpha(disabled ? 0.55f : 1f);
        card.setContentDescription(tileContentDescription(title, subtitle, metadata, selectable, isSelected, disabled));

        CheckBox checkBox = null;
        boolean hasTopRow = selectable || !iconName.isEmpty() || !metadata.isEmpty() || !rowActions.isEmpty();
        if (hasTopRow) {
            LinearLayout topRow = new LinearLayout(host.context());
            topRow.setOrientation(LinearLayout.HORIZONTAL);
            topRow.setGravity(Gravity.CENTER_VERTICAL);

            if (selectable) {
                CheckBox box = new CheckBox(host.context());
                host.styleCheckBox(box);
                box.setChecked(isSelected);
                box.setEnabled(!disabled);
                box.setFocusable(!disabled);
                box.setContentDescription("Select " + title);
                String selectTag = SELECT_TAG_PREFIX + id;
                host.identify(box, selectTag);
                if (!disabled) {
                    state.focusTargets.put(selectTag, box);
                    box.setOnFocusChangeListener((v, hasFocus) -> {
                        if (hasFocus) {
                            state.focusedTileId = id;
                            state.focusedControlTag = selectTag;
                        }
                    });
                }
                box.setOnClickListener(v -> toggleSelection(host, id, disabled, selectionKey, selectionMax,
                        values, selected, bindings));
                topRow.addView(box, new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                checkBox = box;
            }

            if (!iconName.isEmpty()) {
                TextView icon = new TextView(host.context());
                icon.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
                host.styleIcon(icon, iconName, disabled);
                icon.setPadding(0, 0, host.dp(6), 0);
                topRow.addView(icon, new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            }

            View topSpacer = new View(host.context());
            topSpacer.setFocusable(false);
            topSpacer.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            topRow.addView(topSpacer, new LinearLayout.LayoutParams(0, 1, 1f));

            if (!metadata.isEmpty()) {
                TextView badge = new TextView(host.context());
                badge.setText(metadata);
                badge.setSingleLine(true);
                badge.setEllipsize(TextUtils.TruncateAt.END);
                host.styleMetadata(badge, disabled);
                topRow.addView(badge, new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            }

            if (!rowActions.isEmpty()) {
                String actionsTag = ACTIONS_TAG_PREFIX + id;
                Button actionsButton = host.createActionButton("Actions for " + title, actionsTag, v -> {
                    if (disabled || !host.interactionsAllowed()) return;
                    host.showActionMenu(v, rowActions,
                            () -> !disabled && host.interactionsAllowed(),
                            chosen -> {
                                if (!disabled && host.interactionsAllowed()) {
                                    host.performRowAction(id, chosen.optString("id"));
                                }
                            });
                });
                actionsButton.setEnabled(!disabled);
                actionsButton.setFocusable(!disabled);
                if (!disabled) {
                    state.focusTargets.put(actionsTag, actionsButton);
                    actionsButton.setOnFocusChangeListener((v, hasFocus) -> {
                        if (hasFocus) {
                            state.focusedTileId = id;
                            state.focusedControlTag = actionsTag;
                        }
                    });
                }
                topRow.addView(actionsButton, new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            }

            card.addView(topRow, new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        }

        TextView titleView = new TextView(host.context());
        titleView.setText(title);
        titleView.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        titleView.setMaxLines(2);
        titleView.setEllipsize(TextUtils.TruncateAt.END);
        host.styleTitle(titleView, disabled);
        LinearLayout.LayoutParams titleParams = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        if (hasTopRow) titleParams.topMargin = host.dp(4);
        card.addView(titleView, titleParams);

        if (!subtitle.isEmpty()) {
            TextView subtitleView = new TextView(host.context());
            subtitleView.setText(subtitle);
            subtitleView.setMaxLines(2);
            subtitleView.setEllipsize(TextUtils.TruncateAt.END);
            host.styleSubtitle(subtitleView, disabled);
            LinearLayout.LayoutParams subtitleParams = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            subtitleParams.topMargin = host.dp(2);
            card.addView(subtitleView, subtitleParams);
        }

        TileBinding binding = new TileBinding(id, title, subtitle, metadata, disabled, card, checkBox);
        bindings.put(id, binding);

        boolean interactive = !disabled && (!destination.isEmpty() || selectable);
        card.setEnabled(interactive);
        card.setClickable(interactive);
        card.setFocusable(interactive);
        if (interactive) {
            state.focusTargets.put(tileTag, card);
            card.setOnFocusChangeListener((v, hasFocus) -> {
                if (hasFocus) {
                    state.focusedTileId = id;
                    state.focusedControlTag = tileTag;
                }
            });
            card.setOnClickListener(v -> {
                if (disabled || !host.interactionsAllowed()) return;
                if (selectable && (selectionMode || destination.isEmpty())) {
                    toggleSelection(host, id, disabled, selectionKey, selectionMax, values, selected, bindings);
                } else if (!destination.isEmpty()) {
                    host.navigate(destination);
                }
            });
        }
        return card;
    }

    private static void toggleSelection(Host host, String id, boolean disabled, String selectionKey,
                                        int selectionMax, Map<String, String> values,
                                        LinkedHashSet<String> selected, Map<String, TileBinding> bindings) {
        TileBinding target = bindings.get(id);
        if (disabled || !host.interactionsAllowed() || selectionMax <= 0) {
            if (target != null && target.checkBox != null) {
                target.checkBox.setChecked(selected.contains(id));
            }
            return;
        }
        if (selected.contains(id)) {
            selected.remove(id);
        } else if (selectionMax == 1) {
            selected.clear();
            selected.add(id);
        } else if (selected.size() >= selectionMax) {
            if (target != null && target.checkBox != null) {
                target.checkBox.setChecked(false);
            }
            host.status("You can select up to " + selectionMax + " items.");
            return;
        } else {
            selected.add(id);
        }

        if (!selectionKey.isEmpty() && values != null) {
            values.put(selectionKey, encodeSelection(selected));
        }
        for (TileBinding binding : bindings.values()) {
            boolean nowSelected = !binding.disabled && selected.contains(binding.id);
            binding.card.setSelected(nowSelected);
            host.styleTile(binding.card, nowSelected, binding.disabled);
            binding.card.setContentDescription(tileContentDescription(
                    binding.title, binding.subtitle, binding.metadata, true, nowSelected, binding.disabled));
            if (binding.checkBox != null) {
                binding.checkBox.setChecked(nowSelected);
            }
        }
        host.onSelectionChanged();
    }

    private static List<JSONObject> collectRowActions(JSONObject item) {
        List<JSONObject> actions = new ArrayList<>();
        appendActions(actions, item.optJSONArray("actions"));
        appendActions(actions, item.optJSONArray("leadingActions"));
        appendActions(actions, item.optJSONArray("trailingActions"));
        return actions;
    }

    private static void appendActions(List<JSONObject> out, JSONArray array) {
        if (array == null) return;
        for (int i = 0; i < array.length(); i++) {
            JSONObject action = array.optJSONObject(i);
            if (action != null && !action.optString("id").isEmpty()) out.add(action);
        }
    }
}
