package main

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAndroidAppEventWiring(t *testing.T) {
	t.Parallel()
	activity, services := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	assertContainsAll(t, "hello", hello,
		`"deviceinfo", "lifecycle"`, `if(networkStatusEnabled() || localNetworkEnabled())caps.put("network/v1", "available");`,
		`if (networkStatusEnabled()) Collections.addAll(networkOperations, "status", "observe");`, `if (localNetworkEnabled()) networkOperations.add("request-local-access");`,
		`operations.put("deviceinfo/v1", ThermalStatus.available(this)`,
		`? Arrays.asList("info", "battery", "locale", "observe-battery", "observe-locale", "thermal", "observe-thermal")`,
		`: Arrays.asList("info", "battery", "locale", "observe-battery", "observe-locale"));`)
	if strings.Contains(hello, "NetworkStatus.") || strings.Contains(hello, "DeviceInfo.") ||
		strings.Contains(hello, "DeviceLocale.") || strings.Count(hello, "ThermalStatus.") != 1 ||
		strings.Contains(hello, "MotionSensors.observe") {
		t.Fatal("capability discovery ran an observation provider")
	}
	assertContainsAll(t, "GofastrActivity.java", activity,
		`eventWaits = Executors.newFixedThreadPool(4);`, `motionWaits = Executors.newSingleThreadExecutor();`,
		`hasCompass = hasOperation(motion, MotionSensors.COMPASS);`, `hasBarometer = hasOperation(motion, MotionSensors.BAROMETER);`,
		`hasSteps = stepsEnabled() && hasOperation(motion, MotionSensors.STEPS);`,
		`new MotionEventRelay(connection, this::command, main::post, snapshots, motionWaits,`,
		`hasCompass ? sample -> MotionSensors.observeCompass(this, main, sample) : null`,
		`hasBarometer ? sample -> MotionSensors.observeBarometer(this, main, sample) : null`,
		`hasSteps ? sample -> MotionSensors.observeSteps(this, main, sample, this::requestStepPermission) : null`,
		`events.motionVisibility(foreground && focused);`, `eventSource = reply.optBoolean("appEvents");`,
		`canObserveNetwork = eventSource && networkStatusEnabled() && hasOperation(network, "observe");`,
		`canObserveBattery = eventSource && hasOperation(deviceInfo, "observe-battery");`,
		`canObserveThermal = eventSource && reply.optBoolean("thermalEvents") && hasOperation(deviceInfo, "observe-thermal");`,
		`canObserveLocale = eventSource && hasOperation(deviceInfo, "observe-locale");`,
		`events.visibility(appVisible);`, `events.visibility(true);`, `events.visibility(false);`,
		`canObserveNetwork ? changed -> NetworkStatus.observe(this, main, changed) : null`,
		`canObserveBattery ? changed -> DeviceInfo.observeBattery(this, changed) : null`,
		`canObserveThermal ? changed -> ThermalStatus.observe(this, changed) : null`, `canObserveLocale ? deviceLocale::observe : null`)
	assertContainsAll(t, "onConfigurationChanged", androidJavaSection(t, activity, "public void onConfigurationChanged(", "private void systemBars()"), "deviceLocale.configurationChanged();")
	assertContainsAll(t, "onPause", androidJavaSection(t, activity, "protected void onPause()", "protected void onSaveInstanceState"), "events.motionVisibility(false);")
	assertContainsAll(t, "onResume", androidJavaSection(t, activity, "protected void onResume()", "public void onWindowFocusChanged"), "events.motionVisibility(hasWindowFocus());")
	destroy := androidJavaSection(t, activity, "protected void onDestroy()", "JSONObject command(JSONObject request)")
	assertContainsAll(t, "onDestroy", destroy, "motionWaits.shutdown();")
	stopLocal, closeGo, release := strings.Index(destroy, "events.close()"), strings.Index(destroy, `"events-close"`), strings.Index(destroy, "BackendRuntime.release")
	if stopLocal < 0 || closeGo <= stopLocal || release <= closeGo {
		t.Fatal("onDestroy must revoke observer and close Go event source before releasing backend")
	}
	assertContainsAll(t, "Services.java", services, `? ThermalStatus.snapshot(host, snapshot)`)
	assertContainsAll(t, "Services.java deviceInfo", androidJavaSection(t, services, `else if(request.has("deviceInfo")) {`, `else if(request.has("share"))`),
		`String operation = snapshot.optString("operation");`, `finish("thermal".equals(operation) ? ThermalStatus.snapshot(host, snapshot)`,
		`: "locale".equals(operation) ? DeviceLocale.read(host, snapshot)`, `: DeviceInfo.snapshot(host, snapshot));`)
}

func TestAndroidAppEventHelloWithOlderBindings(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "AppEventHelloChecks", "", `
    void verify(int att, boolean life, boolean jobs, boolean mot, boolean tbl, List<String> ops) throws Exception {
        JSONObject acc = connect(Map.of("lifecycle/v1", "available", "background-jobs/v1", "unavailable", MotionSensors.CAPABILITY, "available", "table/v1", "available"),
            Map.of("deviceinfo/v1", List.of("info", "battery", "observe-battery", "thermal", "observe-thermal"), MotionSensors.CAPABILITY, List.of("accelerometer")));
        JSONObject c = acc.getJSONObject("capabilities"), o = acc.optJSONObject("operations");
        check(calls == att && c.has("lifecycle/v1") == life && c.has("background-jobs/v1") == jobs && c.has(MotionSensors.CAPABILITY) == mot
            && c.has("table/v1") == tbl && (o != null && o.has(MotionSensors.CAPABILITY)) == mot && Objects.equals(o == null ? null : o.get("deviceinfo/v1"), ops), "" + acc);
    }
    public static void main(String[] args) throws Exception {
        List<String> full = List.of("info", "battery", "observe-battery", "thermal", "observe-thermal");
        new AppEventHelloChecks().verify(1, true, true, true, true, full);
        new AppEventHelloChecks().rc("table/v1").verify(2, true, true, true, false, full);
        new AppEventHelloChecks().rc(MotionSensors.CAPABILITY, "table/v1").verify(3, true, true, false, false, full);
        new AppEventHelloChecks().rc("background-jobs/v1", MotionSensors.CAPABILITY, "table/v1").verify(4, true, false, false, false, full);
        new AppEventHelloChecks().rc("lifecycle/v1", "background-jobs/v1", MotionSensors.CAPABILITY, "table/v1").verify(3, false, false, false, false, List.of("info", "battery"));
        new AppEventHelloChecks().ro().rc("lifecycle/v1", "background-jobs/v1", MotionSensors.CAPABILITY, "table/v1").verify(2, false, false, false, false, null);
    }`)
}

func TestAndroidAppEventRelayWithFakeConnectivityManager(t *testing.T) {
	t.Parallel()
	runAndroidAppEventChecks(t, "AppEventChecks", []string{"NetworkStatus.java"}, map[string]string{
		"Context.java": `package android.content; public class Context { public static final String CONNECTIVITY_SERVICE = "connectivity"; private final Object m; public Context(Object m) { this.m = m; } public Object getSystemService(String n) { return m; } }`,
		"Network.java": `package android.net; public class Network {}`,
		"NetworkCapabilities.java": `package android.net;
public class NetworkCapabilities {
    public static final int TRANSPORT_WIFI=1, TRANSPORT_CELLULAR=2, TRANSPORT_ETHERNET=3, TRANSPORT_VPN=4, NET_CAPABILITY_NOT_METERED=1, NET_CAPABILITY_VALIDATED=2;
    public int transport = TRANSPORT_WIFI; public boolean validated = true;
    public boolean hasTransport(int v) { return transport == v; } public boolean hasCapability(int v) { return v == NET_CAPABILITY_VALIDATED && validated; }
}`,
		"ConnectivityManager.java": `package android.net;
public class ConnectivityManager {
    public static class NetworkCallback { public void onAvailable(Network n){} public void onCapabilitiesChanged(Network n, NetworkCapabilities c){} public void onLost(Network n){} }
    public Network active = new Network(); public NetworkCapabilities caps = new NetworkCapabilities(); public NetworkCallback callback; public int registrations, removals;
    public Network getActiveNetwork() { return active; } public NetworkCapabilities getNetworkCapabilities(Network n) { return caps; }
    public void registerDefaultNetworkCallback(NetworkCallback next) { if (callback != null) throw new AssertionError("dup"); callback = next; registrations++; }
    public void unregisterNetworkCallback(NetworkCallback old) { if (callback != old) throw new AssertionError("wrong"); callback = null; removals++; old.onAvailable(new Network()); }
}`,
		"AppEventChecks.java": `package dev.gofastr.nativeui;
import android.content.Context; import android.net.*; import android.os.Handler; import java.util.*; import org.json.JSONObject;
public class AppEventChecks {
    final Handler main = new Handler(); final ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
    final ConnectivityManager manager = new ConnectivityManager(); final Context context = new Context(manager);
    final List<String> phases = new ArrayList<>(); final List<JSONObject> changes = new ArrayList<>();
    long generation = 1; boolean wanted; int interestCalls;
    final AppEventRelay relay = new AppEventRelay("connection", this::call, main::post, control::add, waits::add, c -> NetworkStatus.observe(context, main, c), null, null, null, null);
    JSONObject call(JSONObject req) {
        check("connection".equals(req.optString("connection")), "owner");
        switch (req.optString("kind")) {
            case "lifecycle": phases.add(req.optString("lifecycle")); return JSON.object();
            case "network-interest": interestCalls++; return JSON.object("networkWatch", JSON.object("generation", generation, "active", wanted));
            case "network-change": check(req.optLong("eventGeneration") == generation, "lease"); changes.add(req.optJSONObject("networkChange")); return JSON.object();
            default: throw new AssertionError(req);
        }
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    void control() { while (!control.isEmpty()) control.remove().run(); }
    void demand(boolean a) { wanted = a; generation++; waits.remove().run(); main.drain(); control(); }
    public static void main(String[] args) throws Exception {
        AppEventChecks s = new AppEventChecks();
        JSONObject snap = NetworkStatus.perform(s.context, JSON.object("operation", "status")).optJSONObject("network");
        check(s.manager.registrations == 0 && snap.optBoolean("validated"), "snap");
        s.relay.visibility(true); check(s.waits.isEmpty(), "wait fg"); s.control(); s.main.drain(); s.demand(false);
        check(s.phases.equals(List.of("foreground")) && s.manager.registrations == 0, "no demand");
        s.demand(true); check(s.manager.registrations == 1 && s.changes.equals(List.of(snap)), "init");
        ConnectivityManager.NetworkCallback first = s.manager.callback; s.manager.caps.transport = NetworkCapabilities.TRANSPORT_CELLULAR; s.manager.caps.validated = false;
        first.onCapabilitiesChanged(s.manager.active, s.manager.caps); s.main.drain(); s.control();
        check(s.changes.size() == 2 && "cellular".equals(s.changes.get(1).optString("transport")) && !s.changes.get(1).optBoolean("validated"), "cell");
        Network before = s.manager.active; s.manager.active = null; first.onLost(before); s.main.drain(); s.control();
        check(s.changes.size() == 3 && "none".equals(s.changes.get(2).optString("transport")), "lost");
        s.demand(false); first.onAvailable(before); s.main.drain(); s.control();
        check(s.manager.callback == null && s.manager.removals == 1 && s.changes.size() == 3, "fence");
        s.demand(true); check(s.manager.registrations == 2 && s.changes.size() == 4, "resub");
        s.manager.callback.onAvailable(before); s.main.drain(); s.relay.visibility(false);
        check(s.manager.callback == null && s.manager.removals == 2, "bg unreg"); s.control(); check(s.changes.size() == 4, "bg order");
        int bi = s.interestCalls; s.waits.remove().run(); s.main.drain(); check(s.waits.isEmpty() && s.interestCalls == bi, "bg poll");
        s.relay.visibility(true); s.control(); s.main.drain(); s.demand(true);
        check(s.phases.equals(List.of("foreground", "background", "foreground")) && s.manager.registrations == 3, "resume");
        int bc = s.changes.size(); s.manager.callback.onAvailable(before); s.main.drain(); s.waits.remove().run();
        s.relay.close(); s.main.drain(); s.control();
        check(s.changes.size() == bc && s.manager.removals == 3 && s.waits.isEmpty(), "close");
        s.relay.visibility(true); check(s.control.isEmpty(), "closed");
    }
}`,
	})
}

