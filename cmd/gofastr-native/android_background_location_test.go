package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidBackgroundLocationFlagsAndValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, platform, renderer string
		flags                    []string
		want                     string
	}{
		{"valid android native", "android-emu", "native", []string{"--location", "--location-usage", "Record workout routes.", "--android-background-location"}, ""},
		{"valid with geofences", "android-emu", "native", []string{"--location", "--location-usage", "Record routes.", "--android-geofences", "--android-background-location"}, ""},
		{"missing location usage", "android-emu", "native", []string{"--location", "--android-background-location"}, "nonempty --location-usage"},
		{"blank location usage", "android-emu", "native", []string{"--location", "--location-usage", "   ", "--android-background-location"}, "nonempty --location-usage"},
		{"missing location flag", "android-emu", "native", []string{"--android-background-location"}, "requires --location and nonempty --location-usage"},
		{"usage without location flag", "android-emu", "native", []string{"--location-usage", "Record routes.", "--android-background-location"}, "requires --location and nonempty --location-usage"},
		{"ios rejected", "ios-sim", "native", []string{"--location", "--location-usage", "Record routes.", "--android-background-location"}, "requires Android and --renderer native"},
		{"webview rejected", "android-emu", "webview", []string{"--location", "--location-usage", "Record routes.", "--android-background-location"}, "requires Android and --renderer native"},
		{"desktop rejected", "macos", "native", []string{"--android-background-location"}, "applies only to phone platforms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"build", "--platform", tc.platform, "--pkg", nativePkg, "--renderer", tc.renderer, "--dry-run"}
			code, stdout, stderr := runCLI(t, append(args, tc.flags...)...)
			if tc.want == "" {
				if code != 0 {
					t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
				}
			} else if code != 2 || !strings.Contains(stderr, tc.want) {
				t.Fatalf("exit %d, stderr %q; want %q", code, stderr, tc.want)
			}
		})
	}
	code, _, stderr := runCLI(t, "doctor", "--platform", "android-emu", "--android-background-location")
	if code != 2 || !strings.Contains(stderr, "--android-background-location applies only to build, run, and dev") {
		t.Fatalf("doctor exit %d, stderr %q", code, stderr)
	}
}

