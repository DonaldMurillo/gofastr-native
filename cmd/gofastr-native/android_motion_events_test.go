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
    public static final int TYPE_ACCELEROMETER = 1, TYPE_GYROSCOPE = 4;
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
import java.util.HashMap;
import java.util.Map;
public class SensorManager {
    public final Map<Integer,Sensor> sensors = new HashMap<>();
    public final Map<Sensor,SensorEventListener> listeners = new HashMap<>();
    public int registrations, removals;
    public Sensor getDefaultSensor(int type) { return sensors.get(type); }
    public boolean registerListener(SensorEventListener listener, Sensor sensor, int period, Handler handler) {
        if (period != 50_000 || handler == null) throw new AssertionError("sampling arguments");
        if (listeners.putIfAbsent(sensor, listener) != null) throw new AssertionError("duplicate listener");
        registrations++;
        return true;
    }
    public void unregisterListener(SensorEventListener listener, Sensor sensor) {
        if (!listeners.remove(sensor, listener)) throw new AssertionError("removed wrong listener");
        removals++;
        listener.onSensorChanged(new SensorEvent(sensor, 1, 1, 2, 3));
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
    final Sensor accelerometer = new Sensor(), gyroscope = new Sensor();
    final List<String> phases = new ArrayList<>();
    final List<JSONObject> changes = new ArrayList<>();
    long cursor = 1, accelerationLease, rotationLease;
    boolean expired;
    final MotionEventRelay motion = new MotionEventRelay("owner", this::call, main::post, control::add, motionWaits::add,
            sample -> MotionSensors.observe(context, main, Sensor.TYPE_ACCELEROMETER, sample),
            sample -> MotionSensors.observe(context, main, Sensor.TYPE_GYROSCOPE, sample));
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
                return JSON.object("motionWatch", JSON.object("generation", cursor,
                        "accelerometer", accelerationLease, "gyroscope", rotationLease));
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
    void deliver() { while (!control.isEmpty()) control.remove().run(); }
    void demand(long acceleration, long rotation) {
        accelerationLease = acceleration;
        rotationLease = rotation;
        cursor++;
        check(motionWaits.size() == 1, "one motion wait across both sensors");
        motionWaits.remove().run();
        main.drain();
    }
    void run() {
        check(MotionSensors.available(new Context(null)).isEmpty(), "missing sensor service");
        check(MotionSensors.available(context).isEmpty(), "no sensor hardware");
        manager.sensors.put(Sensor.TYPE_GYROSCOPE, gyroscope);
        check(MotionSensors.available(context).equals(List.of("gyroscope")), "gyroscope alone");
        manager.sensors.clear();
        manager.sensors.put(Sensor.TYPE_ACCELEROMETER, accelerometer);
        check(MotionSensors.available(context).equals(List.of("accelerometer")), "accelerometer alone");
        manager.sensors.put(Sensor.TYPE_GYROSCOPE, gyroscope);
        check(MotionSensors.available(context).equals(List.of("accelerometer", "gyroscope")) &&
              manager.registrations == 0, "discovery checks hardware without registering");

        relay.motionVisibility(true);
        relay.visibility(true);
        check(motionWaits.isEmpty(), "wait for foreground admission");
        deliver();
        main.drain();
        demand(0, 0);
        check(manager.listeners.isEmpty(), "foreground without demand has no listeners");
        demand(5, 0);
        SensorEventListener a = manager.listeners.get(accelerometer);
        check(a != null && manager.listeners.size() == 1, "only accelerometer requested");
        demand(5, 6);
        SensorEventListener g = manager.listeners.get(gyroscope);
        check(g != null && manager.listeners.get(accelerometer) == a && manager.registrations == 2,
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
        demand(0, 6);
        a.onSensorChanged(new SensorEvent(accelerometer, nanos + 101, 1, 2, 3));
        deliver();
        check(manager.removals == 1 && manager.listeners.get(gyroscope) == g && changes.size() == 3,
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
        demand(0, 9);
        check(phases.equals(List.of("foreground", "background", "foreground")) &&
              manager.registrations == 3, "foreground resumes the requested sensor");
        g.onSensorChanged(new SensorEvent(gyroscope, nanos + 101, 1, 2, 3));
        check(control.isEmpty(), "old listener cannot publish after resume");
        manager.listeners.get(gyroscope).onSensorChanged(new SensorEvent(gyroscope, nanos + 102, 1, 2, 3));
        expired = true;
        demand(0, 0);
        deliver();
        check(motionWaits.isEmpty() && manager.listeners.isEmpty() && manager.removals == 3 && changes.size() == 3,
              "Go owner loss releases listener and discards pending sample");

        expired = false;
        relay.visibility(false);
        relay.visibility(true);
        deliver();
        main.drain();
        demand(13, 14);
        manager.listeners.get(accelerometer).onSensorChanged(new SensorEvent(accelerometer, nanos + 103, 1, 2, 3));
        relay.close();
        deliver();
        motionWaits.remove().run();
        main.drain();
        check(manager.listeners.isEmpty() && manager.removals == 5 && changes.size() == 3 && motionWaits.isEmpty(),
              "activity teardown releases both listeners and drops pending work");
    }
    void pauseAndResume() {
        manager.sensors.put(Sensor.TYPE_ACCELEROMETER, accelerometer);
        manager.sensors.put(Sensor.TYPE_GYROSCOPE, gyroscope);
        relay.visibility(true);
        deliver();
        main.drain();
        check(networkWaits.size() == 1 && motionWaits.isEmpty(), "visible without focus only polls network");
        relay.motionVisibility(true);
        demand(2, 3);
        check(networkWaits.size() == 1 && manager.listeners.size() == 2,
              "pending network wait cannot delay either motion observer");
        networkWaits.remove().run();
        main.drain();
        check(networkRegistered, "the network observer registers independently");
        SensorEventListener old = manager.listeners.get(accelerometer);
        old.onSensorChanged(new SensorEvent(accelerometer, 1, 1, 2, 3));
        relay.motionVisibility(false);
        check(manager.listeners.isEmpty() && manager.removals == 2 && networkRegistered,
              "pause releases both sensors without stopping network");
        deliver();
        check(changes.isEmpty(), "pause discards queued samples");

        relay.motionVisibility(true);
        motionWaits.remove().run();
        main.drain();
        demand(2, 3);
        check(manager.listeners.size() == 2 && manager.listeners.get(accelerometer) != old,
              "resume requests demand and installs new listeners");
        old.onSensorChanged(new SensorEvent(accelerometer, 50_000_001, 1, 2, 3));
        deliver();
        check(changes.isEmpty(), "a listener from before pause cannot publish");
        relay.close();
        check(!networkRegistered && manager.listeners.isEmpty(), "close releases all observers");
    }
    public static void main(String[] args) {
        new MotionEventChecks().run();
        new MotionEventChecks().pauseAndResume();
    }
}`,
}
