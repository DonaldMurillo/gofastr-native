package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidKeepAwakeWiring(t *testing.T) {
	t.Parallel()
	read := func(name string) string {
		t.Helper()
		source, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(source)
	}
	activity := read("GofastrActivity.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	if !strings.Contains(hello, `caps.put("keep-awake/v1", "available");`) ||
		!strings.Contains(hello, `operations.put("keep-awake/v1", Collections.singletonList("set"));`) ||
		strings.Contains(hello, "keepAwake.") {
		t.Fatal("hello must advertise the set operation without invoking the controller")
	}
	for _, check := range []struct{ start, end, call string }{
		{"protected void onResume()", "public void onConfigurationChanged", "keepAwake.resume()"},
		{"protected void onResume()", "public void onConfigurationChanged", "applyDeferred(frame)"},
		{"private void applyDeferred(", "private void apply(Frame f,", "apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE,false,null,null,ScreenOrientation.INELIGIBLE,false)"},
		{"protected void onPause()", "protected void onSaveInstanceState", "keepAwake.pause()"},
		{"protected void onDestroy()", "JSONObject command", "keepAwake.dispose()"},
		{"private void show(Frame frame)", "private void toolbar", "keepAwake.show(frame,getWindow())"},
		{"private void show(Frame frame)", "private void toolbar", "keepAwake.show(frame,window)"},
		{"void dispose() {", "private static class ComponentSlot", "keepAwake.release(this)"},
		{"private void mutate(", "private void fenceNavigation", "KeepAwake.Scope scope=keepAwake.capture(f)"},
		{"private void apply(Frame f,", "private void ack", `services.run(service,admittedAction,f==current?f:null,scope,`},
	} {
		if !strings.Contains(androidJavaSection(t, activity, check.start, check.end), check.call) {
			t.Errorf("%s is missing %s", check.start, check.call)
		}
	}
	if !strings.Contains(read("Services.java"), `host.keepAwake.perform(scope,request.getJSONObject("keepAwake"))`) {
		t.Error("the admitted request does not reach the window controller")
	}
	for _, profile := range inspectProfiles() {
		supported := profile.Caps["keep-awake/v1"] == "available"
		operations := profile.Operations["keep-awake/v1"]
		if profile.Renderer == "android" || profile.Name == "win32" || profile.Name == "windows-gpu" {
			if !supported || len(operations) != 1 || operations[0] != keepawake.Set {
				t.Errorf("%s inspect profile lacks keep-awake set: %+v", profile.Name, profile)
			}
		} else if supported || len(operations) != 0 {
			t.Errorf("%s inspect profile advertises keep-awake", profile.Name)
		}
	}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", nativeApp(t).forAndroid(34))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(manifest), "WAKE_LOCK") || strings.Contains(string(manifest), "WRITE_SETTINGS") {
		t.Fatal("keep-awake must use window flags without extra permissions")
	}
}

