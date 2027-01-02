package dev.gofastr.nativeui;

import android.content.res.ColorStateList;
import android.graphics.Typeface;
import android.text.TextUtils;
import android.view.Gravity;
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
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

/** Native Android sortable table renderer for table/v1 screens. */
final class Tables {
    static final String CAPABILITY = "table/v1";
    static final String SORT_TEXT = "text";
    static final String SORT_INTEGER = "integer";
    static final String DEFAULT_EMPTY = "No rows.";

    static final class Column {
        final String id;
        final String label;
        final String sort;

        Column(String id, String label, String sort) {
            this.id = id == null ? "" : id;
            this.label = label == null ? "" : label;
            this.sort = sort == null ? "" : sort;
        }

        boolean sortable() {
            return SORT_TEXT.equals(sort) || SORT_INTEGER.equals(sort);
        }
    }

    static final class Row {
        final String id;
        final List<String> cells;
        final String destination;
        final boolean disabled;

        Row(String id, List<String> cells, String destination, boolean disabled) {
            this.id = id == null ? "" : id;
            this.cells = cells;
            this.destination = destination == null ? "" : destination;
            this.disabled = disabled;
        }
    }

    static final class Order {
        static final Order NONE = new Order("", false);
        final String column;
        final boolean descending;

        Order(String column, boolean descending) {
            this.column = column == null ? "" : column;
            this.descending = !this.column.isEmpty() && descending;
        }

        @Override public boolean equals(Object other) {
            if (this == other) return true;
            if (!(other instanceof Order)) return false;
            Order o = (Order) other;
            return descending == o.descending && column.equals(o.column);
        }

        @Override public int hashCode() {
            return Objects.hash(column, descending);
        }
    }

    static final class Header {
        final String label;
        final String contentDescription;

        Header(String label, String contentDescription) {
            this.label = label;
            this.contentDescription = contentDescription;
        }
    }

    /** Local sort, selection and scroll state for one mounted table screen. */
    static final class State {
        String route = "";
        boolean initialized;
        List<Column> columns = Collections.emptyList();
        List<Row> rows = Collections.emptyList();
        Map<String, Row> rowsById = Collections.emptyMap();
        List<Row> cachedOrdered;
        String empty = DEFAULT_EMPTY;
        String selectionKey = "";
        boolean hasSelection;
        Order order = Order.NONE;
        String selectedRowId = "";
        int scrollX;

        boolean isSameRoute(String nextRoute) {
            return initialized && route.equals(nextRoute == null ? "" : nextRoute);
        }

        void apply(String nextRoute, JSONObject tableJson, Map<String, String> values) {
            String normalizedRoute = nextRoute == null ? "" : nextRoute;
            List<Column> nextColumns = parseColumns(tableJson);
            List<Row> nextRows = parseRows(tableJson, nextColumns.size());
            Map<String, Row> nextById = indexRows(nextRows);
            String rawEmpty = tableJson == null ? "" : tableJson.optString("empty");
            String nextEmpty = rawEmpty.isEmpty() ? DEFAULT_EMPTY : rawEmpty;

            JSONObject selectionObj = tableJson == null ? null : tableJson.optJSONObject("selection");
            String nextSelectionKey = selectionObj == null ? "" : selectionObj.optString("key");
            boolean nextHasSelection = !nextSelectionKey.isEmpty();

            JSONObject orderObj = tableJson == null ? null : tableJson.optJSONObject("order");
            String orderColumn = orderObj == null ? "" : orderObj.optString("column");
            boolean orderDescending = orderObj != null && orderObj.optBoolean("descending");
            Order parsedOrder = canSort(nextColumns, orderColumn) ? new Order(orderColumn, orderDescending) : Order.NONE;

            if (isSameRoute(normalizedRoute)) {
                if (!this.order.column.isEmpty() && !canSort(nextColumns, this.order.column)) {
                    this.order = parsedOrder;
                }
                if (!this.selectedRowId.isEmpty() && !isEnabledRow(nextById, this.selectedRowId)) {
                    this.selectedRowId = "";
                }
            } else {
                this.order = parsedOrder;
                String initialSelected = "";
                if (nextHasSelection && values != null && values.containsKey(nextSelectionKey)) {
                    initialSelected = decodeSelection(values.get(nextSelectionKey));
                } else if (selectionObj != null) {
                    JSONArray picked = JSON.array(selectionObj, "selected");
                    if (picked.length() == 1) initialSelected = picked.optString(0);
                }
                this.selectedRowId = isEnabledRow(nextById, initialSelected) ? initialSelected : "";
                this.scrollX = 0;
            }

            this.route = normalizedRoute;
            this.columns = nextColumns;
            this.rows = nextRows;
            this.rowsById = nextById;
            this.cachedOrdered = null;
            this.empty = nextEmpty;
            this.selectionKey = nextSelectionKey;
            this.hasSelection = nextHasSelection;
            this.initialized = true;

            syncSelectionValue(values);
        }

