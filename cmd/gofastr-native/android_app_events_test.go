package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidAppEventWiring(t *testing.T) {
	t.Parallel()
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(source)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	for _, declaration := range []string{
		`"deviceinfo", "lifecycle"`,
		`if(networkStatusEnabled())caps.put("network/v1", "available");`,
		`if (networkStatusEnabled()) operations.put("network/v1", Arrays.asList("status", "observe"));`,
		`operations.put("deviceinfo/v1", ThermalStatus.available(this)`,
		`? Arrays.asList("info", "battery", "locale", "observe-battery", "observe-locale", "thermal", "observe-thermal")`,
		`: Arrays.asList("info", "battery", "locale", "observe-battery", "observe-locale"));`,
	} {
		if !strings.Contains(hello, declaration) {
			t.Errorf("missing event capability declaration %s", declaration)
		}
	}
	if strings.Contains(hello, "NetworkStatus.") || strings.Contains(hello, "DeviceInfo.") ||
		strings.Contains(hello, "DeviceLocale.") || strings.Count(hello, "ThermalStatus.") != 1 ||
		strings.Contains(hello, "MotionSensors.observe") {
		t.Fatal("capability discovery ran an observation provider")
	}
	for _, wiring := range []string{
		`eventWaits = Executors.newFixedThreadPool(4);`,
		`motionWaits = Executors.newSingleThreadExecutor();`,
		`hasCompass = hasOperation(motion, MotionSensors.COMPASS);`,
		`hasBarometer = hasOperation(motion, MotionSensors.BAROMETER);`,
		`hasSteps = stepsEnabled() && hasOperation(motion, MotionSensors.STEPS);`,
		`new MotionEventRelay(connection, this::command, main::post, snapshots, motionWaits,`,
		`hasCompass ? sample -> MotionSensors.observeCompass(this, main, sample) : null`,
		`hasBarometer ? sample -> MotionSensors.observeBarometer(this, main, sample) : null`,
		`hasSteps ? sample -> MotionSensors.observeSteps(this, main, sample, this::requestStepPermission) : null`,
		`events.motionVisibility(foreground && focused);`,
		`eventSource = reply.optBoolean("appEvents");`,
		`canObserveNetwork = eventSource && networkStatusEnabled() && hasOperation(network, "observe");`,
		`canObserveBattery = eventSource && hasOperation(deviceInfo, "observe-battery");`,
		`canObserveThermal = eventSource && reply.optBoolean("thermalEvents") && hasOperation(deviceInfo, "observe-thermal");`,
		`canObserveLocale = eventSource && hasOperation(deviceInfo, "observe-locale");`,
		`events.visibility(appVisible);`,
		`events.visibility(true);`,
		`events.visibility(false);`,
		`canObserveNetwork ? changed -> NetworkStatus.observe(this, main, changed) : null`,
		`canObserveBattery ? changed -> DeviceInfo.observeBattery(this, changed) : null`,
		`canObserveThermal ? changed -> ThermalStatus.observe(this, changed) : null`,
		`canObserveLocale ? deviceLocale::observe : null`,
	} {
		if !strings.Contains(activity, wiring) {
			t.Errorf("missing lifecycle wiring %s", wiring)
		}
	}
	configuration := androidJavaSection(t, activity, "public void onConfigurationChanged(", "private void systemBars()")
	if !strings.Contains(configuration, "deviceLocale.configurationChanged();") {
		t.Fatal("the activity must forward configuration changes to the locale observer")
	}
	pause := androidJavaSection(t, activity, "protected void onPause()", "protected void onSaveInstanceState")
	resume := androidJavaSection(t, activity, "protected void onResume()", "public void onWindowFocusChanged")
	if !strings.Contains(pause, "events.motionVisibility(false);") ||
		!strings.Contains(resume, "events.motionVisibility(hasWindowFocus());") {
		t.Fatal("motion observation must pause and resume with the focused activity")
	}
	destroy := androidJavaSection(t, activity, "protected void onDestroy()", "JSONObject command(JSONObject request)")
	if !strings.Contains(destroy, "motionWaits.shutdown();") {
		t.Fatal("activity destroy must shut down the motion wait executor")
	}
	stopLocal := strings.Index(destroy, "events.close()")
	closeGo := strings.Index(destroy, `"events-close"`)
	release := strings.Index(destroy, "BackendRuntime.release")
	if stopLocal < 0 || closeGo <= stopLocal || release <= closeGo {
		t.Fatal("activity destroy must revoke its observer and close its Go event source before releasing the backend")
	}
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(services), `? ThermalStatus.snapshot(host, snapshot)`) {
		t.Fatal("native services must dispatch thermal reads")
	}
	deviceInfo := androidJavaSection(t, string(services), `else if(request.has("deviceInfo")) {`, `else if(request.has("share"))`)
	for _, routing := range []string{
		`String operation = snapshot.optString("operation");`,
		`finish("thermal".equals(operation) ? ThermalStatus.snapshot(host, snapshot)`,
		`: "locale".equals(operation) ? DeviceLocale.read(host, snapshot)`,
		`: DeviceInfo.snapshot(host, snapshot));`,
	} {
		if !strings.Contains(deviceInfo, routing) {
			t.Errorf("native services must route device info reads by operation: missing %s", routing)
		}
	}
}

