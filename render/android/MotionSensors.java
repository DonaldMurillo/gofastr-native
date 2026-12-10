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
    private static final int SAMPLE_PERIOD_MICROS = 50_000;
    private static final long SAMPLE_PERIOD_NANOS = SAMPLE_PERIOD_MICROS * 1_000L;

    static List<String> available(Context context) {
        SensorManager manager = manager(context);
        List<String> available = new ArrayList<>(2);
        if (manager == null) return available;
        if (manager.getDefaultSensor(Sensor.TYPE_ACCELEROMETER) != null) available.add(ACCELEROMETER);
        if (manager.getDefaultSensor(Sensor.TYPE_GYROSCOPE) != null) available.add(GYROSCOPE);
        return available;
    }

    static Runnable observe(Context context, Handler main, int type, Consumer<JSONObject> sample) {
        SensorManager manager = manager(context);
        Sensor sensor = manager == null ? null : manager.getDefaultSensor(type);
        if (sensor == null) throw new IllegalStateException("Motion sensor unavailable");
        SensorEventListener listener = new SensorEventListener() {
            private long lastTimestamp;

            @Override public void onSensorChanged(SensorEvent event) {
                if (event.sensor != sensor || event.timestamp <= lastTimestamp || event.values.length < 3) return;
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

    private static SensorManager manager(Context context) {
        return (SensorManager) context.getSystemService(Context.SENSOR_SERVICE);
    }

    private MotionSensors() {}
}
