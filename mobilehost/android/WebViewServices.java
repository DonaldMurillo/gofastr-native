package dev.gofastr.nativeui;

import android.Manifest;
import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Log;
import android.webkit.WebView;
import androidx.webkit.JavaScriptReplyProxy;
import androidx.webkit.WebViewCompat;
import androidx.webkit.WebViewFeature;
import java.util.Collections;
import java.util.HashSet;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.Executor;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import org.json.JSONArray;
import org.json.JSONObject;

/** The Android WebView's foreground service channel. All state belongs to the UI thread. */
public final class WebViewServices {
    private static final String TAG = "gofastr-native";
    private static final String CHANNEL = "__gofastrAndroidSnapshots";
    private static final String CONTACT_PHONE = "contact-phone";
    private static final String REMINDER = "reminder-";
    private static final long CONFIRM_TIMEOUT_MILLIS = 1500;
    private static final long PERMISSION_TIMEOUT_MILLIS = 60000;
    // The page sends a fixed tuple of unescaped ASCII strings and a
    // positive integer. Full matching rejects extras and ambiguous JSON.
    private static final Pattern MESSAGE = Pattern.compile(
            "\\[\"([a-f0-9-]{36})\",([1-9][0-9]{0,15}),\"([a-z-]{1,24})\"(?:,\"([a-f0-9]{32})\")?\\]");

    private final WebView web;
    private final Uri origin;
    private final Snapshots provider;
    private final Activity host;
    private final Contacts contacts;
    private final Handler main = new Handler(Looper.getMainLooper());
    // Separate from the shell's 50x requests and the contact picker's 4096+ codes.
    private int nextPermissionCode = 600;
    private int permissionCode;
    private Document document;
    private boolean foreground;
    private boolean closed;

    private enum Permission { GRANTED, DENIED, CANCELLED }

    private static final class Document {
        String token;
        JavaScriptReplyProxy sender;
        long lastMessage;
        final Set<String> consumed = new HashSet<>();
        String serviceId, operation;
        JSONObject notification;
        Pending pending;
    }

    private static final class Pending {
        final long id;
        final long deadline = SystemClock.elapsedRealtime() + CONFIRM_TIMEOUT_MILLIS;
        final String serviceId, operation;
        final JSONObject notification;
        boolean picking;
        JSONObject contactResult;
        long permissionDeadline;
        Permission permission;
        boolean checkingPermissionReturn;
        Runnable permissionTimeout;
        Pending(long id, String serviceId, String operation, JSONObject notification) {
            this.id = id;
            this.serviceId = serviceId;
            this.operation = operation;
            this.notification = notification;
        }
    }

    public static WebViewServices attach(WebView web, Activity host, Executor worker, String origin, boolean network) {
        try {
            if (!WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) return null;
            WebViewServices services = new WebViewServices(web, Uri.parse(origin), host, worker, network);
            WebViewCompat.addWebMessageListener(web, CHANNEL, Collections.singleton(origin),
                    (view, message, source, mainFrame, reply) -> {
                        if (message.getPorts() == null || message.getPorts().length == 0)
                            services.receive(view, source, mainFrame, message.getData(), reply);
                    });
            return services;
        } catch (RuntimeException | LinkageError unavailable) {
            Log.w(TAG, "The WebView service channel is unavailable", unavailable);
            return null;
        }
    }

    private WebViewServices(WebView web, Uri origin, Activity host, Executor worker, boolean network) {
        this.web = web;
        this.origin = origin;
        this.provider = new Snapshots(host, network);
        this.host = host;
        this.contacts = new Contacts(host, worker);
    }

    private boolean trusted(Uri url) {
        return url != null && origin.getScheme().equals(url.getScheme()) &&
                origin.getHost().equals(url.getHost()) && url.getUserInfo() == null &&
                (url.getPort() == -1 || url.getPort() == 443);
    }

    private boolean current(Document page) {
        if (closed || page == null || page != document || page.token == null) return false;
        String url = web.getUrl();
        return url != null && trusted(Uri.parse(url));
    }

    public void navigationStarted() {
        if (document != null && document.pending != null) clearPending(document);
        document = null;
        contacts.dispose();
    }

