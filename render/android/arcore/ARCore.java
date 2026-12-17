package dev.gofastr.nativeui;

import android.content.Intent;
import android.os.Handler;
import android.os.Looper;
import com.google.ar.core.ArCoreApk;
import dev.gofastr.nativeui.arcore.ARSessionActivity;
import org.json.JSONArray;
import org.json.JSONObject;
import java.util.Collections;
import java.util.Map;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Consumer;

public final class ARCore implements Extensions.ServiceFactory {
    public static void install() {
        Extensions.install("gofastr.arcore/v1", new ARCore());
    }

    @Override public Map<String,String> capabilities(ExtensionHost host) {
        return Collections.singletonMap("ar/v1", "available");
    }

    /** Direct calls without the admission flag count as not admitted. */
    @Override public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) {
        perform(host, request, false, null, result);
    }

    @Override public void perform(ExtensionHost host, JSONObject request, boolean admittedAction,
                                  Consumer<JSONObject> result) {
        perform(host, request, admittedAction, null, result);
    }

    /**
     * Runs an ar/v1 request. check shows no UI and runs without an admitted
     * action. place opens the AR screen, which can start the ARCore install
     * flow and the camera permission prompt, so it settles as cancelled unless
     * admittedAction says the request comes from a current foreground user action.
     */
    @Override public void perform(ExtensionHost host, JSONObject request, boolean admittedAction, Object owner,
                                  Consumer<JSONObject> result) {
        switch (request.optString("operation")) {
            case "check":
                check(host, result);
                break;
            case "place":
                if (!admittedAction) {
                    result.accept(Services.outcome("cancelled", "AR placement requires a user action."));
                    break;
                }
                GofastrActivity activity = (GofastrActivity)host.activity();
                activity.deviceServices().launchARActivity(new Intent(activity, ARSessionActivity.class), data -> {
                    if (data == null) {
                        result.accept(JSON.object("status", "cancelled"));
                        return;
                    }
                    String status = data.getStringExtra("status");
                    if (!"completed".equals(status)) {
                        result.accept(Services.outcome(status, data.getStringExtra("message")));
                        return;
                    }
                    float[] position = data.getFloatArrayExtra("position");
                    if (position == null || position.length != 3) {
                        result.accept(Services.outcome("failed", "The anchor position was not returned."));
                        return;
                    }
                    JSONArray coordinates = new JSONArray();
                    for (float coordinate : position) {
                        if (!Float.isFinite(coordinate)) {
                            result.accept(Services.outcome("failed", "The anchor position was invalid."));
                            return;
                        }
                        coordinates.put(Float.valueOf(coordinate));
                    }
                    result.accept(JSON.object("status", "completed", "ar", JSON.object("position", coordinates)));
                });
                break;
            default:
                result.accept(Services.outcome("failed", "Unknown AR operation."));
        }
    }

    private static void check(ExtensionHost host, Consumer<JSONObject> result) {
        Handler main = new Handler(Looper.getMainLooper());
        AtomicBoolean done = new AtomicBoolean();
        Consumer<String> complete = availability -> {
            if (done.compareAndSet(false, true)) {
                result.accept(JSON.object("status", "completed", "ar", JSON.object("availability", availability)));
            }
        };
        Runnable timeout = () -> complete.accept("unknown");
        main.postDelayed(timeout, 5000);
        try {
            ArCoreApk.getInstance().checkAvailabilityAsync(host.activity().getApplicationContext(), value -> main.post(() -> {
                main.removeCallbacks(timeout);
                complete.accept(availability(value));
            }));
        } catch (RuntimeException e) {
            main.removeCallbacks(timeout);
            complete.accept("unknown");
        }
    }

    private static String availability(ArCoreApk.Availability value) {
        switch (value) {
            case SUPPORTED_INSTALLED: return "ready";
            case SUPPORTED_NOT_INSTALLED: return "install-needed";
            case SUPPORTED_APK_TOO_OLD: return "update-needed";
            case UNSUPPORTED_DEVICE_NOT_CAPABLE: return "unsupported";
            default: return "unknown";
        }
    }
}