        boolean sort(String columnId, BooleanSupplier allowed) {
            if (allowed != null && !allowed.getAsBoolean()) return false;
            if (!canSort(columns, columnId)) return false;
            boolean nextDescending = order.column.equals(columnId) && !order.descending;
            order = new Order(columnId, nextDescending);
            cachedOrdered = null;
            return true;
        }

        boolean selectRow(String rowId, boolean toggleIfSelected, Map<String, String> values, BooleanSupplier allowed) {
            if (allowed != null && !allowed.getAsBoolean()) return false;
            if (rowId == null || rowId.isEmpty()) {
                boolean changed = !selectedRowId.isEmpty();
                selectedRowId = "";
                syncSelectionValue(values);
                return changed;
            }
            if (!isEnabledRow(rowsById, rowId)) return false;
            String next = (toggleIfSelected && rowId.equals(selectedRowId)) ? "" : rowId;
            boolean changed = !next.equals(selectedRowId);
            selectedRowId = next;
            syncSelectionValue(values);
            return changed;
        }

        String activateRow(String rowId, Map<String, String> values, BooleanSupplier allowed) {
            if (allowed != null && !allowed.getAsBoolean()) return "";
            Row row = findRow(rowId);
            if (row == null || row.disabled) return "";
            if (!row.destination.isEmpty()) {
                selectRow(row.id, false, values, allowed);
                return row.destination;
            }
            selectRow(row.id, true, values, allowed);
            return "";
        }

        List<Row> orderedRows() {
            if (cachedOrdered != null) return cachedOrdered;
            int n = rows.size();
            int columnIndex = sortColumnIndex(columns, order.column);
            if (columnIndex < 0 || n <= 1) {
                cachedOrdered = new ArrayList<>(rows);
                return cachedOrdered;
            }
            boolean numeric = SORT_INTEGER.equals(columns.get(columnIndex).sort);
            boolean descending = order.descending;
            if (numeric) {
                // Pre-parse integer sort keys once (O(N)) instead of O(N log N) inside comparator.
                Integer[] indices = new Integer[n];
                long[] keys = new long[n];
                boolean[] valid = new boolean[n];
                String[] texts = new String[n];
                for (int i = 0; i < n; i++) {
                    indices[i] = i;
                    Row r = rows.get(i);
                    String cell = columnIndex < r.cells.size() ? r.cells.get(columnIndex) : "";
                    texts[i] = cell;
                    try {
                        keys[i] = Long.parseLong(cell);
                        valid[i] = true;
                    } catch (NumberFormatException ignored) {
                        valid[i] = false;
                    }
                }
                java.util.Arrays.sort(indices, (ia, ib) -> {
                    int li = descending ? ib : ia;
                    int ri = descending ? ia : ib;
                    if (valid[li] && valid[ri]) {
                        return Long.compare(keys[li], keys[ri]);
                    }
                    return compareText(texts[li], texts[ri]);
                });
                List<Row> result = new ArrayList<>(n);
                for (int i = 0; i < n; i++) {
                    result.add(rows.get(indices[i]));
                }
                cachedOrdered = result;
                return result;
            }
            List<Row> result = new ArrayList<>(rows);
            Collections.sort(result, (a, b) -> {
                Row leftRow = descending ? b : a;
                Row rightRow = descending ? a : b;
                String left = columnIndex < leftRow.cells.size() ? leftRow.cells.get(columnIndex) : "";
                String right = columnIndex < rightRow.cells.size() ? rightRow.cells.get(columnIndex) : "";
                return compareText(left, right);
            });
            cachedOrdered = result;
            return result;
        }

