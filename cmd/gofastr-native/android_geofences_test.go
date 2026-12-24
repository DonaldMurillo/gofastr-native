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

func TestAndroidGeofencesFlagsAndValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, platform, renderer string
		flags                    []string
		want                     string
	}{
		{"valid android native", "android-emu", "native", []string{"--location", "--location-usage", "Monitor saved regions.", "--android-geofences"}, ""},
		{"missing location usage", "android-emu", "native", []string{"--location", "--android-geofences"}, "nonempty --location-usage"},
		{"blank location usage", "android-emu", "native", []string{"--location", "--location-usage", "   ", "--android-geofences"}, "nonempty --location-usage"},
		{"missing location flag", "android-emu", "native", []string{"--android-geofences"}, "requires --location and nonempty --location-usage"},
		{"usage without location flag", "android-emu", "native", []string{"--location-usage", "Monitor regions.", "--android-geofences"}, "requires --location and nonempty --location-usage"},
		{"ios rejected", "ios-sim", "native", []string{"--location", "--location-usage", "Monitor regions.", "--android-geofences"}, "requires Android and --renderer native"},
		{"webview rejected", "android-emu", "webview", []string{"--location", "--location-usage", "Monitor regions.", "--android-geofences"}, "requires Android and --renderer native"},
		{"desktop rejected", "macos", "native", []string{"--android-geofences"}, "applies only to phone platforms"},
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
	code, _, stderr := runCLI(t, "doctor", "--platform", "android-emu", "--android-geofences")
	if code != 2 || !strings.Contains(stderr, "--android-geofences applies only to build, run, and dev") {
		t.Fatalf("doctor exit %d, stderr %q", code, stderr)
	}
}

func TestAndroidGeofencesManifestActivityAndReportAreOptIn(t *testing.T) {
	t.Parallel()
	plain := nativeApp(t).forAndroid(34)
	plainManifest, err := render("templates/android/AndroidManifest.xml.tmpl", plain)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "default Android manifest", plainManifest)
	for _, forbidden := range []string{"GeofenceReceiver", "ACCESS_FINE_LOCATION", "ACCESS_COARSE_LOCATION", "ACCESS_BACKGROUND_LOCATION"} {
		if bytes.Contains(plainManifest, []byte(forbidden)) {
			t.Errorf("default manifest contains %s", forbidden)
		}
	}
	plainActivity, err := render("templates/android/NativeActivity.java.tmpl", plain)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(plainActivity, []byte("geofencesEnabled() { return false; }")) {
		t.Fatal("default activity does not disable geofences")
	}

	optIn := nativeApp(t).forAndroid(34)
	optIn.Location = true
	optIn.LocationUsage = "Monitor regions for reminders."
	optIn.AndroidGeofences = true
	if err := validateDeviceFeatures(optIn, "android-emu"); err != nil {
		t.Fatal(err)
	}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", optIn)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "geofences Android manifest", manifest)
	for _, required := range []string{
		`android:name="android.permission.ACCESS_COARSE_LOCATION"`,
		`android:name="android.permission.ACCESS_FINE_LOCATION"`,
		`android:name="dev.gofastr.nativeui.GeofenceReceiver" android:exported="false"`,
	} {
		if !bytes.Contains(manifest, []byte(required)) {
			t.Errorf("opt-in manifest missing %s", required)
		}
	}
	if bytes.Contains(manifest, []byte("ACCESS_BACKGROUND_LOCATION")) {
		t.Fatal("opt-in geofences manifest must not declare ACCESS_BACKGROUND_LOCATION")
	}
	activity, err := render("templates/android/NativeActivity.java.tmpl", optIn)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(activity, []byte("geofencesEnabled() { return true; }")) {
		t.Fatal("opt-in activity does not enable geofences")
	}
	report := newReleaseReport(optIn, "android-emu")
	found := false
	for _, f := range report.Features {
		if f == "android-geofences" {
			found = true
		}
	}
	if !found {
		t.Fatal("release report omitted android-geofences")
	}
}

func TestAndroidGeofencesWiring(t *testing.T) {
	t.Parallel()
	activityRaw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(activityRaw)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	for _, want := range []string{
		`boolean geofences = locationEnabled() && geofencesEnabled() && Geofences.available(this);`,
		`Geofences.REGISTER, Geofences.REMOVE, Geofences.LIST, Geofences.OBSERVE`,
	} {
		if !strings.Contains(hello, want) {
			t.Errorf("GofastrActivity discovery missing %q", want)
		}
	}
	if strings.Contains(hello, "Geofences.perform") || strings.Contains(hello, "addProximityAlert") {
		t.Fatal("discovery must not run geofence registration")
	}
	for _, want := range []string{
		`protected boolean geofencesEnabled() { return false; }`,
		`private final ExecutorService geofenceWaits = Executors.newSingleThreadExecutor();`,
		`boolean canObserveGeofences = eventSource && reply.optBoolean("geofenceEvents") && geofences && hasOperation(locationOps, Geofences.OBSERVE);`,
		`services.setGeofenceRelay(geofenceRelay);`,
		`geofenceWaits.shutdown();`,
		`        boolean admittedAction = f==current && actionGeneration==foregroundGeneration;`,
	} {
		if !strings.Contains(activity, want) {
			t.Errorf("GofastrActivity missing %q", want)
		}
	}
}

