package dev.gofastr.nativeui;

import android.Manifest;
import android.content.Context;
import android.content.pm.PackageManager;
import android.os.Build;
import org.json.JSONObject;

/** Synchronous WebView operations backed by the Android reminder receiver. Call on the UI thread. */
final class Reminders {
    private Reminders() {}

    static boolean available(Context context, String operation) {
        return context.getSystemService(Context.NOTIFICATION_SERVICE) != null &&
                ("status".equals(operation) || context.getSystemService(Context.ALARM_SERVICE) != null);
    }

    static boolean needsPermission(Context context) {
        return Build.VERSION.SDK_INT >= 33 &&
                context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED;
    }

    static JSONObject denied(JSONObject request) {
        return JSON.object("status", "denied", "permission", "denied",
                "identifier", request.optString("identifier"), "message", "Android has disabled reminder notifications.");
    }

    static JSONObject invalidTime() {
        return JSON.object("status", "failed", "message", "Choose a future reminder time that exists on this device.");
    }

    static long futureTime(JSONObject request) throws Exception {
        if (request.has("badgeCount")) throw new IllegalArgumentException("WebView reminders do not support badge counts");
        if (!request.isNull("attachment")) throw new IllegalArgumentException("WebView reminders do not support image attachments");
        if (!request.optString("repeat").isEmpty()) throw new IllegalArgumentException("WebView reminders are one-shot");
        if (request.has("actions") && request.opt("actions") != null && JSON.array(request, "actions").length() > 0) {
            throw new IllegalArgumentException("WebView reminders do not support actions");
        }
        return ReminderReceiver.firstTime(request, System.currentTimeMillis());
    }

    static JSONObject perform(Context context, JSONObject request) throws Exception {
        String operation = request.getString("operation");
        if (!available(context, operation)) return JSON.object("status", "unsupported");
        String id = request.getString("identifier");
        switch (operation) {
            case "status":
                String permission = enabled(context) ? "authorized" : "denied";
                String status = ReminderReceiver.exists(context, id) ? "Reminder is scheduled." : "No reminder is scheduled.";
                return JSON.object("status", "completed", "identifier", id, "permission", permission, "message", status);
            case "cancel":
                ReminderReceiver.cancel(context, id);
                return JSON.object("status", "completed", "identifier", id, "message", "Reminder cancelled.");
            case "schedule":
                if (!enabled(context)) return denied(request);
                long when;
                try { when = futureTime(request); }
                catch (Exception invalid) { return invalidTime(); }
                if (!ReminderReceiver.scheduleWebView(context, request, when)) {
                    return JSON.object("status", "failed", "message", "Cancel an existing reminder before adding another.");
                }
                return JSON.object("status", "completed", "identifier", id, "permission", "authorized",
                        "message", "Reminder scheduled. Android may delay delivery to save battery.");
            default:
                return JSON.object("status", "unsupported");
        }
    }

    private static boolean enabled(Context context) {
        return !needsPermission(context) && ReminderReceiver.notificationsEnabled(context);
    }
}
