package dev.gofastr.nativeui;

import android.util.Log;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import java.util.function.Function;
import org.json.JSONObject;

/** Activity-owned event delivery. State changes and observer registration run on main. */
final class AppEventRelay {
    interface Call { JSONObject send(JSONObject request) throws Exception; }
    interface GeofenceRelay {
        void start();
        void foreground(boolean resumed);
        void stop();
    }

    private final String connection;
    private final Call call;
    private final Executor main, control, waits;
    private final Observation network, battery, thermal, locale, audioRoute, audioInterruption;
    private final MotionEventRelay motion;
    private final GeofenceRelay geofences;
    private boolean closed, visible, ready, motionVisible, audioVisible, audioReady;
    private volatile long epoch, audioEpoch;

    AppEventRelay(String connection, Call call, Executor main, Executor control, Executor waits,
                  Function<Consumer<JSONObject>, Runnable> observeNetwork,
                  Function<Consumer<JSONObject>, Runnable> observeBattery,
                  Function<Consumer<JSONObject>, Runnable> observeThermal,
                  Function<Consumer<JSONObject>, Runnable> observeLocale, MotionEventRelay motion) {
        this(connection, call, main, control, waits, observeNetwork, observeBattery, observeThermal, observeLocale, motion, null);
    }

    AppEventRelay(String connection, Call call, Executor main, Executor control, Executor waits,
                  Function<Consumer<JSONObject>, Runnable> observeNetwork,
                  Function<Consumer<JSONObject>, Runnable> observeBattery,
                  Function<Consumer<JSONObject>, Runnable> observeThermal,
                  Function<Consumer<JSONObject>, Runnable> observeLocale, MotionEventRelay motion,
                  GeofenceRelay geofences) {
        this(connection, call, main, control, waits, observeNetwork, observeBattery, observeThermal, observeLocale,
                motion, waits, null, null, geofences);
    }

    AppEventRelay(String connection, Call call, Executor main, Executor control, Executor waits,
                  Function<Consumer<JSONObject>, Runnable> observeNetwork,
                  Function<Consumer<JSONObject>, Runnable> observeBattery,
                  Function<Consumer<JSONObject>, Runnable> observeThermal,
                  Function<Consumer<JSONObject>, Runnable> observeLocale, MotionEventRelay motion,
                  Executor audioWaits,
                  Function<Consumer<JSONObject>, Runnable> observeAudioRoute,
                  Function<Consumer<JSONObject>, Runnable> observeAudioInterruption, GeofenceRelay geofences) {
        this.connection = connection;
        this.call = call;
        this.main = main;
        this.control = control;
        this.waits = waits;
        network = new Observation("network", "network", waits, false, observeNetwork);
        battery = new Observation("battery", "battery", waits, false, observeBattery);
        thermal = new Observation("thermal", "thermal", waits, false, observeThermal);
        locale = new Observation("locale", "locale", waits, false, observeLocale);
        audioRoute = new Observation("audio-route", "audioRoute", audioWaits, true, observeAudioRoute);
        audioInterruption = new Observation("audio-interruption", "audioInterruption", audioWaits, true, observeAudioInterruption);
        this.motion = motion;
        this.geofences = geofences;
    }

    void audioVisibility(boolean visible) {
        if (closed || audioVisible == visible) return;
        audioVisible = visible;
        if (ready) sendAudioVisibility();
    }

    private void sendAudioVisibility() {
        if (audioRoute.observe == null && audioInterruption.observe == null) return;
        resetAudio();
        long current = audioEpoch;
        boolean resumed = audioVisible;
        control.execute(() -> {
            JSONObject reply = send(JSON.object("kind", "audio-visibility", "connection", connection,
                    "lifecycle", resumed ? "foreground" : "background"));
            if (resumed && reply != null && !reply.has("error")) {
                main.execute(() -> {
                    if (closed || current != audioEpoch) return;
                    audioReady = true;
                    audioRoute.poll();
                    audioInterruption.poll();
                });
            }
        });
    }

    private void resetAudio() {
        audioReady = false;
        audioEpoch++;
        audioRoute.reset();
        audioInterruption.reset();
    }

