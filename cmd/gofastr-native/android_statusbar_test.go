package main

import (
	"os"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidStatusBarLifecycleWiring(t *testing.T) {
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(source)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	if !strings.Contains(hello, `caps.put(StatusBar.CAPABILITY, "available");`) ||
		!strings.Contains(hello, `operations.put(StatusBar.CAPABILITY, StatusBar.operations());`) ||
		strings.Contains(hello, "statusBar.") {
		t.Fatal("discovery must advertise operations without changing the window")
	}
	for _, section := range []struct{ start, end, want string }{
		{"private void show(Frame frame)", "private void toolbar()", "if(current != frame) endForegroundScreen();"},
		{"public void onTopResumedActivityChanged", "private void endForegroundScreen", "if (!topResumed) endForegroundScreen();"},
		{"private void endForegroundScreen", "protected void onPause", "foregroundGeneration++;"},
		{"private void endForegroundScreen", "protected void onPause", "statusBar.clearOverride();"},
		{"protected void onPause", "protected void onSaveInstanceState", "endForegroundScreen();"},
		{"protected void onDestroy", "JSONObject command(JSONObject request)", "statusBar.clearOverride();"},
		{"private void mutate(", "private void fenceNavigation", `activeWindow && "action".equals(kind) ? foregroundGeneration : -1;`},
		{"private void apply(", "private void ack(", "f==current && actionGeneration==foregroundGeneration"},
		{"protected void onResume", "public void onConfigurationChanged", "applyDeferred(frame);"},
		{"private void applyDeferred(", "private void apply(Frame f,", "apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE,false,null,null,ScreenOrientation.INELIGIBLE,false);"},
	} {
		if !strings.Contains(androidJavaSection(t, activity, section.start, section.end), section.want) {
			t.Errorf("%s must include %q", section.start, section.want)
		}
	}
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(services), `host.statusBarAppearance(operation, admittedAction && foreground)`) {
		t.Fatal("a status-bar service without a current foreground action can reach the window")
	}
}

func TestAndroidStatusBarMasksAndReset(t *testing.T) {
	raw, err := renderandroid.Sources.ReadFile("StatusBar.java")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/androidstatusbar.java")
	if err != nil {
		t.Fatal(err)
	}
	var imports, body strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		switch {
		case strings.HasPrefix(line, "package "), strings.HasPrefix(line, "import android."):
		case strings.HasPrefix(line, "import "):
			imports.WriteString(line + "\n")
		default:
			body.WriteString(line + "\n")
		}
	}
	runAndroidJavaFixture(t, "AndroidStatusBarFixture", imports.String()+string(fixture)+"\n"+body.String())
}

