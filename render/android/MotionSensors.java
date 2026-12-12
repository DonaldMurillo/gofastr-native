package dev.gofastr.nativeui;

import android.content.Context;
import android.hardware.Sensor;
import android.hardware.SensorEvent;
import android.hardware.SensorEventListener;
import android.hardware.SensorManager;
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
    private static final int SAMPLE_PERIOD_MICROS = 50_000;
    private static final long SAMPLE_PERIOD_NANOS = SAMPLE_PERIOD_MICROS * 1_000L;

    static List<String> available(Context context) {
        SensorManager manager = manager(context);
        List<String> available = new ArrayList<>(4);
        if (manager == null) return available;
        boolean hasAccelerometer = manager.getDefaultSensor(Sensor.TYPE_ACCELEROMETER) != null;
        boolean hasMagnetometer = manager.getDefaultSensor(Sensor.TYPE_MAGNETIC_FIELD) != null;
        if (hasAccelerometer) available.add(ACCELEROMETER);
        if (manager.getDefaultSensor(Sensor.TYPE_GYROSCOPE) != null) available.add(GYROSCOPE);
        if (hasAccelerometer && hasMagnetometer) available.add(COMPASS);
        if (manager.getDefaultSensor(Sensor.TYPE_PRESSURE) != null) available.add(BAROMETER);
        return available;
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
