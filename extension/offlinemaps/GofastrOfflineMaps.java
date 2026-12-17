package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.content.Context;
import android.net.ConnectivityManager;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Bundle;
import android.system.ErrnoException;
import android.system.Os;
import android.system.OsConstants;
import java.io.File;
import java.io.IOException;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.WeakHashMap;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Native Android adapter for gofastr.offlinemaps/v1 (adapter API 2).
 *
 * <p>Uses only ExtensionHost and standard Android API 24+ classes. Tile pack
 * files are stored strictly inside app-private storage under
 * {@code context.getFilesDir()/gofastr-offlinemaps/} and never cross the wire
 * as raw OS paths. A single process-wide {@link OfflineMapsPolicy} is shared
 * per canonical storage root so activity recreation cannot bypass concurrency
 * or pack-count limits.
 */
public final class GofastrOfflineMaps implements Extensions.ServiceFactory {
    private static final String STORAGE_DIR = "gofastr-offlinemaps";
    private static final List<String> OPERATIONS = Collections.unmodifiableList(Arrays.asList(
            OfflineMapsPolicy.OP_DOWNLOAD,
            OfflineMapsPolicy.OP_LIST,
            OfflineMapsPolicy.OP_STATUS,
            OfflineMapsPolicy.OP_DELETE,
            OfflineMapsPolicy.OP_CLEAR));

    private enum LifecycleState {
        RESUMED,
        PAUSED,
        STOPPED
    }

    private static final Object POLICIES_LOCK = new Object();
    private static final Map<String, OfflineMapsPolicy> POLICIES = new HashMap<>();

    private static final Object LIFECYCLE_LOCK = new Object();
    private static final WeakHashMap<Application, Boolean> TRACKED_APPLICATIONS = new WeakHashMap<>();
    private static final WeakHashMap<Activity, LifecycleState> ACTIVITY_STATES = new WeakHashMap<>();

    private final OfflineMapsPolicy.TileFetcher tileFetcher;

    public GofastrOfflineMaps() {
        this(OfflineMapsPolicy::fetchHttpsTile);
    }

    GofastrOfflineMaps(OfflineMapsPolicy.TileFetcher tileFetcher) {
        this.tileFetcher = tileFetcher == null ? OfflineMapsPolicy::fetchHttpsTile : tileFetcher;
    }

    static void resetForTests() {
        synchronized (POLICIES_LOCK) {
            POLICIES.clear();
        }
        synchronized (LIFECYCLE_LOCK) {
            TRACKED_APPLICATIONS.clear();
            ACTIVITY_STATES.clear();
        }
    }

    @Override public Map<String, String> capabilities(ExtensionHost host) {
        if (host != null) {
            ensureLifecycleTracker(host.activity());
        }
        return Collections.singletonMap(OfflineMapsPolicy.CAPABILITY, "available");
    }

