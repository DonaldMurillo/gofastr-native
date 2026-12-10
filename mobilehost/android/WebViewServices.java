package dev.gofastr.nativeui;

import android.Manifest;
import android.content.Context;
import android.content.pm.PackageManager;
import android.net.Uri;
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
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import org.json.JSONArray;
import org.json.JSONObject;

/** The Android WebView's foreground snapshot channel. All state belongs to the UI thread. */
public final class WebViewServices {
    private static final String TAG = "gofastr-native";
    private static final String CHANNEL = "__gofastrAndroidSnapshots";
    private static final long CONFIRM_TIMEOUT_MILLIS = 1500;
    // The page sends a fixed tuple of unescaped ASCII strings and a
    // positive integer. Full matching rejects extras and ambiguous JSON.
    private static final Pattern MESSAGE = Pattern.compile(
            "\\[\"([a-f0-9-]{36})\",([1-9][0-9]{0,15}),\"([a-z-]{1,24})\"(?:,\"([a-f0-9]{32})\")?\\]");

    private final WebView web;
    private final Uri origin;
    private final Snapshots provider;
    private Document document;
    private boolean foreground;
    private boolean closed;

    private static final class Document {
        String token;
        JavaScriptReplyProxy sender;
        long lastMessage;
        final Set<String> consumed = new HashSet<>();
        String serviceId, operation;
        Pending pending;
    }

    private static final class Pending {
        final long id;
        final long deadline = SystemClock.elapsedRealtime() + CONFIRM_TIMEOUT_MILLIS;
        final String serviceId, operation;
        Pending(long id, String serviceId, String operation) {
            this.id = id;
            this.serviceId = serviceId;
            this.operation = operation;
        }
    }

    public static WebViewServices attach(WebView web, Context context, String origin, boolean network) {
        try {
            if (!WebViewFeature.isFeatureSupported(WebViewFeature.WEB_MESSAGE_LISTENER)) return null;
            WebViewServices services = new WebViewServices(web, Uri.parse(origin), new Snapshots(context, network));
            WebViewCompat.addWebMessageListener(web, CHANNEL, Collections.singleton(origin),
                    (view, message, source, mainFrame, reply) -> {
                        if (message.getPorts() == null || message.getPorts().length == 0)
                            services.receive(view, source, mainFrame, message.getData(), reply);
                    });
            return services;
        } catch (RuntimeException | LinkageError unavailable) {
            Log.w(TAG, "The WebView snapshot channel is unavailable", unavailable);
            return null;
        }
    }

    private WebViewServices(WebView web, Uri origin, Snapshots provider) {
        this.web = web;
        this.origin = origin;
        this.provider = provider;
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
        document = null;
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

    public void resume() { foreground = !closed; }

    public void pause() {
        foreground = false;
        Document page = document;
        if (current(page) && page.pending != null) {
            Pending pending = page.pending;
            page.pending = null;
            send(page.sender, pending.id, JSON.object("status", "cancelled"));
        }
    }

    public void close() {
        closed = true;
        document = null;
        try { WebViewCompat.removeWebMessageListener(web, CHANNEL); }
        catch (RuntimeException unavailable) { Log.w(TAG, "Could not remove the WebView snapshot listener", unavailable); }
    }

    /** Records the opaque identity only when Go's completion actually admits the service. */
    public void observeGoReply(JSONObject snapshot) {
        Document page = document;
        if (snapshot == null || !current(page) || !page.token.equals(snapshot.optString("document"))) return;
        String id = snapshot.optString("serviceId");
        if (!id.matches("[a-f0-9]{32}")) return;
        String operation = snapshot.optString("operation");
        if (operation.isEmpty()) {
            if (page.pending != null && id.equals(page.pending.serviceId)) {
                Pending pending = page.pending;
                page.pending = null;
                send(page.sender, pending.id, JSON.object("status", "cancelled"));
            }
            if (id.equals(page.serviceId)) {
                page.consumed.add(id);
                page.serviceId = null;
                page.operation = null;
            }
        } else if (!page.consumed.contains(id) && ("network-status".equals(operation) || "device-info".equals(operation) || "battery".equals(operation))) {
            page.serviceId = id;
            page.operation = operation;
        }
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
        if (!foreground || page.pending != null) {
            send(reply, id, JSON.object("status", foreground ? "failed" : "cancelled"));
            return;
        }
        Pending pending = new Pending(id, serviceId, operation);
        page.pending = pending;
        // Confirm which document the renderer can execute in now, even if a
        // navigation or visibility callback is still waiting on the UI thread.
        String check = "window.__gofastrAndroidSnapshotDocument === " + JSONObject.quote(page.token) + " && !document.hidden";
        try {
            web.evaluateJavascript(check, result -> complete(page, pending, "true".equals(result)));
        } catch (RuntimeException departed) {
            page.pending = null;
            send(reply, id, JSON.object("status", "cancelled"));
        }
    }

    private JSONObject capabilities() {
        JSONArray network = new JSONArray();
        JSONArray device = new JSONArray();
        if (available("network-status")) network.put("status");
        if (available("device-info")) device.put("info");
        if (available("battery")) device.put("battery");
        return JSON.object("network/v1", network, "deviceinfo/v1", device);
    }

    private boolean available(String operation) {
        try { return provider.available(operation); }
        catch (RuntimeException unavailable) { return false; }
    }

    private void complete(Document page, Pending pending, boolean visibleDocument) {
        if (!foreground || !current(page) || page.pending != pending) return;
        JSONObject result;
        try {
            if (!visibleDocument || SystemClock.elapsedRealtime() >= pending.deadline) result = JSON.object("status", "cancelled");
            else result = provider.available(pending.operation) ? provider.read(pending.operation) : JSON.object("status", "unsupported");
        } catch (SecurityException denied) {
            result = JSON.object("status", "denied");
        } catch (Exception failed) {
            result = JSON.object("status", "failed");
        }
        if (!foreground || !current(page) || page.pending != pending) return;
        page.pending = null;
        send(page.sender, pending.id, result);
    }

    private static void send(JavaScriptReplyProxy reply, long id, JSONObject result) {
        try { reply.postMessage(JSON.object("id", id, "result", result).toString()); }
        catch (RuntimeException departed) { Log.w(TAG, "The WebView snapshot reply could not be delivered", departed); }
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
