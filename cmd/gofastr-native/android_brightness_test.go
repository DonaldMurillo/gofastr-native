package main

import (
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidWindowBrightnessWithFakeWindow(t *testing.T) {
	source, err := renderandroid.Sources.ReadFile("WindowBrightness.java")
	if err != nil {
		t.Fatal(err)
	}
	const class = "final class WindowBrightness"
	_, implementation, found := strings.Cut(string(source), class)
	if !found {
		t.Fatal("missing WindowBrightness adapter")
	}
	runAndroidJavaFixture(t, "WindowBrightnessChecks", androidBrightnessFixture+class+implementation)
}

func TestAndroidWindowBrightnessWiring(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	hello := androidJavaSection(t, string(activity), "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	if !strings.Contains(hello, `operations.put(WindowBrightness.CAPABILITY, Arrays.asList(WindowBrightness.SET, WindowBrightness.RESET))`) ||
		strings.Contains(hello, "services.brightness") || strings.Contains(hello, "getWindow()") {
		t.Fatal("brightness discovery must advertise both operations without querying or changing a window")
	}
	for _, method := range [][2]string{
		{"public void onWindowFocusChanged", "protected void onPause"},
		{"protected void onPause", "protected void onSaveInstanceState"},
		{"private void show(Frame frame)", "private void toolbar()"},
	} {
		if section := androidJavaSection(t, string(activity), method[0], method[1]); !strings.Contains(section, "services.brightness.invalidate()") {
			t.Errorf("%s does not revoke window brightness", method[0])
		}
	}
	a := nativeApp(t).forAndroid(34)
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil || strings.Contains(string(manifest), "WRITE_SETTINGS") {
		t.Fatalf("brightness must use window attributes without a settings permission: %v", err)
	}
}

func TestAndroidWindowBrightnessAdmission(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ source, start, end, call string }{
		{string(activity), "protected void onResume()", "public void onConfigurationChanged", "if(frame.deferredResponse!=null)applyDeferred(frame);"},
		{string(activity), "private void apply(Frame f,", "private void settleService(", "} else if (!id.isEmpty()) applyBrightness(f,brightness,id,generation);"},
		{string(services), "    void stopped(){", "\n", "brightness.invalidate();"},
		{string(services), "    void dispose(){", "\n", "brightness.invalidate();"},
	} {
		if !strings.Contains(androidJavaSection(t, check.source, check.start, check.end), check.call) {
			t.Errorf("%s is missing %s", strings.TrimSpace(check.start), check.call)
		}
	}
	admission := androidJavaSection(t, string(activity), "    private long eligibleBrightnessGeneration(", "    private void apply(Frame f,")
	runAndroidJavaFixture(t, "BrightnessAdmissionChecks", strings.Replace(androidBrightnessAdmissionFixture, "    // Production brightness admission\n", admission, 1))
}

// androidBrightnessAdmissionFixture runs the activity's brightness admission
// methods against plain activity state. Its apply forwards the settled receipt
// to applyBrightness, as TestAndroidWindowBrightnessAdmission checks the
// activity does.
const androidBrightnessAdmissionFixture = `
import java.util.*;
import java.util.function.Consumer;

class BrightnessAdmissionChecks {
    static final class ClipboardAccess {
        static final class Owner {}
    }
    static final class WindowBrightness {
        static final long INELIGIBLE = -1;
        long generation;
        long generation() { return generation; }
        void invalidate() { generation++; }
    }
    static final class KeepAwake {
        static final class Scope {}
    }
    static final class ScreenOrientation {
        static final long INELIGIBLE = -1;
    }
    static final class JSONObject {
        final Map<String,Object> fields = new HashMap<>();
    }
    static final class JSON {
        static JSONObject object(Object... pairs) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < pairs.length; i += 2) result.fields.put((String) pairs[i], pairs[i + 1]);
            return result;
        }
    }
    final class Frame {
        boolean modal;
        JSONObject deferredResponse, deferredReply;
    }
    final class Services {
        final WindowBrightness brightness = new WindowBrightness();
        Long admitted;
        void runBrightness(JSONObject request, long generation, Consumer<JSONObject> callback) {
            admitted = generation;
            callback.accept(JSON.object("status", "completed"));
        }
    }

    final Services services = new Services();
    Frame current;
    boolean foreground = true, focused = true, navigationPending, finishing;
    Long receipt;

    boolean hasWindowFocus() { return focused; }
    boolean isFinishing() { return finishing; }
    void mutate(Frame f, String kind, JSONObject extras, Map<String,String> extra, Runnable accepted, Runnable rejected, Long brightnessReceipt) {
        receipt = brightnessReceipt;
    }
    void apply(Frame f, JSONObject response, JSONObject reply, long actionGeneration, long generation, boolean brightnessResult, KeepAwake.Scope scope, ClipboardAccess.Owner clipboardOwner, long orientationLease, boolean orientationReceipt) {
        applyBrightness(f, (JSONObject) response.fields.get("brightness"), "brightness", generation);
    }

    // Production brightness admission

    public static void main(String[] args) {
        new BrightnessAdmissionChecks().run();
    }

    void run() {
        Frame screen = new Frame(), other = new Frame(), sheet = new Frame();
        sheet.modal = true;
        JSONObject set = JSON.object("operation", "set", "percent", 40);
        services.brightness.generation = 3;
        current = screen;
        long visit = services.brightness.generation();
        check(eligibleBrightnessGeneration(screen) == visit, "the current focused screen was not eligible");
        ineligible(other, "a screen that is not current");
        current = sheet;
        ineligible(sheet, "a modal frame");
        current = screen;
        foreground = false;
        ineligible(screen, "a background activity");
        foreground = true;
        focused = false;
        ineligible(screen, "an activity without window focus");
        focused = true;
        navigationPending = true;
        ineligible(screen, "a screen with navigation pending");
        navigationPending = false;
        finishing = true;
        ineligible(screen, "a finishing activity");
        finishing = false;

        admitted(screen, set, visit, visit, "the admitting focus period");
        focused = false;
        admitted(screen, set, visit, WindowBrightness.INELIGIBLE, "a result after window focus was lost");
        focused = true;
        current = other;
        admitted(screen, set, visit, WindowBrightness.INELIGIBLE, "a result after the screen changed");
        current = sheet;
        admitted(sheet, set, visit, WindowBrightness.INELIGIBLE, "a result for a modal frame");
        current = screen;
        navigationPending = true;
        admitted(screen, set, visit, WindowBrightness.INELIGIBLE, "a result during navigation");
        navigationPending = false;
        foreground = false;
        admitted(screen, set, visit, WindowBrightness.INELIGIBLE, "a result in the background");
        foreground = true;
        services.brightness.invalidate();
        admitted(screen, set, visit, WindowBrightness.INELIGIBLE, "a result from an earlier focus period");

        screen.deferredResponse = JSON.object("brightness", set);
        screen.deferredReply = JSON.object();
        services.admitted = null;
        receipt = null;
        applyDeferred(screen);
        check(screen.deferredResponse == null && screen.deferredReply == null, "the deferred reply was kept");
        check(Objects.equals(services.admitted, WindowBrightness.INELIGIBLE) && Objects.equals(receipt, WindowBrightness.INELIGIBLE),
                "a deferred reply ran with live brightness permission");
    }

    void ineligible(Frame frame, String name) {
        check(eligibleBrightnessGeneration(frame) == WindowBrightness.INELIGIBLE, name + " was eligible");
    }

    void admitted(Frame frame, JSONObject request, long settled, long expected, String name) {
        services.admitted = null;
        receipt = null;
        applyBrightness(frame, request, "brightness", settled);
        check(Objects.equals(services.admitted, expected) && Objects.equals(receipt, expected),
                name + " ran with " + services.admitted + " and settled with " + receipt);
    }

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
`

const androidBrightnessFixture = `
import java.util.HashMap;
import java.util.Map;

class WindowBrightnessChecks {
    public static void main(String[] args) {
        WindowBrightness brightness = new WindowBrightness();
        Window window = new Window(-1f);
        long firstVisit = brightness.generation();
        JSONObject dim = JSON.object("operation", "set", "percent", 40);
        JSONObject reset = JSON.object("operation", "reset");
        check(window.writes == 0, "initialization wrote to the window");
        status(brightness.perform(dim, window, WindowBrightness.INELIGIBLE), "cancelled");
        status(brightness.perform(dim, null, firstVisit), "cancelled");
        status(brightness.perform(reset, window, firstVisit), "completed");
        for (Object invalid : new Object[]{null, "40", 40.5, -1, 101, Long.MAX_VALUE}) {
            status(brightness.perform(JSON.object("operation", "set", "percent", invalid), window, firstVisit), "failed");
        }
        status(brightness.perform(JSON.object("operation", "reset", "percent", 0), window, firstVisit), "failed");
        status(brightness.perform(JSON.object("operation", "read"), window, firstVisit), "unsupported");
        check(window.writes == 0, "rejected or empty reset wrote to the window");

        status(brightness.perform(dim, window, firstVisit), "completed");
        check(window.value() == .4f, "did not set 40 percent");
        status(brightness.perform(JSON.object("operation", "set", "percent", 100), window, firstVisit), "completed");
        check(window.value() == 1f, "did not set the upper bound");
        status(brightness.perform(reset, window, firstVisit), "completed");
        check(window.value() == -1f, "reset lost the original system-default sentinel");

        window.attributes.screenBrightness = .25f;
        status(brightness.perform(JSON.object("operation", "set", "percent", 0), window, firstVisit), "completed");
        check(window.value() == 0f, "did not set the lower bound");
        brightness.invalidate();
        check(window.value() == .25f, "screen departure did not restore the prior window value");
        status(brightness.perform(dim, window, firstVisit), "cancelled");
        check(window.value() == .25f, "stale set ran after return");
        long secondVisit = brightness.generation();
        status(brightness.perform(dim, window, secondVisit), "completed");
        status(brightness.perform(reset, window, firstVisit), "cancelled");
        check(window.value() == .4f, "stale reset changed a newer override");

        window.reject = true;
        status(brightness.perform(reset, window, secondVisit), "failed");
        check(window.value() == .4f, "failed reset changed local attributes");
        window.reject = false;
        brightness.invalidate();
        check(window.value() == .25f, "lifecycle invalidation did not restore after failed reset");

        status(brightness.perform(dim, window, brightness.generation()), "completed");
        window.attributes.screenBrightness = .8f;
        brightness.invalidate();
        check(window.value() == .8f, "cleanup overwrote a newer window attribute");

        Window replacement = new Window(-1f);
        status(brightness.perform(dim, window, brightness.generation()), "completed");
        status(brightness.perform(dim, replacement, brightness.generation()), "completed");
        check(window.value() == .8f && replacement.value() == .4f, "override crossed windows");
        brightness.invalidate();
        check(replacement.value() == -1f, "replacement inherited the previous window's baseline");
    }

    static void status(JSONObject reply, String expected) {
        check(expected.equals(reply.optString("status")), "expected " + expected + ", got " + reply.fields);
    }

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}

class Window {
    final WindowManager.LayoutParams attributes = new WindowManager.LayoutParams();
    int writes;
    boolean reject;
    Window(float value) { attributes.screenBrightness = value; }
    WindowManager.LayoutParams getAttributes() { return attributes; }
    void setAttributes(WindowManager.LayoutParams value) {
        if (reject) throw new IllegalStateException("window dismissed");
        if (value.flags != 123 || value != attributes) throw new AssertionError("changed unrelated window attributes");
        writes++;
    }
    float value() { return attributes.screenBrightness; }
}

class WindowManager {
    static class LayoutParams {
        int flags = 123;
        float screenBrightness;
    }
}

class Log {
    static void w(String tag, String message, Throwable failure) {}
}

class JSONObject {
    final Map<String,Object> fields = new HashMap<>();
    String optString(String key) { return (String) fields.get(key); }
    Object opt(String key) { return fields.get(key); }
    boolean has(String key) { return fields.containsKey(key); }
}

class JSON {
    static JSONObject object(Object... pairs) {
        JSONObject obj = new JSONObject();
        for (int i = 0; i < pairs.length; i += 2) obj.fields.put((String) pairs[i], pairs[i+1]);
        return obj;
    }
}
`