func TestAndroidMotionEventRelayWithFakeSensorManager(t *testing.T) {
	runAndroidAppEventChecks(t, "MotionEventChecks", []string{"MotionSensors.java"}, androidFiles(
		androidStubs("r", "os"),
		map[string]string{
			"PackageManager.java": `package android.content.pm; public class PackageManager { public static final int PERMISSION_GRANTED = 0, PERMISSION_DENIED = -1; }`,
			"Context.java": `package android.content;
import android.content.pm.PackageManager;
public class Context {
    public static final String SENSOR_SERVICE = "sensor"; private final Object m;
    public int activityRecognitionPermission = PackageManager.PERMISSION_DENIED, permissionChecks;
    public Context(Object m) { this.m = m; } public Object getSystemService(String n) { return m; }
    public int checkSelfPermission(String p) { permissionChecks++; return android.Manifest.permission.ACTIVITY_RECOGNITION.equals(p) ? activityRecognitionPermission : PackageManager.PERMISSION_DENIED; }
}`,
			"Sensor.java":              `package android.hardware; public class Sensor { public static final int TYPE_ACCELEROMETER=1, TYPE_MAGNETIC_FIELD=2, TYPE_GYROSCOPE=4, TYPE_PRESSURE=6, TYPE_STEP_COUNTER=19; }`,
			"SensorEvent.java":         `package android.hardware; public class SensorEvent { public final Sensor sensor; public final long timestamp; public final float[] values; public SensorEvent(Sensor s, long ts, float... v) { sensor=s; timestamp=ts; values=v; } }`,
			"SensorEventListener.java": `package android.hardware; public interface SensorEventListener { void onSensorChanged(SensorEvent e); void onAccuracyChanged(Sensor s, int a); }`,
			"SensorManager.java": `package android.hardware;
import android.os.Handler; import java.util.*;
public class SensorManager {
    private static final float G = 9.80665f;
    public final Map<Integer,Sensor> sensors = new HashMap<>(); public final Map<Sensor,List<SensorEventListener>> listeners = new HashMap<>();
    public Sensor failRegistration; public int registrations, removals;
    public Sensor getDefaultSensor(int t) { return sensors.get(t); }
    public int listenerCount() { int n = 0; for (var l : listeners.values()) n += l.size(); return n; }
    public SensorEventListener singleListener(Sensor s) { var l = listeners.get(s); if (l == null || l.size() != 1) throw new AssertionError("expected 1 listener: " + l); return l.get(0); }
    public boolean registerListener(SensorEventListener l, Sensor s, int p, Handler h) {
        if (p != 50_000 || h == null) throw new AssertionError("sampling");
        if (s == failRegistration) return false;
        var list = listeners.computeIfAbsent(s, k -> new ArrayList<>());
        if (list.contains(l)) throw new AssertionError("dup"); list.add(l); registrations++; return true;
    }
    public void unregisterListener(SensorEventListener l, Sensor s) {
        var list = listeners.get(s); if (list == null || !list.remove(l)) throw new AssertionError("wrong");
        if (list.isEmpty()) listeners.remove(s); removals++; l.onSensorChanged(new SensorEvent(s, 1, 1, 2, 3));
    }
    public static boolean getRotationMatrix(float[] R, float[] I, float[] g, float[] m) {
        float ax=g[0], ay=g[1], az=g[2], na=ax*ax+ay*ay+az*az; if (na < 0.01f*G*G) return false;
        float ex=m[0], ey=m[1], ez=m[2], hx=ey*az-ez*ay, hy=ez*ax-ex*az, hz=ex*ay-ey*ax, nh=(float)Math.sqrt(hx*hx+hy*hy+hz*hz);
        if (nh < 0.1f) return false; float ih=1f/nh, ia=1f/(float)Math.sqrt(na); hx*=ih; hy*=ih; hz*=ih; ax*=ia; ay*=ia; az*=ia;
        R[0]=hx; R[1]=hy; R[2]=hz; R[3]=ay*hz-az*hy; R[4]=az*hx-ax*hz; R[5]=ax*hy-ay*hx; R[6]=ax; R[7]=ay; R[8]=az; return true;
    }
    public static float[] getOrientation(float[] R, float[] v) { v[0]=(float)Math.atan2(R[1],R[4]); v[1]=(float)Math.asin(-R[7]); v[2]=(float)Math.atan2(-R[6],R[8]); return v; }
}`,
			"MotionEventChecks.java": androidMotionEventChecks,
		},
	))
}