    public void navigationCommitted(String url) {
        if (closed || document != null || url == null || !url.equals(web.getUrl()) || !trusted(Uri.parse(url))) return;
        Document page = new Document();
        document = page;
        page.token = UUID.randomUUID().toString();
        // A commit is the earliest point at which Android guarantees the previous
        // document is gone. Only the committed top document receives this challenge.
        web.evaluateJavascript("if (window === window.top && location.origin === " + JSONObject.quote(origin.toString()) +
                ") { Object.defineProperty(window, '__gofastrAndroidSnapshotDocument', {value:" +
                JSONObject.quote(page.token) + "}); window.dispatchEvent(new Event('gofastr-android-snapshot-ready')); }", null);
    }

    public void resume() {
        foreground = !closed;
        Document page = document;
        if (!current(page) || page.pending == null) return;
        Pending pending = page.pending;
        if (pending.contactResult != null) deliverContact(page, pending);
        if (pending.permission != null) finishPermission(page, pending);
    }

    public void pause() {
        foreground = false;
        Document page = document;
        // The picker and notification permission prompt can pause the Activity.
        if (current(page) && page.pending != null && !page.pending.picking && page.pending.permissionDeadline == 0)
            settle(page, JSON.object("status", "cancelled"));
    }

    public void stop() {
        Document page = document;
        if (current(page) && page.pending != null && page.pending.notification != null)
            settle(page, JSON.object("status", "cancelled"));
    }

    public void close() {
        closed = true;
        permissionCode = 0;
        navigationStarted();
        try { WebViewCompat.removeWebMessageListener(web, CHANNEL); }
        catch (RuntimeException unavailable) { Log.w(TAG, "Could not remove the WebView service listener", unavailable); }
    }

    /** Records the opaque identity only when Go's completion actually admits the service. */
    public void observeGoReply(JSONObject snapshot) {
        Document page = document;
        if (snapshot == null || !current(page) || !page.token.equals(snapshot.optString("document"))) return;
        String id = snapshot.optString("serviceId");
        if (!id.matches("[a-f0-9]{32}")) return;
        String operation = snapshot.optString("operation");
        if (operation.isEmpty()) {
            page.consumed.add(id);
            if (page.pending != null && id.equals(page.pending.serviceId)) {
                if (page.pending.picking) contacts.dispose();
                settle(page, JSON.object("status", "cancelled"));
            }
            if (id.equals(page.serviceId)) {
                page.serviceId = null;
                page.operation = null;
                page.notification = null;
            }
            return;
        }
        if (page.consumed.contains(id)) return;
        JSONObject notification = snapshot.optJSONObject("notification");
        String reminder = reminderOperation(operation);
        if (reminder != null) {
            if (notification == null || !reminder.equals(notification.optString("operation"))) return;
        } else if (!"network-status".equals(operation) && !"device-info".equals(operation) &&
                !"battery".equals(operation) && !CONTACT_PHONE.equals(operation)) return;
        page.serviceId = id;
        page.operation = operation;
        page.notification = reminder == null ? null : notification;
    }

    void receive(WebView view, Uri source, boolean mainFrame, String message, JavaScriptReplyProxy reply) {
        Document page = document;
        if (view != web || !mainFrame || !trusted(source) || !current(page) ||
                message == null || message.length() > 256) return;
        Matcher incoming = MESSAGE.matcher(message);
        if (!incoming.matches() || !page.token.equals(incoming.group(1)) ||
                (page.sender != null && page.sender != reply)) return;
        long id = Long.parseLong(incoming.group(2));
        if (id <= page.lastMessage || id > 9007199254740991L) return;
        String operation = incoming.group(3);
        String serviceId = incoming.group(4);
        if ("capabilities".equals(operation) && serviceId == null) {
            page.sender = reply;
            page.lastMessage = id;
            send(reply, id, foreground ? capabilities() : new JSONObject());
            return;
        }
        if (page.sender == null || serviceId == null || !serviceId.equals(page.serviceId) ||
                !operation.equals(page.operation) || page.consumed.contains(serviceId)) return;
        page.lastMessage = id;
        page.consumed.add(serviceId);
        JSONObject notification = page.notification;
        page.notification = null;
        if (!foreground || page.pending != null) {
            send(reply, id, JSON.object("status", foreground ? "failed" : "cancelled"));
            return;
        }
        Pending pending = new Pending(id, serviceId, operation, notification);
        page.pending = pending;
        // Confirm which document the renderer can execute in now, even if a
        // navigation or visibility callback is still waiting on the UI thread.
        try {
            web.evaluateJavascript(documentCheck(page) + " && !document.hidden",
                    result -> complete(page, pending, "true".equals(result)));
        } catch (RuntimeException departed) {
            if (page.pending == pending) settle(page, JSON.object("status", "cancelled"));
        }
    }