func TestAndroidBackgroundLocationManifestActivityAndReportAreOptIn(t *testing.T) {
	t.Parallel()
	plain := nativeApp(t).forAndroid(34)
	plainManifest, err := render("templates/android/AndroidManifest.xml.tmpl", plain)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "default Android manifest", plainManifest)
	for _, forbidden := range []string{
		"ACCESS_BACKGROUND_LOCATION",
		"FOREGROUND_SERVICE",
		"FOREGROUND_SERVICE_LOCATION",
		"BackgroundLocationService",
	} {
		if bytes.Contains(plainManifest, []byte(forbidden)) {
			t.Errorf("default manifest contains %s", forbidden)
		}
	}
	plainActivity, err := render("templates/android/NativeActivity.java.tmpl", plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(plainActivity, []byte("backgroundLocationEnabled()")) {
		t.Fatal("default activity unexpectedly overrides backgroundLocationEnabled")
	}

	// Foreground --location alone still omits all background permissions and service.
	fgOnly := nativeApp(t).forAndroid(34)
	fgOnly.Location = true
	fgManifest, err := render("templates/android/AndroidManifest.xml.tmpl", fgOnly)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "foreground location manifest", fgManifest)
	for _, forbidden := range []string{
		"ACCESS_BACKGROUND_LOCATION",
		"FOREGROUND_SERVICE",
		"FOREGROUND_SERVICE_LOCATION",
		"BackgroundLocationService",
	} {
		if bytes.Contains(fgManifest, []byte(forbidden)) {
			t.Errorf("foreground-only location manifest contains %s", forbidden)
		}
	}

	// Opt-in --android-background-location declares all required permissions and service.
	optIn := nativeApp(t).forAndroid(34)
	optIn.Location = true
	optIn.LocationUsage = "Record workout routes in the background."
	optIn.AndroidBackgroundLocation = true
	if err := validateDeviceFeatures(optIn, "android-emu"); err != nil {
		t.Fatal(err)
	}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", optIn)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "background location Android manifest", manifest)
	for _, required := range []string{
		`android:name="android.permission.ACCESS_COARSE_LOCATION"`,
		`android:name="android.permission.ACCESS_FINE_LOCATION"`,
		`android:name="android.permission.ACCESS_BACKGROUND_LOCATION"`,
		`android:name="android.permission.FOREGROUND_SERVICE"`,
		`android:name="android.permission.FOREGROUND_SERVICE_LOCATION"`,
		`android:name="android.permission.POST_NOTIFICATIONS"`,
		`android:name="dev.gofastr.nativeui.BackgroundLocationService" android:exported="false" android:foregroundServiceType="location"`,
	} {
		if !bytes.Contains(manifest, []byte(required)) {
			t.Errorf("opt-in manifest missing %s", required)
		}
	}
	activity, err := render("templates/android/NativeActivity.java.tmpl", optIn)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(activity, []byte("backgroundLocationEnabled() { return true; }")) {
		t.Fatal("opt-in activity does not enable background location")
	}

	// Combining with --android-background-audio and --android-geofences must not duplicate FOREGROUND_SERVICE.
	combined := optIn
	combined.AndroidBackgroundAudio = true
	combined.AndroidGeofences = true
	combinedManifest, err := render("templates/android/AndroidManifest.xml.tmpl", combined)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "combined background location + audio + geofences manifest", combinedManifest)
	if got := bytes.Count(combinedManifest, []byte(`android:name="android.permission.FOREGROUND_SERVICE"`)); got != 1 {
		t.Fatalf("FOREGROUND_SERVICE count = %d, want 1", got)
	}

	report := newReleaseReport(optIn, "android-emu")
	found := false
	for _, f := range report.Features {
		if f == "android-background-location" {
			found = true
		}
	}
	if !found {
		t.Fatal("release report omitted android-background-location")
	}
}

func TestAndroidBackgroundLocationWiring(t *testing.T) {
	t.Parallel()
	activityRaw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(activityRaw)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	for _, want := range []string{
		`boolean backgroundLocation = locationEnabled() && backgroundLocationEnabled() && BackgroundLocation.available(this);`,
		`locOps.addAll(BackgroundLocation.operations());`,
	} {
		if !strings.Contains(hello, want) {
			t.Errorf("GofastrActivity discovery missing %q", want)
		}
	}
	if strings.Contains(hello, "BackgroundLocation.perform") || strings.Contains(hello, "startForegroundService") {
		t.Fatal("discovery must not start background location tracking")
	}
	for _, want := range []string{
		`protected boolean backgroundLocationEnabled() { return false; }`,
		`private final ExecutorService backgroundLocationWaits = Executors.newSingleThreadExecutor();`,
		`boolean canObserveBackgroundLocation = eventSource && reply.optBoolean("backgroundLocationEvents")`,
		`backgroundLocationEvents = new BackgroundLocation.EventRelay(connection, this::command, main::post, snapshots, backgroundLocationWaits);`,
		`if (backgroundLocationEvents != null) backgroundLocationEvents.close();`,
		`backgroundLocationWaits.shutdown();`,
	} {
		if !strings.Contains(activity, want) {
			t.Errorf("GofastrActivity missing %q", want)
		}
	}
}

