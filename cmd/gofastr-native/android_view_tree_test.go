package main

import (
	"encoding/json"
	"io/fs"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/haptics"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidViewTreeTapHoldUsesOnlyOneTouchPath(t *testing.T) {
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	touch := androidJavaSection(t, source, "    private void attachScrubGesture(", "    private void attachDragGesture(")
	scrubCancel := androidJavaSection(t, source, "    private void cancelScrub(", "    void clear() {")
	subtreeCancel := androidJavaSection(t, source, "    private void cancelAllAnimators()", "    private void clearLayout()")
	reconcileChildren := androidJavaSection(t, source, "    private void discardMountedSubtree(", "    private void syncContainerChildren(")
	root := androidJavaSection(t, source, "    ViewTree(Context context) {", "    View view() {")
	hold := androidJavaSection(t, source, "    private static final class ActiveHold", "    private static final class DropEntry")
	button := androidJavaSection(t, source, "    private View buildButton(", "    private View buildBadge(")
	animation := androidJavaSection(t, source, "    private void applyAnimation(", "    private void applyFill(")
	vectorPath := androidJavaSection(t, source, "    private static android.graphics.Path parseSvgPath(", "    private View buildSlot(")
	runAndroidJavaFixture(t, "ViewTree", `import java.util.*;
import java.util.function.*;

class ViewTree {
    static class JSONObject {
        final Map<String,String> values;
        JSONObject(String action) { this(Map.of("action", action)); }
        JSONObject(Map<String,String> values) { this.values = values; }
        String optString(String key, String fallback) { return values.getOrDefault(key, fallback); }
        boolean optBoolean(String key, boolean fallback) { return fallback; }
        int optInt(String key, int fallback) { return Integer.parseInt(values.getOrDefault(key, Integer.toString(fallback))); }
        double optDouble(String key, double fallback) {
            return Double.parseDouble(values.getOrDefault(key, Double.toString(key.equals("guardInset") ? 12 : fallback)));
        }
        boolean has(String key) { return values.containsKey(key); }
        boolean isNull(String key) { return !values.containsKey(key); }
        long optLong(String key, long fallback) { return Long.parseLong(values.getOrDefault(key, Long.toString(fallback))); }
        JSONObject optJSONObject(String key) { return null; }
    }
    static class Context { Object getContentResolver() { return this; } }
    static class Settings {
        static class Global {
            static final String ANIMATOR_DURATION_SCALE = "scale";
            static float scale = 1;
            static float getFloat(Object resolver, String key, float fallback) { return scale; }
        }
    }
    static class LinearInterpolator {}
    static class ValueAnimator extends Animator {
        static final int INFINITE=-1, REVERSE=2;
        Consumer<ValueAnimator> update;
        AnimatorListenerAdapter listener;
        static ValueAnimator ofInt(int from, int to) { return new ValueAnimator(); }
        void addUpdateListener(Consumer<ValueAnimator> callback) { update = callback; }
        void addListener(AnimatorListenerAdapter callback) { listener = callback; }
        Object getAnimatedValue() { return 0; }
        void finish() {
            update.accept(this);
            listener.onAnimationEnd(this);
        }
    }
    static class ObjectAnimator extends ValueAnimator {
        String property;
        float[] values;
        long delay;
        static ObjectAnimator ofFloat(View view, String property, float... values) {
            ObjectAnimator animation = new ObjectAnimator();
            animation.property = property;
            animation.values = values;
            return animation;
        }
        void setInterpolator(LinearInterpolator interpolator) {}
        void setRepeatMode(int mode) {}
        void setRepeatCount(int count) {}
        void setStartDelay(long delay) { this.delay = delay; }
    }
    static class Animator {
        Animator scaleX(float scale) { return this; }
        Animator scaleY(float scale) { return this; }
        Animator setDuration(long duration) { return this; }
        void start() {}
        void cancel() {}
    }
    static class AnimatorListenerAdapter { public void onAnimationEnd(Animator animation) {} }
    static class Color {
        static final int TRANSPARENT = 0;
        static int alpha(int color) { return color >>> 24; }
    }
    static class ColorDrawable {
        int alpha;
        ColorDrawable(int color) { alpha = Color.alpha(color); }
        void setBounds(int left, int top, int right, int bottom) {}
        void setAlpha(int value) { alpha = value; }
    }
    static class Overlay {
        final List<ColorDrawable> layers = new ArrayList<>();
        void add(ColorDrawable drawable) { layers.add(drawable); }
        void remove(ColorDrawable drawable) { layers.remove(drawable); }
    }
    static class GofastrActivity { static void identify(View view, String id) {} }
    static class MotionEvent {
        static final int ACTION_DOWN=0, ACTION_UP=1, ACTION_MOVE=2, ACTION_CANCEL=3;
        final int action;
        final float x, y;
        MotionEvent(int action, float x) { this(action, x, 50); }
        MotionEvent(int action, float x, float y) { this.action=action; this.x=x; this.y=y; }
        static MotionEvent obtain(long down, long time, int action, float x, float y, int meta) { return new MotionEvent(action, x, y); }
        long getDownTime() { return 0; }
        void recycle() {}
        int getActionMasked() { return action; }
        float getX() { return x; }
        float getY() { return y; }
        float getRawX() { return getX(); }
        float getRawY() { return getY(); }
    }
    static class HapticFeedbackConstants { static final int VIRTUAL_KEY = 1, LONG_PRESS = 2, CLOCK_TICK = 3; }
    interface ViewParent { void requestDisallowInterceptTouchEvent(boolean disallow); }
    static class View {
        interface OnTouchListener { boolean onTouch(View view, MotionEvent event); }
        OnTouchListener touch;
        Consumer<View> click;
        Predicate<View> longClick;
        final Overlay overlay = new Overlay();
        float alpha = 1f;
        boolean enabled = true;
        static View focused;
        boolean hasFocus() { return focused == this; }
        void setFocusableInTouchMode(boolean value) {}
        boolean requestFocus() { focused = this; return true; }
        void setEnabled(boolean value) { enabled = value; }
        boolean isEnabled() { return enabled; }
        void setFocusable(boolean enabled) {}
        void setClickable(boolean enabled) {}
        void setLongClickable(boolean enabled) {}
        void setOnTouchListener(OnTouchListener listener) { touch=listener; }
        void setOnClickListener(Consumer<View> listener) { click=listener; }
        void setOnLongClickListener(Predicate<View> listener) { longClick=listener; }
        ViewParent getParent() { return null; }
        int getHeight() { return 100; }
        int getWidth() { return 100; }
        boolean performHapticFeedback(int feedback) { return true; }
        void setScaleX(float scale) {}
        void setScaleY(float scale) {}
        void setAlpha(float value) { alpha = value; }
        Overlay getOverlay() { return overlay; }
        Animator animate() { return new Animator(); }
    }
    static class FrameLayout extends View {
        FrameLayout(Context context) {}
        boolean dispatchTouchEvent(MotionEvent event) { return false; }
    }
    static class OverlayLayer extends View { boolean open; }
    static class Button extends View {
        Button(Context context, Object attrs, int style) {}
        void setAllCaps(boolean value) {}
        void setText(String value) {}
    }
    static class android {
        static class R { static class attr { static int borderlessButtonStyle; } }
        static class graphics {
            static class Path {
                final List<String> ops = new ArrayList<>();
                void moveTo(float x, float y) { ops.add("M " + x + " " + y); }
                void lineTo(float x, float y) { ops.add("L " + x + " " + y); }
                void quadTo(float x1, float y1, float x, float y) { ops.add("Q " + x1 + " " + y1 + " " + x + " " + y); }
                void cubicTo(float x1, float y1, float x2, float y2, float x, float y) {
                    ops.add("C " + x1 + " " + y1 + " " + x2 + " " + y2 + " " + x + " " + y);
                }
                void close() { ops.add("Z"); }
            }
        }
    }

    static class MountedNode {
        JSONObject node = new JSONObject(Map.of());
        View view = new View();
        ValueAnimator motionAnimator;
        Runnable scrubCancel;
        final List<MountedNode> children = new ArrayList<>();
    }
    static class JSONArray {
        final List<JSONObject> children;
        JSONArray(JSONObject... children) { this.children = List.of(children); }
        int length() { return children.size(); }
        JSONObject optJSONObject(int index) { return children.get(index); }
    }
    MountedNode rootMounted;

    MountedNode reconcileNode(MountedNode existing, JSONObject node) {
        MountedNode mounted = existing == null ? new MountedNode() : existing;
        mounted.node = node;
        mounted.view.setOnClickListener(view -> fireAction(node));
        return mounted;
    }
    static final String VIEW_ID = "native.view";
    static class Handler {
        final List<Runnable> posted = new ArrayList<>();
        final List<Long> delays = new ArrayList<>();
        void postDelayed(Runnable r, long ms) { posted.add(r); delays.add(ms); }
        void removeCallbacks(Runnable r) { posted.remove(r); }
        void runNext() { posted.remove(0).run(); }
    }
    final Context context;
    final FrameLayout root;
    final Handler handler = new Handler();
    final List<Runnable> activeScrubCancels = new ArrayList<>();
    final Map<String, MountedOneShotAnim> mountedOneShotAnims = new HashMap<>();
    final Set<String> seenOneShotAnimIds = new HashSet<>();
    ActiveHold activeHold;
    boolean dragActive, rebuilding;
    long lastDragEndMs, lastHoldEndMs;
    final List<String> actions = new ArrayList<>();
    final List<Map<String,String>> actionValues = new ArrayList<>();
    final List<String> destinations = new ArrayList<>();
    final List<ValueAnimator> animators = new ArrayList<>();
    final BiConsumer<String, Map<String,String>> onAction = (name, values) -> { actions.add(name); actionValues.add(values); };
    Consumer<String> onDestination = destinations::add;

    float dpFloat(double n) { return (float)n; }
    int parseHexColor(String hex, int fallback) { return hex.equals("#FFFFFF40") ? 0x40FFFFFF : fallback; }
    Map<String,String> decodeValues(JSONObject value) {
        if (value == null) return Map.of();
        return new HashMap<>(value.values);
    }
    void applyTypography(View view, JSONObject typography) {}
    void beginHold(float x, float y, float cancelPx, long delay, long repeat, String action, Map<String,String> values, JSONObject localMutation) {
        activeHold = new ActiveHold(x, y, cancelPx, action, values, localMutation, repeat);
    }
    boolean fireAction(JSONObject spec) {
        if (spec == null) return false;
        String action = spec.optString("action", "");
        if (!action.isEmpty() && onAction != null) {
            onAction.accept(action, decodeValues(spec.optJSONObject("values")));
            return true;
        }
        return spec.optJSONObject("localMutation") != null;
    }
    void runLocal(JSONObject mutation, Object scope) {}
    boolean cancelActiveHold(boolean released) {
        boolean fired = activeHold != null && activeHold.fired;
        activeHold = null;
        return fired;
    }
    static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        ViewTree tree = new ViewTree(new Context());
        View card = new View();
        tree.attachTapHoldGesture(card, new JSONObject("tap"), new JSONObject("hold"));
        check(card.click != null && card.longClick != null, "missing accessibility actions");
        card.click.accept(card);
        check(card.longClick.test(card), "accessibility hold was not handled");
        check(tree.actions.equals(List.of("tap", "hold")), "accessibility did not dispatch both actions");
        tree.actions.clear();
        card.setEnabled(false);
        card.click.accept(card);
        check(!card.longClick.test(card) && tree.actions.isEmpty(), "disabled node dispatched a keyboard or TalkBack action");
        card.setEnabled(true);

        check(card.touch.onTouch(card, new MotionEvent(MotionEvent.ACTION_DOWN, 2)), "edge down reached View.onTouchEvent");
        check(card.touch.onTouch(card, new MotionEvent(MotionEvent.ACTION_UP, 2)), "edge up reached View.onTouchEvent");
        check(tree.actions.isEmpty() && tree.activeHold == null, "edge touch started an action");
        tree.dragActive = true;
        check(card.touch.onTouch(card, new MotionEvent(MotionEvent.ACTION_DOWN, 50)), "drag tap reached View.onTouchEvent");
        check(card.touch.onTouch(card, new MotionEvent(MotionEvent.ACTION_UP, 50)), "drag tap release reached View.onTouchEvent");
        tree.dragActive = false;
        tree.lastDragEndMs = System.currentTimeMillis() + 60000;
        check(card.touch.onTouch(card, new MotionEvent(MotionEvent.ACTION_DOWN, 50)), "cooldown tap reached View.onTouchEvent");
        check(card.touch.onTouch(card, new MotionEvent(MotionEvent.ACTION_UP, 50)), "cooldown release reached View.onTouchEvent");
        check(tree.actions.isEmpty() && tree.activeHold == null, "drag or cooldown started an action");
        tree.lastDragEndMs = 0;

        card.touch.onTouch(card, new MotionEvent(MotionEvent.ACTION_DOWN, 50));
        card.touch.onTouch(card, new MotionEvent(MotionEvent.ACTION_UP, 50));
        check(tree.actions.equals(List.of("tap")), "center tap did not dispatch exactly once");
        for (int release : new int[] {MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL}) {
            card.touch.onTouch(card, new MotionEvent(MotionEvent.ACTION_DOWN, 50));
            check(tree.activeHold != null, "center down did not start hold");
            tree.root.dispatchTouchEvent(new MotionEvent(release, 50));
            check(tree.activeHold == null, "root release did not cancel hold");
        }

        tree.actions.clear();
        tree.actionValues.clear();
        View scrub = new View();
        MountedNode scrubMounted = new MountedNode();
        JSONObject scrubSpec = new JSONObject(Map.of(
            "action", "scrub",
            "centerFraction", "0.4",
            "initialValue", "10",
            "minValue", "9",
            "maxValue", "11",
            "step", "1",
            "fastStep", "5",
            "delayMs", "240",
            "tapHoldAction", "open-keypad"
        ));
        tree.attachScrubGesture(scrubMounted, scrub, scrubSpec, new JSONObject("tap"), new JSONObject(Map.of("action", "hold", "delayMs", "50")));

        check(scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_DOWN, 50)), "scrub did not own center down");
        check(tree.activeHold == null, "ordinary hold was scheduled inside the scrub band");
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_UP, 50));
        check(tree.actions.equals(List.of("tap")) && tree.handler.posted.isEmpty(), "quick center tap did not dispatch once");

        tree.actions.clear();
        tree.actionValues.clear();
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_DOWN, 20));
        check(tree.activeHold != null && tree.handler.posted.isEmpty(), "outer band did not keep its ordinary hold");
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_CANCEL, 20));
        check(tree.activeHold == null, "outer hold survived cancellation");

        // Scrub up, verify step + maxValue clamp + single commit
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_DOWN, 50));
        tree.handler.runNext();
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_MOVE, 50, 20));
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_UP, 50, 20));
        check(tree.actions.equals(List.of("scrub")) && tree.handler.posted.isEmpty(), "scrub release should commit once and stop ticking");
        check("11".equals(tree.actionValues.get(0).get("value")) && "1".equals(tree.actionValues.get(0).get("delta")),
            "scrub up values mismatch: " + tree.actionValues.get(0));

        // Scrub down, verify minValue clamp
        tree.actions.clear();
        tree.actionValues.clear();
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_DOWN, 50));
        tree.handler.runNext();
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_MOVE, 50, 80));
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_UP, 50, 80));
        check(tree.actions.equals(List.of("scrub")) && "9".equals(tree.actionValues.get(0).get("value")) && "-1".equals(tree.actionValues.get(0).get("delta")),
            "scrub down values mismatch: " + tree.actionValues);

        // Hold and release in deadzone -> fires tapHoldAction
        tree.actions.clear();
        tree.actionValues.clear();
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_DOWN, 50));
        tree.handler.runNext();
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_UP, 50, 50));
        check(tree.actions.equals(List.of("open-keypad")) && tree.handler.posted.isEmpty(),
            "deadzone hold should fire tapHoldAction, got " + tree.actions);

        // At MaxValue, pushing up leaves delta == 0 outside deadzone -> must NOT fire tapHoldAction
        tree.actions.clear();
        tree.actionValues.clear();
        View clampedView = new View();
        MountedNode clampedMounted = new MountedNode();
        JSONObject clampedSpec = new JSONObject(Map.of(
            "action", "scrub",
            "initialValue", "10",
            "maxValue", "10",
            "delayMs", "240",
            "tapHoldAction", "open-keypad"
        ));
        tree.attachScrubGesture(clampedMounted, clampedView, clampedSpec, null, null);
        clampedView.touch.onTouch(clampedView, new MotionEvent(MotionEvent.ACTION_DOWN, 50));
        tree.handler.runNext();
        clampedView.touch.onTouch(clampedView, new MotionEvent(MotionEvent.ACTION_MOVE, 50, 10));
        clampedView.touch.onTouch(clampedView, new MotionEvent(MotionEvent.ACTION_UP, 50, 10));
        check(tree.actions.isEmpty() && tree.handler.posted.isEmpty(),
            "clamped scrub outside deadzone must not fire tapHoldAction: " + tree.actions);

        // Move before delayMs cancels pending scrub
        tree.actions.clear();
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_DOWN, 50, 50));
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_MOVE, 50, 80));
        check(tree.handler.posted.isEmpty(), "moving past cancelPx before delay did not clear pending scrub timer");
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_UP, 50, 80));
        check(!tree.actions.contains("scrub") && !tree.actions.contains("open-keypad"),
            "cancelled pending scrub should not commit scrub or tapHoldAction: " + tree.actions);

        // Disabled view refuses scrub
        tree.actions.clear();
        scrub.setEnabled(false);
        check(!scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_DOWN, 50)), "disabled view owned scrub down");
        check(tree.handler.posted.isEmpty(), "disabled view posted scrub timer");
        scrub.setEnabled(true);

        // Patch mid-scrub (re-attaching or cancelScrub) must cancel tickRun cleanly and ignore stale events
        tree.actions.clear();
        View.OnTouchListener oldListener = scrub.touch;
        oldListener.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_DOWN, 50));
        tree.handler.runNext();
        check(!tree.handler.posted.isEmpty(), "active scrub did not schedule tickRun");
        tree.attachScrubGesture(scrubMounted, scrub, scrubSpec, null, null);
        check(tree.handler.posted.isEmpty(), "patching mid-scrub leaked tickRun timer");
        oldListener.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_MOVE, 50, 20));
        oldListener.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_UP, 50, 20));
        check(tree.actions.isEmpty() && tree.handler.posted.isEmpty(), "stale listener dispatched or re-armed after patch");

        // cancelAllScrubs clears active scrub
        scrub.touch.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_DOWN, 50));
        tree.handler.runNext();
        check(!tree.handler.posted.isEmpty(), "scrub did not schedule tickRun before cancelAllScrubs");
        tree.cancelAllScrubs();
        check(tree.handler.posted.isEmpty(), "cancelAllScrubs leaked scrub timer");

        tree.actions.clear();
        View scrubOnly = new View();
        MountedNode scrubOnlyMounted = new MountedNode();
        tree.attachScrubGesture(scrubOnlyMounted, scrubOnly, scrubSpec, null, null);
        check(scrubOnly.touch.onTouch(scrubOnly, new MotionEvent(MotionEvent.ACTION_DOWN, 50)), "scrub-only view did not own down");
        tree.handler.runNext();
        scrubOnly.touch.onTouch(scrubOnly, new MotionEvent(MotionEvent.ACTION_MOVE, 50, 20));
        scrubOnly.touch.onTouch(scrubOnly, new MotionEvent(MotionEvent.ACTION_CANCEL, 50, 20));
        check(tree.actions.isEmpty() && tree.handler.posted.isEmpty(), "cancelled scrub sent an action or left a timer");

        // Removing a subtree cancels its scrub even if a sibling remains.
        MountedNode kept = new MountedNode();
        kept.node = new JSONObject(Map.of("id", "kept"));
        for (JSONArray next : new JSONArray[] {null, new JSONArray(new JSONObject(Map.of("id", "kept")))}) {
            MountedNode removed = new MountedNode();
            removed.node = new JSONObject(Map.of("id", "removed"));
            removed.children.add(scrubOnlyMounted);
            tree.attachScrubGesture(scrubOnlyMounted, scrubOnly, scrubSpec, null, null);
            scrubOnly.touch.onTouch(scrubOnly, new MotionEvent(MotionEvent.ACTION_DOWN, 50));
            tree.handler.runNext();
            scrubOnly.touch.onTouch(scrubOnly, new MotionEvent(MotionEvent.ACTION_MOVE, 50, 20));
            check(!tree.handler.posted.isEmpty(), "scrub timer did not start before removal");
            tree.reconcileChildList(List.of(removed, kept), next);
            check(tree.handler.posted.isEmpty() && scrubOnlyMounted.scrubCancel == null,
                "removing the scrub subtree left a timer or cancellation callback");
            scrubOnly.touch.onTouch(scrubOnly, new MotionEvent(MotionEvent.ACTION_UP, 50, 20));
            check(tree.actions.isEmpty(), "removed scrub sent an action");
        }

        JSONObject dismissedNode = new JSONObject(Map.of("_localSourceKey", "#root/0"));
        JSONObject keptNode = new JSONObject(Map.of("_localSourceKey", "#root/1", "action", "confirm"));
        MountedNode dismissed = tree.reconcileNode(null, dismissedNode);
        MountedNode nextControl = tree.reconcileNode(null, keptNode);
        dismissed.view.requestFocus();
        List<MountedNode> visible = tree.reconcileChildList(List.of(dismissed, nextControl), new JSONArray(keptNode));
        check(visible.equals(List.of(nextControl)), "the remaining unkeyed control replaced the focused view");
        check(tree.root.hasFocus(), "focus did not move to the view root");
        if (View.focused.click != null) View.focused.click.accept(View.focused);
        check(tree.actions.isEmpty(), "a second activation reached the sibling");

        View destination = tree.buildButton(new JSONObject(Map.of("destination", "/details")));
        destination.click.accept(destination);
        View action = tree.buildButton(new JSONObject("reset"));
        action.click.accept(action);
        check(tree.destinations.equals(List.of("/details")) && tree.actions.equals(List.of("reset")), "button routed to the wrong callback");
        tree.onDestination = null;
        destination.click.accept(destination);
        check(tree.actions.equals(List.of("reset")), "destination without handler dispatched an action");

        JSONObject spin = new JSONObject(Map.of("kind", "spin"));
        Settings.Global.scale = 0;
        tree.applyAnimation(card, spin);
        check(tree.animators.isEmpty(), "reduce motion still started an animation");
        Settings.Global.scale = 1;
        tree.applyAnimation(card, spin);
        check(tree.animators.size() == 1, "normal mode did not register an animation");
        JSONObject fade = new JSONObject(Map.of("kind", "fade-out", "delayMs", "200"));
        tree.applyAnimation(card, fade);
        ObjectAnimator fadeOut = (ObjectAnimator) tree.animators.get(1);
        check(card.alpha == 1f && fadeOut.delay == 200 && fadeOut.property.equals("alpha")
            && Arrays.equals(fadeOut.values, new float[] {1f, 0f}), "delayed fade-out did not animate to zero alpha");

        // With animations off, fade-out keeps the node visible for its delay and then hides it.
        Settings.Global.scale = 0;
        int animatorsBefore = tree.animators.size();
        View instant = new View();
        tree.applyAnimation(instant, new JSONObject(Map.of("kind", "fade-out")));
        check(instant.alpha == 0f && tree.handler.posted.isEmpty(), "reduced-motion fade-out without a delay did not hide at once");
        View delayed = new View();
        delayed.alpha = 0.5f;
        tree.applyAnimation(delayed, fade);
        check(delayed.alpha == 1f, "reduced-motion fade-out hid the node before its delay");
        check(tree.handler.posted.size() == 1 && tree.handler.delays.get(tree.handler.delays.size() - 1) == 200L,
            "reduced-motion fade-out did not schedule the hide after delayMs");
        tree.handler.runNext();
        check(delayed.alpha == 0f, "reduced-motion fade-out did not hide the node after its delay");
        View banner = new View();
        tree.applyAnimation(banner, fade, "banner");
        check(banner.alpha == 1f && tree.handler.posted.size() == 1, "keyed reduced-motion fade-out did not wait for its delay");
        View rebuiltBanner = new View();
        rebuiltBanner.alpha = 0.5f;
        tree.applyAnimation(rebuiltBanner, fade, "banner");
        long remaining = tree.handler.delays.get(tree.handler.delays.size() - 1);
        check(rebuiltBanner.alpha == 1f && tree.handler.posted.size() == 2 && remaining > 0L && remaining <= 200L,
            "rebuilt reduced-motion fade-out did not keep the rest of its delay");
        tree.handler.runNext();
        tree.handler.runNext();
        check(banner.alpha == 0f && rebuiltBanner.alpha == 0f, "keyed reduced-motion fade-out did not hide after its delay");
        check(tree.animators.size() == animatorsBefore, "reduced-motion fade-out started an animator");
        Settings.Global.scale = 1;

        View dialog = new View();
        JSONObject delayedEase = new JSONObject(Map.of("kind", "ease-out", "delayMs", "600", "durationMs", "200"));
        tree.applyAnimation(dialog, delayedEase, "modal-panel");
        check(dialog.alpha == 0f, "first mount of delayed ease-out did not start hidden");
        View rebuiltDialog = new View();
        rebuiltDialog.alpha = 1f;
        tree.applyAnimation(rebuiltDialog, delayedEase, "modal-panel");
        check(rebuiltDialog.alpha == 0f, "in-flight delayed ease-out did not stay hidden on re-render");

        View flashing = new View();
        tree.attachTapHoldGesture(flashing, new JSONObject(Map.of("action", "tap", "flashHex", "#FFFFFF40")), null);
        flashing.touch.onTouch(flashing, new MotionEvent(MotionEvent.ACTION_DOWN, 50));
        check(flashing.overlay.layers.size() == 1, "press wash was not added");
        ColorDrawable wash = flashing.overlay.layers.get(0);
        check(wash.alpha == 64, "press wash did not preserve color alpha");
        tree.animators.get(tree.animators.size() - 1).finish();
        check(wash.alpha == 0 && flashing.overlay.layers.isEmpty(), "press wash was not cleared at animation end");

        android.graphics.Path path = parseSvgPath("M1-2 3,4 Q.5 6 7 8 C1 2 3 4 5 6 Z M0 0");
        check(path.ops.equals(List.of("M 1.0 -2.0", "L 3.0 4.0", "Q 0.5 6.0 7.0 8.0",
            "C 1.0 2.0 3.0 4.0 5.0 6.0", "Z", "M 0.0 0.0")), "vector operands parsed incorrectly");
        check(parseSvgPath("M1 2 L3").ops.equals(List.of("M 1.0 2.0")), "incomplete path added a line");
    }
`+strings.Join([]string{hold, root, scrubCancel, subtreeCancel, reconcileChildren, touch, button, animation, vectorPath}, "\n")+"\n}")
}

