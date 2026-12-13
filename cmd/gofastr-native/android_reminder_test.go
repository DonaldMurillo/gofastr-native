package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidReminderManifest(t *testing.T) {
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", nativeApp(t).forAndroid(34))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"SCHEDULE_EXACT_ALARM", "USE_EXACT_ALARM"} {
		if bytes.Contains(manifest, []byte(forbidden)) {
			t.Errorf("reminder manifest requests %s", forbidden)
		}
	}
}

func TestAndroidReminderProvider(t *testing.T) {
	receiver, err := renderandroid.Sources.ReadFile("ReminderReceiver.java")
	if err != nil {
		t.Fatal(err)
	}
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/ReminderProviderFixture.java")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the production receiver and permission dispatch against controlled
	// clocks, alarm and notification managers. The SDK check compiles the real types.
	_, receiverBody, found := strings.Cut(string(receiver), "public final class ReminderReceiver")
	if !found {
		t.Fatal("missing Android reminder receiver")
	}
	source := strings.Replace(string(fixture), "    // Receiver", "    static final class ReminderReceiver"+receiverBody, 1)
	source = strings.Replace(source, "    // Service", androidJavaSection(t, string(services), "    private void notification(", "    private void push("), 1)
	source = strings.Replace(source, "        // Permission result", androidJavaSection(t, string(services), "        if((code!=CAMERA", "\n    }"), 1)
	runAndroidJavaFixture(t, "ReminderProviderFixture", source)
}

