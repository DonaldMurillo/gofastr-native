package main

import (
	"io/fs"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/haptics"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const androidViewTreeMotionStub = `    static class MotionEvent {
        static final int ACTION_DOWN=0, ACTION_UP=1, ACTION_MOVE=2, ACTION_CANCEL=3, ACTION_POINTER_DOWN=5, ACTION_POINTER_UP=6;
        final int action, actionIndex; final long eventTime; final int[] ids; final float[] xs, ys;
        MotionEvent(int a, float x) { this(a, x, 50); }
        MotionEvent(int a, float x, float y) { this(a, 0, 1L, new int[]{0}, new float[]{x}, new float[]{y}); }
        MotionEvent(int a, int idx, float[] xs, float[] ys) { this(a, idx, 1L, seq(xs.length), xs, ys); }
        MotionEvent(int a, int idx, int[] ids, float[] xs, float[] ys) { this(a, idx, 1L, ids, xs, ys); }
        MotionEvent(int a, float[] xs, float[] ys) { this(a, 0, 1L, seq(xs.length), xs, ys); }
        MotionEvent(int a, int idx, long t, int[] ids, float[] xs, float[] ys) { action=a; actionIndex=idx; eventTime=t; this.ids=ids; this.xs=xs; this.ys=ys; }
        static int[] seq(int n) { int[] r = new int[n]; for (int i = 0; i < n; i++) r[i] = i; return r; }
        static MotionEvent single(int a, long t, float x, float y) { return new MotionEvent(a, 0, t, new int[]{0}, new float[]{x}, new float[]{y}); }
        static MotionEvent obtain(long d, long t, int a, float x, float y, int m) { return single(a, t, x, y); }
        long getDownTime() { return 0L; } long getEventTime() { return eventTime; } void recycle() {}
        int getActionMasked() { return action; } int getActionIndex() { return actionIndex; }
        int getPointerCount() { return ids.length; } int getPointerId(int i) { return i < ids.length ? ids[i] : i; }
        float getX() { return xs[0]; } float getY() { return ys[0]; }
        float getX(int i) { return i < xs.length ? xs[i] : xs[0]; } float getY(int i) { return i < ys.length ? ys[i] : ys[0]; }
        float getRawX() { return xs[0]; } float getRawY() { return ys[0]; }
    }
    static class HapticFeedbackConstants { static final int VIRTUAL_KEY = 1, LONG_PRESS = 2, CLOCK_TICK = 3; }
    static class Color {
        static final int TRANSPARENT = 0;
        static int alpha(int c) { return c >>> 24; }
        static int red(int c) { return (c >> 16) & 255; }
        static int green(int c) { return (c >> 8) & 255; }
        static int blue(int c) { return c & 255; }
        static int rgb(int r, int g, int b) { return argb(255, r, g, b); }
        static int argb(int a, int r, int g, int b) { return (a << 24) | (r << 16) | (g << 8) | b; }
    }
`

func TestAndroidViewTreeTapHoldUsesOnlyOneTouchPath(t *testing.T) {
	t.Parallel()
	source := readAndroidSource(t, "ViewTree.java")
	sections := []string{
		androidJavaSection(t, source, "    private static final class ActiveHold", "    private static final class DropEntry"),
		androidJavaSection(t, source, "    ViewTree(Context context) {", "    View view() {"),
		androidJavaSection(t, source, "    private void cancelScrub(", "    void clear() {"),
		androidJavaSection(t, source, "    private void cancelAllAnimators()", "    private void clearLayout()"),
		androidJavaSection(t, source, "    private void discardMountedSubtree(", "    private void syncContainerChildren("),
		androidJavaSection(t, source, "    private void attachScrubGesture(", "    private void attachDragGesture("),
		androidJavaSection(t, source, "    private View buildButton(", "    private View buildBadge("),
		androidJavaSection(t, source, "    private void applyAnimation(", "    private void applyFill("),
		androidJavaSection(t, source, "    private static android.graphics.Path parseSvgPath(", "    private View buildSlot("),
	}
	runAndroidJavaFixture(t, "ViewTree", `import java.util.*; import java.util.function.*;
class ViewTree {
    static class JSONObject {
        final Map<String,String> values;
        JSONObject(String action) { this(Map.of("action", action)); }
        JSONObject(Map<String,String> v) { values = v; }
        String optString(String k, String fb) { return values.getOrDefault(k, fb); }
        boolean optBoolean(String k, boolean fb) { return values.containsKey(k) ? "true".equals(values.get(k)) : fb; }
        int optInt(String k, int fb) { return Integer.parseInt(values.getOrDefault(k, Integer.toString(fb))); }
        double optDouble(String k, double fb) { return Double.parseDouble(values.getOrDefault(k, Double.toString(k.equals("guardInset") ? 12 : fb))); }
        boolean has(String k) { return values.containsKey(k); }
        boolean isNull(String k) { return !values.containsKey(k); }
        long optLong(String k, long fb) { return Long.parseLong(values.getOrDefault(k, Long.toString(fb))); }
        JSONObject optJSONObject(String k) { return null; }
    }
    static class JSONArray {
        final List<JSONObject> children;
        JSONArray(JSONObject... c) { children = List.of(c); }
        int length() { return children.size(); }
        JSONObject optJSONObject(int i) { return children.get(i); }
    }
    static class Context { Object getContentResolver() { return this; } }
    static class Settings { static class Global { static final String ANIMATOR_DURATION_SCALE = "scale"; static float scale = 1; static float getFloat(Object r, String k, float fb) { return scale; } } }
    static class LinearInterpolator {}
    static class Animator { Animator scaleX(float s){return this;} Animator scaleY(float s){return this;} Animator setDuration(long d){return this;} void start(){} void cancel(){} }
    static class AnimatorListenerAdapter { public void onAnimationEnd(Animator a) {} }
    static class ValueAnimator extends Animator {
        static final int INFINITE=-1, REVERSE=2; Consumer<ValueAnimator> update; AnimatorListenerAdapter listener;
        static ValueAnimator ofInt(int f, int t) { return new ValueAnimator(); }
        void addUpdateListener(Consumer<ValueAnimator> cb) { update = cb; }
        void addListener(AnimatorListenerAdapter cb) { listener = cb; }
        Object getAnimatedValue() { return 0; }
        void finish() { update.accept(this); listener.onAnimationEnd(this); }
    }
    static class ObjectAnimator extends ValueAnimator {
        String property; float[] values; long delay;
        static ObjectAnimator ofFloat(View v, String p, float... vals) { ObjectAnimator a = new ObjectAnimator(); a.property=p; a.values=vals; return a; }
        void setInterpolator(LinearInterpolator i) {} void setRepeatMode(int m) {} void setRepeatCount(int c) {} void setStartDelay(long d) { delay = d; }
    }
`+androidViewTreeMotionStub+`    static class ColorDrawable { int alpha; ColorDrawable(int c) { alpha = Color.alpha(c); } void setBounds(int l, int t, int r, int b) {} void setAlpha(int v) { alpha = v; } }
    static class Overlay { final List<ColorDrawable> layers = new ArrayList<>(); void add(ColorDrawable d) { layers.add(d); } void remove(ColorDrawable d) { layers.remove(d); } }
    static class GofastrActivity { static void identify(View v, String id) {} }
    interface ViewParent { void requestDisallowInterceptTouchEvent(boolean d); }
    static class View {
        interface OnTouchListener { boolean onTouch(View v, MotionEvent e); }
        OnTouchListener touch; Consumer<View> click; Predicate<View> longClick;
        final Overlay overlay = new Overlay(); float alpha = 1f; boolean enabled = true; static View focused;
        boolean hasFocus() { return focused == this; } void setFocusableInTouchMode(boolean v) {}
        boolean requestFocus() { focused = this; return true; }
        void setEnabled(boolean v) { enabled = v; } boolean isEnabled() { return enabled; }
        void setFocusable(boolean e) {} void setClickable(boolean e) {} void setLongClickable(boolean e) {}
        void setOnTouchListener(OnTouchListener l) { touch = l; } void setOnClickListener(Consumer<View> l) { click = l; } void setOnLongClickListener(Predicate<View> l) { longClick = l; }
        ViewParent getParent() { return null; } int getHeight() { return 100; } int getWidth() { return 100; }
        boolean performHapticFeedback(int f) { return true; } void setScaleX(float s) {} void setScaleY(float s) {} void setAlpha(float v) { alpha = v; }
        Overlay getOverlay() { return overlay; } Animator animate() { return new Animator(); }
    }
    static class FrameLayout extends View { FrameLayout(Context c) {} boolean dispatchTouchEvent(MotionEvent e) { return false; } }
    static class OverlayLayer extends View { boolean open; }
    static class Button extends View { Button(Context c, Object a, int s) {} void setAllCaps(boolean v) {} void setText(String v) {} }
    static class android {
        static class R { static class attr { static int borderlessButtonStyle; } }
        static class os { static class SystemClock { static long offset = 0L; static long uptimeMillis() { return System.nanoTime() / 1_000_000L + offset; } } }
        static class graphics {
            static class Path {
                final List<String> ops = new ArrayList<>();
                void moveTo(float x, float y) { ops.add("M " + x + " " + y); }
                void lineTo(float x, float y) { ops.add("L " + x + " " + y); }
                void quadTo(float x1, float y1, float x, float y) { ops.add("Q " + x1 + " " + y1 + " " + x + " " + y); }
                void cubicTo(float x1, float y1, float x2, float y2, float x, float y) { ops.add("C " + x1 + " " + y1 + " " + x2 + " " + y2 + " " + x + " " + y); }
                void close() { ops.add("Z"); }
            }
        }
    }
    static class DrawOverlayView { void cancelPending() {} }
    static class MountedNode { JSONObject node = new JSONObject(Map.of()); View view = new View(); ValueAnimator motionAnimator; Runnable scrubCancel; DrawOverlayView drawOverlay; final List<MountedNode> children = new ArrayList<>(); }
    static class Handler {
        final List<Runnable> posted = new ArrayList<>(); final List<Long> delays = new ArrayList<>();
        void postDelayed(Runnable r, long ms) { posted.add(r); delays.add(ms); }
        void removeCallbacks(Runnable r) { posted.remove(r); }
        void runNext() { posted.remove(0).run(); }
    }
    static final String VIEW_ID = "native.view";
    final Context context; final FrameLayout root; final Handler handler = new Handler();
    MountedNode rootMounted; ActiveHold activeHold;
    final List<Runnable> activeScrubCancels = new ArrayList<>();
    final Map<String, MountedOneShotAnim> mountedOneShotAnims = new HashMap<>();
    final Set<String> seenOneShotAnimIds = new HashSet<>();
    boolean dragActive, scrubActive, rebuilding; long lastDragEndMs, lastScrubEndMs, lastSwipeEndMs, lastHoldEndMs;
    int gaugeShown, gaugeUpdated, gaugeHidden;
    final List<String> actions = new ArrayList<>(), destinations = new ArrayList<>();
    final List<Map<String,String>> actionValues = new ArrayList<>();
    final List<ValueAnimator> animators = new ArrayList<>();
    final BiConsumer<String, Map<String,String>> onAction = (n, v) -> { actions.add(n); actionValues.add(v); };
    Consumer<String> onDestination = destinations::add;
    MountedNode reconcileNode(MountedNode ex, JSONObject n) { MountedNode m = ex == null ? new MountedNode() : ex; m.node = n; m.view.setOnClickListener(v -> fireAction(n)); return m; }
    boolean handleDragPointerEvent(MotionEvent e) { return false; } boolean handleRootSwipeEvent(MotionEvent e) { return false; } boolean hasActiveSwipeCandidate() { return false; }
    float resolveScrubHalfSpan(View v) { return Math.max(dpFloat(56), Math.min(v.getHeight() * 0.44f, dpFloat(150))); }
    Object showScrubGauge(View v, String h, boolean t) { gaugeShown++; return new Object(); }
    void updateScrubGauge(Object h, int val, int d, float n, String s) { gaugeUpdated++; }
    void hideScrubGauge(Object h) { gaugeHidden++; }
    float dpFloat(double n) { return (float)n; }
    int parseHexColor(String h, int fb) { return h.equals("#FFFFFF40") ? 0x40FFFFFF : fb; }
    Map<String,String> decodeValues(JSONObject v) { return v == null ? Map.of() : new HashMap<>(v.values); }
    void applyTypography(View v, JSONObject t) {} void runLocal(JSONObject m, Object s) {}
    void beginHold(float x, float y, float c, long d, long r, String a, Map<String,String> v, JSONObject lm) { activeHold = new ActiveHold(x, y, c, a, v, lm, r); }
    boolean fireAction(JSONObject s) {
        if (s == null) return false;
        String a = s.optString("action", "");
        if (!a.isEmpty() && onAction != null) { onAction.accept(a, decodeValues(s.optJSONObject("values"))); return true; }
        return s.optJSONObject("localMutation") != null;
    }
    boolean cancelActiveHold(boolean rel) { boolean f = activeHold != null && activeHold.fired; activeHold = null; return f; }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static boolean send(View v, int a, float x, float y) { return v.touch.onTouch(v, new MotionEvent(a, x, y)); }
    static boolean send2(View v, int a, int idx, float x0, float x1, float y0, float y1) { return v.touch.onTouch(v, new MotionEvent(a, idx, new float[]{x0, x1}, new float[]{y0, y1})); }
    static void fingerTap(View v, int fingers, long heldMs) {
        send(v, MotionEvent.ACTION_DOWN, 50, 50);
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
        send(v, MotionEvent.ACTION_UP, 50, 50);
    }
    public static void main(String[] args) {
        ViewTree tree = new ViewTree(new Context());
        View card = new View();
        tree.attachTapHoldGesture(card, new JSONObject("tap"), new JSONObject("hold"), null);
        check(card.click != null && card.longClick != null, "missing accessibility actions");
        card.click.accept(card); check(card.longClick.test(card), "accessibility hold");
        check(tree.actions.equals(List.of("tap", "hold")), "accessibility actions");
        tree.actions.clear(); card.setEnabled(false); card.click.accept(card);
        check(!card.longClick.test(card) && tree.actions.isEmpty(), "disabled node acted"); card.setEnabled(true);

        check(send(card, MotionEvent.ACTION_DOWN, 2, 50) && send(card, MotionEvent.ACTION_UP, 2, 50), "edge touch");
        check(tree.actions.isEmpty() && tree.activeHold == null, "edge started action");
        tree.dragActive = true; check(send(card, MotionEvent.ACTION_DOWN, 50, 50) && send(card, MotionEvent.ACTION_UP, 50, 50), "drag tap"); tree.dragActive = false;
        tree.lastDragEndMs = tree.monotonicMs() + 60000; check(send(card, MotionEvent.ACTION_DOWN, 50, 50) && send(card, MotionEvent.ACTION_UP, 50, 50), "cooldown tap");
        check(tree.actions.isEmpty() && tree.activeHold == null, "drag/cooldown acted"); tree.lastDragEndMs = 0;

        send(card, MotionEvent.ACTION_DOWN, 50, 50); send(card, MotionEvent.ACTION_UP, 50, 50);
        check(tree.actions.equals(List.of("tap")), "center tap");
        for (int rel : new int[]{MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL}) {
            send(card, MotionEvent.ACTION_DOWN, 50, 50); check(tree.activeHold != null, "center hold");
            tree.root.dispatchTouchEvent(new MotionEvent(rel, 50)); check(tree.activeHold == null, "root release cancelled hold");
        }

        tree.actions.clear(); tree.actionValues.clear();
        View multiCard = new View();
        tree.attachTapHoldGesture(multiCard, new JSONObject("tap"), new JSONObject("hold"), new JSONObject(Map.of("action", "multi-dec", "touches", "2", "flashHex", "#FFFFFF40")));
        send(multiCard, MotionEvent.ACTION_DOWN, 50, 50); check(tree.activeHold != null, "1st finger hold");
        send2(multiCard, MotionEvent.ACTION_POINTER_DOWN, 1, 50, 75, 50, 55); check(tree.activeHold == null, "2nd finger cancels hold");
        send2(multiCard, MotionEvent.ACTION_POINTER_UP, 1, 50, 75, 50, 55); check(tree.actions.isEmpty(), "early multi-tap");
        send(multiCard, MotionEvent.ACTION_UP, 50, 50);
        check(tree.actions.equals(List.of("multi-dec")) && tree.animators.size() == 1, "2-finger tap: " + tree.actions);
        tree.animators.clear(); tree.actions.clear();
        send(multiCard, MotionEvent.ACTION_DOWN, 50, 50); send(multiCard, MotionEvent.ACTION_UP, 50, 50);
        check(tree.actions.equals(List.of("tap")), "1-finger on multi-tap");
        tree.actions.clear();
        send(multiCard, MotionEvent.ACTION_DOWN, 50, 50); send2(multiCard, MotionEvent.ACTION_POINTER_DOWN, 1, 50, 75, 50, 55);
        send2(multiCard, MotionEvent.ACTION_MOVE, 0, 50, 75, 95, 55); send2(multiCard, MotionEvent.ACTION_POINTER_UP, 1, 50, 75, 95, 55);
        send(multiCard, MotionEvent.ACTION_UP, 50, 95); check(tree.actions.isEmpty(), "slop cancels multi-tap");
        send(multiCard, MotionEvent.ACTION_DOWN, 50, 50); tree.activeHold.fired = true;
        send2(multiCard, MotionEvent.ACTION_POINTER_DOWN, 1, 50, 75, 50, 55); send2(multiCard, MotionEvent.ACTION_POINTER_UP, 1, 50, 75, 50, 55);
        send(multiCard, MotionEvent.ACTION_UP, 50, 50); check(tree.actions.isEmpty(), "multi-tap after hold fired");

        View three = new View(); tree.attachTapHoldGesture(three, new JSONObject("tap"), null, new JSONObject(Map.of("action", "multi3", "touches", "3")));
        fingerTap(three, 2, 0); check(tree.actions.isEmpty(), "2 fingers on touches:3");
        fingerTap(three, 3, 0); check(tree.actions.equals(List.of("multi3")), "3 fingers on touches:3"); tree.actions.clear();
        View clamped = new View(); tree.attachTapHoldGesture(clamped, new JSONObject("tap"), null, new JSONObject(Map.of("action", "multi4", "touches", "9")));
        fingerTap(clamped, 3, 0); check(tree.actions.isEmpty(), "3 fingers on touches:9");
        fingerTap(clamped, 4, 0); check(tree.actions.equals(List.of("multi4")), "4 fingers clamp"); tree.actions.clear();
        fingerTap(multiCard, 2, 500); check(tree.actions.isEmpty(), "500ms multi-tap");
        fingerTap(multiCard, 2, 400); check(tree.actions.equals(List.of("multi-dec")), "400ms multi-tap"); tree.actions.clear();

        View only = new View(); tree.attachTapHoldGesture(only, null, null, new JSONObject(Map.of("action", "only")));
        check(only.touch != null && only.click != null && only.longClick == null, "only-multiTap listeners");
        send(only, MotionEvent.ACTION_DOWN, 50, 50); send(only, MotionEvent.ACTION_UP, 50, 50);
        check(tree.actions.isEmpty() && tree.activeHold == null, "1 finger on only-multiTap");
        fingerTap(only, 2, 0); check(tree.actions.equals(List.of("only")), "2 fingers on only-multiTap");
        only.click.accept(only); check(tree.actions.equals(List.of("only", "only")), "click on only-multiTap");
        only.enabled = false; only.click.accept(only); check(tree.actions.size() == 2, "disabled only-multiTap"); only.enabled = true;

        tree.actions.clear(); View scrubMulti = new View(); MountedNode scrubMultiM = new MountedNode();
        tree.attachScrubGesture(scrubMultiM, scrubMulti, new JSONObject(Map.of("action", "scrub", "initialValue", "10", "delayMs", "240")), null, null, new JSONObject(Map.of("action", "scrub-multi")));
        send(scrubMulti, MotionEvent.ACTION_DOWN, 50, 50); check(!tree.handler.posted.isEmpty(), "scrub armed");
        send2(scrubMulti, MotionEvent.ACTION_POINTER_DOWN, 1, 50, 60, 50, 50); check(tree.handler.posted.isEmpty(), "2nd finger ended pending scrub");
        send2(scrubMulti, MotionEvent.ACTION_POINTER_UP, 1, 50, 60, 50, 50); send(scrubMulti, MotionEvent.ACTION_UP, 50, 50);
        check(tree.actions.equals(List.of("scrub-multi")) && tree.handler.posted.isEmpty() && !tree.scrubActive, "scrub-multi");
        tree.actions.clear(); tree.animators.clear();

        View scrubPlain = new View(); MountedNode scrubPlainM = new MountedNode();
        tree.attachScrubGesture(scrubPlainM, scrubPlain, new JSONObject(Map.of("action", "scrub-plain", "initialValue", "10", "delayMs", "240")), new JSONObject("plain-tap"), null, null);
        send(scrubPlain, MotionEvent.ACTION_DOWN, 50, 50); check(tree.handler.posted.size() == 1, "plain scrub armed");
        send2(scrubPlain, MotionEvent.ACTION_POINTER_DOWN, 1, 50, 60, 50, 50); check(tree.handler.posted.size() == 1, "plain 2nd finger kept timer");
        send2(scrubPlain, MotionEvent.ACTION_POINTER_UP, 1, 50, 60, 50, 50); check(tree.handler.posted.size() == 1 && tree.actions.isEmpty(), "plain lift");
        tree.handler.runNext(); check(tree.scrubActive, "plain scrub started");
        send(scrubPlain, MotionEvent.ACTION_MOVE, 50, 20); send(scrubPlain, MotionEvent.ACTION_UP, 50, 20);
        check(tree.actions.equals(List.of("scrub-plain")) && !"10".equals(tree.actionValues.get(0).get("value")) && tree.handler.posted.isEmpty() && !tree.scrubActive, "plain scrub commit");
        tree.actions.clear(); tree.actionValues.clear(); tree.lastScrubEndMs = 0;

        View scrub = new View(); MountedNode scrubM = new MountedNode();
        JSONObject scrubSpec = new JSONObject(Map.of("action", "scrub", "centerFraction", "0.4", "initialValue", "10", "minValue", "9", "maxValue", "11", "step", "1", "fastStep", "5", "delayMs", "240", "tapHoldAction", "open-keypad"));
        tree.attachScrubGesture(scrubM, scrub, scrubSpec, new JSONObject("tap"), new JSONObject(Map.of("action", "hold", "delayMs", "50")), null);
        check(send(scrub, MotionEvent.ACTION_DOWN, 50, 50) && tree.activeHold == null, "center scrub owns down");
        send(scrub, MotionEvent.ACTION_UP, 50, 50); check(tree.actions.equals(List.of("tap")) && tree.handler.posted.isEmpty(), "quick center tap");
        tree.actions.clear(); tree.actionValues.clear();
        send(scrub, MotionEvent.ACTION_DOWN, 20, 50); check(tree.activeHold != null && tree.handler.posted.isEmpty(), "outer band hold");
        send(scrub, MotionEvent.ACTION_CANCEL, 20, 50); check(tree.activeHold == null, "outer cancel");
        send(scrub, MotionEvent.ACTION_DOWN, 50, 50); tree.handler.runNext(); send(scrub, MotionEvent.ACTION_MOVE, 50, 20); send(scrub, MotionEvent.ACTION_UP, 50, 20);
        check(tree.actions.equals(List.of("scrub")) && tree.handler.posted.isEmpty() && "11".equals(tree.actionValues.get(0).get("value")) && "1".equals(tree.actionValues.get(0).get("delta")), "scrub up");
        tree.actions.clear(); tree.actionValues.clear();
        send(scrub, MotionEvent.ACTION_DOWN, 50, 50); tree.handler.runNext(); send(scrub, MotionEvent.ACTION_MOVE, 50, 80); send(scrub, MotionEvent.ACTION_UP, 50, 80);
        check(tree.actions.equals(List.of("scrub")) && "9".equals(tree.actionValues.get(0).get("value")) && "-1".equals(tree.actionValues.get(0).get("delta")), "scrub down");
        tree.actions.clear(); tree.actionValues.clear();
        send(scrub, MotionEvent.ACTION_DOWN, 50, 50); tree.handler.runNext(); send(scrub, MotionEvent.ACTION_UP, 50, 50);
        check(tree.actions.equals(List.of("open-keypad")) && tree.handler.posted.isEmpty(), "deadzone tapHoldAction");
        tree.actions.clear(); tree.actionValues.clear();
        View clampedV = new View();
        tree.attachScrubGesture(new MountedNode(), clampedV, new JSONObject(Map.of("action", "scrub", "initialValue", "10", "maxValue", "10", "delayMs", "240", "tapHoldAction", "open-keypad")), null, null);
        send(clampedV, MotionEvent.ACTION_DOWN, 50, 50); tree.handler.runNext(); send(clampedV, MotionEvent.ACTION_MOVE, 50, 10); send(clampedV, MotionEvent.ACTION_UP, 50, 10);
        check(tree.actions.isEmpty() && tree.handler.posted.isEmpty(), "clamped outside deadzone");
        send(scrub, MotionEvent.ACTION_DOWN, 50, 50); send(scrub, MotionEvent.ACTION_MOVE, 50, 80); check(tree.handler.posted.isEmpty(), "move cancels pending scrub");
        send(scrub, MotionEvent.ACTION_UP, 50, 80); check(!tree.actions.contains("scrub") && !tree.actions.contains("open-keypad"), "cancelled scrub quiet");
        tree.actions.clear(); scrub.setEnabled(false); check(!send(scrub, MotionEvent.ACTION_DOWN, 50, 50) && tree.handler.posted.isEmpty(), "disabled scrub"); scrub.setEnabled(true);

        View.OnTouchListener oldL = scrub.touch; oldL.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_DOWN, 50)); tree.handler.runNext(); check(!tree.handler.posted.isEmpty(), "tickRun");
        tree.attachScrubGesture(scrubM, scrub, scrubSpec, null, null); check(tree.handler.posted.isEmpty(), "patch cancelled tickRun");
        oldL.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_MOVE, 50, 20)); oldL.onTouch(scrub, new MotionEvent(MotionEvent.ACTION_UP, 50, 20));
        check(tree.actions.isEmpty() && tree.handler.posted.isEmpty(), "stale listener ignored");
        send(scrub, MotionEvent.ACTION_DOWN, 50, 50); tree.handler.runNext(); tree.cancelAllScrubs(); check(tree.handler.posted.isEmpty(), "cancelAllScrubs");

        View scrubOnly = new View(); MountedNode scrubOnlyM = new MountedNode();
        tree.attachScrubGesture(scrubOnlyM, scrubOnly, scrubSpec, null, null);
        check(send(scrubOnly, MotionEvent.ACTION_DOWN, 50, 50), "scrub-only down"); tree.handler.runNext();
        send(scrubOnly, MotionEvent.ACTION_MOVE, 50, 20); send(scrubOnly, MotionEvent.ACTION_CANCEL, 50, 20);
        check(tree.actions.isEmpty() && tree.handler.posted.isEmpty(), "cancelled scrub-only");

        MountedNode kept = new MountedNode(); kept.node = new JSONObject(Map.of("id", "kept"));
        for (JSONArray next : new JSONArray[]{null, new JSONArray(new JSONObject(Map.of("id", "kept")))}) {
            MountedNode removed = new MountedNode(); removed.node = new JSONObject(Map.of("id", "removed")); removed.children.add(scrubOnlyM);
            tree.attachScrubGesture(scrubOnlyM, scrubOnly, scrubSpec, null, null);
            send(scrubOnly, MotionEvent.ACTION_DOWN, 50, 50); tree.handler.runNext(); send(scrubOnly, MotionEvent.ACTION_MOVE, 50, 20);
            check(!tree.handler.posted.isEmpty(), "subtree scrub started");
            tree.reconcileChildList(List.of(removed, kept), next);
            check(tree.handler.posted.isEmpty() && scrubOnlyM.scrubCancel == null, "subtree removal cancelled scrub");
            send(scrubOnly, MotionEvent.ACTION_UP, 50, 20); check(tree.actions.isEmpty(), "removed scrub quiet");
        }

        JSONObject dismissedN = new JSONObject(Map.of("_localSourceKey", "#root/0")), keptN = new JSONObject(Map.of("_localSourceKey", "#root/1", "action", "confirm"));
        MountedNode dismissed = tree.reconcileNode(null, dismissedN), nextCtrl = tree.reconcileNode(null, keptN);
        dismissed.view.requestFocus();
        check(tree.reconcileChildList(List.of(dismissed, nextCtrl), new JSONArray(keptN)).equals(List.of(nextCtrl)) && tree.root.hasFocus(), "focus moved to root");
        if (View.focused.click != null) View.focused.click.accept(View.focused); check(tree.actions.isEmpty(), "sibling not activated");

        tree.lastScrubEndMs = 0;
        View dest = tree.buildButton(new JSONObject(Map.of("destination", "/details"))), act = tree.buildButton(new JSONObject("reset"));
        dest.click.accept(dest); act.click.accept(act);
        check(tree.destinations.equals(List.of("/details")) && tree.actions.equals(List.of("reset")), "button routing");
        tree.onDestination = null; dest.click.accept(dest); check(tree.actions.equals(List.of("reset")), "null destination");
        tree.actions.clear();
        tree.dragActive = true; act.click.accept(act); tree.dragActive = false;
        tree.scrubActive = true; act.click.accept(act); tree.scrubActive = false;
        tree.lastSwipeEndMs = tree.monotonicMs() + 60000; act.click.accept(act); tree.lastSwipeEndMs = 0;
        tree.lastScrubEndMs = tree.monotonicMs() + 60000; act.click.accept(act); tree.lastScrubEndMs = 0;
        check(tree.actions.isEmpty(), "button suppressed during gesture/cooldown");

        tree.actions.clear(); tree.actionValues.clear(); tree.gaugeShown = tree.gaugeUpdated = tree.gaugeHidden = 0;
        View corner = new View(); MountedNode cornerM = new MountedNode();
        JSONObject instantSpec = new JSONObject(Map.of("action", "cmd_scrub", "initialValue", "3", "minValue", "0", "maxValue", "21", "step", "1", "fastStep", "5", "instantDrag", "true"));
        tree.attachScrubGesture(cornerM, corner, instantSpec, new JSONObject("open_cmd"), null);
        tree.dragActive = true; send(corner, MotionEvent.ACTION_DOWN, 20, 50); send(corner, MotionEvent.ACTION_MOVE, 20, 20); check(!tree.scrubActive && tree.gaugeShown == 0, "drag blocks scrub"); tree.dragActive = false;
        tree.scrubActive = true; send(corner, MotionEvent.ACTION_DOWN, 20, 50); send(corner, MotionEvent.ACTION_MOVE, 20, 20); check(tree.gaugeShown == 0, "scrub blocks scrub"); tree.scrubActive = false;
        send(corner, MotionEvent.ACTION_DOWN, 20, 20); check(tree.handler.posted.isEmpty(), "instantDrag no timer");
        send(corner, MotionEvent.ACTION_MOVE, 20, 23); check(!tree.scrubActive && tree.gaugeShown == 0, "below 8dp slop");
        send(corner, MotionEvent.ACTION_UP, 20, 20); check(tree.actions.equals(List.of("open_cmd")) && tree.gaugeShown == 0, "instantDrag quick tap");
        tree.actions.clear(); tree.actionValues.clear();
        send(corner, MotionEvent.ACTION_DOWN, 20, 50); send(corner, MotionEvent.ACTION_MOVE, 20, 30);
        check(tree.scrubActive && tree.gaugeShown == 1 && tree.gaugeUpdated >= 1, "instantDrag active");
        send(corner, MotionEvent.ACTION_UP, 20, 30);
        check(!tree.scrubActive && tree.gaugeHidden == 1 && tree.handler.posted.isEmpty() && tree.lastScrubEndMs > 0 && tree.isGestureActiveOrCoolingDown(), "instantDrag end");
        act.click.accept(act);
        check(tree.actions.equals(List.of("cmd_scrub")) && "4".equals(tree.actionValues.get(0).get("value")) && "1".equals(tree.actionValues.get(0).get("delta")), "instantDrag commit");
        tree.lastScrubEndMs = 0; tree.gaugeShown = tree.gaugeHidden = 0;
        send(corner, MotionEvent.ACTION_DOWN, 20, 50); send(corner, MotionEvent.ACTION_MOVE, 20, 30); check(tree.scrubActive && tree.gaugeShown == 1, "2nd instantDrag");
        tree.cancelScrub(cornerM); check(!tree.scrubActive && tree.gaugeHidden == 1, "cancelScrub mid-scrub");
        tree.attachScrubGesture(cornerM, corner, instantSpec, new JSONObject("open_cmd"), null); tree.gaugeShown = tree.gaugeHidden = 0;
        send(corner, MotionEvent.ACTION_DOWN, 20, 50); send(corner, MotionEvent.ACTION_MOVE, 20, 30); corner.setEnabled(false); send(corner, MotionEvent.ACTION_MOVE, 20, 20);
        check(!tree.scrubActive && tree.gaugeHidden == 1, "disable mid-scrub"); corner.setEnabled(true);
        tree.scrubActive = true; MountedNode idleM = new MountedNode(); tree.attachScrubGesture(idleM, new View(), instantSpec, null, null); tree.cancelScrub(idleM);
        check(tree.scrubActive, "idle cancel preserved active scrub"); tree.scrubActive = false;

        JSONObject spin = new JSONObject(Map.of("kind", "spin")), fade = new JSONObject(Map.of("kind", "fade-out", "delayMs", "200"));
        Settings.Global.scale = 0; tree.applyAnimation(card, spin); check(tree.animators.isEmpty(), "reduce motion spin");
        Settings.Global.scale = 1; tree.applyAnimation(card, spin); check(tree.animators.size() == 1, "normal spin");
        tree.applyAnimation(card, fade); ObjectAnimator fadeOut = (ObjectAnimator) tree.animators.get(1);
        check(card.alpha == 1f && fadeOut.delay == 200 && fadeOut.property.equals("alpha") && Arrays.equals(fadeOut.values, new float[]{1f, 0f}), "delayed fade-out");
        Settings.Global.scale = 0; int animBefore = tree.animators.size();
        View instant = new View(); tree.applyAnimation(instant, new JSONObject(Map.of("kind", "fade-out"))); check(instant.alpha == 0f && tree.handler.posted.isEmpty(), "instant reduced fade");
        View delayed = new View(); delayed.alpha = 0.5f; tree.applyAnimation(delayed, fade);
        check(delayed.alpha == 1f && tree.handler.posted.size() == 1 && tree.handler.delays.get(tree.handler.delays.size()-1) == 200L, "delayed reduced fade");
        tree.handler.runNext(); check(delayed.alpha == 0f, "delayed reduced fade finished");
        View banner = new View(), rebuiltBanner = new View(); rebuiltBanner.alpha = 0.5f;
        tree.applyAnimation(banner, fade, "banner"); tree.applyAnimation(rebuiltBanner, fade, "banner");
        long rem = tree.handler.delays.get(tree.handler.delays.size()-1);
        check(banner.alpha == 1f && rebuiltBanner.alpha == 1f && tree.handler.posted.size() == 2 && rem > 0L && rem <= 200L, "rebuilt keyed fade");
        tree.handler.runNext(); tree.handler.runNext();
        check(banner.alpha == 0f && rebuiltBanner.alpha == 0f && tree.animators.size() == animBefore, "keyed fade finished");
        Settings.Global.scale = 1;

        View dialog = new View(), rebuiltDialog = new View(); rebuiltDialog.alpha = 1f;
        JSONObject delayedEase = new JSONObject(Map.of("kind", "ease-out", "delayMs", "600", "durationMs", "200"));
        tree.applyAnimation(dialog, delayedEase, "modal-panel"); tree.applyAnimation(rebuiltDialog, delayedEase, "modal-panel");
        check(dialog.alpha == 0f && rebuiltDialog.alpha == 0f, "delayed ease-out stays hidden");

        View flashing = new View(); tree.attachTapHoldGesture(flashing, new JSONObject(Map.of("action", "tap", "flashHex", "#FFFFFF40")), null);
        send(flashing, MotionEvent.ACTION_DOWN, 50, 50);
        check(flashing.overlay.layers.size() == 1 && flashing.overlay.layers.get(0).alpha == 64, "press wash");
        tree.animators.get(tree.animators.size()-1).finish();
        check(flashing.overlay.layers.isEmpty(), "press wash cleared");

        android.graphics.Path path = parseSvgPath("M1-2 3,4 Q.5 6 7 8 C1 2 3 4 5 6 Z M0 0");
        check(path.ops.equals(List.of("M 1.0 -2.0", "L 3.0 4.0", "Q 0.5 6.0 7.0 8.0", "C 1.0 2.0 3.0 4.0 5.0 6.0", "Z", "M 0.0 0.0")), "svg path");
        check(parseSvgPath("M1 2 L3").ops.equals(List.of("M 1.0 2.0")), "incomplete svg path");
    }