    @Override public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        if (host != null) {
            ensureLifecycleTracker(host.activity());
        }
        return Collections.singletonMap(OfflineMapsPolicy.CAPABILITY, OPERATIONS);
    }

    /** Direct calls without the admission flag are treated as not admitted. */
    @Override public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) {
        perform(host, request, false, null, result);
    }

    @Override public void perform(ExtensionHost host, JSONObject request, boolean admittedAction,
                                  Consumer<JSONObject> result) {
        perform(host, request, admittedAction, null, result);
    }

    /**
     * Runs a request. {@code download} starts only when {@code admittedAction} is true (the renderer
     * passes true only for a current foreground user action) and the activity is resumed. List,
     * status, delete and clear do not need an admitted action.
     */
    @Override public void perform(ExtensionHost host, JSONObject request, boolean admittedAction,
                                  Object rendererOwner, Consumer<JSONObject> result) {
        if (request == null) {
            deliver(host, result, errorJson("failed", "Offline map request is missing."));
            return;
        }
        Consumer<OfflineMapsPolicy.Outcome> sink = outcome -> deliver(host, result, toJson(outcome));
        try {
            Activity activity = host.activity();
            ensureLifecycleTracker(activity);
            String operation = request.optString("operation", "");
            if (OfflineMapsPolicy.OP_DOWNLOAD.equals(operation) && !admittedAction) {
                sink.accept(OfflineMapsPolicy.Outcome.error(
                        "cancelled", "Offline map download requires a user action."));
                return;
            }
            if (OfflineMapsPolicy.OP_DOWNLOAD.equals(operation) && !isActivityResumed(activity)) {
                sink.accept(OfflineMapsPolicy.Outcome.error(
                        "cancelled", "Offline map download requires a resumed foreground activity."));
                return;
            }
            OfflineMapsPolicy currentPolicy = policyFor(activity, tileFetcher);
            Object owner = new Object();
            Application application = activity.getApplication();
            Application.ActivityLifecycleCallbacks lifecycle = new Application.ActivityLifecycleCallbacks() {
                @Override public void onActivityCreated(Activity a, Bundle savedInstanceState) {}
                @Override public void onActivityStarted(Activity a) {}
                @Override public void onActivityResumed(Activity a) {}
                @Override public void onActivityPaused(Activity a) {
                    if (a == activity) currentPolicy.cancel(owner, "Offline map operation cancelled while paused.");
                }
                @Override public void onActivityStopped(Activity a) {
                    if (a == activity) currentPolicy.cancel(owner, "Offline map operation cancelled.");
                }
                @Override public void onActivitySaveInstanceState(Activity a, Bundle outState) {}
                @Override public void onActivityDestroyed(Activity a) {
                    if (a == activity) {
                        currentPolicy.cancel(owner, "Offline map operation cancelled because the screen closed.");
                    }
                }
            };
            sink = singleSettleSink(host, application, lifecycle, result);
            if (application != null) {
                application.registerActivityLifecycleCallbacks(lifecycle);
            }
            switch (operation) {
                case OfflineMapsPolicy.OP_DOWNLOAD:
                    OfflineMapsPolicy.DownloadRequest download = parseDownload(request);
                    currentPolicy.performDownload(download, owner, host::execute, sink);
                    break;
                case OfflineMapsPolicy.OP_LIST:
                    currentPolicy.performList(owner, host::execute, sink);
                    break;
                case OfflineMapsPolicy.OP_STATUS:
                    currentPolicy.performStatus(request.optString("packId", ""), owner, host::execute, sink);
                    break;
                case OfflineMapsPolicy.OP_DELETE:
                    currentPolicy.performDelete(request.optString("packId", ""), owner, host::execute, sink);
                    break;
                case OfflineMapsPolicy.OP_CLEAR:
                    currentPolicy.performClear(owner, host::execute, sink);
                    break;
                default:
                    sink.accept(OfflineMapsPolicy.Outcome.error("failed", "Unsupported offline maps operation."));
                    break;
            }
        } catch (RequestValidationException error) {
            sink.accept(OfflineMapsPolicy.Outcome.error("failed", error.getMessage()));
        } catch (JSONException error) {
            sink.accept(OfflineMapsPolicy.Outcome.error("failed", "Invalid offline maps request."));
        } catch (RuntimeException error) {
            sink.accept(OfflineMapsPolicy.Outcome.error("failed", "Could not start offline map operation."));
        }
    }

    private static void ensureLifecycleTracker(Activity activity) {
        if (activity == null) {
            return;
        }
        Application application = activity.getApplication();
        if (application == null) {
            return;
        }
        synchronized (LIFECYCLE_LOCK) {
            if (Boolean.TRUE.equals(TRACKED_APPLICATIONS.get(application))) {
                return;
            }
            TRACKED_APPLICATIONS.put(application, Boolean.TRUE);
        }
        application.registerActivityLifecycleCallbacks(new Application.ActivityLifecycleCallbacks() {
            @Override public void onActivityCreated(Activity a, Bundle savedInstanceState) {}
            @Override public void onActivityStarted(Activity a) {}
            @Override public void onActivityResumed(Activity a) {
                synchronized (LIFECYCLE_LOCK) {
                    ACTIVITY_STATES.put(a, LifecycleState.RESUMED);
                }
            }
            @Override public void onActivityPaused(Activity a) {
                synchronized (LIFECYCLE_LOCK) {
                    ACTIVITY_STATES.put(a, LifecycleState.PAUSED);
                }
            }
            @Override public void onActivityStopped(Activity a) {
                synchronized (LIFECYCLE_LOCK) {
                    ACTIVITY_STATES.put(a, LifecycleState.STOPPED);
                }
            }
            @Override public void onActivitySaveInstanceState(Activity a, Bundle outState) {}
            @Override public void onActivityDestroyed(Activity a) {
                synchronized (LIFECYCLE_LOCK) {
                    ACTIVITY_STATES.remove(a);
                }
            }
        });
    }

    static boolean isActivityResumed(Activity activity) {
        if (activity == null || activity.isFinishing() || activity.isDestroyed()) {
            return false;
        }
        LifecycleState state;
        synchronized (LIFECYCLE_LOCK) {
            state = ACTIVITY_STATES.get(activity);
        }
        if (state == LifecycleState.RESUMED) {
            return true;
        }
        if (state == LifecycleState.PAUSED || state == LifecycleState.STOPPED) {
            return false;
        }
        return activity.hasWindowFocus();
    }

    static OfflineMapsPolicy policyFor(Activity activity, OfflineMapsPolicy.TileFetcher fetcher) {
        Context appContext = activity.getApplicationContext();
        Context storageContext = appContext != null ? appContext : activity;
        File root = new File(storageContext.getFilesDir(), STORAGE_DIR);
        String key = canonicalStorageKey(root);
        synchronized (POLICIES_LOCK) {
            OfflineMapsPolicy existing = POLICIES.get(key);
            if (existing != null) {
                return existing;
            }
            OfflineMapsPolicy created = new OfflineMapsPolicy(
                    root,
                    fetcher,
                    new AndroidNetworkPolicy(storageContext),
                    GofastrOfflineMaps::isDirectoryWithoutFollowingLinks);
            POLICIES.put(key, created);
            return created;
        }
    }

    private static String canonicalStorageKey(File root) {
        try {
            return root.getCanonicalPath();
        } catch (IOException error) {
            return root.getAbsolutePath();
        }
    }

    private static boolean isDirectoryWithoutFollowingLinks(File file) {
        try {
            return OsConstants.S_ISDIR(Os.lstat(file.getPath()).st_mode);
        } catch (ErrnoException error) {
            return false;
        }
    }

    private static final class RequestValidationException extends IllegalArgumentException {
        RequestValidationException(String message) { super(message); }
    }

    private static OfflineMapsPolicy.DownloadRequest parseDownload(JSONObject request) throws JSONException {
        JSONObject boundsObj = request.optJSONObject("bounds");
        if (boundsObj == null) {
            throw new RequestValidationException("Download requires bounds.");
        }
        if (!boundsObj.has("south") || !boundsObj.has("west")
                || !boundsObj.has("north") || !boundsObj.has("east")) {
            throw new RequestValidationException("Bounds require south, west, north, and east.");
        }
        OfflineMapsPolicy.Bounds bounds = new OfflineMapsPolicy.Bounds(
                boundsObj.getDouble("south"),
                boundsObj.getDouble("west"),
                boundsObj.getDouble("north"),
                boundsObj.getDouble("east"));
        if (!request.has("minZoom") || !request.has("maxZoom") || !request.has("maxBytes")) {
            throw new RequestValidationException("Download requires minZoom, maxZoom, and maxBytes.");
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

    static Consumer<OfflineMapsPolicy.Outcome> singleSettleSink(
            ExtensionHost host,
            Application application,
            Application.ActivityLifecycleCallbacks lifecycle,
            Consumer<JSONObject> result) {
        AtomicBoolean settled = new AtomicBoolean(false);
        return outcome -> {
            if (!settled.compareAndSet(false, true)) {
                return;
            }
            if (application != null && lifecycle != null) {
                host.post(() -> application.unregisterActivityLifecycleCallbacks(lifecycle));
            }
            deliver(host, result, toJson(outcome));
        };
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