const androidMotionEventChecks = `package dev.gofastr.nativeui;
import android.content.Context; import android.content.pm.PackageManager; import android.hardware.*; import android.os.*; import java.util.*; import java.util.function.Consumer; import org.json.JSONObject;
public class MotionEventChecks {
    final Handler main = new Handler(); final ArrayDeque<Runnable> control = new ArrayDeque<>(), motionWaits = new ArrayDeque<>(), networkWaits = new ArrayDeque<>();
    final SensorManager manager = new SensorManager(); final Context context = new Context(manager);
    final Sensor accel = new Sensor(), gyro = new Sensor(), mag = new Sensor(), baro = new Sensor(), stepCounter = new Sensor();
    final List<String> phases = new ArrayList<>(); final List<JSONObject> changes = new ArrayList<>(); final ArrayDeque<Consumer<Boolean>> permReqs = new ArrayDeque<>();
    long cursor = 1, aL, gL, cL, bL, sL; boolean expired, legacyWatch, netReg;
    final MotionEventRelay motion = new MotionEventRelay("owner", this::call, main::post, control::add, motionWaits::add,
        s -> MotionSensors.observe(context, main, Sensor.TYPE_ACCELEROMETER, s), s -> MotionSensors.observe(context, main, Sensor.TYPE_GYROSCOPE, s),
        s -> MotionSensors.observeCompass(context, main, s), s -> MotionSensors.observeBarometer(context, main, s), s -> MotionSensors.observeSteps(context, main, s, permReqs::add));
    final AppEventRelay relay = new AppEventRelay("owner", this::call, main::post, control::add, networkWaits::add, s -> { netReg = true; return () -> netReg = false; }, null, null, null, motion);
    JSONObject call(JSONObject req) {
        check("owner".equals(req.optString("connection")), "owner");
        switch (req.optString("kind")) {
            case "lifecycle": phases.add(req.optString("lifecycle")); return JSON.object();
            case "network-interest": return JSON.object("networkWatch", JSON.object("generation", 2L, "active", true));
            case "motion-interest":
                if (expired) return JSON.object("error", JSON.object("code", "expired"));
                return legacyWatch ? JSON.object("motionWatch", JSON.object("generation", cursor, "accelerometer", aL, "gyroscope", gL))
                    : JSON.object("motionWatch", JSON.object("generation", cursor, "accelerometer", aL, "gyroscope", gL, "compass", cL, "barometer", bL, "steps", sL));
            case "motion-sample": changes.add(req); return JSON.object();
            default: throw new AssertionError(req);
        }
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    static void checkClose(double got, double want, double tol, String m) { if (!Double.isFinite(got) || Math.abs(got - want) > tol) throw new AssertionError(m + ": " + got + " vs " + want); }
    void deliver() { while (!control.isEmpty()) control.remove().run(); }
    void demand(long a, long g, long c, long b) { demand(a, g, c, b, 0); }
    void demand(long a, long g, long c, long b, long s) { aL=a; gL=g; cL=c; bL=b; sL=s; cursor++; check(motionWaits.size() == 1, "1 wait"); motionWaits.remove().run(); main.drain(); }
    void run() {
        check(MotionSensors.available(new Context(null)).isEmpty() && MotionSensors.available(context).isEmpty(), "empty");
        manager.sensors.put(Sensor.TYPE_MAGNETIC_FIELD, mag); check(MotionSensors.available(context).isEmpty(), "mag only");
        manager.sensors.clear(); manager.sensors.put(Sensor.TYPE_PRESSURE, baro); check(MotionSensors.available(context).equals(List.of("barometer")), "baro");
        manager.sensors.clear(); manager.sensors.put(Sensor.TYPE_GYROSCOPE, gyro); check(MotionSensors.available(context).equals(List.of("gyroscope")), "gyro");
        manager.sensors.clear(); manager.sensors.put(Sensor.TYPE_ACCELEROMETER, accel); check(MotionSensors.available(context).equals(List.of("accelerometer")), "accel");
        manager.sensors.put(Sensor.TYPE_MAGNETIC_FIELD, mag); check(MotionSensors.available(context).equals(List.of("accelerometer", "compass")), "compass");
        manager.sensors.put(Sensor.TYPE_PRESSURE, baro); check(MotionSensors.available(context).equals(List.of("accelerometer", "compass", "barometer")), "c+b");
        manager.sensors.put(Sensor.TYPE_GYROSCOPE, gyro); check(MotionSensors.available(context).equals(List.of("accelerometer", "gyroscope", "compass", "barometer")) && manager.registrations == 0, "all");
        relay.motionVisibility(true); relay.visibility(true); check(motionWaits.isEmpty(), "fg wait"); deliver(); main.drain();
        demand(0, 0, 0, 0); check(manager.listeners.isEmpty(), "no demand");
        demand(5, 0, 0, 0); SensorEventListener a = manager.singleListener(accel); check(manager.listenerCount() == 1, "accel only");
        demand(5, 6, 0, 0); SensorEventListener g = manager.singleListener(gyro); check(manager.singleListener(accel) == a && manager.registrations == 2, "keep accel");
        a.onSensorChanged(new SensorEvent(gyro, 1, 1, 2, 3)); a.onSensorChanged(new SensorEvent(accel, 1, Float.NaN, 2, 3)); g.onSensorChanged(new SensorEvent(gyro, 0, 1, 2, 3));
        check(control.isEmpty(), "bad");
        long ns = 9_007_199_254_740_993L; a.onSensorChanged(new SensorEvent(accel, ns, 0, 2, 3)); deliver();
        a.onSensorChanged(new SensorEvent(accel, ns + 1_000_000L, -1, 2, 3)); deliver(); check(changes.size() == 1, "throttle");
        for (int i = 1; i <= 3; i++) a.onSensorChanged(new SensorEvent(accel, ns + i * 50_000_000L, i, 2, 3));
        a.onSensorChanged(new SensorEvent(accel, ns, -1, 2, 3)); SensorEvent rot = new SensorEvent(gyro, ns, -0.5f, 2, 3); g.onSensorChanged(rot); rot.values[0] = 9;
        check(control.size() == 2, "2 queued"); deliver();
        JSONObject ac = changes.get(1), gy = changes.get(2);
        check(changes.size() == 3 && ac.optLong("eventGeneration") == 5 && ac.optJSONObject("acceleration").optDouble("x") == 3 && ac.optJSONObject("acceleration").optLong("timestampNanos") == ns + 150_000_000L
            && gy.optLong("eventGeneration") == 6 && gy.optJSONObject("angularVelocity").optDouble("x") == -0.5 && gy.optJSONObject("angularVelocity").optLong("timestampNanos") == ns, "samples");
        a.onSensorChanged(new SensorEvent(accel, ns + 200_000_000L, 1, 2, 3)); demand(0, 6, 0, 0); a.onSensorChanged(new SensorEvent(accel, ns + 101, 1, 2, 3)); deliver();
        check(manager.removals == 1 && manager.singleListener(gyro) == g && changes.size() == 3, "unsub accel");
        g.onSensorChanged(new SensorEvent(gyro, ns + 50_000_000L, 1, 2, 3)); relay.visibility(false); check(manager.listeners.isEmpty() && manager.removals == 2, "bg");
        deliver(); motionWaits.remove().run(); main.drain(); check(changes.size() == 3 && motionWaits.isEmpty(), "bg drop");
        relay.visibility(true); deliver(); main.drain(); demand(0, 9, 0, 0);
        check(phases.equals(List.of("foreground", "background", "foreground")) && manager.registrations == 3, "resume");
        g.onSensorChanged(new SensorEvent(gyro, ns + 101, 1, 2, 3)); check(control.isEmpty(), "old");
        manager.singleListener(gyro).onSensorChanged(new SensorEvent(gyro, ns + 102, 1, 2, 3)); expired = true; demand(0, 0, 0, 0); deliver();
        check(motionWaits.isEmpty() && manager.listeners.isEmpty() && manager.removals == 3 && changes.size() == 3, "expired");
        expired = false; relay.visibility(false); relay.visibility(true); deliver(); main.drain(); demand(13, 14, 0, 0);
        manager.singleListener(accel).onSensorChanged(new SensorEvent(accel, ns + 103, 1, 2, 3)); relay.close(); deliver(); motionWaits.remove().run(); main.drain();
        check(manager.listeners.isEmpty() && manager.removals == 5 && changes.size() == 3 && motionWaits.isEmpty(), "close");
    }
    void compassAndBarometer() {
        check(MotionSensors.normalizeDegrees(0.0) == 0.0 && Double.doubleToRawLongBits(MotionSensors.normalizeDegrees(-0.0)) == 0L
            && MotionSensors.normalizeDegrees(360.0) == 0.0 && MotionSensors.normalizeDegrees(-1e-17) == 0.0
            && Double.isNaN(MotionSensors.normalizeDegrees(Double.NaN)) && Double.isNaN(MotionSensors.normalizeDegrees(Double.POSITIVE_INFINITY)), "norm");
        checkClose(MotionSensors.normalizeDegrees(-90.0), 270.0, 1e-9, "-90"); checkClose(MotionSensors.normalizeDegrees(-180.0), 180.0, 1e-9, "-180");
        manager.sensors.put(Sensor.TYPE_ACCELEROMETER, accel); manager.sensors.put(Sensor.TYPE_MAGNETIC_FIELD, mag); manager.sensors.put(Sensor.TYPE_PRESSURE, baro);
        manager.failRegistration = mag; boolean threw = false; try { MotionSensors.observeCompass(context, main, s -> {}); } catch (IllegalStateException e) { threw = true; } manager.failRegistration = null;
        check(threw && manager.listeners.isEmpty() && manager.registrations == 1 && manager.removals == 1, "rollback");
        relay.motionVisibility(true); relay.visibility(true); deliver(); main.drain();
        legacyWatch = true; demand(2, 0, 3, 4); check(manager.listenerCount() == 1 && manager.listeners.containsKey(accel), "legacy"); legacyWatch = false;
        demand(2, 0, 7, 8); check(manager.listeners.get(accel).size() == 2 && manager.listeners.get(mag).size() == 1 && manager.listeners.get(baro).size() == 1, "all3");
        SensorEventListener comp = manager.singleListener(mag), pres = manager.singleListener(baro);
        demand(0, 0, 7, 8); check(manager.singleListener(accel) == comp && manager.singleListener(mag) == comp && manager.singleListener(baro) == pres, "keep c+b");
        long ns = 5_000_000_000L; comp.onSensorChanged(new SensorEvent(accel, ns, 0f, 0f, 9.81f));
        comp.onSensorChanged(new SensorEvent(baro, ns + 1, 0f, 30f, -40f)); comp.onSensorChanged(new SensorEvent(mag, 0, 0f, 30f, -40f));
        comp.onSensorChanged(new SensorEvent(mag, ns + 1, Float.NaN, 30f, -40f)); comp.onSensorChanged(new SensorEvent(mag, ns + 1, 1f, 2f));
        comp.onSensorChanged(new SensorEvent(mag, ns + 1_000_000L, 0f, 0f, -40f)); comp.onSensorChanged(new SensorEvent(accel, ns + 2_000_000L, 0f, 0f, 0f));
        comp.onSensorChanged(new SensorEvent(mag, ns + 3_000_000L, 0f, 30f, -40f)); check(control.isEmpty(), "bad compass");
        comp.onSensorChanged(new SensorEvent(accel, ns + 10_000_000L, 0f, 0f, 9.81f)); deliver();
        check(changes.size() == 1 && changes.get(0).optLong("eventGeneration") == 7 && changes.get(0).optJSONObject("heading").optLong("timestampNanos") == ns + 10_000_000L, "north");
        checkClose(changes.get(0).optJSONObject("heading").optDouble("degrees"), 0.0, 1e-4, "north deg");
        comp.onSensorChanged(new SensorEvent(mag, ns + 20_000_000L, -30f, 0f, -40f)); deliver(); check(changes.size() == 1, "c throttle");
        comp.onSensorChanged(new SensorEvent(mag, ns + 60_000_000L, -30f, 0f, -40f)); deliver(); checkClose(changes.get(1).optJSONObject("heading").optDouble("degrees"), 90.0, 1e-4, "east");
        comp.onSensorChanged(new SensorEvent(mag, ns + 110_000_000L, 0f, -30f, -40f)); SensorEvent we = new SensorEvent(mag, ns + 160_000_000L, 30f, 0f, -40f); comp.onSensorChanged(we); we.values[0] = -30f;
        check(control.size() == 1, "1c"); deliver(); check(changes.size() == 3 && changes.get(2).optJSONObject("heading").optLong("timestampNanos") == ns + 160_000_000L, "west");
        checkClose(changes.get(2).optJSONObject("heading").optDouble("degrees"), 270.0, 1e-4, "west deg");
        for (SensorEvent bad : new SensorEvent[]{new SensorEvent(accel, ns, 1013.25f), new SensorEvent(baro, 0, 1013.25f), new SensorEvent(baro, ns, Float.NaN),
            new SensorEvent(baro, ns, Float.POSITIVE_INFINITY), new SensorEvent(baro, ns, 0f), new SensorEvent(baro, ns, -1013.25f), new SensorEvent(baro, ns)}) pres.onSensorChanged(bad);
        check(control.isEmpty(), "bad baro");
        SensorEvent be = new SensorEvent(baro, ns, 1013.25f); pres.onSensorChanged(be); be.values[0] = 900f; deliver();
        check(changes.size() == 4 && changes.get(3).optLong("eventGeneration") == 8, "b1"); checkClose(changes.get(3).optJSONObject("pressure").optDouble("hectopascals"), 1013.25, 1e-3, "hPa1");
        pres.onSensorChanged(new SensorEvent(baro, ns + 10_000_000L, 1012f)); deliver(); check(changes.size() == 4, "b throttle");
        pres.onSensorChanged(new SensorEvent(baro, ns + 50_000_000L, 1011.5f)); pres.onSensorChanged(new SensorEvent(baro, ns + 100_000_000L, 1010.25f));
        check(control.size() == 1, "1b"); deliver(); checkClose(changes.get(4).optJSONObject("pressure").optDouble("hectopascals"), 1010.25, 1e-3, "hPa2");
        comp.onSensorChanged(new SensorEvent(mag, ns + 220_000_000L, 0f, 30f, -40f)); int rb = manager.removals; demand(0, 0, 0, 8); deliver();
        check(manager.removals == rb + 2 && manager.listenerCount() == 1 && manager.singleListener(baro) == pres && changes.size() == 5, "unsub c");
        demand(0, 0, 11, 8); check(manager.listenerCount() == 3, "3"); manager.singleListener(baro).onSensorChanged(new SensorEvent(baro, ns + 200_000_000L, 1009f));
        relay.motionVisibility(false); deliver(); check(manager.listeners.isEmpty() && changes.size() == 5, "pause");
        relay.motionVisibility(true); motionWaits.remove().run(); main.drain(); demand(0, 0, 12, 13); check(manager.listenerCount() == 3, "resume");
        relay.visibility(false); check(manager.listeners.isEmpty(), "stop"); motionWaits.remove().run(); main.drain();
        relay.visibility(true); deliver(); main.drain(); demand(0, 0, 14, 15); check(manager.listenerCount() == 3, "fg");
        relay.close(); check(manager.listeners.isEmpty(), "close");
    }
    void pauseAndResume() {
        manager.sensors.put(Sensor.TYPE_ACCELEROMETER, accel); manager.sensors.put(Sensor.TYPE_GYROSCOPE, gyro);
        relay.visibility(true); deliver(); main.drain(); check(networkWaits.size() == 1 && motionWaits.isEmpty(), "unfocused");
        relay.motionVisibility(true); demand(2, 3, 0, 0); check(networkWaits.size() == 1 && manager.listenerCount() == 2, "indep");
        networkWaits.remove().run(); main.drain(); check(netReg, "net");
        SensorEventListener old = manager.singleListener(accel); old.onSensorChanged(new SensorEvent(accel, 1, 1, 2, 3));
        relay.motionVisibility(false); check(manager.listeners.isEmpty() && manager.removals == 2 && netReg, "pause keeps net");
        deliver(); check(changes.isEmpty(), "dropped");
        relay.motionVisibility(true); motionWaits.remove().run(); main.drain(); demand(2, 3, 0, 0);
        check(manager.listenerCount() == 2 && manager.singleListener(accel) != old, "new listener");
        old.onSensorChanged(new SensorEvent(accel, 50_000_001, 1, 2, 3)); deliver(); check(changes.isEmpty(), "stale");
        relay.close(); check(!netReg && manager.listeners.isEmpty(), "close");
    }
    void stepCounter() {
        Build.VERSION.SDK_INT = 34; context.activityRecognitionPermission = PackageManager.PERMISSION_DENIED; context.permissionChecks = 0;
        check(MotionSensors.available(context, true).isEmpty(), "no hw"); manager.sensors.put(Sensor.TYPE_STEP_COUNTER, stepCounter);
        check(MotionSensors.available(context).isEmpty() && MotionSensors.available(context, false).isEmpty() && MotionSensors.available(context, true).equals(List.of("steps")) && context.permissionChecks == 0 && manager.registrations == 0, "disc");
        Build.VERSION.SDK_INT = 28; check(!MotionSensors.requiresStepPermission() && MotionSensors.hasStepPermission(context), "api28");
        List<JSONObject> s28 = new ArrayList<>(); Runnable stop28 = MotionSensors.observeSteps(context, main, s28::add, permReqs::add);
        check(permReqs.isEmpty() && manager.listenerCount() == 1, "api28 reg");
        SensorEventListener l28 = manager.singleListener(stepCounter); l28.onSensorChanged(new SensorEvent(stepCounter, 1_000_000_000L, 200f)); l28.onSensorChanged(new SensorEvent(stepCounter, 1_100_000_000L, 207f));
        check(s28.size() == 2 && s28.get(0).optLong("steps") == 0L && s28.get(1).optLong("steps") == 7L, "delta"); stop28.run(); check(manager.listeners.isEmpty(), "stop28");
        Build.VERSION.SDK_INT = 29; check(MotionSensors.requiresStepPermission() && !MotionSensors.hasStepPermission(context), "api29");
        boolean denied = false; try { MotionSensors.observeSteps(context, main, s -> {}); } catch (SecurityException e) { denied = true; } check(denied && manager.listeners.isEmpty(), "direct denied");
        Runnable cbg = MotionSensors.observeSteps(context, main, s -> {}, permReqs::add); check(permReqs.size() == 1 && manager.listeners.isEmpty(), "prompt");
        cbg.run(); context.activityRecognitionPermission = PackageManager.PERMISSION_GRANTED; permReqs.remove().accept(true); check(manager.listeners.isEmpty(), "cancel before grant");
        context.activityRecognitionPermission = PackageManager.PERMISSION_DENIED;
        Runnable sd = MotionSensors.observeSteps(context, main, s -> {}, permReqs::add); permReqs.remove().accept(false); check(manager.listeners.isEmpty(), "denied"); sd.run();
        Build.VERSION.SDK_INT = 34; manager.sensors.put(Sensor.TYPE_ACCELEROMETER, accel); relay.motionVisibility(true); relay.visibility(true); deliver(); main.drain();
        legacyWatch = true; demand(2, 0, 0, 0, 5); check(permReqs.isEmpty() && !manager.listeners.containsKey(stepCounter) && manager.listeners.containsKey(accel), "legacy"); legacyWatch = false;
        demand(2, 0, 0, 0, 5); check(permReqs.size() == 1 && !manager.listeners.containsKey(stepCounter), "prompt34");
        context.activityRecognitionPermission = PackageManager.PERMISSION_GRANTED; permReqs.remove().accept(true);
        SensorEventListener sl = manager.singleListener(stepCounter); check(manager.listenerCount() == 2, "reg34");
        long ns = 9_007_199_254_740_993L;
        for (SensorEvent bad : new SensorEvent[]{new SensorEvent(accel, ns, 100f), new SensorEvent(stepCounter, 0, 100f), new SensorEvent(stepCounter, -1, 100f), new SensorEvent(stepCounter, ns),
            new SensorEvent(stepCounter, ns, Float.NaN), new SensorEvent(stepCounter, ns, Float.POSITIVE_INFINITY), new SensorEvent(stepCounter, ns, Float.NEGATIVE_INFINITY), new SensorEvent(stepCounter, ns, -1f), new SensorEvent(stepCounter, ns, 1e20f)}) sl.onSensorChanged(bad);
        check(control.isEmpty(), "bad steps");
        sl.onSensorChanged(new SensorEvent(stepCounter, ns, 5000f)); deliver();
        check(changes.size() == 1 && changes.get(0).optLong("eventGeneration") == 5L && changes.get(0).optJSONObject("stepCount").optLong("steps") == 0L && changes.get(0).optJSONObject("stepCount").optLong("timestampNanos") == ns, "base");
        sl.onSensorChanged(new SensorEvent(stepCounter, ns + 10_000_000L, 5003f)); deliver(); check(changes.size() == 1, "s throttle");
        sl.onSensorChanged(new SensorEvent(stepCounter, ns + 50_000_000L, 5004f)); sl.onSensorChanged(new SensorEvent(stepCounter, ns + 100_000_000L, 5015f)); check(control.size() == 1, "1s");
        deliver(); check(changes.size() == 2 && changes.get(1).optJSONObject("stepCount").optLong("steps") == 15L && changes.get(1).optJSONObject("stepCount").optLong("timestampNanos") == ns + 100_000_000L, "15");
        sl.onSensorChanged(new SensorEvent(stepCounter, ns + 150_000_000L, 0f)); deliver(); check(changes.get(2).optJSONObject("stepCount").optLong("steps") == 15L, "reset");
        sl.onSensorChanged(new SensorEvent(stepCounter, ns + 200_000_000L, 5f)); deliver(); check(changes.get(3).optJSONObject("stepCount").optLong("steps") == 20L, "20");
        sl.onSensorChanged(new SensorEvent(stepCounter, ns + 250_000_000L, 8f)); relay.motionVisibility(false); deliver(); check(manager.listeners.isEmpty() && changes.size() == 4, "pause s");
        context.activityRecognitionPermission = PackageManager.PERMISSION_DENIED; relay.motionVisibility(true); motionWaits.remove().run(); main.drain(); demand(2, 0, 0, 0, 5);
        check(permReqs.size() == 1 && !manager.listeners.containsKey(stepCounter), "revoked"); permReqs.remove().accept(false); check(!manager.listeners.containsKey(stepCounter), "denied2");
        relay.motionVisibility(false); context.activityRecognitionPermission = PackageManager.PERMISSION_GRANTED; relay.motionVisibility(true); motionWaits.remove().run(); main.drain(); demand(2, 0, 0, 0, 5);
        check(permReqs.isEmpty() && manager.listeners.containsKey(stepCounter), "restored");
        SensorEventListener rl = manager.singleListener(stepCounter); rl.onSensorChanged(new SensorEvent(stepCounter, ns + 300_000_000L, 100f)); rl.onSensorChanged(new SensorEvent(stepCounter, ns + 350_000_000L, 104f)); deliver();
        check(changes.size() == 5 && changes.get(4).optJSONObject("stepCount").optLong("steps") == 27L, "carried 27");
        demand(2, 0, 0, 0, 0); check(!manager.listeners.containsKey(stepCounter) && manager.listeners.containsKey(accel), "unsub s");
        demand(2, 0, 0, 0, 9); SensorEventListener fl = manager.singleListener(stepCounter); fl.onSensorChanged(new SensorEvent(stepCounter, ns + 400_000_000L, 50f)); deliver();
        check(changes.size() == 6 && changes.get(5).optLong("eventGeneration") == 9L && changes.get(5).optJSONObject("stepCount").optLong("steps") == 0L, "fresh");
        fl.onSensorChanged(new SensorEvent(stepCounter, ns + 450_000_000L, 2_000_000_000f)); deliver(); check(changes.get(6).optJSONObject("stepCount").optLong("steps") == MotionSensors.MAX_STEPS, "clamp");
        relay.close(); check(manager.listeners.isEmpty(), "close");
    }
    public static void main(String[] args) { new MotionEventChecks().run(); new MotionEventChecks().compassAndBarometer(); new MotionEventChecks().pauseAndResume(); new MotionEventChecks().stepCounter(); }
}`

