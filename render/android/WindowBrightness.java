package dev.gofastr.nativeui;

import android.util.Log;
import android.view.Window;
import android.view.WindowManager;
import org.json.JSONObject;

/** Main-thread override for the current activity window and screen visit. */
final class WindowBrightness {
    static final String CAPABILITY = "window-brightness/v1";
    static final String SET = "set", RESET = "reset";
    static final long INELIGIBLE = -1;

    private long generation;
    private Window overridden;
    private float previous, applied;

    long generation() { return generation; }

    JSONObject perform(JSONObject request, Window window, long admittedGeneration) {
        if (admittedGeneration != generation || window == null) {
            return outcome("cancelled", "The screen no longer has window focus.");
        }
        try {
            switch (request.optString("operation")) {
                case SET:
                    Object percent = request.opt("percent");
                    if (!(percent instanceof Integer) || (int) percent < 0 || (int) percent > 100) {
                        return outcome("failed", "Enter a brightness from 0 to 100%.");
                    }
                    set(window, (int) percent / 100f);
                    return outcome("completed", "App window brightness set to " + percent + "%.");
                case RESET:
                    if (request.has("percent")) return outcome("failed", "Reset takes no brightness value.");
                    restore();
                    return outcome("completed", "App window brightness reset.");
                default:
                    return outcome("unsupported", "This brightness operation is unavailable.");
            }
        } catch (RuntimeException e) {
            Log.w("gofastr-native", "Window brightness operation failed", e);
            return outcome("failed", "Android could not change the app window brightness.");
        }
    }

    void invalidate() {
        generation++;
        try { restore(); }
        catch (RuntimeException e) { Log.w("gofastr-native", "Could not restore window brightness", e); }
    }

    private void set(Window window, float value) {
        if (overridden != null && overridden != window) restore();
        WindowManager.LayoutParams attributes = window.getAttributes();
        float current = attributes.screenBrightness;
        write(window, attributes, value);
        if (overridden == null || Float.compare(current, applied) != 0) previous = current;
        overridden = window;
        applied = value;
    }

    private void restore() {
        if (overridden == null) return;
        WindowManager.LayoutParams attributes = overridden.getAttributes();
        if (Float.compare(attributes.screenBrightness, applied) == 0) write(overridden, attributes, previous);
        overridden = null;
    }

    private static void write(Window window, WindowManager.LayoutParams attributes, float value) {
        float before = attributes.screenBrightness;
        attributes.screenBrightness = value;
        try { window.setAttributes(attributes); }
        catch (RuntimeException e) {
            attributes.screenBrightness = before;
            throw e;
        }
    }

    private static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}
