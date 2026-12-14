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
}
