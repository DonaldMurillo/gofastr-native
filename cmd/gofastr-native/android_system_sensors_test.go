package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/androidcfg"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/inspectcmd"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
)

func TestAndroidStoreReviewManifest(t *testing.T) {
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
			wellFormed(t, renderer+" Android manifest", manifest)
			_, after, _ := bytes.Cut(manifest, []byte("<queries>"))
			queries, _, _ := bytes.Cut(after, []byte("</queries>"))
			for _, q := range []string{`<package android:name="com.android.vending" />`, `<data android:scheme="market" android:host="details" />`} {
				if bytes.Contains(queries, []byte(q)) != (renderer == "native") {
					t.Errorf("query %s present = %t", q, !bytes.Contains(queries, []byte(q)))
				}
			}
			assertNotContainsAny(t, renderer+" manifest", string(manifest), "QUERY_ALL_PACKAGES")
		})
	}
}

func TestAndroidStoreReviewWiring(t *testing.T) {
	activity := readAndroidSource(t, "GofastrActivity.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	assertContainsAll(t, "GofastrActivity hello", hello,
		"boolean storeReview = StoreReview.available(this);",
		`caps.put(StoreReview.CAPABILITY, storeReview ? "available" : "unavailable");`,
		"if (storeReview) operations.put(StoreReview.CAPABILITY, StoreReview.operations());",
		"else operations.remove(StoreReview.CAPABILITY);",
	)
	assertNotContainsAny(t, "GofastrActivity hello", hello, "StoreReview.request")
	dispatch := androidJavaSection(t, readAndroidSource(t, "Services.java"), `            else if(request.has("storeReview")) {`, `            else if(request.has("statusBar")) {`)
	assertContainsAll(t, "Services storeReview dispatch", dispatch, `finish(StoreReview.request(host, request.optJSONObject("storeReview"), admittedAction && foreground));`)
}

func TestAndroidStoreReviewResolutionAndHandoff(t *testing.T) {
	dispatch := androidJavaSection(t, readAndroidSource(t, "Services.java"), `            else if(request.has("storeReview")) {`, `            else if(request.has("statusBar")) {`)
	checks := strings.Replace(androidStoreReviewChecks, "// DISPATCH", dispatch, 1)
	runAndroidAppEventChecks(t, "StoreReviewChecks", []string{"StoreReview.java"}, androidFiles(
		androidStubs("services"),
		map[string]string{
			"Uri.java":                       `package android.net; public class Uri { private final String v; private Uri(String v){this.v=v;} public static Uri parse(String v){return new Uri(v);} public String toString(){return v;} }`,
			"Intent.java":                    `package android.content; import android.net.Uri; public class Intent { public static final String ACTION_VIEW="android.intent.action.VIEW"; public final String action; public final Uri data; public String pkg, componentPackage, componentClass; public Intent(String a, Uri d){action=a;data=d;} public Intent setPackage(String p){pkg=p;return this;} public Intent setClassName(String p, String c){componentPackage=p;componentClass=c;return this;} }`,
			"ActivityNotFoundException.java": `package android.content; public class ActivityNotFoundException extends RuntimeException { public ActivityNotFoundException(String m){super(m);} }`,
			"ApplicationInfo.java":           `package android.content.pm; public class ApplicationInfo { public boolean enabled=true; }`,
			"ActivityInfo.java":              `package android.content.pm; public class ActivityInfo { public String packageName, name; public boolean exported=true, enabled=true; public ApplicationInfo applicationInfo=new ApplicationInfo(); }`,
			"ResolveInfo.java":               `package android.content.pm; public class ResolveInfo { public ActivityInfo activityInfo; }`,
			"PackageManager.java":            `package android.content.pm; import android.content.Intent; public class PackageManager { public static final int MATCH_DEFAULT_ONLY=0x00010000; public ResolveInfo playResult, marketResult; public RuntimeException resolveError; public int resolveCalls; public ResolveInfo resolveActivity(Intent i, int f){ resolveCalls++; if(f!=MATCH_DEFAULT_ONLY) throw new AssertionError("flags"); if(resolveError!=null) throw resolveError; return "com.android.vending".equals(i.pkg)?playResult:marketResult; } }`,
			"Context.java":                   `package android.content; import android.content.pm.PackageManager; public class Context { public String packageName="dev.example.notes"; public PackageManager packageManager=new PackageManager(); public String getPackageName(){return packageName;} public PackageManager getPackageManager(){return packageManager;} }`,
			"Activity.java":                  `package android.app; import android.content.*; import java.util.*; public class Activity extends Context { public final List<Intent> started=new ArrayList<>(); public RuntimeException startError; public void startActivity(Intent i){ if(startError!=null) throw startError; started.add(i); } }`,
			"StoreReviewChecks.java":         checks,
		},
	))
}

const androidStoreReviewChecks = `package dev.gofastr.nativeui;
import android.app.Activity; import android.content.*; import android.content.pm.*; import java.util.List; import org.json.JSONObject;
public class StoreReviewChecks {
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static ResolveInfo handler(String pkg, String cls, boolean exp, boolean en, boolean appEn) {
        ActivityInfo i = new ActivityInfo(); i.packageName = pkg; i.name = cls; i.exported = exp; i.enabled = en;
        i.applicationInfo = new ApplicationInfo(); i.applicationInfo.enabled = appEn;
        ResolveInfo r = new ResolveInfo(); r.activityInfo = i; return r;
    }
    static final class ServicesHarness {
        final Activity host; boolean foreground; JSONObject finished;
        ServicesHarness(Activity h) { host = h; } void finish(JSONObject o) { finished = o; }
        void run(JSONObject request, boolean admittedAction) { finished = null; if (false) {} // DISPATCH
            else throw new AssertionError("not dispatched"); }
    }
    public static void main(String[] args) {
        check(StoreReview.CAPABILITY.equals("store-review/v1") && StoreReview.operations().equals(List.of("request")), "cap/ops");
        Activity host = new Activity(); host.packageName = "dev.example.notes";
        check(!StoreReview.available(host) && host.started.isEmpty(), "no store");
        for (ResolveInfo bad : new ResolveInfo[]{
                handler("com.android.vending", "com.android.vending.AssetBrowserActivity", true, false, true),
                handler("com.android.vending", "com.android.vending.AssetBrowserActivity", true, true, false),
                handler("com.android.vending", "com.android.vending.AssetBrowserActivity", false, true, true),
                handler("evil.store", "evil.store.Spoof", true, true, true)}) {
            host.packageManager.playResult = bad; check(!StoreReview.available(host), "bad play handler");
        }
        host.packageManager.playResult = null;
        host.packageManager.marketResult = handler("dev.example.notes", "dev.example.notes.MainActivity", true, true, true);
        check(!StoreReview.available(host), "self loopback"); host.packageManager.marketResult = null;
        host.packageManager.resolveError = new SecurityException("blocked");
        check(!StoreReview.available(host), "SecurityException available");
        JSONObject blocked = StoreReview.request(host, JSON.object("operation", "request"), true);
        check("failed".equals(blocked.optString("status")) && !blocked.has("storeReview"), "resolve SecurityException");
        host.packageManager.resolveError = null;
        host.packageName = "dev.example.notes&evil=1";
        host.packageManager.playResult = handler("com.android.vending", "com.android.vending.AssetBrowserActivity", true, true, true);
        check(!StoreReview.available(host), "invalid pkg"); host.packageName = "dev.example.notes";
        host.packageManager.playResult = null; host.packageManager.marketResult = null;
        JSONObject unsup = StoreReview.request(host, JSON.object("operation", "request"), true);
        check("unsupported".equals(unsup.optString("status")) && !unsup.has("storeReview") && host.started.isEmpty(), "missing handler");
        JSONObject nullReq = StoreReview.request(host, null, true), unkOp = StoreReview.request(host, JSON.object("operation", "prompt"), true);
        check("failed".equals(nullReq.optString("status")) && !nullReq.has("storeReview"), "null req");
        check("unsupported".equals(unkOp.optString("status")) && !unkOp.has("storeReview"), "unknown op");
        host.packageManager.playResult = handler("com.android.vending", "com.android.vending.AssetBrowserActivity", true, true, true);
        host.packageManager.marketResult = handler("org.other.store", "org.other.store.Details", true, true, true);
        check(StoreReview.available(host) && host.started.isEmpty(), "Play available");
        int rb = host.packageManager.resolveCalls;
        JSONObject na = StoreReview.request(host, JSON.object("operation", "request"), false);
        check("cancelled".equals(na.optString("status")) && !na.has("storeReview") && host.packageManager.resolveCalls == rb && host.started.isEmpty(), "unadmitted");
        JSONObject ok = StoreReview.request(host, JSON.object("operation", "request", "packageName", "other.app", "url", "https://evil.example"), true);
        check("completed".equals(ok.optString("status")) && ok.optJSONObject("storeReview") != null && ok.optJSONObject("storeReview").optBoolean("handedOff"), "Play completed");
        check(host.started.size() == 1 && Intent.ACTION_VIEW.equals(host.started.get(0).action) && "market://details?id=dev.example.notes".equals(host.started.get(0).data.toString())
                && "com.android.vending".equals(host.started.get(0).componentPackage) && "com.android.vending.AssetBrowserActivity".equals(host.started.get(0).componentClass), "Play intent");
        host.packageManager.playResult = null; host.started.clear();
        check(StoreReview.available(host), "alt store");
        JSONObject alt = StoreReview.request(host, JSON.object("operation", "request"), true);
        check("completed".equals(alt.optString("status")) && alt.optJSONObject("storeReview").optBoolean("handedOff") && "org.other.store".equals(host.started.get(0).componentPackage), "alt handoff");
        host.packageManager.marketResult = handler("android", "com.android.internal.app.ResolverActivity", true, true, true); host.started.clear();
        check(StoreReview.available(host), "resolver");
        JSONObject ch = StoreReview.request(host, JSON.object("operation", "request"), true);
        check("completed".equals(ch.optString("status")) && host.started.get(0).componentPackage == null && "market://details?id=dev.example.notes".equals(host.started.get(0).data.toString()), "resolver intent");
        host.packageManager.playResult = handler("com.android.vending", "com.android.vending.AssetBrowserActivity", true, true, true);
        for (RuntimeException f : new RuntimeException[]{new ActivityNotFoundException("gone"), new SecurityException("denied"), new IllegalStateException("fail")}) {
            host.startError = f; JSONObject fl = StoreReview.request(host, JSON.object("operation", "request"), true);
            check("failed".equals(fl.optString("status")) && !fl.has("storeReview"), "launch fail");
        }
        host.startError = null;
        ServicesHarness h = new ServicesHarness(host); JSONObject sreq = JSON.object("storeReview", JSON.object("operation", "request"));
        host.started.clear(); h.foreground = false; h.run(sreq, true);
        check("cancelled".equals(h.finished.optString("status")) && !h.finished.has("storeReview") && host.started.isEmpty(), "bg cancel");
        h.foreground = true; h.run(sreq, false);
        check("cancelled".equals(h.finished.optString("status")) && !h.finished.has("storeReview") && host.started.isEmpty(), "unadmitted cancel");
        h.foreground = true; h.run(sreq, true);
        check("completed".equals(h.finished.optString("status")) && h.finished.optJSONObject("storeReview").optBoolean("handedOff") && host.started.size() == 1, "admitted ok");
    }
}`

