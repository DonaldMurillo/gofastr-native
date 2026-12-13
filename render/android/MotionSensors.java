package dev.gofastr.nativeui;

import android.Manifest;
import android.content.Context;
import android.content.pm.PackageManager;
import android.hardware.Sensor;
import android.hardware.SensorEvent;
import android.hardware.SensorEventListener;
import android.hardware.SensorManager;
import android.os.Build;
import android.os.Handler;
import java.util.ArrayList;
import java.util.List;
import java.util.function.Consumer;
import org.json.JSONObject;

final class MotionSensors {
    static final String CAPABILITY = "motion/v1";
    static final String ACCELEROMETER = "accelerometer";
    static final String GYROSCOPE = "gyroscope";
    static final String COMPASS = "compass";
    static final String BAROMETER = "barometer";
    static final String STEPS = "steps";
    static final int STEP_PERMISSION_REQUEST = 412;
    static final long MAX_STEPS = 1_000_000_000L;
    static final String ACTIVITY_RECOGNITION_PERMISSION = Manifest.permission.ACTIVITY_RECOGNITION;
    private static final double MAX_RAW_STEPS = 9_000_000_000_000_000.0;
    private static final int SAMPLE_PERIOD_MICROS = 50_000;
    private static final long SAMPLE_PERIOD_NANOS = SAMPLE_PERIOD_MICROS * 1_000L;

    static List<String> available(Context context) {
        return available(context, false);
    }

    static List<String> available(Context context, boolean stepsEnabled) {
        SensorManager manager = manager(context);
        List<String> available = new ArrayList<>(5);
        if (manager == null) return available;
        boolean hasAccelerometer = manager.getDefaultSensor(Sensor.TYPE_ACCELEROMETER) != null;
        boolean hasMagnetometer = manager.getDefaultSensor(Sensor.TYPE_MAGNETIC_FIELD) != null;
        if (hasAccelerometer) available.add(ACCELEROMETER);
        if (manager.getDefaultSensor(Sensor.TYPE_GYROSCOPE) != null) available.add(GYROSCOPE);
        if (hasAccelerometer && hasMagnetometer) available.add(COMPASS);
        if (manager.getDefaultSensor(Sensor.TYPE_PRESSURE) != null) available.add(BAROMETER);
        if (stepsEnabled && manager.getDefaultSensor(Sensor.TYPE_STEP_COUNTER) != null) available.add(STEPS);
        return available;
    }

    static boolean requiresStepPermission() {
        return Build.VERSION.SDK_INT >= 29;
    }

    static boolean hasStepPermission(Context context) {
        if (!requiresStepPermission()) return true;
        return context != null
                && context.checkSelfPermission(ACTIVITY_RECOGNITION_PERMISSION) == PackageManager.PERMISSION_GRANTED;
    }

    static Runnable observe(Context context, Handler main, int type, Consumer<JSONObject> sample) {
        SensorManager manager = manager(context);
        Sensor sensor = manager == null ? null : manager.getDefaultSensor(type);
        if (sensor == null) throw new IllegalStateException("Motion sensor unavailable");
        SensorEventListener listener = new SensorEventListener() {
            private long lastTimestamp;

            @Override public void onSensorChanged(SensorEvent event) {
                if (event == null || event.sensor != sensor || event.timestamp <= lastTimestamp ||
                        event.values == null || event.values.length < 3) return;
                if (lastTimestamp != 0 && event.timestamp - lastTimestamp < SAMPLE_PERIOD_NANOS) return;
                float x = event.values[0], y = event.values[1], z = event.values[2];
                if (!Float.isFinite(x) || !Float.isFinite(y) || !Float.isFinite(z)) return;
                lastTimestamp = event.timestamp;
                sample.accept(JSON.object("x", x, "y", y, "z", z, "timestampNanos", event.timestamp));
            }

            @Override public void onAccuracyChanged(Sensor changed, int accuracy) {}
        };
        if (!manager.registerListener(listener, sensor, SAMPLE_PERIOD_MICROS, main)) {
            throw new IllegalStateException("Could not register motion sensor listener");
        }
        return () -> manager.unregisterListener(listener, sensor);
    }

