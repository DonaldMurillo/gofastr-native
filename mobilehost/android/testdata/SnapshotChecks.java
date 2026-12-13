package dev.gofastr.nativeui;

import android.Manifest;
import android.app.Activity;
import android.app.AlarmManager;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.Intent;
import android.net.Uri;
import android.os.Build;
import android.os.Handler;
import android.os.LocaleList;
import android.os.PowerManager;
import android.os.SystemClock;
import android.webkit.ValueCallback;
import android.webkit.WebView;
import androidx.webkit.JavaScriptReplyProxy;
import androidx.webkit.WebMessageCompat;
import androidx.webkit.WebViewCompat;
import androidx.webkit.WebViewFeature;
import java.util.ArrayDeque;
import java.util.Locale;
import java.util.Set;
import java.util.TimeZone;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import org.json.JSONArray;
import org.json.JSONObject;

public final class SnapshotChecks {
    private static final String ORIGIN = "https://appassets.androidplatform.net";
    private final WebView view = new WebView();
    private final Activity context = new Activity();
    private final ArrayDeque<Runnable> workers = new ArrayDeque<>();
    private final JavaScriptReplyProxy reply = new JavaScriptReplyProxy();
    private final WebViewServices bridge;
    private final String token;

    private SnapshotChecks(boolean network) {
        bridge = WebViewServices.attach(view, context, workers::add, ORIGIN, network);
        require(bridge != null && WebViewCompat.origins.equals(Set.of(ORIGIN)), "exact origin registration");
        bridge.resume();
        view.url = ORIGIN + "/";
        bridge.navigationStarted();
        bridge.navigationCommitted(view.url);
        token = token();
    }

    private String token() {
        Matcher match = Pattern.compile("[a-f0-9-]{36}").matcher(view.script);
        require(match.find(), "commit supplies a document token");
        return match.group();
    }

    private static void require(boolean condition, String label) {
        if (!condition) throw new AssertionError(label);
    }

    private static String service(int n) { return String.format("%032x", n); }

    private static String message(String token, int id, String operation, String service) {
        return "[\"" + token + "\"," + id + ",\"" + operation + "\"" +
                (service == null ? "" : ",\"" + service + "\"") + "]";
    }

    private void deliver(String text, String origin, boolean main, JavaScriptReplyProxy sender, boolean ports) {
        WebViewCompat.listener.onPostMessage(view, new WebMessageCompat(text, ports), Uri.parse(origin), main, sender);
    }

    private void send(int id, String operation, String service) {
        deliver(message(token, id, operation, service), ORIGIN, true, reply, false);
    }

    private void admit(String service, String operation) {
        bridge.observeGoReply(JSON.object("document", token(), "serviceId", service, "operation", operation));
    }

    private void result(int id, String fragment) {
        String output = reply.replies.get(reply.replies.size() - 1);
        require(output.contains("id=" + id + ",") && output.contains(fragment), "result for " + id + ": " + output);
    }

    private void providersAndAdmission() {
        String cap = message(token, 1, "capabilities", null);
        deliver(cap, ORIGIN, false, reply, false);
        deliver(cap, ORIGIN, true, reply, true);
        deliver(cap, ORIGIN + ":444", true, reply, false);
        deliver(cap, "https://outside.invalid", true, reply, false);
        deliver(cap, "about:blank", true, reply, false);
        deliver(cap + "[]", ORIGIN, true, reply, false);
        deliver(cap.replace(",1,", ",1.0,"), ORIGIN, true, reply, false);
        require(reply.replies.isEmpty(), "rejected malformed or untrusted discovery");
        send(1, "capabilities", null);
        result(1, "network/v1=[status], deviceinfo/v1=[info, battery, locale, thermal]");
        result(1, "clipboard/v1=[read, write], sharing/v1=[text], open-url/v1=[open], browser/v1=[open], app-settings/v1=[open-app]");
        require(context.network.reads == 0 && context.permissionChecks == 0 &&
                context.packages.reads == 0 && context.batteryReads == 0 &&
                context.power.thermalReads == 0 && context.clipboard.reads == 0 &&
                context.clipboard.writes == 0 && context.activityLaunches == 0,
                "discovery reads no snapshots, touches no clipboard, and launches no activities");

        send(2, "network-status", service(1));
        require(view.checks.isEmpty(), "no Go admission");
        admit(service(1), "network-status");
        send(2, "network-status", service(99));
        require(view.checks.isEmpty() && reply.replies.size() == 1, "unissued identity started a provider read");
        send(2, "battery", service(1));
        JavaScriptReplyProxy different = new JavaScriptReplyProxy();
        deliver(message(token, 2, "network-status", service(1)), ORIGIN, true, different, false);
        deliver(message(token, 2, "network-status", service(1)), ORIGIN, false, reply, false);
        require(view.checks.isEmpty(), "different operation, sender or frame");
        send(2, "network-status", service(1));
        send(3, "network-status", service(1));
        require(view.checks.size() == 1, "admitted once");
        view.confirm("true");
        result(2, "network={connected=true, transport=wifi");
        admit(service(1), "network-status");
        send(3, "network-status", service(1));
        require(context.network.reads == 1 && view.checks.isEmpty(), "Go complete cannot reopen consumed identity");

        admit(service(2), "device-info");
        send(3, "device-info", service(2));
        view.confirm("true");
        result(3, "manufacturer=Example, model=Snapshot, osVersion=14, apiLevel=34");
        require(context.packages.reads == 1, "device provider called once");
        admit(service(3), "battery");
        send(4, "battery", service(3));
        view.confirm("true");
        result(4, "level=42, state=charging, powerSource=usb, powerSave=true");
        require(context.batteryReads == 1, "battery provider called once");
        admit(service(4), "network-status");
        context.networkPermission = false;
        send(5, "network-status", service(4));
        view.confirm("true");
        result(5, "result={status=denied}");
        require(context.network.reads == 1, "denial reads no network state");
        admit(service(5), "battery");
        context.power = null;
        send(6, "battery", service(5));
        view.confirm("true");
        result(6, "result={status=unsupported}");
        require(context.batteryReads == 1, "missing provider reads no battery state");
        admit(service(6), "device-info");
        bridge.observeGoReply(JSON.object("document", token, "serviceId", service(6)));
        admit(service(6), "device-info");
        send(7, "device-info", service(6));
        require(view.checks.isEmpty(), "settled unused identity was retired");
        admit(service(7), "device-info");
        send(7, "device-info", service(7));
        view.confirm("false");
        result(7, "status=cancelled");
        require(context.packages.reads == 1, "failed document confirmation reads no device info");
        admit(service(8), "device-info");
        send(8, "device-info", service(8));
        SystemClock.time += 2000;
        view.confirm("true");
        result(8, "status=cancelled");
        require(context.packages.reads == 1, "late confirmation reads no device info");
        bridge.close();
    }