        Header header(Column col) {
            if (!col.sortable()) return new Header(col.label, col.label);
            if (!order.column.equals(col.id)) return new Header(col.label, "Sort by " + col.label);
            if (order.descending) return new Header("\u2193 " + col.label, "Sort by " + col.label + ", descending");
            return new Header("\u2191 " + col.label, "Sort by " + col.label + ", ascending");
        }

        String rowAccessibilityDescription(Row row) {
            StringBuilder description = new StringBuilder();
            for (int i = 0; i < columns.size(); i++) {
                if (i > 0) description.append(", ");
                String value = i < row.cells.size() ? row.cells.get(i) : "";
                description.append(columns.get(i).label).append(": ").append(value);
            }
            if (row.id.equals(selectedRowId)) description.append(", selected");
            if (row.disabled) description.append(", unavailable");
            return description.toString();
        }

        boolean hasAnyDestination() {
            for (Row row : rows) {
                if (!row.destination.isEmpty()) return true;
            }
            return false;
        }

        private Row findRow(String rowId) {
            if (rowId == null || rowId.isEmpty()) return null;
            return rowsById.get(rowId);
        }

        private void syncSelectionValue(Map<String, String> values) {
            if (hasSelection && values != null) {
                values.put(selectionKey, encodeSelection(selectedRowId));
            }
        }
    }

    static Map<String, Row> indexRows(List<Row> rows) {
        if (rows.isEmpty()) return Collections.emptyMap();
        Map<String, Row> map = new java.util.HashMap<>(rows.size() * 2);
        for (Row row : rows) {
            if (!row.id.isEmpty() && !map.containsKey(row.id)) {
                map.put(row.id, row);
            }
        }
        return map;
    }

    static List<Column> parseColumns(JSONObject tableJson) {
        JSONArray array = JSON.array(tableJson, "columns");
        List<Column> result = new ArrayList<>(array.length());
        for (int i = 0; i < array.length(); i++) {
            JSONObject item = array.optJSONObject(i);
            if (item == null) continue;
            result.add(new Column(item.optString("id"), item.optString("label"), item.optString("sort")));
        }
        return result;
    }

    static List<Row> parseRows(JSONObject tableJson, int columnCount) {
        JSONArray array = JSON.array(tableJson, "rows");
        List<Row> result = new ArrayList<>(array.length());
        for (int i = 0; i < array.length(); i++) {
            JSONObject item = array.optJSONObject(i);
            if (item == null) continue;
            JSONArray rawCells = JSON.array(item, "cells");
            List<String> cells = new ArrayList<>(columnCount);
            for (int c = 0; c < columnCount; c++) {
                cells.add(c < rawCells.length() ? rawCells.optString(c) : "");
            }
            result.add(new Row(item.optString("id"), cells, item.optString("destination"), item.optBoolean("disabled")));
        }
        return result;
    }

    static boolean canSort(List<Column> columns, String columnId) {
        return sortColumnIndex(columns, columnId) >= 0;
    }

    static int sortColumnIndex(List<Column> columns, String columnId) {
        if (columnId == null || columnId.isEmpty()) return -1;
        for (int i = 0; i < columns.size(); i++) {
            Column col = columns.get(i);
            if (col.id.equals(columnId) && col.sortable()) return i;
        }
        return -1;
    }

    static boolean isEnabledRow(Map<String, Row> rowsById, String rowId) {
        if (rowId == null || rowId.isEmpty()) return false;
        Row row = rowsById.get(rowId);
        return row != null && !row.disabled;
    }

    static boolean isEnabledRow(List<Row> rows, String rowId) {
        if (rowId == null || rowId.isEmpty()) return false;
        for (Row row : rows) {
            if (row.id.equals(rowId)) return !row.disabled;
        }
        return false;
    }

