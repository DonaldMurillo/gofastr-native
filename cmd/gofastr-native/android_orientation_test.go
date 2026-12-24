package main

import (
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidOrientationWiring(t *testing.T) {
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(source)
	for _, section := range []struct {
		start, end, contains string
	}{
		{"public void onTopResumedActivityChanged", "private boolean orientationForeground", "if (!topResumed) releaseOrientation()"},
		{"protected void onPause", "protected void onSaveInstanceState", "releaseOrientation()"},
		{"protected void onDestroy", "JSONObject command", "releaseOrientation()"},
		{"private void show(Frame", "private void toolbar()", "if (current != frame) releaseOrientation()"},
		{"private void mutate(Frame", "private void fenceNavigation", `orientation.actionLease("action".equals(kind) && orientationForeground(f))`},
		{"private void apply(Frame", "private void ack(", "orientationReceipt && (!orientationForeground(f) || !orientation.owns(orientationLease))"},
	} {
		body := androidJavaSection(t, activity, section.start, section.end)
		if !strings.Contains(body, section.contains) {
			t.Errorf("%s omits %s", section.start, section.contains)
		}
	}
	configuration := androidJavaSection(t, activity, "public void onConfigurationChanged", "private void systemBars")
	if !strings.Contains(configuration, "frame.update()") || strings.Contains(configuration, "releaseOrientation()") || strings.Contains(configuration, "frame.build()") {
		t.Fatal("configuration changes must update the mounted screen and retain its orientation owner")
	}
	for _, renderer := range []string{"native", "webview"} {
		a := nativeApp(t).forAndroid(36)
		a.Renderer = renderer
		manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		want := `android:configChanges="orientation|screenSize|screenLayout|keyboardHidden|uiMode`
		if renderer == "native" {
			want += "|smallestScreenSize|locale|layoutDirection"
		}
		if !strings.Contains(string(manifest), want+`"`) || strings.Contains(string(manifest), "android.permission.WRITE_SETTINGS") {
			t.Errorf("%s has unexpected orientation configuration", renderer)
		}
	}
}

func TestAndroidOrientationWithFakeActivity(t *testing.T) {
	runAndroidAppEventChecks(t, "OrientationChecks", []string{"ScreenOrientation.java"}, map[string]string{
		"ActivityInfo.java": `package android.content.pm;
public class ActivityInfo {
    public static final int SCREEN_ORIENTATION_UNSPECIFIED = -1;
    public static final int SCREEN_ORIENTATION_LANDSCAPE = 0;
    public static final int SCREEN_ORIENTATION_PORTRAIT = 1;
    public static final int SCREEN_ORIENTATION_USER = 2;
}`,
		"Activity.java": `package android.app;
public class Activity {
    public int preference, reads, writes;
    public boolean refuse;
    public int getRequestedOrientation() { reads++; return preference; }
    public void setRequestedOrientation(int value) {
        if (refuse) throw new IllegalStateException("rejected");
        writes++;
        preference = value;
    }
}`,
		"OrientationChecks.java": `package dev.gofastr.nativeui;
import android.app.Activity;
import static android.content.pm.ActivityInfo.*;
import java.util.List;

public class OrientationChecks {
    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        Activity activity = new Activity();
        activity.preference = SCREEN_ORIENTATION_USER;
        ScreenOrientation orientation = new ScreenOrientation(activity);
        check(ScreenOrientation.operations().equals(List.of("portrait", "landscape", "reset")), "operation discovery");
        long first = orientation.actionLease(true);
        check(orientation.run("landscape", orientation.actionLease(false)).equals("cancelled"), "inactive action");
        check(orientation.run("sensor", first).equals("unsupported"), "invalid operation");
        check(orientation.run("reset", first).equals("completed"), "reset without an override");
        check(activity.reads == 0 && activity.writes == 0, "discovery and refused requests leave the activity alone");

        check(orientation.run("landscape", first).equals("completed"), "landscape request");
        check(activity.preference == SCREEN_ORIENTATION_LANDSCAPE, "landscape preference");
        check(orientation.run("portrait", first).equals("completed"), "portrait request");
        check(activity.preference == SCREEN_ORIENTATION_PORTRAIT, "portrait preference");
        check(orientation.run("reset", first).equals("completed"), "explicit reset");
        check(activity.preference == SCREEN_ORIENTATION_USER && activity.reads == 1, "restore the original non-default preference");

        activity.preference = SCREEN_ORIENTATION_UNSPECIFIED;
        orientation.run("landscape", first);
        orientation.release();
        check(activity.preference == SCREEN_ORIENTATION_UNSPECIFIED && !orientation.owns(first), "departure restores the default");
        long next = orientation.actionLease(true);
        orientation.run("portrait", next);
        int writes = activity.writes;
        check(orientation.run("reset", first).equals("cancelled") && activity.writes == writes, "a stale reset cannot clear a new owner's override");
        orientation.release();
        orientation.release();
        check(orientation.run("landscape", next).equals("cancelled"), "a pre-pause reply cannot apply after resume");
        check(activity.preference == SCREEN_ORIENTATION_UNSPECIFIED && activity.writes == writes + 1, "repeated release restores only once");

        long active = orientation.actionLease(true);
        orientation.run("portrait", active);
        activity.refuse = true;
        try {
            orientation.release();
            throw new AssertionError("restore failure was not reported");
        } catch (IllegalStateException expected) {
            check(!orientation.owns(active), "failed restore must still revoke the old owner");
        }
        activity.refuse = false;
        orientation.release();
        check(activity.preference == SCREEN_ORIENTATION_UNSPECIFIED, "later release retries the captured preference");
    }
}`,
	})
}

// TestAndroidOrientationActivityReleaseAndAdmission runs the activity's
// orientation eligibility, lifecycle release and service dispatch code against
// the real ScreenOrientation and a fake Activity. onPause and the top-resumed
// callback run whole; show and onDestroy run their statements up to and
// including the release call; Services runs its orientation branch.
func TestAndroidOrientationActivityReleaseAndAdmission(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		source, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(source)
	}
	activity, services := read("GofastrActivity.java"), read("Services.java")
	throughRelease := func(start, end string) string {
		t.Helper()
		section := androidJavaSection(t, activity, start, end)
		prefix, _, found := strings.Cut(section, "releaseOrientation();\n")
		if !found {
			t.Fatalf("%s does not release the orientation override", strings.TrimSpace(start))
		}
		return prefix + "releaseOrientation();\n    }\n"
	}
	production := androidJavaSection(t, activity, "    @Override public void onTopResumedActivityChanged", "    @Override protected void onSaveInstanceState(") +
		throughRelease("    private void show(Frame frame) {", "    private void toolbar()") +
		throughRelease("    @Override protected void onDestroy() {", "    JSONObject command(")
	dispatch := androidJavaSection(t, services, `            else if(request.has("orientation")) {`, `            else if(request.has("print"))`)
	for _, check := range []struct{ start, end, call string }{
		{"private void switchTab(", "public void onBackPressed()", "show(stack.get(stack.size()-1))"},
		{"public void navigate(String route)", "private void switchTab(", "activeTab=entry.getKey();show(target)"},
	} {
		if !strings.Contains(androidJavaSection(t, activity, check.start, check.end), check.call) {
			t.Errorf("%s does not show the selected screen through show(Frame)", check.start)
		}
	}
	fixture := strings.NewReplacer("    // Production activity orientation\n", production,
		"            // Production orientation dispatch\n", dispatch).Replace(androidOrientationActivityChecks)
	runAndroidAppEventChecks(t, "OrientationActivityChecks", []string{"ScreenOrientation.java", "Extensions.java"}, map[string]string{
		"ExtensionHost.java": "package dev.gofastr.nativeui; interface ExtensionHost {}",
		"View.java":          "package android.view; public class View {}",
		"ActivityInfo.java": `package android.content.pm;
public class ActivityInfo {
    public static final int SCREEN_ORIENTATION_UNSPECIFIED = -1;
    public static final int SCREEN_ORIENTATION_LANDSCAPE = 0;
    public static final int SCREEN_ORIENTATION_PORTRAIT = 1;
}`,
		"Activity.java": `package android.app;
public class Activity {
    public int preference = -1, writes;
    public int pauses, destroys, topResumedChanges;
    public boolean isFinishing() { return false; }
    public int getRequestedOrientation() { return preference; }
    public void setRequestedOrientation(int value) { writes++; preference = value; }
    protected void onPause() { pauses++; }
    protected void onDestroy() { destroys++; }
    public void onTopResumedActivityChanged(boolean topResumed) { topResumedChanges++; }
}`,
		"Build.java": `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`,
		"OrientationActivityChecks.java": fixture,
	})
}

