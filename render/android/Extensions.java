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
        void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;

        /**
         * Runs a compiled service request. admittedAction is true only for a current
         * foreground user action. Check it before synchronously starting a prompt.
         */
        default void perform(ExtensionHost host, JSONObject request, boolean admittedAction,
                             Consumer<JSONObject> result) throws Exception {
            perform(host, request, result);
        }
    }

    /** A named service that can keep work running for the lifetime of the current screen. */
    public interface ScopedServiceFactory extends ServiceFactory {
        void perform(ExtensionHost host, JSONObject request, ForegroundScope scope,
                     Consumer<JSONObject> result) throws Exception;
    }

    /** Foreground ownership of one screen. All methods run on main. */
    public static final class ForegroundScope {
        private final List<Runnable> listeners = new ArrayList<>();
        private boolean active = true;

        ForegroundScope() {}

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
        Map<String,List<String>> result = new LinkedHashMap<>();
        for (Map.Entry<String,Factory> installed: factories.entrySet()) {
            String name = installed.getKey();
            Factory factory = installed.getValue();
            if (factory instanceof ComponentFactory && "available".equals(factory.capabilities(host).get(name))) {
                List<String> operations = ((ComponentFactory)factory).operations(host);
                if (!operations.isEmpty()) result.put(name, operations);
            }
            if (factory instanceof ServiceFactory) {
                for (Map.Entry<String,List<String>> entry: ((ServiceFactory)factory).supportedOperations(host).entrySet()) {
                    if (service(host, entry.getKey()) == factory) result.put(entry.getKey(), entry.getValue());
                }
            }
        }
        return result;
    }
}