func TestAndroidNotificationActionIntentDelivery(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := renderandroid.Sources.ReadFile("ReminderReceiver.java")
	if err != nil {
		t.Fatal(err)
	}
	activitySrc := string(activity)
	onCreatePending := androidJavaSection(t, activitySrc, "        pendingRoute = launchRoute(state)", "\n        lifecycle.execute")
	onNewIntent := androidJavaSection(t, activitySrc, "    @Override protected void onNewIntent(Intent intent) {", "    private void captureIncomingShare(")
	routeFrom := androidJavaSection(t, activitySrc, "    private void flushNotificationReplies() {", "    @Override protected void onDestroy()")
	_, receiverBody, found := strings.Cut(string(receiver), "public final class ReminderReceiver")
	if !found {
		t.Fatal("missing Android reminder receiver")
	}

	source := `
import java.io.*;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.text.SimpleDateFormat;
import java.util.*;

class NotificationActionActivityChecks {
    static final String ID = "notes:one";

    static class Manifest {
        static class permission { static final String POST_NOTIFICATIONS = "post-notifications"; }
    }
    static class Build { static class VERSION { static int SDK_INT = 34; } }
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
        static class net {
            static class Uri extends NotificationActionActivityChecks.Uri {
                Uri(List<String> path, String scheme, String authority, String fragment) {
                    super(path, scheme, authority, fragment);
                }
            }
        }
    }
    static class BroadcastReceiver { public void onReceive(Context context, Intent intent) {} }
    static class Bundle {
        final Map<String,Integer> numbers = new HashMap<>();
        int getInt(String key, int fallback) { return numbers.getOrDefault(key, fallback); }
        void putInt(String key, int n) { numbers.put(key, n); }
        CharSequence getCharSequence(String key) { return getString(key); }
        final Map<String, String> strings = new HashMap<>();
        boolean containsKey(String key) { return strings.containsKey(key); }
        void putString(String key, String value) { strings.put(key, value); }
        String getString(String key) { return strings.get(key); }
        String getString(String key, String fallback) { return strings.getOrDefault(key, fallback); }
    }
    static class Context {
        static final int MODE_PRIVATE = 0;
        static final String ALARM_SERVICE = "alarm", NOTIFICATION_SERVICE = "notification";
        final Map<String, SharedPreferences> preferences = new HashMap<>();
        final AlarmManager alarms = new AlarmManager();
        NotificationManager notifications = new NotificationManager();
        final Map<List<String>, PendingIntent> broadcasts = new HashMap<>();
        File getFilesDir() { return null; }
        Object getSystemService(String service) { return ALARM_SERVICE.equals(service) ? alarms : notifications; }
        String getPackageName() { return "dev.gofastr.notes"; }
        PackageManager getPackageManager() { return new PackageManager(); }
        SharedPreferences getSharedPreferences(String name, int mode) {
            return preferences.computeIfAbsent(name, ignored -> new SharedPreferences());
        }
    }
    static class Activity extends Context {
        Intent currentIntent;
        Intent getIntent() { return currentIntent; }
        void setIntent(Intent intent) { currentIntent = intent; }
        protected void onNewIntent(Intent intent) {}
    }
    static class PackageManager {
        static String launcher = "dev.gofastr.notes";
        Intent getLaunchIntentForPackage(String pkg) { return new Intent("launch"); }
    }
    static class SharedPreferences {
        boolean failNext;
        final Map<String, String> values = new HashMap<>();
        Map<String, ?> getAll() { return new HashMap<>(values); }
        boolean contains(String id) { return values.containsKey(id); }
        String getString(String id, String fallback) { return values.getOrDefault(id, fallback); }
        Editor edit() { return new Editor(); }
        class Editor {
            final Map<String, String> changes = new HashMap<>();
            Editor putString(String key, String text) { changes.put(key, text); return this; }
            boolean commit() {
                changes.forEach((id, value) -> {
                    if (value == null) values.remove(id);
                    else values.put(id, value);
                });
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
        String getHost() { return authority; }
        String getFragment() { return fragment; }
        String getEncodedPath() { return ""; }
        String getEncodedQuery() { return null; }
        static class Builder {
            final List<String> path = new ArrayList<>();
            String scheme, authority, fragment;
            Builder authority(String value) { authority = value; return this; }
            Builder scheme(String value) { scheme = value; return this; }
            Builder appendPath(String value) { path.add(value); return this; }
            Builder fragment(String value) { fragment = value; return this; }
            Uri build() { return new android.net.Uri(path, scheme, authority, fragment); }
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
        static final String ACTION_MAIN = "main", ACTION_VIEW = "view", ACTION_BOOT_COMPLETED = "boot", ACTION_MY_PACKAGE_REPLACED = "update";
        static final int FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY = 8;
        int flags;
        static final int FLAG_ACTIVITY_NEW_TASK = 1, FLAG_ACTIVITY_SINGLE_TOP = 2, FLAG_ACTIVITY_CLEAR_TOP = 4;
        String action;
        Uri data;
        final Map<String, Object> extras = new HashMap<>();
        Intent(String action) { this.action = action; }
        Intent(Context context, Class<?> receiver) {}
        Intent setAction(String value) { action = value; return this; }
        Intent setData(Uri value) { data = value; return this; }
        Intent setFlags(int value) { flags = value; return this; }
        int getFlags() { return flags; }
        Intent putExtra(String key, Object value) { extras.put(key, value); return this; }
        String getAction() { return action; }
        boolean hasExtra(String key) { return extras.containsKey(key); }
        android.net.Uri getData() { return (android.net.Uri) data; }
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
            this.flags = flags;
            this.context = context; this.requestCode = requestCode; this.intent = intent;
        }
        static PendingIntent getBroadcast(Context context, int code, Intent intent, int flags) {
            List<String> key = intent.data.path;
            if ((flags & FLAG_NO_CREATE) != 0) return context.broadcasts.get(key);
            return context.broadcasts.computeIfAbsent(key, ignored -> new PendingIntent(context, code, intent, flags));
        }
        static PendingIntent getActivity(Context context, int code, Intent intent, int flags) {
            if ((flags & FLAG_IMMUTABLE) == 0) {
                check(intent.getComponent() != null && context.getPackageName().equals(intent.getComponent().getPackageName())
                    && context.getPackageName().equals(intent.pkg), "implicit or foreign mutable intent");
            }
            return new PendingIntent(context, code, intent, flags);
        }
        void cancel() { context.broadcasts.remove(intent.data.path); }
    }
    static class AlarmManager {
        static final int RTC_WAKEUP = 0;
        PendingIntent last;
        void setAndAllowWhileIdle(int type, long when, PendingIntent intent) { last = intent; }
        void cancel(PendingIntent intent) {}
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
        StatusBarNotification active;
        boolean deferRemoval;
        final List<String> cancelled = new ArrayList<>();
        boolean areNotificationsEnabled() { return true; }
        NotificationChannel getNotificationChannel(String id) { return null; }
        NotificationChannel channel;
        void createNotificationChannel(NotificationChannel channel) { this.channel = channel; }
        StatusBarNotification[] getActiveNotifications() {
            return active == null ? new StatusBarNotification[0] : new StatusBarNotification[]{active};
        }
        void cancel(String id, int number) {
            cancelled.add(id + ":" + number);
            if (!deferRemoval && active != null && id.equals(active.getTag()) && number == active.getId()) active = null;
        }
        void notify(String id, int number, Notification n) { active = new StatusBarNotification(id, number, n); }
    }
    static class NotificationChannel {
        boolean showBadge;
        void setShowBadge(boolean enabled) { showBadge = enabled; }
        NotificationChannel(String id, String name, int importance) {}
        int getImportance() { return NotificationManager.IMPORTANCE_DEFAULT; }
    }
    static class Icon {}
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
            Builder setContentTitle(String title) { return this; }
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
        JSONObject(String text) { values = new HashMap<>(encoded.get(Integer.parseInt(text))); }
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
            encoded.add(new HashMap<>(values));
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
            for (int i = 0; i < pairs.length; i += 2) object.put((String) pairs[i], pairs[i + 1]);
            return object;
        }
    }
    static class WebLinks {
        static String route(String url, List<String> hosts) { return ""; }
    }
    static class HomeWidget {
        static final String ACTION_ID_EXTRA = "gofastr.widget.actionId";
        static final String OPEN_ACTION = "dev.gofastr.nativeui.OPEN_WIDGET_ACTION";
        static String actionRoute(Activity host, Intent intent) { throw new AssertionError("unexpected widget action"); }
    }

    static final class ReminderReceiver` + receiverBody + `

    static final class HarnessActivity extends Activity {
        static class Services { boolean isOAuthCallback(Intent intent) { return false; } }
        final Services services = new Services();
        Object current;
        String pendingRoute = "";
        String connection = "connection";
        boolean started, acceptsReplies;
        final ArrayDeque<JSONObject> pendingReplies = new ArrayDeque<>();
        final List<JSONObject> events = new ArrayList<>();
        final java.util.concurrent.Executor eventControl = Runnable::run;
        void command(JSONObject request) {
            check("notification-reply".equals(request.optString("kind")) && connection.equals(request.opt("connection")), "event envelope");
            events.add((JSONObject) request.opt("notificationReply"));
        }
        final List<String> navigated = new ArrayList<>();
        boolean incomingSharesEnabled() { return false; }
        boolean widgetsEnabled() { return false; }
        void captureIncomingShare(Intent intent, Bundle state) {}
        String urlScheme() { return ""; }
        List<String> appLinkHosts() { return Collections.emptyList(); }
        void navigate(String route) { navigated.add(route); }
        void coldLaunch(Bundle state, Intent launchIntent) {
            setIntent(launchIntent);
` + onCreatePending + `
        }
` + onNewIntent + routeFrom + `
    }

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    static Notification deliver(HarnessActivity activity, JSONObject request, long when) throws Exception {
        ReminderReceiver.schedule(activity, request, when);
        ReminderReceiver.receive(activity, activity.alarms.last.intent, when);
        check(activity.notifications.active != null, "expected a displayed reminder");
        return activity.notifications.active.getNotification();
    }

    static HarnessActivity recreate(HarnessActivity previous, Intent intent) {
        HarnessActivity fresh = new HarnessActivity();
        fresh.notifications = previous.notifications;
        previous.preferences.forEach((name, prefs) ->
            fresh.getSharedPreferences(name, 0).values.putAll(prefs.values));
        fresh.coldLaunch(new Bundle(), intent);
        fresh.started = fresh.acceptsReplies = true;
        fresh.flushNotificationReplies();
        return fresh;
    }

    static void checkCleared(HarnessActivity activity) {
        Intent retained = activity.getIntent();
        check(retained.data == null && retained.results == null && retained.extras.isEmpty(),
            "activity retained notification input");
    }

    public static void main(String[] args) throws Exception {
        TimeZone.setDefault(TimeZone.getTimeZone("UTC"));
        HarnessActivity activity = new HarnessActivity();
        JSONArray actions = new JSONArray()
            .put(JSON.object("id", "open", "label", "Open", "route", "/notes/one"))
            .put(JSON.object("id", "snooze", "label", "Snooze", "route", "/notes/one?action=snooze"));
        JSONObject req = JSON.object("operation", "schedule", "identifier", ID, "title", "Reminder",
            "route", "/notes/one", "date", "2100-01-01", "time", "10:15", "actions", actions);
        long when = ReminderReceiver.firstTime(req, 0);
        Notification posted = deliver(activity, req, when);
        check(posted != null && posted.actions.size() == 2, "expected 2 posted actions");
        Intent snoozeIntent = posted.actions.get(1).actionIntent.intent;

        // An external caller can supply all of the public routing fields.
        Intent externalBody = new Intent(Intent.ACTION_VIEW)
            .setData(new Uri.Builder().scheme("gofastr-reminder").authority(activity.getPackageName()).appendPath(ID).build())
            .putExtra("gofastr.reminder", true).putExtra("route", "/notes/one");
        Intent externalAction = new Intent(Intent.ACTION_VIEW)
            .setData(new Uri.Builder().scheme("gofastr-reminder").authority(activity.getPackageName())
                .appendPath(ID).appendPath("action").appendPath("1").build())
            .putExtra("gofastr.reminder", true).putExtra("gofastr.reminder.action", "snooze")
            .putExtra("route", "/notes/one?action=snooze");
        activity.coldLaunch(null, externalBody);
        boolean bodyDismissed = !activity.notifications.cancelled.isEmpty();
        activity.notifications.cancelled.clear();
        deliver(activity, req, ++when);
        activity.onNewIntent(externalAction);
        boolean actionDismissed = !activity.notifications.cancelled.isEmpty();
        check(!bodyDismissed && !actionDismissed,
            "External intents dismissed a reminder: body=" + bodyDismissed + ", action=" + actionDismissed);

        // Even a tap from a real earlier delivery cannot cancel its replacement.
        activity.onNewIntent(snoozeIntent);
        check(activity.notifications.active != null && activity.notifications.cancelled.isEmpty(),
            "Earlier delivery dismissed its replacement");
        snoozeIntent = activity.notifications.active.getNotification().actions.get(1).actionIntent.intent;

        // Cold launch (onCreate) sets pendingRoute and cancels the tapped notification.
        activity.coldLaunch(null, snoozeIntent);
        checkCleared(activity);
        check("/notes/one?action=snooze".equals(activity.pendingRoute), "cold launch route: " + activity.pendingRoute);
        check(activity.navigated.isEmpty(), "cold launch must queue pendingRoute before root opens");
        check(activity.notifications.cancelled.equals(List.of(ID + ":1")), "cold launch did not cancel notification");

        // Activity recreation with saved state restores the saved route without re-consuming the action intent.
        activity.notifications.cancelled.clear();
        Bundle saved = new Bundle();
        saved.strings.put("route", "/notes/saved");
        activity.coldLaunch(saved, snoozeIntent);
        checkCleared(activity);
        check("/notes/saved".equals(activity.pendingRoute) && activity.notifications.cancelled.isEmpty(),
            "saved instance state re-consumed launch intent");

        // Warm launch while starting (current == null) updates pendingRoute and cancels notification.
        activity.pendingRoute = "";
        posted = deliver(activity, req, ++when);
        activity.onNewIntent(posted.actions.get(0).actionIntent.intent);
        check("/notes/one".equals(activity.pendingRoute) && activity.navigated.isEmpty()
            && activity.notifications.cancelled.equals(List.of(ID + ":1")), "starting onNewIntent failed");

        // Warm launch while running (current != null) routes through guarded navigate() and cancels notification.
        activity.notifications.cancelled.clear();
        activity.pendingRoute = "";
        activity.current = new Object();
        posted = deliver(activity, req, ++when);
        activity.onNewIntent(posted.actions.get(1).actionIntent.intent);
        check(activity.navigated.equals(List.of("/notes/one?action=snooze")), "running onNewIntent did not navigate");
        check(activity.pendingRoute.isEmpty(), "running onNewIntent unexpectedly queued pendingRoute");
        check(activity.notifications.cancelled.equals(List.of(ID + ":1")), "running onNewIntent did not cancel notification");

        activity.notifications.cancelled.clear();
        activity.navigated.clear();
        posted = deliver(activity, req, ++when);
        activity.onNewIntent(posted.tap.intent);
        check(activity.navigated.equals(List.of("/notes/one")) && activity.notifications.cancelled.equals(List.of(ID + ":1")),
            "body tap did not navigate and dismiss notification");

        // Spoofed intent with wrong scheme or invalid route does not navigate or cancel notifications.
        activity.notifications.cancelled.clear();
        activity.navigated.clear();
        Intent spoofed = new Intent(Intent.ACTION_VIEW)
            .setData(new Uri.Builder().scheme("https").authority("unlisted.example.org").appendPath("x").build())
            .putExtra("gofastr.reminder", true).putExtra("route", "/features/secure");
        activity.onNewIntent(spoofed);
        check(activity.navigated.isEmpty() && activity.notifications.cancelled.isEmpty(), "spoofed intent was accepted");

        check(posted.number == -1 && activity.notifications.channel.showBadge, "badge default/channel");
        JSONObject input = JSON.object("placeholder", "Your message", "maxBytes", 4);
        actions.put(JSON.object("id", "reply", "label", "Reply", "route", "/notes/one", "reply", input));
        req.put("badgeCount", 9999);
        activity.current = null;
        for (int api : new int[]{24, 30, 31, 34}) {
            Build.VERSION.SDK_INT = api;
            posted = deliver(activity, req, ++when);
            check(posted.number == 9999, "badge missing");
            Notification.Action reply = posted.actions.get(2);
            check("Your message".equals(reply.input.label) && ReminderReceiver.REPLY.equals(reply.input.key), "missing RemoteInput");
            check(reply.actionIntent.flags == (PendingIntent.FLAG_UPDATE_CURRENT | (api >= 31 ? PendingIntent.FLAG_MUTABLE : 0)),
                "incorrect reply flags");
            check((posted.tap.flags & PendingIntent.FLAG_IMMUTABLE) != 0 &&
                (posted.actions.get(0).actionIntent.flags & PendingIntent.FLAG_IMMUTABLE) != 0, "mutable ordinary tap");
        }
        Intent stale = posted.actions.get(2).actionIntent.intent;
        stale.results = new Bundle();
        stale.results.putString(ReminderReceiver.REPLY, "old");
        posted = deliver(activity, req.put("badgeCount", 0), ++when);
        check(posted.number == 0, "explicit zero badge ignored");
        StatusBarNotification replacement = activity.notifications.active;
        activity.onNewIntent(stale);
        Intent reply = posted.actions.get(2).actionIntent.intent;
        activity.onNewIntent(reply);
        reply.results = new Bundle();
        reply.results.putString("unrelated", "private");
        reply.results.putString(ReminderReceiver.REPLY, "\ud83d\ude00");
        activity.onNewIntent(reply.putExtra("route", "/different"));
        activity.onNewIntent(reply.putExtra("route", "/notes/one").putExtra("gofastr.reminder.action", "open"));
        check(activity.pendingReplies.isEmpty() && activity.pendingRoute.isEmpty() && activity.notifications.cancelled.isEmpty()
            && activity.notifications.active == replacement, "stale, missing or altered reply changed the notification");
        reply.putExtra("gofastr.reminder.action", "reply");
        for (String invalid : new String[]{"abcde", "", " ", "\u00a0", "a\n", "\ud800", "\ud83d\ude00x"}) {
            reply.results.putString(ReminderReceiver.REPLY, invalid);
            activity.onNewIntent(reply);
            check(activity.notifications.active == null && activity.notifications.cancelled.equals(List.of(ID + ":1")),
                "rejected submission left the notification sending");
            check(activity.pendingReplies.isEmpty() && activity.events.isEmpty() && activity.pendingRoute.isEmpty(),
                "rejected submission queued an event or route");
            activity.notifications.cancelled.clear();
            posted = deliver(activity, req, ++when);
            reply = posted.actions.get(2).actionIntent.intent;
            reply.results = new Bundle();
        }
        reply.results.putString("unrelated", "private");
        reply.results.putString(ReminderReceiver.REPLY, "\ud83d\ude00");
        activity.coldLaunch(null, reply);
        checkCleared(activity);
        check(activity.pendingReplies.size() == 1 && activity.notifications.active == null && "/notes/one".equals(activity.pendingRoute),
            "cold launch did not queue reply");
        activity.started = activity.acceptsReplies = true;
        activity.flushNotificationReplies();
        activity.coldLaunch(saved, reply);
        activity.onNewIntent(reply);
        check(activity.events.size() == 1 && activity.pendingReplies.isEmpty(), "replayed reply");
        check(activity.events.get(0).values.equals(Map.of("identifier", ID, "actionId", "reply", "route", "/notes/one",
            "text", "\ud83d\ude00")), "cold payload leaked extras or lost text");
        activity.current = new Object();
        activity.events.clear();
        posted = deliver(activity, req, ++when);
        reply = posted.actions.get(2).actionIntent.intent;
        reply.results = new Bundle();
        reply.results.putString(ReminderReceiver.REPLY, "warm");
        activity.notifications.cancelled.clear();
        activity.notifications.deferRemoval = true;
        activity.onNewIntent(reply);
        activity.onNewIntent(reply);
        check(activity.events.size() == 1 && "warm".equals(activity.events.get(0).opt("text"))
            && activity.navigated.equals(List.of("/notes/one")) && activity.notifications.active != null
            && activity.notifications.cancelled.equals(List.of(ID + ":1")), "warm reply not delivered exactly once");
        checkCleared(activity);
        HarnessActivity recreated = recreate(activity, reply);
        check(recreated.events.isEmpty() && recreated.pendingRoute.isEmpty(), "recreation replayed claimed reply");
        recreated = recreate(activity, reply.setFlags(Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY));
        check(recreated.events.isEmpty() && recreated.pendingRoute.isEmpty(), "history replayed claimed reply");
        checkCleared(recreated);

        // History must also ignore an unclaimed delivery, independently of duplicate detection.
        activity.notifications.cancelled.clear();
        posted = deliver(activity, req, ++when);
        reply = posted.actions.get(2).actionIntent.intent;
        reply.results = new Bundle();
        reply.results.putString(ReminderReceiver.REPLY, "new");
        recreated = recreate(activity, reply.setFlags(Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY));
        recreated.onNewIntent(posted.actions.get(0).actionIntent.intent.setFlags(Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY));
        check(recreated.events.isEmpty() && recreated.pendingRoute.isEmpty() && activity.notifications.cancelled.isEmpty(),
            "history consumed a live reply or action");
        checkCleared(recreated);
        recreated.onNewIntent(reply.setFlags(0));
        check(recreated.events.size() == 1, "new delivery blocked by old claim");

        SharedPreferences claims = recreated.getSharedPreferences("gofastr.reminders.claimed", 0);
        check(claims.values.keySet().equals(Set.of(reply.getData().getFragment())), "expired claims retained");
        recreated.notifications.deferRemoval = false;
        posted = deliver(recreated, req, ++when);
        reply = posted.actions.get(2).actionIntent.intent;
        reply.results = new Bundle();
        reply.results.putString(ReminderReceiver.REPLY, "fail");
        claims.failNext = true;
        recreated.onNewIntent(reply);
        check(recreated.events.size() == 1 && recreated.notifications.active == null, "failed claim forwarded or left sending");
        for (String pkg : new String[]{null, "other.package"}) {
            PackageManager.launcher = pkg;
            posted = deliver(activity, req, ++when);
            check(posted.actions.size() == 2, "unsafe launcher received reply action");
        }
    }
}
`
	runAndroidJavaFixture(t, "NotificationActionActivityChecks", source)
}