func TestAndroidStepsBuildGatingAndManifest(t *testing.T) {
	const (
		perm   = `<uses-permission android:name="android.permission.ACTIVITY_RECOGNITION" />`
		feat   = `<uses-feature android:name="android.hardware.sensor.stepcounter" android:required="false" />`
		hook   = `protected boolean stepsEnabled() { return true; }`
		minSDK = `android:minSdkVersion="24"`
	)
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.AndroidSteps = enabled
		if err := validateDeviceFeatures(a, "android-emu"); err != nil {
			t.Fatal(err)
		}
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "Android steps manifest", manifest)
		if bytes.Contains(manifest, []byte(perm)) != enabled || bytes.Contains(manifest, []byte("ACTIVITY_RECOGNITION")) != enabled ||
			bytes.Contains(manifest, []byte(feat)) != enabled || bytes.Contains(manifest, []byte("android.hardware.sensor.stepcounter")) != enabled || !bytes.Contains(manifest, []byte(minSDK)) {
			t.Fatalf("opt-in=%t: unexpected step counter manifest entries", enabled)
		}
		if bytes.Contains(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a), []byte(hook)) != enabled {
			t.Fatalf("opt-in=%t: unexpected stepsEnabled override", enabled)
		}
		if enabled {
			for _, bad := range []string{"ios-sim", "ios-device", "macos", "windows", "linux"} {
				if validateDeviceFeatures(a, bad) == nil {
					t.Fatalf("platform %s accepted --android-steps", bad)
				}
			}
			web := a
			web.Renderer = "webview"
			if validateDeviceFeatures(web, "android-emu") == nil {
				t.Fatal("WebView accepted --android-steps")
			}
			assertNotContainsAny(t, "webview manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", web)), "ACTIVITY_RECOGNITION", "stepcounter")
		}
	}
	outDir := filepath.Join(t.TempDir(), "steps-out")
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"build", "--platform", "android-emu", "--renderer", "native", "--android-steps", "--pkg", "../../examples/notes/notesnative", "--out", outDir, "--dry-run"}, &stdout, &stderr); code != 0 {
		t.Fatalf("dry-run failed (%d): %s", code, stderr.String())
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"webview", []string{"build", "--platform", "android-emu", "--renderer", "webview", "--android-steps", "--pkg", "../../examples/notes/notesnative", "--out", outDir, "--dry-run"}},
		{"ios-sim", []string{"build", "--platform", "ios-sim", "--renderer", "native", "--android-steps", "--pkg", "../../examples/notes/notesnative", "--out", outDir, "--dry-run"}},
		{"linux", []string{"build", "--platform", "linux", "--renderer", "native", "--android-steps", "--pkg", "../../examples/notes/notesnative", "--out", outDir, "--dry-run"}},
		{"doctor", []string{"doctor", "--platform", "android-emu", "--android-steps"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var o, e bytes.Buffer
			if run(context.Background(), tc.args, &o, &e) == 0 {
				t.Fatalf("CLI accepted --android-steps for %s", tc.name)
			}
		})
	}
}

func TestAndroidStepsLegacyHello(t *testing.T) {
	connect := androidJavaSection(t, readAndroidSource(t, "GofastrActivity.java"), "private JSONObject connect(", "    private JSONObject request(")
	if !strings.Contains(connect, "omitMotionOperation(hello, motionOps, MotionSensors.STEPS)") {
		t.Fatal("GofastrActivity.connect must selectively omit MotionSensors.STEPS")
	}
	runAndroidHelloFixture(t, "StepsLegacyHelloChecks", "", `
    public static void main(String[] args) throws Exception {
        Map<String, String> c = avail("navigation/v1", "motion/v1");
        var r1 = new StepsLegacyHelloChecks().rop("motion/v1", "steps"); JSONObject a1 = r1.connect(c, Map.of("motion/v1", List.of("accelerometer", "gyroscope", "compass", "barometer", "steps")));
        check(r1.calls == 2 && "available".equals(a1.getJSONObject("capabilities").get("motion/v1")) && List.of("accelerometer", "gyroscope", "compass", "barometer").equals(a1.getJSONObject("operations").get("motion/v1")), "mode1");
        var r2 = new StepsLegacyHelloChecks().rgop("motion/v1", "steps"); JSONObject a2 = r2.connect(c, Map.of("motion/v1", List.of("accelerometer", "steps")));
        check(r2.calls == 2 && List.of("accelerometer").equals(a2.getJSONObject("operations").get("motion/v1")), "mode2");
        var r1b = new StepsLegacyHelloChecks().rop("motion/v1", "steps"); JSONObject a1b = r1b.connect(c, Map.of("motion/v1", List.of("steps")));
        check(r1b.calls == 2 && !a1b.getJSONObject("capabilities").has("motion/v1") && !a1b.getJSONObject("operations").has("motion/v1"), "sole");
        var r3 = new StepsLegacyHelloChecks().rc("motion/v1"); JSONObject a3 = r3.connect(c, Map.of("motion/v1", List.of("accelerometer", "steps")));
        check(r3.calls == 2 && !a3.getJSONObject("capabilities").has("motion/v1") && !a3.getJSONObject("operations").has("motion/v1"), "mode3");
        var r4 = new StepsLegacyHelloChecks().aop("motion/v1", null); JSONObject a4 = r4.connect(c, Map.of("motion/v1", List.of("accelerometer", "steps")));
        check(r4.calls == 2 && a4.has("error"), "mode4");
    }`)
}