    private void refusesOverlappingReads() {
        send(1, "capabilities", null);
        admit(service(1), "battery");
        send(2, "battery", service(1));
        require(view.checks.size() == 1, "first admission scheduled one read");

        admit(service(2), "battery");
        send(3, "battery", service(2));
        require(view.checks.size() == 1 && reply.replies.size() == 2 && context.batteryReads == 0,
                "second admission replaced the pending read");
        result(3, "status=failed");

        view.confirm("true");
        result(2, "status=completed");
        require(context.batteryReads == 1 && reply.replies.size() == 3, "first read did not settle after the refusal");
        bridge.close();
    }

    private void lifecycle() {
        context.packages = null;
        send(1, "capabilities", null);
        result(1, "network/v1=[], deviceinfo/v1=[battery, locale, thermal]");
        result(1, "sharing/v1=[], open-url/v1=[], browser/v1=[], app-settings/v1=[]");
        admit(service(1), "battery");
        send(2, "battery", service(1));
        bridge.pause();
        result(2, "status=cancelled");
        view.confirm("true");
        require(context.batteryReads == 0 && reply.replies.size() == 2, "pause fenced the queued read");
        admit(service(9), "battery");
        send(3, "battery", service(9));
        result(3, "status=cancelled");
        require(view.checks.isEmpty() && context.batteryReads == 0, "a background admission started a read");
        bridge.resume();
        admit(service(2), "battery");
        send(4, "battery", service(2));
        bridge.navigationStarted();
        bridge.navigationCommitted(view.url);
        String replacement = token();
        require(!replacement.equals(token), "same URL with a new generation");
        view.confirm("true");
        require(context.batteryReads == 0 && reply.replies.size() == 3, "no late read or reply after navigation");

        JavaScriptReplyProxy fresh = new JavaScriptReplyProxy();
        deliver(message(token, 5, "capabilities", null), ORIGIN, true, reply, false);
        deliver(message(replacement, 1, "capabilities", null), ORIGIN, true, fresh, false);
        require(reply.replies.size() == 3 && fresh.replies.size() == 1, "only the current document discovers");
        bridge.observeGoReply(JSON.object("document", token, "serviceId", service(3), "operation", "battery"));
        deliver(message(replacement, 2, "battery", service(3)), ORIGIN, true, fresh, false);
        require(view.checks.isEmpty(), "obsolete Go callback cannot admit the new document");
        admit(service(3), "battery");
        deliver(message(replacement, 2, "battery", service(3)), ORIGIN, true, fresh, false);
        require(view.checks.size() == 1, "replacement document can admit its own reads");
        WebViewCompat.WebMessageListener late = WebViewCompat.listener;
        bridge.close();
        late.onPostMessage(view, new WebMessageCompat(message(replacement, 3, "capabilities", null), false), Uri.parse(ORIGIN), true, fresh);
        view.confirm("true");
        require(WebViewCompat.listener == null && context.batteryReads == 0 && fresh.replies.size() == 1, "destroy fenced work and replies");
    }

    private void startPick(int id) {
        admit(service(id), "contact-phone");
        send(id, "contact-phone", service(id));
        ValueCallback<String> first = view.checks.element();
        view.confirm("true");
        int replies = reply.replies.size();
        first.onReceiveValue("true");
        require(reply.replies.size() == replies, "duplicate confirmation cannot restart the picker");
        result(id, "started=true");
    }

