package dev.gofastr.blockeditor;

import android.app.Activity;
import android.app.AlertDialog;
import android.graphics.Paint;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Build;
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.TextView;
import dev.gofastr.nativeui.ExtensionHost;
import dev.gofastr.nativeui.Extensions;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONException;
import org.json.JSONObject;

/** Compiled blockeditor/v1 adapter: native Android Notion-style block rich-text editor. */
public final class GofastrBlockEditor implements Extensions.ComponentFactory {
    private static final String CAPABILITY = BlockEditorCore.CAPABILITY;

    private static final String[] ALL_KINDS = {
        "heading1", "heading2", "heading3", "paragraph",
        "todo", "bullet", "numbered",
        "quote", "callout", "code", "divider"
    };

    private static final String[] KIND_LABELS = {
        "Heading 1", "Heading 2", "Heading 3", "Text",
        "To-do list", "Bulleted list", "Numbered list",
        "Quote", "Callout", "Code block", "Divider"
    };

    private static final BlockEditorCore.Bridge DEFAULT_BRIDGE = new BlockEditorCore.Bridge() {
        @Override
        public String save(String session, String title, String markdown) {
            return blockeditorbind.Blockeditorbind.save(session, title, markdown);
        }

        @Override
        public void cancel(String session) {
            blockeditorbind.Blockeditorbind.cancel(session);
        }
    };

    private static volatile BlockEditorCore.Bridge bridge = DEFAULT_BRIDGE;

    static void setBridge(BlockEditorCore.Bridge next) {
        bridge = next == null ? DEFAULT_BRIDGE : next;
    }

    static BlockEditorCore.Bridge getBridge() {
        return bridge;
    }

    static BlockEditorCore.DocumentData parsePayload(JSONObject json) throws JSONException {
        if (json == null) {
            throw new JSONException("Missing blockeditor payload");
        }
        try {
            return new BlockEditorCore.DocumentData(
                optStr(json, "id"),
                optStr(json, "title"),
                optStr(json, "subtitle"),
                optStr(json, "badge"),
                optStr(json, "markdown"),
                json.optBoolean("readOnly", false),
                optStr(json, "placeholder"),
                optStr(json, "saveSession")
            );
        } catch (IllegalArgumentException error) {
            throw new JSONException(error.getMessage());
        }
    }

    private static String optStr(JSONObject json, String key) {
        return json.isNull(key) ? "" : json.optString(key, "");
    }

    @Override
    public Map<String, String> capabilities(ExtensionHost host) {
        return Collections.singletonMap(CAPABILITY, "available");
    }

    @Override
    public Extensions.Component mount(ExtensionHost host, JSONObject payload, Consumer<String> emit) throws Exception {
        EditorView editor = new EditorView(host, bridge);
        try {
            editor.update(payload, emit);
            return editor;
        } catch (Exception error) {
            editor.dispose();
            throw error;
        }
    }

    private static final class EditorView implements Extensions.Component {
        private final ExtensionHost host;
        private final BlockEditorCore.SaveCoordinator saveCoordinator;
        private final LinearLayout root;
        private final TextView badgeView;
        private final TextView statusView;
        private final Button saveButton;
        private final EditText titleInput;
        private final TextView subtitleView;
        private final LinearLayout blocksContainer;
        private final HorizontalScrollView toolbarScroll;

        private BlockEditorCore.DocumentData doc;
        private boolean disposed = false;
        private boolean rebuilding = false;
        private AlertDialog activeSlashDialog;

        private String currentTitle = "";
        private String savedTitle = "";
        private String savedMarkdown = "";
        private final List<BlockEditorCore.Block> blocks = new ArrayList<>();
        private final List<EditText> blockInputs = new ArrayList<>();