// The JVM hello fixtures compile the same activity negotiation code.
// The passkey fixture provides the real Passkeys class.
const androidConnectPeers = `
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; static final String STEPS = "steps"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class Grids { static final String CAPABILITY = "grid/v1"; }
    static class VideoPlayer { static final String CAPABILITY = "video/v1"; static final String PICTURE_IN_PICTURE = "picture-in-picture"; }
    static class RichText { static final String CAPABILITY = "rich-text/v1"; }
    static class PhotoLibrary { static final String CAPABILITY = "photos/v1"; static final String LIBRARY = "library"; static final String PICK_MEDIA = "pick-media"; }
    static class NfcReader { static final String CAPABILITY = "nfc/v1"; static final String WRITE_NDEF = "write-ndef"; }
    static class AudioObserver { static final String CAPABILITY = "audio/v1"; static final String SELECT_ROUTE = "select-route"; }
    static class BackgroundLocation {
        static final String AUTHORIZE = "authorize-background";
        static final String START = "start-background";
        static final String STOP = "stop-background";
        static final String OBSERVE = "observe-background";
    }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class BluetoothLE {
        static final String CAPABILITY = "bluetooth-le/v1";
        static final String GATT_CAPABILITY = "bluetooth-le-gatt/v1";
        static final String SCAN = "scan";
        static final String CONNECT = "connect";
    }
`

const androidConnectCapabilities = androidConnectPeers + `
    static class Passkeys { static final String CAPABILITY = "passkeys/v1"; }
`

func TestAndroidAppEventHelloWithOlderBindings(t *testing.T) {
	t.Parallel()
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "AppEventHelloChecks", `
import java.util.*;

class AppEventHelloChecks {
`+androidConnectCapabilities+`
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

    final int level;
    int calls;
    AppEventHelloChecks(int level) { this.level = level; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (level == 0 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (level < 2 && caps.has("lifecycle/v1")) return invalid("lifecycle/v1");
        if (level < 3 && caps.has("background-jobs/v1")) return invalid("background-jobs/v1");
        if (level < 4 && caps.has(MotionSensors.CAPABILITY)) return invalid(MotionSensors.CAPABILITY);
        if (level < 5 && caps.has("table/v1")) return invalid("table/v1");
        return hello;
    }

    static JSONObject invalid(String capability) {
        return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"" + capability + "\""));
    }

    void verify(int attempts, boolean lifecycle, boolean namedJobs, boolean motion, boolean table, List<String> operations) throws Exception {
        JSONObject accepted = connect(Map.of("lifecycle/v1", "available", "background-jobs/v1", "unavailable",
                MotionSensors.CAPABILITY, "available", "table/v1", "available"),
                Map.of("deviceinfo/v1", List.of("info", "battery", "observe-battery", "thermal", "observe-thermal"),
                MotionSensors.CAPABILITY, List.of("accelerometer")));
        JSONObject caps = accepted.getJSONObject("capabilities");
        JSONObject ops = accepted.optJSONObject("operations");
        if (calls != attempts || caps.has("lifecycle/v1") != lifecycle || caps.has("background-jobs/v1") != namedJobs ||
                caps.has(MotionSensors.CAPABILITY) != motion || caps.has("table/v1") != table || (ops != null && ops.has(MotionSensors.CAPABILITY)) != motion ||
                !Objects.equals(ops == null ? null : ops.get("deviceinfo/v1"), operations)) throw new AssertionError(accepted);
    }

    public static void main(String[] args) throws Exception {
        List<String> full = List.of("info", "battery", "observe-battery", "thermal", "observe-thermal");
        new AppEventHelloChecks(5).verify(1, true, true, true, true, full);
        new AppEventHelloChecks(4).verify(2, true, true, true, false, full);
        new AppEventHelloChecks(3).verify(3, true, true, false, false, full);
        new AppEventHelloChecks(2).verify(4, true, false, false, false, full);
        new AppEventHelloChecks(1).verify(3, false, false, false, false, List.of("info", "battery"));
        new AppEventHelloChecks(0).verify(2, false, false, false, false, null);
    }
    `+connect+"\n}")
}

