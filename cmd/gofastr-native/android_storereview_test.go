package main

import (
	"bytes"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidStoreReviewManifest(t *testing.T) {
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, renderer+" Android manifest", manifest)
			_, afterQueries, _ := bytes.Cut(manifest, []byte("<queries>"))
			queries, _, _ := bytes.Cut(afterQueries, []byte("</queries>"))
			playQuery := []byte(`<package android:name="com.android.vending" />`)
			marketQuery := []byte(`<data android:scheme="market" android:host="details" />`)
			if got := bytes.Contains(queries, playQuery); got != (renderer == "native") {
				t.Errorf("Play Store package query present = %t", got)
			}
			if got := bytes.Contains(queries, marketQuery); got != (renderer == "native") {
				t.Errorf("market://details query present = %t", got)
			}
			if bytes.Contains(manifest, []byte("QUERY_ALL_PACKAGES")) {
				t.Fatal("manifest must not declare QUERY_ALL_PACKAGES")
			}
		})
	}
}

func TestAndroidStoreReviewWiring(t *testing.T) {
	activitySource, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(activitySource)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	for _, want := range []string{
		"boolean storeReview = StoreReview.available(this);",
		`caps.put(StoreReview.CAPABILITY, storeReview ? "available" : "unavailable");`,
		"if (storeReview) operations.put(StoreReview.CAPABILITY, StoreReview.operations());",
		"else operations.remove(StoreReview.CAPABILITY);",
	} {
		if !strings.Contains(hello, want) {
			t.Errorf("GofastrActivity hello missing %q", want)
		}
	}
	if strings.Contains(hello, "StoreReview.request") {
		t.Fatal("discovery must check availability without invoking a review handoff")
	}

	servicesSource, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	services := string(servicesSource)
	dispatch := androidJavaSection(t, services, `            else if(request.has("storeReview")) {`, `            else if(request.has("statusBar")) {`)
	if !strings.Contains(dispatch, `finish(StoreReview.request(host, request.optJSONObject("storeReview"), admittedAction && foreground));`) {
		t.Fatalf("Services storeReview dispatch missing admittedAction && foreground gate: %s", dispatch)
	}
}

