package dev.gofastr.nativeui;

import android.Manifest;
import android.app.NotificationManager;
import android.content.Context;
import android.content.pm.PackageManager;
import android.os.Build;
import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.Locale;
import org.json.JSONObject;

/** Synchronous operations shared by both Android renderers. Call on the UI thread. */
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
        SimpleDateFormat format = new SimpleDateFormat("yyyy-MM-dd HH:mm", Locale.ROOT);
        format.setLenient(false);
        String local = request.getString("date") + " " + request.getString("time");
        Date time = format.parse(local);
        if (time == null || !format.format(time).equals(local) || time.getTime() <= System.currentTimeMillis()) {
            throw new IllegalArgumentException("Choose a future reminder time that exists on this device.");
        }
        return time.getTime();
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
                if (!ReminderReceiver.schedule(context, request, when)) {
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