type locationFlagCase struct {
	name, platform, renderer string
	flags                    []string
	want                     string
}

func assertLocationFlagCases(t *testing.T, cases []locationFlagCase, doctorFlag string) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"build", "--platform", tc.platform, "--pkg", nativePkg, "--renderer", tc.renderer, "--dry-run"}, tc.flags...)
			code, stdout, stderr := runCLI(t, args...)
			if tc.want == "" {
				if code != 0 {
					t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
				}
			} else if code != 2 || !strings.Contains(stderr, tc.want) {
				t.Fatalf("exit %d, stderr %q; want %q", code, stderr, tc.want)
			}
		})
	}
	if code, _, stderr := runCLI(t, "doctor", "--platform", "android-emu", doctorFlag); code != 2 || !strings.Contains(stderr, doctorFlag+" applies only to build, run, and dev") {
		t.Fatalf("doctor exit %d, stderr %q", code, stderr)
	}
}

func TestAndroidGeofencesFlagsAndValidation(t *testing.T) {
	t.Parallel()
	assertLocationFlagCases(t, []locationFlagCase{
		{"valid android native", "android-emu", "native", []string{"--location", "--location-usage", "Monitor saved regions.", "--android-geofences"}, ""},
		{"missing location usage", "android-emu", "native", []string{"--location", "--android-geofences"}, "nonempty --location-usage"},
		{"blank location usage", "android-emu", "native", []string{"--location", "--location-usage", "   ", "--android-geofences"}, "nonempty --location-usage"},
		{"missing location flag", "android-emu", "native", []string{"--android-geofences"}, "requires --location and nonempty --location-usage"},
		{"usage without location flag", "android-emu", "native", []string{"--location-usage", "Monitor regions.", "--android-geofences"}, "requires --location and nonempty --location-usage"},
		{"ios rejected", "ios-sim", "native", []string{"--location", "--location-usage", "Monitor regions.", "--android-geofences"}, "requires Android and --renderer native"},
		{"webview rejected", "android-emu", "webview", []string{"--location", "--location-usage", "Monitor regions.", "--android-geofences"}, "requires Android and --renderer native"},
		{"desktop rejected", "macos", "native", []string{"--android-geofences"}, "applies only to phone platforms"},
	}, "--android-geofences")
}

func TestAndroidGeofencesManifestActivityAndReportAreOptIn(t *testing.T) {
	t.Parallel()
	plain := nativeApp(t).forAndroid(34)
	pm := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", plain)
	wellFormed(t, "default Android manifest", pm)
	assertNotContainsAny(t, "default manifest", string(pm), "GeofenceReceiver", "ACCESS_FINE_LOCATION", "ACCESS_COARSE_LOCATION", "ACCESS_BACKGROUND_LOCATION")
	assertContainsAll(t, "default activity", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", plain)), "geofencesEnabled() { return false; }")

	optIn := nativeApp(t).forAndroid(34)
	optIn.Location, optIn.LocationUsage, optIn.AndroidGeofences = true, "Monitor regions for reminders.", true
	if err := validateDeviceFeatures(optIn, "android-emu"); err != nil {
		t.Fatal(err)
	}
	m := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", optIn)
	wellFormed(t, "geofences manifest", m)
	assertContainsAll(t, "opt-in manifest", string(m), `android:name="android.permission.ACCESS_COARSE_LOCATION"`, `android:name="android.permission.ACCESS_FINE_LOCATION"`, `android:name="dev.gofastr.nativeui.GeofenceReceiver" android:exported="false"`)
	assertNotContainsAny(t, "opt-in manifest", string(m), "ACCESS_BACKGROUND_LOCATION")
	assertContainsAll(t, "opt-in activity", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", optIn)), "geofencesEnabled() { return true; }")
	if !slices.Contains(newReleaseReport(optIn, "android-emu").Features, "android-geofences") {
		t.Fatal("release report omitted android-geofences")
	}
}

func TestAndroidGeofencesWiring(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	assertContainsAll(t, "discovery", hello, `boolean geofences = locationEnabled() && geofencesEnabled() && Geofences.available(this);`, `Geofences.REGISTER, Geofences.REMOVE, Geofences.LIST, Geofences.OBSERVE`)
	assertNotContainsAny(t, "discovery", hello, "Geofences.perform", "addProximityAlert")
	assertContainsAll(t, "GofastrActivity", activity,
		`protected boolean geofencesEnabled() { return false; }`, `private final ExecutorService geofenceWaits = Executors.newSingleThreadExecutor();`,
		`boolean canObserveGeofences = eventSource && reply.optBoolean("geofenceEvents") && geofences && hasOperation(locationOps, Geofences.OBSERVE);`,
		`services.setGeofenceRelay(geofenceRelay);`, `geofenceWaits.shutdown();`, `        boolean admittedAction = f==current && actionGeneration==foregroundGeneration;`)
}

func TestAndroidGeofencesProviderAndRelay(t *testing.T) {
	t.Parallel()
	classes := compileAndroidJavac(t, androidFiles(
		androidStubs("json", "r", "os", "util", "broadcast"),
		androidRenderSources(t, "Geofences.java", "GeofenceReceiver.java", "AppEventRelay.java", "MotionEventRelay.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/AndroidGeofencesFixture.java": readTestdata(t, "AndroidGeofencesFixture.java"),
			"android/content/pm/PackageManager.java":            `package android.content.pm; public class PackageManager { public static final int PERMISSION_GRANTED = 0, PERMISSION_DENIED = -1; }`,
			"android/os/Handler.java":                           `package android.os; import java.util.ArrayDeque; public class Handler { public final ArrayDeque<Runnable> tasks = new ArrayDeque<>(); public boolean post(Runnable t){return tasks.add(t);} public void removeCallbacks(Runnable t){tasks.remove(t);} public void drain(){while(!tasks.isEmpty())tasks.remove().run();} }`,
			"android/net/Uri.java": `package android.net;
import java.util.*;
public class Uri {
    private final String scheme, authority; private final List<String> segments;
    Uri(String s, String a, List<String> seg) { scheme=s; authority=a; segments=seg; }
    public String getScheme() { return scheme; } public String getAuthority() { return authority; } public List<String> getPathSegments() { return segments; }
    public String toString() { return scheme + "://" + authority + "/" + String.join("/", segments); }
    public static class Builder {
        private String s, a; private final List<String> seg = new ArrayList<>();
        public Builder scheme(String v) { s = v; return this; } public Builder authority(String v) { a = v; return this; }
        public Builder appendPath(String p) { seg.add(p); return this; } public Uri build() { return new Uri(s, a, new ArrayList<>(seg)); }
    }
}`,
			"android/content/Intent.java": `package android.content;
import android.net.Uri; import java.util.*;
public class Intent {
    public static final String ACTION_BOOT_COMPLETED = "android.intent.action.BOOT_COMPLETED", ACTION_MY_PACKAGE_REPLACED = "android.intent.action.MY_PACKAGE_REPLACED";
    public Class<?> componentClass; public String pkg, action; public Uri data; private final Map<String, Object> extras = new HashMap<>();
    public Intent(String a) { action = a; } public Intent(Context c, Class<?> cls) { componentClass = cls; }
    public Intent setPackage(String p) { pkg = p; return this; } public Intent setAction(String a) { action = a; return this; } public Intent setData(Uri d) { data = d; return this; }
    public Intent putExtra(String k, String v) { extras.put(k, v); return this; } public Intent putExtra(String k, boolean v) { extras.put(k, v); return this; }
    public String getAction() { return action; } public Uri getData() { return data; } public boolean hasExtra(String k) { return extras.containsKey(k); }
    public String getStringExtra(String k) { Object v = extras.get(k); return v instanceof String ? (String) v : null; }
    public boolean getBooleanExtra(String k, boolean d) { Object v = extras.get(k); return v instanceof Boolean ? (Boolean) v : d; }
}`,
			"android/app/PendingIntent.java": `package android.app;
import android.content.*;
public class PendingIntent {
    public static final int FLAG_UPDATE_CURRENT = 0x08000000, FLAG_NO_CREATE = 0x20000000, FLAG_MUTABLE = 0x02000000;
    public final Intent intent; public final int flags; public boolean cancelled;
    PendingIntent(Intent i, int f) { intent = i; flags = f; }
    public static PendingIntent getBroadcast(Context ctx, int req, Intent i, int f) {
        String key = (i.action == null ? "" : i.action) + "|" + (i.data == null ? "" : i.data.toString());
        PendingIntent ex = ctx.pendingIntents.get(key);
        if ((f & FLAG_NO_CREATE) != 0) return ex == null || ex.cancelled ? null : ex;
        if (ex != null && !ex.cancelled && ex.flags == f) return ex;
        PendingIntent pi = new PendingIntent(i, f); ctx.pendingIntents.put(key, pi); return pi;
    }
    public void cancel() { cancelled = true; }
}`,
			"android/content/SharedPreferences.java": `package android.content;
public interface SharedPreferences {
    String getString(String k, String d); boolean getBoolean(String k, boolean d); Editor edit();
    interface Editor { Editor putString(String k, String v); Editor putBoolean(String k, boolean v); Editor remove(String k); boolean commit(); }
}`,
			"android/location/LocationManager.java": `package android.location;
import android.app.PendingIntent; import java.util.*;
public class LocationManager {
    public static final String GPS_PROVIDER = "gps", NETWORK_PROVIDER = "network", KEY_PROXIMITY_ENTERING = "entering";
    public static class Alert { public final double lat, lon; public final float radius; public final long expiration; public final PendingIntent pending; Alert(double la, double lo, float r, long e, PendingIntent p) { lat=la; lon=lo; radius=r; expiration=e; pending=p; } }
    public boolean locationEnabled = true, throwSecurityOnAdd, throwSecurityOnRemove; public int enabledChecks, addCalls, removals; public Alert lastAlert; public final List<Alert> alerts = new ArrayList<>();
    public boolean isLocationEnabled() { enabledChecks++; return locationEnabled; } public boolean isProviderEnabled(String p) { enabledChecks++; return locationEnabled; }
    public void addProximityAlert(double la, double lo, float r, long e, PendingIntent i) {
        if (throwSecurityOnAdd) throw new SecurityException("denied"); addCalls++;
        Alert a = new Alert(la, lo, r, e, i); lastAlert = a; alerts.removeIf(o -> o.pending == i && o.lat == la && o.lon == lo && o.radius == r); alerts.add(a);
    }
    public void removeProximityAlert(PendingIntent i) { if (throwSecurityOnRemove) throw new SecurityException("denied"); removals++; alerts.removeIf(a -> a.pending == i); }
}`,
			"android/content/Context.java": `package android.content;
import android.Manifest; import android.app.PendingIntent; import android.content.pm.PackageManager; import android.location.LocationManager; import java.util.*;
public class Context {
    public static final String LOCATION_SERVICE = "location"; public static final int MODE_PRIVATE = 0;
    public LocationManager locationManager; public boolean fineGranted, coarseGranted, backgroundGranted, failPrefsCommit;
    public int failedCommitsRemaining, successfulCommits, permissionChecks, serviceLookups;
    public final Map<String, PendingIntent> pendingIntents = new HashMap<>(); private final Map<String, MemPrefs> prefs = new HashMap<>();
    public String getPackageName() { return "dev.gofastr.geofencetest"; }
    public Object getSystemService(String n) { serviceLookups++; return LOCATION_SERVICE.equals(n) ? locationManager : null; }
    public int checkSelfPermission(String p) {
        permissionChecks++;
        if (Manifest.permission.ACCESS_FINE_LOCATION.equals(p)) return fineGranted ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED;
        if (Manifest.permission.ACCESS_COARSE_LOCATION.equals(p)) return coarseGranted ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED;
        if ("android.permission.ACCESS_BACKGROUND_LOCATION".equals(p)) return backgroundGranted ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED;
        return PackageManager.PERMISSION_DENIED;
    }
    public SharedPreferences getSharedPreferences(String n, int m) { return prefs.computeIfAbsent(n, k -> new MemPrefs()); }
    public boolean hasPref(String n, String k) { MemPrefs p = prefs.get(n); return p != null && p.map.containsKey(k); }
    public Object diskPref(String n, String k) { MemPrefs p = prefs.get(n); return p == null ? null : p.disk.get(k); }
    final class MemPrefs implements SharedPreferences {
        final Map<String, Object> map = new HashMap<>(), disk = new HashMap<>();
        public String getString(String k, String d) { Object v = map.get(k); return v instanceof String ? (String) v : d; }
        public boolean getBoolean(String k, boolean d) { Object v = map.get(k); return v instanceof Boolean ? (Boolean) v : d; }
        public Editor edit() {
            return new Editor() {
                final Map<String, Object> st = new HashMap<>(); final Set<String> rm = new HashSet<>();
                public Editor putString(String k, String v) { if (v == null) return remove(k); rm.remove(k); st.put(k, v); return this; }
                public Editor putBoolean(String k, boolean v) { rm.remove(k); st.put(k, v); return this; }
                public Editor remove(String k) { st.remove(k); rm.add(k); return this; }
                public boolean commit() {
                    rm.forEach(map::remove); map.putAll(st);
                    if (failPrefsCommit) return false;
                    if (failedCommitsRemaining > 0) { failedCommitsRemaining--; return false; }
                    disk.clear(); disk.putAll(map); successfulCommits++; return true;
                }
            };
        }
    }
}`,
		},
	))
	for _, scenario := range []string{"operations", "persistence", "resume", "history"} {
		t.Run(scenario, func(t *testing.T) {
			runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidGeofencesFixture", scenario)
		})
	}
}

func androidLocationServicesHarness(t *testing.T) string {
	t.Helper()
	dispatch := androidJavaSection(t, readAndroidSource(t, "Services.java"), `            else if(request.has("location")) {`, `            else if(request.has("bluetoothLE"))`)
	return `
    static class Host { boolean locEnabled, geoEnabled, bgEnabled; boolean locationEnabled(){return locEnabled;} boolean geofencesEnabled(){return geoEnabled;} boolean backgroundLocationEnabled(){return bgEnabled;} }
    static class DeviceLocation { int calls; void perform(JSONObject r, Consumer<JSONObject> cb){calls++; cb.accept(JSON.object("status","completed","route","location"));} }
    static class Geofences {
        static int calls; static boolean lastEnabled, lastBackgroundOptIn, lastAdmitted;
        static boolean isGeofenceOperation(JSONObject r) { String op = r.optString("operation"); return "register-geofence".equals(op) || "remove-geofence".equals(op) || "list-geofences".equals(op); }
        static JSONObject perform(Host h, JSONObject r, boolean e, boolean bg, boolean a) { calls++; lastEnabled=e; lastBackgroundOptIn=bg; lastAdmitted=a; return !a ? JSON.object("status","cancelled") : !e ? JSON.object("status","unsupported") : JSON.object("status","completed","route","geofences"); }
    }
    static class BackgroundLocationRunner {
        int calls; boolean lastEnabled, lastAdmitted;
        void perform(JSONObject r, boolean e, boolean a, Consumer<JSONObject> cb) { calls++; lastEnabled=e; lastAdmitted=a; cb.accept(!a ? JSON.object("status","cancelled") : !e ? JSON.object("status","unsupported") : JSON.object("status","completed","route","background")); }
    }
    static class ServicesHarness {
        static class BackgroundLocation { static boolean isBackgroundOperation(JSONObject r){String op=r.optString("operation"); return "authorize-background".equals(op)||"start-background".equals(op)||"stop-background".equals(op);} }
        final Host host = new Host(); final DeviceLocation location = new DeviceLocation(); final BackgroundLocationRunner backgroundLocation = new BackgroundLocationRunner();
        boolean foreground; JSONObject finished;
        JSONObject outcome(String s, String m){return JSON.object("status",s,"message",m);} Consumer<JSONObject> taskCallback(Consumer<JSONObject> cb){return cb;} void finish(JSONObject o){finished=o;}
        void run(JSONObject request, boolean admittedAction) { finished = null; if (false) {} ` + dispatch + ` else throw new AssertionError("unhandled"); }
    }`
}

func TestAndroidGeofencesServicesDispatchAndConnectDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "GeofencesDispatchAndConnectChecks", "import java.util.function.Consumer;\n", androidLocationServicesHarness(t)+`
    public static void main(String[] args) throws Exception {
        ServicesHarness svc = new ServicesHarness(); JSONObject listReq = JSON.object("location", JSON.object("operation", "list-geofences")), statusReq = JSON.object("location", JSON.object("operation", "status"));
        svc.foreground = true; svc.run(listReq, true); check("unsupported".equals(svc.finished.optString("status")) && Geofences.calls == 0, "no loc");
        svc.host.locEnabled = true; svc.run(listReq, true); check("unsupported".equals(svc.finished.optString("status")) && Geofences.calls == 1 && !Geofences.lastEnabled, "no geo");
        svc.run(statusReq, false); check("completed".equals(svc.finished.optString("status")) && svc.location.calls == 1, "status");
        svc.host.geoEnabled = true; svc.run(listReq, false); check("cancelled".equals(svc.finished.optString("status")) && !Geofences.lastAdmitted, "unadmitted");
        svc.foreground = false; svc.run(listReq, true); check("cancelled".equals(svc.finished.optString("status")) && !Geofences.lastAdmitted, "bg");
        svc.foreground = true; svc.run(listReq, true); check("completed".equals(svc.finished.optString("status")) && "geofences".equals(svc.finished.optString("route")) && Geofences.lastAdmitted && !Geofences.lastBackgroundOptIn, "ok");
        svc.host.bgEnabled = true; svc.run(listReq, true); check("completed".equals(svc.finished.optString("status")) && Geofences.lastBackgroundOptIn, "bgOpt");
        Map<String, String> caps = avail("lifecycle/v1", "location/v1");
        Map<String, List<String>> ops = Map.of("location/v1", List.of("status", "authorize", "current", "track", "register-geofence", "remove-geofence", "list-geofences", "observe-geofences"), "deviceinfo/v1", List.of("info", "battery", "locale"));
        check(((List<?>) new GeofencesDispatchAndConnectChecks().connect(caps, ops).getJSONObject("operations").get("location/v1")).contains("observe-geofences"), "modern");
        check(List.of("status", "authorize", "current", "track").equals(new GeofencesDispatchAndConnectChecks().rc("lifecycle/v1").connect(caps, ops).getJSONObject("operations").get("location/v1")), "noLife");
        check(!new GeofencesDispatchAndConnectChecks().ro().rc("lifecycle/v1").connect(caps, ops).has("operations"), "noOps");
    }`)
}