func TestAndroidAppEventRelayWithFakeConnectivityManager(t *testing.T) {
	t.Parallel()
	runAndroidAppEventChecks(t, "AppEventChecks", []string{"NetworkStatus.java"}, map[string]string{
		"Context.java": `package android.content;
public class Context {
    public static final String CONNECTIVITY_SERVICE = "connectivity";
    private final Object manager;
    public Context(Object manager) { this.manager = manager; }
    public Object getSystemService(String name) { return manager; }
}`,
		"ConnectivityManager.java": `package android.net;
public class ConnectivityManager {
    public static class NetworkCallback {
        public void onAvailable(Network n) {}
        public void onCapabilitiesChanged(Network n, NetworkCapabilities caps) {}
        public void onLost(Network n) {}
    }
    public Network active = new Network();
    public NetworkCapabilities caps = new NetworkCapabilities();
    public NetworkCallback callback;
    public int registrations, removals;
    public Network getActiveNetwork() { return active; }
    public NetworkCapabilities getNetworkCapabilities(Network n) { return caps; }
    public void registerDefaultNetworkCallback(NetworkCallback next) {
        if (callback != null) throw new AssertionError("duplicate provider registration");
        callback = next; registrations++;
    }
    public void unregisterNetworkCallback(NetworkCallback old) {
        if (callback != old) throw new AssertionError("removed wrong callback");
        callback = null; removals++;
        old.onAvailable(new Network());
    }
}`,
		"Network.java": `package android.net; public class Network {}`,
		"NetworkCapabilities.java": `package android.net;
public class NetworkCapabilities {
    public static final int TRANSPORT_WIFI=1, TRANSPORT_CELLULAR=2, TRANSPORT_ETHERNET=3, TRANSPORT_VPN=4;
    public static final int NET_CAPABILITY_NOT_METERED=1, NET_CAPABILITY_VALIDATED=2;
    public int transport = TRANSPORT_WIFI;
    public boolean validated = true;
    public boolean hasTransport(int value) { return transport == value; }
    public boolean hasCapability(int value) { return value == NET_CAPABILITY_VALIDATED && validated; }
}`,
		"AppEventChecks.java": androidAppEventChecks,
	})
}