        EditorView(ExtensionHost host, BlockEditorCore.Bridge saveBridge) {
            this.host = host;
            this.saveCoordinator = new BlockEditorCore.SaveCoordinator(saveBridge, host::execute, host::post);
            Activity activity = host.activity();

            root = new LinearLayout(activity);
            root.setOrientation(LinearLayout.VERTICAL);
            root.setBackgroundColor(host.background());
            root.setPadding(host.dp(4), host.dp(4), host.dp(4), host.dp(8));
            root.setContentDescription("Block editor");
            host.identifyView(root, "gofastr.blockeditor.root");

            LinearLayout headerRow = new LinearLayout(activity);
            headerRow.setOrientation(LinearLayout.HORIZONTAL);
            headerRow.setGravity(Gravity.CENTER_VERTICAL);

            badgeView = new TextView(activity);
            badgeView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
            badgeView.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
            badgeView.setTextColor(host.muted());
            badgeView.setPadding(host.dp(8), host.dp(4), host.dp(8), host.dp(4));
            badgeView.setBackground(roundedBox(surfaceTint(), host.dp(8), 0, 0));
            headerRow.addView(badgeView);

            View spacer = new View(activity);
            headerRow.addView(spacer, new LinearLayout.LayoutParams(0, 1, 1f));

            statusView = new TextView(activity);
            statusView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
            statusView.setTypeface(Typeface.DEFAULT_BOLD);
            statusView.setPadding(host.dp(8), host.dp(4), host.dp(8), host.dp(4));
            statusView.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            host.identifyView(statusView, "gofastr.blockeditor.status");
            headerRow.addView(statusView);

            saveButton = new Button(activity);
            saveButton.setText("Save");
            saveButton.setContentDescription("Save document");
            saveButton.setAllCaps(false);
            saveButton.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
            host.identifyView(saveButton, "gofastr.blockeditor.save");
            saveButton.setOnClickListener(v -> triggerSave());
            LinearLayout.LayoutParams saveLp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            saveLp.setMarginStart(host.dp(8));
            headerRow.addView(saveButton, saveLp);
            root.addView(headerRow);

            titleInput = new EditText(activity);
            titleInput.setHint("Untitled");
            titleInput.setContentDescription("Document title");
            titleInput.setTextColor(host.ink());
            titleInput.setHintTextColor(host.muted());
            titleInput.setTextSize(TypedValue.COMPLEX_UNIT_SP, 24);
            titleInput.setTypeface(Typeface.DEFAULT_BOLD);
            titleInput.setBackground(null);
            titleInput.setPadding(0, host.dp(8), 0, host.dp(4));
            titleInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_CAP_SENTENCES);
            titleInput.setImeOptions(EditorInfo.IME_ACTION_NEXT);
            host.identifyView(titleInput, "gofastr.blockeditor.title");
            titleInput.setOnEditorActionListener((v, actionId, event) -> {
                boolean isEnter = event != null
                    && event.getKeyCode() == KeyEvent.KEYCODE_ENTER
                    && event.getAction() == KeyEvent.ACTION_DOWN;
                if (actionId == EditorInfo.IME_ACTION_NEXT || actionId == EditorInfo.IME_ACTION_DONE || isEnter) {
                    if (blocks.isEmpty() || "divider".equals(blocks.get(0).kind)) {
                        if (blocks.size() < BlockEditorCore.MAX_BLOCKS) {
                            blocks.add(0, new BlockEditorCore.Block("paragraph", "", false, ""));
                            rebuildBlocks(0, 0);
                            updateStatus();
                        }
                    } else {
                        focusBlockAt(0, 0);
                    }
                    return true;
                }
                return false;
            });
            titleInput.addTextChangedListener(new SimpleTextWatcher() {
                @Override
                public void afterTextChanged(Editable s) {
                    if (rebuilding) return;
                    currentTitle = s == null ? "" : s.toString();
                    updateStatus();
                }
            });
            root.addView(titleInput);

            subtitleView = new TextView(activity);
            subtitleView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
            subtitleView.setTextColor(host.muted());
            subtitleView.setPadding(0, 0, 0, host.dp(6));
            root.addView(subtitleView);

            View divider = new View(activity);
            divider.setBackgroundColor(dividerColor());
            LinearLayout.LayoutParams divLp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, Math.max(1, host.dp(1)));
            divLp.bottomMargin = host.dp(8);
            root.addView(divider, divLp);

            blocksContainer = new LinearLayout(activity);
            blocksContainer.setOrientation(LinearLayout.VERTICAL);
            root.addView(blocksContainer);