func TestAndroidGeofencesHelloEligibilityAndLifecycleWiring(t *testing.T) {
	t.Parallel()
	activity, services := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java")
	helloElig := androidJavaSection(t, activity, "                boolean geofences = locationEnabled()", "                operations.put(\"deviceinfo/v1\",")
	resumeM := androidJavaSection(t, activity, "        foreground=true;", "        keepAwake.resume();")
	pauseM := androidJavaSection(t, activity, "        foreground=false;", "        endForegroundScreen();")
	maintain := androidJavaSection(t, activity, "    private void maintainGeofences()", "    @Override public void onConfigurationChanged(")
	relaySetup := androidJavaSection(t, activity, "                        Geofences.Relay geofenceRelay = canObserveGeofences", "                        events = new AppEventRelay(")
	setRelay := androidJavaSection(t, services, "    void setGeofenceRelay(", "    boolean supportsFileStreams()")
	resumePause := androidJavaSection(t, services, "    void resume(){", "    void stopped(){")
	disposeM := androidJavaSection(t, services, "    void dispose(){", "    void activityResult(")

	runAndroidJavaFixture(t, "GeofencesEligibilityAndLifecycleChecks", `import java.util.*; import java.util.concurrent.*;
class GeofencesEligibilityAndLifecycleChecks {
    static class JSONObject {} static class Bundle {}
    static class AppEventRelay { interface Call { JSONObject send(JSONObject r) throws Exception; } interface GeofenceRelay { void start(); void foreground(boolean r); void stop(); } }
    static class Geofences {
        static final String REGISTER="register-geofence", REMOVE="remove-geofence", LIST="list-geofences", OBSERVE="observe-geofences";
        static boolean isAvailable = true; static int clearAllCalls, pruneCalls;
        static boolean available(Object c){return isAvailable;} static void clearAll(Object c){clearAllCalls++;} static void pruneHistory(Object c, long n){pruneCalls++;}
        static class Relay implements AppEventRelay.GeofenceRelay {
            final List<Boolean> foregroundCalls = new ArrayList<>(); int startCalls, stopCalls;
            Relay(Object c, String cn, AppEventRelay.Call cl, Executor m, Executor ct, Executor w) {}
            public void start(){startCalls++;} public void foreground(boolean r){foregroundCalls.add(r);} public void stop(){stopCalls++;}
        }
    }
    static class BackgroundLocation { static boolean available(Object c){return false;} static List<String> operations(){return Collections.emptyList();} }
    static class FakeHandler {
        Runnable delayed; void post(Runnable r){} void postDelayed(Runnable r, long d){check(delayed==null && d==TimeUnit.HOURS.toMillis(1),"1hr"); delayed=r;}
        void removeCallbacks(Runnable r){if(delayed==r)delayed=null;} void runDelayed(){Runnable r=delayed; delayed=null; r.run();}
    }
    static class HelloHarness {
        boolean locEnabled, geoEnabled, bgLocEnabled, foreground, leftSinceAction; final Executor snapshots = Runnable::run; final FakeHandler main = new FakeHandler(); final Runnable geofenceMaintenance = this::maintainGeofences;
        boolean locationEnabled(){return locEnabled;} boolean geofencesEnabled(){return geoEnabled;} boolean backgroundLocationEnabled(){return bgLocEnabled;}
        void resume(){`+resumeM+`} void pause(){`+pauseM+`}`+maintain+`
        Map<String, List<String>> buildOperations() { Map<String, List<String>> operations = new LinkedHashMap<>(); `+helloElig+` return operations; }
    }
    static class NoOp { void resume(){} void pause(){} void dispose(){} void cancel(){} void invalidate(){} void close(){} void dismiss(){} void cancel(Executor e){} void release(String i){} }
    static class FakeHost { final Executor workers = Runnable::run; final FakeHandler main = new FakeHandler(); }
    static class Extensions { interface ServiceFactory { void onPause(); void dispose(); } }
    static class SvcHarness {
        final FakeHost host = new FakeHost(); Extensions.ServiceFactory activeExtension; void foregroundScreenLost(){}
        final NoOp bookmarks=new NoOp(), pdfPrint=new NoOp(), streamShare=new NoOp(), multiImport=new NoOp(), mediaPicker=new NoOp(), clipboard=new NoOp(), photoLibrary=new NoOp(), bluetoothLE=new NoOp(), nfc=new NoOp(), passkeys=new NoOp(), mediaControls=new NoOp(), documentScan=new NoOp(), speech=new NoOp(), secureStorage=new NoOp(), location=new NoOp(), backgroundLocation=new NoOp(), brightness=new NoOp(), calendar=new NoOp(), contacts=new NoOp(), oauth=new NoOp(), browser=new NoOp(), fileBridge=new NoOp();
        NoOp iap, stream, streamDialog, recordingDialog; String streamId; Object recorder, result, picked, arActivity, extensionResult, permissionGranted; Runnable speechAfterPermission, recordingLimit;
        boolean foreground, disposed; AppEventRelay.GeofenceRelay geofenceRelay; void stopRecording(boolean k){} void releaseRecorder(){} void releaseCapture(){}
        `+setRelay+resumePause+disposeM+`
    }
    static class RelaySetup {
        final SvcHarness services = new SvcHarness(); final FakeHandler main = new FakeHandler(); final Executor snapshots = Runnable::run, geofenceWaits = Runnable::run; String connection = "conn-1"; boolean foreground;
        JSONObject command(JSONObject r){return new JSONObject();}
        Geofences.Relay create(boolean canObserveGeofences) { `+relaySetup+` return geofenceRelay; }
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        HelloHarness h = new HelloHarness(); List<String> fg = List.of("status", "authorize", "current", "track"), all = List.of("status", "authorize", "current", "track", "register-geofence", "remove-geofence", "list-geofences", "observe-geofences");
        Geofences.clearAllCalls = 0; Geofences.isAvailable = true; h.resume(); check(!h.buildOperations().containsKey("location/v1") && Geofences.clearAllCalls == 1, "1");
        Geofences.clearAllCalls = 0; h.locEnabled = true; h.resume(); check(fg.equals(h.buildOperations().get("location/v1")) && Geofences.clearAllCalls == 1, "2");
        Geofences.clearAllCalls = 0; h.locEnabled = false; h.geoEnabled = true; h.resume(); check(!h.buildOperations().containsKey("location/v1") && Geofences.clearAllCalls == 1, "3");
        Geofences.clearAllCalls = 0; Geofences.isAvailable = false; h.locEnabled = true; h.resume();
        check(fg.equals(h.buildOperations().get("location/v1")) && Geofences.clearAllCalls == 0 && Geofences.pruneCalls == 1 && h.main.delayed != null, "4");
        h.main.runDelayed(); check(Geofences.pruneCalls == 2 && h.main.delayed != null, "4b"); h.pause(); check(h.main.delayed == null, "4c");
        h.resume(); check(Geofences.pruneCalls == 3 && h.main.delayed != null, "4d"); h.pause();
        Geofences.clearAllCalls = 0; Geofences.isAvailable = true; check(all.equals(h.buildOperations().get("location/v1")) && Geofences.clearAllCalls == 0, "5");
        RelaySetup sFg = new RelaySetup(); sFg.foreground = true; Geofences.Relay rFg = sFg.create(true);
        check(rFg != null && sFg.services.geofenceRelay == rFg && rFg.foregroundCalls.equals(List.of(true)), "6a");
        RelaySetup sBg = new RelaySetup(); check(sBg.create(true).foregroundCalls.equals(List.of(false)), "6b");
        RelaySetup sOff = new RelaySetup(); sOff.foreground = true; check(sOff.create(false) == null && sOff.services.geofenceRelay == null, "6c");
        SvcHarness svc = sFg.services; svc.pause(); check(!svc.foreground && rFg.foregroundCalls.equals(List.of(true, false)), "7a");
        svc.resume(); check(svc.foreground && rFg.foregroundCalls.equals(List.of(true, false, true)), "7b");
        svc.dispose(); check(svc.disposed && rFg.stopCalls == 1 && svc.geofenceRelay == null, "7c");
        svc.resume(); check(rFg.foregroundCalls.size() == 3, "7d");
    }
}`)
}

