package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Bundle;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URI;
import java.net.URL;
import java.util.Arrays;
import java.util.Collections;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Consumer;

/**
 * Native Android service extension for {@code gofastr.transfers/v1}.
 *
 * <p>Uses only {@link ExtensionHost}, {@link Extensions}, and standard Android
 * SDK API 24+ classes. All transfer state transitions, checkpoint persistence,
 * staging cleanup, and validation are delegated to {@link TransferPolicy}.
 */
public final class GofastrTransfers implements Extensions.ServiceFactory {
    public static final String NAME = "gofastr.transfers/v1";

    private static final int CONNECT_TIMEOUT_MS = 15_000;
    private static final int READ_TIMEOUT_MS = 30_000;
    private static final int MAX_REDIRECTS = 3;
    private static final int UPLOAD_BUFFER_BYTES = 16 * 1024;

    private final Object stateLock = new Object();
    private TransferPolicy policy;
    private ExecutorService transferWorkers;
    private Application registeredApp;
    private Application.ActivityLifecycleCallbacks lifecycleHook;

    public GofastrTransfers() {}

    @Override
    public Map<String, String> capabilities(ExtensionHost host) {
        return Collections.singletonMap(NAME, "available");
    }

    @Override
    public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        return Collections.singletonMap(
            NAME,
            Arrays.asList("enqueue", "status", "pause", "resume", "cancel", "cleanup")
        );
    }

    @Override
    public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception {
        AtomicBoolean settled = new AtomicBoolean(false);
        Consumer<JSONObject> settleOnce = outcome -> {
            if (!settled.compareAndSet(false, true)) {
                return;
            }
            host.post(() -> result.accept(outcome));
        };

        if (request == null) {
            settleOnce.accept(failedOutcome("Transfer request is required."));
            return;
        }

        Activity activity = host.activity();
        if (activity == null) {
            settleOnce.accept(failedOutcome("Transfer host activity is unavailable."));
            return;
        }

        host.execute(() -> {
            try {
                TransferPolicy activePolicy = ensurePolicy(activity);
                JSONObject payload = handleRequest(activePolicy, request);
                settleOnce.accept(new JSONObject().put("status", "completed").put("result", payload));
            } catch (TransferPolicy.PolicyException e) {
                settleOnce.accept(failedOutcome(e.getMessage()));
            } catch (Exception e) {
                settleOnce.accept(failedOutcome("Transfer operation failed."));
            }
        });
    }

    private TransferPolicy ensurePolicy(Activity activity) throws IOException {
        synchronized (stateLock) {
            if (policy != null && !policy.isDisposed()) {
                return policy;
            }
            Context appContext = activity.getApplicationContext();
            File storageRoot = new File(appContext.getFilesDir(), "gofastr-transfers");
            ExecutorService workers = Executors.newFixedThreadPool(2, runnable -> {
                Thread t = new Thread(runnable, "gofastr-transfers");
                t.setDaemon(true);
                return t;
            });
            TransferPolicy.NetworkPolicy networkPolicy = allowMetered -> isNetworkAllowed(appContext, allowMetered);
            TransferPolicy created = new TransferPolicy(storageRoot, new HttpChunkTransport(), networkPolicy, workers);
            policy = created;
            transferWorkers = workers;

            Application app = activity.getApplication();
            if (app != null && lifecycleHook == null) {
                Application.ActivityLifecycleCallbacks hook = new Application.ActivityLifecycleCallbacks() {
                    @Override public void onActivityCreated(Activity a, Bundle savedInstanceState) {}
                    @Override public void onActivityStarted(Activity a) {}
                    @Override public void onActivityResumed(Activity a) {}
                    @Override public void onActivityPaused(Activity a) {}
                    @Override public void onActivityStopped(Activity a) {}
                    @Override public void onActivitySaveInstanceState(Activity a, Bundle outState) {}

                    @Override
                    public void onActivityDestroyed(Activity a) {
                        if (a == activity && a.isFinishing()) {
                            teardown();
                        }
                    }
                };
                app.registerActivityLifecycleCallbacks(hook);
                registeredApp = app;
                lifecycleHook = hook;
            }
            return created;
        }
    }

    private void teardown() {
        TransferPolicy activePolicy;
        ExecutorService workers;
        Application app;
        Application.ActivityLifecycleCallbacks hook;
        synchronized (stateLock) {
            activePolicy = policy;
            workers = transferWorkers;
            app = registeredApp;
            hook = lifecycleHook;
            policy = null;
            transferWorkers = null;
            registeredApp = null;
            lifecycleHook = null;
        }
        if (app != null && hook != null) {
            try {
                app.unregisterActivityLifecycleCallbacks(hook);
            } catch (Exception ignored) {
            }
        }
        if (activePolicy != null) {
            activePolicy.shutdown();
        }
        if (workers != null) {
            workers.shutdownNow();
        }
    }

    private static JSONObject handleRequest(TransferPolicy activePolicy, JSONObject request)
            throws TransferPolicy.PolicyException, IOException, JSONException {
        String op = request.optString("operation", "");
        switch (op) {
            case "enqueue": {
                if (request.has("transferId") && !request.optString("transferId", "").isEmpty()) {
                    throw new TransferPolicy.PolicyException("enqueue must not specify transferId.");
                }
                String direction = request.optString("direction", "");
                String url = request.optString("url", "");
                String localPath = request.optString("localPath", "");
                long maxBytes = request.optLong("maxBytes", -1L);
                String expectedSha256 = request.optString("expectedSha256", "");
                boolean allowMetered = request.optBoolean("allowMetered", false);
                Map<String, String> headers = parseHeaders(request.optJSONObject("headers"));
                TransferPolicy.TransferSnapshot snapshot = activePolicy.enqueue(
                    new TransferPolicy.TransferRequest(direction, url, localPath, maxBytes, expectedSha256, headers, allowMetered)
                );
                return new JSONObject()
                    .put("operation", "enqueue")
                    .put("transfer", snapshotToJson(snapshot));
            }
            case "status": {
                rejectEnqueueFields(request);
                String transferId = request.optString("transferId", "");
                if (!transferId.isEmpty()) {
                    TransferPolicy.TransferSnapshot snapshot = activePolicy.status(transferId);
                    return new JSONObject()
                        .put("operation", "status")
                        .put("transfer", snapshotToJson(snapshot));
                }
                List<TransferPolicy.TransferSnapshot> list = activePolicy.list();
                JSONArray items = new JSONArray();
                for (TransferPolicy.TransferSnapshot item : list) {
                    items.put(snapshotToJson(item));
                }
                return new JSONObject()
                    .put("operation", "status")
                    .put("transfers", items);
            }
            case "pause": {
                rejectEnqueueFields(request);
                TransferPolicy.TransferSnapshot snapshot = activePolicy.pause(request.optString("transferId", ""));
                return new JSONObject()
                    .put("operation", "pause")
                    .put("transfer", snapshotToJson(snapshot));
            }
            case "resume": {
                rejectEnqueueFields(request);
                TransferPolicy.TransferSnapshot snapshot = activePolicy.resume(request.optString("transferId", ""));
                return new JSONObject()
                    .put("operation", "resume")
                    .put("transfer", snapshotToJson(snapshot));
            }
            case "cancel": {
                rejectEnqueueFields(request);
                TransferPolicy.TransferSnapshot snapshot = activePolicy.cancel(request.optString("transferId", ""));
                return new JSONObject()
                    .put("operation", "cancel")
                    .put("transfer", snapshotToJson(snapshot));
            }
            case "cleanup": {
                rejectEnqueueFields(request);
                if (!request.optString("transferId", "").isEmpty()) {
                    throw new TransferPolicy.PolicyException("cleanup must not specify transferId.");
                }
                TransferPolicy.CleanupResult cleaned = activePolicy.cleanup();
                return new JSONObject()
                    .put("operation", "cleanup")
                    .put("removedEntries", cleaned.removedEntries)
                    .put("removedPartFiles", cleaned.removedPartFiles);
            }
            default:
                throw new TransferPolicy.PolicyException("Unsupported transfer operation.");
        }
    }

    private static void rejectEnqueueFields(JSONObject request) throws TransferPolicy.PolicyException {
        if (!request.optString("direction", "").isEmpty()
                || !request.optString("url", "").isEmpty()
                || !request.optString("localPath", "").isEmpty()
                || request.optLong("maxBytes", 0L) != 0L
                || !request.optString("expectedSha256", "").isEmpty()
                || request.optJSONObject("headers") != null
                || request.optBoolean("allowMetered", false)) {
            throw new TransferPolicy.PolicyException("Operation must not include enqueue fields.");
        }
    }

    private static Map<String, String> parseHeaders(JSONObject obj) throws TransferPolicy.PolicyException {
        if (obj == null) {
            return Collections.emptyMap();
        }
        Map<String, String> headers = new LinkedHashMap<>();
        Iterator<String> keys = obj.keys();
        while (keys.hasNext()) {
            String key = keys.next();
            Object raw = obj.opt(key);
            if (!(raw instanceof String)) {
                throw new TransferPolicy.PolicyException("Custom header values must be strings.");
            }
            headers.put(key, (String) raw);
        }
        return headers;
    }

    private static JSONObject snapshotToJson(TransferPolicy.TransferSnapshot snapshot) throws JSONException {
        JSONObject obj = new JSONObject()
            .put("id", snapshot.id)
            .put("direction", snapshot.direction)
            .put("localPath", snapshot.localPath)
            .put("state", snapshot.state)
            .put("bytesTransferred", snapshot.bytesTransferred)
            .put("totalBytes", snapshot.totalBytes)
            .put("resumable", snapshot.resumable);
        if (snapshot.allowMetered) {
            obj.put("allowMetered", true);
        }
        if (!snapshot.sha256.isEmpty()) {
            obj.put("sha256", snapshot.sha256);
        }
        if (!snapshot.error.isEmpty() && TransferPolicy.STATE_FAILED.equals(snapshot.state)) {
            obj.put("error", snapshot.error);
        }
        return obj;
    }

    private static JSONObject failedOutcome(String message) {
        JSONObject out = new JSONObject();
        try {
            out.put("status", "failed");
            out.put("message", TransferPolicy.sanitizeError(message));
        } catch (JSONException ignored) {
        }
        return out;
    }

    private static boolean isNetworkAllowed(Context context, boolean allowMetered) {
        ConnectivityManager cm = (ConnectivityManager) context.getSystemService(Context.CONNECTIVITY_SERVICE);
        if (cm == null) {
            return false;
        }
        Network active = cm.getActiveNetwork();
        if (active == null) {
            return false;
        }
        NetworkCapabilities caps = cm.getNetworkCapabilities(active);
        if (caps == null || !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)) {
            return false;
        }
        if (!allowMetered && !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED)) {
            return false;
        }
        return true;
    }

    /** Standard HttpURLConnection transport enforcing HTTPS-only requests and safe redirects. */
    private static final class HttpChunkTransport implements TransferPolicy.ChunkTransport {
        @Override
        public TransferPolicy.DownloadResponse openDownload(String url, Map<String, String> headers, long rangeStart) throws IOException {
            String currentUrl = url;
            Map<String, String> currentHeaders = new LinkedHashMap<>(headers);
            for (int redirect = 0; redirect <= MAX_REDIRECTS; redirect++) {
                validateHttpsOrThrow(currentUrl);
                HttpURLConnection conn = (HttpURLConnection) new URL(currentUrl).openConnection();
                conn.setInstanceFollowRedirects(false);
                conn.setConnectTimeout(CONNECT_TIMEOUT_MS);
                conn.setReadTimeout(READ_TIMEOUT_MS);
                conn.setRequestMethod("GET");
                for (Map.Entry<String, String> entry : currentHeaders.entrySet()) {
                    conn.setRequestProperty(entry.getKey(), entry.getValue());
                }
                if (rangeStart > 0) {
                    conn.setRequestProperty("Range", "bytes=" + rangeStart + "-");
                }
                int code = conn.getResponseCode();
                if (isRedirect(code) && redirect < MAX_REDIRECTS) {
                    String location = conn.getHeaderField("Location");
                    conn.disconnect();
                    if (location == null || location.isEmpty()) {
                        throw new IOException("Redirect without location");
                    }
                    URI base = URI.create(currentUrl);
                    URI next = base.resolve(location);
                    String nextUrl = next.toString();
                    validateHttpsOrThrow(nextUrl);
                    if (!sameOrigin(base, next)) {
                        stripAuthHeaders(currentHeaders);
                    }
                    currentUrl = nextUrl;
                    continue;
                }
                long contentLength = conn.getContentLengthLong();
                String contentRange = conn.getHeaderField("Content-Range");
                InputStream stream = (code >= 200 && code < 300) ? conn.getInputStream() : conn.getErrorStream();
                return new TransferPolicy.DownloadResponse(code, contentLength, contentRange, stream, conn::disconnect);
            }
            throw new IOException("Too many redirects");
        }

        @Override
        public TransferPolicy.UploadResponse upload(
                String url,
                Map<String, String> headers,
                InputStream body,
                long offset,
                long totalBytes,
                long maxBytes,
                TransferPolicy.CancellationCheck cancelled) throws IOException {
            validateHttpsOrThrow(url);
            HttpURLConnection conn = (HttpURLConnection) new URL(url).openConnection();
            conn.setInstanceFollowRedirects(false);
            conn.setConnectTimeout(CONNECT_TIMEOUT_MS);
            conn.setReadTimeout(READ_TIMEOUT_MS);
            conn.setRequestMethod("PUT");
            conn.setDoOutput(true);
            for (Map.Entry<String, String> entry : headers.entrySet()) {
                conn.setRequestProperty(entry.getKey(), entry.getValue());
            }
            long remaining = Math.max(0L, totalBytes - offset);
            if (remaining > maxBytes) {
                conn.disconnect();
                throw new IOException("Upload exceeds maxBytes");
            }
            if (offset > 0 && remaining > 0) {
                conn.setRequestProperty("Content-Range", "bytes " + offset + "-" + (totalBytes - 1) + "/" + totalBytes);
            }
            conn.setFixedLengthStreamingMode(remaining);
            long sent = offset;
            try {
                try (OutputStream out = conn.getOutputStream()) {
                    byte[] buffer = new byte[UPLOAD_BUFFER_BYTES];
                    long left = remaining;
                    while (left > 0) {
                        if (cancelled != null && cancelled.shouldStop()) {
                            return new TransferPolicy.UploadResponse(499, sent);
                        }
                        int want = (int) Math.min(buffer.length, left);
                        int read = body.read(buffer, 0, want);
                        if (read == -1) {
                            break;
                        }
                        out.write(buffer, 0, read);
                        sent += read;
                        left -= read;
                    }
                    out.flush();
                }
                int code = conn.getResponseCode();
                return new TransferPolicy.UploadResponse(code, sent);
            } finally {
                conn.disconnect();
            }
        }

        private static void validateHttpsOrThrow(String raw) throws IOException {
            try {
                TransferPolicy.validateUrl(raw);
            } catch (TransferPolicy.PolicyException e) {
                throw new IOException(e.getMessage());
            }
        }

        private static boolean isRedirect(int code) {
            return code == 301 || code == 302 || code == 303 || code == 307 || code == 308;
        }

        private static boolean sameOrigin(URI a, URI b) {
            int portA = a.getPort() == -1 ? 443 : a.getPort();
            int portB = b.getPort() == -1 ? 443 : b.getPort();
            return "https".equals(a.getScheme())
                && "https".equals(b.getScheme())
                && a.getHost() != null
                && a.getHost().equalsIgnoreCase(b.getHost())
                && portA == portB;
        }

        private static void stripAuthHeaders(Map<String, String> headers) {
            Iterator<Map.Entry<String, String>> it = headers.entrySet().iterator();
            while (it.hasNext()) {
                String lower = it.next().getKey().toLowerCase(Locale.ROOT);
                if ("authorization".equals(lower) || "proxy-authorization".equals(lower)) {
                    it.remove();
                }
            }
        }
    }
}
