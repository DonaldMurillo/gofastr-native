package dev.gofastr.nativeui;

import android.view.View;
import org.json.JSONObject;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;
import java.util.logging.Level;
import java.util.logging.Logger;

/**
 * Compiled libraries implement these seams (adapter API 2); the generated
 * catalog registers them. Factories need a public no-argument constructor.
 * See ExtensionHost for the renderer services they may use.
 */
public final class Extensions {
    /** Reports each declared capability as "available", "fallback" or "unavailable". Main thread; never prompts. */
    public interface Factory {
        Map<String,String> capabilities(ExtensionHost host);
    }
    /** A "component" extension: one keyed, read-only view per component snapshot. */
    public interface ComponentFactory extends Factory {
        /** Optional operations under this component's capability. Main thread; never prompts. */
        default List<String> operations(ExtensionHost host) { return Collections.emptyList(); }
        /** Builds the view for payload. emit sends a declared opaque event key; it never takes a URL. */
        Component mount(ExtensionHost host, JSONObject payload, Consumer<String> emit) throws Exception;
    }
    /** One mounted component. The renderer reconciles by component ID. */
    public interface Component {
        View view();
        /** Applies a changed payload to the retained view. */
        void update(JSONObject payload, Consumer<String> emit) throws Exception;
        /** The screen is current and the activity is in the foreground. */
        default void resume() {}
        /** The screen is hidden; stop playback, sensors and timers. */
        void suspend();
        /** Whether the component has unsaved edits or an in-flight save awaiting flush. */
        default boolean needsFlush() { return false; }
        /** Flushes pending editor changes before a committing screen action runs. */
        default void flush(Consumer<Boolean> done) { done.accept(true); }
        /** The component is removed; release everything. Called once. */
        void dispose();
    }
    /**
     * A "file" extension. Deliver exactly one result on main:
     * {"status":"completed","file":host.document(...)} or a status of
     * "cancelled", "denied", "unsupported" or "failed".
     */
    public interface FileFactory extends Factory {
        void acquire(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;
    }
    /**
     * A "service" extension. request is the library's own payload. Deliver
     * exactly one result on main: {"status":"completed","result":{...}} with
     * the library's JSON result, or a status of "cancelled", "denied",
     * "unsupported" or "failed" with an optional plain "message" (one line, at
     * most 512 bytes; anything else is dropped). Results delivered off main are
     * moved to main, and a late or second result is ignored. A library
     * that replaces a core capability, such as scanner/v1, receives that core
     * request and answers in its core result shape instead.
     */
    public interface ServiceFactory extends Factory {
        /** Optional operation names for capabilities this factory provides. Never checks or requests a grant. */
        default Map<String,List<String>> supportedOperations(ExtensionHost host) { return Collections.emptyMap(); }
        /** Override when support and operation names depend on the same changing state. */
        default Discovery discover(ExtensionHost host) {
            return new Discovery(capabilities(host), supportedOperations(host));
        }
        void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;

        /**
         * Runs a compiled service request. admittedAction is true only for a current
         * foreground user action. Check it before synchronously starting a prompt.
         */
        default void perform(ExtensionHost host, JSONObject request, boolean admittedAction,
                             Consumer<JSONObject> result) throws Exception {
            perform(host, request, result);
        }

        /** The initiating screen is the owner. Compare it by identity in ownerLost. */
        default void perform(ExtensionHost host, JSONObject request, boolean admittedAction, Object owner,
                             Consumer<JSONObject> result) throws Exception {
            perform(host, request, admittedAction, result);
        }

        /** Called when the host Activity pauses while this service has work in flight. */
        default void onPause() {}
        /** Called when the host Activity stops while this service has work in flight. */
        default void onStop() {}
        /** Called when an initiating screen frame is retired or replaced. */
        default void ownerLost(Object owner) {}
        /** Called when the host Activity is disposed. */
        default void dispose() {}
    }

    /** A named service that can keep work running for the lifetime of the current screen. */
    public interface ScopedServiceFactory extends ServiceFactory {
        void perform(ExtensionHost host, JSONObject request, ForegroundScope scope,
                     Consumer<JSONObject> result) throws Exception;
    }

    // A system permission prompt can end the foreground scope without
    // retiring its screen. Only the same visible screen may resume the task.
    static final class PermissionReturn {
        private ForegroundScope current;
        private Consumer<ForegroundScope> pending;
        private boolean departed;

        void resume(ForegroundScope scope) {
            if (departed) return;
            current = scope;
            Consumer<ForegroundScope> callback = pending;
            pending = null;
            if (callback != null) callback.accept(scope);
        }

        void depart() {
            departed = true;
            current = null;
            Consumer<ForegroundScope> callback = pending;
            pending = null;
            if (callback != null) callback.accept(null);
        }

        void deliver(Consumer<ForegroundScope> callback) {
            if (departed) callback.accept(null);
            else if (current != null && current.isActive()) callback.accept(current);
            else if (pending == null) pending = callback;
            else callback.accept(null);
        }
    }

    /** Foreground ownership of one screen. All methods run on main. */
    public static final class ForegroundScope {
        private final List<Runnable> listeners = new ArrayList<>();
        private boolean active = true;

        private final PermissionReturn permissionReturn;

        ForegroundScope() { this(null); }
        ForegroundScope(PermissionReturn permissionReturn) { this.permissionReturn = permissionReturn; }

        /** Deliver a permission answer when the requesting screen regains the foreground, or null on departure. */
        public void afterPermission(Consumer<ForegroundScope> callback) {
            if (permissionReturn == null) callback.accept(active ? this : null);
            else permissionReturn.deliver(callback);
        }

        public boolean isActive() { return active; }