    void motionVisibility(boolean visible) {
        if (closed || motionVisible == visible) return;
        motionVisible = visible;
        if (motion == null) return;
        if (visible && ready) motion.foreground();
        else motion.stop();
    }

    void visibility(boolean visible) {
        if (closed || (epoch != 0 && this.visible == visible)) return;
        this.visible = visible;
        ready = false;
        long current = ++epoch;
        network.reset();
        battery.reset();
        thermal.reset();
        locale.reset();
        resetAudio();
        if (motion != null) motion.stop();
        if (geofences != null) geofences.stop();
        control.execute(() -> {
            JSONObject reply = send(JSON.object("kind", "lifecycle", "connection", connection,
                    "lifecycle", visible ? "foreground" : "background"));
            if (visible && reply != null && !reply.has("error")) {
                main.execute(() -> {
                    if (closed || current != epoch) return;
                    ready = true;
                    network.poll();
                    battery.poll();
                    thermal.poll();
                    locale.poll();
                    if (audioVisible) sendAudioVisibility();
                    if (motion != null && motionVisible) motion.foreground();
                    if (geofences != null) geofences.start();
                });
            }
        });
    }

    private final class Observation {
        private final String kind, fieldPrefix;
        private final Executor waitPool;
        private final boolean requireResumed;
        private final Function<Consumer<JSONObject>, Runnable> observe;
        private long generation;
        private boolean waiting;
        private volatile Object lease;
        private Runnable cancel;

        Observation(String kind, String fieldPrefix, Executor waitPool, boolean requireResumed,
                    Function<Consumer<JSONObject>, Runnable> observe) {
            this.kind = kind;
            this.fieldPrefix = fieldPrefix;
            this.waitPool = waitPool;
            this.requireResumed = requireResumed;
            this.observe = observe;
        }

        private boolean canRun() {
            return !closed && ready && (!requireResumed || audioReady);
        }

        private long observationEpoch() {
            return requireResumed ? audioEpoch : epoch;
        }

        void poll() {
            if (observe == null || !canRun() || waiting) return;
            waiting = true;
            long current = observationEpoch(), cursor = generation;
            waitPool.execute(() -> {
                JSONObject reply = current == observationEpoch()
                        ? send(JSON.object("kind", kind + "-interest", "connection", connection, "eventGeneration", cursor))
                        : null;
                JSONObject demand = reply == null ? null : reply.optJSONObject(fieldPrefix + "Watch");
                main.execute(() -> interest(current, demand));
            });
        }

        private void interest(long current, JSONObject demand) {
            waiting = false;
            if (!canRun()) return;
            if (current != observationEpoch()) {
                poll();
                return;
            }
            if (demand == null) {
                stop();
                return;
            }
            long next = demand.optLong("generation");
            if (next != generation) {
                stop();
                generation = next;
                if (demand.optBoolean("active")) start(next);
            }
            poll();
        }

        private void start(long next) {
            Object currentLease = new Object();
            lease = currentLease;
            try {
                cancel = observe.apply(status -> {
                    if (lease != currentLease) return;
                    control.execute(() -> {
                        if (lease == currentLease) send(JSON.object("kind", kind + "-change", "connection", connection,
                                "eventGeneration", next, fieldPrefix + "Change", status));
                    });
                });
            } catch (RuntimeException failure) {
                lease = null;
                Log.w("gofastr-native", "Could not observe " + kind + " status", failure);
            }
        }

        void reset() {
            generation = 0;
            stop();
        }

        private void stop() {
            lease = null;
            Runnable previous = cancel;
            cancel = null;
            if (previous == null) return;
            try { previous.run(); }
            catch (RuntimeException failure) { Log.w("gofastr-native", "Could not stop " + kind + " observation", failure); }
        }
    }

    private JSONObject send(JSONObject request) {
        try { return call.send(request); }
        catch (Exception failure) {
            Log.w("gofastr-native", "Could not deliver app event", failure);
            return null;
        }
    }

    void close() {
        closed = true;
        audioVisible = false;
        epoch++;
        network.reset();
        battery.reset();
        thermal.reset();
        locale.reset();
        resetAudio();
        if (motion != null) motion.stop();
        if (geofences != null) geofences.stop();
    }
}
