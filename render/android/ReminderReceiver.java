package dev.gofastr.nativeui;

import android.app.*;
import android.content.*;
import android.net.Uri;
import android.os.Build;
import android.util.Log;
import org.json.JSONObject;
import java.net.URI;
import java.text.SimpleDateFormat;
import java.util.*;

/** App-scoped local reminders. Inexact alarms need no special alarm permission. */
public final class ReminderReceiver extends BroadcastReceiver {
    private static final String CHANNEL = "gofastr.reminders";
    private static final String DELIVER = "gofastr.reminder";
    private static final long DAY = 24 * 60 * 60 * 1000L;
    private static final int MAX_WEBVIEW_PENDING = 64;

    static long firstTime(JSONObject request, long now) throws Exception {
        interval(request);
        SimpleDateFormat format = new SimpleDateFormat("yyyy-MM-dd HH:mm", Locale.ROOT);
        format.setLenient(false);
        String local = request.getString("date") + " " + request.getString("time");
        Date time = format.parse(local);
        if (time == null || !format.format(time).equals(local)) throw new IllegalArgumentException("This local time does not exist");
        if (time.getTime() <= now) throw new IllegalArgumentException("Choose a future reminder time");
        return time.getTime();
    }

    private static long interval(JSONObject request) {
        if (!request.has("repeat")) return 0;
        Object repeat = request.opt("repeat");
        if ("".equals(repeat)) return 0;
        if ("every-24-hours".equals(repeat)) return DAY;
        if ("every-7-days".equals(repeat)) return 7 * DAY;
        throw new IllegalArgumentException("Unsupported reminder repeat interval");
    }

    private static SharedPreferences store(Context context) {
        return context.getSharedPreferences(CHANNEL, Context.MODE_PRIVATE);
    }

    private static Uri.Builder reminderUri(Context context, String id) {
        return new Uri.Builder().scheme("gofastr-reminder").authority(context.getPackageName()).appendPath(id);
    }

    private static PendingIntent pending(Context context, String id, String occurrence, int flags) {
        Uri.Builder uri = reminderUri(context, id);
        // Older one-shot alarms and records have no occurrence segment.
        if (!occurrence.isEmpty()) uri.appendPath(occurrence);
        Intent intent = new Intent(context, ReminderReceiver.class).setAction(DELIVER).setData(uri.build());
        return PendingIntent.getBroadcast(context, 0, intent, flags | PendingIntent.FLAG_IMMUTABLE);
    }

    private static AlarmManager alarms(Context context) {
        return (AlarmManager) context.getSystemService(Context.ALARM_SERVICE);
    }

    private static NotificationManager notifications(Context context) {
        return (NotificationManager) context.getSystemService(Context.NOTIFICATION_SERVICE);
    }

    static boolean notificationsEnabled(Context context) {
        NotificationManager manager = notifications(context);
        if (!manager.areNotificationsEnabled()) return false;
        NotificationChannel channel = Build.VERSION.SDK_INT >= 26 ? manager.getNotificationChannel(CHANNEL) : null;
        return channel == null || channel.getImportance() != NotificationManager.IMPORTANCE_NONE;
    }