func runAndroidAppEventChecks(t *testing.T, class string, rendererSources []string, sources map[string]string) {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	dir := t.TempDir()
	for _, name := range append(rendererSources, "AppEventRelay.java", "MotionEventRelay.java") {
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sources[name] = string(raw)
	}
	stubs := map[string]string{
		"Handler.java": `package android.os;
import java.util.ArrayDeque;
public class Handler {
    public final ArrayDeque<Runnable> tasks = new ArrayDeque<>();
    public final ArrayDeque<Runnable> delayed = new ArrayDeque<>();
    public boolean post(Runnable task) { return tasks.add(task); }
    public boolean postDelayed(Runnable task, long millis) {
        if (millis <= 0) throw new AssertionError("expected a positive delay");
        return delayed.add(task);
    }
    public void removeCallbacks(Runnable task) { tasks.remove(task); delayed.remove(task); }
    public void drain() { while (!tasks.isEmpty()) tasks.remove().run(); }
}`,
		"Log.java": `package android.util;
public class Log {
    public static void w(String tag, String message, Throwable error) { throw new AssertionError(message, error); }
}`,
		"JSONObject.java": `package org.json;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    public static final Object NULL = new Object();
    private final Map<String,Object> fields = new LinkedHashMap<>();
    public void put(String key, Object value) { fields.put(key, value); }
    public int length() { return fields.size(); }
    public boolean has(String key) { return fields.containsKey(key); }
    public Object opt(String key) { return fields.get(key); }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    public JSONObject optJSONObject(String key) { return (JSONObject) fields.get(key); }
    public JSONObject getJSONObject(String key) { return optJSONObject(key); }
    public String optString(String key) { return (String) fields.get(key); }
    public String getString(String key) { return optString(key); }
    public boolean optBoolean(String key) { return Boolean.TRUE.equals(fields.get(key)); }
    public long optLong(String key) { Object v = fields.get(key); return v instanceof Number ? ((Number) v).longValue() : 0L; }
    public double optDouble(String key) { return ((Number) fields.get(key)).doubleValue(); }
    public boolean equals(Object other) { return other instanceof JSONObject && fields.equals(((JSONObject)other).fields); }
    public String toString() { return fields.toString(); }
}`,
		"JSON.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public class JSON {
    public static JSONObject object(Object... fields) {
        JSONObject result = new JSONObject();
        for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
        return result;
    }
}`,
	}
	for name, source := range stubs {
		sources[name] = source
	}
	args := []string{"--release", "11", "-d", dir}
	for name, source := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android app event checks: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui."+class).CombinedOutput(); err != nil {
		t.Fatalf("Android app event checks: %v\n%s", err, output)
	}
}

const androidAppEventChecks = `
package dev.gofastr.nativeui;
import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Handler;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONObject;

public class AppEventChecks {
    final Handler main = new Handler();
    final ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
    final ConnectivityManager manager = new ConnectivityManager();
    final Context context = new Context(manager);
    final List<String> phases = new ArrayList<>();
    final List<JSONObject> changes = new ArrayList<>();
    long generation = 1;
    boolean wanted;
    int interestCalls;
    final AppEventRelay relay = new AppEventRelay("connection", this::call, main::post, control::add, waits::add,
            change -> NetworkStatus.observe(context, main, change), null, null, null, null);

    JSONObject call(JSONObject request) {
        check("connection".equals(request.optString("connection")), "owner connection");
        switch (request.optString("kind")) {
            case "lifecycle":
                phases.add(request.optString("lifecycle"));
                return JSON.object();
            case "network-interest":
                interestCalls++;
                return JSON.object("networkWatch", JSON.object("generation", generation, "active", wanted));
            case "network-change":
                check(request.optLong("eventGeneration") == generation, "current lease");
                changes.add(request.optJSONObject("networkChange"));
                return JSON.object();
            default:
                throw new AssertionError(request);
        }
    }
    static void check(boolean condition, String description) {
        if (!condition) throw new AssertionError(description);
    }
    void control() { while (!control.isEmpty()) control.remove().run(); }
    void demand(boolean active) {
        wanted = active;
        generation++;
        waits.remove().run();
        main.drain();
        control();
    }
    void run() throws Exception {
        JSONObject snapshot = NetworkStatus.perform(context, JSON.object("operation", "status")).optJSONObject("network");
        check(manager.registrations == 0 && snapshot.optBoolean("validated"), "snapshot performs one read");
        relay.visibility(true);
        check(waits.isEmpty(), "wait for foreground admission");
        control();
        main.drain();
        demand(false);
        check(phases.equals(List.of("foreground")) && manager.registrations == 0, "no observer without demand");
        demand(true);
        check(manager.registrations == 1 && changes.equals(List.of(snapshot)), "one registration and initial snapshot");

        ConnectivityManager.NetworkCallback first = manager.callback;
        manager.caps.transport = NetworkCapabilities.TRANSPORT_CELLULAR;
        manager.caps.validated = false;
        first.onCapabilitiesChanged(manager.active, manager.caps);
        main.drain();
        control();
        check(changes.size() == 2 && "cellular".equals(changes.get(1).optString("transport")) &&
              !changes.get(1).optBoolean("validated"), "change reads active default");
        Network before = manager.active;
        manager.active = null;
        first.onLost(before);
        main.drain();
        control();
        check(changes.size() == 3 && "none".equals(changes.get(2).optString("transport")), "loss clears default network");

        demand(false);
        first.onAvailable(before);
        main.drain();
        control();
        check(manager.callback == null && manager.removals == 1 && changes.size() == 3, "cancel fences late callbacks");
        demand(true);
        check(manager.registrations == 2 && changes.size() == 4, "new demand starts new observer");
        manager.callback.onAvailable(before);
        main.drain();
        relay.visibility(false);
        check(manager.callback == null && manager.removals == 2, "background unregisters immediately");
        control();
        check(changes.size() == 4, "queued status cannot overtake background");
        int beforeBackground = interestCalls;
        waits.remove().run();
        main.drain();
        check(waits.isEmpty() && interestCalls == beforeBackground, "background discards queued polls");

        relay.visibility(true);
        control();
        main.drain();
        demand(true);
        check(phases.equals(List.of("foreground", "background", "foreground")) && manager.registrations == 3, "resume restores observation");
        int beforeClose = changes.size();
        manager.callback.onAvailable(before);
        main.drain();
        waits.remove().run();
        relay.close();
        main.drain();
        control();
        check(changes.size() == beforeClose && manager.removals == 3 && waits.isEmpty(), "destroy discards queued provider and demand callbacks");
        relay.visibility(true);
        check(control.isEmpty(), "closed owner cannot restart");
    }
    public static void main(String[] args) throws Exception { new AppEventChecks().run(); }
}
`