`+strings.Join(sections, "\n")+"\n}")
}

func TestAndroidViewTreeHostCallbacksRequireCurrentFrame(t *testing.T) {
	t.Parallel()
	source := readAndroidSource(t, "GofastrActivity.java")
	callbacks := androidJavaSection(t, source, "                viewTree.bind(screen,", "            } else if(viewTree!=null)")
	canAct := androidJavaSection(t, source, "    private boolean canAct(Frame f)", "    private void action(")
	queue := androidJavaSection(t, source, "    private static final int MAX_QUEUED_VIEW_ACTIONS", "    private boolean tryRefreshView(")
	settlement := androidJavaSection(t, source, "        if(orientationReceipt ||", "    private void applyMutation(")
	handleError := androidJavaSection(t, source, "    private boolean error(JSONObject reply,Frame f)", "    private static final int MAX_QUEUED_VIEW_ACTIONS")
	runAndroidJavaFixture(t, "ViewTreeFrames", `import java.util.*; import java.util.function.*;
class ViewTreeFrames {
    static class JSONObject extends HashMap<String, Object> {
        boolean has(String n) { return containsKey(n); }
        JSONObject optJSONObject(String n) { return get(n) instanceof JSONObject ? (JSONObject) get(n) : null; }
        String optString(String n) { return optString(n, ""); }
        String optString(String n, String fb) { return get(n) instanceof String ? (String) get(n) : fb; }
        long optLong(String n) { return get(n) instanceof Number ? ((Number) get(n)).longValue() : 0; }
    }
    static class Log { static void w(String t, String m) {} }
    static class Services { boolean busy() { return false; } }
    static class Component { Object view() { return this; } }
    static class ComponentSlot { final Component component = new Component(); }
    static class ViewTree { Object dispatching; final List<Object> undone = new ArrayList<>(); Object dispatchedPlacement() { return dispatching; } void placementRejected(Object p) { undone.add(p); } Object dispatchedTextInput() { return null; } void textInputQueued(Object t) {} void textInputAccepted(Object t) {} void textInputRejected(Object t) {} BiConsumer<String, Map<String,String>> action; Consumer<String> destination; void bind(Object s, BiConsumer<String, Map<String,String>> a, Consumer<String> d, Function<String,Object> c) { action = a; destination = d; } }
    Frame current; Object presentation; final Services services = new Services();
    boolean foreground = true, destroyed, navigationPending; long foregroundGeneration; int refreshes;
    final List<String> events = new ArrayList<>(); final List<Map<String, String>> sentValues = new ArrayList<>();
    void action(Frame f, String n, Map<String,String> v, Runnable r) { action(f, n, v, null, r); }
    void action(Frame f, String n, Map<String,String> v, Runnable a, Runnable r) { if (canAct(f)) { events.add(n); sentValues.add(v); } }
    void navigate(String d) { events.add(d); } void refresh(Frame f) { refreshes++; }
    void failure(String m, Exception c) { throw new AssertionError(m, c); }
`+canAct+queue+handleError+`
    void settle(Frame f, JSONObject response) { f.busy = false; boolean orientationReceipt = false; JSONObject nav = response.optJSONObject("navigation"); `+settlement+`
    class Frame {
        final JSONObject screen = new JSONObject(); final ViewTree viewTree = new ViewTree(); ViewTree composerHeaderTree;
        final Map<String,ComponentSlot> components = new HashMap<>(); final ArrayDeque<QueuedViewAction> queuedViewActions = new ArrayDeque<>();
        JSONObject lastError, fieldErrors; long revision; String instance = "instance"; boolean busy, uncertain, retired;
        Frame() { screen.put("view", true); } void status(String m) {} void showFieldErrors(String m, JSONObject e) { fieldErrors = e; }
        void bind() { `+callbacks+` }
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        ViewTreeFrames host = new ViewTreeFrames(); Frame visible = host.new Frame(), hidden = host.new Frame();
        host.current = visible; visible.bind(); hidden.bind();
        visible.viewTree.action.accept("active", Map.of()); hidden.viewTree.action.accept("hidden", Map.of());
        visible.viewTree.destination.accept("/active"); hidden.viewTree.destination.accept("/hidden");
        check(host.events.equals(List.of("active", "/active")), "escaped frame: " + host.events);

        visible.busy = true; Map<String, String> vals = new HashMap<>(Map.of("slot", "first"));
        visible.viewTree.action.accept("first", vals); vals.put("slot", "updated"); visible.viewTree.action.accept("second", vals);
        for (int i = 2; i <= MAX_QUEUED_VIEW_ACTIONS; i++) visible.viewTree.action.accept("tap-" + i, Map.of());
        check(visible.queuedViewActions.size() == MAX_QUEUED_VIEW_ACTIONS && host.events.size() == 2, "queue cap");
        host.settle(visible, new JSONObject()); check(visible.queuedViewActions.size() == MAX_QUEUED_VIEW_ACTIONS - 1, "drain 1");
        host.settle(visible, new JSONObject()); check(host.refreshes == 0 && host.events.subList(2, 4).equals(List.of("first", "second")) && "first".equals(host.sentValues.get(1).get("slot")), "order/copy");

        host.foregroundGeneration++; check(!host.drainQueuedViewAction(visible) && visible.queuedViewActions.isEmpty(), "old gen");
        visible.busy = true; visible.viewTree.action.accept("old-screen", Map.of()); host.current = hidden; visible.busy = false;
        check(!host.drainQueuedViewAction(visible) && visible.queuedViewActions.isEmpty(), "navigation");
        host.current = visible; visible.busy = true; visible.viewTree.action.accept("old-instance", Map.of()); visible.instance = "replacement"; visible.busy = false;
        check(!host.drainQueuedViewAction(visible) && visible.queuedViewActions.isEmpty(), "replacement instance");
        host.foreground = false; visible.busy = true; visible.viewTree.action.accept("background", Map.of()); check(visible.queuedViewActions.isEmpty(), "background");
        host.foreground = true; visible.screen.put("form", new JSONObject()); visible.viewTree.action.accept("form", Map.of()); check(visible.queuedViewActions.isEmpty(), "form"); visible.screen.remove("form");

        // A drop queued behind the action in flight has moved its node already; it names the placement to undo.
        Object early = new Object(); visible.viewTree.dispatching = early;
        visible.viewTree.action.accept("before-error", Map.of()); check(visible.queuedViewActions.size() == 1, "queued before error");
        visible.viewTree.dispatching = null;
        JSONObject rejected = new JSONObject(), err = new JSONObject(), fields = new JSONObject();
        fields.put("date", "Choose a date"); err.put("fields", fields); rejected.put("error", err);
        check(host.error(rejected, visible) && visible.queuedViewActions.isEmpty() && visible.fieldErrors == fields, "error clears queue");
        check(visible.viewTree.undone.equals(List.of(early)), "a failed action undoes the drop queued behind it: " + visible.viewTree.undone.size());
        visible.fieldErrors = null; rejected.put("revision", 7L); visible.revision = 8;
        check(host.error(rejected, visible) && visible.fieldErrors == null, "stale revision error");
        visible.revision = 7; check(host.error(rejected, visible) && visible.fieldErrors == fields, "current revision error");
        int sent = host.events.size(); host.settle(visible, new JSONObject()); check(host.events.size() == sent && host.refreshes == 1, "settle after error");
        for (String kind : List.of("share", "navigation")) {
            visible.busy = true; visible.viewTree.action.accept("before-" + kind, Map.of());
            JSONObject resp = new JSONObject(); resp.put(kind, new JSONObject()); host.settle(visible, resp);
            check(visible.queuedViewActions.isEmpty() && host.events.size() == sent, kind + " clears queue");
        }
        // A reply that takes the screen elsewhere discards the queue: a drop in it goes back.
        for (String kind : List.of("navigation", "service", "share", "files", "presentation", "screen")) {
            Object dropped = new Object(); visible.viewTree.undone.clear(); visible.busy = true;
            visible.viewTree.dispatching = dropped; visible.viewTree.action.accept("drop-before-" + kind, Map.of()); visible.viewTree.dispatching = null;
            check(visible.queuedViewActions.size() == 1 && visible.viewTree.undone.isEmpty(), "a drop queued before " + kind);
            JSONObject resp = new JSONObject(); resp.put(kind, new JSONObject()); host.settle(visible, resp);
            check(visible.queuedViewActions.isEmpty() && visible.viewTree.undone.equals(List.of(dropped)) && host.events.size() == sent, "a reply with " + kind + " undoes the queued drop");
        }
    }
}`)
}

func TestAndroidHapticsAdapterRequestAndVisibility(t *testing.T) {
	t.Parallel()
	body, err := fs.ReadFile(haptics.Definition().Assets, "GofastrHaptics.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	sections := []string{
		androidJavaSection(t, source, "    private static final Set<String> KEYS", "    public GofastrHaptics()"),
		androidJavaSection(t, source, "    static final class Request", "    private static boolean play("),
		androidJavaSection(t, source, "    private static boolean play(", "    static int feedbackConstant("),
	}
	runAndroidJavaFixture(t, "HapticsFixture", `import java.util.*;
class HapticsFixture {
    static class JSONObject extends HashMap<String,Object> { Object opt(String k){return get(k);} Iterator<String> keys(){return keySet().iterator();} boolean has(String k){return containsKey(k);} boolean isNull(String k){return get(k)==null;} }
    static class Window { final View decor = new View(); View getDecorView() { return decor; } }
    static class Activity { final Window window = new Window(); boolean isFinishing(){return false;} boolean isDestroyed(){return false;} Window getWindow(){return window;} }
    static class View { boolean attached = true, shown = true; int feedbackCalls; boolean isAttachedToWindow(){return attached;} boolean isShown(){return shown;} boolean performHapticFeedback(int s){feedbackCalls++; return true;} }
    static Boolean vibrate(Activity a, Request r) { return null; }
    static int feedbackConstant(String s) { return 1; }
    public static void main(String[] args) {
        JSONObject j = new JSONObject(); j.put("style", "light");
        for (double x : new double[]{-0.01, 1.01, Double.NaN}) {
            j.put("intensity", x);
            try { Request.parse(j); throw new AssertionError("accepted " + x); } catch (IllegalArgumentException ok) {}
        }
        j.put("intensity", 0.6); Request p = Request.parse(j);
        if (p.intensity != 0.6) throw new AssertionError("intensity lost");
        Activity a = new Activity(); View v = a.window.decor;
        v.shown = false; if (play(a, p)) throw new AssertionError("hidden played");
        v.shown = true; v.attached = false; if (play(a, p)) throw new AssertionError("detached played");
        v.attached = true; if (!play(a, p) || v.feedbackCalls != 1) throw new AssertionError("visible did not play once");
    }
`+strings.Join(sections, "\n")+"\n}")
}

func TestAndroidViewTreePatchAndMotionMath(t *testing.T) {
	t.Parallel()
	pure := androidJavaSection(t, readAndroidSource(t, "ViewTree.java"), "    static double applyRubberBand(", "\n}")
	beforeBtn := nativeui.ButtonNode("Old", "old-act", map[string]string{"item": "1"}).WithID("btn")
	beforeBtn.AccessibilityLabel = "Old button"
	before := nativeui.VStack(8, nativeui.TextNode("DropZero", nil).WithID("drop0"), nativeui.TextNode("40", nil).WithID("a"),
		nativeui.SwitchNode("Mute", true, "toggle", map[string]string{"k": "v1"}).WithID("c"), beforeBtn).WithID("root")
	afterBtn := nativeui.ButtonNode("New", "new-act", map[string]string{"item": "2"}).WithID("btn")
	afterBtn.AccessibilityLabel = "New button"
	after := nativeui.VStack(8, nativeui.TextNode("InsZero", nil).WithID("ins0"),
		nativeui.SwitchNode("Mute", false, "toggle2", map[string]string{"k": "v2"}).WithID("c"),
		nativeui.TextNode("39", nil).WithID("a"), afterBtn, nativeui.VectorNode("M0 0", "#FFFFFF", 24, 0).WithID("v")).WithID("root")
	patch, changed := nativeui.DiffView(&before, &after)
	if !changed || patch == nil {
		t.Fatalf("expected Go DiffView patch")
	}
	runAndroidJavaFixture(t, "ViewPatchMotionFixture", `import java.util.*;
class ViewPatchMotionFixture {
`+androidJSONFixtureStubs+`    public static void main(String[] args) {
        check(applyRubberBand(-200, -100, 0, false) == -100, "clamp");
        double rb = applyRubberBand(-220, -100, 0, true); check(rb < -100 && rb > -172, "rubber band: " + rb);
        check(Math.abs(evaluateMotionBinding(0.5, 0, 1, 1.0, 0.4, true) - 0.7) < 1e-6, "binding interp");
        check(Math.abs(evaluateMotionBinding(2.0, 0, 1, 1.0, 0.4, true) - 0.4) < 1e-6, "binding clamp");
        check(chooseMotionSnapIndex(-90, 0, new double[][]{{0, 0}, {-120, 0}}) == 1, "snap selection");
        JSONObject base = new JSONObject(`+strconv.Quote(string(mustMarshalJSON(t, before)))+`);
        JSONObject next = applyPatchToNode(base, new JSONObject(`+strconv.Quote(string(mustMarshalJSON(t, patch)))+`));
        check(next != null, "patch null");
        JSONArray kids = next.optJSONArray("children"); check(kids != null && kids.length() == 5, "child count");
        check("ins0".equals(kids.optJSONObject(0).optString("id", "")) && "InsZero".equals(kids.optJSONObject(0).optString("text", "")), "insert0");
        check("c".equals(kids.optJSONObject(1).optString("id", "")) && !kids.optJSONObject(1).optBoolean("checked", false) && "toggle2".equals(kids.optJSONObject(1).optString("action", "")), "switch");
        check("a".equals(kids.optJSONObject(2).optString("id", "")) && "39".equals(kids.optJSONObject(2).optString("text", "")), "text");
        JSONObject btn = kids.optJSONObject(3);
        check("btn".equals(btn.optString("id", "")) && "New".equals(btn.optString("label", "")) && "new-act".equals(btn.optString("action", ""))
            && "2".equals(btn.optJSONObject("values").optString("item", "")) && "New button".equals(btn.optString("accessibilityLabel", "")), "btn: " + btn);
        check("v".equals(kids.optJSONObject(4).optString("id", "")) && "M0 0".equals(kids.optJSONObject(4).optString("pathData", "")), "vector");
        check(applyPatchToNode(base, new JSONObject("{\"ops\":[{\"op\":\"set-text\",\"path\":[9],\"text\":\"oops\"}]}")) == null, "out-of-range");
    }
`+pure+"\n}")
}

func TestAndroidViewTreeSwipeAndTapMultiply(t *testing.T) {
	t.Parallel()
	source := readAndroidSource(t, "ViewTree.java")
	sections := []string{
		androidJavaSection(t, source, "    private static final class ActiveHold", "    private static final class MountedOneShotAnim"),
		androidJavaSection(t, source, "    private static final class DropEntry {", "    ViewTree(Context context) {"),
		strings.Replace(androidJavaSection(t, source, "    ViewTree(Context context) {", "    View view() {"), "ViewTree(Context context)", "ViewSwipeDragFixture(Context context)", 1),
		androidJavaSection(t, source, "    /** Monotonic millisecond clock", "    private View buildBadge("),
		androidJavaSection(t, source, "    private void attachDragGesture(View view, JSONObject drag) {", "    /** Hit-tests enabled drop targets"),
		androidJavaSection(t, source, "    /** Routes extra finger touchdowns anywhere on the view tree", "    /** Only plain FrameLayouts"),
		androidJavaSection(t, source, "    /** Movement in dp that cancels a pending hold-to-drag", "    private void removeDragOverlayViews() {"),
	}
	runAndroidJavaFixture(t, "ViewSwipeDragFixture", `import java.util.*; import java.util.function.*;
class ViewSwipeDragFixture {
`+androidJSONFixtureStubs+androidViewTreeMotionStub+`    static class ColorDrawable { ColorDrawable(int c) {} void setBounds(int l, int t, int r, int b) {} }
    static class Overlay { final List<Object> layers = new ArrayList<>(); void add(Object d) { layers.add(d); } void remove(Object d) { layers.remove(d); } }
    static class android {
        static class os { static class SystemClock { static long offset = 0L; static long uptimeMillis() { return System.nanoTime() / 1_000_000L + offset; } } }
        static class view { interface ViewParent { void requestDisallowInterceptTouchEvent(boolean d); } }
    }
    static class Context {} static class GofastrActivity { static void identify(View v, String id) {} }
    static final String VIEW_ID = "native.view.root";
    static class View {
        interface OnTouchListener { boolean onTouch(View v, MotionEvent ev); }
        OnTouchListener touch; Consumer<View> click; Predicate<View> longClick;
        final Overlay overlay = new Overlay(); boolean enabled = true; float rotation = 0f, alpha = 1f, scaleX = 1f, scaleY = 1f;
        int left, top, width = 200, height = 200, haptics = 0;
        // ViewGroup.removeView cancels the touch of the child it takes out (cancelTouchTarget), before it returns.
        boolean touching; void takenOutOfParent() { if (touching) { touching = false; touch.onTouch(this, MotionEvent.single(MotionEvent.ACTION_CANCEL, 0L, 0, 0)); } }
        final List<Runnable> posted = new ArrayList<>(); final List<Long> postedDelays = new ArrayList<>();
        final ViewPropertyAnimator animator = new ViewPropertyAnimator(this);
        boolean isEnabled() { return enabled; } void setClickable(boolean v) {} void setLongClickable(boolean v) {}
        void setOnTouchListener(OnTouchListener l) { touch = l; } void setOnClickListener(Consumer<View> l) { click = l; } void setOnLongClickListener(Predicate<View> l) { longClick = l; }
        android.view.ViewParent getParent() { return null; } int getWidth() { return width; } int getHeight() { return height; } float getRotation() { return rotation; }
        void getLocationOnScreen(int[] o) { o[0] = left; o[1] = top; } Overlay getOverlay() { return overlay; }
        boolean performHapticFeedback(int f) { haptics++; return true; }
        boolean postDelayed(Runnable r, long ms) { posted.add(r); postedDelays.add(ms); return true; }
        boolean removeCallbacks(Runnable r) { int i = posted.indexOf(r); if (i >= 0) { posted.remove(i); postedDelays.remove(i); } return true; }
        void runPosted() { List<Runnable> d = new ArrayList<>(posted); posted.clear(); postedDelays.clear(); for (Runnable r : d) r.run(); }
        float getAlpha() { return alpha; } float getScaleX() { return scaleX; } float getScaleY() { return scaleY; }
        void setAlpha(float a) { alpha = a; } void setScaleX(float x) { scaleX = x; } void setScaleY(float y) { scaleY = y; }
        ViewPropertyAnimator animate() { return animator; }
    }
    static class ViewPropertyAnimator {
        final View v; float fromA, fromX, fromY, toA, toX, toY; long duration; Runnable endAction; boolean running;
        ViewPropertyAnimator(View v) { this.v = v; }
        ViewPropertyAnimator alpha(float a) { toA = a; return this; } ViewPropertyAnimator scaleX(float x) { toX = x; return this; }
        ViewPropertyAnimator scaleY(float y) { toY = y; return this; } ViewPropertyAnimator setDuration(long d) { duration = d; return this; }
        ViewPropertyAnimator withEndAction(Runnable r) { endAction = r; return this; }
        void start() { fromA = v.alpha; fromX = v.scaleX; fromY = v.scaleY; running = true; }
        void cancel() { running = false; endAction = null; }
        void step(float t) { v.alpha = fromA + (toA - fromA) * t; v.scaleX = fromX + (toX - fromX) * t; v.scaleY = fromY + (toY - fromY) * t; }
        void finish() { if (!running) return; step(1f); running = false; Runnable r = endAction; endAction = null; if (r != null) r.run(); }
    }
    static class FrameLayout extends View {
        int superDispatches, cancelDispatches; boolean superResult;
        FrameLayout(Context c) {}
        boolean dispatchTouchEvent(MotionEvent e) { superDispatches++; if (e.getActionMasked() == MotionEvent.ACTION_CANCEL) cancelDispatches++; return superResult; }
    }
    static class Button extends View {}
    static class MountedNode { boolean actionsDisabled; View view; }
    final Context context; final FrameLayout root; ActiveHold activeHold; ActiveDrag activeDrag;
    final List<DropEntry> dropZones = new ArrayList<>(); final List<SwipeEntry> swipeEntries = new ArrayList<>();
    final Map<Integer, float[]> swipePointers = new HashMap<>(); final Map<String, MountedNode> mountedById = new HashMap<>();
    final List<String> actions = new ArrayList<>(), flashes = new ArrayList<>(); final List<Map<String, String>> actionValues = new ArrayList<>();
    int swipeMaxPointers, overlayUpdates, overlayHides, lastOverlayCount;
    boolean swipeFiredForStream, dragActive, scrubActive, holdHadFired; long lastDragEndMs, lastScrubEndMs, lastSwipeEndMs;
    BiConsumer<String, Map<String, String>> onAction = (a, v) -> { actions.add(a); actionValues.add(v); };
    float dpFloat(double v) { return (float) v; } static int parseHexColor(String h, int fb) { return fb; } static String spokenName(String v) { return v == null ? "" : v.trim(); }
    static Map<String, String> decodeValues(JSONObject o) { Map<String, String> r = new HashMap<>(); if (o != null) o.map.forEach((k, v) -> r.put(k, String.valueOf(v))); return r; }
    boolean cancelActiveHold(boolean r) { boolean f = holdHadFired; holdHadFired = false; return f; }
    void showPressFlash(View v, String h) { flashes.add(h); }
    boolean fireAction(JSONObject a) { if (a == null) return false; String act = a.optString("action", ""); if (!act.isEmpty() && onAction != null) { onAction.accept(act, decodeValues(a.optJSONObject("values"))); return true; } return false; }
    boolean viewScreenRect(View v, float[] o) { o[0]=v.left; o[1]=v.top; o[2]=v.left+v.width; o[3]=v.top+v.height; return true; }
    float totalViewRotationDeg(View v) { return v.rotation; }
    DropEntry findDropZone(float rx, float ry, String ex) { for (DropEntry e : dropZones) if (!e.disabled && (ex.isEmpty() || !ex.equals(e.id)) && rx >= e.view.left && rx <= e.view.left + e.view.width && ry >= e.view.top && ry <= e.view.top + e.view.height) return e; return null; }
    boolean puck;
    void updateDragOverlay(float rx, float ry, String l, String t, int c, boolean tm, boolean sw, boolean rm, String b) { overlayUpdates++; lastOverlayCount = c; puck = true; }
    void removeDragOverlayViews() { overlayHides++; puck = false; }
    // The board side of a drag is exercised by TestAndroidViewTreeBoardMoves; plain targets leave the drop to dispatchDrop.
    int boardBegins, boardTracks, boardEnds; Runnable boardRetrack;
    void boardBegin(JSONObject drag, Runnable retrack) { boardBegins++; boardRetrack = retrack; }
    // As in the board section: a new width under the finger cancels the drag from inside boardTrack.
    boolean newWidth; void cancelDrag() { ActiveDrag d = activeDrag; if (d != null && d.onCancel != null) d.onCancel.run(); boardEnd(); }
    void boardTrack(View v, DropEntry hit, float x, float y) { boardTracks++; if (newWidth) { newWidth = false; cancelDrag(); } }
    // As in the board section: the card of the last drop goes back to its place, out of its parent and in again.
    View placedCard; void settlePlacement() { View card = placedCard; placedCard = null; if (card != null) card.takenOutOfParent(); }
    boolean boardDrop(View v, DropEntry t, String p, boolean rm, float x, float y) { return false; } void boardEnd() { boardEnds++; boardRetrack = null; }
    static boolean s(View v, int a, long t, float x, float y) { v.touching = a != MotionEvent.ACTION_UP && a != MotionEvent.ACTION_CANCEL; return v.touch.onTouch(v, MotionEvent.single(a, t, x, y)); }
    static MotionEvent p2(int a, int idx, long t, float x0, float x1, float y0, float y1) { return new MotionEvent(a, idx, t, new int[]{0, 1}, new float[]{x0, x1}, new float[]{y0, y1}); }
    static void dragFingerTap(View v, int fingers, long t, long heldMs) {
        s(v, MotionEvent.ACTION_DOWN, t, 50, 50);
        for (int n = 2; n <= fingers; n++) { int[] ids = new int[n]; float[] xs = new float[n], ys = new float[n]; for (int i = 0; i < n; i++) { ids[i]=i; xs[i]=50+10*i; ys[i]=50; } v.touch.onTouch(v, new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, n-1, t+n, ids, xs, ys)); }
        android.os.SystemClock.offset += heldMs;
        for (int n = fingers; n >= 2; n--) { int[] ids = new int[n]; float[] xs = new float[n], ys = new float[n]; for (int i = 0; i < n; i++) { ids[i]=i; xs[i]=50+10*i; ys[i]=50; } v.touch.onTouch(v, new MotionEvent(MotionEvent.ACTION_POINTER_UP, n-1, t+10+n, ids, xs, ys)); }
        s(v, MotionEvent.ACTION_UP, t+20, 50, 50);
    }
    public static void main(String[] args) {
        ViewSwipeDragFixture f = new ViewSwipeDragFixture(new Context());
        check(matchesSwipeDirection("up", 5, -40, 36) && !matchesSwipeDirection("up", 5, 40, 36) && !matchesSwipeDirection("up", 60, -40, 36), "up");
        check(matchesSwipeDirection("down", 0, 50, 36) && matchesSwipeDirection("left", -45, 5, 36) && matchesSwipeDirection("right", 45, 5, 36), "dir");
        check(matchesSwipeDirection("horizontal", -45, 10, 36) && matchesSwipeDirection("vertical", 10, -45, 36) && matchesSwipeDirection("any", 30, 30, 36) && !matchesSwipeDirection("any", 10, 10, 36), "axis");

        View swipeOnly = new View(); MountedNode swipeOnlyM = new MountedNode();
        f.swipeEntries.add(new SwipeEntry(swipeOnlyM, swipeOnly, new JSONObject("{\"action\":\"next_card\",\"direction\":\"left\",\"touches\":1}"), false));
        check(f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 1, 150, 100)) && f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_MOVE, 2, 90, 100)) && f.root.cancelDispatches == 1, "swipe-only");
        f.lastSwipeEndMs = 0L; f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_MOVE, 3, 40, 100)); f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 4, 40, 100));
        check(f.actions.equals(List.of("next_card")), "swipe once: " + f.actions);
        check(!f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 5, 300, 300)), "outside swipe"); f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 6, 300, 300));

        f.actions.clear(); f.actionValues.clear(); f.lastSwipeEndMs = 0L; f.swipeEntries.clear();
        f.swipeEntries.add(new SwipeEntry(swipeOnlyM, swipeOnly, new JSONObject("{\"action\":\"nope\",\"direction\":\"left\",\"touches\":1}"), true));
        check(!f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 7, 150, 100)), "disabled swipe");
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_MOVE, 8, 80, 100)); f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 9, 80, 100));
        check(f.actions.isEmpty(), "disabled swipe quiet");
        swipeOnlyM.actionsDisabled = true; f.swipeEntries.clear();
        f.swipeEntries.add(new SwipeEntry(swipeOnlyM, swipeOnly, new JSONObject("{\"action\":\"nope2\",\"direction\":\"left\",\"touches\":1}"), false));
        check(!f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 10, 150, 100)), "actionsDisabled swipe");
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_MOVE, 11, 80, 100)); f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 12, 80, 100));
        check(f.actions.isEmpty(), "actionsDisabled quiet"); swipeOnlyM.actionsDisabled = false;

        f.swipeEntries.clear(); View card = new View(); card.rotation = 180f; MountedNode cardM = new MountedNode();
        f.swipeEntries.add(new SwipeEntry(cardM, card, new JSONObject("{\"action\":\"toggle_drawer\",\"direction\":\"up\",\"touches\":2,\"haptic\":\"light\",\"values\":{\"seat\":\"p1\"}}"), false));
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 13, 80, 50)); f.root.dispatchTouchEvent(p2(MotionEvent.ACTION_POINTER_DOWN, 1, 14, 80, 260, 50, 50));
        f.root.dispatchTouchEvent(p2(MotionEvent.ACTION_MOVE, 0, 15, 80, 260, 120, 120)); f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 16, 80, 120));
        check(f.actions.isEmpty(), "finger outside");
        for (int m = 0; m < 3; m++) {
            f.dragActive = m == 0; f.scrubActive = m == 1; f.lastSwipeEndMs = m == 2 ? f.monotonicMs() + 60000 : 0L;
            f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 20+m*10, 80, 50)); f.root.dispatchTouchEvent(p2(MotionEvent.ACTION_POINTER_DOWN, 1, 21+m*10, 80, 120, 50, 50));
            f.root.dispatchTouchEvent(p2(MotionEvent.ACTION_MOVE, 0, 22+m*10, 80, 120, 120, 120)); f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 23+m*10, 80, 120));
            check(f.actions.isEmpty(), "busy guard " + m);
        }
        f.dragActive = f.scrubActive = false; f.lastSwipeEndMs = 0L;
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_DOWN, 60, 80, 50)); f.root.dispatchTouchEvent(p2(MotionEvent.ACTION_POINTER_DOWN, 1, 61, 80, 120, 50, 50));
        f.root.dispatchTouchEvent(p2(MotionEvent.ACTION_MOVE, 0, 62, 80, 120, 110, 110));
        check(f.actions.equals(List.of("toggle_drawer")) && "p1".equals(f.actionValues.get(0).get("seat")) && card.haptics == 1, "rotated 2-finger swipe");
        f.root.dispatchTouchEvent(MotionEvent.single(MotionEvent.ACTION_UP, 63, 80, 110)); check(f.isGestureActiveOrCoolingDown(), "swipe cooldown");

        f.actions.clear(); f.actionValues.clear(); f.lastSwipeEndMs = 0L;
        View t1 = new View(), t2 = new View(); t1.width = t1.height = t2.width = t2.height = 100; t2.left = 120;
        f.dropZones.add(new DropEntry("p1", t1, new JSONObject("{\"action\":\"drop_roll\",\"banner\":\"Roll P1\"}"), false, "P1"));
        f.dropZones.add(new DropEntry("p2", t2, new JSONObject("{\"action\":\"drop_roll\",\"banner\":\"Roll P2\"}"), false, "P2"));
        View coin = new View(); f.attachDragGesture(coin, new JSONObject("{\"payload\":\"coin\",\"tapMultiply\":true,\"swirlMax\":3,\"previewLabel\":\"COIN\"}"), new JSONObject("{\"action\":\"quick_coin\"}"), null);
        coin.enabled = false; check(!s(coin, MotionEvent.ACTION_DOWN, 70, 50, 50), "disabled drag"); coin.enabled = true;
        f.scrubActive = true; s(coin, MotionEvent.ACTION_DOWN, 71, 50, 50); s(coin, MotionEvent.ACTION_MOVE, 72, 50, 80); check(!f.dragActive, "scrub blocks drag"); f.scrubActive = false;
        f.lastSwipeEndMs = f.monotonicMs() + 60000; s(coin, MotionEvent.ACTION_DOWN, 73, 50, 50); s(coin, MotionEvent.ACTION_UP, 74, 51, 51); coin.click.accept(coin);
        check(f.actions.isEmpty(), "cooldown suppresses drag+tap"); f.lastSwipeEndMs = 0L;
        s(coin, MotionEvent.ACTION_DOWN, 80, 50, 50); check(!f.dragActive, "no immediate drag");
        s(coin, MotionEvent.ACTION_UP, 81, 52, 52); check(f.actions.equals(List.of("quick_coin")), "quick tap");

        f.actions.clear(); f.actionValues.clear();
        s(coin, MotionEvent.ACTION_DOWN, 90, 50, 50); s(coin, MotionEvent.ACTION_MOVE, 91, 50, 80); check(f.dragActive && f.activeDrag != null, "drag started");
        MotionEvent e2 = p2(MotionEvent.ACTION_POINTER_DOWN, 1, 92, 50, 180, 80, 180); coin.touch.onTouch(coin, e2); check(f.handleDragPointerEvent(e2), "TapMultiply view+root");
        f.dragActive = false; check(!f.handleDragPointerEvent(p2(MotionEvent.ACTION_POINTER_DOWN, 1, 93, 50, 180, 80, 180)), "inactive drag"); f.dragActive = true;
        MotionEvent e3 = new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 95, new int[]{0, 2}, new float[]{50, 190}, new float[]{80, 190});
        f.handleDragPointerEvent(e3); coin.touch.onTouch(coin, e3);
        f.handleDragPointerEvent(new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, 96, new int[]{0, 3}, new float[]{50, 190}, new float[]{80, 190}));
        s(coin, MotionEvent.ACTION_MOVE, 97, 150, 50); f.lastDragEndMs = 0L; s(coin, MotionEvent.ACTION_UP, 98, 150, 50);
        check(!f.dragActive && f.activeDrag == null && f.overlayHides == 1 && f.lastDragEndMs > 0 && f.isGestureActiveOrCoolingDown(), "drag end");
        s(coin, MotionEvent.ACTION_DOWN, 99, 50, 50); s(coin, MotionEvent.ACTION_UP, 100, 51, 51);
        check(f.actions.equals(List.of("drop_roll")) && "3".equals(f.actionValues.get(0).get("count")) && "p2".equals(f.actionValues.get(0).get("dropTarget")) && "coin".equals(f.actionValues.get(0).get("dragPayload")), "TapMultiply drop");

        f.actions.clear(); f.actionValues.clear(); f.lastDragEndMs = 0L; View big = new View();
        f.attachDragGesture(big, new JSONObject("{\"payload\":\"d6\",\"tapMultiply\":true,\"swirlMax\":150}"), null, null);
        s(big, MotionEvent.ACTION_DOWN, 200, 50, 50);
        for (int i = 0; i < 110; i++) f.handleDragPointerEvent(p2(MotionEvent.ACTION_POINTER_DOWN, 1, 201+i, 50, 180, 50, 180));
        s(big, MotionEvent.ACTION_UP, 400, 50, 50); check("99".equals(f.actionValues.get(0).get("count")), "swirlMax 99 clamp");

        f.actions.clear(); f.actionValues.clear(); f.lastDragEndMs = 0L; f.dragActive = false; f.activeDrag = null;
        View tile = new View();
        f.attachDragGesture(tile, new JSONObject("{\"payload\":\"tile\",\"tapMultiply\":true}"), new JSONObject("{\"action\":\"tile_tap\"}"), null, new JSONObject("{\"action\":\"tile_multi\",\"values\":{\"delta\":\"-1\"},\"flashHex\":\"#FFFFFF40\"}"));
        dragFingerTap(tile, 2, 500, 0);
        check(f.actions.equals(List.of("tile_multi")) && "-1".equals(f.actionValues.get(0).get("delta")) && !f.dragActive && f.activeDrag == null && f.flashes.equals(List.of("#FFFFFF40")) && tile.haptics == 1, "draggable multi-tap");
        f.actions.clear(); s(tile, MotionEvent.ACTION_DOWN, 520, 50, 50); s(tile, MotionEvent.ACTION_UP, 521, 51, 51); check(f.actions.equals(List.of("tile_tap")), "tile 1-finger");
        f.actions.clear(); dragFingerTap(tile, 2, 530, 500); check(f.actions.isEmpty(), "500ms drag multi");
        s(tile, MotionEvent.ACTION_DOWN, 560, 50, 50); tile.touch.onTouch(tile, p2(MotionEvent.ACTION_POINTER_DOWN, 1, 561, 50, 60, 50, 50)); tile.touch.onTouch(tile, p2(MotionEvent.ACTION_MOVE, 0, 562, 50, 60, 50, 90)); tile.touch.onTouch(tile, p2(MotionEvent.ACTION_POINTER_UP, 1, 563, 50, 60, 50, 90)); s(tile, MotionEvent.ACTION_UP, 564, 50, 50);
        check(f.actions.isEmpty() && !f.dragActive, "2nd finger moved");
        s(tile, MotionEvent.ACTION_DOWN, 565, 50, 50); tile.touch.onTouch(tile, p2(MotionEvent.ACTION_POINTER_DOWN, 1, 566, 50, 60, 50, 50)); tile.touch.onTouch(tile, p2(MotionEvent.ACTION_MOVE, 0, 567, 50, 60, 90, 50)); tile.touch.onTouch(tile, p2(MotionEvent.ACTION_POINTER_UP, 1, 568, 50, 60, 90, 50)); s(tile, MotionEvent.ACTION_UP, 569, 50, 90);
        check(f.actions.isEmpty() && !f.dragActive, "1st finger past slop");
        s(tile, MotionEvent.ACTION_DOWN, 565, 50, 50); tile.touch.onTouch(tile, p2(MotionEvent.ACTION_POINTER_DOWN, 1, 566, 50, 60, 50, 50)); tile.touch.onTouch(tile, p2(MotionEvent.ACTION_MOVE, 0, 567, 50, 60, 70, 50)); tile.touch.onTouch(tile, p2(MotionEvent.ACTION_POINTER_UP, 1, 568, 50, 60, 70, 50)); s(tile, MotionEvent.ACTION_UP, 569, 50, 70);
        check(f.actions.equals(List.of("tile_multi")) && !f.dragActive, "1st finger within slop");
        f.actions.clear(); f.actionValues.clear(); f.lastDragEndMs = 0L;
        f.lastSwipeEndMs = f.monotonicMs() + 60000; s(tile, MotionEvent.ACTION_DOWN, 575, 50, 50); tile.touch.onTouch(tile, p2(MotionEvent.ACTION_POINTER_DOWN, 1, 576, 50, 60, 50, 50)); f.lastSwipeEndMs = 0L; tile.touch.onTouch(tile, p2(MotionEvent.ACTION_POINTER_UP, 1, 577, 50, 60, 50, 50)); s(tile, MotionEvent.ACTION_UP, 578, 50, 50);
        check(!f.actions.contains("tile_multi") && !f.dragActive, "2nd finger during cooldown");
        f.actions.clear(); f.actionValues.clear(); f.lastDragEndMs = f.lastSwipeEndMs = 0L;
        s(tile, MotionEvent.ACTION_DOWN, 570, 50, 50); f.holdHadFired = true; tile.touch.onTouch(tile, p2(MotionEvent.ACTION_POINTER_DOWN, 1, 571, 50, 60, 50, 50)); s(tile, MotionEvent.ACTION_UP, 572, 50, 50); check(f.actions.isEmpty(), "after hold");
        f.lastSwipeEndMs = f.monotonicMs() + 60000; dragFingerTap(tile, 2, 580, 0); check(!f.actions.contains("tile_multi"), "cooldown drag multi"); f.lastSwipeEndMs = f.lastDragEndMs = 0L;

        f.actions.clear(); f.actionValues.clear(); s(tile, MotionEvent.ACTION_DOWN, 600, 50, 50); s(tile, MotionEvent.ACTION_MOVE, 601, 150, 50); check(f.dragActive, "drag active");
        MotionEvent extra = p2(MotionEvent.ACTION_POINTER_DOWN, 1, 602, 150, 160, 50, 50); tile.touch.onTouch(tile, extra); f.handleDragPointerEvent(extra); s(tile, MotionEvent.ACTION_UP, 603, 150, 50);
        check(f.actions.equals(List.of("drop_roll")) && "2".equals(f.actionValues.get(0).get("count")), "mid-drag pointer"); f.lastDragEndMs = 0L;

        f.actions.clear(); f.actionValues.clear(); View three = new View();
        f.attachDragGesture(three, new JSONObject("{\"payload\":\"x\"}"), null, null, new JSONObject("{\"action\":\"three\",\"touches\":3}"));
        s(three, MotionEvent.ACTION_DOWN, 700, 50, 50); check(!f.dragActive, "waits for slop"); s(three, MotionEvent.ACTION_UP, 701, 50, 50);
        dragFingerTap(three, 2, 710, 0); check(f.actions.isEmpty(), "2 on touches:3");
        dragFingerTap(three, 3, 730, 0); check(f.actions.equals(List.of("three")) && three.click != null, "3 on touches:3");
        three.click.accept(three); check(f.actions.equals(List.of("three", "three")), "click draggable multi");

        f.actions.clear(); List<Integer> innerSeen = new ArrayList<>(); boolean[] owns = new boolean[]{false}; View pan = new View();
        pan.touch = f.withMultiTap((v, ev) -> { innerSeen.add(ev.getActionMasked()); return true; }, new JSONObject("{\"action\":\"pan_multi\"}"), null, () -> owns[0]);
        dragFingerTap(pan, 2, 800, 0); check(innerSeen.equals(List.of(MotionEvent.ACTION_DOWN, MotionEvent.ACTION_CANCEL)) && f.actions.equals(List.of("pan_multi")), "withMultiTap pre-own");
        f.actions.clear(); innerSeen.clear(); s(pan, MotionEvent.ACTION_DOWN, 820, 50, 50); owns[0] = true;
        pan.touch.onTouch(pan, p2(MotionEvent.ACTION_POINTER_DOWN, 1, 821, 50, 60, 50, 50)); pan.touch.onTouch(pan, p2(MotionEvent.ACTION_POINTER_UP, 1, 822, 50, 60, 50, 50)); s(pan, MotionEvent.ACTION_UP, 823, 50, 50);
        check(innerSeen.equals(List.of(MotionEvent.ACTION_DOWN, MotionEvent.ACTION_POINTER_DOWN, MotionEvent.ACTION_POINTER_UP, MotionEvent.ACTION_UP)) && f.actions.isEmpty(), "withMultiTap owned");
        f.actions.clear(); View wide = new View();
        wide.touch = f.withMultiTap((v, ev) -> true, new JSONObject("{\"action\":\"wide_multi\"}"), new JSONObject("{\"action\":\"hold\",\"dragCancelPt\":40}"), () -> false);
        s(wide, MotionEvent.ACTION_DOWN, 900, 50, 50); wide.touch.onTouch(wide, p2(MotionEvent.ACTION_POINTER_DOWN, 1, 901, 50, 60, 50, 50)); wide.touch.onTouch(wide, p2(MotionEvent.ACTION_MOVE, 0, 902, 50, 60, 50, 80)); wide.touch.onTouch(wide, p2(MotionEvent.ACTION_POINTER_UP, 1, 903, 50, 60, 50, 80)); s(wide, MotionEvent.ACTION_UP, 904, 50, 50);
        check(f.actions.equals(List.of("wide_multi")), "hold DragCancelPt widens slop");

        f.actions.clear(); f.actionValues.clear(); f.dropZones.clear(); f.lastDragEndMs = f.lastSwipeEndMs = f.lastScrubEndMs = 0L;
        View bin = new View(); bin.left = 300; bin.width = bin.height = 100; f.dropZones.add(new DropEntry("bin", bin, new JSONObject("{\"action\":\"drop_hold\"}"), false, "Bin"));
        View art = new View(); MountedNode artM = new MountedNode(); artM.view = art; f.mountedById.put("art", artM); art.alpha = 0.5f; art.scaleX = 0.9f; art.scaleY = 0.8f;
        View held = new View(); JSONObject heldDrag = new JSONObject("{\"payload\":\"tea\",\"holdDelayMs\":200,\"extractFromId\":\"art\"}"), heldTap = new JSONObject("{\"action\":\"held_tap\"}");
        f.attachDragGesture(held, heldDrag, heldTap, null);
        s(held, MotionEvent.ACTION_DOWN, 1000, 50, 50); check(!f.dragActive && held.posted.size() == 1 && held.postedDelays.get(0) == 200L, "hold timer armed");
        Runnable liftedT = held.posted.get(0); s(held, MotionEvent.ACTION_UP, 1001, 51, 51);
        check(f.actions.equals(List.of("held_tap")) && held.posted.isEmpty(), "hold quick tap"); liftedT.run(); check(!f.dragActive, "stale timer after lift");
        f.actions.clear(); s(held, MotionEvent.ACTION_DOWN, 1010, 50, 50); s(held, MotionEvent.ACTION_MOVE, 1011, 50, 63); check(!f.dragActive && held.posted.size() == 1, "13dp kept timer");
        s(held, MotionEvent.ACTION_MOVE, 1012, 50, 65); check(held.posted.isEmpty(), "15dp cancelled"); s(held, MotionEvent.ACTION_UP, 1013, 50, 65); check(!f.dragActive && f.actions.isEmpty(), "cancelled quiet");
        s(held, MotionEvent.ACTION_DOWN, 1014, 50, 50); s(held, MotionEvent.ACTION_MOVE, 1015, 63, 50); held.runPosted(); check(f.dragActive && f.activeDrag != null, "13dp timer started");
        art.animator.finish(); s(held, MotionEvent.ACTION_CANCEL, 1016, 63, 50);
        check(!f.dragActive && f.actions.isEmpty() && art.animator.running && art.animator.toA == 0.5f && art.animator.toX == 0.9f && art.animator.toY == 0.8f, "cancel restores art");
        art.animator.finish(); check(art.alpha == 0.5f && art.scaleX == 0.9f && art.scaleY == 0.8f, "art restored");

        s(held, MotionEvent.ACTION_DOWN, 1017, 50, 50); Runnable firstP = held.posted.get(0); s(held, MotionEvent.ACTION_CANCEL, 1018, 50, 50);
        s(held, MotionEvent.ACTION_DOWN, 1019, 50, 50); check(held.posted.size() == 1 && held.posted.get(0) != firstP, "2nd press timer");
        firstP.run(); check(!f.dragActive && held.posted.size() == 1, "old press timer dead");
        held.runPosted(); check(f.dragActive && f.activeDrag != null, "2nd press started"); s(held, MotionEvent.ACTION_CANCEL, 1019, 50, 50); art.animator.finish();
        s(held, MotionEvent.ACTION_DOWN, 1020, 50, 50); s(held, MotionEvent.ACTION_CANCEL, 1021, 50, 50); check(held.posted.isEmpty(), "cancel drops timer");

        View heldMulti = new View(); f.attachDragGesture(heldMulti, new JSONObject("{\"payload\":\"m\",\"holdDelayMs\":200,\"tapMultiply\":true}"), null, null);
        s(heldMulti, MotionEvent.ACTION_DOWN, 1025, 50, 50); heldMulti.touch.onTouch(heldMulti, p2(MotionEvent.ACTION_POINTER_DOWN, 1, 1026, 50, 60, 50, 50));
        check(!f.dragActive && heldMulti.posted.size() == 1 && heldMulti.postedDelays.get(0) == 200L, "2nd finger before hold");
        heldMulti.runPosted(); check(f.dragActive && f.lastOverlayCount == 1, "hold after 2nd finger"); s(heldMulti, MotionEvent.ACTION_CANCEL, 1027, 50, 50); check(!f.dragActive, "cancel heldMulti");

        s(held, MotionEvent.ACTION_DOWN, 1030, 50, 50); held.runPosted();
        check(f.dragActive && art.animator.running && Math.abs(art.animator.toA - 0.13f) < 1e-4 && Math.abs(art.animator.toX - 0.666f) < 1e-4 && Math.abs(art.animator.toY - 0.592f) < 1e-4, "extract dim");
        art.animator.finish(); s(held, MotionEvent.ACTION_MOVE, 1031, 350, 50); s(held, MotionEvent.ACTION_UP, 1032, 350, 50);
        check(!f.dragActive && f.actions.equals(List.of("drop_hold")) && art.animator.running && art.animator.toA == 0.5f && art.animator.toX == 0.9f && art.animator.toY == 0.8f, "drop restores");
        art.animator.step(0.4f); f.lastDragEndMs = 0L; f.beginDragExtract("art"); check(Math.abs(art.animator.toA - 0.13f) < 1e-4, "quick 2nd drag keeps rest");
        f.hideDragOverlay(); art.animator.finish(); check(art.alpha == 0.5f && art.scaleX == 0.9f && art.scaleY == 0.8f, "rest intact");
        art.alpha = 0.7f; f.beginDragExtract("art"); check(Math.abs(art.animator.toA - 0.7f * 0.26f) < 1e-4, "new rest"); f.hideDragOverlay(); art.animator.finish(); check(art.alpha == 0.7f, "new rest end");
        f.beginDragExtract("missing"); f.hideDragOverlay(); check(art.alpha == 0.7f && !art.animator.running, "missing id noop");
        f.beginDragExtract("art"); art.animator.step(1f); f.beginDragExtract("missing"); check(art.alpha == 0.7f && !art.animator.running, "replaced extract snaps");
        art.alpha = 0.4f; f.beginDragExtract("art"); check(Math.abs(art.animator.toA - 0.4f * 0.26f) < 1e-4, "fresh rest after snap"); f.hideDragOverlay(); art.animator.finish(); art.alpha = 0.7f;

        f.actions.clear(); s(held, MotionEvent.ACTION_DOWN, 1040, 50, 50); f.dragActive = true; int u0 = f.overlayUpdates; held.runPosted(); check(f.overlayUpdates == u0 && f.activeDrag == null, "drag blocks timer");
        f.dragActive = false; s(held, MotionEvent.ACTION_CANCEL, 1041, 50, 50); s(held, MotionEvent.ACTION_DOWN, 1042, 50, 50); f.scrubActive = true; held.runPosted(); check(!f.dragActive, "scrub blocks timer"); f.scrubActive = false; s(held, MotionEvent.ACTION_CANCEL, 1043, 50, 50);
        View low = new View(), high = new View();
        f.attachDragGesture(low, new JSONObject("{\"payload\":\"l\",\"holdDelayMs\":20}"), null, null); f.attachDragGesture(high, new JSONObject("{\"payload\":\"h\",\"holdDelayMs\":5000}"), null, null);
        s(low, MotionEvent.ACTION_DOWN, 1050, 50, 50); s(high, MotionEvent.ACTION_DOWN, 1051, 50, 50); check(low.postedDelays.equals(List.of(50L)) && high.postedDelays.equals(List.of(3000L)), "delay clamp");
        s(low, MotionEvent.ACTION_CANCEL, 1052, 50, 50); s(high, MotionEvent.ACTION_CANCEL, 1053, 50, 50);
        f.actions.clear(); s(held, MotionEvent.ACTION_DOWN, 1060, 50, 50); Runnable st = held.posted.get(0); f.attachDragGesture(held, heldDrag, heldTap, null);
        check(held.posted.isEmpty(), "rebind cancelled timer"); st.run(); check(!f.dragActive, "rebind stale timer");
        s(held, MotionEvent.ACTION_UP, 1061, 50, 50); s(held, MotionEvent.ACTION_DOWN, 1062, 50, 50); s(held, MotionEvent.ACTION_UP, 1063, 50, 50); check(f.actions.equals(List.of("held_tap")), "tap after rebind");
        f.actions.clear(); s(held, MotionEvent.ACTION_DOWN, 1070, 50, 50); st = held.posted.get(0); f.cancelAllDragHolds(); check(held.posted.isEmpty(), "cancelAllDragHolds"); st.run(); check(!f.dragActive, "cancelled timer");
        View other = new View(); f.attachDragGesture(other, new JSONObject("{\"payload\":\"o\",\"holdDelayMs\":200}"), null, null);
        s(held, MotionEvent.ACTION_DOWN, 1080, 50, 50); f.attachDragGesture(other, new JSONObject("{\"payload\":\"o\",\"holdDelayMs\":300}"), null, null);
        check(held.posted.size() == 1, "rebind other kept timer"); held.runPosted(); check(f.dragActive, "started after other rebind"); s(held, MotionEvent.ACTION_CANCEL, 1081, 50, 50); art.animator.finish();

        View art2 = new View(); MountedNode art2M = new MountedNode(); art2M.view = art2; f.mountedById.put("art2", art2M); art2.alpha = 0.6f; art2.scaleX = 1.2f; art2.scaleY = 1.1f;
        View held2 = new View(); f.attachDragGesture(held2, new JSONObject("{\"payload\":\"tea2\",\"holdDelayMs\":200,\"extractFromId\":\"art2\"}"), null, null);
        f.actions.clear(); f.lastDragEndMs = 0L;
        s(held, MotionEvent.ACTION_DOWN, 1090, 50, 50); held.runPosted(); art.animator.finish(); s(held, MotionEvent.ACTION_MOVE, 1091, 350, 50); s(held, MotionEvent.ACTION_UP, 1092, 350, 50);
        check(art.animator.running && art.animator.toA == 0.7f, "art1 restore"); art.animator.step(0.3f);
        s(held2, MotionEvent.ACTION_DOWN, 1093, 50, 50); held2.runPosted();
        check(f.dragActive && art2.animator.running && Math.abs(art2.animator.toA - 0.6f * 0.26f) < 1e-4 && Math.abs(art2.animator.toX - 1.2f * 0.74f) < 1e-4 && Math.abs(art2.animator.toY - 1.1f * 0.74f) < 1e-4, "art2 own rest");
        art2.animator.finish(); s(held2, MotionEvent.ACTION_MOVE, 1094, 350, 50); s(held2, MotionEvent.ACTION_UP, 1095, 350, 50); art.animator.finish(); art2.animator.finish();
        check(art.alpha == 0.7f && art.scaleX == 0.9f && art.scaleY == 0.8f && art2.alpha == 0.6f && art2.scaleX == 1.2f && art2.scaleY == 1.1f, "both restored");

        // A held boardCard: the board side starts with the lift, follows every move and ends with the drag.
        View boardCard = new View(); f.attachDragGesture(boardCard, new JSONObject("{\"payload\":\"card\",\"holdDelayMs\":200,\"edgeScroll\":true}"), null, null);
        View lane = new View(); lane.left = 300; f.dropZones.clear(); f.dropZones.add(new DropEntry("lane", lane, new JSONObject("{\"action\":\"lane_drop\"}"), false, ""));
        f.actions.clear(); f.actionValues.clear(); int begins = f.boardBegins, tracks = f.boardTracks, ends = f.boardEnds;
        s(boardCard, MotionEvent.ACTION_DOWN, 2000, 50, 50); check(f.boardBegins == begins, "nothing starts before the lift"); boardCard.runPosted();
        check(f.dragActive && f.boardBegins == begins + 1 && f.activeDrag.source == boardCard && f.activeDrag.cancelOnSecondFinger, "the lift starts the board side");
        s(boardCard, MotionEvent.ACTION_MOVE, 2001, 350, 50); check(f.boardTracks == tracks + 1, "a move reads the place");
        // The tree changed under the drag: the place is read again and the drag goes on.
        f.boardRetrack.run(); check(f.dragActive && f.boardTracks == tracks + 2, "a refresh keeps the drag and reads the place again");
        s(boardCard, MotionEvent.ACTION_UP, 2002, 350, 50);
        check(!f.dragActive && f.boardEnds == ends + 1 && f.actions.equals(List.of("lane_drop")), "a target without positions gets the plain drop: " + f.actions);
        // A second finger anywhere ends a held drag without a drop.
        f.actions.clear(); s(boardCard, MotionEvent.ACTION_DOWN, 2100, 50, 50); boardCard.runPosted(); s(boardCard, MotionEvent.ACTION_MOVE, 2101, 350, 50);
        check(f.handleDragPointerEvent(p2(MotionEvent.ACTION_POINTER_DOWN, 1, 2102, 350, 20, 50, 400)), "the second finger is taken");
        check(!f.dragActive && f.activeDrag == null && f.boardEnds == ends + 2, "the second finger cancels");
        s(boardCard, MotionEvent.ACTION_UP, 2103, 350, 50); check(f.actions.isEmpty(), "and the lift of the first finger drops nothing");
        // The host can cancel the same way when the app leaves the foreground, rotates or navigates.
        s(boardCard, MotionEvent.ACTION_DOWN, 2200, 50, 50); boardCard.runPosted(); s(boardCard, MotionEvent.ACTION_MOVE, 2201, 350, 50);
        f.activeDrag.onCancel.run(); check(!f.dragActive && f.activeDrag == null, "cancelled by the host"); s(boardCard, MotionEvent.ACTION_UP, 2202, 350, 50); check(f.actions.isEmpty(), "no drop after a cancel");
        // A new width under the held card ends the drag while the place is read: the puck does not come back.
        s(boardCard, MotionEvent.ACTION_DOWN, 2300, 50, 50); boardCard.runPosted(); s(boardCard, MotionEvent.ACTION_MOVE, 2301, 350, 50); check(f.dragActive && f.puck, "held, with its puck");
        f.newWidth = true; s(boardCard, MotionEvent.ACTION_MOVE, 2302, 351, 50);
        check(!f.dragActive && f.activeDrag == null && !f.puck, "a width change during a move leaves no puck"); s(boardCard, MotionEvent.ACTION_UP, 2303, 351, 50);
        s(boardCard, MotionEvent.ACTION_DOWN, 2400, 50, 50); boardCard.runPosted(); s(boardCard, MotionEvent.ACTION_MOVE, 2401, 350, 50);
        Runnable reread = f.boardRetrack; f.newWidth = true; reread.run();
        check(!f.dragActive && !f.puck, "nor when a refresh reads the place again"); s(boardCard, MotionEvent.ACTION_UP, 2402, 350, 50);
        // Lifting a card whose drop is still pending: settling that drop takes the card out of its parent, its touch is cancelled, and no drag starts.
        begins = f.boardBegins; ends = f.boardEnds; f.actions.clear(); f.placedCard = boardCard;
        s(boardCard, MotionEvent.ACTION_DOWN, 2500, 50, 50); boardCard.runPosted();
        check(f.placedCard == null && !boardCard.touching, "the pending drop is settled and the touch is gone");
        check(!f.dragActive && f.activeDrag == null && !f.puck && f.boardBegins == begins, "no drag, no puck and no board side for a cancelled touch: " + f.dragActive + " " + f.puck);
        check(f.actions.isEmpty(), "and nothing is sent");
        s(boardCard, MotionEvent.ACTION_DOWN, 2600, 50, 50); boardCard.runPosted(); check(f.dragActive && f.boardBegins == begins + 1, "the next hold lifts it as usual");
        s(boardCard, MotionEvent.ACTION_UP, 2601, 50, 50); f.actions.clear();
        // The pending drop was another card: settling it leaves this touch alone and the drag starts.
        View otherCard = new View(); f.placedCard = otherCard; s(boardCard, MotionEvent.ACTION_DOWN, 2700, 50, 50); boardCard.runPosted();
        check(f.placedCard == null && f.dragActive && f.puck, "another card's pending drop does not stop this drag"); s(boardCard, MotionEvent.ACTION_UP, 2701, 50, 50); f.actions.clear();
        // Counting fingers keeps its meaning: a second finger does not cancel those drags.
        View counted = new View(); f.attachDragGesture(counted, new JSONObject("{\"payload\":\"n\",\"holdDelayMs\":200,\"tapMultiply\":true}"), null, null);
        s(counted, MotionEvent.ACTION_DOWN, 2300, 50, 50); counted.runPosted(); check(f.dragActive && !f.activeDrag.cancelOnSecondFinger, "tapMultiply keeps the second finger");
        s(counted, MotionEvent.ACTION_CANCEL, 2301, 50, 50);
    }
