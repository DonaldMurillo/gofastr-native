package dev.gofastr.nativeui;

import java.util.List;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONObject;

public final class AndroidComponentOperationsTest {
    private static final class MapFactory implements Extensions.ComponentFactory {
        final String name, support, operation;

        MapFactory(String name, String support, String operation) {
            this.name = name;
            this.support = support;
            this.operation = operation;
        }

        public Map<String,String> capabilities(ExtensionHost host) { return Map.of(name, support); }
        public List<String> operations(ExtensionHost host) { return List.of(operation); }
        public Extensions.Component mount(ExtensionHost host, JSONObject payload, Consumer<String> emit) {
            throw new AssertionError("negotiation mounted the component");
        }
    }

    public static void main(String[] args) {
        String name = args[0], operation = args[1];
        for (String support : List.of("available", "unavailable", "fallback")) {
            Extensions.install(name, new MapFactory(name, support, operation));
            Map<String,List<String>> actual = Extensions.supportedOperations(null);
            Map<String,List<String>> expected = support.equals("available")
                    ? Map.of(name, List.of(operation)) : Map.of();
            if (!expected.equals(actual)) {
                throw new AssertionError("operations for " + support + ": " + actual + ", want " + expected);
            }
        }
    }
}