    private void contactPicker() {
        send(1, "capabilities", null);
        result(1, "contacts/v1=[]");
        context.phonePicker = true;
        send(2, "capabilities", null);
        result(2, "contacts/v1=[single-phone]");
        send(3, "contact-phone", service(3));
        require(view.checks.isEmpty() && context.pickerLaunches == 0, "discovery cannot start a picker");
        admit(service(3), "contact-phone");
        deliver(message(token, 3, "contact-phone", service(3)), ORIGIN, false, reply, false);
        require(view.checks.isEmpty(), "subframe cannot start a picker");
        send(3, "contact-phone", service(3));
        bridge.pause();
        view.confirm("true");
        result(3, "status=cancelled");
        require(context.pickerLaunches == 0, "prelaunch pause fences the picker");
        bridge.resume();

        startPick(4);
        bridge.pause();
        int cancelledCode = context.pickerCode;
        require(bridge.activityResult(cancelledCode, Activity.RESULT_CANCELED, null), "picker cancellation routed");
        context.callbacks.remove().run();
        require(view.checks.isEmpty(), "picker return waits for resume");
        bridge.resume();
        view.confirm("true");
        result(4, "status=cancelled");
        require(!bridge.activityResult(cancelledCode, Activity.RESULT_CANCELED, null), "duplicate callback ignored");
        admit(service(4), "contact-phone");
        send(5, "contact-phone", service(4));
        require(context.pickerLaunches == 1 && view.checks.isEmpty(), "settled picker cannot reopen");

        startPick(5);
        require(!bridge.activityResult(cancelledCode, Activity.RESULT_CANCELED, null), "stale code cannot settle a new picker");
        Intent returned = new Intent();
        returned.pickerResult = JSON.object("status", "denied");
        require(bridge.activityResult(context.pickerCode, Activity.RESULT_OK, returned), "picker result routed");
        workers.remove().run();
        context.callbacks.remove().run();
        view.confirm("true");
        result(5, "status=denied");

        context.phonePicker = false;
        startPick(6);
        context.callbacks.remove().run();
        view.confirm("true");
        result(6, "status=unsupported");
        require(context.pickerLaunches == 2, "provider disappeared before launch");
        context.phonePicker = true;

        returned.pickerResult = JSON.object("status", "completed", "contacts", JSON.object("selected", "Ada"));
        startPick(7);
        require(bridge.activityResult(context.pickerCode, Activity.RESULT_OK, returned), "selected contact routed");
        workers.remove().run();
        context.callbacks.remove().run();
        view.confirm("true");
        result(7, "contacts={selected=Ada}");

        startPick(8);
        bridge.pause();
        require(bridge.activityResult(context.pickerCode, Activity.RESULT_OK, returned), "picker result arrived before resume");
        workers.remove().run();
        context.callbacks.remove().run();
        require(view.checks.isEmpty(), "picker result does not query the paused document");
        bridge.resume();
        require(view.checks.size() == 1, "picker return rechecks the document");
        int beforeRejectedDocument = reply.replies.size();
        view.confirm("false");
        require(reply.replies.size() == beforeRejectedDocument, "document that failed confirmation receives no contact");

        startPick(9);
        require(bridge.activityResult(context.pickerCode, Activity.RESULT_OK, returned), "selected contact queued");
        workers.remove().run();
        context.callbacks.remove().run();
        int replies = reply.replies.size();
        bridge.navigationStarted();
        bridge.navigationCommitted(view.url);
        view.confirm("true");
        require(reply.replies.size() == replies, "queued contact not sent after same-URL document replacement");
        require(!bridge.activityResult(context.pickerCode, Activity.RESULT_OK, returned), "stale result cannot enter the new document");
        bridge.close();
    }

    private static JSONObject schedule(String id, String date) {
        return JSON.object("operation", "schedule", "identifier", id, "title", "Saved note",
                "body", "Go supplied this text", "date", date, "time", "08:15", "route", "/note?id=one");
    }

    private void admitReminder(int id, JSONObject request) {
        bridge.observeGoReply(JSON.object("document", token(), "serviceId", service(id),
                "operation", "reminder-" + request.optString("operation"), "notification", request));
    }

    private void runReminder(int id, JSONObject request) {
        admitReminder(id, request);
        send(id, "reminder-" + request.optString("operation"), service(id));
        view.confirm("true");
    }

    private boolean permission(int code, boolean granted) {
        return bridge.permissionResult(code, new String[]{Manifest.permission.POST_NOTIFICATIONS}, new int[]{granted ? 0 : -1});
    }

    private void reminders() {
        String id = "note";
        JSONObject request = schedule(id, "2050-11-05");
        context.notificationManager = null;
        send(1, "capabilities", null);
        result(1, "notifications/v1=[]");
        context.notificationManager = new NotificationManager();
        context.alarmManager = null;
        send(2, "capabilities", null);
        result(2, "notifications/v1=[status]");
        context.alarmManager = new AlarmManager();
        send(3, "capabilities", null);
        result(3, "notifications/v1=[status, schedule, cancel]");
        require(context.permissionChecks == 0 && context.permissionRequests == 0, "discovery does not check or prompt for permission");

        send(4, "reminder-schedule", service(4));
        admit(service(4), "reminder-schedule");
        send(4, "reminder-schedule", service(4));
        admitReminder(4, request);
        deliver(message(token, 4, "reminder-schedule", service(4)), ORIGIN, false, reply, false);
        deliver(message(token, 4, "reminder-schedule", service(4)), "https://outside.invalid", true, reply, false);
        send(4, "reminder-cancel", service(4));
        send(4, "reminder-schedule", service(99));
        send(4, "reminder-schedule", service(4).replaceFirst("^0", "1"));
        send(4, "reminder-repeat", service(4));
        deliver(message(token, 4, "reminder-schedule", service(4)).replace("]", ",\"forged\"]"),
                ORIGIN, true, reply, false);
        require(view.checks.isEmpty() && context.permissionRequests == 0, "only the Go-admitted operation can run");
        send(4, "reminder-schedule", service(4));
        ValueCallback<String> confirm = view.checks.element();
        view.confirm("true");
        confirm.onReceiveValue("true");
        result(4, "started=true");
        int deniedCode = context.permissionCode;
        bridge.pause();
        require(permission(deniedCode, false), "notification denial routed");
        require(view.checks.isEmpty() && context.alarmManager.writes == 0, "permission result waits for resume");
        bridge.resume();
        view.confirm("true");
        result(4, "status=denied, permission=denied, identifier=note");
        require(!permission(deniedCode, true) && context.permissionRequests == 1, "denial settled once");

        runReminder(5, JSON.object("operation", "status", "identifier", id));
        result(5, "permission=denied, message=No reminder is scheduled.");
        runReminder(6, JSON.object("operation", "cancel", "identifier", id));
        result(6, "status=completed, identifier=note, message=Reminder cancelled.");
        runReminder(7, schedule(id, "2000-01-01"));
        result(7, "status=failed");
        require(context.permissionRequests == 1 && context.alarmManager.writes == 0, "reads, cancellation and invalid time do not prompt");

        runReminder(8, request);
        result(8, "started=true");
        require(!permission(deniedCode, true), "old callback cannot grant a new request");
        require(permission(context.permissionCode, true), "notification grant routed");
        context.notificationPermission = true;
        confirm = view.checks.element();
        view.confirm("true");
        confirm.onReceiveValue("true");
        result(8, "status=completed, identifier=note, permission=authorized");
        runReminder(9, JSON.object("operation", "status", "identifier", id));
        result(9, "message=Reminder is scheduled.");
        require(context.alarmManager.writes == 1, "only the admitted reminder was scheduled");
        runReminder(10, JSON.object("operation", "cancel", "identifier", id));
        require(context.alarmManager.scheduled.isEmpty() && !ReminderReceiver.exists(context, id), "cancel removes the alarm and persisted entry");

        context.notificationManager.channel = new NotificationChannel("gofastr.reminders", "Reminders", NotificationManager.IMPORTANCE_NONE);
        runReminder(11, request);
        result(11, "status=denied");
        require(context.permissionRequests == 2 && context.alarmManager.writes == 1, "blocked channel does not prompt or arm");
        bridge.close();
    }