    /** Unicode code-point comparison, matching Go's UTF-8 strings.Compare. */
    static int compareText(String a, String b) {
        int i = 0, j = 0, na = a.length(), nb = b.length();
        while (i < na && j < nb) {
            int ca = a.codePointAt(i);
            int cb = b.codePointAt(j);
            if (ca != cb) return Integer.compare(ca, cb);
            i += Character.charCount(ca);
            j += Character.charCount(cb);
        }
        return Integer.compare(na - i, nb - j);
    }

    static String encodeSelection(String rowId) {
        if (rowId == null || rowId.isEmpty()) return "[]";
        JSONArray array = new JSONArray();
        array.put(rowId);
        return array.toString();
    }

    static String decodeSelection(String encoded) {
        if (encoded == null || encoded.isEmpty()) return "";
        try {
            JSONArray array = new JSONArray(encoded);
            if (array.length() == 1) return array.optString(0);
        } catch (Exception ignored) {
        }
        return "";
    }

    private static final class HeaderCell {
        final String columnId;
        final boolean sortable;
        final Button button;
        final TextView label;

        HeaderCell(String columnId, boolean sortable, Button button, TextView label) {
            this.columnId = columnId;
            this.sortable = sortable;
            this.button = button;
            this.label = label;
        }
    }

    private static final class RowHolder {
        final TableRow tr;
        final RadioButton radio;
        final TextView[] cells;
        final TextView chevron;
        final View chevronSpacer;
        final View divider;
        Row boundRow;
        boolean boundSelected;
        boolean boundDisabled;
        boolean boundInteractive;

        RowHolder(TableRow tr, RadioButton radio, TextView[] cells, TextView chevron, View chevronSpacer, View divider) {
            this.tr = tr;
            this.radio = radio;
            this.cells = cells;
            this.chevron = chevron;
            this.chevronSpacer = chevronSpacer;
            this.divider = divider;
        }
    }

    private final GofastrActivity host;
    final State state = new State();
    private final LinearLayout root;
    private final HorizontalScrollView scroller;
    private final TableLayout tableLayout;
    private final LinearLayout emptyBox;
    private final TextView emptyText;
    private TableRow headerRow;
    private View headerDivider;
    private final List<HeaderCell> headerCells = new ArrayList<>();
    private final List<RowHolder> activeRows = new ArrayList<>();
    private final List<RowHolder> pooledRows = new ArrayList<>();
    private final Map<String, RowHolder> rowsByIdView = new java.util.HashMap<>();
    private String schemaSignature = "";
    private ColorStateList cachedRadioTint;
    private int cachedAccent;
    private int cachedMuted;
    private Map<String, String> values;
    private BooleanSupplier allowed = () -> true;
    private Consumer<String> onNavigate = destination -> {};
    private Runnable onChanged = () -> {};
    private boolean rendering;

    Tables(GofastrActivity host) {
        this.host = host;
        root = host.column();
        GofastrActivity.identify(root, "native.table");

        scroller = new HorizontalScrollView(host);
        scroller.setFillViewport(true);
        scroller.setHorizontalScrollBarEnabled(true);
        scroller.setOnScrollChangeListener((v, x, y, oldX, oldY) -> {
            if (!rendering) state.scrollX = x;
        });
        GofastrActivity.identify(scroller, "native.table.scroll");

        tableLayout = new TableLayout(host);
        scroller.addView(tableLayout, new HorizontalScrollView.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        root.addView(scroller, new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));

        emptyBox = host.column();
        emptyBox.setGravity(Gravity.CENTER);
        emptyBox.setPadding(host.dp(24), host.dp(32), host.dp(24), host.dp(32));
        emptyText = host.text("", 15);
        emptyText.setGravity(Gravity.CENTER);
        emptyBox.addView(emptyText);
        GofastrActivity.identify(emptyBox, "native.table.empty");
        emptyBox.setVisibility(View.GONE);
        LinearLayout.LayoutParams emptyLayout = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        emptyLayout.topMargin = host.dp(8);
        root.addView(emptyBox, emptyLayout);
    }

    View view() {
        return root;
    }