    private static void arm(Context context, String id, String occurrence, long when) {
        alarms(context).setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, when, pending(context, id, occurrence, 0));
    }

    private static void disarm(Context context, String id, String occurrence) {
        PendingIntent alarm = pending(context, id, occurrence, PendingIntent.FLAG_NO_CREATE);
        if (alarm != null) {
            alarms(context).cancel(alarm);
            alarm.cancel();
        }
    }

    private static void save(SharedPreferences store, String id, String value, String previous) {
        if (store.edit().putString(id, value).commit()) return;
        // SharedPreferences updates its in-memory state even if the disk write fails.
        store.edit().putString(id, previous).commit();
        throw new IllegalStateException("Cannot store reminder");
    }

    static boolean exists(Context context, String id) {
        return store(context).contains(id);
    }

    static void schedule(Context context, JSONObject request, long when) throws Exception {
        String id = request.getString("identifier");
        replaceAlarm(context, id, JSON.copy(request), when, store(context).getString(id, null));
    }

    static boolean scheduleWebView(Context context, JSONObject request, long when) throws Exception {
        SharedPreferences reminders = store(context);
        String id = request.getString("identifier");
        String previous = reminders.getString(id, null);
        if (previous == null && reminders.getAll().size() >= MAX_WEBVIEW_PENDING) return false;
        replaceAlarm(context, id, JSON.copy(request), when, previous);
        return true;
    }

    // Calls from Services and onReceive run on the main thread. Arm first so a
    // scheduling failure keeps the old alarm, and give every occurrence a distinct
    // immutable PendingIntent so queued broadcasts cannot deliver the new record.
    private static void replaceAlarm(Context context, String id, JSONObject next, long when, String previous) throws Exception {
        String oldOccurrence = previous == null ? "" : new JSONObject(previous).optString("occurrence");
        String occurrence = UUID.randomUUID().toString();
        next.put("occurrence", occurrence);
        next.put("when", when);
        try {
            arm(context, id, occurrence, when);
            save(store(context), id, next.toString(), previous);
        } catch (RuntimeException e) {
            disarm(context, id, occurrence);
            throw e;
        }
        if (previous != null) disarm(context, id, oldOccurrence);
    }

    static void cancel(Context context, String id) throws Exception {
        SharedPreferences store = store(context);
        String previous = store.getString(id, null);
        if (previous != null) {
            String occurrence = new JSONObject(previous).optString("occurrence");
            save(store, id, null, previous);
            disarm(context, id, occurrence);
        }
        notifications(context).cancel(id, 1);
    }

    private static long nextTime(long scheduled, long now, long interval) {
        return now + interval - (now - scheduled) % interval;
    }

    private static void restore(Context context, long now) {
        for (Map.Entry<String, ?> entry : store(context).getAll().entrySet()) {
            try {
                String id = entry.getKey();
                String value = (String) entry.getValue();
                JSONObject saved = new JSONObject(value);
                long when = saved.getLong("when");
                if (when > now) {
                    arm(context, id, saved.optString("occurrence"), when);
                } else {
                    long repeat = interval(saved);
                    if (repeat == 0) {
                        save(store(context), id, null, value);
                        disarm(context, id, saved.optString("occurrence"));
                    } else {
                        replaceAlarm(context, id, saved, nextTime(when, now, repeat), value);
                    }
                }
            } catch (Exception e) {
                Log.e("gofastr-native", "reminder restore failed", e);
            }
        }
    }

    @Override public void onReceive(Context context, Intent intent) {
        receive(context, intent, System.currentTimeMillis());
    }

    static void receive(Context context, Intent intent, long now) {
        if (Intent.ACTION_BOOT_COMPLETED.equals(intent.getAction()) || Intent.ACTION_MY_PACKAGE_REPLACED.equals(intent.getAction())) {
            restore(context, now);
            return;
        }
        if (!DELIVER.equals(intent.getAction()) || intent.getData() == null) return;
        List<String> path = intent.getData().getPathSegments();
        if (path.isEmpty() || path.size() > 2) return;
        String id = path.get(0);
        String occurrence = path.size() == 2 ? path.get(1) : "";
        String value = store(context).getString(id, null);
        if (value == null) return;
        try {
            JSONObject request = new JSONObject(value);
            if (!occurrence.equals(request.optString("occurrence"))) return;
            long when = request.getLong("when");
            if (when > now) {
                // The wall clock may have moved back since Android fired the alarm.
                arm(context, id, occurrence, when);
                return;
            }
            long repeat = interval(request);
            if (repeat == 0) {
                save(store(context), id, null, value);
                disarm(context, id, occurrence);
            } else {
                replaceAlarm(context, id, request, nextTime(when, now, repeat), value);
            }
            post(context, id, request);
        } catch (Exception e) {
            Log.e("gofastr-native", "reminder delivery failed", e);
        }
    }

    /** Returns only a local route from the notification tap intent. */
    public static String tapRoute(Context context, Intent intent) {
        if (intent == null || !intent.getBooleanExtra(DELIVER, false)) return null;
        Uri data = intent.getData();
        if (data == null || !"gofastr-reminder".equals(data.getScheme()) ||
                !context.getPackageName().equals(data.getAuthority())) return null;
        String route = intent.getStringExtra("route");
        if (route == null || route.length() > 4096 || !route.startsWith("/") || route.startsWith("//")) return null;
        try {
            URI parsed = URI.create(route);
            if (parsed.isAbsolute() || parsed.getRawAuthority() != null || parsed.getRawFragment() != null) return null;
            return parsed.toASCIIString();
        } catch (IllegalArgumentException invalid) { return null; }
    }

    private static void post(Context context, String id, JSONObject request) {
        if (!notificationsEnabled(context)) return;
        NotificationManager manager = notifications(context);
        if (Build.VERSION.SDK_INT >= 26) manager.createNotificationChannel(new NotificationChannel(CHANNEL, "Reminders", NotificationManager.IMPORTANCE_DEFAULT));
        Intent launch = context.getPackageManager().getLaunchIntentForPackage(context.getPackageName());
        if (launch == null) return;
        launch.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP | Intent.FLAG_ACTIVITY_CLEAR_TOP)
                .setData(reminderUri(context, id).build()).putExtra(DELIVER, true).putExtra("route", request.optString("route"));
        PendingIntent tap = PendingIntent.getActivity(context, 0, launch, PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);
        Notification.Builder builder = Build.VERSION.SDK_INT >= 26 ? new Notification.Builder(context, CHANNEL) : new Notification.Builder(context);
        builder.setSmallIcon(android.R.drawable.ic_popup_reminder).setContentTitle(request.optString("title"))
                .setContentText(request.optString("body")).setStyle(new Notification.BigTextStyle().bigText(request.optString("body")))
                .setAutoCancel(true).setContentIntent(tap);
        manager.notify(id, 1, builder.build());
    }
}