    private void reminderOwnership() {
        JSONObject request = schedule("note", "2050-11-05");
        send(1, "capabilities", null);
        runReminder(2, request);
        bridge.pause();
        bridge.stop();
        result(2, "status=cancelled");
        require(permission(context.permissionCode, true), "stopped request's callback consumed");
        bridge.resume();
        require(view.checks.isEmpty(), "stopped activity cannot finish an admitted schedule");

        runReminder(3, request);
        Handler.drain();
        result(3, "status=cancelled");
        require(permission(context.permissionCode, true), "expired request's callback consumed");
        require(view.checks.isEmpty(), "expired request cannot confirm a document");

        runReminder(4, request);
        require(permission(context.permissionCode, true), "grant queues confirmation");
        bridge.navigationStarted();
        bridge.navigationCommitted(view.url);
        int replies = reply.replies.size();
        context.notificationPermission = true;
        view.confirm("true");
        require(reply.replies.size() == replies && context.alarmManager.writes == 0,
                "same-URL replacement invalidates permission callbacks");
        context.notificationPermission = false;
        String fresh = token();
        deliver(message(fresh, 1, "capabilities", null), ORIGIN, true, reply, false);
        admitReminder(5, request);
        deliver(message(fresh, 2, "reminder-schedule", service(5)), ORIGIN, true, reply, false);
        view.confirm("true");
        int abandonedCode = context.permissionCode;
        bridge.close();
        require(!permission(abandonedCode, true) && Handler.tasks.isEmpty() && context.alarmManager.writes == 0,
                "activity teardown releases the pending permission callback");
    }

    private void reminderPermissionReturn() {
        JSONObject request = schedule("note", "2050-11-05");
        send(1, "capabilities", null);
        runReminder(2, request);
        result(2, "started=true");
        require(permission(context.permissionCode, true), "grant queues confirmation");
        // The page is replaced while the prompt is open, but no navigation
        // callback has cleared the request: only the document check sees it.
        int replies = reply.replies.size();
        context.notificationPermission = true;
        require(view.checks.size() == 1, "grant checks the document again");
        view.confirm("false");
        require(reply.replies.size() == replies && context.alarmManager.writes == 0 && Handler.tasks.isEmpty(),
                "a changed document cannot schedule after the permission prompt");
        runReminder(3, JSON.object("operation", "status", "identifier", "note"));
        result(3, "message=No reminder is scheduled.");

        context.notificationPermission = false;
        runReminder(4, request);
        result(4, "started=true");
        // Android reports an interrupted request with empty arrays.
        require(bridge.permissionResult(context.permissionCode, new String[0], new int[0]), "interrupted prompt routed");
        context.notificationPermission = true;
        view.confirm("true");
        result(4, "status=cancelled");
        require(context.alarmManager.writes == 0 && Handler.tasks.isEmpty(), "an interrupted prompt schedules nothing");
        bridge.close();
    }

