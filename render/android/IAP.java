package dev.gofastr.nativeui;

import org.json.JSONObject;
import java.util.List;
import java.util.function.Consumer;

/** Optional provider for the typed iap/v1 service. */
public interface IAP {
    List<String> operations();
    void perform(JSONObject operation, Consumer<JSONObject> reply);
    void close();
}