func TestAndroidNotificationActionsHelloFallback(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "NotificationActionsHelloChecks", `
import java.util.*;

class NotificationActionsHelloChecks {
`+androidConnectCapabilities+`
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { return (String) get(key); }
    }
    static class JSONArray extends ArrayList<String> {
        JSONArray(List<String> values) { super(values); }
    }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
            return result;
        }
    }

    final String mode;
    int calls;
    NotificationActionsHelloChecks(String mode) { this.mode = mode; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if ("no-operations".equals(mode) && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if ("always-reject-actions".equals(mode)) return invalid("notification-actions/v1");
        if ("no-actions".equals(mode) && caps.has("notification-actions/v1")) return invalid("notification-actions/v1");
        if ("no-lifecycle".equals(mode) && caps.has("lifecycle/v1")) return invalid("lifecycle/v1");
        if ("no-attachment".equals(mode) && hello.has("operations")) {
            Object ops = hello.getJSONObject("operations").get("notifications/v1");
            if (ops instanceof Collection && ((Collection<?>) ops).contains("attachment")) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"notifications/v1\""));
            }
        }
        if ("no-notification-extras".equals(mode) && hello.has("operations")) {
            Object ops = hello.getJSONObject("operations").get("notifications/v1");
            if (ops instanceof Collection && (((Collection<?>) ops).contains("attachment")
                    || ((Collection<?>) ops).contains("inline-reply")
                    || ((Collection<?>) ops).contains("badge-count"))) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"notifications/v1\""));
            }
        }
        if ("always-reject-notifications-op".equals(mode)) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"notifications/v1\""));
        }
        return hello;
    }

    static JSONObject invalid(String capability) {
        return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"" + capability + "\""));
    }

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    JSONObject run() throws Exception {
        return connect(
            Map.of("notifications/v1", "available", "repeating-notifications/v1", "available",
                "notification-actions/v1", "available", "lifecycle/v1", "available"),
            Map.of("deviceinfo/v1", List.of("info", "battery", "observe-battery"),
                "notifications/v1", List.of("status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"))
        );
    }

    public static void main(String[] args) throws Exception {
        NotificationActionsHelloChecks modern = new NotificationActionsHelloChecks("modern");
        JSONObject rModern = modern.run();
        check(modern.calls == 1 && rModern.getJSONObject("capabilities").has("notification-actions/v1"), "modern hello");
        check(List.of("status", "schedule", "cancel", "inline-reply", "badge-count", "attachment")
            .equals(rModern.getJSONObject("operations").get("notifications/v1")), "modern notification ops");

        NotificationActionsHelloChecks noAttachment = new NotificationActionsHelloChecks("no-attachment");
        JSONObject rNoAttachment = noAttachment.run();
        check(noAttachment.calls == 2
            && List.of("status", "schedule", "cancel", "inline-reply", "badge-count")
                .equals(rNoAttachment.getJSONObject("operations").get("notifications/v1")),
            "selective downgrade should strip only attachment");

        NotificationActionsHelloChecks noExtras = new NotificationActionsHelloChecks("no-notification-extras");
        JSONObject rNoExtras = noExtras.run();
        check(noExtras.calls == 3
            && List.of("status", "schedule", "cancel")
                .equals(rNoExtras.getJSONObject("operations").get("notifications/v1")),
            "staged downgrade should strip attachment then inline-reply/badge-count");

        NotificationActionsHelloChecks loopNotif = new NotificationActionsHelloChecks("always-reject-notifications-op");
        JSONObject rLoopNotif = loopNotif.run();
        check(loopNotif.calls == 3 && rLoopNotif.has("error"), "notification ops fallback loop did not terminate");

        NotificationActionsHelloChecks noActions = new NotificationActionsHelloChecks("no-actions");
        JSONObject rNoActions = noActions.run();
        check(noActions.calls == 2 && !rNoActions.getJSONObject("capabilities").has("notification-actions/v1")
            && rNoActions.getJSONObject("capabilities").has("notifications/v1"), "legacy fallback without notification-actions/v1");

        NotificationActionsHelloChecks loopGuard = new NotificationActionsHelloChecks("always-reject-actions");
        JSONObject rLoop = loopGuard.run();
        check(loopGuard.calls == 2 && rLoop.has("error"), "fallback loop did not terminate");

        NotificationActionsHelloChecks noLifecycle = new NotificationActionsHelloChecks("no-lifecycle");
        JSONObject rNoLifecycle = noLifecycle.run();
        check(noLifecycle.calls == 2 && !rNoLifecycle.getJSONObject("capabilities").has("notification-actions/v1")
            && !rNoLifecycle.getJSONObject("capabilities").has("lifecycle/v1")
            && List.of("status", "schedule", "cancel").equals(rNoLifecycle.getJSONObject("operations").get("notifications/v1")),
            "lifecycle fallback kept newer notification capabilities or ops");

        NotificationActionsHelloChecks noOps = new NotificationActionsHelloChecks("no-operations");
        JSONObject rNoOps = noOps.run();
        check(noOps.calls == 2 && !rNoOps.getJSONObject("capabilities").has("notification-actions/v1")
            && !rNoOps.has("operations"), "legacy no-operations fallback kept notification-actions/v1");
    }
    `+connect+"\n}")
}