func TestAndroidViewTreeHostCallbacksRequireCurrentFrame(t *testing.T) {
	body, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	callbacks := androidJavaSection(t, source, "                viewTree.bind(screen,", "            } else if(viewTree!=null)")
	canAct := androidJavaSection(t, source, "    private boolean canAct(Frame f)", "    private void action(")
	queue := androidJavaSection(t, source, "    private static final int MAX_QUEUED_VIEW_ACTIONS", "    private boolean tryRefreshView(")
	settlement := androidJavaSection(t, source, "        if(orientationReceipt ||", "    private void applyMutation(")
	handleError := androidJavaSection(t, source, "    private boolean error(JSONObject reply,Frame f)", "    private static final int MAX_QUEUED_VIEW_ACTIONS")
	runAndroidJavaFixture(t, "ViewTreeFrames", `import java.util.*;
import java.util.function.*;

class ViewTreeFrames {
    static class JSONObject extends HashMap<String, Object> {
        boolean has(String name) { return containsKey(name); }
        JSONObject optJSONObject(String name) { return get(name) instanceof JSONObject ? (JSONObject) get(name) : null; }
        String optString(String name) { return optString(name, ""); }
        String optString(String name, String fallback) { return get(name) instanceof String ? (String) get(name) : fallback; }
        long optLong(String name) { return get(name) instanceof Number ? ((Number) get(name)).longValue() : 0; }
    }
    static class android {
        static class view {
            interface ViewParent { ViewParent getParent(); }
        }
    }
    static class View implements android.view.ViewParent {
        static final int VISIBLE = 0;
        public android.view.ViewParent getParent() { return null; }
        void setVisibility(int visibility) {}
    }
    static class EditText extends View {
        void setError(String message) {}
    }
    static class FormControls {
        interface FieldControl { void setError(String message); }
    }
    static class Log {
        static void w(String tag, String message) {}
    }
    static class Services {
        boolean busy() { return false; }
    }
    static class Component {
        Object view() { return this; }
    }
    static class ComponentSlot { final Component component = new Component(); }
    Frame current;
    Object presentation;
    final Services services = new Services();
    boolean foreground = true, destroyed, navigationPending;
    long foregroundGeneration;
    int refreshes;
    final List<String> events = new ArrayList<>();
    final List<Map<String, String>> sentValues = new ArrayList<>();
    void action(Frame frame, String name, Map<String,String> values, Runnable rejected) {
        if (!canAct(frame)) return;
        events.add(name);
        sentValues.add(values);
    }
    void navigate(String destination) { events.add(destination); }
    void refresh(Frame frame) { refreshes++; }
    void failure(String message, Exception cause) { throw new AssertionError(message, cause); }
`+canAct+queue+handleError+`

    void settle(Frame f, JSONObject response) {
        f.busy = false;
        boolean orientationReceipt = false;
        JSONObject nav = response.optJSONObject("navigation");
`+settlement+`

    static class Tree {
        BiConsumer<String, Map<String,String>> action;
        Consumer<String> destination;
        void bind(Object screen, BiConsumer<String, Map<String,String>> action, Consumer<String> destination, Function<String,Object> component) {
            this.action = action;
            this.destination = destination;
        }
    }
    class Frame {
        final JSONObject screen = new JSONObject();
        final Tree viewTree = new Tree();
        final Map<String,ComponentSlot> components = new HashMap<>();
        final ArrayDeque<QueuedViewAction> queuedViewActions = new ArrayDeque<>();
        final Map<String, View> controls = new HashMap<>();
        final Map<String, FormControls.FieldControl> fieldControls = new HashMap<>();
        View detailsPanel;
        JSONObject lastError;
        long revision;
        String instance = "instance";
        boolean busy, uncertain, retired;
        Frame() { screen.put("view", true); }
        void status(String message) {}
        void bind() {
`+callbacks+`
        }
    }
    public static void main(String[] args) {
        ViewTreeFrames host = new ViewTreeFrames();
        Frame visible = host.new Frame();
        Frame hidden = host.new Frame();
        host.current = visible;
        visible.bind();
        hidden.bind();
        visible.viewTree.action.accept("active", Map.of());
        hidden.viewTree.action.accept("hidden", Map.of());
        visible.viewTree.destination.accept("/active");
        hidden.viewTree.destination.accept("/hidden");
        if (!host.events.equals(List.of("active", "/active"))) {
            throw new AssertionError("view event escaped its current frame: " + host.events);
        }

        visible.busy = true;
        Map<String, String> values = new HashMap<>(Map.of("slot", "first"));
        visible.viewTree.action.accept("first", values);
        values.put("slot", "updated");
        visible.viewTree.action.accept("second", values);
        for (int i = 2; i <= MAX_QUEUED_VIEW_ACTIONS; i++) {
            visible.viewTree.action.accept("tap-" + i, Map.of());
        }
        check(visible.queuedViewActions.size() == MAX_QUEUED_VIEW_ACTIONS, "queue did not enforce its cap");
        check(host.events.size() == 2, "busy input dispatched before settlement");
        host.settle(visible, new JSONObject());
        check(visible.queuedViewActions.size() == MAX_QUEUED_VIEW_ACTIONS - 1, "settlement did not drain one input");
        host.settle(visible, new JSONObject());
        check(host.refreshes == 0, "settlement refreshed between queued actions");
        check(host.events.subList(2, 4).equals(List.of("first", "second")), "queue changed input order");
        check("first".equals(host.sentValues.get(1).get("slot")), "queue did not take a copy of action values");

        host.foregroundGeneration++;
        check(!host.drainQueuedViewAction(visible) && visible.queuedViewActions.isEmpty(), "old foreground generation replayed taps");
        visible.busy = true;
        visible.viewTree.action.accept("old-screen", Map.of());
        host.current = hidden;
        visible.busy = false;
        check(!host.drainQueuedViewAction(visible) && visible.queuedViewActions.isEmpty(), "navigation replayed old taps");

        host.current = visible;
        visible.busy = true;
        visible.viewTree.action.accept("old-instance", Map.of());
        visible.instance = "replacement";
        visible.busy = false;
        check(!host.drainQueuedViewAction(visible) && visible.queuedViewActions.isEmpty(), "replacement instance replayed old taps");

        host.foreground = false;
        visible.busy = true;
        visible.viewTree.action.accept("background", Map.of());
        check(visible.queuedViewActions.isEmpty(), "background input was queued");

        host.foreground = true;
        visible.screen.put("form", new JSONObject());
        visible.viewTree.action.accept("form", Map.of());
        check(visible.queuedViewActions.isEmpty(), "busy editor input was queued");
        visible.screen.remove("form");

        visible.viewTree.action.accept("before-error", Map.of());
        check(visible.queuedViewActions.size() == 1, "expected to queue input before an error");
        JSONObject rejected = new JSONObject();
        rejected.put("error", new JSONObject());
        check(host.error(rejected, visible) && visible.queuedViewActions.isEmpty(), "error did not discard queued input");
        int sent = host.events.size();
        host.settle(visible, new JSONObject());
        check(host.events.size() == sent && host.refreshes == 1, "settlement after an error replayed old queued input");

        for (String kind : List.of("share", "navigation")) {
            visible.busy = true;
            visible.viewTree.action.accept("before-" + kind, Map.of());
            check(visible.queuedViewActions.size() == 1, "expected queued input before " + kind);
            JSONObject response = new JSONObject();
            response.put(kind, new JSONObject());
            host.settle(visible, response);
            check(visible.queuedViewActions.isEmpty() && host.events.size() == sent, kind + " did not discard queued input");
        }
    }
    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
`)
}

