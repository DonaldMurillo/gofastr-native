package android_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// TestAndroidScreenViewportJVM runs ScreenViewport against small stand-ins
// for the Android classes it reads: whole-dp rounding, the configuration
// fallback before layout, tablet and foldable classes, and the wire shape.
func TestAndroidScreenViewportJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	source, err := renderandroid.Sources.ReadFile("ScreenViewport.java")
	if err != nil {
		t.Fatal(err)
	}
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{
		`caps.put("viewport/v1", "available");`,
		"addOnLayoutChangeListener(",
		"observeViewport();",
		`viewport == null ? "refresh-view" : "viewport"`,
		`omitUnknownCapability(hello, "viewport/v1", message)`,
		`advertised.remove("viewport/v1");`,
		`if (viewportEnabled && openViewport != null) { put(request, "viewport", openViewport.wire());`,
		`destroyed || !viewportEnabled || connection.isEmpty() || next == null || next.equals(reportedViewport)`,
		`foreground && !navigationPending`,
		`next.equals(screenViewport)`,
		"main.removeCallbacks(viewportReport);",
		"main.postDelayed(viewportReport, ScreenViewport.SETTLE_MILLIS);",
	} {
		if !strings.Contains(string(activity), token) {
			t.Errorf("GofastrActivity.java lost viewport/v1 wiring: %s", token)
		}
	}
	for _, token := range []string{`put(hello, "viewport"`, "attachHelloViewport("} {
		if strings.Contains(string(activity), token) {
			t.Errorf("GofastrActivity.java puts viewport data in hello before negotiation: %s", token)
		}
	}
	dir := t.TempDir()
	files := []string{
		writeJavaFile(t, dir, "dev/gofastr/nativeui/ScreenViewport.java", string(source)),
		writeJavaFile(t, dir, "android/content/res/Configuration.java", `package android.content.res;
public class Configuration { public int screenWidthDp, screenHeightDp, smallestScreenWidthDp; }
`),
		writeJavaFile(t, dir, "android/util/DisplayMetrics.java", `package android.util;
public class DisplayMetrics { public float density; }
`),
		writeJavaFile(t, dir, "android/view/View.java", `package android.view;
public class View {
    public int width, height;
    public int getWidth() { return width; }
    public int getHeight() { return height; }
}
`),
		writeJavaFile(t, dir, "org/json/JSONObject.java", `package org.json;
public class JSONObject extends java.util.LinkedHashMap<String, Object> {
    public JSONObject put(String key, Object value) { super.put(key, value); return this; }
}
`),
		writeJavaFile(t, dir, "dev/gofastr/nativeui/JSON.java", `package dev.gofastr.nativeui;
import org.json.JSONObject;
final class JSON {
    static JSONObject object(Object... pairs) {
        JSONObject out = new JSONObject();
        for (int i = 0; i < pairs.length; i += 2) out.put((String) pairs[i], pairs[i + 1]);
        return out;
    }
}
`),
		writeJavaFile(t, dir, "dev/gofastr/nativeui/ViewportCheck.java", `package dev.gofastr.nativeui;
import android.content.res.Configuration;
import android.util.DisplayMetrics;
import android.view.View;
import org.json.JSONObject;

public class ViewportCheck {
    static void check(boolean ok, String message) { if (!ok) throw new AssertionError(message); }
    public static void main(String[] args) {
        Configuration phone = new Configuration();
        phone.screenWidthDp = 411; phone.screenHeightDp = 891; phone.smallestScreenWidthDp = 411;
        DisplayMetrics metrics = new DisplayMetrics(); metrics.density = 2.625f;
        View window = new View();

        // Before layout, the configuration gives the size.
        ScreenViewport early = ScreenViewport.of(window, phone, metrics, false);
        check(early.width == 411 && early.height == 891 && early.deviceClass.equals("phone"), "configuration fallback");
        check(early.orientation().equals("portrait") && early.sizeClass().equals("compact"), "phone classes");
        check(early.scale == 2.63, "scale rounds to hundredths: " + early.scale);

        // After layout, the window's pixels are converted to whole dp.
        window.width = 1080; window.height = 2340;
        ScreenViewport laidOut = ScreenViewport.of(window, phone, metrics, false);
        check(laidOut.width == 411 && laidOut.height == 891, "dp " + laidOut.width + "x" + laidOut.height);
        window.width = 1079;
        check(ScreenViewport.of(window, phone, metrics, false).equals(laidOut), "a sub-dp change is the same viewport");
        window.width = 2340; window.height = 1080;
        ScreenViewport rotated = ScreenViewport.of(window, phone, metrics, false);
        check(!rotated.equals(laidOut) && rotated.orientation().equals("landscape") && rotated.sizeClass().equals("expanded"), "rotation");

        Configuration tablet = new Configuration();
        tablet.screenWidthDp = 1280; tablet.screenHeightDp = 800; tablet.smallestScreenWidthDp = 800;
        DisplayMetrics mdpi = new DisplayMetrics(); mdpi.density = 1f;
        ScreenViewport large = ScreenViewport.of(new View(), tablet, mdpi, false);
        check(large.deviceClass.equals("tablet") && large.sizeClass().equals("expanded"), "tablet");
        check(ScreenViewport.of(new View(), tablet, mdpi, true).deviceClass.equals("foldable"), "a hinge makes a foldable");

        DisplayMetrics ldpi = new DisplayMetrics(); ldpi.density = 0.75f;
        check(ScreenViewport.of(new View(), phone, ldpi, false).scale == 1.0, "density below one reports one");
        check(ScreenViewport.of(0f, 100f, 2f, 0, false) == null, "zero width");
        check(ScreenViewport.of(20000f, 100f, 2f, 0, false) == null, "too wide");
        check(ScreenViewport.of(Float.NaN, 100f, 2f, 0, false) == null, "NaN width");

        JSONObject wire = rotated.wire();
        check(wire.size() == 6, "wire " + wire);
        check(Integer.valueOf(2340 * 1000 / 2625).equals(wire.get("width")), "width " + wire.get("width"));
        check("landscape".equals(wire.get("orientation")) && "expanded".equals(wire.get("sizeClass")) && "phone".equals(wire.get("deviceClass")), "wire classes " + wire);
        check(Double.valueOf(2.63).equals(wire.get("scale")), "wire scale " + wire.get("scale"));
    }
}
`),
	}
	classes := filepath.Join(dir, "classes")
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, files...)
	if out, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac viewport check: %v\n%s", err, out)
	}
	if out, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.ViewportCheck").CombinedOutput(); err != nil {
		t.Fatalf("java viewport check: %v\n%s", err, out)
	}
}
