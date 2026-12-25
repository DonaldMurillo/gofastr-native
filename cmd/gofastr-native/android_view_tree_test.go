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
	t.Parallel()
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
        boolean optBoolean(String key, boolean fallback) {
            if (!values.containsKey(key)) return fallback;
            return "true".equals(values.get(key));
        }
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
        static final int ACTION_DOWN=0, ACTION_UP=1, ACTION_MOVE=2, ACTION_CANCEL=3, ACTION_POINTER_DOWN=5, ACTION_POINTER_UP=6;
        final int action;
        final float x, y;
        final float[] xs;
        final float[] ys;
        final int[] ids;
        long eventTime = 1L;
        int pointerCount = 1;
        int actionIndex = 0;
        MotionEvent(int action, float x) { this(action, x, 50); }
        MotionEvent(int action, float x, float y) {
            this.action = action;
            this.x = x;
            this.y = y;
            this.xs = new float[] { x };
            this.ys = new float[] { y };
            this.ids = new int[] { 0 };
        }
        MotionEvent(int action, int actionIndex, float[] xs, float[] ys) {
            this.action = action;
            this.actionIndex = actionIndex;
            this.pointerCount = xs.length;
            this.x = xs[0];
            this.y = ys[0];
            this.xs = xs;
            this.ys = ys;
            this.ids = new int[xs.length];
            for (int i = 0; i < xs.length; i++) this.ids[i] = i;
        }
        static MotionEvent obtain(long down, long time, int action, float x, float y, int meta) { return new MotionEvent(action, x, y); }
        long getDownTime() { return 0; }
        long getEventTime() { return eventTime; }
        void recycle() {}
        int getActionMasked() { return action; }
        int getActionIndex() { return actionIndex; }
        int getPointerCount() { return pointerCount; }
        int getPointerId(int idx) { return idx < ids.length ? ids[idx] : idx; }
        float getX() { return x; }
        float getY() { return y; }
        float getX(int idx) { return idx < xs.length ? xs[idx] : x; }
        float getY(int idx) { return idx < ys.length ? ys[idx] : y; }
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
        static class os {
            static class SystemClock {
                static long offset = 0L;
                static long uptimeMillis() { return System.nanoTime() / 1_000_000L + offset; }
            }
        }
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

    static class DrawOverlayView { void cancelPending() {} }
    static class MountedNode {
        JSONObject node = new JSONObject(Map.of());
        View view = new View();
        ValueAnimator motionAnimator;
        Runnable scrubCancel;
        DrawOverlayView drawOverlay;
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
    boolean dragActive, scrubActive, rebuilding;
    long lastDragEndMs, lastScrubEndMs, lastSwipeEndMs, lastHoldEndMs;
    int gaugeShown, gaugeUpdated, gaugeHidden;
    boolean handleDragPointerEvent(MotionEvent ev) { return false; }
    boolean handleRootSwipeEvent(MotionEvent ev) { return false; }
    boolean hasActiveSwipeCandidate() { return false; }
    float resolveScrubHalfSpan(View v) { return Math.max(dpFloat(56), Math.min(v.getHeight() * 0.44f, dpFloat(150))); }
    Object showScrubGauge(View v, String accentHex, boolean hasTapHold) { gaugeShown++; return new Object(); }
    void updateScrubGauge(Object handle, int value, int delta, float norm, String speedText) { gaugeUpdated++; }
    void hideScrubGauge(Object handle) { gaugeHidden++; }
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

    /** Lands fingers one by one, waits heldMs, then lifts them in reverse order. */
    static void fingerTap(View v, int fingers, long heldMs) {
        v.touch.onTouch(v, new MotionEvent(MotionEvent.ACTION_DOWN, 50, 50));
        for (int n = 2; n <= fingers; n++) {
            float[] xs = new float[n], ys = new float[n];
            for (int i = 0; i < n; i++) { xs[i] = 50 + 10 * i; ys[i] = 50; }
            v.touch.onTouch(v, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, n - 1, xs, ys));
        }
        android.os.SystemClock.offset += heldMs;
        for (int n = fingers; n >= 2; n--) {
            float[] xs = new float[n], ys = new float[n];
            for (int i = 0; i < n; i++) { xs[i] = 50 + 10 * i; ys[i] = 50; }
            v.touch.onTouch(v, new MotionEvent(MotionEvent.ACTION_POINTER_UP, n - 1, xs, ys));
        }
        v.touch.onTouch(v, new MotionEvent(MotionEvent.ACTION_UP, 50, 50));
    }

    public static void main(String[] args) {
        ViewTree tree = new ViewTree(new Context());
        View card = new View();
        tree.attachTapHoldGesture(card, new JSONObject("tap"), new JSONObject("hold"), null);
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
        tree.lastDragEndMs = tree.monotonicMs() + 60000;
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
        View multiCard = new View();
        tree.attachTapHoldGesture(
            multiCard,
            new JSONObject("tap"),
            new JSONObject("hold"),
            new JSONObject(Map.of("action", "multi-dec", "touches", "2", "flashHex", "#FFFFFF40"))
        );
        // 2-finger tap cancels pending hold, suppresses 1-finger tap, and dispatches multi-dec once on final lift.
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_DOWN, 50, 50));
        check(tree.activeHold != null, "1st finger down did not start hold");
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, new float[]{50, 75}, new float[]{50, 55}));
        check(tree.activeHold == null, "2nd finger down did not cancel hold");
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, new float[]{50, 75}, new float[]{50, 55}));
        check(tree.actions.isEmpty(), "multi-tap fired before all fingers lifted");
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_UP, 50, 50));
        check(tree.actions.equals(List.of("multi-dec")), "2-finger tap did not fire multi-dec exactly once: " + tree.actions);
        check(tree.animators.size() == 1, "2-finger tap did not trigger flash animator: " + tree.animators.size());
        tree.animators.clear();

        // Single-finger tap still fires immediately on the same node.
        tree.actions.clear();
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_DOWN, 50, 50));
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_UP, 50, 50));
        check(tree.actions.equals(List.of("tap")), "single-finger tap failed on multi-tap node: " + tree.actions);

        // Moving fingers beyond slop cancels multi-tap without firing tap either.
        tree.actions.clear();
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_DOWN, 50, 50));
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, new float[]{50, 75}, new float[]{50, 55}));
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_MOVE, 0, new float[]{50, 75}, new float[]{95, 55}));
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, new float[]{50, 75}, new float[]{95, 55}));
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_UP, 50, 95));
        check(tree.actions.isEmpty(), "dragged 2-finger gesture should not fire tap or multi-tap: " + tree.actions);

        // If 1-finger hold already fired before 2nd finger landed, multi-tap must NOT fire.
        tree.actions.clear();
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_DOWN, 50, 50));
        tree.activeHold.fired = true;
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, new float[]{50, 75}, new float[]{50, 55}));
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, new float[]{50, 75}, new float[]{50, 55}));
        multiCard.touch.onTouch(multiCard, new MotionEvent(MotionEvent.ACTION_UP, 50, 50));
        check(tree.actions.isEmpty(), "multi-tap fired after 1-finger hold had already fired: " + tree.actions);

        // The required finger count holds: a touches:3 node ignores two fingers.
        tree.actions.clear();
        tree.animators.clear();
        View three = new View();
        tree.attachTapHoldGesture(three, new JSONObject("tap"), null, new JSONObject(Map.of("action", "multi3", "touches", "3")));
        fingerTap(three, 2, 0);
        check(tree.actions.isEmpty(), "two fingers fired a touches:3 multi-tap or a tap: " + tree.actions);
        fingerTap(three, 3, 0);
        check(tree.actions.equals(List.of("multi3")), "three fingers did not fire the touches:3 multi-tap: " + tree.actions);

        // Touches above 4 clamp to 4.
        tree.actions.clear();
        View clamped = new View();
        tree.attachTapHoldGesture(clamped, new JSONObject("tap"), null, new JSONObject(Map.of("action", "multi4", "touches", "9")));
        fingerTap(clamped, 3, 0);
        check(tree.actions.isEmpty(), "touches:9 fired on three fingers: " + tree.actions);
        fingerTap(clamped, 4, 0);
        check(tree.actions.equals(List.of("multi4")), "touches:9 did not clamp to four fingers: " + tree.actions);

        // A press longer than 450 ms is not a multi-tap; a shorter one is.
        tree.actions.clear();
        fingerTap(multiCard, 2, 500);
        check(tree.actions.isEmpty(), "a 500 ms two-finger press fired the multi-tap: " + tree.actions);
        fingerTap(multiCard, 2, 400);
        check(tree.actions.equals(List.of("multi-dec")), "a 400 ms two-finger tap did not fire: " + tree.actions);

        // A node with only onMultiTap fires it from touch and from the
        // keyboard, TalkBack and Switch Access click path; one finger does nothing.
        tree.actions.clear();
        View only = new View();
        tree.attachTapHoldGesture(only, null, null, new JSONObject(Map.of("action", "only")));
        check(only.touch != null && only.click != null && only.longClick == null, "onMultiTap-only node missing touch or click listener");
        only.touch.onTouch(only, new MotionEvent(MotionEvent.ACTION_DOWN, 50, 50));
        only.touch.onTouch(only, new MotionEvent(MotionEvent.ACTION_UP, 50, 50));
        check(tree.actions.isEmpty() && tree.activeHold == null, "one finger acted on an onMultiTap-only node: " + tree.actions);
        fingerTap(only, 2, 0);
        check(tree.actions.equals(List.of("only")), "two fingers did not fire an onMultiTap-only node: " + tree.actions);
        only.click.accept(only);
        check(tree.actions.equals(List.of("only", "only")), "click on an onMultiTap-only node did not dispatch it: " + tree.actions);
        only.enabled = false;
        only.click.accept(only);
        check(tree.actions.size() == 2, "disabled onMultiTap-only click dispatched");
        only.enabled = true;

        // On a scrub node a second finger ends the pending scrub and reaches the multi-tap.
        tree.actions.clear();
        View scrubMulti = new View();
        MountedNode scrubMultiMounted = new MountedNode();
        tree.attachScrubGesture(scrubMultiMounted, scrubMulti, new JSONObject(Map.of("action", "scrub", "initialValue", "10", "delayMs", "240")),
            null, null, new JSONObject(Map.of("action", "scrub-multi")));
        scrubMulti.touch.onTouch(scrubMulti, new MotionEvent(MotionEvent.ACTION_DOWN, 50, 50));
        check(!tree.handler.posted.isEmpty(), "scrub did not schedule its start");
        scrubMulti.touch.onTouch(scrubMulti, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, new float[]{50, 60}, new float[]{50, 50}));
        check(tree.handler.posted.isEmpty(), "a second finger did not end the pending scrub");
        scrubMulti.touch.onTouch(scrubMulti, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, new float[]{50, 60}, new float[]{50, 50}));
        scrubMulti.touch.onTouch(scrubMulti, new MotionEvent(MotionEvent.ACTION_UP, 50, 50));
        check(tree.actions.equals(List.of("scrub-multi")), "two fingers on a scrub node did not fire the multi-tap: " + tree.actions);
        check(tree.handler.posted.isEmpty() && !tree.scrubActive, "a second finger left the scrub timer pending");
        tree.actions.clear();
        tree.animators.clear();

        // Without OnMultiTap a second finger leaves the pending scrub alone:
        // the start timer stays posted and the scrub starts when it runs.
        View scrubPlain = new View();
        MountedNode scrubPlainMounted = new MountedNode();
        tree.attachScrubGesture(scrubPlainMounted, scrubPlain, new JSONObject(Map.of("action", "scrub-plain", "initialValue", "10", "delayMs", "240")),
            new JSONObject("plain-tap"), null, null);
        scrubPlain.touch.onTouch(scrubPlain, new MotionEvent(MotionEvent.ACTION_DOWN, 50, 50));
        check(tree.handler.posted.size() == 1, "scrub without OnMultiTap did not schedule its start");
        scrubPlain.touch.onTouch(scrubPlain, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, new float[]{50, 60}, new float[]{50, 50}));
        check(tree.handler.posted.size() == 1, "a second finger ended the pending scrub on a node without OnMultiTap");
        scrubPlain.touch.onTouch(scrubPlain, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, new float[]{50, 60}, new float[]{50, 50}));
        check(tree.handler.posted.size() == 1 && tree.actions.isEmpty(), "a lifted second finger ended the pending scrub or acted: " + tree.actions);
        tree.handler.runNext();
        check(tree.scrubActive, "the scrub did not start after a second finger on a node without OnMultiTap");
        scrubPlain.touch.onTouch(scrubPlain, new MotionEvent(MotionEvent.ACTION_MOVE, 50, 20));
        scrubPlain.touch.onTouch(scrubPlain, new MotionEvent(MotionEvent.ACTION_UP, 50, 20));
        check(tree.actions.equals(List.of("scrub-plain")) && !"10".equals(tree.actionValues.get(0).get("value")),
            "scrub after a second finger did not commit a changed value: " + tree.actions + " " + tree.actionValues);
        check(tree.handler.posted.isEmpty() && !tree.scrubActive, "scrub after a second finger left a timer or stayed active");
        tree.actions.clear();
        tree.actionValues.clear();
        tree.lastScrubEndMs = 0;

        // Scrub + multiTap test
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
        tree.attachScrubGesture(scrubMounted, scrub, scrubSpec, new JSONObject("tap"), new JSONObject(Map.of("action", "hold", "delayMs", "50")), null);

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

        tree.lastScrubEndMs = 0;
        View destination = tree.buildButton(new JSONObject(Map.of("destination", "/details")));
        destination.click.accept(destination);
        View action = tree.buildButton(new JSONObject("reset"));
        action.click.accept(action);
        check(tree.destinations.equals(List.of("/details")) && tree.actions.equals(List.of("reset")), "button routed to the wrong callback");
        tree.onDestination = null;
        destination.click.accept(destination);
        check(tree.actions.equals(List.of("reset")), "destination without handler dispatched an action");
        // Button suppresses activation during drag, scrub, or cooldown.
        tree.actions.clear();
        tree.dragActive = true;
        action.click.accept(action);
        tree.dragActive = false;
        tree.scrubActive = true;
        action.click.accept(action);
        tree.scrubActive = false;
        tree.lastSwipeEndMs = tree.monotonicMs() + 60000;
        action.click.accept(action);
        tree.lastSwipeEndMs = 0;
        tree.lastScrubEndMs = tree.monotonicMs() + 60000;
        action.click.accept(action);
        tree.lastScrubEndMs = 0;
        check(tree.actions.isEmpty(), "button fired during drag/scrub/swipe cooldown: " + tree.actions);

        // InstantDrag scrub starts immediately on drag without hold delay and preserves quick tap.
        tree.actions.clear();
        tree.actionValues.clear();
        tree.lastScrubEndMs = 0;
        tree.gaugeShown = 0;
        tree.gaugeUpdated = 0;
        tree.gaugeHidden = 0;
        View corner = new View();
        MountedNode cornerMounted = new MountedNode();
        JSONObject instantSpec = new JSONObject(Map.of(
            "action", "cmd_scrub",
            "initialValue", "3",
            "minValue", "0",
            "maxValue", "21",
            "step", "1",
            "fastStep", "5",
            "instantDrag", "true"
        ));
        tree.attachScrubGesture(cornerMounted, corner, instantSpec, new JSONObject("open_cmd"), null);
        // Busy guards on scrub ACTION_DOWN: dragActive or scrubActive blocks starting a new scrub.
        tree.dragActive = true;
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_DOWN, 20, 50));
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_MOVE, 20, 20));
        check(!tree.scrubActive && tree.gaugeShown == 0, "dragActive did not block scrub ACTION_DOWN");
        tree.dragActive = false;
        tree.scrubActive = true;
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_DOWN, 20, 50));
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_MOVE, 20, 20));
        check(tree.gaugeShown == 0, "existing scrubActive did not block second scrub ACTION_DOWN");
        tree.scrubActive = false;

        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_DOWN, 20, 20));
        check(tree.handler.posted.isEmpty(), "instantDrag should not arm a hold delay timer");
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_MOVE, 20, 23));
        check(!tree.scrubActive && tree.gaugeShown == 0, "movement below 8dp slop must not start instantDrag");
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_UP, 20, 20));
        check(tree.actions.equals(List.of("open_cmd")), "quick tap on instantDrag did not fire onTap: " + tree.actions);
        check(tree.gaugeShown == 0, "quick tap on instantDrag should not show scrub gauge");

        tree.actions.clear();
        tree.actionValues.clear();
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_DOWN, 20, 50));
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_MOVE, 20, 30));
        check(tree.scrubActive && tree.gaugeShown == 1 && tree.gaugeUpdated >= 1,
            "instantDrag did not activate scrubbing and show floating gauge immediately");
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_UP, 20, 30));
        check(!tree.scrubActive && tree.gaugeHidden == 1 && tree.handler.posted.isEmpty(),
            "instantDrag release did not hide gauge and clear timers");
        check(tree.lastScrubEndMs > 0 && tree.isGestureActiveOrCoolingDown(),
            "scrub release did not record lastScrubEndMs cooldown");
        // Post-scrub cooldown suppresses immediate button activation
        action.click.accept(action);
        check(tree.actions.equals(List.of("cmd_scrub"))
            && "4".equals(tree.actionValues.get(0).get("value"))
            && "1".equals(tree.actionValues.get(0).get("delta")),
            "instantDrag commit values mismatch: " + tree.actions + " " + tree.actionValues);
        tree.lastScrubEndMs = 0;

        // Mid-scrub cancelScrub and mid-scrub disabling both hide gauge and clear scrubActive
        tree.gaugeShown = 0; tree.gaugeHidden = 0;
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_DOWN, 20, 50));
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_MOVE, 20, 30));
        check(tree.scrubActive && tree.gaugeShown == 1, "second instantDrag did not show gauge");
        tree.cancelScrub(cornerMounted);
        check(!tree.scrubActive && tree.gaugeHidden == 1, "cancelScrub mid-scrub did not hide gauge and clear scrubActive");

        tree.attachScrubGesture(cornerMounted, corner, instantSpec, new JSONObject("open_cmd"), null);
        tree.gaugeShown = 0; tree.gaugeHidden = 0;
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_DOWN, 20, 50));
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_MOVE, 20, 30));
        check(tree.scrubActive && tree.gaugeShown == 1, "third instantDrag did not show gauge");
        corner.setEnabled(false);
        corner.touch.onTouch(corner, new MotionEvent(MotionEvent.ACTION_MOVE, 20, 20));
        check(!tree.scrubActive && tree.gaugeHidden == 1, "disabling mid-scrub did not hide gauge and clear scrubActive");
        corner.setEnabled(true);

        // Reattaching an idle scrub node must not clear another active scrub's scrubActive flag
        tree.scrubActive = true;
        View idleScrub = new View();
        MountedNode idleScrubM = new MountedNode();
        tree.attachScrubGesture(idleScrubM, idleScrub, instantSpec, null, null);
        tree.cancelScrub(idleScrubM);
        check(tree.scrubActive, "cancelling an idle scrub node cleared another active scrub's flag");
        tree.scrubActive = false;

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
	t.Parallel()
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
        JSONObject lastError, fieldErrors;
        long revision;
        String instance = "instance";
        boolean busy, uncertain, retired;
        Frame() { screen.put("view", true); }
        void status(String message) {}
        void showFieldErrors(String message, JSONObject errors) { fieldErrors = errors; }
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
        JSONObject error = new JSONObject();
        JSONObject fields = new JSONObject();
        fields.put("date", "Choose a date");
        error.put("fields", fields);
        rejected.put("error", error);
        check(host.error(rejected, visible) && visible.queuedViewActions.isEmpty(), "error did not discard queued input");
        check(visible.fieldErrors == fields, "error fields did not reach the frame");
        visible.fieldErrors = null;
        rejected.put("revision", 7L);
        visible.revision = 8;
        check(host.error(rejected, visible) && visible.fieldErrors == null, "errors of older text were shown at newer text");
        visible.revision = 7;
        check(host.error(rejected, visible) && visible.fieldErrors == fields, "errors of the current text were not shown");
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
	t.Parallel()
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
	t.Parallel()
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
        long optLong(String k, long fb) { Object v = map.get(k); return v instanceof Number ? ((Number) v).longValue() : fb; }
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