`+strings.Join(sections, "\n")+"\n}")

	assertContainsAll(t, "reconcileTree", androidJavaSection(t, source, "    private void reconcileTree(", "    // MARK: - Local state and sequences"), "swipeEntries.clear();")
	assertContainsAll(t, "clearLayout", androidJavaSection(t, source, "    private void clearLayout()", "    private void cancelScrub("),
		"swipeEntries.clear();", "activeDrag = null;", "dragActive = false;", "scrubActive = false;", "hideDragOverlay();", "cancelAllDragHolds();")
	assertContainsAll(t, "applyGestures", androidJavaSection(t, source, "            // Text fields, sliders and pickers keep their own touch, focus and key handling.\n", "        if (gestures == null) {\n"), "cancelPendingDragHold(view);")
	assertContainsAll(t, "syncContainerChildren", androidJavaSection(t, source, "    private void syncContainerChildren(", "    private static final class SpacerView"), "childView instanceof ScrubGaugeOverlay")
	assertContainsAll(t, "localStore", androidJavaSection(t, source, "                JSONObject g = node.optJSONObject(\"gestures\");", "                if (hasSequence(node)) {"), `"onSwipe"`)
	assertContainsAll(t, "zstack", androidJavaSection(t, source, "    private void patchZStackLayout(", "    private static final class BoundedScrollView"),
		"gravity == Gravity.FILL ? ViewGroup.LayoutParams.MATCH_PARENT : ViewGroup.LayoutParams.WRAP_CONTENT")

	overlayHostSec := androidJavaSection(t, source, "    /** Only plain FrameLayouts", "    private float resolveScrubHalfSpan(")
	runAndroidJavaFixture(t, "ScrubOverlayHostFixture", `class ScrubOverlayHostFixture {
    static class android { static class view { interface ViewParent {} } }
    static class View { android.view.ViewParent parent; int w, h; View(int w, int h) { this.w=w; this.h=h; } int getWidth(){return w;} int getHeight(){return h;} public android.view.ViewParent getParent(){return parent;} }
    static class ViewGroup extends View implements android.view.ViewParent { ViewGroup(int w, int h){super(w,h);} void attach(View c){c.parent=this;} }
    static class FrameLayout extends ViewGroup { FrameLayout(int w, int h){super(w,h);} }
    static class LinearLayout extends ViewGroup { LinearLayout(int w, int h){super(w,h);} }
    static class ScrollView extends FrameLayout { ScrollView(int w, int h){super(w,h);} }
    static class HorizontalScrollView extends FrameLayout { HorizontalScrollView(int w, int h){super(w,h);} }
    static class SidewaysRotateFrame extends FrameLayout { SidewaysRotateFrame(int w, int h){super(w,h);} }
    final FrameLayout root = new FrameLayout(400, 800);
    int dp(double v) { return (int) Math.round(v); }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        ScrubOverlayHostFixture f = new ScrubOverlayHostFixture();
        FrameLayout card = new FrameLayout(200, 300); ScrollView sc = new ScrollView(200, 300); HorizontalScrollView hsc = new HorizontalScrollView(200, 300);
        LinearLayout stack = new LinearLayout(200, 300); View badge = new View(44, 44);
        f.root.attach(card); card.attach(sc); sc.attach(hsc); hsc.attach(stack); stack.attach(badge);
        check(f.resolveScrubOverlayHost(stack) == card && f.resolveScrubOverlayHost(badge) == card && f.resolveScrubOverlayHost(card) == card, "overlay host");
        SidewaysRotateFrame sw = new SidewaysRotateFrame(200, 300); LinearLayout inner = new LinearLayout(200, 300); f.root.attach(sw); sw.attach(inner);
        check(f.resolveScrubOverlayHost(inner) == f.root, "skip SidewaysRotateFrame");
    }