func TestAndroidBackgroundLocationDispatchAndConnectDowngrade(t *testing.T) {
	t.Parallel()
	activityRaw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	servicesRaw, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activityRaw), "private JSONObject connect(", "    private JSONObject request(")
	dispatch := androidJavaSection(t, string(servicesRaw), `            else if(request.has("location")) {`, `            else if(request.has("bluetoothLE"))`)
	runAndroidJavaFixture(t, "BackgroundLocationDispatchAndConnectChecks", `
import java.util.*;
import java.util.function.Consumer;

class BackgroundLocationDispatchAndConnectChecks {
`+androidConnectCapabilities+`
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { Object v = get(key); return v == null ? "" : (String) v; }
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

    static class Host {
        boolean locEnabled, geoEnabled, bgEnabled;
        boolean locationEnabled() { return locEnabled; }
        boolean geofencesEnabled() { return geoEnabled; }
        boolean backgroundLocationEnabled() { return bgEnabled; }
    }
    static class DeviceLocation {
        int calls;
        void perform(JSONObject req, Consumer<JSONObject> cb) { calls++; cb.accept(JSON.object("status", "completed", "route", "location")); }
    }
    static class Geofences {
        static boolean isGeofenceOperation(JSONObject req) {
            String op = req.optString("operation");
            return "register-geofence".equals(op) || "remove-geofence".equals(op) || "list-geofences".equals(op);
        }
        static JSONObject perform(Host host, JSONObject req, boolean enabled, boolean backgroundOptIn, boolean admitted) {
            return JSON.object("status", "completed", "route", "geofences");
        }
    }
    static class BackgroundLocationRunner {
        int calls;
        boolean lastEnabled, lastAdmitted;
        void perform(JSONObject req, boolean enabled, boolean admitted, Consumer<JSONObject> cb) {
            calls++; lastEnabled = enabled; lastAdmitted = admitted;
            if (!admitted) { cb.accept(JSON.object("status", "cancelled")); return; }
            if (!enabled) { cb.accept(JSON.object("status", "unsupported")); return; }
            cb.accept(JSON.object("status", "completed", "route", "background"));
        }
    }

    static class ServicesHarness {
        static class BackgroundLocation {
            static boolean isBackgroundOperation(JSONObject req) {
                String op = req.optString("operation");
                return "authorize-background".equals(op) || "start-background".equals(op) || "stop-background".equals(op);
            }
        }
        final Host host = new Host();
        final DeviceLocation location = new DeviceLocation();
        final BackgroundLocationRunner backgroundLocation = new BackgroundLocationRunner();
        boolean foreground;
        JSONObject finished;
        JSONObject outcome(String status, String msg) { return JSON.object("status", status, "message", msg); }
        Consumer<JSONObject> taskCallback(Consumer<JSONObject> cb) { return cb; }
        void finish(JSONObject out) { finished = out; }
        void run(JSONObject request, boolean admittedAction) {
            finished = null;
            if (false) {}
`+dispatch+`
            else throw new AssertionError("unhandled request");
        }
    }

    static class ConnectHarness {
        final String mode;
        int calls;
        ConnectHarness(String mode) { this.mode = mode; }
        JSONObject command(JSONObject request) throws Exception {
            calls++;
            JSONObject hello = request.getJSONObject("hello");
            if ("invalid-command".equals(mode) && hello.has("operations")) {
                throw new Exception("nativeui: invalid command");
            }
            JSONObject caps = hello.getJSONObject("capabilities");
            JSONObject ops = hello.optJSONObject("operations");
            if ("legacy-lifecycle".equals(mode) && caps.has("lifecycle/v1")) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
            }
            if (ops != null && ops.has("location/v1")) {
                @SuppressWarnings("unchecked")
                List<String> locOps = (List<String>) ops.get("location/v1");
                if ("reject-start-bg".equals(mode) && locOps.contains("start-background")) {
                    return JSON.object("error", JSON.object("message", "nativeui: invalid operation \"start-background\" for capability \"location/v1\""));
                }
                if ("reject-generic-loc".equals(mode) && locOps.contains("observe-background")) {
                    return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"location/v1\""));
                }
            }
            return hello;
        }
`+connect+`
    }

    static void check(boolean cond, String msg) { if (!cond) throw new AssertionError(msg); }

    public static void main(String[] args) throws Exception {
        ServicesHarness svc = new ServicesHarness();
        JSONObject startBg = JSON.object("location", JSON.object("operation", "start-background", "intervalMillis", 10000));

        // Location disabled -> unsupported.
        svc.foreground = true;
        svc.run(startBg, true);
        check("unsupported".equals(svc.finished.optString("status")) && svc.backgroundLocation.calls == 0, "disabled location");

        // Location enabled, background disabled -> routed to BackgroundLocation with enabled=false.
        svc.host.locEnabled = true;
        svc.run(startBg, true);
        check("unsupported".equals(svc.finished.optString("status")) && svc.backgroundLocation.calls == 1 && !svc.backgroundLocation.lastEnabled, "disabled bg");

        // Enabled + unadmitted -> cancelled.
        svc.host.bgEnabled = true;
        svc.run(startBg, false);
        check("cancelled".equals(svc.finished.optString("status")) && !svc.backgroundLocation.lastAdmitted, "unadmitted");

        // Enabled + admitted + foreground -> completed.
        svc.run(startBg, true);
        check("completed".equals(svc.finished.optString("status")) && "background".equals(svc.finished.optString("route")), "admitted foreground");

        // Selective hello downgrade keeps status/authorize/current/track AND geofences intact.
        List<String> allLoc = List.of("status", "authorize", "current", "track",
                "register-geofence", "remove-geofence", "list-geofences", "observe-geofences",
                "authorize-background", "start-background", "stop-background", "observe-background");
        List<String> withoutBg = List.of("status", "authorize", "current", "track",
                "register-geofence", "remove-geofence", "list-geofences", "observe-geofences");
        List<String> basicLoc = List.of("status", "authorize", "current", "track");
        Map<String, String> caps = Map.of("lifecycle/v1", "available", "location/v1", "available");
        Map<String, List<String>> ops = Map.of("location/v1", allLoc);

        ConnectHarness modern = new ConnectHarness("modern");
        JSONObject modernRes = modern.connect(caps, ops);
        check(modern.calls == 1 && allLoc.equals(modernRes.getJSONObject("operations").get("location/v1")), "modern keeps all ops");

        ConnectHarness rejectSpecific = new ConnectHarness("reject-start-bg");
        JSONObject specificRes = rejectSpecific.connect(caps, ops);
        check(rejectSpecific.calls == 2 && withoutBg.equals(specificRes.getJSONObject("operations").get("location/v1")),
                "selective downgrade must drop only background ops and keep geofences + foreground ops");

        ConnectHarness rejectGeneric = new ConnectHarness("reject-generic-loc");
        JSONObject genericRes = rejectGeneric.connect(caps, ops);
        check(rejectGeneric.calls == 2 && withoutBg.equals(genericRes.getJSONObject("operations").get("location/v1")),
                "generic location invalid-operation downgrade must keep geofences + foreground ops");

        ConnectHarness preLifecycle = new ConnectHarness("legacy-lifecycle");
        JSONObject preLifecycleRes = preLifecycle.connect(caps, ops);
        check(preLifecycle.calls == 2 && basicLoc.equals(preLifecycleRes.getJSONObject("operations").get("location/v1")),
                "pre-lifecycle downgrade must keep basic location ops");

        ConnectHarness preOps = new ConnectHarness("invalid-command");
        JSONObject preOpsRes = preOps.connect(caps, ops);
        check(preOps.calls == 2 && !preOpsRes.has("operations"), "pre-operations downgrade must drop operations");
    }
}
`)
}

