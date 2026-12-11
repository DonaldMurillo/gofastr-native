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
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import java.io.File;
import java.io.IOException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.WeakHashMap;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Consumer;

/**
 * Native Android service extension for {@code gofastr.transfers/v1}.
 *
 * <p>Uses only {@link ExtensionHost}, {@link Extensions}, and standard Android
 * SDK API 24+ classes. Shares one process-wide {@link TransferPolicy} per
 * canonical storage root across activity recreations and factory installs,
 * delegates HTTP redirects and header stripping to
 * {@link TransferPolicy.HttpChunkTransport}, and never pins destroyed
 * activities in lifecycle hooks.
 */
public final class GofastrTransfers implements Extensions.ServiceFactory {
    public static final String NAME = "gofastr.transfers/v1";

    private static final Object POLICY_LOCK = new Object();
    private static final Map<String, ManagedPolicy> POLICIES = new HashMap<>();
    private static final TransferPolicy.FileStorage STORAGE = new TransferPolicy.FileStorage() {
        @Override public void replace(File source, File target) throws IOException {
            try {
                Os.rename(source.getPath(), target.getPath());
            } catch (ErrnoException e) {
                throw new IOException("Could not replace transfer file", e);
            }
        }

        @Override public File realPath(File file) throws IOException {
            return file.getCanonicalFile();
        }

        @Override public boolean isSymbolicLink(File file) throws IOException {
            try {
                return OsConstants.S_ISLNK(Os.lstat(file.getPath()).st_mode);
            } catch (ErrnoException e) {
                if (e.errno == OsConstants.ENOENT) {
                    return false;
                }
                throw new IOException("Could not check transfer file type", e);
            }
        }
    };

    private static final class ManagedPolicy {
        final String canonicalRoot;
        final TransferPolicy policy;
        final ExecutorService workers;
        final Set<Activity> activeActivities = Collections.newSetFromMap(new WeakHashMap<>());
        Application registeredApp;
        Application.ActivityLifecycleCallbacks lifecycleHook;
        boolean closing;

        ManagedPolicy(String canonicalRoot, TransferPolicy policy, ExecutorService workers) {
            this.canonicalRoot = canonicalRoot;
            this.policy = policy;
            this.workers = workers;
        }
    }

    private final TransferPolicy.ChunkTransport transport;

    public GofastrTransfers() {
        this(new TransferPolicy.HttpChunkTransport());
    }

    GofastrTransfers(TransferPolicy.ChunkTransport transport) {
        if (transport == null) {
            throw new IllegalArgumentException("transport is required");
        }
        this.transport = transport;
    }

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

    TransferPolicy ensurePolicy(Activity activity) throws IOException {
        Context appContext = activity.getApplicationContext();
        if (appContext == null) {
            appContext = activity;
        }
        File storageRoot = new File(appContext.getFilesDir(), "gofastr-transfers");
        String canonicalKey = storageRoot.getCanonicalPath();
        Context finalAppContext = appContext;

        synchronized (POLICY_LOCK) {
            ManagedPolicy existing = POLICIES.get(canonicalKey);
            while (existing != null && existing.closing) {
                awaitTeardownLocked();
                existing = POLICIES.get(canonicalKey);
            }
            if (existing != null) {
                existing.activeActivities.add(activity);
                ensureLifecycleHookLocked(existing, activity.getApplication());
                return existing.policy;
            }

            ExecutorService workers = Executors.newFixedThreadPool(2, runnable -> {
                Thread t = new Thread(runnable, "gofastr-transfers");
                t.setDaemon(true);
                return t;
            });
            TransferPolicy.NetworkPolicy networkPolicy = allowMetered -> isNetworkAllowed(finalAppContext, allowMetered);
            TransferPolicy created;
            try {
                created = new TransferPolicy(
                    new File(canonicalKey), transport, networkPolicy, workers, STORAGE
                );
            } catch (IOException | RuntimeException e) {
                workers.shutdownNow();
                throw e;
            }

            ManagedPolicy managed = new ManagedPolicy(canonicalKey, created, workers);
            managed.activeActivities.add(activity);
            ensureLifecycleHookLocked(managed, activity.getApplication());
            POLICIES.put(canonicalKey, managed);
            return created;
        }
    }

    private static void ensureLifecycleHookLocked(ManagedPolicy managed, Application app) {
        if (app == null || managed.lifecycleHook != null) {
            return;
        }
        String rootKey = managed.canonicalRoot;
        Application.ActivityLifecycleCallbacks hook = new Application.ActivityLifecycleCallbacks() {
            @Override public void onActivityCreated(Activity a, Bundle savedInstanceState) {}
            @Override public void onActivityStarted(Activity a) {}
            @Override public void onActivityResumed(Activity a) {}
            @Override public void onActivityPaused(Activity a) {}
            @Override public void onActivityStopped(Activity a) {}
            @Override public void onActivitySaveInstanceState(Activity a, Bundle outState) {}

            @Override
            public void onActivityDestroyed(Activity a) {
                synchronized (POLICY_LOCK) {
                    ManagedPolicy current = POLICIES.get(rootKey);
                    if (current != managed || current.closing) {
                        return;
                    }
                    boolean wasTracked = current.activeActivities.remove(a);
                    if (wasTracked && a.isFinishing() && current.activeActivities.isEmpty()) {
                        beginTeardownLocked(current);
                    }
                }
            }
        };
        app.registerActivityLifecycleCallbacks(hook);
        managed.registeredApp = app;
        managed.lifecycleHook = hook;
    }

    private static void beginTeardownLocked(ManagedPolicy target) {
        if (!target.closing) {
            target.closing = true;
            Thread teardown = new Thread(() -> teardownManaged(target), "gofastr-transfers-teardown");
            teardown.setDaemon(true);
            teardown.start();
        }
    }

    private static void teardownManaged(ManagedPolicy target) {
        try {
            if (target.registeredApp != null && target.lifecycleHook != null) {
                target.registeredApp.unregisterActivityLifecycleCallbacks(target.lifecycleHook);
            }
        } catch (RuntimeException ignored) {
        } finally {
            try {
                target.policy.shutdown();
            } finally {
                target.workers.shutdownNow();
                awaitWorkers(target.workers);
                synchronized (POLICY_LOCK) {
                    POLICIES.remove(target.canonicalRoot);
                    POLICY_LOCK.notifyAll();
                }
            }
        }
    }

    private static void awaitWorkers(ExecutorService workers) {
        boolean interrupted = false;
        try {
            while (!workers.isTerminated()) {
                try {
                    workers.awaitTermination(Long.MAX_VALUE, TimeUnit.NANOSECONDS);
                } catch (InterruptedException e) {
                    interrupted = true;
                }
            }
        } finally {
            if (interrupted) {
                Thread.currentThread().interrupt();
            }
        }
    }

    private static void awaitTeardownLocked() throws IOException {
        try {
            POLICY_LOCK.wait();
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new IOException("Interrupted while waiting for transfer storage", e);
        }
    }

    static void shutdownAllPoliciesForTest() throws IOException {
        synchronized (POLICY_LOCK) {
            List<ManagedPolicy> snapshot = new ArrayList<>(POLICIES.values());
            for (ManagedPolicy managed : snapshot) {
                beginTeardownLocked(managed);
            }
            for (ManagedPolicy managed : snapshot) {
                while (POLICIES.get(managed.canonicalRoot) == managed) {
                    awaitTeardownLocked();
                }
            }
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

    static boolean isNetworkAllowed(Context context, boolean allowMetered) {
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
}
