package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.Context;
import android.content.pm.PackageManager;
import android.media.AudioAttributes;
import android.os.Build;
import android.os.VibrationAttributes;
import android.os.VibrationEffect;
import android.os.Vibrator;
import android.os.VibratorManager;
import android.view.HapticFeedbackConstants;
import android.view.View;
import android.view.Window;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.Iterator;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Android adapter for gofastr.haptics/v1. Without an intensity it plays View
 * haptic feedback, which follows the user's touch feedback setting and needs
 * no permission. An explicit intensity uses a VibrationEffect composition
 * (API 30+) or an amplitude-controlled one-shot (API 26+) and falls back to
 * View feedback when the vibrator cannot vary its strength.
 */
public final class GofastrHaptics implements Extensions.ServiceFactory {
    static final String CAPABILITY = "gofastr.haptics/v1";
    private static final Set<String> KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList("style", "intensity")));
    private static final Set<String> IMPACT = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "light", "medium", "heavy", "rigid", "soft")));
    private static final Set<String> STYLES = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "light", "medium", "heavy", "rigid", "soft", "selection", "success", "warning", "error")));

    public GofastrHaptics() {}

    @Override public Map<String, String> capabilities(ExtensionHost host) {
        boolean available = host != null && host.activity() != null;
        return Collections.singletonMap(CAPABILITY, available ? "available" : "unavailable");
    }

    @Override public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) {
        Activity activity = host == null ? null : host.activity();
        if (activity == null) {
            result.accept(status("unsupported", "Haptic feedback is unavailable."));
            return;
        }
        Request parsed;
        try {
            parsed = Request.parse(request);
        } catch (IllegalArgumentException invalid) {
            result.accept(status("failed", invalid.getMessage()));
            return;
        }
        boolean played;
        try {
            played = play(activity, parsed);
        } catch (RuntimeException error) {
            played = false;
        }
        try {
            JSONObject body = new JSONObject().put("played", played);
            result.accept(new JSONObject().put("status", "completed").put("result", body));
        } catch (JSONException impossible) {
            result.accept(status("failed", "Haptic feedback could not report its result."));
        }
    }

    static final class Request {
        final String style;
        /** Zero means the platform default. */
        final double intensity;

        private Request(String style, double intensity) {
            this.style = style;
            this.intensity = intensity;
        }

        static Request parse(JSONObject json) {
            if (json == null) throw new IllegalArgumentException("The haptics request is missing.");
            Iterator<String> keys = json.keys();
            while (keys.hasNext()) {
                if (!KEYS.contains(keys.next())) throw new IllegalArgumentException("The haptics request contains an unknown field.");
            }
            Object style = json.opt("style");
            if (!(style instanceof String) || !STYLES.contains(style)) {
                throw new IllegalArgumentException("The haptics style is invalid.");
            }
            double intensity = 0;
            if (json.has("intensity") && !json.isNull("intensity")) {
                Object raw = json.opt("intensity");
                if (!(raw instanceof Number)) throw new IllegalArgumentException("The haptics intensity is invalid.");
                intensity = ((Number) raw).doubleValue();
                if (Double.isNaN(intensity) || Double.isInfinite(intensity) || intensity < 0 || intensity > 1) {
                    throw new IllegalArgumentException("The haptics intensity must be between 0 and 1.");
                }
                if (intensity != 0 && !IMPACT.contains(style)) {
                    throw new IllegalArgumentException("Intensity applies only to impact styles.");
                }
            }
            return new Request((String) style, intensity);
        }
    }

    private static boolean play(Activity activity, Request request) {
        if (activity.isFinishing() || activity.isDestroyed()) return false;
        Window window = activity.getWindow();
        View view = window == null ? null : window.getDecorView();
        // Feedback for a screen that is not visible would surprise the user.
        if (view == null || !view.isAttachedToWindow() || !view.isShown()) return false;
        if (request.intensity > 0) {
            Boolean vibrated = vibrate(activity, request);
            if (vibrated != null) return vibrated;
        }
        return view.performHapticFeedback(feedbackConstant(request.style));
    }

    static int feedbackConstant(String style) {
        boolean r = Build.VERSION.SDK_INT >= Build.VERSION_CODES.R;
        switch (style) {
            case "light":
            case "selection":
                return HapticFeedbackConstants.CLOCK_TICK;
            case "soft":
                return HapticFeedbackConstants.KEYBOARD_TAP;
            case "rigid":
                return Build.VERSION.SDK_INT >= Build.VERSION_CODES.M
                    ? HapticFeedbackConstants.CONTEXT_CLICK : HapticFeedbackConstants.VIRTUAL_KEY;
            case "heavy":
            case "warning":
                return HapticFeedbackConstants.LONG_PRESS;
            case "success":
                return r ? HapticFeedbackConstants.CONFIRM : HapticFeedbackConstants.VIRTUAL_KEY;
            case "error":
                return r ? HapticFeedbackConstants.REJECT : HapticFeedbackConstants.LONG_PRESS;
            default:
                return HapticFeedbackConstants.VIRTUAL_KEY;
        }
    }

    /** Returns null when the device cannot vary strength, so the caller falls back to View feedback. */
    @SuppressWarnings("deprecation")
    private static Boolean vibrate(Activity activity, Request request) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return null;
        if (activity.checkSelfPermission(android.Manifest.permission.VIBRATE) != PackageManager.PERMISSION_GRANTED) return null;
        Vibrator vibrator = vibrator(activity);
        if (vibrator == null || !vibrator.hasVibrator()) return null;
        VibrationEffect effect = null;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            int primitive = "light".equals(request.style) || "soft".equals(request.style)
                ? VibrationEffect.Composition.PRIMITIVE_TICK : VibrationEffect.Composition.PRIMITIVE_CLICK;
            if (vibrator.areAllPrimitivesSupported(primitive)) {
                effect = VibrationEffect.startComposition().addPrimitive(primitive, (float) request.intensity).compose();
            }
        }
        if (effect == null && vibrator.hasAmplitudeControl()) {
            int amplitude = Math.max(1, Math.min(255, (int) Math.round(request.intensity * 255)));
            effect = VibrationEffect.createOneShot(durationMillis(request.style), amplitude);
        }
        if (effect == null) return null;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            vibrator.vibrate(effect, VibrationAttributes.createForUsage(VibrationAttributes.USAGE_TOUCH));
        } else {
            vibrator.vibrate(effect, new AudioAttributes.Builder()
                .setUsage(AudioAttributes.USAGE_ASSISTANCE_SONIFICATION)
                .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
                .build());
        }
        return Boolean.TRUE;
    }

    static long durationMillis(String style) {
        switch (style) {
            case "soft": return 12;
            case "light": return 10;
            case "rigid": return 15;
            case "heavy": return 30;
            default: return 20;
        }
    }

    @SuppressWarnings("deprecation")
    private static Vibrator vibrator(Activity activity) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            VibratorManager manager = (VibratorManager) activity.getSystemService(Context.VIBRATOR_MANAGER_SERVICE);
            return manager == null ? null : manager.getDefaultVibrator();
        }
        Object service = activity.getSystemService(Context.VIBRATOR_SERVICE);
        return service instanceof Vibrator ? (Vibrator) service : null;
    }

    private static JSONObject status(String status, String message) {
        JSONObject json = new JSONObject();
        try {
            json.put("status", status);
            if (message != null && !message.isEmpty()) json.put("message", message);
        } catch (JSONException ignored) {
        }
        return json;
    }
}
