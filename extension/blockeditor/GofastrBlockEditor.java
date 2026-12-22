package dev.gofastr.blockeditor;

import android.app.Activity;
import android.app.AlertDialog;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.graphics.RectF;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Build;
import android.text.Editable;
import android.text.InputType;
import android.text.SpannableStringBuilder;
import android.text.Spanned;
import android.text.TextWatcher;
import android.text.style.ReplacementSpan;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.ViewParent;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import dev.gofastr.nativeui.ExtensionHost;
import dev.gofastr.nativeui.Extensions;
import java.util.ArrayList;
import java.util.Collections;
import java.util.IdentityHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONArray;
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
        public String save(String session, String revision, String title, String markdown) {
            return blockeditorbind.Blockeditorbind.save(session, revision, title, markdown);
        }

        @Override
        public String leave(String session, String revision, String title, String markdown) {
            return blockeditorbind.Blockeditorbind.leave(session, revision, title, markdown);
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
            List<BlockEditorCore.Trigger> triggers = parseTriggers(json.optJSONArray("triggers"));
            List<BlockEditorCore.ToolbarAction> toolbarActions = parseToolbarActions(json.optJSONArray("toolbarActions"));
            JSONObject draft = json.optJSONObject("draft");
            return new BlockEditorCore.DocumentData(
                optStr(json, "id"),
                optStr(json, "title"),
                optStr(json, "subtitle"),
                optStr(json, "badge"),
                optStr(json, "markdown"),
                json.optBoolean("readOnly", false),
                optStr(json, "placeholder"),
                optStr(json, "saveSession"),
                optStr(json, "revision"),
                json.optBoolean("autoSave", false),
                draft == null ? null : new BlockEditorCore.Draft(optStr(draft, "title"), optStr(draft, "markdown")),
                parseTokens(json.optJSONArray("tokens")),
                triggers,
                toolbarActions
            );
        } catch (IllegalArgumentException error) {
            throw new JSONException(error.getMessage());
        }
    }

    private static List<BlockEditorCore.Token> parseTokens(JSONArray arr) throws JSONException {
        List<BlockEditorCore.Token> out = new ArrayList<>();
        for (int i = 0; arr != null && i < arr.length(); i++) {
            JSONObject token = arr.getJSONObject(i);
            out.add(new BlockEditorCore.Token(optStr(token, "label"), optStr(token, "text"), optStr(token, "tint")));
        }
        return out;
    }

    private static List<BlockEditorCore.Trigger> parseTriggers(JSONArray arr) throws JSONException {
        if (arr == null || arr.length() == 0) {
            return Collections.emptyList();
        }
        List<BlockEditorCore.Trigger> out = new ArrayList<>(arr.length());
        for (int i = 0; i < arr.length(); i++) {
            JSONObject obj = arr.optJSONObject(i);
            if (obj == null) {
                throw new JSONException("Invalid blockeditor trigger entry");
            }
            JSONArray rawItems = obj.optJSONArray("items");
            List<BlockEditorCore.TriggerItem> items = new ArrayList<>();
            if (rawItems != null) {
                for (int j = 0; j < rawItems.length(); j++) {
                    JSONObject itemObj = rawItems.optJSONObject(j);
                    if (itemObj == null) {
                        throw new JSONException("Invalid blockeditor trigger item");
                    }
                    items.add(new BlockEditorCore.TriggerItem(
                        optStr(itemObj, "id"),
                        optStr(itemObj, "label"),
                        optStr(itemObj, "subtitle"),
                        optStr(itemObj, "badge"),
                        optStr(itemObj, "tint"),
                        optStr(itemObj, "keywords"),
                        optStr(itemObj, "insertText"),
                        optStr(itemObj, "tokenLabel"),
                        optStr(itemObj, "event")
                    ));
                }
            }
            out.add(new BlockEditorCore.Trigger(
                optStr(obj, "prefix"),
                optStr(obj, "label"),
                optStr(obj, "presentation"),
                optStr(obj, "event"),
                items
            ));
        }
        return out;
    }

    private static List<BlockEditorCore.ToolbarAction> parseToolbarActions(JSONArray arr) throws JSONException {
        if (arr == null || arr.length() == 0) {
            return Collections.emptyList();
        }
        List<BlockEditorCore.ToolbarAction> out = new ArrayList<>(arr.length());
        for (int i = 0; i < arr.length(); i++) {
            JSONObject obj = arr.optJSONObject(i);
            if (obj == null) {
                throw new JSONException("Invalid blockeditor toolbarAction entry");
            }
            out.add(new BlockEditorCore.ToolbarAction(
                optStr(obj, "id"),
                optStr(obj, "label"),
                optStr(obj, "icon"),
                optStr(obj, "triggerPrefix"),
                optStr(obj, "insertText"),
                optStr(obj, "event")
            ));
        }
        return out;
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
        private final LinearLayout triggerTray;
        private final TextView triggerTrayHeader;
        private final LinearLayout triggerTrayList;
        private final HorizontalScrollView toolbarScroll;
        private final LinearLayout customToolbarRow;

        private BlockEditorCore.DocumentData doc;
        private Consumer<String> emit;
        private boolean disposed = false;
        private boolean rebuilding = false;
        private boolean updatingBlockInput = false;
        private AlertDialog activeSlashDialog;
        private AlertDialog activeTriggerDialog;

        private String currentTitle = "";
        private final BlockEditorCore.TextBase base = new BlockEditorCore.TextBase();
        private final BlockEditorCore.AutoSave autoSave = new BlockEditorCore.AutoSave();
        /** AutoSave was turned off before the text was saved. */
        private boolean owesSave = false;
        private final Runnable autoSaveTimer = () -> {
            if (savesItself() && isDirty() && autoSave.mayTry(base.waiting)) triggerSave();
        };
        private final List<BlockEditorCore.Block> blocks = new ArrayList<>();
        private final List<EditText> blockInputs = new ArrayList<>();
        private final Map<BlockEditorCore.Block, SpannableStringBuilder> blockSpannables = new IdentityHashMap<>();
        private BlockEditorCore.Block activeBlock;
        private EditText activeBlockInput;
        private BlockEditorCore.TriggerMatch activeTriggerMatch;
        private BlockEditorCore.Block activeTriggerBlock;
        private EditText activeTriggerInput;
        private String dismissedTriggerKey = "";
        private String lastActionTriggerKey = "";
        private Runnable refreshTriggerSheet;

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
            styleChip(saveButton);
            host.identifyView(saveButton, "gofastr.blockeditor.save");
            saveButton.setOnClickListener(v -> {
                if (!saveCoordinator.isSaving()) autoSave.pressed();
                triggerSave();
            });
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
            titleInput.setOnFocusChangeListener((v, hasFocus) -> {
                if (!hasFocus) showWaitingText();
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

            triggerTray = new LinearLayout(activity);
            triggerTray.setOrientation(LinearLayout.VERTICAL);
            triggerTray.setBackground(roundedBox(surfaceTint(), host.dp(12), Math.max(1, host.dp(1)), dividerColor()));
            triggerTray.setPadding(host.dp(10), host.dp(8), host.dp(10), host.dp(8));
            triggerTray.setVisibility(View.GONE);
            host.identifyView(triggerTray, "gofastr.blockeditor.trigger.tray");

            LinearLayout trayHeaderRow = new LinearLayout(activity);
            trayHeaderRow.setOrientation(LinearLayout.HORIZONTAL);
            trayHeaderRow.setGravity(Gravity.CENTER_VERTICAL);
            triggerTrayHeader = new TextView(activity);
            triggerTrayHeader.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
            triggerTrayHeader.setTypeface(Typeface.DEFAULT_BOLD);
            triggerTrayHeader.setTextColor(host.muted());
            trayHeaderRow.addView(triggerTrayHeader, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

            Button trayDismiss = compactAction(activity, "\u00d7", "Dismiss suggestions", v -> dismissTriggerUI(true));
            host.identifyView(trayDismiss, "gofastr.blockeditor.trigger.tray.dismiss");
            trayHeaderRow.addView(trayDismiss);
            triggerTray.addView(trayHeaderRow);

            ScrollView trayScroll = new ScrollView(activity);
            triggerTrayList = new LinearLayout(activity);
            triggerTrayList.setOrientation(LinearLayout.VERTICAL);
            trayScroll.addView(triggerTrayList);
            LinearLayout.LayoutParams trayScrollLp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            trayScrollLp.topMargin = host.dp(6);
            triggerTray.addView(trayScroll, trayScrollLp);

            LinearLayout.LayoutParams trayLp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            trayLp.topMargin = host.dp(8);
            root.addView(triggerTray, trayLp);

            customToolbarRow = new LinearLayout(activity);
            customToolbarRow.setOrientation(LinearLayout.HORIZONTAL);
            customToolbarRow.setGravity(Gravity.CENTER_VERTICAL);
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
            BlockEditorCore.DocumentData received = parsePayload(payload);
            BlockEditorCore.Memory memory = BlockEditorCore.Memory.of(received);
            BlockEditorCore.DocumentData next = memory.current(received, doc == null || !doc.id.equals(received.id));
            this.emit = emit;

            boolean sameDocument = doc != null && doc.id.equals(next.id);
            boolean modeChanged = doc != null && doc.readOnly != next.readOnly;
            boolean sessionChanged = doc != null && !doc.saveSession.equals(next.saveSession);

            if (!sameDocument || modeChanged || next.saveSession.isEmpty()) {
                leaveText();
            } else if (savesItself() && !next.autoSave && (saveCoordinator.isSaving() || isDirty())) {
                owesSave = true;
            }
            autoSave.retry();
            doc = next;
            saveCoordinator.remember(memory);
            if (sessionChanged && saveCoordinator.isSaving()) {
                cancelInFlightSave();
            }
            applyChrome();

            showText(!sameDocument || modeChanged);
        }

        private boolean savesItself() {
            return doc != null && (doc.autoSave || owesSave) && doc.canSave();
        }

        /** The save session, with the ID that tells Go which text this one starts from, and the number of the save. */
        private String session() {
            return doc.saveSession.isEmpty() ? "" : doc.saveSession + "." + base.saveID();
        }

        private boolean keepsText() {
            // An open menu acts on a block of the text it was opened for.
            boolean menu = activeSlashDialog != null || activeTriggerDialog != null;
            return !doc.readOnly && (saveCoordinator.isSaving() || isDirty() || (menu && !doc.revision.isEmpty())
                || (root.findFocus() != null && doc.revision.isEmpty()));
        }

        private void showWaitingText() {
            if (!base.waiting) return;
            host.post(() -> {
                if (!disposed && base.waiting && !keepsText()) showText(false);
            });
        }

        /** Shows the document's text unless the reader is changing the current one. */
        private void showText(boolean replacing) {
            BlockEditorCore.DocumentData next = doc;
            List<BlockEditorCore.Block> parsed = BlockEditorCore.parseMarkdown(next.markdown);
            if (!next.readOnly && parsed.isEmpty()) {
                parsed.add(new BlockEditorCore.Block("paragraph", "", false, ""));
            }
            String nextMarkdown = BlockEditorCore.renderMarkdown(parsed);
            boolean changed = replacing || base.offer(next.title, nextMarkdown, next.revision,
                currentTitle, BlockEditorCore.renderMarkdown(blocks), keepsText());
            if (!changed) {
                refreshOpenTriggerUI();
                updateStatus();
                return;
            }

            cancelInFlightSave();
            dismissSlashDialog();
            boolean suggesting = triggerTray.getVisibility() == View.VISIBLE;
            dismissTriggerUI(false);
            String shownTitle = next.title;
            if (!replacing && !next.readOnly && titleInput.hasFocus()) {
                shownTitle = BlockEditorCore.TextBase.withOuterSpaces(shownTitle, currentTitle);
            }
            String draft = null;
            if (replacing) base.open(next.title, nextMarkdown, next.revision);
            if (replacing && !next.readOnly) {
                BlockEditorCore.Leaving left = BlockEditorCore.Memory.of(next).take();
                if (left != null) {
                    // It was typed onto the draft, if there is one.
                    base.takeOver(left);
                    shownTitle = left.title;
                    draft = left.markdown;
                } else if (next.draft != null) {
                    base.restored();
                    shownTitle = next.draft.title;
                    draft = next.draft.markdown;
                }
            }
            if (draft != null) {
                // The last text of an earlier editor may be over the limit.
                parsed = BlockEditorCore.parseMarkdown(draft, Integer.MAX_VALUE);
                if (parsed.isEmpty()) parsed.add(new BlockEditorCore.Block("paragraph", "", false, ""));
            }
            boolean typing = !replacing && !next.readOnly && activeBlockInput != null && root.findFocus() == activeBlockInput;
            int typed = typing ? blocks.indexOf(activeBlock) : -1;
            List<BlockEditorCore.Block> shown = replacing ? parsed : BlockEditorCore.TextBase.keep(blocks, parsed, typed);
            int focus = -1;
            int start = -1;
            int end = -1;
            if (typing) {
                focus = BlockEditorCore.TextBase.follow(typed, blocks, shown);
                start = Math.max(0, activeBlockInput.getSelectionStart());
                end = Math.max(start, activeBlockInput.getSelectionEnd());
                if (focus >= 0 && shown.get(focus) != activeBlock) {
                    start = BlockEditorCore.TextBase.follow(serializeEditable(activeBlockInput.getText().subSequence(0, start)).length(),
                        serializeEditable(activeBlockInput.getText()), shown.get(focus).text);
                    start = shownText(shown.get(focus)).offset(start);
                    end = start;
                }
            }
            blockSpannables.keySet().retainAll(shown);
            activeBlock = null;
            activeBlockInput = null;
            Runnable restoreScroll = keepScroll();
            rebuilding = true;
            try {
                currentTitle = shownTitle;
                blocks.clear();
                blocks.addAll(shown);
                String oldTitle = titleInput.getText().toString();
                if (!oldTitle.equals(currentTitle)) {
                    int from = titleInput.getSelectionStart();
                    int to = titleInput.getSelectionEnd();
                    titleInput.setText(currentTitle);
                    if (titleInput.hasFocus() && from >= 0 && to >= from) {
                        from = BlockEditorCore.TextBase.follow(from, oldTitle, currentTitle);
                        titleInput.setSelection(from, Math.max(from, BlockEditorCore.TextBase.follow(to, oldTitle, currentTitle)));
                    }
                }
                titleInput.setEnabled(!next.readOnly);
                titleInput.setFocusable(!next.readOnly);
                titleInput.setFocusableInTouchMode(!next.readOnly);
            } finally {
                rebuilding = false;
            }
            rebuildBlocks(focus, start);
            if (activeBlockInput != null && end > start) {
                int length = activeBlockInput.getText().length();
                activeBlockInput.setSelection(Math.min(start, length), Math.min(end, length));
            }
            // Suggestions stay open while the cursor is still behind their prefix.
            if (suggesting && activeBlockInput != null) evaluateTriggers(activeBlock, activeBlockInput, false);
            restoreScroll.run();
            updateStatus();
        }

        /** Focusing a rebuilt block scrolls to it, even for someone reading elsewhere. */
        private Runnable keepScroll() {
            for (ViewParent parent = root.getParent(); parent instanceof View; parent = parent.getParent()) {
                if (parent instanceof ScrollView) {
                    ScrollView scroll = (ScrollView) parent;
                    int y = scroll.getScrollY();
                    return () -> host.post(() -> scroll.scrollTo(scroll.getScrollX(), y));
                }
            }
            return () -> {};
        }

        @Override
        public void suspend() {
            if (!savesItself()) cancelInFlightSave();
            dismissSlashDialog();
            dismissTriggerUI(false);
            if (savesItself() && isDirty()) triggerSave();
            updateStatus();
        }

        @Override
        public void dispose() {
            leaveText();
            disposed = true;
            emit = null;
            saveCoordinator.dispose();
            saveButton.setEnabled(false);
            dismissSlashDialog();
            dismissTriggerUI(false);
            blockSpannables.clear();
        }

        /** Hands unsaved text to Go when this editor stops showing its document. */
        private void leaveText() {
            host.removeCallbacks(autoSaveTimer);
            autoSave.reset();
            if (disposed || !savesItself() || !(saveCoordinator.isSaving() || isDirty())) return;
            owesSave = false;
            saveCoordinator.leave(session(), base.revision, currentTitle, BlockEditorCore.renderMarkdown(blocks));
            base.stopSaving();
        }

        private void scheduleAutoSave() {
            if (disposed || saveCoordinator.isSaving()) return;
            if (!isDirty()) owesSave = false;
            if (!savesItself() || !isDirty()) {
                host.removeCallbacks(autoSaveTimer);
                autoSave.reset();
            } else if (autoSave.changed(currentTitle, BlockEditorCore.renderMarkdown(blocks), base.waiting)) {
                host.removeCallbacks(autoSaveTimer);
                host.postDelayed(autoSaveTimer, BlockEditorCore.AutoSave.DELAY_MILLIS);
            }
        }

        private void cancelInFlightSave() {
            saveCoordinator.cancelInFlightSave();
            autoSave.reset();
            base.stopSaving();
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
            return doc != null && base.isDirty(currentTitle, BlockEditorCore.renderMarkdown(blocks));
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
            rebuildCustomToolbarActions();
            if (doc.readOnly) {
                dismissTriggerUI(false);
            }
        }

        private void rebuildCustomToolbarActions() {
            customToolbarRow.removeAllViews();
            if (doc == null || doc.readOnly || doc.toolbarActions.isEmpty()) {
                customToolbarRow.setVisibility(View.GONE);
                return;
            }
            Activity activity = host.activity();
            if (activity == null) return;
            customToolbarRow.setVisibility(View.VISIBLE);
            for (BlockEditorCore.ToolbarAction act : doc.toolbarActions) {
                Button chip = new Button(activity);
                String glyph = toolbarIconGlyph(act.icon);
                chip.setText(glyph.isEmpty() ? act.label : glyph + " " + act.label);
                chip.setContentDescription(act.label);
                chip.setAllCaps(false);
                chip.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
                chip.setTypeface(Typeface.DEFAULT_BOLD);
                styleChip(chip);
                chip.setMinWidth(0);
                chip.setMinimumWidth(0);
                chip.setMinHeight(0);
                chip.setMinimumHeight(0);
                chip.setPadding(host.dp(11), host.dp(6), host.dp(11), host.dp(6));
                host.identifyView(chip, "gofastr.blockeditor.action." + act.id);
                chip.setOnClickListener(v -> handleCustomToolbarAction(act));
                LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
                lp.setMarginEnd(host.dp(6));
                customToolbarRow.addView(chip, lp);
            }
            View sep = new View(activity);
            sep.setBackgroundColor(dividerColor());
            LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(Math.max(1, host.dp(1)), host.dp(20));
            slp.setMarginEnd(host.dp(6));
            customToolbarRow.addView(sep, slp);
        }

        private static String toolbarIconGlyph(String icon) {
            if (icon == null || icon.isEmpty()) return "";
            switch (icon.toLowerCase(Locale.ROOT)) {
                case "at":
                case "mention":
                    return "@";
                case "hash":
                case "tag":
                case "channel":
                    return "#";
                case "doc":
                case "document":
                case "page":
                case "note":
                    return "\u00a7";
                case "quote":
                case "citation":
                case "cite":
                    return "\u201c";
                case "plus":
                case "add":
                    return "+";
                case "link":
                    return "\u2197";
                default:
                    return "";
            }
        }

        private void updateStatus() {
            if (doc == null) return;
            scheduleAutoSave();
            // Saves that follow every pause would interrupt a screen reader.
            String newer = "Newer version available";
            boolean announce = base.waiting && !saveCoordinator.isSaving() && !newer.contentEquals(statusView.getText());
            statusView.setAccessibilityLiveRegion(savesItself() && !announce
                ? View.ACCESSIBILITY_LIVE_REGION_NONE : View.ACCESSIBILITY_LIVE_REGION_POLITE);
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
            if (base.waiting) {
                statusView.setText(newer);
                statusView.setTextColor(0xFFD97706);
                showWaitingText();
            } else if (isDirty()) {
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
            row.addView(customToolbarRow);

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
                styleChip(btn);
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
            SpannableStringBuilder cached = blockSpannables.get(block);
            if (cached != null && serializeEditable(cached).equals(block.text)) {
                input.setText(new SpannableStringBuilder(cached));
            } else {
                blockSpannables.remove(block);
                input.setText(tokenized(block));
            }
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
                input.setOnFocusChangeListener((v, hasFocus) -> {
                    if (hasFocus) {
                        if (activeTriggerBlock != null && activeTriggerBlock != block) {
                            dismissTriggerUI(false);
                        }
                        activeBlock = block;
                        activeBlockInput = input;
                    } else {
                        showWaitingText();
                    }
                });
                input.setOnKeyListener((v, keyCode, event) -> {
                    if (keyCode == KeyEvent.KEYCODE_DEL
                        && event != null
                        && event.getAction() == KeyEvent.ACTION_DOWN) {
                        Editable ed = input.getText();
                        int selStart = input.getSelectionStart();
                        int selEnd = input.getSelectionEnd();
                        if (ed != null && selStart == selEnd && selStart > 0) {
                            BlockTokenSpan[] spans = ed.getSpans(selStart - 1, selStart, BlockTokenSpan.class);
                            if (spans != null && spans.length > 0) {
                                int spanStart = ed.getSpanStart(spans[0]);
                                int spanEnd = ed.getSpanEnd(spans[0]);
                                if (spanStart >= 0 && spanEnd > spanStart) {
                                    updatingBlockInput = true;
                                    try {
                                        ed.removeSpan(spans[0]);
                                        ed.delete(spanStart, spanEnd);
                                        input.setSelection(Math.min(spanStart, ed.length()));
                                    } finally {
                                        updatingBlockInput = false;
                                    }
                                    syncBlockTextFromInput(block, ed);
                                    dismissTriggerUI(false);
                                    updateStatus();
                                    return true;
                                }
                            }
                        }
                    }
                    return false;
                });
                input.addTextChangedListener(new SimpleTextWatcher() {
                    private int insertStart = 0;
                    private int insertCount = 0;

                    @Override
                    public void onTextChanged(CharSequence s, int start, int before, int count) {
                        if (rebuilding || updatingBlockInput) return;
                        insertStart = start;
                        insertCount = count;
                    }

                    @Override
                    public void afterTextChanged(Editable s) {
                        if (rebuilding || updatingBlockInput) return;
                        int start = insertStart;
                        int count = insertCount;
                        insertStart = 0;
                        insertCount = 0;

                        if (s != null) {
                            cleanupDamagedTokens(s, input);
                        }

                        int currentIdx = blocks.indexOf(block);
                        if (currentIdx < 0) return;

                        boolean hasTokens = s != null && !extractTokenBounds(s).isEmpty();
                        String rawValue = s == null ? "" : s.toString();

                        if (!hasTokens) {
                            BlockEditorCore.EnterEditResult split = BlockEditorCore.applyInsertedText(
                                blocks, currentIdx, rawValue, start, count
                            );
                            if (split.handled) {
                                blockSpannables.remove(block);
                                dismissTriggerUI(false);
                                BlockEditorCore.Block focusTarget = split.insertedBlock != null ? split.insertedBlock : block;
                                scheduleRebuild(focusTarget, split.cursorPosition);
                                return;
                            }
                        } else if (count > 0 && !"code".equals(block.kind)) {
                            int safeStart = Math.max(0, Math.min(start, rawValue.length()));
                            int safeEnd = Math.max(safeStart, Math.min(start + count, rawValue.length()));
                            int relNl = rawValue.substring(safeStart, safeEnd).indexOf('\n');
                            if (relNl >= 0) {
                                int nl = safeStart + relNl;
                                SpannableStringBuilder beforeSp = new SpannableStringBuilder(s.subSequence(0, nl));
                                SpannableStringBuilder afterSp = new SpannableStringBuilder(s.subSequence(nl + 1, s.length()));
                                dismissTriggerUI(false);
                                if (blocks.size() < BlockEditorCore.MAX_BLOCKS) {
                                    block.text = serializeEditable(beforeSp);
                                    blockSpannables.put(block, beforeSp);
                                    String nextKind = BlockEditorCore.isListKind(block.kind) ? block.kind : "paragraph";
                                    BlockEditorCore.Block nextBlock = new BlockEditorCore.Block(nextKind, serializeEditable(afterSp), false, "");
                                    blockSpannables.put(nextBlock, afterSp);
                                    blocks.add(currentIdx + 1, nextBlock);
                                    scheduleRebuild(nextBlock, 0);
                                    return;
                                }
                            }
                        }

                        syncBlockTextFromInput(block, s);
                        boolean hasCustomSlash = doc != null && hasTriggerPrefix(doc.triggers, "/");
                        if (!hasTokens && !hasCustomSlash && "/".equals(rawValue) && !"code".equals(block.kind)) {
                            dismissTriggerUI(false);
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
                        if (!hasTokens && !"code".equals(block.kind) && applyShortcut(block, rawValue)) {
                            dismissTriggerUI(false);
                            return;
                        }
                        evaluateTriggers(block, input, true);
                        updateStatus();
                    }
                });
            }

            blockInputs.add(input);
            if (requestFocus && editable) {
                activeBlock = block;
                activeBlockInput = input;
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
                    showWaitingText();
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
                session(),
                base.revision,
                titleSnapshot,
                rendered,
                new BlockEditorCore.SaveCallback() {
                    @Override
                    public void onSavingChanged(boolean saving) {
                        if (saving) base.saving(titleSnapshot, rendered);
                        saveButton.setEnabled(!saving && doc != null && doc.canSave());
                        updateStatus();
                    }

                    @Override
                    public void onFinished(boolean ok, String title, String markdown, String revision) {
                        autoSave.finished(ok);
                        if (ok) {
                            if (base.saved(title, markdown, revision)) showText(false);
                            updateStatus();
                        } else {
                            base.failed();
                            if (base.stopSaving()) {
                                showText(false);
                                // The text the app sent was the text being saved.
                                if (!isDirty()) return;
                            }
                            statusView.setAccessibilityLiveRegion(autoSave.firstFailure()
                                ? View.ACCESSIBILITY_LIVE_REGION_POLITE : View.ACCESSIBILITY_LIVE_REGION_NONE);
                            statusView.setText("Save failed");
                            statusView.setTextColor(0xFFDC2626);
                            showWaitingText();
                            if (savesItself()) {
                                host.removeCallbacks(autoSaveTimer);
                                host.postDelayed(autoSaveTimer, autoSave.retryDelayMillis());
                            }
                            scheduleAutoSave();
                        }
                    }
                }
            );
        }

        /** The platform's button background follows the phone, not the screen's theme. */
        private void styleChip(Button button) {
            button.setTextColor(host.accent());
            button.setBackground(roundedBox(accentTint(), host.dp(16), Math.max(1, host.dp(1)), accentBorder()));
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

        // ---- Triggers, Custom Toolbar Actions & Inline Tokens ----

        private static boolean hasTriggerPrefix(List<BlockEditorCore.Trigger> triggers, String prefix) {
            if (triggers == null) return false;
            for (BlockEditorCore.Trigger t : triggers) {
                if (prefix.equals(t.prefix)) return true;
            }
            return false;
        }

        private static BlockEditorCore.Trigger findTriggerByPrefix(List<BlockEditorCore.Trigger> triggers, String prefix) {
            if (triggers == null || prefix == null || prefix.isEmpty()) return null;
            for (BlockEditorCore.Trigger t : triggers) {
                if (prefix.equals(t.prefix)) return t;
            }
            return null;
        }

        private void emitEvent(String eventKey) {
            if (disposed || eventKey == null || eventKey.isEmpty() || emit == null) return;
            emit.accept(eventKey);
        }

        private void syncBlockTextFromInput(BlockEditorCore.Block block, Editable editable) {
            if (editable == null) {
                block.text = "";
                blockSpannables.remove(block);
                return;
            }
            block.text = serializeEditable(editable);
            if (extractTokenBounds(editable).isEmpty()) {
                blockSpannables.remove(block);
            } else {
                blockSpannables.put(block, new SpannableStringBuilder(editable));
            }
        }

        private void cleanupDamagedTokens(Editable s, EditText input) {
            BlockTokenSpan[] spans = s.getSpans(0, s.length(), BlockTokenSpan.class);
            if (spans == null || spans.length == 0) return;
            for (BlockTokenSpan span : spans) {
                int spStart = s.getSpanStart(span);
                int spEnd = s.getSpanEnd(span);
                if (spStart < 0 || spEnd <= spStart || spEnd > s.length()) {
                    s.removeSpan(span);
                    continue;
                }
                String actual = s.subSequence(spStart, spEnd).toString();
                if (!span.label.equals(actual)) {
                    updatingBlockInput = true;
                    try {
                        s.removeSpan(span);
                        s.delete(spStart, spEnd);
                        input.setSelection(Math.min(spStart, s.length()));
                    } finally {
                        updatingBlockInput = false;
                    }
                }
            }
        }

        private boolean ensureActiveEditableBlock() {
            if (activeBlock != null && activeBlockInput != null && blocks.contains(activeBlock)) {
                return true;
            }
            for (int i = blocks.size() - 1; i >= 0; i--) {
                if (!"divider".equals(blocks.get(i).kind) && i < blockInputs.size() && blockInputs.get(i) != null) {
                    activeBlock = blocks.get(i);
                    activeBlockInput = blockInputs.get(i);
                    activeBlockInput.requestFocus();
                    activeBlockInput.setSelection(activeBlockInput.getText().length());
                    return true;
                }
            }
            if (blocks.size() < BlockEditorCore.MAX_BLOCKS) {
                BlockEditorCore.Block p = new BlockEditorCore.Block("paragraph", "", false, "");
                blocks.add(p);
                rebuildBlocks(blocks.size() - 1, 0);
                return activeBlock != null && activeBlockInput != null;
            }
            return false;
        }

        private void handleCustomToolbarAction(BlockEditorCore.ToolbarAction action) {
            if (disposed || doc == null || doc.readOnly || action == null) return;

            if (!action.triggerPrefix.isEmpty()) {
                BlockEditorCore.Trigger trigger = findTriggerByPrefix(doc.triggers, action.triggerPrefix);
                if (trigger != null && ensureActiveEditableBlock()) {
                    EditText targetInput = activeBlockInput;
                    BlockEditorCore.Block targetBlock = activeBlock;
                    Editable ed = targetInput.getText();
                    int selStart = Math.max(0, targetInput.getSelectionStart());
                    int selEnd = Math.max(selStart, targetInput.getSelectionEnd());
                    String pres = trigger.resolvedPresentation();
                    if ("action".equals(pres)) {
                        emitEvent(trigger.event);
                    } else if ("sheet".equals(pres)) {
                        BlockEditorCore.TriggerMatch match = new BlockEditorCore.TriggerMatch(
                            trigger, trigger.prefix, "", selStart, selEnd
                        );
                        activeTriggerMatch = match;
                        activeTriggerBlock = targetBlock;
                        activeTriggerInput = targetInput;
                        showTriggerSheet(match, targetBlock, targetInput);
                    } else if (ed != null) {
                        boolean needsSpace = selStart > 0 && !Character.isWhitespace(ed.charAt(selStart - 1));
                        String insert = (needsSpace ? " " : "") + trigger.prefix;
                        updatingBlockInput = true;
                        try {
                            ed.replace(selStart, selEnd, insert);
                            targetInput.setSelection(Math.min(selStart + insert.length(), ed.length()));
                        } finally {
                            updatingBlockInput = false;
                        }
                        syncBlockTextFromInput(targetBlock, ed);
                        dismissedTriggerKey = "";
                        evaluateTriggers(targetBlock, targetInput, true);
                        updateStatus();
                    }
                }
            }

            if (!action.insertText.isEmpty() && ensureActiveEditableBlock()) {
                Editable ed = activeBlockInput.getText();
                if (ed != null) {
                    int selStart = Math.max(0, activeBlockInput.getSelectionStart());
                    int selEnd = Math.max(selStart, activeBlockInput.getSelectionEnd());
                    updatingBlockInput = true;
                    try {
                        ed.replace(selStart, selEnd, action.insertText);
                        activeBlockInput.setSelection(Math.min(selStart + action.insertText.length(), ed.length()));
                    } finally {
                        updatingBlockInput = false;
                    }
                    syncBlockTextFromInput(activeBlock, ed);
                    updateStatus();
                }
            }

            if (!action.event.isEmpty()) {
                emitEvent(action.event);
            }
        }

        private void evaluateTriggers(BlockEditorCore.Block block, EditText input, boolean allowSideEffects) {
            if (disposed || doc == null || doc.readOnly || doc.triggers.isEmpty()) {
                dismissTriggerUI(false);
                return;
            }
            Editable ed = input.getText();
            if (ed == null) {
                dismissTriggerUI(false);
                return;
            }
            int cursor = input.getSelectionStart();
            if (cursor < 0) cursor = ed.length();
            List<int[]> tokenBounds = extractTokenBounds(ed);
            BlockEditorCore.TriggerMatch match = BlockEditorCore.detectTrigger(doc.triggers, ed.toString(), cursor, tokenBounds);
            if (match == null) {
                dismissedTriggerKey = "";
                lastActionTriggerKey = "";
                dismissTriggerUI(false);
                return;
            }

            String spanKey = System.identityHashCode(block) + ":" + match.prefix + "@" + match.start;
            if (spanKey.equals(dismissedTriggerKey)) {
                activeTriggerMatch = null;
                activeTriggerBlock = null;
                activeTriggerInput = null;
                triggerTray.setVisibility(View.GONE);
                return;
            }

            activeTriggerMatch = match;
            activeTriggerBlock = block;
            activeTriggerInput = input;

            String pres = match.trigger.resolvedPresentation();
            if ("action".equals(pres)) {
                triggerTray.setVisibility(View.GONE);
                if (allowSideEffects && !spanKey.equals(lastActionTriggerKey) && !match.trigger.event.isEmpty()) {
                    lastActionTriggerKey = spanKey;
                    try {
                        updatingBlockInput = true;
                        try {
                            int s = Math.max(0, Math.min(match.start, ed.length()));
                            int e = Math.max(s, Math.min(match.end, ed.length()));
                            ed.delete(s, e);
                            input.setSelection(Math.min(s, ed.length()));
                        } finally {
                            updatingBlockInput = false;
                        }
                        syncBlockTextFromInput(block, ed);
                        activeTriggerMatch = null;
                        activeTriggerBlock = null;
                        activeTriggerInput = null;
                        updateStatus();
                        emitEvent(match.trigger.event);
                    } finally {
                        lastActionTriggerKey = "";
                    }
                }
            } else if ("sheet".equals(pres)) {
                triggerTray.setVisibility(View.GONE);
                if (allowSideEffects) {
                    showTriggerSheet(match, block, input);
                }
            } else {
                renderTriggerPopover(match, block, input);
            }
        }

        private void renderTriggerPopover(BlockEditorCore.TriggerMatch match, BlockEditorCore.Block block, EditText input) {
            Activity activity = host.activity();
            if (activity == null) return;
            String title = match.trigger.label.isEmpty() ? "Suggestions (" + match.prefix + ")" : match.trigger.label;
            triggerTrayHeader.setText(title);
            triggerTrayList.removeAllViews();

            List<BlockEditorCore.TriggerItem> filtered = BlockEditorCore.filterTriggerItems(match.trigger, match.query);
            if (filtered.isEmpty()) {
                TextView empty = new TextView(activity);
                empty.setText("No matching items");
                empty.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
                empty.setTextColor(host.muted());
                empty.setPadding(host.dp(6), host.dp(8), host.dp(6), host.dp(8));
                triggerTrayList.addView(empty);
            } else {
                int limit = Math.min(filtered.size(), 50);
                for (int i = 0; i < limit; i++) {
                    BlockEditorCore.TriggerItem item = filtered.get(i);
                    triggerTrayList.addView(buildTriggerItemRow(activity, item, () -> applyTriggerItem(item, match, block, input)));
                }
            }
            triggerTray.setVisibility(View.VISIBLE);
        }

        private View buildTriggerItemRow(Activity activity, BlockEditorCore.TriggerItem item, Runnable onClick) {
            LinearLayout row = new LinearLayout(activity);
            row.setOrientation(LinearLayout.HORIZONTAL);
            row.setGravity(Gravity.CENTER_VERTICAL);
            row.setBackground(roundedBox(host.background(), host.dp(10), 0, 0));
            row.setPadding(host.dp(10), host.dp(8), host.dp(10), host.dp(8));
            row.setClickable(true);
            row.setFocusable(true);
            row.setContentDescription(item.label + (item.subtitle.isEmpty() ? "" : ", " + item.subtitle));
            host.identifyView(row, "gofastr.blockeditor.trigger.item." + item.id);
            row.setOnClickListener(v -> onClick.run());

            int accent = BlockEditorCore.parseHexColorRGB(item.tint, host.accent());
            View dot = new View(activity);
            dot.setBackground(roundedBox(accent, host.dp(4), 0, 0));
            LinearLayout.LayoutParams dlp = new LinearLayout.LayoutParams(host.dp(8), host.dp(8));
            dlp.setMarginEnd(host.dp(10));
            row.addView(dot, dlp);

            LinearLayout col = new LinearLayout(activity);
            col.setOrientation(LinearLayout.VERTICAL);
            TextView lbl = new TextView(activity);
            lbl.setText(item.label);
            lbl.setTextSize(TypedValue.COMPLEX_UNIT_SP, 14);
            lbl.setTypeface(Typeface.DEFAULT_BOLD);
            lbl.setTextColor(host.ink());
            col.addView(lbl);
            if (!item.subtitle.isEmpty()) {
                TextView sub = new TextView(activity);
                sub.setText(item.subtitle);
                sub.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12);
                sub.setTextColor(host.muted());
                col.addView(sub);
            }
            row.addView(col, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

            if (!item.badge.isEmpty()) {
                TextView badge = new TextView(activity);
                badge.setText(item.badge);
                badge.setTextSize(TypedValue.COMPLEX_UNIT_SP, 11);
                badge.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
                badge.setTextColor(accent);
                badge.setBackground(roundedBox((accent & 0x00FFFFFF) | 0x24000000, host.dp(6), 0, 0));
                badge.setPadding(host.dp(6), host.dp(2), host.dp(6), host.dp(2));
                row.addView(badge);
            }

            LinearLayout.LayoutParams rlp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            rlp.bottomMargin = host.dp(4);
            row.setLayoutParams(rlp);
            return row;
        }

        private void showTriggerSheet(BlockEditorCore.TriggerMatch match, BlockEditorCore.Block block, EditText input) {
            if (disposed || doc == null || doc.readOnly) return;
            if (activeTriggerDialog != null && activeTriggerDialog.isShowing()) return;
            Activity activity = host.activity();
            if (activity == null || activity.isFinishing() || activity.isDestroyed()) return;

            LinearLayout container = new LinearLayout(activity);
            container.setOrientation(LinearLayout.VERTICAL);
            container.setPadding(host.dp(16), host.dp(10), host.dp(16), host.dp(8));

            EditText search = new EditText(activity);
            search.setHint("Search\u2026");
            search.setText(match.query);
            search.setSingleLine(true);
            search.setTextColor(host.ink());
            search.setHintTextColor(host.muted());
            host.identifyView(search, "gofastr.blockeditor.trigger.sheet.search");
            container.addView(search);

            ScrollView scroll = new ScrollView(activity);
            LinearLayout list = new LinearLayout(activity);
            list.setOrientation(LinearLayout.VERTICAL);
            scroll.addView(list);
            LinearLayout.LayoutParams slp = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, host.dp(260));
            slp.topMargin = host.dp(8);
            container.addView(scroll, slp);

            final String triggerPrefix = match.prefix;
            final Runnable populate = () -> {
                list.removeAllViews();
                BlockEditorCore.Trigger latest = findTriggerByPrefix(doc != null ? doc.triggers : null, triggerPrefix);
                if (latest == null) latest = match.trigger;
                String q = search.getText() == null ? "" : search.getText().toString();
                List<BlockEditorCore.TriggerItem> filtered = BlockEditorCore.filterTriggerItems(latest, q);
                if (filtered.isEmpty()) {
                    TextView empty = new TextView(activity);
                    empty.setText("No matching items");
                    empty.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
                    empty.setTextColor(host.muted());
                    empty.setPadding(host.dp(6), host.dp(12), host.dp(6), host.dp(12));
                    list.addView(empty);
                    return;
                }
                for (BlockEditorCore.TriggerItem item : filtered) {
                    list.addView(buildTriggerItemRow(activity, item, () -> {
                        dismissTriggerUI(false);
                        applyTriggerItem(item, match, block, input);
                    }));
                }
            };
            refreshTriggerSheet = populate;
            search.addTextChangedListener(new SimpleTextWatcher() {
                @Override
                public void afterTextChanged(Editable s) {
                    populate.run();
                }
            });
            populate.run();

            String title = match.trigger.label.isEmpty() ? "Insert " + match.prefix : match.trigger.label;
            AlertDialog dialog = new AlertDialog.Builder(activity)
                .setTitle(title)
                .setView(container)
                .setNegativeButton("Cancel", (d, which) -> dismissTriggerUI(true))
                .setOnDismissListener(d -> {
                    if (activeTriggerDialog == d) {
                        activeTriggerDialog = null;
                        refreshTriggerSheet = null;
                    }
                    showWaitingText();
                })
                .create();
            activeTriggerDialog = dialog;
            dialog.show();
        }

        private void applyTriggerItem(
            BlockEditorCore.TriggerItem item,
            BlockEditorCore.TriggerMatch match,
            BlockEditorCore.Block targetBlock,
            EditText targetInput
        ) {
            dismissTriggerUI(false);
            dismissedTriggerKey = "";
            lastActionTriggerKey = "";

            if (targetBlock != null && targetInput != null && blocks.contains(targetBlock)) {
                Editable ed = targetInput.getText();
                if (ed != null) {
                    int start = Math.max(0, Math.min(match.start, ed.length()));
                    int end = Math.max(start, Math.min(match.end, ed.length()));
                    updatingBlockInput = true;
                    try {
                        if (!item.insertText.isEmpty() && !item.tokenLabel.isEmpty()) {
                            boolean endsWithSpace = item.insertText.endsWith(" ");
                            String wire = endsWithSpace
                                ? item.insertText.substring(0, item.insertText.length() - 1)
                                : item.insertText;
                            SpannableStringBuilder token = new SpannableStringBuilder(item.tokenLabel);
                            token.setSpan(
                                tokenSpan(item.tokenLabel, wire, item.tint),
                                0,
                                item.tokenLabel.length(),
                                Spanned.SPAN_EXCLUSIVE_EXCLUSIVE
                            );
                            boolean nextIsWs = end < ed.length() && Character.isWhitespace(ed.charAt(end));
                            if (endsWithSpace || (!item.insertText.endsWith("\n") && !nextIsWs)) {
                                token.append(" ");
                            }
                            ed.replace(start, end, token);
                            targetInput.setSelection(Math.min(start + token.length(), ed.length()));
                        } else if (!item.insertText.isEmpty()) {
                            ed.replace(start, end, item.insertText);
                            targetInput.setSelection(Math.min(start + item.insertText.length(), ed.length()));
                        } else {
                            ed.delete(start, end);
                            targetInput.setSelection(Math.min(start, ed.length()));
                        }
                    } finally {
                        updatingBlockInput = false;
                    }
                    syncBlockTextFromInput(targetBlock, ed);
                    updateStatus();
                }
            }

            if (!item.event.isEmpty()) {
                emitEvent(item.event);
            }
        }

        private void refreshOpenTriggerUI() {
            if (refreshTriggerSheet != null && activeTriggerDialog != null && activeTriggerDialog.isShowing()) {
                refreshTriggerSheet.run();
            }
            if (triggerTray.getVisibility() == View.VISIBLE
                && activeTriggerBlock != null
                && activeTriggerInput != null
                && blocks.contains(activeTriggerBlock)) {
                evaluateTriggers(activeTriggerBlock, activeTriggerInput, false);
            }
        }

        private void dismissTriggerUI(boolean rememberDismissed) {
            if (rememberDismissed && activeTriggerMatch != null && activeTriggerBlock != null) {
                dismissedTriggerKey = System.identityHashCode(activeTriggerBlock)
                    + ":" + activeTriggerMatch.prefix + "@" + activeTriggerMatch.start;
            }
            activeTriggerMatch = null;
            activeTriggerBlock = null;
            activeTriggerInput = null;
            refreshTriggerSheet = null;
            triggerTray.setVisibility(View.GONE);
            if (activeTriggerDialog != null) {
                try {
                    if (activeTriggerDialog.isShowing()) {
                        activeTriggerDialog.dismiss();
                    }
                } catch (Exception ignored) {
                }
                activeTriggerDialog = null;
            }
        }

        private BlockEditorCore.ShownText shownText(BlockEditorCore.Block block) {
            return new BlockEditorCore.ShownText(block.text,
                "code".equals(block.kind) ? Collections.emptyList() : doc.tokens);
        }

        private CharSequence tokenized(BlockEditorCore.Block block) {
            BlockEditorCore.ShownText shown = shownText(block);
            if (shown.tokens.isEmpty()) return block.text;
            SpannableStringBuilder out = new SpannableStringBuilder(shown.text);
            for (int i = 0; i < shown.tokens.size(); i++) {
                BlockEditorCore.Token token = shown.tokens.get(i);
                int start = shown.starts.get(i);
                out.setSpan(tokenSpan(token.label, token.text, token.tint), start, start + token.label.length(), Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
            }
            return out;
        }

        private BlockTokenSpan tokenSpan(String label, String wire, String tint) {
            int fg = BlockEditorCore.parseHexColorRGB(tint, host.accent());
            return new BlockTokenSpan(label, wire, fg, (fg & 0x00FFFFFF) | 0x26000000, host.dp(6), host.dp(6));
        }

        private static List<int[]> extractTokenBounds(CharSequence cs) {
            if (!(cs instanceof Spanned)) return Collections.emptyList();
            Spanned sp = (Spanned) cs;
            BlockTokenSpan[] spans = sp.getSpans(0, sp.length(), BlockTokenSpan.class);
            if (spans == null || spans.length == 0) return Collections.emptyList();
            List<int[]> bounds = new ArrayList<>(spans.length);
            for (BlockTokenSpan span : spans) {
                int s = sp.getSpanStart(span);
                int e = sp.getSpanEnd(span);
                if (s >= 0 && e > s) {
                    bounds.add(new int[]{s, e});
                }
            }
            return bounds;
        }

        private static String serializeEditable(CharSequence cs) {
            if (cs == null) return "";
            if (!(cs instanceof Spanned)) return cs.toString();
            Spanned sp = (Spanned) cs;
            BlockTokenSpan[] spans = sp.getSpans(0, sp.length(), BlockTokenSpan.class);
            if (spans == null || spans.length == 0) return cs.toString();
            List<int[]> bounds = new ArrayList<>(spans.length);
            List<String> wires = new ArrayList<>(spans.length);
            for (BlockTokenSpan span : spans) {
                int s = sp.getSpanStart(span);
                int e = sp.getSpanEnd(span);
                if (s >= 0 && e > s) {
                    bounds.add(new int[]{s, e});
                    wires.add(span.wireText);
                }
            }
            return BlockEditorCore.serializeTokenizedText(cs.toString(), bounds, wires);
        }
    }

    private static final class BlockTokenSpan extends ReplacementSpan {
        final String label;
        final String wireText;
        final int fgColor;
        final int bgColor;
        final float padH;
        final float radius;

        BlockTokenSpan(String label, String wireText, int fgColor, int bgColor, float padH, float radius) {
            this.label = label;
            this.wireText = wireText;
            this.fgColor = fgColor;
            this.bgColor = bgColor;
            this.padH = padH;
            this.radius = radius;
        }

        @Override
        public int getSize(Paint paint, CharSequence text, int start, int end, Paint.FontMetricsInt fm) {
            boolean prevFakeBold = paint.isFakeBoldText();
            paint.setFakeBoldText(true);
            int width = Math.round(paint.measureText(label) + padH * 2f + 4f);
            paint.setFakeBoldText(prevFakeBold);
            return width;
        }

        @Override
        public void draw(Canvas canvas, CharSequence text, int start, int end, float x, int top, int y, int bottom, Paint paint) {
            int savedColor = paint.getColor();
            boolean prevFakeBold = paint.isFakeBoldText();
            paint.setFakeBoldText(true);
            float textWidth = paint.measureText(label);
            Paint.FontMetrics fm = paint.getFontMetrics();
            float rectTop = y + fm.ascent - 2f;
            float rectBottom = y + fm.descent + 2f;
            RectF rect = new RectF(x + 2f, rectTop, x + 2f + textWidth + padH * 2f, rectBottom);
            paint.setColor(bgColor);
            canvas.drawRoundRect(rect, radius, radius, paint);
            paint.setColor(fgColor);
            canvas.drawText(label, x + 2f + padH, y, paint);
            paint.setFakeBoldText(prevFakeBold);
            paint.setColor(savedColor);
        }
    }

    private abstract static class SimpleTextWatcher implements TextWatcher {
        @Override public void beforeTextChanged(CharSequence s, int start, int count, int after) {}
        @Override public void onTextChanged(CharSequence s, int start, int before, int count) {}
    }
}