`+overlayHostSec+"\n}")

	actSrc := readAndroidSource(t, "GofastrActivity.java")
	syncRootSec := androidJavaSection(t, actSrc, "    private void syncDisplayRoot(Frame frame) {", "    private void show(Frame frame) {")
	showMountSec := strings.ReplaceAll(androidJavaSection(t, actSrc, "        boolean changingFrame=current!=frame;", "    private void toolbar() {"), "GofastrActivity.this", "DisplayRootSyncFixture.this")
	updateDisplaySec := androidJavaSection(t, androidJavaSection(t, actSrc, "        void update() {", "        private boolean componentsVisible;"), "            syncPictureInPictureLayout();", "            if(editor!=null")
	actionReplySec := androidJavaSection(t, actSrc, "        JSONObject update=response.optJSONObject(\"screen\");", "        Map<String,String> effects=")
	runAndroidJavaFixture(t, "DisplayRootSyncFixture", `import java.util.*;
class DisplayRootSyncFixture {
    static class JSONObject {
        final boolean fullBleed; final int bgColor; final JSONObject replyScreen;
        JSONObject(boolean fb, int bg) { this(fb, bg, null); } JSONObject(JSONObject rs) { this(false, 0, rs); }
        JSONObject(boolean fb, int bg, JSONObject rs) { fullBleed=fb; bgColor=bg; replyScreen=rs; }
        boolean has(String k) { return false; } boolean optBoolean(String k, boolean fb) { return fb; }
        JSONObject optJSONObject(String k) { return "screen".equals(k) ? replyScreen : ("theme".equals(k) ? this : null); }
    }
    static class JSON { static Map<String, String> values(JSONObject v) { return new HashMap<>(); } }
    static class View { ViewGroup parent; int bg; ViewGroup getParent(){return parent;} void setBackgroundColor(int c){bg=c;} void scrollTo(int x,int y){} void post(Runnable r){r.run();} }
    static class ViewGroup extends View {
        static class LayoutParams { static final int MATCH_PARENT = -1; }
        final List<View> children = new ArrayList<>();
        int getChildCount(){return children.size();} View getChildAt(int i){return children.get(i);}
        void removeAllViews(){for(View c:children)c.parent=null; children.clear();} void removeView(View v){if(children.remove(v))v.parent=null;}
        void addView(View v){addView(v,null);} void addView(View v, Object lp){v.parent=this; children.add(v);}
    }
    static class FrameLayout extends ViewGroup { FrameLayout(DisplayRootSyncFixture h){} static class LayoutParams { static final int MATCH_PARENT = -1; LayoutParams(int w,int h){} } }
    static class LinearLayout extends ViewGroup { static class LayoutParams { LayoutParams(int w,int h,int wt){} } }
    static class Window { void setGravity(int g){} void setLayout(int w,int h){} }
    static class Gravity { static final int BOTTOM = 80; }
    static class BackDispatcher { void registerOnBackInvokedCallback(int p, Runnable c) {} }
    static class Dialog {
        final Window window = new Window(); View content; boolean showing;
        Dialog(DisplayRootSyncFixture h){} public void onBackPressed(){} public void onWindowFocusChanged(boolean f){}
        void requestWindowFeature(int f){} void setCancelable(boolean e){} void setCanceledOnTouchOutside(boolean e){}
        void setContentView(View c){content=c;} BackDispatcher getOnBackInvokedDispatcher(){return new BackDispatcher();}
        Window getWindow(){return window;} void show(){showing=true;} void hide(){showing=false;}
    }
    static class android { static class view { static class Window { static final int FEATURE_NO_TITLE = 1; } } static class os { static class Build { static class VERSION { static final int SDK_INT = 35; } } } static class window { static class OnBackInvokedDispatcher { static final int PRIORITY_DEFAULT = 0; } } }
    static class Resources { static class Metrics { final int heightPixels = 1000; } Metrics getDisplayMetrics(){return new Metrics();} }
    static class KeepAwake { void show(Frame f, Window w){} }
    class Frame {
        boolean modal, busy, didInitialAutoScroll; JSONObject screen; long viewRevision; int scrollY; Map<String, String> values;
        final View scroll = new View(); View fullBleedHost; Dialog routeDialog; LinearLayout modalBody, modalBar; FrameLayout modalViewport;
        View displayRoot() { return fullBleedHost != null ? fullBleedHost : scroll; }
        void syncPictureInPictureLayout(){} boolean consumeInitialComposerAutoScroll(){return false;} boolean shouldAutoScrollOnRefresh(JSONObject c){return false;}
        void scrollContentToBottom(){} void restoreFocus(){} void resumeComponents(){} int shownStates; void restoreShownState(){shownStates++;}
        void update() { fullBleedHost = screen.fullBleed ? (fullBleedHost != null ? fullBleedHost : new View()) : null; `+updateDisplaySec+` }
    }
    final FrameLayout viewport = new FrameLayout(this); final KeepAwake keepAwake = new KeepAwake();
    final Map<String, ArrayList<Frame>> stacks = new HashMap<>(); final boolean foreground = true;
    long clipboardGeneration; Frame current; int themeApplied;
    int background(){return 0xFFFFFFFF;} int themeBackgroundColor(JSONObject t, int fb){return t!=null?t.bgColor:fb;}
    void applyScreenTheme(Frame f){themeApplied++;}
    void applyModalScreenTheme(Frame f){if(f!=null&&f.modalBody!=null)f.modalBody.setBackgroundColor(themeBackgroundColor(f.screen==null?null:f.screen.optJSONObject("theme"),background()));}
    LinearLayout column(){return new LinearLayout();} LinearLayout row(){return new LinearLayout();}
    Window getWindow(){return new Window();} Resources getResources(){return new Resources();}
    void back(){} void watch(Frame f){} void toolbar(){}
    void applyActionReply(Frame f, JSONObject response) { `+actionReplySec+` }
    void show(Frame frame) { `+showMountSec+`
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        DisplayRootSyncFixture h = new DisplayRootSyncFixture(); Frame main = h.new Frame();
        main.screen = new JSONObject(false, 0xFF111111); main.update(); h.show(main);
        check(h.viewport.getChildCount() == 1 && h.viewport.getChildAt(0) == main.scroll && h.themeApplied == 1, "initial scroll");
        check(main.shownStates == 1, "a screen put on display settles where it opens once it is attached: " + main.shownStates);
        h.applyActionReply(main, new JSONObject(new JSONObject(true, 0xFF05050A)));
        check(h.viewport.getChildCount() == 1 && h.viewport.getChildAt(0) == main.fullBleedHost && h.themeApplied == 2, "toggle fullBleed on");
        h.applyActionReply(main, new JSONObject(new JSONObject(false, 0xFF222222)));
        check(h.viewport.getChildCount() == 1 && h.viewport.getChildAt(0) == main.scroll && h.themeApplied == 3, "toggle fullBleed off");
        check(main.shownStates == 1, "a refresh of the screen on display does not open it again: " + main.shownStates);
        Frame sheet = h.new Frame(); sheet.modal = true; sheet.screen = new JSONObject(true, 0xFF06060B); sheet.update(); h.show(sheet);
        check(sheet.routeDialog.showing && sheet.modalViewport.getParent() == sheet.routeDialog.content && sheet.modalViewport.getChildAt(0) == sheet.fullBleedHost && sheet.modalBody.bg == 0xFF06060B, "fullBleed sheet");
        h.applyActionReply(sheet, new JSONObject(new JSONObject(false, 0xFFEEEEEE)));
        check(sheet.modalViewport.getChildAt(0) == sheet.scroll && sheet.modalBody.bg == 0xFFEEEEEE, "sheet off");
        h.applyActionReply(sheet, new JSONObject(new JSONObject(true, 0xFF06060B)));
        check(sheet.modalViewport.getChildAt(0) == sheet.fullBleedHost, "sheet back on");
    }
`+syncRootSec+"\n}")
	assertContainsAll(t, "GofastrActivity.java", actSrc,
		`theme.optBoolean("fullBleed", false)`,
		`bar.setVisibility(inPictureInPictureMode || isFullBleed(f.screen) ? View.GONE : View.VISIBLE)`,
		`isFullBleedViewOnly(screen)`)
}

func TestAndroidViewScrollViewsAndOverlayFit(t *testing.T) {
	t.Parallel()
	source := readAndroidSource(t, "ViewTree.java")
	scrollSec := androidJavaSection(t, source, "    private static final class BoundedScrollView", "    private static final class SidewaysRotateFrame")
	runAndroidJavaFixture(t, "ScrollViewsFixture", `import java.util.*;
class ScrollViewsFixture {
    static class android { static class view { interface ViewParent { void requestDisallowInterceptTouchEvent(boolean d); ViewParent getParent(); } } }
    static class Context {}
`+androidViewTreeMotionStub+`    static class View {
        static final int VISIBLE = 0, GONE = 8;
        static class MeasureSpec { static final int UNSPECIFIED=0, EXACTLY=1, AT_MOST=2; static int getSize(int s){return s&0x3fffffff;} static int getMode(int s){return (s>>>30)&3;} static int makeMeasureSpec(int s,int m){return (s&0x3fffffff)|(m<<30);} }
        android.view.ViewParent parent; int left, top, width, height, measuredWidth, measuredHeight, padLeft, padTop, padRight, padBottom, scrollX, scrollY, visibility = VISIBLE;
        float tx, ty; boolean enabled = true, clickable, longClickable; ViewGroup.LayoutParams lp = new ViewGroup.LayoutParams();
        View(Context c) {}
        void setBounds(int l, int t, int w, int h) { left=l; top=t; width=measuredWidth=w; height=measuredHeight=h; }
        public android.view.ViewParent getParent(){return parent;} int getVisibility(){return visibility;} boolean isEnabled(){return enabled;} boolean isClickable(){return clickable;} boolean isLongClickable(){return longClickable;}
        int getLeft(){return left;} int getTop(){return top;} int getWidth(){return width;} int getHeight(){return height;} int getMeasuredWidth(){return measuredWidth;} int getMeasuredHeight(){return measuredHeight;}
        int getPaddingLeft(){return padLeft;} int getPaddingTop(){return padTop;} int getPaddingRight(){return padRight;} int getPaddingBottom(){return padBottom;}
        int getScrollX(){return scrollX;} int getScrollY(){return scrollY;} float getTranslationX(){return tx;} float getTranslationY(){return ty;} ViewGroup.LayoutParams getLayoutParams(){return lp;}
        void requestLayout(){} void scrollTo(int x,int y){scrollX=x; scrollY=y;} protected void onMeasure(int w,int h){}
        protected void onLayout(boolean ch,int l,int t,int r,int b){left=l; top=t; width=r-l; height=b-t;} protected void onSizeChanged(int w,int h,int ow,int oh){width=w; height=h;}
        public boolean canScrollVertically(int d){return false;} public boolean canScrollHorizontally(int d){return false;} public boolean onTouchEvent(MotionEvent e){return true;}
    }
    static class ViewGroup extends View implements android.view.ViewParent {
        static class LayoutParams {} static class MarginLayoutParams extends LayoutParams { int leftMargin, topMargin, rightMargin, bottomMargin; }
        final List<View> children = new ArrayList<>(); boolean disallowIntercept;
        ViewGroup(Context c){super(c);} void addView(View v){v.parent=this; children.add(v);} int getChildCount(){return children.size();} View getChildAt(int i){return children.get(i);}
        @Override public void requestDisallowInterceptTouchEvent(boolean d){disallowIntercept=d;} public boolean onInterceptTouchEvent(MotionEvent e){return true;}
    }
    static class ScrollView extends ViewGroup {
        boolean superCanUp, superCanDown, superInterceptResult = true; int superInterceptCalls, superTouchCalls, smoothScrollZeroCalls;
        ScrollView(Context c){super(c);} void smoothScrollBy(int dx,int dy){if(dx==0&&dy==0)smoothScrollZeroCalls++;}
        @Override public boolean canScrollVertically(int d){return d<0?superCanUp:superCanDown;}
        @Override public boolean onInterceptTouchEvent(MotionEvent e){superInterceptCalls++; return superInterceptResult;}
        @Override public boolean onTouchEvent(MotionEvent e){superTouchCalls++; return true;}
    }
    static class HorizontalScrollView extends ViewGroup {
        boolean superCanLeft, superCanRight, superInterceptResult = true; int superInterceptCalls, superTouchCalls, smoothScrollZeroCalls;
        HorizontalScrollView(Context c){super(c);} void smoothScrollBy(int dx,int dy){if(dx==0&&dy==0)smoothScrollZeroCalls++;}
        @Override public boolean canScrollHorizontally(int d){return d<0?superCanLeft:superCanRight;}
        @Override public boolean onInterceptTouchEvent(MotionEvent e){superInterceptCalls++; return superInterceptResult;}
        @Override public boolean onTouchEvent(MotionEvent e){superTouchCalls++; return true;}
    }
    static class DrawOverlayView extends View { int minTouches = 1; boolean multiFingerActive; DrawOverlayView(Context c){super(c);} int getMinTouches(){return minTouches;} boolean requiresMultiTouch(){return minTouches>=2;} boolean isMultiFingerActive(){return multiFingerActive;} }
    static class SeekBar extends View { SeekBar(Context c){super(c); clickable=true;} }
    static class Button extends View { Button(Context c){super(c); clickable=true;} }
    static class Switch extends View { Switch(Context c){super(c); clickable=true;} }
    static class EditText extends View { EditText(Context c){super(c); clickable=true;} }
    static class RadioButton extends View { RadioButton(Context c){super(c); clickable=true;} }
    static class Spinner extends View { Spinner(Context c){super(c); clickable=true;} }
`+scrollSec+`
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        Context ctx = new Context();
        check(newScreenScrollView(ctx) instanceof BoundedScrollView && !scrollOverflows(80, 0) && !scrollOverflows(120, 120) && !scrollOverflows(121, 120) && scrollOverflows(122, 120), "overflow");

