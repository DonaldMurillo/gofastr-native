package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.companion.CompanionDeviceManager;
import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.Bundle;
import java.lang.ref.WeakReference;
import java.util.Collections;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Native Android service extension for gofastr.watch/v1 (adapter API 2).
 *
 * <p>Uses only ExtensionHost and standard Android SDK APIs (API 24+, with
 * CompanionDeviceManager guarded on API 26+). Apps with a Wear OS Data Layer
 * or custom companion bridge may plug in a WatchCompanionPolicy.Transport via
 * installTransport(transport) and enqueue watch-originated messages via
 * deliverInboundMessage(context, topic, payload, receivedAtMillis).
 */
public final class GofastrWatch implements Extensions.ServiceFactory {
    private static final String PREFERENCES = "gofastr.watch.v1";
    private static volatile WatchCompanionPolicy.Transport installedTransport;

    private final Object lifecycleLock = new Object();
    private WeakReference<Activity> boundActivity = new WeakReference<>(null);
    private WatchCompanionPolicy boundPolicy;
    private Application boundApplication;
    private Application.ActivityLifecycleCallbacks boundCallbacks;

    public GofastrWatch() {}

    /** Installs or clears a custom watch companion transport (e.g. Wear OS Data Layer). */
    public static void installTransport(WatchCompanionPolicy.Transport transport) {
        installedTransport = transport;
    }

    /** Returns the currently installed custom transport, if any. */
    public static WatchCompanionPolicy.Transport installedTransport() {
        return installedTransport;
    }

    /**
     * Enqueues a watch-originated inbound message into app-private storage so
     * Go can read it with next-message and settle it with acknowledge.
     */
    public static String deliverInboundMessage(Context context, String topic, String payload, long receivedAtMillis) {
        if (context == null) {
            return null;
        }
        Context appContext = context.getApplicationContext();
        SharedPreferencesStore store = new SharedPreferencesStore(appContext != null ? appContext : context);
        long timestamp = receivedAtMillis > 0L ? receivedAtMillis : System.currentTimeMillis();
        return WatchCompanionPolicy.enqueueInbound(store, topic, payload, timestamp);
    }

    @Override
    public Map<String, String> capabilities(ExtensionHost host) {
        boolean available = isAvailable(host);
        return Collections.singletonMap(WatchCompanionPolicy.CAPABILITY, available ? "available" : "unavailable");
    }