func TestAndroidStoreReviewConnectLegacyHelloFallback(t *testing.T) {
	runAndroidHelloFixture(t, "StoreReviewHelloChecks", "", `
    void verify(int wc, boolean sr, boolean wo) throws Exception {
        JSONObject acc = connect(avail("lifecycle/v1", "deviceinfo/v1", StoreReview.CAPABILITY),
            Map.of("deviceinfo/v1", List.of("info", "battery"), StoreReview.CAPABILITY, List.of("request")));
        JSONObject ac = acc.getJSONObject("capabilities"), ao = acc.optJSONObject("operations");
        check(calls == wc && ac.has(StoreReview.CAPABILITY) == sr && (ao != null) == wo && (ao == null || ao.has(StoreReview.CAPABILITY) == sr), "acc=" + acc);
    }
    public static void main(String[] args) throws Exception {
        new StoreReviewHelloChecks().verify(1, true, true);
        new StoreReviewHelloChecks().rc(StoreReview.CAPABILITY).verify(2, false, true);
        new StoreReviewHelloChecks().rc("lifecycle/v1").verify(2, false, true);
        new StoreReviewHelloChecks().ro().verify(2, false, false);
    }`)
}

func TestAndroidOrientationWiring(t *testing.T) {
	activity := readAndroidSource(t, "GofastrActivity.java")
	assertAndroidSourceSections(t, activity, []androidSourceSectionCheck{
		{"public void onTopResumedActivityChanged", "private boolean orientationForeground", []string{"if (!topResumed) releaseOrientation()"}, nil},
		{"protected void onPause", "protected void onSaveInstanceState", []string{"releaseOrientation()"}, nil},
		{"protected void onDestroy", "JSONObject command", []string{"releaseOrientation()"}, nil},
		{"private void show(Frame", "private void toolbar()", []string{"if (current != frame) releaseOrientation()"}, nil},
		{"private void mutate(Frame", "private void fenceNavigation", []string{`orientation.actionLease("action".equals(kind) && orientationForeground(f))`}, nil},
		{"private void apply(Frame", "private void ack(", []string{"orientationReceipt && (!orientationForeground(f) || !orientation.owns(orientationLease))"}, nil},
		{"public void onConfigurationChanged", "private void systemBars", []string{"frame.update()"}, []string{"releaseOrientation()", "frame.build()"}},
	})
	for _, renderer := range []string{"native", "webview"} {
		a := nativeApp(t).forAndroid(36)
		a.Renderer = renderer
		manifest := string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a))
		want := `android:configChanges="orientation|screenSize|screenLayout|keyboardHidden|uiMode`
		if renderer == "native" {
			want += "|smallestScreenSize|locale|layoutDirection"
		}
		assertContainsAll(t, renderer+" manifest", manifest, want+`"`)
		assertNotContainsAny(t, renderer+" manifest", manifest, "android.permission.WRITE_SETTINGS")
	}
}

func TestAndroidOrientationWithFakeActivity(t *testing.T) {
	runAndroidAppEventChecks(t, "OrientationChecks", []string{"ScreenOrientation.java"}, map[string]string{
		"ActivityInfo.java": `package android.content.pm; public class ActivityInfo { public static final int SCREEN_ORIENTATION_UNSPECIFIED=-1, SCREEN_ORIENTATION_LANDSCAPE=0, SCREEN_ORIENTATION_PORTRAIT=1, SCREEN_ORIENTATION_USER=2; }`,
		"Activity.java":     `package android.app; public class Activity { public int preference, reads, writes; public boolean refuse; public int getRequestedOrientation(){reads++;return preference;} public void setRequestedOrientation(int v){if(refuse) throw new IllegalStateException("rejected"); writes++; preference=v;} }`,
		"OrientationChecks.java": `package dev.gofastr.nativeui;
import android.app.Activity; import static android.content.pm.ActivityInfo.*; import java.util.List;
public class OrientationChecks {
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        Activity a = new Activity(); a.preference = SCREEN_ORIENTATION_USER;
        ScreenOrientation o = new ScreenOrientation(a);
        check(ScreenOrientation.operations().equals(List.of("portrait", "landscape", "reset")), "ops");
        long first = o.actionLease(true);
        check(o.run("landscape", o.actionLease(false)).equals("cancelled") && o.run("sensor", first).equals("unsupported") && o.run("reset", first).equals("completed") && a.reads == 0 && a.writes == 0, "initial");
        check(o.run("landscape", first).equals("completed") && a.preference == SCREEN_ORIENTATION_LANDSCAPE, "landscape");
        check(o.run("portrait", first).equals("completed") && a.preference == SCREEN_ORIENTATION_PORTRAIT, "portrait");
        check(o.run("reset", first).equals("completed") && a.preference == SCREEN_ORIENTATION_USER && a.reads == 1, "reset");
        a.preference = SCREEN_ORIENTATION_UNSPECIFIED; o.run("landscape", first); o.release();
        check(a.preference == SCREEN_ORIENTATION_UNSPECIFIED && !o.owns(first), "departure");
        long next = o.actionLease(true); o.run("portrait", next); int w = a.writes;
        check(o.run("reset", first).equals("cancelled") && a.writes == w, "stale reset");
        o.release(); o.release();
        check(o.run("landscape", next).equals("cancelled") && a.preference == SCREEN_ORIENTATION_UNSPECIFIED && a.writes == w + 1, "release once");
        long active = o.actionLease(true); o.run("portrait", active); a.refuse = true;
        try { o.release(); throw new AssertionError("no throw"); } catch (IllegalStateException ok) { check(!o.owns(active), "revoked"); }
        a.refuse = false; o.release(); check(a.preference == SCREEN_ORIENTATION_UNSPECIFIED, "retry restore");
    }
}`,
	})
}

const androidWindowActivityCommon = `    final class Frame { boolean retired; void suspend() {} }
    final class KeepAwake { void pause() {} void dispose() {} }
    final class Brightness { void invalidate() {} }
    final class Events { void audioVisibility(boolean v) {} void motionVisibility(boolean v) {} void close() {} }
    final class MainHandler { void removeCallbacks(Runnable r) {} }
    final class PdfPreviewCoordinator { void closeActive() {} }
    final MainHandler main = new MainHandler(); final Runnable geofenceMaintenance = () -> {};
    private boolean destroyed, foreground, leftSinceAction, topResumed;
    private long foregroundGeneration, clipboardGeneration;
    private Frame current;
    final KeepAwake keepAwake = new KeepAwake();
    private final PdfPreviewCoordinator pdfPreviews = new PdfPreviewCoordinator();
    private Extensions.ForegroundScope extensionScope;
    private Extensions.PermissionReturn permissionReturn;
    void cancelRefresh() {} void stopWatch() {} void checkpoint(Frame f, Object d) {} void lockProtectedFrames() {}
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
`

func TestAndroidOrientationActivityReleaseAndAdmission(t *testing.T) {
	activity, services := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java")
	throughRelease := func(start, end string) string {
		t.Helper()
		prefix, _, found := strings.Cut(androidJavaSection(t, activity, start, end), "releaseOrientation();\n")
		if !found {
			t.Fatalf("%s omits releaseOrientation()", strings.TrimSpace(start))
		}
		return prefix + "releaseOrientation();\n    }\n"
	}
	assertAndroidSourceSections(t, activity, []androidSourceSectionCheck{
		{"private void switchTab(", "public void onBackPressed()", []string{"show(stack.get(stack.size()-1))"}, nil},
		{"public void navigate(String route)", "private void switchTab(", []string{"activeTab=entry.getKey();show(target)"}, nil},
	})
	prod := androidJavaSection(t, activity, "    @Override public void onTopResumedActivityChanged", "    @Override protected void onSaveInstanceState(") +
		throughRelease("    private void show(Frame frame) {", "    private void toolbar()") +
		throughRelease("    @Override protected void onDestroy() {", "    JSONObject command(")
	dispatch := androidJavaSection(t, services, `            else if(request.has("orientation")) {`, `            else if(request.has("print"))`)
	runAndroidAppEventChecks(t, "OrientationActivityChecks", []string{"ScreenOrientation.java", "Extensions.java"}, map[string]string{
		"ExtensionHost.java": "package dev.gofastr.nativeui; interface ExtensionHost {}",
		"View.java":          "package android.view; public class View {}",
		"ActivityInfo.java":  `package android.content.pm; public class ActivityInfo { public static final int SCREEN_ORIENTATION_UNSPECIFIED=-1, SCREEN_ORIENTATION_LANDSCAPE=0, SCREEN_ORIENTATION_PORTRAIT=1; }`,
		"Activity.java":      `package android.app; public class Activity { public int preference=-1, writes, pauses, destroys, topResumedChanges; public boolean isFinishing(){return false;} public int getRequestedOrientation(){return preference;} public void setRequestedOrientation(int v){writes++;preference=v;} protected void onPause(){pauses++;} protected void onDestroy(){destroys++;} public void onTopResumedActivityChanged(boolean t){topResumedChanges++;} }`,
		"Build.java":         `package android.os; public class Build { public static class VERSION { public static int SDK_INT=34; } }`,
		"OrientationActivityChecks.java": `package dev.gofastr.nativeui;
import android.app.Activity; import android.os.Build; import android.util.Log; import org.json.JSONObject; import static android.content.pm.ActivityInfo.*;
public class OrientationActivityChecks extends Activity {
` + androidWindowActivityCommon + `
    final class StatusBar { void clearOverride() {} }
    final class Services {
        final OrientationActivityChecks host = OrientationActivityChecks.this; final Brightness brightness = new Brightness(); JSONObject finished;
        void pause() {} void foregroundScreenLost() {} void finish(JSONObject o) { finished = o; }
        JSONObject outcome(String s, String m) { return JSON.object("status", s, "message", m); }
        void run(JSONObject request, long orientationLease) { finished = null; if (false) {} ` + dispatch + ` else throw new AssertionError("undispatched"); }
    }
    private Events events; final Services services = new Services();
    private final StatusBar statusBar = new StatusBar();
    private final ScreenOrientation orientation = new ScreenOrientation(this);
` + prod + `
    public static void main(String[] args) { new OrientationActivityChecks().verify(); }
    void verify() {
        Frame screen = new Frame(), other = new Frame(); current = screen; foreground = true; events = new Events();
        check(!orientationForeground(screen), "before topResumed");
        onTopResumedActivityChanged(true); check(orientationForeground(screen) && !orientationForeground(other), "topResumed");
        foreground = false; check(!orientationForeground(screen), "paused"); foreground = true;
        topResumed = false; check(!orientationForeground(screen), "not topResumed");
        Build.VERSION.SDK_INT = 28; check(orientationForeground(screen) && !orientationForeground(other), "API 28");
        Build.VERSION.SDK_INT = 34; onTopResumedActivityChanged(true);
        releaseOrientation(); long lease = orientation.actionLease(orientationForeground(screen));
        check(lease > 0, "lease > 0");
        dispatch("landscape", lease, "completed", SCREEN_ORIENTATION_LANDSCAPE);
        check("App orientation request accepted.".equals(services.finished.optString("message")), "msg");
        dispatch("portrait", ScreenOrientation.INELIGIBLE, "cancelled", SCREEN_ORIENTATION_LANDSCAPE);
        dispatch("portrait", orientation.actionLease(orientationForeground(other)), "cancelled", SCREEN_ORIENTATION_LANDSCAPE);
        dispatch("reset", lease, "completed", SCREEN_ORIENTATION_UNSPECIFIED);
        lease = hold(); onPause(); released(lease, "pause"); check(pauses == 1 && !foreground, "onPause"); foreground = true;
        lease = hold(); show(current); check(orientation.owns(lease) && preference == SCREEN_ORIENTATION_LANDSCAPE, "same screen");
        show(other); released(lease, "other screen");
        lease = hold(); onTopResumedActivityChanged(false); released(lease, "topResumed false"); check(!orientationForeground(screen), "ineligible");
        onTopResumedActivityChanged(true);
        lease = hold(); onDestroy(); released(lease, "destroy"); check(destroyed, "destroyed");
    }
    long hold() { long l = orientation.actionLease(orientationForeground(current)); dispatch("landscape", l, "completed", SCREEN_ORIENTATION_LANDSCAPE); return l; }
    void released(long l, String r) { check(preference == SCREEN_ORIENTATION_UNSPECIFIED && !orientation.owns(l), r); int b = writes; dispatch("portrait", l, "cancelled", SCREEN_ORIENTATION_UNSPECIFIED); check(writes == b, "stale " + r); }
    void dispatch(String op, long l, String st, int p) { services.run(JSON.object("orientation", JSON.object("operation", op)), l); check(services.finished != null && st.equals(services.finished.optString("status")) && preference == p, op); }
}`,
	})
}