func TestAndroidBackgroundLocationFlagsAndValidation(t *testing.T) {
	t.Parallel()
	assertLocationFlagCases(t, []locationFlagCase{
		{"valid android native", "android-emu", "native", []string{"--location", "--location-usage", "Record workout routes.", "--android-background-location"}, ""},
		{"valid with geofences", "android-emu", "native", []string{"--location", "--location-usage", "Record routes.", "--android-geofences", "--android-background-location"}, ""},
		{"missing location usage", "android-emu", "native", []string{"--location", "--android-background-location"}, "nonempty --location-usage"},
		{"blank location usage", "android-emu", "native", []string{"--location", "--location-usage", "   ", "--android-background-location"}, "nonempty --location-usage"},
		{"missing location flag", "android-emu", "native", []string{"--android-background-location"}, "requires --location and nonempty --location-usage"},
		{"usage without location flag", "android-emu", "native", []string{"--location-usage", "Record routes.", "--android-background-location"}, "requires --location and nonempty --location-usage"},
		{"ios rejected", "ios-sim", "native", []string{"--location", "--location-usage", "Record routes.", "--android-background-location"}, "requires Android and --renderer native"},
		{"webview rejected", "android-emu", "webview", []string{"--location", "--location-usage", "Record routes.", "--android-background-location"}, "requires Android and --renderer native"},
		{"desktop rejected", "macos", "native", []string{"--android-background-location"}, "applies only to phone platforms"},
	}, "--android-background-location")
}

