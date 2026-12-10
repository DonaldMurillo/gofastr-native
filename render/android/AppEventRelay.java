package dev.gofastr.nativeui;

import android.util.Log;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import java.util.function.Function;
import org.json.JSONObject;

/** Activity-owned event delivery. State changes and observer registration run on main. */
final class AppEventRelay {
    interface Call { JSONObject send(JSONObject request) throws Exception; }

    private final String connection;
    private final Call call;
    private final Executor main, control, waits;
    private final Function<Consumer<JSONObject>, Runnable> observe;
    private final MotionEventRelay motion;
    private boolean closed, visible, ready, waiting;
    private volatile long epoch;
    private long generation;
    private volatile Object observation;
    private Runnable cancel;

    AppEventRelay(String connection, Call call, Executor main, Executor control, Executor waits,
                  Function<Consumer<JSONObject>, Runnable> observe, MotionEventRelay motion) {
        this.connection = connection;
        this.call = call;
        this.main = main;
        this.control = control;
        this.waits = waits;
        this.observe = observe;
        this.motion = motion;
    }

    void visibility(boolean visible) {
        if (closed || (epoch != 0 && this.visible == visible)) return;
        this.visible = visible;
        ready = false;
        long current = ++epoch;
        generation = 0;
        stopObserver();
        if (motion != null) motion.stop();
        control.execute(() -> {
            JSONObject reply = send(JSON.object("kind", "lifecycle", "connection", connection,
                    "lifecycle", visible ? "foreground" : "background"));
            if (visible && (observe != null || motion != null) && reply != null && !reply.has("error")) {
                main.execute(() -> {
                    if (closed || current != epoch) return;
                    ready = true;
                    if (observe != null) poll();
                    if (motion != null) motion.foreground();
                });
            }
        });
    }

    private void poll() {
        if (closed || !ready || waiting) return;
        waiting = true;
        long current = epoch, cursor = generation;
        waits.execute(() -> {
            JSONObject reply = current == epoch
                    ? send(JSON.object("kind", "network-interest", "connection", connection, "eventGeneration", cursor))
                    : null;
            JSONObject demand = reply == null ? null : reply.optJSONObject("networkWatch");
            main.execute(() -> interest(current, demand));
        });
    }

    private void interest(long current, JSONObject demand) {
        waiting = false;
        if (closed || !ready) return;
        if (current != epoch) {
            poll();
            return;
        }
        if (demand == null) {
            stopObserver();
            return;
        }
        long next = demand.optLong("generation");
        if (next != generation) {
            stopObserver();
            generation = next;
            if (demand.optBoolean("active")) {
                Object lease = new Object();
                observation = lease;
                try {
                    cancel = observe.apply(status -> {
                        if (observation != lease) return;
                        control.execute(() -> {
                            if (observation == lease) send(JSON.object("kind", "network-change", "connection", connection,
                                    "eventGeneration", next, "networkChange", status));
                        });
                    });
                } catch (RuntimeException failure) {
                    observation = null;
                    Log.w("gofastr-native", "Could not observe network status", failure);
                }
            }
        }
        poll();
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
        epoch++;
        stopObserver();
        if (motion != null) motion.stop();
    }

    private void stopObserver() {
        observation = null;
        Runnable previous = cancel;
        cancel = null;
        if (previous == null) return;
        try { previous.run(); }
        catch (RuntimeException failure) { Log.w("gofastr-native", "Could not stop network observation", failure); }
    }
}
