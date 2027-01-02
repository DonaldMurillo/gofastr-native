package dev.gofastr.nativeui;

import android.content.Context;
import android.graphics.Typeface;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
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
        final Map<String, TileHolder> tilePool = new LinkedHashMap<>();
        final List<TileHolder> freePool = new ArrayList<>();

        void clear() {
            focusedTileId = "";
            focusedControlTag = "";
            renderedColumns = 0;
            requestedColumns = 1;
            lastWidthPx = 0;
            generation++;
            gridRoot = null;
            focusTargets.clear();
            tilePool.clear();
            freePool.clear();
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

    static final class TileHolder {
        final LinearLayout card;
        final LinearLayout topRow;
        final CheckBox checkBox;
        final TextView iconView;
        final View topSpacer;
        final TextView badgeView;
        final TextView titleView;
        final TextView subtitleView;

        TileHolder(LinearLayout card, LinearLayout topRow, CheckBox checkBox, TextView iconView,
                   View topSpacer, TextView badgeView, TextView titleView, TextView subtitleView) {
            this.card = card;
            this.topRow = topRow;
            this.checkBox = checkBox;
            this.iconView = iconView;
            this.topSpacer = topSpacer;
            this.badgeView = badgeView;
            this.titleView = titleView;
            this.subtitleView = subtitleView;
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
                if (width == state.lastWidthPx || state.generation != generation) return;
                state.lastWidthPx = width;
                if (width <= 0 || columnsForWidthPx(width, host.density(), requestedColumns) == state.renderedColumns) return;
                host.post(() -> {
                    if (state.generation != generation || state.gridRoot != gridRoot) return;
                    int latestWidth = gridRoot.getWidth();
                    if (latestWidth <= 0) return;
                    int nextColumns = columnsForWidthPx(latestWidth, host.density(), requestedColumns);
                    if (nextColumns == state.renderedColumns) return;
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

        // Keep existing TileHolders by ID for reuse; unclaimed holders return to freePool.
        Map<String, TileHolder> previousById = new LinkedHashMap<>(state.tilePool);
        state.tilePool.clear();
        Set<String> incomingIds = new LinkedHashSet<>(items.size() * 2);
        for (JSONObject item : items) {
            String id = item.optString("id");
            if (!id.isEmpty()) incomingIds.add(id);
        }
        for (Map.Entry<String, TileHolder> entry : previousById.entrySet()) {
            if (!incomingIds.contains(entry.getKey())) {
                TileHolder stale = entry.getValue();
                detachFromParent(stale.card);
                if (state.freePool.size() < MAX_TILES) {
                    state.freePool.add(stale);
                }
            }
        }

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
                String id = item.optString("id");
                TileHolder holder = previousById.remove(id);
                if (holder == null && !state.freePool.isEmpty()) {
                    holder = state.freePool.remove(state.freePool.size() - 1);
                }
                if (holder == null) {
                    holder = createTileHolder(host);
                } else {
                    detachFromParent(holder.card);
                }
                bindTileHolder(host, holder, item, selectable, selectionKey, selectionMax,
                        values, selected, selectionMode, state, bindings);
                if (!id.isEmpty()) {
                    state.tilePool.put(id, holder);
                }
                rowLayout.addView(holder.card, cellParams);
            }
            gridRoot.addView(rowLayout, rowParams);
        }
    }

    private static void detachFromParent(View view) {
        if (view != null && view.getParent() instanceof ViewGroup) {
            ((ViewGroup) view.getParent()).removeView(view);
        }
    }

    private static TileHolder createTileHolder(Host host) {
        LinearLayout card = new LinearLayout(host.context());
        card.setOrientation(LinearLayout.VERTICAL);
        card.setMinimumHeight(host.dp(MIN_TILE_HEIGHT_DP));
        int pad = host.dp(12);
        card.setPadding(pad, pad, pad, pad);

        LinearLayout topRow = new LinearLayout(host.context());
        topRow.setOrientation(LinearLayout.HORIZONTAL);
        topRow.setGravity(Gravity.CENTER_VERTICAL);

        CheckBox checkBox = new CheckBox(host.context());
        topRow.addView(checkBox, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        TextView iconView = new TextView(host.context());
        iconView.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        iconView.setPadding(0, 0, host.dp(6), 0);
        topRow.addView(iconView, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        View topSpacer = new View(host.context());
        topSpacer.setFocusable(false);
        topSpacer.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        topRow.addView(topSpacer, new LinearLayout.LayoutParams(0, 1, 1f));

        TextView badgeView = new TextView(host.context());
        badgeView.setSingleLine(true);
        badgeView.setEllipsize(TextUtils.TruncateAt.END);
        topRow.addView(badgeView, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        card.addView(topRow, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        TextView titleView = new TextView(host.context());
        titleView.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        titleView.setMaxLines(2);
        titleView.setEllipsize(TextUtils.TruncateAt.END);
        card.addView(titleView, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        TextView subtitleView = new TextView(host.context());
        subtitleView.setMaxLines(2);
        subtitleView.setEllipsize(TextUtils.TruncateAt.END);
        LinearLayout.LayoutParams subtitleParams = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        subtitleParams.topMargin = host.dp(2);
        card.addView(subtitleView, subtitleParams);

        return new TileHolder(card, topRow, checkBox, iconView, topSpacer, badgeView, titleView, subtitleView);
    }

    private static void bindTileHolder(Host host, TileHolder holder, JSONObject item, boolean selectable,
                                       String selectionKey, int selectionMax, Map<String, String> values,
                                       LinkedHashSet<String> selected, boolean selectionMode,
                                       State state, Map<String, TileBinding> bindings) {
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

        LinearLayout card = holder.card;
        String tileTag = TILE_TAG_PREFIX + id;
        host.identify(card, tileTag);
        host.styleTile(card, isSelected, disabled);
        card.setSelected(isSelected);
        card.setAlpha(disabled ? 0.55f : 1f);
        card.setContentDescription(tileContentDescription(title, subtitle, metadata, selectable, isSelected, disabled));

        CheckBox activeCheckBox = null;
        boolean hasTopRow = selectable || !iconName.isEmpty() || !metadata.isEmpty();
        holder.topRow.setVisibility(hasTopRow ? View.VISIBLE : View.GONE);

        if (selectable) {
            CheckBox box = holder.checkBox;
            box.setVisibility(View.VISIBLE);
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
            } else {
                box.setOnFocusChangeListener(null);
            }
            box.setOnClickListener(v -> toggleSelection(host, id, disabled, selectionKey, selectionMax,
                    values, selected, bindings));
            activeCheckBox = box;
        } else {
            holder.checkBox.setVisibility(View.GONE);
            holder.checkBox.setTag(null);
            holder.checkBox.setOnClickListener(null);
            holder.checkBox.setOnFocusChangeListener(null);
        }

        if (!iconName.isEmpty()) {
            holder.iconView.setVisibility(View.VISIBLE);
            holder.iconView.setText("");
            host.styleIcon(holder.iconView, iconName, disabled);
        } else {
            holder.iconView.setVisibility(View.GONE);
            holder.iconView.setText("");
            holder.iconView.setCompoundDrawables(null, null, null, null);
        }

        if (!metadata.isEmpty()) {
            holder.badgeView.setVisibility(View.VISIBLE);
            holder.badgeView.setText(metadata);
            host.styleMetadata(holder.badgeView, disabled);
        } else {
            holder.badgeView.setVisibility(View.GONE);
            holder.badgeView.setText("");
        }

        holder.titleView.setText(title);
        host.styleTitle(holder.titleView, disabled);
        LinearLayout.LayoutParams titleParams = (LinearLayout.LayoutParams) holder.titleView.getLayoutParams();
        if (titleParams != null) {
            titleParams.topMargin = hasTopRow ? host.dp(4) : 0;
        }

        if (!subtitle.isEmpty()) {
            holder.subtitleView.setVisibility(View.VISIBLE);
            holder.subtitleView.setText(subtitle);
            host.styleSubtitle(holder.subtitleView, disabled);
        } else {
            holder.subtitleView.setVisibility(View.GONE);
            holder.subtitleView.setText("");
        }

        TileBinding binding = new TileBinding(id, title, subtitle, metadata, disabled, card, activeCheckBox);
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
        } else {
            card.setOnFocusChangeListener(null);
            card.setOnClickListener(null);
        }
    }

    private static void updateTileSelection(Host host, TileBinding binding, boolean nowSelected) {
        if (binding == null) return;
        binding.card.setSelected(nowSelected);
        host.styleTile(binding.card, nowSelected, binding.disabled);
        binding.card.setContentDescription(tileContentDescription(
                binding.title, binding.subtitle, binding.metadata, true, nowSelected, binding.disabled));
        if (binding.checkBox != null) {
            binding.checkBox.setChecked(nowSelected);
        }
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
        String clearedPrevious = null;
        boolean nowSelected;
        if (selected.contains(id)) {
            selected.remove(id);
            nowSelected = false;
        } else if (selectionMax == 1) {
            if (!selected.isEmpty()) {
                clearedPrevious = selected.iterator().next();
                selected.clear();
            }
            selected.add(id);
            nowSelected = true;
        } else if (selected.size() >= selectionMax) {
            if (target != null && target.checkBox != null) {
                target.checkBox.setChecked(false);
            }
            host.status("You can select up to " + selectionMax + " items.");
            return;
        } else {
            selected.add(id);
            nowSelected = true;
        }

        if (!selectionKey.isEmpty() && values != null) {
            values.put(selectionKey, encodeSelection(selected));
        }
        if (clearedPrevious != null && !clearedPrevious.equals(id)) {
            updateTileSelection(host, bindings.get(clearedPrevious), false);
        }
        updateTileSelection(host, target, nowSelected);
        host.onSelectionChanged();
    }
}
