package main

import (
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidViewDrawOverlay(t *testing.T) {
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	wrap := androidJavaSection(t, source, "        if (hasOnDraw(node) && (!isDirectDrawOverlayHost(mounted.view) || hasMultiTouchOnDraw(node))", "        registerMounted(mounted);")
	sections := []string{
		androidJavaSection(t, source, "    private static boolean hasOnDraw(", "    private LinearLayout dragOverlayPuck"),
		androidJavaSection(t, source, "    private static final class PanelFrame extends", "    private final class OverlayLayer"),
		androidJavaSection(t, source, "    private static boolean canPatchInPlace(", "    private void registerMounted("),
		androidJavaSection(t, source, "    private void syncContainerChildren(", "    private static final class SpacerView"),
		androidJavaSection(t, source, "    private void cancelSubtreeMotionAndScrubs(", "    private void clearLayout("),
	}
	runAndroidJavaFixture(t, "ViewDrawFixture", `import java.util.*;
import java.util.function.*;

class ViewDrawFixture {
`+androidJSONFixtureStubs+`
    static class Context {}
    static class Looper { static Looper getMainLooper() { return new Looper(); } }
    static class Handler {
        static final List<Runnable> pending = new ArrayList<>();
        Handler(Looper looper) {}
        void postDelayed(Runnable task, long delay) { pending.add(task); }
        void removeCallbacks(Runnable task) { pending.remove(task); }
        static void flush() {
            List<Runnable> ready = new ArrayList<>(pending);
            pending.clear();
            ready.forEach(Runnable::run);
        }
    }
    static class Animator {
        void cancel() {}
        Animator alpha(float value) { return this; }
        Animator setDuration(long duration) { return this; }
        Animator withEndAction(Runnable action) { return this; }
        void start() {}
    }
    static class View {
        final Animator animator = new Animator();
        ViewGroup parent;
        boolean enabled = true;
        View(Context context) {}
        protected void onDetachedFromWindow() {}
        public boolean onTouchEvent(MotionEvent event) { return false; }
        protected void onDraw(Canvas canvas) {}
        protected void onMeasure(int widthSpec, int heightSpec) {}
        static class MeasureSpec {
            static final int EXACTLY = 1, AT_MOST = 2;
            static int getSize(int spec) { return spec; }
            static int makeMeasureSpec(int size, int mode) { return size; }
        }
        Animator animate() { return animator; }
        void invalidate() {}
        void setAlpha(float alpha) {}
        void setEnabled(boolean value) { enabled = value; }
        boolean isEnabled() { return enabled; }
        int getWidth() { return 200; }
        int getHeight() { return 200; }
        ViewGroup getParent() { return parent; }
        void setLayoutParams(ViewGroup.LayoutParams params) {}
        void bringToFront() {}
        boolean performHapticFeedback(int kind) { return true; }
    }
    static class ViewGroup extends View {
        static class LayoutParams {
            static final int MATCH_PARENT = -1;
            LayoutParams(int width, int height) {}
        }
        final List<View> children = new ArrayList<>();
        ViewGroup(Context context) { super(context); }
        public boolean onInterceptTouchEvent(MotionEvent event) { return false; }
        int getChildCount() { return children.size(); }
        View getChildAt(int index) { return children.get(index); }
        int indexOfChild(View view) { return children.indexOf(view); }
        void addView(View view, LayoutParams params) { addView(view, children.size(), params); }
        void addView(View view, int index, LayoutParams params) {
            check(view.parent == null, "duplicate parent");
            children.add(index, view);
            view.parent = this;
        }
        void removeViewAt(int index) { removeView(children.get(index)); }
        void removeView(View view) {
            if (children.remove(view)) {
                view.parent = null;
                view.onDetachedFromWindow();
            }
        }
        void requestDisallowInterceptTouchEvent(boolean disallow) {}
    }
    static class FrameLayout extends ViewGroup { FrameLayout(Context context) { super(context); } }
    static class LinearLayout extends ViewGroup { LinearLayout(Context context) { super(context); } }
    static class ScrollView extends FrameLayout {
        ScrollView(Context context) { super(context); }
        @Override void addView(View view, int index, LayoutParams params) {
            check(children.isEmpty(), "scroll view accepted two direct children");
            super.addView(view, index, params);
        }
    }
    static class HorizontalScrollView extends ScrollView { HorizontalScrollView(Context context) { super(context); } }
    static class ScrubGaugeOverlay extends View { ScrubGaugeOverlay(Context context) { super(context); } }
    static class MotionEvent {
        static final int ACTION_DOWN = 0, ACTION_UP = 1, ACTION_MOVE = 2, ACTION_CANCEL = 3, ACTION_POINTER_DOWN = 5, ACTION_POINTER_UP = 6;
        final int action;
        final int actionIndex;
        final int[] ids;
        final float[] xs, ys;
        MotionEvent(int action, float x, float y) {
            this(action, 0, new int[] { 0 }, new float[] { x }, new float[] { y });
        }
        MotionEvent(int action, int actionIndex, int[] ids, float[] xs, float[] ys) {
            this.action = action;
            this.actionIndex = actionIndex;
            this.ids = ids;
            this.xs = xs;
            this.ys = ys;
        }
        int getActionMasked() { return action; }
        int getActionIndex() { return actionIndex; }
        int getPointerCount() { return ids.length; }
        int getPointerId(int i) { return ids[i]; }
        float getX() { return xs[0]; }
        float getY() { return ys[0]; }
        float getX(int i) { return xs[i]; }
        float getY(int i) { return ys[i]; }
    }
    static class HapticFeedbackConstants { static final int CLOCK_TICK = 1, VIRTUAL_KEY = 2; }
    static class Color {
        static int red(int color) { return (color >> 16) & 255; }
        static int green(int color) { return (color >> 8) & 255; }
        static int blue(int color) { return color & 255; }
        static int rgb(int r, int g, int b) { return argb(255, r, g, b); }
        static int argb(int a, int r, int g, int b) { return (a << 24) | (r << 16) | (g << 8) | b; }
    }
    static class Paint {
        static final int ANTI_ALIAS_FLAG = 1;
        enum Style { STROKE }
        enum Cap { ROUND }
        enum Join { ROUND }
        Paint(int flags) {}
        void setStyle(Style style) {}
        void setStrokeCap(Cap cap) {}
        void setStrokeJoin(Join join) {}
        void setColor(int color) {}
        void setStrokeWidth(float width) {}
    }
    static class Path {
        void reset() {}
        void moveTo(float x, float y) {}
        void lineTo(float x, float y) {}
        void quadTo(float x, float y, float midX, float midY) {}
        boolean isEmpty() { return true; }
    }
    static class Canvas { void drawPath(Path path, Paint paint) {} }
    static class Overlay { FrameLayout panel; }
    static class MountedNode {
        View view, drawInner;
        JSONObject node;
        Overlay overlay;
        DrawOverlayView drawOverlay;
        Animator motionAnimator;
        final List<MountedNode> children = new ArrayList<>();
        MountedNode(View view, JSONObject node) { this.view = view; this.node = node; }
    }

    final Context context = new Context();
    final List<Map<String, String>> sent = new ArrayList<>();
    final BiConsumer<String, Map<String, String>> onAction = (action, values) -> {
        check("draw".equals(action), "wrong drawing action");
        sent.add(values);
    };
    static boolean isSideways(JSONObject node) { return false; }
    int parseHexColor(String hex, int fallback) { return fallback; }
    float dpFloat(double length) { return (float)length; }
    boolean isReducedMotion() { return true; }
    void cancelScrub(MountedNode m) {}
    Map<String, String> decodeValues(JSONObject obj) {
        Map<String, String> out = new HashMap<>();
        if (obj != null) obj.map.forEach((key, val) -> out.put(key, String.valueOf(val)));
        return out;
    }
    void wrap(MountedNode mounted) {
        JSONObject node = mounted.node;
        String kind = node.optString("kind", "");
`+wrap+`
    }
    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
    static void stroke(DrawOverlayView view, float y, float end) {
        check(view.onTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, y)), "drawing did not retain touch");
        view.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, (end + 50) / 2, y));
        view.onTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, end, y));
    }
    static void checkPoint(JSONArray stroke, int index, int x, int y) {
        JSONArray point = (JSONArray)stroke.get(index);
        check(((Number)point.get(0)).intValue() == x && ((Number)point.get(1)).intValue() == y,
            "drawing attributed a point to the wrong stroke or centroid");
    }
    void exercise() {
        JSONObject draw = new JSONObject("{\"action\":\"draw\",\"values\":{\"source\":\"ink\"}}");
        JSONObject node = new JSONObject().put("gestures", new JSONObject().put("onDraw", draw));
        JSONObject disabled = new JSONObject().put("gestures", node.optJSONObject("gestures")).put("disabled", true);
        ScrollView scroll = new ScrollView(context);
        HorizontalScrollView horizontal = new HorizontalScrollView(context);
        scroll.addView(new LinearLayout(context), null);
        horizontal.addView(new LinearLayout(context), null);
        for (View inner : List.of(scroll, horizontal, new LinearLayout(context), new View(context))) {
            MountedNode surface = new MountedNode(inner, node);
            wrap(surface);
            attachDrawOverlay(surface, draw);
            check(surface.drawOverlay != null && surface.drawOverlay.getParent() == surface.view
                && inner.getParent() == surface.view, "drawing requires a wrapper with both children");
        }
        check(scroll.getChildCount() == 1 && horizontal.getChildCount() == 1, "drawing changed scroll children");
        check(!canPatchInPlace(node, new JSONObject()) && !canPatchInPlace(new JSONObject(), node),
            "changing OnDraw must rebuild its mount");

        FrameLayout box = new FrameLayout(context);
        MountedNode surface = new MountedNode(box, node);
        attachDrawOverlay(surface, draw);
        DrawOverlayView overlay = surface.drawOverlay;
        View child = new View(context);
        syncContainerChildren(box, List.of(new MountedNode(child, new JSONObject())), index -> null);
        check(overlay.getParent() == box && child.getParent() == box, "reconciliation removed the overlay");

        // Simultaneous two-finger drawing must wait until both pointers lift and emit both strokes.
        overlay.onTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 0, new int[] { 1 }, new float[] { 40 }, new float[] { 40 }));
        overlay.onTouchEvent(new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, new int[] { 1, 2 }, new float[] { 40, 160 }, new float[] { 40, 40 }));
        overlay.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 0, new int[] { 1, 2 }, new float[] { 40, 160 }, new float[] { 140, 140 }));
        overlay.onTouchEvent(new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, new int[] { 1, 2 }, new float[] { 40, 160 }, new float[] { 140, 160 }));
        Handler.flush();
        check(sent.isEmpty(), "drawing committed while second finger remained down");
        overlay.onTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 0, new int[] { 1 }, new float[] { 40 }, new float[] { 160 }));
        Handler.flush();
        check(sent.size() == 1, "two-finger draw did not commit after both pointers lifted");
        JSONArray dualStrokes = (JSONArray)parseValue(sent.get(0).get("strokes"), new int[]{0});
        check(dualStrokes.length() == 2, "two-finger draw must emit both strokes");
        checkPoint((JSONArray)dualStrokes.get(0), 0, 800, 200);
        checkPoint((JSONArray)dualStrokes.get(0), 2, 800, 800);
        checkPoint((JSONArray)dualStrokes.get(1), 0, 200, 200);
        checkPoint((JSONArray)dualStrokes.get(1), 2, 200, 800);
        sent.clear();

        for (int i = 1; i <= 9; i++) stroke(overlay, i * 10, 150);
        check(sent.isEmpty(), "drawing committed before the quiet period");
        Handler.flush();
        check(sent.size() == 1, "drawing did not settle once");
        Map<String, String> values = sent.get(0);
        JSONArray strokes = (JSONArray)parseValue(values.get("strokes"), new int[]{0});
        JSONArray first = (JSONArray)((JSONArray)strokes.get(0)).get(0);
        check(strokes.length() == 8 && ((Number)first.get(1)).intValue() == 100, "drawing did not keep the newest eight strokes");
        check("500".equals(values.get("cx")) && "275".equals(values.get("cy")) && "ink".equals(values.get("source")),
            "drawing center or action values incorrect");

        stroke(overlay, 40, 52);
        Handler.flush();
        check(sent.size() == 1, "short stroke dispatched");
        stroke(overlay, 40, 150);
        surface.node = disabled;
        Handler.flush();
        check(sent.size() == 1, "callback delivered after disable");
        attachDrawOverlay(surface, draw);
        check(!overlay.isEnabled() && !overlay.onTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 40)),
            "disabled overlay accepted drawing input");

        surface.node = node;
        attachDrawOverlay(surface, draw);
        stroke(overlay, 40, 150);
        cancelSubtreeMotionAndScrubs(surface);
        Handler.flush();
        check(sent.size() == 1, "subtree cancellation did not retire the commit");

        // minTouches: 2 wraps even a FrameLayout in DrawHostFrameLayout so the parent intercepts 2-finger streams
        // while single-finger ACTION_DOWN passes through unintercepted to child controls.
        JSONObject drawTwo = new JSONObject("{\"action\":\"draw\",\"minTouches\":2,\"values\":{\"source\":\"ink\"}}");
        JSONObject twoNode = new JSONObject().put("gestures", new JSONObject().put("onDraw", drawTwo));
        check(!canPatchInPlace(node, twoNode), "switching minTouches must rebuild into DrawHostFrameLayout");
        MountedNode twoSurface = new MountedNode(new FrameLayout(context), twoNode);
        wrap(twoSurface);
        attachDrawOverlay(twoSurface, drawTwo);
        check(twoSurface.view instanceof DrawHostFrameLayout, "minTouches >= 2 must mount DrawHostFrameLayout");
        DrawHostFrameLayout drawHost = (DrawHostFrameLayout) twoSurface.view;
        DrawOverlayView multiOverlay = twoSurface.drawOverlay;
        MotionEvent down = new MotionEvent(MotionEvent.ACTION_DOWN, 10, 10);
        MotionEvent up = new MotionEvent(MotionEvent.ACTION_UP, 150, 160);
        MotionEvent secondDown = new MotionEvent(MotionEvent.ACTION_POINTER_DOWN, 1, new int[] { 1, 2 },
            new float[] { 40, 60 }, new float[] { 40, 40 });
        MotionEvent move = new MotionEvent(MotionEvent.ACTION_MOVE, 0, new int[] { 1, 2 },
            new float[] { 140, 160 }, new float[] { 40, 40 });
        MotionEvent secondUp = new MotionEvent(MotionEvent.ACTION_POINTER_UP, 1, new int[] { 1, 2 },
            new float[] { 140, 160 }, new float[] { 40, 40 });
        MotionEvent cancel = new MotionEvent(MotionEvent.ACTION_CANCEL, 0, new int[] { 1, 2 },
            new float[] { 140, 160 }, new float[] { 40, 40 });

        check(!drawHost.onInterceptTouchEvent(down) && !multiOverlay.onTouchEvent(down),
            "both parent and overlay must let a child control handle the first finger");
        // With no handling child, Android offers the initial down and then
        // subsequent events to the host's onTouchEvent directly.
        check(drawHost.onTouchEvent(down) && !multiOverlay.isMultiFingerActive(),
            "host did not retain the first finger over non-interactive content");
        check(drawHost.onTouchEvent(secondDown) && multiOverlay.isMultiFingerActive(),
            "second finger did not start a stroke over non-interactive content");
        drawHost.onTouchEvent(move);
        drawHost.onTouchEvent(secondUp);
        check(!multiOverlay.isMultiFingerActive(), "dropping below the threshold did not end the stroke");
        drawHost.onTouchEvent(up);
        check(!drawHost.onInterceptTouchEvent(down), "next single-finger down was intercepted");

        // When a child handled the initial down, the parent's intercept hook
        // starts the stroke as Android cancels the child's stream.
        check(drawHost.onInterceptTouchEvent(secondDown) && multiOverlay.isMultiFingerActive(),
            "host did not intercept the second finger over interactive content");
        drawHost.onTouchEvent(move);
        Handler.flush();
        check(sent.size() == 1, "previous stroke committed while a new stroke was active");
        drawHost.onTouchEvent(cancel);
        check(!multiOverlay.isMultiFingerActive(), "touch cancellation left the stroke active");
        Handler.flush();
        check(sent.size() == 2, "touch cancellation discarded a previously completed stroke");
        JSONArray centroidStrokes = (JSONArray)parseValue(sent.get(1).get("strokes"), new int[]{0});
        check(centroidStrokes.length() == 1, "drawing did not commit exactly one centroid stroke");
        JSONArray centroidStroke = (JSONArray)centroidStrokes.get(0);
        check(centroidStroke.length() == 2, "pre-threshold or trailing single-finger input reached the stroke");
        checkPoint(centroidStroke, 0, 250, 200);
        checkPoint(centroidStroke, 1, 750, 200);

        drawHost.onInterceptTouchEvent(secondDown);
        drawHost.onTouchEvent(move);
        multiOverlay.cancelPending();
        check(!multiOverlay.isMultiFingerActive() && !drawHost.onInterceptTouchEvent(down),
            "lifecycle cancellation left the host intercepting single fingers");

        drawHost.onInterceptTouchEvent(secondDown);
        drawHost.onTouchEvent(move);
        twoSurface.node = new JSONObject().put("gestures", twoNode.optJSONObject("gestures")).put("disabled", true);
        attachDrawOverlay(twoSurface, drawTwo);
        check(!multiOverlay.isEnabled() && !multiOverlay.isMultiFingerActive(),
            "disabling the surface left the stroke active");
        check(!drawHost.onInterceptTouchEvent(secondDown) && !drawHost.onTouchEvent(secondDown)
                && !drawHost.onTouchEvent(down), "disabled drawing host took the touch stream");
        Handler.flush();
        check(sent.size() == 2, "cancelled or disabled stroke dispatched");
        twoSurface.node = twoNode;
        attachDrawOverlay(twoSurface, drawTwo);
        check(!drawHost.onInterceptTouchEvent(down), "re-enabled drawing host intercepted a single finger");
        detachDrawOverlay(twoSurface);
        check(drawHost.drawOverlay == null, "detaching overlay must clear DrawHostFrameLayout reference");

        MountedNode modal = new MountedNode(new View(context), twoNode);
        modal.overlay = new Overlay();
        PanelFrame panel = new PanelFrame(context);
        modal.overlay.panel = panel;
        attachDrawOverlay(modal, drawTwo);
        check(panel.drawOverlay == modal.drawOverlay && panel.onInterceptTouchEvent(secondDown),
            "modal panels must route multi-finger drawing through their touch dispatcher");
        detachDrawOverlay(modal);

        surface.node = node;
        attachDrawOverlay(surface, draw);
        stroke(overlay, 40, 150);
        detachDrawOverlay(surface);
        Handler.flush();
        check(overlay.getParent() == null && sent.size() == 2, "removing drawing kept its overlay or commit");
    }
    public static void main(String[] args) { new ViewDrawFixture().exercise(); }
`+strings.Join(sections, "\n")+"\n}")
}