func TestAndroidHapticsAdapterRequestAndVisibility(t *testing.T) {
	body, err := fs.ReadFile(haptics.Definition().Assets, "GofastrHaptics.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	keys := androidJavaSection(t, source, "    private static final Set<String> KEYS", "    public GofastrHaptics()")
	request := androidJavaSection(t, source, "    static final class Request", "    private static boolean play(")
	play := androidJavaSection(t, source, "    private static boolean play(", "    static int feedbackConstant(")
	runAndroidJavaFixture(t, "HapticsFixture", `import java.util.*;

class HapticsFixture {
    static class JSONObject extends HashMap<String,Object> {
        Object opt(String key) { return get(key); }
        Iterator<String> keys() { return keySet().iterator(); }
        boolean has(String key) { return containsKey(key); }
        boolean isNull(String key) { return get(key) == null; }
    }
    static class Window {
        final View decor = new View();
        View getDecorView() { return decor; }
    }
    static class Activity {
        final Window window = new Window();
        boolean isFinishing() { return false; }
        boolean isDestroyed() { return false; }
        Window getWindow() { return window; }
    }
    static class View {
        boolean attached = true, shown = true;
        int feedbackCalls;
        boolean isAttachedToWindow() { return attached; }
        boolean isShown() { return shown; }
        boolean performHapticFeedback(int style) { feedbackCalls++; return true; }
    }
    static Boolean vibrate(Activity activity, Request request) { return null; }
    static int feedbackConstant(String style) { return 1; }
    public static void main(String[] args) {
        JSONObject json = new JSONObject();
        json.put("style", "light");
        for (double intensity : new double[] {-0.01, 1.01, Double.NaN}) {
            json.put("intensity", intensity);
            try {
                Request.parse(json);
                throw new AssertionError("accepted invalid intensity " + intensity);
            } catch (IllegalArgumentException expected) {}
        }
        json.put("intensity", 0.6);
        Request parsed = Request.parse(json);
        if (parsed.intensity != 0.6) throw new AssertionError("valid intensity lost");
        Activity activity = new Activity();
        View view = activity.window.decor;
        view.shown = false;
        if (play(activity, parsed)) throw new AssertionError("hidden view played feedback");
        view.shown = true;
        view.attached = false;
        if (play(activity, parsed)) throw new AssertionError("detached view played feedback");
        view.attached = true;
        if (!play(activity, parsed) || view.feedbackCalls != 1) throw new AssertionError("visible view did not play exactly once");
    }
`+strings.Join([]string{keys, request, play}, "\n")+"\n}")
}

func TestAndroidViewTreePatchAndMotionMath(t *testing.T) {
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	pure := androidJavaSection(t, source, "    static double applyRubberBand(", "\n}")

	beforeBtn := nativeui.ButtonNode("Old", "old-act", map[string]string{"item": "1"}).WithID("btn")
	beforeBtn.AccessibilityLabel = "Old button"
	before := nativeui.VStack(8,
		nativeui.TextNode("DropZero", nil).WithID("drop0"),
		nativeui.TextNode("40", nil).WithID("a"),
		nativeui.SwitchNode("Mute", true, "toggle", map[string]string{"k": "v1"}).WithID("c"),
		beforeBtn,
	).WithID("root")

	afterBtn := nativeui.ButtonNode("New", "new-act", map[string]string{"item": "2"}).WithID("btn")
	afterBtn.AccessibilityLabel = "New button"
	after := nativeui.VStack(8,
		nativeui.TextNode("InsZero", nil).WithID("ins0"),
		nativeui.SwitchNode("Mute", false, "toggle2", map[string]string{"k": "v2"}).WithID("c"),
		nativeui.TextNode("39", nil).WithID("a"),
		afterBtn,
		nativeui.VectorNode("M0 0", "#FFFFFF", 24, 0).WithID("v"),
	).WithID("root")

	patch, changed := nativeui.DiffView(&before, &after)
	if !changed || patch == nil {
		t.Fatalf("expected Go DiffView patch")
	}
	baseRaw, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	patchRaw, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}

	runAndroidJavaFixture(t, "ViewPatchMotionFixture", `import java.util.*;

class ViewPatchMotionFixture {
`+androidJSONFixtureStubs+`    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    public static void main(String[] args) {
        check(applyRubberBand(-200, -100, 0, false) == -100, "clamp failed");
        double rb = applyRubberBand(-220, -100, 0, true);
        check(rb < -100 && rb > -172, "rubber band out of asymptotic range: " + rb);
        check(Math.abs(evaluateMotionBinding(0.5, 0, 1, 1.0, 0.4, true) - 0.7) < 1e-6, "binding interpolation failed");
        check(Math.abs(evaluateMotionBinding(2.0, 0, 1, 1.0, 0.4, true) - 0.4) < 1e-6, "binding clamp failed");
        check(chooseMotionSnapIndex(-90, 0, new double[][]{{0, 0}, {-120, 0}}) == 1, "snap selection failed");

        JSONObject base = new JSONObject(`+strconv.Quote(string(baseRaw))+`);
        JSONObject patch = new JSONObject(`+strconv.Quote(string(patchRaw))+`);
        JSONObject next = applyPatchToNode(base, patch);
        check(next != null, "Go-generated patch returned null");
        JSONArray kids = next.optJSONArray("children");
        check(kids != null && kids.length() == 5, "unexpected child count: " + (kids == null ? -1 : kids.length()));
        check("ins0".equals(kids.optJSONObject(0).optString("id", "")) && "InsZero".equals(kids.optJSONObject(0).optString("text", "")), "index-0 insert mismatch");
        check("c".equals(kids.optJSONObject(1).optString("id", "")) && !kids.optJSONObject(1).optBoolean("checked", false) && "toggle2".equals(kids.optJSONObject(1).optString("action", "")), "reordered switch action/checked mismatch");
        check("a".equals(kids.optJSONObject(2).optString("id", "")) && "39".equals(kids.optJSONObject(2).optString("text", "")), "patched text mismatch");
        JSONObject btn = kids.optJSONObject(3);
        check("btn".equals(btn.optString("id", "")) && "New".equals(btn.optString("label", "")) && "new-act".equals(btn.optString("action", ""))
            && "2".equals(btn.optJSONObject("values").optString("item", "")) && "New button".equals(btn.optString("accessibilityLabel", "")), "set-gestures/accessibility button mismatch: " + btn);
        check("v".equals(kids.optJSONObject(4).optString("id", "")) && "M0 0".equals(kids.optJSONObject(4).optString("pathData", "")), "inserted vector mismatch");

        JSONObject badPatch = new JSONObject("{\"ops\":[{\"op\":\"set-text\",\"path\":[9],\"text\":\"oops\"}]}");
        check(applyPatchToNode(base, badPatch) == null, "out-of-range path did not return null");
    }
`+pure+"\n}")
}