        BoundedScrollView ov = new BoundedScrollView(ctx); ov.setDisableScrollWhenFitting(true);
        ViewGroup content = new ViewGroup(ctx); content.setBounds(0, 0, 300, 80); ov.addView(content); ov.onLayout(true, 0, 0, 300, 120); ov.superCanDown = true;
        check(!ov.isScrollEnabled() && !ov.canScrollVertically(1) && !ov.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 40)) && !ov.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 50, 20)), "fitting disabled");
        content.setBounds(0, 0, 300, 400); ov.onLayout(false, 0, 0, 300, 120); check(ov.isScrollEnabled() && ov.canScrollVertically(1), "overflow enabled");
        ov.scrollTo(0, 50); content.setBounds(0, 0, 300, 80); ov.onLayout(false, 0, 0, 300, 120); check(!ov.isScrollEnabled() && ov.getScrollY() == 0, "shrink resets scrollY");
        ov.onSizeChanged(300, 60, 300, 120); check(ov.isScrollEnabled(), "viewport shrink enables");

        BoundedScrollView vs = new BoundedScrollView(ctx); vs.setBounds(0, 0, 320, 400);
        ViewGroup stack = new ViewGroup(ctx); stack.setBounds(0, 0, 320, 600); vs.addView(stack);
        View[] ctrls = {new Button(ctx), new Switch(ctx), new EditText(ctx), new RadioButton(ctx), new Spinner(ctx), new SeekBar(ctx), new SeekBar(ctx)};
        for (int i = 0; i < ctrls.length; i++) { ctrls[i].setBounds(0, i*40, 320, 40); stack.addView(ctrls[i]); }
        ctrls[6].enabled = false;
        ViewGroup drawBox = new ViewGroup(ctx); drawBox.setBounds(0, 280, 320, 120);
        DrawOverlayView draw = new DrawOverlayView(ctx); draw.setBounds(0, 0, 320, 120); drawBox.addView(draw);
        Button over = new Button(ctx); over.setBounds(240, 10, 70, 30); drawBox.addView(over); stack.addView(drawBox);
        for (float y : new float[]{20, 60, 100, 140, 180, 260, 300}) {
            float x = y == 300 ? 260 : 40; vs.superInterceptCalls = 0;
            check(vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, x, y)) && vs.superInterceptCalls == 1, "intercept at y=" + y);
            vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, x, y));
        }
        vs.superInterceptCalls = vs.smoothScrollZeroCalls = 0;
        check(!vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 220)) && vs.smoothScrollZeroCalls == 2, "yield SeekBar");
        check(!vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 90, 10)) && vs.superInterceptCalls == 0, "keep yield SeekBar");
        vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 90, 10));
        vs.scrollTo(0, 200);
        check(!vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 20)), "scrolled SeekBar"); vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 20));
        check(vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 60)), "scrolled disabled SeekBar"); vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 60)); vs.scrollTo(0, 0);

        vs.superInterceptCalls = vs.smoothScrollZeroCalls = 0;
        check(!vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 330)) && vs.smoothScrollZeroCalls == 2 && !vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 50, 20)) && vs.superInterceptCalls == 0, "yield single draw");
        vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 20));
        draw.enabled = false; vs.superInterceptCalls = 0; check(vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 330)) && vs.superInterceptCalls == 1, "disabled draw"); vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 330));
        draw.enabled = true; draw.minTouches = 2; vs.superInterceptCalls = 0; check(vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 330)) && vs.superInterceptCalls == 1, "1 finger minTouches=2");
        vs.superInterceptCalls = vs.smoothScrollZeroCalls = 0;
        check(!vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, new float[]{50, 80}, new float[]{330, 340})) && vs.superInterceptCalls == 0 && vs.smoothScrollZeroCalls == 2, "2 fingers minTouches=2");
        vs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 330));

        BoundedHorizontalScrollView hs = new BoundedHorizontalScrollView(ctx); hs.setDisableScrollWhenFitting(true);
        ViewGroup hc = new ViewGroup(ctx); hc.setBounds(0, 0, 200, 100); SeekBar hsl = new SeekBar(ctx); hsl.setBounds(10, 10, 180, 40); hc.addView(hsl); hs.addView(hc);
        hs.onLayout(true, 0, 0, 300, 100); check(!hs.isScrollEnabled(), "h fit"); hc.setBounds(0, 0, 500, 100); hs.onLayout(false, 0, 0, 300, 100); check(hs.isScrollEnabled(), "h overflow");
        hs.superInterceptCalls = hs.smoothScrollZeroCalls = 0;
        check(!hs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 40, 25)) && hs.superInterceptCalls == 0 && hs.smoothScrollZeroCalls == 2, "h SeekBar"); hs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 40, 25));
        hsl.setBounds(210, 10, 180, 40); hs.scrollTo(200, 0); check(!hs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 40, 25)), "h scrolled SeekBar"); hs.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 40, 25));

        BoundedScrollView outer = new BoundedScrollView(ctx), inner = new BoundedScrollView(ctx);
        outer.setBounds(0, 0, 320, 400); inner.setBounds(0, 0, 320, 200); inner.superCanDown = true; outer.addView(inner);
        inner.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 40, 100)); check(outer.disallowIntercept, "nested claim");
        inner.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 40, 80)); check(outer.disallowIntercept, "nested keep");
        inner.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 40, 110)); check(!outer.disallowIntercept, "nested handoff");
        MotionEvent id = new MotionEvent(MotionEvent.ACTION_DOWN, 40, 100);
        inner.onInterceptTouchEvent(id); inner.onTouchEvent(id); inner.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 40, 80)); check(outer.disallowIntercept, "touch keep");
        inner.superCanDown = false; inner.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 40, 60)); check(!outer.disallowIntercept, "touch release"); inner.onTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 40, 60));
        inner.superCanDown = true;
        for (int end : new int[]{MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL}) {
            inner.onInterceptTouchEvent(id); inner.onTouchEvent(id); check(outer.disallowIntercept, "claim"); inner.onTouchEvent(new MotionEvent(end, 40, 100)); check(!outer.disallowIntercept, "release");
        }
        BoundedHorizontalScrollView hOuter = new BoundedHorizontalScrollView(ctx); BoundedScrollView vInner = new BoundedScrollView(ctx); vInner.superCanDown = true; hOuter.addView(vInner);
        vInner.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 40, 100)); check(!hOuter.disallowIntercept, "v in h");
    }
}`)
	assertContainsAll(t, "ViewTree.java", source, `scroll = new BoundedScrollView(context);`, `scroll.setDisableScrollWhenFitting(true);`,
		`seekBar.getParent().requestDisallowInterceptTouchEvent(true);`, `seekBar.getParent().requestDisallowInterceptTouchEvent(false);`)
	assertContainsAll(t, "GofastrActivity.java", readAndroidSource(t, "GofastrActivity.java"), `ViewTree.newScreenScrollView(GofastrActivity.this)`)
}

func TestAndroidViewTreeAccessibilityActions(t *testing.T) {
	source := readAndroidSource(t, "ViewTree.java")
	sections := []string{
		androidJavaSection(t, source, "    /** Sends a drop with the values", "    /** Hit-tests enabled drop targets"),
		androidJavaSection(t, source, "    /** Sends OnSnap with the values", "    private static TimeInterpolator springInterpolator("),
		androidJavaSection(t, source, "    private static boolean hasPrimaryGesture(", "    static String spokenName("),
		androidJavaSection(t, source, "    static String spokenName(", "    /** One TalkBack, Switch Access"),
		androidJavaSection(t, source, "    private List<NodeAction> accessibilityActions(", "    // MARK: - Reduce Motion"),
	}
	q := func(v map[string]any) string { return strconv.Quote(string(mustMarshalJSON(t, v))) }
	zone := func(action string, values map[string]string, banner string) map[string]any {
		z := map[string]any{"action": action}
		if len(values) > 0 {
			z["values"] = values
		}
		if banner != "" {
			z["banner"] = banner
		}
		return z
	}
	runAndroidJavaFixture(t, "ViewAccessibilityFixture", `import java.util.*; import java.util.function.*;
class ViewAccessibilityFixture {
`+androidJSONFixtureStubs+`    static class View { int haptics; boolean performHapticFeedback(int f) { haptics++; return true; } }
    static class HapticFeedbackConstants { static final int VIRTUAL_KEY = 1; }
    static class ValueAnimator { boolean cancelled; void cancel() { cancelled = true; } }
    static class MountedNode {
        JSONObject node; final View view = new View(); View sidewaysInner, drawInner;
        boolean actionsDisabled, motionPressActive; float motionTX, motionTY; ValueAnimator motionAnimator;
        MountedNode(String raw) { node = new JSONObject(raw); actionsDisabled = node.optBoolean("disabled", false); }
        View contentView() { return sidewaysInner != null ? sidewaysInner : (drawInner != null ? drawInner : view); }
    }
    static class DropEntry { final String id, label; final View view; final JSONObject zone; final boolean disabled; DropEntry(String i, View v, JSONObject z, boolean d, String l) { id=i; view=v; zone=z; disabled=d; label=l; } }
    static class NodeAction { final String title; final Runnable run; NodeAction(String t, Runnable r) { title=t; run=r; } }
    final List<DropEntry> dropZones = new ArrayList<>(); final List<String> sent = new ArrayList<>(); final List<Map<String, String>> sentValues = new ArrayList<>();
    BiConsumer<String, Map<String, String>> onAction = (n, v) -> { sent.add(n); sentValues.add(v); }; int transforms;
    void applyMotionTransformAndBindings(MountedNode m, JSONObject mo) { transforms++; }
    boolean fireAction(JSONObject a) { if (a == null) return false; String act = a.optString("action", ""); if (onAction == null || act.isEmpty()) return false; onAction.accept(act, decodeValues(a.optJSONObject("values"))); return true; }
    static Map<String, String> decodeValues(JSONObject o) { Map<String, String> r = new HashMap<>(); if (o != null) o.map.forEach((k, v) -> r.put(k, String.valueOf(v))); return r; }
    void appendMoveActions(MountedNode m, JSONObject g, List<NodeAction> out) {} void dropFromAction(MountedNode m, DropEntry t, String p) { dispatchDrop(t, p, 1, false); }
    static List<String> titles(List<NodeAction> as) { List<String> o = new ArrayList<>(); for (NodeAction a : as) o.add(a.title); return o; }
    public static void main(String[] args) {
        ViewAccessibilityFixture tree = new ViewAccessibilityFixture();
        MountedNode chip = new MountedNode(`+q(map[string]any{"id": "chip", "kind": "box", "gestures": map[string]any{"draggable": map[string]any{"payload": "chip-7", "multiTouchRemove": true, "excludeTargetId": "trash"}, "dropTarget": zone("seat", nil, "")}})+`);
        tree.dropZones.add(new DropEntry("chip", chip.view, chip.node.optJSONObject("gestures").optJSONObject("dropTarget"), false, ""));
        tree.dropZones.add(new DropEntry("seatA", new View(), new JSONObject(`+q(zone("seat", map[string]string{"table": "1"}, "Seat A"))+`), false, "Ignored label"));
        tree.dropZones.add(new DropEntry("seatB", new View(), new JSONObject(`+q(zone("seat", nil, ""))+`), false, "Second seat"));
        tree.dropZones.add(new DropEntry("seat_c", new View(), new JSONObject(`+q(zone("seat", nil, ""))+`), false, ""));
        tree.dropZones.add(new DropEntry("trash", new View(), new JSONObject(`+q(zone("discard", nil, "Trash"))+`), false, ""));
        tree.dropZones.add(new DropEntry("closed", new View(), new JSONObject(`+q(zone("seat", nil, "Closed"))+`), true, ""));

        List<NodeAction> drops = tree.accessibilityActions(chip);
        check(titles(drops).equals(List.of("Drop on Seat A", "Remove from Seat A", "Drop on Second seat", "Remove from Second seat", "Drop on seat c", "Remove from seat c")), "drop titles: " + titles(drops));
        drops.get(0).run.run(); drops.get(1).run.run(); drops.get(4).run.run();
        check(tree.sent.equals(List.of("seat", "seat", "seat"))
            && tree.sentValues.get(0).equals(Map.of("table", "1", "dragPayload", "chip-7", "dropTarget", "seatA", "count", "1", "remove", "false"))
            && tree.sentValues.get(1).equals(Map.of("table", "1", "dragPayload", "chip-7", "dropTarget", "seatA", "count", "-1", "remove", "true"))
            && tree.sentValues.get(2).equals(Map.of("dragPayload", "chip-7", "dropTarget", "seat_c", "count", "1", "remove", "false")), "drop values");
        check(titles(tree.accessibilityActions(new MountedNode(`+q(map[string]any{"id": "solo", "kind": "box", "gestures": map[string]any{"draggable": map[string]any{"payload": "solo"}}})+`))).equals(List.of("Drop on chip", "Drop on Seat A", "Drop on Second seat", "Drop on seat c", "Drop on Trash")), "plain source");
        check(tree.accessibilityActions(new MountedNode(`+q(map[string]any{"id": "off", "kind": "box", "disabled": true, "gestures": map[string]any{"draggable": map[string]any{"payload": "x"}}})+`)).isEmpty(), "disabled source");

        tree.sent.clear(); tree.sentValues.clear();
        MountedNode row = new MountedNode(`+q(map[string]any{"id": "row", "kind": "box", "gestures": map[string]any{"motion": map[string]any{"axis": "x", "minX": -120, "maxX": 0, "snapPoints": []map[string]any{{"id": "open", "x": -120, "y": 0}, {"id": "half-open", "x": -60.4, "y": 0}, {"x": 5}}, "onSnap": map[string]any{"action": "snapped", "values": map[string]string{"row": "r1"}}}}})+`);
        ValueAnimator spring = row.motionAnimator = new ValueAnimator();
        List<NodeAction> snaps = tree.accessibilityActions(row);
        check(titles(snaps).equals(List.of("Move to open", "Move to half open")), "snap titles");
        snaps.get(1).run.run();
        check(spring.cancelled && row.motionAnimator == null && Math.abs(row.motionTX + 60.4f) < 1e-4 && row.motionTY == 0f && tree.transforms == 1
            && tree.sent.equals(List.of("snapped")) && tree.sentValues.get(0).equals(Map.of("row", "r1", "snapId", "half-open", "x", "-60", "y", "0")), "snap");
        check(tree.accessibilityActions(new MountedNode(`+q(map[string]any{"id": "press", "kind": "box", "gestures": map[string]any{"motion": map[string]any{"axis": "press", "snapPoints": []map[string]any{{"id": "open", "x": 1}}}}})+`)).isEmpty(), "press motion");
        tree.onAction = null; drops.get(0).run.run(); snaps.get(0).run.run(); check(row.motionTX == -120f, "snap without host");

        tree.onAction = (n, v) -> { tree.sent.add(n); tree.sentValues.add(v); }; tree.sent.clear(); tree.sentValues.clear();
        List<NodeAction> scrubs = tree.accessibilityActions(new MountedNode(`+q(map[string]any{"id": "life", "kind": "box", "gestures": map[string]any{"onScrub": map[string]any{"action": "set-life", "initialValue": 20, "minValue": 18, "maxValue": 22, "step": 1, "fastStep": 5, "label": "Life", "values": map[string]string{"seat": "1", "value": "stale"}, "tapHoldAction": "open-keypad", "tapHoldValues": map[string]string{"seat": "1"}}}})+`));
        check(titles(scrubs).equals(List.of("Increase Life by 1", "Decrease Life by 1", "Increase Life by 5", "Decrease Life by 5", "Set exact Life")), "scrub titles");
        scrubs.get(0).run.run(); scrubs.get(2).run.run(); scrubs.get(3).run.run(); scrubs.get(4).run.run();
        check(tree.sent.equals(List.of("set-life", "set-life", "set-life", "open-keypad"))
            && tree.sentValues.get(0).equals(Map.of("seat", "1", "value", "21", "delta", "1"))
            && tree.sentValues.get(1).equals(Map.of("seat", "1", "value", "22", "delta", "2"))
            && tree.sentValues.get(2).equals(Map.of("seat", "1", "value", "18", "delta", "-2"))
            && tree.sentValues.get(3).equals(Map.of("seat", "1")), "scrub values");
        check(titles(tree.accessibilityActions(new MountedNode(`+q(map[string]any{"id": "mana", "kind": "box", "gestures": map[string]any{"onScrub": map[string]any{"action": "set-mana", "initialValue": 5, "step": 5, "fastStep": 5, "label": "Mana"}}})+`))).equals(List.of("Increase Mana by 5", "Decrease Mana by 5")), "equal step");
        check(tree.accessibilityActions(new MountedNode(`+q(map[string]any{"id": "locked", "kind": "box", "disabled": true, "gestures": map[string]any{"onScrub": map[string]any{"action": "set-life", "initialValue": 20, "step": 1, "fastStep": 5}}})+`)).isEmpty(), "disabled scrub");

        tree.sent.clear(); tree.sentValues.clear();
        MountedNode swipeCard = new MountedNode(`+q(map[string]any{"id": "seat1", "kind": "box", "gestures": map[string]any{"onSwipe": map[string]any{"action": "toggle_drawer", "direction": "any", "touches": 2, "haptic": "light", "values": map[string]string{"seat": "p1"}}}})+`);
        List<NodeAction> swipes = tree.accessibilityActions(swipeCard);
        check(titles(swipes).equals(List.of("Swipe: toggle drawer")), "swipe titles"); swipes.get(0).run.run();
        check(tree.sent.equals(List.of("toggle_drawer")) && tree.sentValues.get(0).equals(Map.of("seat", "p1")) && swipeCard.view.haptics == 1, "swipe action");
        tree.sent.clear(); swipeCard.actionsDisabled = true; swipes.get(0).run.run(); check(tree.sent.isEmpty(), "disabled swipe run"); swipeCard.actionsDisabled = false;
        check(tree.accessibilityActions(new MountedNode(`+q(map[string]any{"id": "seat2", "kind": "box", "disabled": true, "gestures": map[string]any{"onSwipe": map[string]any{"action": "toggle_drawer", "direction": "left", "touches": 2}}})+`)).isEmpty(), "disabled swipe");
        MountedNode disBtnSwipe = new MountedNode(`+q(map[string]any{"id": "btn1", "kind": "button", "disabled": true, "gestures": map[string]any{"onSwipe": map[string]any{"action": "toggle_drawer"}}})+`);
        disBtnSwipe.actionsDisabled = false; check(tree.accessibilityActions(disBtnSwipe).isEmpty(), "disabled btn swipe");

        tree.sent.clear(); tree.sentValues.clear();
        MountedNode multiCard = new MountedNode(`+q(map[string]any{"id": "counter", "kind": "box", "gestures": map[string]any{"onTap": map[string]any{"action": "inc"}, "onMultiTap": map[string]any{"action": "dec", "values": map[string]string{"delta": "-1"}, "touches": 3, "accessibilityLabel": " Decrease by 1 "}}})+`);
        List<NodeAction> multi = tree.accessibilityActions(multiCard); check(titles(multi).equals(List.of("Decrease by 1")), "multi title");
        multi.get(0).run.run(); check(tree.sent.equals(List.of("dec")) && tree.sentValues.get(0).equals(Map.of("delta", "-1")), "multi run");
        tree.sent.clear(); multiCard.actionsDisabled = true; multi.get(0).run.run(); check(tree.sent.isEmpty() && tree.accessibilityActions(multiCard).isEmpty(), "disabled multi");
        check(titles(tree.accessibilityActions(new MountedNode(`+q(map[string]any{"id": "counter4", "kind": "box", "gestures": map[string]any{"onHold": map[string]any{"action": "hold"}, "onMultiTap": map[string]any{"action": "dec4", "touches": 9}}})+`))).equals(List.of("4-finger tap")), "clamp 4");
        check(titles(tree.accessibilityActions(new MountedNode(`+q(map[string]any{"id": "counter2", "kind": "box", "gestures": map[string]any{"onTap": map[string]any{"action": "inc"}, "onMultiTap": map[string]any{"action": "dec2", "touches": 1}}})+`))).equals(List.of("2-finger tap")), "clamp 2");
        String multiOnly = `+q(map[string]any{"id": "counterOnly", "kind": "vector", "gestures": map[string]any{"onMultiTap": map[string]any{"action": "dec", "accessibilityLabel": "Unused"}}})+`;
        check(tree.accessibilityActions(new MountedNode(multiOnly)).isEmpty() && hasPrimaryGesture(new JSONObject(multiOnly)) && !hasPrimaryGesture(new JSONObject(`+q(map[string]any{"id": "icon", "kind": "vector"})+`)), "multi-only primary");
    }
`+strings.Join(sections, "\n")+"\n}")
}

func TestAndroidViewTreeAccessibilitySourceContracts(t *testing.T) {
	source := readAndroidSource(t, "ViewTree.java")
	reduce := androidJavaSection(t, source, "    // MARK: - Reduce Motion", "    private void applyExplicitSize(")
	a11y := androidJavaSection(t, source, "    private void applyAccessibility(", "    // MARK: - Reduce Motion")
	for _, c := range []struct {
		name, section string
		want          []string
	}{
		{"switch", androidJavaSection(t, source, "    private void updateSwitchNode(", "    private View buildDivider("), []string{
			"lbl.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO)", `spokenName(node.optString("accessibilityLabel", ""))`,
			"if (name.isEmpty()) name = spokenName(visible);", "sw.setContentDescription(name.isEmpty() ? null : name)",
		}},
		{"gestures", androidJavaSection(t, source, "        JSONObject gestures = node.optJSONObject(\"gestures\");\n        JSONObject tap", "    private void attachTapHoldGesture("), []string{
			"mounted.actionsDisabled = !ownsControl && node.optBoolean(\"disabled\", false)\n                && (tap != null || hold != null || multiTap != null || swipe != null || scrub != null || drag != null || motion != null || draw != null);",
			"if (drag != null) {\n                wantsFocus = true;", "wantsFocus = tap != null || hold != null || multiTap != null || swipe != null || offersSnaps;",
			"else if (tap != null || hold != null || multiTap != null || swipe != null) {\n                wantsFocus = true;",
			"} else if (tap != null || hold != null || multiTap != null) {\n            attachTapHoldGesture(view, tap, hold, multiTap);",
			"attachMotionGesture(mounted, motion, tap, hold, multiTap);", "attachScrubGesture(mounted, view, scrub, tap, hold, multiTap);",
			"else if (scrub != null) {\n                wantsFocus = true;", "cancelScrub(mounted);",
			"if (!\"scroll\".equals(mounted.kind) && !wantsFocus) {\n                view.setFocusable(false);",
			"view.setEnabled(!mounted.actionsDisabled);", "view.setEnabled(false);\n            view.setClickable(true);",
			"attachDragGesture(view, drag, tap, hold, multiTap);\n            if (!(view instanceof Button)) {\n                // Keyboard and TalkBack reach the \"Drop on\" actions from here.\n                view.setFocusable(true);",
		}},
		{"motion", androidJavaSection(t, source, "    private void attachMotionGesture(", "    private void applyMotionTransformAndBindings("), []string{
			"view.setFocusable(tap != null || hold != null || multiTap != null || offersSnaps);",
			"view.setOnClickListener(v -> {\n                    if (!v.isEnabled()) return;\n                    fireAction(tap != null ? tap : (hold != null ? hold : multiTap));",
			"view.setOnLongClickListener(v -> v.isEnabled() && fireAction(hold));",
			"view.setOnTouchListener(withMultiTap(new View.OnTouchListener() {",
			"dragging = true;\n                                mounted.motionDragging = true;",
			"dragging = false;\n                        mounted.motionDragging = false;\n                        active = false;",
			"}, multiTap, hold, () -> mounted.motionDragging));",
		}},
		{"drag", androidJavaSection(t, source, "    private void attachDragGesture(", "    private void applyAnimation(View view, JSONObject anim) {"), []string{
			`drag.optString("excludeTargetId", "")`, `drag.optBoolean("tapMultiply", false)`,
			"findDropZone(rawX, rawY, excludeId)", "target.view.getOverlay().add(highlight);",
			// The highlight and the puck go before the drop is sent; a target without Positions gets the plain drop.
			"clearHighlight();\n                hideDragOverlay();\n                boolean placed = target != null && boardDrop(v, target, payload, wasRemove, rawX, rawY);\n                boardEnd();\n                if (target != null && !placed) {\n                    dispatchDrop(target, payload, finalCount, wasRemove);",
		}},
		{"accessibility", a11y, []string{
			"view.setContentDescription(label.isEmpty() ? null : label);",
			"View.IMPORTANT_FOR_ACCESSIBILITY_NO\n                        : View.IMPORTANT_FOR_ACCESSIBILITY_YES",
			"m.switchControl.setAccessibilityDelegate(m.accessibilityDelegate);",
			"if (!m.hint.isEmpty() && !switchRow && Build.VERSION.SDK_INT >= 26) {\n                info.setHintText(m.hint);",
			"info.setClassName(Button.class.getName());", `info.setClassName("android.widget.ImageView");`, "info.setSelected(true);",
			"info.setEnabled(false);\n                return;",
			`new AccessibilityNodeInfo.AccessibilityAction(AccessibilityNodeInfo.ACTION_LONG_CLICK, "Hold")`,
			"if (m.actionsDisabled) return false;", "if (dz.view == m.view || dz.disabled) continue;",
		}},
		{"reduce motion", reduce, []string{
			"ValueAnimator.unregisterDurationScaleChangeListener(", "if (reduced == lastReducedMotion) return;",
			"((ObjectAnimator) a).getTarget() == m.view", `applyAnimation(m.view, anim, m.node.optString("id", ""));`,
			"for (MountedNode child : m.children) {\n            refreshRepeatingAnimations(child);",
		}},
		{"animator scale registration", androidJavaSection(t, reduce, "    private void watchAnimatorScale() {", "    private void unwatchAnimatorScale() {"), []string{
			"if (Build.VERSION.SDK_INT < 33 || animatorScaleListener != null) return;", "ValueAnimator.registerDurationScaleChangeListener(listener)",
		}},
		{"bind", androidJavaSection(t, source, "    void bind(", "    boolean applyPatch("), []string{"watchAnimatorScale();"}},
		{"clear", androidJavaSection(t, source, "    void clear() {", "    private void beginHold("), []string{"unwatchAnimatorScale();", "cancelAllScrubs();"}},
	} {
		assertContainsAll(t, c.name, c.section, c.want...)
	}
	assertNotContainsAny(t, "accessibility", a11y, "IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS")
	assertContainsAll(t, "ViewTree.java", source, "if (entry.disabled || (!excludeId.isEmpty() && excludeId.equals(entry.id))) continue;")
}

func TestAndroidViewDrawOverlay(t *testing.T) {
	source := readAndroidSource(t, "ViewTree.java")
	wrap := androidJavaSection(t, source, "        if (hasOnDraw(node) && (!isDirectDrawOverlayHost(mounted.view) || hasMultiTouchOnDraw(node))", "        registerMounted(mounted);")
	sections := []string{
		androidJavaSection(t, source, "    private static boolean hasOnDraw(", "    private LinearLayout dragOverlayPuck"),
		androidJavaSection(t, source, "    private static final class PanelFrame extends", "    private final class OverlayLayer"),
		androidJavaSection(t, source, "    private static boolean canPatchInPlace(", "    private void registerMounted("),
		androidJavaSection(t, source, "    private void syncContainerChildren(", "    private static final class SpacerView"),
		androidJavaSection(t, source, "    private void cancelSubtreeMotionAndScrubs(", "    private void clearLayout("),
	}
	runAndroidJavaFixture(t, "ViewDrawFixture", `import java.util.*; import java.util.function.*;
class ViewDrawFixture {
    static class ActiveDrag { View source; } ActiveDrag activeDrag;
`+androidJSONFixtureStubs+androidViewTreeMotionStub+`    static class Context {}
    static class Looper { static Looper getMainLooper() { return new Looper(); } }
    static class Handler {
        static final List<Runnable> pending = new ArrayList<>();
        Handler(Looper l) {} void postDelayed(Runnable t, long d) { pending.add(t); } void removeCallbacks(Runnable t) { pending.remove(t); }
        static void flush() { List<Runnable> r = new ArrayList<>(pending); pending.clear(); r.forEach(Runnable::run); }
    }
    static class Animator { void cancel(){} Animator alpha(float v){return this;} Animator setDuration(long d){return this;} Animator withEndAction(Runnable a){return this;} void start(){} }
    static class View {
        static class MeasureSpec { static final int EXACTLY=1, AT_MOST=2; static int getSize(int s){return s;} static int makeMeasureSpec(int s,int m){return s;} }
        final Animator animator = new Animator(); ViewGroup parent; boolean enabled = true;
        View(Context c) {} protected void onDetachedFromWindow(){} public boolean onTouchEvent(MotionEvent e){return false;} protected void onDraw(Canvas c){} protected void onMeasure(int w,int h){}
        Animator animate(){return animator;} void invalidate(){} void setAlpha(float a){} void setEnabled(boolean v){enabled=v;} boolean isEnabled(){return enabled;}
        int getWidth(){return 200;} int getHeight(){return 200;} ViewGroup getParent(){return parent;} void setLayoutParams(ViewGroup.LayoutParams p){} ViewGroup.LayoutParams getLayoutParams(){return null;} void bringToFront(){} boolean performHapticFeedback(int k){return true;}
    }
    static class ViewGroup extends View {
        static class LayoutParams { static final int MATCH_PARENT = -1; LayoutParams(int w, int h){} }
        final List<View> children = new ArrayList<>();
        ViewGroup(Context c){super(c);} public boolean onInterceptTouchEvent(MotionEvent e){return false;}
        int getChildCount(){return children.size();} View getChildAt(int i){return children.get(i);} int indexOfChild(View v){return children.indexOf(v);}
        void addView(View v, LayoutParams p){addView(v,children.size(),p);}
        void addView(View v, int i, LayoutParams p){check(v.parent==null,"duplicate parent"); children.add(i,v); v.parent=this;}
        void removeViewAt(int i){removeView(children.get(i));}
        void removeView(View v){if(children.remove(v)){v.parent=null; v.onDetachedFromWindow();}}
        void requestDisallowInterceptTouchEvent(boolean d){}
    }
    static class FrameLayout extends ViewGroup { FrameLayout(Context c){super(c);} }
    static class LinearLayout extends ViewGroup { LinearLayout(Context c){super(c);} }
    static class ScrollView extends FrameLayout { ScrollView(Context c){super(c);} @Override void addView(View v,int i,LayoutParams p){check(children.isEmpty(),"two scroll children"); super.addView(v,i,p);} }
    static class HorizontalScrollView extends ScrollView { HorizontalScrollView(Context c){super(c);} }
    static class ScrubGaugeOverlay extends View { ScrubGaugeOverlay(Context c){super(c);} }
    static class Paint { static final int ANTI_ALIAS_FLAG=1; enum Style{STROKE} enum Cap{ROUND} enum Join{ROUND} Paint(int f){} void setStyle(Style s){} void setStrokeCap(Cap c){} void setStrokeJoin(Join j){} void setColor(int c){} void setStrokeWidth(float w){} }
    static class Path { void reset(){} void moveTo(float x,float y){} void lineTo(float x,float y){} void quadTo(float x,float y,float mx,float my){} boolean isEmpty(){return true;} }
    static class Canvas { void drawPath(Path p, Paint pt){} }
    static class Overlay { FrameLayout panel; }
    static class MountedNode { View view, drawInner; JSONObject node; Overlay overlay; DrawOverlayView drawOverlay; Animator motionAnimator; final List<MountedNode> children = new ArrayList<>(); MountedNode(View v, JSONObject n){view=v; node=n;} }
    final Context context = new Context(); final List<Map<String, String>> sent = new ArrayList<>();
    final BiConsumer<String, Map<String, String>> onAction = (a, v) -> { check("draw".equals(a), "wrong action"); sent.add(v); };
    static boolean isSideways(JSONObject n){return false;} int parseHexColor(String h,int fb){return fb;} float dpFloat(double l){return (float)l;} boolean isReducedMotion(){return true;} void cancelScrub(MountedNode m){}
    Map<String, String> decodeValues(JSONObject o){Map<String,String> r=new HashMap<>(); if(o!=null) o.map.forEach((k,v)->r.put(k,String.valueOf(v))); return r;}
    void wrap(MountedNode mounted) { JSONObject node = mounted.node; String kind = node.optString("kind", ""); `+wrap+` }
    static void stroke(DrawOverlayView v, float y, float end) { check(v.onTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, y)), "retain"); v.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, (end+50)/2, y)); v.onTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, end, y)); }
    static void checkPoint(JSONArray st, int i, int x, int y) { JSONArray pt = (JSONArray)st.get(i); check(((Number)pt.get(0)).intValue()==x && ((Number)pt.get(1)).intValue()==y, "point mismatch"); }
    void exercise() {
        JSONObject draw = new JSONObject("{\"action\":\"draw\",\"values\":{\"source\":\"ink\"}}");
        JSONObject node = new JSONObject().put("gestures", new JSONObject().put("onDraw", draw));
        JSONObject disabled = new JSONObject().put("gestures", node.optJSONObject("gestures")).put("disabled", true);
        ScrollView sc = new ScrollView(context); HorizontalScrollView hsc = new HorizontalScrollView(context);
        sc.addView(new LinearLayout(context), null); hsc.addView(new LinearLayout(context), null);
        for (View inner : List.of(sc, hsc, new LinearLayout(context), new View(context))) {
            MountedNode s = new MountedNode(inner, node); wrap(s); attachDrawOverlay(s, draw);
            check(s.drawOverlay != null && s.drawOverlay.getParent() == s.view && inner.getParent() == s.view, "wrapper");
        }
        check(sc.getChildCount() == 1 && hsc.getChildCount() == 1 && !canPatchInPlace(node, new JSONObject()) && !canPatchInPlace(new JSONObject(), node), "scroll/patch");

        FrameLayout box = new FrameLayout(context); MountedNode surface = new MountedNode(box, node); attachDrawOverlay(surface, draw);
        DrawOverlayView ov = surface.drawOverlay; View child = new View(context);
        syncContainerChildren(box, List.of(new MountedNode(child, new JSONObject())), i -> null);
        check(ov.getParent() == box && child.getParent() == box, "reconcile keeps overlay");

        ov.onTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 0, new int[]{1}, new float[]{40}, new float[]{40}));
        ov.onTouchEvent(new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, new int[]{1,2}, new float[]{40,160}, new float[]{40,40}));
        ov.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 0, new int[]{1,2}, new float[]{40,160}, new float[]{140,140}));
        ov.onTouchEvent(new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, new int[]{1,2}, new float[]{40,160}, new float[]{140,160}));
        Handler.flush(); check(sent.isEmpty(), "waits for 2nd lift");
        ov.onTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 0, new int[]{1}, new float[]{40}, new float[]{160})); Handler.flush();
        check(sent.size() == 1, "dual commit"); JSONArray dual = (JSONArray)parseValue(sent.get(0).get("strokes"), new int[]{0});
        check(dual.length() == 2, "2 strokes"); checkPoint((JSONArray)dual.get(0), 0, 800, 200); checkPoint((JSONArray)dual.get(0), 2, 800, 800);
        checkPoint((JSONArray)dual.get(1), 0, 200, 200); checkPoint((JSONArray)dual.get(1), 2, 200, 800); sent.clear();

        for (int i = 1; i <= 9; i++) stroke(ov, i * 10, 150); check(sent.isEmpty(), "quiet period"); Handler.flush(); check(sent.size() == 1, "settle");
        Map<String, String> vals = sent.get(0); JSONArray strokes = (JSONArray)parseValue(vals.get("strokes"), new int[]{0});
        check(strokes.length() == 8 && ((Number)((JSONArray)((JSONArray)strokes.get(0)).get(0)).get(1)).intValue() == 100 && "500".equals(vals.get("cx")) && "275".equals(vals.get("cy")) && "ink".equals(vals.get("source")), "cap/center");

        stroke(ov, 40, 52); Handler.flush(); check(sent.size() == 1, "short stroke");
        stroke(ov, 40, 150); surface.node = disabled; Handler.flush(); check(sent.size() == 1, "disabled callback");
        attachDrawOverlay(surface, draw); check(!ov.isEnabled() && !ov.onTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 40)), "disabled input");
        surface.node = node; attachDrawOverlay(surface, draw); stroke(ov, 40, 150); cancelSubtreeMotionAndScrubs(surface); Handler.flush(); check(sent.size() == 1, "subtree cancel");

        JSONObject drawTwo = new JSONObject("{\"action\":\"draw\",\"minTouches\":2,\"values\":{\"source\":\"ink\"}}");
        JSONObject twoNode = new JSONObject().put("gestures", new JSONObject().put("onDraw", drawTwo));
        check(!canPatchInPlace(node, twoNode), "minTouches rebuild");
        MountedNode twoSurface = new MountedNode(new FrameLayout(context), twoNode); wrap(twoSurface); attachDrawOverlay(twoSurface, drawTwo);
        check(twoSurface.view instanceof DrawHostFrameLayout, "DrawHostFrameLayout");
        DrawHostFrameLayout host = (DrawHostFrameLayout) twoSurface.view; DrawOverlayView mo = twoSurface.drawOverlay;
        MotionEvent dn = new MotionEvent(MotionEvent.ACTION_DOWN, 10, 10), up = new MotionEvent(MotionEvent.ACTION_UP, 150, 160),
            p2d = new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, new int[]{1,2}, new float[]{40,60}, new float[]{40,40}),
            mv = new MotionEvent(MotionEvent.ACTION_MOVE, 0, new int[]{1,2}, new float[]{140,160}, new float[]{40,40}),
            p2u = new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, new int[]{1,2}, new float[]{140,160}, new float[]{40,40}),
            cn = new MotionEvent(MotionEvent.ACTION_CANCEL, 0, new int[]{1,2}, new float[]{140,160}, new float[]{40,40});
        check(!host.onInterceptTouchEvent(dn) && !mo.onTouchEvent(dn) && host.onTouchEvent(dn) && !mo.isMultiFingerActive() && host.onTouchEvent(p2d) && mo.isMultiFingerActive(), "multi start");
        host.onTouchEvent(mv); host.onTouchEvent(p2u); check(!mo.isMultiFingerActive(), "drop ends"); host.onTouchEvent(up); check(!host.onInterceptTouchEvent(dn), "single free");
        check(host.onInterceptTouchEvent(p2d) && mo.isMultiFingerActive(), "intercept 2nd"); host.onTouchEvent(mv); Handler.flush(); check(sent.size() == 1, "active blocks previous");
        host.onTouchEvent(cn); check(!mo.isMultiFingerActive(), "cancel stops"); Handler.flush(); check(sent.size() == 2, "cancel kept previous");
        JSONArray cs = (JSONArray)parseValue(sent.get(1).get("strokes"), new int[]{0}); check(cs.length() == 1 && ((JSONArray)cs.get(0)).length() == 2, "centroid stroke");
        checkPoint((JSONArray)cs.get(0), 0, 250, 200); checkPoint((JSONArray)cs.get(0), 1, 750, 200);
        host.onInterceptTouchEvent(p2d); host.onTouchEvent(mv); mo.cancelPending(); check(!mo.isMultiFingerActive() && !host.onInterceptTouchEvent(dn), "cancelPending");
        host.onInterceptTouchEvent(p2d); host.onTouchEvent(mv);
        twoSurface.node = new JSONObject().put("gestures", twoNode.optJSONObject("gestures")).put("disabled", true); attachDrawOverlay(twoSurface, drawTwo);
        check(!mo.isEnabled() && !mo.isMultiFingerActive() && !host.onInterceptTouchEvent(p2d) && !host.onTouchEvent(p2d) && !host.onTouchEvent(dn), "disabled host");
        Handler.flush(); check(sent.size() == 2, "disabled quiet");
        twoSurface.node = twoNode; attachDrawOverlay(twoSurface, drawTwo); check(!host.onInterceptTouchEvent(dn), "re-enabled");
        detachDrawOverlay(twoSurface); check(host.drawOverlay == null, "detach clears ref");

        MountedNode modal = new MountedNode(new View(context), twoNode); modal.overlay = new Overlay(); PanelFrame panel = new PanelFrame(context); modal.overlay.panel = panel;
        attachDrawOverlay(modal, drawTwo); check(panel.drawOverlay == modal.drawOverlay && panel.onInterceptTouchEvent(p2d), "modal panel"); detachDrawOverlay(modal);
        surface.node = node; attachDrawOverlay(surface, draw); stroke(ov, 40, 150); detachDrawOverlay(surface); Handler.flush();
        check(ov.getParent() == null && sent.size() == 2, "detach cleans up");
    }
    public static void main(String[] args) { new ViewDrawFixture().exercise(); }