    void bind(String route, JSONObject tableJson, Map<String, String> values,
              BooleanSupplier allowed, Consumer<String> onNavigate, Runnable onChanged) {
        String focusedTag = state.isSameRoute(route) ? captureViewState() : null;
        this.values = values;
        this.allowed = allowed == null ? () -> true : allowed;
        this.onNavigate = onNavigate == null ? destination -> {} : onNavigate;
        this.onChanged = onChanged == null ? () -> {} : onChanged;
        state.apply(route, tableJson, values);
        render(focusedTag);
    }

    void syncInteractive() {
        boolean enabled = allowed != null && allowed.getAsBoolean();
        for (HeaderCell cell : headerCells) {
            if (cell.button != null) {
                cell.button.setEnabled(enabled);
            }
        }
        for (RowHolder holder : activeRows) {
            if (holder.boundRow != null && !holder.boundRow.disabled) {
                holder.tr.setEnabled(enabled);
                if (holder.radio != null) {
                    holder.radio.setEnabled(enabled);
                }
                holder.boundInteractive = enabled;
            }
        }
    }

    private String captureViewState() {
        if (tableLayout.getChildCount() > 0) {
            state.scrollX = scroller.getScrollX();
        }
        View focused = root.findFocus();
        return focused != null && focused.getTag() instanceof String ? (String) focused.getTag() : null;
    }

    private String computeSchemaSignature(boolean anyDestination) {
        StringBuilder sb = new StringBuilder(64);
        sb.append(state.hasSelection ? '1' : '0').append('|').append(anyDestination ? '1' : '0');
        for (Column col : state.columns) {
            sb.append('|').append(col.id).append(':').append(col.sortable() ? '1' : '0').append(':').append(col.sort);
        }
        return sb.toString();
    }

    private ColorStateList radioTint() {
        int accent = host.accent();
        int muted = host.muted();
        if (cachedRadioTint == null || cachedAccent != accent || cachedMuted != muted) {
            cachedAccent = accent;
            cachedMuted = muted;
            cachedRadioTint = new ColorStateList(
                    new int[][] { new int[] { android.R.attr.state_checked }, new int[] {} },
                    new int[] { accent, muted });
        }
        return cachedRadioTint;
    }

    private void rebuildHeader(boolean anyDestination, boolean canInteract) {
        tableLayout.removeAllViews();
        headerCells.clear();
        activeRows.clear();
        pooledRows.clear();
        rowsByIdView.clear();

        int colOffset = state.hasSelection ? 1 : 0;
        if (state.hasSelection) {
            tableLayout.setColumnStretchable(0, false);
            tableLayout.setColumnShrinkable(0, false);
        }
        for (int i = 0; i < state.columns.size(); i++) {
            tableLayout.setColumnStretchable(colOffset + i, true);
            tableLayout.setColumnShrinkable(colOffset + i, false);
        }
        if (anyDestination) {
            int chevronCol = colOffset + state.columns.size();
            tableLayout.setColumnStretchable(chevronCol, false);
            tableLayout.setColumnShrinkable(chevronCol, false);
        }

        headerRow = new TableRow(host);
        headerRow.setBackgroundColor(host.appearance.subtle());
        headerRow.setGravity(Gravity.CENTER_VERTICAL);
        if (state.hasSelection) {
            View spacer = new View(host);
            spacer.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            headerRow.addView(spacer, new TableRow.LayoutParams(host.dp(48), 1));
        }
        for (int i = 0; i < state.columns.size(); i++) {
            Column col = state.columns.get(i);
            Header header = state.header(col);
            String tag = "native.table.header." + col.id;
            int gravity = (SORT_INTEGER.equals(col.sort) ? Gravity.END : Gravity.START) | Gravity.CENTER_VERTICAL;
            if (col.sortable()) {
                final String colId = col.id;
                Button button = host.button(header.label, tag, v -> {
                    if (state.sort(colId, allowed)) {
                        onChanged.run();
                        render(captureViewState());
                    }
                });
                button.setTypeface(null, Typeface.BOLD);
                button.setSingleLine(true);
                button.setGravity(gravity);
                button.setTextColor(state.order.column.equals(col.id) ? host.accent() : host.ink());
                button.setContentDescription(header.contentDescription);
                button.setMinHeight(host.dp(48));
                button.setPadding(host.dp(12), host.dp(10), host.dp(12), host.dp(10));
                button.setEnabled(canInteract);
                headerRow.addView(button);
                headerCells.add(new HeaderCell(col.id, true, button, null));
            } else {
                TextView label = host.text(header.label, 14);
                host.appearance.typography(label, Appearance.Tone.SECTION);
                label.setTypeface(null, Typeface.BOLD);
                label.setSingleLine(true);
                label.setGravity(gravity);
                label.setPadding(host.dp(12), host.dp(14), host.dp(12), host.dp(14));
                label.setContentDescription(header.contentDescription);
                GofastrActivity.identify(label, tag);
                headerRow.addView(label);
                headerCells.add(new HeaderCell(col.id, false, null, label));
            }
        }
        if (anyDestination) {
            View spacer = new View(host);
            spacer.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            headerRow.addView(spacer, new TableRow.LayoutParams(host.dp(36), 1));
        }
        tableLayout.addView(headerRow);
        headerDivider = createDivider();
        tableLayout.addView(headerDivider, dividerLayoutParams());
    }