func TestAndroidBackgroundLocationManifestActivityAndReportAreOptIn(t *testing.T) {
	t.Parallel()
	forbids := []string{"ACCESS_BACKGROUND_LOCATION", "FOREGROUND_SERVICE", "FOREGROUND_SERVICE_LOCATION", "BackgroundLocationService"}
	plain := nativeApp(t).forAndroid(34)
	pm := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", plain)
	wellFormed(t, "default manifest", pm)
	assertNotContainsAny(t, "default manifest", string(pm), forbids...)
	assertNotContainsAny(t, "default activity", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", plain)), "backgroundLocationEnabled()")

	fgOnly := nativeApp(t).forAndroid(34)
	fgOnly.Location = true
	fm := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", fgOnly)
	wellFormed(t, "fg location manifest", fm)
	assertNotContainsAny(t, "fg manifest", string(fm), forbids...)

	optIn := nativeApp(t).forAndroid(34)
	optIn.Location, optIn.LocationUsage, optIn.AndroidBackgroundLocation = true, "Record workout routes in the background.", true
	must(t, validateDeviceFeatures(optIn, "android-emu"))
	m := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", optIn)
	wellFormed(t, "bg location manifest", m)
	assertContainsAll(t, "bg location manifest", string(m),
		`android:name="android.permission.ACCESS_COARSE_LOCATION"`, `android:name="android.permission.ACCESS_FINE_LOCATION"`,
		`android:name="android.permission.ACCESS_BACKGROUND_LOCATION"`, `android:name="android.permission.FOREGROUND_SERVICE"`,
		`android:name="android.permission.FOREGROUND_SERVICE_LOCATION"`, `android:name="android.permission.POST_NOTIFICATIONS"`,
		`android:name="dev.gofastr.nativeui.BackgroundLocationService" android:exported="false" android:foregroundServiceType="location"`)
	assertContainsAll(t, "bg location activity", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", optIn)), "backgroundLocationEnabled() { return true; }")

	combined := optIn
	combined.AndroidBackgroundAudio, combined.AndroidGeofences = true, true
	cm := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", combined)
	wellFormed(t, "combined manifest", cm)
	if n := bytes.Count(cm, []byte(`android:name="android.permission.FOREGROUND_SERVICE"`)); n != 1 {
		t.Fatalf("FOREGROUND_SERVICE count = %d, want 1", n)
	}
	if !slices.Contains(newReleaseReport(optIn, "android-emu").Features, "android-background-location") {
		t.Fatal("release report omitted android-background-location")
	}
}

func TestAndroidBackgroundLocationWiring(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	assertContainsAll(t, "discovery", hello, `boolean backgroundLocation = locationEnabled() && backgroundLocationEnabled() && BackgroundLocation.available(this);`, `locOps.addAll(BackgroundLocation.operations());`)
	assertNotContainsAny(t, "discovery", hello, "BackgroundLocation.perform", "startForegroundService")
	assertContainsAll(t, "GofastrActivity", activity,
		`protected boolean backgroundLocationEnabled() { return false; }`, `private final ExecutorService backgroundLocationWaits = Executors.newSingleThreadExecutor();`,
		`boolean canObserveBackgroundLocation = eventSource && reply.optBoolean("backgroundLocationEvents")`,
		`backgroundLocationEvents = new BackgroundLocation.EventRelay(connection, this::command, main::post, snapshots, backgroundLocationWaits);`,
		`if (backgroundLocationEvents != null) backgroundLocationEvents.close();`, `backgroundLocationWaits.shutdown();`)
}

func TestAndroidBackgroundLocationDispatchAndConnectDowngrade(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "BackgroundLocationDispatchAndConnectChecks", "import java.util.function.Consumer;\n", androidLocationServicesHarness(t)+`
    public static void main(String[] args) throws Exception {
        ServicesHarness svc = new ServicesHarness(); JSONObject startBg = JSON.object("location", JSON.object("operation", "start-background", "intervalMillis", 10000));
        svc.foreground = true; svc.run(startBg, true); check("unsupported".equals(svc.finished.optString("status")) && svc.backgroundLocation.calls == 0, "no loc");
        svc.host.locEnabled = true; svc.run(startBg, true); check("unsupported".equals(svc.finished.optString("status")) && svc.backgroundLocation.calls == 1 && !svc.backgroundLocation.lastEnabled, "no bg");
        svc.host.bgEnabled = true; svc.run(startBg, false); check("cancelled".equals(svc.finished.optString("status")) && !svc.backgroundLocation.lastAdmitted, "unadmitted");
        svc.run(startBg, true); check("completed".equals(svc.finished.optString("status")) && "background".equals(svc.finished.optString("route")), "ok");
        List<String> all = List.of("status", "authorize", "current", "track", "register-geofence", "remove-geofence", "list-geofences", "observe-geofences", "authorize-background", "start-background", "stop-background", "observe-background"),
            noBg = List.of("status", "authorize", "current", "track", "register-geofence", "remove-geofence", "list-geofences", "observe-geofences"), basic = List.of("status", "authorize", "current", "track");
        Map<String, String> caps = avail("lifecycle/v1", "location/v1"); Map<String, List<String>> ops = Map.of("location/v1", all);
        var m = new BackgroundLocationDispatchAndConnectChecks(); check(m.connect(caps, ops).getJSONObject("operations").get("location/v1").equals(all) && m.calls == 1, "modern");
        for (var h : List.of(new BackgroundLocationDispatchAndConnectChecks().rop("location/v1", "start-background"), new BackgroundLocationDispatchAndConnectChecks().rgop("location/v1", "observe-background"))) {
            check(noBg.equals(h.connect(caps, ops).getJSONObject("operations").get("location/v1")) && h.calls == 2, "bg-drop");
        }
        var pl = new BackgroundLocationDispatchAndConnectChecks().rc("lifecycle/v1"); check(basic.equals(pl.connect(caps, ops).getJSONObject("operations").get("location/v1")) && pl.calls == 2, "preLife");
        var po = new BackgroundLocationDispatchAndConnectChecks().ro(); check(!po.connect(caps, ops).has("operations") && po.calls == 2, "preOps");
    }`)
}

func TestAndroidBackgroundLocationProviderServiceAndRelay(t *testing.T) {
	t.Parallel()
	classes := compileAndroidJavac(t, androidFiles(
		androidStubs("json", "services", "r", "os", "util"),
		androidRenderSources(t, "BackgroundLocation.java", "BackgroundLocationService.java", "DeviceLocation.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/AndroidBackgroundLocationFixture.java": readTestdata(t, "AndroidBackgroundLocationFixture.java"),
			"android/content/pm/ServiceInfo.java":                        androidSDKStubGroups["content-base"]["android/content/pm/ServiceInfo.java"],
			"android/content/SharedPreferences.java":                     androidSDKStubGroups["content-base"]["android/content/SharedPreferences.java"],
			"android/content/ComponentName.java":                         `package android.content; public class ComponentName { public final String pkg, cls; public ComponentName(String p, String c) { pkg = p; cls = c; } }`,
			"android/content/pm/PackageManager.java":                     `package android.content.pm; import android.content.Intent; public class PackageManager { public static final int PERMISSION_GRANTED = 0, PERMISSION_DENIED = -1; public Intent getLaunchIntentForPackage(String p) { return new Intent(); } }`,
			"android/content/Intent.java":                                `package android.content; import java.util.*; public class Intent { private String action; private final Map<String, String> extras = new HashMap<>(); public Intent(){} public Intent(Context c, Class<?> cls){} public Intent setAction(String a){action=a;return this;} public String getAction(){return action;} public Intent putExtra(String k, String v){extras.put(k,v);return this;} public String getStringExtra(String k){return extras.get(k);} }`,
			"android/app/PendingIntent.java":                             `package android.app; import android.content.*; public class PendingIntent { public static final int FLAG_IMMUTABLE=1<<26, FLAG_UPDATE_CURRENT=1<<27; public static PendingIntent getActivity(Context c,int r,Intent i,int f){return new PendingIntent();} }`,
			"android/app/NotificationChannel.java":                       `package android.app; public class NotificationChannel { public final String id, name; public final int importance; public boolean showBadge = true; public NotificationChannel(String id, CharSequence n, int imp){this.id=id; name=n.toString(); importance=imp;} public int getImportance(){return importance;} public void setShowBadge(boolean s){showBadge=s;} }`,
			"android/app/NotificationManager.java": `package android.app;
import java.util.*;
public class NotificationManager {
    public static final int IMPORTANCE_NONE = 0, IMPORTANCE_LOW = 2; public boolean enabled = true; public NotificationChannel channel;
    public final List<String> channels = new ArrayList<>(); public final List<Integer> cancelled = new ArrayList<>();
    public boolean areNotificationsEnabled() { return enabled; } public NotificationChannel getNotificationChannel(String id) { return channel; }
    public void createNotificationChannel(NotificationChannel ch) { channels.add(ch.id); } public void cancel(int id) { cancelled.add(id); }
}`,
			"android/app/Notification.java": `package android.app;
import android.content.Context;
public class Notification {
    public static final int VISIBILITY_PRIVATE = 0; public final String title, text; public final boolean ongoing;
    Notification(String t, String tx, boolean o) { title = t; text = tx; ongoing = o; }
    public static class Builder {
        private String t, tx; private boolean o;
        public Builder(Context c) {} public Builder(Context c, String id) {} public Builder setSmallIcon(int i) { return this; }
        public Builder setContentTitle(CharSequence v) { t = v.toString(); return this; } public Builder setContentText(CharSequence v) { tx = v.toString(); return this; }
        public Builder setOngoing(boolean v) { o = v; return this; } public Builder setVisibility(int v) { return this; } public Builder setContentIntent(PendingIntent p) { return this; }
        public Notification build() { return new Notification(t, tx, o); }
    }
}`,
			"android/app/Service.java": `package android.app;
import android.content.*; import android.content.pm.PackageManager; import android.os.IBinder;
public abstract class Service extends Context {
    public static final int START_NOT_STICKY = 2, STOP_FOREGROUND_REMOVE = 1;
    private Context base; public int lastForegroundType, stopForegroundCalls, stopSelfCalls; public Notification lastNotification;
    public void attachContext(Context b) { base = b; }
    @Override public Object getSystemService(String n) { return base != null ? base.getSystemService(n) : super.getSystemService(n); }
    @Override public PackageManager getPackageManager() { return base != null ? base.getPackageManager() : super.getPackageManager(); }
    @Override public String getPackageName() { return base != null ? base.getPackageName() : super.getPackageName(); }
    public void startForeground(int id, Notification n) { lastForegroundType = 0; lastNotification = n; }
    public void startForeground(int id, Notification n, int t) { lastForegroundType = t; lastNotification = n; }
    public void stopForeground(int f) { stopForegroundCalls++; } public void stopSelf() { stopSelfCalls++; } public void stopSelf(int id) { stopSelfCalls++; }
    public abstract IBinder onBind(Intent i); public int onStartCommand(Intent i, int f, int id) { return START_NOT_STICKY; } public void onDestroy() {}
}`,
			"android/location/Location.java": `package android.location;
public class Location {
    public double latitude, longitude, altitude; public float accuracy, verticalAccuracy, speed, bearing; public long time;
    public boolean hasAccuracy = true, hasAltitude, hasVerticalAccuracy, hasSpeed, hasBearing;
    public Location(double la, double lo, float ac, long tm) { latitude=la; longitude=lo; accuracy=ac; time=tm; }
    public boolean hasAccuracy(){return hasAccuracy;} public double getLatitude(){return latitude;} public double getLongitude(){return longitude;}
    public float getAccuracy(){return accuracy;} public long getTime(){return time;} public boolean hasAltitude(){return hasAltitude;} public double getAltitude(){return altitude;}
    public boolean hasVerticalAccuracy(){return hasVerticalAccuracy;} public float getVerticalAccuracyMeters(){return verticalAccuracy;}
    public boolean hasSpeed(){return hasSpeed;} public float getSpeed(){return speed;} public boolean hasBearing(){return hasBearing;} public float getBearing(){return bearing;}
}`,
			"android/location/LocationListener.java": `package android.location; import android.os.Bundle; public interface LocationListener { void onLocationChanged(Location l); void onStatusChanged(String p, int s, Bundle e); void onProviderEnabled(String p); void onProviderDisabled(String p); }`,
			"android/location/LocationManager.java": `package android.location;
import android.os.Looper;
public class LocationManager {
    public static final String GPS_PROVIDER = "gps", NETWORK_PROVIDER = "network", FUSED_PROVIDER = "fused";
    public boolean locationEnabled = true, gpsEnabled, networkEnabled, fusedEnabled, throwSecurityOnRequest;
    public String lastProvider; public long lastMinTime; public float lastMinDistance; public LocationListener activeListener;
    public boolean isLocationEnabled() { return locationEnabled; } public boolean hasProvider(String p) { return FUSED_PROVIDER.equals(p) && fusedEnabled; }
    public boolean isProviderEnabled(String p) { return GPS_PROVIDER.equals(p) ? gpsEnabled : NETWORK_PROVIDER.equals(p) ? networkEnabled : FUSED_PROVIDER.equals(p) && fusedEnabled; }
    public void requestLocationUpdates(String p, long mt, float md, LocationListener l, Looper lp) { if (throwSecurityOnRequest) throw new SecurityException("denied"); lastProvider=p; lastMinTime=mt; lastMinDistance=md; activeListener=l; }
    public void removeUpdates(LocationListener l) { if (activeListener == l) activeListener = null; }
}`,
			"android/content/Context.java": `package android.content;
import android.app.NotificationManager; import android.content.pm.PackageManager; import android.location.LocationManager; import java.util.*;
public class Context {
    public static final String LOCATION_SERVICE = "location", NOTIFICATION_SERVICE = "notification"; public static final int MODE_PRIVATE = 0;
    public final LocationManager locationManager = new LocationManager(); public boolean nullLocationManager; public Context applicationContext;
    public final NotificationManager notificationManager = new NotificationManager(); public final Map<String, SharedPreferences> prefs = new HashMap<>();
    public final Set<String> granted = new HashSet<>(); public final List<Intent> serviceIntents = new ArrayList<>(), foregroundServiceIntents = new ArrayList<>();
    public void grant(String p) { granted.add(p); } public void revoke(String p) { granted.remove(p); }
    public int checkSelfPermission(String p) { return granted.contains(p) ? PackageManager.PERMISSION_GRANTED : PackageManager.PERMISSION_DENIED; }
    public Object getSystemService(String n) { return LOCATION_SERVICE.equals(n) ? (nullLocationManager ? null : locationManager) : NOTIFICATION_SERVICE.equals(n) ? notificationManager : null; }
    public SharedPreferences getSharedPreferences(String n, int m) { return prefs.computeIfAbsent(n, k -> new SharedPreferences()); }
    public Context getApplicationContext() { return applicationContext != null ? applicationContext : this; }
    public String getPackageName() { return "dev.gofastr.test"; } public PackageManager getPackageManager() { return new PackageManager(); }
    public ComponentName startService(Intent i) { serviceIntents.add(i); return new ComponentName(getPackageName(), "BackgroundLocationService"); }
    public ComponentName startForegroundService(Intent i) { foregroundServiceIntents.add(i); return new ComponentName(getPackageName(), "BackgroundLocationService"); }
}`,
			"dev/gofastr/nativeui/AppEventRelay.java":        `package dev.gofastr.nativeui; import org.json.JSONObject; final class AppEventRelay { interface Call { JSONObject send(JSONObject r) throws Exception; } }`,
			"dev/gofastr/nativeui/MediaPlaybackService.java": `package dev.gofastr.nativeui; public final class MediaPlaybackService { public static boolean activeOrPending; static boolean isActiveOrPending() { synchronized (BackgroundLocationService.FOREGROUND_LOCK) { return activeOrPending; } } static boolean isActiveOrPendingLocked() { return activeOrPending; } }`,
			"dev/gofastr/nativeui/GofastrActivity.java": `package dev.gofastr.nativeui;
import android.content.Context; import android.os.*; import java.util.*; import org.json.JSONObject;
public class GofastrActivity extends Context {
    final Handler main = new Handler(Looper.getMainLooper()); boolean bgEnabled; final List<String[]> permissionRequests = new ArrayList<>(); int lastRequestCode;
    boolean backgroundLocationEnabled() { return bgEnabled; }
    void requestPermissions(String[] p, int c) { permissionRequests.add(p); lastRequestCode = c; }
    static void put(JSONObject t, String k, Object v) { try { t.put(k, v); } catch (Exception e) { throw new IllegalArgumentException(e); } }
}`,
		},
	))
	for _, scenario := range []string{"validation", "permissions", "tracking", "service", "relay"} {
		t.Run(scenario, func(t *testing.T) {
			runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.AndroidBackgroundLocationFixture", scenario)
		})
	}
}