    private static String reminderOperation(String operation) {
        switch (operation) {
            case REMINDER + "status": return "status";
            case REMINDER + "schedule": return "schedule";
            case REMINDER + "cancel": return "cancel";
            default: return null;
        }
    }

    private JSONObject capabilities() {
        JSONArray network = new JSONArray();
        JSONArray device = new JSONArray();
        if (available("network-status")) network.put("status");
        if (available("device-info")) device.put("info");
        if (available("battery")) device.put("battery");
        JSONArray contactModes = new JSONArray();
        if (available(CONTACT_PHONE)) contactModes.put("single-phone");
        JSONArray reminders = new JSONArray();
        for (String operation : new String[]{"status", "schedule", "cancel"}) {
            if (available(REMINDER + operation)) reminders.put(operation);
        }
        return JSON.object("network/v1", network, "deviceinfo/v1", device, "contacts/v1", contactModes,
                "notifications/v1", reminders);
    }

    private boolean available(String operation) {
        try {
            if (CONTACT_PHONE.equals(operation)) return Contacts.supportsSinglePhone(host);
            String reminder = reminderOperation(operation);
            return reminder != null ? Reminders.available(host, reminder) : provider.available(operation);
        }
        catch (RuntimeException unavailable) { return false; }
    }

    private void complete(Document page, Pending pending, boolean visibleDocument) {
        if (!foreground || !current(page) || page.pending != pending || pending.picking || pending.permissionDeadline != 0) return;
        JSONObject result;
        try {
            if (!visibleDocument || SystemClock.elapsedRealtime() >= pending.deadline) result = JSON.object("status", "cancelled");
            else if (CONTACT_PHONE.equals(pending.operation)) {
                startContact(page, pending);
                return;
            } else if (!available(pending.operation)) result = JSON.object("status", "unsupported");
            else if (pending.notification == null) result = provider.read(pending.operation);
            else if ((REMINDER + "schedule").equals(pending.operation) && Reminders.needsPermission(host)) {
                requestReminderPermission(page, pending);
                return;
            } else result = Reminders.perform(host, pending.notification);
        } catch (SecurityException denied) {
            result = JSON.object("status", "denied");
        } catch (Exception failed) {
            result = JSON.object("status", "failed");
        }
        if (!foreground || !current(page) || page.pending != pending) return;
        settle(page, result);
    }