const androidOrientationActivityChecks = `package dev.gofastr.nativeui;
import android.app.Activity;
import android.os.Build;
import android.util.Log;
import org.json.JSONObject;
import static android.content.pm.ActivityInfo.*;

public class OrientationActivityChecks extends Activity {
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
    final class StatusBar {
        void clearOverride() {}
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
        final OrientationActivityChecks host = OrientationActivityChecks.this;
        final Brightness brightness = new Brightness();
        JSONObject finished;
        void pause() {}
        void foregroundScreenLost() {}
        void finish(JSONObject outcome) { finished = outcome; }
        JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); }
        void run(JSONObject request, long orientationLease) {
            finished = null;
            if (false) {}
            // Production orientation dispatch
            else throw new AssertionError("the orientation request was not dispatched");
        }
    }

    private boolean destroyed, foreground, leftSinceAction, topResumed;
    private long foregroundGeneration, clipboardGeneration;
    private Frame current;
    private Events events;
    final KeepAwake keepAwake = new KeepAwake();
    final Services services = new Services();
    private final StatusBar statusBar = new StatusBar();
    private final PdfPreviewCoordinator pdfPreviews = new PdfPreviewCoordinator();
    private final ScreenOrientation orientation = new ScreenOrientation(this);
    private Extensions.ForegroundScope extensionScope;

    void cancelRefresh() {}
    void stopWatch() {}
    void checkpoint(Frame frame, Object done) {}
    void lockProtectedFrames() {}

    // Production activity orientation

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        new OrientationActivityChecks().verify();
    }

    void verify() {
        Frame screen = new Frame(), other = new Frame();
        current = screen;
        foreground = true;
        events = new Events();

        // API 29+ requires the activity to be top-resumed; earlier versions do not report it.
        check(!orientationForeground(screen), "a screen was eligible before its activity became top-resumed");
        onTopResumedActivityChanged(true);
        check(orientationForeground(screen), "the current top-resumed foreground screen was not eligible");
        check(!orientationForeground(other), "a screen that is not current was eligible");
        foreground = false;
        check(!orientationForeground(screen), "a paused activity's screen was eligible");
        foreground = true;
        topResumed = false;
        check(!orientationForeground(screen), "a screen was eligible after another activity became top-resumed");
        Build.VERSION.SDK_INT = 28;
        check(orientationForeground(screen), "API 28 requires a top-resumed signal it never sends");
        check(!orientationForeground(other), "a screen that is not current was eligible on API 28");
        Build.VERSION.SDK_INT = 34;
        onTopResumedActivityChanged(true);

        // The first lease has generation zero; start from a later one so a
        // dropped lease cannot pass as the owner.
        releaseOrientation();
        long lease = orientation.actionLease(orientationForeground(screen));
        check(lease > 0, "the eligible lease did not follow the release");
        dispatch("landscape", lease, "completed", SCREEN_ORIENTATION_LANDSCAPE);
        check("App orientation request accepted.".equals(services.finished.optString("message")), "completed message");
        dispatch("portrait", ScreenOrientation.INELIGIBLE, "cancelled", SCREEN_ORIENTATION_LANDSCAPE);
        dispatch("portrait", orientation.actionLease(orientationForeground(other)), "cancelled", SCREEN_ORIENTATION_LANDSCAPE);
        dispatch("reset", lease, "completed", SCREEN_ORIENTATION_UNSPECIFIED);

        lease = hold();
        onPause();
        released(lease, "pausing the activity");
        check(pauses == 1 && !foreground, "onPause did not finish");
        foreground = true;

        lease = hold();
        show(current);
        check(orientation.owns(lease) && preference == SCREEN_ORIENTATION_LANDSCAPE, "showing the same screen released its override");
        show(other);
        released(lease, "showing another screen");

        lease = hold();
        onTopResumedActivityChanged(false);
        released(lease, "losing top-resumed state");
        check(!orientationForeground(screen), "a screen stayed eligible after losing top-resumed state");
        onTopResumedActivityChanged(true);

        lease = hold();
        onDestroy();
        released(lease, "destroying the activity");
        check(destroyed, "onDestroy did not run");
    }

    long hold() {
        long lease = orientation.actionLease(orientationForeground(current));
        dispatch("landscape", lease, "completed", SCREEN_ORIENTATION_LANDSCAPE);
        return lease;
    }

    void released(long lease, String reason) {
        check(preference == SCREEN_ORIENTATION_UNSPECIFIED && !orientation.owns(lease), reason + " did not restore the app preference");
        int before = writes;
        dispatch("portrait", lease, "cancelled", SCREEN_ORIENTATION_UNSPECIFIED);
        check(writes == before, "a reply admitted before " + reason + " changed the orientation");
    }

    void dispatch(String operation, long lease, String status, int preference) {
        services.run(JSON.object("orientation", JSON.object("operation", operation)), lease);
        check(services.finished != null && status.equals(services.finished.optString("status")),
                operation + " finished with " + services.finished + ", expected " + status);
        check(this.preference == preference, operation + " left preference " + this.preference + ", expected " + preference);
    }
}`