    @Override
    public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        if (!isAvailable(host)) {
            return Collections.emptyMap();
        }
        return Collections.singletonMap(WatchCompanionPolicy.CAPABILITY, WatchCompanionPolicy.operations());
    }

    @Override
    public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception {
        if (host == null || result == null) {
            throw new IllegalArgumentException("GofastrWatch requires host and result callback");
        }
        Activity activity = host.activity();
        if (activity == null) {
            result.accept(errorJson("failed", "No active Android activity is available."));
            return;
        }
        WatchCompanionPolicy.Request parsed;
        try {
            parsed = parseRequest(request);
        } catch (IllegalArgumentException e) {
            result.accept(errorJson("failed", e.getMessage()));
            return;
        }
        WatchCompanionPolicy policy = policyFor(host, activity);
        policy.perform(parsed, activity, outcome -> result.accept(toJson(outcome)));
    }

    private boolean isAvailable(ExtensionHost host) {
        WatchCompanionPolicy.Transport custom = installedTransport;
        if (custom != null) {
            try {
                return custom.isAvailable();
            } catch (RuntimeException e) {
                return false;
            }
        }
        Activity activity = host == null ? null : host.activity();
        return activity != null && hasCompanionDeviceManager(activity);
    }

    private WatchCompanionPolicy policyFor(ExtensionHost host, Activity activity) {
        synchronized (lifecycleLock) {
            Activity current = boundActivity.get();
            if (current == activity && boundPolicy != null) {
                return boundPolicy;
            }
            if (boundPolicy != null) {
                boundPolicy.onOwnerLost(current);
                boundPolicy.dispose();
                boundPolicy = null;
            }
            unregisterLifecycleLocked();

            Context appContext = activity.getApplicationContext();
            Context storageContext = appContext != null ? appContext : activity;
            WatchCompanionPolicy.Store store = new SharedPreferencesStore(storageContext);
            WatchCompanionPolicy.Transport transport = new DelegatingTransport(storageContext);
            WatchCompanionPolicy.Scheduler scheduler = new HostScheduler(host);
            WatchCompanionPolicy policy = new WatchCompanionPolicy(store, transport, scheduler, System::currentTimeMillis);

            boundActivity = new WeakReference<>(activity);
            boundPolicy = policy;
            Application app = activity.getApplication();
            if (app != null) {
                Application.ActivityLifecycleCallbacks callbacks = new Application.ActivityLifecycleCallbacks() {
                    @Override public void onActivityCreated(Activity a, Bundle savedInstanceState) {}
                    @Override public void onActivityStarted(Activity a) {}
                    @Override public void onActivityResumed(Activity a) {}

                    @Override public void onActivityPaused(Activity a) {
                        if (a == activity) {
                            policy.onPause();
                        }
                    }

                    @Override public void onActivityStopped(Activity a) {
                        if (a == activity) {
                            policy.onOwnerLost(a);
                        }
                    }

                    @Override public void onActivitySaveInstanceState(Activity a, Bundle outState) {}

                    @Override public void onActivityDestroyed(Activity a) {
                        if (a == activity) {
                            policy.dispose();
                            synchronized (lifecycleLock) {
                                if (boundPolicy == policy) {
                                    boundPolicy = null;
                                    boundActivity = new WeakReference<>(null);
                                    unregisterLifecycleLocked();
                                }
                            }
                        }
                    }
                };
                app.registerActivityLifecycleCallbacks(callbacks);
                boundApplication = app;
                boundCallbacks = callbacks;
            }
            return policy;
        }
    }

    private void unregisterLifecycleLocked() {
        if (boundApplication != null && boundCallbacks != null) {
            boundApplication.unregisterActivityLifecycleCallbacks(boundCallbacks);
        }
        boundApplication = null;
        boundCallbacks = null;
    }

    private static WatchCompanionPolicy.Request parseRequest(JSONObject request) {
        if (request == null) {
            throw new IllegalArgumentException("Watch request payload is missing.");
        }
        String operation = request.optString("operation", "");
        switch (operation) {
            case WatchCompanionPolicy.OP_STATUS:
                rejectUnexpectedKeys(request, "operation");
                return WatchCompanionPolicy.Request.status();

            case WatchCompanionPolicy.OP_UPDATE_STATE: {
                rejectUnexpectedKeys(request, "operation", "revision", "entries");
                Object revObj = request.opt("revision");
                if (!(revObj instanceof Integer) && !(revObj instanceof Long)) {
                    throw new IllegalArgumentException("Watch state revision must be an integer.");
                }
                long revision = ((Number) revObj).longValue();
                Map<String, String> entries = new LinkedHashMap<>();
                if (request.has("entries") && !request.isNull("entries")) {
                    JSONObject entriesObj = request.optJSONObject("entries");
                    if (entriesObj == null) {
                        throw new IllegalArgumentException("Watch state entries must be a JSON object.");
                    }
                    Iterator<String> keys = entriesObj.keys();
                    while (keys.hasNext()) {
                        String key = keys.next();
                        Object value = entriesObj.opt(key);
                        if (!(value instanceof String)) {
                            throw new IllegalArgumentException("Watch state entry values must be strings.");
                        }
                        entries.put(key, (String) value);
                    }
                }
                return WatchCompanionPolicy.Request.updateState(revision, entries);
            }

            case WatchCompanionPolicy.OP_SEND_MESSAGE: {
                rejectUnexpectedKeys(request, "operation", "topic", "payload", "timeoutMillis");
                Object topicObj = request.opt("topic");
                if (!(topicObj instanceof String)) {
                    throw new IllegalArgumentException("Watch message topic is required.");
                }
                String payload = "";
                if (request.has("payload") && !request.isNull("payload")) {
                    Object payloadObj = request.opt("payload");
                    if (!(payloadObj instanceof String)) {
                        throw new IllegalArgumentException("Watch message payload must be a string.");
                    }
                    payload = (String) payloadObj;
                }
                int timeoutMillis = WatchCompanionPolicy.DEFAULT_TIMEOUT_MILLIS;
                if (request.has("timeoutMillis") && !request.isNull("timeoutMillis")) {
                    Object timeoutObj = request.opt("timeoutMillis");
                    if (!(timeoutObj instanceof Integer) && !(timeoutObj instanceof Long)) {
                        throw new IllegalArgumentException("Watch timeoutMillis must be an integer.");
                    }
                    long rawTimeout = ((Number) timeoutObj).longValue();
                    if (rawTimeout < 1L || rawTimeout > WatchCompanionPolicy.MAX_TIMEOUT_MILLIS) {
                        throw new IllegalArgumentException("Watch timeoutMillis must be between 1 and 10000.");
                    }
                    timeoutMillis = (int) rawTimeout;
                }
                return WatchCompanionPolicy.Request.sendMessage((String) topicObj, payload, timeoutMillis);
            }

            case WatchCompanionPolicy.OP_NEXT_MESSAGE:
                rejectUnexpectedKeys(request, "operation");
                return WatchCompanionPolicy.Request.nextMessage();

            case WatchCompanionPolicy.OP_ACKNOWLEDGE: {
                rejectUnexpectedKeys(request, "operation", "messageId");
                Object idObj = request.opt("messageId");
                if (!(idObj instanceof String)) {
                    throw new IllegalArgumentException("Watch acknowledge requires a messageId.");
                }
                return WatchCompanionPolicy.Request.acknowledge((String) idObj);
            }

            default:
                throw new IllegalArgumentException("Unsupported watch companion operation.");
        }
    }

    private static void rejectUnexpectedKeys(JSONObject object, String... allowed) {
        Iterator<String> keys = object.keys();
        while (keys.hasNext()) {
            String key = keys.next();
            boolean ok = false;
            for (String candidate : allowed) {
                if (candidate.equals(key)) {
                    ok = true;
                    break;
                }
            }
            if (!ok) {
                throw new IllegalArgumentException("Watch request contains an unsupported field.");
            }
        }
    }

    private static JSONObject toJson(WatchCompanionPolicy.Outcome outcome) {
        try {
            JSONObject wrapper = new JSONObject();
            wrapper.put("status", outcome.status);
            if (!outcome.message.isEmpty()) {
                wrapper.put("message", outcome.message);
            }
            if (!"completed".equals(outcome.status)) {
                return wrapper;
            }
            JSONObject body = new JSONObject();
            switch (outcome.operation) {
                case WatchCompanionPolicy.OP_STATUS:
                    body.put("paired", outcome.paired);
                    body.put("companionInstalled", outcome.companionInstalled);
                    body.put("reachable", outcome.reachable);
                    body.put("stateRevision", outcome.stateRevision);
                    body.put("pendingMessages", outcome.pendingMessages);
                    break;
                case WatchCompanionPolicy.OP_UPDATE_STATE:
                    body.put("acceptedRevision", outcome.acceptedRevision);
                    body.put("delivered", outcome.delivered);
                    break;
                case WatchCompanionPolicy.OP_SEND_MESSAGE:
                    body.put("messageId", outcome.messageId);
                    if (!outcome.replyPayload.isEmpty()) {
                        body.put("replyPayload", outcome.replyPayload);
                    }
                    break;
                case WatchCompanionPolicy.OP_NEXT_MESSAGE:
                    body.put("hasMessage", outcome.hasMessage);
                    if (outcome.hasMessage && outcome.inboundMessage != null) {
                        JSONObject msg = new JSONObject();
                        msg.put("id", outcome.inboundMessage.id);
                        msg.put("topic", outcome.inboundMessage.topic);
                        msg.put("payload", outcome.inboundMessage.payload);
                        msg.put("receivedAtMillis", outcome.inboundMessage.receivedAtMillis);
                        body.put("message", msg);
                    }
                    break;
                case WatchCompanionPolicy.OP_ACKNOWLEDGE:
                    body.put("messageId", outcome.messageId);
                    body.put("pendingMessages", outcome.pendingMessages);
                    break;
                default:
                    return errorJson("failed", "Watch companion returned an unknown operation result.");
            }
            wrapper.put("result", body);
            return wrapper;
        } catch (JSONException e) {
            return errorJson("failed", "Watch companion result could not be encoded.");
        }
    }

    private static JSONObject errorJson(String status, String message) {
        JSONObject out = new JSONObject();
        try {
            out.put("status", status);
            if (message != null && !message.isEmpty()) {
                out.put("message", message);
            }
        } catch (JSONException ignored) {
        }
        return out;
    }

    private static boolean hasCompanionDeviceManager(Context context) {
        if (Build.VERSION.SDK_INT < 26) {
            return false;
        }
        PackageManager packages = context.getPackageManager();
        if (packages == null || !packages.hasSystemFeature(PackageManager.FEATURE_COMPANION_DEVICE_SETUP)) {
            return false;
        }
        return Api26.manager(context) != null;
    }

    private static boolean hasCompanionAssociations(Context context) {
        if (!hasCompanionDeviceManager(context)) {
            return false;
        }
        if (Build.VERSION.SDK_INT >= 33) {
            return Api33.hasAssociations(context);
        }
        return Api26.hasAssociations(context);
    }

    private static final class SharedPreferencesStore implements WatchCompanionPolicy.Store {
        private final SharedPreferences preferences;

        SharedPreferencesStore(Context context) {
            this.preferences = context.getSharedPreferences(PREFERENCES, Context.MODE_PRIVATE);
        }

        @Override public String read(String key) {
            return preferences.getString(key, null);
        }

        @Override public boolean write(String key, String value) {
            return preferences.edit().putString(key, value).commit();
        }
    }

    private static final class HostScheduler implements WatchCompanionPolicy.Scheduler {
        private final ExtensionHost host;

        HostScheduler(ExtensionHost host) {
            this.host = host;
        }

        @Override public Runnable scheduleTimeout(long delayMillis, Runnable action) {
            host.postDelayed(action, delayMillis);
            return () -> host.removeCallbacks(action);
        }

        @Override public void post(Runnable action) {
            host.post(action);
        }
    }

    /**
     * Delegates to an installed Transport (e.g. Wear OS Data Layer) when present,
     * otherwise falls back to read-only CompanionDeviceManager association checks
     * with honest unreachable/queued-only behavior.
     */
    private static final class DelegatingTransport implements WatchCompanionPolicy.Transport {
        private final Context context;

        DelegatingTransport(Context context) {
            this.context = context;
        }

        @Override public boolean isAvailable() {
            WatchCompanionPolicy.Transport custom = installedTransport;
            if (custom != null) {
                return custom.isAvailable();
            }
            return hasCompanionDeviceManager(context);
        }

        @Override public WatchCompanionPolicy.StatusSnapshot status() {
            WatchCompanionPolicy.Transport custom = installedTransport;
            if (custom != null) {
                return custom.status();
            }
            boolean paired = hasCompanionAssociations(context);
            return new WatchCompanionPolicy.StatusSnapshot(paired, false, false);
        }

        @Override public boolean publishState(long revision, Map<String, String> entries) {
            WatchCompanionPolicy.Transport custom = installedTransport;
            if (custom != null) {
                return custom.publishState(revision, entries);
            }
            return false;
        }

        @Override public WatchCompanionPolicy.SendHandle sendMessage(
            String messageId, String topic, String payload, int timeoutMillis, WatchCompanionPolicy.SendCallback callback
        ) {
            WatchCompanionPolicy.Transport custom = installedTransport;
            if (custom != null) {
                return custom.sendMessage(messageId, topic, payload, timeoutMillis, callback);
            }
            callback.onFailure("failed", "Watch companion is not reachable.");
            return () -> {};
        }
    }

    private static final class Api26 {
        static CompanionDeviceManager manager(Context context) {
            try {
                return context.getSystemService(CompanionDeviceManager.class);
            } catch (RuntimeException e) {
                return null;
            }
        }

        @SuppressWarnings("deprecation")
        static boolean hasAssociations(Context context) {
            CompanionDeviceManager manager = manager(context);
            if (manager == null) {
                return false;
            }
            try {
                List<String> associations = manager.getAssociations();
                return associations != null && !associations.isEmpty();
            } catch (RuntimeException e) {
                return false;
            }
        }
    }

    private static final class Api33 {
        static boolean hasAssociations(Context context) {
            CompanionDeviceManager manager = Api26.manager(context);
            if (manager == null) {
                return false;
            }
            try {
                return !manager.getMyAssociations().isEmpty();
            } catch (RuntimeException e) {
                return false;
            }
        }
    }
}
