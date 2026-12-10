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
