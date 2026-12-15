package dev.gofastr.nativeui;

import android.animation.Animator;
import android.animation.AnimatorListenerAdapter;
import android.animation.ObjectAnimator;
import android.animation.TimeInterpolator;
import android.animation.ValueAnimator;
import android.content.Context;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.ColorDrawable;
import android.graphics.drawable.GradientDrawable;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.HapticFeedbackConstants;
import android.view.MotionEvent;
import android.view.VelocityTracker;
import android.view.View;
import android.view.ViewGroup;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.animation.LinearInterpolator;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Switch;
import android.widget.TextView;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.BiConsumer;
import java.util.function.Consumer;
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

    private BiConsumer<String, Map<String, String>> onAction;
    private Consumer<String> onDestination;
    private ComponentMount onMountComponent;
    private final Map<String, View> scrollViewsById = new HashMap<>();
    private final Map<String, int[]> savedScrollOffsets = new HashMap<>();
    private final Map<String, MountedOneShotAnim> mountedOneShotAnims = new HashMap<>();
    private final Set<String> seenOneShotAnimIds = new HashSet<>();
    private final Map<String, MountedNode> mountedById = new HashMap<>();
    private final List<MountedNode> motionNodes = new ArrayList<>();
    private MountedNode rootMounted = null;
    private JSONObject currentTree = null;
    private JSONObject currentTheme = null;
    private String lastThemeSerialized = "";
    private String lastSerialized = "";
    private boolean dragActive = false;
    private long lastDragEndMs = 0L;
    private ActiveHold activeHold = null;
    private long lastHoldEndMs = 0L;
    private boolean rebuilding = false;
    private Object animatorScaleListener = null;
    private boolean lastReducedMotion = false;
    /** TalkBack custom action ids: outside the standard action bits and android.R.id ranges. */
    private static final int A11Y_ACTION_BASE = 0x7E5A0000;

    private static final class MountedNode {
        JSONObject node;
        String serialized;
        final String key;
        final String kind;
        final View view;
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
        boolean motionInitialized = false;
        boolean motionPressActive = false;
        ValueAnimator motionAnimator = null;
        String appliedAnimKey = "";
        /** A disabled gestured node keeps its touches but sends no action from touch, keys or TalkBack. */
        boolean actionsDisabled = false;
        String hint = "";
        NodeAccessibilityDelegate accessibilityDelegate;

        MountedNode(JSONObject node, String serialized, View view) {
            this.node = node;
            this.serialized = serialized;
            String id = node.optString("id", "");
            this.key = id.isEmpty() ? null : id;
            this.kind = node.optString("kind", "box");
            this.view = view;
        }
    }

    private static final class ActiveHold {
        final float startRawX;
        final float startRawY;
        final float cancelPx;
        final String action;
        final Map<String, String> values;
        final long repeatMs;
        boolean fired = false;
        Runnable startTask;
        Runnable repeatTask;

        ActiveHold(float startRawX, float startRawY, float cancelPx, String action, Map<String, String> values, long repeatMs) {
            this.startRawX = startRawX;
            this.startRawY = startRawY;
            this.cancelPx = cancelPx;
            this.action = action;
            this.values = values;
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
                boolean handled = super.dispatchTouchEvent(ev);
                return handled || activeHold != null;
            }
        };
        GofastrActivity.identify(this.root, VIEW_ID);
    }

    View view() {
        return root;
    }

    JSONObject currentTree() {
        return currentTree;
    }

    void bind(
            JSONObject screen,
            BiConsumer<String, Map<String, String>> onAction,
            Consumer<String> onDestination,
            ComponentMount onMountComponent) {
        this.onAction = onAction;
        this.onDestination = onDestination;
        this.onMountComponent = onMountComponent;
        watchAnimatorScale();
        JSONObject viewNode = screen == null ? null : screen.optJSONObject("view");
        JSONObject theme = screen == null ? null : screen.optJSONObject("theme");
        String themeSer = theme == null ? "" : theme.toString();
        String serialized = (viewNode == null ? "" : viewNode.toString()) + "|" + themeSer;
        if (serialized.equals(lastSerialized) && (viewNode == null || rootMounted != null)) {
            return;
        }
        reconcileTree(viewNode, theme, themeSer, serialized);
    }

    boolean applyPatch(JSONObject patch) {
        if (currentTree == null || patch == null) {
            return false;
        }
        JSONObject nextTree = applyPatchToNode(currentTree, patch);
        if (nextTree == null) {
            return false;
        }
        String themeSer = currentTheme == null ? "" : currentTheme.toString();
        String serialized = nextTree.toString() + "|" + themeSer;
        reconcileTree(nextTree, currentTheme, themeSer, serialized);
        return true;
    }

    private void reconcileTree(JSONObject viewNode, JSONObject theme, String themeSer, String serialized) {
        rebuilding = true;
        try {
            currentTree = viewNode;
            currentTheme = theme;
            lastSerialized = serialized;
            if (!themeSer.equals(lastThemeSerialized)) {
                lastThemeSerialized = themeSer;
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
            mountedById.clear();
            motionNodes.clear();
            seenOneShotAnimIds.clear();

            if (viewNode == null) {
                cancelAllAnimators();
                root.removeAllViews();
                rootMounted = null;
            } else {
                MountedNode oldRoot = rootMounted;
                MountedNode nextRoot = reconcileNode(oldRoot, viewNode);
                if (oldRoot == null || nextRoot.view != oldRoot.view) {
                    if (oldRoot != null) {
                        cancelSubtreeMotionAnimators(oldRoot);
                        root.removeView(oldRoot.view);
                    }
                    if (nextRoot.view.getParent() instanceof ViewGroup) {
                        ((ViewGroup) nextRoot.view.getParent()).removeView(nextRoot.view);
                    }
                    root.addView(nextRoot.view, new FrameLayout.LayoutParams(
                            ViewGroup.LayoutParams.MATCH_PARENT,
                            ViewGroup.LayoutParams.WRAP_CONTENT));
                }
                rootMounted = nextRoot;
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
        } finally {
            rebuilding = false;
        }
    }

    private void cancelAllAnimators() {
        for (ValueAnimator anim : animators) {
            anim.cancel();
        }
        animators.clear();
        if (rootMounted != null) {
            cancelSubtreeMotionAnimators(rootMounted);
        }
    }

    private void cancelSubtreeMotionAnimators(MountedNode node) {
        if (node == null) return;
        if (node.motionAnimator != null) {
            node.motionAnimator.cancel();
            node.motionAnimator = null;
        }
        for (MountedNode child : node.children) {
            cancelSubtreeMotionAnimators(child);
        }
    }

    private void clearLayout() {
        rebuilding = true;
        try {
            cancelAllAnimators();
            dropZones.clear();
            scrollViewsById.clear();
            mountedById.clear();
            motionNodes.clear();
            rootMounted = null;
            currentTree = null;
            currentTheme = null;
            lastThemeSerialized = "";
            root.removeAllViews();
            root.setBackground(null);
            lastSerialized = "";
        } finally {
            rebuilding = false;
        }
    }

    void clear() {
        cancelActiveHold(false);
        unwatchAnimatorScale();
        mountedOneShotAnims.clear();
        seenOneShotAnimIds.clear();
        savedScrollOffsets.clear();
        clearLayout();
    }

    private void beginHold(float startRawX, float startRawY, float cancelPx, long delayMs, long repeatMs, String action, Map<String, String> values) {
        cancelActiveHold(false);
        final ActiveHold hold = new ActiveHold(startRawX, startRawY, cancelPx, action, values, repeatMs);
        activeHold = hold;
        hold.repeatTask = () -> {
            if (activeHold != hold || dragActive) {
                return;
            }
            root.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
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
            lastHoldEndMs = System.currentTimeMillis();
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
                scrollViewsById.put(id, m.view);
            }
            JSONObject anim = node.optJSONObject("animation");
            if (anim != null) {
                String ak = anim.optString("kind", "");
                if ("spring".equals(ak) || "ease-out".equals(ak) || "fade-out".equals(ak)) {
                    seenOneShotAnimIds.add(id);
                }
            }
        } else if ("scroll".equals(m.kind)) {
            scrollViewsById.put("__scroll_" + scrollViewsById.size(), m.view);
        }
        JSONObject gestures = node.optJSONObject("gestures");
        if (gestures != null) {
            JSONObject drop = gestures.optJSONObject("dropTarget");
            if (drop != null) {
                String dropId = !id.isEmpty() ? id : "drop-" + dropZones.size();
                dropZones.add(new DropEntry(dropId, m.view, drop, node.optBoolean("disabled", false),
                        node.optString("accessibilityLabel", "").trim()));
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
        String nextSer = nextNode.toString();
        if (existing != null && canPatchInPlace(existing.node, nextNode)) {
            if (nextSer.equals(existing.serialized)) {
                registerSubtree(existing);
                return existing;
            }
            patchNodeInPlace(existing, nextNode, nextSer);
            return existing;
        }
        if (existing != null) {
            cancelSubtreeMotionAnimators(existing);
        }
        return buildMountedNode(nextNode, nextSer);
    }

    private MountedNode buildMountedNode(JSONObject node, String serialized) {
        String kind = node.optString("kind", "box");
        MountedNode mounted;
        switch (kind) {
            case "vstack":
                mounted = buildMountedStack(node, serialized, LinearLayout.VERTICAL);
                break;
            case "hstack":
                mounted = buildMountedStack(node, serialized, LinearLayout.HORIZONTAL);
                break;
            case "zstack":
                mounted = buildMountedZStack(node, serialized);
                break;
            case "scroll":
                mounted = buildMountedScroll(node, serialized);
                break;
            case "spacer":
                mounted = new MountedNode(node, serialized, new View(context));
                break;
            case "text":
                mounted = new MountedNode(node, serialized, buildText(node));
                break;
            case "button":
                mounted = new MountedNode(node, serialized, buildButton(node));
                break;
            case "badge":
                mounted = new MountedNode(node, serialized, buildBadge(node));
                break;
            case "switch":
                mounted = buildMountedSwitch(node, serialized);
                break;
            case "divider":
                mounted = new MountedNode(node, serialized, buildDivider(node));
                break;
            case "vector": {
                VectorIconView vv = buildVectorView(node);
                mounted = new MountedNode(node, serialized, vv);
                mounted.vectorView = vv;
                break;
            }
            case "slot":
                mounted = new MountedNode(node, serialized, buildSlot(node));
                break;
            default:
                mounted = buildMountedBox(node, serialized);
                break;
        }
        registerMounted(mounted);
        applyStyleAndGestures(mounted, node);
        applyAccessibility(mounted, node);
        JSONObject anim = node.optJSONObject("animation");
        mounted.appliedAnimKey = anim == null ? "" : anim.toString();
        applyAnimation(mounted.view, anim, node.optString("id", ""));
        return mounted;
    }

    private void patchNodeInPlace(MountedNode m, JSONObject next, String nextSer) {
        JSONObject prev = m.node;
        m.node = next;
        m.serialized = nextSer;
        String kind = m.kind;
        switch (kind) {
            case "vstack":
                patchStackLayout(m, (LinearLayout) m.view, next, LinearLayout.VERTICAL);
                break;
            case "hstack":
                patchStackLayout(m, (LinearLayout) m.view, next, LinearLayout.HORIZONTAL);
                break;
            case "zstack":
                patchZStackLayout(m, (FrameLayout) m.view, next);
                break;
            case "scroll": {
                boolean horizontal = "horizontal".equals(next.optString("axis"));
                JSONObject style = next.optJSONObject("style");
                boolean showInd = style != null && style.optBoolean("showsIndicator", false);
                if (horizontal && m.view instanceof HorizontalScrollView) {
                    ((HorizontalScrollView) m.view).setHorizontalScrollBarEnabled(showInd);
                } else if (!horizontal && m.view instanceof ScrollView) {
                    ((ScrollView) m.view).setVerticalScrollBarEnabled(showInd);
                }
                if (m.container instanceof LinearLayout) {
                    patchStackLayout(m, (LinearLayout) m.container, next, horizontal ? LinearLayout.HORIZONTAL : LinearLayout.VERTICAL);
                }
                break;
            }
            case "text":
                updateTextView((TextView) m.view, next);
                break;
            case "button":
                updateButtonView((Button) m.view, next);
                break;
            case "badge":
                updateBadgeView((TextView) m.view, next);
                break;
            case "switch":
                updateSwitchNode(m, next);
                break;
            case "divider": {
                String hex = next.optString("tintHex", "#FFFFFF24");
                m.view.setBackgroundColor(parseHexColor(hex, 0x24FFFFFF));
                int thickness = Math.max(1, dp(next.optDouble("thickness", 1)));
                m.view.setMinimumHeight(thickness);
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
                updateSlotView((FrameLayout) m.view, prev, next);
                break;
            case "spacer":
                break;
            default:
                patchBoxLayout(m, (FrameLayout) m.view, next);
                break;
        }
        registerMounted(m);
        applyStyleAndGestures(m, next);
        applyAccessibility(m, next);
        JSONObject anim = next.optJSONObject("animation");
        String animKey = anim == null ? "" : anim.toString();
        if (!animKey.equals(m.appliedAnimKey)) {
            m.appliedAnimKey = animKey;
            applyAnimation(m.view, anim, next.optString("id", ""));
        }
    }

    private List<MountedNode> reconcileChildList(List<MountedNode> existingChildren, JSONArray nextChildrenJson) {
        List<MountedNode> out = new ArrayList<>();
        if (nextChildrenJson == null || nextChildrenJson.length() == 0) {
            for (MountedNode old : existingChildren) {
                cancelSubtreeMotionAnimators(old);
            }
            return out;
        }
        Map<String, MountedNode> keyed = new HashMap<>();
        List<MountedNode> unkeyed = new ArrayList<>();
        for (MountedNode old : existingChildren) {
            if (old.key != null && !old.key.isEmpty()) {
                keyed.put(old.key, old);
            } else {
                unkeyed.add(old);
            }
        }
        int unkeyedIdx = 0;
        Set<MountedNode> reused = new HashSet<>();
        for (int i = 0; i < nextChildrenJson.length(); i++) {
            JSONObject childJson = nextChildrenJson.optJSONObject(i);
            if (childJson == null) continue;
            String cid = childJson.optString("id", "");
            MountedNode match = null;
            if (!cid.isEmpty()) {
                match = keyed.remove(cid);
            } else if (unkeyedIdx < unkeyed.size()) {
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
                cancelSubtreeMotionAnimators(old);
            }
        }
        return out;
    }

    private void syncContainerChildren(ViewGroup container, List<MountedNode> nextChildren, java.util.function.IntFunction<ViewGroup.LayoutParams> lpForIndex) {
        Set<View> nextViews = new HashSet<>();
        for (MountedNode c : nextChildren) {
            nextViews.add(c.view);
        }
        for (int i = container.getChildCount() - 1; i >= 0; i--) {
            View childView = container.getChildAt(i);
            if (!nextViews.contains(childView)) {
                container.removeViewAt(i);
            }
        }
        for (int i = 0; i < nextChildren.size(); i++) {
            View childView = nextChildren.get(i).view;
            ViewGroup.LayoutParams lp = lpForIndex.apply(i);
            if (childView.getParent() == container) {
                int currentIdx = container.indexOfChild(childView);
                if (currentIdx != i) {
                    container.removeViewAt(currentIdx);
                    container.addView(childView, i, lp);
                } else {
                    childView.setLayoutParams(lp);
                }
            } else {
                if (childView.getParent() instanceof ViewGroup) {
                    ((ViewGroup) childView.getParent()).removeView(childView);
                }
                container.addView(childView, i, lp);
            }
        }
    }

    private LinearLayout.LayoutParams stackChildLayoutParams(JSONObject child, int index, int spacing, int orientation, boolean equal) {
        JSONObject style = child.optJSONObject("style");
        float flex = style != null ? (float) style.optDouble("flex", 0) : 0f;
        if (equal && flex <= 0f) flex = 1f;
        int w = orientation == LinearLayout.HORIZONTAL && flex > 0f ? 0 : ViewGroup.LayoutParams.WRAP_CONTENT;
        int h = orientation == LinearLayout.VERTICAL && flex > 0f ? 0 : ViewGroup.LayoutParams.WRAP_CONTENT;
        if (orientation == LinearLayout.VERTICAL && (style == null || style.optDouble("width", 0) <= 0)) {
            w = ViewGroup.LayoutParams.MATCH_PARENT;
        }
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(w, h, flex);
        applyExplicitSize(lp, style);
        if (index > 0 && spacing > 0) {
            if (orientation == LinearLayout.VERTICAL) lp.topMargin = spacing;
            else lp.leftMargin = spacing;
        }
        return lp;
    }

    private MountedNode buildMountedStack(JSONObject node, String serialized, int orientation) {
        LinearLayout layout = new LinearLayout(context);
        layout.setOrientation(orientation);
        MountedNode mounted = new MountedNode(node, serialized, layout);
        mounted.container = layout;
        patchStackLayout(mounted, layout, node, orientation);
        return mounted;
    }

    private void patchStackLayout(MountedNode mounted, LinearLayout layout, JSONObject node, int orientation) {
        layout.setOrientation(orientation);
        layout.setGravity(gravityFor(node.optString("align"), node.optString("justify"), orientation));
        final int spacing = dp(node.optDouble("spacing", 0));
        final boolean equal = "equal".equals(node.optString("justify"));
        List<MountedNode> nextChildren = reconcileChildList(mounted.children, node.optJSONArray("children"));
        mounted.children.clear();
        mounted.children.addAll(nextChildren);
        syncContainerChildren(layout, nextChildren, i -> stackChildLayoutParams(nextChildren.get(i).node, i, spacing, orientation, equal));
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

    private MountedNode buildMountedZStack(JSONObject node, String serialized) {
        FrameLayout frame = new FrameLayout(context);
        MountedNode mounted = new MountedNode(node, serialized, frame);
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
                    gravity == Gravity.CENTER ? ViewGroup.LayoutParams.WRAP_CONTENT : ViewGroup.LayoutParams.MATCH_PARENT,
                    gravity == Gravity.CENTER ? ViewGroup.LayoutParams.WRAP_CONTENT : ViewGroup.LayoutParams.MATCH_PARENT,
                    gravity);
            applyExplicitSize(lp, nextChildren.get(i).node.optJSONObject("style"));
            return lp;
        });
    }

    private MountedNode buildMountedScroll(JSONObject node, String serialized) {
        boolean horizontal = "horizontal".equals(node.optString("axis"));
        JSONObject style = node.optJSONObject("style");
        boolean showInd = style != null && style.optBoolean("showsIndicator", false);
        LinearLayout stack = new LinearLayout(context);
        stack.setOrientation(horizontal ? LinearLayout.HORIZONTAL : LinearLayout.VERTICAL);
        View scrollView;
        if (horizontal) {
            HorizontalScrollView hsv = new HorizontalScrollView(context);
            hsv.setHorizontalScrollBarEnabled(showInd);
            hsv.addView(stack);
            scrollView = hsv;
        } else {
            ScrollView sv = new ScrollView(context);
            sv.setVerticalScrollBarEnabled(showInd);
            sv.addView(stack);
            scrollView = sv;
        }
        MountedNode mounted = new MountedNode(node, serialized, scrollView);
        mounted.container = stack;
        patchStackLayout(mounted, stack, node, horizontal ? LinearLayout.HORIZONTAL : LinearLayout.VERTICAL);
        return mounted;
    }

    private MountedNode buildMountedBox(JSONObject node, String serialized) {
        FrameLayout box = new FrameLayout(context);
        MountedNode mounted = new MountedNode(node, serialized, box);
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
        String dest = node.optString("destination", "");
        String action = node.optString("action", "");
        Map<String, String> vals = decodeValues(node.optJSONObject("values"));
        btn.setOnClickListener(v -> {
            if (!dest.isEmpty() && onDestination != null) {
                onDestination.accept(dest);
            } else if (!action.isEmpty() && onAction != null) {
                onAction.accept(action, new LinkedHashMap<>(vals));
            }
        });
        return btn;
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
        String dest = node.optString("destination", "");
        String action = node.optString("action", "");
        Map<String, String> vals = decodeValues(node.optJSONObject("values"));
        btn.setOnClickListener(v -> {
            if (!dest.isEmpty() && onDestination != null) {
                onDestination.accept(dest);
            } else if (!action.isEmpty() && onAction != null) {
                onAction.accept(action, new LinkedHashMap<>(vals));
            }
        });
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

    private MountedNode buildMountedSwitch(JSONObject node, String serialized) {
        LinearLayout row = new LinearLayout(context);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.CENTER_VERTICAL);
        TextView lbl = new TextView(context);
        Switch sw = new Switch(context);
        row.addView(lbl, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        row.addView(sw, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        MountedNode mounted = new MountedNode(node, serialized, row);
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
            Map<String, String> vals = decodeValues(node.optJSONObject("values"));
            sw.setOnCheckedChangeListener((buttonView, isChecked) -> {
                if (mounted.switchUpdating) return;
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
        View view = mounted.view;
        JSONObject style = node.optJSONObject("style");
        if (!"divider".equals(mounted.kind)) {
            if (style != null) {
                JSONObject border = style.optJSONObject("border");
                float radius = border != null ? dpFloat(border.optDouble("radius", 0)) : 0f;
                JSONObject bg = style.optJSONObject("background");
                if (bg != null || border != null) {
                    applyFill(view, bg, radius, border);
                } else if (!(view instanceof Button)) {
                    view.setBackground(null);
                }
            } else if (!(view instanceof Button)) {
                view.setBackground(null);
            }
        }
        if (style != null) {
            JSONObject pad = style.optJSONObject("padding");
            if (pad != null) {
                view.setPadding(
                        dp(pad.optDouble("leading", 0)),
                        dp(pad.optDouble("top", 0)),
                        dp(pad.optDouble("trailing", 0)),
                        dp(pad.optDouble("bottom", 0)));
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
            if (!(view instanceof Button)) {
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
        JSONObject drag = gestures == null ? null : gestures.optJSONObject("draggable");
        JSONObject motion = gestures == null ? null : gestures.optJSONObject("motion");
        boolean ownsControl = view instanceof Button || "switch".equals(mounted.kind);
        mounted.actionsDisabled = !ownsControl && node.optBoolean("disabled", false)
                && (tap != null || hold != null || drag != null || motion != null);
        boolean wantsFocus = false;
        if (gestures != null) {
            if (drag != null) {
                wantsFocus = true;
            } else if (motion != null) {
                JSONArray snaps = motion.optJSONArray("snapPoints");
                boolean offersSnaps = !"press".equals(motion.optString("axis", "x"))
                        && snaps != null && snaps.length() > 0;
                wantsFocus = tap != null || hold != null || offersSnaps;
            } else if (tap != null || hold != null) {
                wantsFocus = true;
            }
        }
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
            attachDragGesture(view, drag);
            if (!(view instanceof Button)) {
                // Keyboard and TalkBack reach the "Drop on" actions from here.
                view.setFocusable(true);
            }
        } else if (motion != null) {
            attachMotionGesture(mounted, motion, tap, hold);
        } else if (tap != null || hold != null) {
            attachTapHoldGesture(view, tap, hold);
        }
        if (mounted.actionsDisabled && !(view instanceof Button)) {
            // A disabled view still consumes its touches, so a tappable parent does not act
            // on them, and TalkBack reads it as disabled and offers no actions.
            view.setEnabled(false);
            view.setClickable(true);
        }
    }

    private void attachTapHoldGesture(View view, JSONObject tap, JSONObject hold) {
        final float guardPx = tap != null ? dpFloat(tap.optDouble("guardInset", 0)) : 0f;
        JSONObject gi = tap != null ? tap.optJSONObject("guardInsets") : null;
        final float guardTop = gi != null ? dpFloat(gi.optDouble("top", 0)) : guardPx;
        final float guardLead = gi != null ? dpFloat(gi.optDouble("leading", 0)) : guardPx;
        final float guardBot = gi != null ? dpFloat(gi.optDouble("bottom", 0)) : guardPx;
        final float guardTrail = gi != null ? dpFloat(gi.optDouble("trailing", 0)) : guardPx;
        final String flashHex = tap != null ? tap.optString("flashHex", "") : "";
        final float cancelPx = hold != null ? dpFloat(hold.optDouble("dragCancelPt", 20)) : dpFloat(20);
        final long delayMs = hold != null ? Math.max(50L, hold.optLong("delayMs", 380L)) : 380L;
        final long repeatMs = hold != null ? hold.optLong("repeatMs", 300L) : 0L;

        if (!(view instanceof Button)) {
            view.setFocusable(true);
            view.setClickable(true);
            view.setOnClickListener(v -> {
                // Keyboard, TalkBack and Switch Access activation; a disabled node sends nothing.
                if (!v.isEnabled()) return;
                if (tap != null) {
                    String tAct = tap.optString("action", "");
                    if (onAction != null && !tAct.isEmpty()) {
                        onAction.accept(tAct, decodeValues(tap.optJSONObject("values")));
                    }
                } else if (hold != null) {
                    String hAct = hold.optString("action", "");
                    if (onAction != null && !hAct.isEmpty()) {
                        onAction.accept(hAct, decodeValues(hold.optJSONObject("values")));
                    }
                }
            });
            if (hold != null) {
                view.setLongClickable(true);
                view.setOnLongClickListener(v -> {
                    if (!v.isEnabled()) return false;
                    String hAct = hold.optString("action", "");
                    if (onAction != null && !hAct.isEmpty()) {
                        onAction.accept(hAct, decodeValues(hold.optJSONObject("values")));
                        return true;
                    }
                    return false;
                });
            }
        }

        view.setOnTouchListener(new View.OnTouchListener() {
            float startX, startY;
            boolean active = false;

            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                long now = System.currentTimeMillis();
                if (dragActive || now - lastDragEndMs < 240L) {
                    active = false;
                    // Keep suppressed touches out of the platform click and long-click path.
                    return true;
                }
                switch (ev.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        if ((guardLead > 0f && ev.getX() < guardLead)
                                || (guardTrail > 0f && ev.getX() > v.getWidth() - guardTrail)
                                || (guardTop > 0f && ev.getY() < guardTop)
                                || (guardBot > 0f && ev.getY() > v.getHeight() - guardBot)) {
                            active = false;
                            return true;
                        }
                        startX = ev.getX();
                        startY = ev.getY();
                        active = true;
                        if (!flashHex.isEmpty() && v.getWidth() > 0 && v.getHeight() > 0) {
                            int color = parseHexColor(flashHex, Color.TRANSPARENT);
                            int startAlpha = Color.alpha(color);
                            if (startAlpha > 0) {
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
                        }
                        if (hold != null) {
                            String hAct = hold.optString("action", "");
                            Map<String, String> hVals = decodeValues(hold.optJSONObject("values"));
                            beginHold(ev.getRawX(), ev.getRawY(), cancelPx, delayMs, repeatMs, hAct, hVals);
                        }
                        return true;
                    case MotionEvent.ACTION_MOVE:
                        if (active && Math.hypot(ev.getX() - startX, ev.getY() - startY) > cancelPx) {
                            active = false;
                            cancelActiveHold(true);
                        }
                        return active;
                    case MotionEvent.ACTION_UP:
                        boolean holdHadFired = cancelActiveHold(true) || (now - lastHoldEndMs < 240L);
                        boolean fireTap = active && !holdHadFired && tap != null;
                        active = false;
                        if (fireTap) {
                            v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                            String tAct = tap.optString("action", "");
                            if (onAction != null && !tAct.isEmpty()) {
                                onAction.accept(tAct, decodeValues(tap.optJSONObject("values")));
                            }
                        }
                        return true;
                    case MotionEvent.ACTION_CANCEL:
                        active = false;
                        if (!rebuilding) {
                            cancelActiveHold(true);
                        }
                        return false;
                    default:
                        return active;
                }
            }
        });
    }

    private void attachDragGesture(View view, JSONObject drag) {
        final String payload = drag.optString("payload", "");
        final boolean multiRemove = drag.optBoolean("multiTouchRemove", false);
        final boolean swirlEnabled = drag.optBoolean("swirlMultiply", false);
        final int swirlMax = Math.max(1, drag.optInt("swirlMax", 20));
        final String excludeId = drag.optString("excludeTargetId", "");
        final String previewTint = drag.optString("previewTintHex", "");

        view.setOnTouchListener(new View.OnTouchListener() {
            boolean removeMode = false;
            int count = 1;
            String hoveredId = null;
            double lastX, lastY, prevVx, prevVy, accAngle;
            boolean hasLast = false, hasPrevVec = false;
            View highlightedView = null;
            ColorDrawable highlight = null;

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
                count = 1;
                accAngle = 0;
                hasLast = false;
                hasPrevVec = false;
            }

            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                float rawX = ev.getRawX();
                float rawY = ev.getRawY();
                switch (ev.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        cancelActiveHold(false);
                        if (v.getParent() != null) {
                            v.getParent().requestDisallowInterceptTouchEvent(true);
                        }
                        dragActive = true;
                        removeMode = multiRemove && ev.getPointerCount() >= 2;
                        hoveredId = null;
                        resetSwirl();
                        v.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
                        return true;
                    case MotionEvent.ACTION_POINTER_DOWN:
                        if (multiRemove && ev.getPointerCount() >= 2) removeMode = true;
                        return true;
                    case MotionEvent.ACTION_MOVE:
                        if (v.getParent() != null) {
                            v.getParent().requestDisallowInterceptTouchEvent(true);
                        }
                        if (multiRemove && ev.getPointerCount() >= 2) removeMode = true;
                        DropEntry hit = findDropZone(rawX, rawY, excludeId);
                        String hitId = hit == null ? null : hit.id;
                        if ((hitId == null && hoveredId != null) || (hitId != null && !hitId.equals(hoveredId))) {
                            hoveredId = hitId;
                            resetSwirl();
                            showHighlight(hit);
                        }
                        if (swirlEnabled && hitId != null) {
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
                        }
                        return true;
                    case MotionEvent.ACTION_UP:
                    case MotionEvent.ACTION_CANCEL:
                        if (v.getParent() != null) {
                            v.getParent().requestDisallowInterceptTouchEvent(false);
                        }
                        boolean commit = ev.getActionMasked() == MotionEvent.ACTION_UP;
                        DropEntry target = commit ? findDropZone(rawX, rawY, excludeId) : null;
                        int finalCount = Math.max(1, count);
                        boolean wasRemove = removeMode;
                        dragActive = false;
                        lastDragEndMs = System.currentTimeMillis();
                        hoveredId = null;
                        resetSwirl();
                        clearHighlight();
                        if (target != null) {
                            dispatchDrop(target, payload, finalCount, wasRemove);
                        }
                        return true;
                    default:
                        return true;
                }
            }
        });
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
        int[] loc = new int[2];
        for (DropEntry entry : dropZones) {
            if (entry.disabled || (!excludeId.isEmpty() && excludeId.equals(entry.id))) continue;
            entry.view.getLocationOnScreen(loc);
            if (rawX >= loc[0] && rawX <= loc[0] + entry.view.getWidth()
                    && rawY >= loc[1] && rawY <= loc[1] + entry.view.getHeight()) {
                return entry;
            }
        }
        return null;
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
            if (widthPx > 0 && !colorHex.isEmpty()) {
                gd.setStroke(widthPx, parseHexColor(colorHex, Color.WHITE));
            }
        }
        view.setBackground(gd);
    }

    private void applyTypography(TextView tv, JSONObject typo) {
        if (typo == null) return;
        double size = typo.optDouble("size", 0);
        if (size > 0) tv.setTextSize(TypedValue.COMPLEX_UNIT_SP, (float) size);
        String weight = typo.optString("weight", "");
        boolean bold = "bold".equals(weight) || "heavy".equals(weight) || "semibold".equals(weight);
        Typeface base = typo.optBoolean("monospace", false) ? Typeface.MONOSPACE : Typeface.DEFAULT;
        tv.setTypeface(base, bold ? Typeface.BOLD : Typeface.NORMAL);
        if (typo.optBoolean("tabular", false)) {
            tv.setFontFeatureSettings("tnum");
        }
        String colorHex = typo.optString("colorHex", "");
        if (!colorHex.isEmpty()) {
            tv.setTextColor(parseHexColor(colorHex, Color.WHITE));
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

    private void applyAccessibility(MountedNode m, JSONObject node) {
        View view = m.view;
        String label = spokenName(node.optString("accessibilityLabel", ""));
        m.hint = spokenName(node.optString("accessibilityHint", ""));
        if ("switch".equals(m.kind)) {
            // updateSwitchNode names the Switch itself; the row stays a plain container.
            view.setContentDescription(null);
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
                || g.optJSONObject("draggable") != null || g.optJSONObject("motion") != null);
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
            JSONObject g = m.node.optJSONObject("gestures");
            JSONObject tap = g == null ? null : g.optJSONObject("onTap");
            JSONObject hold = g == null ? null : g.optJSONObject("onHold");
            if (tap != null || hold != null) {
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
            if (action >= A11Y_ACTION_BASE && host == m.view) {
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
                out.add(new NodeAction("Drop on " + name, () -> dispatchDrop(target, payload, 1, false)));
                if (multiRemove) {
                    out.add(new NodeAction("Remove from " + name, () -> dispatchDrop(target, payload, 1, true)));
                }
            }
        }
        JSONObject motion = g.optJSONObject("motion");
        JSONArray snaps = motion == null ? null : motion.optJSONArray("snapPoints");
        if (snaps != null && !"press".equals(motion.optString("axis", "x"))) {
            for (int i = 0; i < snaps.length(); i++) {
                final JSONObject snap = snaps.optJSONObject(i);
                if (snap == null || snap.optString("id", "").isEmpty()) continue;
                out.add(new NodeAction("Move to " + spokenToken(snap.optString("id", "")), () -> snapMotionTo(m, motion, snap)));
            }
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

    private void attachMotionGesture(MountedNode mounted, JSONObject motion, JSONObject tap, JSONObject hold) {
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
            view.setFocusable(tap != null || hold != null || offersSnaps);
            if (tap != null || hold != null) {
                // Keyboard, TalkBack and Switch Access activation, matching tap and hold nodes.
                view.setOnClickListener(v -> {
                    if (!v.isEnabled()) return;
                    JSONObject primary = tap != null ? tap : hold;
                    String act = primary.optString("action", "");
                    if (onAction != null && !act.isEmpty()) {
                        onAction.accept(act, decodeValues(primary.optJSONObject("values")));
                    }
                });
                view.setClickable(true);
            }
            if (hold != null) {
                view.setOnLongClickListener(v -> {
                    if (!v.isEnabled()) return false;
                    String act = hold.optString("action", "");
                    if (onAction == null || act.isEmpty()) return false;
                    onAction.accept(act, decodeValues(hold.optJSONObject("values")));
                    return true;
                });
                view.setLongClickable(true);
            }
        }

        final float touchSlopPx = dpFloat(6.0);
        final long holdDelayMs = hold != null ? Math.max(50L, hold.optLong("delayMs", 380L)) : 380L;
        final long holdRepeatMs = hold != null ? hold.optLong("repeatMs", 300L) : 0L;
        final float holdCancelPx = hold != null ? dpFloat(hold.optDouble("dragCancelPt", 20)) : dpFloat(20);

        view.setOnTouchListener(new View.OnTouchListener() {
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
                long now = System.currentTimeMillis();
                if (dragActive || now - lastDragEndMs < 240L) {
                    active = false;
                    dragging = false;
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
                                    hold.optString("action", ""), decodeValues(hold.optJSONObject("values")));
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
                            if (primary >= touchSlopPx) {
                                dragging = true;
                                cancelActiveHold(false);
                                if (v.getParent() != null) {
                                    v.getParent().requestDisallowInterceptTouchEvent(true);
                                }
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
                    case MotionEvent.ACTION_UP:
                    case MotionEvent.ACTION_CANCEL:
                        if (v.getParent() != null) {
                            v.getParent().requestDisallowInterceptTouchEvent(false);
                        }
                        boolean wasDragging = dragging;
                        boolean wasActive = active;
                        dragging = false;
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
                        if (ev.getActionMasked() == MotionEvent.ACTION_UP && wasActive && !wasDragging && !holdFired && tap != null) {
                            v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                            String tAct = tap.optString("action", "");
                            if (onAction != null && !tAct.isEmpty()) {
                                onAction.accept(tAct, decodeValues(tap.optJSONObject("values")));
                            }
                        }
                        return true;
                    default:
                        return active;
                }
            }
        });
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

    // MARK: - Pure Static Motion Math & JSON View Patch Helpers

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

    static JSONObject applyPatchToNode(JSONObject base, JSONObject patch) {
        if (base == null || patch == null) return null;
        try {
            JSONObject replaceRoot = patch.optJSONObject("replaceRoot");
            if (replaceRoot != null) {
                return new JSONObject(replaceRoot.toString());
            }
            JSONObject rootCopy = new JSONObject(base.toString());
            JSONArray ops = patch.optJSONArray("ops");
            if (ops == null || ops.length() == 0) {
                return rootCopy;
            }
            for (int i = 0; i < ops.length(); i++) {
                JSONObject op = ops.optJSONObject(i);
                if (op == null) return null;
                String kind = op.optString("op", "");
                JSONArray path = op.optJSONArray("path");
                int pathLen = path == null ? 0 : path.length();

                if ("replace".equals(kind)) {
                    JSONObject replacement = op.optJSONObject("node");
                    if (replacement == null) return null;
                    JSONObject cloned = new JSONObject(replacement.toString());
                    if (pathLen == 0) {
                        rootCopy = cloned;
                        continue;
                    }
                    JSONObject parent = resolvePath(rootCopy, path, pathLen - 1);
                    if (parent == null) return null;
                    JSONArray children = parent.optJSONArray("children");
                    int idx = path.optInt(pathLen - 1, -1);
                    if (children == null || idx < 0 || idx >= children.length()) return null;
                    children.put(idx, cloned);
                    continue;
                }

                JSONObject target = resolvePath(rootCopy, path, pathLen);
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
                    case "remove": {
                        JSONArray children = target.optJSONArray("children");
                        if (!op.has("index")) return null;
                        int idx = op.optInt("index", -1);
                        if (children == null || idx < 0 || idx >= children.length()) return null;
                        JSONArray next = new JSONArray();
                        for (int c = 0; c < children.length(); c++) {
                            if (c != idx) next.put(children.get(c));
                        }
                        if (next.length() == 0) target.remove("children");
                        else target.put("children", next);
                        break;
                    }
                    case "insert": {
                        JSONObject node = op.optJSONObject("node");
                        if (!op.has("index")) return null;
                        int idx = op.optInt("index", -1);
                        JSONArray children = target.optJSONArray("children");
                        int len = children == null ? 0 : children.length();
                        if (node == null || idx < 0 || idx > len) return null;
                        JSONObject cloned = new JSONObject(node.toString());
                        JSONArray next = new JSONArray();
                        for (int c = 0; c < idx; c++) next.put(children.get(c));
                        next.put(cloned);
                        for (int c = idx; c < len; c++) next.put(children.get(c));
                        target.put("children", next);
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

    private static JSONObject resolvePath(JSONObject root, JSONArray path, int depth) {
        JSONObject cur = root;
        for (int i = 0; i < depth; i++) {
            int idx = path.optInt(i, -1);
            JSONArray children = cur.optJSONArray("children");
            if (children == null || idx < 0 || idx >= children.length()) return null;
            cur = children.optJSONObject(idx);
            if (cur == null) return null;
        }
        return cur;
    }

    private static void putOrRemoveString(JSONObject obj, String key, String value) throws JSONException {
        if (value == null || value.isEmpty()) obj.remove(key);
        else obj.put(key, value);
    }

    private static void putOrRemoveObject(JSONObject obj, String key, JSONObject value) throws JSONException {
        if (value == null) obj.remove(key);
        else obj.put(key, new JSONObject(value.toString()));
    }
}
