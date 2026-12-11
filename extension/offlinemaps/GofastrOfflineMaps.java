package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Bundle;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.net.URL;
import java.net.URLConnection;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import javax.net.ssl.HttpsURLConnection;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Native Android adapter for gofastr.offlinemaps/v1 (adapter API 2).
 *
 * <p>Uses only ExtensionHost and standard Android API 24+ classes. Tile pack
 * files are stored strictly inside app-private storage under
 * {@code context.getFilesDir()/gofastr-offlinemaps/} and never cross the wire
 * as raw OS paths.
 */
public final class GofastrOfflineMaps implements Extensions.ServiceFactory {
    private static final String STORAGE_DIR = "gofastr-offlinemaps";
    private static final int CONNECT_TIMEOUT_MS = 5_000;
    private static final int READ_TIMEOUT_MS = 5_000;
    private static final List<String> OPERATIONS = Collections.unmodifiableList(Arrays.asList(
            OfflineMapsPolicy.OP_DOWNLOAD,
            OfflineMapsPolicy.OP_LIST,
            OfflineMapsPolicy.OP_STATUS,
            OfflineMapsPolicy.OP_DELETE,
            OfflineMapsPolicy.OP_CLEAR));

    private final Object policyLock = new Object();
    private OfflineMapsPolicy policy;
    private File policyRoot;

    public GofastrOfflineMaps() {}

    @Override public Map<String, String> capabilities(ExtensionHost host) {
        return Collections.singletonMap(OfflineMapsPolicy.CAPABILITY, "available");
    }