// androidJSONFixtureStubs is a small org.json stand-in for JVM fixtures that
// run extracted ViewTree.java sections on Go-generated JSON.
const androidJSONFixtureStubs = `    static class JSONException extends RuntimeException {
        JSONException(String msg) { super(msg); }
    }
    static class JSONObject {
        final LinkedHashMap<String, Object> map = new LinkedHashMap<>();
        JSONObject() {}
        JSONObject(String raw) {
            Object parsed = parseValue(raw, new int[]{0});
            if (!(parsed instanceof JSONObject)) throw new JSONException("expected object");
            map.putAll(((JSONObject) parsed).map);
        }
        boolean has(String k) { return map.containsKey(k); }
        boolean isNull(String k) { return !map.containsKey(k) || map.get(k) == null; }
        Object opt(String k) { return map.get(k); }
        Iterator<String> keys() { return map.keySet().iterator(); }
        JSONObject put(String k, Object v) { map.put(k, v); return this; }
        void remove(String k) { map.remove(k); }
        String optString(String k, String fb) { Object v = map.get(k); return v instanceof String ? (String) v : fb; }
        boolean optBoolean(String k, boolean fb) { Object v = map.get(k); return v instanceof Boolean ? (Boolean) v : fb; }
        int optInt(String k, int fb) { Object v = map.get(k); return v instanceof Number ? ((Number) v).intValue() : fb; }
        double optDouble(String k, double fb) { Object v = map.get(k); return v instanceof Number ? ((Number) v).doubleValue() : fb; }
        JSONObject optJSONObject(String k) { Object v = map.get(k); return v instanceof JSONObject ? (JSONObject) v : null; }
        JSONArray optJSONArray(String k) { Object v = map.get(k); return v instanceof JSONArray ? (JSONArray) v : null; }
        @Override public String toString() {
            StringBuilder sb = new StringBuilder("{");
            boolean first = true;
            for (Map.Entry<String, Object> e : map.entrySet()) {
                if (!first) sb.append(',');
                first = false;
                sb.append('"').append(e.getKey()).append("\":");
                appendVal(sb, e.getValue());
            }
            return sb.append('}').toString();
        }
    }
    static class JSONArray {
        final List<Object> items = new ArrayList<>();
        int length() { return items.size(); }
        Object get(int i) { return items.get(i); }
        JSONArray put(Object v) { items.add(v); return this; }
        JSONArray put(int i, Object v) { items.set(i, v); return this; }
        int optInt(int i, int fb) { Object v = (i >= 0 && i < items.size()) ? items.get(i) : null; return v instanceof Number ? ((Number) v).intValue() : fb; }
        String optString(int i, String fb) { Object v = (i >= 0 && i < items.size()) ? items.get(i) : null; return v instanceof String ? (String) v : fb; }
        JSONObject optJSONObject(int i) { Object v = (i >= 0 && i < items.size()) ? items.get(i) : null; return v instanceof JSONObject ? (JSONObject) v : null; }
        @Override public String toString() {
            StringBuilder sb = new StringBuilder("[");
            for (int i = 0; i < items.size(); i++) {
                if (i > 0) sb.append(',');
                appendVal(sb, items.get(i));
            }
            return sb.append(']').toString();
        }
    }
    static void appendVal(StringBuilder sb, Object v) {
        if (v == null) sb.append("null");
        else if (v instanceof String) sb.append('"').append(v).append('"');
        else sb.append(v.toString());
    }
    static Object parseValue(String s, int[] p) {
        while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
        char c = s.charAt(p[0]);
        if (c == '{') {
            p[0]++;
            JSONObject obj = new JSONObject();
            while (true) {
                while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
                if (s.charAt(p[0]) == '}') { p[0]++; return obj; }
                String key = (String) parseValue(s, p);
                while (s.charAt(p[0]) != ':') p[0]++;
                p[0]++;
                obj.put(key, parseValue(s, p));
                while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
                if (s.charAt(p[0]) == ',') p[0]++;
            }
        }
        if (c == '[') {
            p[0]++;
            JSONArray arr = new JSONArray();
            while (true) {
                while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
                if (s.charAt(p[0]) == ']') { p[0]++; return arr; }
                arr.put(parseValue(s, p));
                while (p[0] < s.length() && Character.isWhitespace(s.charAt(p[0]))) p[0]++;
                if (s.charAt(p[0]) == ',') p[0]++;
            }
        }
        if (c == '"') {
            p[0]++;
            int start = p[0];
            while (s.charAt(p[0]) != '"') p[0]++;
            String out = s.substring(start, p[0]);
            p[0]++;
            return out;
        }
        if (s.startsWith("true", p[0])) { p[0] += 4; return Boolean.TRUE; }
        if (s.startsWith("false", p[0])) { p[0] += 5; return Boolean.FALSE; }
        if (s.startsWith("null", p[0])) { p[0] += 4; return null; }
        int start = p[0];
        while (p[0] < s.length() && "0123456789.-".indexOf(s.charAt(p[0])) >= 0) p[0]++;
        String num = s.substring(start, p[0]);
        return num.contains(".") ? Double.parseDouble(num) : Integer.parseInt(num);
    }
`