    private void requestReminderPermission(Document page, Pending pending) {
        // Validate the device-local time before prompting. Validate it again after the prompt.
        try { Reminders.futureTime(pending.notification); }
        catch (Exception invalid) {
            settle(page, Reminders.invalidTime());
            return;
        }
        if (permissionCode != 0 || nextPermissionCode >= 4096) {
            settle(page, JSON.object("status", "failed"));
            return;
        }
        pending.permissionDeadline = SystemClock.elapsedRealtime() + PERMISSION_TIMEOUT_MILLIS;
        pending.permissionTimeout = () -> {
            if (page.pending != pending) return;
            if (current(page)) settle(page, JSON.object("status", "cancelled"));
            else clearPending(page);
        };
        main.postDelayed(pending.permissionTimeout, PERMISSION_TIMEOUT_MILLIS);
        page.sender.postMessage(JSON.object("id", pending.id, "started", true).toString());
        permissionCode = nextPermissionCode++;
        try { host.requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, permissionCode); }
        catch (RuntimeException unavailable) {
            permissionCode = 0;
            throw unavailable;
        }
    }

    public boolean permissionResult(int code, String[] permissions, int[] results) {
        if (permissionCode == 0 || permissionCode != code) return false;
        permissionCode = 0;
        Document page = document;
        if (!current(page) || page.pending == null || page.pending.permissionDeadline == 0) return true;
        Pending pending = page.pending;
        if (permissions.length != 1 || results.length != 1 || !Manifest.permission.POST_NOTIFICATIONS.equals(permissions[0])) {
            pending.permission = Permission.CANCELLED;
        } else {
            pending.permission = results[0] == PackageManager.PERMISSION_GRANTED ? Permission.GRANTED : Permission.DENIED;
        }
        if (foreground) finishPermission(page, pending);
        return true;
    }

    private void finishPermission(Document page, Pending pending) {
        if (pending.checkingPermissionReturn) return;
        pending.checkingPermissionReturn = true;
        try {
            web.evaluateJavascript(documentCheck(page), result -> {
                pending.checkingPermissionReturn = false;
                if (!foreground || !current(page) || page.pending != pending) return;
                if (!"true".equals(result)) {
                    clearPending(page);
                    return;
                }
                JSONObject outcome;
                try {
                    if (SystemClock.elapsedRealtime() >= pending.permissionDeadline || pending.permission == Permission.CANCELLED)
                        outcome = JSON.object("status", "cancelled");
                    else if (pending.permission == Permission.DENIED) outcome = Reminders.denied(pending.notification);
                    else outcome = Reminders.perform(host, pending.notification);
                } catch (SecurityException denied) {
                    outcome = Reminders.denied(pending.notification);
                } catch (Exception failed) {
                    outcome = JSON.object("status", "failed");
                }
                settle(page, outcome);
            });
        } catch (RuntimeException departed) {
            if (page.pending == pending) clearPending(page);
        }
    }

    private void clearPending(Document page) {
        Pending pending = page.pending;
        page.pending = null;
        if (pending.permissionTimeout != null) main.removeCallbacks(pending.permissionTimeout);
    }

    private void settle(Document page, JSONObject result) {
        long id = page.pending.id;
        clearPending(page);
        send(page.sender, id, result);
    }

    private static String documentCheck(Document page) {
        return "window.__gofastrAndroidSnapshotDocument === " + JSONObject.quote(page.token);
    }

    private void startContact(Document page, Pending pending) {
        // Acknowledge the launch attempt before the picker hides the WebView.
        // Its result can take longer than the snapshot channel's reply timeout.
        page.sender.postMessage(JSON.object("id", pending.id, "started", true).toString());
        pending.picking = true;
        JSONArray fields = new JSONArray();
        fields.put("phone");
        contacts.start(JSON.object("multiple", false, "fields", fields),
                result -> host.runOnUiThread(() -> {
                    if (!current(page) || page.pending != pending || pending.contactResult != null) return;
                    pending.contactResult = result;
                    if (foreground) deliverContact(page, pending);
                }));
    }

    public boolean activityResult(int code, int status, Intent data) {
        Document page = document;
        return current(page) && page.pending != null && page.pending.picking &&
                contacts.activityResult(code, status, data);
    }

    private void deliverContact(Document page, Pending pending) {
        try {
            // onActivityResult can precede onResume. The renderer may still
            // report a hidden document during resume, so check its identity.
            web.evaluateJavascript(documentCheck(page), result -> {
                if (!foreground || !current(page) || page.pending != pending) return;
                page.pending = null;
                if ("true".equals(result)) send(page.sender, pending.id, pending.contactResult);
            });
        } catch (RuntimeException departed) {
            page.pending = null;
        }
    }

    private static void send(JavaScriptReplyProxy reply, long id, JSONObject result) {
        try { reply.postMessage(JSON.object("id", id, "result", result).toString()); }
        catch (RuntimeException departed) { Log.w(TAG, "The WebView service reply could not be delivered", departed); }
    }

    private static final class Snapshots {
        private final Context context;
        private final boolean network;

        Snapshots(Context context, boolean network) {
            this.context = context;
            this.network = network;
        }

        boolean available(String operation) {
            switch (operation) {
                case "network-status": return network && context.getSystemService(Context.CONNECTIVITY_SERVICE) != null;
                case "device-info": return context.getPackageManager() != null;
                case "battery": return context.getSystemService(Context.POWER_SERVICE) != null;
                default: return false;
            }
        }

        JSONObject read(String operation) throws Exception {
            switch (operation) {
                case "network-status":
                    if (!network || context.checkSelfPermission(Manifest.permission.ACCESS_NETWORK_STATE) != PackageManager.PERMISSION_GRANTED)
                        throw new SecurityException();
                    return NetworkStatus.perform(context, JSON.object("operation", "status"));
                case "device-info": return DeviceInfo.snapshot(context, JSON.object("operation", "info"));
                case "battery": return DeviceInfo.snapshot(context, JSON.object("operation", "battery"));
                default: throw new IllegalArgumentException("Unknown snapshot operation");
            }
        }
    }
}