`+strings.Join(sections, "\n")+"\n}")
}

// The board section of ViewTree.java runs here against small stand-ins for
// the Android view classes: a place among items from screen rectangles, the
// values a drop sends, the early placement and its undo, nested edge
// scrolling, and the TalkBack way to every column and place.
func TestAndroidViewTreeBoardMoves(t *testing.T) {
	t.Parallel()
	source := readAndroidSource(t, "ViewTree.java")
	sections := []string{
		androidJavaSection(t, source, "    private static final class DropEntry {", "    ViewTree(Context context) {"),
		androidJavaSection(t, source, "    // MARK: - Board drags", "    /** Routes extra finger touchdowns anywhere on the view tree"),
		readAndroidSource(t, "DragBoard.java")[strings.Index(readAndroidSource(t, "DragBoard.java"), "final class DragBoard"):],
		androidJavaSection(t, source, "    private void syncContainerChildren(", "    private static final class SpacerView"),
		androidJavaSection(t, source, "    /** Adds every mounted node's view by ID", "    ScrollView primaryVerticalScrollView() {"),
	}
	sections[2] = "static " + sections[2]
	runAndroidJavaFixture(t, "ViewBoardFixture", `import java.util.*; import java.util.function.*;
class ViewBoardFixture {
`+androidJSONFixtureStubs+`    static class Context {}
    static class Color { static int rgb(int r, int g, int b) { return 0xFF000000 | r << 16 | g << 8 | b; } }
    static class GradientDrawable { void setColor(int c) {} void setCornerRadius(float r) {} }
    static class android {
        static class os { static class SystemClock { static long now = 1000L; static long uptimeMillis() { return now; } } }
        static class view { interface ViewParent { ViewParent getParent(); }
            static class ViewTreeObserver { interface OnWindowFocusChangeListener { void onWindowFocusChanged(boolean hasFocus); }
                final List<OnWindowFocusChangeListener> focus = new ArrayList<>(); boolean isAlive() { return true; }
                void addOnWindowFocusChangeListener(OnWindowFocusChangeListener l) { focus.add(l); } void removeOnWindowFocusChangeListener(OnWindowFocusChangeListener l) { focus.remove(l); } }
            static class accessibility { static class AccessibilityEvent { static final int TYPE_WINDOW_CONTENT_CHANGED = 2048; } } }
    }
    static class Animator { float alpha = -1f; Runnable end; View of; Animator alpha(float a) { alpha = a; return this; } Animator setDuration(long d) { return this; } void start() {}
        Animator withEndAction(Runnable r) { end = r; return this; } void cancel() { end = null; alpha = -1f; }
        void finish() { if (alpha >= 0f) of.alpha = alpha; Runnable r = end; end = null; alpha = -1f; if (r != null) r.run(); } }
    static class View implements android.view.ViewParent {
        View() {} View(Context c) {}
        static final int LAYOUT_DIRECTION_RTL = 1, IMPORTANT_FOR_ACCESSIBILITY_NO = 2;
        ViewGroup parent; ViewGroup.LayoutParams params = new ViewGroup.LayoutParams(1, 1);
        float left, top, width = 100, height = 40, x, y, alpha = 1f; int direction, events; boolean attached = true, enabled = true;
        final List<String> announced = new ArrayList<>(); final List<Runnable> frames = new ArrayList<>(); final Animator animator = new Animator(); { animator.of = this; }
        // A view under a finger: its parent cancels that touch when it takes the view out (ViewGroup.cancelTouchTarget).
        boolean touched; int touchCancels; float getAlpha() { return alpha; }
        public android.view.ViewParent getParent() { return parent; } int getLayoutDirection() { return direction; }
        boolean isAttachedToWindow() { return attached; } boolean isEnabled() { return enabled; }
        ViewGroup.LayoutParams getLayoutParams() { return params; } void setLayoutParams(ViewGroup.LayoutParams p) { params = p; }
        void setImportantForAccessibility(int m) {} void setElevation(float e) {} void setBackground(Object d) {} void bringToFront() {}
        void setX(float v) { x = v; } void setY(float v) { y = v; } void setAlpha(float a) { alpha = a; } Animator animate() { return animator; }
        void getLocationOnScreen(int[] o) { o[0] = (int) left; o[1] = (int) top; } View getRootView() { return this; }
        int getWidth() { return (int) width; } int getHeight() { return (int) height; }
        void sendAccessibilityEvent(int e) { events++; } void announceForAccessibility(String s) { announced.add(s); }
        boolean postOnAnimation(Runnable r) { frames.add(r); return true; } boolean removeCallbacks(Runnable r) { frames.remove(r); return true; }
        boolean canScrollVertically(int d) { return false; } boolean canScrollHorizontally(int d) { return false; } void scrollBy(int dx, int dy) {}
        final android.view.ViewTreeObserver observer = new android.view.ViewTreeObserver(); android.view.ViewTreeObserver getViewTreeObserver() { return observer; }
    }
    static class ViewGroup extends View {
        static class LayoutParams { int width, height; LayoutParams(int w, int h) { width = w; height = h; } }
        final List<View> kids = new ArrayList<>();
        int getChildCount() { return kids.size(); } int indexOfChild(View v) { return kids.indexOf(v); }
        void removeView(View v) { if (!kids.remove(v)) return; v.parent = null; if (v.touched) { v.touched = false; v.touchCancels++; } }
        void removeViewAt(int i) { removeView(kids.get(i)); } View getChildAt(int i) { return kids.get(i); }
        void addView(View v, int at, LayoutParams p) { kids.add(at, v); v.parent = this; v.params = p; } void addView(View v, LayoutParams p) { addView(v, kids.size(), p); }
        String order() { StringBuilder b = new StringBuilder(); for (View k : kids) b.append(((Named) k).name).append(' '); return b.toString().trim(); }
    }
    static class LinearLayout extends ViewGroup {} static class FrameLayout extends ViewGroup { static class LayoutParams extends ViewGroup.LayoutParams { LayoutParams(int w, int h) { super(w, h); } } }
    static class Named extends LinearLayout { final String name; Named(String n) { name = n; } }
    static class ScrubGaugeOverlay extends View {} static class DrawOverlayView extends View {}
    // A scroll area with a position between 0 and max along its own axis.
    static class ScrollView extends ViewGroup { int at, max; boolean canScrollVertically(int d) { return d > 0 ? at < max : at > 0; } void scrollBy(int dx, int dy) { at = Math.max(0, Math.min(max, at + dy)); } }
    static class HorizontalScrollView extends ViewGroup { int at, max; boolean canScrollHorizontally(int d) { return d > 0 ? at < max : at > 0; } void scrollBy(int dx, int dy) { at = Math.max(0, Math.min(max, at + dx)); } }
    static class NodeAction { final String title; final Runnable run; NodeAction(String t, Runnable r) { title = t; run = r; } }
    static class MountedNode {
        JSONObject node; View view; ViewGroup container; final String kind; final List<MountedNode> children = new ArrayList<>(); boolean actionsDisabled;
        MountedNode(String raw, View v) { node = new JSONObject(raw); view = v; kind = node.optString("kind", "box"); }
        View contentView() { return view; }
    }
    final Context context = new Context(); final FrameLayout root = new FrameLayout();
    final Map<String, MountedNode> mountedById = new LinkedHashMap<>(); final Map<String, View> scrollViewsById = new LinkedHashMap<>();
    final List<DropEntry> dropZones = new ArrayList<>(); final List<String> sent = new ArrayList<>(); final List<Map<String, String>> sentValues = new ArrayList<>();
    BiConsumer<String, Map<String, String>> onAction = (a, v) -> { sent.add(a); sentValues.add(v); }; ActiveDrag activeDrag; boolean reduced; int plainDrops;
    float dpFloat(double v) { return (float) v; } static int parseHexColor(String h, int fb) { return fb; } static String spokenName(String v) { return v == null ? "" : v.trim(); }
    boolean isReducedMotion() { return reduced; } void dispatchDrop(DropEntry t, String p, int c, boolean r) { plainDrops++; }
    static Map<String, String> decodeValues(JSONObject o) { Map<String, String> r = new HashMap<>(); if (o != null) o.map.forEach((k, v) -> r.put(k, String.valueOf(v))); return r; }
    boolean viewScreenRect(View v, float[] o) { if (v == null || v.width <= 0 || v.height <= 0) return false; o[0] = v.left; o[1] = v.top; o[2] = v.left + v.width; o[3] = v.top + v.height; return true; }
    static List<String> titles(List<NodeAction> as) { List<String> o = new ArrayList<>(); for (NodeAction a : as) o.add(a.title); return o; }

    MountedNode column(String id, float left, String... cards) {
        Named stack = new Named("cards-" + id); stack.left = left; stack.top = 40; stack.width = 100; stack.height = 360;
        MountedNode container = new MountedNode("{\"id\":\"cards-" + id + "\",\"kind\":\"vstack\"}", stack);
        mountedById.put("cards-" + id, container);
        for (String card : cards) addCard(container, card);
        Named zoneView = new Named("column-" + id); zoneView.left = left; zoneView.top = 0; zoneView.width = 100; zoneView.height = 400;
        dropZones.add(new DropEntry("column-" + id, zoneView, new JSONObject("{\"action\":\"move\",\"values\":{\"column\":\"" + id + "\"},\"positions\":{\"containerId\":\"cards-" + id + "\",\"beforeLabel\":\"Drop before this card\"}}"), false, id));
        return container;
    }
    MountedNode addCard(MountedNode container, String id) {
        Named v = new Named(id); ViewGroup stack = (ViewGroup) container.view; stack.addView(v, new ViewGroup.LayoutParams(1, 1));
        MountedNode card = new MountedNode("{\"id\":\"card-" + id + "\",\"kind\":\"box\",\"gestures\":{\"draggable\":{\"payload\":\"" + id + "\",\"moveLabel\":\"Move card\",\"moveHint\":\"Card picked up.\"}}}", v);
        container.children.add(card); mountedById.put("card-" + id, card); layout(container); return card;
    }
    // Cards stack from the top of their container, 40 tall with a 10 gap.
    void layout(MountedNode container) { ViewGroup stack = (ViewGroup) container.view; for (int i = 0; i < stack.kids.size(); i++) { View k = stack.kids.get(i); k.left = stack.left; k.top = stack.top + i * 50; } }