func TestAndroidStatusBarLifecycleWiring(t *testing.T) {
	activity := readAndroidSource(t, "GofastrActivity.java")
	assertAndroidSourceSections(t, activity, []androidSourceSectionCheck{
		{"Map<String,String> caps =", "JSONObject reply = connect(caps, operations);", []string{`caps.put(StatusBar.CAPABILITY, "available");`, `operations.put(StatusBar.CAPABILITY, StatusBar.operations());`}, []string{"statusBar."}},
		{"private void show(Frame frame)", "private void toolbar()", []string{"if(current != frame) endForegroundScreen();"}, nil},
		{"public void onTopResumedActivityChanged", "private void endForegroundScreen", []string{"if (!topResumed) endForegroundScreen();"}, nil},
		{"private void endForegroundScreen", "protected void onPause", []string{"foregroundGeneration++;", "statusBar.clearOverride();"}, nil},
		{"protected void onPause", "protected void onSaveInstanceState", []string{"endForegroundScreen();"}, nil},
		{"protected void onDestroy", "JSONObject command(JSONObject request)", []string{"statusBar.clearOverride();"}, nil},
		{"private void mutate(", "private void fenceNavigation", []string{`activeWindow && "action".equals(kind) ? foregroundGeneration : -1;`}, nil},
		{"private void apply(", "private void ack(", []string{"f==current && actionGeneration==foregroundGeneration"}, nil},
		{"protected void onResume", "public void onConfigurationChanged", []string{"applyDeferred(frame);"}, nil},
		{"private void applyDeferred(", "private void apply(Frame f,", []string{"apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE,false,null,null,ScreenOrientation.INELIGIBLE,false);"}, nil},
	})
	assertContainsAll(t, "Services.java", readAndroidSource(t, "Services.java"), `host.statusBarAppearance(operation, admittedAction && foreground)`)
}

func TestAndroidStatusBarMasksAndReset(t *testing.T) {
	t.Parallel()
	var imports, body strings.Builder
	for _, line := range strings.Split(readAndroidSource(t, "StatusBar.java"), "\n") {
		switch {
		case strings.HasPrefix(line, "package "), strings.HasPrefix(line, "import android."):
		case strings.HasPrefix(line, "import "):
			imports.WriteString(line + "\n")
		default:
			body.WriteString(line + "\n")
		}
	}
	runAndroidJavaFixture(t, "AndroidStatusBarFixture", imports.String()+readTestdata(t, "androidstatusbar.java")+"\n"+body.String())
}

func TestAndroidStatusBarActivityAdmission(t *testing.T) {
	activity, services := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java")
	through := func(start, end, last string) string {
		prefix, _, ok := strings.Cut(androidJavaSection(t, activity, start, end), last)
		if !ok {
			t.Fatalf("%s omits %s", strings.TrimSpace(start), last)
		}
		return prefix + last + "    }\n"
	}
	stmts := func(sec, start, end string) string {
		_, rest, ok1 := strings.Cut(sec, start)
		body, _, ok2 := strings.Cut(rest, end)
		if !ok1 || !ok2 {
			t.Fatalf("missing %q..%q", start, end)
		}
		return start + body + end
	}
	mutate := androidJavaSection(t, activity, "    private void mutate(Frame f,String kind,JSONObject extras,Map<String,String> extra,Runnable accepted,Runnable rejected,Long brightnessReceipt,Long orientationReceipt) {", "    private void fenceNavigation")
	apply := androidJavaSection(t, activity, "    private void apply(Frame f,", "    private void settleService(")
	prod := androidJavaSection(t, activity, "    String statusBarAppearance(", "    @Override public void onWindowFocusChanged") +
		androidJavaSection(t, activity, "    @Override public void onTopResumedActivityChanged", "    @Override protected void onSaveInstanceState(") +
		through("    private void show(Frame frame) {", "    private void toolbar()", "endForegroundScreen();\n") +
		through("    @Override protected void onDestroy() {", "    JSONObject command(", "endExtensionScope();\n") +
		"    long actionGeneration(String kind) {\n" + stmts(mutate, "        boolean activeWindow", "foregroundGeneration : -1;\n") + "        return actionGeneration;\n    }\n" +
		"    boolean admitted(Frame f, long actionGeneration) {\n" + stmts(apply, "        boolean admittedAction", ";\n") + "        return admittedAction;\n    }\n"
	dispatch := androidJavaSection(t, services, `            else if(request.has("statusBar")) {`, `            else if(request.has("deviceInfo"))`)
	runAndroidAppEventChecks(t, "StatusBarActivityChecks", []string{"StatusBar.java", "Extensions.java"}, map[string]string{
		"ExtensionHost.java":          "package dev.gofastr.nativeui; interface ExtensionHost {}",
		"Activity.java":               `package android.app; public class Activity { public int pauses, destroys, topResumedChanges; public boolean isFinishing(){return false;} protected void onPause(){pauses++;} protected void onDestroy(){destroys++;} public void onTopResumedActivityChanged(boolean t){topResumedChanges++;} }`,
		"Build.java":                  `package android.os; public class Build { public static class VERSION { public static int SDK_INT=34; } }`,
		"View.java":                   `package android.view; public class View { public static final int SYSTEM_UI_FLAG_LIGHT_STATUS_BAR=0x2000, SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR=0x10; public int flags, writes; public int getSystemUiVisibility(){return flags;} public void setSystemUiVisibility(int v){flags=v;writes++;} }`,
		"WindowInsetsController.java": `package android.view; public class WindowInsetsController { public static final int APPEARANCE_LIGHT_STATUS_BARS=8, APPEARANCE_LIGHT_NAVIGATION_BARS=16; public int flags, writes; public void setSystemBarsAppearance(int v, int m){flags=(flags&~m)|(v&m);writes++;} }`,
		"Window.java":                 `package android.view; public class Window { public final View decor=new View(); public final WindowInsetsController controller=new WindowInsetsController(); public View getDecorView(){return decor;} public WindowInsetsController getInsetsController(){return controller;} }`,
		"StatusBarActivityChecks.java": `package dev.gofastr.nativeui;
import android.app.Activity; import android.os.Build; import android.util.Log; import android.view.*; import org.json.JSONObject;
public class StatusBarActivityChecks extends Activity {
` + androidWindowActivityCommon + `
    final class Orientation { String run(String o, long l) { return "cancelled"; } void release() {} }
    final class Services {
        final StatusBarActivityChecks host = StatusBarActivityChecks.this; final Brightness brightness = new Brightness();
        boolean foreground = true; int foregroundLosses; JSONObject finished;
        void pause() { foreground = false; } void foregroundScreenLost() { foregroundLosses++; } void finish(JSONObject o) { finished = o; }
        void run(JSONObject request, boolean admittedAction) { finished = null; if (false) {} ` + dispatch + ` else throw new AssertionError("undispatched"); }
    }
    private Events events = new Events(); final Services services = new Services();
    private final Orientation orientation = new Orientation();
    private final Window window = new Window();
    private final StatusBar statusBar = new StatusBar(window, () -> false);
` + prod + `
    public static void main(String[] args) { new StatusBarActivityChecks().verify(); }
    boolean lightIcons() { return (window.controller.flags & WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS) == 0; }
    String req(Frame f, long g, String op) { services.run(JSON.object("statusBar", JSON.object("operation", op)), admitted(f, g)); check(services.finished != null, op); return services.finished.optString("status"); }
    void refused(Frame f, long g, String r) { int w = window.controller.writes; check(req(f, g, "light-icons").equals("cancelled") && window.controller.writes == w, r); }
    long hold(Frame f) { long g = actionGeneration("action"); check(req(f, g, "light-icons").equals("completed") && lightIcons(), "hold"); return g; }
    void ended(long g, Frame f, String r) { check(!lightIcons(), r); refused(f, g, "before " + r); }
    void verify() {
        Frame screen = new Frame(), other = new Frame(); current = screen; foreground = true; statusBar.themeChanged();
        check(!lightIcons(), "initial dark");
        refused(screen, actionGeneration("action"), "before topResumed");
        onTopResumedActivityChanged(true); check(topResumedChanges == 1, "topResumed");
        refused(screen, actionGeneration("service-result"), "non-action"); refused(other, actionGeneration("action"), "other screen");
        long g = hold(screen); check(req(screen, g, "reset").equals("completed") && !lightIcons(), "reset");
        g = hold(screen); Extensions.ForegroundScope scope = foregroundExtensionScope(screen);
        onTopResumedActivityChanged(false); check(!scope.isActive() && foregroundExtensionScope(screen) == null, "scope lost");
        ended(g, screen, "topResumed false"); refused(screen, actionGeneration("action"), "not topResumed");
        foreground = false; refused(screen, actionGeneration("action"), "paused"); foreground = true;
        Build.VERSION.SDK_INT = 28; g = actionGeneration("action");
        check(req(screen, g, "light-icons").equals("completed") && window.decor.writes == 1, "API 28");
        statusBar.clearOverride(); Build.VERSION.SDK_INT = 34; onTopResumedActivityChanged(true);
        g = hold(screen); scope = foregroundExtensionScope(screen); int losses = services.foregroundLosses;
        onPause(); check(!scope.isActive() && pauses == 1 && !foreground && services.foregroundLosses == losses + 1, "pause");
        ended(g, screen, "pause"); foreground = true; services.foreground = true;
        g = hold(screen); scope = foregroundExtensionScope(screen); losses = services.foregroundLosses;
        show(screen); check(scope == foregroundExtensionScope(screen) && scope.isActive() && services.foregroundLosses == losses && lightIcons() && req(screen, g, "reset").equals("completed"), "same screen");
        g = hold(screen); show(other); check(services.foregroundLosses == losses + 1, "other screen loss");
        current = other; check(!scope.isActive() && foregroundExtensionScope(screen) == null, "old scope"); ended(g, other, "other screen");
        hold(other); scope = foregroundExtensionScope(other); onDestroy();
        check(!scope.isActive() && destroyed && !lightIcons(), "destroy");
    }
}`,
	})
}