    private void reminderStore() throws Exception {
        context.notificationPermission = true;
        JSONObject repeating = schedule("repeat", "2050-11-05");
        repeating.put("repeat", "every-24-hours");
        require("failed".equals(Reminders.perform(context, repeating).optString("status")) &&
                context.alarmManager.scheduled.isEmpty(), "the WebView adapter cannot schedule repeats");
        JSONObject withBadge = schedule("with-badge", "2050-11-05");
        withBadge.put("badgeCount", 0);
        require("failed".equals(Reminders.perform(context, withBadge).optString("status")) &&
                context.alarmManager.scheduled.isEmpty(), "the WebView adapter cannot schedule badge counts");
        JSONObject withAttachment = schedule("with-attachment", "2050-11-05");
        withAttachment.put("attachment", JSON.object("mediaType", "image/png", "data", "iVBORw0KGgo="));
        require("failed".equals(Reminders.perform(context, withAttachment).optString("status")) &&
                context.alarmManager.scheduled.isEmpty() && !ReminderReceiver.exists(context, "with-attachment"),
                "the WebView adapter cannot schedule image attachments");
        JSONObject withActions = schedule("with-actions", "2050-11-05");
        JSONArray actions = new JSONArray();
        actions.put(JSON.object("id", "open", "label", "Open", "route", "/note?id=one"));
        withActions.put("actions", actions);
        require("failed".equals(Reminders.perform(context, withActions).optString("status")) &&
                context.alarmManager.scheduled.isEmpty() && !ReminderReceiver.exists(context, "with-actions"),
                "the WebView adapter cannot schedule actions");
        for (int i = 0; i < 64; i++) {
            JSONObject request = schedule("note-" + i, "2050-11-05");
            require(ReminderReceiver.scheduleWebView(context, request, Reminders.futureTime(request)), "reminder limit");
        }
        JSONObject existing = schedule("note-0", "2050-11-06");
        long replacement = Reminders.futureTime(existing);
        require(!ReminderReceiver.scheduleWebView(context, schedule("extra", "2050-11-05"), replacement) &&
                ReminderReceiver.scheduleWebView(context, existing, replacement), "capacity allows replacement only");
        context.alarmManager.reject = true;
        try {
            ReminderReceiver.scheduleWebView(context, existing, replacement + 60000);
            throw new AssertionError("alarm failure swallowed");
        } catch (IllegalStateException expected) {
            require(ReminderReceiver.exists(context, "note-0") && context.alarmManager.scheduled.containsValue(replacement),
                    "failed replacement retains the earlier reminder");
        }
        context.alarmManager.reject = false;
        ReminderReceiver.cancel(context, "note-1");
        require(ReminderReceiver.scheduleWebView(context, schedule("extra", "2050-11-05"), 0), "cancellation releases capacity");
        ReminderReceiver receiver = new ReminderReceiver();
        android.app.PendingIntent extra = context.alarms.values().stream()
                .filter(alarm -> alarm.intent.getData().getPathSegments().get(0).equals("extra"))
                .findFirst().orElseThrow();
        receiver.onReceive(context, extra.intent);
        require(!ReminderReceiver.exists(context, "extra"), "delivery consumes the one-shot entry");
        Intent tap = context.notificationManager.tap.intent;
        require("/note?id=one".equals(ReminderReceiver.tapRoute(context, tap)), "notification tap retains the local route");
        require(ReminderReceiver.tapRoute(context, tap.putExtra("route", "//outside.invalid")) == null, "tap rejects external route");
        bridge.close();
    }

    private void admitPayload(int id, String operation, String field, JSONObject payload) {
        bridge.observeGoReply(JSON.object("document", token(), "serviceId", service(id),
                "operation", operation, field, payload));
    }

    private void localeAndThermal() {
        TimeZone previous = TimeZone.getDefault();
        try {
            TimeZone.setDefault(TimeZone.getTimeZone("America/New_York"));
            context.resources.configuration.locales = new LocaleList(Locale.CANADA_FRENCH);
            send(1, "capabilities", null);
            result(1, "deviceinfo/v1=[info, battery, locale, thermal]");
            require(context.power.thermalReads == 0, "discovery did not read thermal state");

            admit(service(2), "locale");
            send(2, "locale", service(2));
            view.confirm("true");
            result(2, "locale={languageTag=fr-CA, timeZone=America/New_York}");

            context.power.thermalStatus = PowerManager.THERMAL_STATUS_SEVERE;
            admit(service(3), "thermal");
            send(3, "thermal", service(3));
            view.confirm("true");
            result(3, "thermal={pressure=severe}");
            require(context.power.thermalReads == 1, "thermal read ran once");

            Build.VERSION.SDK_INT = 28;
            send(4, "capabilities", null);
            result(4, "deviceinfo/v1=[info, battery, locale]");
            admit(service(5), "thermal");
            send(5, "thermal", service(5));
            view.confirm("true");
            result(5, "status=unsupported");
            require(context.power.thermalReads == 1, "API 28 thermal did not call API 29 method");
        } finally {
            Build.VERSION.SDK_INT = 34;
            TimeZone.setDefault(previous);
            bridge.close();
        }
    }

