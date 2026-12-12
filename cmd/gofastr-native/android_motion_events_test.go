package main

import (
	"maps"
	"testing"
)

func TestAndroidMotionEventRelayWithFakeSensorManager(t *testing.T) {
	runAndroidAppEventChecks(t, "MotionEventChecks", []string{"MotionSensors.java"}, maps.Clone(androidMotionEventStubs))
}

var androidMotionEventStubs = map[string]string{
	"Context.java": `package android.content;
public class Context {
    public static final String SENSOR_SERVICE = "sensor";
    private final Object manager;
    public Context(Object manager) { this.manager = manager; }
    public Object getSystemService(String name) { return manager; }
}`,
	"Sensor.java": `package android.hardware;
public class Sensor {
    public static final int TYPE_ACCELEROMETER = 1, TYPE_MAGNETIC_FIELD = 2, TYPE_GYROSCOPE = 4, TYPE_PRESSURE = 6;
}`,
	"SensorEvent.java": `package android.hardware;
public class SensorEvent {
    public final Sensor sensor;
    public final long timestamp;
    public final float[] values;
    public SensorEvent(Sensor sensor, long timestamp, float... values) {
        this.sensor = sensor;
        this.timestamp = timestamp;
        this.values = values;
    }
}`,
	"SensorEventListener.java": `package android.hardware;
public interface SensorEventListener {
    void onSensorChanged(SensorEvent event);
    void onAccuracyChanged(Sensor sensor, int accuracy);
}`,
	"SensorManager.java": `package android.hardware;
import android.os.Handler;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
public class SensorManager {
    private static final float GRAVITY_EARTH = 9.80665f;
    public final Map<Integer,Sensor> sensors = new HashMap<>();
    public final Map<Sensor,List<SensorEventListener>> listeners = new HashMap<>();
    public Sensor failRegistration;
    public int registrations, removals;
    public Sensor getDefaultSensor(int type) { return sensors.get(type); }
    public int listenerCount() {
        int total = 0;
        for (List<SensorEventListener> list : listeners.values()) total += list.size();
        return total;
    }
    public SensorEventListener singleListener(Sensor sensor) {
        List<SensorEventListener> list = listeners.get(sensor);
        if (list == null || list.size() != 1) throw new AssertionError("expected one listener for sensor, got " + list);
        return list.get(0);
    }
    public boolean registerListener(SensorEventListener listener, Sensor sensor, int period, Handler handler) {
        if (period != 50_000 || handler == null) throw new AssertionError("sampling arguments");
        if (sensor == failRegistration) return false;
        List<SensorEventListener> list = listeners.computeIfAbsent(sensor, k -> new ArrayList<>());
        if (list.contains(listener)) throw new AssertionError("duplicate listener");
        list.add(listener);
        registrations++;
        return true;
    }
    public void unregisterListener(SensorEventListener listener, Sensor sensor) {
        List<SensorEventListener> list = listeners.get(sensor);
        if (list == null || !list.remove(listener)) throw new AssertionError("removed wrong listener");
        if (list.isEmpty()) listeners.remove(sensor);
        removals++;
        listener.onSensorChanged(new SensorEvent(sensor, 1, 1, 2, 3));
    }
    public static boolean getRotationMatrix(float[] R, float[] I, float[] gravity, float[] geomagnetic) {
        float Ax = gravity[0], Ay = gravity[1], Az = gravity[2];
        float normSqA = Ax * Ax + Ay * Ay + Az * Az;
        float freeFallThreshold = 0.01f * GRAVITY_EARTH * GRAVITY_EARTH;
        if (normSqA < freeFallThreshold) return false;
        float Ex = geomagnetic[0], Ey = geomagnetic[1], Ez = geomagnetic[2];
        float Hx = Ey * Az - Ez * Ay;
        float Hy = Ez * Ax - Ex * Az;
        float Hz = Ex * Ay - Ey * Ax;
        float normH = (float) Math.sqrt(Hx * Hx + Hy * Hy + Hz * Hz);
        if (normH < 0.1f) return false;
        float invH = 1.0f / normH;
        Hx *= invH; Hy *= invH; Hz *= invH;
        float invA = 1.0f / (float) Math.sqrt(normSqA);
        Ax *= invA; Ay *= invA; Az *= invA;
        float Mx = Ay * Hz - Az * Hy;
        float My = Az * Hx - Ax * Hz;
        float Mz = Ax * Hy - Ay * Hx;
        R[0] = Hx; R[1] = Hy; R[2] = Hz;
        R[3] = Mx; R[4] = My; R[5] = Mz;
        R[6] = Ax; R[7] = Ay; R[8] = Az;
        return true;
    }
    public static float[] getOrientation(float[] R, float[] values) {
        values[0] = (float) Math.atan2(R[1], R[4]);
        values[1] = (float) Math.asin(-R[7]);
        values[2] = (float) Math.atan2(-R[6], R[8]);
        return values;
    }
}`,
	"MotionEventChecks.java": `package dev.gofastr.nativeui;
import android.content.Context;
import android.hardware.Sensor;
import android.hardware.SensorEvent;
import android.hardware.SensorEventListener;
import android.hardware.SensorManager;
import android.os.Handler;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONObject;

public class MotionEventChecks {
    final Handler main = new Handler();
    final ArrayDeque<Runnable> control = new ArrayDeque<>();
    final ArrayDeque<Runnable> motionWaits = new ArrayDeque<>(), networkWaits = new ArrayDeque<>();
    final SensorManager manager = new SensorManager();
    final Context context = new Context(manager);
    final Sensor accelerometer = new Sensor(), gyroscope = new Sensor(), magnetometer = new Sensor(), barometer = new Sensor();
    final List<String> phases = new ArrayList<>();
    final List<JSONObject> changes = new ArrayList<>();
    long cursor = 1, accelerationLease, rotationLease, compassLease, barometerLease;
    boolean expired, legacyWatch;
    final MotionEventRelay motion = new MotionEventRelay("owner", this::call, main::post, control::add, motionWaits::add,
            sample -> MotionSensors.observe(context, main, Sensor.TYPE_ACCELEROMETER, sample),
            sample -> MotionSensors.observe(context, main, Sensor.TYPE_GYROSCOPE, sample),
            sample -> MotionSensors.observeCompass(context, main, sample),
            sample -> MotionSensors.observeBarometer(context, main, sample));
    boolean networkRegistered;
    final AppEventRelay relay = new AppEventRelay("owner", this::call, main::post, control::add, networkWaits::add, sample -> {
        networkRegistered = true;
        return () -> networkRegistered = false;
    }, null, null, null, motion);

    JSONObject call(JSONObject request) {
        check("owner".equals(request.optString("connection")), "owner connection");
        switch (request.optString("kind")) {
            case "lifecycle":
                phases.add(request.optString("lifecycle"));
                return JSON.object();
            case "network-interest":
                return JSON.object("networkWatch", JSON.object("generation", 2L, "active", true));
            case "motion-interest":
                if (expired) return JSON.object("error", JSON.object("code", "expired"));
                if (legacyWatch) {
                    return JSON.object("motionWatch", JSON.object("generation", cursor,
                            "accelerometer", accelerationLease, "gyroscope", rotationLease));
                }
                return JSON.object("motionWatch", JSON.object("generation", cursor,
                        "accelerometer", accelerationLease, "gyroscope", rotationLease,
                        "compass", compassLease, "barometer", barometerLease));
            case "motion-sample":
                changes.add(request);
                return JSON.object();
            default:
                throw new AssertionError(request);
        }
    }
    static void check(boolean condition, String description) {
        if (!condition) throw new AssertionError(description);
    }
    static void checkClose(double got, double want, double tolerance, String description) {
        if (!Double.isFinite(got) || Math.abs(got - want) > tolerance) {
            throw new AssertionError(description + ": got=" + got + " want=" + want);
        }
    }
    void deliver() { while (!control.isEmpty()) control.remove().run(); }
    void demand(long acceleration, long rotation, long compass, long pressure) {
        accelerationLease = acceleration;
        rotationLease = rotation;
        compassLease = compass;
        barometerLease = pressure;
        cursor++;
        check(motionWaits.size() == 1, "one motion wait across all sensors");
        motionWaits.remove().run();
        main.drain();
    }
    void run() {
        check(MotionSensors.available(new Context(null)).isEmpty(), "missing sensor service");
        check(MotionSensors.available(context).isEmpty(), "no sensor hardware");
        manager.sensors.put(Sensor.TYPE_MAGNETIC_FIELD, magnetometer);
        check(MotionSensors.available(context).isEmpty(), "magnetometer without accelerometer does not advertise compass");
        manager.sensors.clear();
        manager.sensors.put(Sensor.TYPE_PRESSURE, barometer);
        check(MotionSensors.available(context).equals(List.of("barometer")), "barometer alone");
        manager.sensors.clear();
        manager.sensors.put(Sensor.TYPE_GYROSCOPE, gyroscope);
        check(MotionSensors.available(context).equals(List.of("gyroscope")), "gyroscope alone");
        manager.sensors.clear();
        manager.sensors.put(Sensor.TYPE_ACCELEROMETER, accelerometer);
        check(MotionSensors.available(context).equals(List.of("accelerometer")), "accelerometer alone");
        manager.sensors.put(Sensor.TYPE_MAGNETIC_FIELD, magnetometer);
        check(MotionSensors.available(context).equals(List.of("accelerometer", "compass")), "accelerometer and magnetometer advertise compass");
        manager.sensors.put(Sensor.TYPE_PRESSURE, barometer);
        check(MotionSensors.available(context).equals(List.of("accelerometer", "compass", "barometer")), "compass and barometer together");
        manager.sensors.put(Sensor.TYPE_GYROSCOPE, gyroscope);
        check(MotionSensors.available(context).equals(List.of("accelerometer", "gyroscope", "compass", "barometer")) &&
              manager.registrations == 0, "discovery checks hardware without registering");

        relay.motionVisibility(true);
        relay.visibility(true);
        check(motionWaits.isEmpty(), "wait for foreground admission");
        deliver();
        main.drain();
        demand(0, 0, 0, 0);
        check(manager.listeners.isEmpty(), "foreground without demand has no listeners");
        demand(5, 0, 0, 0);
        SensorEventListener a = manager.singleListener(accelerometer);
        check(manager.listenerCount() == 1, "only accelerometer requested");
        demand(5, 6, 0, 0);
        SensorEventListener g = manager.singleListener(gyroscope);
        check(manager.singleListener(accelerometer) == a && manager.registrations == 2,
              "gyroscope demand preserves accelerometer listener");

        a.onSensorChanged(new SensorEvent(gyroscope, 1, 1, 2, 3));
        a.onSensorChanged(new SensorEvent(accelerometer, 1, Float.NaN, 2, 3));
        g.onSensorChanged(new SensorEvent(gyroscope, 0, 1, 2, 3));
        check(control.isEmpty(), "malformed and cross-sensor callbacks stay local");
        long nanos = 9_007_199_254_740_993L;
        a.onSensorChanged(new SensorEvent(accelerometer, nanos, 0, 2, 3));
        deliver();
        a.onSensorChanged(new SensorEvent(accelerometer, nanos + 1_000_000L, -1, 2, 3));
        deliver();
        check(changes.size() == 1, "delivery drops samples closer than 50 ms even with an empty queue");
        for (int i = 1; i <= 3; i++) a.onSensorChanged(new SensorEvent(accelerometer, nanos + i * 50_000_000L, i, 2, 3));
        a.onSensorChanged(new SensorEvent(accelerometer, nanos, -1, 2, 3));
        SensorEvent rotation = new SensorEvent(gyroscope, nanos, -0.5f, 2, 3);
        g.onSensorChanged(rotation);
        rotation.values[0] = 9;
        check(control.size() == 2, "one queued delivery per sensor");
        deliver();
        JSONObject accel = changes.get(1), gyro = changes.get(2);
        check(changes.size() == 3 && accel.optLong("eventGeneration") == 5 &&
              accel.optJSONObject("acceleration").optDouble("x") == 3 &&
              accel.optJSONObject("acceleration").optLong("timestampNanos") == nanos + 150_000_000L, "latest acceleration sample");
        check(gyro.optLong("eventGeneration") == 6 && gyro.optJSONObject("angularVelocity").optDouble("x") == -0.5 &&
              gyro.optJSONObject("angularVelocity").optLong("timestampNanos") == nanos, "copied angular velocity sample");

        a.onSensorChanged(new SensorEvent(accelerometer, nanos + 200_000_000L, 1, 2, 3));
        demand(0, 6, 0, 0);
        a.onSensorChanged(new SensorEvent(accelerometer, nanos + 101, 1, 2, 3));
        deliver();
        check(manager.removals == 1 && manager.singleListener(gyroscope) == g && changes.size() == 3,
              "last unsubscribe discards queued and late samples for that sensor");

        g.onSensorChanged(new SensorEvent(gyroscope, nanos + 50_000_000L, 1, 2, 3));
        relay.visibility(false);
        check(manager.listeners.isEmpty() && manager.removals == 2, "background releases listeners immediately");
        deliver();
        motionWaits.remove().run();
        main.drain();
        check(changes.size() == 3 && motionWaits.isEmpty(), "background drops pending delivery and poll");

        relay.visibility(true);
        deliver();
        main.drain();
        demand(0, 9, 0, 0);
        check(phases.equals(List.of("foreground", "background", "foreground")) &&
              manager.registrations == 3, "foreground resumes the requested sensor");
        g.onSensorChanged(new SensorEvent(gyroscope, nanos + 101, 1, 2, 3));
        check(control.isEmpty(), "old listener cannot publish after resume");
        manager.singleListener(gyroscope).onSensorChanged(new SensorEvent(gyroscope, nanos + 102, 1, 2, 3));
        expired = true;
        demand(0, 0, 0, 0);
        deliver();
        check(motionWaits.isEmpty() && manager.listeners.isEmpty() && manager.removals == 3 && changes.size() == 3,
              "Go owner loss releases listener and discards pending sample");

        expired = false;
        relay.visibility(false);
        relay.visibility(true);
        deliver();
        main.drain();
        demand(13, 14, 0, 0);
        manager.singleListener(accelerometer).onSensorChanged(new SensorEvent(accelerometer, nanos + 103, 1, 2, 3));
        relay.close();
        deliver();
        motionWaits.remove().run();
        main.drain();
        check(manager.listeners.isEmpty() && manager.removals == 5 && changes.size() == 3 && motionWaits.isEmpty(),
              "activity teardown releases both listeners and drops pending work");
    }
    void compassAndBarometer() {
        check(MotionSensors.normalizeDegrees(0.0) == 0.0 && Double.doubleToRawLongBits(MotionSensors.normalizeDegrees(-0.0)) == 0L,
              "normalizeDegrees clears negative zero");
        checkClose(MotionSensors.normalizeDegrees(-90.0), 270.0, 1e-9, "normalize -90");
        checkClose(MotionSensors.normalizeDegrees(-180.0), 180.0, 1e-9, "normalize -180");
        check(MotionSensors.normalizeDegrees(360.0) == 0.0 && MotionSensors.normalizeDegrees(-1e-17) == 0.0,
              "normalize 360 boundary into [0, 360)");
        check(Double.isNaN(MotionSensors.normalizeDegrees(Double.NaN)) &&
              Double.isNaN(MotionSensors.normalizeDegrees(Double.POSITIVE_INFINITY)), "normalize rejects non-finite");

        manager.sensors.put(Sensor.TYPE_ACCELEROMETER, accelerometer);
        manager.sensors.put(Sensor.TYPE_MAGNETIC_FIELD, magnetometer);
        manager.sensors.put(Sensor.TYPE_PRESSURE, barometer);

        // Partial compass registration failure must roll back the first sensor listener.
        manager.failRegistration = magnetometer;
        boolean threw = false;
        try { MotionSensors.observeCompass(context, main, sample -> {}); }
        catch (IllegalStateException expected) { threw = true; }
        manager.failRegistration = null;
        check(threw && manager.listeners.isEmpty() && manager.registrations == 1 && manager.removals == 1,
              "failed second registration unregisters first compass listener");

        relay.motionVisibility(true);
        relay.visibility(true);
        deliver();
        main.drain();

        // Legacy MotionWatch omitting compass/barometer leaves both unregistered.
        legacyWatch = true;
        demand(2, 0, 3, 4);
        check(manager.listenerCount() == 1 && manager.listeners.containsKey(accelerometer) &&
              !manager.listeners.containsKey(magnetometer) && !manager.listeners.containsKey(barometer),
              "legacy MotionWatch keeps compass and barometer unregistered");
        legacyWatch = false;

        // Request accelerometer, compass and barometer simultaneously.
        demand(2, 0, 7, 8);
        check(manager.listeners.get(accelerometer).size() == 2 &&
              manager.listeners.get(magnetometer).size() == 1 &&
              manager.listeners.get(barometer).size() == 1,
              "accelerometer and compass register independent listeners alongside barometer");

        SensorEventListener compass = manager.singleListener(magnetometer);
        SensorEventListener pressure = manager.singleListener(barometer);

        // Unsubscribing accelerometer leaves compass's accelerometer listener intact.
        demand(0, 0, 7, 8);
        check(manager.singleListener(accelerometer) == compass &&
              manager.singleListener(magnetometer) == compass &&
              manager.singleListener(barometer) == pressure,
              "unsubscribing accelerometer preserves compass and barometer listeners");

        long nanos = 5_000_000_000L;
        // Gravity alone produces no heading until magnetometer also reports.
        compass.onSensorChanged(new SensorEvent(accelerometer, nanos, 0f, 0f, 9.81f));
        check(control.isEmpty(), "compass waits for both accelerometer and magnetometer");

        // Malformed / cross-sensor compass callbacks are dropped without corrupting cached gravity.
        compass.onSensorChanged(new SensorEvent(barometer, nanos + 1, 0f, 30f, -40f));
        compass.onSensorChanged(new SensorEvent(magnetometer, 0, 0f, 30f, -40f));
        compass.onSensorChanged(new SensorEvent(magnetometer, nanos + 1, Float.NaN, 30f, -40f));
        compass.onSensorChanged(new SensorEvent(magnetometer, nanos + 1, 1f, 2f));
        check(control.isEmpty(), "malformed compass callbacks stay local");

        // Singular / gravity-free matrix rejections.
        compass.onSensorChanged(new SensorEvent(magnetometer, nanos + 1_000_000L, 0f, 0f, -40f));
        check(control.isEmpty(), "collinear vertical magnetic field is rejected");
        compass.onSensorChanged(new SensorEvent(accelerometer, nanos + 2_000_000L, 0f, 0f, 0f));
        compass.onSensorChanged(new SensorEvent(magnetometer, nanos + 3_000_000L, 0f, 30f, -40f));
        check(control.isEmpty(), "free-fall zero gravity is rejected");

        // Valid cardinal directions: North (0), East (90), South (180), West (270).
        compass.onSensorChanged(new SensorEvent(accelerometer, nanos + 10_000_000L, 0f, 0f, 9.81f));
        deliver();
        check(changes.size() == 1, "first valid compass sample delivered after rejection");
        JSONObject north = changes.get(0);
        check(north.optLong("eventGeneration") == 7 &&
              north.optJSONObject("heading").optLong("timestampNanos") == nanos + 10_000_000L, "north metadata");
        checkClose(north.optJSONObject("heading").optDouble("degrees"), 0.0, 1e-4, "north heading");

        // Throttling: sample 10 ms later is dropped even when queue is empty.
        compass.onSensorChanged(new SensorEvent(magnetometer, nanos + 20_000_000L, -30f, 0f, -40f));
        deliver();
        check(changes.size() == 1, "compass drops samples closer than 50 ms");

        // East (+90 deg) after 50 ms.
        compass.onSensorChanged(new SensorEvent(magnetometer, nanos + 60_000_000L, -30f, 0f, -40f));
        deliver();
        check(changes.size() == 2, "east compass sample delivered");
        checkClose(changes.get(1).optJSONObject("heading").optDouble("degrees"), 90.0, 1e-4, "east heading");

        // South (180 deg) then West (270 deg) queued before deliver -> latest replaces queued.
        compass.onSensorChanged(new SensorEvent(magnetometer, nanos + 110_000_000L, 0f, -30f, -40f));
        SensorEvent westEvent = new SensorEvent(magnetometer, nanos + 160_000_000L, 30f, 0f, -40f);
        compass.onSensorChanged(westEvent);
        westEvent.values[0] = -30f;
        check(control.size() == 1, "one queued compass delivery");
        deliver();
        check(changes.size() == 3 &&
              changes.get(2).optJSONObject("heading").optLong("timestampNanos") == nanos + 160_000_000L, "latest compass sample");
        checkClose(changes.get(2).optJSONObject("heading").optDouble("degrees"), 270.0, 1e-4, "west heading wrapped to [0, 360)");

        // Barometer: reject invalid values, throttle < 50 ms, coalesce queued samples, copy values.
        pressure.onSensorChanged(new SensorEvent(accelerometer, nanos, 1013.25f));
        pressure.onSensorChanged(new SensorEvent(barometer, 0, 1013.25f));
        pressure.onSensorChanged(new SensorEvent(barometer, nanos, Float.NaN));
        pressure.onSensorChanged(new SensorEvent(barometer, nanos, Float.POSITIVE_INFINITY));
        pressure.onSensorChanged(new SensorEvent(barometer, nanos, 0f));
        pressure.onSensorChanged(new SensorEvent(barometer, nanos, -1013.25f));
        pressure.onSensorChanged(new SensorEvent(barometer, nanos));
        check(control.isEmpty(), "malformed barometer callbacks stay local");

        SensorEvent baroEvent = new SensorEvent(barometer, nanos, 1013.25f);
        pressure.onSensorChanged(baroEvent);
        baroEvent.values[0] = 900f;
        deliver();
        check(changes.size() == 4 && changes.get(3).optLong("eventGeneration") == 8 &&
              changes.get(3).optJSONObject("pressure").optLong("timestampNanos") == nanos, "first barometer sample");
        checkClose(changes.get(3).optJSONObject("pressure").optDouble("hectopascals"), 1013.25, 1e-3, "copied barometer hPa");

        pressure.onSensorChanged(new SensorEvent(barometer, nanos + 10_000_000L, 1012.0f));
        deliver();
        check(changes.size() == 4, "barometer drops samples closer than 50 ms");

        pressure.onSensorChanged(new SensorEvent(barometer, nanos + 50_000_000L, 1011.5f));
        pressure.onSensorChanged(new SensorEvent(barometer, nanos + 100_000_000L, 1010.25f));
        check(control.size() == 1, "one queued barometer delivery");
        deliver();
        check(changes.size() == 5 &&
              changes.get(4).optJSONObject("pressure").optLong("timestampNanos") == nanos + 100_000_000L, "latest barometer sample");
        checkClose(changes.get(4).optJSONObject("pressure").optDouble("hectopascals"), 1010.25, 1e-3, "latest barometer hPa");

        // Unsubscribing compass removes both accelerometer and magnetometer listeners, leaving barometer active.
        compass.onSensorChanged(new SensorEvent(magnetometer, nanos + 220_000_000L, 0f, 30f, -40f));
        int removalsBefore = manager.removals;
        demand(0, 0, 0, 8);
        deliver();
        check(manager.removals == removalsBefore + 2 && manager.listenerCount() == 1 &&
              manager.singleListener(barometer) == pressure && changes.size() == 5,
              "unsubscribing compass removes both listeners and drops pending sample while preserving barometer");

        // Re-enable compass and verify onPause (motionVisibility(false)) releases all listeners immediately.
        demand(0, 0, 11, 8);
        check(manager.listenerCount() == 3, "compass (2) + barometer (1) active");
        manager.singleListener(barometer).onSensorChanged(new SensorEvent(barometer, nanos + 200_000_000L, 1009f));
        relay.motionVisibility(false);
        deliver();
        check(manager.listeners.isEmpty() && changes.size() == 5,
              "onPause releases compass and barometer listeners and discards queued samples");

        // Resume, re-register, and verify onStop (visibility(false)) and onDestroy (close) release all listeners.
        relay.motionVisibility(true);
        motionWaits.remove().run();
        main.drain();
        demand(0, 0, 12, 13);
        check(manager.listenerCount() == 3, "resume restores compass and barometer listeners");
        relay.visibility(false);
        check(manager.listeners.isEmpty(), "onStop releases compass and barometer listeners");
        motionWaits.remove().run();
        main.drain();

        relay.visibility(true);
        deliver();
        main.drain();
        demand(0, 0, 14, 15);
        check(manager.listenerCount() == 3, "foreground restores compass and barometer listeners");
        relay.close();
        check(manager.listeners.isEmpty(), "onDestroy releases compass and barometer listeners");
    }
    void pauseAndResume() {
        manager.sensors.put(Sensor.TYPE_ACCELEROMETER, accelerometer);
        manager.sensors.put(Sensor.TYPE_GYROSCOPE, gyroscope);
        relay.visibility(true);
        deliver();
        main.drain();
        check(networkWaits.size() == 1 && motionWaits.isEmpty(), "visible without focus only polls network");
        relay.motionVisibility(true);
        demand(2, 3, 0, 0);
        check(networkWaits.size() == 1 && manager.listenerCount() == 2,
              "pending network wait cannot delay either motion observer");
        networkWaits.remove().run();
        main.drain();
        check(networkRegistered, "the network observer registers independently");
        SensorEventListener old = manager.singleListener(accelerometer);
        old.onSensorChanged(new SensorEvent(accelerometer, 1, 1, 2, 3));
        relay.motionVisibility(false);
        check(manager.listeners.isEmpty() && manager.removals == 2 && networkRegistered,
              "pause releases both sensors without stopping network");
        deliver();
        check(changes.isEmpty(), "pause discards queued samples");

        relay.motionVisibility(true);
        motionWaits.remove().run();
        main.drain();
        demand(2, 3, 0, 0);
        check(manager.listenerCount() == 2 && manager.singleListener(accelerometer) != old,
              "resume requests demand and installs new listeners");
        old.onSensorChanged(new SensorEvent(accelerometer, 50_000_001, 1, 2, 3));
        deliver();
        check(changes.isEmpty(), "a listener from before pause cannot publish");
        relay.close();
        check(!networkRegistered && manager.listeners.isEmpty(), "close releases all observers");
    }
    public static void main(String[] args) {
        new MotionEventChecks().run();
        new MotionEventChecks().compassAndBarometer();
        new MotionEventChecks().pauseAndResume();
    }
}`,
}