func TestAndroidViewTreeSwipeAndTapMultiply(t *testing.T) {
	t.Parallel()
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	dragSec := androidJavaSection(t, source, "    private void attachDragGesture(View view, JSONObject drag) {", "    /** Hit-tests enabled drop targets")
	swipeSec := androidJavaSection(t, source, "    /** Routes extra finger touchdowns anywhere on the view tree", "    /** Only plain FrameLayouts")
	activeDragSec := androidJavaSection(t, source, "    private static final class DropEntry {", "    ViewTree(Context context) {")
	rootSec := strings.Replace(androidJavaSection(t, source, "    ViewTree(Context context) {", "    View view() {"), "ViewTree(Context context)", "ViewSwipeDragFixture(Context context)", 1)
	holdSec := androidJavaSection(t, source, "    private static final class ActiveHold", "    private static final class MountedOneShotAnim")
	cooldownSec := androidJavaSection(t, source, "    /** Monotonic millisecond clock", "    private View buildBadge(")
	dragHoldSec := androidJavaSection(t, source, "    /** Movement in dp that cancels a pending hold-to-drag", "    private void removeDragOverlayViews() {")

	runAndroidJavaFixture(t, "ViewSwipeDragFixture", `import java.util.*;
import java.util.function.*;

class ViewSwipeDragFixture {
`+androidJSONFixtureStubs+`
    static class Color {
        static int rgb(int r, int g, int b) { return (0xFF << 24) | (r << 16) | (g << 8) | b; }
        static int argb(int a, int r, int g, int b) { return (a << 24) | (r << 16) | (g << 8) | b; }
        static int red(int c) { return (c >> 16) & 0xFF; }
        static int green(int c) { return (c >> 8) & 0xFF; }
        static int blue(int c) { return c & 0xFF; }
    }
    static class ColorDrawable {
        ColorDrawable(int color) {}
        void setBounds(int l, int t, int r, int b) {}
    }
    static class Overlay {
        final List<Object> layers = new ArrayList<>();
        void add(Object d) { layers.add(d); }
        void remove(Object d) { layers.remove(d); }
    }
    static class HapticFeedbackConstants { static final int VIRTUAL_KEY = 1, LONG_PRESS = 2, CLOCK_TICK = 3; }
    static class android {
        static class os {
            static class SystemClock {
                static long offset = 0L;
                static long uptimeMillis() { return System.nanoTime() / 1_000_000L + offset; }
            }
        }
        static class view {
            interface ViewParent { void requestDisallowInterceptTouchEvent(boolean d); }
        }
    }
    static class Context {}
    static class GofastrActivity { static void identify(View v, String id) {} }
    static final String VIEW_ID = "native.view.root";
    static class View {
        interface OnTouchListener { boolean onTouch(View v, MotionEvent ev); }
        OnTouchListener touch;
        Consumer<View> click;
        Predicate<View> longClick;
        final Overlay overlay = new Overlay();
        boolean enabled = true;
        float rotation = 0f;
        int left, top, width = 200, height = 200;
        int haptics = 0;
        boolean isEnabled() { return enabled; }
        void setClickable(boolean v) {}
        void setLongClickable(boolean v) {}
        void setOnTouchListener(OnTouchListener l) { touch = l; }
        void setOnClickListener(Consumer<View> l) { click = l; }
        void setOnLongClickListener(Predicate<View> l) { longClick = l; }
        android.view.ViewParent getParent() { return null; }
        int getWidth() { return width; }
        int getHeight() { return height; }
        float getRotation() { return rotation; }
        void getLocationOnScreen(int[] out) { out[0] = left; out[1] = top; }
        Overlay getOverlay() { return overlay; }
        boolean performHapticFeedback(int f) { haptics++; return true; }
        // The main-thread queue and ViewPropertyAnimator, run by hand.
        final List<Runnable> posted = new ArrayList<>();
        final List<Long> postedDelays = new ArrayList<>();
        boolean postDelayed(Runnable r, long ms) { posted.add(r); postedDelays.add(ms); return true; }
        boolean removeCallbacks(Runnable r) {
            int i = posted.indexOf(r);
            if (i >= 0) { posted.remove(i); postedDelays.remove(i); }
            return true;
        }
        /** Runs every posted runnable once, as the handler would after their delays. */
        void runPosted() {
            List<Runnable> due = new ArrayList<>(posted);
            posted.clear(); postedDelays.clear();
            for (Runnable r : due) r.run();
        }
        float alpha = 1f, scaleX = 1f, scaleY = 1f;
        float getAlpha() { return alpha; }
        float getScaleX() { return scaleX; }
        float getScaleY() { return scaleY; }
        void setAlpha(float a) { alpha = a; }
        void setScaleX(float x) { scaleX = x; }
        void setScaleY(float y) { scaleY = y; }
        final ViewPropertyAnimator animator = new ViewPropertyAnimator(this);
        ViewPropertyAnimator animate() { return animator; }
    }
    static class ViewPropertyAnimator {
        final View v;
        float fromA, fromX, fromY, toA, toX, toY;
        long duration;
        Runnable endAction;
        boolean running;
        ViewPropertyAnimator(View v) { this.v = v; }
        ViewPropertyAnimator alpha(float a) { toA = a; return this; }
        ViewPropertyAnimator scaleX(float x) { toX = x; return this; }
        ViewPropertyAnimator scaleY(float y) { toY = y; return this; }
        ViewPropertyAnimator setDuration(long d) { duration = d; return this; }
        ViewPropertyAnimator withEndAction(Runnable r) { endAction = r; return this; }
        void start() { fromA = v.alpha; fromX = v.scaleX; fromY = v.scaleY; running = true; }
        /** Cancels leave the properties where they are and skip the end action. */
        void cancel() { running = false; endAction = null; }
        void step(float t) {
            v.alpha = fromA + (toA - fromA) * t; v.scaleX = fromX + (toX - fromX) * t; v.scaleY = fromY + (toY - fromY) * t;
        }
        void finish() {
            if (!running) return;
            step(1f);
            running = false;
            Runnable r = endAction;
            endAction = null;
            if (r != null) r.run();
        }
    }
    static class FrameLayout extends View {
        int superDispatches = 0;
        int cancelDispatches = 0;
        boolean superResult = false;
        FrameLayout(Context ctx) {}
        boolean dispatchTouchEvent(MotionEvent ev) {
            superDispatches++;
            if (ev.getActionMasked() == MotionEvent.ACTION_CANCEL) cancelDispatches++;
            return superResult;
        }
    }
    static class Button extends View {}
    static class MountedNode {
        boolean actionsDisabled = false;
        View view;
    }
    static class MotionEvent {
        static final int ACTION_DOWN=0, ACTION_UP=1, ACTION_MOVE=2, ACTION_CANCEL=3, ACTION_POINTER_DOWN=5, ACTION_POINTER_UP=6;
        final int action;
        final int actionIndex;
        final long eventTime;
        final int[] ids;
        final float[] xs, ys;
        MotionEvent(int action, int actionIndex, long eventTime, int[] ids, float[] xs, float[] ys) {
            this.action = action; this.actionIndex = actionIndex; this.eventTime = eventTime;
            this.ids = ids; this.xs = xs; this.ys = ys;
        }
        static MotionEvent single(int action, long t, float x, float y) {
            return new MotionEvent(action, 0, t, new int[]{0}, new float[]{x}, new float[]{y});
        }
        static MotionEvent obtain(long down, long time, int action, float x, float y, int meta) {
            return single(action, time, x, y);
        }
        long getDownTime() { return 0L; }
        void recycle() {}
        int getActionMasked() { return action; }
        int getActionIndex() { return actionIndex; }
        long getEventTime() { return eventTime; }
        int getPointerCount() { return ids.length; }
        int getPointerId(int i) { return ids[i]; }
        float getX() { return xs[0]; }
        float getY() { return ys[0]; }
        float getX(int i) { return xs[i]; }
        float getY(int i) { return ys[i]; }
        float getRawX() { return xs[0]; }
        float getRawY() { return ys[0]; }
    }

    final Context context;
    final FrameLayout root;
    ActiveHold activeHold = null;
    final List<DropEntry> dropZones = new ArrayList<>();
    final List<SwipeEntry> swipeEntries = new ArrayList<>();
    final Map<Integer, float[]> swipePointers = new HashMap<>();
    int swipeMaxPointers = 0;
    boolean swipeFiredForStream = false;
    boolean dragActive = false, scrubActive = false;
    long lastDragEndMs = 0L, lastScrubEndMs = 0L, lastSwipeEndMs = 0L;
    ActiveDrag activeDrag = null;
    final List<String> actions = new ArrayList<>();
    final List<Map<String, String>> actionValues = new ArrayList<>();
    int overlayUpdates = 0, overlayHides = 0;
    final Map<String, MountedNode> mountedById = new HashMap<>();
    BiConsumer<String, Map<String, String>> onAction = (a, v) -> { actions.add(a); actionValues.add(v); };

    float dpFloat(double v) { return (float) v; }
    static int parseHexColor(String hex, int fb) { return fb; }
    static String spokenName(String v) { return v == null ? "" : v.trim(); }
    static Map<String, String> decodeValues(JSONObject o) {
        Map<String, String> out = new HashMap<>();
        if (o == null) return out;
        for (Map.Entry<String, Object> e : o.map.entrySet()) out.put(e.getKey(), String.valueOf(e.getValue()));
        return out;
    }
    boolean holdHadFired = false;
    boolean cancelActiveHold(boolean r) { boolean fired = holdHadFired; holdHadFired = false; return fired; }
    final List<String> flashes = new ArrayList<>();
    void showPressFlash(View v, String hex) { flashes.add(hex); }
    boolean fireAction(JSONObject a) {
        if (a == null) return false;
        String act = a.optString("action", "");
        if (!act.isEmpty() && onAction != null) { onAction.accept(act, decodeValues(a.optJSONObject("values"))); return true; }
        return false;
    }
    /** Lands fingers one by one at time t, holds heldMs, then lifts them. */
    static void dragFingerTap(View v, int fingers, long t, long heldMs) {
        v.touch.onTouch(v, MotionEvent.single(MotionEvent.ACTION_DOWN, t, 50, 50));
        for (int n = 2; n <= fingers; n++) {
            int[] ids = new int[n]; float[] xs = new float[n], ys = new float[n];
            for (int i = 0; i < n; i++) { ids[i] = i; xs[i] = 50 + 10 * i; ys[i] = 50; }
            v.touch.onTouch(v, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, n - 1, t + n, ids, xs, ys));
        }
        android.os.SystemClock.offset += heldMs;
        for (int n = fingers; n >= 2; n--) {
            int[] ids = new int[n]; float[] xs = new float[n], ys = new float[n];
            for (int i = 0; i < n; i++) { ids[i] = i; xs[i] = 50 + 10 * i; ys[i] = 50; }
            v.touch.onTouch(v, new MotionEvent(MotionEvent.ACTION_POINTER_UP, n - 1, t + 10 + n, ids, xs, ys));
        }
        v.touch.onTouch(v, MotionEvent.single(MotionEvent.ACTION_UP, t + 20, 50, 50));
    }
    boolean viewScreenRect(View v, float[] out) {
        out[0] = v.left; out[1] = v.top; out[2] = v.left + v.width; out[3] = v.top + v.height;
        return true;
    }
    float totalViewRotationDeg(View v) { return v.rotation; }
    DropEntry findDropZone(float rx, float ry, String excludeId) {
        for (DropEntry e : dropZones) {
            if (e.disabled || (!excludeId.isEmpty() && excludeId.equals(e.id))) continue;
            if (rx >= e.view.left && rx <= e.view.left + e.view.width && ry >= e.view.top && ry <= e.view.top + e.view.height) return e;
        }
        return null;
    }
    int lastOverlayCount = 0;
    void updateDragOverlay(float rx, float ry, String label, String tint, int count, boolean tapM, boolean swirl, boolean rem, String banner) {
        overlayUpdates++;
        lastOverlayCount = count;
    }
    void removeDragOverlayViews() { overlayHides++; }
    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }

    public static void main(String[] args) {
        ViewSwipeDragFixture f = new ViewSwipeDragFixture(new Context());

        // 1. Directional swipe matching
        check(matchesSwipeDirection("up", 5, -40, 36), "up should match");
        check(!matchesSwipeDirection("up", 5, 40, 36), "down should not match up");
        check(!matchesSwipeDirection("up", 60, -40, 36), "diagonal >0.7 must not match up");
        check(matchesSwipeDirection("down", 0, 50, 36), "down should match");
        check(matchesSwipeDirection("left", -45, 5, 36), "left should match");
        check(matchesSwipeDirection("right", 45, 5, 36), "right should match");
        check(matchesSwipeDirection("horizontal", -45, 10, 36), "horizontal should match");
        check(matchesSwipeDirection("vertical", 10, -45, 36), "vertical should match");
        check(matchesSwipeDirection("any", 30, 30, 36), "any should match diagonal");
        check(!matchesSwipeDirection("any", 10, 10, 36), "short movement must not match");

        // 2. Swipe-only node driven end-to-end through root.dispatchTouchEvent (no touch-consuming child!)
        View swipeOnly = new View();
        swipeOnly.left = 0; swipeOnly.top = 0; swipeOnly.width = 200; swipeOnly.height = 200;
        MountedNode swipeOnlyM = new MountedNode();
        f.swipeEntries.add(new SwipeEntry(swipeOnlyM, swipeOnly, new JSONObject("{\"action\":\"next_card\",\"direction\":\"left\",\"touches\":1}"), false));
        f.root.superResult = false;
        check(f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 1, 150, 100)),
            "root.dispatchTouchEvent must return true on ACTION_DOWN for swipe-only node");
        check(f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_MOVE, 2, 90, 100)),
            "root.dispatchTouchEvent must handle swipe MOVE");
        check(f.root.cancelDispatches == 1, "firing swipe must dispatch ACTION_CANCEL to children");
        // Second MOVE in same stream must NOT flood/re-fire even after the 240ms cooldown elapses
        f.lastSwipeEndMs = 0L;
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_MOVE, 3, 40, 100));
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 4, 40, 100));
        check(f.actions.equals(List.of("next_card")), "swipe-only node should fire once per stream: " + f.actions);
        // Touchdown outside swipe node returns false from root.dispatchTouchEvent
        check(!f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 5, 300, 300)),
            "root.dispatchTouchEvent should not consume touches outside swipe nodes");
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 6, 300, 300));

        // Swipe disabled guards (entry.disabled and mounted.actionsDisabled)
        f.actions.clear(); f.actionValues.clear(); f.lastSwipeEndMs = 0L;
        f.swipeEntries.clear();
        f.swipeEntries.add(new SwipeEntry(swipeOnlyM, swipeOnly, new JSONObject("{\"action\":\"nope\",\"direction\":\"left\",\"touches\":1}"), true));
        check(!f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 7, 150, 100)), "disabled swipe entry retained stream");
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_MOVE, 8, 80, 100));
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 9, 80, 100));
        check(f.actions.isEmpty(), "disabled swipe entry fired physical swipe");

        swipeOnlyM.actionsDisabled = true;
        f.swipeEntries.clear();
        f.swipeEntries.add(new SwipeEntry(swipeOnlyM, swipeOnly, new JSONObject("{\"action\":\"nope2\",\"direction\":\"left\",\"touches\":1}"), false));
        check(!f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 10, 150, 100)), "actionsDisabled swipe entry retained stream");
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_MOVE, 11, 80, 100));
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 12, 80, 100));
        check(f.actions.isEmpty(), "actionsDisabled swipe entry fired physical swipe");
        swipeOnlyM.actionsDisabled = false;

        // 3. 2-finger swipe on a 180-degree rotated card + hit-test + busy/cooldown guards
        f.swipeEntries.clear();
        View card = new View();
        card.left = 0; card.top = 0; card.width = 200; card.height = 200; card.rotation = 180f;
        MountedNode cardM = new MountedNode();
        JSONObject swipeSpec = new JSONObject("{\"action\":\"toggle_drawer\",\"direction\":\"up\",\"touches\":2,\"haptic\":\"light\",\"values\":{\"seat\":\"p1\"}}");
        f.swipeEntries.add(new SwipeEntry(cardM, card, swipeSpec, false));

        // 2-finger swipe where 2nd finger starts OUTSIDE card must NOT fire (kills allInside mutant)
        f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 0, 13, new int[]{0}, new float[]{80}, new float[]{50}));
        f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 14, new int[]{0, 1}, new float[]{80, 260}, new float[]{50, 50}));
        f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 0, 15, new int[]{0, 1}, new float[]{80, 260}, new float[]{120, 120}));
        f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 0, 16, new int[]{0}, new float[]{80}, new float[]{120}));
        check(f.actions.isEmpty(), "2-finger swipe with finger outside node wrongly fired");

        // Busy guards: dragActive, scrubActive, and cooldown suppress swipes
        for (int mode = 0; mode < 3; mode++) {
            f.dragActive = (mode == 0);
            f.scrubActive = (mode == 1);
            f.lastSwipeEndMs = (mode == 2) ? (f.monotonicMs() + 60000) : 0L;
            f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 0, 20 + mode * 10, new int[]{0}, new float[]{80}, new float[]{50}));
            f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 21 + mode * 10, new int[]{0, 1}, new float[]{80, 120}, new float[]{50, 50}));
            f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 0, 22 + mode * 10, new int[]{0, 1}, new float[]{80, 120}, new float[]{120, 120}));
            f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 0, 23 + mode * 10, new int[]{0}, new float[]{80}, new float[]{120}));
            check(f.actions.isEmpty(), "busy/cooldown guard mode " + mode + " failed to block swipe");
        }
        f.dragActive = false; f.scrubActive = false; f.lastSwipeEndMs = 0L;

        // 2-finger swipe physically DOWN (+Y) on a 180-deg rotated card = local UP -> MUST fire!
        f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 0, 60, new int[]{0}, new float[]{80}, new float[]{50}));
        f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 61, new int[]{0, 1}, new float[]{80, 120}, new float[]{50, 50}));
        f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 0, 62, new int[]{0, 1}, new float[]{80, 120}, new float[]{110, 110}));
        check(f.actions.equals(List.of("toggle_drawer")) && "p1".equals(f.actionValues.get(0).get("seat")),
            "2-finger swipe values mismatch: " + f.actions + " " + f.actionValues);
        check(card.haptics == 1, "swipe did not trigger haptic");
        f.root.dispatchTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 0, 63, new int[]{0}, new float[]{80}, new float[]{110}));
        check(f.isGestureActiveOrCoolingDown(), "swipe did not set 240ms cooldown");

        // 4. onTap + draggable coexistence, TapMultiply bounds/dedup, busy/disabled/cooldown guards
        f.actions.clear();
        f.actionValues.clear();
        f.lastSwipeEndMs = 0L;
        View target1 = new View(); target1.left = 0; target1.top = 0; target1.width = 100; target1.height = 100;
        View target2 = new View(); target2.left = 120; target2.top = 0; target2.width = 100; target2.height = 100;
        f.dropZones.add(new DropEntry("p1", target1, new JSONObject("{\"action\":\"drop_roll\",\"banner\":\"Roll P1\"}"), false, "P1"));
        f.dropZones.add(new DropEntry("p2", target2, new JSONObject("{\"action\":\"drop_roll\",\"banner\":\"Roll P2\"}"), false, "P2"));

        View coinBtn = new View();
        JSONObject coinDrag = new JSONObject("{\"payload\":\"coin\",\"tapMultiply\":true,\"swirlMax\":3,\"previewLabel\":\"COIN\"}");
        JSONObject coinTap = new JSONObject("{\"action\":\"quick_coin\"}");
        f.attachDragGesture(coinBtn, coinDrag, coinTap, null);

        // Disabled drag view refuses touch
        coinBtn.enabled = false;
        check(!coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_DOWN, 70, 50, 50)), "disabled drag view owned touch");
        coinBtn.enabled = true;

        // Busy guards on drag ACTION_DOWN
        f.scrubActive = true;
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_DOWN, 71, 50, 50));
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_MOVE, 72, 50, 80));
        check(!f.dragActive, "scrubActive did not block drag start");
        f.scrubActive = false;

        // Cooldown suppresses tap on draggable+tap node (both ACTION_UP and click listener)
        f.lastSwipeEndMs = f.monotonicMs() + 60000;
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_DOWN, 73, 50, 50));
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_UP, 74, 51, 51));
        coinBtn.click.accept(coinBtn);
        check(f.actions.isEmpty(), "cooldown did not suppress tap/click on draggable+tap node: " + f.actions);
        f.lastSwipeEndMs = 0L;

        // Quick tap (<10dp movement) fires onTap without starting drag
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_DOWN, 80, 50, 50));
        check(!f.dragActive, "tap-capable drag node should not enter dragActive on ACTION_DOWN");
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_UP, 81, 52, 52));
        check(f.actions.equals(List.of("quick_coin")), "quick tap on draggable+tap node failed: " + f.actions);

        // Dragging past slop activates drag, dedup works in BOTH orders (view-first AND root-first),
        // swirlMax=3 caps count, and dragActive=false blocks handleDragPointerEvent!
        f.actions.clear();
        f.actionValues.clear();
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_DOWN, 90, 50, 50));
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_MOVE, 91, 50, 80));
        check(f.dragActive && f.activeDrag != null, "dragging past slop did not activate drag");
        // View-first then root-second dedup at t=92 -> increments ONCE (count=2)
        MotionEvent p2 = new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 92, new int[]{0, 1}, new float[]{50, 180}, new float[]{80, 180});
        coinBtn.touch.onTouch(coinBtn, p2);
        check(f.handleDragPointerEvent(p2), "root did not consume TapMultiply pointer down");
        // Inactive dragActive guard on handleDragPointerEvent
        f.dragActive = false;
        MotionEvent pBlocked = new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 93, new int[]{0, 1}, new float[]{50, 180}, new float[]{80, 180});
        check(!f.handleDragPointerEvent(pBlocked), "handleDragPointerEvent must return false when dragActive is false");
        f.dragActive = true;
        // Root-first then view-second at t=95 -> increments ONCE (count=3)
        MotionEvent p3 = new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 95, new int[]{0, 2}, new float[]{50, 190}, new float[]{80, 190});
        f.handleDragPointerEvent(p3);
        coinBtn.touch.onTouch(coinBtn, p3);
        // Extra tap beyond swirlMax=3 -> MUST stay capped at 3
        MotionEvent p4 = new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 96, new int[]{0, 3}, new float[]{50, 190}, new float[]{80, 190});
        f.handleDragPointerEvent(p4);
        // Move from target1 to target2: count must stay 3 (not reset like swirl)
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_MOVE, 97, 150, 50));
        f.lastDragEndMs = 0L;
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_UP, 98, 150, 50));
        check(!f.dragActive && f.activeDrag == null && f.overlayHides == 1, "drag end did not clear dragActive/activeDrag or hide overlay");
        check(f.lastDragEndMs > 0L && f.isGestureActiveOrCoolingDown(), "drag end did not start 240ms cooldown");
        // Immediate tap after drag end must be suppressed by the post-drag cooldown
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_DOWN, 99, 50, 50));
        coinBtn.touch.onTouch(coinBtn, MotionEvent.single(MotionEvent.ACTION_UP, 100, 51, 51));
        check(f.actions.equals(List.of("drop_roll")), "drag drop did not dispatch action or cooldown missed tap: " + f.actions);
        check("3".equals(f.actionValues.get(0).get("count"))
            && "p2".equals(f.actionValues.get(0).get("dropTarget"))
            && "coin".equals(f.actionValues.get(0).get("dragPayload")),
            "TapMultiply drop values mismatch: " + f.actionValues.get(0));

        // Verify swirlMax clamps at 99 even when JSON specifies 150
        f.actions.clear(); f.actionValues.clear(); f.lastDragEndMs = 0L;
        View bigDragBtn = new View();
        f.attachDragGesture(bigDragBtn, new JSONObject("{\"payload\":\"d6\",\"tapMultiply\":true,\"swirlMax\":150}"), null, null);
        bigDragBtn.touch.onTouch(bigDragBtn, MotionEvent.single(MotionEvent.ACTION_DOWN, 200, 50, 50));
        for (int i = 0; i < 110; i++) {
            f.handleDragPointerEvent(new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 201 + i, new int[]{0, 1}, new float[]{50, 180}, new float[]{50, 180}));
        }
        bigDragBtn.touch.onTouch(bigDragBtn, MotionEvent.single(MotionEvent.ACTION_UP, 400, 50, 50));
        check("99".equals(f.actionValues.get(0).get("count")), "swirlMax did not clamp at 99: " + f.actionValues.get(0));

        // 5. Draggable + OnTap + OnMultiTap: a still two-finger tap fires the
        // multi-tap only, starts no drag, and flashes once.
        f.actions.clear(); f.actionValues.clear(); f.lastDragEndMs = 0L; f.dragActive = false; f.activeDrag = null;
        View tile = new View();
        f.attachDragGesture(tile, new JSONObject("{\"payload\":\"tile\",\"tapMultiply\":true}"), new JSONObject("{\"action\":\"tile_tap\"}"), null,
            new JSONObject("{\"action\":\"tile_multi\",\"values\":{\"delta\":\"-1\"},\"flashHex\":\"#FFFFFF40\"}"));
        dragFingerTap(tile, 2, 500, 0);
        check(f.actions.equals(List.of("tile_multi")) && "-1".equals(f.actionValues.get(0).get("delta")),
            "two-finger tap on a draggable did not fire only the multi-tap: " + f.actions);
        check(!f.dragActive && f.activeDrag == null, "two-finger tap on a draggable started a drag");
        check(f.flashes.equals(List.of("#FFFFFF40")) && tile.haptics == 1, "multi-tap on a draggable did not flash and tick once: " + f.flashes);
        // One finger still taps.
        f.actions.clear();
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_DOWN, 520, 50, 50));
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_UP, 521, 51, 51));
        check(f.actions.equals(List.of("tile_tap")), "one-finger tap on a draggable multi-tap node: " + f.actions);

        // A press longer than 450 ms, fingers that move past slop, a hold that
        // already fired, and a gesture cooldown each fire nothing.
        f.actions.clear();
        dragFingerTap(tile, 2, 530, 500);
        check(f.actions.isEmpty(), "a 500 ms press fired the draggable multi-tap: " + f.actions);
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_DOWN, 560, 50, 50));
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 561, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 50}));
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_MOVE, 0, 562, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 90}));
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, 563, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 90}));
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_UP, 564, 50, 50));
        check(f.actions.isEmpty() && !f.dragActive, "a moved two-finger touch fired or dragged: " + f.actions);
        // The first finger is measured too: past slop it fires nothing, within slop it still fires.
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_DOWN, 565, 50, 50));
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 566, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 50}));
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_MOVE, 0, 567, new int[]{0, 1}, new float[]{50, 60}, new float[]{90, 50}));
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, 568, new int[]{0, 1}, new float[]{50, 60}, new float[]{90, 50}));
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_UP, 569, 50, 90));
        check(f.actions.isEmpty() && !f.dragActive, "a first finger moved past slop fired the multi-tap or dragged: " + f.actions);
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_DOWN, 565, 50, 50));
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 566, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 50}));
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_MOVE, 0, 567, new int[]{0, 1}, new float[]{50, 60}, new float[]{70, 50}));
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, 568, new int[]{0, 1}, new float[]{50, 60}, new float[]{70, 50}));
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_UP, 569, 50, 70));
        check(f.actions.equals(List.of("tile_multi")) && !f.dragActive, "a first finger moved within slop did not fire the multi-tap: " + f.actions);
        f.actions.clear(); f.actionValues.clear(); f.lastDragEndMs = 0L;
        // A second finger that lands during a cooldown is not a candidate, even if the cooldown ends before the lift.
        f.lastSwipeEndMs = f.monotonicMs() + 60000;
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_DOWN, 575, 50, 50));
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 576, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 50}));
        f.lastSwipeEndMs = 0L;
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, 577, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 50}));
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_UP, 578, 50, 50));
        check(!f.actions.contains("tile_multi") && !f.dragActive, "a second finger during a cooldown fired the multi-tap: " + f.actions);
        f.actions.clear(); f.actionValues.clear(); f.lastDragEndMs = 0L; f.lastSwipeEndMs = 0L;
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_DOWN, 570, 50, 50));
        f.holdHadFired = true;
        tile.touch.onTouch(tile, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 571, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 50}));
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_UP, 572, 50, 50));
        check(f.actions.isEmpty(), "multi-tap fired after the hold had fired: " + f.actions);
        f.lastSwipeEndMs = f.monotonicMs() + 60000;
        dragFingerTap(tile, 2, 580, 0);
        check(!f.actions.contains("tile_multi"), "cooldown did not suppress the draggable multi-tap: " + f.actions);
        f.lastSwipeEndMs = 0L; f.lastDragEndMs = 0L;

        // Once the drag has started, a second finger belongs to the drag.
        f.actions.clear(); f.actionValues.clear();
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_DOWN, 600, 50, 50));
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_MOVE, 601, 150, 50));
        check(f.dragActive, "drag did not start past slop");
        MotionEvent extra = new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 602, new int[]{0, 1}, new float[]{150, 160}, new float[]{50, 50});
        tile.touch.onTouch(tile, extra);
        f.handleDragPointerEvent(extra);
        tile.touch.onTouch(tile, MotionEvent.single(MotionEvent.ACTION_UP, 603, 150, 50));
        check(f.actions.equals(List.of("drop_roll")) && "2".equals(f.actionValues.get(0).get("count")),
            "a finger added mid-drag did not stay with the drag: " + f.actions + " " + f.actionValues);
        f.lastDragEndMs = 0L;

        // A draggable with only OnMultiTap waits for slop, fires on two
        // fingers, and dispatches it from the click path.
        f.actions.clear(); f.actionValues.clear();
        View three = new View();
        f.attachDragGesture(three, new JSONObject("{\"payload\":\"x\"}"), null, null, new JSONObject("{\"action\":\"three\",\"touches\":3}"));
        three.touch.onTouch(three, MotionEvent.single(MotionEvent.ACTION_DOWN, 700, 50, 50));
        check(!f.dragActive, "a draggable with OnMultiTap started its drag on touchdown");
        three.touch.onTouch(three, MotionEvent.single(MotionEvent.ACTION_UP, 701, 50, 50));
        dragFingerTap(three, 2, 710, 0);
        check(f.actions.isEmpty(), "two fingers fired a touches:3 draggable multi-tap: " + f.actions);
        dragFingerTap(three, 3, 730, 0);
        check(f.actions.equals(List.of("three")), "three fingers did not fire the draggable multi-tap: " + f.actions);
        check(three.click != null, "draggable OnMultiTap node has no click activation");
        three.click.accept(three);
        check(f.actions.equals(List.of("three", "three")), "click did not dispatch the draggable multi-tap: " + f.actions);

        // withMultiTap, as Motion uses it: before the inner gesture owns the
        // touch, a second finger cancels the inner listener and later events
        // stay out of it; once it owns the touch, every event reaches it.
        f.actions.clear();
        List<Integer> innerSeen = new ArrayList<>();
        boolean[] owns = new boolean[]{false};
        View pan = new View();
        pan.touch = f.withMultiTap((v, ev) -> { innerSeen.add(ev.getActionMasked()); return true; },
            new JSONObject("{\"action\":\"pan_multi\"}"), null, () -> owns[0]);
        dragFingerTap(pan, 2, 800, 0);
        check(innerSeen.equals(List.of(MotionEvent.ACTION_DOWN, MotionEvent.ACTION_CANCEL)), "inner listener events before ownership: " + innerSeen);
        check(f.actions.equals(List.of("pan_multi")), "wrapped multi-tap did not fire: " + f.actions);
        f.actions.clear();
        innerSeen.clear();
        pan.touch.onTouch(pan, MotionEvent.single(MotionEvent.ACTION_DOWN, 820, 50, 50));
        owns[0] = true;
        pan.touch.onTouch(pan, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 821, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 50}));
        pan.touch.onTouch(pan, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, 822, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 50}));
        pan.touch.onTouch(pan, MotionEvent.single(MotionEvent.ACTION_UP, 823, 50, 50));
        check(innerSeen.equals(List.of(MotionEvent.ACTION_DOWN, MotionEvent.ACTION_POINTER_DOWN, MotionEvent.ACTION_POINTER_UP, MotionEvent.ACTION_UP)),
            "inner listener events while it owns the touch: " + innerSeen);
        check(f.actions.isEmpty(), "multi-tap fired while the inner gesture owned the touch: " + f.actions);
        // OnHold's larger DragCancelPt widens the slop: 30 of movement stays within 40.
        f.actions.clear();
        View wide = new View();
        wide.touch = f.withMultiTap((v, ev) -> true, new JSONObject("{\"action\":\"wide_multi\"}"),
            new JSONObject("{\"action\":\"hold\",\"dragCancelPt\":40}"), () -> false);
        wide.touch.onTouch(wide, MotionEvent.single(MotionEvent.ACTION_DOWN, 900, 50, 50));
        wide.touch.onTouch(wide, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 901, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 50}));
        wide.touch.onTouch(wide, new MotionEvent(MotionEvent.ACTION_MOVE, 0, 902, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 80}));
        wide.touch.onTouch(wide, new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, 903, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 80}));
        wide.touch.onTouch(wide, MotionEvent.single(MotionEvent.ACTION_UP, 904, 50, 50));
        check(f.actions.equals(List.of("wide_multi")), "OnHold's DragCancelPt did not widen the multi-tap slop: " + f.actions);

        // 6. HoldDelayMs: the drag starts on the timer, never on slop or touchdown.
        f.actions.clear(); f.actionValues.clear();
        f.dropZones.clear();
        f.lastDragEndMs = 0L; f.lastSwipeEndMs = 0L; f.lastScrubEndMs = 0L;
        View bin = new View(); bin.left = 300; bin.top = 0; bin.width = 100; bin.height = 100;
        f.dropZones.add(new DropEntry("bin", bin, new JSONObject("{\"action\":\"drop_hold\"}"), false, "Bin"));
        View art = new View();
        MountedNode artM = new MountedNode();
        artM.view = art;
        f.mountedById.put("art", artM);
        art.alpha = 0.5f; art.scaleX = 0.9f; art.scaleY = 0.8f;
        View held = new View();
        JSONObject heldDrag = new JSONObject("{\"payload\":\"tea\",\"holdDelayMs\":200,\"extractFromId\":\"art\"}");
        JSONObject heldTap = new JSONObject("{\"action\":\"held_tap\"}");
        f.attachDragGesture(held, heldDrag, heldTap, null);

        // A quick tap fires OnTap and cancels the timer.
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1000, 50, 50));
        check(!f.dragActive && held.posted.size() == 1 && held.postedDelays.get(0) == 200L,
            "hold-to-drag touchdown must post one 200ms timer and not drag: " + held.postedDelays);
        Runnable liftedTimer = held.posted.get(0);
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_UP, 1001, 51, 51));
        check(f.actions.equals(List.of("held_tap")), "quick tap on a hold-to-drag node did not fire OnTap: " + f.actions);
        check(held.posted.isEmpty(), "UP did not cancel the hold-to-drag timer");
        liftedTimer.run();
        check(!f.dragActive, "a timer that fires after lift started a drag");

        // Movement under the 14dp hold slop keeps the timer, past the 10dp drag slop included.
        f.actions.clear();
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1010, 50, 50));
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_MOVE, 1011, 50, 63));
        check(!f.dragActive && held.posted.size() == 1, "13dp of movement started a hold-to-drag on slop or cancelled its timer");
        // Moving 15dp before the delay cancels the drag.
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_MOVE, 1012, 50, 65));
        check(held.posted.isEmpty(), "15dp of movement did not cancel the hold-to-drag timer");
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_UP, 1013, 50, 65));
        check(!f.dragActive && f.actions.isEmpty(), "a cancelled hold-to-drag fired: " + f.actions);

        // A hold that stays within 13dp still begins the drag on its timer, and
        // a CANCEL during the drag animates the extracted node back.
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1014, 50, 50));
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_MOVE, 1015, 63, 50));
        held.runPosted();
        check(f.dragActive && f.activeDrag != null, "a hold that moved 13dp did not begin the drag on its timer");
        art.animator.finish();
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_CANCEL, 1016, 63, 50));
        check(!f.dragActive && f.actions.isEmpty(), "a cancelled hold-to-drag dispatched a drop: " + f.actions);
        check(art.animator.running && art.animator.toA == 0.5f && art.animator.toX == 0.9f && art.animator.toY == 0.8f,
            "CANCEL during a hold-to-drag did not animate the extracted node back");
        art.animator.finish();
        check(art.alpha == 0.5f && art.scaleX == 0.9f && art.scaleY == 0.8f,
            "CANCEL left the extracted node at " + art.alpha + " " + art.scaleX + " " + art.scaleY);

        // A press that is cancelled and pressed again leaves the first timer
        // dead: only the second one begins the drag, on its own delay.
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1017, 50, 50));
        Runnable firstPress = held.posted.get(0);
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_CANCEL, 1018, 50, 50));
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1019, 50, 50));
        check(held.posted.size() == 1 && held.posted.get(0) != firstPress && held.postedDelays.get(0) == 200L,
            "a second press did not post its own 200ms timer: " + held.postedDelays);
        firstPress.run();
        check(!f.dragActive && f.activeDrag == null, "a cancelled press's timer started the second press's drag");
        check(held.posted.size() == 1, "a cancelled press's timer removed the second press's timer");
        held.runPosted();
        check(f.dragActive && f.activeDrag != null, "the second press's timer did not begin the drag");
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_CANCEL, 1019, 50, 50));
        art.animator.finish();
        check(!f.dragActive && art.alpha == 0.5f, "the second press's drag did not end cleanly");

        // CANCEL drops the timer.
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1020, 50, 50));
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_CANCEL, 1021, 50, 50));
        check(held.posted.isEmpty(), "CANCEL did not cancel the hold-to-drag timer");

        // A second finger before the delay does not start a TapMultiply-style drag.
        View heldMulti = new View();
        f.attachDragGesture(heldMulti, new JSONObject("{\"payload\":\"m\",\"holdDelayMs\":200,\"tapMultiply\":true}"), null, null);
        heldMulti.touch.onTouch(heldMulti, MotionEvent.single(MotionEvent.ACTION_DOWN, 1025, 50, 50));
        heldMulti.touch.onTouch(heldMulti, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 1026, new int[]{0, 1}, new float[]{50, 60}, new float[]{50, 50}));
        check(!f.dragActive, "a second finger started a hold-to-drag before its delay");
        // The hold is still pending and begins the drag on time, with one item.
        check(heldMulti.posted.size() == 1 && heldMulti.postedDelays.get(0) == 200L,
            "a second finger cancelled the pending hold-to-drag: " + heldMulti.postedDelays);
        heldMulti.runPosted();
        check(f.dragActive && f.activeDrag != null && f.lastOverlayCount == 1,
            "the hold-to-drag did not begin on time after a second finger, count " + f.lastOverlayCount);
        heldMulti.touch.onTouch(heldMulti, MotionEvent.single(MotionEvent.ACTION_CANCEL, 1027, 50, 50));
        check(!f.dragActive, "CANCEL did not end the hold-to-drag that began after a second finger");

        // The timer begins the drag and pulls the extracted node in; the drop
        // dispatches and the node animates back to its resting values.
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1030, 50, 50));
        held.runPosted();
        check(f.dragActive && f.activeDrag != null, "the hold-to-drag timer did not begin the drag");
        check(art.animator.running && Math.abs(art.animator.toA - 0.13f) < 1e-4
            && Math.abs(art.animator.toX - 0.666f) < 1e-4 && Math.abs(art.animator.toY - 0.592f) < 1e-4,
            "beginning the drag did not pull the extracted node in: " + art.animator.toA + " " + art.animator.toX);
        art.animator.finish();
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_MOVE, 1031, 350, 50));
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_UP, 1032, 350, 50));
        check(!f.dragActive && f.actions.equals(List.of("drop_hold")), "hold-to-drag drop did not dispatch: " + f.actions);
        check(art.animator.running && art.animator.toA == 0.5f && art.animator.toX == 0.9f && art.animator.toY == 0.8f,
            "ending the drag did not animate the extracted node back to its resting values");

        // A second drag that starts while the restore animation runs keeps the
        // resting values, not the frame the animation was on.
        art.animator.step(0.4f);
        f.lastDragEndMs = 0L;
        f.beginDragExtract("art");
        check(Math.abs(art.animator.toA - 0.13f) < 1e-4, "a quick second drag dimmed from a mid-animation alpha: " + art.animator.toA);
        f.hideDragOverlay();
        art.animator.finish();
        check(art.alpha == 0.5f && art.scaleX == 0.9f && art.scaleY == 0.8f,
            "a quick second drag left the extracted node at " + art.alpha + " " + art.scaleX + " " + art.scaleY);
        // Once the restore has finished, a new resting value is captured.
        art.alpha = 0.7f;
        f.beginDragExtract("art");
        check(Math.abs(art.animator.toA - 0.7f * 0.26f) < 1e-4, "a finished restore kept stale resting values: " + art.animator.toA);
        f.hideDragOverlay();
        art.animator.finish();
        check(art.alpha == 0.7f, "the restore after a new resting value ended at " + art.alpha);
        // A missing ExtractFromID is a no-op.
        f.beginDragExtract("missing");
        f.hideDragOverlay();
        check(art.alpha == 0.7f && !art.animator.running, "a missing ExtractFromID touched another node");
        // Starting another extraction snaps the current one back at once and
        // forgets its resting values, so a later style change is picked up.
        f.beginDragExtract("art");
        art.animator.step(1f);
        f.beginDragExtract("missing");
        check(art.alpha == 0.7f && art.scaleX == 0.9f && art.scaleY == 0.8f && !art.animator.running,
            "a replaced extraction did not snap back to its resting values");
        art.alpha = 0.4f;
        f.beginDragExtract("art");
        check(Math.abs(art.animator.toA - 0.4f * 0.26f) < 1e-4, "a snapped-back extraction kept stale resting values: " + art.animator.toA);
        f.hideDragOverlay();
        art.animator.finish();
        art.alpha = 0.7f;

        // A drag on another node blocks the timer; so does a scrub.
        f.actions.clear();
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1040, 50, 50));
        f.dragActive = true;
        int updatesBefore = f.overlayUpdates;
        held.runPosted();
        check(f.overlayUpdates == updatesBefore && f.activeDrag == null, "the hold-to-drag timer started a second drag");
        f.dragActive = false;
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_CANCEL, 1041, 50, 50));
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1042, 50, 50));
        f.scrubActive = true;
        held.runPosted();
        check(!f.dragActive, "the hold-to-drag timer started a drag during a scrub");
        f.scrubActive = false;
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_CANCEL, 1043, 50, 50));

        // Delays outside 50..3000 ms are clamped.
        View low = new View(), high = new View();
        f.attachDragGesture(low, new JSONObject("{\"payload\":\"l\",\"holdDelayMs\":20}"), null, null);
        f.attachDragGesture(high, new JSONObject("{\"payload\":\"h\",\"holdDelayMs\":5000}"), null, null);
        low.touch.onTouch(low, MotionEvent.single(MotionEvent.ACTION_DOWN, 1050, 50, 50));
        high.touch.onTouch(high, MotionEvent.single(MotionEvent.ACTION_DOWN, 1051, 50, 50));
        check(low.postedDelays.equals(List.of(50L)) && high.postedDelays.equals(List.of(3000L)),
            "hold delays were not clamped: " + low.postedDelays + " " + high.postedDelays);
        low.touch.onTouch(low, MotionEvent.single(MotionEvent.ACTION_CANCEL, 1052, 50, 50));
        high.touch.onTouch(high, MotionEvent.single(MotionEvent.ACTION_CANCEL, 1053, 50, 50));

        // A patch that rebinds the node during the hold cancels the old timer:
        // it must not start a drag that no UP will end.
        f.actions.clear();
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1060, 50, 50));
        Runnable staleTimer = held.posted.get(0);
        f.attachDragGesture(held, heldDrag, heldTap, null);
        check(held.posted.isEmpty(), "rebinding the node left its hold-to-drag timer posted");
        staleTimer.run();
        check(!f.dragActive && f.activeDrag == null, "a timer from the replaced listener started a drag");
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_UP, 1061, 50, 50));
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1062, 50, 50));
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_UP, 1063, 50, 50));
        check(!f.dragActive && f.actions.equals(List.of("held_tap")), "a tap after the rebind did not fire: " + f.actions);

        // clearLayout cancels every pending timer the same way.
        f.actions.clear();
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1070, 50, 50));
        staleTimer = held.posted.get(0);
        f.cancelAllDragHolds();
        check(held.posted.isEmpty(), "cancelAllDragHolds left a hold-to-drag timer posted");
        staleTimer.run();
        check(!f.dragActive, "a timer that outlived a rebuild started a drag");

        // Rebinding one node leaves another node's pending hold alone.
        View other = new View();
        f.attachDragGesture(other, new JSONObject("{\"payload\":\"o\",\"holdDelayMs\":200}"), null, null);
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1080, 50, 50));
        f.attachDragGesture(other, new JSONObject("{\"payload\":\"o\",\"holdDelayMs\":300}"), null, null);
        check(held.posted.size() == 1, "rebinding another node cancelled this node's hold-to-drag timer");
        held.runPosted();
        check(f.dragActive && f.activeDrag != null, "rebinding another node stopped this node's hold-to-drag");
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_CANCEL, 1081, 50, 50));
        art.animator.finish();
        check(!f.dragActive && art.alpha == 0.7f, "the drag after another node's rebind did not end cleanly");

        // A second node extracted while the first one's restore still runs
        // captures its own resting values; each node returns to its own.
        View art2 = new View();
        MountedNode art2M = new MountedNode();
        art2M.view = art2;
        f.mountedById.put("art2", art2M);
        art2.alpha = 0.6f; art2.scaleX = 1.2f; art2.scaleY = 1.1f;
        View held2 = new View();
        f.attachDragGesture(held2, new JSONObject("{\"payload\":\"tea2\",\"holdDelayMs\":200,\"extractFromId\":\"art2\"}"), null, null);
        f.actions.clear();
        f.lastDragEndMs = 0L;
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_DOWN, 1090, 50, 50));
        held.runPosted();
        art.animator.finish();
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_MOVE, 1091, 350, 50));
        held.touch.onTouch(held, MotionEvent.single(MotionEvent.ACTION_UP, 1092, 350, 50));
        check(art.animator.running && art.animator.toA == 0.7f, "the first node's restore did not start");
        art.animator.step(0.3f);
        held2.touch.onTouch(held2, MotionEvent.single(MotionEvent.ACTION_DOWN, 1093, 50, 50));
        held2.runPosted();
        check(f.dragActive && art2.animator.running && Math.abs(art2.animator.toA - 0.6f * 0.26f) < 1e-4
            && Math.abs(art2.animator.toX - 1.2f * 0.74f) < 1e-4 && Math.abs(art2.animator.toY - 1.1f * 0.74f) < 1e-4,
            "the second node was pulled in from the first node's resting values: " + art2.animator.toA + " " + art2.animator.toX);
        art2.animator.finish();
        held2.touch.onTouch(held2, MotionEvent.single(MotionEvent.ACTION_MOVE, 1094, 350, 50));
        held2.touch.onTouch(held2, MotionEvent.single(MotionEvent.ACTION_UP, 1095, 350, 50));
        art.animator.finish();
        art2.animator.finish();
        check(art.alpha == 0.7f && art.scaleX == 0.9f && art.scaleY == 0.8f,
            "the first node ended at " + art.alpha + " " + art.scaleX + " " + art.scaleY);
        check(art2.alpha == 0.6f && art2.scaleX == 1.2f && art2.scaleY == 1.1f,
            "the second node ended at " + art2.alpha + " " + art2.scaleX + " " + art2.scaleY);
    }
`+strings.Join([]string{holdSec, activeDragSec, rootSec, cooldownSec, dragSec, swipeSec, dragHoldSec}, "\n")+"\n}")

	// Verify reconcileTree clears stale swipeEntries and clearLayout resets drag/scrub/overlay state
	reconcileSec := androidJavaSection(t, source, "    private void reconcileTree(", "    // MARK: - Local state and sequences")
	if !strings.Contains(reconcileSec, "swipeEntries.clear();") {
		t.Error("reconcileTree must clear stale swipeEntries on re-render")
	}
	clearLayoutSec := androidJavaSection(t, source, "    private void clearLayout()", "    private void cancelScrub(")
	for _, want := range []string{
		"swipeEntries.clear();",
		"activeDrag = null;",
		"dragActive = false;",
		"scrubActive = false;",
		"hideDragOverlay();",
		"cancelAllDragHolds();",
	} {
		if !strings.Contains(clearLayoutSec, want) {
			t.Errorf("clearLayout is missing %q", want)
		}
	}
	// A patch that rebinds a node's gestures cancels its pending hold-to-drag
	// timer before it drops the old listener, even when the node stops being
	// draggable (the fixture above covers the rebind through attachDragGesture).
	applyGesturesSec := androidJavaSection(t, source, "            // Text fields, sliders and pickers keep their own touch, focus and key handling.\n", "        if (gestures == null) {\n")
	if !strings.Contains(applyGesturesSec, "cancelPendingDragHold(view);") {
		t.Error("applyGestures must cancel the node's pending hold-to-drag timer when it rebinds gestures")
	}
	// Verify syncContainerChildren preserves active ScrubGaugeOverlay
	syncChildrenSec := androidJavaSection(t, source, "    private void syncContainerChildren(", "    private static final class SpacerView")
	if !strings.Contains(syncChildrenSec, "childView instanceof ScrubGaugeOverlay") {
		t.Error("syncContainerChildren must not remove an active ScrubGaugeOverlay during a live patch")
	}

	// Verify LocalStore resolves onSwipe.localMutation alongside onTap/onHold
	localSec := androidJavaSection(t, source, "                JSONObject g = node.optJSONObject(\"gestures\");", "                if (hasSequence(node)) {")
	if !strings.Contains(localSec, `"onSwipe"`) {
		t.Error("LocalStore.resolveNode must scope onSwipe.localMutation alongside onTap and onHold")
	}
	// Verify ZStack uses WRAP_CONTENT for positioned alignments
	zstackSec := androidJavaSection(t, source, "    private void patchZStackLayout(", "    private static final class BoundedScrollView")
	if !strings.Contains(zstackSec, "gravity == Gravity.FILL ? ViewGroup.LayoutParams.MATCH_PARENT : ViewGroup.LayoutParams.WRAP_CONTENT") {
		t.Error("patchZStackLayout must size non-FILL children with WRAP_CONTENT")
	}
	// Behavioral JVM test for resolveScrubOverlayHost: skips LinearLayout, ScrollView, HorizontalScrollView, and SidewaysRotateFrame
	overlayHostSec := androidJavaSection(t, source, "    /** Only plain FrameLayouts", "    private float resolveScrubHalfSpan(")
	runAndroidJavaFixture(t, "ScrubOverlayHostFixture", `class ScrubOverlayHostFixture {
    static class android {
        static class view {
            interface ViewParent {}
        }
    }
    static class View {
        android.view.ViewParent parent;
        int w, h;
        View(int w, int h) { this.w = w; this.h = h; }
        int getWidth() { return w; }
        int getHeight() { return h; }
        public android.view.ViewParent getParent() { return parent; }
    }
    static class ViewGroup extends View implements android.view.ViewParent {
        ViewGroup(int w, int h) { super(w, h); }
        void attach(View child) { child.parent = this; }
    }
    static class FrameLayout extends ViewGroup { FrameLayout(int w, int h) { super(w, h); } }
    static class LinearLayout extends ViewGroup { LinearLayout(int w, int h) { super(w, h); } }
    static class ScrollView extends FrameLayout { ScrollView(int w, int h) { super(w, h); } }
    static class HorizontalScrollView extends FrameLayout { HorizontalScrollView(int w, int h) { super(w, h); } }
    static class SidewaysRotateFrame extends FrameLayout { SidewaysRotateFrame(int w, int h) { super(w, h); } }

    final FrameLayout root = new FrameLayout(400, 800);
    int dp(double v) { return (int) Math.round(v); }
    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }

    public static void main(String[] args) {
        ScrubOverlayHostFixture f = new ScrubOverlayHostFixture();
        // Hierarchy: root -> card(FrameLayout 200x300) -> scroll(ScrollView 200x300) -> hscroll(HorizontalScrollView 200x300) -> stack(LinearLayout 200x300) -> badge(View 44x44)
        FrameLayout card = new FrameLayout(200, 300);
        ScrollView scroll = new ScrollView(200, 300);
        HorizontalScrollView hscroll = new HorizontalScrollView(200, 300);
        LinearLayout stack = new LinearLayout(200, 300);
        View badge = new View(44, 44);
        f.root.attach(card);
        card.attach(scroll);
        scroll.attach(hscroll);
        hscroll.attach(stack);
        stack.attach(badge);

        // Roomy LinearLayout itself must NOT be chosen (must skip self and scroll ancestors to card FrameLayout)
        check(f.resolveScrubOverlayHost(stack) == card, "roomy LinearLayout scrub view must skip to FrameLayout ancestor");
        // Compact badge inside stack + scroll views must skip all non-overlay hosts to card FrameLayout
        check(f.resolveScrubOverlayHost(badge) == card, "compact badge inside stack/scroll must resolve to FrameLayout ancestor");
        // Roomy FrameLayout itself IS overlay-capable
        check(f.resolveScrubOverlayHost(card) == card, "roomy FrameLayout must host its own gauge");
        // SidewaysRotateFrame must be skipped to root
        SidewaysRotateFrame sideways = new SidewaysRotateFrame(200, 300);
        LinearLayout innerStack = new LinearLayout(200, 300);
        f.root.attach(sideways);
        sideways.attach(innerStack);
        check(f.resolveScrubOverlayHost(innerStack) == f.root, "SidewaysRotateFrame must be skipped to root");
    }
`+overlayHostSec+"\n}")

	// Exercise display-root mounting on initial navigation and action replies.
	actBody, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	actSrc := string(actBody)
	syncRootSec := androidJavaSection(t, actSrc, "    private void syncDisplayRoot(Frame frame) {", "    private void show(Frame frame) {")
	showMountSec := strings.ReplaceAll(androidJavaSection(t, actSrc, "        boolean changingFrame=current!=frame;", "    private void toolbar() {"), "GofastrActivity.this", "DisplayRootSyncFixture.this")
	frameUpdateSec := androidJavaSection(t, actSrc, "        void update() {", "        private boolean componentsVisible;")
	updateDisplaySec := androidJavaSection(t, frameUpdateSec, "            syncPictureInPictureLayout();", "            if(editor!=null")
	actionReplySec := androidJavaSection(t, actSrc, "        JSONObject update=response.optJSONObject(\"screen\");", "        Map<String,String> effects=")
	runAndroidJavaFixture(t, "DisplayRootSyncFixture", `import java.util.*;

class DisplayRootSyncFixture {
    static class JSONObject {
        final boolean fullBleed;
        final int bgColor;
        final JSONObject replyScreen;
        JSONObject(boolean fullBleed, int bgColor) { this(fullBleed, bgColor, null); }
        JSONObject(JSONObject replyScreen) { this(false, 0, replyScreen); }
        JSONObject(boolean fullBleed, int bgColor, JSONObject replyScreen) {
            this.fullBleed = fullBleed;
            this.bgColor = bgColor;
            this.replyScreen = replyScreen;
        }
        boolean has(String k) { return false; }
        boolean optBoolean(String k, boolean fb) { return fb; }
        JSONObject optJSONObject(String k) {
            if ("screen".equals(k)) return replyScreen;
            return "theme".equals(k) ? this : null;
        }
    }
    static class JSON {
        static Map<String, String> values(JSONObject values) { return new HashMap<>(); }
    }
    static class ViewGroup extends View {
        static class LayoutParams { static final int MATCH_PARENT = -1; }
        final List<View> children = new ArrayList<>();
        int getChildCount() { return children.size(); }
        View getChildAt(int i) { return children.get(i); }
        void removeAllViews() { for (View c : children) c.parent = null; children.clear(); }
        void removeView(View v) { if (children.remove(v)) v.parent = null; }
        void addView(View v) { addView(v, null); }
        void addView(View v, Object lp) { v.parent = this; children.add(v); }
    }
    static class View {
        ViewGroup parent;
        int bg;
        ViewGroup getParent() { return parent; }
        void setBackgroundColor(int c) { bg = c; }
        void scrollTo(int x, int y) {}
        void post(Runnable task) { task.run(); }
    }
    static class FrameLayout extends ViewGroup {
        FrameLayout(DisplayRootSyncFixture host) {}
        static class LayoutParams {
            static final int MATCH_PARENT = -1;
            LayoutParams(int w, int h) {}
        }
    }
    static class LinearLayout extends ViewGroup {
        static class LayoutParams { LayoutParams(int w, int h, int weight) {} }
    }
    static class Window {
        void setGravity(int gravity) {}
        void setLayout(int width, int height) {}
    }
    static class Gravity { static final int BOTTOM = 80; }
    static class BackDispatcher {
        void registerOnBackInvokedCallback(int priority, Runnable callback) {}
    }
    static class Dialog {
        final Window window = new Window();
        View content;
        boolean showing;
        Dialog(DisplayRootSyncFixture host) {}
        public void onBackPressed() {}
        public void onWindowFocusChanged(boolean focused) {}
        void requestWindowFeature(int feature) {}
        void setCancelable(boolean enabled) {}
        void setCanceledOnTouchOutside(boolean enabled) {}
        void setContentView(View content) { this.content = content; }
        BackDispatcher getOnBackInvokedDispatcher() { return new BackDispatcher(); }
        Window getWindow() { return window; }
        void show() { showing = true; }
        void hide() { showing = false; }
    }
    static class android {
        static class view { static class Window { static final int FEATURE_NO_TITLE = 1; } }
        static class os { static class Build { static class VERSION { static final int SDK_INT = 35; } } }
        static class window { static class OnBackInvokedDispatcher { static final int PRIORITY_DEFAULT = 0; } }
    }
    static class Resources {
        static class Metrics { final int heightPixels = 1000; }
        Metrics getDisplayMetrics() { return new Metrics(); }
    }
    static class KeepAwake { void show(Frame frame, Window window) {} }
    class Frame {
        boolean modal, busy, didInitialAutoScroll;
        JSONObject screen;
        long viewRevision;
        int scrollY;
        Map<String, String> values;
        final View scroll = new View();
        View fullBleedHost;
        Dialog routeDialog;
        LinearLayout modalBody, modalBar;
        FrameLayout modalViewport;
        View displayRoot() { return fullBleedHost != null ? fullBleedHost : scroll; }
        void syncPictureInPictureLayout() {}
        boolean consumeInitialComposerAutoScroll() { return false; }
        boolean shouldAutoScrollOnRefresh(JSONObject composer) { return false; }
        void scrollContentToBottom() {}
        void restoreFocus() {}
        void resumeComponents() {}
        void update() {
            // Stand in for rebuilding the view subtree and keep the actual display-root sync below.
            fullBleedHost = screen.fullBleed ? (fullBleedHost != null ? fullBleedHost : new View()) : null;
`+updateDisplaySec+`
        }
    }

    final FrameLayout viewport = new FrameLayout(this);
    final KeepAwake keepAwake = new KeepAwake();
    final Map<String, ArrayList<Frame>> stacks = new HashMap<>();
    final boolean foreground = true;
    long clipboardGeneration;
    Frame current;
    int themeApplied = 0;
    int background() { return 0xFFFFFFFF; }
    int themeBackgroundColor(JSONObject theme, int fb) { return theme != null ? theme.bgColor : fb; }
    void applyScreenTheme(Frame f) { themeApplied++; }
    void applyModalScreenTheme(Frame frame) { if (frame != null && frame.modalBody != null) frame.modalBody.setBackgroundColor(themeBackgroundColor(frame.screen == null ? null : frame.screen.optJSONObject("theme"), background())); }
    LinearLayout column() { return new LinearLayout(); }
    LinearLayout row() { return new LinearLayout(); }
    Window getWindow() { return new Window(); }
    Resources getResources() { return new Resources(); }
    void back() {}
    void watch(Frame f) {}
    void toolbar() {}
    void applyActionReply(Frame f, JSONObject response) {
`+actionReplySec+`
    }
    void show(Frame frame) {
`+showMountSec+`
    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }

    public static void main(String[] args) {
        DisplayRootSyncFixture host = new DisplayRootSyncFixture();

        Frame main = host.new Frame();
        main.screen = new JSONObject(false, 0xFF111111);
        main.update();
        host.show(main);
        check(host.viewport.getChildCount() == 1 && host.viewport.getChildAt(0) == main.scroll && host.themeApplied == 1,
            "initial non-fullBleed screen did not mount scroll");

        host.applyActionReply(main, new JSONObject(new JSONObject(true, 0xFF05050A)));
        check(host.viewport.getChildCount() == 1 && host.viewport.getChildAt(0) == main.fullBleedHost && host.themeApplied == 2,
            "toggling fullBleed on did not swap viewport to fullBleedHost or reapply theme");

        host.applyActionReply(main, new JSONObject(new JSONObject(false, 0xFF222222)));
        check(host.viewport.getChildCount() == 1 && host.viewport.getChildAt(0) == main.scroll && host.themeApplied == 3,
            "toggling fullBleed off did not restore scroll in viewport");

        Frame sheet = host.new Frame();
        sheet.modal = true;
        sheet.screen = new JSONObject(true, 0xFF06060B);
        sheet.update();
        host.show(sheet);
        check(sheet.routeDialog.showing && sheet.modalViewport.getParent() == sheet.routeDialog.content,
            "new sheet did not show its viewport in the dialog");
        check(sheet.modalViewport.getChildCount() == 1 && sheet.modalViewport.getChildAt(0) == sheet.fullBleedHost,
            "fullBleed sheet did not mount fullBleedHost in modalViewport");
        check(sheet.modalBody.bg == 0xFF06060B, "fullBleed sheet did not apply theme bg to modalBody");

        host.applyActionReply(sheet, new JSONObject(new JSONObject(false, 0xFFEEEEEE)));
        check(sheet.modalViewport.getChildCount() == 1 && sheet.modalViewport.getChildAt(0) == sheet.scroll,
            "sheet toggling fullBleed off did not swap modalViewport back to scroll");
        check(sheet.modalBody.bg == 0xFFEEEEEE, "sheet update did not refresh modalBody theme bg");
        host.applyActionReply(sheet, new JSONObject(new JSONObject(true, 0xFF06060B)));
        check(sheet.modalViewport.getChildCount() == 1 && sheet.modalViewport.getChildAt(0) == sheet.fullBleedHost,
            "sheet action reply did not restore its full-bleed root");
    }
`+syncRootSec+"\n}")

	for _, want := range []string{
		`theme.optBoolean("fullBleed", false)`,
		`bar.setVisibility(inPictureInPictureMode || isFullBleed(f.screen) ? View.GONE : View.VISIBLE)`,
		`isFullBleedViewOnly(screen)`,
	} {
		if !strings.Contains(actSrc, want) {
			t.Errorf("GofastrActivity.java is missing %q", want)
		}
	}
}

