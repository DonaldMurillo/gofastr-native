package dev.gofastr.nativeui;

import android.util.Log;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import java.util.function.Function;
import org.json.JSONObject;

/** One interest wait per activity and one bounded delivery slot per sensor. */
final class MotionEventRelay {
    private final String connection;
    private final AppEventRelay.Call call;
    private final Executor main, control, waits;
    private final Stream accelerometer, gyroscope, compass, barometer;
    private boolean ready, waiting;
    private volatile long epoch;
    private long generation;

    MotionEventRelay(String connection, AppEventRelay.Call call, Executor main, Executor control, Executor waits,
                     Function<Consumer<JSONObject>, Runnable> observeAcceleration,
                     Function<Consumer<JSONObject>, Runnable> observeAngularVelocity,
                     Function<Consumer<JSONObject>, Runnable> observeHeading,
                     Function<Consumer<JSONObject>, Runnable> observePressure) {
        this.connection = connection;
        this.call = call;
        this.main = main;
        this.control = control;
        this.waits = waits;
        accelerometer = new Stream("acceleration", observeAcceleration);
        gyroscope = new Stream("angularVelocity", observeAngularVelocity);
        compass = new Stream("heading", observeHeading);
        barometer = new Stream("pressure", observePressure);
    }

    void foreground() {
        ready = true;
        poll();
    }

    void stop() {
        ready = false;
        epoch++;
        generation = 0;
        accelerometer.update(0);
        gyroscope.update(0);
        compass.update(0);
        barometer.update(0);
    }

    private void poll() {
        if (!ready || waiting) return;
        waiting = true;
        long current = epoch, cursor = generation;
        waits.execute(() -> {
            JSONObject reply = current == epoch ? send(JSON.object("kind", "motion-interest", "connection", connection,
                    "eventGeneration", cursor)) : null;
            JSONObject demand = reply == null ? null : reply.optJSONObject("motionWatch");
            main.execute(() -> interest(current, demand));
        });
    }

    private void interest(long current, JSONObject demand) {
        waiting = false;
        if (!ready) return;
        if (current == epoch) {
            if (demand == null) {
                stop();
                return;
            }
            generation = demand.optLong("generation");
            accelerometer.update(demand.optLong("accelerometer"));
            gyroscope.update(demand.optLong("gyroscope"));
            compass.update(demand.optLong("compass"));
            barometer.update(demand.optLong("barometer"));
        }
        poll();
    }

    private JSONObject send(JSONObject request) {
        try { return call.send(request); }
        catch (Exception failure) {
            Log.w("gofastr-native", "Could not deliver motion event", failure);
            return null;
        }
    }

    private final class Stream {
        private final String field;
        private final Function<Consumer<JSONObject>, Runnable> observe;
        private long lease;
        private Object observer;
        private JSONObject pending;
        private boolean queued;
        private Runnable cancel;

        Stream(String field, Function<Consumer<JSONObject>, Runnable> observe) {
            this.field = field;
            this.observe = observe;
        }

        void update(long next) {
            Object token;
            synchronized (this) {
                if (lease == next || observe == null) return;
                token = next == 0 ? null : new Object();
                lease = next;
                observer = token;
                pending = null;
            }
            if (cancel != null) {
                try { cancel.run(); }
                catch (RuntimeException failure) { Log.w("gofastr-native", "Could not stop motion observation", failure); }
                cancel = null;
            }
            if (next != 0) {
                try { cancel = observe.apply(sample -> offer(token, sample)); }
                catch (RuntimeException failure) {
                    synchronized (this) {
                        observer = null;
                        pending = null;
                    }
                    Log.w("gofastr-native", "Could not start motion observation", failure);
                }
            }
        }

        private synchronized void offer(Object token, JSONObject sample) {
            if (observer != token) return;
            pending = sample;
            if (queued) return;
            queued = true;
            control.execute(this::deliver);
        }

        private void deliver() {
            long observedLease;
            JSONObject sample;
            synchronized (this) {
                observedLease = lease;
                sample = pending;
                pending = null;
                queued = false;
            }
            if (sample != null) send(JSON.object("kind", "motion-sample", "connection", connection,
                    "eventGeneration", observedLease, field, sample));
        }
    }
}
