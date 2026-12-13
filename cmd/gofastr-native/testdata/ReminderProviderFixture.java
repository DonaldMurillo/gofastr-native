import java.io.*;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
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
        new ReminderProviderFixture().notificationActions();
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

    void notificationActions() throws Exception {
        JSONArray threeActions = actionsArray(
            action("open", "Open note", "/notes/one"),
            action("snooze_15", "Snooze 15m", "/notes/one?action=snooze"),
            action("done:1", "Mark done", "/notes/one/complete")
        );
        JSONObject base = reminder("Action reminder", DAILY).put("actions", threeActions);
        long when = ReminderReceiver.firstTime(base, 0);
        ReminderReceiver.schedule(host, base, when);
        Alarm original = alarm();

        // Invalid actions are rejected before prompting or replacing the armed alarm.
        reject(reminder("Too many", null).put("actions", actionsArray(
            action("a1", "One", "/a"), action("a2", "Two", "/b"),
            action("a3", "Three", "/c"), action("a4", "Four", "/d")
        )), "Too many reminder actions");
        reject(reminder("Duplicate id", null).put("actions", actionsArray(
            action("dup", "One", "/a"), action("dup", "Two", "/b")
        )), "Invalid reminder action identifier");
        reject(reminder("Bad id", null).put("actions", actionsArray(
            action("bad/id", "One", "/a")
        )), "Invalid reminder action identifier");
        reject(reminder("Empty label", null).put("actions", actionsArray(
            action("open", "   ", "/a")
        )), "Invalid reminder action label");
        reject(reminder("Control label", null).put("actions", actionsArray(
            action("open", "Open\nnow", "/a")
        )), "Invalid reminder action label");
        reject(reminder("External route", null).put("actions", actionsArray(
            action("open", "Open", "https://example.com/a")
        )), "Invalid reminder action route");
        reject(reminder("Fragment route", null).put("actions", actionsArray(
            action("open", "Open", "/notes/one#top")
        )), "Invalid reminder action route");
        reject(reminder("Non-array actions", null).put("actions", "open"), "Invalid reminder actions");
        for (Object count : new Object[]{-1, 10000, 1.5, "3"}) {
            reject(reminder("Bad badge", null).put("badgeCount", count), "Invalid reminder badgeCount");
        }
        for (Object placeholder : new Object[]{" ", "x".repeat(49), "a\nb", 1}) {
            JSONObject reply = action("reply", "Reply", "/a").put("reply", JSON.object("placeholder", placeholder));
            reject(reminder("Bad input", null).put("actions", actionsArray(reply)), "Invalid reminder reply placeholder");
        }
        JSONObject input = JSON.object("placeholder", "Reply", "maxBytes", 1025);
        reject(reminder("Bad limit", null).put("actions", actionsArray(action("reply", "Reply", "/a").put("reply", input))),
            "Invalid reminder maxBytes");
        check(original == alarm() && host.prompts == 0, "invalid actions disturbed armed reminder");

        // Delivery attaches all three Notification.Actions with distinct non-zero request codes.
        receive(original, when);
        check(host.notifications.posts == 1 && host.notifications.last != null, "action reminder did not post");
        Notification firstPosted = host.notifications.last;
        check(firstPosted.tap.requestCode == 0, "body tap must use request code 0");
        check(firstPosted.actions.size() == 3, "expected 3 actions, got " + firstPosted.actions.size());
        Set<Integer> seenCodes = new HashSet<>();
        seenCodes.add(firstPosted.tap.requestCode);
        String[] wantIds = {"open", "snooze_15", "done:1"};
        String[] wantLabels = {"Open note", "Snooze 15m", "Mark done"};
        String[] wantRoutes = {"/notes/one", "/notes/one?action=snooze", "/notes/one/complete"};
        for (int i = 0; i < 3; i++) {
            Notification.Action a = firstPosted.actions.get(i);
            check(wantLabels[i].equals(a.title), "wrong action label at " + i);
            check((a.actionIntent.flags & PendingIntent.FLAG_IMMUTABLE) != 0, "mutable action PendingIntent");
            check((a.actionIntent.flags & PendingIntent.FLAG_UPDATE_CURRENT) != 0, "action PendingIntent missing UPDATE_CURRENT");
            check(a.actionIntent.requestCode > 0 && seenCodes.add(a.actionIntent.requestCode), "colliding action request code");
            check(wantRoutes[i].equals(ReminderReceiver.tapRoute(host, a.actionIntent.intent)), "wrong tapRoute at " + i);
            check(wantIds[i].equals(ReminderReceiver.tapAction(host, a.actionIntent.intent)), "wrong tapAction at " + i);
        }
        check(ReminderReceiver.tapAction(host, firstPosted.tap.intent) == null, "body tap reported an action id");
        check("/notes/one".equals(ReminderReceiver.tapRoute(host, firstPosted.tap.intent)), "body tap route broken");

        // Different reminder identifiers also produce distinct action request codes.
        for (int i = 0; i < 3; i++) {
            check(ReminderReceiver.actionRequestCode("notes:one", i) != ReminderReceiver.actionRequestCode("notes:two", i),
                "different reminder identifiers collided on request code " + i);
        }

        // Tapping an action cancels the displayed notification without disarming the next repeat.
        host.notifications.cancelled = null;
        Alarm nextRepeat = alarm();
        ReminderReceiver.dismissNotification(host, firstPosted.actions.get(1).actionIntent.intent);
        check(ID.equals(host.notifications.cancelled) && alarm() == nextRepeat, "action dismiss failed or disarmed repeat");

        // Spoofed/invalid intents are rejected by tapRoute, tapAction and dismissNotification.
        host.notifications.cancelled = null;
        Intent wrongScheme = new Intent("launch").setData(new Uri.Builder().scheme("https").authority(host.getPackageName()).appendPath(ID).build())
            .putExtra("gofastr.reminder", true).putExtra("route", "/notes/one");
        Intent wrongHost = new Intent("launch").setData(new Uri.Builder().scheme("gofastr-reminder").authority("other.pkg").appendPath(ID).build())
            .putExtra("gofastr.reminder", true).putExtra("route", "/notes/one");
        Intent badIndex = new Intent("launch").setData(new Uri.Builder().scheme("gofastr-reminder").authority(host.getPackageName()).appendPath(ID).appendPath("action").appendPath("9").build())
            .putExtra("gofastr.reminder", true).putExtra("gofastr.reminder.action", "open").putExtra("route", "/notes/one");
        Intent missingActionId = new Intent("launch").setData(new Uri.Builder().scheme("gofastr-reminder").authority(host.getPackageName()).appendPath(ID).appendPath("action").appendPath("0").build())
            .putExtra("gofastr.reminder", true).putExtra("route", "/notes/one");
        Intent externalRoute = new Intent("launch").setData(new Uri.Builder().scheme("gofastr-reminder").authority(host.getPackageName()).appendPath(ID).appendPath("action").appendPath("0").build())
            .putExtra("gofastr.reminder", true).putExtra("gofastr.reminder.action", "open").putExtra("route", "https://evil.example/x");
        for (Intent bogus : new Intent[]{wrongScheme, wrongHost, badIndex, missingActionId, externalRoute}) {
            check(ReminderReceiver.tapRoute(host, bogus) == null, "accepted spoofed intent");
            check(ReminderReceiver.tapAction(host, bogus) == null, "accepted spoofed action");
            ReminderReceiver.dismissNotification(host, bogus);
            check(host.notifications.cancelled == null, "spoofed intent dismissed notification");
        }

        // Repeating reschedule and reboot restore retain persisted action buttons.
        host.alarms.active.clear();
        ReminderReceiver.receive(host, new Intent(Intent.ACTION_BOOT_COMPLETED), nextRepeat.when - 1);
        Alarm restored = alarm();
        receive(restored, nextRepeat.when);
        check(host.notifications.posts == 2 && host.notifications.last.actions.size() == 3
            && "Snooze 15m".equals(host.notifications.last.actions.get(1).title), "restore/repeat lost action buttons");

        // Cancel cleans up persisted reminder record (including actions) and notification.
        notification(JSON.object("operation", "cancel", "identifier", ID));
        check(!ReminderReceiver.exists(host, ID) && host.alarms.active.isEmpty() && ID.equals(host.notifications.cancelled),
            "cancel did not clean up reminder with actions");
    }

    static JSONObject action(String id, String label, String route) {
        return JSON.object("id", id, "label", label, "route", route);
    }

    static JSONArray actionsArray(JSONObject... items) {
        JSONArray array = new JSONArray();
        for (JSONObject item : items) array.put(item);
        return array;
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
    static class Log {
        static void w(String tag, String text, Throwable e) {}
        static void e(String tag, String text, Exception e) { throw new AssertionError(text, e); }
    }
    static class Base64 {
        static final int NO_WRAP = 2;
        static byte[] decode(String input, int flags) { return java.util.Base64.getDecoder().decode(input); }
    }
    static class Bitmap {
        enum Config { ARGB_8888 }
        final int width, height;
        Bitmap(int width, int height) { this.width = width; this.height = height; }
        int getWidth() { return width; }
        int getHeight() { return height; }
        void recycle() {}
    }
    static class BitmapFactory {
        static class Options {
            boolean inJustDecodeBounds;
            int inSampleSize = 1;
            Bitmap.Config inPreferredConfig;
            int outWidth, outHeight;
            String outMimeType;
        }
        static Bitmap decodeByteArray(byte[] data, int offset, int length, Options opts) { return null; }
        static Bitmap decodeFile(String path, Options opts) { return null; }
    }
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
        File getFilesDir() { return null; }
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
        static String launcher = "dev.gofastr.notes";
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
        final String scheme, authority, fragment;
        Uri(List<String> path, String scheme, String authority, String fragment) {
            this.path = List.copyOf(path);
            this.scheme = scheme;
            this.authority = authority;
            this.fragment = fragment;
        }
        List<String> getPathSegments() { return path; }
        String getScheme() { return scheme; }
        String getAuthority() { return authority; }
        String getFragment() { return fragment; }
        static class Builder {
            final List<String> path = new ArrayList<>();
            String scheme, authority, fragment;
            Builder authority(String value) { authority = value; return this; }
            Builder scheme(String value) { scheme = value; return this; }
            Builder appendPath(String value) { path.add(value); return this; }
            Builder fragment(String value) { fragment = value; return this; }
            Uri build() { return new Uri(path, scheme, authority, fragment); }
        }
    }
    static class ComponentName {
        String getPackageName() { return PackageManager.launcher; }
    }
    static class Intent {
        String pkg;
        Bundle results;
        ComponentName getComponent() { return PackageManager.launcher == null ? null : new ComponentName(); }
        Intent setPackage(String name) { pkg = name; return this; }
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
        static final int FLAG_IMMUTABLE = 1, FLAG_UPDATE_CURRENT = 2, FLAG_NO_CREATE = 4, FLAG_MUTABLE = 8;
        final Context context;
        final int requestCode;
        final Intent intent;
        final int flags;
        PendingIntent(Context context, int requestCode, Intent intent, int flags) {
            this.context = context;
            this.requestCode = requestCode;
            this.intent = intent;
            this.flags = flags;
        }
        static PendingIntent getBroadcast(Context context, int code, Intent intent, int flags) {
            check((flags & FLAG_IMMUTABLE) != 0, "mutable alarm");
            List<String> key = intent.data.path;
            if ((flags & FLAG_NO_CREATE) != 0) return context.broadcasts.get(key);
            return context.broadcasts.computeIfAbsent(key, ignored -> new PendingIntent(context, code, intent, flags));
        }
        static PendingIntent getActivity(Context context, int code, Intent intent, int flags) {
            return new PendingIntent(context, code, intent, flags);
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
    static class StatusBarNotification {
        final String tag;
        final int id;
        final Notification notification;
        StatusBarNotification(String tag, int id, Notification notification) {
            this.tag = tag; this.id = id; this.notification = notification;
        }
        String getTag() { return tag; }
        int getId() { return id; }
        Notification getNotification() { return notification; }
    }
    static class NotificationManager {
        static final int IMPORTANCE_NONE = 0, IMPORTANCE_DEFAULT = 3;
        boolean enabled = true;
        int posts;
        String title, tapRoute, cancelled;
        Notification last;
        StatusBarNotification active;
        boolean areNotificationsEnabled() { return enabled; }
        NotificationChannel getNotificationChannel(String id) { return null; }
        void createNotificationChannel(NotificationChannel channel) {}
        StatusBarNotification[] getActiveNotifications() {
            return active == null ? new StatusBarNotification[0] : new StatusBarNotification[]{active};
        }
        void cancel(String id, int number) { cancelled = id; active = null; }
        void notify(String id, int number, Notification n) {
            check(ID.equals(id), "wrong notification owner");
            posts++;
            last = n;
            active = new StatusBarNotification(id, number, n);
            title = n.title;
            tapRoute = (String) n.tap.intent.extras.get("route");
        }
    }
    static class NotificationChannel {
        boolean showBadge;
        void setShowBadge(boolean enabled) { showBadge = enabled; }
        final int importance;
        NotificationChannel(String id, String name, int importance) { this.importance = importance; }
        int getImportance() { return importance; }
    }
    static class Icon {}
    static class Bundle {
        final Map<String,Integer> numbers = new HashMap<>();
        int getInt(String key, int fallback) { return numbers.getOrDefault(key, fallback); }
        void putInt(String key, int n) { numbers.put(key, n); }
        CharSequence getCharSequence(String key) { return getString(key); }
        final Map<String, String> values = new HashMap<>();
        void putString(String key, String value) { values.put(key, value); }
        String getString(String key) { return values.get(key); }
    }
    static class RemoteInput {
        String key, label;
        static Bundle getResultsFromIntent(Intent intent) { return intent.results; }
        static class Builder {
            final RemoteInput value = new RemoteInput();
            Builder(String key) { value.key = key; }
            Builder setLabel(String label) { value.label = label; return this; }
            RemoteInput build() { return value; }
        }
    }
    static class Notification {
        int number = -1;
        final Bundle extras = new Bundle();
        String title;
        PendingIntent tap;
        final List<Action> actions = new ArrayList<>();
        static class Style {}
        static class BigTextStyle extends Style { BigTextStyle bigText(String value) { return this; } }
        static class BigPictureStyle extends Style {
            Bitmap picture, largeIcon;
            CharSequence summary, contentDescription;
            BigPictureStyle bigPicture(Bitmap b) { picture = b; return this; }
            BigPictureStyle bigLargeIcon(Bitmap b) { largeIcon = b; return this; }
            BigPictureStyle setSummaryText(CharSequence s) { summary = s; return this; }
            BigPictureStyle setContentDescription(CharSequence d) { contentDescription = d; return this; }
        }
        static class Action {
            RemoteInput input;
            final CharSequence title;
            final PendingIntent actionIntent;
            Action(CharSequence title, PendingIntent actionIntent) { this.title = title; this.actionIntent = actionIntent; }
            static class Builder {
                final CharSequence title;
                final PendingIntent intent;
                Builder(Icon icon, CharSequence title, PendingIntent intent) { this.title = title; this.intent = intent; }
                RemoteInput input;
                Builder addRemoteInput(RemoteInput value) { input = value; return this; }
                Action build() { Action action = new Action(title, intent); action.input = input; return action; }
            }
        }
        static class Builder {
            final Notification value = new Notification();
            Builder(Context c) {}
            Builder(Context c, String channel) {}
            Builder setNumber(int count) { value.number = count; return this; }
            Builder setSmallIcon(int icon) { return this; }
            Builder setContentTitle(String title) { value.title = title; return this; }
            Builder setContentText(String body) { return this; }
            Builder setStyle(Style style) { return this; }
            Builder setAutoCancel(boolean cancel) { return this; }
            Builder setContentIntent(PendingIntent tap) { value.tap = tap; return this; }
            Bundle getExtras() { return value.extras; }
            Builder addAction(Action action) { value.actions.add(action); return this; }
            Notification build() { return value; }
        }
    }
    static class JSONArray {
        final List<Object> items = new ArrayList<>();
        JSONArray() {}
        JSONArray(List<Object> copy) { items.addAll(copy); }
        JSONArray put(Object value) { items.add(value); return this; }
        int length() { return items.size(); }
        JSONObject optJSONObject(int index) {
            if (index < 0 || index >= items.size()) return null;
            Object item = items.get(index);
            return item instanceof JSONObject ? (JSONObject) item : null;
        }
    }
    static class JSONObject {
        static final List<Map<String, Object>> encoded = new ArrayList<>();
        final Map<String, Object> values;
        JSONObject() { values = new HashMap<>(); }
        JSONObject(String text) { values = copyMap(encoded.get(Integer.parseInt(text))); }
        static Map<String, Object> copyMap(Map<String, Object> source) {
            Map<String, Object> out = new HashMap<>();
            for (Map.Entry<String, Object> entry : source.entrySet()) {
                Object v = entry.getValue();
                if (v instanceof JSONArray) {
                    JSONArray copied = new JSONArray();
                    for (Object item : ((JSONArray) v).items) {
                        copied.put(item instanceof JSONObject ? new JSONObject(item.toString()) : item);
                    }
                    out.put(entry.getKey(), copied);
                } else if (v instanceof JSONObject) {
                    out.put(entry.getKey(), new JSONObject(v.toString()));
                } else {
                    out.put(entry.getKey(), v);
                }
            }
            return out;
        }
        JSONObject put(String key, Object value) { values.put(key, value); return this; }
        Object remove(String key) { return values.remove(key); }
        boolean has(String key) { return values.containsKey(key); }
        boolean isNull(String key) { return !values.containsKey(key) || values.get(key) == null; }
        Object opt(String key) { return values.get(key); }
        JSONArray optJSONArray(String key) {
            Object v = values.get(key);
            return v instanceof JSONArray ? (JSONArray) v : null;
        }
        String optString(String key) { return String.valueOf(values.getOrDefault(key, "")); }
        String getString(String key) { return (String) values.get(key); }
        long getLong(String key) { return (long) values.get(key); }
        @Override public String toString() {
            encoded.add(copyMap(values));
            return String.valueOf(encoded.size() - 1);
        }
    }
    static class JSON {
        static JSONObject copy(JSONObject value) { return new JSONObject(value.toString()); }
        static JSONArray array(JSONObject object, String key) {
            JSONArray array = object == null ? null : object.optJSONArray(key);
            return array == null ? new JSONArray() : array;
        }
        static JSONObject object(Object... pairs) {
            JSONObject object = new JSONObject();
            for (int i = 0; i < pairs.length; i += 2) object.put((String) pairs[i], pairs[i+1]);
            return object;
        }
    }
}