    private void updateHeaderVisuals(boolean canInteract) {
        if (headerRow != null) {
            headerRow.setBackgroundColor(host.appearance.subtle());
        }
        if (headerDivider != null) {
            headerDivider.setBackgroundColor(host.appearance.border());
        }
        for (int i = 0; i < state.columns.size() && i < headerCells.size(); i++) {
            Column col = state.columns.get(i);
            Header header = state.header(col);
            HeaderCell cell = headerCells.get(i);
            if (cell.button != null) {
                if (!header.label.equals(String.valueOf(cell.button.getText()))) {
                    cell.button.setText(header.label);
                }
                cell.button.setTextColor(state.order.column.equals(col.id) ? host.accent() : host.ink());
                cell.button.setContentDescription(header.contentDescription);
                cell.button.setEnabled(canInteract);
            } else if (cell.label != null) {
                if (!header.label.equals(String.valueOf(cell.label.getText()))) {
                    cell.label.setText(header.label);
                }
                cell.label.setContentDescription(header.contentDescription);
            }
        }
    }

    private RowHolder obtainRowHolder(boolean anyDestination) {
        if (!pooledRows.isEmpty()) {
            return pooledRows.remove(pooledRows.size() - 1);
        }
        TableRow tr = new TableRow(host);
        tr.setGravity(Gravity.CENTER_VERTICAL);
        tr.setMinimumHeight(host.dp(56));
        tr.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_YES);

        RadioButton selector = null;
        if (state.hasSelection) {
            selector = new RadioButton(host);
            selector.setMinWidth(host.dp(48));
            selector.setMinHeight(host.dp(48));
            selector.setGravity(Gravity.CENTER);
            tr.addView(selector);
        }

        int colCount = state.columns.size();
        TextView[] cells = new TextView[colCount];
        for (int c = 0; c < colCount; c++) {
            Column col = state.columns.get(c);
            TextView cell = host.text("", 15);
            cell.setSingleLine(true);
            cell.setEllipsize(TextUtils.TruncateAt.END);
            cell.setGravity((SORT_INTEGER.equals(col.sort) ? Gravity.END : Gravity.START) | Gravity.CENTER_VERTICAL);
            cell.setPadding(host.dp(12), host.dp(14), host.dp(12), host.dp(14));
            if (c == 0) cell.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
            cell.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            tr.addView(cell);
            cells[c] = cell;
        }

        TextView chevron = null;
        View chevronSpacer = null;
        if (anyDestination) {
            chevron = host.text("", 16);
            chevron.setPadding(host.dp(4), 0, host.dp(12), 0);
            chevron.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            chevronSpacer = new View(host);
            chevronSpacer.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            tr.addView(chevron);
        }