func TestAndroidWindowBrightnessWithFakeWindow(t *testing.T) {
	t.Parallel()
	_, impl, found := strings.Cut(readAndroidSource(t, "WindowBrightness.java"), "final class WindowBrightness")
	if !found {
		t.Fatal("missing WindowBrightness")
	}
	runAndroidJavaFixture(t, "WindowBrightnessChecks", `import java.util.*;
class WindowBrightnessChecks {
    static void status(JSONObject r, String e) { check(e.equals(r.optString("status")), "expected " + e + " got " + r.fields); }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        WindowBrightness b = new WindowBrightness(); Window w = new Window(-1f); long v1 = b.generation();
        JSONObject dim = JSON.object("operation", "set", "percent", 40), reset = JSON.object("operation", "reset");
        check(w.writes == 0, "init");
        status(b.perform(dim, w, WindowBrightness.INELIGIBLE), "cancelled");
        status(b.perform(dim, null, v1), "cancelled");
        status(b.perform(reset, w, v1), "completed");
        for (Object bad : new Object[]{null, "40", 40.5, -1, 101, Long.MAX_VALUE}) status(b.perform(JSON.object("operation", "set", "percent", bad), w, v1), "failed");
        status(b.perform(JSON.object("operation", "reset", "percent", 0), w, v1), "failed");
        status(b.perform(JSON.object("operation", "read"), w, v1), "unsupported");
        check(w.writes == 0, "no writes");
        status(b.perform(dim, w, v1), "completed"); check(w.value() == .4f, "40%");
        status(b.perform(JSON.object("operation", "set", "percent", 100), w, v1), "completed"); check(w.value() == 1f, "100%");
        status(b.perform(reset, w, v1), "completed"); check(w.value() == -1f, "restore sentinel");
        w.attributes.screenBrightness = .25f; status(b.perform(JSON.object("operation", "set", "percent", 0), w, v1), "completed"); check(w.value() == 0f, "0%");
        b.invalidate(); check(w.value() == .25f, "invalidate restore");
        status(b.perform(dim, w, v1), "cancelled"); check(w.value() == .25f, "stale set");
        long v2 = b.generation(); status(b.perform(dim, w, v2), "completed"); status(b.perform(reset, w, v1), "cancelled"); check(w.value() == .4f, "stale reset");
        w.reject = true; status(b.perform(reset, w, v2), "failed"); check(w.value() == .4f, "failed reset");
        w.reject = false; b.invalidate(); check(w.value() == .25f, "restore after fail");
        status(b.perform(dim, w, b.generation()), "completed"); w.attributes.screenBrightness = .8f; b.invalidate(); check(w.value() == .8f, "keep newer");
        Window rep = new Window(-1f); status(b.perform(dim, w, b.generation()), "completed"); status(b.perform(dim, rep, b.generation()), "completed");
        check(w.value() == .8f && rep.value() == .4f, "windows isolated"); b.invalidate(); check(rep.value() == -1f, "rep restore");
    }
}
class Window {
    final WindowManager.LayoutParams attributes = new WindowManager.LayoutParams(); int writes; boolean reject;
    Window(float v) { attributes.screenBrightness = v; } WindowManager.LayoutParams getAttributes() { return attributes; }
    void setAttributes(WindowManager.LayoutParams v) { if (reject) throw new IllegalStateException("dismissed"); if (v.flags != 123 || v != attributes) throw new AssertionError("flags"); writes++; }
    float value() { return attributes.screenBrightness; }
}
class WindowManager { static class LayoutParams { int flags = 123; float screenBrightness; } }
class Log { static void w(String t, String m, Throwable e) {} }
class JSONObject { final Map<String,Object> fields = new HashMap<>(); String optString(String k){return (String)fields.get(k);} Object opt(String k){return fields.get(k);} boolean has(String k){return fields.containsKey(k);} }
class JSON { static JSONObject object(Object... p) { JSONObject o = new JSONObject(); for (int i = 0; i < p.length; i += 2) o.fields.put((String) p[i], p[i+1]); return o; } }
final class WindowBrightness`+impl)
}

func TestAndroidWindowBrightnessWiring(t *testing.T) {
	assertAndroidSourceSections(t, readAndroidSource(t, "GofastrActivity.java"), []androidSourceSectionCheck{
		{"Map<String,String> caps =", "JSONObject reply = connect(caps, operations);", []string{`operations.put(WindowBrightness.CAPABILITY, Arrays.asList(WindowBrightness.SET, WindowBrightness.RESET))`}, []string{"services.brightness", "getWindow()"}},
		{"public void onWindowFocusChanged", "protected void onPause", []string{"services.brightness.invalidate()"}, nil},
		{"protected void onPause", "protected void onSaveInstanceState", []string{"services.brightness.invalidate()"}, nil},
		{"private void show(Frame frame)", "private void toolbar()", []string{"services.brightness.invalidate()"}, nil},
	})
	assertNotContainsAny(t, "manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", nativeApp(t).forAndroid(34))), "WRITE_SETTINGS")
}

func TestAndroidWindowBrightnessAdmission(t *testing.T) {
	t.Parallel()
	activity, services := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java")
	assertAndroidSourceSections(t, activity, []androidSourceSectionCheck{
		{"protected void onResume()", "public void onConfigurationChanged", []string{"if(frame.deferredResponse!=null)applyDeferred(frame);"}, nil},
		{"private void apply(Frame f,", "private void settleService(", []string{"} else if (!id.isEmpty()) applyBrightness(f,brightness,id,generation);"}, nil},
	})
	assertAndroidSourceSections(t, services, []androidSourceSectionCheck{
		{"    void stopped(){", "\n", []string{"brightness.invalidate();"}, nil},
		{"    void dispose(){", "\n", []string{"brightness.invalidate();"}, nil},
	})
	admission := androidJavaSection(t, activity, "    private long eligibleBrightnessGeneration(", "    private void apply(Frame f,")
	runAndroidJavaFixture(t, "BrightnessAdmissionChecks", `import java.util.*; import java.util.function.Consumer;
class BrightnessAdmissionChecks {
    static final class ClipboardAccess { static final class Owner {} }
    static final class WindowBrightness { static final long INELIGIBLE = -1; long generation; long generation(){return generation;} void invalidate(){generation++;} }
    static final class KeepAwake { static final class Scope {} }
    static final class ScreenOrientation { static final long INELIGIBLE = -1; }
    static final class JSONObject { final Map<String,Object> fields = new HashMap<>(); }
    static final class JSON { static JSONObject object(Object... p){JSONObject r=new JSONObject(); for(int i=0;i<p.length;i+=2) r.fields.put((String)p[i],p[i+1]); return r;} }
    final class Frame { boolean modal; JSONObject deferredResponse, deferredReply; }
    final class Services { final WindowBrightness brightness = new WindowBrightness(); Long admitted; void runBrightness(JSONObject r, long g, Consumer<JSONObject> cb){admitted=g; cb.accept(JSON.object("status","completed"));} }
    final Services services = new Services(); Frame current; boolean foreground=true, focused=true, navigationPending, finishing; Long receipt;
    boolean hasWindowFocus(){return focused;} boolean isFinishing(){return finishing;}
    void mutate(Frame f, String k, JSONObject e, Map<String,String> x, Runnable a, Runnable r, Long br){receipt=br;}
    void apply(Frame f, JSONObject resp, JSONObject rep, long ag, long g, boolean br, KeepAwake.Scope sc, ClipboardAccess.Owner co, long ol, boolean or){ applyBrightness(f, (JSONObject) resp.fields.get("brightness"), "brightness", g); }
`+admission+`
    public static void main(String[] args) { new BrightnessAdmissionChecks().run(); }
    void run() {
        Frame screen = new Frame(), other = new Frame(), sheet = new Frame(); sheet.modal = true;
        JSONObject set = JSON.object("operation", "set", "percent", 40);
        services.brightness.generation = 3; current = screen; long visit = services.brightness.generation();
        check(eligibleBrightnessGeneration(screen) == visit, "eligible");
        ineligible(other, "other"); current = sheet; ineligible(sheet, "modal"); current = screen;
        foreground = false; ineligible(screen, "bg"); foreground = true;
        focused = false; ineligible(screen, "unfocused"); focused = true;
        navigationPending = true; ineligible(screen, "nav"); navigationPending = false;
        finishing = true; ineligible(screen, "finishing"); finishing = false;
        admitted(screen, set, visit, visit, "live");
        focused = false; admitted(screen, set, visit, WindowBrightness.INELIGIBLE, "unfocused"); focused = true;
        current = other; admitted(screen, set, visit, WindowBrightness.INELIGIBLE, "other");
        current = sheet; admitted(sheet, set, visit, WindowBrightness.INELIGIBLE, "modal"); current = screen;
        navigationPending = true; admitted(screen, set, visit, WindowBrightness.INELIGIBLE, "nav"); navigationPending = false;
        foreground = false; admitted(screen, set, visit, WindowBrightness.INELIGIBLE, "bg"); foreground = true;
        services.brightness.invalidate(); admitted(screen, set, visit, WindowBrightness.INELIGIBLE, "stale");
        screen.deferredResponse = JSON.object("brightness", set); screen.deferredReply = JSON.object();
        services.admitted = null; receipt = null; applyDeferred(screen);
        check(screen.deferredResponse == null && screen.deferredReply == null && Objects.equals(services.admitted, WindowBrightness.INELIGIBLE) && Objects.equals(receipt, WindowBrightness.INELIGIBLE), "deferred");
    }
    void ineligible(Frame f, String n) { check(eligibleBrightnessGeneration(f) == WindowBrightness.INELIGIBLE, n); }
    void admitted(Frame f, JSONObject r, long s, long e, String n) { services.admitted = null; receipt = null; applyBrightness(f, r, "brightness", s); check(Objects.equals(services.admitted, e) && Objects.equals(receipt, e), n); }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
}`)
}