        /** Runs on screen departure or backgrounding. Returns a function that removes the listener. */
        public Runnable onLost(Runnable listener) {
            if (!active) {
                listener.run();
                return () -> {};
            }
            listeners.add(listener);
            return () -> listeners.remove(listener);
        }

        void end() {
            active = false;
            List<Runnable> pending = new ArrayList<>(listeners);
            listeners.clear();
            for (Runnable listener : pending) {
                try { listener.run(); }
                catch (RuntimeException error) {
                    Logger.getLogger("gofastr-native").log(Level.WARNING, "Extension foreground cleanup failed", error);
                }
            }
        }
    }

    /** A named service that can cancel its request when the initiating action loses authority. */
    public interface ActionServiceFactory extends ServiceFactory {
        void perform(ExtensionHost host, JSONObject request, ForegroundAction action,
                     Consumer<JSONObject> result) throws Exception;
    }

    /** Main-thread authority for one service request from a foreground screen action. */
    public static final class ForegroundAction {
        final Object owner;
        private boolean current = true;
        private Runnable onLost;

        ForegroundAction(Object owner) { this.owner = owner; }

        public boolean isCurrent() { return current; }

        /** Registers the task's cancellation callback. Called once, or immediately if authority has ended. */
        public void onLost(Runnable callback) {
            if (onLost != null) throw new IllegalStateException("A foreground loss callback is already registered");
            if (current) onLost = callback;
            else callback.run();
        }

        void lose() {
            Runnable callback = onLost;
            close();
            if (callback != null) callback.run();
        }

        void close() {
            current = false;
            onLost = null;
        }
    }
    /**
     * Builds the result objects a file or service adapter delivers, so
     * libraries do not spell status strings by hand. Messages are one plain
     * line of at most 512 bytes; the renderer drops anything else.
     */
    public static final class ServiceResults {
        private ServiceResults() {}

        /** {"status":"completed","result":result}; result is the library's JSON object. */
        public static JSONObject completed(JSONObject result) {
            if (result == null) throw new IllegalArgumentException("A completed result needs a JSON object");
            return outcome("completed", null, result);
        }

        /** The user or the system cancelled the request. */
        public static JSONObject cancelled() { return outcome("cancelled", null, null); }

        /** The user or a policy refused a permission the request needs. */
        public static JSONObject denied(String message) { return outcome("denied", message, null); }

        /** The request failed; message says why, without private data. */
        public static JSONObject failed(String message) { return outcome("failed", message, null); }

        /** This device or build cannot serve the request. */
        public static JSONObject unsupported(String message) { return outcome("unsupported", message, null); }

        private static JSONObject outcome(String status, String message, JSONObject result) {
            JSONObject outcome = new JSONObject();
            try {
                outcome.put("status", status);
                if (message != null && !message.isEmpty()) outcome.put("message", message);
                if (result != null) outcome.put("result", result);
            } catch (Exception impossible) {
                throw new IllegalStateException(impossible);
            }
            return outcome;
        }
    }

    /** Capability states and operation names reported together during startup. */
    public static final class Discovery {
        public final Map<String,String> capabilities;
        public final Map<String,List<String>> operations;

        public Discovery(Map<String,String> capabilities, Map<String,List<String>> operations) {
            this.capabilities = capabilities;
            this.operations = operations;
        }
    }
    private static final Map<String,Factory> factories = new LinkedHashMap<>();
    public static synchronized void install(String name, Factory factory) { factories.put(name, factory); }
    public static synchronized Factory get(String name) { return factories.get(name); }
    /** Returns the compiled service adapter that advertises capability as available, if any. */
    public static synchronized ServiceFactory service(ExtensionHost host, String capability) {
        for (Factory factory: factories.values()) {
            if (factory instanceof ServiceFactory && "available".equals(factory.capabilities(host).get(capability))) return (ServiceFactory) factory;
        }
        return null;
    }
    public static synchronized Map<String,String> capabilities(ExtensionHost host) {
        Map<String,String> result = new LinkedHashMap<>();
        for (Factory factory: factories.values()) result.putAll(factory.capabilities(host));
        return result;
    }
    public static synchronized Map<String,List<String>> supportedOperations(ExtensionHost host) {
        return discover(host).operations;
    }
    public static synchronized Discovery discover(ExtensionHost host) {
        Map<String,String> capabilities = new LinkedHashMap<>();
        Map<String,List<String>> operations = new LinkedHashMap<>();
        Map<String,Factory> services = new LinkedHashMap<>();
        for (Map.Entry<String,Factory> installed: factories.entrySet()) {
            String name = installed.getKey();
            Factory factory = installed.getValue();
            Discovery service = factory instanceof ServiceFactory ? ((ServiceFactory)factory).discover(host) : null;
            Map<String,String> support = service == null ? factory.capabilities(host) : service.capabilities;
            capabilities.putAll(support);
            if (factory instanceof ComponentFactory && "available".equals(support.get(name))) {
                List<String> componentOperations = ((ComponentFactory)factory).operations(host);
                if (!componentOperations.isEmpty()) operations.put(name, componentOperations);
            }
            if (service != null) {
                // Use the same first-available order as service(), without reading live state again.
                support.forEach((capability, state) -> {
                    if ("available".equals(state)) services.putIfAbsent(capability, factory);
                });
                for (Map.Entry<String,List<String>> entry: service.operations.entrySet()) {
                    String capability = entry.getKey();
                    if ("available".equals(support.get(capability)) && services.get(capability) == factory) {
                        operations.put(capability, entry.getValue());
                    }
                }
            }
        }
        operations.keySet().removeIf(capability -> !"available".equals(capabilities.get(capability)));
        return new Discovery(capabilities, operations);
    }
}