func TestAndroidBackgroundLocationProviderServiceAndRelay(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidBackgroundLocationFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{
		"AndroidBackgroundLocationFixture.java": string(fixture),
	}
	for _, name := range []string{"BackgroundLocation.java", "BackgroundLocationService.java", "DeviceLocation.java", "JSON.java"} {
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(raw)
	}
	for name, stub := range androidBackgroundLocationStubs {
		sources[name] = stub
	}
	dir := t.TempDir()
	args := []string{"--release", "11", "-d", dir}
	for name, content := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android background location fixture: %v\n%s", err, output)
	}
	for _, scenario := range []string{"validation", "permissions", "tracking", "service", "relay"} {
		t.Run(scenario, func(t *testing.T) {
			if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.AndroidBackgroundLocationFixture", scenario).CombinedOutput(); err != nil {
				t.Fatalf("Android background location fixture (%s) failed: %v\n%s", scenario, err, output)
			}
		})
	}
}

var androidBackgroundLocationStubs = map[string]string{
	"Build.java": `package android.os;
public class Build {
    public static class VERSION {
        public static int SDK_INT = 34;
    }
}`,
	"Bundle.java": `package android.os;
public class Bundle {}`,
	"IBinder.java": `package android.os;
public interface IBinder {}`,
	"Looper.java": `package android.os;
public class Looper {
    private static final Looper MAIN = new Looper();
    public static Looper getMainLooper() { return MAIN; }
}`,
	"Handler.java": `package android.os;
public class Handler {
    private final Looper looper;
    public Handler(Looper looper) { this.looper = looper; }
    public Looper getLooper() { return looper; }
    public boolean post(Runnable r) { r.run(); return true; }
    public boolean postDelayed(Runnable r, long delay) { return true; }
    public void removeCallbacks(Runnable r) {}
}`,
	"Log.java": `package android.util;
public class Log {
    public static int w(String tag, String msg, Throwable t) { return 0; }
}`,
	"Manifest.java": `package android;
public class Manifest {
    public static class permission {
        public static final String ACCESS_FINE_LOCATION = "android.permission.ACCESS_FINE_LOCATION";
        public static final String POST_NOTIFICATIONS = "android.permission.POST_NOTIFICATIONS";
        public static final String ACCESS_COARSE_LOCATION = "android.permission.ACCESS_COARSE_LOCATION";
        public static final String ACCESS_BACKGROUND_LOCATION = "android.permission.ACCESS_BACKGROUND_LOCATION";
    }
}`,
	"PackageManager.java": `package android.content.pm;
import android.content.Intent;
public class PackageManager {
    public static final int PERMISSION_GRANTED = 0;
    public static final int PERMISSION_DENIED = -1;
    public Intent getLaunchIntentForPackage(String pkg) { return new Intent(); }
}`,
	"ServiceInfo.java": `package android.content.pm;
public class ServiceInfo {
    public static final int FOREGROUND_SERVICE_TYPE_LOCATION = 8;
}`,
	"ComponentName.java": `package android.content;
public class ComponentName {
    public final String pkg, cls;
    public ComponentName(String pkg, String cls) { this.pkg = pkg; this.cls = cls; }
}`,
	"Intent.java": `package android.content;
import java.util.*;
public class Intent {
    private String action;
    private final Map<String, String> extras = new HashMap<>();
    public Intent() {}
    public Intent(Context context, Class<?> cls) {}
    public Intent setAction(String action) { this.action = action; return this; }
    public String getAction() { return action; }
    public Intent putExtra(String key, String value) { extras.put(key, value); return this; }
    public String getStringExtra(String key) { return extras.get(key); }
}`,
	"SharedPreferences.java": `package android.content;
import java.util.*;
public class SharedPreferences {
    private final Map<String, Object> values = new HashMap<>();
    public boolean getBoolean(String key, boolean def) {
        Object v = values.get(key);
        return v instanceof Boolean ? (Boolean) v : def;
    }
    public Editor edit() { return new Editor(values); }
    public static class Editor {
        private final Map<String, Object> target;
        private final Map<String, Object> pending = new HashMap<>();
        Editor(Map<String, Object> target) { this.target = target; }
        public Editor putBoolean(String key, boolean value) { pending.put(key, value); return this; }
        public void apply() { target.putAll(pending); }
    }
}`,
	"Context.java": `package android.content;
import android.content.pm.PackageManager;
import android.location.LocationManager;
import android.app.NotificationManager;
import java.util.*;
public class Context {
    public static final String LOCATION_SERVICE = "location";
    public static final String NOTIFICATION_SERVICE = "notification";
    public static final int MODE_PRIVATE = 0;
    public final LocationManager locationManager = new LocationManager();
    public boolean nullLocationManager;
    public Context applicationContext;
    public final NotificationManager notificationManager = new NotificationManager();
    public final Map<String, SharedPreferences> prefs = new HashMap<>();
    public final Set<String> granted = new HashSet<>();
    public final List<Intent> serviceIntents = new ArrayList<>();
    public final List<Intent> foregroundServiceIntents = new ArrayList<>();
    public void grant(String p) { granted.add(p); }
    public void revoke(String p) { granted.remove(p); }
    public int checkSelfPermission(String p) { return granted.contains(p) ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED; }
    public Object getSystemService(String name) {
        if (LOCATION_SERVICE.equals(name)) return nullLocationManager ? null : locationManager;
        if (NOTIFICATION_SERVICE.equals(name)) return notificationManager;
        return null;
    }
    public SharedPreferences getSharedPreferences(String name, int mode) {
        return prefs.computeIfAbsent(name, k -> new SharedPreferences());
    }
    public Context getApplicationContext() { return applicationContext != null ? applicationContext : this; }
    public String getPackageName() { return "dev.gofastr.test"; }
    public PackageManager getPackageManager() { return new PackageManager(); }
    public ComponentName startService(Intent intent) { serviceIntents.add(intent); return new ComponentName(getPackageName(), "BackgroundLocationService"); }
    public ComponentName startForegroundService(Intent intent) { foregroundServiceIntents.add(intent); return new ComponentName(getPackageName(), "BackgroundLocationService"); }
}`,
	"R.java": `package android;
public class R {
    public static class drawable {
        public static final int ic_menu_mylocation = 1;
    }
}`,
	"NotificationChannel.java": `package android.app;
public class NotificationChannel {
    public final String id, name;
    public final int importance;
    public boolean showBadge = true;
    public NotificationChannel(String id, CharSequence name, int importance) {
        this.id = id; this.name = name.toString(); this.importance = importance;
    }
    public int getImportance() { return importance; }
    public void setShowBadge(boolean show) { this.showBadge = show; }
}`,
	"NotificationManager.java": `package android.app;
import java.util.*;
public class NotificationManager {
    public static final int IMPORTANCE_NONE = 0;
    public static final int IMPORTANCE_LOW = 2;
    public boolean enabled = true;
    public NotificationChannel channel;
    public boolean areNotificationsEnabled() { return enabled; }
    public NotificationChannel getNotificationChannel(String id) { return channel; }
    public final List<String> channels = new ArrayList<>();
    public final List<Integer> cancelled = new ArrayList<>();
    public void createNotificationChannel(NotificationChannel ch) { channels.add(ch.id); }
    public void cancel(int id) { cancelled.add(id); }
}`,
	"PendingIntent.java": `package android.app;
import android.content.Context;
import android.content.Intent;
public class PendingIntent {
    public static final int FLAG_IMMUTABLE = 1 << 26;
    public static final int FLAG_UPDATE_CURRENT = 1 << 27;
    public static PendingIntent getActivity(Context ctx, int req, Intent intent, int flags) { return new PendingIntent(); }
}`,
	"Notification.java": `package android.app;
import android.content.Context;
public class Notification {
    public static final int VISIBILITY_PRIVATE = 0;
    public final String title, text;
    public final boolean ongoing;
    Notification(String title, String text, boolean ongoing) {
        this.title = title; this.text = text; this.ongoing = ongoing;
    }
    public static class Builder {
        private String title, text;
        private boolean ongoing;
        public Builder(Context ctx) {}
        public Builder(Context ctx, String channelId) {}
        public Builder setSmallIcon(int icon) { return this; }
        public Builder setContentTitle(CharSequence title) { this.title = title.toString(); return this; }
        public Builder setContentText(CharSequence text) { this.text = text.toString(); return this; }
        public Builder setOngoing(boolean ongoing) { this.ongoing = ongoing; return this; }
        public Builder setVisibility(int vis) { return this; }
        public Builder setContentIntent(PendingIntent pi) { return this; }
        public Notification build() { return new Notification(title, text, ongoing); }
    }
}`,
	"Service.java": `package android.app;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.os.IBinder;
public abstract class Service extends Context {
    public static final int START_NOT_STICKY = 2;
    public static final int STOP_FOREGROUND_REMOVE = 1;
    private Context base;
    public int lastForegroundType;
    public Notification lastNotification;
    public int stopForegroundCalls;
    public int stopSelfCalls;
    public void attachContext(Context base) { this.base = base; }
    @Override public Object getSystemService(String name) { return base != null ? base.getSystemService(name) : super.getSystemService(name); }
    @Override public PackageManager getPackageManager() { return base != null ? base.getPackageManager() : super.getPackageManager(); }
    @Override public String getPackageName() { return base != null ? base.getPackageName() : super.getPackageName(); }
    public void startForeground(int id, Notification n) { lastForegroundType = 0; lastNotification = n; }
    public void startForeground(int id, Notification n, int type) { lastForegroundType = type; lastNotification = n; }
    public void stopForeground(int flags) { stopForegroundCalls++; }
    public void stopSelf() { stopSelfCalls++; }
    public void stopSelf(int startId) { stopSelfCalls++; }
    public abstract IBinder onBind(Intent intent);
    public int onStartCommand(Intent intent, int flags, int startId) { return START_NOT_STICKY; }
    public void onDestroy() {}
}`,
	"Location.java": `package android.location;
public class Location {
    public double latitude, longitude, altitude;
    public float accuracy, verticalAccuracy, speed, bearing;
    public long time;
    public boolean hasAccuracy = true, hasAltitude, hasVerticalAccuracy, hasSpeed, hasBearing;
    public Location(double lat, double lng, float acc, long time) {
        this.latitude = lat; this.longitude = lng; this.accuracy = acc; this.time = time;
    }
    public boolean hasAccuracy() { return hasAccuracy; }
    public double getLatitude() { return latitude; }
    public double getLongitude() { return longitude; }
    public float getAccuracy() { return accuracy; }
    public long getTime() { return time; }
    public boolean hasAltitude() { return hasAltitude; }
    public double getAltitude() { return altitude; }
    public boolean hasVerticalAccuracy() { return hasVerticalAccuracy; }
    public float getVerticalAccuracyMeters() { return verticalAccuracy; }
    public boolean hasSpeed() { return hasSpeed; }
    public float getSpeed() { return speed; }
    public boolean hasBearing() { return hasBearing; }
    public float getBearing() { return bearing; }
}`,
	"LocationListener.java": `package android.location;
import android.os.Bundle;
public interface LocationListener {
    void onLocationChanged(Location location);
    void onStatusChanged(String provider, int status, Bundle extras);
    void onProviderEnabled(String provider);
    void onProviderDisabled(String provider);
}`,
	"LocationManager.java": `package android.location;
import android.os.Looper;
public class LocationManager {
    public static final String GPS_PROVIDER = "gps";
    public static final String NETWORK_PROVIDER = "network";
    public static final String FUSED_PROVIDER = "fused";
    public boolean locationEnabled = true, gpsEnabled, networkEnabled, fusedEnabled;
    public boolean throwSecurityOnRequest;
    public String lastProvider;
    public long lastMinTime;
    public float lastMinDistance;
    public LocationListener activeListener;
    public boolean isLocationEnabled() { return locationEnabled; }
    public boolean hasProvider(String p) { return FUSED_PROVIDER.equals(p) && fusedEnabled; }
    public boolean isProviderEnabled(String p) {
        if (GPS_PROVIDER.equals(p)) return gpsEnabled;
        if (NETWORK_PROVIDER.equals(p)) return networkEnabled;
        if (FUSED_PROVIDER.equals(p)) return fusedEnabled;
        return false;
    }
    public void requestLocationUpdates(String provider, long minTime, float minDistance, LocationListener listener, Looper looper) {
        if (throwSecurityOnRequest) throw new SecurityException("denied");
        this.lastProvider = provider;
        this.lastMinTime = minTime;
        this.lastMinDistance = minDistance;
        this.activeListener = listener;
    }
    public void removeUpdates(LocationListener listener) {
        if (this.activeListener == listener) this.activeListener = null;
    }
}`,
	"JSONObject.java": `package org.json;
import java.util.*;
public class JSONObject {
    private final Map<String, Object> map = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(String raw) {}
    public JSONObject(Map<?, ?> values) {
        if (values != null) {
            for (Map.Entry<?, ?> entry : values.entrySet()) {
                map.put(String.valueOf(entry.getKey()), entry.getValue());
            }
        }
    }
    public Iterator<String> keys() { return map.keySet().iterator(); }
    public boolean has(String key) { return map.containsKey(key); }
    public JSONObject put(String key, Object value) throws JSONException { map.put(key, value); return this; }
    public JSONObject put(String key, boolean value) throws JSONException { map.put(key, value); return this; }
    public JSONObject put(String key, int value) throws JSONException { map.put(key, value); return this; }
    public JSONObject put(String key, long value) throws JSONException { map.put(key, value); return this; }
    public JSONObject put(String key, double value) throws JSONException { map.put(key, value); return this; }
    public Object opt(String key) { return map.get(key); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String def) {
        Object v = map.get(key);
        return v instanceof String ? (String) v : def;
    }
    public int optInt(String key) {
        Object v = map.get(key);
        return v instanceof Number ? ((Number) v).intValue() : 0;
    }
    public long optLong(String key) {
        Object v = map.get(key);
        return v instanceof Number ? ((Number) v).longValue() : 0L;
    }
    public double optDouble(String key, double def) {
        Object v = map.get(key);
        return v instanceof Number ? ((Number) v).doubleValue() : def;
    }
    public boolean optBoolean(String key) { return optBoolean(key, false); }
    public boolean optBoolean(String key, boolean def) {
        Object v = map.get(key);
        return v instanceof Boolean ? (Boolean) v : def;
    }
    public JSONObject optJSONObject(String key) {
        Object v = map.get(key);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONArray optJSONArray(String key) {
        Object v = map.get(key);
        return v instanceof JSONArray ? (JSONArray) v : null;
    }
    @Override public String toString() { return map.toString(); }
}`,
	"JSONArray.java": `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public Object opt(int index) { return index >= 0 && index < items.size() ? items.get(index) : null; }
}`,
	"JSONException.java": `package org.json;
public class JSONException extends Exception {
    public JSONException(String msg) { super(msg); }
}`,
	"AppEventRelay.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
final class AppEventRelay {
    interface Call { JSONObject send(JSONObject request) throws Exception; }
}`,
	"Services.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public final class Services {
    public static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}`,
	"MediaPlaybackService.java": `package dev.gofastr.nativeui;
public final class MediaPlaybackService {
    public static boolean activeOrPending;
    static boolean isActiveOrPending() {
        synchronized (BackgroundLocationService.FOREGROUND_LOCK) {
            return activeOrPending;
        }
    }
    static boolean isActiveOrPendingLocked() {
        return activeOrPending;
    }
}`,
	"GofastrActivity.java": `package dev.gofastr.nativeui;
import android.content.Context;
import android.os.Handler;
import android.os.Looper;
import java.util.*;
import org.json.JSONObject;
public class GofastrActivity extends Context {
    final Handler main = new Handler(Looper.getMainLooper());
    boolean bgEnabled;
    final List<String[]> permissionRequests = new ArrayList<>();
    int lastRequestCode;
    boolean backgroundLocationEnabled() { return bgEnabled; }
    void requestPermissions(String[] permissions, int code) {
        permissionRequests.add(permissions);
        lastRequestCode = code;
    }
    static void put(JSONObject target, String key, Object value) {
        try { target.put(key, value); } catch (Exception e) { throw new IllegalArgumentException(e); }
    }
}`,
}