            toolbarScroll = buildQuickInsertToolbar(activity);
            LinearLayout.LayoutParams tbLp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            tbLp.topMargin = host.dp(10);
            root.addView(toolbarScroll, tbLp);
        }

        @Override
        public View view() {
            return root;
        }

        @Override
        public void update(JSONObject payload, Consumer<String> emit) throws Exception {
            BlockEditorCore.DocumentData next = parsePayload(payload);

            boolean sameDocument = doc != null && doc.id.equals(next.id);
            boolean modeChanged = doc != null && doc.readOnly != next.readOnly;
            boolean sessionChanged = doc != null && !doc.saveSession.equals(next.saveSession);
            boolean editing = root.findFocus() != null;
            boolean dirty = isDirty();

            doc = next;
            if (sessionChanged && saveCoordinator.isSaving()) {
                cancelInFlightSave();
            }
            applyChrome();

            if (sameDocument && !modeChanged && !next.readOnly && (dirty || editing || saveCoordinator.isSaving())) {
                return;
            }

            List<BlockEditorCore.Block> parsed = BlockEditorCore.parseMarkdown(next.markdown);
            if (!next.readOnly && parsed.isEmpty()) {
                parsed.add(new BlockEditorCore.Block("paragraph", "", false, ""));
            }
            String nextMarkdown = BlockEditorCore.renderMarkdown(parsed);
            if (sameDocument && !modeChanged && next.title.equals(savedTitle) && nextMarkdown.equals(savedMarkdown)) {
                return;
            }

            cancelInFlightSave();
            dismissSlashDialog();
            rebuilding = true;
            try {
                currentTitle = next.title;
                savedTitle = next.title;
                savedMarkdown = nextMarkdown;
                blocks.clear();
                blocks.addAll(parsed);
                titleInput.setText(currentTitle);
                titleInput.setEnabled(!next.readOnly);
                titleInput.setFocusable(!next.readOnly);
                titleInput.setFocusableInTouchMode(!next.readOnly);
            } finally {
                rebuilding = false;
            }
            rebuildBlocks(-1, -1);
            updateStatus();
        }

        @Override
        public void suspend() {
            cancelInFlightSave();
            dismissSlashDialog();
            updateStatus();
        }

        @Override
        public void dispose() {
            disposed = true;
            saveCoordinator.dispose();
            saveButton.setEnabled(false);
            dismissSlashDialog();
        }

        private void cancelInFlightSave() {
            saveCoordinator.cancelInFlightSave();
            saveButton.setEnabled(doc != null && doc.canSave());
        }

        private void dismissSlashDialog() {
            if (activeSlashDialog != null) {
                try {
                    if (activeSlashDialog.isShowing()) {
                        activeSlashDialog.dismiss();
                    }
                } catch (Exception ignored) {
                }
                activeSlashDialog = null;
            }
        }

        private boolean isDirty() {
            if (doc == null) return false;
            return !currentTitle.trim().equals(savedTitle.trim())
                || !BlockEditorCore.renderMarkdown(blocks).equals(savedMarkdown);
        }

        private void applyChrome() {
            if (doc == null) return;
            badgeView.setText(doc.badge);
            badgeView.setVisibility(doc.badge.isEmpty() ? View.GONE : View.VISIBLE);

            subtitleView.setText(doc.subtitle);
            subtitleView.setVisibility(doc.subtitle.isEmpty() ? View.GONE : View.VISIBLE);

            boolean canSave = doc.canSave();
            saveButton.setVisibility(canSave ? View.VISIBLE : View.GONE);
            saveButton.setEnabled(canSave && !saveCoordinator.isSaving());
            toolbarScroll.setVisibility(doc.readOnly ? View.GONE : View.VISIBLE);
        }

        private void updateStatus() {
            if (doc == null) return;
            if (saveCoordinator.isSaving()) {
                statusView.setText("Saving\u2026");
                statusView.setTextColor(0xFFD97706);
                return;
            }
            if (doc.readOnly) {
                statusView.setText("Read only");
                statusView.setTextColor(host.muted());
                return;
            }
            if (!doc.canSave()) {
                statusView.setText(isDirty() ? "Unsaved draft" : "Draft");
                statusView.setTextColor(host.muted());
                return;
            }
            if (isDirty()) {
                statusView.setText("Unsaved changes");
                statusView.setTextColor(0xFFD97706);
            } else {
                statusView.setText("Saved");
                statusView.setTextColor(0xFF15803D);
            }
        }

        private HorizontalScrollView buildQuickInsertToolbar(Activity activity) {
            HorizontalScrollView scroll = new HorizontalScrollView(activity);
            scroll.setHorizontalScrollBarEnabled(false);
            scroll.setContentDescription("Insert block toolbar");
            LinearLayout row = new LinearLayout(activity);
            row.setOrientation(LinearLayout.HORIZONTAL);
            row.setGravity(Gravity.CENTER_VERTICAL);

            String[][] actions = {
                {"+ Text", "paragraph", "Add text paragraph"},
                {"H1", "heading1", "Add Heading 1"},
                {"H2", "heading2", "Add Heading 2"},
                {"H3", "heading3", "Add Heading 3"},
                {"To-do", "todo", "Add to-do item"},
                {"Bullet", "bullet", "Add bullet item"},
                {"1. List", "numbered", "Add numbered item"},
                {"Quote", "quote", "Add quote"},
                {"Callout", "callout", "Add callout"},
                {"Code", "code", "Add code block"},
                {"Divider", "divider", "Add divider"}
            };

            for (String[] spec : actions) {
                Button btn = new Button(activity);
                btn.setText(spec[0]);
                btn.setContentDescription(spec[2]);
                btn.setAllCaps(false);
                btn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
                btn.setMinWidth(0);
                btn.setMinimumWidth(0);
                btn.setPadding(host.dp(10), host.dp(6), host.dp(10), host.dp(6));
                host.identifyView(btn, "gofastr.blockeditor.insert." + spec[1]);
                final String kind = spec[1];
                btn.setOnClickListener(v -> appendBlock(kind));
                LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                lp.setMarginEnd(host.dp(6));
                row.addView(btn, lp);
            }
            scroll.addView(row);
            return scroll;
        }

        private void appendBlock(String kind) {
            if (doc == null || doc.readOnly || blocks.size() >= BlockEditorCore.MAX_BLOCKS) return;
            blocks.add(new BlockEditorCore.Block(kind, "", false, ""));
            if ("divider".equals(kind) && blocks.size() < BlockEditorCore.MAX_BLOCKS) {
                blocks.add(new BlockEditorCore.Block("paragraph", "", false, ""));
            }
            rebuildBlocks(blocks.size() - 1, -1);
            updateStatus();
        }

        private void scheduleRebuild(final BlockEditorCore.Block focusBlock, final int cursorPos) {
            final long expectedGen = saveCoordinator.generation();
            host.post(() -> {
                if (disposed || saveCoordinator.generation() != expectedGen) return;
                int focusIdx = focusBlock == null ? -1 : blocks.indexOf(focusBlock);
                rebuildBlocks(focusIdx, cursorPos);
                updateStatus();
            });
        }

        private void focusBlockAt(int index, int cursorPos) {
            if (index < 0 || index >= blockInputs.size()) return;
            EditText target = blockInputs.get(index);
            if (target == null) return;
            target.requestFocus();
            int len = target.getText().length();
            int pos = cursorPos < 0 ? len : Math.max(0, Math.min(cursorPos, len));
            target.setSelection(pos);
        }

        private void rebuildBlocks(int focusIndex, int cursorPos) {
            rebuilding = true;
            try {
                blocksContainer.removeAllViews();
                blockInputs.clear();
                Activity activity = host.activity();
                boolean editable = doc != null && !doc.readOnly;
                int numberCounter = 0;

                for (int i = 0; i < blocks.size(); i++) {
                    BlockEditorCore.Block block = blocks.get(i);
                    if ("numbered".equals(block.kind)) {
                        numberCounter++;
                    } else {
                        numberCounter = 0;
                    }
                    View row = buildBlockRow(activity, i, block, numberCounter, editable, i == focusIndex, cursorPos);
                    LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                    lp.bottomMargin = host.dp(6);
                    blocksContainer.addView(row, lp);
                }
            } finally {
                rebuilding = false;
            }
        }

        private View buildBlockRow(
            Activity activity,
            int index,
            BlockEditorCore.Block block,
            int numberIndex,
            boolean editable,
            boolean requestFocus,
            int cursorPos
        ) {
            LinearLayout outer = new LinearLayout(activity);
            outer.setOrientation(LinearLayout.HORIZONTAL);
            outer.setGravity(Gravity.CENTER_VERTICAL);

            if ("divider".equals(block.kind)) {
                View rule = new View(activity);
                rule.setBackgroundColor(dividerColor());
                rule.setContentDescription("Divider");
                LinearLayout.LayoutParams rlp = new LinearLayout.LayoutParams(0, Math.max(2, host.dp(1)), 1f);
                rlp.topMargin = host.dp(10);
                rlp.bottomMargin = host.dp(10);
                outer.addView(rule, rlp);
                blockInputs.add(null);
            } else {
                View content = buildEditableBlockContent(activity, block, numberIndex, editable, requestFocus, cursorPos);
                outer.addView(content, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
            }

            if (editable) {
                LinearLayout controls = new LinearLayout(activity);
                controls.setOrientation(LinearLayout.HORIZONTAL);
                controls.setGravity(Gravity.CENTER_VERTICAL);

                if (index > 0) {
                    controls.addView(compactAction(activity, "\u2191", "Move block up", v -> moveBlock(index, -1)));
                }
                if (index < blocks.size() - 1) {
                    controls.addView(compactAction(activity, "\u2193", "Move block down", v -> moveBlock(index, 1)));
                }
                controls.addView(compactAction(activity, "\u00d7", "Delete block", v -> deleteBlock(index)));
                outer.addView(controls);
            }
            return outer;
        }

        private View buildEditableBlockContent(
            Activity activity,
            BlockEditorCore.Block block,
            int numberIndex,
            boolean editable,
            boolean requestFocus,
            int cursorPos
        ) {
            LinearLayout container = new LinearLayout(activity);
            container.setOrientation(LinearLayout.HORIZONTAL);
            container.setGravity(Gravity.TOP);

            EditText input = new EditText(activity);
            input.setText(block.text);
            input.setTextColor(host.ink());
            input.setHintTextColor(host.muted());
            input.setBackground(null);
            input.setEnabled(editable);
            input.setFocusable(editable);
            input.setFocusableInTouchMode(editable);
            input.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_MULTI_LINE | InputType.TYPE_TEXT_FLAG_CAP_SENTENCES);
            input.setPadding(host.dp(2), host.dp(4), host.dp(2), host.dp(4));
            host.identifyView(input, "gofastr.blockeditor.block." + block.kind);

            switch (block.kind) {
                case "heading1":
                    input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 22);
                    input.setTypeface(Typeface.DEFAULT_BOLD);
                    input.setHint("Heading 1");
                    input.setContentDescription("Heading 1");
                    if (Build.VERSION.SDK_INT >= 28) {
                        input.setAccessibilityHeading(true);
                    }
                    container.addView(input, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
                    break;
                case "heading2":
                    input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 19);
                    input.setTypeface(Typeface.DEFAULT_BOLD);
                    input.setHint("Heading 2");
                    input.setContentDescription("Heading 2");
                    if (Build.VERSION.SDK_INT >= 28) {
                        input.setAccessibilityHeading(true);
                    }
                    container.addView(input, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
                    break;
                case "heading3":
                    input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 17);
                    input.setTypeface(Typeface.DEFAULT_BOLD);
                    input.setHint("Heading 3");
                    input.setContentDescription("Heading 3");
                    if (Build.VERSION.SDK_INT >= 28) {
                        input.setAccessibilityHeading(true);
                    }
                    container.addView(input, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
                    break;
                case "todo": {
                    CheckBox box = new CheckBox(activity);
                    box.setChecked(block.checked);
                    box.setEnabled(editable);
                    box.setContentDescription("Toggle checklist item");
                    host.identifyView(box, "gofastr.blockeditor.checkbox");
                    applyTodoStyle(input, block.checked);
                    box.setOnCheckedChangeListener((btn, checked) -> {
                        if (rebuilding) return;
                        block.checked = checked;
                        applyTodoStyle(input, checked);
                        updateStatus();
                    });
                    input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 16);
                    input.setHint("To-do item");
                    input.setContentDescription("To-do item");
                    container.addView(box);
                    container.addView(input, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
                    break;
                }
                case "bullet": {
                    TextView dot = new TextView(activity);
                    dot.setText("\u2022");
                    dot.setTextColor(host.accent());
                    dot.setTextSize(TypedValue.COMPLEX_UNIT_SP, 18);
                    dot.setPadding(host.dp(6), host.dp(2), host.dp(8), 0);
                    input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 16);
                    input.setHint("List item");
                    input.setContentDescription("Bullet list item");
                    container.addView(dot);
                    container.addView(input, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
                    break;
                }
                case "numbered": {
                    TextView num = new TextView(activity);
                    num.setText(numberIndex + ".");
                    num.setTextColor(host.muted());
                    num.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
                    num.setTextSize(TypedValue.COMPLEX_UNIT_SP, 14);
                    num.setPadding(host.dp(4), host.dp(5), host.dp(8), 0);
                    input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 16);
                    input.setHint("List item");
                    input.setContentDescription("Numbered list item");
                    container.addView(num);
                    container.addView(input, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
                    break;
                }
                case "quote": {
                    container.setBackground(roundedBox(surfaceTint(), host.dp(10), 0, 0));
                    container.setPadding(host.dp(10), host.dp(8), host.dp(10), host.dp(8));
                    View bar = new View(activity);
                    bar.setBackgroundColor(host.accent());
                    LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(host.dp(3), ViewGroup.LayoutParams.MATCH_PARENT);
                    blp.setMarginEnd(host.dp(10));
                    container.addView(bar, blp);
                    input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 15);
                    input.setTypeface(Typeface.DEFAULT, Typeface.ITALIC);
                    input.setTextColor(host.muted());
                    input.setHint("Write a quote\u2026");
                    input.setContentDescription("Quote");
                    container.addView(input, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
                    break;
                }
                case "callout": {
                    container.setBackground(roundedBox(accentTint(), host.dp(10), host.dp(1), accentBorder()));
                    container.setPadding(host.dp(10), host.dp(8), host.dp(10), host.dp(8));
                    TextView tag = new TextView(activity);
                    tag.setText("NOTE");
                    tag.setTextColor(host.accent());
                    tag.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
                    tag.setTextSize(TypedValue.COMPLEX_UNIT_SP, 11);
                    tag.setPadding(0, host.dp(5), host.dp(8), 0);
                    container.addView(tag);
                    input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 15);
                    input.setHint("Write a callout note\u2026");
                    input.setContentDescription("Callout note");
                    container.addView(input, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
                    break;
                }
                case "code": {
                    LinearLayout codeBox = new LinearLayout(activity);
                    codeBox.setOrientation(LinearLayout.VERTICAL);
                    codeBox.setBackground(roundedBox(surfaceTint(), host.dp(10), host.dp(1), dividerColor()));
                    codeBox.setPadding(host.dp(10), host.dp(8), host.dp(10), host.dp(8));
                    TextView badge = new TextView(activity);
                    badge.setText(block.language.isEmpty() ? "CODE" : block.language.toUpperCase(Locale.ROOT));
                    badge.setTextColor(host.muted());
                    badge.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
                    badge.setTextSize(TypedValue.COMPLEX_UNIT_SP, 10);
                    codeBox.addView(badge);
                    input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
                    input.setTypeface(Typeface.MONOSPACE);
                    input.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_MULTI_LINE | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
                    input.setHint("Paste or type code\u2026");
                    input.setContentDescription("Code block");
                    codeBox.addView(input, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
                    container.addView(codeBox, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
                    break;
                }
                default: {
                    input.setTextSize(TypedValue.COMPLEX_UNIT_SP, 16);
                    String hint = (doc != null && !doc.placeholder.isEmpty()) ? doc.placeholder : "Type '/' for commands\u2026";
                    input.setHint(hint);
                    input.setContentDescription("Paragraph");
                    container.addView(input, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
                    break;
                }
            }

            if (editable) {
                input.addTextChangedListener(new SimpleTextWatcher() {
                    private int insertStart = 0;
                    private int insertCount = 0;

                    @Override
                    public void onTextChanged(CharSequence s, int start, int before, int count) {
                        if (rebuilding) return;
                        insertStart = start;
                        insertCount = count;
                    }

                    @Override
                    public void afterTextChanged(Editable s) {
                        if (rebuilding) return;
                        int start = insertStart;
                        int count = insertCount;
                        insertStart = 0;
                        insertCount = 0;

                        String value = s == null ? "" : s.toString();
                        int currentIdx = blocks.indexOf(block);
                        if (currentIdx < 0) return;

                        BlockEditorCore.EnterEditResult split = BlockEditorCore.applyInsertedText(
                            blocks, currentIdx, value, start, count
                        );
                        if (split.handled) {
                            BlockEditorCore.Block focusTarget = split.insertedBlock != null ? split.insertedBlock : block;
                            scheduleRebuild(focusTarget, split.cursorPosition);
                            return;
                        }

                        block.text = value;
                        if ("/".equals(value) && !"code".equals(block.kind)) {
                            final long expectedGen = saveCoordinator.generation();
                            host.post(() -> {
                                if (disposed || saveCoordinator.generation() != expectedGen) return;
                                if (blocks.contains(block) && "/".equals(block.text)) {
                                    showSlashMenu(block);
                                }
                            });
                            updateStatus();
                            return;
                        }
                        if (!"code".equals(block.kind) && applyShortcut(block, value)) {
                            return;
                        }
                        updateStatus();
                    }
                });
            }

            blockInputs.add(input);
            if (requestFocus && editable) {
                input.requestFocus();
                int len = input.getText().length();
                int pos = cursorPos < 0 ? len : Math.max(0, Math.min(cursorPos, len));
                input.setSelection(pos);
            }
            return container;
        }

        private void applyTodoStyle(EditText input, boolean checked) {
            if (checked) {
                input.setPaintFlags(input.getPaintFlags() | Paint.STRIKE_THRU_TEXT_FLAG);
                input.setTextColor(host.muted());
            } else {
                input.setPaintFlags(input.getPaintFlags() & ~Paint.STRIKE_THRU_TEXT_FLAG);
                input.setTextColor(host.ink());
            }
        }

        private Button compactAction(Activity activity, String label, String description, View.OnClickListener listener) {
            Button btn = new Button(activity);
            btn.setText(label);
            btn.setContentDescription(description);
            btn.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
            btn.setMinWidth(0);
            btn.setMinimumWidth(0);
            btn.setMinHeight(0);
            btn.setMinimumHeight(0);
            btn.setPadding(host.dp(6), host.dp(4), host.dp(6), host.dp(4));
            btn.setBackground(null);
            btn.setTextColor(host.muted());
            btn.setOnClickListener(listener);
            return btn;
        }

        private void moveBlock(int index, int delta) {
            int target = index + delta;
            if (target < 0 || target >= blocks.size()) return;
            Collections.swap(blocks, index, target);
            rebuildBlocks(target, -1);
            updateStatus();
        }

        private void deleteBlock(int index) {
            if (index < 0 || index >= blocks.size()) return;
            blocks.remove(index);
            if (blocks.isEmpty()) {
                blocks.add(new BlockEditorCore.Block("paragraph", "", false, ""));
            }
            rebuildBlocks(Math.min(index, blocks.size() - 1), -1);
            updateStatus();
        }

        private boolean applyShortcut(BlockEditorCore.Block block, String raw) {
            int index = blocks.indexOf(block);
            if (index < 0) return false;
            String[][] prefixes = {
                {"### ", "heading3", "0"},
                {"## ", "heading2", "0"},
                {"# ", "heading1", "0"},
                {"- [x] ", "todo", "1"},
                {"- [X] ", "todo", "1"},
                {"- [ ] ", "todo", "0"},
                {"[] ", "todo", "0"},
                {"- ", "bullet", "0"},
                {"* ", "bullet", "0"},
                {"1. ", "numbered", "0"},
                {"!> ", "callout", "0"},
                {"> ", "quote", "0"}
            };
            for (String[] p : prefixes) {
                if (raw.startsWith(p[0])) {
                    block.kind = p[1];
                    block.text = raw.substring(p[0].length());
                    block.checked = "1".equals(p[2]);
                    scheduleRebuild(block, block.text.length());
                    return true;
                }
            }
            String trimmed = raw.trim();
            if ("---".equals(trimmed)) {
                block.kind = "divider";
                block.text = "";
                if (blocks.size() < BlockEditorCore.MAX_BLOCKS) {
                    BlockEditorCore.Block next = new BlockEditorCore.Block("paragraph", "", false, "");
                    blocks.add(index + 1, next);
                    scheduleRebuild(next, 0);
                } else {
                    scheduleRebuild(null, 0);
                }
                return true;
            }
            if ("```".equals(trimmed)) {
                block.kind = "code";
                block.text = "";
                scheduleRebuild(block, 0);
                return true;
            }
            return false;
        }

        private void showSlashMenu(BlockEditorCore.Block targetBlock) {
            if (disposed || doc == null || doc.readOnly) return;
            if (activeSlashDialog != null && activeSlashDialog.isShowing()) return;
            int index = blocks.indexOf(targetBlock);
            if (index < 0) return;
            Activity activity = host.activity();
            if (activity == null || activity.isFinishing() || activity.isDestroyed()) return;

            AlertDialog dialog = new AlertDialog.Builder(activity)
                .setTitle("Insert or Turn Into")
                .setItems(KIND_LABELS, (d, which) -> {
                    if (disposed || doc == null || doc.readOnly) return;
                    int currentIdx = blocks.indexOf(targetBlock);
                    if (currentIdx < 0) return;
                    String chosen = ALL_KINDS[which];
                    if ("/".equals(targetBlock.text)) targetBlock.text = "";
                    if ("divider".equals(chosen)) {
                        targetBlock.kind = "divider";
                        targetBlock.text = "";
                        if (blocks.size() < BlockEditorCore.MAX_BLOCKS) {
                            BlockEditorCore.Block next = new BlockEditorCore.Block("paragraph", "", false, "");
                            blocks.add(currentIdx + 1, next);
                            rebuildBlocks(currentIdx + 1, 0);
                        } else {
                            rebuildBlocks(-1, 0);
                        }
                    } else {
                        targetBlock.kind = chosen;
                        targetBlock.checked = false;
                        rebuildBlocks(currentIdx, targetBlock.text.length());
                    }
                    updateStatus();
                })
                .setNegativeButton("Cancel", null)
                .setOnDismissListener(d -> {
                    if (activeSlashDialog == d) {
                        activeSlashDialog = null;
                    }
                })
                .create();
            activeSlashDialog = dialog;
            dialog.show();
        }

        private void triggerSave() {
            if (disposed || doc == null || !doc.canSave() || saveCoordinator.isSaving()) return;
            final String titleSnapshot = currentTitle;
            final String rendered = BlockEditorCore.renderMarkdown(blocks);
            saveCoordinator.startSave(
                doc.readOnly,
                doc.saveSession,
                titleSnapshot,
                rendered,
                new BlockEditorCore.SaveCallback() {
                    @Override
                    public void onSavingChanged(boolean saving) {
                        saveButton.setEnabled(!saving && doc != null && doc.canSave());
                        updateStatus();
                    }

                    @Override
                    public void onFinished(boolean ok, String title, String markdown) {
                        if (ok) {
                            savedTitle = title;
                            savedMarkdown = markdown;
                            updateStatus();
                        } else {
                            statusView.setText("Save failed");
                            statusView.setTextColor(0xFFDC2626);
                        }
                    }
                }
            );
        }

        private int surfaceTint() {
            return host.dark() ? 0x1AFFFFFF : 0x0D000000;
        }

        private int dividerColor() {
            return host.dark() ? 0x33FFFFFF : 0x1F000000;
        }

        private int accentTint() {
            return (host.accent() & 0x00FFFFFF) | 0x1A000000;
        }

        private int accentBorder() {
            return (host.accent() & 0x00FFFFFF) | 0x55000000;
        }

        private GradientDrawable roundedBox(int fill, int radiusPx, int strokePx, int strokeColor) {
            GradientDrawable drawable = new GradientDrawable();
            drawable.setColor(fill);
            drawable.setCornerRadius(radiusPx);
            if (strokePx > 0) {
                drawable.setStroke(strokePx, strokeColor);
            }
            return drawable;
        }
    }

    private abstract static class SimpleTextWatcher implements TextWatcher {
        @Override public void beforeTextChanged(CharSequence s, int start, int count, int after) {}
        @Override public void onTextChanged(CharSequence s, int start, int before, int count) {}
    }
}