func TestAndroidGeofencesProviderAndRelay(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidGeofencesFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{
		"AndroidGeofencesFixture.java": string(fixture),
	}
	for _, name := range []string{"Geofences.java", "GeofenceReceiver.java", "AppEventRelay.java", "MotionEventRelay.java", "JSON.java"} {
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(raw)
	}
	for name, stub := range androidGeofenceStubs {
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
		t.Fatalf("compile Android geofences fixture: %v\n%s", err, output)
	}
	for _, scenario := range []string{"operations", "persistence", "resume", "history"} {
		t.Run(scenario, func(t *testing.T) {
			if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.AndroidGeofencesFixture", scenario).CombinedOutput(); err != nil {
				t.Fatalf("Android geofences fixture failed: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidGeofencesServicesDispatchAndConnectDowngrade(t *testing.T) {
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
	runAndroidJavaFixture(t, "GeofencesDispatchAndConnectChecks", `
import java.util.*;
import java.util.function.Consumer;

class GeofencesDispatchAndConnectChecks {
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
        boolean locEnabled, geoEnabled, bgLocEnabled;
        boolean locationEnabled() { return locEnabled; }
        boolean geofencesEnabled() { return geoEnabled; }
        boolean backgroundLocationEnabled() { return bgLocEnabled; }
    }
    static class DeviceLocation {
        int calls;
        void perform(JSONObject req, Consumer<JSONObject> cb) { calls++; cb.accept(JSON.object("status", "completed", "route", "location")); }
    }
    static class BackgroundLocationHarness {
        void perform(JSONObject req, boolean enabled, boolean admitted, Consumer<JSONObject> cb) {
            if (!admitted) { cb.accept(JSON.object("status", "cancelled")); return; }
            if (!enabled) { cb.accept(JSON.object("status", "unsupported")); return; }
            cb.accept(JSON.object("status", "completed", "route", "background-location"));
        }
    }
    static class Geofences {
        static int calls;
        static boolean lastEnabled, lastBackgroundOptIn, lastAdmitted;
        static boolean isGeofenceOperation(JSONObject req) {
            String op = req.optString("operation");
            return "register-geofence".equals(op) || "remove-geofence".equals(op) || "list-geofences".equals(op);
        }
        static JSONObject perform(Host host, JSONObject req, boolean enabled, boolean backgroundOptIn, boolean admitted) {
            calls++; lastEnabled = enabled; lastBackgroundOptIn = backgroundOptIn; lastAdmitted = admitted;
            if (!admitted) return JSON.object("status", "cancelled");
            if (!enabled) return JSON.object("status", "unsupported");
            return JSON.object("status", "completed", "route", "geofences");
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
        final BackgroundLocationHarness backgroundLocation = new BackgroundLocationHarness();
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
        final int level;
        ConnectHarness(int level) { this.level = level; }
        JSONObject command(JSONObject request) throws Exception {
            JSONObject hello = request.getJSONObject("hello");
            if (level == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
            JSONObject caps = hello.getJSONObject("capabilities");
            if (level < 2 && caps.has("lifecycle/v1")) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
            }
            return hello;
        }
`+connect+`
    }

    static void check(boolean cond, String msg) { if (!cond) throw new AssertionError(msg); }

    public static void main(String[] args) throws Exception {
        ServicesHarness svc = new ServicesHarness();
        JSONObject listReq = JSON.object("location", JSON.object("operation", "list-geofences"));
        JSONObject statusReq = JSON.object("location", JSON.object("operation", "status"));

        // Location disabled -> unsupported.
        svc.foreground = true;
        svc.run(listReq, true);
        check("unsupported".equals(svc.finished.optString("status")) && Geofences.calls == 0, "disabled location");

        // Location enabled, geofences disabled -> geofences unsupported, status goes to DeviceLocation.
        svc.host.locEnabled = true;
        svc.run(listReq, true);
        check("unsupported".equals(svc.finished.optString("status")) && Geofences.calls == 1 && !Geofences.lastEnabled, "disabled geofences");
        svc.run(statusReq, false);
        check("completed".equals(svc.finished.optString("status")) && svc.location.calls == 1, "status routes to DeviceLocation");

        // admittedAction && foreground gating.
        svc.host.geoEnabled = true;
        svc.foreground = true;
        svc.run(listReq, false);
        check("cancelled".equals(svc.finished.optString("status")) && !Geofences.lastAdmitted, "unadmitted action must cancel");
        svc.foreground = false;
        svc.run(listReq, true);
        check("cancelled".equals(svc.finished.optString("status")) && !Geofences.lastAdmitted, "background must cancel");
        svc.foreground = true;
        svc.run(listReq, true);
        check("completed".equals(svc.finished.optString("status")) && "geofences".equals(svc.finished.optString("route")) && Geofences.lastAdmitted && !Geofences.lastBackgroundOptIn,
                "admitted foreground action must dispatch to Geofences");
        svc.host.bgLocEnabled = true;
        svc.run(listReq, true);
        check("completed".equals(svc.finished.optString("status")) && Geofences.lastBackgroundOptIn,
                "backgroundLocationEnabled must propagate to Geofences.perform");

        // Legacy hello downgrade strips geofence operations cleanly.
        Map<String,String> caps = new LinkedHashMap<>();
        caps.put("lifecycle/v1", "available");
        caps.put("location/v1", "available");
        Map<String,List<String>> ops = new LinkedHashMap<>();
        ops.put("location/v1", List.of("status", "authorize", "current", "track", "register-geofence", "remove-geofence", "list-geofences", "observe-geofences"));
        ops.put("deviceinfo/v1", List.of("info", "battery", "locale"));

        JSONObject modern = new ConnectHarness(2).connect(caps, ops);
        check(((List<?>) modern.getJSONObject("operations").get("location/v1")).contains("observe-geofences"), "modern keeps geofences");

        JSONObject noLifecycle = new ConnectHarness(1).connect(caps, ops);
        check(List.of("status", "authorize", "current", "track").equals(noLifecycle.getJSONObject("operations").get("location/v1")),
                "lifecycle downgrade must strip geofence operations: " + noLifecycle);

        JSONObject legacyNoOps = new ConnectHarness(0).connect(caps, ops);
        check(!legacyNoOps.has("operations"), "legacy invalid-command downgrade must remove operations");
    }
}
`)
}

func TestAndroidGeofencesHelloEligibilityAndLifecycleWiring(t *testing.T) {
	t.Parallel()
	activityRaw, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	servicesRaw, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(activityRaw)
	services := string(servicesRaw)

	helloEligibility := androidJavaSection(t, activity,
		"                boolean geofences = locationEnabled()",
		"                operations.put(\"deviceinfo/v1\",")
	resumeMaintenance := androidJavaSection(t, activity, "        foreground=true;", "        keepAwake.resume();")
	pauseMaintenance := androidJavaSection(t, activity, "        foreground=false;", "        endForegroundScreen();")
	maintainGeofences := androidJavaSection(t, activity,
		"    private void maintainGeofences()",
		"    @Override public void onConfigurationChanged(")
	relaySetup := androidJavaSection(t, activity,
		"                        Geofences.Relay geofenceRelay = canObserveGeofences",
		"                        events = new AppEventRelay(")
	setRelayMethod := androidJavaSection(t, services,
		"    void setGeofenceRelay(",
		"    boolean supportsFileStreams()")
	resumeAndPause := androidJavaSection(t, services,
		"    void resume(){",
		"    void stopped(){")
	disposeMethod := androidJavaSection(t, services,
		"    void dispose(){",
		"    void activityResult(")

	runAndroidJavaFixture(t, "GeofencesEligibilityAndLifecycleChecks", `
import java.util.*;
import java.util.concurrent.Executor;
import java.util.concurrent.TimeUnit;

class GeofencesEligibilityAndLifecycleChecks {
    static class JSONObject {}
    static class Bundle {}
    static class AppEventRelay {
        interface Call { JSONObject send(JSONObject request) throws Exception; }
        interface GeofenceRelay {
            void start();
            void foreground(boolean resumed);
            void stop();
        }
    }

    static class Geofences {
        static final String REGISTER = "register-geofence";
        static final String REMOVE = "remove-geofence";
        static final String LIST = "list-geofences";
        static final String OBSERVE = "observe-geofences";
        static boolean isAvailable = true;
        static int clearAllCalls, pruneCalls;
        static boolean available(Object ctx) { return isAvailable; }
        static void clearAll(Object ctx) { clearAllCalls++; }
        static void pruneHistory(Object ctx, long now) { pruneCalls++; }

        static class Relay implements AppEventRelay.GeofenceRelay {
            final List<Boolean> foregroundCalls = new ArrayList<>();
            int startCalls, stopCalls;
            Relay(Object ctx, String connection, AppEventRelay.Call call, Executor main, Executor control, Executor waits) {}
            @Override public void start() { startCalls++; }
            @Override public void foreground(boolean resumed) { foregroundCalls.add(resumed); }
            @Override public void stop() { stopCalls++; }
        }
    }

    static class BackgroundLocation {
        static boolean available(Object ctx) { return false; }
        static List<String> operations() { return Collections.emptyList(); }
    }

    static class HelloEligibilityHarness {
        boolean locEnabled, geoEnabled, bgLocEnabled, foreground, leftSinceAction;
        final Executor snapshots = Runnable::run;
        final FakeHandler main = new FakeHandler();
        final Runnable geofenceMaintenance = this::maintainGeofences;
        boolean locationEnabled() { return locEnabled; }
        boolean geofencesEnabled() { return geoEnabled; }
        boolean backgroundLocationEnabled() { return bgLocEnabled; }
        void resume() {
`+resumeMaintenance+`
        }
        void pause() {
`+pauseMaintenance+`
        }
`+maintainGeofences+`
        Map<String, List<String>> buildOperations() {
            Map<String, List<String>> operations = new LinkedHashMap<>();
`+helloEligibility+`
            return operations;
        }
    }

    static class NoOpComponent {
        void resume() {}
        void pause() {}
        void dispose() {}
        void cancel() {}
        void invalidate() {}
        void close() {}
        void dismiss() {}
        void cancel(Executor e) {}
        void release(String id) {}
    }

    static class FakeHandler {
        Runnable delayed;
        void post(Runnable r) {}
        void postDelayed(Runnable r, long delay) {
            check(delayed == null && delay == TimeUnit.HOURS.toMillis(1), "one hourly maintenance callback");
            delayed = r;
        }
        void removeCallbacks(Runnable r) {
            if (delayed == r) delayed = null;
        }
        void runDelayed() {
            Runnable run = delayed;
            delayed = null;
            run.run();
        }
    }

    static class FakeHost {
        final Executor workers = Runnable::run;
        final FakeHandler main = new FakeHandler();
    }

    static class Extensions {
        interface ServiceFactory { void onPause(); void dispose(); }
    }

    static class ServicesLifecycleHarness {
        final FakeHost host = new FakeHost();
        Extensions.ServiceFactory activeExtension;
        void foregroundScreenLost() {}
        final NoOpComponent bookmarks = new NoOpComponent();
        final NoOpComponent pdfPrint = new NoOpComponent();
        final NoOpComponent streamShare = new NoOpComponent();
        final NoOpComponent multiImport = new NoOpComponent();
        final NoOpComponent mediaPicker = new NoOpComponent();
        final NoOpComponent clipboard = new NoOpComponent();
        final NoOpComponent photoLibrary = new NoOpComponent();
        final NoOpComponent bluetoothLE = new NoOpComponent();
        final NoOpComponent nfc = new NoOpComponent();
        final NoOpComponent passkeys = new NoOpComponent();
        final NoOpComponent mediaControls = new NoOpComponent();
        final NoOpComponent documentScan = new NoOpComponent();
        final NoOpComponent speech = new NoOpComponent();
        final NoOpComponent secureStorage = new NoOpComponent();
        final NoOpComponent location = new NoOpComponent();
        final NoOpComponent backgroundLocation = new NoOpComponent();
        final NoOpComponent brightness = new NoOpComponent();
        final NoOpComponent calendar = new NoOpComponent();
        final NoOpComponent contacts = new NoOpComponent();
        final NoOpComponent oauth = new NoOpComponent();
        final NoOpComponent browser = new NoOpComponent();
        final NoOpComponent fileBridge = new NoOpComponent();
        NoOpComponent iap, stream, streamDialog, recordingDialog;
        String streamId;
        Object recorder, result, picked, arActivity, extensionResult, permissionGranted;
        Runnable speechAfterPermission, recordingLimit;
        boolean foreground, disposed;
        AppEventRelay.GeofenceRelay geofenceRelay;
        void stopRecording(boolean keep) {}
        void releaseRecorder() {}
        void releaseCapture() {}
`+setRelayMethod+`
`+resumeAndPause+`
`+disposeMethod+`
    }

    static class RelaySetupHarness {
        final ServicesLifecycleHarness services = new ServicesLifecycleHarness();
        final FakeHandler main = new FakeHandler();
        final Executor snapshots = Runnable::run;
        final Executor geofenceWaits = Runnable::run;
        String connection = "conn-1";
        boolean foreground;
        JSONObject command(JSONObject req) { return new JSONObject(); }
        Geofences.Relay create(boolean canObserveGeofences) {
`+relaySetup+`
            return geofenceRelay;
        }
    }

    static void check(boolean cond, String msg) { if (!cond) throw new AssertionError(msg); }

    public static void main(String[] args) {
        HelloEligibilityHarness hello = new HelloEligibilityHarness();
        List<String> fgOnly = Arrays.asList("status", "authorize", "current", "track");
        List<String> withGeo = Arrays.asList("status", "authorize", "current", "track",
                "register-geofence", "remove-geofence", "list-geofences", "observe-geofences");

        // 1. Both disabled -> no location/v1 ops, startup cleanup runs.
        Geofences.clearAllCalls = 0;
        Geofences.isAvailable = true;
        hello.locEnabled = false;
        hello.geoEnabled = false;
        hello.resume();
        Map<String, List<String>> ops1 = hello.buildOperations();
        check(!ops1.containsKey("location/v1"), "location disabled must omit location/v1");
        check(Geofences.clearAllCalls == 1, "disabled build must call Geofences.clearAll");

        // 2. Location enabled, geofences disabled -> ONLY 4 foreground location ops, startup cleanup runs.
        Geofences.clearAllCalls = 0;
        hello.locEnabled = true;
        hello.geoEnabled = false;
        hello.resume();
        Map<String, List<String>> ops2 = hello.buildOperations();
        check(fgOnly.equals(ops2.get("location/v1")), "geofences=false must advertise ONLY 4 foreground ops: " + ops2);
        check(Geofences.clearAllCalls == 1, "geofences disabled must call Geofences.clearAll");

        // 3. Location disabled, geofences flag true -> no location/v1 ops, startup cleanup runs.
        Geofences.clearAllCalls = 0;
        hello.locEnabled = false;
        hello.geoEnabled = true;
        hello.resume();
        Map<String, List<String>> ops3 = hello.buildOperations();
        check(!ops3.containsKey("location/v1"), "location=false must omit location/v1");
        check(Geofences.clearAllCalls == 1, "location disabled must call Geofences.clearAll");

        // 4. Both enabled, LocationManager unavailable -> ONLY 4 foreground location ops, no clearAll.
        Geofences.clearAllCalls = 0;
        Geofences.isAvailable = false;
        hello.locEnabled = true;
        hello.geoEnabled = true;
        hello.resume();
        Map<String, List<String>> ops4 = hello.buildOperations();
        check(fgOnly.equals(ops4.get("location/v1")), "available=false must advertise ONLY 4 foreground ops: " + ops4);
        check(Geofences.clearAllCalls == 0, "opt-in enabled must not clear stored geofences");
        check(Geofences.pruneCalls == 1 && hello.main.delayed != null, "enabled launch must prune without a subscriber or LocationManager");
        hello.main.runDelayed();
        check(Geofences.pruneCalls == 2 && hello.main.delayed != null, "foreground maintenance must repeat");
        hello.pause();
        check(hello.main.delayed == null, "pause must cancel periodic maintenance");
        hello.resume();
        check(Geofences.pruneCalls == 3 && hello.main.delayed != null, "resume must prune again");
        hello.pause();

        // 5. Both enabled and available -> all 8 ops advertised, no clearAll.
        Geofences.clearAllCalls = 0;
        Geofences.isAvailable = true;
        Map<String, List<String>> ops5 = hello.buildOperations();
        check(withGeo.equals(ops5.get("location/v1")), "geofences=true must advertise all 8 location ops: " + ops5);
        check(Geofences.clearAllCalls == 0, "enabled geofences must not call Geofences.clearAll");

        // 6. GofastrActivity relay creation sets services relay and initializes foreground(foreground).
        RelaySetupHarness setupFg = new RelaySetupHarness();
        setupFg.foreground = true;
        Geofences.Relay rFg = setupFg.create(true);
        check(rFg != null && setupFg.services.geofenceRelay == rFg, "relay must be wired to services");
        check(rFg.foregroundCalls.equals(Collections.singletonList(true)),
                "relay must receive initial foreground(true): " + rFg.foregroundCalls);

        RelaySetupHarness setupBg = new RelaySetupHarness();
        setupBg.foreground = false;
        Geofences.Relay rBg = setupBg.create(true);
        check(rBg != null && rBg.foregroundCalls.equals(Collections.singletonList(false)),
                "relay must receive initial foreground(false): " + rBg.foregroundCalls);

        RelaySetupHarness setupOff = new RelaySetupHarness();
        setupOff.foreground = true;
        check(setupOff.create(false) == null && setupOff.services.geofenceRelay == null,
                "canObserveGeofences=false must not create or attach relay");

        // 7. Services pause / resume / dispose propagate to geofenceRelay.
        ServicesLifecycleHarness svc = setupFg.services;
        svc.pause();
        check(!svc.foreground && rFg.foregroundCalls.equals(Arrays.asList(true, false)),
                "Services.pause must call geofenceRelay.foreground(false): " + rFg.foregroundCalls);
        svc.resume();
        check(svc.foreground && rFg.foregroundCalls.equals(Arrays.asList(true, false, true)),
                "Services.resume must call geofenceRelay.foreground(true): " + rFg.foregroundCalls);
        svc.dispose();
        check(svc.disposed && rFg.stopCalls == 1 && svc.geofenceRelay == null,
                "Services.dispose must call geofenceRelay.stop() and detach it");
        svc.resume();
        check(rFg.foregroundCalls.size() == 3, "resume after dispose must not notify detached relay");
    }
}
`)
}

var androidGeofenceStubs = map[string]string{
	"Manifest.java": `package android;
public final class Manifest {
    public static final class permission {
        public static final String ACCESS_FINE_LOCATION = "android.permission.ACCESS_FINE_LOCATION";
        public static final String ACCESS_COARSE_LOCATION = "android.permission.ACCESS_COARSE_LOCATION";
    }
}`,
	"PackageManager.java": `package android.content.pm;
public class PackageManager {
    public static final int PERMISSION_GRANTED = 0;
    public static final int PERMISSION_DENIED = -1;
}`,
	"Build.java": `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`,
	"Handler.java": `package android.os;
import java.util.ArrayDeque;
public class Handler {
    public final ArrayDeque<Runnable> tasks = new ArrayDeque<>();
    public boolean post(Runnable task) { return tasks.add(task); }
    public void removeCallbacks(Runnable task) { tasks.remove(task); }
    public void drain() { while (!tasks.isEmpty()) tasks.remove().run(); }
}`,
	"Log.java": `package android.util;
public class Log {
    public static void w(String tag, String message, Throwable error) {}
}`,
	"BroadcastReceiver.java": `package android.content;
public abstract class BroadcastReceiver {
    public abstract void onReceive(Context context, Intent intent);
}`,
	"Uri.java": `package android.net;
import java.util.ArrayList;
import java.util.List;
public class Uri {
    private final String scheme, authority;
    private final List<String> segments;
    Uri(String scheme, String authority, List<String> segments) {
        this.scheme = scheme; this.authority = authority; this.segments = segments;
    }
    public String getScheme() { return scheme; }
    public String getAuthority() { return authority; }
    public List<String> getPathSegments() { return segments; }
    public String toString() { return scheme + "://" + authority + "/" + String.join("/", segments); }
    public static class Builder {
        private String scheme, authority;
        private final List<String> segments = new ArrayList<>();
        public Builder scheme(String s) { scheme = s; return this; }
        public Builder authority(String a) { authority = a; return this; }
        public Builder appendPath(String p) { segments.add(p); return this; }
        public Uri build() { return new Uri(scheme, authority, new ArrayList<>(segments)); }
    }
}`,
	"Intent.java": `package android.content;
import android.net.Uri;
import java.util.HashMap;
import java.util.Map;
public class Intent {
    public static final String ACTION_BOOT_COMPLETED = "android.intent.action.BOOT_COMPLETED";
    public static final String ACTION_MY_PACKAGE_REPLACED = "android.intent.action.MY_PACKAGE_REPLACED";
    public Class<?> componentClass;
    public String pkg, action;
    public Uri data;
    private final Map<String, Object> extras = new HashMap<>();
    public Intent(String action) { this.action = action; }
    public Intent(Context ctx, Class<?> cls) { this.componentClass = cls; }
    public Intent setPackage(String pkg) { this.pkg = pkg; return this; }
    public Intent setAction(String action) { this.action = action; return this; }
    public Intent setData(Uri data) { this.data = data; return this; }
    public Intent putExtra(String key, String value) { extras.put(key, value); return this; }
    public Intent putExtra(String key, boolean value) { extras.put(key, value); return this; }
    public String getAction() { return action; }
    public Uri getData() { return data; }
    public boolean hasExtra(String key) { return extras.containsKey(key); }
    public String getStringExtra(String key) { Object v = extras.get(key); return v instanceof String ? (String) v : null; }
    public boolean getBooleanExtra(String key, boolean def) { Object v = extras.get(key); return v instanceof Boolean ? (Boolean) v : def; }
}`,
	"PendingIntent.java": `package android.app;
import android.content.Context;
import android.content.Intent;
import java.util.HashMap;
import java.util.Map;
public class PendingIntent {
    public static final int FLAG_UPDATE_CURRENT = 0x08000000;
    public static final int FLAG_NO_CREATE = 0x20000000;
    public static final int FLAG_MUTABLE = 0x02000000;
    public final Intent intent;
    public final int flags;
    public boolean cancelled;
    PendingIntent(Intent intent, int flags) { this.intent = intent; this.flags = flags; }
    public static PendingIntent getBroadcast(Context ctx, int requestCode, Intent intent, int flags) {
        String key = (intent.action == null ? "" : intent.action) + "|" + (intent.data == null ? "" : intent.data.toString());
        if ((flags & FLAG_NO_CREATE) != 0) {
            PendingIntent existing = ctx.pendingIntents.get(key);
            return existing == null || existing.cancelled ? null : existing;
        }
        PendingIntent existing = ctx.pendingIntents.get(key);
        if (existing != null && !existing.cancelled && existing.flags == flags) return existing;
        PendingIntent pi = new PendingIntent(intent, flags);
        ctx.pendingIntents.put(key, pi);
        return pi;
    }
    public void cancel() { cancelled = true; }
}`,
	"SharedPreferences.java": `package android.content;
import java.util.HashMap;
import java.util.Map;
public interface SharedPreferences {
    String getString(String key, String defValue);
    boolean getBoolean(String key, boolean defValue);
    Editor edit();
    interface Editor {
        Editor putString(String key, String value);
        Editor putBoolean(String key, boolean value);
        Editor remove(String key);
        boolean commit();
    }
}`,
	"LocationManager.java": `package android.location;
import android.app.PendingIntent;
import java.util.ArrayList;
import java.util.List;
public class LocationManager {
    public static final String GPS_PROVIDER = "gps";
    public static final String NETWORK_PROVIDER = "network";
    public static final String KEY_PROXIMITY_ENTERING = "entering";
    public static class Alert {
        public final double lat, lon;
        public final float radius;
        public final long expiration;
        public final PendingIntent pending;
        Alert(double lat, double lon, float radius, long expiration, PendingIntent pending) {
            this.lat = lat; this.lon = lon; this.radius = radius; this.expiration = expiration; this.pending = pending;
        }
    }
    public boolean locationEnabled = true;
    public boolean throwSecurityOnAdd, throwSecurityOnRemove;
    public int enabledChecks, addCalls, removals;
    public Alert lastAlert;
    public final List<Alert> alerts = new ArrayList<>();
    public boolean isLocationEnabled() { enabledChecks++; return locationEnabled; }
    public boolean isProviderEnabled(String provider) { enabledChecks++; return locationEnabled; }
    public void addProximityAlert(double lat, double lon, float radius, long expiration, PendingIntent intent) {
        if (throwSecurityOnAdd) throw new SecurityException("denied");
        addCalls++;
        Alert a = new Alert(lat, lon, radius, expiration, intent);
        lastAlert = a;
        alerts.removeIf(old -> old.pending == intent && old.lat == lat && old.lon == lon && old.radius == radius);
        alerts.add(a);
    }
    public void removeProximityAlert(PendingIntent intent) {
        if (throwSecurityOnRemove) throw new SecurityException("denied");
        removals++;
        alerts.removeIf(alert -> alert.pending == intent);
    }
}`,
	"Context.java": `package android.content;
import android.Manifest;
import android.app.PendingIntent;
import android.content.pm.PackageManager;
import android.location.LocationManager;
import java.util.HashMap;
import java.util.Map;
public class Context {
    public static final String LOCATION_SERVICE = "location";
    public static final int MODE_PRIVATE = 0;
    public LocationManager locationManager;
    public boolean fineGranted, coarseGranted, backgroundGranted;
    public boolean failPrefsCommit;
    public int failedCommitsRemaining, successfulCommits;
    public int permissionChecks, serviceLookups;
    public final Map<String, PendingIntent> pendingIntents = new HashMap<>();
    private final Map<String, MemPrefs> prefs = new HashMap<>();
    public String getPackageName() { return "dev.gofastr.geofencetest"; }
    public Object getSystemService(String name) {
        serviceLookups++;
        return LOCATION_SERVICE.equals(name) ? locationManager : null;
    }
    public int checkSelfPermission(String permission) {
        permissionChecks++;
        if (Manifest.permission.ACCESS_FINE_LOCATION.equals(permission)) {
            return fineGranted ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED;
        }
        if (Manifest.permission.ACCESS_COARSE_LOCATION.equals(permission)) {
            return coarseGranted ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED;
        }
        if ("android.permission.ACCESS_BACKGROUND_LOCATION".equals(permission)) {
            return backgroundGranted ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED;
        }
        return PackageManager.PERMISSION_DENIED;
    }
    public SharedPreferences getSharedPreferences(String name, int mode) {
        return prefs.computeIfAbsent(name, k -> new MemPrefs());
    }
    public boolean hasPref(String name, String key) {
        MemPrefs p = prefs.get(name);
        return p != null && p.map.containsKey(key);
    }
    public Object diskPref(String name, String key) {
        MemPrefs p = prefs.get(name);
        return p == null ? null : p.disk.get(key);
    }
    final class MemPrefs implements SharedPreferences {
        final Map<String, Object> map = new HashMap<>();
        final Map<String, Object> disk = new HashMap<>();
        public String getString(String key, String def) { Object v = map.get(key); return v instanceof String ? (String) v : def; }
        public boolean getBoolean(String key, boolean def) { Object v = map.get(key); return v instanceof Boolean ? (Boolean) v : def; }
        public Editor edit() {
            return new Editor() {
                final Map<String, Object> staged = new HashMap<>();
                final java.util.Set<String> removed = new java.util.HashSet<>();
                public Editor putString(String k, String v) {
                    if (v == null) return remove(k);
                    removed.remove(k); staged.put(k, v); return this;
                }
                public Editor putBoolean(String k, boolean v) { removed.remove(k); staged.put(k, v); return this; }
                public Editor remove(String k) { staged.remove(k); removed.add(k); return this; }
                public boolean commit() {
                    for (String k : removed) map.remove(k);
                    map.putAll(staged);
                    if (failPrefsCommit) return false;
                    if (failedCommitsRemaining > 0) {
                        failedCommitsRemaining--;
                        return false;
                    }
                    disk.clear();
                    disk.putAll(map);
                    successfulCommits++;
                    return true;
                }
            };
        }
    }
}`,
	"JSONObject.java": `package org.json;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(String source) {
        Object parsed = MiniJson.parse(source);
        if (!(parsed instanceof JSONObject)) throw new IllegalArgumentException("Not a JSON object");
        fields.putAll(((JSONObject) parsed).fields);
    }
    public JSONObject(Map<String, ?> map) { if (map != null) fields.putAll(map); }
    public JSONObject put(String key, Object value) { fields.put(key, value); return this; }
    public boolean has(String key) { return fields.containsKey(key); }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    public JSONObject optJSONObject(String key) { Object v = fields.get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
    public JSONArray optJSONArray(String key) { Object v = fields.get(key); return v instanceof JSONArray ? (JSONArray) v : null; }
    public String optString(String key) { Object v = fields.get(key); return v == null ? "" : String.valueOf(v); }
    public boolean optBoolean(String key) { return optBoolean(key, false); }
    public boolean optBoolean(String key, boolean def) { Object v = fields.get(key); return v instanceof Boolean ? (Boolean) v : def; }
    public int optInt(String key) { Object v = fields.get(key); return v instanceof Number ? ((Number) v).intValue() : 0; }
    public long optLong(String key) { return optLong(key, 0L); }
    public long optLong(String key, long def) { Object v = fields.get(key); return v instanceof Number ? ((Number) v).longValue() : def; }
    public double optDouble(String key) { return optDouble(key, Double.NaN); }
    public double optDouble(String key, double def) { Object v = fields.get(key); return v instanceof Number ? ((Number) v).doubleValue() : def; }
    public String toString() { return MiniJson.stringify(this); }
}`,
	"JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(String source) {
        Object parsed = MiniJson.parse(source);
        if (!(parsed instanceof JSONArray)) throw new IllegalArgumentException("Not a JSON array");
        items.addAll(((JSONArray) parsed).items);
    }
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public JSONObject optJSONObject(int index) {
        if (index < 0 || index >= items.size()) return null;
        Object v = items.get(index);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public String toString() { return MiniJson.stringify(this); }
}`,
	"MiniJson.java": `package org.json;
import java.util.Map;
final class MiniJson {
    private final String s;
    private int i;
    private MiniJson(String s) { this.s = s; }
    static Object parse(String s) { return new MiniJson(s).value(); }
    static String stringify(Object v) {
        if (v == null) return "null";
        if (v instanceof Boolean || v instanceof Number) return String.valueOf(v);
        if (v instanceof String) {
            String str = (String) v;
            StringBuilder b = new StringBuilder("\"");
            for (int k = 0; k < str.length(); k++) {
                char c = str.charAt(k);
                if (c == '"' || c == '\\') b.append('\\').append(c);
                else b.append(c);
            }
            return b.append('"').toString();
        }
        if (v instanceof JSONObject) {
            StringBuilder b = new StringBuilder("{");
            boolean first = true;
            for (Map.Entry<String, Object> e : ((JSONObject) v).fields.entrySet()) {
                if (!first) b.append(',');
                first = false;
                b.append(stringify(e.getKey())).append(':').append(stringify(e.getValue()));
            }
            return b.append('}').toString();
        }
        if (v instanceof JSONArray) {
            StringBuilder b = new StringBuilder("[");
            boolean first = true;
            for (Object item : ((JSONArray) v).items) {
                if (!first) b.append(',');
                first = false;
                b.append(stringify(item));
            }
            return b.append(']').toString();
        }
        return stringify(String.valueOf(v));
    }
    private void ws() { while (i < s.length() && Character.isWhitespace(s.charAt(i))) i++; }
    private Object value() {
        ws();
        char c = s.charAt(i);
        if (c == '{') return obj();
        if (c == '[') return arr();
        if (c == '"') return str();
        if (s.startsWith("true", i)) { i += 4; return Boolean.TRUE; }
        if (s.startsWith("false", i)) { i += 5; return Boolean.FALSE; }
        if (s.startsWith("null", i)) { i += 4; return null; }
        int start = i;
        while (i < s.length() && "0123456789.-+eE".indexOf(s.charAt(i)) >= 0) i++;
        String num = s.substring(start, i);
        if (num.indexOf('.') >= 0 || num.indexOf('e') >= 0 || num.indexOf('E') >= 0) return Double.parseDouble(num);
        return Long.parseLong(num);
    }
    private JSONObject obj() {
        JSONObject o = new JSONObject();
        i++; ws();
        if (s.charAt(i) == '}') { i++; return o; }
        for (;;) {
            ws(); String k = str(); ws(); i++; // ':'
            o.put(k, value()); ws();
            char c = s.charAt(i++);
            if (c == '}') return o;
        }
    }
    private JSONArray arr() {
        JSONArray a = new JSONArray();
        i++; ws();
        if (s.charAt(i) == ']') { i++; return a; }
        for (;;) {
            a.put(value()); ws();
            char c = s.charAt(i++);
            if (c == ']') return a;
        }
    }
    private String str() {
        i++; StringBuilder b = new StringBuilder();
        while (s.charAt(i) != '"') {
            char c = s.charAt(i++);
            if (c == '\\') c = s.charAt(i++);
            b.append(c);
        }
        i++;
        return b.toString();
    }
}`,
}
