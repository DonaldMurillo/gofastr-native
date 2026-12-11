package dev.gofastr.nativeui;

import android.Manifest;
import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.net.Uri;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Log;
import android.webkit.WebView;
import androidx.webkit.JavaScriptReplyProxy;
import androidx.webkit.WebViewCompat;
import androidx.webkit.WebViewFeature;
import java.net.URI;
import java.nio.CharBuffer;
import java.nio.charset.CharacterCodingException;
import java.nio.charset.StandardCharsets;
import java.util.Collections;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.Executor;
import java.util.function.BooleanSupplier;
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
    private static final String CLIPBOARD_READ = "clipboard-read";
    private static final String CLIPBOARD_WRITE = "clipboard-write";
    private static final String SHARE_TEXT = "share-text";
    private static final String OPEN_URL = "open-url";
    private static final String BROWSER_OPEN = "browser-open";
    private static final String APP_SETTINGS_OPEN = "app-settings-open";
    private static final int MAX_TEXT_BYTES = 64 << 10; // sharing.MaxTextBytes
    private static final int MAX_TITLE_BYTES = 200;
    private static final int MAX_URL_BYTES = 2048;
    private static final long CONFIRM_TIMEOUT_MILLIS = 1500;
    private static final long PERMISSION_TIMEOUT_MILLIS = 60000;
    // Separate from the shell's 50x requests, Contacts' 4096+ codes and Browser's 0x4000+ codes.
    private static final int FIRST_PERMISSION_CODE = 600;
    private static final int MAX_PERMISSION_CODE = 2000;
    private static final int FIRST_SHARE_CODE = 2000;
    private static final int MAX_SHARE_CODE = 4096;
    // The page sends a fixed tuple of unescaped ASCII strings and a
    // positive integer. Full matching rejects extras and ambiguous JSON.
    private static final Pattern MESSAGE = Pattern.compile(
            "\\[\"([a-f0-9-]{36})\",([1-9][0-9]{0,15}),\"([a-z-]{1,24})\"(?:,\"([a-f0-9]{32})\")?\\]");

    private final WebView web;
    private final Uri origin;
    private final Snapshots provider;
    private final Activity host;
    private final Contacts contacts;
    private final Browser browser;
    private final Handler main = new Handler(Looper.getMainLooper());
    private int nextPermissionCode = FIRST_PERMISSION_CODE;
    private int permissionCode;
    private int nextShareCode = FIRST_SHARE_CODE;
    private long clipboardGeneration;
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
        JSONObject payload;
        Pending pending;
    }

    private static final class Pending {
        final long id;
        final long deadline = SystemClock.elapsedRealtime() + CONFIRM_TIMEOUT_MILLIS;
        final String serviceId, operation;
        final JSONObject payload;
        final BooleanSupplier clipboardOwner;
        boolean picking;
        boolean browsing;
        int shareCode;
        JSONObject deferredResult;
        boolean checkingDeferredReturn;
        long permissionDeadline;
        Permission permission;
        boolean checkingPermissionReturn;
        Runnable permissionTimeout;

        Pending(long id, String serviceId, String operation, JSONObject payload, BooleanSupplier clipboardOwner) {
            this.id = id;
            this.serviceId = serviceId;
            this.operation = operation;
            this.payload = payload;
            this.clipboardOwner = clipboardOwner;
        }

        boolean isActivityHosted() {
            return picking || browsing || shareCode != 0;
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
        this.browser = new Browser(host, null);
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

    private boolean clipboardWindowFocused(Document page) {
        return foreground && !closed && !host.isFinishing() && current(page) &&
                web.isAttachedToWindow() && web.hasWindowFocus();
    }

    public void windowFocusChanged(boolean focused) {
        if (!focused) clipboardGeneration++;
    }

    public void navigationStarted() {
        clipboardGeneration++;
        if (document != null && document.pending != null) clearPending(document);
        document = null;
        contacts.dispose();
        browser.dispose();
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
        if (pending.deferredResult != null) deliverDeferred(page, pending);
        if (pending.permission != null) finishPermission(page, pending);
    }

    public void pause() {
        foreground = false;
        clipboardGeneration++;
        Document page = document;
        // The picker, share sheet, Custom Tab and notification permission prompt can pause the Activity.
        if (current(page) && page.pending != null && !page.pending.isActivityHosted() && page.pending.permissionDeadline == 0)
            settle(page, JSON.object("status", "cancelled"));
    }

    public void stop() {
        Document page = document;
        if (!current(page) || page.pending == null) return;
        if (page.pending.browsing) browser.stopped();
        else if (reminderOperation(page.pending.operation) != null)
            settle(page, JSON.object("status", "cancelled"));
    }

    public void close() {
        closed = true;
        foreground = false;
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
                if (page.pending.browsing) browser.dispose();
                settle(page, JSON.object("status", "cancelled"));
            }
            if (id.equals(page.serviceId)) {
                page.serviceId = null;
                page.operation = null;
                page.payload = null;
            }
            return;
        }
        if (page.consumed.contains(id)) return;
        JSONObject payload = null;
        String reminder = reminderOperation(operation);
        if (reminder != null) {
            payload = snapshot.optJSONObject("notification");
            if (payload == null || !reminder.equals(payload.optString("operation"))) return;
        } else if (CLIPBOARD_READ.equals(operation)) {
            payload = snapshot.optJSONObject("clipboard");
            if (payload == null || !"read".equals(payload.optString("operation"))) return;
        } else if (CLIPBOARD_WRITE.equals(operation)) {
            payload = snapshot.optJSONObject("clipboard");
            String clipOp = payload == null ? null : payload.optString("operation");
            if (payload == null || (!clipOp.isEmpty() && !"write".equals(clipOp)) || payload.opt("image") != null) return;
        } else if (SHARE_TEXT.equals(operation)) {
            payload = snapshot.optJSONObject("share");
            JSONArray files = payload == null ? null : payload.optJSONArray("files");
            if (payload == null || payload.optString("text").isEmpty() || (files != null && files.length() > 0)) return;
        } else if (OPEN_URL.equals(operation)) {
            payload = snapshot.optJSONObject("openURL");
            if (payload == null || payload.optString("url").isEmpty()) return;
        } else if (BROWSER_OPEN.equals(operation)) {
            payload = snapshot.optJSONObject("browser");
            if (payload == null || payload.optString("url").isEmpty()) return;
        } else if (APP_SETTINGS_OPEN.equals(operation)) {
            payload = snapshot.optJSONObject("appSettings");
            if (payload == null || !AppSettings.OPEN_APP.equals(payload.optString("operation"))) return;
        } else if (!"network-status".equals(operation) && !"device-info".equals(operation) &&
                !"battery".equals(operation) && !"locale".equals(operation) &&
                !"thermal".equals(operation) && !CONTACT_PHONE.equals(operation)) {
            return;
        }
        page.serviceId = id;
        page.operation = operation;
        page.payload = payload;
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
        JSONObject payload = page.payload;
        page.payload = null;
        if (!foreground || page.pending != null) {
            send(reply, id, JSON.object("status", foreground ? "failed" : "cancelled"));
            return;
        }
        BooleanSupplier clipboardOwner = null;
        if (CLIPBOARD_READ.equals(operation)) {
            long generation = clipboardGeneration;
            boolean initiallyFocused = clipboardWindowFocused(page);
            clipboardOwner = () -> initiallyFocused && generation == clipboardGeneration && clipboardWindowFocused(page);
        }
        Pending pending = new Pending(id, serviceId, operation, payload, clipboardOwner);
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
        if (available("locale")) device.put("locale");
        if (available("thermal")) device.put("thermal");
        JSONArray contactModes = new JSONArray();
        if (available(CONTACT_PHONE)) contactModes.put("single-phone");
        JSONArray reminders = new JSONArray();
        for (String operation : new String[]{"status", "schedule", "cancel"}) {
            if (available(REMINDER + operation)) reminders.put(operation);
        }
        JSONArray clipboardModes = new JSONArray();
        if (available(CLIPBOARD_READ)) clipboardModes.put("read");
        if (available(CLIPBOARD_WRITE)) clipboardModes.put("write");
        JSONArray sharingModes = new JSONArray();
        if (available(SHARE_TEXT)) sharingModes.put("text");
        JSONArray openURLModes = new JSONArray();
        if (available(OPEN_URL)) openURLModes.put("open");
        JSONArray browserModes = new JSONArray();
        if (available(BROWSER_OPEN)) browserModes.put("open");
        JSONArray appSettingsModes = new JSONArray();
        if (available(APP_SETTINGS_OPEN)) appSettingsModes.put(AppSettings.OPEN_APP);
        return JSON.object(
                "network/v1", network,
                "deviceinfo/v1", device,
                "contacts/v1", contactModes,
                "notifications/v1", reminders,
                "clipboard/v1", clipboardModes,
                "sharing/v1", sharingModes,
                "open-url/v1", openURLModes,
                "browser/v1", browserModes,
                "app-settings/v1", appSettingsModes);
    }

    private boolean available(String operation) {
        try {
            if (CONTACT_PHONE.equals(operation)) return Contacts.supportsSinglePhone(host);
            if (CLIPBOARD_READ.equals(operation)) return new ClipboardAccess(host).operations().contains("read");
            if (CLIPBOARD_WRITE.equals(operation)) return new ClipboardAccess(host).operations().contains("write");
            if (SHARE_TEXT.equals(operation)) return shareTextAvailable(host);
            if (OPEN_URL.equals(operation)) return host.getPackageManager() != null;
            if (BROWSER_OPEN.equals(operation)) return Browser.available(host);
            if (APP_SETTINGS_OPEN.equals(operation)) return AppSettings.available(host);
            String reminder = reminderOperation(operation);
            return reminder != null ? Reminders.available(host, reminder) : provider.available(operation);
        } catch (RuntimeException unavailable) {
            return false;
        }
    }

    private void complete(Document page, Pending pending, boolean visibleDocument) {
        if (!foreground || !current(page) || page.pending != pending ||
                pending.isActivityHosted() || pending.permissionDeadline != 0) return;
        JSONObject result;
        try {
            if (!visibleDocument || SystemClock.elapsedRealtime() >= pending.deadline) {
                result = JSON.object("status", "cancelled");
            } else if (CONTACT_PHONE.equals(pending.operation)) {
                startContact(page, pending);
                return;
            } else if (SHARE_TEXT.equals(pending.operation)) {
                startShareText(page, pending);
                return;
            } else if (BROWSER_OPEN.equals(pending.operation)) {
                startBrowser(page, pending);
                return;
            } else if (CLIPBOARD_READ.equals(pending.operation)) {
                result = new ClipboardAccess(host).perform(pending.payload, pending.clipboardOwner);
            } else if (CLIPBOARD_WRITE.equals(pending.operation)) {
                result = performClipboardWrite(pending.payload);
            } else if (OPEN_URL.equals(pending.operation)) {
                result = performOpenURL(pending.payload);
            } else if (APP_SETTINGS_OPEN.equals(pending.operation)) {
                result = AppSettings.perform(host, pending.payload, foreground);
            } else if (!available(pending.operation)) {
                result = JSON.object("status", "unsupported");
            } else if (reminderOperation(pending.operation) == null) {
                result = provider.read(pending.operation);
            } else if ((REMINDER + "schedule").equals(pending.operation) && Reminders.needsPermission(host)) {
                requestReminderPermission(page, pending);
                return;
            } else {
                result = Reminders.perform(host, pending.payload);
            }
        } catch (SecurityException denied) {
            result = JSON.object("status", "denied");
        } catch (Exception failed) {
            result = JSON.object("status", "failed");
        }
        if (!foreground || !current(page) || page.pending != pending) return;
        settle(page, result);
    }

    private JSONObject performClipboardWrite(JSONObject request) {
        String text = request == null ? null : request.optString("text");
        if (!validBoundedText(text, MAX_TEXT_BYTES)) {
            return JSON.object("status", "failed", "message", "Clipboard text is invalid or exceeds 64 KiB.");
        }
        return new ClipboardAccess(host).perform(request, null);
    }

    private JSONObject performOpenURL(JSONObject request) {
        URI url = parseExternalURL(request == null ? null : request.optString("url"));
        if (url == null) return JSON.object("status", "failed", "message", "The web URL is invalid.");
        Intent intent = new Intent(Intent.ACTION_VIEW, Uri.parse(url.toASCIIString()).normalizeScheme())
                .addCategory(Intent.CATEGORY_BROWSABLE);
        try {
            host.startActivity(intent);
            return JSON.object("status", "completed", "message", "Link handed off to Android.");
        } catch (ActivityNotFoundException unavailable) {
            return JSON.object("status", "unsupported", "message", "No app can open this web URL.");
        } catch (SecurityException denied) {
            return JSON.object("status", "denied", "message", "Android blocked this web URL.");
        }
    }

    private void startShareText(Document page, Pending pending) {
        String text = pending.payload == null ? null : pending.payload.optString("text");
        String title = pending.payload == null ? "" : pending.payload.optString("title");
        if (text == null || text.isEmpty() || !validBoundedText(text, MAX_TEXT_BYTES) || !validPlainText(title, MAX_TITLE_BYTES)) {
            settle(page, JSON.object("status", "failed", "message", "The share request is invalid."));
            return;
        }
        if (!shareTextAvailable(host)) {
            settle(page, JSON.object("status", "unsupported", "message", "No app can share plain text."));
            return;
        }
        if (nextShareCode >= MAX_SHARE_CODE) {
            settle(page, JSON.object("status", "failed", "message", "Text sharing is unavailable."));
            return;
        }
        Intent send = new Intent(Intent.ACTION_SEND).setType("text/plain");
        send.putExtra(Intent.EXTRA_TEXT, text);
        if (!title.isEmpty()) send.putExtra(Intent.EXTRA_SUBJECT, title);
        int code = nextShareCode++;
        pending.shareCode = code;
        page.sender.postMessage(JSON.object("id", pending.id, "started", true).toString());
        try {
            host.startActivityForResult(Intent.createChooser(send, title.isEmpty() ? "Share" : title), code);
        } catch (ActivityNotFoundException unavailable) {
            pending.shareCode = 0;
            settle(page, JSON.object("status", "unsupported", "message", "No app can share plain text."));
        } catch (SecurityException denied) {
            pending.shareCode = 0;
            settle(page, JSON.object("status", "denied", "message", "Android blocked text sharing."));
        } catch (RuntimeException failed) {
            pending.shareCode = 0;
            settle(page, JSON.object("status", "failed", "message", "Text sharing could not start."));
        }
    }

    private void startBrowser(Document page, Pending pending) {
        page.sender.postMessage(JSON.object("id", pending.id, "started", true).toString());
        pending.browsing = true;
        browser.open(pending.payload, result -> {
            if (!current(page) || page.pending != pending || pending.deferredResult != null) return;
            pending.deferredResult = result;
            if (foreground) deliverDeferred(page, pending);
        });
    }

    private static boolean shareTextAvailable(Context context) {
        PackageManager packages = context.getPackageManager();
        if (packages == null) return false;
        Intent intent = new Intent(Intent.ACTION_SEND).setType("text/plain");
        List<ResolveInfo> matches = packages.queryIntentActivities(intent, PackageManager.MATCH_DEFAULT_ONLY);
        if (matches == null) return false;
        for (ResolveInfo match : matches) {
            if (match != null && match.activityInfo != null && match.activityInfo.exported) return true;
        }
        return false;
    }

    private static URI parseExternalURL(String value) {
        if (value == null || value.isEmpty() || value.length() > MAX_URL_BYTES || value.indexOf('\\') >= 0) return null;
        if (value.getBytes(StandardCharsets.UTF_8).length > MAX_URL_BYTES) return null;
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            if (Character.isISOControl(c) || Character.isWhitespace(c) || Character.isSpaceChar(c)) return null;
            if (Character.isHighSurrogate(c) && i + 1 < value.length() && Character.isLowSurrogate(value.charAt(i + 1))) i++;
            else if (Character.isSurrogate(c)) return null;
        }
        return WebLinks.parse(value, MAX_URL_BYTES);
    }

    private static boolean validBoundedText(String text, int maxBytes) {
        if (text == null || text.length() > maxBytes || text.indexOf('\0') >= 0) return false;
        try {
            return StandardCharsets.UTF_8.newEncoder().encode(CharBuffer.wrap(text)).remaining() <= maxBytes;
        } catch (CharacterCodingException invalid) {
            return false;
        }
    }

    private static boolean validPlainText(String text, int maxBytes) {
        if (!validBoundedText(text, maxBytes)) return false;
        for (int i = 0; i < text.length(); i++) {
            if (Character.isISOControl(text.charAt(i))) return false;
        }
        return true;
    }

    private void requestReminderPermission(Document page, Pending pending) {
        // Validate the device-local time before prompting. Validate it again after the prompt.
        try { Reminders.futureTime(pending.payload); }
        catch (Exception invalid) {
            settle(page, Reminders.invalidTime());
            return;
        }
        if (permissionCode != 0 || nextPermissionCode >= MAX_PERMISSION_CODE) {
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
                    else if (pending.permission == Permission.DENIED) outcome = Reminders.denied(pending.payload);
                    else outcome = Reminders.perform(host, pending.payload);
                } catch (SecurityException denied) {
                    outcome = Reminders.denied(pending.payload);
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
                    if (!current(page) || page.pending != pending || pending.deferredResult != null) return;
                    pending.deferredResult = result;
                    if (foreground) deliverDeferred(page, pending);
                }));
    }

    public boolean activityResult(int code, int status, Intent data) {
        Document page = document;
        if (!current(page) || page.pending == null) return false;
        Pending pending = page.pending;
        if (pending.picking) return contacts.activityResult(code, status, data);
        if (pending.browsing) return browser.activityResult(code);
        if (pending.shareCode != 0 && pending.shareCode == code) {
            pending.shareCode = 0;
            if (pending.deferredResult == null) {
                pending.deferredResult = JSON.object(
                        "status", status == Activity.RESULT_OK ? "completed" : "cancelled",
                        "message", "Share sheet closed. Android does not confirm delivery.");
                if (foreground) deliverDeferred(page, pending);
            }
            return true;
        }
        return false;
    }

    private void deliverDeferred(Document page, Pending pending) {
        if (pending.checkingDeferredReturn) return;
        pending.checkingDeferredReturn = true;
        try {
            // onActivityResult can precede onResume. The renderer may still
            // report a hidden document during resume, so check its identity.
            web.evaluateJavascript(documentCheck(page), result -> {
                pending.checkingDeferredReturn = false;
                if (!foreground || !current(page) || page.pending != pending) return;
                JSONObject outcome = pending.deferredResult;
                clearPending(page);
                if ("true".equals(result)) send(page.sender, pending.id, outcome);
            });
        } catch (RuntimeException departed) {
            pending.checkingDeferredReturn = false;
            if (page.pending == pending) clearPending(page);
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
                case "locale": return context.getResources() != null && context.getResources().getConfiguration() != null;
                case "thermal": return ThermalStatus.available(context);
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
                case "locale": return DeviceLocale.read(context, JSON.object("operation", "locale"));
                case "thermal": return ThermalStatus.snapshot(context, JSON.object("operation", "thermal"));
                default: throw new IllegalArgumentException("Unknown snapshot operation");
            }
        }
    }
}