func TestAndroidKeepAwakeWindowFlags(t *testing.T) {
	t.Parallel()
	javac, java := jdkTool("javac"), jdkTool("java")
	if javac == "" || java == "" {
		t.Skip("JDK unavailable")
	}
	source, err := renderandroid.Sources.ReadFile("KeepAwake.java")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	args := []string{"--release", "11", "-d", dir}
	for name, body := range map[string]string{
		"KeepAwake.java": string(source),
		"WindowManager.java": `package android.view;
public interface WindowManager {
    class LayoutParams {
        public static final int FLAG_KEEP_SCREEN_ON = 128;
        public int flags;
    }
}`,
		"Window.java": `package android.view;
public class Window {
    private final WindowManager.LayoutParams attributes = new WindowManager.LayoutParams();
    public WindowManager.LayoutParams getAttributes() { return attributes; }
    public void addFlags(int flags) { attributes.flags |= flags; }
    public void clearFlags(int flags) { attributes.flags &= ~flags; }
}`,
		"JSONObject.java": `package org.json;
import java.util.HashMap;
public class JSONObject extends HashMap<String,Object> {
    public Object opt(String key) { return get(key); }
}`,
		"JSON.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
final class JSON {
    static JSONObject object(Object... fields) {
        JSONObject result = new JSONObject();
        for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
        return result;
    }
}`,
		"KeepAwakeChecks.java": keepAwakeChecks,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile keep-awake checks: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.KeepAwakeChecks").CombinedOutput(); err != nil {
		t.Fatalf("keep-awake window checks: %v\n%s", err, output)
	}
}

const keepAwakeChecks = `
package dev.gofastr.nativeui;
import android.view.Window;
import org.json.JSONObject;
import static android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON;

public class KeepAwakeChecks {
    private static final int UNRELATED_FLAG = 8192;
    private static final JSONObject ENABLE = JSON.object("enabled", true);
    private static final JSONObject RELEASE = JSON.object("enabled", false);

    private static void status(String expected, JSONObject outcome) {
        if (!expected.equals(outcome.opt("status"))) throw new AssertionError(outcome);
    }
    private static void flags(Window window, int expected, String event) {
        if (window.getAttributes().flags != expected) throw new AssertionError(event);
    }
    public static void main(String[] args) {
        KeepAwake awake = new KeepAwake();
        Object first = new Object(), second = new Object();
        Window activity = new Window(), dialog = new Window();
        activity.addFlags(UNRELATED_FLAG);
        int active = UNRELATED_FLAG | FLAG_KEEP_SCREEN_ON;
        awake.show(first, activity);
        status("cancelled", awake.perform(awake.capture(first), ENABLE));
        awake.resume();
        KeepAwake.Scope original = awake.capture(first);
        flags(activity, UNRELATED_FLAG, "show, resume and capture must leave the flag alone");
        status("failed", awake.perform(original, JSON.object()));
        status("failed", awake.perform(original, JSON.object("enabled", "true")));
        status("cancelled", awake.perform(awake.capture(second), ENABLE));
        flags(activity, UNRELATED_FLAG, "malformed and inactive requests changed the flag");
        status("completed", awake.perform(original, ENABLE));
        flags(activity, active, "enable");
        awake.show(first, activity);
        flags(activity, active, "same-screen refresh");
        status("completed", awake.perform(original, RELEASE));
        flags(activity, UNRELATED_FLAG, "explicit release");

        status("completed", awake.perform(original, ENABLE));
        awake.show(second, activity);
        flags(activity, UNRELATED_FLAG, "another screen in the same window must clear the flag");
        status("cancelled", awake.perform(original, ENABLE));
        awake.show(second, dialog);
        KeepAwake.Scope modal = awake.capture(second);
        status("completed", awake.perform(modal, ENABLE));
        awake.release(first);
        flags(activity, UNRELATED_FLAG, "modal must leave the activity window alone");
        flags(dialog, FLAG_KEEP_SCREEN_ON, "stale release affected the modal");
        awake.release(second);
        flags(dialog, 0, "closing the owning screen must clear the dialog flag");
        status("cancelled", awake.perform(modal, ENABLE));

        awake.show(first, activity);
        KeepAwake.Scope beforePause = awake.capture(first);
        status("completed", awake.perform(beforePause, ENABLE));
        awake.pause();
        flags(activity, UNRELATED_FLAG, "backgrounding must clear the flag");
        status("cancelled", awake.perform(awake.capture(first), ENABLE));
        awake.resume();
        flags(activity, UNRELATED_FLAG, "resuming must not restore the flag");
        status("cancelled", awake.perform(beforePause, ENABLE));
        KeepAwake.Scope resumed = awake.capture(first);
        status("completed", awake.perform(resumed, ENABLE));
        status("cancelled", awake.perform(beforePause, RELEASE));
        flags(activity, active, "a stale request cleared the current scope");
        awake.dispose();
        flags(activity, UNRELATED_FLAG, "destroy must clear the flag");
        status("cancelled", awake.perform(resumed, ENABLE));

        KeepAwake other = new KeepAwake();
        activity.addFlags(FLAG_KEEP_SCREEN_ON);
        other.show(first, activity);
        other.resume();
        status("completed", other.perform(other.capture(first), ENABLE));
        other.dispose();
        flags(activity, active, "destroy must preserve a pre-existing window flag");
    }
}
`