// TestAndroidStatusBarActivityAdmission runs the activity's status-bar
// admission and lifecycle code against the real StatusBar and a fake window.
// The top-resumed callback, endForegroundScreen and onPause run whole; mutate
// contributes its action-generation statements and apply its admission check;
// show and onDestroy run their foreground cleanup statements. Services runs
// its status-bar branch.
func TestAndroidStatusBarActivityAdmission(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		source, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(source)
	}
	activity, services := read("GofastrActivity.java"), read("Services.java")
	through := func(start, end, last string) string {
		t.Helper()
		prefix, _, found := strings.Cut(androidJavaSection(t, activity, start, end), last)
		if !found {
			t.Fatalf("%s does not include %s", strings.TrimSpace(start), last)
		}
		return prefix + last + "    }\n"
	}
	statements := func(section, start, end string) string {
		t.Helper()
		_, rest, foundStart := strings.Cut(section, start)
		body, _, foundEnd := strings.Cut(rest, end)
		if !foundStart || !foundEnd {
			t.Fatalf("statements %q ... %q not found", start, end)
		}
		return start + body + end
	}
	mutate := androidJavaSection(t, activity, "    private void mutate(Frame f,String kind,JSONObject extras,Map<String,String> extra,Runnable accepted,Runnable rejected,Long brightnessReceipt,Long orientationReceipt) {", "    private void fenceNavigation")
	apply := androidJavaSection(t, activity, "    private void apply(Frame f,", "    private void settleService(")
	production := androidJavaSection(t, activity, "    String statusBarAppearance(", "    @Override public void onWindowFocusChanged") +
		androidJavaSection(t, activity, "    @Override public void onTopResumedActivityChanged", "    @Override protected void onSaveInstanceState(") +
		through("    private void show(Frame frame) {", "    private void toolbar()", "endForegroundScreen();\n") +
		through("    @Override protected void onDestroy() {", "    JSONObject command(", "endExtensionScope();\n") +
		"    long actionGeneration(String kind) {\n" +
		statements(mutate, "        boolean activeWindow", "foregroundGeneration : -1;\n") +
		"        return actionGeneration;\n    }\n" +
		"    boolean admitted(Frame f, long actionGeneration) {\n" +
		statements(apply, "        boolean admittedAction", ";\n") +
		"        return admittedAction;\n    }\n"
	dispatch := androidJavaSection(t, services, `            else if(request.has("statusBar")) {`, `            else if(request.has("deviceInfo"))`)
	fixture := strings.NewReplacer("    // Production activity status bar\n", production,
		"            // Production status-bar dispatch\n", dispatch).Replace(androidStatusBarActivityChecks)
	runAndroidAppEventChecks(t, "StatusBarActivityChecks", []string{"StatusBar.java", "Extensions.java"}, map[string]string{
		"ExtensionHost.java": "package dev.gofastr.nativeui; interface ExtensionHost {}",
		"Activity.java": `package android.app;
public class Activity {
    public int pauses, destroys, topResumedChanges;
    public boolean isFinishing() { return false; }
    protected void onPause() { pauses++; }
    protected void onDestroy() { destroys++; }
    public void onTopResumedActivityChanged(boolean topResumed) { topResumedChanges++; }
}`,
		"Build.java": `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`,
		"View.java": `package android.view;
public class View {
    public static final int SYSTEM_UI_FLAG_LIGHT_STATUS_BAR = 0x2000, SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR = 0x10;
    public int flags, writes;
    public int getSystemUiVisibility() { return flags; }
    public void setSystemUiVisibility(int value) { flags = value; writes++; }
}`,
		"WindowInsetsController.java": `package android.view;
public class WindowInsetsController {
    public static final int APPEARANCE_LIGHT_STATUS_BARS = 8, APPEARANCE_LIGHT_NAVIGATION_BARS = 16;
    public int flags, writes;
    public void setSystemBarsAppearance(int value, int mask) { flags = (flags & ~mask) | (value & mask); writes++; }
}`,
		"Window.java": `package android.view;
public class Window {
    public final View decor = new View();
    public final WindowInsetsController controller = new WindowInsetsController();
    public View getDecorView() { return decor; }
    public WindowInsetsController getInsetsController() { return controller; }
}`,
		"StatusBarActivityChecks.java": fixture,
	})
}