    public static void main(String[] args) {
        ViewBoardFixture f = new ViewBoardFixture();
        MountedNode todo = f.column("todo", 0, "a", "b", "c"), done = f.column("done", 120);
        ViewGroup todoStack = (ViewGroup) todo.view, doneStack = (ViewGroup) done.view;
        DropEntry todoZone = f.dropZones.get(0), doneZone = f.dropZones.get(1);
        View a = f.mountedById.get("card-a").view, b = f.mountedById.get("card-b").view, c = f.mountedById.get("card-c").view;

        // Under the finger: between b and c is before the middle of c.
        f.boardBegin(new JSONObject("{\"payload\":\"a\"}"), () -> {});
        f.boardTrack(a, todoZone, 50, 150);
        check(f.dropLineView != null && f.dropLineView.parent == f.root, "the insertion line shows while a place is hovered");
        check(f.boardDrop(a, todoZone, "a", false, 50, 150), "a positional target takes the drop");
        f.boardEnd();
        check(f.dropLineView == null, "the line leaves with the drag");
        check(f.sent.equals(List.of("move")) && f.sentValues.get(0).equals(Map.of("column", "todo", "dragPayload", "a", "dropTarget", "column-todo", "count", "1", "remove", "false", "dropBefore", "card-c", "dropAfter", "card-b")), "values: " + f.sentValues);
        check(todoStack.order().equals("b a c"), "the node sits in its new place while the action runs: " + todoStack.order());
        // Go's tree is the authority: before it is applied the node is back where the mounted tree has it.
        f.restorePendingPlacement(false);
        check(todoStack.order().equals("a b c") && a.alpha == 1f, "restored without animation: " + todoStack.order());

        // Its own place, from either side, sends nothing and moves nothing.
        f.layout(todo);
        check(f.boardDrop(b, todoZone, "b", false, 50, 95) && f.boardDrop(b, todoZone, "b", false, 50, 125) && f.boardDrop(c, todoZone, "c", false, 50, 399), "handled");
        f.boardBegin(new JSONObject("{\"payload\":\"b\"}"), () -> {}); f.boardTrack(b, todoZone, 50, 95); f.boardEnd();
        check(f.sent.size() == 1 && todoStack.order().equals("a b c") && f.dropLineView == null, "a drop in place: " + f.sent.size());

        // An empty column takes the node with no neighbors; a refused action puts it back.
        check(f.boardDrop(a, doneZone, "a", false, 170, 300), "empty column");
        check(f.sentValues.get(1).equals(Map.of("column", "done", "dragPayload", "a", "dropTarget", "column-done", "count", "1", "remove", "false", "dropBefore", "", "dropAfter", "")), "empty values: " + f.sentValues.get(1));
        check(todoStack.order().equals("b c") && doneStack.order().equals("a"), "moved to the empty column");
        f.actionRejected();
        check(todoStack.order().equals("a b c") && doneStack.order().isEmpty() && a.alpha == 0.35f && a.animator.alpha == 1f, "a refused move returns, fading in");
        f.reduced = true; a.alpha = 1f; f.boardDrop(a, doneZone, "a", false, 170, 300); f.actionRejected();
        check(a.alpha == 1f && todoStack.order().equals("a b c"), "with reduced motion it returns at once");
        // A card with its own opacity fades back to it, not to full.
        f.reduced = false; a.alpha = 0.6f; f.boardDrop(a, doneZone, "a", false, 170, 300); f.actionRejected();
        check(Math.abs(a.alpha - 0.21f) < 0.001f && a.animator.alpha == 0.6f && todoStack.order().equals("a b c"), "a refused move fades in to the card's own opacity: " + a.alpha + " to " + a.animator.alpha);
        // Dropped again in the middle of that fade: its own opacity is still what it goes back to.
        a.alpha = 0.4f; f.boardDrop(a, doneZone, "a", false, 170, 300);
        check(a.alpha == 0.6f && a.animator.alpha == -1f, "a new drop ends the fade at the card's opacity: " + a.alpha);
        f.reduced = true; f.actionRejected(); check(a.alpha == 0.6f && todoStack.order().equals("a b c"), "and it comes back with it: " + a.alpha);
        f.reduced = false; f.boardDrop(a, doneZone, "a", false, 170, 300); f.actionRejected(); a.animator.finish();
        check(a.alpha == 0.6f && f.fadingBack == null, "the finished fade is forgotten");
        // Go changes the opacity afterwards; the next refused move goes back to the new one.
        a.alpha = 0.9f; f.boardDrop(a, doneZone, "a", false, 170, 300); f.actionRejected(); a.animator.finish();
        check(a.alpha == 0.9f, "the opacity before the lift is read each time: " + a.alpha);
        a.alpha = 1f; f.reduced = true;
        // The host keeps what stands for a placement with its action and names it when that action is refused.
        Object[] handed = {null}; BiConsumer<String, Map<String, String>> plainSend = f.onAction;
        f.onAction = (act, vals) -> { handed[0] = f.dispatchedPlacement(); plainSend.accept(act, vals); };
        check(f.dispatchedPlacement() == null, "no placement outside a drop");
        f.boardDrop(a, doneZone, "a", false, 170, 300); Object first = handed[0];
        check(first != null && f.dispatchedPlacement() == null && doneStack.order().equals("a"), "a positional drop hands its placement over with the action");
        Map<String, View> anchors = new HashMap<>(); f.collectNodeViews(anchors);
        check(!anchors.containsKey("card-a") && anchors.get("card-b") == b, "a card shown early marks no reading place: " + anchors.keySet());
        f.boardDrop(b, doneZone, "b", false, 170, 300); Object later = handed[0];
        check(later != first && todoStack.order().equals("a c") && doneStack.order().equals("b"), "a later drop replaces the earlier placement: " + todoStack.order());
        f.placementRejected(first); check(doneStack.order().equals("b"), "refusing the earlier action leaves the later drop where it is");
        f.placementRejected(later); check(todoStack.order().equals("a b c") && doneStack.order().isEmpty(), "refusing its own action puts it back");
        anchors.clear(); f.collectNodeViews(anchors); check(anchors.get("card-a") == a && anchors.get("card-b") == b, "a card that went back marks it again");
        f.placementRejected(later); f.placementRejected(null); check(todoStack.order().equals("a b c"), "once");
        // Go kept its tree: the node goes back without a fade.
        f.reduced = false; f.boardDrop(a, doneZone, "a", false, 170, 300); f.settlePlacement();
        check(todoStack.order().equals("a b c") && a.alpha == 1f && a.animator.alpha == -1f, "settled in place, no fade: " + a.alpha);
        f.reduced = true; f.onAction = plainSend;
        // A removal and a plain target are not positional drops.
        check(!f.boardDrop(a, todoZone, "a", true, 50, 150), "a removal stays a plain drop");
        DropEntry plain = new DropEntry("bin", new Named("bin"), new JSONObject("{\"action\":\"discard\"}"), false, "");
        check(!f.boardDrop(a, plain, "a", false, 50, 150) && f.slotFor(plain, a, 0, 0, -1, false) == null, "a target without positions");
        // A target whose container left the tree takes no positional drop.
        f.mountedById.remove("cards-done"); check(!f.boardDrop(a, doneZone, "a", false, 170, 300), "missing container"); f.mountedById.put("cards-done", done);
        f.sent.clear(); f.sentValues.clear();

        // TalkBack: Drop on a column is its end; Move picks up; every other card offers both sides.
        MountedNode cardA = f.mountedById.get("card-a"), cardB = f.mountedById.get("card-b"), cardC = f.mountedById.get("card-c");
        f.dropFromAction(cardC, todoZone, "c");
        check(f.sent.isEmpty(), "the last card dropped on its own column stays");
        f.dropFromAction(cardA, doneZone, "a");
        check(f.sentValues.get(0).get("dropBefore").isEmpty() && f.sentValues.get(0).get("dropAfter").isEmpty() && doneStack.order().equals("a"), "drop on the empty column");
        f.restorePendingPlacement(false);
        // Go moved a into Done.
        todoStack.removeView(a); todo.children.remove(cardA); doneStack.addView(a, new ViewGroup.LayoutParams(1, 1)); done.children.add(cardA); f.layout(todo); f.layout(done);
        f.dropFromAction(cardB, plain, "b"); check(f.plainDrops == 1, "a plain target keeps the plain drop");
        List<NodeAction> actions = new ArrayList<>();
        f.appendMoveActions(cardB, cardB.node.optJSONObject("gestures"), actions);
        check(titles(actions).equals(List.of("Move card")), "move: " + titles(actions));
        actions.get(0).run.run();
        check(f.pickedUp == cardB && f.root.announced.equals(List.of("Card picked up.")) && f.root.events == 1, "picked up and announced");
        actions.clear(); f.appendMoveActions(cardB, cardB.node.optJSONObject("gestures"), actions);
        check(titles(actions).equals(List.of("Cancel move")), "the picked-up card offers the way back: " + titles(actions));
        actions.clear(); f.appendMoveActions(cardA, cardA.node.optJSONObject("gestures"), actions);
        check(titles(actions).equals(List.of("Move card", "Drop before this card", "Drop after")), "another card offers both sides: " + titles(actions));
        f.sent.clear(); f.sentValues.clear();
        actions.get(1).run.run();
        check(f.pickedUp == null && f.sentValues.get(0).equals(Map.of("column", "done", "dragPayload", "b", "dropTarget", "column-done", "count", "1", "remove", "false", "dropBefore", "card-a", "dropAfter", "")) && doneStack.order().equals("b a"), "drop before: " + f.sentValues + " " + doneStack.order());
        f.restorePendingPlacement(false);
        // Drop after its own upper neighbor is the same place.
        f.pickedUp = cardC; actions.clear(); f.appendMoveActions(cardB, cardB.node.optJSONObject("gestures"), actions);
        f.sent.clear(); actions.get(2).run.run();
        check(f.sent.isEmpty() && f.pickedUp == null, "the same place sends nothing");
        f.pickedUp = cardC; actions.clear(); f.appendMoveActions(cardB, cardB.node.optJSONObject("gestures"), actions); actions.get(1).run.run();
        Map<String, String> own = f.sentValues.get(f.sentValues.size() - 1);
        check(own.get("dropBefore").equals("card-b") && own.get("dropAfter").isEmpty() && own.get("column").equals("todo") && todoStack.order().equals("c b"), "drop before in its own column: " + own);
        f.restorePendingPlacement(false);
        // A picked-up node that left the tree offers nothing.
        f.pickedUp = cardC; f.mountedById.remove("card-c"); actions.clear(); f.appendMoveActions(cardB, cardB.node.optJSONObject("gestures"), actions);
        check(titles(actions).equals(List.of("Move card")), "a stale pick-up: " + titles(actions));
        f.mountedById.put("card-c", cardC); f.pickedUp = null;
        // Without a positional target there is no Move action.
        f.dropZones.clear(); actions.clear(); f.appendMoveActions(cardB, cardB.node.optJSONObject("gestures"), actions);
        check(actions.isEmpty(), "no positional target, no move action");

        // A refresh that reorders the children of a container while one of them is held: the others
        // move around it, because taking the held one out would cancel its touch and end the drag.
        Named lane = new Named("lane"); Map<String, MountedNode> laneNodes = new LinkedHashMap<>();
        for (String id : new String[]{"a", "b", "c", "d"}) { MountedNode n = new MountedNode("{\"id\":\"" + id + "\"}", new Named(id)); lane.addView(n.view, new ViewGroup.LayoutParams(1, 1)); laneNodes.put(id, n); }
        Function<String, List<MountedNode>> pick = order -> { List<MountedNode> out = new ArrayList<>(); for (String id : order.split(" ")) out.add(laneNodes.get(id)); return out; };
        ViewGroup.LayoutParams fresh = new ViewGroup.LayoutParams(2, 2);
        View heldC = laneNodes.get("c").view; heldC.touched = true;
        f.activeDrag = new ActiveDrag(false, false, 1, null, null); f.activeDrag.source = heldC;
        for (String order : new String[]{"b c a d", "c a b d", "d a b c", "a b c d", "d c b a", "c d a b"}) {
            f.syncContainerChildren(lane, pick.apply(order), i -> fresh);
            check(lane.order().equals(order) && heldC.touchCancels == 0 && heldC.touched, "reordered to " + order + " around the held card: " + lane.order() + ", cancels " + heldC.touchCancels);
        }
        check(heldC.params == fresh && laneNodes.get("a").view.params == fresh, "every child gets its layout params");
        // The drag source may be a view inside the child.
        Named grip = new Named("grip"); ((ViewGroup) laneNodes.get("d").view).addView(grip, new ViewGroup.LayoutParams(1, 1));
        heldC.touched = false; View heldD = laneNodes.get("d").view; heldD.touched = true; f.activeDrag.source = grip;
        f.syncContainerChildren(lane, pick.apply("d a b c"), i -> fresh); f.syncContainerChildren(lane, pick.apply("a d c b"), i -> fresh);
        check(lane.order().equals("a d c b") && heldD.touchCancels == 0, "the child that holds the source stays in: " + lane.order());
        // A new sibling arrives and one leaves under the held child.
        laneNodes.put("x", new MountedNode("{\"id\":\"x\"}", new Named("x")));
        f.syncContainerChildren(lane, pick.apply("x b d c"), i -> fresh);
        check(lane.order().equals("x b d c") && heldD.touchCancels == 0 && laneNodes.get("a").view.parent == null, "siblings come and go around it: " + lane.order());
        // The held child itself left the tree: it is taken out, and its touch ends with it.
        f.syncContainerChildren(lane, pick.apply("x b c"), i -> fresh);
        check(lane.order().equals("x b c") && heldD.touchCancels == 1, "a held child Go removed is removed");
        // With no drag every child simply takes its place.
        f.activeDrag = null; f.syncContainerChildren(lane, pick.apply("c b x"), i -> fresh); check(lane.order().equals("c b x"), "no drag: " + lane.order());

        // Edge scrolling: the page is the screen's scroll, the row and a column are the tree's.
        f.root.left = 0; f.root.top = 0; f.root.width = 400; f.root.height = 800;
        ScrollView page = new ScrollView(); page.width = 400; page.height = 800; page.max = 500; f.root.parent = page;
        HorizontalScrollView row = new HorizontalScrollView(); row.left = 16; row.top = 100; row.width = 368; row.height = 600; row.max = 300; row.parent = f.root;
        ScrollView inner = new ScrollView(); inner.left = 16; inner.top = 100; inner.width = 100; inner.height = 600; inner.max = 50; inner.parent = row;
        f.scrollViewsById.put("row", row); f.scrollViewsById.put("inner", inner);
        f.boardX = 50; f.boardY = 400; check(!f.edgeScrollStep(0.016f) && row.at == 0 && page.at == 0 && inner.at == 0, "nothing scrolls in the middle");
        f.boardX = 396; f.boardY = 400; check(f.edgeScrollStep(0.016f) && row.at > 0 && page.at == 0, "past the row's padded edge the row scrolls: " + row.at);
        int slow = 0, fast = 0; row.at = 0; f.boardX = 340; f.edgeScrollStep(0.016f); slow = row.at; row.at = 0; f.boardX = 380; f.edgeScrollStep(0.016f); fast = row.at;
        check(fast > slow && slow > 0, "faster nearer the edge: " + slow + " then " + fast);
        row.at = row.max; check(!f.edgeScrollStep(0.016f), "it stops at the end");
        // The inner column scrolls first; at its end the page takes over.
        f.boardX = 50; f.boardY = 690; check(f.edgeScrollStep(0.016f) && inner.at > 0 && page.at == 0, "the innermost area moves first");
        inner.at = inner.max; f.boardY = 790; check(f.edgeScrollStep(0.016f) && page.at > 0, "at its end the outer area takes over");
        f.boardY = 110; inner.at = 0; page.at = 0; row.at = 0; check(!f.edgeScrollStep(0.016f), "nothing scrolls back past the start");
        // The frame loop stops with the drag.
        f.boardBegin(new JSONObject("{\"payload\":\"a\",\"edgeScroll\":true}"), () -> {});
        check(f.root.frames.size() == 1, "a frame is requested");
        f.boardEnd(); check(f.root.frames.isEmpty() && f.boardEdgeTick == null, "and cancelled when the drag ends");
        f.boardBegin(new JSONObject("{\"payload\":\"a\"}"), () -> {}); check(f.root.frames.isEmpty(), "no edge scrolling unless the source asks"); f.boardEnd();
        // While a drag is held, losing the window's focus (a call, the home gesture, another app) cancels it; a rotation does too.
        int[] cancels = {0}; f.activeDrag = new ActiveDrag(false, false, 1, null, null); f.activeDrag.onCancel = () -> { cancels[0]++; f.activeDrag = null; };
        f.boardBegin(new JSONObject("{\"payload\":\"a\"}"), () -> {}); check(f.root.observer.focus.size() == 1, "focus is watched during a drag");
        f.root.observer.focus.get(0).onWindowFocusChanged(true); check(cancels[0] == 0, "gaining focus changes nothing");
        f.root.observer.focus.get(0).onWindowFocusChanged(false); check(cancels[0] == 1 && f.root.observer.focus.isEmpty(), "losing focus cancels and stops watching");
        f.activeDrag = new ActiveDrag(false, false, 1, null, null); f.activeDrag.onCancel = () -> { cancels[0]++; f.activeDrag = null; };
        f.boardBegin(new JSONObject("{\"payload\":\"a\"}"), () -> {}); f.root.width = 800; f.boardTrack(new Named("x"), null, 10, 10);
        check(cancels[0] == 2, "a new width under a held drag cancels it");
    }
`+strings.Join(sections, "\n")+"\n}")
}

// The activity's reading-place code runs here against stand-ins: which row
// anchors the place, how a refresh puts it back, when a ScrollTo is new and
// how a screen opens at it, and that LoadEarlier runs once for each page near
// the top. The stand-ins attach, detach, share a window's observer and run a
// fling the way View, ViewTreeObserver and ScrollView do in Android 14.
func TestAndroidReadingPlaceAndLoadEarlier(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	board := readAndroidSource(t, "DragBoard.java")
	frame := strings.ReplaceAll(strings.Join([]string{
		androidJavaSection(t, activity, "        /**\n         * What a refresh needs to put the reader back", "        /** Scrolls the ScrollTo item"),
		androidJavaSection(t, activity, "        /** True when ScrollTo holds a value", "        void update() {"),
	}, "\n"), "GofastrActivity.this", "ReadingPlaceFixture.this")
	runAndroidJavaFixture(t, "ReadingPlaceFixture", `import java.util.*; import java.util.function.*;
class ReadingPlaceFixture {
`+androidJSONFixtureStubs+`    static class android { static class os { static class SystemClock { static long now = 5000L; static long uptimeMillis() { return now; } } }
        static class view { interface ViewParent { ViewParent getParent(); }
            // One for each window, and a floating one for a view outside a window that is merged in, and dies, when the view attaches.
            static class ViewTreeObserver {
                interface OnPreDrawListener { boolean onPreDraw(); } interface OnScrollChangedListener { void onScrollChanged(); }
                final List<OnPreDrawListener> preDraw = new ArrayList<>(); final List<OnScrollChangedListener> scrolled = new ArrayList<>(); boolean alive = true;
                boolean isAlive() { return alive; } void live() { if (!alive) throw new IllegalStateException("This ViewTreeObserver is not alive, call getViewTreeObserver() again"); }
                void addOnPreDrawListener(OnPreDrawListener l) { live(); preDraw.add(l); } void removeOnPreDrawListener(OnPreDrawListener l) { live(); preDraw.remove(l); }
                void addOnScrollChangedListener(OnScrollChangedListener l) { live(); scrolled.add(l); } void removeOnScrollChangedListener(OnScrollChangedListener l) { live(); scrolled.remove(l); }
                void merge(ViewTreeObserver o) { preDraw.addAll(o.preDraw); scrolled.addAll(o.scrolled); o.alive = false; }
                void draw() { for (OnPreDrawListener l : new ArrayList<>(preDraw)) l.onPreDraw(); } void scroll() { for (OnScrollChangedListener l : new ArrayList<>(scrolled)) l.onScrollChanged(); }
            } } }
    static class View implements android.view.ViewParent {
        interface OnAttachStateChangeListener { void onViewAttachedToWindow(View v); void onViewDetachedFromWindow(View v); }
        ViewGroup parent; int top, height = 80, invalidated; boolean shown = true;
        android.view.ViewTreeObserver window, floating; final List<OnAttachStateChangeListener> attachListeners = new ArrayList<>();
        public android.view.ViewParent getParent() { return parent; } int getHeight() { return height; } boolean isShown() { return shown; } void invalidate() { invalidated++; }
        void getLocationOnScreen(int[] o) { o[0] = 0; o[1] = screenTop(); } int screenTop() { return parent == null ? top : parent.screenTop() + top - (parent instanceof ScrollView ? ((ScrollView) parent).scrollY : 0); }
        boolean isAttachedToWindow() { return window != null; }
        android.view.ViewTreeObserver getViewTreeObserver() { if (window != null) return window; if (floating == null) floating = new android.view.ViewTreeObserver(); return floating; }
        void addOnAttachStateChangeListener(OnAttachStateChangeListener l) { attachListeners.add(l); } void removeOnAttachStateChangeListener(OnAttachStateChangeListener l) { attachListeners.remove(l); }
        // dispatchAttachedToWindow and dispatchDetachedFromWindow: the listeners run while the view still has its window.
        void attach(android.view.ViewTreeObserver w) { window = w; if (floating != null) { w.merge(floating); floating = null; } for (OnAttachStateChangeListener l : new ArrayList<>(attachListeners)) l.onViewAttachedToWindow(this); }
        void detach() { for (OnAttachStateChangeListener l : new ArrayList<>(attachListeners)) l.onViewDetachedFromWindow(this); window = null; }
    }
    static class ViewGroup extends View {
        final List<View> kids = new ArrayList<>();
        int getChildCount() { return kids.size(); } View getChildAt(int i) { return i >= 0 && i < kids.size() ? kids.get(i) : null; } int indexOfChild(View v) { return kids.indexOf(v); }
        <T extends View> T add(T v) { kids.add(v); v.parent = this; return v; }
    }
    // The scroller of a ScrollView: until it finishes, computeScroll puts its offset back on every frame.
    // This stand-in does not hold an offset to its range, so a limit seen here is the renderer's own.
    static class ScrollView extends ViewGroup {
        int scrollY, paddingTop, paddingBottom, scrollerY; boolean laidOut = true, scrolling; long lastScroll = -1000L;
        int getScrollY() { return scrollY; } void scrollBy(int dx, int dy) { scrollTo(0, scrollY + dy); } void scrollTo(int x, int y) { scrollY = y; }
        int getPaddingTop() { return paddingTop; } int getPaddingBottom() { return paddingBottom; } boolean isLaidOut() { return laidOut; }
        void fling(int to) { scrolling = true; scrollerY = to; } void frame() { if (scrolling) scrollY = scrollerY; }
        void smoothScrollBy(int dx, int dy) {
            long now = android.os.SystemClock.uptimeMillis();
            if (now - lastScroll > 250) { scrolling = true; scrollerY = scrollY + dy; } else { scrolling = false; scrollBy(dx, dy); }
            lastScroll = now;
        }
    }
    static class JSON { static Map<String, String> values(JSONObject o) { Map<String, String> r = new HashMap<>(); if (o != null) o.map.forEach((k, v) -> r.put(k, String.valueOf(v))); return r; } }
    static class Tree { final Map<String, View> nodes = new HashMap<>(); void collectNodeViews(Map<String, View> out) { out.putAll(nodes); } }
    Frame current; boolean canAct = true; final List<String> sent = new ArrayList<>(); final List<Map<String, String>> sentValues = new ArrayList<>(); Runnable lastRejected;
    final android.view.ViewTreeObserver window = new android.view.ViewTreeObserver();
    boolean canAct(Frame f) { return canAct && f == current; }
    void action(Frame f, String a, Map<String, String> extra, Runnable rejected) { sent.add(a); sentValues.add(extra); lastRejected = rejected; }
    int dp(int v) { return v; }
    class Frame {
        JSONObject screen = new JSONObject(); Tree viewTree; final ScrollView scroll = new ScrollView(); final ViewGroup content = scroll.add(new ViewGroup());
        boolean retired, nearBottom, didInitialAutoScroll, composerAutoScrollPending; View fullBleedHost, virtualListHost; int scrollY, bottoms; final List<String> revealed = new ArrayList<>();
        final Map<String, View> rowViews = new HashMap<>(); String appliedScrollKey = "", firedEarlierPage = ""; long earlierRetryAt;
        android.view.ViewTreeObserver.OnScrollChangedListener earlierListener; View.OnAttachStateChangeListener earlierAttach; View earlierRoot;
        ScrollView activeComposerScrollView() { return scroll; } boolean isScrollNearBottom() { return nearBottom; } ReadingPlace captureVirtualPlace() { return null; } View displayRoot() { return fullBleedHost != null ? fullBleedHost : scroll; }
        boolean revealScrollTarget(JSONObject target) { revealed.add(target.optString("id", "")); return true; }
        boolean consumeInitialComposerAutoScroll() { JSONObject c = screen.optJSONObject("composer"); if (didInitialAutoScroll || c == null || !c.optBoolean("autoScroll", false)) return false; didInitialAutoScroll = true; return true; }
        void scrollContentToBottom() { bottoms++; } void releaseComposerSettle() {} void restoreFocus() {}
        // Lays the rows out in this order, 80 tall each; a row that is not named leaves the list.
        void order(String... ids) {
            Map<String, View> old = new HashMap<>(rowViews); rowViews.clear(); content.kids.clear(); content.height = ids.length * 80;
            for (int i = 0; i < ids.length; i++) { View row = old.containsKey(ids[i]) ? old.get(ids[i]) : new View(); row.top = i * 80; content.add(row); rowViews.put(ids[i], row); }
        }
`+frame+`
    }
    static String[] ids(String prefix, int from, int to) { String[] out = new String[to - from]; for (int i = from; i < to; i++) out[i - from] = prefix + i; return out; }
    static String[] join(String[]... parts) { List<String> out = new ArrayList<>(); for (String[] p : parts) out.addAll(Arrays.asList(p)); return out.toArray(new String[0]); }
    Frame rows(int count) { Frame f = hidden(count); current = f; f.scroll.attach(window); return f; }
    // A screen that is built but not on display yet.
    Frame hidden(int count) { Frame f = new Frame(); f.scroll.height = 600; f.order(ids("r", 0, count)); return f; }
    public static void main(String[] args) {
        ReadingPlaceFixture h = new ReadingPlaceFixture();
        Frame f = h.rows(30);
        check(f.captureReadingPlace() == null, "at the very top there is no place to keep");
        f.scroll.scrollY = 430;
        Frame.ReadingPlace place = f.captureReadingPlace();
        check(place != null && place.key.equals("r6") && place.top == 50, "the first row that starts in view: " + (place == null ? "none" : place.key + "@" + place.top));
        check(Arrays.equals(place.ids, ids("r", 0, 30)), "every row is remembered in the order of its view, whatever order the map has");
        // Five earlier rows arrive above: every row moves down 400 and the area scrolls by as much.
        f.order(join(ids("e", 0, 5), ids("r", 0, 30)));
        f.restoreReadingPlace(place);
        check(f.scroll.scrollY == 830 && f.topIn(f.scroll, f.rowViews.get("r6")) == 50, "rows added above leave the row where it was: " + f.scroll.scrollY);
        // A row above grows by 37: the anchor is put back to the pixel.
        for (int i = 6; i < 30; i++) f.rowViews.get("r" + i).top += 37;
        f.content.height += 37;
        f.restoreReadingPlace(place);
        check(f.scroll.scrollY == 867, "a row above that changes height: " + f.scroll.scrollY);
        // The first row in view is gone and nothing else moved: nothing scrolls.
        f.rowViews.remove("r6"); f.restoreReadingPlace(place); check(f.scroll.scrollY == 867, "a missing anchor moves nothing");
        f.restoreReadingPlace(null); check(f.scroll.scrollY == 867, "no saved place");
        // At the end of an AutoScroll screen the reader follows new content instead.
        f.screen.put("composer", new JSONObject("{\"autoScroll\":true}")); f.nearBottom = true;
        check(f.captureReadingPlace() == null, "following the end keeps no place");
        f.nearBottom = false; check(f.captureReadingPlace() != null, "a reader in history keeps the place");
        // A hidden frame, or one that is not current, keeps none.
        h.current = null; check(f.captureReadingPlace() == null, "not the current screen"); h.current = f;

        // A refresh that reorders rows: the row that moved does not take the reader with it.
        Frame moved = h.rows(30); moved.scroll.scrollY = 430; place = moved.captureReadingPlace();
        moved.order(join(ids("r", 0, 6), ids("r", 7, 30), new String[]{"r6"})); moved.restoreReadingPlace(place);
        check(moved.scroll.scrollY == 350 && moved.topIn(moved.scroll, moved.rowViews.get("r7")) == 130, "the first row in view moved to the end: the next one stays put: " + moved.scroll.scrollY);
        moved = h.rows(30); moved.scroll.scrollY = 430; place = moved.captureReadingPlace();
        moved.order(join(new String[]{"r6"}, ids("r", 0, 6), ids("r", 7, 30))); moved.restoreReadingPlace(place);
        check(moved.scroll.scrollY == 430 && moved.topIn(moved.scroll, moved.rowViews.get("r7")) == 130, "moved to the top: " + moved.scroll.scrollY);
        moved = h.rows(30); moved.scroll.scrollY = 430; place = moved.captureReadingPlace();
        moved.order(join(ids("n", 0, 2), ids("r", 0, 6), ids("r", 7, 30))); moved.restoreReadingPlace(place);
        check(moved.scroll.scrollY == 510 && moved.topIn(moved.scroll, moved.rowViews.get("r7")) == 130, "removed while rows are added above: " + moved.scroll.scrollY);
        // Rows removed near the end: the offset stays inside what is left, with no blank space below.
        Frame ending = h.rows(30); ending.scroll.scrollY = 1790; place = ending.captureReadingPlace();
        check(place.key.equals("r23"), "near the end: " + place.key);
        ending.order(ids("r", 0, 24)); ending.restoreReadingPlace(place);
        check(ending.scroll.scrollY == 24 * 80 - 600, "held to the scroll range: " + ending.scroll.scrollY);
        // An earlier page that arrives during a fling: the fling is ended, or its next frame would undo the correction.
        Frame flung = h.rows(30); flung.scroll.scrollY = 430; place = flung.captureReadingPlace(); flung.scroll.fling(100);
        flung.restoreReadingPlace(place); check(flung.scroll.scrolling, "a refresh that moves nothing leaves a fling alone");
        flung.order(join(ids("e", 0, 5), ids("r", 0, 30))); flung.restoreReadingPlace(place); flung.scroll.frame();
        check(flung.scroll.scrollY == 830 && !flung.scroll.scrolling, "the place holds through the next frame of a fling: " + flung.scroll.scrollY);

        // With LoadEarlier the top is a place too: earlier rows land above it.
        Frame top = h.rows(10); top.screen.put("loadEarlier", new JSONObject("{\"action\":\"earlier\",\"page\":\"p2\",\"values\":{\"thread\":\"7\"}}"));
        check(top.captureReadingPlace() != null && top.captureReadingPlace().key.equals("r0"), "the top row anchors when an earlier page can load");
        // View nodes anchor the same way; a container that starts with its first child loses to the child.
        Frame nodes = h.rows(0); nodes.viewTree = new Tree(); nodes.scroll.scrollY = 100;
        ViewGroup list = nodes.content.add(new ViewGroup()); list.top = 100; list.height = 800; nodes.content.height = 900; nodes.viewTree.nodes.put("list", list);
        for (int i = 0; i < 5; i++) { View n = list.add(new View()); n.top = i * 160; n.height = 160; nodes.viewTree.nodes.put("m" + i, n); }
        check(nodes.captureReadingPlace().key.equals("m0"), "innermost node: " + nodes.captureReadingPlace().key);
        check(Arrays.equals(nodes.captureReadingPlace().ids, new String[]{"list", "m0", "m1", "m2", "m3", "m4"}), "a container comes before its children");

        // ScrollTo: a value is new once.
        check(!f.hasNewScrollTo(), "no ScrollTo");
        f.screen.put("scrollTo", new JSONObject("{\"id\":\"r9\",\"position\":\"center\"}"));
        check(f.hasNewScrollTo(), "a first value is new"); f.appliedScrollKey = f.scrollToKey(); check(!f.hasNewScrollTo(), "the same value on a refresh is not");
        f.screen.put("scrollTo", new JSONObject("{\"id\":\"r9\",\"position\":\"center\",\"token\":\"2\"}")); check(f.hasNewScrollTo(), "a new token is new");
        // On the screen in view a new value is scrolled to before the next frame, once.
        h.current = f; f.settleReadingPlace(null); check(f.revealed.isEmpty() && !f.hasNewScrollTo() && f.scroll.invalidated == 1, "scheduled for the next frame");
        h.window.draw(); check(f.revealed.equals(List.of("r9")) && h.window.preDraw.isEmpty(), "scrolled before the frame is drawn: " + f.revealed);
        f.settleReadingPlace(null); h.window.draw(); check(f.revealed.size() == 1, "the same value on a refresh moves nothing");

        // A screen that opens: its content is settled before it is on display, and show() settles it again once attached.
        Frame opening = h.hidden(30);
        opening.screen.put("composer", new JSONObject("{\"autoScroll\":true}")); opening.screen.put("scrollTo", new JSONObject("{\"id\":\"r9\"}"));
        opening.screen.put("loadEarlier", new JSONObject("{\"action\":\"earlier\",\"page\":\"o1\"}"));
        opening.settleReadingPlace(null);
        check(opening.hasNewScrollTo() && opening.appliedScrollKey.isEmpty() && h.window.preDraw.isEmpty(), "a ScrollTo stays new until the screen can scroll");
        h.current = opening; opening.scroll.attach(h.window); h.sent.clear(); opening.restoreShownState();
        check(opening.bottoms == 0 && opening.didInitialAutoScroll, "a new ScrollTo wins over opening at the newest content");
        check(opening.revealed.isEmpty() && !opening.hasNewScrollTo(), "the scroll waits for the frame");
        h.window.draw();
        check(opening.revealed.equals(List.of("r9")), "the screen opens at the item: " + opening.revealed);
        check(h.sent.equals(List.of("earlier")), "and the first LoadEarlier check runs: " + h.sent);
        opening.restoreShownState(); h.window.draw(); check(opening.revealed.size() == 1 && opening.bottoms == 0, "coming back to the screen does not scroll to it again");
        Frame newest = h.hidden(30); newest.screen.put("composer", new JSONObject("{\"autoScroll\":true}")); newest.settleReadingPlace(null);
        h.current = newest; newest.scroll.attach(h.window); newest.restoreShownState(); h.window.draw();
        check(newest.bottoms == 1 && newest.revealed.isEmpty(), "without a ScrollTo an AutoScroll screen opens at the newest content");
        Frame plain = h.hidden(30); plain.scrollY = 240; plain.settleReadingPlace(null); h.current = plain; plain.scroll.attach(h.window); plain.restoreShownState();
        check(plain.scroll.scrollY == 240 && plain.bottoms == 0, "any other screen opens where it was");
        h.current = null; plain.scroll.scrollY = 0; plain.restoreShownState(); check(plain.scroll.scrollY == 0, "a screen that is no longer on display is left alone");

        // LoadEarlier: once for each page, near the top, when the screen can act.
        h.sent.clear(); h.sentValues.clear();
        h.current = top; top.scroll.scrollY = 900; top.checkLoadEarlier(); check(h.sent.isEmpty(), "nothing away from the top");
        top.scroll.scrollY = 120; h.canAct = false; top.checkLoadEarlier(); check(h.sent.isEmpty(), "nothing while the screen is busy");
        h.canAct = true; top.checkLoadEarlier();
        check(h.sent.equals(List.of("earlier")) && h.sentValues.get(0).equals(Map.of("thread", "7", "earlierPage", "p2")), "the page is asked for: " + h.sentValues);
        top.checkLoadEarlier(); top.scroll.scrollY = 0; top.checkLoadEarlier(); check(h.sent.size() == 1, "once for each page");
        // A refused run may try again after a pause, not at once.
        h.lastRejected.run(); top.checkLoadEarlier(); check(h.sent.size() == 1, "no retry at once");
        android.os.SystemClock.now += 2500; top.checkLoadEarlier(); check(h.sent.size() == 2, "one retry after the pause");
        top.screen.put("loadEarlier", new JSONObject("{\"action\":\"earlier\",\"page\":\"p3\"}")); top.checkLoadEarlier();
        check(h.sent.size() == 3 && h.sentValues.get(2).equals(Map.of("earlierPage", "p3")), "the next page runs once more");
        top.screen.put("loadEarlier", new JSONObject("{\"action\":\"earlier\",\"page\":\"\"}")); top.checkLoadEarlier(); check(h.sent.size() == 3, "an empty page turns the hook off");
        top.screen.put("loadEarlier", new JSONObject("{\"action\":\"earlier\",\"page\":\"p4\"}")); top.retired = true; top.checkLoadEarlier(); check(h.sent.size() == 3, "a retired screen asks for nothing");

        // The scroll listener is on the window's observer only while the screen is attached, and is gone once it is closed.
        ReadingPlaceFixture w = new ReadingPlaceFixture();
        Frame watched = w.hidden(10); watched.screen.put("loadEarlier", new JSONObject("{\"action\":\"earlier\",\"page\":\"p1\"}"));
        watched.watchEarlier(); watched.watchEarlier(); check(w.window.scrolled.isEmpty(), "nothing is watched before the screen is attached");
        w.current = watched; watched.scroll.attach(w.window); check(w.window.scrolled.size() == 1, "watched once attached: " + w.window.scrolled.size());
        w.window.scroll(); check(w.sent.equals(List.of("earlier")), "scrolling near the top asks for the page: " + w.sent);
        watched.scroll.detach(); check(w.window.scrolled.isEmpty(), "a hidden screen leaves nothing on the window");
        watched.scroll.attach(w.window); check(w.window.scrolled.size() == 1, "and watches again when it comes back");
        watched.scroll.detach(); watched.unwatchEarlier();
        check(w.window.scrolled.isEmpty() && watched.scroll.attachListeners.isEmpty() && watched.earlierListener == null, "a closed screen is not held by the window");
        watched.scroll.attach(w.window); check(w.window.scrolled.isEmpty(), "and does not come back");
        Frame open = w.rows(10); open.screen.put("loadEarlier", new JSONObject("{\"action\":\"earlier\",\"page\":\"p1\"}")); open.watchEarlier();
        int before = w.window.scrolled.size(); open.unwatchEarlier(); check(before == 1 && w.window.scrolled.isEmpty(), "closed while on display");

        // A full-bleed screen shows another view than its outer scroll area, which never gets a window, and a refresh can switch between the two.
        ReadingPlaceFixture b = new ReadingPlaceFixture();
        Frame bleed = b.hidden(10); bleed.fullBleedHost = new View(); bleed.scroll.scrollY = 900;
        bleed.screen.put("loadEarlier", new JSONObject("{\"action\":\"earlier\",\"page\":\"p1\"}")); bleed.settleReadingPlace(null);
        b.current = bleed; bleed.fullBleedHost.attach(b.window); bleed.restoreShownState(); b.window.draw();
        check(b.sent.isEmpty() && b.window.scrolled.size() == 1, "a full-bleed screen is watched: " + b.window.scrolled.size());
        bleed.scroll.scrollY = 40; b.window.scroll(); check(b.sent.equals(List.of("earlier")), "scrolling it to the top asks for the page: " + b.sent);
        View host = bleed.fullBleedHost; bleed.fullBleedHost = null; bleed.settleReadingPlace(null);
        check(b.window.scrolled.isEmpty() && host.attachListeners.isEmpty(), "the view it no longer shows is let go");
        host.detach(); bleed.scroll.attach(b.window); check(b.window.scrolled.size() == 1, "and the one it shows now is watched");
        bleed.unwatchEarlier(); check(b.window.scrolled.isEmpty() && bleed.scroll.attachListeners.isEmpty() && bleed.earlierRoot == null, "a closed full-bleed screen is not held");
    }
    static `+board[strings.Index(board, "final class DragBoard"):]+`
}`)
}

// A long list is drawn by a ListView, which keeps its position, not its row.
func TestAndroidVirtualListKeepsPlaceAndFooter(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	frame := strings.ReplaceAll(strings.Join([]string{
		androidJavaSection(t, activity, "        final class ReadingPlace {", "        Map<String,View> readingItems() {"),
		androidJavaSection(t, activity, "        private static final int VIRTUAL_LIST_THRESHOLD", "        void syncVirtualListInteractive("),
		androidJavaSection(t, activity, "        private void ensureVirtualListHost() {", "        /** The controls above a virtual list."),
		androidJavaSection(t, activity, "        View displayRoot() {", "        final RichText richText"),
		androidJavaSection(t, activity, "        /** The controls above a virtual list.", "        private final class VirtualRowHolder {"),
	}, "\n"), "GofastrActivity.this", "VirtualListFixture.this")
	update := androidJavaSection(t, activity, "            // Another list host moves the search box", "            if(list!=null && list.optJSONObject(\"grid\")!=null) {") +
		"                renderVirtualOrPlain(list);\n" +
		androidJavaSection(t, androidJavaSection(t, activity, "        void update() {", "        boolean consumeInitialComposerAutoScroll() {"), "            syncPictureInPictureLayout();", "            settleReadingPlace(readingPlace);")
	feedback := androidJavaSection(t, activity, "        if(response.has(\"haptic\"))", "        if (response.has(\"composerInsert\")")
	runAndroidJavaFixture(t, "VirtualListFixture", `import java.util.*; import java.util.function.*;
class VirtualListFixture {
`+strings.Replace(androidJSONFixtureStubs, "        String optString(", "        String optString(String k) { return optString(k, \"\"); } boolean optBoolean(String k) { return optBoolean(k, false); }\n        String optString(", 1)+`    static class android { static class os { static class Build { static class VERSION { static final int SDK_INT = 35; } } } static class view { static class HapticFeedbackConstants { static final int CONFIRM = 16, VIRTUAL_KEY = 1; } }
        static class text { static class TextUtils { enum TruncateAt { END } } } }
    static class Gravity { static final int CENTER = 17; } static class Color { static final int TRANSPARENT = 0; } static class ColorDrawable { ColorDrawable(int c) {} }
    static class Typeface { static final int BOLD = 1; } static class Appearance { enum Tone { SURFACE, SECONDARY } void apply(View v, Tone t) {} Object icon(String n, int c, int s) { return null; } }
    static class View {
        static final int GONE = 8, VISIBLE = 0, IMPORTANT_FOR_ACCESSIBILITY_NO = 2; int top, height = 80, visibility, heightSpec, haptics; View parent; final List<String> said = new ArrayList<>();
        boolean performHapticFeedback(int kind) { haptics++; return true; } void announceForAccessibility(String s) { said.add(s); } View root() { return parent == null ? this : parent.root(); }
        static class MeasureSpec { static final int UNSPECIFIED = 0, EXACTLY = 1 << 30, AT_MOST = 2 << 30; static int getMode(int s) { return s & (3 << 30); } static int getSize(int s) { return s & ~(3 << 30); } static int makeMeasureSpec(int n, int m) { return n | m; } }
        View getParent() { return parent; } int getTop() { return top; } int getHeight() { return height; } void setVisibility(int v) { visibility = v; } void setPadding(int l, int t, int r, int b) {} void setImportantForAccessibility(int v) {}
        void onMeasure(int w, int h) { heightSpec = h; }
    }
    // A view that leaves the window loses the focus, as removeView does.
    static View focus; static ViewGroup window = new ViewGroup(); static void blur() { if (focus != null && focus.root() != window) focus = null; }
    static class TextView extends View { String text = ""; void setText(String t) { text = t; } void setTypeface(Object f, int s) {} void setGravity(int g) {} void setCompoundDrawables(Object a, Object b, Object c, Object d) {} }
    static class ViewGroup extends View {
        final List<View> kids = new ArrayList<>(); int getChildCount() { return kids.size(); } View getChildAt(int i) { return i >= 0 && i < kids.size() ? kids.get(i) : null; } int indexOfChild(View v) { return kids.indexOf(v); }
        void addView(View v) { kids.add(v); v.parent = this; } void addView(View v, Object params) { addView(v); } void removeView(View v) { kids.remove(v); v.parent = null; blur(); } void removeAllViews() { for (View v : kids) v.parent = null; kids.clear(); blur(); } void setGravity(int g) {}
    }
    static class LinearLayout extends ViewGroup { static class LayoutParams { LayoutParams(int w, int h) {} LayoutParams(int w, int h, float weight) {} } }
    static class FrameLayout extends ViewGroup { static class LayoutParams { LayoutParams(int w, int h) {} } } static class ScrollView extends FrameLayout { ScrollView(Object context) {} }
    // Like ListView, new data leaves the first position and its offset alone.
    static class ListView extends ViewGroup {
        int first, offset, moves; View footer; VirtualListAdapter adapter; ListView(Object context) { height = 400; }
        boolean isLaidOut() { return true; } int getPaddingTop() { return 0; } int getPaddingBottom() { return 0; } int getFirstVisiblePosition() { return first; }
        void setDivider(Object d) {} void setDividerHeight(int h) {} void setSelector(Object d) {} void setClipToPadding(boolean b) {} void setItemsCanFocus(boolean b) {} void addFooterView(View v, Object data, boolean selectable) { footer = v; } void setAdapter(VirtualListAdapter a) { adapter = a; }
        void setSelectionFromTop(int position, int y) { moves++; first = position; offset = y; layout(); }
        void layout() { while (offset > 0 && first > 0) { first--; offset -= 80; } kids.clear(); for (int i = first, y = offset; i < adapter.items.size() && y < height; i++, y += 80) { View row = new View(); row.top = y; addView(row); } }
        String at(int y) { for (int i = 0; i < kids.size(); i++) if (kids.get(i).top == y) return adapter.items.get(first + i).rowId; return "none"; }
    }
    static class VirtualListAdapter { List<SectionedLists.FlatItem> items = new ArrayList<>(); void update(List<SectionedLists.FlatItem> next, boolean show, String key, Set<String> selected, String reorder, boolean interactive) { items = next; } }
    static class JSON { static JSONArray array(JSONObject o, String k) { JSONArray a = o.optJSONArray(k); return a == null ? new JSONArray() : a; } }
    static class SectionedLists {
        static class FlatItem { static final int KIND_SECTION = 0, KIND_ROW = 1; final int kind; final String rowId; FlatItem(int k, String id) { kind = k; rowId = id; } }
        static List<FlatItem> flattenItems(JSONObject list, List<JSONObject> rows) { List<FlatItem> out = new ArrayList<>(); for (String id : list.optString("ids", "").split(" ")) if (!id.isEmpty()) { out.add(new FlatItem(id.startsWith("s") ? 0 : 1, id)); rows.add(new JSONObject()); } return out; }
        static int totalRowCount(JSONObject list) { return flattenItems(list, new ArrayList<>()).size(); }
        static LinkedHashSet<String> reconcileSelection(JSONObject s, List<JSONObject> rows, Map<String, String> values) { return new LinkedHashSet<>(); } void setInteractiveListener(Consumer<Boolean> l) {}
    }
`+androidJavaSection(t, readAndroidSource(t, "DragBoard.java"), "final class DragBoard {", "\n}\n")+`}
    Appearance appearance = new Appearance(); int dp(int v) { return v; } int accent() { return 0; } boolean canAct(Frame f) { return true; } void refresh(Frame f) {} void identify(View v, String id) {}
    LinearLayout column() { return new LinearLayout(); } TextView text(String s, int size) { TextView v = new TextView(); v.text = s; return v; } TextView sectionLabel(String s) { return text(s, 12); } TextView button(String s, String id, Consumer<View> run) { return text(s, 14); }
    Frame current; static View retained; final List<String> acked = new ArrayList<>(); void ack(JSONObject reply, String id, String capability, String status) { acked.add(capability + " " + status); }
    void syncDisplayRoot(Frame f) { if (f.displayRoot().parent != window) { window.removeAllViews(); window.addView(f.displayRoot()); } }
    void applyFeedback(Frame f, JSONObject response, JSONObject reply, Map<String, String> effects) {
`+feedback+`    }
    class Frame {
        JSONObject screen = new JSONObject(), editor; View composerHost, fullBleedHost; final ScrollView scroll = new ScrollView(null); String said = ""; void status(String s) { said = s; }
        void syncPictureInPictureLayout() {} boolean shouldAutoScrollOnRefresh(JSONObject c) { return false; } void scrollContentToBottom() {}
        void rememberFocus() { retained = focus; } void restoreFocus() { if (retained != null && retained.root() == window) focus = retained; }
        void renderVirtualOrPlain(JSONObject list) { if (isVirtualListScreen(list)) renderVirtualList(list, null); }
        void update(JSONObject list) { boolean keepTable = false;
`+update+`        }
        LinearLayout virtualListHost, virtualListTop, virtualFooterBox; ListView virtualListView; TextView virtualListHeader; View virtualEmptyView; VirtualListAdapter virtualListAdapter; final SectionedLists listRenderer = new SectionedLists();
        final LinearLayout content = new LinearLayout(), rows = new LinearLayout(); final Map<String, View> rowViews = new HashMap<>(); final Map<String, String> values = new HashMap<>(); boolean selectionMode; long revision; void syncVirtualListInteractive(boolean b) {}
`+frame+`
        void show(String ids, ReadingPlace place) { renderVirtualList(new JSONObject().put("ids", ids).put("empty", "Nothing here").put("footer", "End").put("paging", new JSONObject().put("next", "2").put("label", "More")), place); virtualListView.layout(); }
    }
    static String ids(String prefix, int count) { StringBuilder out = new StringBuilder(); for (int i = 0; i < count; i++) out.append(prefix).append(i).append(' '); return out.toString(); }
    public static void main(String[] args) {
        Frame f = new VirtualListFixture().new Frame(); f.content.addView(f.rows);
        f.show(ids("r", 50), null); ListView list = f.virtualListView;
        check(f.captureVirtualPlace() == null, "at the very top new rows show");
        list.first = 5; list.offset = -30; list.layout();
        f.show("s1 " + ids("n", 3) + ids("r", 50), f.captureVirtualPlace());
        check(list.at(50).equals("r6"), "rows added above moved the reader to " + list.at(50));
        int moves = list.moves; f.show("s1 " + ids("n", 3) + ids("r", 50), f.captureVirtualPlace());
        check(list.moves == moves && list.at(50).equals("r6"), "a refresh with the same rows leaves the list alone");
        f.show("r6 " + ids("n", 3) + ids("r", 6) + "r7 r8 r9 r10 r11 r12 r13 r14 r15", f.captureVirtualPlace());
        check(list.at(130).equals("r7"), "a row moved to the top took the reader along: " + list.at(130));
        // A short list that grows becomes virtual with the reader in the middle.
        Frame grown = new VirtualListFixture().new Frame(); grown.content.addView(grown.rows);
        Frame.ReadingPlace place = grown.new ReadingPlace(new String[]{"r8", "r9"}, new int[]{-20, 60}, new int[]{80, 80}, 400, 1);
        grown.show(ids("r", 50), place); check(grown.virtualListView.at(60).equals("r9"), "a list that became virtual lost the place: " + grown.virtualListView.at(60));
        // Without rows the message, the footer and the paging button are all on display.
        f.show("", null); ViewGroup footer = (ViewGroup) list.footer;
        check(list.visibility == View.VISIBLE && footer.kids.size() == 3, "an empty list hid its footer: " + footer.kids.size());
        f.show(ids("r", 50), null); check(footer.kids.size() == 2, "rows take the message away");
        // The search box keeps the focus when the list becomes long and when the list leaves.
        VirtualListFixture h = new VirtualListFixture(); Frame typed = h.new Frame(); h.current = typed;
        TextView search = new TextView(); typed.scroll.addView(typed.content); typed.content.addView(search); typed.content.addView(typed.rows); window.addView(typed.scroll);
        typed.update(new JSONObject().put("ids", ids("r", 5))); focus = search;
        typed.update(new JSONObject().put("ids", ids("r", 50)));
        check(search.parent == typed.virtualListTop && focus == search, "the search box lost the focus when the list became long");
        // Haptics and announcements use the view in the window; scroll is not in it.
        h.applyFeedback(typed, new JSONObject().put("haptic", "success").put("announcement", "Saved"), new JSONObject(), new HashMap<>());
        check(typed.virtualListHost.haptics == 1 && typed.scroll.haptics == 0, "the haptic went to a view outside the window");
        check(typed.virtualListHost.said.equals(List.of("Saved")) && typed.scroll.said.isEmpty(), "the announcement went to a view outside the window");
        check(h.acked.size() == 2 && typed.said.equals("Saved"), "both effects are answered: " + h.acked);
        typed.update(null); check(search.parent == typed.content && focus == search, "the search box lost the focus when the list left");
        View controls = f.virtualListTop.parent; controls.onMeasure(0, View.MeasureSpec.EXACTLY | 600);
        check(controls instanceof ScrollView && controls.heightSpec == (View.MeasureSpec.AT_MOST | 300), "tall controls leave no room for the rows");
    }
}`)
}

// The activity's view-action queue and refresh-view reply run here against
// stand-ins: a drop that showed its node early is undone whenever its action
// is refused, fails or is discarded before Go saw it, and a refresh that
// leaves Go's tree as it was puts the node back.
func TestAndroidViewActionUndoesDrops(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	sections := []string{
		androidJavaSection(t, activity, "    private boolean canAct(Frame f) {", "    @Override public boolean leftSinceAction()"),
		androidJavaSection(t, activity, "    private static final int MAX_QUEUED_VIEW_ACTIONS", "    private boolean tryRefreshView(Frame f, String route, Map<String, String> query, String instance, long revision, int generation) {"),
		androidJavaSection(t, activity, "    /** With a viewport, sends viewport/v1's viewport command", "    private void failure(String message,Exception e)"),
	}
	// error() and the reply settlement run in TestAndroidViewTreeHostCallbacksRequireCurrentFrame.
	// An outcome that stays unknown is the one other place that leaves queued drops behind.
	assertContainsAll(t, "an unknown outcome discards the queue", activity,
		"Reopen the app and inspect your saved data.\");discardQueuedViewActions(f);if(rejected!=null)rejected.run();")
	if n := strings.Count(activity, "queuedViewActions.clear()"); n != 1 {
		t.Fatalf("queuedViewActions.clear() appears %d times; only dispose(), which clears the tree too, may skip the undo", n)
	}
	json := strings.Replace(androidJSONFixtureStubs, "        JSONObject() {}\n", "        JSONObject() {}\n        String optString(String k) { return optString(k, \"\"); } long optLong(String k) { return optLong(k, 0L); }\n", 1)
	runAndroidJavaFixture(t, "ViewActionFixture", `import java.util.*; import java.util.function.*;