func TestAndroidStoreReviewResolutionAndHandoff(t *testing.T) {
	servicesSource, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	dispatch := androidJavaSection(t, string(servicesSource), `            else if(request.has("storeReview")) {`, `            else if(request.has("statusBar")) {`)
	checks := strings.Replace(androidStoreReviewChecks, "            // Production store-review dispatch\n", dispatch, 1)

	runAndroidAppEventChecks(t, "StoreReviewChecks", []string{"StoreReview.java"}, map[string]string{
		"Uri.java": `package android.net;
public class Uri {
    private final String value;
    private Uri(String value) { this.value = value; }
    public static Uri parse(String value) { return new Uri(value); }
    public String toString() { return value; }
}`,
		"Intent.java": `package android.content;
import android.net.Uri;
public class Intent {
    public static final String ACTION_VIEW = "android.intent.action.VIEW";
    public final String action;
    public final Uri data;
    public String pkg;
    public String componentPackage;
    public String componentClass;
    public Intent(String action, Uri data) {
        this.action = action;
        this.data = data;
    }
    public Intent setPackage(String pkg) {
        this.pkg = pkg;
        return this;
    }
    public Intent setClassName(String pkg, String cls) {
        this.componentPackage = pkg;
        this.componentClass = cls;
        return this;
    }
}`,
		"ActivityNotFoundException.java": `package android.content;
public class ActivityNotFoundException extends RuntimeException {
    public ActivityNotFoundException(String message) { super(message); }
}`,
		"ApplicationInfo.java": `package android.content.pm;
public class ApplicationInfo {
    public boolean enabled = true;
}`,
		"ActivityInfo.java": `package android.content.pm;
public class ActivityInfo {
    public String packageName;
    public String name;
    public boolean exported = true;
    public boolean enabled = true;
    public ApplicationInfo applicationInfo = new ApplicationInfo();
}`,
		"ResolveInfo.java": `package android.content.pm;
public class ResolveInfo {
    public ActivityInfo activityInfo;
}`,
		"PackageManager.java": `package android.content.pm;
import android.content.Intent;
public class PackageManager {
    public static final int MATCH_DEFAULT_ONLY = 0x00010000;
    public ResolveInfo playResult;
    public ResolveInfo marketResult;
    public RuntimeException resolveError;
    public int resolveCalls;
    public ResolveInfo resolveActivity(Intent intent, int flags) {
        resolveCalls++;
        if (flags != MATCH_DEFAULT_ONLY) throw new AssertionError("expected MATCH_DEFAULT_ONLY");
        if (resolveError != null) throw resolveError;
        if ("com.android.vending".equals(intent.pkg)) return playResult;
        return marketResult;
    }
}`,
		"Context.java": `package android.content;
import android.content.pm.PackageManager;
public class Context {
    public String packageName = "dev.example.notes";
    public PackageManager packageManager = new PackageManager();
    public String getPackageName() { return packageName; }
    public PackageManager getPackageManager() { return packageManager; }
}`,
		"Activity.java": `package android.app;
import android.content.Context;
import android.content.Intent;
import java.util.ArrayList;
import java.util.List;
public class Activity extends Context {
    public final List<Intent> started = new ArrayList<>();
    public RuntimeException startError;
    public void startActivity(Intent intent) {
        if (startError != null) throw startError;
        started.add(intent);
    }
}`,
		"Services.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public final class Services {
    public static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}`,
		"StoreReviewChecks.java": checks,
	})
}

const androidStoreReviewChecks = `package dev.gofastr.nativeui;
import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.content.pm.ActivityInfo;
import android.content.pm.ApplicationInfo;
import android.content.pm.ResolveInfo;
import java.util.List;
import org.json.JSONObject;

public class StoreReviewChecks {
    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    static ResolveInfo handler(String pkg, String cls, boolean exported, boolean enabled, boolean appEnabled) {
        ActivityInfo info = new ActivityInfo();
        info.packageName = pkg;
        info.name = cls;
        info.exported = exported;
        info.enabled = enabled;
        info.applicationInfo = new ApplicationInfo();
        info.applicationInfo.enabled = appEnabled;
        ResolveInfo resolved = new ResolveInfo();
        resolved.activityInfo = info;
        return resolved;
    }

    static final class ServicesHarness {
        final Activity host;
        boolean foreground;
        JSONObject finished;

        ServicesHarness(Activity host) { this.host = host; }

        void finish(JSONObject outcome) { finished = outcome; }

        void run(JSONObject request, boolean admittedAction) {
            finished = null;
            if (false) {}
            // Production store-review dispatch
            else throw new AssertionError("storeReview request was not dispatched");
        }
    }

    public static void main(String[] args) {
        check(StoreReview.CAPABILITY.equals("store-review/v1"), "capability name");
        check(StoreReview.operations().equals(List.of("request")), "advertised operations");

        Activity host = new Activity();
        host.packageName = "dev.example.notes";

        // No store installed -> unavailable without launching anything.
        check(!StoreReview.available(host), "available without any store handler");
        check(host.started.isEmpty(), "availability check launched an activity");

        // Disabled activity, disabled app, non-exported activity, or self-loopback -> unavailable.
        host.packageManager.playResult = handler("com.android.vending", "com.android.vending.AssetBrowserActivity", true, false, true);
        check(!StoreReview.available(host), "disabled Play activity reported available");
        host.packageManager.playResult = handler("com.android.vending", "com.android.vending.AssetBrowserActivity", true, true, false);
        check(!StoreReview.available(host), "disabled Play application reported available");
        host.packageManager.playResult = handler("com.android.vending", "com.android.vending.AssetBrowserActivity", false, true, true);
        check(!StoreReview.available(host), "non-exported Play activity reported available");
        host.packageManager.playResult = handler("evil.store", "evil.store.Spoof", true, true, true);
        check(!StoreReview.available(host), "spoofed package matched Play probe");
        host.packageManager.playResult = null;
        host.packageManager.marketResult = handler("dev.example.notes", "dev.example.notes.MainActivity", true, true, true);
        check(!StoreReview.available(host), "self package resolved as store handler");
        host.packageManager.marketResult = null;

        // SecurityException during discovery -> unavailable (no throw).
        host.packageManager.resolveError = new SecurityException("blocked");
        check(!StoreReview.available(host), "SecurityException should report unavailable");
        JSONObject blocked = StoreReview.request(host, JSON.object("operation", "request"), true);
        check("failed".equals(blocked.optString("status")) && !blocked.has("storeReview"), "resolve SecurityException must fail");
        host.packageManager.resolveError = null;

        // Invalid package name -> unavailable and unsupported.
        host.packageName = "dev.example.notes&evil=1";
        host.packageManager.playResult = handler("com.android.vending", "com.android.vending.AssetBrowserActivity", true, true, true);
        check(!StoreReview.available(host), "invalid package name accepted");
        host.packageName = "dev.example.notes";

        // Missing/disabled handler -> unsupported.
        host.packageManager.playResult = null;
        host.packageManager.marketResult = null;
        JSONObject unsupported = StoreReview.request(host, JSON.object("operation", "request"), true);
        check("unsupported".equals(unsupported.optString("status")) && !unsupported.has("storeReview"), "missing handler status");
        check(host.started.isEmpty(), "missing handler launched activity");

        // Invalid request / unknown operation.
        JSONObject nullReq = StoreReview.request(host, null, true);
        check("failed".equals(nullReq.optString("status")) && !nullReq.has("storeReview"), "null request must fail");
        JSONObject unknownOp = StoreReview.request(host, JSON.object("operation", "prompt"), true);
        check("unsupported".equals(unknownOp.optString("status")) && !unknownOp.has("storeReview"), "unknown operation must be unsupported");

        // Play Store installed -> preferred, pinned to com.android.vending, own-package-only URI.
        host.packageManager.playResult = handler("com.android.vending", "com.android.vending.AssetBrowserActivity", true, true, true);
        host.packageManager.marketResult = handler("org.other.store", "org.other.store.Details", true, true, true);
        check(StoreReview.available(host), "Play Store should be available");
        check(host.started.isEmpty(), "available() must not call startActivity");

        // Not admitted -> cancelled before resolving or launching.
        int resolvesBefore = host.packageManager.resolveCalls;
        JSONObject notAdmitted = StoreReview.request(host, JSON.object("operation", "request"), false);
        check("cancelled".equals(notAdmitted.optString("status")) && !notAdmitted.has("storeReview"), "unadmitted request must cancel");
        check(host.packageManager.resolveCalls == resolvesBefore && host.started.isEmpty(), "cancelled request touched PM or launched");

        // Admitted request ignores any spoofed fields and launches own-package market:// URI pinned to Play Store.
        JSONObject reqWithSpoof = JSON.object("operation", "request", "packageName", "other.app", "url", "https://evil.example");
        JSONObject completed = StoreReview.request(host, reqWithSpoof, true);
        check("completed".equals(completed.optString("status")), "admitted Play handoff status: " + completed);
        JSONObject payload = completed.optJSONObject("storeReview");
        check(payload != null && payload.optBoolean("handedOff"), "completed handoff must carry handedOff:true");
        check(host.started.size() == 1, "expected 1 startActivity call");
        Intent launched = host.started.get(0);
        check(Intent.ACTION_VIEW.equals(launched.action), "action must be ACTION_VIEW");
        check("market://details?id=dev.example.notes".equals(launched.data.toString()), "URI must target own package only: " + launched.data);
        check("com.android.vending".equals(launched.componentPackage) && "com.android.vending.AssetBrowserActivity".equals(launched.componentClass),
                "Play Store component must be pinned");

        // Alternative store fallback when Play Store is absent.
        host.packageManager.playResult = null;
        host.started.clear();
        check(StoreReview.available(host), "alternative store should be available");
        JSONObject alt = StoreReview.request(host, JSON.object("operation", "request"), true);
        check("completed".equals(alt.optString("status")) && alt.optJSONObject("storeReview").optBoolean("handedOff"), "alternative store handoff");
        check("org.other.store".equals(host.started.get(0).componentPackage), "alternative store component pinned");

        // System ResolverActivity ("android") leaves component unpinned so system chooser runs cleanly.
        host.packageManager.marketResult = handler("android", "com.android.internal.app.ResolverActivity", true, true, true);
        host.started.clear();
        check(StoreReview.available(host), "system resolver should be available");
        JSONObject chooser = StoreReview.request(host, JSON.object("operation", "request"), true);
        check("completed".equals(chooser.optString("status")), "resolver handoff");
        check(host.started.get(0).componentPackage == null && "market://details?id=dev.example.notes".equals(host.started.get(0).data.toString()),
                "resolver intent must stay unpinned with own-package URI");

        // Launch failures -> failed with no storeReview payload.
        host.packageManager.playResult = handler("com.android.vending", "com.android.vending.AssetBrowserActivity", true, true, true);
        for (RuntimeException failure : new RuntimeException[]{
                new ActivityNotFoundException("gone"),
                new SecurityException("denied"),
                new IllegalStateException("launch failed")
        }) {
            host.startError = failure;
            JSONObject failed = StoreReview.request(host, JSON.object("operation", "request"), true);
            check("failed".equals(failed.optString("status")) && !failed.has("storeReview"),
                    "launch failure " + failure.getClass().getSimpleName() + " must fail cleanly: " + failed);
        }
        host.startError = null;

        // Production Services.run dispatch enforces admittedAction && foreground.
        ServicesHarness harness = new ServicesHarness(host);
        JSONObject serviceReq = JSON.object("storeReview", JSON.object("operation", "request"));
        host.started.clear();
        harness.foreground = false;
        harness.run(serviceReq, true);
        check("cancelled".equals(harness.finished.optString("status")) && !harness.finished.has("storeReview") && host.started.isEmpty(),
                "backgrounded Services.run must cancel");
        harness.foreground = true;
        harness.run(serviceReq, false);
        check("cancelled".equals(harness.finished.optString("status")) && !harness.finished.has("storeReview") && host.started.isEmpty(),
                "unadmitted Services.run must cancel");
        harness.foreground = true;
        harness.run(serviceReq, true);
        check("completed".equals(harness.finished.optString("status"))
                && harness.finished.optJSONObject("storeReview") != null
                && harness.finished.optJSONObject("storeReview").optBoolean("handedOff")
                && host.started.size() == 1,
                "foreground admitted Services.run must complete handoff");
    }
}
`

func TestAndroidStoreReviewConnectLegacyHelloFallback(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "StoreReviewHelloChecks", `
import java.util.*;

class StoreReviewHelloChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class Passkeys { static final String CAPABILITY = "passkeys/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class NfcReader { static final String CAPABILITY = "nfc/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class BluetoothLE {
        static final String CAPABILITY = "bluetooth-le/v1";
        static final String GATT_CAPABILITY = "bluetooth-le-gatt/v1";
        static final String SCAN = "scan";
        static final String CONNECT = "connect";
    }
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { return (String) get(key); }
    }
    static class JSONArray extends ArrayList<String> {
        JSONArray(List<String> values) { super(values); }
    }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
            return result;
        }
    }

    final int mode;
    int calls;
    StoreReviewHelloChecks(int mode) { this.mode = mode; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (mode == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (mode == 1 && caps.has("lifecycle/v1")) return invalid("lifecycle/v1");
        if (mode == 2 && caps.has(StoreReview.CAPABILITY)) return invalid(StoreReview.CAPABILITY);
        return hello;
    }

    static JSONObject invalid(String capability) {
        return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"" + capability + "\""));
    }

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    void verify(int wantCalls, boolean wantStoreReview, boolean wantOperations) throws Exception {
        Map<String, String> caps = new LinkedHashMap<>();
        caps.put("lifecycle/v1", "available");
        caps.put("deviceinfo/v1", "available");
        caps.put(StoreReview.CAPABILITY, "available");
        Map<String, List<String>> ops = new LinkedHashMap<>();
        ops.put("deviceinfo/v1", List.of("info", "battery"));
        ops.put(StoreReview.CAPABILITY, List.of("request"));

        JSONObject accepted = connect(caps, ops);
        JSONObject acceptedCaps = accepted.getJSONObject("capabilities");
        JSONObject acceptedOps = accepted.optJSONObject("operations");
        check(calls == wantCalls, "mode " + mode + " calls=" + calls + ", want " + wantCalls);
        check(acceptedCaps.has(StoreReview.CAPABILITY) == wantStoreReview, "mode " + mode + " capabilities=" + acceptedCaps);
        check((acceptedOps != null) == wantOperations, "mode " + mode + " operations=" + acceptedOps);
        if (acceptedOps != null) {
            check(acceptedOps.has(StoreReview.CAPABILITY) == wantStoreReview, "mode " + mode + " storeReview ops=" + acceptedOps);
        }
    }

    public static void main(String[] args) throws Exception {
        // Mode 3: current runtime accepts store-review/v1 on first try.
        new StoreReviewHelloChecks(3).verify(1, true, true);
        // Mode 2: older runtime rejects store-review/v1 -> omitUnknownCapability drops cap & ops.
        new StoreReviewHelloChecks(2).verify(2, false, true);
        // Mode 1: older runtime rejects lifecycle/v1 -> omitStoreReview drops cap & ops together.
        new StoreReviewHelloChecks(1).verify(2, false, true);
        // Mode 0: legacy runtime rejects operations field -> catch block omits store-review/v1 & operations.
        new StoreReviewHelloChecks(0).verify(2, false, false);
    }
    `+connect+"\n}")
}