const androidStatusBarActivityChecks = `package dev.gofastr.nativeui;
import android.app.Activity;
import android.os.Build;
import android.util.Log;
import android.view.Window;
import android.view.WindowInsetsController;
import org.json.JSONObject;

public class StatusBarActivityChecks extends Activity {
    final class Frame {
        boolean retired;
        void suspend() {}
    }
    final class KeepAwake {
        void pause() {}
        void dispose() {}
    }
    final class Brightness {
        void invalidate() {}
    }
    final class Events {
        void audioVisibility(boolean visible) {}
        void motionVisibility(boolean visible) {}
        void close() {}
    }
    final class Orientation {
        String run(String operation, long lease) { return "cancelled"; }
        void release() {}
    }
    final class MainHandler {
        void removeCallbacks(Runnable r) {}
    }
    final MainHandler main = new MainHandler();
    final Runnable geofenceMaintenance = () -> {};
    final class PdfPreviewCoordinator {
        void closeActive() {}
    }
    final class Services {
        final StatusBarActivityChecks host = StatusBarActivityChecks.this;
        final Brightness brightness = new Brightness();
        boolean foreground = true;
        int foregroundLosses;
        JSONObject finished;
        void pause() { foreground = false; }
        void foregroundScreenLost() { foregroundLosses++; }
        void finish(JSONObject outcome) { finished = outcome; }
        void run(JSONObject request, boolean admittedAction) {
            finished = null;
            if (false) {}
            // Production status-bar dispatch
            else throw new AssertionError("the status-bar request was not dispatched");
        }
    }

    private boolean destroyed, foreground, leftSinceAction, topResumed;
    private long foregroundGeneration, clipboardGeneration;
    private Extensions.ForegroundScope extensionScope;
    private Frame current;
    private Events events = new Events();
    final KeepAwake keepAwake = new KeepAwake();
    final Services services = new Services();
    private final Orientation orientation = new Orientation();
    private final Window window = new Window();
    private final StatusBar statusBar = new StatusBar(window, () -> false);
    private final PdfPreviewCoordinator pdfPreviews = new PdfPreviewCoordinator();

    void cancelRefresh() {}
    void stopWatch() {}
    void checkpoint(Frame frame, Object done) {}
    void lockProtectedFrames() {}

    // Production activity status bar

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        new StatusBarActivityChecks().verify();
    }

    // The light app theme uses dark icons, so the light-status-bar bit is set
    // unless a light-icons override is active.
    boolean lightIcons() {
        return (window.controller.flags & WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS) == 0;
    }

    String request(Frame frame, long generation, String operation) {
        services.run(JSON.object("statusBar", JSON.object("operation", operation)), admitted(frame, generation));
        check(services.finished != null, operation + " did not finish");
        return services.finished.optString("status");
    }

    void refused(Frame frame, long generation, String reason) {
        int writes = window.controller.writes;
        check(request(frame, generation, "light-icons").equals("cancelled"), reason + " was admitted");
        check(window.controller.writes == writes, reason + " changed the status bar");
    }

    long hold(Frame frame) {
        long generation = actionGeneration("action");
        check(request(frame, generation, "light-icons").equals("completed") && lightIcons(), "an eligible action did not set light icons");
        return generation;
    }

    void ended(long generation, Frame frame, String reason) {
        check(!lightIcons(), reason + " did not restore the app theme");
        refused(frame, generation, "an action from before " + reason);
    }

    void verify() {
        Frame screen = new Frame(), other = new Frame();
        current = screen;
        foreground = true;
        statusBar.themeChanged();
        check(!lightIcons(), "the light theme did not start with dark icons");

        // API 29+ admits actions only while the activity is top-resumed.
        refused(screen, actionGeneration("action"), "an action before the activity became top-resumed");
        onTopResumedActivityChanged(true);
        check(topResumedChanges == 1, "the top-resumed callback did not reach Activity");
        refused(screen, actionGeneration("service-result"), "a non-action command");
        refused(other, actionGeneration("action"), "an action from a screen that is not current");
        long generation = hold(screen);
        check(request(screen, generation, "reset").equals("completed") && !lightIcons(), "reset did not restore the app theme");

        generation = hold(screen);
        Extensions.ForegroundScope scope = foregroundExtensionScope(screen);
        onTopResumedActivityChanged(false);
        check(!scope.isActive() && foregroundExtensionScope(screen) == null, "losing top-resumed state kept the extension scope");
        ended(generation, screen, "losing top-resumed state");
        refused(screen, actionGeneration("action"), "an action from a resumed activity that is not top-resumed");
        foreground = false;
        refused(screen, actionGeneration("action"), "an action from a paused activity");
        foreground = true;

        // Before API 29 Android sends no top-resumed signal.
        Build.VERSION.SDK_INT = 28;
        generation = actionGeneration("action");
        check(request(screen, generation, "light-icons").equals("completed") && window.decor.writes == 1,
                "API 28 required a top-resumed signal it never sends");
        statusBar.clearOverride();
        Build.VERSION.SDK_INT = 34;
        onTopResumedActivityChanged(true);

        generation = hold(screen);
        scope = foregroundExtensionScope(screen);
        int losses = services.foregroundLosses;
        onPause();
        check(!scope.isActive(), "onPause kept the extension scope");
        check(pauses == 1 && !foreground, "onPause did not finish");
        check(services.foregroundLosses == losses + 1, "pausing must revoke compiled service authority");
        ended(generation, screen, "pausing the activity");
        foreground = true;
        services.foreground = true;

        generation = hold(screen);
        scope = foregroundExtensionScope(screen);
        losses = services.foregroundLosses;
        show(screen);
        check(scope == foregroundExtensionScope(screen) && scope.isActive(), "showing the same screen replaced its extension scope");
        check(services.foregroundLosses == losses, "showing the same screen must keep compiled service authority");
        check(lightIcons() && request(screen, generation, "reset").equals("completed"), "showing the same screen ended its override");
        generation = hold(screen);
        show(other);
        check(services.foregroundLosses == losses + 1, "changing screens must revoke compiled service authority");
        current = other;
        check(!scope.isActive() && foregroundExtensionScope(screen) == null, "showing another screen kept the old scope");
        ended(generation, other, "showing another screen");

        hold(other);
        scope = foregroundExtensionScope(other);
        onDestroy();
        check(!scope.isActive(), "onDestroy kept the extension scope");
        check(destroyed && !lightIcons(), "destroying the activity did not restore the app theme");
    }
}`
