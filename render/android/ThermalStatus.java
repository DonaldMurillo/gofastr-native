package dev.gofastr.nativeui;

import android.content.Context;
import android.os.Build;
import android.os.PowerManager;
import java.util.function.Consumer;
import org.json.JSONObject;

final class ThermalStatus {
    private static final int UNKNOWN = -1;

    private static PowerManager power(Context context) {
        if (Build.VERSION.SDK_INT < 29) return null;
        return (PowerManager) context.getSystemService(Context.POWER_SERVICE);
    }

    static boolean available(Context context) {
        return power(context) != null;
    }

    static JSONObject snapshot(Context context, JSONObject request) {
        if (request.length() != 1) throw new IllegalArgumentException("Thermal snapshot has no arguments");
        PowerManager power = power(context);
        if (power == null) return JSON.object("status", "unsupported", "message", "Thermal status is unavailable.");
        return JSON.object("status", "completed", "deviceInfo",
                JSON.object("thermal", Api29.snapshot(Api29.read(power))));
    }

    /** Registration, delivery and cancellation run on main. */
    static Runnable observe(Context context, Consumer<JSONObject> changed) {
        PowerManager power = power(context);
        if (power != null) return Api29.observe(power, changed);
        changed.accept(JSON.object("pressure", "unknown"));
        return null;
    }

    // Keep references to the API 29 listener and methods behind the SDK check.
    private static final class Api29 {
        static int read(PowerManager power) {
            try { return power.getCurrentThermalStatus(); }
            catch (RuntimeException failure) { return UNKNOWN; }
        }

        static JSONObject snapshot(int status) {
            return JSON.object("pressure", pressure(status));
        }

        private static String pressure(int status) {
            switch (status) {
                case PowerManager.THERMAL_STATUS_NONE: return "none";
                case PowerManager.THERMAL_STATUS_LIGHT: return "light";
                case PowerManager.THERMAL_STATUS_MODERATE: return "moderate";
                case PowerManager.THERMAL_STATUS_SEVERE: return "severe";
                case PowerManager.THERMAL_STATUS_CRITICAL: return "critical";
                case PowerManager.THERMAL_STATUS_EMERGENCY: return "emergency";
                case PowerManager.THERMAL_STATUS_SHUTDOWN: return "shutdown";
                default: return "unknown";
            }
        }

        static Runnable observe(PowerManager power, Consumer<JSONObject> changed) {
            class Observer implements PowerManager.OnThermalStatusChangedListener {
                private String previous;
                private boolean stopped;

                @Override public void onThermalStatusChanged(int status) {
                    if (stopped) return;
                    String current = pressure(status);
                    if (current.equals(previous)) return;
                    previous = current;
                    changed.accept(JSON.object("pressure", current));
                }

                void close() {
                    if (stopped) return;
                    stopped = true;
                    power.removeThermalStatusListener(this);
                }
            }

            Observer observer = new Observer();
            // Read before registration so a queued registration callback never
            // precedes the snapshot in time. Android delivers callbacks on main.
            int initial = read(power);
            try { power.addThermalStatusListener(observer); }
            catch (RuntimeException failure) {
                observer.onThermalStatusChanged(UNKNOWN);
                return null;
            }
            try { observer.onThermalStatusChanged(initial); }
            catch (RuntimeException failure) {
                observer.close();
                throw failure;
            }
            return observer::close;
        }
    }
}
