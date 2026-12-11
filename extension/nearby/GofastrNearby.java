package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.Application;
import android.content.Context;
import android.net.nsd.NsdManager;
import android.net.nsd.NsdServiceInfo;
import android.os.Build;
import android.os.Bundle;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Native Android DNS-SD / mDNS adapter for gofastr.nearby/v1 backed by
 * android.net.nsd.NsdManager (API 24+). Uses only ExtensionHost and standard
 * Android SDK APIs.
 */
public final class GofastrNearby implements Extensions.ServiceFactory {
    private static final Set<String> REQUEST_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "operation", "serviceType", "durationMillis", "maxPeers", "name", "port", "attributes", "registrationId")));

    private Activity boundActivity;
    private Application boundApplication;
    private Application.ActivityLifecycleCallbacks lifecycleCallbacks;
    private NearbyPolicy.Controller controller;
    private boolean foreground = true;

    public GofastrNearby() {}

    @Override public Map<String, String> capabilities(ExtensionHost host) {
        boolean available = nsdManager(host) != null;
        return Collections.singletonMap(NearbyPolicy.CAPABILITY, available ? "available" : "unavailable");
    }

    @Override public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        if (nsdManager(host) == null) return Collections.emptyMap();
        return Collections.singletonMap(NearbyPolicy.CAPABILITY, NearbyPolicy.OPERATIONS);
    }

    @Override public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) {
        NsdManager manager = nsdManager(host);
        if (manager == null) {
            result.accept(errorJson("unsupported", "Nearby peer discovery is unavailable on this device."));
            return;
        }
        NearbyPolicy.Request parsed;
        try {
            parsed = parseRequest(request);
        } catch (IllegalArgumentException invalid) {
            result.accept(errorJson("failed", invalid.getMessage()));
            return;
        }
        Activity activity = host.activity();
        NearbyPolicy.Controller active = ensureController(host, activity, manager);
        active.perform(parsed, activity, outcome -> result.accept(toJson(outcome)));
    }

    private static NsdManager nsdManager(ExtensionHost host) {
        if (host == null) return null;
        Activity activity = host.activity();
        if (activity == null) return null;
        try {
            Object service = activity.getSystemService(Context.NSD_SERVICE);
            return service instanceof NsdManager ? (NsdManager) service : null;
        } catch (RuntimeException unavailable) {
            return null;
        }
    }

    private NearbyPolicy.Controller ensureController(ExtensionHost host, Activity activity, NsdManager manager) {
        if (boundActivity == activity && controller != null && !controller.isDisposed()) {
            return controller;
        }
        releaseBinding();
        boundActivity = activity;
        foreground = !activity.isFinishing() && !activity.isDestroyed();
        controller = new NearbyPolicy.Controller(new AndroidNsdPlatform(host, activity, manager), NearbyPolicy.IdGenerator.processDefault());
        Application app = activity.getApplication();
        if (app != null) {
            boundApplication = app;
            lifecycleCallbacks = new Application.ActivityLifecycleCallbacks() {
                @Override public void onActivityResumed(Activity current) {
                    if (current == boundActivity) foreground = true;
                }

                @Override public void onActivityPaused(Activity current) {
                    if (current == boundActivity) {
                        foreground = false;
                        if (controller != null) controller.onPause();
                    }
                }

                @Override public void onActivityStopped(Activity current) {
                    if (current == boundActivity) {
                        foreground = false;
                        if (controller != null) controller.onStop();
                    }
                }

                @Override public void onActivityDestroyed(Activity current) {
                    if (current == boundActivity) {
                        foreground = false;
                        releaseBinding();
                    }
                }

                @Override public void onActivityCreated(Activity current, Bundle state) {}
                @Override public void onActivityStarted(Activity current) {}
                @Override public void onActivitySaveInstanceState(Activity current, Bundle state) {}
            };
            app.registerActivityLifecycleCallbacks(lifecycleCallbacks);
        }
        return controller;
    }

    private void releaseBinding() {
        NearbyPolicy.Controller old = controller;
        controller = null;
        boundActivity = null;
        if (boundApplication != null && lifecycleCallbacks != null) {
            try { boundApplication.unregisterActivityLifecycleCallbacks(lifecycleCallbacks); }
            catch (RuntimeException ignored) {}
        }
        boundApplication = null;
        lifecycleCallbacks = null;
        if (old != null) old.dispose();
    }

    private static NearbyPolicy.Request parseRequest(JSONObject json) {
        if (json == null) throw new IllegalArgumentException("The nearby request is missing.");
        Iterator<String> keys = json.keys();
        while (keys.hasNext()) {
            String key = keys.next();
            if (!REQUEST_KEYS.contains(key)) {
                throw new IllegalArgumentException("The nearby request contains an unknown field.");
            }
        }
        Object opValue = json.opt("operation");
        if (!(opValue instanceof String)) {
            throw new IllegalArgumentException("The nearby operation is required.");
        }
        String operation = (String) opValue;
        switch (operation) {
            case NearbyPolicy.OP_DISCOVER: {
                if (json.has("name") || json.has("port") || json.has("attributes") || json.has("registrationId")) {
                    throw new IllegalArgumentException("Discover accepts only serviceType, durationMillis, and maxPeers.");
                }
                String serviceType = requiredString(json, "serviceType", "Discover requires a valid DNS-SD service type.");
                int duration = json.has("durationMillis")
                    ? strictInt(json, "durationMillis", "Invalid discovery duration.")
                    : NearbyPolicy.DEFAULT_DURATION_MILLIS;
                int maxPeers = json.has("maxPeers")
                    ? strictInt(json, "maxPeers", "Invalid discovery peer limit.")
                    : NearbyPolicy.DEFAULT_MAX_PEERS;
                return NearbyPolicy.Request.discover(serviceType, duration, maxPeers);
            }
            case NearbyPolicy.OP_ADVERTISE: {
                if (json.has("durationMillis") || json.has("maxPeers") || json.has("registrationId")) {
                    throw new IllegalArgumentException("Advertise accepts only serviceType, name, port, and attributes.");
                }
                String serviceType = requiredString(json, "serviceType", "Advertise requires a valid DNS-SD service type.");
                String name = requiredString(json, "name", "Advertise requires a service name.");
                int port = strictInt(json, "port", "Advertise requires a valid TCP/UDP port.");
                Map<String, String> attrs = parseAttributes(json);
                return NearbyPolicy.Request.advertise(serviceType, name, port, attrs);
            }
            case NearbyPolicy.OP_STOP_ADVERTISE: {
                if (json.has("serviceType") || json.has("durationMillis") || json.has("maxPeers")
                    || json.has("name") || json.has("port") || json.has("attributes")) {
                    throw new IllegalArgumentException("Stop-advertise accepts only an optional registrationId.");
                }
                String regId = "";
                if (json.has("registrationId") && !json.isNull("registrationId")) {
                    Object raw = json.opt("registrationId");
                    if (!(raw instanceof String)) {
                        throw new IllegalArgumentException("Invalid registration identifier.");
                    }
                    regId = (String) raw;
                }
                return NearbyPolicy.Request.stopAdvertise(regId);
            }
            default:
                throw new IllegalArgumentException("Unsupported nearby operation.");
        }
    }

    private static String requiredString(JSONObject json, String key, String message) {
        Object value = json.opt(key);
        if (!(value instanceof String)) throw new IllegalArgumentException(message);
        return (String) value;
    }

    private static int strictInt(JSONObject json, String key, String message) {
        Object value = json.opt(key);
        if (value instanceof Integer) return (Integer) value;
        if (value instanceof Long) {
            long number = (Long) value;
            if (number >= Integer.MIN_VALUE && number <= Integer.MAX_VALUE) return (int) number;
        }
        throw new IllegalArgumentException(message);
    }

    private static Map<String, String> parseAttributes(JSONObject json) {
        if (!json.has("attributes") || json.isNull("attributes")) return Collections.emptyMap();
        Object raw = json.opt("attributes");
        if (!(raw instanceof JSONObject)) {
            throw new IllegalArgumentException("TXT attributes must be an object.");
        }
        JSONObject map = (JSONObject) raw;
        Map<String, String> result = new LinkedHashMap<>();
        Iterator<String> keys = map.keys();
        while (keys.hasNext()) {
            String key = keys.next();
            Object value = map.opt(key);
            if (!(value instanceof String)) {
                throw new IllegalArgumentException("TXT attribute values must be strings.");
            }
            result.put(key, (String) value);
        }
        return result;
    }

    private static JSONObject errorJson(String status, String message) {
        JSONObject out = new JSONObject();
        try {
            out.put("status", status);
            if (message != null && !message.isEmpty()) out.put("message", message);
        } catch (JSONException ignored) {}
        return out;
    }

    private static JSONObject toJson(NearbyPolicy.Outcome outcome) {
        if (!"completed".equals(outcome.status)) {
            return errorJson(outcome.status, outcome.message);
        }
        JSONObject payload = new JSONObject();
        try {
            payload.put("operation", outcome.operation);
            switch (outcome.operation) {
                case NearbyPolicy.OP_DISCOVER: {
                    JSONArray peers = new JSONArray();
                    if (outcome.peers != null) {
                        for (NearbyPolicy.Peer peer : outcome.peers) {
                            JSONObject item = new JSONObject();
                            item.put("id", peer.id);
                            item.put("name", peer.name);
                            item.put("serviceType", peer.serviceType);
                            item.put("port", peer.port);
                            if (!peer.attributes.isEmpty()) {
                                JSONObject attrs = new JSONObject();
                                for (Map.Entry<String, String> entry : peer.attributes.entrySet()) {
                                    attrs.put(entry.getKey(), entry.getValue());
                                }
                                item.put("attributes", attrs);
                            }
                            peers.put(item);
                        }
                    }
                    payload.put("peers", peers);
                    break;
                }
                case NearbyPolicy.OP_ADVERTISE:
                    payload.put("registrationId", outcome.registrationId);
                    payload.put("name", outcome.name);
                    break;
                case NearbyPolicy.OP_STOP_ADVERTISE:
                    payload.put("stopped", outcome.stopped);
                    if (outcome.registrationId != null && !outcome.registrationId.isEmpty()) {
                        payload.put("registrationId", outcome.registrationId);
                    }
                    break;
                default:
                    return errorJson("failed", "Unexpected nearby outcome.");
            }
            return new JSONObject().put("status", "completed").put("result", payload);
        } catch (JSONException error) {
            return errorJson("failed", "Could not encode nearby result.");
        }
    }

    private final class AndroidNsdPlatform implements NearbyPolicy.Platform {
        private final ExtensionHost host;
        private final Activity activity;
        private final NsdManager manager;

        AndroidNsdPlatform(ExtensionHost host, Activity activity, NsdManager manager) {
            this.host = host;
            this.activity = activity;
            this.manager = manager;
        }

        @Override public boolean isAvailable() {
            return manager != null && !activity.isDestroyed();
        }

        @Override public boolean isForeground() {
            return foreground && !activity.isFinishing() && !activity.isDestroyed();
        }

        @Override public Runnable scheduleTimeout(Runnable task, long delayMillis) {
            host.postDelayed(task, delayMillis);
            return () -> host.removeCallbacks(task);
        }

        @Override public NearbyPolicy.DiscoveryHandle startDiscovery(String serviceType, NearbyPolicy.DiscoverySink sink) {
            AndroidDiscoveryTask task = new AndroidDiscoveryTask(host, activity, manager, serviceType, sink);
            task.start();
            return task;
        }

        @Override public NearbyPolicy.RegistrationHandle registerService(
            String serviceType, String name, int port,
            Map<String, String> attributes, NearbyPolicy.RegistrationSink sink
        ) {
            AndroidRegistrationTask task = new AndroidRegistrationTask(host, manager, serviceType, name, port, attributes, sink);
            task.start();
            return task;
        }
    }

    private final class AndroidDiscoveryTask implements NearbyPolicy.DiscoveryHandle {
        private static final int MAX_PENDING_RESOLVES = NearbyPolicy.MAX_PEERS * 2;

        private final ExtensionHost host;
        private final Activity activity;
        private final NsdManager manager;
        private final String serviceType;
        private final NearbyPolicy.DiscoverySink sink;
        private final ArrayDeque<NsdServiceInfo> legacyQueue = new ArrayDeque<>();
        private final List<Object> api34Callbacks = new ArrayList<>();
        private NsdManager.DiscoveryListener listener;
        private AlertDialog dialog;
        private boolean resolvingLegacy;
        private boolean stopped;

        AndroidDiscoveryTask(ExtensionHost host, Activity activity, NsdManager manager,
                             String serviceType, NearbyPolicy.DiscoverySink sink) {
            this.host = host;
            this.activity = activity;
            this.manager = manager;
            this.serviceType = serviceType;
            this.sink = sink;
        }

        void start() {
            listener = new NsdManager.DiscoveryListener() {
                @Override public void onDiscoveryStarted(String regType) {
                    host.post(() -> {
                        if (stopped) {
                            stopDiscoverySafely();
                            return;
                        }
                        sink.onDiscoveryStarted();
                    });
                }

                @Override public void onServiceFound(NsdServiceInfo serviceInfo) {
                    if (serviceInfo == null) return;
                    host.post(() -> {
                        if (stopped) return;
                        String canonical = NearbyPolicy.canonicalServiceType(serviceInfo.getServiceType());
                        if (!serviceType.equals(canonical)) return;
                        resolveFoundService(serviceInfo);
                    });
                }

                @Override public void onServiceLost(NsdServiceInfo serviceInfo) {}

                @Override public void onDiscoveryStopped(String type) {
                    host.post(sink::onDiscoveryStopped);
                }

                @Override public void onStartDiscoveryFailed(String type, int errorCode) {
                    host.post(() -> {
                        stopDiscoverySafely();
                        sink.onDiscoveryFailed("Nearby discovery could not start.");
                    });
                }

                @Override public void onStopDiscoveryFailed(String type, int errorCode) {
                    host.post(sink::onDiscoveryStopped);
                }
            };
            manager.discoverServices(serviceType, NsdManager.PROTOCOL_DNS_SD, listener);
            showDialog();
        }

        private void showDialog() {
            if (stopped || activity.isFinishing() || activity.isDestroyed()) return;
            try {
                dialog = new AlertDialog.Builder(activity)
                    .setMessage("Looking for nearby peers…")
                    .setNegativeButton("Cancel", (d, which) -> {
                        if (controller != null) controller.cancelDiscovery();
                    })
                    .create();
                dialog.setOnCancelListener(d -> {
                    if (controller != null) controller.cancelDiscovery();
                });
                dialog.show();
            } catch (RuntimeException ignored) {
                dialog = null;
            }
        }

        private void resolveFoundService(NsdServiceInfo serviceInfo) {
            if (Build.VERSION.SDK_INT >= 34 && registerApi34Callback(serviceInfo)) {
                return;
            }
            if (legacyQueue.size() >= MAX_PENDING_RESOLVES) return;
            legacyQueue.addLast(serviceInfo);
            drainLegacyQueue();
        }

        private boolean registerApi34Callback(NsdServiceInfo serviceInfo) {
            if (api34Callbacks.size() >= MAX_PENDING_RESOLVES) return true;
            Object[] holder = new Object[1];
            try {
                Class<?> callbackType = Class.forName("android.net.nsd.NsdManager$ServiceInfoCallback");
                Method register = NsdManager.class.getMethod(
                    "registerServiceInfoCallback", NsdServiceInfo.class, Executor.class, callbackType);
                Method unregister = NsdManager.class.getMethod("unregisterServiceInfoCallback", callbackType);
                Object proxy = Proxy.newProxyInstance(
                    callbackType.getClassLoader(),
                    new Class<?>[]{callbackType},
                    (p, method, args) -> {
                        String name = method.getName();
                        if ("onServiceUpdated".equals(name) && args != null && args.length == 1 && args[0] instanceof NsdServiceInfo) {
                            NsdServiceInfo updated = (NsdServiceInfo) args[0];
                            unregisterApi34Callback(unregister, holder[0]);
                            if (!stopped) {
                                sink.onPeerResolved(
                                    updated.getServiceName(),
                                    updated.getServiceType(),
                                    updated.getPort(),
                                    updated.getAttributes());
                            }
                        } else if ("onServiceInfoCallbackRegistrationFailed".equals(name)
                            || "onServiceLost".equals(name)
                            || "onServiceInfoCallbackUnregistered".equals(name)) {
                            api34Callbacks.remove(holder[0]);
                        } else if ("toString".equals(name)) {
                            return "GofastrNearbyServiceInfoCallback";
                        } else if ("hashCode".equals(name)) {
                            return System.identityHashCode(p);
                        } else if ("equals".equals(name)) {
                            return args != null && args.length == 1 && p == args[0];
                        }
                        return null;
                    });
                holder[0] = proxy;
                api34Callbacks.add(proxy);
                Executor mainExecutor = host::post;
                register.invoke(manager, serviceInfo, mainExecutor, proxy);
                return true;
            } catch (ReflectiveOperationException | RuntimeException fallback) {
                if (holder[0] != null) api34Callbacks.remove(holder[0]);
                return false;
            }
        }

        private void unregisterApi34Callback(Method unregister, Object proxy) {
            if (proxy == null || !api34Callbacks.remove(proxy)) return;
            try { unregister.invoke(manager, proxy); }
            catch (ReflectiveOperationException | RuntimeException ignored) {}
        }

        private void unregisterAllApi34Callbacks() {
            if (api34Callbacks.isEmpty()) return;
            List<Object> pending = new ArrayList<>(api34Callbacks);
            api34Callbacks.clear();
            try {
                Class<?> callbackType = Class.forName("android.net.nsd.NsdManager$ServiceInfoCallback");
                Method unregister = NsdManager.class.getMethod("unregisterServiceInfoCallback", callbackType);
                for (Object proxy : pending) {
                    try { unregister.invoke(manager, proxy); }
                    catch (ReflectiveOperationException | RuntimeException ignored) {}
                }
            } catch (ReflectiveOperationException | RuntimeException ignored) {}
        }

        @SuppressWarnings("deprecation") // API 24-33 fallback when ServiceInfoCallback (API 34+) is unavailable.
        private void drainLegacyQueue() {
            if (stopped || resolvingLegacy || legacyQueue.isEmpty()) return;
            NsdServiceInfo next = legacyQueue.pollFirst();
            if (next == null) return;
            resolvingLegacy = true;
            try {
                manager.resolveService(next, new NsdManager.ResolveListener() {
                    @Override public void onServiceResolved(NsdServiceInfo resolved) {
                        host.post(() -> {
                            resolvingLegacy = false;
                            if (!stopped && resolved != null) {
                                sink.onPeerResolved(
                                    resolved.getServiceName(),
                                    resolved.getServiceType(),
                                    resolved.getPort(),
                                    resolved.getAttributes());
                            }
                            drainLegacyQueue();
                        });
                    }

                    @Override public void onResolveFailed(NsdServiceInfo failed, int errorCode) {
                        host.post(() -> {
                            resolvingLegacy = false;
                            drainLegacyQueue();
                        });
                    }
                });
            } catch (RuntimeException error) {
                resolvingLegacy = false;
                drainLegacyQueue();
            }
        }

        @Override public void stop() {
            if (stopped) return;
            stopped = true;
            legacyQueue.clear();
            unregisterAllApi34Callbacks();
            stopDiscoverySafely();
            dismissDialogSafely();
        }

        private void stopDiscoverySafely() {
            NsdManager.DiscoveryListener active = listener;
            listener = null;
            if (active != null) {
                try { manager.stopServiceDiscovery(active); }
                catch (RuntimeException ignored) {}
            }
        }

        private void dismissDialogSafely() {
            AlertDialog current = dialog;
            dialog = null;
            if (current != null) {
                try { current.dismiss(); }
                catch (RuntimeException ignored) {}
            }
        }
    }

    private static final class AndroidRegistrationTask implements NearbyPolicy.RegistrationHandle {
        private final ExtensionHost host;
        private final NsdManager manager;
        private final String serviceType;
        private final String name;
        private final int port;
        private final Map<String, String> attributes;
        private final NearbyPolicy.RegistrationSink sink;
        private NsdManager.RegistrationListener listener;
        private boolean unregistered;

        AndroidRegistrationTask(ExtensionHost host, NsdManager manager, String serviceType, String name,
                                int port, Map<String, String> attributes, NearbyPolicy.RegistrationSink sink) {
            this.host = host;
            this.manager = manager;
            this.serviceType = serviceType;
            this.name = name;
            this.port = port;
            this.attributes = attributes;
            this.sink = sink;
        }

        void start() {
            NsdServiceInfo info = new NsdServiceInfo();
            info.setServiceType(serviceType);
            info.setServiceName(name);
            info.setPort(port);
            for (Map.Entry<String, String> entry : attributes.entrySet()) {
                info.setAttribute(entry.getKey(), entry.getValue());
            }
            listener = new NsdManager.RegistrationListener() {
                @Override public void onServiceRegistered(NsdServiceInfo registered) {
                    String assigned = registered == null ? name : registered.getServiceName();
                    host.post(() -> {
                        if (unregistered) {
                            unregisterSafely();
                            return;
                        }
                        sink.onRegistered(assigned);
                    });
                }

                @Override public void onRegistrationFailed(NsdServiceInfo failed, int errorCode) {
                    host.post(() -> {
                        listener = null;
                        unregistered = true;
                        sink.onRegistrationFailed("Nearby advertisement failed.");
                    });
                }

                @Override public void onServiceUnregistered(NsdServiceInfo removed) {
                    host.post(sink::onUnregistered);
                }

                @Override public void onUnregistrationFailed(NsdServiceInfo failed, int errorCode) {
                    host.post(sink::onUnregistered);
                }
            };
            manager.registerService(info, NsdManager.PROTOCOL_DNS_SD, listener);
        }

        @Override public void unregister() {
            if (unregistered) return;
            unregistered = true;
            unregisterSafely();
        }

        private void unregisterSafely() {
            NsdManager.RegistrationListener active = listener;
            listener = null;
            if (active != null) {
                try { manager.unregisterService(active); }
                catch (RuntimeException ignored) {}
            }
        }
    }
}
