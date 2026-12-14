package main

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/haptics"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidViewTreeTapHoldUsesOnlyOneTouchPath(t *testing.T) {
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	touch := androidJavaSection(t, source, "    private void attachTapHoldGesture(", "    private void attachDragGesture(")
	root := androidJavaSection(t, source, "    ViewTree(Context context) {", "    View view() {")
	hold := androidJavaSection(t, source, "    private static final class ActiveHold", "    private static final class DropEntry")
	button := androidJavaSection(t, source, "    private View buildButton(", "    private View buildBadge(")
	animation := androidJavaSection(t, source, "    private void applyAnimation(", "    private void applyFill(")
	runAndroidJavaFixture(t, "ViewTree", `import java.util.*;
import java.util.function.*;

class ViewTree {
    static class JSONObject {
        final Map<String,String> values;
        JSONObject(String action) { this(Map.of("action", action)); }
        JSONObject(Map<String,String> values) { this.values = values; }
        String optString(String key, String fallback) { return values.getOrDefault(key, fallback); }
        boolean optBoolean(String key, boolean fallback) { return fallback; }
        int optInt(String key, int fallback) { return fallback; }
        double optDouble(String key, double fallback) { return key.equals("guardInset") ? 12 : fallback; }
        long optLong(String key, long fallback) { return fallback; }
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
    static class ValueAnimator { static final int INFINITE=-1, REVERSE=2; }
    static class ObjectAnimator {
        static ObjectAnimator ofFloat(View view, String property, float... values) { return new ObjectAnimator(); }
        void setInterpolator(LinearInterpolator interpolator) {}
        void setRepeatMode(int mode) {}
        void setDuration(long duration) {}
        void setRepeatCount(int count) {}
        void start() {}
    }
    static class Animator {
        Animator scaleX(float scale) { return this; }
        Animator scaleY(float scale) { return this; }
        Animator setDuration(long duration) { return this; }
        void start() {}
    }
    static class GofastrActivity { static void identify(View view, String id) {} }
    static class MotionEvent {
        static final int ACTION_DOWN=0, ACTION_UP=1, ACTION_MOVE=2, ACTION_CANCEL=3;
        final int action;
        final float x;
        MotionEvent(int action, float x) { this.action=action; this.x=x; }
        int getActionMasked() { return action; }
        float getX() { return x; }
        float getY() { return 50; }
        float getRawX() { return getX(); }
        float getRawY() { return getY(); }
    }
    static class HapticFeedbackConstants { static final int VIRTUAL_KEY = 1; }
    static class View {
        interface OnTouchListener { boolean onTouch(View view, MotionEvent event); }
        OnTouchListener touch;
        Consumer<View> click;
        Predicate<View> longClick;
        void setFocusable(boolean enabled) {}
        void setClickable(boolean enabled) {}
        void setLongClickable(boolean enabled) {}
        void setOnTouchListener(OnTouchListener listener) { touch=listener; }
        void setOnClickListener(Consumer<View> listener) { click=listener; }
        void setOnLongClickListener(Predicate<View> listener) { longClick=listener; }
        int getHeight() { return 100; }
        int getWidth() { return 100; }
        boolean performHapticFeedback(int feedback) { return true; }
        void setScaleX(float scale) {}
        void setScaleY(float scale) {}
        Animator animate() { return new Animator(); }
    }
    static class FrameLayout extends View {
        FrameLayout(Context context) {}
        boolean dispatchTouchEvent(MotionEvent event) { return false; }
    }
    static class Button extends View {
        Button(Context context, Object attrs, int style) {}
        void setAllCaps(boolean value) {}
        void setText(String value) {}
        void setEnabled(boolean value) {}
    }
    static class android { static class R { static class attr { static int borderlessButtonStyle; } } }

    static final String VIEW_ID = "native.view";
    final Context context;
    final FrameLayout root;
    ActiveHold activeHold;
    boolean dragActive, rebuilding;
    long lastDragEndMs, lastHoldEndMs;
    final List<String> actions = new ArrayList<>();
    final List<String> destinations = new ArrayList<>();
    final List<ObjectAnimator> animators = new ArrayList<>();
    final BiConsumer<String, Map<String,String>> onAction = (name, values) -> actions.add(name);
    Consumer<String> onDestination = destinations::add;

    float dpFloat(double n) { return (float)n; }
    Map<String,String> decodeValues(JSONObject value) { return Map.of(); }
    void applyTypography(View view, JSONObject typography) {}
    void beginHold(float x, float y, float cancelPx, long delay, long repeat, String action, Map<String,String> values) {
        activeHold = new ActiveHold(x, y, cancelPx, action, values, repeat);
    }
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
    }
`+strings.Join([]string{hold, root, touch, button, animation}, "\n")+"\n}")
}

func TestAndroidViewTreeHostCallbacksRequireCurrentFrame(t *testing.T) {
	body, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	callbacks := androidJavaSection(t, string(body), "                viewTree.bind(screen,", "            } else if(viewTree!=null)")
	runAndroidJavaFixture(t, "ViewTreeFrames", `import java.util.*;
import java.util.function.*;

class ViewTreeFrames {
    static class Component {
        Object view() { return this; }
    }
    static class ComponentSlot { final Component component = new Component(); }
    Frame current;
    final List<String> events = new ArrayList<>();
    void action(Frame frame, String name, Map<String,String> values) { events.add(name); }
    void navigate(String destination) { events.add(destination); }

    static class Tree {
        BiConsumer<String, Map<String,String>> action;
        Consumer<String> destination;
        void bind(Object screen, BiConsumer<String, Map<String,String>> action, Consumer<String> destination, Function<String,Object> component) {
            this.action = action;
            this.destination = destination;
        }
    }
    class Frame {
        final Object screen = new Object();
        final Tree viewTree = new Tree();
        final Map<String,ComponentSlot> components = new HashMap<>();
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