    private void clipboardService() {
        send(1, "capabilities", null);
        result(1, "clipboard/v1=[read, write]");
        require(context.clipboard.reads == 0 && context.clipboard.writes == 0, "discovery untouched clipboard");

        // Write valid text, clear clipboard, and reject invalid/oversized writes.
        admitPayload(2, "clipboard-write", "clipboard", JSON.object("operation", "write", "text", "Hello WebView"));
        send(2, "clipboard-write", service(2));
        view.confirm("true");
        result(2, "status=completed");
        require("Hello WebView".equals(context.clipboard.clip.getItemAt(0).getText().toString()), "clipboard text written");

        admitPayload(3, "clipboard-write", "clipboard", JSON.object("operation", "write", "text", ""));
        send(3, "clipboard-write", service(3));
        view.confirm("true");
        result(3, "status=completed");
        require(context.clipboard.clip == null && context.clipboard.clears == 1, "empty write cleared clipboard on API 28+");

        admitPayload(4, "clipboard-write", "clipboard", JSON.object("operation", "write", "text", "bad\0nul"));
        send(4, "clipboard-write", service(4));
        view.confirm("true");
        result(4, "status=failed");

        String overLimit = "a".repeat((64 << 10) + 1);
        admitPayload(5, "clipboard-write", "clipboard", JSON.object("operation", "write", "text", overLimit));
        send(5, "clipboard-write", service(5));
        view.confirm("true");
        result(5, "status=failed");

        admitPayload(6, "clipboard-write", "clipboard", JSON.object("operation", "write", "text", "\ud800broken"));
        send(6, "clipboard-write", service(6));
        view.confirm("true");
        result(6, "status=failed");
        require(context.clipboard.writes == 1 && context.clipboard.clears == 1, "invalid writes never touched ClipboardManager");

        // Focused read returns plain text.
        context.clipboard.clip = ClipData.newPlainText("", "Copied secret");
        admitPayload(7, "clipboard-read", "clipboard", JSON.object("operation", "read"));
        send(7, "clipboard-read", service(7));
        view.confirm("true");
        result(7, "status=completed");
        result(7, "clipboard={text=Copied secret}");
        require(context.clipboard.reads == 1, "focused read fetched once");

        // Unfocused window refuses clipboard read without touching ClipboardManager.
        view.windowFocused = false;
        admitPayload(8, "clipboard-read", "clipboard", JSON.object("operation", "read"));
        send(8, "clipboard-read", service(8));
        view.confirm("true");
        result(8, "status=cancelled");
        require(context.clipboard.reads == 1, "unfocused read never touched ClipboardManager");
        view.windowFocused = true;

        // Detached WebView refuses clipboard read.
        view.attached = false;
        admitPayload(9, "clipboard-read", "clipboard", JSON.object("operation", "read"));
        send(9, "clipboard-read", service(9));
        view.confirm("true");
        result(9, "status=cancelled");
        require(context.clipboard.reads == 1, "detached WebView read never touched ClipboardManager");
        view.attached = true;

        // Losing window focus while confirm is pending cancels the read.
        admitPayload(10, "clipboard-read", "clipboard", JSON.object("operation", "read"));
        send(10, "clipboard-read", service(10));
        bridge.windowFocusChanged(false);
        view.confirm("true");
        result(10, "status=cancelled");
        require(context.clipboard.reads == 1, "focus loss before confirm cancelled read");

        // Losing window focus during getPrimaryClip discards the read.
        context.clipboard.onRead = () -> bridge.windowFocusChanged(false);
        admitPayload(11, "clipboard-read", "clipboard", JSON.object("operation", "read"));
        send(11, "clipboard-read", service(11));
        view.confirm("true");
        result(11, "status=cancelled");
        require(!reply.replies.get(reply.replies.size() - 1).contains("Copied secret"), "cancelled read leaked clipboard text");
        context.clipboard.onRead = () -> {};

        // Missing ClipboardManager advertises empty capabilities and settles unsupported.
        context.clipboard = null;
        send(12, "capabilities", null);
        result(12, "clipboard/v1=[]");
        admitPayload(13, "clipboard-write", "clipboard", JSON.object("operation", "write", "text", "nope"));
        send(13, "clipboard-write", service(13));
        view.confirm("true");
        result(13, "status=unsupported");
        bridge.close();
    }

    private void sharingService() {
        send(1, "capabilities", null);
        result(1, "sharing/v1=[text]");
        require(context.activityLaunches == 0, "discovery did not launch share chooser");

        // Foreground share-text launches chooser, survives pause, settles on activityResult + resume.
        admitPayload(2, "share-text", "share", JSON.object("title", "My Note", "text", "Share body"));
        send(2, "share-text", service(2));
        view.confirm("true");
        result(2, "started=true");
        require(context.activityLaunches == 1 && Intent.ACTION_CHOOSER.equals(context.launchedIntent.getAction()) &&
                Intent.ACTION_SEND.equals(context.launchedIntent.chooserTarget.getAction()) &&
                "text/plain".equals(context.launchedIntent.chooserTarget.getType()) &&
                "Share body".equals(context.launchedIntent.chooserTarget.getStringExtra(Intent.EXTRA_TEXT)) &&
                "My Note".equals(context.launchedIntent.chooserTarget.getStringExtra(Intent.EXTRA_SUBJECT)),
                "share-text launched ACTION_SEND text/plain chooser");
        int shareCode = context.lastActivityCode;
        int repliesBeforeMismatch = reply.replies.size();
        require(!bridge.activityResult(shareCode + 1, Activity.RESULT_OK, null), "mismatched request code ignored while share open");
        require(reply.replies.size() == repliesBeforeMismatch && view.checks.isEmpty(), "mismatched request code does not settle share");
        bridge.pause();
        require(bridge.activityResult(shareCode, Activity.RESULT_OK, null), "share result routed");
        require(view.checks.isEmpty(), "share result waits for resume");
        bridge.resume();
        view.confirm("true");
        result(2, "status=completed");
        require(!bridge.activityResult(shareCode, Activity.RESULT_OK, null), "share settled once");

        // Cancelled share sheet settles cancelled.
        admitPayload(3, "share-text", "share", JSON.object("text", "Another body"));
        send(3, "share-text", service(3));
        view.confirm("true");
        result(3, "started=true");
        require(bridge.activityResult(context.lastActivityCode, Activity.RESULT_CANCELED, null), "share cancel routed");
        view.confirm("true");
        result(3, "status=cancelled");

        // Navigation while chooser is open drops late activityResult.
        admitPayload(4, "share-text", "share", JSON.object("text", "Navigate away"));
        send(4, "share-text", service(4));
        view.confirm("true");
        int staleShareCode = context.lastActivityCode;
        int repliesBeforeNav = reply.replies.size();
        bridge.navigationStarted();
        bridge.navigationCommitted(view.url);
        require(!bridge.activityResult(staleShareCode, Activity.RESULT_OK, null) &&
                reply.replies.size() == repliesBeforeNav, "stale share result dropped after navigation");

        // Missing handler reports empty capabilities and settles unsupported.
        String fresh = token();
        context.packages.shareTextAvailable = false;
        deliver(message(fresh, 1, "capabilities", null), ORIGIN, true, reply, false);
        result(1, "sharing/v1=[]");
        bridge.observeGoReply(JSON.object("document", fresh, "serviceId", service(5),
                "operation", "share-text", "share", JSON.object("text", "No target")));
        deliver(message(fresh, 2, "share-text", service(5)), ORIGIN, true, reply, false);
        view.confirm("true");
        result(2, "status=unsupported");

        // File shares are refused by observeGoReply.
        JSONArray files = new JSONArray();
        files.put(JSON.object("name", "a.txt"));
        bridge.observeGoReply(JSON.object("document", fresh, "serviceId", service(6),
                "operation", "share-text", "share", JSON.object("text", "With file", "files", files)));
        deliver(message(fresh, 3, "share-text", service(6)), ORIGIN, true, reply, false);
        require(view.checks.isEmpty(), "file share was not admitted");
        bridge.close();
    }

