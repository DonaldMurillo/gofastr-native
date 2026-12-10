import java.net.URI;
import java.text.SimpleDateFormat;
import java.util.*;

class ReminderProviderFixture {
    private static final int CAMERA = 403, MICROPHONE = 405, NOTIFICATION = 406;
    private static final long DAY = 86_400_000L;
    private static final String ID = "notes:one";
    private static final String DAILY = "every-24-hours", WEEKLY = "every-7-days";
    final Context host = new Context();
    JSONObject result;
    Runnable permissionGranted;

    // Receiver
    // Service
    void permissionsResult(int code, int[] grants) {
        // Permission result
    }

    void failed(Exception e) { throw new AssertionError(e); }
    void finish(JSONObject outcome) { result = outcome; }
    static JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); }

    public static void main(String[] args) throws Exception {
        TimeZone.setDefault(TimeZone.getTimeZone("UTC"));
        new ReminderProviderFixture().validationAndPermission();
        new ReminderProviderFixture().replaceCancelAndDelivery();
        new ReminderProviderFixture().restore();
    }

    void validationAndPermission() throws Exception {
        host.permission = false;
        notification(JSON.object("operation", "status", "identifier", ID));
        check("completed".equals(result.optString("status")) && host.prompts == 0, "status prompted");
        notification(JSON.object("operation", "cancel", "identifier", ID));
        check("completed".equals(result.optString("status")) && host.prompts == 0, "cancel prompted");

        JSONObject first = reminder("Original", DAILY);
        long when = ReminderReceiver.firstTime(first, 0);
        ReminderReceiver.schedule(host, first, when);
        Alarm original = alarm();
        reject(reminder("Invalid", "every-minute"), "Unsupported reminder repeat interval");
        reject(reminder("Wrong type", 24), "Unsupported reminder repeat interval");
        reject(reminder("Missing time", DAILY).put("date", "2000-01-01"), "Choose a future reminder time");
        TimeZone.setDefault(TimeZone.getTimeZone("America/New_York"));
        try {
            reject(reminder("DST gap", DAILY).put("date", "2100-03-14").put("time", "02:30"), "Unparseable date");
        } finally {
            TimeZone.setDefault(TimeZone.getTimeZone("UTC"));
        }
        check(host.prompts == 0 && original == alarm(), "invalid request prompted or replaced alarm");

        notification(reminder("Replacement", WEEKLY));
        check(host.prompts == 1 && original == alarm(), "schedule before permission was granted");
        permissionsResult(NOTIFICATION, new int[]{-1});
        check("denied".equals(result.optString("status")) && original == alarm(), "permission denial changed alarm");

        host.permission = true;
        host.notifications.enabled = false;
        notification(reminder("Replacement", WEEKLY));
        check("denied".equals(result.optString("status")) && original == alarm() && host.prompts == 1, "disabled notifications changed alarm");
    }

    void replaceCancelAndDelivery() throws Exception {
        JSONObject first = reminder("Original", DAILY);
        long when = ReminderReceiver.firstTime(first, 0);
        ReminderReceiver.schedule(host, first, when);
        Alarm original = alarm();
        String saved = host.prefs.getString(ID, "");
        host.alarms.fail = true;
        try {
            ReminderReceiver.schedule(host, reminder("Failed replacement", WEEKLY), when);
            throw new AssertionError("scheduling failure was ignored");
        } catch (IllegalStateException expected) {
            check(original == alarm() && saved.equals(host.prefs.getString(ID, "")), "failed replacement lost original alarm");
        }
        host.alarms.fail = false;
        host.prefs.failNext = true;
        try {
            ReminderReceiver.schedule(host, reminder("Failed save", WEEKLY), when);
            throw new AssertionError("failed store write was ignored");
        } catch (IllegalStateException expected) {
            check(original == alarm() && saved.equals(host.prefs.getString(ID, "")), "failed store write lost original alarm");
        }
        notification(reminder("Replacement", WEEKLY));
        check("completed".equals(result.optString("status")), "replacement rejected");
        Alarm replacement = alarm();
        check(replacement.when == when, "wrong first time");
        receive(original, when);
        check(host.notifications.posts == 0 && replacement == alarm(), "obsolete alarm delivered");
        receive(replacement, when + 15 * DAY);
        check(host.notifications.posts == 1 && "Replacement".equals(host.notifications.title)
            && "/notes/one".equals(host.notifications.tapRoute), "wrong notification or tap route");
        Alarm next = alarm();
        check(next.when == when + 21 * DAY, "late delivery shifted phase or replayed missed occurrences");
        receive(replacement, when + 21 * DAY);
        check(host.notifications.posts == 1 && next == alarm(), "duplicate delivered");

        host.notifications.enabled = false;
        receive(next, next.when);
        check(host.notifications.posts == 1 && alarm().when == when + 28 * DAY, "disabled notification interrupted repeat schedule");
        host.notifications.enabled = true;
        Alarm beforeCancel = alarm();
        notification(JSON.object("operation", "cancel", "identifier", "notes:other"));
        check(alarm() == beforeCancel, "cancel affected another identifier");
        notification(JSON.object("operation", "cancel", "identifier", ID));
        receive(beforeCancel, beforeCancel.when);
        check(host.alarms.active.isEmpty() && host.notifications.posts == 1
            && host.notifications.cancelled.equals(ID) && !ReminderReceiver.exists(host, ID), "cancel left the repeating reminder active");

        ReminderReceiver.schedule(host, first, when);
        Alarm repeating = alarm();
        notification(reminder("One shot", null));
        receive(repeating, when);
        check(host.notifications.posts == 1, "repeat delivered after replacement by one-shot");
        Alarm once = alarm();
        receive(once, when);
        receive(once, when);
        check(host.notifications.posts == 2 && "One shot".equals(host.notifications.title)
            && host.alarms.active.isEmpty() && !ReminderReceiver.exists(host, ID), "one-shot did not settle once");
    }

    void restore() throws Exception {
        JSONObject request = reminder("Repeating reminder", DAILY);
        long when = ReminderReceiver.firstTime(request, 0);
        ReminderReceiver.schedule(host, request, when);
        host.alarms.active.clear();
        ReminderReceiver.receive(host, new Intent(Intent.ACTION_BOOT_COMPLETED), when - 1);
        check(alarm().when == when, "boot lost future occurrence");
        Alarm missed = alarm();
        host.alarms.active.clear();
        ReminderReceiver.receive(host, new Intent(Intent.ACTION_MY_PACKAGE_REPLACED), when + DAY);
        receive(missed, when + DAY);
        check(alarm().when == when + 2 * DAY && host.notifications.posts == 0, "restore delivered a missed occurrence");

        ReminderReceiver.cancel(host, ID);
        // This is the original stored record and alarm URI, without a repeat or occurrence field.
        host.prefs.edit().putString(ID, reminder("Legacy one-shot", null).put("when", when).toString()).commit();
        ReminderReceiver.receive(host, new Intent(Intent.ACTION_BOOT_COMPLETED), when - 1);
        receive(alarm(), when);
        check(host.notifications.posts == 1 && "Legacy one-shot".equals(host.notifications.title)
            && host.alarms.active.isEmpty() && !ReminderReceiver.exists(host, ID), "old one-shot failed to restore and deliver");
        host.prefs.edit().putString(ID, reminder("Expired one-shot", null).put("when", when).toString()).commit();
        ReminderReceiver.receive(host, new Intent(Intent.ACTION_BOOT_COMPLETED), when + 1);
        check(!ReminderReceiver.exists(host, ID) && host.alarms.active.isEmpty(), "expired one-shot restored");
    }

    void reject(JSONObject request, String message) throws Exception {
        try {
            notification(request);
            throw new AssertionError("invalid schedule accepted");
        } catch (IllegalArgumentException | java.text.ParseException expected) {
            check(expected.getMessage().startsWith(message), expected.toString());
        }
    }

    Alarm alarm() {
        check(host.alarms.active.size() == 1, "expected one armed occurrence");
        return host.alarms.active.values().iterator().next();
    }

    void receive(Alarm alarm, long now) { ReminderReceiver.receive(host, alarm.intent, now); }

    static JSONObject reminder(String title, Object repeat) {
        JSONObject request = JSON.object("operation", "schedule", "identifier", ID, "title", title,
            "route", "/notes/one", "date", "2100-01-01", "time", "10:15");
        return repeat == null ? request : request.put("repeat", repeat);
    }

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    static class Manifest {
        static class permission { static final String POST_NOTIFICATIONS = "post-notifications"; }
    }
    static class Build { static class VERSION { static final int SDK_INT = 34; } }
    static class Log { static void e(String tag, String text, Exception e) { throw new AssertionError(text, e); } }
    static class android {
        static class R { static class drawable { static final int ic_popup_reminder = 1; } }
    }

    static class BroadcastReceiver { public void onReceive(Context context, Intent intent) {} }
    static class Context {
        static final int MODE_PRIVATE = 0;
        static final String ALARM_SERVICE = "alarm", NOTIFICATION_SERVICE = "notification";
        final SharedPreferences prefs = new SharedPreferences();
        final AlarmManager alarms = new AlarmManager();
        final NotificationManager notifications = new NotificationManager();
        final Map<List<String>, PendingIntent> broadcasts = new HashMap<>();
        boolean permission = true;
        int prompts;
        Object getSystemService(String service) { return ALARM_SERVICE.equals(service) ? alarms : notifications; }
        String getPackageName() { return "dev.gofastr.notes"; }
        PackageManager getPackageManager() { return new PackageManager(); }
        SharedPreferences getSharedPreferences(String name, int mode) { return prefs; }
        int checkSelfPermission(String name) { return permission ? 0 : -1; }
        void requestPermissions(String[] names, int code) {
            check(Arrays.equals(names, new String[]{Manifest.permission.POST_NOTIFICATIONS}) && code == NOTIFICATION, "unexpected permission");
            prompts++;
        }
    }
    static class PackageManager {
        static final int PERMISSION_GRANTED = 0;
        Intent getLaunchIntentForPackage(String pkg) { return new Intent("launch"); }
    }
    static class SharedPreferences {
        final Map<String, String> values = new HashMap<>();
        boolean failNext;
        Map<String, ?> getAll() { return new HashMap<>(values); }
        boolean contains(String id) { return values.containsKey(id); }
        String getString(String id, String fallback) { return values.getOrDefault(id, fallback); }
        Editor edit() { return new Editor(); }
        class Editor {
            String id, value;
            Editor putString(String key, String text) { id = key; value = text; return this; }
            boolean commit() {
                if (value == null) values.remove(id);
                else values.put(id, value);
                boolean ok = !failNext;
                failNext = false;
                return ok;
            }
        }
    }
    static class Uri {
        final List<String> path;
        final String scheme, authority;
        Uri(List<String> path, String scheme, String authority) {
            this.path = List.copyOf(path);
            this.scheme = scheme;
            this.authority = authority;
        }
        List<String> getPathSegments() { return path; }
        String getScheme() { return scheme; }
        String getAuthority() { return authority; }
        static class Builder {
            final List<String> path = new ArrayList<>();
            String scheme, authority;
            Builder authority(String value) { authority = value; return this; }
            Builder scheme(String value) { scheme = value; return this; }
            Builder appendPath(String value) { path.add(value); return this; }
            Uri build() { return new Uri(path, scheme, authority); }
        }
    }
    static class Intent {
        static final String ACTION_BOOT_COMPLETED = "boot", ACTION_MY_PACKAGE_REPLACED = "update";
        static final int FLAG_ACTIVITY_NEW_TASK = 1, FLAG_ACTIVITY_SINGLE_TOP = 2, FLAG_ACTIVITY_CLEAR_TOP = 4;
        String action;
        Uri data;
        final Map<String, Object> extras = new HashMap<>();
        Intent(String action) { this.action = action; }
        Intent(Context context, Class<?> receiver) {}
        Intent setAction(String value) { action = value; return this; }
        Intent setData(Uri value) { data = value; return this; }
        Intent setFlags(int value) { return this; }
        Intent putExtra(String key, Object value) { extras.put(key, value); return this; }
        String getAction() { return action; }
        Uri getData() { return data; }
        boolean getBooleanExtra(String key, boolean fallback) { return (boolean) extras.getOrDefault(key, fallback); }
        String getStringExtra(String key) { return (String) extras.get(key); }
    }
    static class PendingIntent {
        static final int FLAG_IMMUTABLE = 1, FLAG_UPDATE_CURRENT = 2, FLAG_NO_CREATE = 4;
        final Context context;
        final Intent intent;
        PendingIntent(Context context, Intent intent) { this.context = context; this.intent = intent; }
        static PendingIntent getBroadcast(Context context, int code, Intent intent, int flags) {
            check((flags & FLAG_IMMUTABLE) != 0, "mutable alarm");
            List<String> key = intent.data.path;
            if ((flags & FLAG_NO_CREATE) != 0) return context.broadcasts.get(key);
            return context.broadcasts.computeIfAbsent(key, ignored -> new PendingIntent(context, intent));
        }
        static PendingIntent getActivity(Context context, int code, Intent intent, int flags) {
            return new PendingIntent(context, intent);
        }
        void cancel() { context.broadcasts.remove(intent.data.path); }
    }
    static class Alarm {
        final Intent intent;
        final long when;
        Alarm(Intent intent, long when) { this.intent = intent; this.when = when; }
    }
    static class AlarmManager {
        static final int RTC_WAKEUP = 0;
        final Map<PendingIntent, Alarm> active = new HashMap<>();
        boolean fail;
        void setAndAllowWhileIdle(int type, long when, PendingIntent intent) {
            if (fail) throw new IllegalStateException("Alarm unavailable");
            check(type == RTC_WAKEUP, "wrong clock");
            active.put(intent, new Alarm(intent.intent, when));
        }
        void cancel(PendingIntent intent) { active.remove(intent); }
    }
    static class NotificationManager {
        static final int IMPORTANCE_NONE = 0, IMPORTANCE_DEFAULT = 3;
        boolean enabled = true;
        int posts;
        String title, tapRoute, cancelled;
        boolean areNotificationsEnabled() { return enabled; }
        NotificationChannel getNotificationChannel(String id) { return null; }
        void createNotificationChannel(NotificationChannel channel) {}
        void cancel(String id, int number) { cancelled = id; }
        void notify(String id, int number, Notification n) {
            check(ID.equals(id), "wrong notification owner");
            posts++;
            title = n.title;
            tapRoute = (String) n.tap.intent.extras.get("route");
        }
    }
    static class NotificationChannel {
        final int importance;
        NotificationChannel(String id, String name, int importance) { this.importance = importance; }
        int getImportance() { return importance; }
    }
    static class Notification {
        String title;
        PendingIntent tap;
        static class BigTextStyle { BigTextStyle bigText(String value) { return this; } }
        static class Builder {
            final Notification value = new Notification();
            Builder(Context c) {}
            Builder(Context c, String channel) {}
            Builder setSmallIcon(int icon) { return this; }
            Builder setContentTitle(String title) { value.title = title; return this; }
            Builder setContentText(String body) { return this; }
            Builder setStyle(BigTextStyle style) { return this; }
            Builder setAutoCancel(boolean cancel) { return this; }
            Builder setContentIntent(PendingIntent tap) { value.tap = tap; return this; }
            Notification build() { return value; }
        }
    }
    static class JSONObject {
        static final List<Map<String, Object>> encoded = new ArrayList<>();
        final Map<String, Object> values;
        JSONObject() { values = new HashMap<>(); }
        JSONObject(String text) { values = new HashMap<>(encoded.get(Integer.parseInt(text))); }
        JSONObject put(String key, Object value) { values.put(key, value); return this; }
        boolean has(String key) { return values.containsKey(key); }
        Object opt(String key) { return values.get(key); }
        String optString(String key) { return String.valueOf(values.getOrDefault(key, "")); }
        String getString(String key) { return (String) values.get(key); }
        long getLong(String key) { return (long) values.get(key); }
        @Override public String toString() {
            encoded.add(new HashMap<>(values));
            return String.valueOf(encoded.size() - 1);
        }
    }
    static class JSON {
        static JSONObject copy(JSONObject value) { return new JSONObject(value.toString()); }
        static JSONObject object(Object... pairs) {
            JSONObject object = new JSONObject();
            for (int i = 0; i < pairs.length; i += 2) object.put((String) pairs[i], pairs[i+1]);
            return object;
        }
    }
}