class ViewActionFixture {
`+json+`    static class Log { static void w(String tag, String message) {} }
    static class JSON {
        static JSONObject object(Object... kv) { JSONObject o = new JSONObject(); for (int i = 0; i + 1 < kv.length; i += 2) o.put((String) kv[i], kv[i + 1]); return o; }
        static Map<String, String> values(JSONObject o) { Map<String, String> r = new HashMap<>(); if (o != null) o.map.forEach((k, v) -> r.put(k, String.valueOf(v))); return r; }
    }
    static void put(JSONObject o, String k, Object v) { o.put(k, v); }
    static class Services { boolean busy; boolean busy() { return busy; } }
    // The view tree's side: the placement a drop is handing over, and what the host told it afterwards.
    static class ViewTree {
        Object dispatching, dispatchingInput; final List<Object> rejected = new ArrayList<>(); int settled;
        Object dispatchedPlacement() { return dispatching; } void placementRejected(Object p) { rejected.add(p); } void settlePlacement() { settled++; }
        Object dispatchedTextInput() { return dispatchingInput; } void textInputQueued(Object t) {} void textInputAccepted(Object t) {} void textInputRejected(Object t) { rejected.add(t); }
        boolean applyPatch(JSONObject patch) { return false; } JSONObject currentTree() { return null; }
    }
    static class Frame {
        static class ReadingPlace {}
        boolean busy, retired, uncertain; String instance = "i1", dataVersion = ""; long revision = 1, viewRevision = 5;
        JSONObject screen = new JSONObject("{\"view\":{}}"); ViewTree viewTree = new ViewTree(); ViewTree composerHeaderTree; Map<String, String> values = new HashMap<>();
        final ArrayDeque<QueuedViewAction> queuedViewActions = new ArrayDeque<>();
        ReadingPlace captureReadingPlace() { return null; } boolean shouldAutoScrollOnRefresh(JSONObject c) { return false; }
        void scrollContentToBottom() {} void settleReadingPlace(ReadingPlace p) {} void reconcileComponents() {} void update() {}
    }
    Frame current; boolean foreground = true, destroyed, navigationPending; Object presentation; long foregroundGeneration = 1; int privacyGeneration, opens;
    final Services services = new Services(); final String connection = "c";
    final List<String> sent = new ArrayList<>(); Runnable lastRejected; Consumer<JSONObject> lastCall;
    // Go takes the action: the screen is busy until its reply.
    void mutate(Frame f, String kind, JSONObject extras, Map<String, String> extra, Runnable accepted, Runnable rejected, Long b, Long o, Runnable settledAccepted) { sent.add(extras.optString("action")); lastRejected = rejected; f.busy = true; }
    void shortCall(JSONObject req, Consumer<JSONObject> done) { lastCall = done; }
    void stopWatch() {} void watch(Frame f) {} void toolbar() {} void open(String route, Map<String, String> query, String kind, Frame f) { opens++; }
    Frame screen() { Frame f = new Frame(); current = f; sent.clear(); lastRejected = null; return f; }
    // A drop at a place: the tree has moved the node and names the placement while it hands the action over.
    Object drop(Frame f) { Object placement = new Object(); f.viewTree.dispatching = placement; viewAction(f, "move", Map.of("dropBefore", "card-b")); f.viewTree.dispatching = null; return placement; }

    public static void main(String[] args) {
        ViewActionFixture h = new ViewActionFixture();
        // Sent at once and refused by Go.
        Frame f = h.screen(); Object placed = h.drop(f);
        check(h.sent.equals(List.of("move")) && f.viewTree.rejected.isEmpty(), "the drop runs: " + h.sent);
        h.lastRejected.run(); check(f.viewTree.rejected.equals(List.of(placed)), "a refused drop is undone");
        // Any other action shows nothing early and undoes nothing.
        f = h.screen(); h.viewAction(f, "open", null); check(h.sent.equals(List.of("open")) && h.lastRejected == null, "a tap has no undo");
        // Dropped while another action runs, then Go refuses the queued drop.
        f = h.screen(); f.busy = true; placed = h.drop(f);
        check(h.sent.isEmpty() && f.queuedViewActions.size() == 1 && f.viewTree.rejected.isEmpty(), "queued behind the action in flight");
        f.busy = false; check(h.drainQueuedViewAction(f) && h.sent.equals(List.of("move")), "sent when the first action is done");
        h.lastRejected.run(); check(f.viewTree.rejected.equals(List.of(placed)), "a queued drop that Go refuses is undone");
        // The first action fails, or its reply takes the screen elsewhere: the queue is discarded.
        f = h.screen(); f.busy = true; h.viewAction(f, "open", null); placed = h.drop(f); Object second = h.drop(f);
        h.discardQueuedViewActions(f);
        check(f.queuedViewActions.isEmpty() && f.viewTree.rejected.equals(List.of(placed, second)) && h.sent.isEmpty(), "discarded drops are undone: " + f.viewTree.rejected.size());
        // The screen cannot act when the queue would drain.
        f = h.screen(); f.busy = true; placed = h.drop(f); f.busy = false; h.navigationPending = true;
        check(!h.drainQueuedViewAction(f) && f.viewTree.rejected.equals(List.of(placed)) && h.sent.isEmpty(), "a drain that cannot run undoes the drop");
        h.navigationPending = false;
        // The app left the foreground and came back between the drop and its turn.
        f = h.screen(); f.busy = true; placed = h.drop(f); f.busy = false; h.foregroundGeneration++;
        check(!h.drainQueuedViewAction(f) && f.viewTree.rejected.equals(List.of(placed)), "a drop from an earlier foreground period is undone");
        // A full queue takes no more.
        f = h.screen(); f.busy = true; for (int i = 0; i < 128; i++) h.viewAction(f, "open", null);
        placed = h.drop(f); check(f.queuedViewActions.size() == 128 && f.viewTree.rejected.equals(List.of(placed)), "a drop the queue has no room for is undone");
        // Refused before it is sent: in the background, on a screen that is not current, or one that cannot act.
        f = h.screen(); h.foreground = false; placed = h.drop(f); h.foreground = true;
        check(h.sent.isEmpty() && f.viewTree.rejected.equals(List.of(placed)), "a drop in the background is undone");
        f = h.screen(); Frame other = h.screen(); placed = h.drop(f); check(h.sent.isEmpty() && f.viewTree.rejected.equals(List.of(placed)), "a drop on a screen that is not current is undone");
        f = h.screen(); f.uncertain = true; placed = h.drop(f); check(h.sent.isEmpty() && f.viewTree.rejected.equals(List.of(placed)), "a drop the screen cannot take is undone");
        f = h.screen(); h.presentation = new Object(); placed = h.drop(f); h.presentation = null;
        check(h.sent.isEmpty() && f.viewTree.rejected.equals(List.of(placed)), "a drop under a presentation is undone");

        // Go accepts the drop but leaves the order alone: the refresh answers that nothing changed.
        f = h.screen(); check(h.tryRefreshView(f, "/board", null, "i1", 1, 0, null), "a view screen asks for a view refresh");
        h.lastCall.accept(new JSONObject("{\"changed\":false,\"viewRevision\":5,\"dataVersion\":\"v2\"}"));
        check(f.viewTree.settled == 1 && f.dataVersion.equals("v2") && h.opens == 0, "an unchanged tree puts the dropped node back: " + f.viewTree.settled);
        // A reply for a screen that has moved on touches nothing.
        f = h.screen(); h.tryRefreshView(f, "/board", null, "i1", 1, 0, null); f.busy = true;
        h.lastCall.accept(new JSONObject("{\"changed\":false,\"viewRevision\":5}")); check(f.viewTree.settled == 0, "a stale reply is ignored");
    }
`+strings.Join(sections, "\n")+"\n}")
}