    static Runnable observeCompass(Context context, Handler main, Consumer<JSONObject> sample) {
        SensorManager manager = manager(context);
        Sensor accelerometer = manager == null ? null : manager.getDefaultSensor(Sensor.TYPE_ACCELEROMETER);
        Sensor magnetometer = manager == null ? null : manager.getDefaultSensor(Sensor.TYPE_MAGNETIC_FIELD);
        if (accelerometer == null || magnetometer == null) throw new IllegalStateException("Compass sensors unavailable");
        SensorEventListener listener = new SensorEventListener() {
            private final float[] gravity = new float[3];
            private final float[] geomagnetic = new float[3];
            private final float[] rotation = new float[9];
            private final float[] orientation = new float[3];
            private boolean hasGravity, hasGeomagnetic;
            private long lastGravityTimestamp, lastGeomagneticTimestamp, lastSampleTimestamp;

            @Override public void onSensorChanged(SensorEvent event) {
                if (event == null || event.values == null || event.values.length < 3 || event.timestamp <= 0) return;
                if (event.sensor == accelerometer) {
                    if (event.timestamp <= lastGravityTimestamp) return;
                    float x = event.values[0], y = event.values[1], z = event.values[2];
                    if (!Float.isFinite(x) || !Float.isFinite(y) || !Float.isFinite(z)) return;
                    gravity[0] = x; gravity[1] = y; gravity[2] = z;
                    hasGravity = true;
                    lastGravityTimestamp = event.timestamp;
                } else if (event.sensor == magnetometer) {
                    if (event.timestamp <= lastGeomagneticTimestamp) return;
                    float x = event.values[0], y = event.values[1], z = event.values[2];
                    if (!Float.isFinite(x) || !Float.isFinite(y) || !Float.isFinite(z)) return;
                    geomagnetic[0] = x; geomagnetic[1] = y; geomagnetic[2] = z;
                    hasGeomagnetic = true;
                    lastGeomagneticTimestamp = event.timestamp;
                } else {
                    return;
                }
                if (!hasGravity || !hasGeomagnetic) return;
                long timestamp = Math.max(lastGravityTimestamp, lastGeomagneticTimestamp);
                if (timestamp <= lastSampleTimestamp) return;
                if (lastSampleTimestamp != 0 && timestamp - lastSampleTimestamp < SAMPLE_PERIOD_NANOS) return;
                if (!SensorManager.getRotationMatrix(rotation, null, gravity, geomagnetic)) return;
                SensorManager.getOrientation(rotation, orientation);
                double degrees = normalizeDegrees(Math.toDegrees(orientation[0]));
                if (!Double.isFinite(degrees) || degrees < 0.0 || degrees >= 360.0) return;
                lastSampleTimestamp = timestamp;
                sample.accept(JSON.object("degrees", degrees, "timestampNanos", timestamp));
            }

            @Override public void onAccuracyChanged(Sensor changed, int accuracy) {}
        };
        if (!manager.registerListener(listener, accelerometer, SAMPLE_PERIOD_MICROS, main)) {
            throw new IllegalStateException("Could not register compass accelerometer listener");
        }
        if (!manager.registerListener(listener, magnetometer, SAMPLE_PERIOD_MICROS, main)) {
            manager.unregisterListener(listener, accelerometer);
            throw new IllegalStateException("Could not register compass magnetometer listener");
        }
        return () -> {
            try { manager.unregisterListener(listener, accelerometer); }
            finally { manager.unregisterListener(listener, magnetometer); }
        };
    }

    static Runnable observeBarometer(Context context, Handler main, Consumer<JSONObject> sample) {
        SensorManager manager = manager(context);
        Sensor sensor = manager == null ? null : manager.getDefaultSensor(Sensor.TYPE_PRESSURE);
        if (sensor == null) throw new IllegalStateException("Barometer sensor unavailable");
        SensorEventListener listener = new SensorEventListener() {
            private long lastTimestamp;

            @Override public void onSensorChanged(SensorEvent event) {
                if (event == null || event.sensor != sensor || event.timestamp <= lastTimestamp ||
                        event.values == null || event.values.length < 1) return;
                if (lastTimestamp != 0 && event.timestamp - lastTimestamp < SAMPLE_PERIOD_NANOS) return;
                float hectopascals = event.values[0];
                if (!Float.isFinite(hectopascals) || hectopascals <= 0f) return;
                lastTimestamp = event.timestamp;
                sample.accept(JSON.object("hectopascals", (double) hectopascals, "timestampNanos", event.timestamp));
            }

            @Override public void onAccuracyChanged(Sensor changed, int accuracy) {}
        };
        if (!manager.registerListener(listener, sensor, SAMPLE_PERIOD_MICROS, main)) {
            throw new IllegalStateException("Could not register barometer sensor listener");
        }
        return () -> manager.unregisterListener(listener, sensor);
    }