func TestAndroidViewScrollViewsAndOverlayFit(t *testing.T) {
	t.Parallel()
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	actBody, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	actSource := string(actBody)

	scrollSec := androidJavaSection(t, source, "    private static final class BoundedScrollView", "    private static final class SidewaysRotateFrame")
	runAndroidJavaFixture(t, "ScrollViewsFixture", `import java.util.*;

class ScrollViewsFixture {
    static class android {
        static class view {
            interface ViewParent {
                void requestDisallowInterceptTouchEvent(boolean disallow);
                ViewParent getParent();
            }
        }
    }
    static class Context {}
    static class MotionEvent {
        static final int ACTION_DOWN = 0, ACTION_UP = 1, ACTION_MOVE = 2, ACTION_CANCEL = 3, ACTION_POINTER_DOWN = 5;
        final int action;
        final float[] xs;
        final float[] ys;
        MotionEvent(int action, float x, float y) {
            this.action = action;
            this.xs = new float[] { x };
            this.ys = new float[] { y };
        }
        MotionEvent(int action, float[] xs, float[] ys) {
            this.action = action;
            this.xs = xs;
            this.ys = ys;
        }
        int getActionMasked() { return action; }
        int getPointerCount() { return xs.length; }
        float getX() { return xs[0]; }
        float getY() { return ys[0]; }
        float getX(int idx) { return xs[idx]; }
        float getY(int idx) { return ys[idx]; }
    }
    static class ViewGroup extends View implements android.view.ViewParent {
        static class LayoutParams {}
        static class MarginLayoutParams extends LayoutParams {
            int leftMargin, topMargin, rightMargin, bottomMargin;
        }
        final List<View> children = new ArrayList<>();
        boolean disallowIntercept;
        ViewGroup(Context c) { super(c); }
        void addView(View v) { v.parent = this; children.add(v); }
        int getChildCount() { return children.size(); }
        View getChildAt(int i) { return children.get(i); }
        @Override public void requestDisallowInterceptTouchEvent(boolean disallow) { disallowIntercept = disallow; }
        public boolean onInterceptTouchEvent(MotionEvent ev) { return true; }
    }
    static class View {
        static final int VISIBLE = 0, GONE = 8;
        static class MeasureSpec {
            static final int UNSPECIFIED = 0, EXACTLY = 1, AT_MOST = 2;
            static int getSize(int spec) { return spec & 0x3fffffff; }
            static int getMode(int spec) { return (spec >>> 30) & 3; }
            static int makeMeasureSpec(int size, int mode) { return (size & 0x3fffffff) | (mode << 30); }
        }
        android.view.ViewParent parent;
        int left, top, width, height, measuredWidth, measuredHeight;
        int padLeft, padTop, padRight, padBottom;
        int scrollX, scrollY;
        float tx, ty;
        int visibility = VISIBLE;
        boolean enabled = true, clickable, longClickable;
        ViewGroup.LayoutParams lp = new ViewGroup.LayoutParams();
        View(Context c) {}
        void setBounds(int l, int t, int w, int h) {
            left = l; top = t; width = w; height = h;
            measuredWidth = w; measuredHeight = h;
        }
        public android.view.ViewParent getParent() { return parent; }
        int getVisibility() { return visibility; }
        boolean isEnabled() { return enabled; }
        boolean isClickable() { return clickable; }
        boolean isLongClickable() { return longClickable; }
        int getLeft() { return left; }
        int getTop() { return top; }
        int getWidth() { return width; }
        int getHeight() { return height; }
        int getMeasuredWidth() { return measuredWidth; }
        int getMeasuredHeight() { return measuredHeight; }
        int getPaddingLeft() { return padLeft; }
        int getPaddingTop() { return padTop; }
        int getPaddingRight() { return padRight; }
        int getPaddingBottom() { return padBottom; }
        int getScrollX() { return scrollX; }
        int getScrollY() { return scrollY; }
        float getTranslationX() { return tx; }
        float getTranslationY() { return ty; }
        ViewGroup.LayoutParams getLayoutParams() { return lp; }
        void requestLayout() {}
        void scrollTo(int x, int y) { scrollX = x; scrollY = y; }
        protected void onMeasure(int wSpec, int hSpec) {}
        protected void onLayout(boolean changed, int l, int t, int r, int b) {
            left = l; top = t; width = r - l; height = b - t;
        }
        protected void onSizeChanged(int w, int h, int ow, int oh) { width = w; height = h; }
        public boolean canScrollVertically(int direction) { return false; }
        public boolean canScrollHorizontally(int direction) { return false; }
        public boolean onTouchEvent(MotionEvent ev) { return true; }
    }
    static class ScrollView extends ViewGroup {
        boolean superCanUp, superCanDown;
        boolean superInterceptResult = true;
        int superInterceptCalls;
        int superTouchCalls;
        int smoothScrollZeroCalls;
        ScrollView(Context c) { super(c); }
        void smoothScrollBy(int dx, int dy) { if (dx == 0 && dy == 0) smoothScrollZeroCalls++; }
        @Override public boolean canScrollVertically(int dir) { return dir < 0 ? superCanUp : superCanDown; }
        @Override public boolean onInterceptTouchEvent(MotionEvent ev) { superInterceptCalls++; return superInterceptResult; }
        @Override public boolean onTouchEvent(MotionEvent ev) { superTouchCalls++; return true; }
    }
    static class HorizontalScrollView extends ViewGroup {
        boolean superCanLeft, superCanRight;
        boolean superInterceptResult = true;
        int superInterceptCalls;
        int superTouchCalls;
        int smoothScrollZeroCalls;
        HorizontalScrollView(Context c) { super(c); }
        void smoothScrollBy(int dx, int dy) { if (dx == 0 && dy == 0) smoothScrollZeroCalls++; }
        @Override public boolean canScrollHorizontally(int dir) { return dir < 0 ? superCanLeft : superCanRight; }
        @Override public boolean onInterceptTouchEvent(MotionEvent ev) { superInterceptCalls++; return superInterceptResult; }
        @Override public boolean onTouchEvent(MotionEvent ev) { superTouchCalls++; return true; }
    }
    static class DrawOverlayView extends View {
        int minTouches = 1;
        boolean multiFingerActive;
        DrawOverlayView(Context c) { super(c); }
        int getMinTouches() { return minTouches; }
        boolean requiresMultiTouch() { return minTouches >= 2; }
        boolean isMultiFingerActive() { return multiFingerActive; }
    }
    static class SeekBar extends View { SeekBar(Context c) { super(c); clickable = true; } }
    static class Button extends View { Button(Context c) { super(c); clickable = true; } }
    static class Switch extends View { Switch(Context c) { super(c); clickable = true; } }
    static class EditText extends View { EditText(Context c) { super(c); clickable = true; } }
    static class RadioButton extends View { RadioButton(Context c) { super(c); clickable = true; } }
    static class Spinner extends View { Spinner(Context c) { super(c); clickable = true; } }
`+scrollSec+`
    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }

    public static void main(String[] args) {
        Context ctx = new Context();

        check(newScreenScrollView(ctx) instanceof BoundedScrollView,
            "screen scroll containers must use the protected scroll view");

        // 1. Overflow threshold checks
        check(!scrollOverflows(80, 0), "zero viewport must not overflow");
        check(!scrollOverflows(120, 120), "equal extent must not overflow");
        check(!scrollOverflows(121, 120), "1px tolerance must not overflow");
        check(scrollOverflows(122, 120), "content past viewport + 1 must overflow");

        // 2. Overlay outer scroll disables when fitting, enables on growth, resets scrollY on shrink
        BoundedScrollView overlayScroll = new BoundedScrollView(ctx);
        overlayScroll.setDisableScrollWhenFitting(true);
        ViewGroup content = new ViewGroup(ctx);
        content.setBounds(0, 0, 300, 80);
        overlayScroll.addView(content);
        overlayScroll.onLayout(true, 0, 0, 300, 120);
        overlayScroll.superCanDown = true;
        check(!overlayScroll.isScrollEnabled(), "fitting overlay scroll must disable scrolling");
        check(!overlayScroll.canScrollVertically(1), "disabled overlay scroll must report cannot scroll");
        check(!overlayScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 40)),
            "disabled overlay scroll must not intercept touches");
        check(!overlayScroll.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 50, 20)),
            "disabled overlay scroll must not consume touch events");

        content.setBounds(0, 0, 300, 400);
        overlayScroll.onLayout(false, 0, 0, 300, 120);
        check(overlayScroll.isScrollEnabled(), "overflowing overlay content must enable scrolling");
        check(overlayScroll.canScrollVertically(1), "enabled overlay scroll must report scrollable");
        overlayScroll.scrollTo(0, 50);
        content.setBounds(0, 0, 300, 80);
        overlayScroll.onLayout(false, 0, 0, 300, 120);
        check(!overlayScroll.isScrollEnabled() && overlayScroll.getScrollY() == 0,
            "shrinking overlay content back to fit must disable scrolling and restore scrollY=0");

        // Viewport shrink without content size change
        overlayScroll.onSizeChanged(300, 60, 300, 120);
        check(overlayScroll.isScrollEnabled(), "shrinking viewport below content height must enable scrolling");

        // 3. Controls vs SeekBar vs DrawOverlayView touch rules in vertical & horizontal scroll views
        BoundedScrollView vScroll = new BoundedScrollView(ctx);
        vScroll.setBounds(0, 0, 320, 400);
        ViewGroup stack = new ViewGroup(ctx);
        stack.setBounds(0, 0, 320, 600);
        vScroll.addView(stack);

        Button btn = new Button(ctx); btn.setBounds(0, 0, 320, 40); stack.addView(btn);
        Switch sw = new Switch(ctx); sw.setBounds(0, 40, 320, 40); stack.addView(sw);
        EditText ed = new EditText(ctx); ed.setBounds(0, 80, 320, 40); stack.addView(ed);
        RadioButton seg = new RadioButton(ctx); seg.setBounds(0, 120, 320, 40); stack.addView(seg);
        Spinner sp = new Spinner(ctx); sp.setBounds(0, 160, 320, 40); stack.addView(sp);
        SeekBar slider = new SeekBar(ctx); slider.setBounds(0, 200, 320, 40); stack.addView(slider);
        SeekBar disabledSlider = new SeekBar(ctx); disabledSlider.enabled = false; disabledSlider.setBounds(0, 240, 320, 40); stack.addView(disabledSlider);

        ViewGroup drawBox = new ViewGroup(ctx);
        drawBox.setBounds(0, 280, 320, 120);
        DrawOverlayView draw = new DrawOverlayView(ctx);
        draw.setBounds(0, 0, 320, 120);
        drawBox.addView(draw);
        Button floatingOverDraw = new Button(ctx);
        floatingOverDraw.setBounds(240, 10, 70, 30);
        drawBox.addView(floatingOverDraw);
        stack.addView(drawBox);

        for (float y : new float[] { 20, 60, 100, 140, 180, 260, 300 }) {
            // Note: y=300 at x=260 hits floatingOverDraw above draw
            float x = y == 300 ? 260 : 40;
            vScroll.superInterceptCalls = 0;
            check(vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, x, y)) && vScroll.superInterceptCalls == 1,
                "scroll view must still allow intercepting drags over form controls at y=" + y);
            vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, x, y));
        }

        // Enabled SeekBar yields on DOWN, stops active fling, and stays yielded even if MOVE drifts outside the slider band
        vScroll.superInterceptCalls = 0;
        vScroll.smoothScrollZeroCalls = 0;
        check(!vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 220)),
            "scroll view must yield to enabled SeekBar on ACTION_DOWN");
        check(vScroll.smoothScrollZeroCalls == 2,
            "yielding to SeekBar on ACTION_DOWN must stop any active scroll fling");
        check(!vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 90, 10)),
            "scroll view must keep yielding while SeekBar gesture drifts vertically");
        check(vScroll.superInterceptCalls == 0, "super.onInterceptTouchEvent must not run while yielding to SeekBar");
        vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 90, 10));

        vScroll.scrollTo(0, 200);
        check(!vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 20)),
            "vertical scroll offset must map the visible touch to the enabled slider");
        vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 20));
        check(vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 60)),
            "vertical scroll offset must map the next row to the disabled slider");
        vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 60));
        vScroll.scrollTo(0, 0);

        // Enabled single-touch DrawOverlayView yields and stops active fling
        vScroll.superInterceptCalls = 0;
        vScroll.smoothScrollZeroCalls = 0;
        check(!vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 330)),
            "scroll view must yield over enabled single-touch DrawOverlayView");
        check(vScroll.smoothScrollZeroCalls == 2,
            "yielding to DrawOverlayView on ACTION_DOWN must stop any active scroll fling");
        check(!vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 50, 20)),
            "scroll view must keep yielding during active drawing stroke");
        check(vScroll.superInterceptCalls == 0, "super.onInterceptTouchEvent must not run during single-touch draw");
        vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 20));

        // Disabled DrawOverlayView does not block scrolling
        draw.enabled = false;
        vScroll.superInterceptCalls = 0;
        check(vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 330)) && vScroll.superInterceptCalls == 1,
            "disabled DrawOverlayView must allow scrolling");
        vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 330));

        // Multi-touch DrawOverlayView (minTouches=2): 1 finger scrolls, 2 fingers yield
        draw.enabled = true;
        draw.minTouches = 2;
        vScroll.superInterceptCalls = 0;
        check(vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 330)) && vScroll.superInterceptCalls == 1,
            "single finger over minTouches=2 DrawOverlayView must still allow scrolling");
        vScroll.superInterceptCalls = 0;
        vScroll.smoothScrollZeroCalls = 0;
        MotionEvent twoFingers = new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, new float[] { 50, 80 }, new float[] { 330, 340 });
        check(!vScroll.onInterceptTouchEvent(twoFingers) && vScroll.superInterceptCalls == 0,
            "second finger over minTouches=2 DrawOverlayView must cause scroll view to yield");
        check(vScroll.smoothScrollZeroCalls == 2,
            "yielding on multi-finger DrawOverlayView activation must stop any active scroll fling");
        vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 330));

        // 4. Horizontal scroll view also yields to SeekBar and DrawOverlayView, stops fling, and supports disableScrollWhenFitting
        BoundedHorizontalScrollView hScroll = new BoundedHorizontalScrollView(ctx);
        hScroll.setDisableScrollWhenFitting(true);
        ViewGroup hContent = new ViewGroup(ctx);
        hContent.setBounds(0, 0, 200, 100);
        SeekBar hSlider = new SeekBar(ctx);
        hSlider.setBounds(10, 10, 180, 40);
        hContent.addView(hSlider);
        hScroll.addView(hContent);
        hScroll.onLayout(true, 0, 0, 300, 100);
        check(!hScroll.isScrollEnabled(), "fitting horizontal scroll must disable scrolling");
        hContent.setBounds(0, 0, 500, 100);
        hScroll.onLayout(false, 0, 0, 300, 100);
        check(hScroll.isScrollEnabled(), "overflowing horizontal scroll must enable scrolling");
        hScroll.superInterceptCalls = 0;
        hScroll.smoothScrollZeroCalls = 0;
        check(!hScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 40, 25)) && hScroll.superInterceptCalls == 0,
            "horizontal scroll view must yield to SeekBar");
        check(hScroll.smoothScrollZeroCalls == 2,
            "horizontal scroll view must stop active fling before yielding to SeekBar");
        hScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 40, 25));
        hSlider.setBounds(210, 10, 180, 40);
        hScroll.scrollTo(200, 0);
        check(!hScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 40, 25)),
            "horizontal scroll offset must map the visible touch to the enabled slider");
        hScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 40, 25));

        // 5. Nested vertical BoundedScrollView inside overflowing outer ScrollView
        BoundedScrollView outer = new BoundedScrollView(ctx);
        outer.setBounds(0, 0, 320, 400);
        BoundedScrollView inner = new BoundedScrollView(ctx);
        inner.setBounds(0, 0, 320, 200);
        inner.superCanUp = false;
        inner.superCanDown = true;
        outer.addView(inner);
        inner.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 40, 100));
        check(outer.disallowIntercept, "scrollable inner BoundedScrollView must claim vertical drags from outer ScrollView");
        // Dragging up (dy < 0) scrolls down (canScrollVertically(1) == true): stays claimed
        inner.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 40, 80));
        check(outer.disallowIntercept, "inner scroll view must keep claim while it can scroll in drag direction");
        // Dragging down (dy > 0) at top edge (canScrollVertically(-1) == false): releases to outer
        inner.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 40, 110));
        check(!outer.disallowIntercept, "inner scroll view must hand off to outer ScrollView at scroll boundary");

        // After the inner view takes over the stream, Android sends the remaining
        // drag through onTouchEvent. Reaching the bottom should release the outer view.
        MotionEvent innerDown = new MotionEvent(MotionEvent.ACTION_DOWN, 40, 100);
        inner.onInterceptTouchEvent(innerDown);
        inner.onTouchEvent(innerDown);
        inner.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 40, 80));
        check(outer.disallowIntercept, "inner touch handler must keep the claim while it can scroll");
        inner.superCanDown = false;
        inner.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 40, 60));
        check(!outer.disallowIntercept, "inner touch handler must release the claim at the bottom edge");
        inner.onTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 40, 60));

        inner.superCanDown = true;
        for (int endAction : new int[] { MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL }) {
            inner.onInterceptTouchEvent(innerDown);
            inner.onTouchEvent(innerDown);
            check(outer.disallowIntercept, "new inner drag must claim the outer scroll view");
            inner.onTouchEvent(new MotionEvent(endAction, 40, 100));
            check(!outer.disallowIntercept, "ending the inner touch stream must release the outer scroll view");
        }

        // Nested vertical BoundedScrollView inside horizontal scroll view must NOT claim parent intercept
        BoundedHorizontalScrollView hOuter = new BoundedHorizontalScrollView(ctx);
        BoundedScrollView vInner = new BoundedScrollView(ctx);
        vInner.superCanDown = true;
        hOuter.addView(vInner);
        vInner.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 40, 100));
        check(!hOuter.disallowIntercept, "vertical scroll inside horizontal scroll must not block horizontal ancestor");
    }
}`)

	for _, want := range []string{
		`scroll = new BoundedScrollView(context);`,
		`scroll.setDisableScrollWhenFitting(true);`,
		`seekBar.getParent().requestDisallowInterceptTouchEvent(true);`,
		`seekBar.getParent().requestDisallowInterceptTouchEvent(false);`,
	} {
		if !strings.Contains(source, want) {
			t.Errorf("ViewTree.java is missing %q", want)
		}
	}
	if !strings.Contains(actSource, `ViewTree.newScreenScrollView(GofastrActivity.this)`) {
		t.Errorf("GofastrActivity.java must use ViewTree.newScreenScrollView for screen scroll containers")
	}
}