func runAndroidDeviceEventChecks(t *testing.T, class, source string) {
	t.Helper()
	runAndroidAppEventChecks(t, class, []string{"DeviceInfo.java", "ThermalStatus.java", "DeviceLocale.java"}, map[string]string{
		"BroadcastReceiver.java": `package android.content; public abstract class BroadcastReceiver { public boolean initial; public boolean isInitialStickyBroadcast(){return initial;} public abstract void onReceive(Context c, Intent i); }`,
		"Context.java": `package android.content; import android.content.res.Resources; import android.os.PowerManager;
public class Context {
    public static final String POWER_SERVICE="power"; public static final int RECEIVER_NOT_EXPORTED=4;
    public PowerManager power=new PowerManager(); public final Resources resources=new Resources();
    public Intent sticky; public BroadcastReceiver receiver, timeZoneReceiver;
    public int registrations, removals, reads, timeZoneRegistrations, timeZoneRemovals, timeZoneFlags;
    public String versionName="1";
    public Resources getResources(){return resources;} public Object getSystemService(String n){return power;}
    public String getPackageName(){return "example";} public Context getPackageManager(){return this;} public Context getPackageInfo(String n, int f){return this;}
    public Intent registerReceiver(BroadcastReceiver next, IntentFilter f) {
        if (f.actions.contains(Intent.ACTION_TIMEZONE_CHANGED)) return registerReceiver(next, f, 0);
        if (!f.actions.contains(Intent.ACTION_BATTERY_CHANGED)) throw new AssertionError("missing battery filter");
        if (next == null) { if (f.actions.size() != 1) throw new AssertionError("snapshot"); reads++; }
        else { if (receiver != null || f.actions.size() != 2 || !f.actions.contains(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED)) throw new AssertionError("reg"); registrations++; receiver = next; }
        return sticky;
    }
    public Intent registerReceiver(BroadcastReceiver next, IntentFilter f, int flags) {
        if (f.actions.size() != 1 || !f.actions.contains(Intent.ACTION_TIMEZONE_CHANGED) || next == null || timeZoneReceiver != null) throw new AssertionError("tz reg");
        timeZoneReceiver = next; timeZoneFlags = flags; timeZoneRegistrations++; return null;
    }
    public void unregisterReceiver(BroadcastReceiver old) {
        if (timeZoneReceiver == old) { timeZoneReceiver = null; timeZoneRemovals++; old.onReceive(this, new Intent(Intent.ACTION_TIMEZONE_CHANGED)); return; }
        if (receiver != old) throw new AssertionError("wrong receiver");
        receiver = null; removals++; old.onReceive(this, new Intent(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED));
    }
}`,
		"Intent.java":         `package android.content; import java.util.HashMap; public class Intent { public static final String ACTION_BATTERY_CHANGED="battery", ACTION_TIMEZONE_CHANGED="android.intent.action.TIMEZONE_CHANGED"; private final String a; private final HashMap<String,Integer> e=new HashMap<>(); public Intent(String a){this.a=a;} public String getAction(){return a;} public Intent putExtra(String k, int v){e.put(k,v);return this;} public int getIntExtra(String k, int f){return e.getOrDefault(k,f);} }`,
		"IntentFilter.java":   `package android.content; import java.util.HashSet; public class IntentFilter { public final HashSet<String> actions=new HashSet<>(); public IntentFilter(String a){addAction(a);} public void addAction(String a){actions.add(a);} }`,
		"Build.java":          `package android.os; public class Build { public static final String MANUFACTURER="test", MODEL="test"; public static class VERSION { public static final String RELEASE="14"; public static int SDK_INT=34; } }`,
		"LocaleList.java":     `package android.os; import java.util.Locale; public class LocaleList { private final Locale[] l; public LocaleList(Locale... l){this.l=l;} public boolean isEmpty(){return l.length==0;} public Locale get(int i){return l[i];} }`,
		"Configuration.java":  `package android.content.res; import android.os.LocaleList; public class Configuration { public LocaleList locales=new LocaleList(); public LocaleList getLocales(){return locales;} }`,
		"Resources.java":      `package android.content.res; public class Resources { public final Configuration configuration=new Configuration(); public Configuration getConfiguration(){return configuration;} }`,
		"BatteryManager.java": `package android.os; public class BatteryManager { public static final String EXTRA_LEVEL="level", EXTRA_SCALE="scale", EXTRA_STATUS="status", EXTRA_PLUGGED="plugged"; public static final int BATTERY_STATUS_CHARGING=2, BATTERY_STATUS_DISCHARGING=3, BATTERY_STATUS_NOT_CHARGING=4, BATTERY_STATUS_FULL=5, BATTERY_PLUGGED_AC=1, BATTERY_PLUGGED_USB=2, BATTERY_PLUGGED_WIRELESS=4; }`,
		"PowerManager.java": `package android.os;
public class PowerManager {
    public static final String ACTION_POWER_SAVE_MODE_CHANGED="power-save";
    public static final int THERMAL_STATUS_NONE=0, THERMAL_STATUS_LIGHT=1, THERMAL_STATUS_MODERATE=2, THERMAL_STATUS_SEVERE=3, THERMAL_STATUS_CRITICAL=4, THERMAL_STATUS_EMERGENCY=5, THERMAL_STATUS_SHUTDOWN=6;
    public interface OnThermalStatusChangedListener { void onThermalStatusChanged(int status); }
    public boolean saving, failRead, failRegistration; public int status, reads, registrations, removals;
    public OnThermalStatusChangedListener listener; public final Handler main=new Handler();
    public boolean isPowerSaveMode(){return saving;}
    public int getCurrentThermalStatus(){ if(Build.VERSION.SDK_INT<29) throw new AssertionError("api29"); reads++; if(failRead) throw new IllegalStateException("fail"); return status; }
    public void addThermalStatusListener(OnThermalStatusChangedListener n){ if(Build.VERSION.SDK_INT<29||listener!=null) throw new AssertionError("add"); if(failRegistration) throw new IllegalStateException("fail"); listener=n; registrations++; postStatus(status); }
    public void removeThermalStatusListener(OnThermalStatusChangedListener p){ if(listener!=p) throw new AssertionError("rm"); listener=null; removals++; }
    public void postStatus(int v){ OnThermalStatusChangedListener q=listener; main.post(()->q.onThermalStatusChanged(v)); }
}`,
		class + ".java": source,
	})
}

func TestAndroidAppEventRelayWithFakeBatteryBroadcasts(t *testing.T) {
	runAndroidDeviceEventChecks(t, "BatteryEventChecks", `package dev.gofastr.nativeui;
import android.content.*; import android.os.*; import java.util.*; import org.json.JSONObject;
public class BatteryEventChecks {
    final Handler main = new Handler(); final ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
    final Context ctx = new Context(); final List<String> phases = new ArrayList<>(); final List<JSONObject> changes = new ArrayList<>();
    final AppEventRelay relay = new AppEventRelay("connection", this::call, main::post, control::add, waits::add, null, c -> DeviceInfo.observeBattery(ctx, c), null, null, null);
    long gen = 1; boolean wanted, hostLost;
    JSONObject call(JSONObject r) {
        check("connection".equals(r.optString("connection")), "conn");
        switch (r.optString("kind")) {
            case "lifecycle": phases.add(r.optString("lifecycle")); return JSON.object();
            case "battery-interest": return hostLost ? JSON.object("error", JSON.object("code", "expired")) : JSON.object("batteryWatch", JSON.object("generation", gen, "active", wanted));
            case "battery-change": check(!hostLost && wanted && r.optLong("eventGeneration") == gen, "gen"); changes.add(r.optJSONObject("batteryChange")); return JSON.object();
            default: throw new AssertionError(r);
        }
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static Intent bat(int l, int s, int p) { return new Intent(Intent.ACTION_BATTERY_CHANGED).putExtra(BatteryManager.EXTRA_LEVEL, l).putExtra(BatteryManager.EXTRA_SCALE, 100).putExtra(BatteryManager.EXTRA_STATUS, s).putExtra(BatteryManager.EXTRA_PLUGGED, p); }
    static JSONObject snap(boolean k, int l, String s, String p, boolean sv) { return JSON.object("levelKnown", k, "level", l, "state", s, "powerSource", p, "powerSave", sv); }
    void ctrl() { while (!control.isEmpty()) control.remove().run(); }
    void poll() { waits.remove().run(); main.drain(); ctrl(); }
    void demand(boolean a) { wanted = a; gen++; poll(); }
    void run() throws Exception {
        Intent charged = bat(42, BatteryManager.BATTERY_STATUS_CHARGING, BatteryManager.BATTERY_PLUGGED_AC); ctx.sticky = charged;
        JSONObject charging = snap(true, 42, "charging", "ac", false);
        check(charging.equals(DeviceInfo.snapshot(ctx, JSON.object("operation", "battery")).optJSONObject("deviceInfo").optJSONObject("battery")) && ctx.reads == 1 && ctx.registrations == 0, "snapshot");
        ctx.sticky = null; relay.visibility(true); check(waits.isEmpty(), "wait fg"); ctrl(); main.drain(); poll();
        check(ctx.registrations == 0 && changes.isEmpty(), "passive");
        demand(true); check(ctx.registrations == 1 && changes.equals(List.of(snap(false, 0, "unknown", "unknown", false))), "initial unknown");
        BroadcastReceiver first = ctx.receiver;
        first.onReceive(ctx, charged); first.onReceive(ctx, bat(84, BatteryManager.BATTERY_STATUS_CHARGING, BatteryManager.BATTERY_PLUGGED_AC).putExtra(BatteryManager.EXTRA_SCALE, 200));
        first.onReceive(ctx, bat(42, BatteryManager.BATTERY_STATUS_FULL, BatteryManager.BATTERY_PLUGGED_USB));
        ctx.power.saving = true; first.onReceive(ctx, new Intent(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED)); ctrl();
        check(changes.equals(List.of(snap(false, 0, "unknown", "unknown", false), charging, snap(true, 42, "full", "usb", false), snap(true, 42, "full", "usb", true))), "order");
        first.onReceive(ctx, bat(43, BatteryManager.BATTERY_STATUS_DISCHARGING, 0)); demand(false); first.onReceive(ctx, charged); ctrl();
        check(ctx.receiver == null && ctx.removals == 1 && changes.size() == 4, "unsub");
        ctx.sticky = charged; demand(true); BroadcastReceiver second = ctx.receiver;
        second.onReceive(ctx, bat(0, BatteryManager.BATTERY_STATUS_DISCHARGING, 0)); second.initial = true; second.onReceive(ctx, charged); second.initial = false; ctrl();
        check(ctx.registrations == 2 && changes.size() == 6 && changes.get(5).equals(snap(true, 0, "discharging", "none", true)), "late sticky");
        second.onReceive(ctx, charged); relay.visibility(false); check(ctx.receiver == null && ctx.removals == 2, "bg unreg");
        poll(); check(changes.size() == 6 && waits.isEmpty(), "bg fence");
        relay.visibility(true); ctrl(); main.drain(); poll();
        check(phases.equals(List.of("foreground", "background", "foreground")) && ctx.registrations == 3 && changes.get(6).equals(snap(true, 42, "charging", "ac", true)), "resume");
        ctx.receiver.onReceive(ctx, bat(41, BatteryManager.BATTERY_STATUS_DISCHARGING, 0)); hostLost = true; poll();
        check(ctx.receiver == null && ctx.removals == 3 && changes.size() == 7 && waits.isEmpty(), "host lost");
        hostLost = false; relay.visibility(false); relay.visibility(true); ctrl(); main.drain(); poll();
        ctx.receiver.onReceive(ctx, bat(41, BatteryManager.BATTERY_STATUS_DISCHARGING, 0)); waits.remove().run(); relay.close(); main.drain(); ctrl();
        check(ctx.receiver == null && ctx.removals == 4 && changes.size() == 8 && waits.isEmpty(), "close");
    }
    public static void main(String[] args) throws Exception { new BatteryEventChecks().run(); }
}`)
}

