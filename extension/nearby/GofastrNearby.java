package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.net.nsd.NsdManager;
import android.net.nsd.NsdServiceInfo;
import android.os.Build;
import java.lang.reflect.InvocationHandler;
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
public final class GofastrNearby implements Extensions.ScopedServiceFactory {
    private static final Set<String> REQUEST_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "operation", "serviceType", "durationMillis", "maxPeers", "name", "port", "attributes", "registrationId")));

    private final NearbyPolicy.Controller controller = new NearbyPolicy.Controller(
        new AndroidNsdPlatform(), NearbyPolicy.IdGenerator.processDefault());
    private ExtensionHost boundHost;
    private NsdManager boundManager;
    private Extensions.ForegroundScope boundScope;
    private Runnable removeScopeListener;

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
        perform(host, request, null, result);
    }

    @Override public void perform(ExtensionHost host, JSONObject request, Extensions.ForegroundScope scope,
                                  Consumer<JSONObject> result) {
        NsdManager manager = nsdManager(host);
        if (manager == null) {
            result.accept(errorJson("unsupported", "Nearby peer discovery is unavailable on this device."));
            return;
        }
        if (scope == null || !scope.isActive()) {
            result.accept(errorJson("cancelled", "Nearby operations require a current foreground screen action."));
            return;
        }
        NearbyPolicy.Request parsed;
        try {
            parsed = parseRequest(request);
        } catch (IllegalArgumentException invalid) {
            result.accept(errorJson("failed", invalid.getMessage()));
            return;
        }
        if (!NearbyPolicy.OP_STOP_ADVERTISE.equals(parsed.operation)
                && Build.VERSION.SDK_INT >= 37 && host.activity().getApplicationInfo().targetSdkVersion >= 37) {
            String permission = "android.permission.ACCESS_LOCAL_NETWORK";
            host.requestExtensionPermissions(new String[]{permission}, grants -> scope.afterPermission(resumed -> {
                if (resumed == null) {
                    result.accept(errorJson("cancelled", "The requesting screen is no longer active."));
                } else if (!Boolean.TRUE.equals(grants.get(permission))) {
                    result.accept(errorJson("denied", "Local network access was denied."));
                } else {
                    start(host, manager, resumed, parsed, result);
                }
            }));
            return;
        }
        start(host, manager, scope, parsed, result);
    }

    private void start(ExtensionHost host, NsdManager manager, Extensions.ForegroundScope scope,
                       NearbyPolicy.Request parsed, Consumer<JSONObject> result) {
        if (boundHost != host || boundScope != scope) {
            releaseBinding();
            boundHost = host;
            boundManager = manager;
            boundScope = scope;
            removeScopeListener = scope.onLost(this::releaseBinding);
        }
        controller.perform(parsed, scope, outcome -> result.accept(toJson(outcome)));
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

    private void releaseBinding() {
        Extensions.ForegroundScope old = boundScope;
        if (old == null) return;
        Runnable remove = removeScopeListener;
        boundScope = null;
        boundHost = null;
        boundManager = null;
        removeScopeListener = null;
        if (remove != null) remove.run();
        controller.onOwnerLost(old);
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
        @Override public boolean isAvailable() {
            return boundManager != null;
        }

        @Override public boolean isForeground(Object owner) {
            return boundScope != null && owner == boundScope && boundScope.isActive();
        }

        @Override public Runnable scheduleTimeout(Runnable task, long delayMillis) {
            ExtensionHost host = boundHost;
            host.postDelayed(task, delayMillis);
            return () -> host.removeCallbacks(task);
        }

        @Override public NearbyPolicy.DiscoveryHandle startDiscovery(String serviceType, NearbyPolicy.DiscoverySink sink) {
            AndroidDiscoveryTask task = new AndroidDiscoveryTask(boundHost, boundManager, serviceType, sink);
            task.start();
            return task;
        }

        @Override public NearbyPolicy.RegistrationHandle registerService(
            String serviceType, String name, int port,
            Map<String, String> attributes, NearbyPolicy.RegistrationSink sink
        ) {
            AndroidRegistrationTask task = new AndroidRegistrationTask(boundHost, boundManager, serviceType, name, port, attributes, sink);
            task.start();
            return task;
        }
    }

    private static final class AndroidDiscoveryTask implements NearbyPolicy.DiscoveryHandle {
        private static final int MAX_PENDING_RESOLVES = NearbyPolicy.MAX_PEERS * 2;

        private final ExtensionHost host;
        private final NsdManager manager;
        private final String serviceType;
        private final NearbyPolicy.DiscoverySink sink;
        private final ArrayDeque<NsdServiceInfo> legacyQueue = new ArrayDeque<>();
        private final List<ServiceInfoSubscription> api34Callbacks = new ArrayList<>();
        private final CleanupRetry stopRetry;
        private NsdManager.DiscoveryListener listener;
        private AlertDialog dialog;
        private boolean stoppingDiscovery;
        private boolean resolvingLegacy;
        private boolean stopped;

        AndroidDiscoveryTask(ExtensionHost host, NsdManager manager,
                             String serviceType, NearbyPolicy.DiscoverySink sink) {
            this.host = host;
            this.manager = manager;
            this.serviceType = serviceType;
            this.sink = sink;
            stopRetry = new CleanupRetry(host, this::stopDiscoverySafely);
        }

        void start() {
            listener = new NsdManager.DiscoveryListener() {
                @Override public void onDiscoveryStarted(String regType) {
                    host.post(() -> {
                        if (stopped) stopDiscoverySafely();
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
                    host.post(() -> {
                        finishDiscoveryListener();
                        if (!stopped) sink.onDiscoveryFailed("Nearby discovery stopped unexpectedly.");
                    });
                }

                @Override public void onStartDiscoveryFailed(String type, int errorCode) {
                    host.post(() -> {
                        finishDiscoveryListener();
                        sink.onDiscoveryFailed("Nearby discovery could not start.");
                    });
                }

                @Override public void onStopDiscoveryFailed(String type, int errorCode) {
                    host.post(() -> {
                        // Android removes the listener before reporting stop failure.
                        finishDiscoveryListener();
                        if (!stopped) sink.onDiscoveryFailed("Nearby discovery stopped unexpectedly.");
                    });
                }
            };
            manager.discoverServices(serviceType, NsdManager.PROTOCOL_DNS_SD, listener);
            showDialog();
        }

        private void showDialog() {
            Activity activity = host.activity();
            if (stopped || activity.isFinishing() || activity.isDestroyed()) return;
            try {
                dialog = new AlertDialog.Builder(activity)
                    .setMessage("Looking for nearby peers…")
                    .setNegativeButton("Cancel", (d, which) -> sink.onCancelled())
                    .create();
                dialog.setOnCancelListener(d -> sink.onCancelled());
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
            ServiceInfoSubscription subscription = null;
            try {
                Class<?> callbackType = Class.forName("android.net.nsd.NsdManager$ServiceInfoCallback");
                Method register = NsdManager.class.getMethod(
                    "registerServiceInfoCallback", NsdServiceInfo.class, Executor.class, callbackType);
                Method unregister = NsdManager.class.getMethod("unregisterServiceInfoCallback", callbackType);
                subscription = new ServiceInfoSubscription(callbackType, unregister);
                api34Callbacks.add(subscription);
                Executor mainExecutor = host::post;
                register.invoke(manager, serviceInfo, mainExecutor, subscription.callback);
                return true;
            } catch (ReflectiveOperationException | RuntimeException fallback) {
                api34Callbacks.remove(subscription);
                return false;
            }
        }

        private final class ServiceInfoSubscription implements InvocationHandler {
            final Object callback;
            private final Method unregister;
            private final CleanupRetry retry = new CleanupRetry(host, this::stop);
            private boolean resolved;
            private boolean stopping;

            ServiceInfoSubscription(Class<?> type, Method unregister) {
                this.unregister = unregister;
                callback = Proxy.newProxyInstance(type.getClassLoader(), new Class<?>[]{type}, this);
            }

            @Override public Object invoke(Object proxy, Method method, Object[] args) {
                switch (method.getName()) {
                    case "onServiceUpdated":
                        if (!stopped && !resolved && api34Callbacks.contains(this)) {
                            resolved = true;
                            NsdServiceInfo updated = (NsdServiceInfo) args[0];
                            stop();
                            sink.onPeerResolved(updated.getServiceName(), updated.getServiceType(),
                                updated.getPort(), updated.getAttributes());
                        }
                        return null;
                    case "onServiceInfoCallbackRegistrationFailed":
                    case "onServiceInfoCallbackUnregistered":
                        api34Callbacks.remove(this);
                        retry.cancel();
                        return null;
                    case "toString":
                        return "GofastrNearbyServiceInfoCallback";
                    case "hashCode":
                        return System.identityHashCode(proxy);
                    case "equals":
                        return proxy == args[0];
                    default:
                        // onServiceLost can be followed by another onServiceUpdated.
                        return null;
                }
            }

            void stop() {
                if (stopping || !api34Callbacks.contains(this)) return;
                retry.cancel();
                stopping = true;
                try {
                    unregister.invoke(manager, callback);
                } catch (ReflectiveOperationException | RuntimeException error) {
                    stopping = false;
                    retry.schedule();
                }
            }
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
            for (ServiceInfoSubscription subscription : new ArrayList<>(api34Callbacks)) subscription.stop();
            stopDiscoverySafely();
            dismissDialogSafely();
        }

        private void stopDiscoverySafely() {
            if (listener == null || stoppingDiscovery) return;
            stopRetry.cancel();
            stoppingDiscovery = true;
            try {
                manager.stopServiceDiscovery(listener);
            } catch (RuntimeException error) {
                stoppingDiscovery = false;
                stopRetry.schedule();
            }
        }

        private void finishDiscoveryListener() {
            listener = null;
            stopRetry.cancel();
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
        private final CleanupRetry stopRetry;
        private boolean stopRequested;
        private boolean stopping;

        AndroidRegistrationTask(ExtensionHost host, NsdManager manager, String serviceType, String name,
                                int port, Map<String, String> attributes, NearbyPolicy.RegistrationSink sink) {
            this.host = host;
            this.manager = manager;
            this.serviceType = serviceType;
            this.name = name;
            this.port = port;
            this.attributes = attributes;
            this.sink = sink;
            stopRetry = new CleanupRetry(host, this::unregisterSafely);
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
                        if (listener == null) return;
                        if (stopRequested) {
                            unregisterSafely();
                            return;
                        }
                        sink.onRegistered(assigned);
                    });
                }

                @Override public void onRegistrationFailed(NsdServiceInfo failed, int errorCode) {
                    host.post(() -> {
                        finishRegistration();
                        sink.onRegistrationFailed("Nearby advertisement failed.");
                    });
                }

                @Override public void onServiceUnregistered(NsdServiceInfo removed) {
                    host.post(() -> {
                        finishRegistration();
                        sink.onUnregistered();
                    });
                }

                @Override public void onUnregistrationFailed(NsdServiceInfo failed, int errorCode) {
                    host.post(() -> {
                        if (listener == null) return;
                        // Android removes the listener before reporting unregistration failure.
                        finishRegistration();
                        sink.onUnregistrationFailed(true);
                    });
                }
            };
            manager.registerService(info, NsdManager.PROTOCOL_DNS_SD, listener);
        }

        @Override public void unregister() {
            stopRequested = true;
            stopRetry.reset();
            unregisterSafely();
        }

        private void unregisterSafely() {
            if (listener == null || stopping) return;
            stopRetry.cancel();
            stopping = true;
            try {
                manager.unregisterService(listener);
            } catch (RuntimeException error) {
                stopping = false;
                stopRetry.schedule();
                sink.onUnregistrationFailed(false);
            }
        }

        private void finishRegistration() {
            listener = null;
            stopRetry.cancel();
        }
    }

    private static final class CleanupRetry {
        private static final int MAX_ATTEMPTS = 3;
        private static final long INITIAL_DELAY_MILLIS = 250;
        private final ExtensionHost host;
        private final Runnable run;
        private int attempts;
        private boolean scheduled;

        CleanupRetry(ExtensionHost host, Runnable task) {
            this.host = host;
            run = () -> {
                scheduled = false;
                task.run();
            };
        }

        void schedule() {
            if (scheduled || attempts >= MAX_ATTEMPTS) return;
            scheduled = true;
            host.postDelayed(run, INITIAL_DELAY_MILLIS << attempts++);
        }

        void cancel() {
            if (!scheduled) return;
            host.removeCallbacks(run);
            scheduled = false;
        }

        void reset() {
            attempts = 0;
            cancel();
        }
    }
}
