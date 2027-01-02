package dev.gofastr.nativeui;

import org.json.JSONObject;
import java.util.List;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

/** Optional provider for the typed iap/v1 service. */
public interface IAP {
    List<String> operations();
    void perform(JSONObject operation, Consumer<JSONObject> reply);
    /** Interactive providers check the action again immediately before launching checkout. */
    default void perform(JSONObject operation, BooleanSupplier ownsAction, Consumer<JSONObject> reply) {
        perform(operation, reply);
    }
    /** Called when the hosting activity stops or loses the active screen. */
    default void hostStopped() {}
    void close();
}