func TestAndroidThermalAvailabilityAndAppEventCleanup(t *testing.T) {
	runAndroidDeviceEventChecks(t, "ThermalEventChecks", `package dev.gofastr.nativeui;
import android.content.Context; import android.os.*; import java.util.*; import org.json.JSONObject;
public class ThermalEventChecks {
    final Context ctx = new Context(); final PowerManager power = ctx.power;
    final ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>(); final List<String> changes = new ArrayList<>();
    final AppEventRelay relay = new AppEventRelay("connection", this::call, power.main::post, control::add, waits::add, null, null, c -> ThermalStatus.observe(ctx, c), null, null);
    boolean foreground, wanted, ownerLost; long gen = 1;
    JSONObject call(JSONObject r) {
        check("connection".equals(r.optString("connection")), "conn");
        switch (r.optString("kind")) {
            case "lifecycle": foreground = "foreground".equals(r.optString("lifecycle")); gen++; return JSON.object();
            case "thermal-interest": check(foreground, "fg"); return ownerLost ? JSON.object("error", JSON.object("code", "expired")) : JSON.object("thermalWatch", JSON.object("generation", gen, "active", wanted));
            case "thermal-change": check(foreground && wanted && !ownerLost && r.optLong("eventGeneration") == gen, "gen"); changes.add(r.optJSONObject("thermalChange").optString("pressure")); return JSON.object();
            default: throw new AssertionError(r);
        }
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    void ctrl() { while (!control.isEmpty()) control.remove().run(); }
    void poll() { waits.remove().run(); power.main.drain(); ctrl(); }
    void demand(boolean a) { wanted = a; gen++; poll(); }
    JSONObject snap() { return ThermalStatus.snapshot(ctx, JSON.object("operation", "thermal")); }
    String pressure() { JSONObject r = snap(); check("completed".equals(r.optString("status")), "snap"); return r.optJSONObject("deviceInfo").optJSONObject("thermal").optString("pressure"); }
    void availability() {
        for (int api : new int[]{24, 28}) { Build.VERSION.SDK_INT = api; JSONObject r = snap(); check(!ThermalStatus.available(ctx) && "unsupported".equals(r.optString("status")) && !r.has("deviceInfo"), "api " + api); }
        Build.VERSION.SDK_INT = 29; ctx.power = null; check(!ThermalStatus.available(ctx) && "unsupported".equals(snap().optString("status")), "no power");
        ctx.power = power; check(ThermalStatus.available(ctx) && power.reads == 0 && power.registrations == 0, "passive");
        try { ThermalStatus.snapshot(ctx, JSON.object("operation", "thermal", "extra", true)); throw new AssertionError("extra"); } catch (IllegalArgumentException ok) {}
        String[] levels = {"none", "light", "moderate", "severe", "critical", "emergency", "shutdown", "unknown"};
        for (int s = 0; s < levels.length; s++) { power.status = s; check(levels[s].equals(pressure()), "s=" + s); }
        power.failRead = true; check("unknown".equals(pressure()) && power.registrations == 0, "failRead"); power.failRead = false;
        power.failRegistration = true; List<JSONObject> fl = new ArrayList<>();
        check(ThermalStatus.observe(ctx, fl::add) == null && power.listener == null && fl.equals(List.of(JSON.object("pressure", "unknown"))), "failReg"); power.failRegistration = false;
    }
    void lifecycle() {
        power.status = PowerManager.THERMAL_STATUS_LIGHT; relay.visibility(true); check(waits.isEmpty(), "wait"); ctrl(); power.main.drain(); poll();
        check(power.listener == null && changes.isEmpty(), "passive");
        demand(true); check(power.registrations == 1 && changes.equals(List.of("light")), "init"); power.main.drain();
        power.postStatus(PowerManager.THERMAL_STATUS_LIGHT); power.postStatus(PowerManager.THERMAL_STATUS_SEVERE); power.postStatus(19); power.postStatus(42);
        power.main.drain(); ctrl(); check(changes.equals(List.of("light", "severe", "unknown")), "changes");
        var first = power.listener; first.onThermalStatusChanged(PowerManager.THERMAL_STATUS_MODERATE); demand(false); first.onThermalStatusChanged(PowerManager.THERMAL_STATUS_CRITICAL); ctrl();
        check(power.listener == null && power.removals == 1 && changes.size() == 3, "unsub");
        demand(true); power.postStatus(PowerManager.THERMAL_STATUS_SEVERE); power.main.drain(); power.postStatus(PowerManager.THERMAL_STATUS_CRITICAL);
        relay.visibility(false); check(power.listener == null && power.removals == 2, "bg"); poll(); check(waits.isEmpty() && changes.size() == 4, "bg fence");
        power.status = PowerManager.THERMAL_STATUS_MODERATE; relay.visibility(true); ctrl(); power.main.drain(); poll();
        check(power.registrations == 3 && changes.get(4).equals("moderate"), "resume"); power.main.drain();
        power.listener.onThermalStatusChanged(PowerManager.THERMAL_STATUS_CRITICAL); ownerLost = true; poll();
        check(power.listener == null && power.removals == 3 && waits.isEmpty() && changes.size() == 5, "ownerLost");
        ownerLost = false; relay.visibility(false); relay.visibility(true); ctrl(); power.main.drain(); poll();
        power.postStatus(PowerManager.THERMAL_STATUS_CRITICAL); waits.remove().run(); relay.close(); power.main.drain(); ctrl();
        check(power.listener == null && power.removals == 4 && waits.isEmpty() && changes.size() == 6, "close");
    }
    public static void main(String[] args) { var t = new ThermalEventChecks(); t.availability(); t.lifecycle(); }
}`)
}

func TestAndroidLocaleConfigurationManifest(t *testing.T) {
	const common = "orientation|screenSize|screenLayout|keyboardHidden|uiMode"
	for _, tc := range []struct{ renderer, changes string }{
		{"native", common + "|smallestScreenSize|locale|layoutDirection"},
		{"webview", common},
	} {
		t.Run(tc.renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = tc.renderer
			manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
			wellFormed(t, "Android manifest", manifest)
			assertContainsAll(t, tc.renderer+" manifest", string(manifest), `android:configChanges="`+tc.changes+`"`)
		})
	}
}

func TestAndroidAppEventRelayWithFakeLocaleChanges(t *testing.T) {
	runAndroidDeviceEventChecks(t, "LocaleEventChecks", `package dev.gofastr.nativeui;
import android.content.*; import android.os.*; import java.util.*; import org.json.JSONObject;
public class LocaleEventChecks {
    final Handler main = new Handler(); final ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
    final Context ctx = new Context(); final DeviceLocale locale = new DeviceLocale(ctx); final List<JSONObject> changes = new ArrayList<>();
    final AppEventRelay relay = new AppEventRelay("owner", this::call, main::post, control::add, waits::add, null, null, null, locale::observe, null);
    long gen = 1; boolean wanted, expired;
    JSONObject call(JSONObject r) {
        check("owner".equals(r.optString("connection")), "owner");
        switch (r.optString("kind")) {
            case "lifecycle": return JSON.object();
            case "locale-interest": return expired ? JSON.object("error", JSON.object("code", "expired")) : JSON.object("localeWatch", JSON.object("generation", gen, "active", wanted));
            case "locale-change": check(!expired && wanted && r.optLong("eventGeneration") == gen, "gen"); changes.add(r.optJSONObject("localeChange")); return JSON.object();
            default: throw new AssertionError(r);
        }
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static JSONObject snap(String l, String z) { return JSON.object("languageTag", l, "timeZone", z); }
    void read(String l, String z) { JSONObject r = DeviceLocale.read(ctx, JSON.object("operation", "locale")); check("completed".equals(r.optString("status")) && r.optJSONObject("deviceInfo").equals(JSON.object("locale", snap(l, z))), "read"); }
    void cfg(String tag) { ctx.resources.configuration.locales = new LocaleList(Locale.forLanguageTag(tag), Locale.US); locale.configurationChanged(); }
    void deliver() { while (!control.isEmpty()) control.remove().run(); }
    void fg() { relay.visibility(true); check(waits.isEmpty(), "wait"); deliver(); main.drain(); poll(); }
    void poll() { check(waits.size() == 1, "one poll"); waits.remove().run(); main.drain(); deliver(); }
    void demand(boolean a) { wanted = a; gen++; poll(); }
    void failedFirstPublish() {
        var exp = new IllegalStateException("unavailable");
        try { locale.observe(v -> { throw exp; }); throw new AssertionError("no throw"); } catch (IllegalStateException act) { check(act == exp, "err"); }
        check(ctx.timeZoneReceiver == null && ctx.timeZoneRegistrations == 1 && ctx.timeZoneRemovals == 1, "cleanup");
        cfg("de-DE"); Runnable c = locale.observe(changes::add);
        check(ctx.timeZoneReceiver != null && changes.size() == 1 && "de-DE".equals(changes.get(0).optString("languageTag")), "retry");
        c.run(); check(ctx.timeZoneReceiver == null && ctx.timeZoneRemovals == 2, "release");
    }
    void run() {
        TimeZone.setDefault(new SimpleTimeZone(0, "Etc/Unknown")); read("und", "");
        TimeZone.setDefault(TimeZone.getTimeZone("GMT+05:30")); cfg("x-private"); read("x-private", "GMT+05:30");
        TimeZone.setDefault(TimeZone.getTimeZone("America/New_York")); cfg("zh-Hant-TW"); read("zh-Hant-TW", "America/New_York");
        check(ctx.timeZoneRegistrations == 0 && control.isEmpty(), "passive");
        fg(); check(ctx.timeZoneReceiver == null && changes.isEmpty(), "fg passive");
        demand(true); BroadcastReceiver first = ctx.timeZoneReceiver;
        check(first != null && ctx.timeZoneRegistrations == 1 && ctx.timeZoneFlags == Context.RECEIVER_NOT_EXPORTED, "api34");
        cfg("zh-Hant-TW"); first.onReceive(ctx, new Intent(Intent.ACTION_TIMEZONE_CHANGED)); cfg("fr-CA");
        TimeZone.setDefault(TimeZone.getTimeZone("Europe/Paris"));
        first.onReceive(ctx, new Intent("unrelated")); first.onReceive(ctx, new Intent(Intent.ACTION_TIMEZONE_CHANGED)); locale.configurationChanged(); deliver();
        check(changes.equals(List.of(snap("zh-Hant-TW", "America/New_York"), snap("fr-CA", "America/New_York"), snap("fr-CA", "Europe/Paris"))), "distinct");
        cfg("en-GB"); demand(false); first.onReceive(ctx, new Intent(Intent.ACTION_TIMEZONE_CHANGED)); deliver();
        check(ctx.timeZoneReceiver == null && ctx.timeZoneRemovals == 1 && changes.size() == 3, "unsub");
        Build.VERSION.SDK_INT = 24; demand(true); BroadcastReceiver second = ctx.timeZoneReceiver;
        check(second != null && ctx.timeZoneFlags == 0 && changes.get(3).equals(snap("en-GB", "Europe/Paris")), "api24");
        cfg("de-DE"); relay.visibility(false); check(ctx.timeZoneReceiver == null && ctx.timeZoneRemovals == 2, "bg"); poll();
        check(changes.size() == 4 && waits.isEmpty(), "bg fence");
        TimeZone.setDefault(TimeZone.getTimeZone("Asia/Kathmandu")); cfg("ne-NP"); gen++; fg();
        second.onReceive(ctx, new Intent(Intent.ACTION_TIMEZONE_CHANGED));
        check(changes.size() == 5 && changes.get(4).equals(snap("ne-NP", "Asia/Kathmandu")) && control.isEmpty(), "resume");
        cfg("en-US"); expired = true; poll();
        check(ctx.timeZoneReceiver == null && ctx.timeZoneRemovals == 3 && changes.size() == 5 && waits.isEmpty(), "expired");
        expired = false; relay.visibility(false); gen++; fg(); cfg("es-MX"); waits.remove().run(); relay.close(); main.drain(); deliver();
        check(ctx.timeZoneReceiver == null && ctx.timeZoneRemovals == 4 && changes.size() == 6 && waits.isEmpty(), "close");
    }
    public static void main(String[] args) { new LocaleEventChecks().failedFirstPublish(); new LocaleEventChecks().run(); }
}`)
}

