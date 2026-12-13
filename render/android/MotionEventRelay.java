package dev.gofastr.nativeui;

import android.util.Log;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import java.util.function.Function;
import org.json.JSONObject;

/** One interest wait per activity and one bounded delivery slot per sensor. */
final class MotionEventRelay {
    private static final long MAX_STEPS = 1_000_000_000L;
    private final String connection;
    private final AppEventRelay.Call call;
    private final Executor main, control, waits;
    private final Stream accelerometer, gyroscope, compass, barometer, steps;
    private boolean ready, waiting;
    private volatile long epoch;
    private long generation;

    MotionEventRelay(String connection, AppEventRelay.Call call, Executor main, Executor control, Executor waits,
                     Function<Consumer<JSONObject>, Runnable> observeAcceleration,
                     Function<Consumer<JSONObject>, Runnable> observeAngularVelocity,
                     Function<Consumer<JSONObject>, Runnable> observeHeading,
                     Function<Consumer<JSONObject>, Runnable> observePressure) {
        this(connection, call, main, control, waits, observeAcceleration, observeAngularVelocity, observeHeading,
                observePressure, null);
    }

    MotionEventRelay(String connection, AppEventRelay.Call call, Executor main, Executor control, Executor waits,
                     Function<Consumer<JSONObject>, Runnable> observeAcceleration,
                     Function<Consumer<JSONObject>, Runnable> observeAngularVelocity,
                     Function<Consumer<JSONObject>, Runnable> observeHeading,
                     Function<Consumer<JSONObject>, Runnable> observePressure,
                     Function<Consumer<JSONObject>, Runnable> observeSteps) {
        this.connection = connection;
        this.call = call;
        this.main = main;
        this.control = control;
        this.waits = waits;
        accelerometer = new Stream("acceleration", observeAcceleration, false);
        gyroscope = new Stream("angularVelocity", observeAngularVelocity, false);
        compass = new Stream("heading", observeHeading, false);
        barometer = new Stream("pressure", observePressure, false);
        steps = new Stream("stepCount", observeSteps, true);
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
        steps.update(0);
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
            steps.update(demand.optLong("steps"));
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
        private final boolean monotonicSteps;
        private long lease;
        private long carriedLease;
        private long carriedSteps;
        private long leaseBaseSteps;
        private Object observer;
        private JSONObject pending;
        private boolean queued;
        private Runnable cancel;

        Stream(String field, Function<Consumer<JSONObject>, Runnable> observe, boolean monotonicSteps) {
            this.field = field;
            this.observe = observe;
            this.monotonicSteps = monotonicSteps;
        }

        void update(long next) {
            Object token;
            long baseOffset = 0L;
            synchronized (this) {
                if (lease == next || observe == null) return;
                token = next == 0 ? null : new Object();
                lease = next;
                observer = token;
                pending = null;
                if (monotonicSteps && next != 0) {
                    if (next == carriedLease) {
                        baseOffset = carriedSteps;
                    } else {
                        carriedLease = next;
                        carriedSteps = 0L;
                    }
                    leaseBaseSteps = baseOffset;
                }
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
            if (observer != token || sample == null) return;
            if (monotonicSteps) {
                long delta = sample.optLong("steps");
                if (delta < 0L) return;
                long total = delta > MAX_STEPS - leaseBaseSteps ? MAX_STEPS : leaseBaseSteps + delta;
                if (total > carriedSteps) carriedSteps = total;
                sample = JSON.object("steps", carriedSteps, "timestampNanos", sample.optLong("timestampNanos"));
            }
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