    @Override public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        return Collections.singletonMap(OfflineMapsPolicy.CAPABILITY, OPERATIONS);
    }

    @Override public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception {
        if (request == null) {
            deliver(host, result, errorJson("failed", "Offline map request is missing."));
            return;
        }
        Activity activity = host.activity();
        OfflineMapsPolicy currentPolicy = policyFor(activity);
        String operation = request.optString("operation", "");
        Application application = activity.getApplication();
        AtomicBoolean settled = new AtomicBoolean(false);
        Application.ActivityLifecycleCallbacks lifecycle = new Application.ActivityLifecycleCallbacks() {
            @Override public void onActivityCreated(Activity a, Bundle savedInstanceState) {}
            @Override public void onActivityStarted(Activity a) {}
            @Override public void onActivityResumed(Activity a) {}
            @Override public void onActivityPaused(Activity a) {
                if (a == activity) currentPolicy.pause();
            }
            @Override public void onActivityStopped(Activity a) {
                if (a == activity) currentPolicy.cancel();
            }
            @Override public void onActivitySaveInstanceState(Activity a, Bundle outState) {}
            @Override public void onActivityDestroyed(Activity a) {
                if (a == activity) currentPolicy.ownerLost(activity);
            }
        };
        if (application != null) {
            application.registerActivityLifecycleCallbacks(lifecycle);
        }
        Consumer<OfflineMapsPolicy.Outcome> sink = outcome -> {
            if (!settled.compareAndSet(false, true)) {
                return;
            }
            if (application != null) {
                host.post(() -> application.unregisterActivityLifecycleCallbacks(lifecycle));
            }
            deliver(host, result, toJson(outcome));
        };
        try {
            switch (operation) {
                case OfflineMapsPolicy.OP_DOWNLOAD:
                    OfflineMapsPolicy.DownloadRequest download = parseDownload(request);
                    currentPolicy.performDownload(download, activity, host::execute, sink);
                    break;
                case OfflineMapsPolicy.OP_LIST:
                    currentPolicy.performList(activity, host::execute, sink);
                    break;
                case OfflineMapsPolicy.OP_STATUS:
                    currentPolicy.performStatus(request.optString("packId", ""), activity, host::execute, sink);
                    break;
                case OfflineMapsPolicy.OP_DELETE:
                    currentPolicy.performDelete(request.optString("packId", ""), activity, host::execute, sink);
                    break;
                case OfflineMapsPolicy.OP_CLEAR:
                    currentPolicy.performClear(activity, host::execute, sink);
                    break;
                default:
                    sink.accept(OfflineMapsPolicy.Outcome.error("failed", "Unsupported offline maps operation."));
                    break;
            }
        } catch (IllegalArgumentException | JSONException error) {
            sink.accept(OfflineMapsPolicy.Outcome.error(
                    "failed",
                    OfflineMapsPolicy.safeMessage(error.getMessage(), "Invalid offline maps request.")));
        }
    }

    private OfflineMapsPolicy policyFor(Activity activity) {
        Context appContext = activity.getApplicationContext();
        Context storageContext = appContext != null ? appContext : activity;
        File root = new File(storageContext.getFilesDir(), STORAGE_DIR);
        synchronized (policyLock) {
            if (policy == null || !root.equals(policyRoot)) {
                policyRoot = root;
                policy = new OfflineMapsPolicy(
                        root,
                        GofastrOfflineMaps::fetchHttpsTile,
                        new AndroidNetworkPolicy(storageContext));
            }
            return policy;
        }
    }

    private static OfflineMapsPolicy.DownloadRequest parseDownload(JSONObject request) throws JSONException {
        JSONObject boundsObj = request.optJSONObject("bounds");
        if (boundsObj == null) {
            throw new IllegalArgumentException("Download requires bounds.");
        }
        if (!boundsObj.has("south") || !boundsObj.has("west")
                || !boundsObj.has("north") || !boundsObj.has("east")) {
            throw new IllegalArgumentException("Bounds require south, west, north, and east.");
        }
        OfflineMapsPolicy.Bounds bounds = new OfflineMapsPolicy.Bounds(
                boundsObj.getDouble("south"),
                boundsObj.getDouble("west"),
                boundsObj.getDouble("north"),
                boundsObj.getDouble("east"));
        if (!request.has("minZoom") || !request.has("maxZoom") || !request.has("maxBytes")) {
            throw new IllegalArgumentException("Download requires minZoom, maxZoom, and maxBytes.");
        }
        return new OfflineMapsPolicy.DownloadRequest(
                request.optString("name", ""),
                request.optString("tileTemplate", ""),
                request.optString("attribution", ""),
                bounds,
                request.getInt("minZoom"),
                request.getInt("maxZoom"),
                request.getLong("maxBytes"),
                request.optBoolean("allowMetered", false));
    }

    private static byte[] fetchHttpsTile(String tileUrl, int maxBytes, BooleanSupplier cancelled) throws IOException {
        if (cancelled.getAsBoolean()) {
            throw new OfflineMapsPolicy.CancelledException();
        }
        URLConnection raw = new URL(tileUrl).openConnection();
        if (!(raw instanceof HttpsURLConnection)) {
            throw new IOException("Tile URL must use HTTPS.");
        }
        HttpsURLConnection connection = (HttpsURLConnection) raw;
        connection.setInstanceFollowRedirects(false);
        connection.setConnectTimeout(CONNECT_TIMEOUT_MS);
        connection.setReadTimeout(READ_TIMEOUT_MS);
        connection.setRequestMethod("GET");
        connection.setUseCaches(false);
        try {
            if (cancelled.getAsBoolean()) {
                throw new OfflineMapsPolicy.CancelledException();
            }
            int code = connection.getResponseCode();
            if (code != HttpsURLConnection.HTTP_OK) {
                throw new IOException("Tile provider returned HTTP " + code + ".");
            }
            long declaredLength = connection.getContentLengthLong();
            if (declaredLength > maxBytes) {
                throw new OfflineMapsPolicy.TileTooLargeException();
            }
            try (InputStream input = connection.getInputStream()) {
                if (input == null) {
                    throw new IOException("Tile response had no body.");
                }
                ByteArrayOutputStream output = new ByteArrayOutputStream();
                byte[] buffer = new byte[4096];
                int total = 0;
                int read;
                while ((read = input.read(buffer)) != -1) {
                    if (cancelled.getAsBoolean()) {
                        throw new OfflineMapsPolicy.CancelledException();
                    }
                    total += read;
                    if (total > maxBytes) {
                        throw new OfflineMapsPolicy.TileTooLargeException();
                    }
                    output.write(buffer, 0, read);
                }
                return output.toByteArray();
            }
        } finally {
            connection.disconnect();
        }
    }

    private static final class AndroidNetworkPolicy implements OfflineMapsPolicy.NetworkPolicy {
        private final ConnectivityManager connectivity;

        AndroidNetworkPolicy(Context context) {
            this.connectivity = (ConnectivityManager) context.getSystemService(Context.CONNECTIVITY_SERVICE);
        }

        @Override public boolean isConnected() {
            if (connectivity == null) return false;
            Network active = connectivity.getActiveNetwork();
            if (active == null) return false;
            NetworkCapabilities capabilities = connectivity.getNetworkCapabilities(active);
            return capabilities != null && capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET);
        }

        @Override public boolean isMetered() {
            if (connectivity == null) return true;
            if (connectivity.isActiveNetworkMetered()) return true;
            Network active = connectivity.getActiveNetwork();
            if (active == null) return true;
            NetworkCapabilities capabilities = connectivity.getNetworkCapabilities(active);
            return capabilities == null || !capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED);
        }
    }

    private static void deliver(ExtensionHost host, Consumer<JSONObject> result, JSONObject payload) {
        host.post(() -> result.accept(payload));
    }

    private static JSONObject toJson(OfflineMapsPolicy.Outcome outcome) {
        try {
            if (!"completed".equals(outcome.status)) {
                return errorJson(outcome.status, outcome.message);
            }
            JSONObject payload = new JSONObject();
            payload.put("operation", outcome.operation);
            switch (outcome.operation) {
                case OfflineMapsPolicy.OP_DOWNLOAD:
                    payload.put("pack", packJson(outcome.pack));
                    break;
                case OfflineMapsPolicy.OP_LIST:
                    JSONArray array = new JSONArray();
                    for (OfflineMapsPolicy.PackMetadata pack : outcome.packs) {
                        array.put(packJson(pack));
                    }
                    payload.put("packs", array);
                    payload.put("totalBytesStored", outcome.totalBytesStored);
                    break;
                case OfflineMapsPolicy.OP_STATUS:
                    payload.put("packId", outcome.packId);
                    payload.put("found", outcome.found);
                    if (outcome.found && outcome.pack != null) {
                        payload.put("pack", packJson(outcome.pack));
                    }
                    break;
                case OfflineMapsPolicy.OP_DELETE:
                    payload.put("packId", outcome.packId);
                    payload.put("deleted", outcome.deleted);
                    break;
                case OfflineMapsPolicy.OP_CLEAR:
                    payload.put("deletedCount", outcome.deletedCount);
                    payload.put("sweptTempCount", outcome.sweptTempCount);
                    break;
                default:
                    return errorJson("failed", "Unexpected offline maps result.");
            }
            return new JSONObject().put("status", "completed").put("result", payload);
        } catch (JSONException error) {
            return errorJson("failed", "Could not encode offline maps result.");
        }
    }

    private static JSONObject packJson(OfflineMapsPolicy.PackMetadata pack) throws JSONException {
        JSONObject bounds = new JSONObject()
                .put("south", pack.bounds.south)
                .put("west", pack.bounds.west)
                .put("north", pack.bounds.north)
                .put("east", pack.bounds.east);
        return new JSONObject()
                .put("id", pack.id)
                .put("name", pack.name)
                .put("attribution", pack.attribution)
                .put("bounds", bounds)
                .put("minZoom", pack.minZoom)
                .put("maxZoom", pack.maxZoom)
                .put("tileCount", pack.tileCount)
                .put("bytesStored", pack.bytesStored)
                .put("complete", pack.complete)
                .put("createdAtMillis", pack.createdAtMillis);
    }

    private static JSONObject errorJson(String status, String message) {
        JSONObject out = new JSONObject();
        try {
            out.put("status", status);
            if (message != null && !message.isEmpty()) {
                out.put("message", message);
            }
        } catch (JSONException ignored) {}
        return out;
    }
}