func TestAndroidBluetoothLEBuildGating(t *testing.T) {
	wants := []string{
		`<uses-permission android:name="android.permission.BLUETOOTH_SCAN" android:usesPermissionFlags="neverForLocation" />`,
		`<uses-permission android:name="android.permission.BLUETOOTH_CONNECT" />`,
		`<uses-feature android:name="android.hardware.bluetooth_le" android:required="false" />`,
		"android.permission.BLUETOOTH_SCAN",
		"android.permission.BLUETOOTH_CONNECT",
	}
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.BluetoothLE = enabled
		if err := validateDeviceFeatures(a, "android-emu"); err != nil {
			t.Fatal(err)
		}
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "Android Bluetooth LE manifest", manifest)
		assertContainsAll(t, "manifest", string(manifest), `android:minSdkVersion="24"`)
		assertNotContainsAny(t, "manifest", string(manifest), "ACCESS_FINE_LOCATION", "ACCESS_COARSE_LOCATION", "BLUETOOTH_ADVERTISE", "BLUETOOTH_ADMIN")
		for _, w := range wants {
			if strings.Contains(string(manifest), w) != enabled {
				t.Fatalf("opt-in=%t: unexpected %s", enabled, w)
			}
		}
		host := string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a))
		assertContainsAll(t, "host", host, "boolean bluetoothLEEnabled() { return "+strconv.FormatBool(enabled)+"; }")
		if enabled {
			if validateDeviceFeatures(a, "ios-device") == nil {
				t.Fatal("iOS accepted BLE opt-in")
			}
			a.Renderer = "webview"
			if validateDeviceFeatures(a, "android-emu") == nil {
				t.Fatal("WebView accepted BLE opt-in")
			}
		}
	}
}

func TestAndroidBluetoothLEHostOwnership(t *testing.T) {
	assertAndroidSourceSections(t, readAndroidSource(t, "Services.java"), []androidSourceSectionCheck{
		{"boolean back()", "void resume()", []string{"bluetoothLE.cancel()"}, nil},
		{"void pause()", "void stopped()", []string{"bluetoothLE.pause()"}, nil},
		{"void stopped()", "void ownerLost(", []string{"bluetoothLE.cancel()", "bluetoothLE.closeSessions()"}, nil},
		{"void ownerLost(", "void save(", []string{"bluetoothLE.ownerLost(owner)"}, nil},
	})
	assertAndroidSourceSections(t, readAndroidSource(t, "GofastrActivity.java"), []androidSourceSectionCheck{
		{"void dispose() {", "\n    }", []string{"services.ownerLost(this)"}, nil},
		{"private void apply(Frame ", "private void ack(", []string{`services.run(service,admittedAction,f==current?f:null,`}, nil},
		{"Map<String,List<String>> operations =", "JSONObject reply = connect(caps, operations);", []string{"BluetoothLE.operations()"}, nil},
	})
}

func TestAndroidBluetoothLELegacyHelloDowngrade(t *testing.T) {
	runAndroidHelloFixture(t, "BluetoothLEHelloDowngrade", "", `
    public static void main(String[] args) throws Exception {
        List<String> allOps = List.of("scan", "connect", "disconnect", "read", "write", "read-notifications");
        Map<String, String> caps = avail("bluetooth-le/v1", "lifecycle/v1"); Map<String, List<String>> ops = Map.of("bluetooth-le/v1", allOps);
        var m = new BluetoothLEHelloDowngrade(); JSONObject ma = m.connect(caps, ops);
        check(m.calls == 1 && ma.getJSONObject("capabilities").has("bluetooth-le-gatt/v1") && allOps.equals(ma.getJSONObject("operations").get("bluetooth-le/v1")), "modern");
        var s = new BluetoothLEHelloDowngrade().rc("bluetooth-le-gatt/v1"); JSONObject sa = s.connect(caps, ops);
        check(s.calls == 2 && List.of("scan").equals(sa.getJSONObject("operations").get("bluetooth-le/v1")), "scan-only");
        var n = new BluetoothLEHelloDowngrade().rc("bluetooth-le/v1"); JSONObject na = n.connect(caps, ops);
        check(n.calls == 2 && !na.getJSONObject("capabilities").has("bluetooth-le/v1") && !na.getJSONObject("capabilities").has("bluetooth-le-gatt/v1") && !na.getJSONObject("operations").has("bluetooth-le/v1"), "no-ble");
        var a = new BluetoothLEHelloDowngrade().ro(); JSONObject aa = a.connect(caps, ops);
        check(a.calls == 2 && !aa.has("operations") && !aa.getJSONObject("capabilities").has("bluetooth-le-gatt/v1") && !aa.getJSONObject("capabilities").has("bluetooth-le/v1"), "ancient");
    }`)
}

func TestAndroidBluetoothLEProvider(t *testing.T) {
	t.Parallel()
	scanSrc, gattSrc := readAndroidSource(t, "BluetoothLE.java"), readAndroidSource(t, "BluetoothLEGatt.java")
	seen := map[string]bool{}
	var imports strings.Builder
	for _, src := range []string{scanSrc, gattSrc} {
		for _, line := range strings.Split(src, "\n") {
			if (strings.HasPrefix(line, "import java.") || strings.HasPrefix(line, "import javax.")) && !seen[line] {
				seen[line] = true
				imports.WriteString(line + "\n")
			}
		}
	}
	_, scanBody, ok1 := strings.Cut(scanSrc, "final class BluetoothLE")
	_, gattBody, ok2 := strings.Cut(gattSrc, "final class BluetoothLEGatt")
	if !ok1 || !ok2 {
		t.Fatal("missing BLE class")
	}
	activity, services := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java")
	mutate := androidJavaSection(t, activity, "    private void mutate(Frame f,String kind,JSONObject extras,Map<String,String> extra,Runnable accepted,Runnable rejected,Long brightnessReceipt,Long orientationReceipt) {", "    private void fenceNavigation")
	apply := androidJavaSection(t, activity, "    private void apply(Frame f,", "    private void settleService(")
	lifecycle := androidJavaSection(t, activity, "    private void endForegroundScreen()", "    private void endExtensionScope()") +
		androidJavaSection(t, activity, "    @Override protected void onPause()", "    @Override protected void onSaveInstanceState(") +
		androidJavaSection(t, activity, "    @Override protected void onResume()", "    private void maintainGeofences()") +
		"    long actionGeneration(String kind) {\n" + strings.ReplaceAll(androidJavaSection(t, mutate, "        boolean activeWindow", "        KeepAwake.Scope scope"), "android.os.Build", "Build") + "        return actionGeneration;\n    }\n" +
		"    boolean admitted(Frame f, long actionGeneration) {\n" + androidJavaSection(t, apply, "        boolean admittedAction", `        if(response.has("files"))`) + "        return admittedAction;\n    }\n"
	_, admission, ok := strings.Cut(androidJavaSection(t, services, "    void run(JSONObject request,boolean admittedAction,", "        try {\n            if(request.has(\"calendar\"))"), "Consumer<JSONObject> callback) {\n")
	if !ok {
		t.Fatal("missing service admission")
	}
	dispatch := androidJavaSection(t, services, `            else if(request.has("bluetoothLE"))`, "\n")
	body := strings.NewReplacer(
		"    // Production activity lifecycle and action lease\n", lifecycle,
		"        // Production service admission\n", admission,
		"        // Production BLE dispatch\n", dispatch,
	).Replace(readTestdata(t, "BluetoothLEFixture.java"))
	source := imports.String() + body + "\nfinal class BluetoothLE" + scanBody + "\nfinal class BluetoothLEGatt" + gattBody
	t.Run("provider", func(t *testing.T) { t.Parallel(); runAndroidJavaFixture(t, "BluetoothLEFixture", source) })
	for _, sc := range []string{"read-retry", "write-retry", "notification-cleanup", "stale-action"} {
		t.Run(sc, func(t *testing.T) { t.Parallel(); runAndroidJavaFixture(t, "BluetoothLEFixture", source, sc) })
	}
}

func TestAndroidKeepAwakeWiring(t *testing.T) {
	t.Parallel()
	assertAndroidSourceSections(t, readAndroidSource(t, "GofastrActivity.java"), []androidSourceSectionCheck{
		{"Map<String,String> caps =", "JSONObject reply = connect(caps, operations);", []string{`caps.put("keep-awake/v1", "available");`, `operations.put("keep-awake/v1", Collections.singletonList("set"));`}, []string{"keepAwake."}},
		{"protected void onResume()", "public void onConfigurationChanged", []string{"keepAwake.resume()", "applyDeferred(frame)"}, nil},
		{"private void applyDeferred(", "private void apply(Frame f,", []string{"apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE,false,null,null,ScreenOrientation.INELIGIBLE,false)"}, nil},
		{"protected void onPause()", "protected void onSaveInstanceState", []string{"keepAwake.pause()"}, nil},
		{"protected void onDestroy()", "JSONObject command", []string{"keepAwake.dispose()"}, nil},
		{"private void show(Frame frame)", "private void toolbar", []string{"keepAwake.show(frame,getWindow())", "keepAwake.show(frame,window)"}, nil},
		{"void dispose() {", "private static class ComponentSlot", []string{"keepAwake.release(this)"}, nil},
		{"private void mutate(", "private void fenceNavigation", []string{"KeepAwake.Scope scope=keepAwake.capture(f)"}, nil},
		{"private void apply(Frame f,", "private void ack", []string{`services.run(service,admittedAction,f==current?f:null,scope,`}, nil},
	})
	assertContainsAll(t, "Services.java", readAndroidSource(t, "Services.java"), `host.keepAwake.perform(scope,request.getJSONObject("keepAwake"))`)
	for _, p := range inspectcmd.InspectProfiles() {
		sup, ops := p.Caps["keep-awake/v1"] == "available", p.Operations["keep-awake/v1"]
		if p.Renderer == "android" || p.Name == "uikit" || p.Name == "win32" || p.Name == "windows-gpu" {
			if !sup || len(ops) != 1 || ops[0] != keepawake.Set {
				t.Errorf("%s profile lacks keep-awake set: %+v", p.Name, p)
			}
		} else if sup || len(ops) != 0 {
			t.Errorf("%s profile advertises keep-awake", p.Name)
		}
	}
	assertNotContainsAny(t, "manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", nativeApp(t).forAndroid(34))), "WAKE_LOCK", "WRITE_SETTINGS")
}