    private void openURLService() {
        send(1, "capabilities", null);
        result(1, "open-url/v1=[open]");
        require(context.activityLaunches == 0, "discovery did not launch URL");

        // Valid HTTPS and HTTP URLs launch ACTION_VIEW + CATEGORY_BROWSABLE.
        admitPayload(2, "open-url", "openURL", JSON.object("url", "HTTPS://example.com/docs?q=1"));
        send(2, "open-url", service(2));
        view.confirm("true");
        result(2, "status=completed");
        require(context.activityLaunches == 1 && Intent.ACTION_VIEW.equals(context.launchedIntent.getAction()) &&
                Intent.CATEGORY_BROWSABLE.equals(context.launchedIntent.getCategory()) &&
                "https://example.com/docs?q=1".equals(context.launchedIntent.getData().toString()),
                "open-url launched normalized HTTPS intent");

        // Invalid schemes, credentials, control chars, whitespace, backslashes, port 0 are rejected.
        int seq = 3;
        for (String bad : new String[]{
                "javascript:alert(1)", "file:///etc/passwd", "intent://example.com", "content://authority/path",
                "ftp://example.com", "https://user:pass@example.com/a", "https://example.com/a\nb",
                "https://example.com/a b", "https://example.com/a\\b", "https://example.com:0/"}) {
            admitPayload(seq, "open-url", "openURL", JSON.object("url", bad));
            send(seq, "open-url", service(seq));
            view.confirm("true");
            result(seq, "status=failed");
            seq++;
        }
        require(context.activityLaunches == 1, "rejected URLs never launched an activity");

        // Missing handler reports unsupported; SecurityException reports denied.
        context.startFailure = new ActivityNotFoundException();
        admitPayload(seq, "open-url", "openURL", JSON.object("url", "http://example.com/help"));
        send(seq, "open-url", service(seq));
        view.confirm("true");
        result(seq, "status=unsupported");
        seq++;

        context.startFailure = new SecurityException("blocked");
        admitPayload(seq, "open-url", "openURL", JSON.object("url", "https://example.com/help"));
        send(seq, "open-url", service(seq));
        view.confirm("true");
        result(seq, "status=denied");
        context.startFailure = null;
        bridge.close();
    }

    private void browserService() {
        send(1, "capabilities", null);
        result(1, "browser/v1=[open]");
        require(context.activityLaunches == 0, "discovery did not launch Custom Tab");

        // Launch Custom Tab -> pause -> stop (covered) -> activityResult -> resume -> completed.
        admitPayload(2, "browser-open", "browser", JSON.object("url", "https://example.com/article", "dismissLabel", "done"));
        send(2, "browser-open", service(2));
        view.confirm("true");
        result(2, "started=true");
        int tabCode = context.lastActivityCode;
        require(context.activityLaunches == 1 && "com.example.browser".equals(context.launchedIntent.getPackage()),
                "Custom Tab launched preferred provider");

        // Overlapping privileged request while Custom Tab is active is rejected without cancelling the tab.
        admit(service(99), "locale");
        send(3, "locale", service(99));
        result(3, "status=failed");

        bridge.pause();
        bridge.stop();
        require(bridge.activityResult(tabCode, Activity.RESULT_CANCELED, null), "Custom Tab closure routed");
        require(view.checks.isEmpty(), "Custom Tab result waits for resume");
        bridge.resume();
        view.confirm("true");
        result(2, "status=completed");
        require(!bridge.activityResult(tabCode, Activity.RESULT_CANCELED, null), "Custom Tab settled once");

        // Immediate return without host stop settles as failed.
        admitPayload(4, "browser-open", "browser", JSON.object("url", "https://example.com/fast"));
        send(4, "browser-open", service(4));
        view.confirm("true");
        require(bridge.activityResult(context.lastActivityCode, Activity.RESULT_CANCELED, null), "immediate return routed");
        view.confirm("true");
        result(4, "status=failed");

        // Invalid URL settles failed without launching.
        int launchesBefore = context.activityLaunches;
        admitPayload(5, "browser-open", "browser", JSON.object("url", "javascript:alert(1)"));
        send(5, "browser-open", service(5));
        view.confirm("true");
        view.confirm("true");
        result(5, "status=failed");
        require(context.activityLaunches == launchesBefore, "invalid browser URL launched nothing");

        // Go retirement cancels and finishes the open Custom Tab.
        admitPayload(6, "browser-open", "browser", JSON.object("url", "https://example.com/retire"));
        send(6, "browser-open", service(6));
        view.confirm("true");
        int retiredCode = context.lastActivityCode;
        bridge.observeGoReply(JSON.object("document", token, "serviceId", service(6)));
        result(6, "status=cancelled");
        require(context.finishedActivityCode == retiredCode, "retirement disposed the active Custom Tab");

        // Navigation/dispose finishes open Custom Tab and drops late activityResult.
        admitPayload(7, "browser-open", "browser", JSON.object("url", "https://example.com/nav"));
        send(7, "browser-open", service(7));
        view.confirm("true");
        int navCode = context.lastActivityCode;
        bridge.navigationStarted();
        require(context.finishedActivityCode == navCode, "navigation disposed the active Custom Tab");
        require(!bridge.activityResult(navCode, Activity.RESULT_CANCELED, null), "stale Custom Tab callback ignored");

        // Missing Custom Tabs provider advertises empty capability and settles unsupported.
        bridge.navigationCommitted(view.url);
        String fresh = token();
        context.packages.customTabsAvailable = false;
        deliver(message(fresh, 1, "capabilities", null), ORIGIN, true, reply, false);
        result(1, "browser/v1=[]");
        bridge.observeGoReply(JSON.object("document", fresh, "serviceId", service(8),
                "operation", "browser-open", "browser", JSON.object("url", "https://example.com/none")));
        deliver(message(fresh, 2, "browser-open", service(8)), ORIGIN, true, reply, false);
        view.confirm("true");
        view.confirm("true");
        result(2, "status=unsupported");
        bridge.close();
    }

