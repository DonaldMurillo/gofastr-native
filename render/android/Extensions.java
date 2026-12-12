package dev.gofastr.nativeui;

import android.view.View;
import org.json.JSONObject;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;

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
        /** Override when support and operation names depend on the same changing state. */
        default Discovery discover(ExtensionHost host) {
            return new Discovery(capabilities(host), supportedOperations(host));
        }
        void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;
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
