package dev.gofastr.nativeui;

import android.view.View;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONObject;

/** Test stub of the renderer's adapter API 2 interfaces. */
public final class Extensions {
    public interface Factory {
        Map<String, String> capabilities(ExtensionHost host);
    }

    public interface ComponentFactory extends Factory {
        Component mount(ExtensionHost host, JSONObject payload, Consumer<String> emit) throws Exception;
    }

    public interface Component {
        View view();

        void update(JSONObject payload, Consumer<String> emit) throws Exception;

        default void resume() {}

        void suspend();

        void dispose();
    }

    public interface ServiceFactory extends Factory {
        void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;
    }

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
}