        View divider = createDivider();
        return new RowHolder(tr, selector, cells, chevron, chevronSpacer, divider);
    }

    private void bindRowHolder(RowHolder holder, Row row, boolean selected, boolean canInteract, boolean anyDestination, ColorStateList tint) {
        holder.boundRow = row;
        holder.boundSelected = selected;
        holder.boundDisabled = row.disabled;
        holder.boundInteractive = canInteract;

        TableRow tr = holder.tr;
        int bg = selected ? (host.dark() ? 0xff433721 : 0xfff5e7cc) : host.appearance.surface();
        tr.setBackground(row.disabled
                ? host.appearance.shape(bg, 0, 0)
                : host.appearance.ripple(bg, 0, 0));
        tr.setSelected(selected);
        tr.setAlpha(row.disabled ? 0.55f : 1f);
        tr.setContentDescription(state.rowAccessibilityDescription(row));
        GofastrActivity.identify(tr, "native.table.row." + row.id);
        if (!row.disabled) {
            tr.setFocusable(true);
            tr.setClickable(true);
            tr.setEnabled(canInteract);
            tr.setOnClickListener(v -> {
                if (!allowed.getAsBoolean()) return;
                String prevSelected = state.selectedRowId;
                String destination = state.activateRow(row.id, values, allowed);
                onChanged.run();
                updateSelectionVisuals(prevSelected, state.selectedRowId);
                if (!destination.isEmpty()) onNavigate.accept(destination);
            });
        } else {
            tr.setEnabled(false);
            tr.setClickable(false);
            tr.setFocusable(false);
            tr.setOnClickListener(null);
        }

        if (holder.radio != null) {
            RadioButton selector = holder.radio;
            selector.setChecked(selected);
            selector.setButtonTintList(tint);
            String firstCell = row.cells.isEmpty() ? row.id : row.cells.get(0);
            selector.setContentDescription("Select " + firstCell);
            GofastrActivity.identify(selector, "native.table.selection." + row.id);
            if (!row.disabled) {
                selector.setEnabled(canInteract);
                selector.setOnClickListener(v -> {
                    if (!allowed.getAsBoolean()) {
                        selector.setChecked(row.id.equals(state.selectedRowId));
                        return;
                    }
                    String prevSelected = state.selectedRowId;
                    if (state.selectRow(row.id, true, values, allowed)) {
                        onChanged.run();
                        updateSelectionVisuals(prevSelected, state.selectedRowId);
                    }
                });
            } else {
                selector.setEnabled(false);
                selector.setOnClickListener(null);
            }
        }

        int textColor = row.disabled ? host.muted() : host.ink();
        for (int c = 0; c < holder.cells.length; c++) {
            String cellText = c < row.cells.size() ? row.cells.get(c) : "";
            TextView cell = holder.cells[c];
            if (!cellText.equals(String.valueOf(cell.getText()))) {
                cell.setText(cellText);
            }
            cell.setTextColor(textColor);
        }

        if (anyDestination && holder.chevron != null && holder.chevronSpacer != null) {
            boolean hasDest = !row.destination.isEmpty();
            if (hasDest) {
                holder.chevron.setCompoundDrawables(host.appearance.icon("chevron", host.muted(), 18), null, null, null);
                if (holder.chevronSpacer.getParent() == tr) {
                    tr.removeView(holder.chevronSpacer);
                }
                if (holder.chevron.getParent() != tr) {
                    tr.addView(holder.chevron);
                }
            } else {
                if (holder.chevron.getParent() == tr) {
                    tr.removeView(holder.chevron);
                }
                if (holder.chevronSpacer.getParent() != tr) {
                    tr.addView(holder.chevronSpacer, new TableRow.LayoutParams(host.dp(36), 1));
                }
            }
        }
        holder.divider.setBackgroundColor(host.appearance.border());
    }

    private void updateSelectionVisuals(String prevSelectedId, String nextSelectedId) {
        if (Objects.equals(prevSelectedId, nextSelectedId)) return;
        applyRowSelectionVisual(rowsByIdView.get(prevSelectedId), false);
        applyRowSelectionVisual(rowsByIdView.get(nextSelectedId), true);
    }

    private void applyRowSelectionVisual(RowHolder holder, boolean selected) {
        if (holder == null || holder.boundRow == null) return;
        holder.boundSelected = selected;
        Row row = holder.boundRow;
        int bg = selected ? (host.dark() ? 0xff433721 : 0xfff5e7cc) : host.appearance.surface();
        holder.tr.setBackground(row.disabled
                ? host.appearance.shape(bg, 0, 0)
                : host.appearance.ripple(bg, 0, 0));
        holder.tr.setSelected(selected);
        holder.tr.setContentDescription(state.rowAccessibilityDescription(row));
        if (holder.radio != null) {
            holder.radio.setChecked(selected);
        }
    }

    private void render(String focusedTag) {
        final int targetScrollX = state.scrollX;
        View previousFocus = root.findFocus();
        rendering = true;
        try {
            scroller.setBackground(host.appearance.shape(host.appearance.surface(), 14, host.appearance.border()));
            scroller.setClipToOutline(true);

            boolean anyDestination = state.hasAnyDestination();
            boolean canInteract = allowed.getAsBoolean();
            String nextSchema = computeSchemaSignature(anyDestination);
            if (!nextSchema.equals(schemaSignature) || headerRow == null) {
                schemaSignature = nextSchema;
                rebuildHeader(anyDestination, canInteract);
            } else {
                updateHeaderVisuals(canInteract);
            }

            List<Row> ordered = state.orderedRows();
            rowsByIdView.clear();
            if (ordered.isEmpty()) {
                for (int i = activeRows.size() - 1; i >= 0; i--) {
                    RowHolder holder = activeRows.remove(i);
                    tableLayout.removeView(holder.tr);
                    tableLayout.removeView(holder.divider);
                    holder.boundRow = null;
                    pooledRows.add(holder);
                }
                emptyText.setText(state.empty);
                host.appearance.apply(emptyBox, Appearance.Tone.SURFACE);
                host.appearance.typography(emptyText, Appearance.Tone.SECONDARY);
                emptyBox.setVisibility(View.VISIBLE);
            } else {
                emptyBox.setVisibility(View.GONE);
                ColorStateList tint = radioTint();
                int count = ordered.size();
                // Shrink excess rows into pool without clearing the whole TableLayout.
                while (activeRows.size() > count) {
                    RowHolder extra = activeRows.remove(activeRows.size() - 1);
                    tableLayout.removeView(extra.tr);
                    tableLayout.removeView(extra.divider);
                    extra.boundRow = null;
                    pooledRows.add(extra);
                }
                // Grow missing rows from pool or allocate once.
                while (activeRows.size() < count) {
                    RowHolder holder = obtainRowHolder(anyDestination);
                    tableLayout.addView(holder.tr);
                    tableLayout.addView(holder.divider, dividerLayoutParams());
                    activeRows.add(holder);
                }
                for (int r = 0; r < count; r++) {
                    Row row = ordered.get(r);
                    RowHolder holder = activeRows.get(r);
                    boolean selected = row.id.equals(state.selectedRowId);
                    bindRowHolder(holder, row, selected, canInteract, anyDestination, tint);
                    holder.divider.setVisibility(r + 1 < count ? View.VISIBLE : View.GONE);
                    rowsByIdView.put(row.id, holder);
                }
            }
        } finally {
            rendering = false;
        }

        state.scrollX = targetScrollX;
        scroller.scrollTo(targetScrollX, 0);
        scroller.post(() -> scroller.scrollTo(targetScrollX, 0));

        if (focusedTag != null) {
            View focused = root.findViewWithTag(focusedTag);
            if (focused != null && focused.isEnabled()) {
                focused.requestFocus();
            } else if (previousFocus != null && previousFocus.isFocused()) {
                boolean wasFocusable = previousFocus.isFocusable();
                previousFocus.setFocusable(false);
                previousFocus.setFocusable(wasFocusable);
            }
        } else if (previousFocus != null && previousFocus.isFocused()) {
            boolean wasFocusable = previousFocus.isFocusable();
            previousFocus.setFocusable(false);
            previousFocus.setFocusable(wasFocusable);
        }
    }

    private View createDivider() {
        View divider = new View(host);
        divider.setBackgroundColor(host.appearance.border());
        divider.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        return divider;
    }

    private TableLayout.LayoutParams dividerLayoutParams() {
        return new TableLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, Math.max(1, host.dp(1)));
    }
}