func TestAndroidKeepAwakeWindowFlags(t *testing.T) {
	t.Parallel()
	runAndroidJavac(t, androidFiles(
		androidStubs("json"),
		androidRenderSources(t, "KeepAwake.java", "JSON.java"),
		map[string]string{
			"android/view/WindowManager.java": `package android.view; public interface WindowManager { class LayoutParams { public static final int FLAG_KEEP_SCREEN_ON=128; public int flags; } }`,
			"android/view/Window.java":        `package android.view; public class Window { private final WindowManager.LayoutParams a=new WindowManager.LayoutParams(); public WindowManager.LayoutParams getAttributes(){return a;} public void addFlags(int f){a.flags|=f;} public void clearFlags(int f){a.flags&=~f;} }`,
			"dev/gofastr/nativeui/KeepAwakeChecks.java": `package dev.gofastr.nativeui;
import android.view.Window; import org.json.JSONObject; import static android.view.WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON;
public class KeepAwakeChecks {
    static final int UNREL = 8192; static final JSONObject EN = JSON.object("enabled", true), REL = JSON.object("enabled", false);
    static void st(String e, JSONObject o) { if (!e.equals(o.opt("status"))) throw new AssertionError(o); }
    static void fl(Window w, int e, String m) { if (w.getAttributes().flags != e) throw new AssertionError(m); }
    public static void main(String[] args) {
        KeepAwake a = new KeepAwake(); Object f1 = new Object(), f2 = new Object(); Window act = new Window(), dlg = new Window();
        act.addFlags(UNREL); int active = UNREL | FLAG_KEEP_SCREEN_ON;
        a.show(f1, act); st("cancelled", a.perform(a.capture(f1), EN)); a.resume(); KeepAwake.Scope orig = a.capture(f1);
        fl(act, UNREL, "init"); st("failed", a.perform(orig, JSON.object())); st("failed", a.perform(orig, JSON.object("enabled", "true")));
        st("cancelled", a.perform(a.capture(f2), EN)); fl(act, UNREL, "bad");
        st("completed", a.perform(orig, EN)); fl(act, active, "en"); a.show(f1, act); fl(act, active, "refresh");
        st("completed", a.perform(orig, REL)); fl(act, UNREL, "rel");
        st("completed", a.perform(orig, EN)); a.show(f2, act); fl(act, UNREL, "switch"); st("cancelled", a.perform(orig, EN));
        a.show(f2, dlg); KeepAwake.Scope mod = a.capture(f2); st("completed", a.perform(mod, EN)); a.release(f1);
        fl(act, UNREL, "act"); fl(dlg, FLAG_KEEP_SCREEN_ON, "dlg"); a.release(f2); fl(dlg, 0, "dlg clear"); st("cancelled", a.perform(mod, EN));
        a.show(f1, act); KeepAwake.Scope bp = a.capture(f1); st("completed", a.perform(bp, EN)); a.pause(); fl(act, UNREL, "pause");
        st("cancelled", a.perform(a.capture(f1), EN)); a.resume(); fl(act, UNREL, "resume"); st("cancelled", a.perform(bp, EN));
        KeepAwake.Scope res = a.capture(f1); st("completed", a.perform(res, EN)); st("cancelled", a.perform(bp, REL)); fl(act, active, "stale");
        a.dispose(); fl(act, UNREL, "dispose"); st("cancelled", a.perform(res, EN));
        KeepAwake o = new KeepAwake(); act.addFlags(FLAG_KEEP_SCREEN_ON); o.show(f1, act); o.resume();
        st("completed", o.perform(o.capture(f1), EN)); o.dispose(); fl(act, active, "preserve preexisting");
    }
}`,
		},
	), "dev.gofastr.nativeui.KeepAwakeChecks")
}

func TestAndroidNamedBackgroundJobsManifestAndHost(t *testing.T) {
	t.Parallel()
	a := nativeApp(t)
	assertNotContainsAny(t, "default manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)), "NamedBackgroundService")
	assertNotContainsAny(t, "default activity", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a)), "backgroundJobIDs()")
	var err error
	if a.AndroidBackgroundJobs, err = androidcfg.ParseAndroidBackgroundJobs("sync,upload"); err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []string{"ios-sim", "go", "windows"} {
		if validateDeviceFeatures(a, wrong) == nil {
			t.Fatalf("accepted for %s", wrong)
		}
	}
	a.Renderer = "webview"
	if validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("accepted WebView")
	}
	assertNotContainsAny(t, "webview manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)), "android.permission.ACCESS_NETWORK_STATE")
	a.Renderer = "native"
	if err := validateDeviceFeatures(a, "android-emu"); err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, "activity", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a)), "backgroundJobIDs() { return NamedBackgroundService.JOB_IDS; }")
	for _, refresh := range []bool{false, true} {
		a.BackgroundRefresh, a.NetworkStatus = refresh, refresh
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "named jobs manifest", manifest)
		for _, v := range []string{`android:name=".NamedBackgroundService" android:permission="android.permission.BIND_JOB_SERVICE" android:exported="false"`, "android.permission.RECEIVE_BOOT_COMPLETED", "android.permission.ACCESS_NETWORK_STATE"} {
			if bytes.Count(manifest, []byte(v)) != 1 {
				t.Fatalf("expected one %q", v)
			}
		}
		if bytes.Contains(manifest, []byte(`android:name=".BackgroundService"`)) != refresh {
			t.Fatal("legacy refresh changed")
		}
	}
	svc := string(renderAndroidTemplate(t, "templates/android/NamedBackgroundService.java.tmpl", a))
	assertContainsAll(t, "NamedBackgroundService", svc, `ids.put("sync"`, `ids.put("upload"`, a.JavaClass+".prepareBackgroundJob(name, timeoutMillis)")
}

func TestAndroidNamedBackgroundJobIDs(t *testing.T) {
	t.Parallel()
	first, err := androidcfg.ParseAndroidBackgroundJobs("sync, upload")
	if err != nil {
		t.Fatal(err)
	}
	second, err := androidcfg.ParseAndroidBackgroundJobs("another,upload,sync")
	if err != nil {
		t.Fatal(err)
	}
	if first[0] != second[2] || first[1] != second[1] || first[0].ID == first[1].ID || first[0].ID < 0x40000000 || first[0].ID > 0x5fffffff {
		t.Fatalf("unstable IDs: %v %v", first, second)
	}
	names := make([]string, 33)
	for i := range names {
		names[i] = fmt.Sprintf("job%d", i)
	}
	if got, err := androidcfg.ParseAndroidBackgroundJobs(strings.Join(names[:32], ",")); err != nil || len(got) != 32 {
		t.Fatalf("got %d: %v", len(got), err)
	}
	for _, bad := range []string{strings.Join(names, ","), "a,a", "a,", "A", "a/../b"} {
		if _, err := androidcfg.ParseAndroidBackgroundJobs(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestAndroidNamedBackgroundJobsCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	application, err := newApp("github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/testdata/namedjobs", "namedjobs", "dev.gofastr.namedjobs", "Named Jobs", "")
	if err != nil {
		t.Fatal(err)
	}
	application.Renderer = "native"
	if application.AndroidBackgroundJobs, err = androidcfg.ParseAndroidBackgroundJobs("sync,upload"); err != nil {
		t.Fatal(err)
	}
	a := application.forAndroid(sdk.api)
	dir, sources := androidHostSources(t, &a)
	compileAndroidSDKJava(t, sdk, filepath.Join(dir, "classes"), nil, sources, "named background jobs Android SDK compile")
}

func TestAndroidNamedBackgroundJobsScheduler(t *testing.T) {
	t.Parallel()
	files := androidRenderSources(t, "NamedBackgroundJobs.java", "BackgroundJobs.java", "BackendRuntime.java", "JSON.java")
	files["dev/gofastr/nativeui/NamedBackgroundJobsFixture.java"] = readTestdata(t, "NamedBackgroundJobsFixture.java")
	for _, chunk := range strings.Split(readTestdata(t, "named_jobs_android.txt"), "\n--- ")[1:] {
		name, body, _ := strings.Cut(chunk, "\n")
		files[strings.TrimSpace(name)] = body
	}
	classes := compileAndroidJavac(t, files)
	filesDir := filepath.Join(t.TempDir(), "files")
	if err := os.MkdirAll(filesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	java := jdkTool("java")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, java, "-Dgofastr.test.filesDir="+filesDir, "-cp", classes, "dev.gofastr.nativeui.NamedBackgroundJobsFixture").CombinedOutput(); err != nil {
		t.Fatalf("run scheduler fixture: %v\n%s", err, out)
	}
}

func TestAndroidAppSettingsWiring(t *testing.T) {
	assertContainsAll(t, "GofastrActivity.java", readAndroidSource(t, "GofastrActivity.java"),
		`boolean appSettings = AppSettings.available(this);`,
		`caps.put("app-settings/v1", appSettings ? "available" : "unavailable");`,
		`if (appSettings) operations.put("app-settings/v1", Collections.singletonList(AppSettings.OPEN_APP));`,
	)
	assertContainsAll(t, "Services.java", readAndroidSource(t, "Services.java"),
		`else if(request.has("appSettings")) finish(AppSettings.perform(host, request.getJSONObject("appSettings"), admittedAction && foreground));`,
	)
}

func TestAndroidAppSettingsManifest(t *testing.T) {
	const query = "<action android:name=\"android.settings.APPLICATION_DETAILS_SETTINGS\" />\n            <data android:scheme=\"package\" />"
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
			wellFormed(t, renderer+" Android manifest", manifest)
			_, after, _ := bytes.Cut(manifest, []byte("<queries>"))
			queries, _, _ := bytes.Cut(after, []byte("</queries>"))
			assertContainsAll(t, renderer+" queries", strings.ReplaceAll(string(queries), "\r\n", "\n"), query)
			assertNotContainsAny(t, renderer+" manifest", string(manifest), "QUERY_ALL_PACKAGES")
		})
	}
}

func TestAndroidAppSettingsDiscoveryAndHandoff(t *testing.T) {
	t.Parallel()
	_, body, found := strings.Cut(readAndroidSource(t, "AppSettings.java"), "final class AppSettings")
	if !found {
		t.Fatal("missing AppSettings class")
	}
	runAndroidJavaFixture(t, "AndroidAppSettingsFixture", readTestdata(t, "AndroidAppSettingsFixture.java")+"\nfinal class AppSettings"+body)
}
