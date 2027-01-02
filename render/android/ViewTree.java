package dev.gofastr.nativeui;

import android.animation.Animator;
import android.animation.AnimatorListenerAdapter;
import android.animation.ObjectAnimator;
import android.animation.TimeInterpolator;
import android.animation.ValueAnimator;
import android.content.Context;
import android.content.res.ColorStateList;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.Outline;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.PorterDuff;
import android.graphics.Typeface;
import android.graphics.drawable.ColorDrawable;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.StateListDrawable;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.text.Editable;
import android.text.InputFilter;
import android.text.InputType;
import android.text.Spanned;
import android.text.TextWatcher;
import android.util.LruCache;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.HapticFeedbackConstants;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.VelocityTracker;
import android.view.View;
import android.view.ViewGroup;
import android.view.ViewOutlineProvider;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.animation.DecelerateInterpolator;
import android.view.animation.LinearInterpolator;
import android.view.inputmethod.EditorInfo;
import android.widget.AdapterView;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.HorizontalScrollView;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.RadioButton;
import android.widget.RadioGroup;
import android.widget.ScrollView;
import android.widget.SeekBar;
import android.widget.Spinner;
import android.widget.Switch;
import android.widget.TextView;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.BiConsumer;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.function.Predicate;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/** Composable native Android view-tree renderer for Go-authored view/v1 screens. */
final class ViewTree {
    static final String CAPABILITY = "view/v1";
    static final String PATCH_CAPABILITY = "view-patch/v1";
    static final String VIEW_ID = "native.view.root";

    interface ComponentMount {
        View mount(String componentId);
    }

    private final Context context;
    private final FrameLayout root;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private final List<ValueAnimator> animators = new ArrayList<>();
    private final List<DropEntry> dropZones = new ArrayList<>();
    private final List<SwipeEntry> swipeEntries = new ArrayList<>();

    private BiConsumer<String, Map<String, String>> onAction;
    private Consumer<String> onDestination;
    private ComponentMount onMountComponent;
    private final Map<String, View> scrollViewsById = new HashMap<>();
    private final Map<String, int[]> savedScrollOffsets = new HashMap<>();
    private final Map<String, MountedOneShotAnim> mountedOneShotAnims = new HashMap<>();
    private final Set<String> seenOneShotAnimIds = new HashSet<>();
    private final Map<String, MountedNode> mountedById = new HashMap<>();
    private final List<MountedNode> motionNodes = new ArrayList<>();
    private final List<MountedNode> sequenceNodes = new ArrayList<>();
    private MountedNode rootMounted = null;
    /** The tree Go sent; the tree mounted has local state resolved into it. */
    private JSONObject currentTree = null;
    private LocalStore localStore = null;
    private final SeqRunner seqRunner = new SeqRunner();
    private boolean seqTicking = false;
    /** The clock sequences run on, in milliseconds; tests replace it. */
    java.util.function.DoubleSupplier sequenceClock = () -> android.os.SystemClock.uptimeMillis();
    private JSONObject currentTheme = null;
    private String lastThemeSerialized = "";
    private boolean dragActive = false;
    private long lastDragEndMs = 0L;
    private boolean scrubActive = false;
    private long lastScrubEndMs = 0L;
    private long lastSwipeEndMs = 0L;
    private ActiveDrag activeDrag = null;
    private final Map<Integer, float[]> swipePointers = new HashMap<>();
    private int swipeMaxPointers = 0;
    private boolean swipeFiredForStream = false;
    private ActiveHold activeHold = null;
    private long lastHoldEndMs = 0L;
    private final List<Runnable> activeScrubCancels = new ArrayList<>();
    private boolean rebuilding = false;
    private Object animatorScaleListener = null;
    private boolean lastReducedMotion = false;
    /** Overlay layers in tree order, shown above the window content. */
    private final List<OverlayLayer> overlayLayers = new ArrayList<>();
    private final List<OverlayLayer> mountedOverlays = new ArrayList<>();
    /** What an open overlay changed on the views it covers, to restore when it closes. */
    private final Map<View, int[]> modalHidden = new HashMap<>();
    /** Nodes with aspectRatio, widthFraction or heightFraction, sized after each layout. */
    private final List<MountedNode> sizedNodes = new ArrayList<>();
    /** TalkBack custom action ids: outside the standard action bits and android.R.id ranges. */
    private static final int A11Y_ACTION_BASE = 0x7E5A0000;

    private static final class MountedNode {
        JSONObject node;
        final String key;
        final String kind;
        View view;
        View sidewaysInner;
        View drawInner;
        ViewGroup container;
        final List<MountedNode> children = new ArrayList<>();
        VectorIconView vectorView;
        Switch switchControl;
        TextView switchLabel;
        boolean switchUpdating = false;
        float motionTX = 0f;
        float motionTY = 0f;
        float motionBaseTX = 0f;
        float motionBaseTY = 0f;
        Runnable scrubCancel;
        DrawOverlayView drawOverlay;
        boolean motionInitialized = false;
        boolean motionPressActive = false;
        boolean motionDragging = false;
        ValueAnimator motionAnimator = null;
        JSONObject appliedAnim = null;
        /** A disabled gestured node keeps its touches but sends no action from touch, keys or TalkBack. */
        boolean actionsDisabled = false;
        String hint = "";
        NodeAccessibilityDelegate accessibilityDelegate;
        NodeImageView image;
        TextInputControl textInput;
        SliderControl slider;
        PickerControl picker;
        OverlayLayer overlay;
        /** A native control's own background and padding, restored when its style goes away. */
        Drawable nativeBackground;
        int[] nativePadding;

        MountedNode(JSONObject node, View view) {
            this.node = node;
            String id = node.optString("id", "");
            this.key = id.isEmpty() ? null : id;
            this.kind = node.optString("kind", "box");
            this.view = view;
        }

        View contentView() {
            if (sidewaysInner != null) return sidewaysInner;
            if (drawInner != null) return drawInner;
            return view;
        }
    }

    private static final class ActiveHold {
        final float startRawX;
        final float startRawY;
        final float cancelPx;
        final String action;
        final Map<String, String> values;
        final JSONObject local;
        final long repeatMs;
        boolean fired = false;
        Runnable startTask;
        Runnable repeatTask;

        ActiveHold(float startRawX, float startRawY, float cancelPx, String action, Map<String, String> values, JSONObject local, long repeatMs) {
            this.startRawX = startRawX;
            this.startRawY = startRawY;
            this.cancelPx = cancelPx;
            this.action = action;
            this.values = values;
            this.local = local;
            this.repeatMs = repeatMs;
        }
    }

    private static final class MountedOneShotAnim {
        final String kind;
        final long startedAtMs;
        final long delayMs;
        final long durationMs;
        MountedOneShotAnim(String kind, long startedAtMs, long delayMs, long durationMs) {
            this.kind = kind;
            this.startedAtMs = startedAtMs;
            this.delayMs = delayMs;
            this.durationMs = durationMs;
        }
    }

    private static final class DropEntry {
        final String id;
        final View view;
        final JSONObject zone;
        final boolean disabled;
        final String label;
        DropEntry(String id, View view, JSONObject zone, boolean disabled, String label) {
            this.id = id;
            this.view = view;
            this.zone = zone;
            this.disabled = disabled;
            this.label = label;
        }
    }

    private static final class SwipeEntry {
        final MountedNode mounted;
        final View view;
        final JSONObject swipe;
        final boolean disabled;
        SwipeEntry(MountedNode mounted, View view, JSONObject swipe, boolean disabled) {
            this.mounted = mounted;
            this.view = view;
            this.swipe = swipe;
            this.disabled = disabled;
        }
    }

    private static final class ActiveDrag {
        final boolean tapMultiply;
        final boolean multiRemove;
        final int maxCount;
        final Runnable onPointerIncrement;
        final Runnable onMultiRemove;
        long lastPointerDownTime = -1L;
        int lastPointerDownIndex = -1;
        /** The view whose touch listener runs this drag. */
        View source;
        /** Ends the drag without a drop. */
        Runnable onCancel;
        /** A second finger ends a hold-to-drag that does not count fingers. */
        boolean cancelOnSecondFinger;
        ActiveDrag(boolean tapMultiply, boolean multiRemove, int maxCount, Runnable onPointerIncrement, Runnable onMultiRemove) {
            this.tapMultiply = tapMultiply;
            this.multiRemove = multiRemove;
            this.maxCount = maxCount;
            this.onPointerIncrement = onPointerIncrement;
            this.onMultiRemove = onMultiRemove;
        }
    }

    ViewTree(Context context) {
        this.context = context;
        this.root = new FrameLayout(context) {
            @Override
            public boolean dispatchTouchEvent(MotionEvent ev) {
                ActiveHold hold = activeHold;
                if (hold != null) {
                    switch (ev.getActionMasked()) {
                        case MotionEvent.ACTION_MOVE:
                            if (Math.hypot(ev.getRawX() - hold.startRawX, ev.getRawY() - hold.startRawY) > hold.cancelPx) {
                                cancelActiveHold(true);
                            }
                            break;
                        case MotionEvent.ACTION_UP:
                        case MotionEvent.ACTION_CANCEL:
                            cancelActiveHold(true);
                            break;
                        default:
                            break;
                    }
                }
                if (handleDragPointerEvent(ev)) {
                    super.dispatchTouchEvent(ev);
                    return true;
                }
                if (handleRootSwipeEvent(ev)) {
                    MotionEvent cancel = MotionEvent.obtain(ev.getDownTime(), ev.getEventTime(), MotionEvent.ACTION_CANCEL, ev.getX(), ev.getY(), 0);
                    super.dispatchTouchEvent(cancel);
                    cancel.recycle();
                    return true;
                }
                boolean handled = super.dispatchTouchEvent(ev);
                return handled || activeHold != null || hasActiveSwipeCandidate();
            }
        };
        GofastrActivity.identify(this.root, VIEW_ID);
    }

    View view() {
        return root;
    }

    /** Adds every mounted node's view by ID, for the reading place and ScrollTo. */
    void collectNodeViews(Map<String, View> out) {
        for (Map.Entry<String, MountedNode> entry : mountedById.entrySet()) {
            if (!shownEarly(entry.getValue().view)) out.put(entry.getKey(), entry.getValue().view);
        }
    }

    ScrollView primaryVerticalScrollView() {
        return findPrimaryVerticalScrollView(rootMounted);
    }

    private static ScrollView findPrimaryVerticalScrollView(MountedNode node) {
        if (node == null) return null;
        if (node.view instanceof ScrollView) {
            return (ScrollView) node.view;
        }
        if (node.sidewaysInner instanceof ScrollView) {
            return (ScrollView) node.sidewaysInner;
        }
        for (MountedNode child : node.children) {
            ScrollView found = findPrimaryVerticalScrollView(child);
            if (found != null) return found;
        }
        return null;
    }

    JSONObject currentTree() {
        return currentTree;
    }

    void bind(
            JSONObject screen,
            BiConsumer<String, Map<String, String>> onAction,
            Consumer<String> onDestination,
            ComponentMount onMountComponent) {
        JSONObject viewNode = screen == null ? null : screen.optJSONObject("view");
        JSONObject theme = screen == null ? null : screen.optJSONObject("theme");
        bindNode(viewNode, theme, onAction, onDestination, onMountComponent);
    }

    void bindNode(
            JSONObject viewNode,
            JSONObject theme,
            BiConsumer<String, Map<String, String>> onAction,
            Consumer<String> onDestination,
            ComponentMount onMountComponent) {
        this.onAction = onAction;
        this.onDestination = onDestination;
        this.onMountComponent = onMountComponent;
        watchAnimatorScale();
        watchWindow();
        // Go's tree is the authority: a node shown early in a dropped place goes back first.
        restorePendingPlacement(false);
        String themeKey = themeKey(theme);
        if (jsonNodeEquals(viewNode, currentTree) && themeKey.equals(lastThemeSerialized)
                && (viewNode == null || rootMounted != null)) {
            return;
        }
        reconcileTree(viewNode, theme, themeKey);
        root.post(this::reviewDragAfterReconcile);
    }

    void refreshTheme() {
        if (rootMounted == null) return;
        String nextThemeKey = themeKey(currentTheme);
        if (!nextThemeKey.equals(lastThemeSerialized)) {
            lastThemeSerialized = nextThemeKey;
        }
        restyleTextInputs(rootMounted);
    }

    boolean applyPatch(JSONObject patch) {
        if (currentTree == null || patch == null) {
            return false;
        }
        restorePendingPlacement(false);
        JSONObject nextTree = applyPatchToNode(currentTree, patch);
        if (nextTree == null) {
            return false;
        }
        String themeKey = themeKey(currentTheme);
        reconcileTree(nextTree, currentTheme, themeKey);
        root.post(this::reviewDragAfterReconcile);
        return true;
    }

    private void reconcileTree(JSONObject viewNode, JSONObject theme, String themeKey) {
        rebuilding = true;
        try {
            currentTree = viewNode;
            currentTheme = theme;
            boolean themeChanged = !themeKey.equals(lastThemeSerialized);
            if (themeChanged) {
                lastThemeSerialized = themeKey;
                if (theme != null) {
                    JSONObject bg = theme.optJSONObject("background");
                    if (bg != null) {
                        applyFill(root, bg, 0f, null);
                    } else {
                        root.setBackground(null);
                    }
                } else {
                    root.setBackground(null);
                }
            }

            Map<String, View> previousScrollViews = new HashMap<>(scrollViewsById);
            for (Map.Entry<String, View> entry : scrollViewsById.entrySet()) {
                View sv = entry.getValue();
                savedScrollOffsets.put(entry.getKey(), new int[] { sv.getScrollX(), sv.getScrollY() });
            }
            scrollViewsById.clear();
            dropZones.clear();
            swipeEntries.clear();
            mountedById.clear();
            motionNodes.clear();
            seenOneShotAnimIds.clear();
            mountedOverlays.clear();
            sizedNodes.clear();

            if (viewNode == null) {
                cancelAllAnimators();
                root.removeAllViews();
                rootMounted = null;
            } else {
                JSONObject shown = viewNode;
                if (usesLocal(viewNode)) {
                    if (localStore == null) localStore = new LocalStore();
                    localStore.sync(viewNode);
                    shown = localStore.resolve(viewNode);
                } else {
                    localStore = null;
                }
                MountedNode oldRoot = rootMounted;
                MountedNode nextRoot = reconcileNode(oldRoot, shown);
                if (oldRoot == null || nextRoot.view != oldRoot.view) {
                    if (oldRoot != null) {
                        cancelSubtreeMotionAndScrubs(oldRoot);
                        root.removeView(oldRoot.view);
                    }
                    if (nextRoot.view.getParent() instanceof ViewGroup) {
                        ((ViewGroup) nextRoot.view.getParent()).removeView(nextRoot.view);
                    }
                    boolean fillHeight = theme != null && theme.optBoolean("fullBleed", false);
                    root.addView(nextRoot.view, new FrameLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            fillHeight ? ViewGroup.LayoutParams.MATCH_PARENT : ViewGroup.LayoutParams.WRAP_CONTENT));
                } else if (nextRoot.view.getLayoutParams() instanceof FrameLayout.LayoutParams) {
                    boolean fillHeight = theme != null && theme.optBoolean("fullBleed", false);
                    int wantH = fillHeight ? ViewGroup.LayoutParams.MATCH_PARENT : ViewGroup.LayoutParams.WRAP_CONTENT;
                    if (nextRoot.view.getLayoutParams().height != wantH) {
                        nextRoot.view.getLayoutParams().height = wantH;
                        nextRoot.view.requestLayout();
                    }
                }
                rootMounted = nextRoot;
                if (themeChanged) {
                    restyleTextInputs(rootMounted);
                }
                for (MountedNode mn : motionNodes) {
                    JSONObject g = mn.node.optJSONObject("gestures");
                    JSONObject motion = g == null ? null : g.optJSONObject("motion");
                    if (motion != null) {
                        applyMotionTransformAndBindings(mn, motion);
                    }
                }
                for (Map.Entry<String, View> entry : scrollViewsById.entrySet()) {
                    if (previousScrollViews.get(entry.getKey()) != entry.getValue()) {
                        int[] saved = savedScrollOffsets.get(entry.getKey());
                        if (saved != null) {
                            final View sv = entry.getValue();
                            final int sx = saved[0];
                            final int sy = saved[1];
                            sv.post(() -> sv.scrollTo(sx, sy));
                        }
                    }
                }
            }
            mountedOneShotAnims.keySet().retainAll(seenOneShotAnimIds);
            syncOverlays();
            syncSequences();
        } finally {
            rebuilding = false;
        }
    }

    // MARK: - Local state and sequences

    /**
     * Runs a resolved LocalMutation, with a control's new value, and shows the result at once.
     * It reports whether a value changed.
     */
    private boolean runLocal(JSONObject m, LocalValue control) {
        if (m == null || localStore == null || !localStore.apply(m, control)) return false;
        if (rebuilding) handler.post(this::showLocal);
        else showLocal();
        return true;
    }

    /** Mounts the current tree again with the store's values. */
    private void showLocal() {
        if (currentTree == null || localStore == null) return;
        reconcileTree(currentTree, currentTheme, lastThemeSerialized);
    }

    /** Runs a tap or hold's LocalMutation, then its action; reports whether either ran. */
    private boolean fireAction(JSONObject a) {
        if (a == null) return false;
        boolean local = runLocal(a.optJSONObject("localMutation"), null);
        String act = a.optString("action", "");
        if (onAction == null || act.isEmpty()) return local;
        onAction.accept(act, decodeValues(a.optJSONObject("values")));
        return true;
    }

    private void collectSequences(MountedNode m) {
        if (m == null) return;
        if (hasSequence(m.node)) sequenceNodes.add(m);
        for (MountedNode child : m.children) collectSequences(child);
    }

    private List<JSONObject> sequenceAnims(List<MountedNode> nodes) {
        List<JSONObject> anims = new ArrayList<>(nodes.size());
        for (MountedNode m : nodes) anims.add(m.node.optJSONObject("animation"));
        return anims;
    }

    /** Starts sequences that appeared, changed or whose trigger moved, and shows each pose. */
    private void syncSequences() {
        // Nodes register children first; completions run in tree order.
        sequenceNodes.clear();
        collectSequences(rootMounted);
        seqRunner.sync(sequenceAnims(sequenceNodes), sequenceClock.getAsDouble(), isReducedMotion());
        double now = sequenceClock.getAsDouble();
        for (MountedNode m : sequenceNodes) applySeqPose(m, now);
        scheduleSequences();
    }

    private final Runnable seqTick = () -> {
        seqTicking = false;
        stepSequences();
    };

    private void scheduleSequences() {
        if (seqTicking || !seqRunner.running()) return;
        seqTicking = true;
        handler.postDelayed(seqTick, 16L);
    }

    /**
     * Moves running sequences to now and runs the completions due, in tree order: each step's
     * OnComplete, then the animation's OnComplete and OnCompleteAction. With Reduce Motion every
     * completion is due on the first frame after the start.
     */
    void stepSequences() {
        double now = sequenceClock.getAsDouble();
        List<SeqRunner.Due> due = seqRunner.step(now);
        for (MountedNode m : sequenceNodes) applySeqPose(m, now);
        for (SeqRunner.Due d : due) {
            // Each completion may change local state and mount the tree again, which can restart the run.
            SeqRunner.Run run = seqRunner.current(d);
            if (run == null) continue;
            JSONArray steps = run.anim.optJSONArray("sequence");
            int n = steps == null ? 0 : steps.length();
            if (d.step < n) {
                JSONObject step = steps.optJSONObject(d.step);
                runLocal(step == null ? null : step.optJSONObject("onComplete"), null);
                continue;
            }
            runLocal(run.anim.optJSONObject("onComplete"), null);
            String act = run.anim.optString("onCompleteAction", "");
            if (onAction != null && !act.isEmpty()) {
                onAction.accept(act, decodeValues(run.anim.optJSONObject("onCompleteValues")));
            }
        }
        scheduleSequences();
    }

    /** Draws a sequence's pose over the node's style: scale, a turn in the plane and about the vertical axis, and an offset. */
    private void applySeqPose(MountedNode m, double now) {
        JSONObject anim = m.node.optJSONObject("animation");
        double[] pose = anim == null ? null : seqRunner.pose(anim.optString("runKey", ""), now);
        if (pose == null) pose = new double[] { 1, 0, 0, 0, 0, 1 };
        JSONObject style = m.node.optJSONObject("style");
        float baseAlpha = style != null && style.has("opacity") ? (float) style.optDouble("opacity", 1.0) : 1f;
        double sc = style == null ? 0 : style.optDouble("scale", 0);
        float baseScale = sc > 0 ? (float) sc : 1f;
        m.view.setAlpha(baseAlpha * (float) pose[5]);
        m.view.setScaleX(baseScale * (float) pose[0]);
        m.view.setScaleY(baseScale * (float) pose[0]);
        m.view.setRotation((float) ((style == null ? 0 : style.optDouble("rotationDeg", 0)) + pose[1]));
        if (pose[2] != 0) m.view.setCameraDistance(8000f * context.getResources().getDisplayMetrics().density);
        m.view.setRotationY((float) pose[2]);
        m.view.setTranslationX(dpFloat(m.motionBaseTX + m.motionTX + pose[3]));
        m.view.setTranslationY(dpFloat(m.motionBaseTY + m.motionTY + pose[4]));
    }

    /** Whether a sequence still runs, for tests. */
    boolean sequencesRunning() {
        return seqRunner.running();
    }

    private void cancelAllAnimators() {
        for (ValueAnimator anim : animators) {
            anim.cancel();
        }
        animators.clear();
        if (rootMounted != null) {
            cancelSubtreeMotionAndScrubs(rootMounted);
        }
    }

    private void cancelSubtreeMotionAndScrubs(MountedNode node) {
        if (node == null) return;
        cancelScrub(node);
        if (node.drawOverlay != null) {
            node.drawOverlay.cancelPending();
        }
        if (node.motionAnimator != null) {
            node.motionAnimator.cancel();
            node.motionAnimator = null;
        }
        for (MountedNode child : node.children) {
            cancelSubtreeMotionAndScrubs(child);
        }
    }

    private void clearLayout() {
        rebuilding = true;
        try {
            cancelAllAnimators();
            cancelAllScrubs();
            dropZones.clear();
            swipeEntries.clear();
            activeDrag = null;
            dragActive = false;
            scrubActive = false;
            swipePointers.clear();
            swipeMaxPointers = 0;
            swipeFiredForStream = false;
            cancelAllDragHolds();
            hideDragOverlay();
            boardEnd();
            pendingPlacement = null;
            fadingBack = null;
            pickedUp = null;
            scrollViewsById.clear();
            mountedById.clear();
            motionNodes.clear();
            sequenceNodes.clear();
            sizedNodes.clear();
            mountedOverlays.clear();
            syncOverlays();
            rootMounted = null;
            currentTree = null;
            localStore = null;
            seqRunner.clear();
            handler.removeCallbacks(seqTick);
            seqTicking = false;
            currentTheme = null;
            lastThemeSerialized = "";
            root.removeAllViews();
            root.setBackground(null);
        } finally {
            rebuilding = false;
        }
    }

    private void cancelScrub(MountedNode m) {
        if (m == null || m.scrubCancel == null) return;
        Runnable c = m.scrubCancel;
        m.scrubCancel = null;
        activeScrubCancels.remove(c);
        c.run();
    }

    private void cancelAllScrubs() {
        List<Runnable> copy = new ArrayList<>(activeScrubCancels);
        activeScrubCancels.clear();
        for (Runnable c : copy) {
            c.run();
        }
    }

    void clear() {
        cancelActiveHold(false);
        cancelAllScrubs();
        unwatchAnimatorScale();
        mountedOneShotAnims.clear();
        seenOneShotAnimIds.clear();
        savedScrollOffsets.clear();
        clearLayout();
    }

    private void beginHold(float startRawX, float startRawY, float cancelPx, long delayMs, long repeatMs, String action, Map<String, String> values, JSONObject local) {
        cancelActiveHold(false);
        final ActiveHold hold = new ActiveHold(startRawX, startRawY, cancelPx, action, values, local, repeatMs);
        activeHold = hold;
        hold.repeatTask = () -> {
            if (activeHold != hold || dragActive) {
                return;
            }
            root.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
            runLocal(hold.local, null);
            if (onAction != null && !hold.action.isEmpty()) {
                onAction.accept(hold.action, new LinkedHashMap<>(hold.values));
            }
            if (hold.repeatMs > 0L && activeHold == hold) {
                handler.postDelayed(hold.repeatTask, hold.repeatMs);
            }
        };
        hold.startTask = () -> {
            if (activeHold != hold || dragActive) {
                return;
            }
            hold.fired = true;
            if (root.getParent() != null) {
                root.getParent().requestDisallowInterceptTouchEvent(true);
            }
            root.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
            runLocal(hold.local, null);
            if (onAction != null && !hold.action.isEmpty()) {
                onAction.accept(hold.action, new LinkedHashMap<>(hold.values));
            }
            if (hold.repeatMs > 0L && activeHold == hold) {
                handler.postDelayed(hold.repeatTask, hold.repeatMs);
            }
        };
        handler.postDelayed(hold.startTask, delayMs);
    }

    private boolean cancelActiveHold(boolean recordCooldownIfFired) {
        ActiveHold hold = activeHold;
        if (hold == null) return false;
        activeHold = null;
        if (hold.startTask != null) handler.removeCallbacks(hold.startTask);
        if (hold.repeatTask != null) handler.removeCallbacks(hold.repeatTask);
        if (root.getParent() != null) {
            root.getParent().requestDisallowInterceptTouchEvent(false);
        }
        if (recordCooldownIfFired && hold.fired) {
            lastHoldEndMs = monotonicMs();
        }
        return hold.fired;
    }

    private static boolean canPatchInPlace(JSONObject prev, JSONObject next) {
        if (prev == null || next == null) return false;
        if (!prev.optString("kind", "box").equals(next.optString("kind", "box"))) return false;
        if (!prev.optString("id", "").equals(next.optString("id", ""))) return false;
        String kind = next.optString("kind", "box");
        if ("scroll".equals(kind)) {
            if (!prev.optString("axis", "").equals(next.optString("axis", ""))) return false;
        }
        if (prev.optBoolean("multiline", false) != next.optBoolean("multiline", false)
                || !prev.optString("pickerStyle", "").equals(next.optString("pickerStyle", ""))
                || !prev.optString("overlayStyle", "").equals(next.optString("overlayStyle", ""))) {
            return false;
        }
        if (isSideways(prev) != isSideways(next)) {
            return false;
        }
        if (hasOnDraw(prev) != hasOnDraw(next) || hasMultiTouchOnDraw(prev) != hasMultiTouchOnDraw(next)) {
            return false;
        }
        if ("box".equals(kind) || kind.isEmpty()) {
            JSONArray pc = prev.optJSONArray("children");
            JSONArray nc = next.optJSONArray("children");
            boolean pMulti = pc != null && pc.length() > 1;
            boolean nMulti = nc != null && nc.length() > 1;
            if (pMulti != nMulti) return false;
        }
        return true;
    }

    private void registerMounted(MountedNode m) {
        if (m == null) return;
        JSONObject node = m.node;
        String id = node.optString("id", "");
        if (!id.isEmpty()) {
            mountedById.put(id, m);
            if ("scroll".equals(m.kind)) {
                scrollViewsById.put(id, m.contentView());
            }
            JSONObject anim = node.optJSONObject("animation");
            if (anim != null) {
                String ak = anim.optString("kind", "");
                if ("spring".equals(ak) || "ease-out".equals(ak) || "fade-out".equals(ak)) {
                    seenOneShotAnimIds.add(id);
                }
            }
        } else if ("scroll".equals(m.kind)) {
            scrollViewsById.put("__scroll_" + scrollViewsById.size(), m.contentView());
        }
        if (m.overlay != null) {
            mountedOverlays.add(m.overlay);
        }
        JSONObject sizing = node.optJSONObject("style");
        if (sizing != null && (sizing.optDouble("aspectRatio", 0) > 0 || sizing.optDouble("widthFraction", 0) > 0
                || sizing.optDouble("heightFraction", 0) > 0)) {
            sizedNodes.add(m);
        }
        JSONObject gestures = node.optJSONObject("gestures");
        View targetView = m.contentView();
        if (gestures != null) {
            JSONObject drop = gestures.optJSONObject("dropTarget");
            if (drop != null) {
                String dropId = !id.isEmpty() ? id : "drop-" + dropZones.size();
                dropZones.add(new DropEntry(dropId, targetView, drop, node.optBoolean("disabled", false),
                        node.optString("accessibilityLabel", "").trim()));
            }
            JSONObject swipe = gestures.optJSONObject("onSwipe");
            if (swipe != null) {
                swipeEntries.add(new SwipeEntry(m, targetView, swipe, node.optBoolean("disabled", false)));
            }
            if (gestures.optJSONObject("motion") != null) {
                motionNodes.add(m);
            }
        }
    }

    private void registerSubtree(MountedNode m) {
        if (m == null) return;
        registerMounted(m);
        for (MountedNode child : m.children) {
            registerSubtree(child);
        }
    }

    private MountedNode reconcileNode(MountedNode existing, JSONObject nextNode) {
        if (existing != null && canPatchInPlace(existing.node, nextNode)) {
            if (existing.node == nextNode || jsonNodeEquals(existing.node, nextNode)) {
                registerSubtree(existing);
                return existing;
            }
            patchNodeInPlace(existing, nextNode);
            return existing;
        }
        if (existing != null) {
            discardMountedSubtree(existing);
        }
        return buildMountedNode(nextNode);
    }

    private MountedNode buildMountedNode(JSONObject node) {
        String kind = node.optString("kind", "box");
        MountedNode mounted;
        switch (kind) {
            case "vstack":
                mounted = buildMountedStack(node, LinearLayout.VERTICAL);
                break;
            case "hstack":
                mounted = buildMountedStack(node, LinearLayout.HORIZONTAL);
                break;
            case "zstack":
                mounted = buildMountedZStack(node);
                break;
            case "scroll":
                mounted = buildMountedScroll(node);
                break;
            case "spacer":
                mounted = new MountedNode(node, new SpacerView(context));
                break;
            case "text":
                mounted = new MountedNode(node, buildText(node));
                break;
            case "button":
                mounted = new MountedNode(node, buildButton(node));
                break;
            case "badge":
                mounted = new MountedNode(node, buildBadge(node));
                break;
            case "switch":
                mounted = buildMountedSwitch(node);
                break;
            case "divider":
                mounted = new MountedNode(node, buildDivider(node));
                break;
            case "vector": {
                VectorIconView vv = buildVectorView(node);
                mounted = new MountedNode(node, vv);
                mounted.vectorView = vv;
                break;
            }
            case "slot":
                mounted = new MountedNode(node, buildSlot(node));
                break;
            case "image": {
                NodeImageView iv = new NodeImageView(context);
                mounted = new MountedNode(node, iv);
                mounted.image = iv;
                updateImage(iv, node);
                break;
            }
            case "text-input": {
                TextInputControl input = new TextInputControl(node.optBoolean("multiline", false));
                mounted = new MountedNode(node, input.edit);
                input.mounted = mounted;
                mounted.textInput = input;
                applyTextInputChrome(mounted, input.edit, node.optJSONObject("typography"));
                rememberNativeLook(mounted);
                input.configure(node, true);
                break;
            }
            case "slider": {
                SliderControl slider = new SliderControl();
                mounted = new MountedNode(node, slider.bar);
                slider.mounted = mounted;
                mounted.slider = slider;
                rememberNativeLook(mounted);
                slider.configure(node);
                break;
            }
            case "picker": {
                PickerControl picker = new PickerControl("menu".equals(node.optString("pickerStyle", "")));
                mounted = new MountedNode(node, picker.view);
                picker.mounted = mounted;
                mounted.picker = picker;
                rememberNativeLook(mounted);
                picker.configure(node);
                break;
            }
            case "grid": {
                GridLayoutView grid = new GridLayoutView(context);
                mounted = new MountedNode(node, grid);
                mounted.container = grid;
                patchGrid(mounted, grid, node);
                break;
            }
            case "overlay": {
                OverlayLayer layer = new OverlayLayer(node.optString("overlayStyle", ""));
                mounted = new MountedNode(node, layer.anchor);
                mounted.container = layer.content;
                mounted.overlay = layer;
                layer.mounted = mounted;
                patchStackLayout(mounted, layer.content, node, LinearLayout.VERTICAL);
                layer.configure(node);
                break;
            }
            default:
                mounted = buildMountedBox(node);
                break;
        }
        if (isSideways(node) && isSidewaysContainerKind(kind)) {
            View inner = mounted.view;
            SidewaysRotateFrame wrapper = new SidewaysRotateFrame(context, inner);
            mounted.sidewaysInner = inner;
            mounted.view = wrapper;
        }
        if (hasOnDraw(node) && (!isDirectDrawOverlayHost(mounted.view) || hasMultiTouchOnDraw(node)) && !"overlay".equals(kind)) {
            View inner = mounted.view;
            DrawHostFrameLayout drawHost = new DrawHostFrameLayout(context);
            drawHost.addView(inner, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
            mounted.drawInner = inner;
            mounted.view = drawHost;
        }
        registerMounted(mounted);
        applyStyleAndGestures(mounted, node);
        applyAccessibility(mounted, node);
        JSONObject anim = node.optJSONObject("animation");
        mounted.appliedAnim = anim;
        if (!hasSequence(node)) applyAnimation(mounted.view, anim, node.optString("id", ""));
        return mounted;
    }

    private void patchNodeInPlace(MountedNode m, JSONObject next) {
        JSONObject prev = m.node;
        m.node = next;
        String kind = m.kind;
        View inner = m.contentView();
        switch (kind) {
            case "vstack":
                patchStackLayout(m, (LinearLayout) inner, next, LinearLayout.VERTICAL);
                break;
            case "hstack":
                patchStackLayout(m, (LinearLayout) inner, next, LinearLayout.HORIZONTAL);
                break;
            case "zstack":
                patchZStackLayout(m, (FrameLayout) inner, next);
                break;
            case "scroll": {
                boolean horizontal = "horizontal".equals(next.optString("axis"));
                JSONObject style = next.optJSONObject("style");
                boolean showInd = style != null && style.optBoolean("showsIndicator", false);
                int maxW = style != null && style.optDouble("maxWidth", 0) > 0 ? dp(style.optDouble("maxWidth", 0)) : 0;
                int maxH = style != null && style.optDouble("maxHeight", 0) > 0 ? dp(style.optDouble("maxHeight", 0)) : 0;
                if (horizontal && inner instanceof BoundedHorizontalScrollView) {
                    BoundedHorizontalScrollView hsv = (BoundedHorizontalScrollView) inner;
                    hsv.setHorizontalScrollBarEnabled(showInd);
                    hsv.setMaxBounds(maxW, maxH);
                } else if (!horizontal && inner instanceof BoundedScrollView) {
                    BoundedScrollView sv = (BoundedScrollView) inner;
                    sv.setVerticalScrollBarEnabled(showInd);
                    sv.setMaxBounds(maxW, maxH);
                }
                if (m.container instanceof LinearLayout) {
                    patchStackLayout(m, (LinearLayout) m.container, next, horizontal ? LinearLayout.HORIZONTAL : LinearLayout.VERTICAL);
                }
                break;
            }
            case "text":
                updateTextView((TextView) inner, next);
                break;
            case "button":
                updateButtonView((Button) inner, next);
                break;
            case "badge":
                updateBadgeView((TextView) inner, next);
                break;
            case "switch":
                updateSwitchNode(m, next);
                break;
            case "divider": {
                String hex = next.optString("tintHex", "#FFFFFF24");
                inner.setBackgroundColor(parseHexColor(hex, 0x24FFFFFF));
                int thickness = Math.max(1, dp(next.optDouble("thickness", 1)));
                inner.setMinimumHeight(thickness);
                break;
            }
            case "vector":
                if (m.vectorView != null) {
                    m.vectorView.update(
                            next.optString("pathData", ""),
                            parseHexColor(next.optString("tintHex", "#F8FAFC"), Color.WHITE),
                            (float) next.optDouble("thickness", 0));
                }
                break;
            case "slot":
                updateSlotView((FrameLayout) inner, prev, next);
                break;
            case "spacer":
                break;
            case "image":
                if (m.image != null) updateImage(m.image, next);
                break;
            case "text-input":
                if (m.textInput != null) {
                    // An unchanged value leaves the text and caret alone.
                    applyTextInputChrome(m, m.textInput.edit, next.optJSONObject("typography"));
                    m.textInput.configure(next, !prev.optString("value", "").equals(next.optString("value", "")));
                }
                break;
            case "slider":
                if (m.slider != null) m.slider.configure(next);
                break;
            case "picker":
                if (m.picker != null) m.picker.configure(next);
                break;
            case "grid":
                patchGrid(m, (GridLayoutView) inner, next);
                break;
            case "overlay":
                if (m.overlay != null) {
                    patchStackLayout(m, m.overlay.content, next, LinearLayout.VERTICAL);
                    m.overlay.configure(next);
                }
                break;
            default:
                patchBoxLayout(m, (FrameLayout) inner, next);
                break;
        }
        registerMounted(m);
        applyStyleAndGestures(m, next);
        applyAccessibility(m, next);
        JSONObject anim = next.optJSONObject("animation");
        if (!jsonNodeEquals(m.appliedAnim, anim)) {
            m.appliedAnim = anim;
            if (!hasSequence(next)) applyAnimation(m.view, anim, next.optString("id", ""));
        }
    }

    private void discardMountedSubtree(MountedNode mounted) {
        if (mounted.node.has("_localSourceKey") && mounted.view.hasFocus()) {
            // Focus moves to a view with no action: the open overlay that holds the
            // control, so Escape and Back still reach it, or else the view's root.
            OverlayLayer layer = enclosingOpenOverlay(mounted.view);
            if (layer != null) {
                layer.requestFocus();
            } else {
                root.setFocusableInTouchMode(true);
                root.requestFocus();
            }
        }
        cancelSubtreeMotionAndScrubs(mounted);
    }

    private static OverlayLayer enclosingOpenOverlay(View view) {
        for (Object p = view.getParent(); p instanceof View; p = ((View) p).getParent()) {
            if (p instanceof OverlayLayer && ((OverlayLayer) p).open) return (OverlayLayer) p;
        }
        return null;
    }

    private static String viewReconcileKey(JSONObject node, boolean useSourceKey) {
        String id = node.optString("id", "");
        if (!id.isEmpty()) return "#" + id;
        return useSourceKey ? node.optString("_localSourceKey", "") : "";
    }

    private List<MountedNode> reconcileChildList(List<MountedNode> existingChildren, JSONArray nextChildrenJson) {
        List<MountedNode> out = new ArrayList<>();
        if (nextChildrenJson == null || nextChildrenJson.length() == 0) {
            for (MountedNode old : existingChildren) {
                discardMountedSubtree(old);
            }
            return out;
        }
        Map<String, MountedNode> keyed = new HashMap<>();
        List<MountedNode> unkeyed = new ArrayList<>();
        boolean hasSourceKeys = false;
        for (int i = 0; i < nextChildrenJson.length(); i++) {
            JSONObject child = nextChildrenJson.optJSONObject(i);
            if (child != null && child.has("_localSourceKey")) {
                hasSourceKeys = true;
                break;
            }
        }
        for (MountedNode old : existingChildren) {
            String key = viewReconcileKey(old.node, hasSourceKeys);
            if (!key.isEmpty()) {
                keyed.put(key, old);
            } else {
                unkeyed.add(old);
            }
        }
        int unkeyedIdx = 0;
        Set<MountedNode> reused = new HashSet<>();
        for (int i = 0; i < nextChildrenJson.length(); i++) {
            JSONObject childJson = nextChildrenJson.optJSONObject(i);
            if (childJson == null) continue;
            String key = viewReconcileKey(childJson, hasSourceKeys);
            MountedNode match = keyed.remove(key);
            if (match == null && childJson.optString("id", "").isEmpty() && unkeyedIdx < unkeyed.size()) {
                match = unkeyed.get(unkeyedIdx++);
            }
            MountedNode nextChild = reconcileNode(match, childJson);
            if (match != null && nextChild == match) {
                reused.add(match);
            }
            out.add(nextChild);
        }
        for (MountedNode old : existingChildren) {
            if (!reused.contains(old)) {
                discardMountedSubtree(old);
            }
        }
        return out;
    }

    private void syncContainerChildren(ViewGroup container, List<MountedNode> nextChildren, java.util.function.IntFunction<ViewGroup.LayoutParams> lpForIndex) {
        int nextSize = nextChildren.size();
        // Fast path: all children already mounted in the exact same order.
        if (container.getChildCount() == nextSize) {
            boolean exactOrder = true;
            for (int i = 0; i < nextSize; i++) {
                if (container.getChildAt(i) != nextChildren.get(i).view) {
                    exactOrder = false;
                    break;
                }
            }
            if (exactOrder) {
                for (int i = 0; i < nextSize; i++) {
                    View childView = nextChildren.get(i).view;
                    ViewGroup.LayoutParams lp = lpForIndex.apply(i);
                    if (!layoutParamsEqual(childView.getLayoutParams(), lp)) {
                        childView.setLayoutParams(lp);
                    }
                }
                return;
            }
        }
        Set<View> nextViews = new HashSet<>(nextSize * 2);
        for (int i = 0; i < nextSize; i++) {
            nextViews.add(nextChildren.get(i).view);
        }
        for (int i = container.getChildCount() - 1; i >= 0; i--) {
            View childView = container.getChildAt(i);
            if (childView instanceof ScrubGaugeOverlay || childView instanceof DrawOverlayView) continue;
            if (!nextViews.contains(childView)) {
                container.removeViewAt(i);
            }
        }
        // Taking a view out of its parent cancels its touch, so the child under a held drag
        // stays in and the others move around it.
        View held = heldChildOf(container);
        for (int i = 0; i < nextSize; i++) {
            View childView = nextChildren.get(i).view;
            ViewGroup.LayoutParams lp = lpForIndex.apply(i);
            if (childView == held && childView.getParent() == container) {
                // Everything due before it is in place; what still sits in front goes behind it for now.
                for (int at = container.indexOfChild(held); at > i; at--) {
                    View ahead = container.getChildAt(i);
                    ViewGroup.LayoutParams keep = ahead.getLayoutParams();
                    container.removeViewAt(i);
                    container.addView(ahead, at, keep);
                }
                if (!layoutParamsEqual(childView.getLayoutParams(), lp)) {
                    childView.setLayoutParams(lp);
                }
            } else if (childView.getParent() == container) {
                if (i < container.getChildCount() && container.getChildAt(i) == childView) {
                    if (!layoutParamsEqual(childView.getLayoutParams(), lp)) {
                        childView.setLayoutParams(lp);
                    }
                } else {
                    int currentIdx = container.indexOfChild(childView);
                    if (currentIdx != i) {
                        container.removeViewAt(currentIdx);
                        container.addView(childView, i, lp);
                    } else if (!layoutParamsEqual(childView.getLayoutParams(), lp)) {
                        childView.setLayoutParams(lp);
                    }
                }
            } else {
                if (childView.getParent() instanceof ViewGroup) {
                    ((ViewGroup) childView.getParent()).removeView(childView);
                }
                container.addView(childView, i, lp);
            }
        }
    }

    private static boolean layoutParamsEqual(ViewGroup.LayoutParams a, ViewGroup.LayoutParams b) {
        if (a == b) return true;
        if (a == null || b == null || a.getClass() != b.getClass()) return false;
        if (a.width != b.width || a.height != b.height) return false;
        if (a instanceof ViewGroup.MarginLayoutParams) {
            ViewGroup.MarginLayoutParams ma = (ViewGroup.MarginLayoutParams) a;
            ViewGroup.MarginLayoutParams mb = (ViewGroup.MarginLayoutParams) b;
            if (ma.leftMargin != mb.leftMargin || ma.topMargin != mb.topMargin
                    || ma.rightMargin != mb.rightMargin || ma.bottomMargin != mb.bottomMargin) {
                return false;
            }
        }
        if (a instanceof LinearLayout.LayoutParams) {
            LinearLayout.LayoutParams la = (LinearLayout.LayoutParams) a;
            LinearLayout.LayoutParams lb = (LinearLayout.LayoutParams) b;
            return Float.compare(la.weight, lb.weight) == 0 && la.gravity == lb.gravity;
        }
        if (a instanceof FrameLayout.LayoutParams) {
            return ((FrameLayout.LayoutParams) a).gravity == ((FrameLayout.LayoutParams) b).gravity;
        }
        return true;
    }

    /** The direct child of container that is, or holds, the source of the drag in progress. */
    private View heldChildOf(ViewGroup container) {
        ActiveDrag drag = activeDrag;
        View at = drag == null ? null : drag.source;
        while (at != null && at.getParent() != container) {
            at = at.getParent() instanceof View ? (View) at.getParent() : null;
        }
        return at;
    }

    private static final class SpacerView extends View {
        SpacerView(Context context) {
            super(context);
        }

        @Override
        protected void onMeasure(int widthSpec, int heightSpec) {
            setMeasuredDimension(
                    resolveSize(getSuggestedMinimumWidth(), widthSpec),
                    resolveSize(getSuggestedMinimumHeight(), heightSpec));
        }
    }

    private LinearLayout.LayoutParams stackChildLayoutParams(JSONObject child, int index, int spacing, int orientation, boolean equal, String align) {
        JSONObject style = child.optJSONObject("style");
        String kind = child.optString("kind", "box");
        float flex = style != null ? (float) style.optDouble("flex", 0) : 0f;
        if (equal && flex <= 0f) flex = 1f;
        int w = orientation == LinearLayout.HORIZONTAL && flex > 0f ? 0 : ViewGroup.LayoutParams.WRAP_CONTENT;
        int h = orientation == LinearLayout.VERTICAL && flex > 0f ? 0 : ViewGroup.LayoutParams.WRAP_CONTENT;
        if (orientation == LinearLayout.VERTICAL && !"spacer".equals(kind)
                && (align == null || align.isEmpty() || "fill".equals(align))
                && (style == null || style.optDouble("width", 0) <= 0)) {
            w = ViewGroup.LayoutParams.MATCH_PARENT;
        }
        if (orientation == LinearLayout.HORIZONTAL && !"spacer".equals(kind)
                && (align == null || align.isEmpty() || "fill".equals(align))
                && (style == null || style.optDouble("height", 0) <= 0)) {
            h = ViewGroup.LayoutParams.MATCH_PARENT;
        }
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(w, h, flex);
        applyExplicitSize(lp, style);
        if (index > 0 && spacing > 0) {
            if (orientation == LinearLayout.VERTICAL) lp.topMargin = spacing;
            else lp.leftMargin = spacing;
        }
        return lp;
    }

    private MountedNode buildMountedStack(JSONObject node, int orientation) {
        LinearLayout layout = new LinearLayout(context);
        layout.setOrientation(orientation);
        MountedNode mounted = new MountedNode(node, layout);
        mounted.container = layout;
        patchStackLayout(mounted, layout, node, orientation);
        return mounted;
    }

    private void patchStackLayout(MountedNode mounted, LinearLayout layout, JSONObject node, int orientation) {
        layout.setOrientation(orientation);
        final String align = node.optString("align", "");
        layout.setGravity(gravityFor(align, node.optString("justify"), orientation));
        final int spacing = dp(node.optDouble("spacing", 0));
        final boolean equal = "equal".equals(node.optString("justify"));
        List<MountedNode> nextChildren = reconcileChildList(mounted.children, node.optJSONArray("children"));
        mounted.children.clear();
        mounted.children.addAll(nextChildren);
        syncContainerChildren(layout, nextChildren, i -> stackChildLayoutParams(nextChildren.get(i).node, i, spacing, orientation, equal, align));
    }

    private int zStackGravity(String align) {
        switch (align) {
            case "center": return Gravity.CENTER;
            case "leading": return Gravity.START | Gravity.CENTER_VERTICAL;
            case "trailing": return Gravity.END | Gravity.CENTER_VERTICAL;
            case "top": return Gravity.TOP | Gravity.CENTER_HORIZONTAL;
            case "bottom": return Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL;
            case "top-leading": return Gravity.TOP | Gravity.START;
            case "top-trailing": return Gravity.TOP | Gravity.END;
            case "bottom-leading": return Gravity.BOTTOM | Gravity.START;
            case "bottom-trailing": return Gravity.BOTTOM | Gravity.END;
            default: return Gravity.FILL;
        }
    }

    private MountedNode buildMountedZStack(JSONObject node) {
        FrameLayout frame = new FrameLayout(context);
        MountedNode mounted = new MountedNode(node, frame);
        mounted.container = frame;
        patchZStackLayout(mounted, frame, node);
        return mounted;
    }

    private void patchZStackLayout(MountedNode mounted, FrameLayout frame, JSONObject node) {
        final int gravity = zStackGravity(node.optString("align", ""));
        List<MountedNode> nextChildren = reconcileChildList(mounted.children, node.optJSONArray("children"));
        mounted.children.clear();
        mounted.children.addAll(nextChildren);
        syncContainerChildren(frame, nextChildren, i -> {
            FrameLayout.LayoutParams lp = new FrameLayout.LayoutParams(
                    gravity == Gravity.FILL ? ViewGroup.LayoutParams.MATCH_PARENT : ViewGroup.LayoutParams.WRAP_CONTENT,
                    gravity == Gravity.FILL ? ViewGroup.LayoutParams.MATCH_PARENT : ViewGroup.LayoutParams.WRAP_CONTENT,
                    gravity);
            applyExplicitSize(lp, nextChildren.get(i).node.optJSONObject("style"));
            return lp;
        });
    }

    private static final class BoundedScrollView extends ScrollView {
        int maxW;
        int maxH;
        boolean disableScrollWhenFitting;
        boolean scrollEnabled = true;
        private boolean yieldTouchToChild;
        private float nestedDownX;
        private float nestedDownY;
        private float nestedLastY;
        private boolean nestedClaimed;

        BoundedScrollView(Context context) { super(context); }

        void setMaxBounds(int w, int h) {
            if (maxW != w || maxH != h) {
                maxW = w;
                maxH = h;
                requestLayout();
            }
        }

        void setDisableScrollWhenFitting(boolean disable) {
            if (disableScrollWhenFitting != disable) {
                disableScrollWhenFitting = disable;
                updateScrollEnabledForFit();
            }
        }

        boolean isScrollEnabled() {
            return scrollEnabled;
        }

        void stopActiveScroll() {
            // Two zero-delta smoothScrollBy calls hit ScrollView's rapid-call branch
            // (<= ANIMATED_SCROLL_GAP) on the second call, aborting any active fling.
            smoothScrollBy(0, 0);
            smoothScrollBy(0, 0);
        }

        void updateScrollEnabledForFit() {
            if (!disableScrollWhenFitting) {
                scrollEnabled = true;
                return;
            }
            int viewport = Math.max(0, getHeight() - getPaddingTop() - getPaddingBottom());
            int content = 0;
            if (getChildCount() > 0) {
                View child = getChildAt(0);
                content = Math.max(child.getMeasuredHeight(), child.getHeight());
                ViewGroup.LayoutParams lp = child.getLayoutParams();
                if (lp instanceof MarginLayoutParams) {
                    MarginLayoutParams mlp = (MarginLayoutParams) lp;
                    content += mlp.topMargin + mlp.bottomMargin;
                }
            }
            boolean overflows = scrollOverflows(content, viewport);
            scrollEnabled = overflows;
            if (!overflows) {
                stopActiveScroll();
                if (getScrollX() != 0 || getScrollY() != 0) {
                    scrollTo(0, 0);
                }
            }
        }

        @Override
        protected void onMeasure(int widthSpec, int heightSpec) {
            if (maxW > 0) {
                int w = MeasureSpec.getSize(widthSpec);
                int mode = MeasureSpec.getMode(widthSpec);
                widthSpec = MeasureSpec.makeMeasureSpec(mode == MeasureSpec.UNSPECIFIED ? maxW : Math.min(w, maxW),
                        mode == MeasureSpec.EXACTLY ? MeasureSpec.EXACTLY : MeasureSpec.AT_MOST);
            }
            if (maxH > 0) {
                int h = MeasureSpec.getSize(heightSpec);
                int mode = MeasureSpec.getMode(heightSpec);
                heightSpec = MeasureSpec.makeMeasureSpec(mode == MeasureSpec.UNSPECIFIED ? maxH : Math.min(h, maxH),
                        mode == MeasureSpec.EXACTLY ? MeasureSpec.EXACTLY : MeasureSpec.AT_MOST);
            }
            super.onMeasure(widthSpec, heightSpec);
        }

        @Override
        protected void onLayout(boolean changed, int l, int t, int r, int b) {
            super.onLayout(changed, l, t, r, b);
            updateScrollEnabledForFit();
        }

        @Override
        protected void onSizeChanged(int w, int h, int oldw, int oldh) {
            super.onSizeChanged(w, h, oldw, oldh);
            updateScrollEnabledForFit();
        }

        @Override
        public boolean canScrollVertically(int direction) {
            return scrollEnabled && super.canScrollVertically(direction);
        }

        private void releaseNestedClaim() {
            if (nestedClaimed && getParent() != null) {
                getParent().requestDisallowInterceptTouchEvent(false);
            }
            nestedClaimed = false;
        }

        private void updateNestedClaimOnMove(MotionEvent ev) {
            if (!nestedClaimed) return;
            float dx = ev.getX() - nestedDownX;
            float dyTotal = ev.getY() - nestedDownY;
            float dy = ev.getY() - nestedLastY;
            nestedLastY = ev.getY();
            if (Math.abs(dx) > Math.abs(dyTotal) && Math.abs(dx) > 0f) {
                releaseNestedClaim();
                return;
            }
            if (dy != 0f) {
                boolean canScrollDir = (dy < 0f && canScrollVertically(1))
                        || (dy > 0f && canScrollVertically(-1));
                if (!canScrollDir) {
                    releaseNestedClaim();
                }
            }
        }

        @Override
        public boolean onInterceptTouchEvent(MotionEvent ev) {
            if (!scrollEnabled) {
                yieldTouchToChild = false;
                releaseNestedClaim();
                return false;
            }
            int action = ev.getActionMasked();
            if (action == MotionEvent.ACTION_DOWN) {
                yieldTouchToChild = hitsProtectedTouchTarget(this, ev);
                nestedDownX = ev.getX();
                nestedDownY = ev.getY();
                nestedLastY = ev.getY();
                nestedClaimed = false;
                if (yieldTouchToChild) {
                    stopActiveScroll();
                    return false;
                }
                if (nearestScrollAncestor(this) instanceof ScrollView
                        && (canScrollVertically(-1) || canScrollVertically(1))
                        && getParent() != null) {
                    getParent().requestDisallowInterceptTouchEvent(true);
                    nestedClaimed = true;
                }
            } else if (action == MotionEvent.ACTION_POINTER_DOWN) {
                if (yieldTouchToChild || hitsProtectedTouchTarget(this, ev)) {
                    if (!yieldTouchToChild) {
                        stopActiveScroll();
                    }
                    yieldTouchToChild = true;
                    releaseNestedClaim();
                    return false;
                }
            } else if (action == MotionEvent.ACTION_MOVE) {
                if (yieldTouchToChild) {
                    return false;
                }
                updateNestedClaimOnMove(ev);
            } else if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
                yieldTouchToChild = false;
                releaseNestedClaim();
            }
            return super.onInterceptTouchEvent(ev);
        }

        @Override
        public boolean onTouchEvent(MotionEvent ev) {
            if (!scrollEnabled) {
                return false;
            }
            int action = ev.getActionMasked();
            if (action == MotionEvent.ACTION_DOWN) {
                nestedDownX = ev.getX();
                nestedDownY = ev.getY();
                nestedLastY = ev.getY();
            } else if (action == MotionEvent.ACTION_MOVE) {
                updateNestedClaimOnMove(ev);
            } else if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
                yieldTouchToChild = false;
                releaseNestedClaim();
            }
            return super.onTouchEvent(ev);
        }
    }

    private static final class BoundedHorizontalScrollView extends HorizontalScrollView {
        int maxW;
        int maxH;
        boolean disableScrollWhenFitting;
        boolean scrollEnabled = true;
        private boolean yieldTouchToChild;

        BoundedHorizontalScrollView(Context context) { super(context); }

        void setMaxBounds(int w, int h) {
            if (maxW != w || maxH != h) {
                maxW = w;
                maxH = h;
                requestLayout();
            }
        }

        void setDisableScrollWhenFitting(boolean disable) {
            if (disableScrollWhenFitting != disable) {
                disableScrollWhenFitting = disable;
                updateScrollEnabledForFit();
            }
        }

        boolean isScrollEnabled() {
            return scrollEnabled;
        }

        void stopActiveScroll() {
            // Two zero-delta smoothScrollBy calls hit HorizontalScrollView's rapid-call branch
            // (<= ANIMATED_SCROLL_GAP) on the second call, aborting any active fling.
            smoothScrollBy(0, 0);
            smoothScrollBy(0, 0);
        }

        void updateScrollEnabledForFit() {
            if (!disableScrollWhenFitting) {
                scrollEnabled = true;
                return;
            }
            int viewport = Math.max(0, getWidth() - getPaddingLeft() - getPaddingRight());
            int content = 0;
            if (getChildCount() > 0) {
                View child = getChildAt(0);
                content = Math.max(child.getMeasuredWidth(), child.getWidth());
                ViewGroup.LayoutParams lp = child.getLayoutParams();
                if (lp instanceof MarginLayoutParams) {
                    MarginLayoutParams mlp = (MarginLayoutParams) lp;
                    content += mlp.leftMargin + mlp.rightMargin;
                }
            }
            boolean overflows = scrollOverflows(content, viewport);
            scrollEnabled = overflows;
            if (!overflows) {
                stopActiveScroll();
                if (getScrollX() != 0 || getScrollY() != 0) {
                    scrollTo(0, 0);
                }
            }
        }

        @Override
        protected void onMeasure(int widthSpec, int heightSpec) {
            if (maxW > 0) {
                int w = MeasureSpec.getSize(widthSpec);
                int mode = MeasureSpec.getMode(widthSpec);
                widthSpec = MeasureSpec.makeMeasureSpec(mode == MeasureSpec.UNSPECIFIED ? maxW : Math.min(w, maxW),
                        mode == MeasureSpec.EXACTLY ? MeasureSpec.EXACTLY : MeasureSpec.AT_MOST);
            }
            if (maxH > 0) {
                int h = MeasureSpec.getSize(heightSpec);
                int mode = MeasureSpec.getMode(heightSpec);
                heightSpec = MeasureSpec.makeMeasureSpec(mode == MeasureSpec.UNSPECIFIED ? maxH : Math.min(h, maxH),
                        mode == MeasureSpec.EXACTLY ? MeasureSpec.EXACTLY : MeasureSpec.AT_MOST);
            }
            super.onMeasure(widthSpec, heightSpec);
        }

        @Override
        protected void onLayout(boolean changed, int l, int t, int r, int b) {
            super.onLayout(changed, l, t, r, b);
            updateScrollEnabledForFit();
        }

        @Override
        protected void onSizeChanged(int w, int h, int oldw, int oldh) {
            super.onSizeChanged(w, h, oldw, oldh);
            updateScrollEnabledForFit();
        }

        @Override
        public boolean canScrollHorizontally(int direction) {
            return scrollEnabled && super.canScrollHorizontally(direction);
        }

        @Override
        public boolean onInterceptTouchEvent(MotionEvent ev) {
            if (!scrollEnabled) {
                yieldTouchToChild = false;
                return false;
            }
            int action = ev.getActionMasked();
            if (action == MotionEvent.ACTION_DOWN) {
                yieldTouchToChild = hitsProtectedTouchTarget(this, ev);
                if (yieldTouchToChild) {
                    stopActiveScroll();
                    return false;
                }
            } else if (action == MotionEvent.ACTION_POINTER_DOWN) {
                if (yieldTouchToChild || hitsProtectedTouchTarget(this, ev)) {
                    if (!yieldTouchToChild) {
                        stopActiveScroll();
                    }
                    yieldTouchToChild = true;
                    return false;
                }
            } else if (action == MotionEvent.ACTION_MOVE) {
                if (yieldTouchToChild) {
                    return false;
                }
            } else if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
                yieldTouchToChild = false;
            }
            return super.onInterceptTouchEvent(ev);
        }

        @Override
        public boolean onTouchEvent(MotionEvent ev) {
            if (!scrollEnabled) {
                return false;
            }
            int action = ev.getActionMasked();
            if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
                yieldTouchToChild = false;
            }
            return super.onTouchEvent(ev);
        }
    }

    static boolean scrollOverflows(int contentExtent, int viewportExtent) {
        return viewportExtent > 0 && contentExtent > viewportExtent + 1;
    }

    static View findDirectTouchTarget(ViewGroup root, float x, float y, int pointerCount) {
        for (int i = root.getChildCount() - 1; i >= 0; i--) {
            View child = root.getChildAt(i);
            if (child.getVisibility() != View.VISIBLE) continue;
            float cx = x + root.getScrollX() - child.getLeft() - child.getTranslationX();
            float cy = y + root.getScrollY() - child.getTop() - child.getTranslationY();
            if (cx < 0f || cx >= child.getWidth() || cy < 0f || cy >= child.getHeight()) continue;
            if (child instanceof DrawOverlayView) {
                DrawOverlayView draw = (DrawOverlayView) child;
                if (draw.isEnabled() && (!draw.requiresMultiTouch()
                        || draw.isMultiFingerActive()
                        || pointerCount >= draw.getMinTouches())) {
                    return draw;
                }
                continue;
            }
            if (child instanceof SeekBar) {
                if (child.isEnabled()) {
                    return child;
                }
                continue;
            }
            if (child instanceof ViewGroup) {
                View nested = findDirectTouchTarget((ViewGroup) child, cx, cy, pointerCount);
                if (nested != null) {
                    return nested;
                }
            }
            if (child.isEnabled() && (child.isClickable() || child.isLongClickable())) {
                return child;
            }
        }
        return null;
    }

    static boolean shouldYieldScrollTo(View target) {
        return target instanceof DrawOverlayView || target instanceof SeekBar;
    }

    static boolean hitsProtectedTouchTarget(ViewGroup root, MotionEvent ev) {
        int count = ev.getPointerCount();
        if (count <= 0) {
            return shouldYieldScrollTo(findDirectTouchTarget(root, ev.getX(), ev.getY(), 1));
        }
        if (shouldYieldScrollTo(findDirectTouchTarget(root, ev.getX(0), ev.getY(0), count))) {
            return true;
        }
        for (int i = 1; i < count; i++) {
            if (findDirectTouchTarget(root, ev.getX(i), ev.getY(i), count) instanceof DrawOverlayView) {
                return true;
            }
        }
        return false;
    }

    private static View nearestScrollAncestor(View view) {
        for (android.view.ViewParent p = view.getParent(); p instanceof View; p = p.getParent()) {
            if (p instanceof ScrollView || p instanceof HorizontalScrollView) {
                return (View) p;
            }
        }
        return null;
    }

    static ScrollView newScreenScrollView(Context context) {
        return new BoundedScrollView(context);
    }

    private static final class SidewaysRotateFrame extends FrameLayout {
        final View inner;
        SidewaysRotateFrame(Context context, View inner) {
            super(context);
            this.inner = inner;
            setClipChildren(false);
            setClipToPadding(false);
            addView(inner, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        }
        @Override
        protected void onMeasure(int widthSpec, int heightSpec) {
            inner.measure(heightSpec, widthSpec);
            setMeasuredDimension(
                    resolveSize(inner.getMeasuredHeight(), widthSpec),
                    resolveSize(inner.getMeasuredWidth(), heightSpec));
        }
        @Override
        protected void onLayout(boolean changed, int l, int t, int r, int b) {
            int w = r - l;
            int h = b - t;
            int cw = Math.max(0, h);
            int ch = Math.max(0, w);
            if (inner.getMeasuredWidth() != cw || inner.getMeasuredHeight() != ch) {
                inner.measure(MeasureSpec.makeMeasureSpec(cw, MeasureSpec.EXACTLY),
                        MeasureSpec.makeMeasureSpec(ch, MeasureSpec.EXACTLY));
            }
            int left = (w - cw) / 2;
            int top = (h - ch) / 2;
            inner.layout(left, top, left + cw, top + ch);
            inner.setPivotX(cw * 0.5f);
            inner.setPivotY(ch * 0.5f);
        }
    }

    private static boolean isSideways(JSONObject node) {
        if (node == null) return false;
        JSONObject style = node.optJSONObject("style");
        if (style == null) return false;
        double deg = style.optDouble("rotationDeg", 0);
        return Math.abs(Math.sin(Math.toRadians(deg))) > 0.5;
    }

    private static boolean isSidewaysContainerKind(String kind) {
        return kind == null || kind.isEmpty() || "box".equals(kind) || "zstack".equals(kind)
                || "vstack".equals(kind) || "hstack".equals(kind);
    }

    private MountedNode buildMountedScroll(JSONObject node) {
        boolean horizontal = "horizontal".equals(node.optString("axis"));
        JSONObject style = node.optJSONObject("style");
        boolean showInd = style != null && style.optBoolean("showsIndicator", false);
        int maxW = style != null && style.optDouble("maxWidth", 0) > 0 ? dp(style.optDouble("maxWidth", 0)) : 0;
        int maxH = style != null && style.optDouble("maxHeight", 0) > 0 ? dp(style.optDouble("maxHeight", 0)) : 0;
        LinearLayout stack = new LinearLayout(context);
        stack.setOrientation(horizontal ? LinearLayout.HORIZONTAL : LinearLayout.VERTICAL);
        View scrollView;
        if (horizontal) {
            BoundedHorizontalScrollView hsv = new BoundedHorizontalScrollView(context);
            hsv.setHorizontalScrollBarEnabled(showInd);
            hsv.setMaxBounds(maxW, maxH);
            hsv.addView(stack);
            scrollView = hsv;
        } else {
            BoundedScrollView sv = new BoundedScrollView(context);
            sv.setVerticalScrollBarEnabled(showInd);
            sv.setMaxBounds(maxW, maxH);
            sv.addView(stack);
            scrollView = sv;
        }
        MountedNode mounted = new MountedNode(node, scrollView);
        mounted.container = stack;
        patchStackLayout(mounted, stack, node, horizontal ? LinearLayout.HORIZONTAL : LinearLayout.VERTICAL);
        return mounted;
    }

    private MountedNode buildMountedBox(JSONObject node) {
        FrameLayout box = new FrameLayout(context);
        MountedNode mounted = new MountedNode(node, box);
        JSONArray children = node.optJSONArray("children");
        if (children != null && children.length() > 1) {
            LinearLayout stack = new LinearLayout(context);
            stack.setOrientation(LinearLayout.VERTICAL);
            box.addView(stack, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT));
            mounted.container = stack;
        } else {
            mounted.container = box;
        }
        patchBoxLayout(mounted, box, node);
        return mounted;
    }

    private void patchBoxLayout(MountedNode mounted, FrameLayout box, JSONObject node) {
        JSONArray children = node.optJSONArray("children");
        if (children != null && children.length() > 1 && mounted.container instanceof LinearLayout) {
            patchStackLayout(mounted, (LinearLayout) mounted.container, node, LinearLayout.VERTICAL);
        } else {
            List<MountedNode> nextChildren = reconcileChildList(mounted.children, children);
            mounted.children.clear();
            mounted.children.addAll(nextChildren);
            syncContainerChildren(box, nextChildren, i -> new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT));
        }
    }

    private View buildText(JSONObject node) {
        TextView tv = new TextView(context);
        updateTextView(tv, node);
        return tv;
    }

    private void updateTextView(TextView tv, JSONObject node) {
        tv.setText(node.optString("text", ""));
        int maxLines = node.optInt("maxLines", 0);
        tv.setMaxLines(maxLines > 0 ? maxLines : Integer.MAX_VALUE);
        applyTypography(tv, node.optJSONObject("typography"));
    }

    private View buildButton(JSONObject node) {
        Button btn = new Button(context, null, android.R.attr.borderlessButtonStyle);
        btn.setAllCaps(false);
        btn.setText(node.optString("label", ""));
        btn.setEnabled(!node.optBoolean("disabled", false));
        applyTypography(btn, node.optJSONObject("typography"));
        setButtonAction(btn, node);
        return btn;
    }

    /** A button opens its destination, or runs its LocalMutation and then its action. */
    private void setButtonAction(Button btn, JSONObject node) {
        String dest = node.optString("destination", "");
        String action = node.optString("action", "");
        JSONObject local = node.optJSONObject("localMutation");
        Map<String, String> vals = decodeValues(node.optJSONObject("values"));
        btn.setOnClickListener(v -> {
            if (isGestureActiveOrCoolingDown()) {
                return;
            }
            if (!dest.isEmpty() && onDestination != null) {
                onDestination.accept(dest);
                return;
            }
            runLocal(local, null);
            if (!action.isEmpty() && onAction != null) {
                onAction.accept(action, new LinkedHashMap<>(vals));
            }
        });
    }

    /** Monotonic millisecond clock for gesture cooldowns (immune to wall-clock adjustments). */
    private long monotonicMs() {
        return android.os.SystemClock.uptimeMillis();
    }

    private boolean isGestureActiveOrCoolingDown() {
        long now = monotonicMs();
        return dragActive || scrubActive
                || (lastDragEndMs > 0L && (now - lastDragEndMs) < 240L)
                || (lastScrubEndMs > 0L && (now - lastScrubEndMs) < 240L)
                || (lastSwipeEndMs > 0L && (now - lastSwipeEndMs) < 240L);
    }

    private View buildBadge(JSONObject node) {
        TextView tv = new TextView(context);
        updateBadgeView(tv, node);
        return tv;
    }

    private void updateButtonView(Button btn, JSONObject node) {
        btn.setText(node.optString("label", ""));
        btn.setEnabled(!node.optBoolean("disabled", false));
        applyTypography(btn, node.optJSONObject("typography"));
        setButtonAction(btn, node);
    }

    private void updateBadgeView(TextView tv, JSONObject node) {
        tv.setText(node.optString("label", ""));
        tv.setGravity(Gravity.CENTER);
        JSONObject typo = node.optJSONObject("typography");
        if (typo == null) {
            tv.setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f);
            tv.setTypeface(Typeface.DEFAULT_BOLD);
            tv.setTextColor(Color.WHITE);
        } else {
            applyTypography(tv, typo);
        }
    }

    private MountedNode buildMountedSwitch(JSONObject node) {
        LinearLayout row = new LinearLayout(context);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.CENTER_VERTICAL);
        TextView lbl = new TextView(context);
        Switch sw = new Switch(context);
        row.addView(lbl, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        row.addView(sw, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        MountedNode mounted = new MountedNode(node, row);
        mounted.switchLabel = lbl;
        mounted.switchControl = sw;
        updateSwitchNode(mounted, node);
        return mounted;
    }

    private void updateSwitchNode(MountedNode mounted, JSONObject node) {
        TextView lbl = mounted.switchLabel;
        Switch sw = mounted.switchControl;
        String visible = node.optString("label", "");
        if (lbl != null) {
            lbl.setText(visible);
            applyTypography(lbl, node.optJSONObject("typography"));
            // The switch carries this text as its name, so TalkBack reads it once with the state.
            lbl.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        }
        if (sw != null) {
            String name = spokenName(node.optString("accessibilityLabel", ""));
            if (name.isEmpty()) name = spokenName(visible);
            sw.setContentDescription(name.isEmpty() ? null : name);
            mounted.switchUpdating = true;
            try {
                boolean desired = node.optBoolean("checked", false);
                if (sw.isChecked() != desired) {
                    sw.setChecked(desired);
                }
                sw.setEnabled(!node.optBoolean("disabled", false));
            } finally {
                mounted.switchUpdating = false;
            }
            String action = node.optString("action", "");
            JSONObject local = node.optJSONObject("localMutation");
            Map<String, String> vals = decodeValues(node.optJSONObject("values"));
            sw.setOnCheckedChangeListener((buttonView, isChecked) -> {
                if (mounted.switchUpdating) return;
                runLocal(local, new LocalValue("bool", isChecked, 0, ""));
                if (!action.isEmpty() && onAction != null) {
                    Map<String, String> next = new LinkedHashMap<>(vals);
                    next.put("checked", isChecked ? "true" : "false");
                    onAction.accept(action, next);
                }
            });
        }
    }

    private View buildDivider(JSONObject node) {
        View div = new View(context);
        String hex = node.optString("tintHex", "#FFFFFF24");
        div.setBackgroundColor(parseHexColor(hex, 0x24FFFFFF));
        int thickness = Math.max(1, dp(node.optDouble("thickness", 1)));
        div.setMinimumHeight(thickness);
        return div;
    }

    private static final class VectorIconView extends View {
        private android.graphics.Path raw = new android.graphics.Path();
        private final android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);
        private final android.graphics.Matrix matrix = new android.graphics.Matrix();
        private final android.graphics.Path scaled = new android.graphics.Path();
        private float strokeW = 0f;

        VectorIconView(Context context) {
            super(context);
        }

        void update(String pathData, int color, float strokeWidth) {
            this.raw = parseSvgPath(pathData);
            this.strokeW = strokeWidth;
            paint.setColor(color);
            if (strokeWidth > 0f) {
                paint.setStyle(android.graphics.Paint.Style.STROKE);
                paint.setStrokeCap(android.graphics.Paint.Cap.ROUND);
                paint.setStrokeJoin(android.graphics.Paint.Join.ROUND);
            } else {
                paint.setStyle(android.graphics.Paint.Style.FILL);
            }
            invalidate();
        }

        @Override
        protected void onDraw(android.graphics.Canvas canvas) {
            super.onDraw(canvas);
            int w = getWidth(), h = getHeight();
            if (w <= 0 || h <= 0) return;
            float s = Math.min(w / 24f, h / 24f);
            matrix.reset();
            matrix.setScale(s, s);
            matrix.postTranslate((w - 24f * s) * 0.5f, (h - 24f * s) * 0.5f);
            raw.transform(matrix, scaled);
            if (strokeW > 0f) paint.setStrokeWidth(strokeW * s);
            canvas.drawPath(scaled, paint);
        }
    }

    private VectorIconView buildVectorView(JSONObject node) {
        VectorIconView vv = new VectorIconView(context);
        vv.update(
                node.optString("pathData", ""),
                parseHexColor(node.optString("tintHex", "#F8FAFC"), Color.WHITE),
                (float) node.optDouble("thickness", 0));
        return vv;
    }

    private static android.graphics.Path parseSvgPath(String data) {
        android.graphics.Path path = new android.graphics.Path();
        if (data == null || data.isEmpty()) return path;
        java.util.List<String> tokens = new java.util.ArrayList<>();
        StringBuilder buf = new StringBuilder();
        for (int i = 0; i < data.length(); i++) {
            char ch = data.charAt(i);
            if ("MLQCZmlqcz".indexOf(ch) >= 0) {
                if (buf.length() > 0) { tokens.add(buf.toString()); buf.setLength(0); }
                tokens.add(String.valueOf(ch));
            } else if (ch == ',' || ch == ' ' || ch == '\t' || ch == '\n') {
                if (buf.length() > 0) { tokens.add(buf.toString()); buf.setLength(0); }
            } else if (ch == '-' && buf.length() > 0) {
                tokens.add(buf.toString());
                buf.setLength(0);
                buf.append('-');
            } else {
                buf.append(ch);
            }
        }
        if (buf.length() > 0) tokens.add(buf.toString());
        int idx = 0;
        char cmd = 'M';
        float cx = 0f, cy = 0f;
        while (idx < tokens.size()) {
            String tok = tokens.get(idx);
            if (tok.length() == 1 && "MLQCZmlqcz".indexOf(tok.charAt(0)) >= 0) {
                cmd = tok.charAt(0);
                idx++;
                if (cmd == 'Z' || cmd == 'z') { path.close(); continue; }
            }
            try {
                if (cmd == 'M' || cmd == 'm') {
                    float x = Float.parseFloat(tokens.get(idx++)), y = Float.parseFloat(tokens.get(idx++));
                    if (cmd == 'm') { cx += x; cy += y; cmd = 'l'; } else { cx = x; cy = y; cmd = 'L'; }
                    path.moveTo(cx, cy);
                } else if (cmd == 'L' || cmd == 'l') {
                    float x = Float.parseFloat(tokens.get(idx++)), y = Float.parseFloat(tokens.get(idx++));
                    if (cmd == 'l') { cx += x; cy += y; } else { cx = x; cy = y; }
                    path.lineTo(cx, cy);
                } else if (cmd == 'Q' || cmd == 'q') {
                    float x1 = Float.parseFloat(tokens.get(idx++)), y1 = Float.parseFloat(tokens.get(idx++));
                    float x = Float.parseFloat(tokens.get(idx++)), y = Float.parseFloat(tokens.get(idx++));
                    if (cmd == 'q') { path.quadTo(cx + x1, cy + y1, cx + x, cy + y); cx += x; cy += y; }
                    else { path.quadTo(x1, y1, x, y); cx = x; cy = y; }
                } else if (cmd == 'C' || cmd == 'c') {
                    float x1 = Float.parseFloat(tokens.get(idx++)), y1 = Float.parseFloat(tokens.get(idx++));
                    float x2 = Float.parseFloat(tokens.get(idx++)), y2 = Float.parseFloat(tokens.get(idx++));
                    float x = Float.parseFloat(tokens.get(idx++)), y = Float.parseFloat(tokens.get(idx++));
                    if (cmd == 'c') { path.cubicTo(cx + x1, cy + y1, cx + x2, cy + y2, cx + x, cy + y); cx += x; cy += y; }
                    else { path.cubicTo(x1, y1, x2, y2, x, y); cx = x; cy = y; }
                } else {
                    idx++;
                }
            } catch (Exception e) {
                break;
            }
        }
        return path;
    }

    private View buildSlot(JSONObject node) {
        FrameLayout holder = new FrameLayout(context);
        updateSlotView(holder, null, node);
        return holder;
    }

    private void updateSlotView(FrameLayout holder, JSONObject prev, JSONObject next) {
        String componentId = next.optString("componentId", "");
        String prevId = prev == null ? "" : prev.optString("componentId", "");
        if (!componentId.isEmpty() && onMountComponent != null) {
            View mounted = onMountComponent.mount(componentId);
            if (mounted != null) {
                if (mounted.getParent() == holder && componentId.equals(prevId)) {
                    return;
                }
                holder.removeAllViews();
                if (mounted.getParent() instanceof ViewGroup) {
                    ((ViewGroup) mounted.getParent()).removeView(mounted);
                }
                holder.addView(mounted, new FrameLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT));
                return;
            }
        }
        holder.removeAllViews();
    }

    private void applyStyleAndGestures(MountedNode mounted, JSONObject node) {
        View view = mounted.contentView();
        JSONObject style = node.optJSONObject("style");
        if (mounted.overlay != null) {
            // An overlay's style dresses its panel; its place in the tree is an empty anchor.
            mounted.overlay.applyPanelStyle(style);
            return;
        }
        boolean nativeControl = isNativeControl(mounted.kind);
        if (!"divider".equals(mounted.kind)) {
            if (style != null) {
                JSONObject border = style.optJSONObject("border");
                float radius = border != null ? dpFloat(border.optDouble("radius", 0)) : 0f;
                JSONObject bg = style.optJSONObject("background");
                if (bg != null || border != null) {
                    applyFill(view, bg, radius, border);
                } else if (nativeControl) {
                    view.setBackground(mounted.nativeBackground);
                } else if (!(view instanceof Button)) {
                    view.setBackground(null);
                }
            } else if (nativeControl) {
                view.setBackground(mounted.nativeBackground);
            } else if (!(view instanceof Button)) {
                view.setBackground(null);
            }
        }
        applyClipShape(view, style);
        if (style != null) {
            JSONObject pad = style.optJSONObject("padding");
            if (pad != null) {
                view.setPadding(
                        dp(pad.optDouble("leading", 0)),
                        dp(pad.optDouble("top", 0)),
                        dp(pad.optDouble("trailing", 0)),
                        dp(pad.optDouble("bottom", 0)));
            } else if (nativeControl && mounted.nativePadding != null) {
                int[] p = mounted.nativePadding;
                view.setPadding(p[0], p[1], p[2], p[3]);
            } else if (!(view instanceof Button)) {
                view.setPadding(0, 0, 0, 0);
            }
            view.setAlpha(style.has("opacity") ? (float) style.optDouble("opacity", 1.0) : 1f);
            double rot = style.optDouble("rotationDeg", 0);
            view.setRotation(Math.abs(rot) > 0.01 ? (float) rot : 0f);
            double sc = style.optDouble("scale", 0);
            float scaleF = (sc > 0 && Math.abs(sc - 1.0) > 0.001) ? (float) sc : 1f;
            view.setScaleX(scaleF);
            view.setScaleY(scaleF);
            double ox = style.optDouble("offsetX", 0);
            double oy = style.optDouble("offsetY", 0);
            mounted.motionBaseTX = (float) ox;
            mounted.motionBaseTY = (float) oy;
            view.setTranslationX(dpFloat(ox + mounted.motionTX));
            view.setTranslationY(dpFloat(oy + mounted.motionTY));
            view.setMinimumWidth(style.optDouble("minWidth", 0) > 0 ? dp(style.optDouble("minWidth", 0)) : 0);
            if (!"divider".equals(mounted.kind)) {
                view.setMinimumHeight(style.optDouble("minHeight", 0) > 0 ? dp(style.optDouble("minHeight", 0)) : 0);
            }
            JSONObject shadow = style.optJSONObject("shadow");
            view.setElevation(shadow != null ? dpFloat(Math.max(1, shadow.optDouble("radius", 6) * 0.5)) : 0f);
        } else {
            if (nativeControl && mounted.nativePadding != null) {
                int[] p = mounted.nativePadding;
                view.setPadding(p[0], p[1], p[2], p[3]);
            } else if (!(view instanceof Button)) {
                view.setPadding(0, 0, 0, 0);
            }
            view.setAlpha(1f);
            view.setRotation(0f);
            view.setScaleX(1f);
            view.setScaleY(1f);
            mounted.motionBaseTX = 0f;
            mounted.motionBaseTY = 0f;
            view.setTranslationX(dpFloat(mounted.motionTX));
            view.setTranslationY(dpFloat(mounted.motionTY));
            view.setMinimumWidth(0);
            if (!"divider".equals(mounted.kind)) {
                view.setMinimumHeight(0);
            }
            view.setElevation(0f);
        }

        JSONObject gestures = node.optJSONObject("gestures");
        JSONObject tap = gestures == null ? null : gestures.optJSONObject("onTap");
        JSONObject hold = gestures == null ? null : gestures.optJSONObject("onHold");
        JSONObject multiTap = gestures == null ? null : gestures.optJSONObject("onMultiTap");
        JSONObject swipe = gestures == null ? null : gestures.optJSONObject("onSwipe");
        JSONObject scrub = gestures == null ? null : gestures.optJSONObject("onScrub");
        JSONObject drag = gestures == null ? null : gestures.optJSONObject("draggable");
        JSONObject motion = gestures == null ? null : gestures.optJSONObject("motion");
        JSONObject draw = gestures == null ? null : gestures.optJSONObject("onDraw");
        boolean ownsControl = view instanceof Button || "switch".equals(mounted.kind) || nativeControl;
        mounted.actionsDisabled = !ownsControl && node.optBoolean("disabled", false)
                && (tap != null || hold != null || multiTap != null || swipe != null || scrub != null || drag != null || motion != null || draw != null);
        boolean wantsFocus = false;
        if (gestures != null) {
            if (drag != null) {
                wantsFocus = true;
            } else if (motion != null) {
                JSONArray snaps = motion.optJSONArray("snapPoints");
                boolean offersSnaps = !"press".equals(motion.optString("axis", "x"))
                        && snaps != null && snaps.length() > 0;
                wantsFocus = tap != null || hold != null || multiTap != null || swipe != null || offersSnaps;
            } else if (tap != null || hold != null || multiTap != null || swipe != null) {
                wantsFocus = true;
            } else if (scrub != null) {
                wantsFocus = true;
            }
        }
        if (draw != null) {
            attachDrawOverlay(mounted, draw);
        } else {
            detachDrawOverlay(mounted);
        }
        if (nativeControl) {
            // Text fields, sliders and pickers keep their own touch, focus and key handling.
            return;
        }
        cancelScrub(mounted);
        // The listener replaced below is the one running a held drag: end that drag cleanly.
        if (activeDrag != null && activeDrag.source == view) cancelDrag();
        // A hold-to-drag timer from the listener replaced below must not start a drag.
        cancelPendingDragHold(view);
        if (!(view instanceof Button)) {
            view.setOnTouchListener(null);
            view.setOnClickListener(null);
            view.setOnLongClickListener(null);
            view.setClickable(false);
            view.setLongClickable(false);
            if (!"scroll".equals(mounted.kind) && !wantsFocus) {
                view.setFocusable(false);
            }
            if (!ownsControl) {
                view.setEnabled(!mounted.actionsDisabled);
            }
        }
        if (gestures == null) {
            return;
        }

        if (drag != null) {
            attachDragGesture(view, drag, tap, hold, multiTap);
            if (!(view instanceof Button)) {
                // Keyboard and TalkBack reach the "Drop on" actions from here.
                view.setFocusable(true);
            }
        } else if (scrub != null) {
            attachScrubGesture(mounted, view, scrub, tap, hold, multiTap);
        } else if (motion != null) {
            attachMotionGesture(mounted, motion, tap, hold, multiTap);
        } else if (tap != null || hold != null || multiTap != null) {
            attachTapHoldGesture(view, tap, hold, multiTap);
        } else if (swipe != null && !(view instanceof Button)) {
            view.setFocusable(true);
        }
        if (mounted.actionsDisabled && !(view instanceof Button)) {
            // A disabled view still consumes its touches, so a tappable parent does not act
            // on them, and TalkBack reads it as disabled and offers no actions.
            view.setEnabled(false);
            view.setClickable(true);
        }
    }

    private void attachScrubGesture(MountedNode mounted, View view, JSONObject scrub, JSONObject tap, JSONObject hold) {
        attachScrubGesture(mounted, view, scrub, tap, hold, null);
    }

    private void attachScrubGesture(MountedNode mounted, View view, JSONObject scrub, JSONObject tap, JSONObject hold, JSONObject multiTap) {
        cancelScrub(mounted);
        final boolean instantDrag = scrub.optBoolean("instantDrag", false);
        final long delayMs = Math.max(120L, scrub.optLong("delayMs", 240L));
        final int initialValue = scrub.optInt("initialValue", 0);
        final boolean hasMin = scrub.has("minValue") && !scrub.isNull("minValue");
        final boolean hasMax = scrub.has("maxValue") && !scrub.isNull("maxValue");
        final int minVal = hasMin ? scrub.optInt("minValue", Integer.MIN_VALUE) : Integer.MIN_VALUE;
        final int maxVal = hasMax ? scrub.optInt("maxValue", Integer.MAX_VALUE) : Integer.MAX_VALUE;
        final int step = Math.max(1, scrub.optInt("step", 1));
        final int fastStep = Math.max(step, scrub.optInt("fastStep", 5));
        final double centerFraction = scrub.optDouble("centerFraction", 0.0);
        final String action = scrub.optString("action", "");
        final String tapHoldAction = scrub.optString("tapHoldAction", "");
        final String accentHex = scrub.optString("accentHex", "#F59E0B");
        final Map<String, String> baseVals = decodeValues(scrub.optJSONObject("values"));
        final Map<String, String> tapHoldVals = decodeValues(scrub.optJSONObject("tapHoldValues"));
        final float cancelPx = dpFloat(18);
        final float instantDragSlopPx = dpFloat(8);
        final Predicate<MotionEvent> inScrubBand = event -> {
            int width = view.getWidth();
            return centerFraction <= 0 || centerFraction >= 1 || width <= 0
                    || Math.abs(event.getX() - width * 0.5f) <= width * centerFraction * 0.5;
        };
        // Center taps still reach the delegate. Only the outer band starts an ordinary hold.
        final View.OnTouchListener delegate = (tap != null || hold != null || multiTap != null)
                ? buildTapHoldTouchListener(view, tap, hold, multiTap, inScrubBand.negate())
                : null;
        if (delegate == null && !(view instanceof Button)) {
            view.setFocusable(true);
            view.setClickable(true);
        }

        final boolean[] alive = new boolean[]{true};
        final boolean[] owningScrub = new boolean[]{false};
        final Runnable[] timers = new Runnable[2]; // [0]=startRun, [1]=tickRun
        final Object[] gaugeHolder = new Object[1];
        final Runnable cancelFn = () -> {
            alive[0] = false;
            if (timers[0] != null) {
                handler.removeCallbacks(timers[0]);
                timers[0] = null;
            }
            if (timers[1] != null) {
                handler.removeCallbacks(timers[1]);
                timers[1] = null;
            }
            if (gaugeHolder[0] != null) {
                hideScrubGauge(gaugeHolder[0]);
                gaugeHolder[0] = null;
            }
            if (owningScrub[0]) {
                owningScrub[0] = false;
                scrubActive = false;
            }
        };
        mounted.scrubCancel = cancelFn;
        activeScrubCancels.add(cancelFn);

        view.setOnTouchListener(new View.OnTouchListener() {
            float startX, startY, norm;
            int currentValue = initialValue;
            boolean pending = false;
            boolean scrubbing = false;
            boolean delegatedDown = false;
            long downTimeMs = 0L;
            long lastTickMs = 0L;

            private long nowMs() {
                return System.nanoTime() / 1_000_000L;
            }

            private void stopTimers() {
                if (timers[0] != null) {
                    handler.removeCallbacks(timers[0]);
                    timers[0] = null;
                }
                if (timers[1] != null) {
                    handler.removeCallbacks(timers[1]);
                    timers[1] = null;
                }
            }

            private String speedCaption(float n) {
                float mag = Math.abs(n);
                if (mag < 0.14f) {
                    return tapHoldAction.isEmpty() ? "SLIDE ▲ ▼" : "SLIDE ▲▼ · RELEASE KEYPAD";
                }
                String dir = n > 0f ? "+" : "−";
                if (mag >= 0.80f) return "FAST " + dir + fastStep;
                if (mag >= 0.48f) return "MED " + dir + step;
                return "SLOW " + dir + step;
            }

            private void refreshGauge() {
                if (gaugeHolder[0] != null) {
                    updateScrubGauge(gaugeHolder[0], currentValue, currentValue - initialValue, norm, speedCaption(norm));
                }
            }

            private void applyStep(View target, int dir, int mag) {
                int next = currentValue + dir * mag;
                if (hasMin && next < minVal) next = minVal;
                if (hasMax && next > maxVal) next = maxVal;
                if (next != currentValue) {
                    currentValue = next;
                    target.performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK);
                    refreshGauge();
                }
            }

            private void beginScrubbing(View v, float currentY) {
                scrubbing = true;
                owningScrub[0] = true;
                scrubActive = true;
                cancelActiveHold(false);
                if (delegatedDown && delegate != null) {
                    MotionEvent cancelEv = MotionEvent.obtain(downTimeMs, downTimeMs + delayMs, MotionEvent.ACTION_CANCEL, startX, startY, 0);
                    delegate.onTouch(v, cancelEv);
                    cancelEv.recycle();
                    delegatedDown = false;
                }
                lastTickMs = nowMs();
                v.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
                if (v.getParent() != null) v.getParent().requestDisallowInterceptTouchEvent(true);
                gaugeHolder[0] = showScrubGauge(v, accentHex, !tapHoldAction.isEmpty());
                float halfSpan = resolveScrubHalfSpan(v);
                norm = Math.max(-1f, Math.min(1f, -(currentY - startY) / halfSpan));
                int initZ = norm >= 0.14f ? 1 : (norm <= -0.14f ? -1 : 0);
                if (initZ != 0) {
                    applyStep(v, initZ > 0 ? 1 : -1, step);
                    lastTickMs = nowMs();
                }
                refreshGauge();
                timers[1] = new Runnable() {
                    @Override
                    public void run() {
                        if (!alive[0] || !scrubbing || !v.isEnabled()) return;
                        float mag = Math.abs(norm);
                        if (mag >= 0.14f) {
                            int dir = norm > 0f ? 1 : -1;
                            long interval = mag >= 0.80f ? 95L : (mag >= 0.48f ? 70L : 190L);
                            int amt = mag >= 0.80f ? fastStep : step;
                            long now = nowMs();
                            if (now - lastTickMs >= interval) {
                                lastTickMs = now;
                                applyStep(v, dir, amt);
                            }
                        }
                        if (alive[0] && scrubbing) {
                            handler.postDelayed(this, 30L);
                        }
                    }
                };
                handler.postDelayed(timers[1], 30L);
            }

            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                if (!alive[0] || !v.isEnabled()) {
                    pending = false;
                    scrubbing = false;
                    if (owningScrub[0]) {
                        owningScrub[0] = false;
                        scrubActive = false;
                    }
                    stopTimers();
                    if (gaugeHolder[0] != null) {
                        hideScrubGauge(gaugeHolder[0]);
                        gaugeHolder[0] = null;
                    }
                    return false;
                }
                switch (ev.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        if (dragActive || scrubActive) {
                            pending = false;
                            scrubbing = false;
                            return true;
                        }
                        if (!inScrubBand.test(ev)) {
                            pending = false;
                            scrubbing = false;
                            delegatedDown = delegate != null && delegate.onTouch(v, ev);
                            return delegatedDown;
                        }
                        stopTimers();
                        startX = ev.getX();
                        startY = ev.getY();
                        norm = 0f;
                        currentValue = initialValue;
                        pending = true;
                        scrubbing = false;
                        downTimeMs = ev.getDownTime();
                        delegatedDown = delegate != null && delegate.onTouch(v, ev);
                        if (!instantDrag) {
                            timers[0] = () -> {
                                if (!alive[0] || !pending || !v.isEnabled()) return;
                                beginScrubbing(v, startY);
                            };
                            handler.postDelayed(timers[0], delayMs);
                        }
                        return true;
                    case MotionEvent.ACTION_MOVE:
                        if (!pending && !scrubbing) {
                            return delegatedDown && delegate != null && delegate.onTouch(v, ev);
                        }
                        if (!scrubbing) {
                            double dist = Math.hypot(ev.getX() - startX, ev.getY() - startY);
                            if (instantDrag) {
                                if (dist >= instantDragSlopPx) {
                                    beginScrubbing(v, ev.getY());
                                    return true;
                                }
                                return delegatedDown && delegate != null ? delegate.onTouch(v, ev) : true;
                            }
                            if (dist > cancelPx) {
                                pending = false;
                                stopTimers();
                            }
                            return delegatedDown && delegate != null ? delegate.onTouch(v, ev) : true;
                        }
                        float halfSpan = resolveScrubHalfSpan(v);
                        float nextNorm = Math.max(-1f, Math.min(1f, -(ev.getY() - startY) / halfSpan));
                        int prevZ = norm >= 0.14f ? 1 : (norm <= -0.14f ? -1 : 0);
                        int nextZ = nextNorm >= 0.14f ? 1 : (nextNorm <= -0.14f ? -1 : 0);
                        norm = nextNorm;
                        if (prevZ == 0 && nextZ != 0) {
                            applyStep(v, nextZ > 0 ? 1 : -1, step);
                            lastTickMs = nowMs();
                        }
                        refreshGauge();
                        return true;
                    case MotionEvent.ACTION_UP:
                    case MotionEvent.ACTION_CANCEL:
                        boolean wasScrub = scrubbing;
                        boolean wasPending = pending;
                        boolean inDeadzone = Math.abs(norm) < 0.14f;
                        boolean commit = ev.getActionMasked() == MotionEvent.ACTION_UP;
                        pending = false;
                        scrubbing = false;
                        stopTimers();
                        if (gaugeHolder[0] != null) {
                            hideScrubGauge(gaugeHolder[0]);
                            gaugeHolder[0] = null;
                        }
                        if (wasScrub) {
                            owningScrub[0] = false;
                            scrubActive = false;
                            lastScrubEndMs = monotonicMs();
                            if (v.getParent() != null) v.getParent().requestDisallowInterceptTouchEvent(false);
                            delegatedDown = false;
                            if (commit && onAction != null) {
                                int delta = currentValue - initialValue;
                                if (delta != 0 && !action.isEmpty()) {
                                    Map<String, String> vals = new HashMap<>(baseVals);
                                    vals.put("value", String.valueOf(currentValue));
                                    vals.put("delta", String.valueOf(delta));
                                    onAction.accept(action, vals);
                                } else if (delta == 0 && inDeadzone && !tapHoldAction.isEmpty()) {
                                    onAction.accept(tapHoldAction, new HashMap<>(tapHoldVals));
                                }
                            }
                            return true;
                        }
                        if (delegatedDown && delegate != null) {
                            delegatedDown = false;
                            return delegate.onTouch(v, ev);
                        }
                        return wasPending;
                    case MotionEvent.ACTION_POINTER_DOWN:
                    case MotionEvent.ACTION_POINTER_UP:
                        // Extra fingers reach the delegate only for OnMultiTap; they end a pending scrub.
                        if (multiTap == null || scrubbing || !delegatedDown || delegate == null) {
                            return false;
                        }
                        if (pending) {
                            pending = false;
                            stopTimers();
                        }
                        return delegate.onTouch(v, ev);
                    default:
                        return false;
                }
            }
        });
    }

    private void attachTapHoldGesture(View view, JSONObject tap, JSONObject hold) {
        attachTapHoldGesture(view, tap, hold, null);
    }

    private void attachTapHoldGesture(View view, JSONObject tap, JSONObject hold, JSONObject multiTap) {
        view.setOnTouchListener(buildTapHoldTouchListener(view, tap, hold, multiTap, event -> true));
    }

    private void showPressFlash(View v, String hex) {
        if (hex == null || hex.isEmpty() || v.getWidth() <= 0 || v.getHeight() <= 0) {
            return;
        }
        int color = parseHexColor(hex, Color.TRANSPARENT);
        int startAlpha = Color.alpha(color);
        if (startAlpha <= 0) {
            return;
        }
        final ColorDrawable wash = new ColorDrawable(color);
        wash.setBounds(0, 0, v.getWidth(), v.getHeight());
        v.getOverlay().add(wash);
        ValueAnimator fade = ValueAnimator.ofInt(startAlpha, 0);
        fade.setDuration(220L);
        fade.addUpdateListener(a -> wash.setAlpha((Integer) a.getAnimatedValue()));
        fade.addListener(new AnimatorListenerAdapter() {
            @Override
            public void onAnimationEnd(Animator animation) {
                v.getOverlay().remove(wash);
            }
        });
        fade.start();
        animators.add(fade);
    }

    private View.OnTouchListener buildTapHoldTouchListener(View view, JSONObject tap, JSONObject hold, JSONObject multiTap,
                                                           Predicate<MotionEvent> canStartHold) {
        final float guardPx = tap != null ? dpFloat(tap.optDouble("guardInset", 0)) : 0f;
        JSONObject gi = tap != null ? tap.optJSONObject("guardInsets") : null;
        final float guardTop = gi != null ? dpFloat(gi.optDouble("top", 0)) : guardPx;
        final float guardLead = gi != null ? dpFloat(gi.optDouble("leading", 0)) : guardPx;
        final float guardBot = gi != null ? dpFloat(gi.optDouble("bottom", 0)) : guardPx;
        final float guardTrail = gi != null ? dpFloat(gi.optDouble("trailing", 0)) : guardPx;
        final String flashHex = tap != null ? tap.optString("flashHex", "") : "";
        final String multiFlashHex = multiTap != null ? multiTap.optString("flashHex", "") : "";
        final int multiReqTouches = multiTap != null ? Math.max(2, Math.min(4, multiTap.optInt("touches", 2))) : 2;
        final float cancelPx = hold != null ? dpFloat(hold.optDouble("dragCancelPt", 20)) : dpFloat(20);
        final float multiCancelPx = Math.max(cancelPx, dpFloat(24));
        final long delayMs = hold != null ? Math.max(50L, hold.optLong("delayMs", 380L)) : 380L;
        final long repeatMs = hold != null ? hold.optLong("repeatMs", 300L) : 0L;

        if (!(view instanceof Button)) {
            view.setFocusable(true);
            view.setClickable(true);
            view.setOnClickListener(v -> {
                // Keyboard, TalkBack and Switch Access activation; a disabled node sends nothing.
                if (!v.isEnabled()) return;
                fireAction(tap != null ? tap : (hold != null ? hold : multiTap));
            });
            if (hold != null) {
                view.setLongClickable(true);
                view.setOnLongClickListener(v -> v.isEnabled() && fireAction(hold));
            }
        }

        return new View.OnTouchListener() {
            float startX, startY;
            boolean active = false;
            int maxPointers = 0;
            long downTimeMs = 0L;
            boolean multiMovedTooFar = false;
            boolean holdFiredInGesture = false;
            final int[] ptrIds = new int[8];
            final float[] ptrX = new float[8];
            final float[] ptrY = new float[8];
            int ptrCount = 0;

            void recordPointer(MotionEvent ev, int idx) {
                if (idx < 0 || idx >= ev.getPointerCount()) return;
                int id = ev.getPointerId(idx);
                float x = ev.getX(idx);
                float y = ev.getY(idx);
                for (int i = 0; i < ptrCount; i++) {
                    if (ptrIds[i] == id) {
                        ptrX[i] = x;
                        ptrY[i] = y;
                        return;
                    }
                }
                if (ptrCount < ptrIds.length) {
                    ptrIds[ptrCount] = id;
                    ptrX[ptrCount] = x;
                    ptrY[ptrCount] = y;
                    ptrCount++;
                }
            }

            void resetMulti() {
                maxPointers = 0;
                downTimeMs = 0L;
                multiMovedTooFar = false;
                holdFiredInGesture = false;
                ptrCount = 0;
            }

            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                long now = monotonicMs();
                if (isGestureActiveOrCoolingDown()) {
                    active = false;
                    resetMulti();
                    // Keep suppressed touches out of the platform click and long-click path.
                    return true;
                }
                switch (ev.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        resetMulti();
                        maxPointers = Math.max(1, ev.getPointerCount());
                        downTimeMs = now;
                        for (int i = 0; i < ev.getPointerCount(); i++) {
                            recordPointer(ev, i);
                        }
                        if (multiTap != null && maxPointers >= 2) {
                            active = false;
                            return true;
                        }
                        if ((guardLead > 0f && ev.getX() < guardLead)
                                || (guardTrail > 0f && ev.getX() > v.getWidth() - guardTrail)
                                || (guardTop > 0f && ev.getY() < guardTop)
                                || (guardBot > 0f && ev.getY() > v.getHeight() - guardBot)) {
                            active = false;
                            return true;
                        }
                        startX = ev.getX();
                        startY = ev.getY();
                        active = (tap != null || hold != null);
                        if (!flashHex.isEmpty()) {
                            showPressFlash(v, flashHex);
                        }
                        if (hold != null && canStartHold.test(ev)) {
                            String hAct = hold.optString("action", "");
                            Map<String, String> hVals = decodeValues(hold.optJSONObject("values"));
                            beginHold(ev.getRawX(), ev.getRawY(), cancelPx, delayMs, repeatMs, hAct, hVals, hold.optJSONObject("localMutation"));
                        }
                        return true;
                    case MotionEvent.ACTION_POINTER_DOWN:
                        int pc = ev.getPointerCount();
                        if (pc > maxPointers) maxPointers = pc;
                        recordPointer(ev, ev.getActionIndex());
                        if (multiTap != null && maxPointers >= 2) {
                            active = false;
                            if (cancelActiveHold(true)) {
                                holdFiredInGesture = true;
                            }
                        }
                        return true;
                    case MotionEvent.ACTION_MOVE:
                        if (multiTap != null && maxPointers >= 2 && !multiMovedTooFar) {
                            for (int i = 0; i < ev.getPointerCount(); i++) {
                                int id = ev.getPointerId(i);
                                for (int j = 0; j < ptrCount; j++) {
                                    if (ptrIds[j] == id) {
                                        if (Math.hypot(ev.getX(i) - ptrX[j], ev.getY(i) - ptrY[j]) > multiCancelPx) {
                                            multiMovedTooFar = true;
                                        }
                                        break;
                                    }
                                }
                            }
                        }
                        if (active && Math.hypot(ev.getX() - startX, ev.getY() - startY) > cancelPx) {
                            active = false;
                            cancelActiveHold(true);
                        }
                        return active || (multiTap != null && maxPointers >= 2);
                    case MotionEvent.ACTION_POINTER_UP:
                        return active || (multiTap != null && maxPointers >= 2);
                    case MotionEvent.ACTION_UP:
                        if (multiTap != null && maxPointers >= 2) {
                            boolean holdFired = cancelActiveHold(true) || holdFiredInGesture;
                            boolean fireMulti = !holdFired && !multiMovedTooFar && maxPointers >= multiReqTouches
                                    && downTimeMs > 0L && (now - downTimeMs) <= 450L;
                            active = false;
                            resetMulti();
                            if (fireMulti) {
                                if (!multiFlashHex.isEmpty()) {
                                    showPressFlash(v, multiFlashHex);
                                }
                                v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                                fireAction(multiTap);
                            }
                            return true;
                        }
                        boolean holdHadFired = cancelActiveHold(true) || (lastHoldEndMs > 0L && (now - lastHoldEndMs) < 240L);
                        boolean fireTap = active && !holdHadFired && tap != null;
                        active = false;
                        resetMulti();
                        if (fireTap) {
                            v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                            fireAction(tap);
                        }
                        return true;
                    case MotionEvent.ACTION_CANCEL:
                        active = false;
                        resetMulti();
                        if (!rebuilding) {
                            cancelActiveHold(true);
                        }
                        return false;
                    default:
                        return active || (multiTap != null && maxPointers >= 2);
                }
            }
        };
    }

    private void attachDragGesture(View view, JSONObject drag) {
        attachDragGesture(view, drag, null, null);
    }

    private void attachDragGesture(View view, JSONObject drag, JSONObject tap, JSONObject hold) {
        attachDragGesture(view, drag, tap, hold, null);
    }

    private void attachDragGesture(View view, JSONObject drag, JSONObject tap, JSONObject hold, JSONObject multiTap) {
        final String payload = drag.optString("payload", "");
        final boolean multiRemove = drag.optBoolean("multiTouchRemove", false);
        final boolean swirlEnabled = drag.optBoolean("swirlMultiply", false);
        final boolean tapMultiply = drag.optBoolean("tapMultiply", false);
        final int swirlMax = Math.max(1, Math.min(99, drag.optInt("swirlMax", 20)));
        final String excludeId = drag.optString("excludeTargetId", "");
        final String previewTint = drag.optString("previewTintHex", "");
        final String previewLabel = drag.optString("previewLabel", "");
        final int holdDelayMs = drag.optInt("holdDelayMs", 0);
        final String extractFromId = drag.optString("extractFromId", "");
        final float dragSlopPx = dpFloat(10);
        // A tap, hold or multi-tap waits for drag slop, so a still touch stays a tap.
        // HoldDelayMs has its own branch below: the drag starts on its timer, never on slop.
        final boolean deferUntilSlop = tap != null || hold != null || multiTap != null;
        // A timer from this view's previous listener must not start a drag for it.
        cancelPendingDragHold(view);

        if (!(view instanceof Button) && (tap != null || hold != null || multiTap != null)) {
            view.setClickable(true);
            view.setOnClickListener(v -> {
                if (!v.isEnabled() || isGestureActiveOrCoolingDown()) return;
                fireAction(tap != null ? tap : (hold != null ? hold : multiTap));
            });
            if (hold != null) {
                view.setLongClickable(true);
                view.setOnLongClickListener(v -> v.isEnabled() && !isGestureActiveOrCoolingDown() && fireAction(hold));
            }
        }

        view.setOnTouchListener(withMultiTap(new View.OnTouchListener() {
            boolean removeMode = false;
            boolean dragging = false;
            boolean downPending = false;
            float downRawX = 0f, downRawY = 0f;
            int count = 1;
            String hoveredId = null;
            DropEntry hoveredEntry = null;
            double lastX, lastY, prevVx, prevVy, accAngle;
            boolean hasLast = false, hasPrevVec = false;
            View highlightedView = null;
            ColorDrawable highlight = null;
            Runnable holdDragTimer = null;
            ActiveDrag session = null;
            float fingerX = 0f, fingerY = 0f;

            /** Reads what is under the finger: the target, its highlight and the place among its items. */
            void track(View v, float rawX, float rawY) {
                fingerX = rawX;
                fingerY = rawY;
                DropEntry hit = findDropZone(rawX, rawY, excludeId);
                String hitId = hit == null ? null : hit.id;
                if ((hitId == null && hoveredId != null) || (hitId != null && !hitId.equals(hoveredId)) || hit != hoveredEntry) {
                    boolean changed = (hitId == null) != (hoveredId == null) || (hitId != null && !hitId.equals(hoveredId));
                    hoveredId = hitId;
                    hoveredEntry = hit;
                    if (changed) resetSwirl();
                    showHighlight(hit);
                }
                boardTrack(v, removeMode ? null : hit, rawX, rawY);
            }

            /** Ends the drag: a drop on what is under the finger, or nothing when cancelled. */
            void finish(View v, boolean commit, float rawX, float rawY) {
                cancelHoldDragTimer(v);
                if (v.getParent() != null) {
                    v.getParent().requestDisallowInterceptTouchEvent(false);
                }
                boolean wasDragging = dragging;
                boolean wasPending = downPending;
                dragging = false;
                downPending = false;
                if (!wasDragging) {
                    if (commit && wasPending && tap != null && !isGestureActiveOrCoolingDown()) {
                        v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                        fireAction(tap);
                    }
                    return;
                }
                DropEntry target = commit ? findDropZone(rawX, rawY, excludeId) : null;
                int finalCount = Math.max(1, count);
                boolean wasRemove = removeMode;
                dragActive = false;
                if (activeDrag == session) {
                    activeDrag = null;
                }
                session = null;
                lastDragEndMs = monotonicMs();
                hoveredId = null;
                hoveredEntry = null;
                count = 1;
                resetSwirl();
                clearHighlight();
                hideDragOverlay();
                boolean placed = target != null && boardDrop(v, target, payload, wasRemove, rawX, rawY);
                boardEnd();
                if (target != null && !placed) {
                    dispatchDrop(target, payload, finalCount, wasRemove);
                }
            }

            void cancelHoldDragTimer(View v) {
                if (holdDragTimer != null) {
                    cancelDragHold(v, holdDragTimer);
                    holdDragTimer = null;
                }
            }

            /** Tints the hovered drop target through its overlay, which TalkBack never sees. */
            void showHighlight(DropEntry target) {
                clearHighlight();
                if (target == null || target.view.getWidth() <= 0 || target.view.getHeight() <= 0) return;
                String hex = !previewTint.isEmpty() ? previewTint : target.zone.optString("highlightTintHex", "#7AE038");
                int base = removeMode ? Color.rgb(0xE5, 0x39, 0x35) : parseHexColor(hex, Color.rgb(0x7A, 0xE0, 0x38));
                highlight = new ColorDrawable(Color.argb(56, Color.red(base), Color.green(base), Color.blue(base)));
                highlight.setBounds(0, 0, target.view.getWidth(), target.view.getHeight());
                target.view.getOverlay().add(highlight);
                highlightedView = target.view;
            }

            void clearHighlight() {
                if (highlightedView != null && highlight != null) {
                    highlightedView.getOverlay().remove(highlight);
                }
                highlightedView = null;
                highlight = null;
            }

            void resetSwirl() {
                if (!tapMultiply) {
                    count = 1;
                }
                accAngle = 0;
                hasLast = false;
                hasPrevVec = false;
            }

            void syncVisuals(float rawX, float rawY) {
                String label = !previewLabel.isEmpty() ? previewLabel
                        : payload.substring(0, Math.min(4, payload.length())).toUpperCase(java.util.Locale.ROOT);
                String banner = hoveredEntry == null ? "" : spokenName(hoveredEntry.zone.optString("banner", ""));
                updateDragOverlay(rawX, rawY, label, previewTint, count, tapMultiply, swirlEnabled, removeMode, banner);
            }

            void beginDrag(View v, float rawX, float rawY, int pointerCount) {
                if (dragging) return;
                // A new drag settles the last drop first. When that drop was this node, putting it
                // back takes it out of its parent, and Android cancels its touch at once: this
                // listener has then seen ACTION_CANCEL and there is no touch left to drag with.
                settlePlacement();
                if (!downPending) return;
                dragging = true;
                downPending = false;
                cancelActiveHold(false);
                if (v.getParent() != null) {
                    v.getParent().requestDisallowInterceptTouchEvent(true);
                }
                dragActive = true;
                removeMode = multiRemove && pointerCount >= 2;
                count = tapMultiply ? Math.min(swirlMax, Math.max(1, pointerCount)) : 1;
                hoveredId = null;
                hoveredEntry = null;
                accAngle = 0;
                hasLast = false;
                hasPrevVec = false;
                session = new ActiveDrag(tapMultiply, multiRemove, swirlMax, () -> {
                    if (!dragging || !tapMultiply) return;
                    if (count < swirlMax) {
                        count++;
                        v.performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK);
                        syncVisuals((float) lastX, (float) lastY);
                    }
                }, () -> {
                    if (!dragging || !multiRemove || removeMode) return;
                    removeMode = true;
                    showHighlight(hoveredEntry);
                    syncVisuals((float) lastX, (float) lastY);
                });
                activeDrag = session;
                session.source = v;
                session.onCancel = () -> finish(v, false, fingerX, fingerY);
                session.cancelOnSecondFinger = holdDelayMs > 0 && !tapMultiply && !multiRemove;
                lastX = rawX;
                lastY = rawY;
                fingerX = rawX;
                fingerY = rawY;
                if (!extractFromId.isEmpty()) {
                    beginDragExtract(extractFromId);
                }
                v.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
                boardBegin(drag, () -> {
                    if (!dragging) return;
                    track(v, fingerX, fingerY);
                    // Reading the place can end the drag; the puck is not shown again then.
                    if (dragging) syncVisuals(fingerX, fingerY);
                });
                if (!dragging) return;
                syncVisuals(rawX, rawY);
            }

            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                if (!v.isEnabled()) return false;
                float rawX = ev.getRawX();
                float rawY = ev.getRawY();
                switch (ev.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        if (dragActive || scrubActive) return true;
                        cancelHoldDragTimer(v);
                        downRawX = rawX;
                        downRawY = rawY;
                        dragging = false;
                        downPending = true;
                        if (holdDelayMs > 0) {
                            holdDragTimer = new Runnable() {
                                @Override public void run() {
                                    // takeDragHold fails once UP, CANCEL, slop, a rebind or
                                    // clearLayout has cancelled this timer.
                                    if (!takeDragHold(v, this)) return;
                                    holdDragTimer = null;
                                    if (dragActive || scrubActive) return;
                                    beginDrag(v, downRawX, downRawY, 1);
                                }
                            };
                            scheduleDragHold(v, holdDragTimer, clampDragHoldMs(holdDelayMs));
                        } else if (!deferUntilSlop) {
                            beginDrag(v, rawX, rawY, ev.getPointerCount());
                        }
                        return true;
                    case MotionEvent.ACTION_POINTER_DOWN:
                        if (!dragging && downPending && holdDelayMs <= 0 && (tapMultiply || multiRemove)) {
                            beginDrag(v, rawX, rawY, 1);
                        }
                        if (dragging && session != null) {
                            long t = ev.getEventTime();
                            int idx = ev.getActionIndex();
                            if (session.lastPointerDownTime != t || session.lastPointerDownIndex != idx) {
                                session.lastPointerDownTime = t;
                                session.lastPointerDownIndex = idx;
                                if (tapMultiply) {
                                    session.onPointerIncrement.run();
                                }
                                if (multiRemove && ev.getPointerCount() >= 2) {
                                    session.onMultiRemove.run();
                                }
                            }
                        }
                        return true;
                    case MotionEvent.ACTION_MOVE:
                        if (!dragging) {
                            if (!downPending) return false;
                            if (holdDelayMs > 0) {
                                if (Math.hypot(rawX - downRawX, rawY - downRawY) >= dpFloat(DRAG_HOLD_SLOP_DP)) {
                                    cancelHoldDragTimer(v);
                                    downPending = false;
                                    return false;
                                }
                                return true;
                            }
                            if (Math.hypot(rawX - downRawX, rawY - downRawY) >= dragSlopPx) {
                                beginDrag(v, rawX, rawY, ev.getPointerCount());
                            } else {
                                return true;
                            }
                            if (!dragging) return true;
                        }
                        if (v.getParent() != null) {
                            v.getParent().requestDisallowInterceptTouchEvent(true);
                        }
                        if (multiRemove && ev.getPointerCount() >= 2 && !removeMode) {
                            removeMode = true;
                            showHighlight(hoveredEntry);
                        }
                        track(v, rawX, rawY);
                        // A new width under the finger ended the drag in track: nothing is left to show.
                        if (!dragging) return true;
                        String hitId = hoveredId;
                        if (swirlEnabled && !tapMultiply && hitId != null) {
                            if (!hasLast) {
                                lastX = rawX; lastY = rawY; hasLast = true;
                            } else {
                                double vx = rawX - lastX;
                                double vy = rawY - lastY;
                                if (Math.hypot(vx, vy) >= dpFloat(7)) {
                                    lastX = rawX; lastY = rawY;
                                    if (hasPrevVec) {
                                        double dTheta = Math.atan2(prevVx * vy - prevVy * vx, prevVx * vx + prevVy * vy);
                                        if (Math.abs(dTheta) >= 1.8) accAngle *= 0.5;
                                        else if (Math.abs(dTheta) < 0.05) accAngle *= 0.82;
                                        else accAngle += dTheta;
                                        if (Math.abs(accAngle) >= 5.4) {
                                            accAngle = 0;
                                            if (count < swirlMax) {
                                                count++;
                                                v.performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK);
                                            }
                                        }
                                    }
                                    prevVx = vx; prevVy = vy; hasPrevVec = true;
                                }
                            }
                        } else {
                            lastX = rawX;
                            lastY = rawY;
                        }
                        syncVisuals(rawX, rawY);
                        return true;
                    case MotionEvent.ACTION_UP:
                    case MotionEvent.ACTION_CANCEL:
                        finish(v, ev.getActionMasked() == MotionEvent.ACTION_UP, rawX, rawY);
                        return true;
                    default:
                        return true;
                }
            }
        }, multiTap, hold, () -> dragActive));
    }

    /**
     * Adds OnMultiTap to a Draggable or Motion node's touch listener. A second
     * finger that lands before the inner gesture owns the touch sends the inner
     * listener ACTION_CANCEL, which drops its pending tap and hold, and makes
     * the touch a multi-tap candidate. Once a drag or motion pan has started,
     * extra fingers stay with it and no multi-tap fires.
     */
    private View.OnTouchListener withMultiTap(View.OnTouchListener inner, JSONObject multiTap, JSONObject hold,
                                              BooleanSupplier innerOwnsTouch) {
        if (multiTap == null) return inner;
        final int reqTouches = Math.max(2, Math.min(4, multiTap.optInt("touches", 2)));
        final String multiFlashHex = multiTap.optString("flashHex", "");
        // The same slop as the tap and hold listener: OnHold's DragCancelPt, at least 24dp.
        final float slopPx = Math.max(hold != null ? dpFloat(hold.optDouble("dragCancelPt", 20)) : dpFloat(20), dpFloat(24));
        return new View.OnTouchListener() {
            boolean candidate = false;
            boolean movedTooFar = false;
            boolean holdFired = false;
            int maxPointers = 0;
            long downTimeMs = 0L;
            final Map<Integer, float[]> starts = new HashMap<>();

            void record(MotionEvent ev, int idx) {
                if (idx < 0 || idx >= ev.getPointerCount()) return;
                int id = ev.getPointerId(idx);
                if (!starts.containsKey(id)) {
                    starts.put(id, new float[] { ev.getX(idx), ev.getY(idx) });
                }
            }

            void reset() {
                candidate = false;
                movedTooFar = false;
                holdFired = false;
                maxPointers = 0;
                downTimeMs = 0L;
                starts.clear();
            }

            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                long now = monotonicMs();
                int action = ev.getActionMasked();
                if (action == MotionEvent.ACTION_DOWN) {
                    reset();
                    maxPointers = 1;
                    downTimeMs = now;
                    record(ev, 0);
                    return inner.onTouch(v, ev);
                }
                if (!candidate) {
                    if (action != MotionEvent.ACTION_POINTER_DOWN || downTimeMs == 0L
                            || innerOwnsTouch.getAsBoolean() || isGestureActiveOrCoolingDown()) {
                        if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
                            reset();
                        }
                        return inner.onTouch(v, ev);
                    }
                    candidate = true;
                    holdFired = cancelActiveHold(true);
                    MotionEvent cancel = MotionEvent.obtain(ev.getDownTime(), ev.getEventTime(),
                            MotionEvent.ACTION_CANCEL, ev.getX(), ev.getY(), 0);
                    inner.onTouch(v, cancel);
                    cancel.recycle();
                }
                switch (action) {
                    case MotionEvent.ACTION_POINTER_DOWN:
                        maxPointers = Math.max(maxPointers, ev.getPointerCount());
                        record(ev, ev.getActionIndex());
                        return true;
                    case MotionEvent.ACTION_MOVE:
                        for (int i = 0; i < ev.getPointerCount(); i++) {
                            float[] start = starts.get(ev.getPointerId(i));
                            if (start != null && Math.hypot(ev.getX(i) - start[0], ev.getY(i) - start[1]) > slopPx) {
                                movedTooFar = true;
                            }
                        }
                        return true;
                    case MotionEvent.ACTION_UP: {
                        boolean fire = !holdFired && !movedTooFar && maxPointers >= reqTouches
                                && (now - downTimeMs) <= 450L && !isGestureActiveOrCoolingDown();
                        reset();
                        if (fire) {
                            showPressFlash(v, multiFlashHex);
                            v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                            fireAction(multiTap);
                        }
                        return true;
                    }
                    case MotionEvent.ACTION_CANCEL:
                        reset();
                        return true;
                    default:
                        return true;
                }
            }
        };
    }

    /** Sends a drop with the values the finger path and TalkBack actions share. */
    private void dispatchDrop(DropEntry target, String payload, int count, boolean remove) {
        if (target == null || target.disabled || onAction == null) return;
        String act = target.zone.optString("action", "");
        if (act.isEmpty()) return;
        Map<String, String> vals = decodeValues(target.zone.optJSONObject("values"));
        vals.put("dragPayload", payload);
        vals.put("dropTarget", target.id);
        vals.put("count", String.valueOf(remove ? -count : count));
        vals.put("remove", remove ? "true" : "false");
        onAction.accept(act, vals);
    }

    /** Hit-tests enabled drop targets, skipping the source's ExcludeTargetID. */
    private DropEntry findDropZone(float rawX, float rawY, String excludeId) {
        float[] bounds = new float[4];
        for (int i = dropZones.size() - 1; i >= 0; i--) {
            DropEntry entry = dropZones.get(i);
            if (entry.disabled || (!excludeId.isEmpty() && excludeId.equals(entry.id))) continue;
            if (!viewScreenRect(entry.view, bounds)) continue;
            if (rawX >= bounds[0] && rawX <= bounds[2]
                    && rawY >= bounds[1] && rawY <= bounds[3]) {
                return entry;
            }
        }
        return null;
    }

    /** Computes a view's axis-aligned screen bounding box [left, top, right, bottom], handling rotated views. */
    private boolean viewScreenRect(View v, float[] out) {
        if (v == null || v.getWidth() <= 0 || v.getHeight() <= 0) return false;
        float w = v.getWidth();
        float h = v.getHeight();
        float[] pts = new float[] { 0f, 0f, w, 0f, 0f, h, w, h };
        View cur = v;
        android.graphics.Matrix m = new android.graphics.Matrix();
        while (cur != null) {
            m.set(cur.getMatrix());
            m.mapPoints(pts);
            android.view.ViewParent parent = cur.getParent();
            if (!(parent instanceof View)) {
                int[] loc = new int[2];
                cur.getLocationOnScreen(loc);
                for (int i = 0; i < pts.length; i += 2) {
                    pts[i] += loc[0];
                    pts[i + 1] += loc[1];
                }
                break;
            }
            View pv = (View) parent;
            float dx = cur.getLeft() - pv.getScrollX();
            float dy = cur.getTop() - pv.getScrollY();
            for (int i = 0; i < pts.length; i += 2) {
                pts[i] += dx;
                pts[i + 1] += dy;
            }
            if (pv == root) {
                int[] loc = new int[2];
                root.getLocationOnScreen(loc);
                for (int i = 0; i < pts.length; i += 2) {
                    pts[i] += loc[0];
                    pts[i + 1] += loc[1];
                }
                break;
            }
            cur = pv;
        }
        float minX = Math.min(Math.min(pts[0], pts[2]), Math.min(pts[4], pts[6]));
        float maxX = Math.max(Math.max(pts[0], pts[2]), Math.max(pts[4], pts[6]));
        float minY = Math.min(Math.min(pts[1], pts[3]), Math.min(pts[5], pts[7]));
        float maxY = Math.max(Math.max(pts[1], pts[3]), Math.max(pts[5], pts[7]));
        out[0] = minX;
        out[1] = minY;
        out[2] = maxX;
        out[3] = maxY;
        return true;
    }

    private static float totalViewRotationDeg(View v) {
        float deg = 0f;
        View cur = v;
        while (cur != null) {
            deg += cur.getRotation();
            android.view.ViewParent parent = cur.getParent();
            cur = parent instanceof View ? (View) parent : null;
        }
        return deg;
    }

    // MARK: - Board drags: a place among items, edge scrolling, moving without dragging

    /** A dropped node shown in its new place while its action runs. */
    private static final class PendingPlacement {
        final View view;
        final ViewGroup from;
        final int index;
        final ViewGroup.LayoutParams params;
        /** The node's own opacity, which a fade back in ends at. */
        final float alpha;
        PendingPlacement(View view, ViewGroup from, int index, ViewGroup.LayoutParams params, float alpha) {
            this.view = view;
            this.from = from;
            this.index = index;
            this.params = params;
            this.alpha = alpha;
        }
    }

    private PendingPlacement pendingPlacement = null;
    /** The placement whose action is being handed to the host right now. */
    private PendingPlacement dispatchingPlacement = null;
    /** A node fading back in after a refused move, and the opacity it fades to. */
    private View fadingBack = null;
    private float fadingBackAlpha = 1f;
    private View dropLineView = null;
    private Runnable boardEdgeTick = null;
    private Runnable boardRetrack = null;
    private float boardX = 0f, boardY = 0f;
    private int boardRootWidth = 0;
    /** While a drag is held: a call, the home gesture, a dialog or another app takes the window's focus. */
    private android.view.ViewTreeObserver.OnWindowFocusChangeListener boardFocusWatch = null;
    /** The node picked up with its Move action, waiting for a Drop before or Drop after. */
    private MountedNode pickedUp = null;

    private static JSONObject positionsOf(DropEntry target) {
        return target == null ? null : target.zone.optJSONObject("positions");
    }

    /** The node whose children are the items: the target, or its ContainerID node. */
    private MountedNode positionContainer(DropEntry target, JSONObject positions) {
        String id = positions.optString("containerId", "");
        return mountedById.get(id.isEmpty() ? target.id : id);
    }

    /** The items of a positional target: children with an ID and a drag source. */
    private static List<MountedNode> positionItems(MountedNode container) {
        List<MountedNode> items = new ArrayList<>();
        for (MountedNode child : container.children) {
            JSONObject g = child.node.optJSONObject("gestures");
            if (!child.node.optString("id", "").isEmpty() && g != null && g.optJSONObject("draggable") != null) {
                items.add(child);
            }
        }
        return items;
    }

    private MountedNode mountedFor(View view) {
        for (MountedNode m : mountedById.values()) {
            if (m.view == view || m.contentView() == view) return m;
        }
        return null;
    }

    /** The place source takes in target: under the finger, or at index (negative for the end). */
    private DragBoard.Slot slotFor(DropEntry target, View source, float rawX, float rawY, int index, boolean atPoint) {
        JSONObject positions = positionsOf(target);
        MountedNode container = positions == null ? null : positionContainer(target, positions);
        if (container == null) return null;
        List<MountedNode> items = positionItems(container);
        MountedNode dragged = mountedFor(source);
        String dragId = dragged == null ? "" : dragged.node.optString("id", "");
        List<String> ids = new ArrayList<>();
        for (MountedNode item : items) ids.add(item.node.optString("id", ""));
        if (atPoint) {
            boolean horizontal = "horizontal".equals(positions.optString("axis", ""));
            List<MountedNode> others = new ArrayList<>();
            for (MountedNode item : items) if (item != dragged) others.add(item);
            float[] starts = new float[others.size()];
            float[] ends = new float[others.size()];
            float[] bounds = new float[4];
            for (int i = 0; i < others.size(); i++) {
                if (viewScreenRect(others.get(i).view, bounds)) {
                    starts[i] = horizontal ? bounds[0] : bounds[1];
                    ends[i] = horizontal ? bounds[2] : bounds[3];
                } else if (i > 0) {
                    starts[i] = ends[i - 1];
                    ends[i] = ends[i - 1];
                }
            }
            boolean reversed = horizontal && container.contentView().getLayoutDirection() == View.LAYOUT_DIRECTION_RTL;
            index = DragBoard.indexAt(starts, ends, horizontal ? rawX : rawY, reversed);
        }
        return DragBoard.slot(ids, dragId, index);
    }

    /** Draws the insertion line in the gap the dropped node would open. TalkBack never sees it. */
    private void showDropLine(DropEntry target, DragBoard.Slot slot, String tintHex) {
        JSONObject positions = positionsOf(target);
        MountedNode container = positions == null || slot == null || slot.same ? null : positionContainer(target, positions);
        float[] box = new float[4];
        if (container == null || !viewScreenRect(container.contentView(), box)) {
            hideDropLine();
            return;
        }
        MountedNode beforeNode = slot.before.isEmpty() ? null : mountedById.get(slot.before);
        MountedNode afterNode = slot.after.isEmpty() ? null : mountedById.get(slot.after);
        float[] before = new float[4];
        float[] after = new float[4];
        boolean hasBefore = beforeNode != null && viewScreenRect(beforeNode.view, before);
        boolean hasAfter = afterNode != null && viewScreenRect(afterNode.view, after);
        boolean horizontal = "horizontal".equals(positions.optString("axis", ""));
        float thick = dpFloat(3);
        float gap = dpFloat(8);
        float inset = dpFloat(4);
        float left, top, width, height;
        if (horizontal) {
            boolean rtl = container.contentView().getLayoutDirection() == View.LAYOUT_DIRECTION_RTL;
            float sign = rtl ? -1f : 1f;
            float beforeLead = rtl ? before[2] : before[0];
            float afterTrail = rtl ? after[0] : after[2];
            float x = hasBefore && hasAfter ? (afterTrail + beforeLead) * 0.5f
                    : hasBefore ? beforeLead - sign * gap * 0.5f
                    : hasAfter ? afterTrail + sign * gap * 0.5f
                    : (rtl ? box[2] - thick : box[0] + thick);
            left = x - thick * 0.5f;
            top = box[1] + inset;
            width = thick;
            height = Math.max(dpFloat(8), box[3] - box[1] - inset * 2f);
        } else {
            float y = hasBefore && hasAfter ? (after[3] + before[1]) * 0.5f
                    : hasBefore ? before[1] - gap * 0.5f
                    : hasAfter ? after[3] + gap * 0.5f
                    : box[1] + thick;
            left = box[0] + inset;
            top = y - thick * 0.5f;
            width = Math.max(dpFloat(8), box[2] - box[0] - inset * 2f);
            height = thick;
        }
        if (dropLineView == null) {
            dropLineView = new View(context);
            dropLineView.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            dropLineView.setElevation(dpFloat(11));
            root.addView(dropLineView, new FrameLayout.LayoutParams(1, 1));
        }
        String hex = positions.optString("indicatorHex", "");
        if (hex.isEmpty()) hex = tintHex;
        GradientDrawable fill = new GradientDrawable();
        fill.setColor(parseHexColor(hex, Color.rgb(0x2F, 0x6F, 0xED)));
        fill.setCornerRadius(thick * 0.5f);
        dropLineView.setBackground(fill);
        ViewGroup.LayoutParams lp = dropLineView.getLayoutParams();
        lp.width = Math.max(1, Math.round(width));
        lp.height = Math.max(1, Math.round(height));
        dropLineView.setLayoutParams(lp);
        int[] origin = new int[2];
        root.getLocationOnScreen(origin);
        dropLineView.setX(left - origin[0]);
        dropLineView.setY(top - origin[1]);
        dropLineView.bringToFront();
    }

    private void hideDropLine() {
        if (dropLineView != null && dropLineView.getParent() instanceof ViewGroup) {
            ((ViewGroup) dropLineView.getParent()).removeView(dropLineView);
        }
        dropLineView = null;
    }

    /** Starts the board side of a drag: a new drag settles the last drop's placement first. */
    private void boardBegin(JSONObject drag, Runnable retrack) {
        restorePendingPlacement(false);
        boardRetrack = retrack;
        boardRootWidth = root.getWidth();
        if (boardFocusWatch == null) {
            boardFocusWatch = hasFocus -> { if (!hasFocus) cancelDrag(); };
            root.getViewTreeObserver().addOnWindowFocusChangeListener(boardFocusWatch);
        }
        if (drag.optBoolean("edgeScroll", false)) startEdgeScroll();
    }

    /** Follows the finger: the place among the hovered target's items and its line. */
    private void boardTrack(View source, DropEntry hit, float rawX, float rawY) {
        boardX = rawX;
        boardY = rawY;
        if (root.getWidth() != boardRootWidth) {
            // A rotation or a resize moved everything under the finger.
            cancelDrag();
            return;
        }
        DragBoard.Slot slot = hit == null ? null : slotFor(hit, source, rawX, rawY, -1, true);
        showDropLine(hit, slot, hit == null ? "" : hit.zone.optString("highlightTintHex", ""));
    }

    /** Drops at the place under the finger. False leaves a plain target to the plain drop. */
    private boolean boardDrop(View source, DropEntry target, String payload, boolean remove, float rawX, float rawY) {
        DragBoard.Slot slot = remove ? null : slotFor(target, source, rawX, rawY, -1, true);
        if (slot == null) return false;
        commitPositional(target, source, payload, slot);
        return true;
    }

    private void boardEnd() {
        stopEdgeScroll();
        hideDropLine();
        if (boardFocusWatch != null) {
            android.view.ViewTreeObserver observer = root.getViewTreeObserver();
            if (observer.isAlive()) observer.removeOnWindowFocusChangeListener(boardFocusWatch);
            boardFocusWatch = null;
        }
        boardRetrack = null;
    }

    /**
     * Sends a drop at a place, with dropBefore and dropAfter, and shows the node there
     * while the action runs. The next tree from Go decides where the node is; a
     * rejected action puts it back. The same place sends nothing.
     */
    private void commitPositional(DropEntry target, View source, String payload, DragBoard.Slot slot) {
        if (slot.same || target.disabled || onAction == null) return;
        String act = target.zone.optString("action", "");
        if (act.isEmpty()) return;
        Map<String, String> vals = decodeValues(target.zone.optJSONObject("values"));
        vals.put("dragPayload", payload);
        vals.put("dropTarget", target.id);
        vals.put("count", "1");
        vals.put("remove", "false");
        vals.put("dropBefore", slot.before);
        vals.put("dropAfter", slot.after);
        placeOptimistically(target, source, slot);
        dispatchingPlacement = pendingPlacement;
        try {
            onAction.accept(act, vals);
        } finally {
            dispatchingPlacement = null;
        }
    }

    private void placeOptimistically(DropEntry target, View source, DragBoard.Slot slot) {
        restorePendingPlacement(false);
        JSONObject positions = positionsOf(target);
        MountedNode container = positions == null ? null : positionContainer(target, positions);
        MountedNode dragged = mountedFor(source);
        if (container == null || dragged == null || !(dragged.view.getParent() instanceof ViewGroup)) return;
        View card = dragged.view;
        MountedNode before = slot.before.isEmpty() ? null : mountedById.get(slot.before);
        MountedNode after = slot.after.isEmpty() ? null : mountedById.get(slot.after);
        ViewGroup group;
        int at;
        if (before != null && before.view.getParent() instanceof ViewGroup) {
            group = (ViewGroup) before.view.getParent();
            at = group.indexOfChild(before.view);
        } else if (after != null && after.view.getParent() instanceof ViewGroup) {
            group = (ViewGroup) after.view.getParent();
            at = group.indexOfChild(after.view) + 1;
        } else {
            View content = "scroll".equals(container.kind) && container.container != null ? container.container : container.contentView();
            if (!(content instanceof LinearLayout)) return;
            group = (ViewGroup) content;
            at = group.getChildCount();
        }
        ViewGroup from = (ViewGroup) card.getParent();
        if (from.getClass() != group.getClass()) return;
        int index = from.indexOfChild(card);
        if (from == group && index < at) at--;
        ViewGroup.LayoutParams params = card.getLayoutParams();
        float alpha = card.getAlpha();
        if (card == fadingBack) {
            // Still fading in from the last refused move: its own opacity is where that fade ends.
            card.animate().cancel();
            alpha = fadingBackAlpha;
            card.setAlpha(alpha);
            fadingBack = null;
        }
        from.removeView(card);
        group.addView(card, Math.max(0, Math.min(at, group.getChildCount())), params);
        pendingPlacement = new PendingPlacement(card, from, index, params, alpha);
    }

    /** Whether view is, or is inside, a node shown early in a dropped place. It may go back, so it marks no reading place. */
    private boolean shownEarly(View view) {
        View placed = pendingPlacement == null ? null : pendingPlacement.view;
        View at = view;
        while (placed != null && at != null && at != placed) {
            at = at.getParent() instanceof View ? (View) at.getParent() : null;
        }
        return placed != null && at == placed;
    }

    /** Puts an optimistically placed node back where the mounted tree has it. */
    private void restorePendingPlacement(boolean animate) {
        PendingPlacement placed = pendingPlacement;
        pendingPlacement = null;
        if (placed == null || !(placed.view.getParent() instanceof ViewGroup)) return;
        ((ViewGroup) placed.view.getParent()).removeView(placed.view);
        placed.from.addView(placed.view, Math.max(0, Math.min(placed.index, placed.from.getChildCount())), placed.params);
        if (animate && !isReducedMotion()) {
            // It fades in to the opacity it had before the move, which may be less than full.
            fadingBack = placed.view;
            fadingBackAlpha = placed.alpha;
            placed.view.setAlpha(placed.alpha * 0.35f);
            placed.view.animate().alpha(placed.alpha).setDuration(180)
                    .withEndAction(() -> { if (fadingBack == placed.view) fadingBack = null; }).start();
        }
    }

    /** The host calls this when a view action was refused or failed: a dropped node goes back. */
    void actionRejected() {
        restorePendingPlacement(true);
    }

    /**
     * While a positional drop hands its action to the host: what stands for the placement it
     * showed. The host keeps it with the action and passes it to placementRejected. Null for
     * any other action.
     */
    Object dispatchedPlacement() {
        return dispatchingPlacement;
    }

    /**
     * The action of this placement was refused, failed, or was discarded before Go saw it.
     * The node goes back unless a later drop or a new tree has replaced the placement.
     */
    void placementRejected(Object placement) {
        if (placement != null && placement == pendingPlacement) restorePendingPlacement(true);
    }

    /** Go's tree stands as it is: a node still shown where it was dropped goes back to its place in it. */
    void settlePlacement() {
        restorePendingPlacement(false);
    }

    /** Ends a drag in progress without a drop: the app left the foreground, rotated or navigated. */
    void cancelDrag() {
        ActiveDrag drag = activeDrag;
        if (drag != null && drag.onCancel != null) drag.onCancel.run();
        boardEnd();
    }

    /** After the tree changed under a held drag: end it if its source left, else read the place again. */
    private void reviewDragAfterReconcile() {
        ActiveDrag drag = activeDrag;
        if (drag == null) return;
        if (drag.source == null || !drag.source.isAttachedToWindow() || !drag.source.isEnabled()) {
            cancelDrag();
        } else if (boardRetrack != null) {
            boardRetrack.run();
        }
    }

    private void startEdgeScroll() {
        if (boardEdgeTick != null) return;
        boardEdgeTick = new Runnable() {
            long last = 0L;
            @Override public void run() {
                if (boardEdgeTick != this) return;
                long now = android.os.SystemClock.uptimeMillis();
                float dt = last == 0L ? 0.016f : Math.min(0.05f, Math.max(0f, (now - last) / 1000f));
                last = now;
                if (edgeScrollStep(dt) && boardRetrack != null) boardRetrack.run();
                if (boardEdgeTick == this) root.postOnAnimation(this);
            }
        };
        root.postOnAnimation(boardEdgeTick);
    }

    private void stopEdgeScroll() {
        if (boardEdgeTick != null) root.removeCallbacks(boardEdgeTick);
        boardEdgeTick = null;
    }

    /** The scroll areas a held drag can drive, innermost first: the tree's own and the screen's. */
    private List<View> edgeScrollAreas() {
        List<View> areas = new ArrayList<>(scrollViewsById.values());
        for (android.view.ViewParent up = root.getParent(); up instanceof View; up = up.getParent()) {
            if (up instanceof ScrollView || up instanceof HorizontalScrollView) areas.add((View) up);
        }
        final Map<View, Integer> depth = new HashMap<>();
        for (View area : areas) {
            int d = 0;
            for (android.view.ViewParent up = area.getParent(); up instanceof View; up = up.getParent()) d++;
            depth.put(area, d);
        }
        java.util.Collections.sort(areas, (a, b) -> depth.get(b) - depth.get(a));
        return areas;
    }

    /**
     * One frame of edge scrolling. On each axis the innermost area the finger is at the
     * edge of, and that can still move that way, scrolls; at its end an outer one takes over.
     */
    private boolean edgeScrollStep(float dt) {
        int[] window = new int[2];
        View rootView = root.getRootView();
        rootView.getLocationOnScreen(window);
        float[] screen = new float[] { window[0], window[1], window[0] + rootView.getWidth(), window[1] + rootView.getHeight() };
        boolean moved = false;
        float[] box = new float[4];
        List<View> areas = edgeScrollAreas();
        for (int axis = 0; axis < 2; axis++) {
            for (View area : areas) {
                if ((axis == 0) != (area instanceof HorizontalScrollView) || !viewScreenRect(area, box)) continue;
                float lo = Math.max(axis == 0 ? box[0] : box[1], axis == 0 ? screen[0] : screen[1]);
                float hi = Math.min(axis == 0 ? box[2] : box[3], axis == 0 ? screen[2] : screen[3]);
                float cross = axis == 0 ? boardY : boardX;
                if (cross < (axis == 0 ? box[1] : box[0]) || cross > (axis == 0 ? box[3] : box[2])) continue;
                float velocity = DragBoard.edgeVelocity(axis == 0 ? boardX : boardY, lo, hi,
                        dpFloat(DragBoard.EDGE_ZONE_DP), dpFloat(DragBoard.EDGE_SPEED_DP));
                if (velocity == 0f) continue;
                int direction = velocity > 0f ? 1 : -1;
                if (!(axis == 0 ? area.canScrollHorizontally(direction) : area.canScrollVertically(direction))) continue;
                int step = Math.round(velocity * dt);
                if (step == 0) step = direction;
                area.scrollBy(axis == 0 ? step : 0, axis == 0 ? 0 : step);
                moved = true;
                break;
            }
        }
        return moved;
    }

    private boolean hasPositionalTarget() {
        for (DropEntry dz : dropZones) {
            if (!dz.disabled && positionsOf(dz) != null) return true;
        }
        return false;
    }

    /** TalkBack reads a node's actions again after the picked-up node changes. */
    private void refreshAccessibilityActions() {
        root.sendAccessibilityEvent(android.view.accessibility.AccessibilityEvent.TYPE_WINDOW_CONTENT_CHANGED);
    }

    /**
     * Moving without dragging: a drag source offers "Move" (its MoveLabel) while a
     * positional target exists. Once a node is picked up, every other item of a
     * positional target offers "Drop before" and "Drop after" (the target's labels),
     * and the picked-up node offers the way back.
     */
    private void appendMoveActions(MountedNode m, JSONObject g, List<NodeAction> out) {
        JSONObject drag = g.optJSONObject("draggable");
        if (drag != null && hasPositionalTarget()) {
            final boolean picked = pickedUp == m;
            String label = spokenName(drag.optString(picked ? "cancelLabel" : "moveLabel", ""));
            if (label.isEmpty()) label = picked ? "Cancel move" : "Move";
            out.add(new NodeAction(label, () -> {
                pickedUp = picked ? null : m;
                String hint = spokenName(drag.optString("moveHint", ""));
                if (!picked && !hint.isEmpty()) root.announceForAccessibility(hint);
                refreshAccessibilityActions();
            }));
        }
        MountedNode source = pickedUp;
        if (source == null || source == m || source.actionsDisabled
                || mountedById.get(source.node.optString("id", "")) != source) return;
        JSONObject sourceGestures = source.node.optJSONObject("gestures");
        JSONObject sourceDrag = sourceGestures == null ? null : sourceGestures.optJSONObject("draggable");
        if (sourceDrag == null) return;
        String excludeId = sourceDrag.optString("excludeTargetId", "");
        for (DropEntry dz : dropZones) {
            JSONObject positions = positionsOf(dz);
            if (positions == null || dz.disabled || (!excludeId.isEmpty() && excludeId.equals(dz.id))) continue;
            MountedNode container = positionContainer(dz, positions);
            if (container == null || !positionItems(container).contains(m)) continue;
            String before = spokenName(positions.optString("beforeLabel", ""));
            String after = spokenName(positions.optString("afterLabel", ""));
            final DropEntry target = dz;
            out.add(new NodeAction(before.isEmpty() ? "Drop before" : before, () -> dropPicked(target, m, false)));
            out.add(new NodeAction(after.isEmpty() ? "Drop after" : after, () -> dropPicked(target, m, true)));
            return;
        }
    }

    private void dropPicked(DropEntry target, MountedNode beside, boolean after) {
        MountedNode source = pickedUp;
        pickedUp = null;
        JSONObject positions = positionsOf(target);
        MountedNode container = positions == null ? null : positionContainer(target, positions);
        if (source == null || container == null || source.actionsDisabled
                || mountedById.get(source.node.optString("id", "")) != source) return;
        JSONObject gestures = source.node.optJSONObject("gestures");
        JSONObject drag = gestures == null ? null : gestures.optJSONObject("draggable");
        if (drag == null) return;
        List<String> ids = new ArrayList<>();
        int place = -1;
        for (MountedNode item : positionItems(container)) {
            ids.add(item.node.optString("id", ""));
            if (item == source) continue;
            if (item == beside) place = ids.size() - 1 - (ids.contains(source.node.optString("id", "")) ? 1 : 0);
        }
        if (place < 0) return;
        DragBoard.Slot slot = DragBoard.slot(ids, source.node.optString("id", ""), place + (after ? 1 : 0));
        commitPositional(target, source.view, drag.optString("payload", ""), slot);
        refreshAccessibilityActions();
    }

    /** "Drop on" a positional target is a drop at its end; on a plain target it is the plain drop. */
    private void dropFromAction(MountedNode m, DropEntry target, String payload) {
        pickedUp = null;
        DragBoard.Slot slot = slotFor(target, m.view, 0f, 0f, -1, false);
        if (slot == null) {
            dispatchDrop(target, payload, 1, false);
            return;
        }
        commitPositional(target, m.view, payload, slot);
    }

    /** Routes extra finger touchdowns anywhere on the view tree to an active TapMultiply / MultiTouchRemove drag. */
    private boolean handleDragPointerEvent(MotionEvent ev) {
        ActiveDrag drag = activeDrag;
        if (!dragActive || drag == null) return false;
        if (ev.getActionMasked() == MotionEvent.ACTION_POINTER_DOWN) {
            long t = ev.getEventTime();
            int idx = ev.getActionIndex();
            if (drag.lastPointerDownTime != t || drag.lastPointerDownIndex != idx) {
                drag.lastPointerDownTime = t;
                drag.lastPointerDownIndex = idx;
                if (drag.cancelOnSecondFinger && drag.onCancel != null) {
                    drag.onCancel.run();
                    return true;
                }
                if (drag.tapMultiply && drag.onPointerIncrement != null) {
                    drag.onPointerIncrement.run();
                }
                if (drag.multiRemove && ev.getPointerCount() >= 2 && drag.onMultiRemove != null) {
                    drag.onMultiRemove.run();
                }
            }
            return true;
        }
        return false;
    }

    /**
     * Tracks 1-to-4 finger swipes across the view tree so container swipe gestures
     * (such as a two-finger swipe across a card with interactive child zones) work
     * cleanly and suppress stray child taps on lift.
     */
    private boolean handleRootSwipeEvent(MotionEvent ev) {
        if (swipeEntries.isEmpty()) return false;
        int action = ev.getActionMasked();
        int[] rootLoc = new int[2];
        root.getLocationOnScreen(rootLoc);
        switch (action) {
            case MotionEvent.ACTION_DOWN:
                swipePointers.clear();
                swipeMaxPointers = 1;
                swipeFiredForStream = false;
                if (ev.getPointerCount() > 0) {
                    float rx = rootLoc[0] + ev.getX(0);
                    float ry = rootLoc[1] + ev.getY(0);
                    swipePointers.put(ev.getPointerId(0), new float[] { rx, ry, rx, ry });
                }
                return false;
            case MotionEvent.ACTION_POINTER_DOWN: {
                int idx = ev.getActionIndex();
                int id = ev.getPointerId(idx);
                float rx = rootLoc[0] + ev.getX(idx);
                float ry = rootLoc[1] + ev.getY(idx);
                swipePointers.put(id, new float[] { rx, ry, rx, ry });
                swipeMaxPointers = Math.max(swipeMaxPointers, ev.getPointerCount());
                return false;
            }
            case MotionEvent.ACTION_MOVE:
            case MotionEvent.ACTION_POINTER_UP:
            case MotionEvent.ACTION_UP: {
                for (int i = 0; i < ev.getPointerCount(); i++) {
                    float[] pt = swipePointers.get(ev.getPointerId(i));
                    if (pt != null) {
                        pt[2] = rootLoc[0] + ev.getX(i);
                        pt[3] = rootLoc[1] + ev.getY(i);
                    }
                }
                boolean fired = false;
                if (!swipeFiredForStream && !dragActive && !scrubActive && !isGestureActiveOrCoolingDown()) {
                    fired = tryFireSwipe();
                }
                if (action == MotionEvent.ACTION_UP) {
                    swipePointers.clear();
                    swipeMaxPointers = 0;
                    swipeFiredForStream = false;
                }
                return fired;
            }
            case MotionEvent.ACTION_CANCEL:
                swipePointers.clear();
                swipeMaxPointers = 0;
                swipeFiredForStream = false;
                return false;
            default:
                return false;
        }
    }

    /** Whether the current pointer stream started inside at least one enabled swipe target. */
    private boolean hasActiveSwipeCandidate() {
        if (swipePointers.isEmpty() || swipeEntries.isEmpty()) return false;
        float[] bounds = new float[4];
        for (int i = swipeEntries.size() - 1; i >= 0; i--) {
            SwipeEntry entry = swipeEntries.get(i);
            if (entry.disabled || entry.mounted.actionsDisabled) continue;
            if (!viewScreenRect(entry.view, bounds)) continue;
            boolean allInside = true;
            for (float[] pt : swipePointers.values()) {
                if (pt[0] < bounds[0] || pt[0] > bounds[2] || pt[1] < bounds[1] || pt[1] > bounds[3]) {
                    allInside = false;
                    break;
                }
            }
            if (allInside) return true;
        }
        return false;
    }

    private boolean tryFireSwipe() {
        if (swipePointers.isEmpty()) return false;
        float minDist = dpFloat(36);
        float sumDx = 0f, sumDy = 0f;
        int n = swipePointers.size();
        for (float[] pt : swipePointers.values()) {
            sumDx += (pt[2] - pt[0]);
            sumDy += (pt[3] - pt[1]);
        }
        float avgDx = sumDx / n;
        float avgDy = sumDy / n;
        if (Math.hypot(avgDx, avgDy) < minDist) return false;
        float[] bounds = new float[4];
        for (int i = swipeEntries.size() - 1; i >= 0; i--) {
            SwipeEntry entry = swipeEntries.get(i);
            if (entry.disabled || entry.mounted.actionsDisabled) continue;
            int reqTouches = Math.max(1, Math.min(4, entry.swipe.optInt("touches", 1)));
            if (swipeMaxPointers != reqTouches) continue;
            if (!viewScreenRect(entry.view, bounds)) continue;
            boolean allInside = true;
            for (float[] pt : swipePointers.values()) {
                if (pt[0] < bounds[0] || pt[0] > bounds[2] || pt[1] < bounds[1] || pt[1] > bounds[3]) {
                    allInside = false;
                    break;
                }
            }
            if (!allInside) continue;
            double rad = Math.toRadians(-totalViewRotationDeg(entry.view));
            double cos = Math.cos(rad);
            double sin = Math.sin(rad);
            double localDx = avgDx * cos - avgDy * sin;
            double localDy = avgDx * sin + avgDy * cos;
            String dir = entry.swipe.optString("direction", "");
            if (!matchesSwipeDirection(dir, localDx, localDy, minDist)) continue;
            swipeFiredForStream = true;
            lastSwipeEndMs = monotonicMs();
            cancelActiveHold(true);
            String haptic = entry.swipe.optString("haptic", "");
            if (!haptic.isEmpty()) {
                entry.view.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
            }
            fireAction(entry.swipe);
            return true;
        }
        return false;
    }

    static boolean matchesSwipeDirection(String direction, double dx, double dy, double minDist) {
        double ax = Math.abs(dx);
        double ay = Math.abs(dy);
        if (Math.hypot(dx, dy) < minDist) return false;
        if (direction == null || direction.isEmpty() || "any".equals(direction)) {
            return true;
        }
        switch (direction) {
            case "up": return dy <= -minDist && ay >= ax * 0.7;
            case "down": return dy >= minDist && ay >= ax * 0.7;
            case "left": return dx <= -minDist && ax >= ay * 0.7;
            case "right": return dx >= minDist && ax >= ay * 0.7;
            case "horizontal": return ax >= minDist && ax >= ay * 0.7;
            case "vertical": return ay >= minDist && ay >= ax * 0.7;
            default: return true;
        }
    }

    /** Only plain FrameLayouts (ZStack, Box, ViewTree root) can overlay a child without affecting stack/scroll layout. */
    private static boolean isOverlayCapableHost(View v) {
        return v instanceof FrameLayout
                && !(v instanceof ScrollView)
                && !(v instanceof HorizontalScrollView)
                && !(v instanceof SidewaysRotateFrame);
    }

    /** Returns view when roomy enough and overlay-capable for the vertical scrub gauge, or walks up to a roomy FrameLayout ancestor. */
    private ViewGroup resolveScrubOverlayHost(View view) {
        if (isOverlayCapableHost(view) && view.getWidth() >= dp(120) && view.getHeight() >= dp(120)) {
            return (ViewGroup) view;
        }
        android.view.ViewParent p = view.getParent();
        while (p instanceof ViewGroup) {
            ViewGroup vg = (ViewGroup) p;
            if (vg == root) return root;
            if (isOverlayCapableHost(vg) && vg.getWidth() >= dp(140) && vg.getHeight() >= dp(140)) {
                return vg;
            }
            p = vg.getParent();
        }
        return root;
    }

    private float resolveScrubHalfSpan(View view) {
        ViewGroup host = resolveScrubOverlayHost(view);
        int h = host != null && host.getHeight() > 0 ? host.getHeight() : view.getHeight();
        return Math.max(dpFloat(56), Math.min(h * 0.44f, dpFloat(150)));
    }

    private static final class ScrubGaugeOverlay extends FrameLayout {
        final View track;
        final View fill;
        final View thumb;
        final TextView valueLabel;
        final TextView deltaLabel;
        final TextView speedLabel;
        final LinearLayout readoutPill;
        final int accentColor;
        final float density;
        float norm = 0f;

        ScrubGaugeOverlay(Context context, int accentColor) {
            super(context);
            this.accentColor = accentColor;
            this.density = context.getResources().getDisplayMetrics().density;
            setClickable(false);
            setFocusable(false);
            setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS);
            setBackgroundColor(Color.argb(88, 6, 8, 14));

            track = new View(context);
            GradientDrawable trackBg = new GradientDrawable();
            trackBg.setCornerRadius(d(6));
            trackBg.setColor(Color.argb(190, 18, 22, 34));
            trackBg.setStroke(Math.max(1, (int) d(1)), Color.argb(90, 255, 255, 255));
            track.setBackground(trackBg);
            addView(track);

            fill = new View(context);
            GradientDrawable fillBg = new GradientDrawable();
            fillBg.setCornerRadius(d(5));
            fillBg.setColor(accentColor);
            fill.setBackground(fillBg);
            addView(fill);

            thumb = new View(context);
            GradientDrawable thumbBg = new GradientDrawable();
            thumbBg.setShape(GradientDrawable.OVAL);
            thumbBg.setColor(Color.WHITE);
            thumbBg.setStroke(Math.max(2, (int) d(2.5f)), accentColor);
            thumb.setBackground(thumbBg);
            thumb.setElevation(d(4));
            addView(thumb);

            readoutPill = new LinearLayout(context);
            readoutPill.setOrientation(LinearLayout.VERTICAL);
            readoutPill.setGravity(Gravity.CENTER);
            int padH = (int) d(14);
            int padV = (int) d(8);
            readoutPill.setPadding(padH, padV, padH, padV);
            GradientDrawable pillBg = new GradientDrawable();
            pillBg.setCornerRadius(d(14));
            pillBg.setColor(Color.argb(232, 14, 17, 26));
            pillBg.setStroke(Math.max(1, (int) d(1.5f)), accentColor);
            readoutPill.setBackground(pillBg);
            readoutPill.setElevation(d(6));

            valueLabel = new TextView(context);
            valueLabel.setTextColor(Color.WHITE);
            valueLabel.setTextSize(TypedValue.COMPLEX_UNIT_SP, 26f);
            valueLabel.setTypeface(Typeface.DEFAULT_BOLD);
            valueLabel.setGravity(Gravity.CENTER);
            readoutPill.addView(valueLabel);

            deltaLabel = new TextView(context);
            deltaLabel.setTextColor(accentColor);
            deltaLabel.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f);
            deltaLabel.setTypeface(Typeface.DEFAULT_BOLD);
            deltaLabel.setGravity(Gravity.CENTER);
            readoutPill.addView(deltaLabel);

            speedLabel = new TextView(context);
            speedLabel.setTextColor(Color.argb(200, 210, 218, 232));
            speedLabel.setTextSize(TypedValue.COMPLEX_UNIT_SP, 10f);
            speedLabel.setTypeface(Typeface.DEFAULT_BOLD);
            speedLabel.setGravity(Gravity.CENTER);
            readoutPill.addView(speedLabel);

            addView(readoutPill, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER));
        }

        private float d(float dpVal) {
            return dpVal * (density > 0f ? density : 1f);
        }

        void update(int value, int delta, float nextNorm, String speedText) {
            norm = Math.max(-1f, Math.min(1f, nextNorm));
            valueLabel.setText(String.valueOf(value));
            String sign = delta > 0 ? "+" : (delta < 0 ? "−" : "");
            deltaLabel.setText(delta == 0 ? "0" : sign + Math.abs(delta));
            deltaLabel.setTextColor(delta > 0 ? Color.rgb(0x4A, 0xDE, 0x80) : (delta < 0 ? Color.rgb(0xF8, 0x71, 0x71) : accentColor));
            speedLabel.setText(speedText == null ? "" : speedText);
            layoutGaugeTrack();
        }

        @Override
        protected void onLayout(boolean changed, int left, int top, int right, int bottom) {
            super.onLayout(changed, left, top, right, bottom);
            layoutGaugeTrack();
        }

        private void layoutGaugeTrack() {
            int w = getWidth();
            int h = getHeight();
            if (w <= 0 || h <= 0) return;
            int trackW = Math.max(8, (int) d(10));
            int trackH = Math.max((int) d(72), Math.min((int) (h * 0.76f), (int) d(240)));
            int trackR = w - (int) d(14);
            int trackL = trackR - trackW;
            int trackT = (h - trackH) / 2;
            int trackB = trackT + trackH;
            track.layout(trackL, trackT, trackR, trackB);

            int midY = (trackT + trackB) / 2;
            int thumbSize = Math.max(16, (int) d(20));
            int halfTrack = Math.max(1, trackH / 2 - thumbSize / 2);
            int thumbCenterY = midY - Math.round(norm * halfTrack);
            int thumbL = trackL + (trackW - thumbSize) / 2;
            int thumbT = thumbCenterY - thumbSize / 2;
            thumb.layout(thumbL, thumbT, thumbL + thumbSize, thumbT + thumbSize);

            int fillTop = Math.min(midY, thumbCenterY);
            int fillBot = Math.max(midY, thumbCenterY);
            fill.layout(trackL + 1, fillTop, trackR - 1, fillBot);
        }
    }

    private Object showScrubGauge(View view, String accentHex, boolean hasTapHold) {
        ViewGroup host = resolveScrubOverlayHost(view);
        if (host == null || host.getWidth() <= 0 || host.getHeight() <= 0) return null;
        int accent = parseHexColor(accentHex, Color.rgb(0xF5, 0x9E, 0x0B));
        ScrubGaugeOverlay overlay = new ScrubGaugeOverlay(context, accent);
        host.addView(overlay, new ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        overlay.bringToFront();
        if (!isReducedMotion()) {
            overlay.setAlpha(0f);
            overlay.animate().alpha(1f).setDuration(140L).start();
        }
        return overlay;
    }

    private void updateScrubGauge(Object handle, int value, int delta, float norm, String speedText) {
        if (handle instanceof ScrubGaugeOverlay) {
            ((ScrubGaugeOverlay) handle).update(value, delta, norm, speedText);
        }
    }

    private void hideScrubGauge(Object handle) {
        if (handle instanceof View) {
            View v = (View) handle;
            v.animate().cancel();
            if (v.getParent() instanceof ViewGroup) {
                ((ViewGroup) v.getParent()).removeView(v);
            }
        }
    }

    private static boolean hasOnDraw(JSONObject node) {
        if (node == null) return false;
        JSONObject g = node.optJSONObject("gestures");
        return g != null && g.optJSONObject("onDraw") != null;
    }

    private static boolean hasMultiTouchOnDraw(JSONObject node) {
        if (node == null) return false;
        JSONObject g = node.optJSONObject("gestures");
        JSONObject d = g == null ? null : g.optJSONObject("onDraw");
        return d != null && d.optInt("minTouches", 1) >= 2;
    }

    private static boolean isDirectDrawOverlayHost(View v) {
        return v instanceof FrameLayout
                && !(v instanceof ScrollView)
                && !(v instanceof HorizontalScrollView);
    }

    private void detachDrawOverlay(MountedNode mounted) {
        if (mounted.drawOverlay == null) return;
        mounted.drawOverlay.cancelPending();
        if (mounted.drawOverlay.getParent() instanceof DrawHostFrameLayout) {
            ((DrawHostFrameLayout) mounted.drawOverlay.getParent()).drawOverlay = null;
        }
        if (mounted.drawOverlay.getParent() instanceof ViewGroup) {
            ((ViewGroup) mounted.drawOverlay.getParent()).removeView(mounted.drawOverlay);
        }
        mounted.drawOverlay = null;
    }

    private void attachDrawOverlay(MountedNode mounted, JSONObject draw) {
        ViewGroup host = null;
        if (mounted.overlay != null) {
            host = mounted.overlay.panel;
        } else if (isDirectDrawOverlayHost(mounted.view)) {
            host = (ViewGroup) mounted.view;
        }
        if (host == null) return;

        DrawOverlayView overlay = mounted.drawOverlay;
        if (overlay == null) {
            overlay = new DrawOverlayView(context);
            host.addView(overlay, new ViewGroup.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
            mounted.drawOverlay = overlay;
        } else if (overlay.getParent() != host) {
            if (overlay.getParent() instanceof DrawHostFrameLayout) {
                ((DrawHostFrameLayout) overlay.getParent()).drawOverlay = null;
            }
            if (overlay.getParent() instanceof ViewGroup) {
                ((ViewGroup) overlay.getParent()).removeView(overlay);
            }
            host.addView(overlay, new ViewGroup.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        }
        if (host instanceof DrawHostFrameLayout) {
            ((DrawHostFrameLayout) host).drawOverlay = overlay;
        }
        overlay.bringToFront();

        boolean disabled = mounted.node != null && mounted.node.optBoolean("disabled", false);
        int strokeColor = parseHexColor(draw.optString("strokeColorHex", "#F59E0B"), Color.rgb(0xF5, 0x9E, 0x0B));
        int glowColor = parseHexColor(draw.optString("glowColorHex", draw.optString("strokeColorHex", "#F59E0B")), strokeColor);
        float strokeWidthPx = dpFloat(Math.max(1.5, Math.min(32.0, draw.optDouble("strokeWidth", 5.5))));
        long commitDelayMs = Math.max(100L, Math.min(3000L, draw.optLong("commitDelayMs", 380L)));
        int minTouches = Math.max(1, Math.min(5, draw.optInt("minTouches", 1)));
        overlay.setEnabled(!disabled);
        overlay.configure(strokeColor, glowColor, strokeWidthPx, commitDelayMs, minTouches, dpFloat(14.0), isReducedMotion(), (strokesJson, cx, cy) -> {
            if (mounted.node == null || mounted.node.optBoolean("disabled", false)) return;
            JSONObject curGestures = mounted.node.optJSONObject("gestures");
            JSONObject curDraw = curGestures == null ? null : curGestures.optJSONObject("onDraw");
            if (curDraw == null) return;
            String act = curDraw.optString("action", "");
            if (onAction == null || act.isEmpty()) return;
            String haptic = curDraw.optString("haptic", "medium");
            if (!"none".equals(haptic)) {
                mounted.view.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
            }
            Map<String, String> vals = decodeValues(curDraw.optJSONObject("values"));
            vals.put("strokes", strokesJson);
            vals.put("cx", String.valueOf(cx));
            vals.put("cy", String.valueOf(cy));
            onAction.accept(act, vals);
        });
        if (disabled) {
            overlay.cancelPending();
        }
    }

    private interface DrawCommitListener {
        void onCommit(String strokesJson, int cx, int cy);
    }

    private static class DrawHostFrameLayout extends FrameLayout {
        DrawOverlayView drawOverlay;

        DrawHostFrameLayout(Context context) {
            super(context);
        }

        @Override
        public boolean onInterceptTouchEvent(MotionEvent event) {
            if (drawOverlay != null && drawOverlay.isEnabled() && drawOverlay.requiresMultiTouch()) {
                if (drawOverlay.isMultiFingerActive()) {
                    return true;
                }
                if (event.getPointerCount() >= drawOverlay.getMinTouches()) {
                    drawOverlay.onTouchEvent(event);
                    return true;
                }
            }
            return super.onInterceptTouchEvent(event);
        }

        @Override
        public boolean onTouchEvent(MotionEvent event) {
            if (drawOverlay != null && drawOverlay.isEnabled() && drawOverlay.requiresMultiTouch()) {
                if (drawOverlay.isMultiFingerActive() || event.getPointerCount() >= drawOverlay.getMinTouches()) {
                    return drawOverlay.onTouchEvent(event);
                }
                // A child control gets first refusal. Retain the stream when none
                // handles the initial down so later pointers can start drawing.
                if (event.getActionMasked() == MotionEvent.ACTION_DOWN) {
                    return true;
                }
            }
            return super.onTouchEvent(event);
        }
    }

    private static final class DrawOverlayView extends View {
        private final Paint glowPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Paint inkPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Path drawPath = new Path();
        private final Handler commitHandler = new Handler(Looper.getMainLooper());
        private final List<List<float[]>> strokes = new ArrayList<>();
        private final java.util.LinkedHashMap<Integer, List<float[]>> activeStrokes = new java.util.LinkedHashMap<>();
        private final List<float[]> multiFingerStroke = new ArrayList<>();
        private boolean multiFingerActive = false;
        private int minTouches = 1;
        private long commitDelayMs = 380L;
        private float minLengthPx = 28f;
        private boolean reducedMotion = false;
        private DrawCommitListener commitListener;
        private final Runnable commitRunnable = this::commitNow;

        DrawOverlayView(Context context) {
            super(context);
            glowPaint.setStyle(Paint.Style.STROKE);
            glowPaint.setStrokeCap(Paint.Cap.ROUND);
            glowPaint.setStrokeJoin(Paint.Join.ROUND);

            inkPaint.setStyle(Paint.Style.STROKE);
            inkPaint.setStrokeCap(Paint.Cap.ROUND);
            inkPaint.setStrokeJoin(Paint.Join.ROUND);
        }

        void configure(int strokeColor, int glowColor, float strokeWidthPx, long commitDelayMs,
                       int minTouches, float minLengthPx, boolean reducedMotion, DrawCommitListener listener) {
            inkPaint.setColor(strokeColor);
            inkPaint.setStrokeWidth(strokeWidthPx);
            int glowWithAlpha = Color.argb(115, Color.red(glowColor), Color.green(glowColor), Color.blue(glowColor));
            glowPaint.setColor(glowWithAlpha);
            glowPaint.setStrokeWidth(strokeWidthPx * 2.4f);
            this.commitDelayMs = commitDelayMs;
            this.minTouches = Math.max(1, Math.min(5, minTouches));
            this.minLengthPx = minLengthPx;
            this.reducedMotion = reducedMotion;
            this.commitListener = listener;
        }

        int getMinTouches() { return minTouches; }
        boolean requiresMultiTouch() { return minTouches >= 2; }
        boolean isMultiFingerActive() { return multiFingerActive; }

        void cancelPending() {
            commitHandler.removeCallbacks(commitRunnable);
            animate().cancel();
            setAlpha(1f);
            strokes.clear();
            activeStrokes.clear();
            multiFingerStroke.clear();
            multiFingerActive = false;
            drawPath.reset();
            invalidate();
        }

        @Override
        protected void onDetachedFromWindow() {
            super.onDetachedFromWindow();
            cancelPending();
        }

        private float[] pointerCentroid(MotionEvent event, int excludeIndex) {
            float sx = 0f, sy = 0f;
            int n = 0;
            int count = event.getPointerCount();
            for (int i = 0; i < count; i++) {
                if (i == excludeIndex) continue;
                sx += event.getX(i);
                sy += event.getY(i);
                n++;
            }
            if (n == 0) return new float[] { event.getX(), event.getY() };
            return new float[] { sx / n, sy / n };
        }

        @Override
        public boolean onTouchEvent(MotionEvent event) {
            if (!isEnabled()) return false;
            int action = event.getActionMasked();
            if (minTouches >= 2) {
                int count = event.getPointerCount();
                if (!multiFingerActive && count < minTouches) {
                    return false;
                }
                switch (action) {
                    case MotionEvent.ACTION_DOWN:
                    case MotionEvent.ACTION_POINTER_DOWN:
                    case MotionEvent.ACTION_MOVE: {
                        if (count < minTouches) {
                            return multiFingerActive;
                        }
                        if (getParent() != null) {
                            getParent().requestDisallowInterceptTouchEvent(true);
                        }
                        float[] c = pointerCentroid(event, -1);
                        if (!multiFingerActive) {
                            commitHandler.removeCallbacks(commitRunnable);
                            animate().cancel();
                            setAlpha(1f);
                            multiFingerActive = true;
                            multiFingerStroke.clear();
                            multiFingerStroke.add(c);
                            performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK);
                        } else if (multiFingerStroke.isEmpty()) {
                            multiFingerStroke.add(c);
                        } else {
                            float[] last = multiFingerStroke.get(multiFingerStroke.size() - 1);
                            if (Math.hypot(c[0] - last[0], c[1] - last[1]) >= 2.0) {
                                multiFingerStroke.add(c);
                            }
                        }
                        rebuildPath();
                        invalidate();
                        return true;
                    }
                    case MotionEvent.ACTION_POINTER_UP:
                    case MotionEvent.ACTION_UP: {
                        int remaining = (action == MotionEvent.ACTION_UP) ? 0 : (count - 1);
                        if (multiFingerActive && remaining < minTouches) {
                            float[] c = pointerCentroid(event, -1);
                            if (!multiFingerStroke.isEmpty()) {
                                float[] last = multiFingerStroke.get(multiFingerStroke.size() - 1);
                                if (Math.hypot(c[0] - last[0], c[1] - last[1]) >= 1.0) {
                                    multiFingerStroke.add(c);
                                }
                                while (strokes.size() >= 8) {
                                    strokes.remove(0);
                                }
                                strokes.add(new ArrayList<>(multiFingerStroke));
                            }
                            multiFingerStroke.clear();
                            multiFingerActive = false;
                            rebuildPath();
                            invalidate();
                            if (!strokes.isEmpty()) {
                                scheduleCommit();
                            }
                        }
                        return true;
                    }
                    case MotionEvent.ACTION_CANCEL: {
                        multiFingerStroke.clear();
                        multiFingerActive = false;
                        if (strokes.isEmpty()) {
                            cancelPending();
                        } else {
                            rebuildPath();
                            invalidate();
                            scheduleCommit();
                        }
                        return true;
                    }
                    default:
                        return multiFingerActive;
                }
            }
            switch (action) {
                case MotionEvent.ACTION_DOWN:
                case MotionEvent.ACTION_POINTER_DOWN: {
                    if (getParent() != null) {
                        getParent().requestDisallowInterceptTouchEvent(true);
                    }
                    commitHandler.removeCallbacks(commitRunnable);
                    animate().cancel();
                    setAlpha(1f);
                    int idx = event.getActionIndex();
                    int pid = event.getPointerId(idx);
                    List<float[]> pts = new ArrayList<>();
                    pts.add(new float[] { event.getX(idx), event.getY(idx) });
                    activeStrokes.put(pid, pts);
                    performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK);
                    rebuildPath();
                    invalidate();
                    return true;
                }
                case MotionEvent.ACTION_MOVE: {
                    int count = event.getPointerCount();
                    for (int i = 0; i < count; i++) {
                        int pid = event.getPointerId(i);
                        float x = event.getX(i);
                        float y = event.getY(i);
                        List<float[]> pts = activeStrokes.get(pid);
                        if (pts == null) {
                            pts = new ArrayList<>();
                            pts.add(new float[] { x, y });
                            activeStrokes.put(pid, pts);
                        } else if (pts.isEmpty()) {
                            pts.add(new float[] { x, y });
                        } else {
                            float[] last = pts.get(pts.size() - 1);
                            if (Math.hypot(x - last[0], y - last[1]) >= 2.0) {
                                pts.add(new float[] { x, y });
                            }
                        }
                    }
                    rebuildPath();
                    invalidate();
                    return true;
                }
                case MotionEvent.ACTION_POINTER_UP:
                case MotionEvent.ACTION_UP: {
                    int idx = event.getActionIndex();
                    int pid = event.getPointerId(idx);
                    float x = event.getX(idx);
                    float y = event.getY(idx);
                    List<float[]> pts = activeStrokes.remove(pid);
                    if (pts != null && !pts.isEmpty()) {
                        float[] last = pts.get(pts.size() - 1);
                        if (Math.hypot(x - last[0], y - last[1]) >= 1.0) {
                            pts.add(new float[] { x, y });
                        }
                        while (strokes.size() >= 8) {
                            strokes.remove(0);
                        }
                        strokes.add(pts);
                    }
                    rebuildPath();
                    invalidate();
                    if (activeStrokes.isEmpty() && !strokes.isEmpty()) {
                        scheduleCommit();
                    }
                    return true;
                }
                case MotionEvent.ACTION_CANCEL: {
                    activeStrokes.clear();
                    if (strokes.isEmpty()) {
                        cancelPending();
                    } else {
                        rebuildPath();
                        invalidate();
                        scheduleCommit();
                    }
                    return true;
                }
                default:
                    return super.onTouchEvent(event);
            }
        }

        private void rebuildPath() {
            drawPath.reset();
            List<List<float[]>> all = new ArrayList<>(strokes);
            for (List<float[]> active : activeStrokes.values()) {
                if (!active.isEmpty()) {
                    all.add(active);
                }
            }
            if (!multiFingerStroke.isEmpty()) {
                all.add(multiFingerStroke);
            }
            for (List<float[]> s : all) {
                if (s.isEmpty()) continue;
                float[] first = s.get(0);
                drawPath.moveTo(first[0], first[1]);
                if (s.size() == 1) {
                    drawPath.lineTo(first[0] + 0.5f, first[1] + 0.5f);
                } else if (s.size() == 2) {
                    float[] p1 = s.get(1);
                    drawPath.lineTo(p1[0], p1[1]);
                } else {
                    for (int i = 1; i < s.size(); i++) {
                        float[] prev = s.get(i - 1);
                        float[] curr = s.get(i);
                        float midX = (prev[0] + curr[0]) * 0.5f;
                        float midY = (prev[1] + curr[1]) * 0.5f;
                        drawPath.quadTo(prev[0], prev[1], midX, midY);
                    }
                    float[] last = s.get(s.size() - 1);
                    drawPath.lineTo(last[0], last[1]);
                }
            }
        }

        @Override
        protected void onDraw(Canvas canvas) {
            super.onDraw(canvas);
            if (drawPath.isEmpty()) return;
            canvas.drawPath(drawPath, glowPaint);
            canvas.drawPath(drawPath, inkPaint);
        }

        private void scheduleCommit() {
            commitHandler.removeCallbacks(commitRunnable);
            commitHandler.postDelayed(commitRunnable, commitDelayMs);
        }

        private void commitNow() {
            List<List<float[]>> captured = new ArrayList<>(strokes);
            strokes.clear();
            activeStrokes.clear();
            multiFingerStroke.clear();
            multiFingerActive = false;

            double totalLen = 0.0;
            float minX = Float.MAX_VALUE;
            float maxX = -Float.MAX_VALUE;
            float minY = Float.MAX_VALUE;
            float maxY = -Float.MAX_VALUE;
            for (List<float[]> s : captured) {
                for (int i = 0; i < s.size(); i++) {
                    float[] p = s.get(i);
                    if (p[0] < minX) minX = p[0];
                    if (p[0] > maxX) maxX = p[0];
                    if (p[1] < minY) minY = p[1];
                    if (p[1] > maxY) maxY = p[1];
                    if (i > 0) {
                        float[] prev = s.get(i - 1);
                        totalLen += Math.hypot(p[0] - prev[0], p[1] - prev[1]);
                    }
                }
            }

            if (reducedMotion) {
                drawPath.reset();
                invalidate();
            } else {
                animate().alpha(0f).setDuration(180L).withEndAction(() -> {
                    if (strokes.isEmpty() && activeStrokes.isEmpty() && multiFingerStroke.isEmpty()) {
                        drawPath.reset();
                        setAlpha(1f);
                        invalidate();
                    }
                }).start();
            }

            int w = getWidth();
            int h = getHeight();
            if (totalLen < minLengthPx || w <= 1 || h <= 1 || commitListener == null) return;

            int cx = Math.max(0, Math.min(1000, Math.round(((minX + maxX) * 0.5f) / w * 1000f)));
            int cy = Math.max(0, Math.min(1000, Math.round(((minY + maxY) * 0.5f) / h * 1000f)));

            JSONArray encodedStrokes = new JSONArray();
            int maxStrokes = Math.min(8, captured.size());
            for (int si = 0; si < maxStrokes; si++) {
                List<float[]> sampled = downsample(captured.get(si), 32);
                JSONArray pts = new JSONArray();
                for (float[] p : sampled) {
                    int nx = Math.max(0, Math.min(1000, Math.round(p[0] / w * 1000f)));
                    int ny = Math.max(0, Math.min(1000, Math.round(p[1] / h * 1000f)));
                    JSONArray pair = new JSONArray();
                    pair.put(nx);
                    pair.put(ny);
                    pts.put(pair);
                }
                if (pts.length() > 0) {
                    encodedStrokes.put(pts);
                }
            }
            if (encodedStrokes.length() == 0) return;
            commitListener.onCommit(encodedStrokes.toString(), cx, cy);
        }

        private static List<float[]> downsample(List<float[]> pts, int maxPoints) {
            if (pts.size() <= maxPoints || maxPoints < 2) return pts;
            List<float[]> out = new ArrayList<>(maxPoints);
            double lastIdx = pts.size() - 1;
            for (int i = 0; i < maxPoints; i++) {
                int idx = (int) Math.round((i / (double) (maxPoints - 1)) * lastIdx);
                out.add(pts.get(Math.max(0, Math.min(pts.size() - 1, idx))));
            }
            return out;
        }
    }

    private LinearLayout dragOverlayPuck = null;
    private TextView dragOverlayLabel = null;
    private TextView dragOverlayBadge = null;
    private TextView dragOverlayBanner = null;

    private void updateDragOverlay(float rawX, float rawY, String label, String tintHex, int count,
                                   boolean tapMultiply, boolean swirlEnabled, boolean removeMode, String banner) {
        if (root.getWidth() <= 0 || root.getHeight() <= 0) return;
        int[] rootLoc = new int[2];
        root.getLocationOnScreen(rootLoc);
        float lx = rawX - rootLoc[0];
        float ly = rawY - rootLoc[1];
        int tint = removeMode ? Color.rgb(0xE5, 0x39, 0x35) : parseHexColor(tintHex, Color.rgb(0xF5, 0x9E, 0x0B));

        if (dragOverlayPuck == null) {
            dragOverlayPuck = new LinearLayout(context);
            dragOverlayPuck.setOrientation(LinearLayout.HORIZONTAL);
            dragOverlayPuck.setGravity(Gravity.CENTER_VERTICAL);
            dragOverlayPuck.setPadding(dp(14), dp(8), dp(14), dp(8));
            dragOverlayPuck.setElevation(dpFloat(10));
            dragOverlayPuck.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS);
            dragOverlayLabel = new TextView(context);
            dragOverlayLabel.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f);
            dragOverlayLabel.setTypeface(Typeface.DEFAULT_BOLD);
            dragOverlayPuck.addView(dragOverlayLabel);
            dragOverlayBadge = new TextView(context);
            dragOverlayBadge.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f);
            dragOverlayBadge.setTypeface(Typeface.DEFAULT_BOLD);
            dragOverlayBadge.setPadding(dp(7), dp(2), dp(7), dp(2));
            LinearLayout.LayoutParams blp = new LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            blp.leftMargin = dp(8);
            dragOverlayPuck.addView(dragOverlayBadge, blp);
            root.addView(dragOverlayPuck, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        }
        GradientDrawable puckBg = new GradientDrawable();
        puckBg.setCornerRadius(dpFloat(20));
        puckBg.setColor(tint);
        puckBg.setStroke(Math.max(1, dp(1.5)), Color.argb(180, 255, 255, 255));
        dragOverlayPuck.setBackground(puckBg);
        dragOverlayLabel.setText(label);
        dragOverlayLabel.setTextColor(removeMode ? Color.WHITE : contrastInk(tint));

        boolean showCount = tapMultiply || swirlEnabled;
        dragOverlayBadge.setVisibility(showCount ? View.VISIBLE : View.GONE);
        if (showCount) {
            String badgeText = tapMultiply ? ("×" + Math.max(1, count)) : ((removeMode ? "−" : "+") + Math.max(1, count));
            dragOverlayBadge.setText(badgeText);
            GradientDrawable bBg = new GradientDrawable();
            bBg.setCornerRadius(dpFloat(10));
            bBg.setColor(removeMode && !tapMultiply ? Color.WHITE : Color.rgb(0x0B, 0x0E, 0x16));
            dragOverlayBadge.setBackground(bBg);
            dragOverlayBadge.setTextColor(removeMode && !tapMultiply ? Color.rgb(0xE5, 0x39, 0x35) : tint);
        }
        dragOverlayPuck.measure(
                View.MeasureSpec.makeMeasureSpec(root.getWidth(), View.MeasureSpec.AT_MOST),
                View.MeasureSpec.makeMeasureSpec(root.getHeight(), View.MeasureSpec.AT_MOST));
        float pw = dragOverlayPuck.getMeasuredWidth();
        float ph = dragOverlayPuck.getMeasuredHeight();
        dragOverlayPuck.setX(Math.max(dpFloat(8), Math.min(root.getWidth() - pw - dpFloat(8), lx - pw * 0.5f)));
        dragOverlayPuck.setY(Math.max(dpFloat(8), Math.min(root.getHeight() - ph - dpFloat(8), ly - ph - dpFloat(24))));
        dragOverlayPuck.bringToFront();

        if (banner != null && !banner.isEmpty()) {
            if (dragOverlayBanner == null) {
                dragOverlayBanner = new TextView(context);
                dragOverlayBanner.setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f);
                dragOverlayBanner.setTypeface(Typeface.DEFAULT_BOLD);
                dragOverlayBanner.setTextColor(Color.WHITE);
                dragOverlayBanner.setPadding(dp(12), dp(6), dp(12), dp(6));
                dragOverlayBanner.setElevation(dpFloat(9));
                dragOverlayBanner.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS);
                FrameLayout.LayoutParams lp = new FrameLayout.LayoutParams(
                        ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT,
                        Gravity.TOP | Gravity.CENTER_HORIZONTAL);
                lp.topMargin = dp(12);
                root.addView(dragOverlayBanner, lp);
            }
            GradientDrawable banBg = new GradientDrawable();
            banBg.setCornerRadius(dpFloat(14));
            banBg.setColor(Color.argb(232, 14, 17, 26));
            banBg.setStroke(Math.max(1, dp(1.5)), tint);
            dragOverlayBanner.setBackground(banBg);
            String fullBanner = showCount ? (banner + " " + dragOverlayBadge.getText()) : banner;
            dragOverlayBanner.setText(fullBanner);
            dragOverlayBanner.setVisibility(View.VISIBLE);
            dragOverlayBanner.bringToFront();
        } else if (dragOverlayBanner != null) {
            dragOverlayBanner.setVisibility(View.GONE);
        }
    }

    /** Movement in dp that cancels a pending hold-to-drag before its delay. */
    static final int DRAG_HOLD_SLOP_DP = 14;

    static int clampDragHoldMs(int ms) {
        return Math.max(50, Math.min(3000, ms));
    }

    /** Pending hold-to-drag timers by source view, so a rebind or rebuild can cancel them. */
    private final Map<View, Runnable> pendingDragHolds = new HashMap<>();
    /** The node an ExtractFromID drag dims and shrinks, while it is pulled in. */
    private View dragExtractedView = null;
    /**
     * The resting alpha and scale of the last extracted node. They stay set
     * while its restore animation runs, so a drag that starts before the
     * animation ends restores the resting values, not a mid-animation frame.
     */
    private View dragExtractRestView = null;
    private float dragExtractRestAlpha = 1f;
    private float dragExtractRestScaleX = 1f;
    private float dragExtractRestScaleY = 1f;

    private void scheduleDragHold(View v, Runnable task, int delayMs) {
        pendingDragHolds.put(v, task);
        v.postDelayed(task, delayMs);
    }

    /** Claims a firing timer: false when it was cancelled or replaced. */
    private boolean takeDragHold(View v, Runnable task) {
        if (pendingDragHolds.get(v) != task) return false;
        pendingDragHolds.remove(v);
        return true;
    }

    private void cancelDragHold(View v, Runnable task) {
        if (pendingDragHolds.get(v) == task) pendingDragHolds.remove(v);
        v.removeCallbacks(task);
    }

    private void cancelPendingDragHold(View v) {
        Runnable task = pendingDragHolds.remove(v);
        if (task != null) v.removeCallbacks(task);
    }

    private void cancelAllDragHolds() {
        for (Map.Entry<View, Runnable> e : new ArrayList<>(pendingDragHolds.entrySet())) {
            e.getKey().removeCallbacks(e.getValue());
        }
        pendingDragHolds.clear();
    }

    private void beginDragExtract(String nodeId) {
        endDragExtract(false);
        if (nodeId == null || nodeId.isEmpty()) return;
        MountedNode ext = mountedById.get(nodeId);
        if (ext == null || ext.view == null) return;
        View target = ext.view;
        target.animate().cancel();
        if (target != dragExtractRestView) {
            dragExtractRestView = target;
            dragExtractRestAlpha = target.getAlpha();
            dragExtractRestScaleX = target.getScaleX();
            dragExtractRestScaleY = target.getScaleY();
        }
        dragExtractedView = target;
        target.animate()
                .alpha(dragExtractRestAlpha * 0.26f)
                .scaleX(dragExtractRestScaleX * 0.74f)
                .scaleY(dragExtractRestScaleY * 0.74f)
                .setDuration(240)
                .start();
    }

    private void endDragExtract(boolean animate) {
        if (dragExtractedView == null) return;
        final View target = dragExtractedView;
        dragExtractedView = null;
        target.animate().cancel();
        if (animate) {
            target.animate()
                    .alpha(dragExtractRestAlpha)
                    .scaleX(dragExtractRestScaleX)
                    .scaleY(dragExtractRestScaleY)
                    .setDuration(220)
                    .withEndAction(() -> {
                        if (dragExtractRestView == target && dragExtractedView != target) dragExtractRestView = null;
                    })
                    .start();
        } else {
            target.setAlpha(dragExtractRestAlpha);
            target.setScaleX(dragExtractRestScaleX);
            target.setScaleY(dragExtractRestScaleY);
            dragExtractRestView = null;
        }
    }

    private void hideDragOverlay() {
        endDragExtract(true);
        removeDragOverlayViews();
    }

    private void removeDragOverlayViews() {
        if (dragOverlayPuck != null) {
            if (dragOverlayPuck.getParent() instanceof ViewGroup) {
                ((ViewGroup) dragOverlayPuck.getParent()).removeView(dragOverlayPuck);
            }
            dragOverlayPuck = null;
            dragOverlayLabel = null;
            dragOverlayBadge = null;
        }
        if (dragOverlayBanner != null) {
            if (dragOverlayBanner.getParent() instanceof ViewGroup) {
                ((ViewGroup) dragOverlayBanner.getParent()).removeView(dragOverlayBanner);
            }
            dragOverlayBanner = null;
        }
    }

    private void applyAnimation(View view, JSONObject anim) {
        applyAnimation(view, anim, "");
    }

    private void applyAnimation(View view, JSONObject anim, String nodeId) {
        if (anim == null) return;
        String kind = anim.optString("kind", "");
        long delayMs = Math.max(0L, anim.optLong("delayMs", 0L));
        long duration = Math.max(120L, anim.optLong("durationMs", 800L));
        boolean isOneShot = "spring".equals(kind) || "ease-out".equals(kind) || "fade-out".equals(kind);
        boolean reduceMotion = false;
        try {
            reduceMotion = Settings.Global.getFloat(context.getContentResolver(), Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f;
        } catch (Throwable ignored) {}
        if (isOneShot && nodeId != null && !nodeId.isEmpty()) {
            seenOneShotAnimIds.add(nodeId);
            MountedOneShotAnim existing = mountedOneShotAnims.get(nodeId);
            if (existing != null && existing.kind.equals(kind)) {
                if ("spring".equals(kind)) {
                    return;
                }
                long elapsed = Math.max(0L, (System.nanoTime() / 1_000_000L) - existing.startedAtMs);
                if ("ease-out".equals(kind)) {
                    if (elapsed >= existing.delayMs + existing.durationMs || reduceMotion) {
                        view.setAlpha(1f);
                        return;
                    }
                    if (elapsed < existing.delayMs) {
                        view.setAlpha(0f);
                        ObjectAnimator oa = ObjectAnimator.ofFloat(view, "alpha", 0f, 1f);
                        oa.setStartDelay(existing.delayMs - elapsed);
                        oa.setDuration(existing.durationMs);
                        oa.start();
                        animators.add(oa);
                    } else {
                        long remDur = Math.max(10L, existing.delayMs + existing.durationMs - elapsed);
                        float startAlpha = Math.max(0f, Math.min(1f, (float) (elapsed - existing.delayMs) / (float) existing.durationMs));
                        view.setAlpha(startAlpha);
                        ObjectAnimator oa = ObjectAnimator.ofFloat(view, "alpha", startAlpha, 1f);
                        oa.setDuration(remDur);
                        oa.start();
                        animators.add(oa);
                    }
                    return;
                }
                if (elapsed >= existing.delayMs + existing.durationMs) {
                    view.setAlpha(0f);
                    return;
                }
                if (reduceMotion) {
                    long remDelay = existing.delayMs - elapsed;
                    if (remDelay <= 0L) {
                        view.setAlpha(0f);
                    } else {
                        view.setAlpha(1f);
                        handler.postDelayed(() -> view.setAlpha(0f), remDelay);
                    }
                    return;
                }
                if (elapsed < existing.delayMs) {
                    view.setAlpha(1f);
                    ObjectAnimator oa = ObjectAnimator.ofFloat(view, "alpha", 1f, 0f);
                    oa.setStartDelay(existing.delayMs - elapsed);
                    oa.setDuration(existing.durationMs);
                    oa.start();
                    animators.add(oa);
                } else {
                    long remDur = Math.max(10L, existing.delayMs + existing.durationMs - elapsed);
                    float startAlpha = Math.max(0f, Math.min(1f, (float) remDur / (float) existing.durationMs));
                    view.setAlpha(startAlpha);
                    ObjectAnimator oa = ObjectAnimator.ofFloat(view, "alpha", startAlpha, 0f);
                    oa.setDuration(remDur);
                    oa.start();
                    animators.add(oa);
                }
                return;
            }
            mountedOneShotAnims.put(nodeId, new MountedOneShotAnim(kind, System.nanoTime() / 1_000_000L, delayMs, duration));
        }
        if (reduceMotion) {
            if ("fade-out".equals(kind)) {
                if (delayMs <= 0L) {
                    view.setAlpha(0f);
                } else {
                    view.setAlpha(1f);
                    handler.postDelayed(() -> view.setAlpha(0f), delayMs);
                }
            }
            return;
        }
        int repeat = anim.optInt("repeatCount", 0);
        int repeatCount = repeat < 0 ? ValueAnimator.INFINITE : repeat;
        ObjectAnimator oa = null;
        switch (kind) {
            case "spin":
                oa = ObjectAnimator.ofFloat(view, "rotation", 0f, 360f);
                oa.setInterpolator(new LinearInterpolator());
                break;
            case "flip-y":
                oa = ObjectAnimator.ofFloat(view, "rotationY", 0f, 360f);
                oa.setInterpolator(new LinearInterpolator());
                break;
            case "pulse":
                oa = ObjectAnimator.ofFloat(view, "alpha", 0.65f, 1.0f);
                oa.setRepeatMode(ValueAnimator.REVERSE);
                break;
            case "ease-out":
                view.setAlpha(0f);
                oa = ObjectAnimator.ofFloat(view, "alpha", 0f, 1f);
                break;
            case "fade-out":
                view.setAlpha(1f);
                oa = ObjectAnimator.ofFloat(view, "alpha", 1f, 0f);
                break;
            case "spring":
                view.setScaleX(0.94f);
                view.setScaleY(0.94f);
                view.animate().scaleX(1f).scaleY(1f).setDuration(duration).start();
                return;
            default:
                return;
        }
        if (delayMs > 0L) {
            oa.setStartDelay(delayMs);
        }
        oa.setDuration(duration);
        oa.setRepeatCount(repeatCount);
        oa.start();
        animators.add(oa);
    }

    private void applyFill(View view, JSONObject fill, float radiusPx, JSONObject border) {
        GradientDrawable gd = new GradientDrawable();
        gd.setCornerRadius(radiusPx);
        if (fill != null) {
            String solid = fill.optString("solidHex", "");
            JSONObject grad = fill.optJSONObject("gradient");
            if (!solid.isEmpty()) {
                gd.setColor(parseHexColor(solid, Color.TRANSPARENT));
            } else if (grad != null) {
                JSONArray stops = grad.optJSONArray("stops");
                if (stops != null && stops.length() >= 2) {
                    int[] colors = new int[stops.length()];
                    for (int i = 0; i < stops.length(); i++) {
                        colors[i] = parseHexColor(stops.optJSONObject(i).optString("colorHex"), Color.TRANSPARENT);
                    }
                    gd.setColors(colors);
                    if ("radial".equals(grad.optString("kind"))) {
                        gd.setGradientType(GradientDrawable.RADIAL_GRADIENT);
                        gd.setGradientRadius(dpFloat(160));
                    } else {
                        gd.setOrientation(gradientOrientation(grad.optDouble("angleDeg", 180)));
                    }
                }
            }
        }
        if (border != null) {
            int widthPx = dp(border.optDouble("width", 0));
            String colorHex = border.optString("colorHex", "");
            JSONObject borderGrad = border.optJSONObject("gradient");
            if (widthPx > 0 && !colorHex.isEmpty()) {
                gd.setStroke(widthPx, parseHexColor(colorHex, Color.WHITE));
            } else if (widthPx > 0 && borderGrad != null) {
                JSONArray stops = borderGrad.optJSONArray("stops");
                if (stops != null && stops.length() >= 2) {
                    int[] colors = new int[stops.length()];
                    float[] positions = new float[stops.length()];
                    for (int i = 0; i < stops.length(); i++) {
                        JSONObject st = stops.optJSONObject(i);
                        colors[i] = parseHexColor(st == null ? "" : st.optString("colorHex"), Color.WHITE);
                        positions[i] = st != null && st.has("location")
                                ? (float) Math.max(0.0, Math.min(1.0, st.optDouble("location", (double) i / (stops.length() - 1))))
                                : (float) i / (stops.length() - 1);
                    }
                    view.setBackground(new GradientBorderDrawable(gd, radiusPx, widthPx, colors, positions, borderGrad.optDouble("angleDeg", 135)));
                    return;
                }
            }
        }
        view.setBackground(gd);
    }

    private static final class GradientBorderDrawable extends Drawable {
        private final Drawable fill;
        private final float radiusPx;
        private final float strokeWidthPx;
        private final int[] colors;
        private final float[] positions;
        private final double angleDeg;
        private final android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);
        private final android.graphics.RectF rect = new android.graphics.RectF();

        GradientBorderDrawable(Drawable fill, float radiusPx, float strokeWidthPx, int[] colors, float[] positions, double angleDeg) {
            this.fill = fill;
            this.radiusPx = radiusPx;
            this.strokeWidthPx = strokeWidthPx;
            this.colors = colors;
            this.positions = positions;
            this.angleDeg = angleDeg;
            this.paint.setStyle(android.graphics.Paint.Style.STROKE);
            this.paint.setStrokeWidth(strokeWidthPx);
        }

        @Override
        protected void onBoundsChange(android.graphics.Rect bounds) {
            super.onBoundsChange(bounds);
            if (fill != null) fill.setBounds(bounds);
            float inset = strokeWidthPx * 0.5f;
            rect.set(bounds.left + inset, bounds.top + inset, bounds.right - inset, bounds.bottom - inset);
            double rad = Math.toRadians(angleDeg);
            float cx = bounds.exactCenterX();
            float cy = bounds.exactCenterY();
            float halfW = bounds.width() * 0.5f;
            float halfH = bounds.height() * 0.5f;
            float dx = (float) Math.sin(rad) * halfW;
            float dy = (float) -Math.cos(rad) * halfH;
            paint.setShader(new android.graphics.LinearGradient(
                    cx - dx, cy - dy, cx + dx, cy + dy,
                    colors, positions, android.graphics.Shader.TileMode.CLAMP));
        }

        @Override
        public void draw(android.graphics.Canvas canvas) {
            if (fill != null) fill.draw(canvas);
            if (rect.width() > 0 && rect.height() > 0) {
                canvas.drawRoundRect(rect, radiusPx, radiusPx, paint);
            }
        }

        @Override
        public void setAlpha(int alpha) {
            if (fill != null) fill.setAlpha(alpha);
            paint.setAlpha(alpha);
        }

        @Override
        public void setColorFilter(android.graphics.ColorFilter colorFilter) {
            if (fill != null) fill.setColorFilter(colorFilter);
            paint.setColorFilter(colorFilter);
        }

        @Override
        @SuppressWarnings("deprecation")
        public int getOpacity() {
            return android.graphics.PixelFormat.TRANSLUCENT;
        }
    }

    private void applyTypography(TextView tv, JSONObject typo) {
        if (typo == null) {
            if (tv instanceof EditText) {
                applyDefaultEditTextInk(tv);
            }
            return;
        }
        double size = typo.optDouble("size", 0);
        if (Build.VERSION.SDK_INT >= 26 && !(tv instanceof EditText)) {
            if (typo.optBoolean("adjustsToFit", false) && size >= 24) {
                tv.setMaxLines(1);
                tv.setEllipsize(null);
                int maxSp = Math.max(24, (int) Math.round(size));
                int minSp = Math.max(12, Math.min(maxSp - 1, (int) Math.round(size * 0.45)));
                tv.setAutoSizeTextTypeUniformWithConfiguration(minSp, maxSp, 1, TypedValue.COMPLEX_UNIT_SP);
            } else {
                tv.setAutoSizeTextTypeWithDefaults(TextView.AUTO_SIZE_TEXT_TYPE_NONE);
                if (size > 0) tv.setTextSize(TypedValue.COMPLEX_UNIT_SP, (float) size);
                if (typo.optBoolean("adjustsToFit", false)) {
                    tv.setMaxLines(1);
                    tv.setEllipsize(android.text.TextUtils.TruncateAt.END);
                } else {
                    tv.setEllipsize(null);
                }
            }
        } else if (size > 0) {
            tv.setTextSize(TypedValue.COMPLEX_UNIT_SP, (float) size);
        }
        String weight = typo.optString("weight", "");
        boolean bold = "bold".equals(weight) || "heavy".equals(weight) || "semibold".equals(weight);
        Typeface base = typo.optBoolean("monospace", false) ? Typeface.MONOSPACE : Typeface.DEFAULT;
        tv.setTypeface(base, bold ? Typeface.BOLD : Typeface.NORMAL);
        if (typo.optBoolean("tabular", false)) {
            tv.setFontFeatureSettings("tnum");
        }
        String colorHex = typo.optString("colorHex", "");
        if (!colorHex.isEmpty()) {
            int c = parseHexColor(colorHex, Color.WHITE);
            tv.setTextColor(c);
            if (tv instanceof EditText) {
                tv.setHintTextColor(Color.argb(136, Color.red(c), Color.green(c), Color.blue(c)));
            }
        } else if (tv instanceof EditText) {
            applyDefaultEditTextInk(tv);
        }
        switch (typo.optString("align", "")) {
            case "center": tv.setGravity(Gravity.CENTER); break;
            case "trailing": tv.setGravity(Gravity.END | Gravity.CENTER_VERTICAL); break;
            case "leading": tv.setGravity(Gravity.START | Gravity.CENTER_VERTICAL); break;
            default: break;
        }
        JSONObject shadow = typo.optJSONObject("shadow");
        if (shadow != null) {
            int baseColor = parseHexColor(shadow.optString("colorHex", "#000000"), Color.BLACK);
            double op = shadow.has("opacity") ? shadow.optDouble("opacity", 0.8) : 0.8;
            int alpha = Math.max(0, Math.min(255, (int) Math.round(Color.alpha(baseColor) * Math.max(0.0, Math.min(1.0, op)))));
            int shadowColor = Color.argb(alpha, Color.red(baseColor), Color.green(baseColor), Color.blue(baseColor));
            float radiusPx = Math.max(0.5f, dpFloat(shadow.optDouble("radius", 3.0)));
            float dxPx = dpFloat(shadow.optDouble("dx", 0.0));
            float dyPx = dpFloat(shadow.optDouble("dy", 1.0));
            tv.setShadowLayer(radiusPx, dxPx, dyPx, shadowColor);
        }
    }

    private void applyDefaultEditTextInk(TextView tv) {
        boolean dark = isThemeDark(currentTheme);
        tv.setTextColor(dark ? 0xffeeeae3 : 0xff24231f);
        tv.setHintTextColor(dark ? 0xffa8a49c : 0xff69665f);
    }

    private void applyAccessibility(MountedNode m, JSONObject node) {
        View view = m.contentView();
        String label = spokenName(node.optString("accessibilityLabel", ""));
        m.hint = spokenName(node.optString("accessibilityHint", ""));
        if (isNativeControl(m.kind) && label.isEmpty()) {
            // A slider, text input or picker is named by its visible label.
            label = spokenName(node.optString("label", ""));
        }
        if ("switch".equals(m.kind)) {
            // updateSwitchNode names the Switch itself; the row stays a plain container.
            view.setContentDescription(null);
        } else if ("text-input".equals(m.kind)) {
            // A content description would replace the typed text, so the name rides in the hint.
            view.setContentDescription(null);
            StringBuilder spoken = new StringBuilder(label);
            for (String part : new String[] { spokenName(node.optString("placeholder", "")), m.hint }) {
                if (part.isEmpty()) continue;
                if (spoken.length() > 0) spoken.append(", ");
                spoken.append(part);
            }
            m.hint = spoken.toString();
        } else if ("overlay".equals(m.kind)) {
            view.setContentDescription(null);
            view.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            if (m.overlay != null && Build.VERSION.SDK_INT >= 28) {
                m.overlay.panel.setAccessibilityPaneTitle(label.isEmpty() ? null : label);
            }
        } else {
            // An explicit label replaces the text TalkBack reads; removing it restores the text.
            view.setContentDescription(label.isEmpty() ? null : label);
        }
        switch (m.kind) {
            case "vector": {
                // A labeled or actionable vector is an image; an unlabeled one is decoration.
                boolean decorative = label.isEmpty() && !hasPrimaryGesture(node);
                view.setImportantForAccessibility(decorative
                        ? View.IMPORTANT_FOR_ACCESSIBILITY_NO
                        : View.IMPORTANT_FOR_ACCESSIBILITY_YES);
                break;
            }
            case "image":
                // A labeled image is an image; an unlabeled one is decoration.
                view.setImportantForAccessibility(label.isEmpty()
                        ? View.IMPORTANT_FOR_ACCESSIBILITY_NO
                        : View.IMPORTANT_FOR_ACCESSIBILITY_YES);
                break;
            case "divider":
            case "spacer":
                view.setImportantForAccessibility(label.isEmpty()
                        ? View.IMPORTANT_FOR_ACCESSIBILITY_NO
                        : View.IMPORTANT_FOR_ACCESSIBILITY_AUTO);
                break;
            default:
                break;
        }
        if (m.accessibilityDelegate == null) {
            m.accessibilityDelegate = new NodeAccessibilityDelegate(m);
        }
        view.setAccessibilityDelegate(m.accessibilityDelegate);
        if (m.switchControl != null) {
            m.switchControl.setAccessibilityDelegate(m.accessibilityDelegate);
        }
        String id = node.optString("accessibilityId", node.optString("id", ""));
        if (!id.isEmpty()) GofastrActivity.identify(view, id);
    }

    private static boolean hasPrimaryGesture(JSONObject node) {
        JSONObject g = node.optJSONObject("gestures");
        return g != null && (g.optJSONObject("onTap") != null || g.optJSONObject("onHold") != null
                || g.optJSONObject("onMultiTap") != null
                || g.optJSONObject("onSwipe") != null || g.optJSONObject("onScrub") != null
                || g.optJSONObject("draggable") != null || g.optJSONObject("motion") != null
                || g.optJSONObject("onDraw") != null);
    }

    static String spokenName(String value) {
        return value == null ? "" : value.trim();
    }

    /** Turns a wire token such as "seat_2" or "half-open" into spoken words. */
    static String spokenToken(String token) {
        return token == null ? "" : token.replace('_', ' ').replace('-', ' ');
    }

    /** One TalkBack, Switch Access or keyboard action: a title and what it sends. */
    private static final class NodeAction {
        final String title;
        final Runnable run;
        NodeAction(String title, Runnable run) {
            this.title = title;
            this.run = run;
        }
    }

    /**
     * TalkBack semantics for a view/v1 node: the Button role for tap and hold nodes, an image
     * role for labeled vectors, the selected state for checked nodes, the hint, and custom
     * actions so hold, drag and snap gestures need no finger path. Nested controls stay their
     * own focus stops because this delegate never hides descendants.
     */
    private final class NodeAccessibilityDelegate extends View.AccessibilityDelegate {
        final MountedNode m;

        NodeAccessibilityDelegate(MountedNode m) {
            this.m = m;
        }

        @Override
        public void onInitializeAccessibilityNodeInfo(View host, AccessibilityNodeInfo info) {
            super.onInitializeAccessibilityNodeInfo(host, info);
            boolean switchRow = "switch".equals(m.kind) && host != m.switchControl;
            if (!m.hint.isEmpty() && !switchRow && Build.VERSION.SDK_INT >= 26) {
                info.setHintText(m.hint);
            }
            if (switchRow || host == m.switchControl || "button".equals(m.kind)) {
                return;
            }
            if (isNativeControl(m.kind)) {
                if (m.slider != null && Build.VERSION.SDK_INT >= 30) {
                    info.setStateDescription(formatViewNumber(m.slider.value()));
                }
                return;
            }
            JSONObject g = m.node.optJSONObject("gestures");
            JSONObject tap = g == null ? null : g.optJSONObject("onTap");
            JSONObject hold = g == null ? null : g.optJSONObject("onHold");
            JSONObject multiTap = g == null ? null : g.optJSONObject("onMultiTap");
            if (tap != null || hold != null || multiTap != null) {
                info.setClassName(Button.class.getName());
            } else if ("vector".equals(m.kind) && host.getContentDescription() != null) {
                info.setClassName("android.widget.ImageView");
            }
            if (m.node.optBoolean("checked", false)) {
                info.setSelected(true);
            }
            if (m.actionsDisabled) {
                info.setEnabled(false);
                return;
            }
            if (tap != null && hold != null) {
                info.addAction(new AccessibilityNodeInfo.AccessibilityAction(AccessibilityNodeInfo.ACTION_LONG_CLICK, "Hold"));
            }
            int index = 0;
            for (NodeAction action : accessibilityActions(m)) {
                info.addAction(new AccessibilityNodeInfo.AccessibilityAction(A11Y_ACTION_BASE + index, action.title));
                index++;
            }
        }

        @Override
        public boolean performAccessibilityAction(View host, int action, Bundle args) {
            View target = m.contentView();
            if (action >= A11Y_ACTION_BASE && host == target) {
                if (m.actionsDisabled) return false;
                List<NodeAction> actions = accessibilityActions(m);
                int index = action - A11Y_ACTION_BASE;
                if (index < actions.size()) {
                    actions.get(index).run.run();
                    return true;
                }
                return false;
            }
            return super.performAccessibilityAction(host, action, args);
        }
    }

    /**
     * "Drop on" (and "Remove from" when the source allows two-finger removal) for each
     * enabled drop target other than the source and its ExcludeTargetID, then "Move to"
     * for each snap point of a pan motion. They send the finger path's values with a count
     * of 1 or -1, or snap at once and send OnSnap.
     */
    private List<NodeAction> accessibilityActions(MountedNode m) {
        List<NodeAction> out = new ArrayList<>();
        JSONObject g = m.node.optJSONObject("gestures");
        if (g == null || m.actionsDisabled) return out;
        JSONObject multiTap = g.optJSONObject("onMultiTap");
        if (multiTap != null && (g.optJSONObject("onTap") != null || g.optJSONObject("onHold") != null)) {
            int reqTouches = Math.max(2, Math.min(4, multiTap.optInt("touches", 2)));
            String label = spokenName(multiTap.optString("accessibilityLabel", ""));
            if (label.isEmpty()) label = reqTouches + "-finger tap";
            out.add(new NodeAction(label, () -> {
                if (m.actionsDisabled) return;
                fireAction(multiTap);
            }));
        }
        JSONObject drag = g.optJSONObject("draggable");
        if (drag != null) {
            String payload = drag.optString("payload", "");
            String excludeId = drag.optString("excludeTargetId", "");
            boolean multiRemove = drag.optBoolean("multiTouchRemove", false);
            for (DropEntry dz : dropZones) {
                if (dz.view == m.view || dz.disabled) continue;
                if (!excludeId.isEmpty() && excludeId.equals(dz.id)) continue;
                String name = spokenName(dz.zone.optString("banner", ""));
                if (name.isEmpty()) name = dz.label;
                if (name.isEmpty()) name = spokenToken(dz.id);
                final DropEntry target = dz;
                out.add(new NodeAction("Drop on " + name, () -> dropFromAction(m, target, payload)));
                if (multiRemove) {
                    out.add(new NodeAction("Remove from " + name, () -> dispatchDrop(target, payload, 1, true)));
                }
            }
        }
        appendMoveActions(m, g, out);
        JSONObject motion = g.optJSONObject("motion");
        JSONArray snaps = motion == null ? null : motion.optJSONArray("snapPoints");
        if (snaps != null && !"press".equals(motion.optString("axis", "x"))) {
            for (int i = 0; i < snaps.length(); i++) {
                final JSONObject snap = snaps.optJSONObject(i);
                if (snap == null || snap.optString("id", "").isEmpty()) continue;
                out.add(new NodeAction("Move to " + spokenToken(snap.optString("id", "")), () -> snapMotionTo(m, motion, snap)));
            }
        }
        JSONObject scrub = g.optJSONObject("onScrub");
        if (scrub != null) {
            final int initVal = scrub.optInt("initialValue", 0);
            final boolean hasMin = scrub.has("minValue") && !scrub.isNull("minValue");
            final boolean hasMax = scrub.has("maxValue") && !scrub.isNull("maxValue");
            final int minVal = hasMin ? scrub.optInt("minValue", Integer.MIN_VALUE) : Integer.MIN_VALUE;
            final int maxVal = hasMax ? scrub.optInt("maxValue", Integer.MAX_VALUE) : Integer.MAX_VALUE;
            final int step = Math.max(1, scrub.optInt("step", 1));
            final int fastStep = Math.max(step, scrub.optInt("fastStep", 5));
            final String action = scrub.optString("action", "");
            final String tapHoldAction = scrub.optString("tapHoldAction", "");
            final Map<String, String> baseVals = decodeValues(scrub.optJSONObject("values"));
            final Map<String, String> tapHoldVals = decodeValues(scrub.optJSONObject("tapHoldValues"));
            String label = spokenName(scrub.optString("label", ""));
            if (label.isEmpty()) label = "value";
            final java.util.function.IntConsumer dispatchDelta = delta -> {
                if (onAction == null || action.isEmpty()) return;
                int next = initVal + delta;
                if (hasMin && next < minVal) next = minVal;
                if (hasMax && next > maxVal) next = maxVal;
                int applied = next - initVal;
                if (applied == 0) return;
                Map<String, String> vals = new HashMap<>(baseVals);
                vals.put("value", String.valueOf(next));
                vals.put("delta", String.valueOf(applied));
                onAction.accept(action, vals);
            };
            out.add(new NodeAction("Increase " + label + " by " + step, () -> dispatchDelta.accept(step)));
            out.add(new NodeAction("Decrease " + label + " by " + step, () -> dispatchDelta.accept(-step)));
            if (fastStep != step) {
                out.add(new NodeAction("Increase " + label + " by " + fastStep, () -> dispatchDelta.accept(fastStep)));
                out.add(new NodeAction("Decrease " + label + " by " + fastStep, () -> dispatchDelta.accept(-fastStep)));
            }
            if (!tapHoldAction.isEmpty()) {
                out.add(new NodeAction("Set exact " + label, () -> {
                    if (onAction != null) onAction.accept(tapHoldAction, new HashMap<>(tapHoldVals));
                }));
            }
        }
        JSONObject swipe = g.optJSONObject("onSwipe");
        if (swipe != null && !m.node.optBoolean("disabled", false)) {
            String swipeAct = swipe.optString("action", "");
            String title = swipeAct.isEmpty() ? "Swipe" : "Swipe: " + spokenToken(swipeAct);
            final JSONObject swipeSpec = swipe;
            out.add(new NodeAction(title, () -> {
                if (m.actionsDisabled || m.node.optBoolean("disabled", false)) return;
                if (!swipeSpec.optString("haptic", "").isEmpty()) {
                    View hapticTarget = m.contentView();
                    hapticTarget.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                }
                fireAction(swipeSpec);
            }));
        }
        return out;
    }

    // MARK: - Reduce Motion

    /** Stops or restarts repeating animations when the system animator scale changes (API 33+). */
    private void watchAnimatorScale() {
        lastReducedMotion = isReducedMotion();
        if (Build.VERSION.SDK_INT < 33 || animatorScaleListener != null) return;
        ValueAnimator.DurationScaleChangeListener listener = scale -> handler.post(() -> {
            boolean reduced = isReducedMotion();
            if (reduced == lastReducedMotion) return;
            lastReducedMotion = reduced;
            if (rootMounted != null) refreshRepeatingAnimations(rootMounted);
        });
        if (ValueAnimator.registerDurationScaleChangeListener(listener)) {
            animatorScaleListener = listener;
        }
    }

    private void unwatchAnimatorScale() {
        if (Build.VERSION.SDK_INT < 33 || animatorScaleListener == null) return;
        ValueAnimator.unregisterDurationScaleChangeListener((ValueAnimator.DurationScaleChangeListener) animatorScaleListener);
        animatorScaleListener = null;
    }

    private void refreshRepeatingAnimations(MountedNode m) {
        JSONObject anim = m.node.optJSONObject("animation");
        String kind = anim == null ? "" : anim.optString("kind", "");
        if ("spin".equals(kind) || "flip-y".equals(kind) || "pulse".equals(kind)) {
            Iterator<ValueAnimator> it = animators.iterator();
            while (it.hasNext()) {
                ValueAnimator a = it.next();
                if (a instanceof ObjectAnimator && ((ObjectAnimator) a).getTarget() == m.view) {
                    a.cancel();
                    it.remove();
                }
            }
            JSONObject style = m.node.optJSONObject("style");
            m.view.setRotation(style == null ? 0f : (float) style.optDouble("rotationDeg", 0));
            m.view.setRotationY(0f);
            m.view.setAlpha(style != null && style.has("opacity") ? (float) style.optDouble("opacity", 1.0) : 1f);
            applyAnimation(m.view, anim, m.node.optString("id", ""));
        }
        for (MountedNode child : m.children) {
            refreshRepeatingAnimations(child);
        }
    }

    private void applyExplicitSize(ViewGroup.LayoutParams lp, JSONObject style) {
        if (style == null) return;
        double w = style.optDouble("width", 0);
        double h = style.optDouble("height", 0);
        if (w > 0) lp.width = dp(w);
        if (h > 0) lp.height = dp(h);
    }

    private static int gravityFor(String align, String justify, int orientation) {
        int g = Gravity.NO_GRAVITY;
        if ("center".equals(align)) g |= (orientation == LinearLayout.VERTICAL ? Gravity.CENTER_HORIZONTAL : Gravity.CENTER_VERTICAL);
        else if ("trailing".equals(align)) g |= (orientation == LinearLayout.VERTICAL ? Gravity.END : Gravity.BOTTOM);
        else if ("leading".equals(align)) g |= (orientation == LinearLayout.VERTICAL ? Gravity.START : Gravity.TOP);
        if ("center".equals(justify)) g |= (orientation == LinearLayout.VERTICAL ? Gravity.CENTER_VERTICAL : Gravity.CENTER_HORIZONTAL);
        else if ("end".equals(justify)) g |= (orientation == LinearLayout.VERTICAL ? Gravity.BOTTOM : Gravity.END);
        return g == Gravity.NO_GRAVITY ? Gravity.START : g;
    }

    private static GradientDrawable.Orientation gradientOrientation(double angleDeg) {
        double norm = ((angleDeg % 360) + 360) % 360;
        if (norm >= 45 && norm < 135) return GradientDrawable.Orientation.LEFT_RIGHT;
        if (norm >= 135 && norm < 225) return GradientDrawable.Orientation.TOP_BOTTOM;
        if (norm >= 225 && norm < 315) return GradientDrawable.Orientation.RIGHT_LEFT;
        return GradientDrawable.Orientation.BOTTOM_TOP;
    }

    private static Map<String, String> decodeValues(JSONObject obj) {
        Map<String, String> out = new HashMap<>();
        if (obj == null) return out;
        Iterator<String> keys = obj.keys();
        while (keys.hasNext()) {
            String k = keys.next();
            out.put(k, obj.optString(k, ""));
        }
        return out;
    }

    static int parseColorHex(String hex, int fallback) {
        return parseHexColor(hex, fallback);
    }

    private static int parseHexColor(String hex, int fallback) {
        if (hex == null || hex.isEmpty()) return fallback;
        String clean = hex.startsWith("#") ? hex.substring(1) : hex;
        try {
            if (clean.length() == 8) {
                long rgba = Long.parseLong(clean, 16);
                int r = (int) ((rgba >> 24) & 0xFF);
                int g = (int) ((rgba >> 16) & 0xFF);
                int b = (int) ((rgba >> 8) & 0xFF);
                int a = (int) (rgba & 0xFF);
                return Color.argb(a, r, g, b);
            }
            if (clean.length() == 6) {
                return Color.parseColor("#" + clean);
            }
        } catch (IllegalArgumentException ignored) {
        }
        return fallback;
    }

    private int dp(double value) {
        return Math.round(dpFloat(value));
    }

    private float dpFloat(double value) {
        return (float) (value * context.getResources().getDisplayMetrics().density);
    }

    private float pxToDp(float px) {
        float density = context.getResources().getDisplayMetrics().density;
        return density > 0f ? px / density : px;
    }

    private boolean isReducedMotion() {
        try {
            return Settings.Global.getFloat(context.getContentResolver(), Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f;
        } catch (Throwable ignored) {
            return false;
        }
    }

    // MARK: - UI-Thread Declarative ViewMotion Driver

    private void attachMotionGesture(MountedNode mounted, JSONObject motion, JSONObject tap, JSONObject hold, JSONObject multiTap) {
        final View view = mounted.view;
        final String axis = motion.optString("axis", "x");
        final double minX = motion.optDouble("minX", 0.0);
        final double maxX = motion.optDouble("maxX", 0.0);
        final double minY = motion.optDouble("minY", 0.0);
        final double maxY = motion.optDouble("maxY", 0.0);
        final boolean rubberBand = motion.optBoolean("rubberBand", false);
        final JSONArray snapPoints = motion.optJSONArray("snapPoints");
        final String initialSnapId = motion.optString("initialSnapId", "");
        if (!mounted.motionInitialized && !initialSnapId.isEmpty() && snapPoints != null) {
            for (int i = 0; i < snapPoints.length(); i++) {
                JSONObject sp = snapPoints.optJSONObject(i);
                if (sp != null && initialSnapId.equals(sp.optString("id", ""))) {
                    mounted.motionTX = (float) sp.optDouble("x", 0.0);
                    mounted.motionTY = (float) sp.optDouble("y", 0.0);
                    break;
                }
            }
            mounted.motionInitialized = true;
        }
        applyMotionTransformAndBindings(mounted, motion);

        if (!(view instanceof Button)) {
            boolean offersSnaps = !"press".equals(axis) && snapPoints != null && snapPoints.length() > 0;
            view.setFocusable(tap != null || hold != null || multiTap != null || offersSnaps);
            if (tap != null || hold != null || multiTap != null) {
                // Keyboard, TalkBack and Switch Access activation, matching tap and hold nodes.
                view.setOnClickListener(v -> {
                    if (!v.isEnabled()) return;
                    fireAction(tap != null ? tap : (hold != null ? hold : multiTap));
                });
                view.setClickable(true);
            }
            if (hold != null) {
                view.setOnLongClickListener(v -> v.isEnabled() && fireAction(hold));
                view.setLongClickable(true);
            }
        }

        final float touchSlopPx = dpFloat(6.0);
        final long holdDelayMs = hold != null ? Math.max(50L, hold.optLong("delayMs", 380L)) : 380L;
        final long holdRepeatMs = hold != null ? hold.optLong("repeatMs", 300L) : 0L;
        final float holdCancelPx = hold != null ? dpFloat(hold.optDouble("dragCancelPt", 20)) : dpFloat(20);

        view.setOnTouchListener(withMultiTap(new View.OnTouchListener() {
            float downRawX, downRawY;
            float startTX, startTY;
            boolean dragging = false;
            boolean active = false;
            VelocityTracker velocityTracker = null;

            private void recycleVelocity() {
                if (velocityTracker != null) {
                    velocityTracker.recycle();
                    velocityTracker = null;
                }
            }

            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                if (isGestureActiveOrCoolingDown()) {
                    active = false;
                    dragging = false;
                    mounted.motionDragging = false;
                    recycleVelocity();
                    return true;
                }
                switch (ev.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        if (mounted.motionAnimator != null) {
                            mounted.motionAnimator.cancel();
                            mounted.motionAnimator = null;
                        }
                        downRawX = ev.getRawX();
                        downRawY = ev.getRawY();
                        startTX = mounted.motionTX;
                        startTY = mounted.motionTY;
                        dragging = false;
                        mounted.motionDragging = false;
                        active = true;
                        mounted.motionPressActive = true;
                        if (!"press".equals(axis)) {
                            recycleVelocity();
                            velocityTracker = VelocityTracker.obtain();
                            velocityTracker.addMovement(ev);
                        }
                        applyMotionTransformAndBindings(mounted, motion);
                        if (hold != null) {
                            beginHold(downRawX, downRawY, holdCancelPx, holdDelayMs, holdRepeatMs,
                                    hold.optString("action", ""), decodeValues(hold.optJSONObject("values")), hold.optJSONObject("localMutation"));
                        }
                        return true;
                    case MotionEvent.ACTION_MOVE:
                        if (!active) return false;
                        if ("press".equals(axis)) {
                            if (Math.hypot(ev.getRawX() - downRawX, ev.getRawY() - downRawY) > holdCancelPx) {
                                mounted.motionPressActive = false;
                                active = false;
                                cancelActiveHold(true);
                                applyMotionTransformAndBindings(mounted, motion);
                            }
                            return true;
                        }
                        if (velocityTracker != null) {
                            velocityTracker.addMovement(ev);
                        }
                        float dxPx = ev.getRawX() - downRawX;
                        float dyPx = ev.getRawY() - downRawY;
                        if (!dragging) {
                            boolean allowX = "x".equals(axis) || "both".equals(axis);
                            boolean allowY = "y".equals(axis) || "both".equals(axis);
                            float primary = (allowX && allowY)
                                    ? (float) Math.hypot(dxPx, dyPx)
                                    : (allowX ? Math.abs(dxPx) : Math.abs(dyPx));
                            boolean directional = !(allowX && !allowY && Math.abs(dyPx) > Math.abs(dxPx))
                                    && !(allowY && !allowX && Math.abs(dxPx) > Math.abs(dyPx));
                            if (primary >= touchSlopPx && directional) {
                                dragging = true;
                                mounted.motionDragging = true;
                                cancelActiveHold(false);
                                if ("x".equals(axis) && motion.optJSONObject("onSnap") == null && !motion.optString("initialSnapId", "").isEmpty()) {
                                    closeOtherHorizontalMotions(mounted);
                                }
                                if (v.getParent() != null) {
                                    v.getParent().requestDisallowInterceptTouchEvent(true);
                                }
                            } else if (Math.hypot(dxPx, dyPx) >= touchSlopPx && !directional) {
                                active = false;
                                mounted.motionPressActive = false;
                                cancelActiveHold(true);
                                applyMotionTransformAndBindings(mounted, motion);
                                return false;
                            }
                        }
                        if (dragging) {
                            double nextX = startTX;
                            double nextY = startTY;
                            if ("x".equals(axis) || "both".equals(axis)) {
                                nextX = applyRubberBand(startTX + pxToDp(dxPx), minX, maxX, rubberBand);
                            }
                            if ("y".equals(axis) || "both".equals(axis)) {
                                nextY = applyRubberBand(startTY + pxToDp(dyPx), minY, maxY, rubberBand);
                            }
                            mounted.motionTX = (float) nextX;
                            mounted.motionTY = (float) nextY;
                            applyMotionTransformAndBindings(mounted, motion);
                        }
                        return true;
                    case MotionEvent.ACTION_CANCEL:
                        if (v.getParent() != null) {
                            v.getParent().requestDisallowInterceptTouchEvent(false);
                        }
                        dragging = false;
                        mounted.motionDragging = false;
                        active = false;
                        mounted.motionPressActive = false;
                        cancelActiveHold(true);
                        recycleVelocity();
                        mounted.motionTX = startTX;
                        mounted.motionTY = startTY;
                        applyMotionTransformAndBindings(mounted, motion);
                        return true;
                    case MotionEvent.ACTION_UP:
                        if (v.getParent() != null) {
                            v.getParent().requestDisallowInterceptTouchEvent(false);
                        }
                        boolean wasDragging = dragging;
                        boolean wasActive = active;
                        dragging = false;
                        mounted.motionDragging = false;
                        active = false;
                        mounted.motionPressActive = false;
                        boolean holdFired = cancelActiveHold(true);
                        float vxDp = 0f, vyDp = 0f;
                        if (velocityTracker != null) {
                            velocityTracker.addMovement(ev);
                            velocityTracker.computeCurrentVelocity(1000);
                            vxDp = pxToDp(velocityTracker.getXVelocity());
                            vyDp = pxToDp(velocityTracker.getYVelocity());
                            recycleVelocity();
                        }
                        if ("press".equals(axis)) {
                            applyMotionTransformAndBindings(mounted, motion);
                        } else if (wasDragging) {
                            settleMotion(mounted, motion, vxDp, vyDp);
                        } else {
                            applyMotionTransformAndBindings(mounted, motion);
                        }
                        if (wasActive && !wasDragging && !holdFired) {
                            if (closeOpenDrawerOnTap(mounted, motion)) {
                                return true;
                            }
                            if (tap != null) {
                                v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                                fireAction(tap);
                            }
                        }
                        return true;
                    default:
                        return active;
                }
            }
        }, multiTap, hold, () -> mounted.motionDragging));
    }

    private void applyMotionTransformAndBindings(MountedNode mounted, JSONObject motion) {
        mounted.view.setTranslationX(dpFloat(mounted.motionBaseTX + mounted.motionTX));
        mounted.view.setTranslationY(dpFloat(mounted.motionBaseTY + mounted.motionTY));

        JSONArray bindings = motion.optJSONArray("bindings");
        if (bindings == null || bindings.length() == 0) return;
        String axis = motion.optString("axis", "x");
        double minX = motion.optDouble("minX", 0.0);
        double maxX = motion.optDouble("maxX", 0.0);
        double minY = motion.optDouble("minY", 0.0);
        double maxY = motion.optDouble("maxY", 0.0);
        double progress;
        if ("y".equals(axis)) {
            double span = maxY - minY;
            progress = Math.abs(span) > 1e-6 ? (mounted.motionTY - minY) / span : 0.0;
        } else if ("press".equals(axis)) {
            progress = mounted.motionPressActive ? 1.0 : 0.0;
        } else {
            double span = maxX - minX;
            progress = Math.abs(span) > 1e-6 ? (mounted.motionTX - minX) / span : 0.0;
        }
        for (int i = 0; i < bindings.length(); i++) {
            JSONObject b = bindings.optJSONObject(i);
            if (b == null) continue;
            String targetId = b.optString("targetId", "");
            MountedNode target = targetId.isEmpty() ? mounted : mountedById.get(targetId);
            if (target == null) continue;
            String input = b.optString("input", "tx");
            double inputVal;
            switch (input) {
                case "ty": inputVal = mounted.motionTY; break;
                case "progress": inputVal = progress; break;
                case "press": inputVal = mounted.motionPressActive ? 1.0 : 0.0; break;
                default: inputVal = mounted.motionTX; break;
            }
            double outVal = evaluateMotionBinding(
                    inputVal,
                    b.optDouble("inputMin", 0.0),
                    b.optDouble("inputMax", 1.0),
                    b.optDouble("outputMin", 0.0),
                    b.optDouble("outputMax", 1.0),
                    b.optBoolean("clamp", false));
            String prop = b.optString("property", "");
            View tv = target.view;
            switch (prop) {
                case "opacity":
                    tv.setAlpha((float) Math.max(0.0, Math.min(1.0, outVal)));
                    break;
                case "scale":
                    float s = (float) Math.max(0.05, outVal);
                    tv.setScaleX(s);
                    tv.setScaleY(s);
                    break;
                case "rotationDeg":
                    tv.setRotation((float) outVal);
                    break;
                case "offsetX":
                    tv.setTranslationX(dpFloat(target.motionBaseTX + (target == mounted ? mounted.motionTX : 0f) + outVal));
                    break;
                case "offsetY":
                    tv.setTranslationY(dpFloat(target.motionBaseTY + (target == mounted ? mounted.motionTY : 0f) + outVal));
                    break;
                default:
                    break;
            }
        }
    }

    private void settleMotion(MountedNode mounted, JSONObject motion, float vxDp, float vyDp) {
        final String axis = motion.optString("axis", "x");
        final double minX = motion.optDouble("minX", 0.0);
        final double maxX = motion.optDouble("maxX", 0.0);
        final double minY = motion.optDouble("minY", 0.0);
        final double maxY = motion.optDouble("maxY", 0.0);
        double targetX = Math.max(minX, Math.min(maxX, mounted.motionTX));
        double targetY = Math.max(minY, Math.min(maxY, mounted.motionTY));
        String chosenSnapId = null;

        JSONArray snaps = motion.optJSONArray("snapPoints");
        if (snaps != null && snaps.length() > 0) {
            double projX = ("x".equals(axis) || "both".equals(axis)) ? mounted.motionTX + vxDp * 0.14 : mounted.motionTX;
            double projY = ("y".equals(axis) || "both".equals(axis)) ? mounted.motionTY + vyDp * 0.14 : mounted.motionTY;
            double[][] coords = new double[snaps.length()][2];
            for (int i = 0; i < snaps.length(); i++) {
                JSONObject sp = snaps.optJSONObject(i);
                coords[i][0] = sp == null ? 0.0 : sp.optDouble("x", 0.0);
                coords[i][1] = sp == null ? 0.0 : sp.optDouble("y", 0.0);
            }
            int bestIdx = chooseMotionSnapIndex(projX, projY, coords);
            if (bestIdx >= 0 && bestIdx < snaps.length()) {
                JSONObject chosen = snaps.optJSONObject(bestIdx);
                if (chosen != null) {
                    chosenSnapId = chosen.optString("id", "");
                    targetX = chosen.optDouble("x", 0.0);
                    targetY = chosen.optDouble("y", 0.0);
                }
            }
        }

        final float fromX = mounted.motionTX;
        final float fromY = mounted.motionTY;
        final float toX = (float) targetX;
        final float toY = (float) targetY;
        final String snapId = chosenSnapId;
        Runnable dispatchSnap = () -> dispatchMotionSnap(mounted, motion, snapId, toX, toY);

        if (isReducedMotion() || (Math.abs(toX - fromX) < 0.25f && Math.abs(toY - fromY) < 0.25f)) {
            mounted.motionTX = toX;
            mounted.motionTY = toY;
            applyMotionTransformAndBindings(mounted, motion);
            dispatchSnap.run();
            return;
        }

        long durMs = motion.optLong("springDurationMs", 280L);
        if (durMs < 50L) durMs = 280L;
        double damping = motion.optDouble("springDamping", 0.78);
        if (damping <= 0.0 || damping > 1.0) damping = 0.78;

        ValueAnimator anim = ValueAnimator.ofFloat(0f, 1f);
        anim.setDuration(durMs);
        anim.setInterpolator(springInterpolator(damping));
        anim.addUpdateListener(a -> {
            float t = (Float) a.getAnimatedValue();
            mounted.motionTX = fromX + (toX - fromX) * t;
            mounted.motionTY = fromY + (toY - fromY) * t;
            applyMotionTransformAndBindings(mounted, motion);
        });
        anim.addListener(new AnimatorListenerAdapter() {
            private boolean cancelled = false;
            @Override
            public void onAnimationCancel(Animator animation) {
                cancelled = true;
            }
            @Override
            public void onAnimationEnd(Animator animation) {
                if (mounted.motionAnimator == anim) {
                    mounted.motionAnimator = null;
                }
                if (!cancelled) {
                    mounted.motionTX = toX;
                    mounted.motionTY = toY;
                    applyMotionTransformAndBindings(mounted, motion);
                    dispatchSnap.run();
                }
            }
        });
        mounted.motionAnimator = anim;
        anim.start();
    }

    private void closeOtherHorizontalMotions(MountedNode except) {
        for (MountedNode other : motionNodes) {
            if (other == except || other.actionsDisabled || other.node == null) continue;
            JSONObject g = other.node.optJSONObject("gestures");
            JSONObject m = g == null ? null : g.optJSONObject("motion");
            if (m == null || !"x".equals(m.optString("axis", "")) || m.optJSONObject("onSnap") != null) continue;
            String initId = m.optString("initialSnapId", "");
            if (initId.isEmpty()) continue;
            JSONArray snaps = m.optJSONArray("snapPoints");
            if (snaps == null) continue;
            for (int i = 0; i < snaps.length(); i++) {
                JSONObject sp = snaps.optJSONObject(i);
                if (sp != null && initId.equals(sp.optString("id", ""))) {
                    float initX = (float) sp.optDouble("x", 0.0);
                    if (Math.abs(other.motionTX - initX) > 2f) {
                        if (other.motionAnimator != null) {
                            other.motionAnimator.cancel();
                            other.motionAnimator = null;
                        }
                        other.motionTX = initX;
                        applyMotionTransformAndBindings(other, m);
                    }
                    break;
                }
            }
        }
    }

    private boolean closeOpenDrawerOnTap(MountedNode mounted, JSONObject motion) {
        if (!"x".equals(motion.optString("axis", "")) || mounted.actionsDisabled) return false;
        String initId = motion.optString("initialSnapId", "");
        if (initId.isEmpty()) return false;
        JSONArray snaps = motion.optJSONArray("snapPoints");
        if (snaps == null) return false;
        for (int i = 0; i < snaps.length(); i++) {
            JSONObject sp = snaps.optJSONObject(i);
            if (sp != null && initId.equals(sp.optString("id", ""))) {
                float initX = (float) sp.optDouble("x", 0.0);
                if (Math.abs(mounted.motionTX - initX) > 2f) {
                    if (mounted.motionAnimator != null) {
                        mounted.motionAnimator.cancel();
                        mounted.motionAnimator = null;
                    }
                    mounted.motionTX = initX;
                    applyMotionTransformAndBindings(mounted, motion);
                    dispatchMotionSnap(mounted, motion, initId, initX, mounted.motionTY);
                    return true;
                }
                return false;
            }
        }
        return false;
    }

    /** Sends OnSnap with the values the finger path and TalkBack "Move to" actions share. */
    private void dispatchMotionSnap(MountedNode mounted, JSONObject motion, String snapId, float toX, float toY) {
        JSONObject onSnap = motion.optJSONObject("onSnap");
        if (snapId == null || snapId.isEmpty() || onSnap == null || onAction == null) return;
        String act = onSnap.optString("action", "");
        if (act.isEmpty()) return;
        if (!onSnap.optString("haptic", "").isEmpty()) {
            mounted.view.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
        }
        Map<String, String> vals = decodeValues(onSnap.optJSONObject("values"));
        vals.put("snapId", snapId);
        vals.put("x", String.valueOf(Math.round(toX)));
        vals.put("y", String.valueOf(Math.round(toY)));
        onAction.accept(act, vals);
    }

    /** Moves a motion node straight to a snap point, as a TalkBack or keyboard action does. */
    private void snapMotionTo(MountedNode mounted, JSONObject motion, JSONObject snap) {
        if (mounted.motionAnimator != null) {
            mounted.motionAnimator.cancel();
            mounted.motionAnimator = null;
        }
        float toX = (float) snap.optDouble("x", 0.0);
        float toY = (float) snap.optDouble("y", 0.0);
        mounted.motionTX = toX;
        mounted.motionTY = toY;
        mounted.motionPressActive = false;
        applyMotionTransformAndBindings(mounted, motion);
        dispatchMotionSnap(mounted, motion, snap.optString("id", ""), toX, toY);
    }

    private static TimeInterpolator springInterpolator(double damping) {
        final double zeta = Math.max(0.15, Math.min(1.0, damping));
        final double omega = 10.0;
        return t -> {
            if (t <= 0f) return 0f;
            if (t >= 1f) return 1f;
            if (zeta >= 0.999) {
                return (float) (1.0 - Math.exp(-omega * t) * (1.0 + omega * t));
            }
            double wd = omega * Math.sqrt(1.0 - zeta * zeta);
            double env = Math.exp(-zeta * omega * t);
            double val = 1.0 - env * (Math.cos(wd * t) + (zeta * omega / wd) * Math.sin(wd * t));
            return (float) val;
        };
    }

    // MARK: - Images, text inputs, sliders, pickers, grids and overlays

    private View.OnAttachStateChangeListener windowWatch;
    private final android.view.ViewTreeObserver.OnGlobalLayoutListener sizePass = this::applySizeRules;

    /**
     * Overlays live in the window's content frame, so they follow the tree in and out of
     * its window; the size pass for aspectRatio and fractions runs after each layout there.
     */
    private void watchWindow() {
        if (windowWatch != null) return;
        windowWatch = new View.OnAttachStateChangeListener() {
            @Override
            public void onViewAttachedToWindow(View v) {
                v.getViewTreeObserver().addOnGlobalLayoutListener(sizePass);
                syncOverlays();
            }

            @Override
            public void onViewDetachedFromWindow(View v) {
                v.getViewTreeObserver().removeOnGlobalLayoutListener(sizePass);
                restoreModality();
                for (OverlayLayer layer : overlayLayers) layer.detachFromHost();
            }
        };
        root.addOnAttachStateChangeListener(windowWatch);
        if (root.isAttachedToWindow()) root.getViewTreeObserver().addOnGlobalLayoutListener(sizePass);
    }

    static boolean isNativeControl(String kind) {
        return "text-input".equals(kind) || "slider".equals(kind) || "picker".equals(kind);
    }

    private void rememberNativeLook(MountedNode m) {
        m.nativeBackground = m.view.getBackground();
        m.nativePadding = new int[] { m.view.getPaddingLeft(), m.view.getPaddingTop(), m.view.getPaddingRight(), m.view.getPaddingBottom() };
    }

    /** Sends a control's action with its value merged into the node's values. */
    private void sendValue(JSONObject node, String action, String value) {
        if (node == null || action == null || action.isEmpty() || onAction == null) return;
        if (node.optBoolean("disabled", false)) return;
        Map<String, String> values = new LinkedHashMap<>(decodeValues(node.optJSONObject("values")));
        values.put("value", value);
        onAction.accept(action, values);
    }

    private void applyClipShape(View view, JSONObject style) {
        final String shape = style == null ? "" : style.optString("clipShape", "");
        final boolean hasClipToBounds = style != null && style.has("clipToBounds");
        final boolean clipToBounds = style != null && style.optBoolean("clipToBounds", false);
        if (view instanceof ViewGroup && hasClipToBounds) {
            ((ViewGroup) view).setClipChildren(clipToBounds);
            ((ViewGroup) view).setClipToPadding(clipToBounds);
        }
        if (shape.isEmpty() && !clipToBounds) {
            view.setOutlineProvider(ViewOutlineProvider.BACKGROUND);
            view.setClipToOutline(false);
            return;
        }
        JSONObject border = style.optJSONObject("border");
        final float radius = border != null ? dpFloat(border.optDouble("radius", 0)) : 0f;
        final boolean roundedRect = shape.isEmpty() || "rounded-rect".equals(shape);
        view.setOutlineProvider(new ViewOutlineProvider() {
            @Override
            public void getOutline(View v, Outline outline) {
                // Half the shorter side: a circle when square, a capsule otherwise.
                float r = roundedRect ? radius : Math.min(v.getWidth(), v.getHeight()) / 2f;
                outline.setRoundRect(0, 0, v.getWidth(), v.getHeight(), r);
            }
        });
        view.setClipToOutline(true);
        view.invalidateOutline();
    }

    /**
     * Sizes nodes with aspectRatio, widthFraction or heightFraction from their parent's
     * and their own laid-out size, after each layout pass. A change asks for one more pass.
     */
    private void applySizeRules() {
        for (MountedNode m : sizedNodes) {
            JSONObject s = m.node.optJSONObject("style");
            View v = m.view;
            ViewGroup.LayoutParams lp = v.getLayoutParams();
            if (s == null || lp == null || !(v.getParent() instanceof View)) continue;
            View parent = (View) v.getParent();
            int pw = parent.getWidth() - parent.getPaddingLeft() - parent.getPaddingRight();
            int ph = parent.getHeight() - parent.getPaddingTop() - parent.getPaddingBottom();
            double wf = s.optDouble("widthFraction", 0), hf = s.optDouble("heightFraction", 0), ratio = s.optDouble("aspectRatio", 0);
            int w = lp.width, h = lp.height;
            if (wf > 0 && pw > 0) w = (int) Math.round(pw * wf);
            if (hf > 0 && ph > 0) h = (int) Math.round(ph * hf);
            if (ratio > 0) {
                boolean fixedW = wf > 0 || s.optDouble("width", 0) > 0;
                boolean fixedH = hf > 0 || s.optDouble("height", 0) > 0;
                if (fixedH && !fixedW) {
                    int base = h > 0 ? h : v.getHeight();
                    if (base > 0) w = (int) Math.round(base * ratio);
                } else {
                    int base = w > 0 ? w : v.getWidth();
                    if (base > 0) h = (int) Math.round(base / ratio);
                }
            }
            if (w != lp.width || h != lp.height) {
                lp.width = w;
                lp.height = h;
                if (lp instanceof LinearLayout.LayoutParams && (wf > 0 || hf > 0)) {
                    ((LinearLayout.LayoutParams) lp).weight = 0f;
                }
                v.setLayoutParams(lp);
            }
        }
    }

    // Images

    private static final int IMAGE_MAX_BYTES = 8 << 20;
    private static final int IMAGE_MAX_SIDE = 4096;
    private static final java.util.concurrent.ExecutorService IMAGE_LOADER = java.util.concurrent.Executors.newFixedThreadPool(2, runnable -> {
        Thread thread = new Thread(runnable, "gofastr-view-image");
        thread.setDaemon(true);
        return thread;
    });
    private static final LruCache<String, Bitmap> IMAGE_CACHE = new LruCache<String, Bitmap>(
            (int) Math.max(4L << 20, Math.min(64L << 20, Runtime.getRuntime().maxMemory() / 16))) {
        @Override
        protected int sizeOf(String key, Bitmap value) {
            return value.getByteCount() + key.length() * 2;
        }
    };

    /** An image node: its source, the load it waits for, and what it shows meanwhile. */
    private static final class NodeImageView extends ImageView {
        String source = "";
        int generation = 0;
        int placeholder = 0x1F808080;
        Integer tint;
        boolean loaded;

        NodeImageView(Context context) {
            super(context);
        }

        void show(Bitmap bitmap) {
            loaded = bitmap != null;
            if (bitmap == null) {
                clearColorFilter();
                setImageDrawable(new ColorDrawable(placeholder));
                return;
            }
            setImageBitmap(bitmap);
            if (tint != null) setColorFilter(tint, PorterDuff.Mode.SRC_IN);
            else clearColorFilter();
        }
    }

    private void updateImage(NodeImageView iv, JSONObject node) {
        String mode = node.optString("contentMode", "");
        switch (mode) {
            case "cover": iv.setScaleType(ImageView.ScaleType.CENTER_CROP); break;
            case "fill": iv.setScaleType(ImageView.ScaleType.FIT_XY); break;
            case "center": iv.setScaleType(ImageView.ScaleType.CENTER); break;
            default: iv.setScaleType(ImageView.ScaleType.FIT_CENTER); break;
        }
        iv.setAdjustViewBounds(!"cover".equals(mode) && !"fill".equals(mode));
        String tint = node.optString("tintHex", "");
        iv.tint = tint.isEmpty() ? null : parseHexColor(tint, Color.WHITE);
        iv.placeholder = parseHexColor(node.optString("placeholderHex", ""), 0x1F808080);
        String source = node.optString("imageSource", "");
        if (source.equals(iv.source) && iv.loaded) {
            Drawable shown = iv.getDrawable();
            if (shown instanceof android.graphics.drawable.BitmapDrawable) {
                iv.show(((android.graphics.drawable.BitmapDrawable) shown).getBitmap());
            }
            return;
        }
        if (!source.equals(iv.source)) {
            iv.source = source;
            iv.generation++;
        }
        iv.show(null);
        loadImage(iv, source);
    }

    /**
     * Shows a cached image at once, or decodes data and asset images and fetches HTTPS
     * images off the main thread. A newer source replaces an older load's result.
     */
    private void loadImage(NodeImageView iv, String source) {
        if (source.isEmpty()) return;
        final String key = source;
        Bitmap cached = IMAGE_CACHE.get(key);
        if (cached != null) {
            iv.show(cached);
            return;
        }
        final int generation = iv.generation;
        final Context app = context.getApplicationContext() != null ? context.getApplicationContext() : context;
        IMAGE_LOADER.execute(() -> {
            Bitmap bitmap = null;
            try {
                byte[] bytes = imageBytes(app, source);
                if (bytes != null) bitmap = decodeBounded(bytes);
            } catch (Throwable ignored) {
                bitmap = null;
            }
            final Bitmap result = bitmap;
            if (result != null) IMAGE_CACHE.put(key, result);
            handler.post(() -> {
                if (iv.generation == generation && source.equals(iv.source)) iv.show(result);
            });
        });
    }

    private static byte[] imageBytes(Context ctx, String source) throws java.io.IOException {
        if (source.startsWith("data:image/")) {
            int marker = source.indexOf(";base64,");
            if (marker < 0) return null;
            return android.util.Base64.decode(source.substring(marker + 8), android.util.Base64.DEFAULT);
        }
        if (source.startsWith("asset:")) {
            String name = source.substring(6);
            try (java.io.InputStream in = ctx.getAssets().open(name)) {
                return readBounded(in);
            } catch (java.io.IOException missing) {
                int id = ctx.getResources().getIdentifier(name, "drawable", ctx.getPackageName());
                if (id == 0) return null;
                try (java.io.InputStream in = ctx.getResources().openRawResource(id)) {
                    return readBounded(in);
                }
            }
        }
        if (source.startsWith("https://")) {
            java.net.HttpURLConnection conn = (java.net.HttpURLConnection) new java.net.URL(source).openConnection();
            conn.setConnectTimeout(15000);
            conn.setReadTimeout(20000);
            try {
                if (conn.getResponseCode() / 100 != 2 || conn.getContentLengthLong() > IMAGE_MAX_BYTES) return null;
                try (java.io.InputStream in = conn.getInputStream()) {
                    return readBounded(in);
                }
            } finally {
                conn.disconnect();
            }
        }
        return null;
    }

    private static byte[] readBounded(java.io.InputStream in) throws java.io.IOException {
        java.io.ByteArrayOutputStream out = new java.io.ByteArrayOutputStream();
        byte[] buf = new byte[16384];
        int n;
        while ((n = in.read(buf)) > 0) {
            out.write(buf, 0, n);
            if (out.size() > IMAGE_MAX_BYTES) return null;
        }
        return out.toByteArray();
    }

    private static Bitmap decodeBounded(byte[] bytes) {
        BitmapFactory.Options bounds = new BitmapFactory.Options();
        bounds.inJustDecodeBounds = true;
        BitmapFactory.decodeByteArray(bytes, 0, bytes.length, bounds);
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null;
        BitmapFactory.Options opts = new BitmapFactory.Options();
        opts.inSampleSize = 1;
        while (bounds.outWidth / opts.inSampleSize > IMAGE_MAX_SIDE || bounds.outHeight / opts.inSampleSize > IMAGE_MAX_SIDE) {
            opts.inSampleSize *= 2;
        }
        return BitmapFactory.decodeByteArray(bytes, 0, bytes.length, opts);
    }

    // Text inputs

    /**
     * Fits typed and pasted text as Go's text-input validation accepts it:
     * see filterViewText. Go counts maxLength in runes, which are code points here.
     */
    static final class ViewTextFilter implements InputFilter {
        final boolean multiline;
        final int maxLength;

        ViewTextFilter(boolean multiline, int maxLength) {
            this.multiline = multiline;
            this.maxLength = maxLength;
        }

        @Override
        public CharSequence filter(CharSequence source, int start, int end, Spanned dest, int dstart, int dend) {
            return filterViewText(source, start, end, dest, dstart, dend, multiline, maxLength);
        }
    }

    /**
     * An EditText for a text-input node. Return (or Ctrl+Enter in a multiline field)
     * submits; typing sends the change action after a short pause; a value from the app
     * does not replace text the person is still typing.
     */
    private String themeKey(JSONObject theme) {
        return (theme == null ? "" : theme.toString()) + "|night:" + (isSystemNightDark() ? "1" : "0");
    }

    private boolean isSystemNightDark() {
        int mode = context.getResources().getConfiguration().uiMode & android.content.res.Configuration.UI_MODE_NIGHT_MASK;
        return mode == android.content.res.Configuration.UI_MODE_NIGHT_YES;
    }

    private void restyleTextInputs(MountedNode m) {
        if (m == null) return;
        if ("text-input".equals(m.kind) && m.textInput != null) {
            JSONObject typography = m.node.optJSONObject("typography");
            applyTextInputChrome(m, m.textInput.edit, typography);
            if (typography != null) {
                applyTypography(m.textInput.edit, typography);
            }
            applyStyleAndGestures(m, m.node);
        }
        if (m.picker != null) m.picker.configure(m.node);
        for (MountedNode child : m.children) {
            restyleTextInputs(child);
        }
    }

    private void applyTextInputChrome(MountedNode mounted, EditText view, JSONObject typography) {
        boolean dark = isThemeDark(currentTheme);
        int bg = themeCanvasColor(currentTheme);
        int surface = bg != 0
                ? adjustColorBrightness(bg, dark ? 0.08f : -0.03f)
                : (dark ? 0xff262522 : 0xffffffff);
        int border = bg != 0
                ? adjustColorBrightness(bg, dark ? 0.16f : -0.18f)
                : (dark ? 0xff5a554c : 0xffb3afa6);
        int textColor = dark ? 0xffeeeae3 : 0xff24231f;
        int hintColor = dark ? 0xffa8a49c : 0xff69665f;
        int accent = themeAccentColor(currentTheme, dark ? 0xffffcc68 : 0xff925500);

        GradientDrawable chrome = new GradientDrawable();
        chrome.setColor(surface);
        chrome.setCornerRadius(dp(12));
        chrome.setStroke(Math.max(1, Math.round(dp(1))), border);
        view.setBackground(chrome);
        view.setBackgroundTintList(null);
        int hPad = Math.round(dp(12));
        int vPad = Math.round(dp(10));
        view.setPadding(hPad, vPad, hPad, vPad);
        if (mounted != null) {
            mounted.nativeBackground = chrome;
            mounted.nativePadding = new int[] { hPad, vPad, hPad, vPad };
        }
        if (typography == null || typography.optString("colorHex", "").isEmpty()) {
            view.setTextColor(textColor);
        }
        view.setHintTextColor(hintColor);
        view.setHighlightColor((accent & 0x00ffffff) | 0x44000000);
    }

    private boolean isThemeDark(JSONObject theme) {
        if (theme != null) {
            String app = theme.optString("appearance", "");
            if ("dark".equals(app)) return true;
            if ("light".equals(app)) return false;
            int bg = themeCanvasColor(theme);
            if (bg != 0) {
                double r = Color.red(bg) / 255.0;
                double g = Color.green(bg) / 255.0;
                double b = Color.blue(bg) / 255.0;
                return (0.2126 * r + 0.7152 * g + 0.0722 * b) < 0.5;
            }
        }
        return isSystemNightDark();
    }

    private int themeCanvasColor(JSONObject theme) {
        if (theme == null) return 0;
        JSONObject bg = theme.optJSONObject("background");
        if (bg == null) return 0;
        String hex = bg.optString("solidHex", "");
        if (hex.isEmpty()) return 0;
        return parseColorHex(hex, 0);
    }

    private int themeAccentColor(JSONObject theme, int fallback) {
        if (theme == null) return fallback;
        String hex = theme.optString("accentHex", "");
        if (hex.isEmpty()) return fallback;
        return parseColorHex(hex, fallback);
    }

    private static int adjustColorBrightness(int color, float delta) {
        int a = Color.alpha(color);
        int r = Color.red(color), g = Color.green(color), b = Color.blue(color);
        if (delta >= 0f) {
            float t = Math.min(1f, delta);
            r = Math.round(r + (255 - r) * t);
            g = Math.round(g + (255 - g) * t);
            b = Math.round(b + (255 - b) * t);
        } else {
            float factor = Math.max(0f, 1f + delta);
            r = Math.round(r * factor);
            g = Math.round(g * factor);
            b = Math.round(b * factor);
        }
        return Color.argb(a, Math.max(0, Math.min(255, r)), Math.max(0, Math.min(255, g)), Math.max(0, Math.min(255, b)));
    }

    private final class TextInputControl {
        static final long CHANGE_DELAY_MS = 150L;
        final EditText edit;
        final boolean multiline;
        MountedNode mounted;
        boolean dirty;
        boolean updating;
        boolean changePending;
        final Runnable changeTask = this::sendChange;

        TextInputControl(boolean multiline) {
            this.multiline = multiline;
            edit = new EditText(context);
            if (multiline) {
                edit.setMinLines(3);
                edit.setGravity(Gravity.TOP | Gravity.START);
            } else {
                edit.setSingleLine(true);
            }
            edit.addTextChangedListener(new TextWatcher() {
                @Override
                public void beforeTextChanged(CharSequence s, int start, int count, int after) {}

                @Override
                public void onTextChanged(CharSequence s, int start, int before, int count) {}

                @Override
                public void afterTextChanged(Editable s) {
                    if (updating) return;
                    dirty = true;
                    scheduleChange();
                }
            });
            edit.setOnEditorActionListener((v, actionId, event) -> {
                // Hardware Enter arrives through the key listener; this is the soft keyboard's action key.
                if (multiline || event != null) return false;
                if (actionId == EditorInfo.IME_ACTION_DONE || actionId == EditorInfo.IME_ACTION_SEARCH
                        || actionId == EditorInfo.IME_ACTION_GO || actionId == EditorInfo.IME_ACTION_SEND) {
                    submit();
                    return true;
                }
                return false;
            });
            edit.setOnKeyListener((v, keyCode, event) -> {
                boolean enter = keyCode == KeyEvent.KEYCODE_ENTER || keyCode == KeyEvent.KEYCODE_NUMPAD_ENTER;
                if (!enter || (multiline && !event.isCtrlPressed() && !event.isMetaPressed())) return false;
                if (event.getAction() == KeyEvent.ACTION_UP) submit();
                return true;
            });
            edit.setOnFocusChangeListener((v, hasFocus) -> {
                if (!hasFocus) flushChange();
            });
        }

        void configure(JSONObject node, boolean valueChanged) {
            String keyboard = node.optString("keyboard", "");
            boolean secure = node.optBoolean("secure", false);
            int type;
            switch (keyboard) {
                case "email": type = InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_EMAIL_ADDRESS; break;
                case "number": type = InputType.TYPE_CLASS_NUMBER; break;
                case "decimal": type = InputType.TYPE_CLASS_NUMBER | InputType.TYPE_NUMBER_FLAG_DECIMAL | InputType.TYPE_NUMBER_FLAG_SIGNED; break;
                case "phone": type = InputType.TYPE_CLASS_PHONE; break;
                case "url": type = InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI; break;
                default: type = InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_CAP_SENTENCES; break;
            }
            boolean numeric = (type & InputType.TYPE_MASK_CLASS) == InputType.TYPE_CLASS_NUMBER;
            if (secure) {
                type = numeric ? InputType.TYPE_CLASS_NUMBER | InputType.TYPE_NUMBER_VARIATION_PASSWORD
                        : InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD;
            } else if (multiline && (type & InputType.TYPE_MASK_CLASS) == InputType.TYPE_CLASS_TEXT) {
                type |= InputType.TYPE_TEXT_FLAG_MULTI_LINE;
            }
            if (edit.getInputType() != type) {
                int start = edit.getSelectionStart(), end = edit.getSelectionEnd();
                edit.setInputType(type);
                if (!multiline) edit.setSingleLine(true);
                int len = edit.length();
                if (start >= 0 && end >= 0) edit.setSelection(Math.min(start, len), Math.min(end, len));
            }
            int ime = "search".equals(keyboard) ? EditorInfo.IME_ACTION_SEARCH
                    : multiline ? EditorInfo.IME_ACTION_NONE : EditorInfo.IME_ACTION_DONE;
            // Keep a secure value out of the keyboard's learned words.
            if (secure) ime |= EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING;
            edit.setImeOptions(ime);
            String placeholder = node.optString("placeholder", "");
            edit.setHint(placeholder.isEmpty() ? null : placeholder);
            int max = node.optInt("maxLength", 0);
            edit.setFilters(new InputFilter[] { new ViewTextFilter(multiline, Math.max(0, max)) });
            edit.setEnabled(!node.optBoolean("disabled", false));
            applyTypography(edit, node.optJSONObject("typography"));
            if (node.optString("changeAction", "").isEmpty() && changePending) {
                handler.removeCallbacks(changeTask);
                changePending = false;
            }
            if (valueChanged) setValue(node.optString("value", ""));
        }

        /** Shows the app's value. Equal text keeps the caret; unsent typing in a focused field stays. */
        void setValue(String value) {
            String current = edit.getText().toString();
            if (current.equals(value)) {
                dirty = false;
                return;
            }
            if (edit.hasFocus() && dirty) return;
            int caret = edit.getSelectionStart();
            updating = true;
            try {
                edit.setText(value);
            } finally {
                updating = false;
            }
            if (edit.hasFocus()) edit.setSelection(Math.max(0, Math.min(caret, edit.length())));
            dirty = false;
        }

        String text() {
            return edit.getText().toString();
        }

        void scheduleChange() {
            if (mounted == null || mounted.node.optString("changeAction", "").isEmpty()) return;
            handler.removeCallbacks(changeTask);
            changePending = true;
            handler.postDelayed(changeTask, CHANGE_DELAY_MS);
        }

        void sendChange() {
            handler.removeCallbacks(changeTask);
            changePending = false;
            String sent = text();
            dirty = false;
            if (mounted == null) {
                dirty = true;
                return;
            }
            String action = mounted.node.optString("changeAction", "");
            if (action.isEmpty() || onAction == null || mounted.node.optBoolean("disabled", false)) {
                dirty = true;
                return;
            }
            SentTextInput previous = dispatchingTextInput;
            dispatchingTextInput = new SentTextInput(this, sent);
            try {
                sendValue(mounted.node, action, sent);
            } finally {
                dispatchingTextInput = previous;
            }
        }

        /** Sends a pending change now, as leaving the field does. */
        void flushChange() {
            if (changePending) sendChange();
        }

        void submit() {
            if (mounted == null) return;
            String action = mounted.node.optString("action", "");
            if (action.isEmpty()) {
                flushChange();
                return;
            }
            handler.removeCallbacks(changeTask);
            changePending = false;
            String sent = text();
            dirty = false;
            if (onAction == null || mounted.node.optBoolean("disabled", false)) {
                dirty = true;
                return;
            }
            SentTextInput previous = dispatchingTextInput;
            dispatchingTextInput = new SentTextInput(this, sent);
            try {
                sendValue(mounted.node, action, sent);
            } finally {
                dispatchingTextInput = previous;
            }
        }
    }

    private static final class SentTextInput {
        final TextInputControl input;
        final String text;
        SentTextInput(TextInputControl input, String text) {
            this.input = input;
            this.text = text;
        }
    }
    private SentTextInput dispatchingTextInput;

    boolean hasUnsentInput() {
        return hasUnsentInput(rootMounted);
    }

    private static boolean hasUnsentInput(MountedNode node) {
        if (node == null) return false;
        if (node.textInput != null && node.textInput.dirty) return true;
        for (MountedNode child : node.children) {
            if (hasUnsentInput(child)) return true;
        }
        return false;
    }

    Object dispatchedTextInput() {
        return dispatchingTextInput;
    }

    void textInputQueued(Object token) {
        if (token instanceof SentTextInput) ((SentTextInput) token).input.dirty = true;
    }

    void textInputAccepted(Object token) {
        if (!(token instanceof SentTextInput)) return;
        SentTextInput sent = (SentTextInput) token;
        if (sent.input.text().equals(sent.text)) sent.input.dirty = false;
    }

    void textInputRejected(Object token) {
        if (token instanceof SentTextInput) ((SentTextInput) token).input.dirty = true;
    }

    // Sliders

    /**
     * A SeekBar over [min, max]: one position per step, or 1000 for a continuous slider.
     * It sends its value when a drag ends, and at once for keys and TalkBack.
     */
    private final class SliderControl implements SeekBar.OnSeekBarChangeListener {
        final SeekBar bar;
        MountedNode mounted;
        double min;
        double max;
        double step;
        int positions = 1000;
        boolean tracking;
        boolean updating;
        Double lastSent;

        SliderControl() {
            bar = new SeekBar(context);
            bar.setOnSeekBarChangeListener(this);
        }

        void configure(JSONObject node) {
            min = node.optDouble("min", 0);
            max = node.optDouble("max", 0);
            step = node.optDouble("step", 0);
            positions = step > 0 ? (int) Math.max(1, Math.min(100000, Math.round((max - min) / step))) : 1000;
            double value = snapViewSlider(node.optDouble("sliderValue", 0), min, max, step);
            lastSent = value;
            updating = true;
            try {
                bar.setMax(positions);
                if (!tracking) bar.setProgress(progressFor(value));
            } finally {
                updating = false;
            }
            bar.setEnabled(!node.optBoolean("disabled", false));
            String tint = node.optString("tintHex", "");
            ColorStateList tintList = tint.isEmpty() ? null : ColorStateList.valueOf(parseHexColor(tint, Color.WHITE));
            bar.setProgressTintList(tintList);
            bar.setThumbTintList(tintList);
        }

        int progressFor(double value) {
            return max > min ? (int) Math.round((value - min) / (max - min) * positions) : 0;
        }

        double value() {
            return snapViewSlider(min + (max - min) * bar.getProgress() / positions, min, max, step);
        }

        @Override
        public void onProgressChanged(SeekBar seekBar, int progress, boolean fromUser) {
            if (updating || !fromUser || tracking) return;
            commit();
        }

        @Override
        public void onStartTrackingTouch(SeekBar seekBar) {
            tracking = true;
            if (seekBar.getParent() != null) {
                seekBar.getParent().requestDisallowInterceptTouchEvent(true);
            }
        }

        @Override
        public void onStopTrackingTouch(SeekBar seekBar) {
            tracking = false;
            if (seekBar.getParent() != null) {
                seekBar.getParent().requestDisallowInterceptTouchEvent(false);
            }
            commit();
        }

        void commit() {
            double value = value();
            if (lastSent != null && lastSent == value) return;
            lastSent = value;
            // Keep the node from before the local change: the re-render replaces
            // mounted.node.
            JSONObject node = mounted == null ? null : mounted.node;
            if (node != null && !node.optBoolean("disabled", false)) {
                runLocal(node.optJSONObject("localMutation"), new LocalValue("number", false, value, ""));
            }
            sendValue(node, node == null ? "" : node.optString("action", ""), formatViewNumber(value));
        }
    }

    // Pickers

    /** A segmented row of radio buttons, or a Spinner for the menu style. */
    private final class PickerControl {
        final RadioGroup group;
        final Spinner spinner;
        final View view;
        MountedNode mounted;
        final List<String> values = new ArrayList<>();
        final List<String> labels = new ArrayList<>();
        String selected = "";
        int shownPosition = -1;
        boolean updating;
        int tint = 0xFF3B82F6;
        int ink;

        PickerControl(boolean menu) {
            if (menu) {
                spinner = new Spinner(context);
                group = null;
                spinner.setOnItemSelectedListener(new AdapterView.OnItemSelectedListener() {
                    @Override
                    public void onItemSelected(AdapterView<?> parent, View item, int position, long id) {
                        // Ignores the selection the Spinner reports after an update.
                        if (updating || position == shownPosition || position < 0 || position >= values.size()) return;
                        shownPosition = position;
                        choose(values.get(position));
                    }

                    @Override
                    public void onNothingSelected(AdapterView<?> parent) {}
                });
                view = spinner;
            } else {
                group = new RadioGroup(context);
                spinner = null;
                group.setOrientation(LinearLayout.HORIZONTAL);
                group.setOnCheckedChangeListener((g, checkedId) -> {
                    if (updating || checkedId == View.NO_ID) return;
                    View button = g.findViewById(checkedId);
                    int index = button == null ? -1 : g.indexOfChild(button);
                    if (index >= 0 && index < values.size()) choose(values.get(index));
                });
                view = group;
            }
        }

        void configure(JSONObject node) {
            List<String> nextValues = new ArrayList<>();
            List<String> nextLabels = new ArrayList<>();
            JSONArray options = node.optJSONArray("options");
            for (int i = 0; options != null && i < options.length(); i++) {
                JSONObject option = options.optJSONObject(i);
                if (option == null) continue;
                nextValues.add(option.optString("value", ""));
                nextLabels.add(option.optString("label", ""));
            }
            String tintHex = node.optString("tintHex", "");
            int nextTint = tintHex.isEmpty() ? 0xFF3B82F6 : parseHexColor(tintHex, 0xFF3B82F6);
            boolean rebuild = !nextValues.equals(values) || !nextLabels.equals(labels) || nextTint != tint;
            rebuild |= updateInk();
            values.clear();
            values.addAll(nextValues);
            labels.clear();
            labels.addAll(nextLabels);
            tint = nextTint;
            selected = node.optString("selected", "");
            int index = values.indexOf(selected);
            boolean enabled = !node.optBoolean("disabled", false);
            updating = true;
            try {
                if (spinner != null) {
                    if (rebuild) {
                        ArrayAdapter<String> adapter = new ArrayAdapter<String>(context, android.R.layout.simple_spinner_item, new ArrayList<>(labels)) {
                            @Override
                            public View getView(int position, View convertView, ViewGroup parent) {
                                View shown = super.getView(position, convertView, parent);
                                if (shown instanceof TextView) ((TextView) shown).setTextColor(ink);
                                return shown;
                            }
                        };
                        adapter.setDropDownViewResource(android.R.layout.simple_spinner_dropdown_item);
                        spinner.setAdapter(adapter);
                    }
                    shownPosition = Math.max(0, index);
                    if (index >= 0 && spinner.getSelectedItemPosition() != index) spinner.setSelection(index, false);
                    spinner.setEnabled(enabled);
                } else {
                    if (rebuild) buildSegments();
                    if (index >= 0) group.check(group.getChildAt(index).getId());
                    else group.clearCheck();
                    for (int i = 0; i < group.getChildCount(); i++) group.getChildAt(i).setEnabled(enabled);
                }
            } finally {
                updating = false;
            }
        }

        private boolean updateInk() {
            // The screen's theme can differ from the phone's, which the widget defaults follow.
            int nextInk = isThemeDark(currentTheme) ? 0xffeeeae3 : 0xff24231f;
            boolean changed = ink != nextInk;
            ink = nextInk;
            return changed;
        }

        private void buildSegments() {
            group.removeAllViews();
            GradientDrawable frame = new GradientDrawable();
            frame.setCornerRadius(dpFloat(9));
            frame.setStroke(Math.max(1, dp(1)), 0x33808080);
            group.setBackground(frame);
            group.setPadding(dp(2), dp(2), dp(2), dp(2));
            for (String label : labels) {
                RadioButton segment = new RadioButton(context);
                segment.setId(View.generateViewId());
                segment.setButtonDrawable((Drawable) null);
                segment.setText(label);
                segment.setGravity(Gravity.CENTER);
                segment.setMinHeight(dp(36));
                segment.setPadding(dp(12), dp(6), dp(12), dp(6));
                GradientDrawable on = new GradientDrawable();
                on.setCornerRadius(dpFloat(7));
                on.setColor(tint);
                StateListDrawable background = new StateListDrawable();
                background.addState(new int[] { android.R.attr.state_checked }, on);
                background.addState(new int[0], new ColorDrawable(Color.TRANSPARENT));
                segment.setBackground(background);
                segment.setTextColor(new ColorStateList(
                        new int[][] { new int[] { android.R.attr.state_checked }, new int[0] },
                        new int[] { contrastInk(tint), ink }));
                group.addView(segment, new RadioGroup.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
            }
        }

        private void choose(String value) {
            if (value.equals(selected)) return;
            selected = value;
            // Keep the node from before the local change, as a slider does.
            JSONObject node = mounted == null ? null : mounted.node;
            if (node != null && !node.optBoolean("disabled", false)) {
                runLocal(node.optJSONObject("localMutation"), new LocalValue("string", false, 0, value));
            }
            sendValue(node, node == null ? "" : node.optString("action", ""), value);
        }
    }

    private static int contrastInk(int color) {
        double luminance = 0.299 * Color.red(color) + 0.587 * Color.green(color) + 0.114 * Color.blue(color);
        return luminance < 158 ? Color.WHITE : Color.BLACK;
    }

    // Grids

    /**
     * Rows of equal columns: a fixed count, or as many columns of at least minItemWidth as
     * fit. Each row is as tall as its tallest child, and every child fills its cell.
     */
    private static final class GridLayoutView extends ViewGroup {
        int columns;
        int minItemWidth;
        int rowGap;
        int columnGap;

        GridLayoutView(Context context) {
            super(context);
        }

        int columnCount(int width) {
            if (columns > 0) return columns;
            if (minItemWidth <= 0 || width <= 0) return Math.max(1, getChildCount());
            return Math.max(1, (width + columnGap) / (minItemWidth + columnGap));
        }

        @Override
        protected void onMeasure(int widthSpec, int heightSpec) {
            int n = getChildCount();
            int padH = getPaddingLeft() + getPaddingRight();
            int width;
            if (MeasureSpec.getMode(widthSpec) == MeasureSpec.UNSPECIFIED) {
                int widest = 0;
                for (int i = 0; i < n; i++) {
                    View child = getChildAt(i);
                    child.measure(MeasureSpec.UNSPECIFIED, MeasureSpec.UNSPECIFIED);
                    widest = Math.max(widest, child.getMeasuredWidth());
                }
                int cols = columns > 0 ? columns : Math.max(1, n);
                int cell = columns > 0 ? widest : Math.max(widest, minItemWidth);
                width = cell * cols + columnGap * (cols - 1) + padH;
            } else {
                width = MeasureSpec.getSize(widthSpec);
            }
            int inner = Math.max(0, width - padH);
            int cols = columnCount(inner);
            int colW = Math.max(0, (inner - columnGap * (cols - 1)) / cols);
            int height = 0;
            for (int start = 0; start < n; start += cols) {
                int rowH = 0;
                int end = Math.min(n, start + cols);
                for (int i = start; i < end; i++) {
                    getChildAt(i).measure(MeasureSpec.makeMeasureSpec(colW, MeasureSpec.EXACTLY), MeasureSpec.UNSPECIFIED);
                    rowH = Math.max(rowH, getChildAt(i).getMeasuredHeight());
                }
                for (int i = start; i < end; i++) {
                    getChildAt(i).measure(MeasureSpec.makeMeasureSpec(colW, MeasureSpec.EXACTLY),
                            MeasureSpec.makeMeasureSpec(rowH, MeasureSpec.EXACTLY));
                }
                height += rowH + (start > 0 ? rowGap : 0);
            }
            height += getPaddingTop() + getPaddingBottom();
            setMeasuredDimension(resolveSize(width, widthSpec), resolveSize(height, heightSpec));
        }

        @Override
        protected void onLayout(boolean changed, int l, int t, int r, int b) {
            int n = getChildCount();
            int inner = Math.max(0, r - l - getPaddingLeft() - getPaddingRight());
            int cols = columnCount(inner);
            int colW = Math.max(0, (inner - columnGap * (cols - 1)) / cols);
            boolean rtl = getLayoutDirection() == View.LAYOUT_DIRECTION_RTL;
            int y = getPaddingTop();
            for (int start = 0; start < n; start += cols) {
                int end = Math.min(n, start + cols);
                int rowH = 0;
                for (int i = start; i < end; i++) rowH = Math.max(rowH, getChildAt(i).getMeasuredHeight());
                for (int i = start; i < end; i++) {
                    int col = i - start;
                    int x = getPaddingLeft() + col * (colW + columnGap);
                    if (rtl) x = r - l - getPaddingRight() - (col + 1) * colW - col * columnGap;
                    getChildAt(i).layout(x, y, x + colW, y + rowH);
                }
                y += rowH + rowGap;
            }
        }
    }

    private void patchGrid(MountedNode mounted, GridLayoutView grid, JSONObject node) {
        grid.columns = node.optInt("columns", 0);
        grid.minItemWidth = dp(node.optDouble("minItemWidth", 0));
        grid.rowGap = dp(node.optDouble("spacing", 0));
        grid.columnGap = dp(node.has("columnSpacing") ? node.optDouble("columnSpacing", 0) : node.optDouble("spacing", 0));
        List<MountedNode> nextChildren = reconcileChildList(mounted.children, node.optJSONArray("children"));
        mounted.children.clear();
        mounted.children.addAll(nextChildren);
        syncContainerChildren(grid, nextChildren, i -> new ViewGroup.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        grid.requestLayout();
    }

    // Overlays

    /** The window content frame that hosts overlay layers, or null while the tree is detached. */
    private ViewGroup overlayHost() {
        if (!root.isAttachedToWindow()) return null;
        View content = root.getRootView().findViewById(android.R.id.content);
        return content instanceof ViewGroup ? (ViewGroup) content : null;
    }

    /**
     * Mounts each overlay's layer above the window content in tree order, so a later
     * overlay covers an earlier one, and removes layers whose overlay left the tree.
     */
    private void syncOverlays() {
        Set<OverlayLayer> keep = new HashSet<>(mountedOverlays);
        Set<OverlayLayer> previous = new HashSet<>(overlayLayers);
        for (OverlayLayer layer : overlayLayers) {
            if (!keep.contains(layer)) layer.detachFromHost();
        }
        overlayLayers.clear();
        overlayLayers.addAll(mountedOverlays);
        ViewGroup host = overlayHost();
        Set<OverlayLayer> newlyMounted = new HashSet<>();
        Set<OverlayLayer> newlyAttached = new HashSet<>();
        for (OverlayLayer layer : overlayLayers) {
            if (!previous.contains(layer)) newlyMounted.add(layer);
            if (host == null) {
                layer.detachFromHost();
                continue;
            }
            if (layer.getParent() != host) {
                if (layer.getParent() instanceof ViewGroup) ((ViewGroup) layer.getParent()).removeView(layer);
                host.addView(layer, new ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
                layer.requestApplyInsets();
                newlyAttached.add(layer);
            } else {
                layer.bringToFront();
            }
        }
        syncOverlayVisibility(rootMounted, true, newlyMounted);
        for (OverlayLayer layer : newlyAttached) {
            if (layer.open) layer.claimFocus();
        }
        updateModality();
    }

    /** Applies effective open state in tree order so closing a parent hides nested overlays. */
    private void syncOverlayVisibility(MountedNode m, boolean ancestorsOpen, Set<OverlayLayer> newlyMounted) {
        if (m == null) return;
        boolean nextAncestorsOpen = ancestorsOpen;
        if (m.overlay != null) {
            boolean effectiveOpen = ancestorsOpen && m.node.optBoolean("open", false);
            m.overlay.setOpen(effectiveOpen, !newlyMounted.contains(m.overlay));
            nextAncestorsOpen = effectiveOpen;
        }
        for (MountedNode child : m.children) {
            syncOverlayVisibility(child, nextAncestorsOpen, newlyMounted);
        }
    }

    /** Hides everything under the top open overlay from TalkBack and keyboard focus. */
    private void updateModality() {
        restoreModality();
        OverlayLayer top = null;
        for (OverlayLayer layer : overlayLayers) {
            if (layer.open && layer.getParent() instanceof ViewGroup) top = layer;
        }
        if (top == null) return;
        ViewGroup host = (ViewGroup) top.getParent();
        for (int i = 0; i < host.getChildCount(); i++) {
            View sibling = host.getChildAt(i);
            if (sibling == top) continue;
            int focus = sibling instanceof ViewGroup ? ((ViewGroup) sibling).getDescendantFocusability() : -1;
            modalHidden.put(sibling, new int[] { sibling.getImportantForAccessibility(), focus });
            sibling.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS);
            if (sibling instanceof ViewGroup) {
                ((ViewGroup) sibling).setDescendantFocusability(ViewGroup.FOCUS_BLOCK_DESCENDANTS);
            }
        }
    }

    private void restoreModality() {
        for (Map.Entry<View, int[]> entry : modalHidden.entrySet()) {
            View view = entry.getKey();
            view.setImportantForAccessibility(entry.getValue()[0]);
            if (view instanceof ViewGroup && entry.getValue()[1] >= 0) {
                ((ViewGroup) view).setDescendantFocusability(entry.getValue()[1]);
            }
        }
        modalHidden.clear();
    }

    /** An overlay panel's size: a width cap, a share of the height, or the whole layer. */
    private static final class PanelFrame extends DrawHostFrameLayout {
        int widthCap = Integer.MAX_VALUE;
        int wideWidthCap = 0;
        int wideThreshold = 0;
        float heightShare = 1f;
        boolean fill;

        PanelFrame(Context context) {
            super(context);
        }

        @Override
        protected void onMeasure(int widthSpec, int heightSpec) {
            int w = MeasureSpec.getSize(widthSpec);
            int h = MeasureSpec.getSize(heightSpec);
            if (fill) {
                super.onMeasure(MeasureSpec.makeMeasureSpec(w, MeasureSpec.EXACTLY), MeasureSpec.makeMeasureSpec(h, MeasureSpec.EXACTLY));
                return;
            }
            int cap = (wideWidthCap > 0 && wideThreshold > 0 && w >= wideThreshold) ? wideWidthCap : widthCap;
            super.onMeasure(MeasureSpec.makeMeasureSpec(Math.min(w, cap), MeasureSpec.EXACTLY),
                    MeasureSpec.makeMeasureSpec((int) (h * heightShare), MeasureSpec.AT_MOST));
        }
    }

    /**
     * A view/v1 overlay above the window content: a scrim and a panel that slides up as a
     * sheet, appears centered or at the top end corner as a popover, or fills the window.
     * The overlay's place in the tree holds only a hidden anchor. While open it hides the
     * content beneath from TalkBack and keyboard focus; the scrim, Escape and Back (a key
     * event before Android 13, a window callback after) send the dismiss action when the
     * overlay has one.
     */
    private final class OverlayLayer extends FrameLayout {
        final View anchor;
        final View scrim;
        final PanelFrame panel;
        final BoundedScrollView scroll;
        final LinearLayout content;
        final String style;
        MountedNode mounted;
        boolean open;
        boolean dismissible;
        int transition;
        int insetTop;
        int insetBottom;
        int[] padding = new int[4];
        View restoreFocus;
        /** The Android 13+ Back callback while a dismissible overlay is open. */
        Object backCallback;

        OverlayLayer(String requested) {
            super(context);
            style = "center".equals(requested) || "popover".equals(requested) || "fullscreen".equals(requested) ? requested : "sheet";
            anchor = new View(context);
            anchor.setVisibility(View.GONE);
            anchor.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            scrim = new View(context);
            scrim.setOnClickListener(v -> dismiss());
            addView(scrim, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
            panel = new PanelFrame(context);
            panel.setClickable(true);
            scroll = new BoundedScrollView(context);
            scroll.setDisableScrollWhenFitting(true);
            boolean isFullscreen = "fullscreen".equals(style);
            scroll.setFillViewport(isFullscreen);
            content = new LinearLayout(context);
            content.setOrientation(LinearLayout.VERTICAL);
            scroll.addView(content, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    isFullscreen ? ViewGroup.LayoutParams.MATCH_PARENT : ViewGroup.LayoutParams.WRAP_CONTENT));
            panel.addView(scroll, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    isFullscreen ? ViewGroup.LayoutParams.MATCH_PARENT : ViewGroup.LayoutParams.WRAP_CONTENT));
            FrameLayout.LayoutParams plp = new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            switch (style) {
                case "center":
                    plp.gravity = Gravity.CENTER;
                    plp.setMargins(dp(16), dp(16), dp(16), dp(16));
                    panel.widthCap = dp(420);
                    panel.wideWidthCap = dp(620);
                    panel.wideThreshold = dp(600);
                    panel.heightShare = 0.9f;
                    break;
                case "popover":
                    plp.gravity = Gravity.TOP | Gravity.END;
                    plp.setMargins(dp(8), dp(8), dp(8), dp(8));
                    panel.widthCap = dp(320);
                    break;
                case "fullscreen":
                    plp.height = ViewGroup.LayoutParams.MATCH_PARENT;
                    panel.fill = true;
                    break;
                default:
                    plp.gravity = Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL;
                    panel.widthCap = dp(720);
                    panel.heightShare = 0.9f;
                    break;
            }
            addView(panel, plp);
            setVisibility(View.GONE);
            setFocusable(true);
            setFocusableInTouchMode(true);
            setClickable(true);
            setOnApplyWindowInsetsListener((v, insets) -> {
                insetTop = insets.getSystemWindowInsetTop();
                insetBottom = insets.getSystemWindowInsetBottom();
                applyPadding();
                return insets;
            });
            applyPanelStyle(null);
        }

        void configure(JSONObject node) {
            scrim.setBackgroundColor(parseHexColor(node.optString("backdropHex", "#00000066"), 0x66000000));
            dismissible = !node.optString("dismissAction", "").isEmpty() || node.optJSONObject("dismissLocalMutation") != null;
            syncBack();
            scrim.setContentDescription(dismissible ? "Dismiss" : null);
            scrim.setImportantForAccessibility(dismissible ? View.IMPORTANT_FOR_ACCESSIBILITY_YES : View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        }

        /** The node's style dresses the panel; otherwise a rounded surface. Padding defaults to 16dp. */
        void applyPanelStyle(JSONObject s) {
            JSONObject border = s == null ? null : s.optJSONObject("border");
            JSONObject bg = s == null ? null : s.optJSONObject("background");
            float radius = border != null && border.has("radius") ? dpFloat(border.optDouble("radius", 0))
                    : "fullscreen".equals(style) ? 0f : dpFloat(16);
            if (bg != null) {
                applyFill(panel, bg, radius, border);
            } else {
                applyFill(panel, null, radius, border);
                ((GradientDrawable) panel.getBackground()).setColor(surfaceColor());
            }
            if ("sheet".equals(style) && panel.getBackground() instanceof GradientDrawable) {
                ((GradientDrawable) panel.getBackground()).setCornerRadii(new float[] { radius, radius, radius, radius, 0, 0, 0, 0 });
            }
            panel.setClipToOutline(true);
            panel.setElevation("fullscreen".equals(style) ? 0f : dpFloat(8));
            JSONObject pad = s == null ? null : s.optJSONObject("padding");
            int defaultPad = "fullscreen".equals(style) ? 0 : 16;
            padding = new int[] {
                dp(pad == null ? defaultPad : pad.optDouble("leading", 0)), dp(pad == null ? defaultPad : pad.optDouble("top", 0)),
                dp(pad == null ? defaultPad : pad.optDouble("trailing", 0)), dp(pad == null ? defaultPad : pad.optDouble("bottom", 0)),
            };
            applyPadding();
        }

        private void applyPadding() {
            boolean top = "fullscreen".equals(style);
            boolean bottom = "fullscreen".equals(style) || "sheet".equals(style);
            content.setPadding(padding[0], padding[1] + (top ? insetTop : 0), padding[2], padding[3] + (bottom ? insetBottom : 0));
            if ("popover".equals(style)) {
                FrameLayout.LayoutParams plp = (FrameLayout.LayoutParams) panel.getLayoutParams();
                plp.topMargin = dp(8) + insetTop;
                panel.setLayoutParams(plp);
            }
        }

        private int surfaceColor() {
            int canvas = themeCanvasColor(currentTheme);
            if (canvas != 0) return adjustColorBrightness(canvas, isThemeDark(currentTheme) ? 0.08f : -0.03f);
            if (isThemeDark(currentTheme)) return 0xff262522;
            TypedValue value = new TypedValue();
            if (context.getTheme().resolveAttribute(android.R.attr.colorBackground, value, true)
                    && value.type >= TypedValue.TYPE_FIRST_COLOR_INT && value.type <= TypedValue.TYPE_LAST_COLOR_INT) {
                return value.data;
            }
            return Color.WHITE;
        }

        /** Opens or closes the overlay. With animations off, it appears and goes at once. */
        void setOpen(boolean next, boolean animate) {
            if (next == open) return;
            open = next;
            final int token = ++transition;
            boolean slides = "sheet".equals(style) || "fullscreen".equals(style);
            boolean reduced = isReducedMotion();
            boolean animated = animate && isAttachedToWindow() && !reduced;
            scrim.animate().cancel();
            panel.animate().cancel();
            if (next) {
                setVisibility(View.VISIBLE);
                if (animated) {
                    scrim.setAlpha(0f);
                    scrim.animate().alpha(1f).setDuration(220L).start();
                    if (slides) {
                        panel.setAlpha(1f);
                        panel.setTranslationY(Math.max(getHeight(), dp(400)));
                        panel.animate().translationY(0f).setDuration(320L).setInterpolator(new DecelerateInterpolator(2f)).start();
                    } else {
                        panel.setAlpha(0f);
                        panel.setScaleX(0.94f);
                        panel.setScaleY(0.94f);
                        panel.animate().alpha(1f).scaleX(1f).scaleY(1f).setDuration(220L).setInterpolator(new DecelerateInterpolator()).start();
                    }
                } else {
                    resetTransforms();
                }
                claimFocus();
            } else {
                Runnable done = () -> {
                    if (transition != token || open) return;
                    setVisibility(View.GONE);
                    resetTransforms();
                };
                releaseFocus();
                if (animated) {
                    scrim.animate().alpha(0f).setDuration(200L).start();
                    if (slides) {
                        panel.animate().translationY(Math.max(panel.getHeight(), dp(200))).setDuration(220L).withEndAction(done).start();
                    } else {
                        panel.animate().alpha(0f).scaleX(0.94f).scaleY(0.94f).setDuration(180L).withEndAction(done).start();
                    }
                } else {
                    done.run();
                }
            }
            syncBack();
            updateModality();
        }

        /**
         * Android 13+ sends Back to the window's callbacks instead of the focused view, so an
         * open, dismissible overlay takes Back ahead of the screen's own handling.
         */
        void syncBack() {
            if (Build.VERSION.SDK_INT < 33) return;
            boolean wants = open && dismissible && isAttachedToWindow();
            if (wants == (backCallback != null)) return;
            android.window.OnBackInvokedDispatcher dispatcher = findOnBackInvokedDispatcher();
            if (wants && dispatcher != null) {
                android.window.OnBackInvokedCallback callback = () -> dismiss();
                dispatcher.registerOnBackInvokedCallback(android.window.OnBackInvokedDispatcher.PRIORITY_OVERLAY, callback);
                backCallback = callback;
            } else if (!wants) {
                if (dispatcher != null) dispatcher.unregisterOnBackInvokedCallback((android.window.OnBackInvokedCallback) backCallback);
                backCallback = null;
            }
        }

        @Override
        protected void onAttachedToWindow() {
            super.onAttachedToWindow();
            syncBack();
        }

        @Override
        protected void onDetachedFromWindow() {
            if (Build.VERSION.SDK_INT >= 33 && backCallback != null) {
                android.window.OnBackInvokedDispatcher dispatcher = findOnBackInvokedDispatcher();
                if (dispatcher != null) dispatcher.unregisterOnBackInvokedCallback((android.window.OnBackInvokedCallback) backCallback);
                backCallback = null;
            }
            super.onDetachedFromWindow();
        }

        private void resetTransforms() {
            scrim.setAlpha(1f);
            panel.setAlpha(1f);
            panel.setTranslationY(0f);
            panel.setScaleX(1f);
            panel.setScaleY(1f);
        }

        /** Takes keyboard focus so Escape and Back reach the overlay, and moves TalkBack in. */
        void claimFocus() {
            if (!open || !isAttachedToWindow()) return;
            View focused = getRootView().findFocus();
            if (focused != null && !isDescendant(focused)) restoreFocus = focused;
            if (!hasFocus()) requestFocus();
            final View first = content.getChildCount() > 0 ? content.getChildAt(0) : panel;
            first.post(() -> {
                if (open) first.performAccessibilityAction(AccessibilityNodeInfo.ACTION_ACCESSIBILITY_FOCUS, null);
            });
        }

        private void releaseFocus() {
            if (hasFocus()) clearFocus();
            View back = restoreFocus;
            restoreFocus = null;
            if (back != null && back.isAttachedToWindow()) back.requestFocus();
        }

        private boolean isDescendant(View view) {
            for (View v = view; v != null; v = v.getParent() instanceof View ? (View) v.getParent() : null) {
                if (v == this) return true;
            }
            return false;
        }

        void detachFromHost() {
            if (getParent() instanceof ViewGroup) {
                releaseFocus();
                ((ViewGroup) getParent()).removeView(this);
            }
        }

        boolean dismiss() {
            if (!open || !dismissible || mounted == null) return false;
            JSONObject node = mounted.node;
            runLocal(node.optJSONObject("dismissLocalMutation"), null);
            String action = node.optString("dismissAction", "");
            if (onAction != null && !action.isEmpty()) {
                onAction.accept(action, new LinkedHashMap<>(decodeValues(node.optJSONObject("values"))));
            }
            return true;
        }

        @Override
        public boolean dispatchKeyEvent(KeyEvent event) {
            int code = event.getKeyCode();
            if (open && dismissible && (code == KeyEvent.KEYCODE_ESCAPE || code == KeyEvent.KEYCODE_BACK)) {
                if (event.getAction() == KeyEvent.ACTION_UP && !event.isCanceled()) dismiss();
                return true;
            }
            return super.dispatchKeyEvent(event);
        }

    }

    // MARK: - Pure Static Motion Math & JSON View Patch Helpers

    /** Go's cap on a text input's value in UTF-8 bytes (nativeui.MaxTextInputBytes). */
    static final int VIEW_TEXT_MAX_BYTES = 8192;

    static int viewTextBytes(int codePoint) {
        return codePoint < 0x80 ? 1 : codePoint < 0x800 ? 2 : codePoint < 0x10000 ? 3 : 4;
    }

    static int viewTextBytes(CharSequence text, int start, int end) {
        int bytes = 0;
        for (int i = start; i < end; ) {
            int cp = Character.codePointAt(text, i);
            i += Character.charCount(cp);
            bytes += viewTextBytes(cp);
        }
        return bytes;
    }

    /**
     * Returns text as a text input holds it, by Go's uitext.FitInput rules: a line
     * break becomes "\n" in a multiline field and a space otherwise, a tab stays only
     * in a multiline field, other control characters and lone surrogates go, and the
     * text stops before maxCodePoints (when >= 0) or maxBytes UTF-8 bytes.
     */
    static String fitViewText(CharSequence text, boolean multiline, int maxCodePoints, int maxBytes) {
        StringBuilder out = new StringBuilder();
        int count = 0;
        int bytes = 0;
        int n = text.length();
        for (int i = 0; i < n; ) {
            int cp = Character.codePointAt(text, i);
            i += Character.charCount(cp);
            if (cp == '\r' && i < n && text.charAt(i) == '\n') continue;
            if (cp == '\r' || cp == '\n') {
                cp = multiline ? '\n' : ' ';
            } else if (cp == '\t') {
                if (!multiline) cp = ' ';
            } else if (cp < 0x20 || (cp >= 0x7f && cp <= 0x9f) || (cp >= 0xd800 && cp <= 0xdfff)) {
                continue;
            }
            int size = viewTextBytes(cp);
            if ((maxCodePoints >= 0 && count >= maxCodePoints) || bytes + size > maxBytes) break;
            out.appendCodePoint(cp);
            count++;
            bytes += size;
        }
        return out.toString();
    }

    /**
     * The InputFilter rule for a text input: fits the inserted source[start, end) into
     * what dest keeps around it. Returns null when the insertion already fits.
     */
    static CharSequence filterViewText(CharSequence source, int start, int end, CharSequence dest, int dstart, int dend,
            boolean multiline, int maxLength) {
        int keptCount = Character.codePointCount(dest, 0, dest.length()) - Character.codePointCount(dest, dstart, dend);
        int keptBytes = viewTextBytes(dest, 0, dest.length()) - viewTextBytes(dest, dstart, dend);
        CharSequence inserted = source.subSequence(start, end);
        String fitted = fitViewText(inserted, multiline, maxLength > 0 ? Math.max(0, maxLength - keptCount) : -1,
                Math.max(0, VIEW_TEXT_MAX_BYTES - keptBytes));
        return fitted.contentEquals(inserted) ? null : fitted;
    }

    static double applyRubberBand(double value, double min, double max, boolean rubberBand) {
        if (value < min) {
            if (!rubberBand) return min;
            double over = min - value;
            return min - (1.0 - 1.0 / (1.0 + over / 120.0)) * 72.0;
        }
        if (value > max) {
            if (!rubberBand) return max;
            double over = value - max;
            return max + (1.0 - 1.0 / (1.0 + over / 120.0)) * 72.0;
        }
        return value;
    }

    /** Formats a number as Go's strconv.FormatFloat(v, 'f', -1, 64) does. */
    static String formatViewNumber(double v) {
        if (v == Math.rint(v) && Math.abs(v) < 1e15) return Long.toString((long) v);
        return new java.math.BigDecimal(Double.toString(v)).stripTrailingZeros().toPlainString();
    }

    /** Clamps a slider value to [min, max] and its step, rounding away the step's float noise. */
    static double snapViewSlider(double value, double min, double max, double step) {
        double v = Math.max(min, Math.min(max, value));
        if (step <= 0) return v;
        v = min + Math.round((v - min) / step) * step;
        v = Math.max(min, Math.min(max, v));
        double scale = Math.pow(10, Math.max(viewDecimalPlaces(step), viewDecimalPlaces(min)));
        return Math.signum(v) * Math.round(Math.abs(v) * scale) / scale;
    }

    static int viewDecimalPlaces(double x) {
        String text = formatViewNumber(x);
        int dot = text.indexOf('.');
        return dot < 0 ? 0 : text.length() - dot - 1;
    }

    static double evaluateMotionBinding(double inputVal, double inMin, double inMax, double outMin, double outMax, boolean clamp) {
        double span = inMax - inMin;
        double t = Math.abs(span) > 1e-9 ? (inputVal - inMin) / span : 0.0;
        if (clamp) {
            t = Math.max(0.0, Math.min(1.0, t));
        }
        return outMin + (outMax - outMin) * t;
    }

    static int chooseMotionSnapIndex(double projectedX, double projectedY, double[][] snaps) {
        if (snaps == null || snaps.length == 0) return -1;
        int best = 0;
        double bestDist = Double.MAX_VALUE;
        for (int i = 0; i < snaps.length; i++) {
            double dx = projectedX - snaps[i][0];
            double dy = projectedY - snaps[i][1];
            double d = dx * dx + dy * dy;
            if (d < bestDist) {
                bestDist = d;
                best = i;
            }
        }
        return best;
    }

    // MARK: - Local state and animation sequences (pure, matching nativeui.LocalStore)

    /** A local-state value. */
    static final class LocalValue {
        final String type;
        final boolean bool;
        final double number;
        final String string;

        LocalValue(String type, boolean bool, double number, String string) {
            this.type = type;
            this.bool = bool;
            this.number = number;
            this.string = string == null ? "" : string;
        }

        static LocalValue declared(JSONObject decl) {
            return new LocalValue(decl.optString("type", ""), decl.optBoolean("bool", false), decl.optDouble("number", 0), decl.optString("string", ""));
        }

        boolean same(LocalValue o) {
            return o != null && type.equals(o.type) && bool == o.bool && number == o.number && string.equals(o.string);
        }

        boolean truthy() {
            switch (type) {
                case "bool": return bool;
                case "number": return number != 0;
                case "string": return !string.isEmpty();
                default: return false;
            }
        }

        /** The value as a text template shows it, numbers as Go's FormatFloat(x, 'f', -1, 64). */
        String text() {
            switch (type) {
                case "bool": return bool ? "true" : "false";
                case "number": return formatViewNumber(number);
                default: return string;
            }
        }
    }

    static boolean localConditionHolds(JSONObject c, LocalValue v) {
        double n = c.optDouble("number", 0);
        switch (c.optString("op", "")) {
            case "truthy": return v.truthy();
            case "falsy": return !v.truthy();
            case "eq":
            case "neq": {
                boolean same = false;
                if ("bool".equals(v.type)) same = v.bool == c.optBoolean("bool", false);
                else if ("number".equals(v.type)) same = v.number == n;
                else if ("string".equals(v.type)) same = v.string.equals(c.optString("string", ""));
                return same == "eq".equals(c.optString("op", ""));
            }
            case "gt": return "number".equals(v.type) && v.number > n;
            case "gte": return "number".equals(v.type) && v.number >= n;
            case "lt": return "number".equals(v.type) && v.number < n;
            case "lte": return "number".equals(v.type) && v.number <= n;
            default: return false;
        }
    }

    /** The value m makes of current, or null when m does not apply; control is a control's new value for "set". */
    static LocalValue nextLocalValue(LocalValue current, JSONObject m, LocalValue control) {
        switch (m.optString("op", "")) {
            case "toggle":
                if (!"bool".equals(current.type)) return null;
                return new LocalValue(current.type, !current.bool, current.number, current.string);
            case "set": {
                LocalValue src = control != null ? control
                        : new LocalValue(current.type, m.optBoolean("bool", false), m.optDouble("number", 0), m.optString("string", ""));
                if (!src.type.equals(current.type)) return null;
                return new LocalValue(current.type, src.bool, src.number, src.string);
            }
            case "increment":
            case "decrement": {
                if (!"number".equals(current.type)) return null;
                double step = m.optDouble("number", 0);
                if (step == 0) step = 1;
                if ("decrement".equals(m.optString("op", ""))) step = -step;
                return new LocalValue(current.type, current.bool, current.number + step, current.string);
            }
            case "cycle": {
                JSONArray cycle = m.optJSONArray("cycle");
                if (!"string".equals(current.type) || cycle == null || cycle.length() == 0) return null;
                int at = -1;
                for (int i = 0; i < cycle.length(); i++) {
                    if (current.string.equals(cycle.optString(i, ""))) { at = i; break; }
                }
                return new LocalValue(current.type, current.bool, current.number, cycle.optString((at + 1) % cycle.length(), ""));
            }
            default:
                return null;
        }
    }

    static String localScopeKey(JSONObject node, String parent, int index) {
        String id = node.optString("id", "");
        if (!id.isEmpty()) return "#" + id;
        if (parent.isEmpty()) return "/";
        return "/".equals(parent) ? "/" + index : parent + "/" + index;
    }

    /**
     * A node's reconcile identity in Go's tree: its parent's path, then "#" and its ID, or "~" and
     * its index among its unkeyed siblings, hidden ones counted. Keyed siblings are not counted, so
     * Go adding or removing one leaves an unkeyed control's path, and its view, as they were.
     */
    static String localSourcePath(String parent, String seg) {
        if (parent.isEmpty()) return "/";
        return ("/".equals(parent) ? "/" : parent + "/") + seg;
    }

    static boolean hasLocalState(JSONObject node) {
        JSONObject state = node.optJSONObject("localState");
        return state != null && state.keys().hasNext();
    }

    static boolean hasSequence(JSONObject node) {
        JSONObject anim = node.optJSONObject("animation");
        JSONArray seq = anim == null ? null : anim.optJSONArray("sequence");
        return seq != null && seq.length() > 0;
    }

    /** Whether a tree declares local state or runs a sequence anywhere. */
    static boolean usesLocal(JSONObject node) {
        if (node == null) return false;
        if (hasLocalState(node) || hasSequence(node)) return true;
        JSONArray kids = node.optJSONArray("children");
        for (int i = 0; kids != null && i < kids.length(); i++) {
            if (usesLocal(kids.optJSONObject(i))) return true;
        }
        return false;
    }

    private static final java.util.regex.Pattern LOCAL_TEMPLATE_TOKEN = java.util.regex.Pattern.compile("\\{\\{([A-Za-z0-9_.:-]+)\\}\\}");

    /** Keeps the local-state values of one mounted view tree. */
    static final class LocalStore {
        private static final class Entry {
            JSONObject decl;
            LocalValue value;
            Entry(JSONObject decl, LocalValue value) { this.decl = decl; this.value = value; }
        }

        private final Map<String, Map<String, Entry>> scopes = new HashMap<>();

        private static LocalValue clamp(LocalValue v, JSONObject decl) {
            if (!"number".equals(v.type)) return v;
            double n = Math.max(-1e9, Math.min(1e9, v.number));
            if (decl.has("min")) n = Math.max(decl.optDouble("min", n), n);
            if (decl.has("max")) n = Math.min(decl.optDouble("max", n), n);
            return new LocalValue(v.type, v.bool, n, v.string);
        }

        /** Records root's declarations: new keys start at their value, "server" keys take a changed one, the rest keep theirs. */
        void sync(JSONObject root) {
            Set<String> seen = new HashSet<>();
            if (root != null) syncNode(root, localScopeKey(root, "", 0), seen);
            scopes.keySet().retainAll(seen);
        }

        private void syncNode(JSONObject node, String key, Set<String> seen) {
            if (hasLocalState(node)) {
                seen.add(key);
                JSONObject state = node.optJSONObject("localState");
                Map<String, Entry> vars = scopes.get(key);
                if (vars == null) {
                    vars = new HashMap<>();
                    scopes.put(key, vars);
                }
                Set<String> names = new HashSet<>();
                for (Iterator<String> it = state.keys(); it.hasNext(); ) names.add(it.next());
                vars.keySet().retainAll(names);
                for (String name : names) {
                    JSONObject decl = state.optJSONObject(name);
                    if (decl == null) continue;
                    Entry e = vars.get(name);
                    if (e == null || !e.decl.optString("type", "").equals(decl.optString("type", ""))) {
                        vars.put(name, new Entry(decl, LocalValue.declared(decl)));
                        continue;
                    }
                    if ("server".equals(decl.optString("reconcile", "")) && !LocalValue.declared(e.decl).same(LocalValue.declared(decl))) {
                        e.value = LocalValue.declared(decl);
                    }
                    e.decl = decl;
                    e.value = clamp(e.value, decl);
                }
            }
            JSONArray kids = node.optJSONArray("children");
            for (int i = 0; kids != null && i < kids.length(); i++) {
                JSONObject child = kids.optJSONObject(i);
                if (child != null) syncNode(child, localScopeKey(child, key, i), seen);
            }
        }

        private String scopeOf(List<String> chain, String key) {
            for (int i = chain.size() - 1; i >= 0; i--) {
                Map<String, Entry> vars = scopes.get(chain.get(i));
                if (vars != null && vars.containsKey(key)) return chain.get(i);
            }
            return "";
        }

        private LocalValue valueOf(List<String> chain, String key) {
            String scope = scopeOf(chain, key);
            Entry e = scope.isEmpty() ? null : scopes.get(scope).get(key);
            return e == null ? null : e.value;
        }

        /** The value of key in scope, or null. */
        LocalValue value(String scope, String key) {
            Map<String, Entry> vars = scopes.get(scope);
            Entry e = vars == null ? null : vars.get(key);
            return e == null ? null : e.value;
        }

        /**
         * The tree root shows: nodes whose visible condition fails are left out; text, checked,
         * selected, open and active styles follow their bindings; mutations carry the scope that
         * declares their key; sequences carry their node's key as runKey and their trigger value.
         */
        JSONObject resolve(JSONObject root) {
            if (root == null) return null;
            return resolveNode(root, localScopeKey(root, "", 0), new ArrayList<>(), localSourcePath("", ""));
        }

        private static JSONObject copy(JSONObject node) {
            JSONObject out = new JSONObject();
            for (Iterator<String> it = node.keys(); it.hasNext(); ) {
                String k = it.next();
                try {
                    out.put(k, node.opt(k));
                } catch (JSONException ignored) {
                }
            }
            return out;
        }

        private JSONObject scoped(JSONObject m, List<String> chain) {
            if (m == null) return null;
            JSONObject out = copy(m);
            try {
                out.put("scope", scopeOf(chain, m.optString("key", "")));
            } catch (JSONException ignored) {
            }
            return out;
        }

        private JSONObject resolveNode(JSONObject node, String key, List<String> parentChain, String source) {
            List<String> chain = parentChain;
            if (hasLocalState(node)) {
                chain = new ArrayList<>(parentChain);
                chain.add(key);
            }
            JSONObject out = copy(node);
            try {
                out.put("_localSourceKey", source);
                JSONObject b = node.optJSONObject("bindings");
                if (b != null) {
                    JSONObject visible = b.optJSONObject("visible");
                    if (visible != null) {
                        LocalValue v = valueOf(chain, visible.optString("key", ""));
                        if (v != null && !localConditionHolds(visible, v)) return null;
                    }
                    String template = b.optString("textTemplate", "");
                    if (!template.isEmpty()) {
                        java.util.regex.Matcher match = LOCAL_TEMPLATE_TOKEN.matcher(template);
                        StringBuilder text = new StringBuilder();
                        int last = 0;
                        while (match.find()) {
                            LocalValue v = valueOf(chain, match.group(1));
                            text.append(template, last, match.start()).append(v == null ? match.group() : v.text());
                            last = match.end();
                        }
                        text.append(template.substring(last));
                        putOrRemoveString(out, "text".equals(node.optString("kind", "")) ? "text" : "label", text.toString());
                    }
                    LocalValue checked = bound(chain, b.optString("checkedKey", ""), "bool");
                    if (checked != null) {
                        if (checked.bool) out.put("checked", true); else out.remove("checked");
                    }
                    LocalValue selected = bound(chain, b.optString("selectedKey", ""), "string");
                    if (selected != null) putOrRemoveString(out, "selected", selected.string);
                    LocalValue open = bound(chain, b.optString("openKey", ""), "bool");
                    if (open != null) {
                        if (open.bool) out.put("open", true); else out.remove("open");
                    }
                    JSONObject when = b.optJSONObject("activeWhen");
                    LocalValue whenValue = when == null ? null : valueOf(chain, when.optString("key", ""));
                    if (whenValue != null && localConditionHolds(when, whenValue)) {
                        out.put("style", merged(node.optJSONObject("style"), b.optJSONObject("activeStyle")));
                        out.put("typography", merged(node.optJSONObject("typography"), b.optJSONObject("activeTypography")));
                        if (out.optJSONObject("style") != null && !out.optJSONObject("style").keys().hasNext()) out.remove("style");
                        if (out.optJSONObject("typography") != null && !out.optJSONObject("typography").keys().hasNext()) out.remove("typography");
                    }
                }
                if (node.optJSONObject("localMutation") != null) out.put("localMutation", scoped(node.optJSONObject("localMutation"), chain));
                if (node.optJSONObject("dismissLocalMutation") != null) out.put("dismissLocalMutation", scoped(node.optJSONObject("dismissLocalMutation"), chain));
                JSONObject g = node.optJSONObject("gestures");
                if (g != null) {
                    JSONObject gc = copy(g);
                    for (String name : new String[] { "onTap", "onHold", "onMultiTap", "onSwipe" }) {
                        JSONObject a = g.optJSONObject(name);
                        if (a != null && a.optJSONObject("localMutation") != null) {
                            JSONObject ac = copy(a);
                            ac.put("localMutation", scoped(a.optJSONObject("localMutation"), chain));
                            gc.put(name, ac);
                        }
                    }
                    out.put("gestures", gc);
                }
                if (hasSequence(node)) {
                    JSONObject a = node.optJSONObject("animation");
                    JSONObject ac = copy(a);
                    JSONArray steps = a.optJSONArray("sequence");
                    JSONArray sc = new JSONArray();
                    for (int i = 0; i < steps.length(); i++) {
                        JSONObject step = steps.optJSONObject(i);
                        if (step != null && step.optJSONObject("onComplete") != null) {
                            JSONObject stc = copy(step);
                            stc.put("onComplete", scoped(step.optJSONObject("onComplete"), chain));
                            step = stc;
                        }
                        sc.put(step);
                    }
                    ac.put("sequence", sc);
                    if (a.optJSONObject("onComplete") != null) ac.put("onComplete", scoped(a.optJSONObject("onComplete"), chain));
                    ac.put("runKey", key);
                    String trigger = a.optString("triggerKey", "");
                    if (!trigger.isEmpty()) {
                        LocalValue v = valueOf(chain, trigger);
                        ac.put("triggerValue", v == null ? "" : v.type + ":" + v.text());
                    }
                    out.put("animation", ac);
                }
                JSONArray kids = node.optJSONArray("children");
                if (kids != null) {
                    JSONArray next = new JSONArray();
                    int unkeyed = 0;
                    for (int i = 0; i < kids.length(); i++) {
                        JSONObject child = kids.optJSONObject(i);
                        if (child == null) continue;
                        String id = child.optString("id", "");
                        String seg = id.isEmpty() ? "~" + unkeyed++ : "#" + id;
                        JSONObject r = resolveNode(child, localScopeKey(child, key, i), chain, localSourcePath(source, seg));
                        if (r != null) next.put(r);
                    }
                    if (next.length() == 0) out.remove("children"); else out.put("children", next);
                }
            } catch (JSONException ignored) {
            }
            return out;
        }

        private LocalValue bound(List<String> chain, String key, String type) {
            if (key.isEmpty()) return null;
            LocalValue v = valueOf(chain, key);
            return v != null && type.equals(v.type) ? v : null;
        }

        private static JSONObject merged(JSONObject base, JSONObject over) {
            JSONObject out = base == null ? new JSONObject() : copy(base);
            if (over == null) return out;
            for (Iterator<String> it = over.keys(); it.hasNext(); ) {
                String k = it.next();
                try {
                    out.put(k, over.opt(k));
                } catch (JSONException ignored) {
                }
            }
            return out;
        }

        /** Runs m, annotated by resolve, with control as a control's new value; reports whether a value changed. */
        boolean apply(JSONObject m, LocalValue control) {
            if (m == null) return false;
            Map<String, Entry> vars = scopes.get(m.optString("scope", ""));
            Entry e = vars == null ? null : vars.get(m.optString("key", ""));
            if (e == null) return false;
            LocalValue next = nextLocalValue(e.value, m, control);
            if (next == null) return false;
            next = clamp(next, e.decl);
            if (next.same(e.value)) return false;
            e.value = next;
            return true;
        }
    }

    // Sequence poses: {scale, rotation, rotationY, x, y, opacity}.

    static double seqStepMs(JSONObject step) {
        double ms = step.optDouble("durationMs", 0);
        return ms > 0 ? ms : 300;
    }

    static double seqSpring(double t, double damping) {
        if (t <= 0) return 0;
        if (t >= 1) return 1;
        double zeta = Math.max(0.1, Math.min(1, damping == 0 ? 0.72 : damping));
        double omega = Math.max(12, 6 / zeta);
        if (zeta >= 0.999) return 1 - Math.exp(-omega * t) * (1 + omega * t);
        double wd = omega * Math.sqrt(1 - zeta * zeta);
        return 1 - Math.exp(-zeta * omega * t) * (Math.cos(wd * t) + (zeta * omega / wd) * Math.sin(wd * t));
    }

    static double[] seqTarget(double[] from, JSONObject step) {
        double[] to = from.clone();
        double rot = step.optDouble("rotationDeg", 0);
        switch (step.optString("kind", "")) {
            case "fade-out":
                to[5] = step.has("opacity") ? step.optDouble("opacity", 0) : 0;
                break;
            case "pulse":
                break;
            case "spin":
                to[1] += rot == 0 ? 360 : rot;
                break;
            case "flip-y":
                to[2] += rot == 0 ? 360 : rot;
                break;
            default: {
                double scale = step.optDouble("scale", 0);
                to = new double[] { scale == 0 ? 1 : scale, rot, from[2], step.optDouble("offsetX", 0), step.optDouble("offsetY", 0),
                        step.has("opacity") ? step.optDouble("opacity", 1) : 1 };
            }
        }
        return to;
    }

    static double[] seqSample(double[] from, double[] to, JSONObject step, double t) {
        String kind = step.optString("kind", "");
        if ("pulse".equals(kind)) {
            double[] out = to.clone();
            double scale = step.optDouble("scale", 0);
            if (scale == 0) scale = 1.15;
            out[0] = from[0] * (1 + (scale - 1) * Math.sin(Math.PI * t));
            return out;
        }
        double e = t;
        if ("spring".equals(kind)) e = seqSpring(t, step.optDouble("damping", 0));
        else if ("ease-out".equals(kind) || "fade-out".equals(kind)) e = 1 - Math.pow(1 - t, 3);
        else if ("ease-in-out".equals(kind) || "flip-y".equals(kind)) e = t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
        double[] out = new double[6];
        for (int i = 0; i < 6; i++) out[i] = from[i] + (to[i] - from[i]) * e;
        out[0] = Math.max(0, out[0]);
        out[5] = Math.max(0, Math.min(1, out[5]));
        return out;
    }

    /** The pose of steps elapsedMs after they started, with the number of steps ended as element 6. */
    static double[] seqPoseAt(JSONArray steps, double elapsedMs) {
        double[] pose = { 1, 0, 0, 0, 0, 1 };
        double at = 0;
        int n = steps == null ? 0 : steps.length();
        for (int i = 0; i < n; i++) {
            JSONObject step = steps.optJSONObject(i);
            if (step == null) continue;
            double start = at + Math.max(0, step.optDouble("delayMs", 0));
            double end = start + seqStepMs(step);
            double[] to = seqTarget(pose, step);
            if (elapsedMs < end) {
                double[] shown = elapsedMs <= start ? pose : seqSample(pose, to, step, (elapsedMs - start) / (end - start));
                return new double[] { shown[0], shown[1], shown[2], shown[3], shown[4], shown[5], i };
            }
            pose = to;
            at = end;
        }
        return new double[] { pose[0], pose[1], pose[2], pose[3], pose[4], pose[5], n };
    }

    /**
     * Runs the sequences of one tree: starts each that appears, changes or whose trigger moves,
     * holds final poses, and reports completions in order. Times are in milliseconds.
     */
    static final class SeqRunner {
        static final class Run {
            JSONObject anim;
            String spec;
            String trigger;
            double start;
            boolean running, ran, reduced;
            int fired, run;
        }

        /** A completion owed: step index, or the sequence length for the animation's own. */
        static final class Due {
            final String key;
            final int run, step;
            Due(String key, int run, int step) { this.key = key; this.run = run; this.step = step; }
        }

        final Map<String, Run> runs = new LinkedHashMap<>();

        private static void start(Run r, double now, boolean reduced) {
            r.start = now;
            r.running = true;
            r.ran = true;
            r.fired = 0;
            r.run++;
            r.reduced = reduced;
        }

        /** Takes the resolved animations of the mounted tree, in tree order, by runKey. */
        void sync(List<JSONObject> anims, double now, boolean reduced) {
            Set<String> seen = new HashSet<>();
            for (JSONObject a : anims) {
                String key = a.optString("runKey", "");
                if (key.isEmpty()) continue;
                seen.add(key);
                JSONObject bare = LocalStore.copy(a);
                bare.remove("triggerValue");
                String spec = bare.toString();
                String trigger = a.optString("triggerValue", "");
                boolean waits = !a.optString("triggerKey", "").isEmpty();
                Run r = runs.get(key);
                if (r == null) {
                    r = new Run();
                    r.anim = a;
                    r.spec = spec;
                    r.trigger = trigger;
                    runs.put(key, r);
                    if (!waits) start(r, now, reduced);
                    continue;
                }
                r.anim = a;
                if (!r.spec.equals(spec)) {
                    r.spec = spec;
                    r.trigger = trigger;
                    r.running = false;
                    r.ran = false;
                    r.run++;
                    if (!waits) start(r, now, reduced);
                } else if (waits && !r.trigger.equals(trigger)) {
                    r.trigger = trigger;
                    start(r, now, reduced);
                }
            }
            runs.keySet().retainAll(seen);
        }

        /** The pose key's sequence holds now, or null for rest. */
        double[] pose(String key, double now) {
            Run r = runs.get(key);
            if (r == null || !r.ran) return null;
            JSONArray steps = r.anim.optJSONArray("sequence");
            double[] fin = seqPoseAt(steps, Double.POSITIVE_INFINITY);
            if (r.reduced) return new double[] { 1, 0, 0, 0, 0, fin[5], fin[6] };
            return r.running ? seqPoseAt(steps, now - r.start) : fin;
        }

        /** Moves runs to now and returns the completions due, in order. */
        List<Due> step(double now) {
            List<Due> due = new ArrayList<>();
            for (Map.Entry<String, Run> entry : runs.entrySet()) {
                Run r = entry.getValue();
                if (!r.running) continue;
                JSONArray steps = r.anim.optJSONArray("sequence");
                int n = steps == null ? 0 : steps.length();
                int done = r.reduced ? n : (int) seqPoseAt(steps, now - r.start)[6];
                int events = done == n ? n + 1 : done;
                while (r.fired < events) due.add(new Due(entry.getKey(), r.run, r.fired++));
                if (r.fired > n) r.running = false;
            }
            return due;
        }

        /** The run a completion belongs to, while it is still current. */
        Run current(Due d) {
            Run r = runs.get(d.key);
            return r != null && r.run == d.run ? r : null;
        }

        boolean running() {
            for (Run r : runs.values()) if (r.running) return true;
            return false;
        }

        void clear() {
            runs.clear();
        }
    }

    static JSONObject applyPatchToNode(JSONObject base, JSONObject patch) {
        if (base == null || patch == null) return null;
        try {
            JSONObject replaceRoot = patch.optJSONObject("replaceRoot");
            if (replaceRoot != null) {
                return deepCopyObject(replaceRoot);
            }
            JSONArray ops = patch.optJSONArray("ops");
            if (ops == null || ops.length() == 0) {
                return shallowCopyObject(base);
            }
            IdentityHashMap<Object, Boolean> owned = new IdentityHashMap<>();
            JSONObject rootCopy = shallowCopyObject(base);
            owned.put(rootCopy, Boolean.TRUE);
            for (int i = 0; i < ops.length(); i++) {
                JSONObject op = ops.optJSONObject(i);
                if (op == null) return null;
                String kind = op.optString("op", "");
                JSONArray path = op.optJSONArray("path");
                int pathLen = path == null ? 0 : path.length();

                if ("replace".equals(kind)) {
                    JSONObject replacement = op.optJSONObject("node");
                    if (replacement == null) return null;
                    JSONObject cloned = deepCopyObject(replacement);
                    if (pathLen == 0) {
                        rootCopy = cloned;
                        owned.put(rootCopy, Boolean.TRUE);
                        continue;
                    }
                    JSONObject parent = resolveOwnedPath(rootCopy, path, pathLen - 1, owned);
                    if (parent == null) return null;
                    JSONArray children = ensureOwnedChildren(parent, owned);
                    int idx = path.optInt(pathLen - 1, -1);
                    if (children == null || idx < 0 || idx >= children.length()) return null;
                    children.put(idx, cloned);
                    owned.put(cloned, Boolean.TRUE);
                    continue;
                }

                JSONObject target = resolveOwnedPath(rootCopy, path, pathLen, owned);
                if (target == null) return null;

                switch (kind) {
                    case "set-text":
                        putOrRemoveString(target, "text", op.optString("text", ""));
                        break;
                    case "set-label":
                        putOrRemoveString(target, "label", op.optString("label", ""));
                        break;
                    case "set-checked":
                        if (!op.has("checked")) return null;
                        if (op.optBoolean("checked", false)) target.put("checked", true);
                        else target.remove("checked");
                        break;
                    case "set-disabled":
                        if (!op.has("disabled")) return null;
                        if (op.optBoolean("disabled", false)) target.put("disabled", true);
                        else target.remove("disabled");
                        break;
                    case "set-style":
                        putOrRemoveObject(target, "style", op.optBoolean("clearStyle", false) ? null : op.optJSONObject("style"));
                        break;
                    case "set-typography":
                        putOrRemoveObject(target, "typography", op.optBoolean("clearTypography", false) ? null : op.optJSONObject("typography"));
                        break;
                    case "set-gestures":
                        putOrRemoveString(target, "action", op.optString("action", ""));
                        putOrRemoveObject(target, "values", op.optJSONObject("values"));
                        putOrRemoveString(target, "destination", op.optString("destination", ""));
                        putOrRemoveObject(target, "localMutation", op.optJSONObject("localMutation"));
                        putOrRemoveObject(target, "gestures", op.optBoolean("clearGestures", false) ? null : op.optJSONObject("gestures"));
                        break;
                    case "set-animation":
                        putOrRemoveObject(target, "animation", op.optBoolean("clearAnimation", false) ? null : op.optJSONObject("animation"));
                        break;
                    case "set-vector":
                        putOrRemoveString(target, "pathData", op.optString("pathData", ""));
                        putOrRemoveString(target, "tintHex", op.optString("tintHex", ""));
                        double thick = op.optDouble("thickness", 0.0);
                        if (thick > 0.0) target.put("thickness", thick);
                        else target.remove("thickness");
                        break;
                    case "set-accessibility":
                        putOrRemoveString(target, "accessibilityLabel", op.optString("accessibilityLabel", ""));
                        putOrRemoveString(target, "accessibilityHint", op.optString("accessibilityHint", ""));
                        putOrRemoveString(target, "accessibilityId", op.optString("accessibilityId", ""));
                        break;
                    case "set-image":
                        putOrRemoveString(target, "imageSource", op.optString("imageSource", ""));
                        putOrRemoveString(target, "contentMode", op.optString("contentMode", ""));
                        putOrRemoveString(target, "placeholderHex", op.optString("placeholderHex", ""));
                        break;
                    case "set-value":
                        putOrRemoveString(target, "value", op.optString("value", ""));
                        putOrRemoveString(target, "placeholder", op.optString("placeholder", ""));
                        if (op.optBoolean("secure", false)) target.put("secure", true);
                        else target.remove("secure");
                        putOrRemoveString(target, "keyboard", op.optString("keyboard", ""));
                        int maxLength = op.optInt("maxLength", 0);
                        if (maxLength > 0) target.put("maxLength", maxLength);
                        else target.remove("maxLength");
                        putOrRemoveString(target, "changeAction", op.optString("changeAction", ""));
                        break;
                    case "set-slider":
                        for (String key : new String[] { "sliderValue", "min", "max", "step" }) {
                            double number = op.optDouble(key, 0.0);
                            if (Double.isNaN(number) || Double.isInfinite(number)) return null;
                            if (number != 0.0) target.put(key, number);
                            else target.remove(key);
                        }
                        break;
                    case "set-picker": {
                        JSONArray options = op.optJSONArray("options");
                        if (options == null || options.length() == 0) {
                            target.remove("options");
                        } else {
                            JSONArray copy = new JSONArray();
                            for (int c = 0; c < options.length(); c++) {
                                JSONObject option = options.optJSONObject(c);
                                if (option == null) return null;
                                copy.put(deepCopyObject(option));
                            }
                            target.put("options", copy);
                        }
                        putOrRemoveString(target, "selected", op.optString("selected", ""));
                        break;
                    }
                    case "set-open":
                        if (!op.has("open")) return null;
                        if (op.optBoolean("open", false)) target.put("open", true);
                        else target.remove("open");
                        putOrRemoveString(target, "backdropHex", op.optString("backdropHex", ""));
                        putOrRemoveString(target, "dismissAction", op.optString("dismissAction", ""));
                        putOrRemoveObject(target, "dismissLocalMutation", op.optJSONObject("dismissLocalMutation"));
                        break;
                    case "set-local-state": {
                        JSONObject state = op.optJSONObject("localState");
                        putOrRemoveObject(target, "localState", state != null && state.keys().hasNext() ? state : null);
                        break;
                    }
                    case "set-bindings":
                        putOrRemoveObject(target, "bindings", op.optJSONObject("bindings"));
                        break;
                    case "remove": {
                        JSONArray children = target.optJSONArray("children");
                        if (!op.has("index")) return null;
                        int idx = op.optInt("index", -1);
                        if (children == null || idx < 0 || idx >= children.length()) return null;
                        JSONArray next = new JSONArray();
                        for (int c = 0; c < children.length(); c++) {
                            if (c != idx) next.put(children.get(c));
                        }
                        if (next.length() == 0) {
                            target.remove("children");
                        } else {
                            target.put("children", next);
                            owned.put(next, Boolean.TRUE);
                        }
                        break;
                    }
                    case "insert": {
                        JSONObject node = op.optJSONObject("node");
                        if (!op.has("index")) return null;
                        int idx = op.optInt("index", -1);
                        JSONArray children = target.optJSONArray("children");
                        int len = children == null ? 0 : children.length();
                        if (node == null || idx < 0 || idx > len) return null;
                        JSONObject cloned = deepCopyObject(node);
                        JSONArray next = new JSONArray();
                        for (int c = 0; c < idx; c++) next.put(children.get(c));
                        next.put(cloned);
                        for (int c = idx; c < len; c++) next.put(children.get(c));
                        target.put("children", next);
                        owned.put(next, Boolean.TRUE);
                        owned.put(cloned, Boolean.TRUE);
                        break;
                    }
                    case "reorder": {
                        JSONArray children = target.optJSONArray("children");
                        JSONArray order = op.optJSONArray("order");
                        if (children == null || order == null || order.length() != children.length()) return null;
                        int n = children.length();
                        boolean[] seen = new boolean[n];
                        JSONArray next = new JSONArray();
                        for (int c = 0; c < n; c++) {
                            int src = order.optInt(c, -1);
                            if (src < 0 || src >= n || seen[src]) return null;
                            seen[src] = true;
                            next.put(children.get(src));
                        }
                        target.put("children", next);
                        owned.put(next, Boolean.TRUE);
                        break;
                    }
                    default:
                        return null;
                }
            }
            return rootCopy;
        } catch (JSONException e) {
            return null;
        }
    }

    private static JSONObject shallowCopyObject(JSONObject src) throws JSONException {
        JSONObject out = new JSONObject();
        for (Iterator<String> it = src.keys(); it.hasNext(); ) {
            String k = it.next();
            out.put(k, src.opt(k));
        }
        return out;
    }

    private static JSONArray shallowCopyArray(JSONArray src) throws JSONException {
        JSONArray out = new JSONArray();
        for (int i = 0; i < src.length(); i++) {
            out.put(src.get(i));
        }
        return out;
    }

    private static JSONObject deepCopyObject(JSONObject src) throws JSONException {
        JSONObject out = new JSONObject();
        for (Iterator<String> it = src.keys(); it.hasNext(); ) {
            String k = it.next();
            out.put(k, deepCopyValue(src.opt(k)));
        }
        return out;
    }

    private static JSONArray deepCopyArray(JSONArray src) throws JSONException {
        JSONArray out = new JSONArray();
        for (int i = 0; i < src.length(); i++) {
            out.put(deepCopyValue(src.get(i)));
        }
        return out;
    }

    private static Object deepCopyValue(Object value) throws JSONException {
        if (value instanceof JSONObject) return deepCopyObject((JSONObject) value);
        if (value instanceof JSONArray) return deepCopyArray((JSONArray) value);
        return value;
    }

    private static JSONArray ensureOwnedChildren(JSONObject parent, IdentityHashMap<Object, Boolean> owned) throws JSONException {
        JSONArray children = parent.optJSONArray("children");
        if (children == null) return null;
        if (!owned.containsKey(children)) {
            children = shallowCopyArray(children);
            parent.put("children", children);
            owned.put(children, Boolean.TRUE);
        }
        return children;
    }

    private static JSONObject resolveOwnedPath(JSONObject root, JSONArray path, int depth, IdentityHashMap<Object, Boolean> owned) throws JSONException {
        JSONObject cur = root;
        for (int i = 0; i < depth; i++) {
            int idx = path.optInt(i, -1);
            JSONArray children = ensureOwnedChildren(cur, owned);
            if (children == null || idx < 0 || idx >= children.length()) return null;
            JSONObject child = children.optJSONObject(idx);
            if (child == null) return null;
            if (!owned.containsKey(child)) {
                child = shallowCopyObject(child);
                children.put(idx, child);
                owned.put(child, Boolean.TRUE);
            }
            cur = child;
        }
        return cur;
    }

    static boolean jsonNodeEquals(Object a, Object b) {
        if (a == b) return true;
        if (a == null || b == null) return false;
        if (a instanceof JSONObject && b instanceof JSONObject) {
            JSONObject oa = (JSONObject) a;
            JSONObject ob = (JSONObject) b;
            int countA = 0;
            for (Iterator<String> it = oa.keys(); it.hasNext(); ) {
                String k = it.next();
                countA++;
                if (!ob.has(k)) return false;
                if (!jsonNodeEquals(oa.opt(k), ob.opt(k))) return false;
            }
            int countB = 0;
            for (Iterator<String> it = ob.keys(); it.hasNext(); ) {
                it.next();
                countB++;
            }
            return countA == countB;
        }
        if (a instanceof JSONArray && b instanceof JSONArray) {
            JSONArray aa = (JSONArray) a;
            JSONArray ab = (JSONArray) b;
            if (aa.length() != ab.length()) return false;
            try {
                for (int i = 0; i < aa.length(); i++) {
                    if (!jsonNodeEquals(aa.get(i), ab.get(i))) return false;
                }
            } catch (JSONException e) {
                return false;
            }
            return true;
        }
        if (a instanceof Number && b instanceof Number) {
            if ((a instanceof Integer || a instanceof Long) && (b instanceof Integer || b instanceof Long)) {
                return ((Number) a).longValue() == ((Number) b).longValue();
            }
            return Double.compare(((Number) a).doubleValue(), ((Number) b).doubleValue()) == 0;
        }
        return a.equals(b);
    }

    private static void putOrRemoveString(JSONObject obj, String key, String value) throws JSONException {
        if (value == null || value.isEmpty()) obj.remove(key);
        else obj.put(key, value);
    }

    private static void putOrRemoveObject(JSONObject obj, String key, JSONObject value) throws JSONException {
        if (value == null) obj.remove(key);
        else obj.put(key, deepCopyObject(value));
    }
}
