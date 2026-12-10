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