    static Runnable observeSteps(Context context, Handler main, Consumer<JSONObject> sample) {
        return observeSteps(context, main, sample, null);
    }

    static Runnable observeSteps(Context context, Handler main, Consumer<JSONObject> sample,
                                 Consumer<Consumer<Boolean>> requestPermission) {
        SensorManager manager = manager(context);
        Sensor sensor = manager == null ? null : manager.getDefaultSensor(Sensor.TYPE_STEP_COUNTER);
        if (sensor == null) throw new IllegalStateException("Step counter sensor unavailable");
        if (hasStepPermission(context)) {
            return registerStepCounter(manager, sensor, main, sample);
        }
        if (requestPermission == null) {
            throw new SecurityException("Activity recognition permission denied");
        }
        final boolean[] cancelled = { false };
        final Runnable[] activeCancel = { null };
        requestPermission.accept(granted -> {
            if (cancelled[0] || !Boolean.TRUE.equals(granted) || !hasStepPermission(context)) return;
            try {
                activeCancel[0] = registerStepCounter(manager, sensor, main, sample);
            } catch (RuntimeException ignored) {
                // Permission revoked concurrently or sensor registration failed.
            }
        });
        return () -> {
            cancelled[0] = true;
            Runnable stop = activeCancel[0];
            activeCancel[0] = null;
            if (stop != null) stop.run();
        };
    }

    private static Runnable registerStepCounter(SensorManager manager, Sensor sensor, Handler main,
                                                Consumer<JSONObject> sample) {
        SensorEventListener listener = new SensorEventListener() {
            private long lastTimestamp;
            private boolean hasBaseline;
            private long lastRaw;
            private long deltaSteps;

            @Override public void onSensorChanged(SensorEvent event) {
                if (event == null || event.sensor != sensor || event.timestamp <= lastTimestamp ||
                        event.values == null || event.values.length < 1) return;
                if (lastTimestamp != 0 && event.timestamp - lastTimestamp < SAMPLE_PERIOD_NANOS) return;
                float raw = event.values[0];
                if (!Float.isFinite(raw) || raw < 0f || (double) raw > MAX_RAW_STEPS) return;
                long total = Math.round((double) raw);
                if (total < 0L) return;
                if (!hasBaseline) {
                    hasBaseline = true;
                    lastRaw = total;
                    deltaSteps = 0L;
                } else if (total < lastRaw) {
                    // Sensor counter reset or non-monotonic drop: re-anchor without a negative jump.
                    lastRaw = total;
                } else {
                    long increment = total - lastRaw;
                    if (increment > MAX_STEPS - deltaSteps) deltaSteps = MAX_STEPS;
                    else deltaSteps += increment;
                    lastRaw = total;
                }
                lastTimestamp = event.timestamp;
                sample.accept(JSON.object("steps", deltaSteps, "timestampNanos", event.timestamp));
            }

            @Override public void onAccuracyChanged(Sensor changed, int accuracy) {}
        };
        if (!manager.registerListener(listener, sensor, SAMPLE_PERIOD_MICROS, main)) {
            throw new IllegalStateException("Could not register step counter sensor listener");
        }
        return () -> manager.unregisterListener(listener, sensor);
    }

    static double normalizeDegrees(double raw) {
        if (!Double.isFinite(raw)) return Double.NaN;
        double degrees = ((raw % 360.0) + 360.0) % 360.0;
        if (degrees >= 360.0 || degrees == 0.0) degrees = 0.0;
        return degrees;
    }

    private static SensorManager manager(Context context) {
        return (SensorManager) context.getSystemService(Context.SENSOR_SERVICE);
    }

    private MotionSensors() {}
}