    private void appSettingsService() {
        send(1, "capabilities", null);
        result(1, "app-settings/v1=[open-app]");
        require(context.activityLaunches == 0, "discovery did not launch app settings");

        admitPayload(2, "app-settings-open", "appSettings", JSON.object("operation", "open-app"));
        send(2, "app-settings-open", service(2));
        view.confirm("true");
        result(2, "status=completed");
        result(2, "appSettings={handedOff=true}");
        require(context.activityLaunches == 1 && "com.android.settings".equals(context.launchedIntent.getPackage()),
                "app-settings launched explicit system settings handler");

        // Background pause cancels pending app-settings handoff.
        admitPayload(3, "app-settings-open", "appSettings", JSON.object("operation", "open-app"));
        send(3, "app-settings-open", service(3));
        bridge.pause();
        view.confirm("true");
        result(3, "status=cancelled");
        require(context.activityLaunches == 1, "paused app-settings did not launch");
        bridge.resume();

        // Missing system settings handler omits capability and settles unsupported.
        context.packages.appSettingsAvailable = false;
        send(4, "capabilities", null);
        result(4, "app-settings/v1=[]");
        admitPayload(5, "app-settings-open", "appSettings", JSON.object("operation", "open-app"));
        send(5, "app-settings-open", service(5));
        view.confirm("true");
        result(5, "status=unsupported");

        // SecurityException from PackageManager reports failed.
        context.packages.appSettingsAvailable = true;
        context.packages.queryBlocked = true;
        admitPayload(6, "app-settings-open", "appSettings", JSON.object("operation", "open-app"));
        send(6, "app-settings-open", service(6));
        view.confirm("true");
        result(6, "status=failed");
        context.packages.queryBlocked = false;
        bridge.close();
    }

    private void refusesDisallowedAndUntrusted() {
        send(1, "capabilities", null);
        String caps = reply.replies.get(reply.replies.size() - 1);
        for (String refused : new String[]{"iap/v1", "ar/v1", "speech-recognition/v1", "bluetooth-le/v1", "secure-storage/v1"}) {
            require(!caps.contains(refused), "discovery must never advertise " + refused);
        }
        int id = 2;
        for (String forbidden : new String[]{"iap-purchase", "ar-start", "speech-recognize", "bluetooth-scan", "secure-read", "unknown-op"}) {
            admit(service(id), forbidden);
            send(id, forbidden, service(id));
            id++;
        }
        // Non-main-frame and untrusted-origin messages for newly bridged ops are rejected.
        admitPayload(id, "open-url", "openURL", JSON.object("url", "https://example.com"));
        deliver(message(token, id, "open-url", service(id)), ORIGIN, false, reply, false);
        deliver(message(token, id, "open-url", service(id)), "https://outside.invalid", true, reply, false);
        require(view.checks.isEmpty() && context.activityLaunches == 0,
                "disallowed ops, subframes, and untrusted origins never queued or launched");
        bridge.close();
    }

    public static void main(String[] args) throws Exception {
        require(WebViewServices.attach(new WebView(), new Activity(), Runnable::run, ORIGIN, true) == null &&
                WebViewCompat.listener == null, "unsupported engine has no listener");
        WebViewFeature.supported = true;
        new SnapshotChecks(true).providersAndAdmission();
        new SnapshotChecks(true).refusesOverlappingReads();
        new SnapshotChecks(false).lifecycle();
        new SnapshotChecks(true).contactPicker();
        new SnapshotChecks(true).reminders();
        new SnapshotChecks(true).reminderOwnership();
        new SnapshotChecks(true).reminderPermissionReturn();
        new SnapshotChecks(true).reminderStore();
        new SnapshotChecks(true).localeAndThermal();
        new SnapshotChecks(true).clipboardService();
        new SnapshotChecks(true).sharingService();
        new SnapshotChecks(true).openURLService();
        new SnapshotChecks(true).browserService();
        new SnapshotChecks(true).appSettingsService();
        new SnapshotChecks(true).refusesDisallowedAndUntrusted();
    }
}
