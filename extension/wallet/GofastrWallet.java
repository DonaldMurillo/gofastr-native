package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.os.Bundle;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

/**
 * Native Android service extension adapter for {@code gofastr.wallet/v1}
 * (adapter API 2).
 *
 * <p>Compiles against standard Android SDK API 24+ with zero external
 * dependencies. Applications linking Google Play Services Wallet
 * ({@code PaymentsClient}) bind their Google Pay implementation via
 * {@link #installProvider(Provider)} before app startup.
 *
 * <p>Uses only {@link ExtensionHost} and {@link Extensions} from the renderer.
 * Never displays payment UI during capability discovery or {@code can-pay},
 * and never logs payment tokens, card digits, or gateway parameters.
 */
public final class GofastrWallet implements Extensions.ServiceFactory {
    /**
     * Injectable Google Pay provider seam. Implementations wrap Google Play
     * Services Wallet ({@code PaymentsClient}) without pulling proprietary SDK
     * dependencies into gofastr-native core.
     */
    public interface Provider {
        /**
         * Synchronous, no-UI support check for capability discovery. Must never
         * launch an Activity, dialog, or payment sheet.
         */
        boolean isSupported(Activity activity);

        /** Provider token reported in results; defaults to {@code "google-pay"}. */
        default String providerName() {
            return WalletPolicy.PROVIDER_GOOGLE_PAY;
        }

        /**
         * No-UI readiness check ({@code PaymentsClient.isReadyToPay}). Must
         * never show UI or prompts.
         */
        WalletPolicy.Cancellable canPay(
            Activity activity,
            WalletPolicy.Request request,
            Consumer<WalletPolicy.ReadinessReply> callback
        );

        /**
         * Explicit foreground payment sheet request
         * ({@code PaymentsClient.loadPaymentData}). Completing the sheet
         * returns a payment token for backend/PSP authorization and capture.
         */
        WalletPolicy.Cancellable pay(
            Activity activity,
            WalletPolicy.Request request,
            Consumer<WalletPolicy.PaymentReply> callback
        );
    }

    private static final Set<String> REQUEST_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "operation", "environment", "networks", "merchantName", "countryCode",
        "currencyCode", "amountMinor", "gateway", "gatewayParameters",
        "lineItems", "timeoutMillis"
    )));

    private static final Set<String> LINE_ITEM_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "label", "amountMinor"
    )));

    private static Provider installedProvider;

    private WalletPolicy policy;
    private Activity boundActivity;
    private Provider boundProvider;
    private Application registeredApplication;
    private Application.ActivityLifecycleCallbacks lifecycleCallbacks;

    /** Public no-argument constructor required by {@link Extensions.ServiceFactory}. */
    public GofastrWallet() {}

    /**
     * Installs or clears (when {@code null}) the Android Google Pay provider
     * implementation used by {@code gofastr.wallet/v1}.
     */
    public static synchronized void installProvider(Provider provider) {
        installedProvider = provider;
    }

    /** Returns the currently installed wallet provider, or {@code null}. */
    public static synchronized Provider installedProvider() {
        return installedProvider;
    }

    @Override
    public Map<String, String> capabilities(ExtensionHost host) {
        boolean available = isProviderAvailable(host, installedProvider());
        return Collections.singletonMap(WalletPolicy.NAME, available ? "available" : "unavailable");
    }

    @Override
    public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        if (!isProviderAvailable(host, installedProvider())) {
            return Collections.emptyMap();
        }
        return Collections.singletonMap(
            WalletPolicy.NAME,
            Collections.unmodifiableList(Arrays.asList(WalletPolicy.OP_CAN_PAY, WalletPolicy.OP_PAY))
        );
    }

    @Override
    public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) {
        if (result == null) {
            return;
        }
        Provider provider = installedProvider();
        Activity activity = host == null ? null : host.activity();
        if (!isProviderAvailable(host, provider) || activity == null) {
            result.accept(statusOutcome("unsupported", WalletPolicy.ERR_UNAVAILABLE));
            return;
        }
        WalletPolicy.Request parsed = parseRequest(request);
        if (parsed == null) {
            result.accept(statusOutcome("failed", WalletPolicy.ERR_INVALID_REQUEST));
            return;
        }
        WalletPolicy current = ensurePolicy(host, activity, provider);
        current.perform(parsed, activity, outcome -> result.accept(serializeOutcome(outcome)));
    }

    /** Cancels any in-flight wallet operation on host pause. */
    public void onPause() {
        if (policy != null) {
            policy.pause();
        }
    }

    /** Cancels any in-flight wallet operation owned by the departing owner. */
    public void onOwnerLost(Object owner) {
        if (policy != null) {
            policy.ownerLost(owner);
        }
    }

    /** Cancels any in-flight wallet operation. */
    public boolean cancel() {
        return policy != null && policy.cancel();
    }

    /** Disposes the active coordinator and unregisters lifecycle observers. */
    public void dispose() {
        if (policy != null) {
            policy.dispose();
            policy = null;
        }
        unregisterLifecycle();
        boundActivity = null;
        boundProvider = null;
    }

    private WalletPolicy ensurePolicy(ExtensionHost host, Activity activity, Provider provider) {
        if (policy != null && !policy.isDisposed() && boundActivity == activity && boundProvider == provider) {
            return policy;
        }
        dispose();
        boundActivity = activity;
        boundProvider = provider;
        WalletPolicy.Provider bridge = new WalletPolicy.Provider() {
            @Override
            public boolean isSupported() {
                return isProviderAvailable(host, provider);
            }

            @Override
            public String providerName() {
                String name = provider.providerName();
                return name == null ? WalletPolicy.PROVIDER_GOOGLE_PAY : name;
            }

            @Override
            public WalletPolicy.Cancellable canPay(WalletPolicy.Request req, Consumer<WalletPolicy.ReadinessReply> cb) {
                return provider.canPay(activity, req, reply -> host.post(() -> cb.accept(reply)));
            }

            @Override
            public WalletPolicy.Cancellable pay(WalletPolicy.Request req, Consumer<WalletPolicy.PaymentReply> cb) {
                return provider.pay(activity, req, reply -> host.post(() -> cb.accept(reply)));
            }
        };
        WalletPolicy.Timer timer = (delayMillis, action) -> {
            Runnable runnable = () -> action.run();
            host.postDelayed(runnable, delayMillis);
            return () -> host.removeCallbacks(runnable);
        };
        policy = new WalletPolicy(bridge, timer);
        registerLifecycle(activity);
        return policy;
    }

    private void registerLifecycle(Activity activity) {
        Application app = activity.getApplication();
        if (app == null) {
            return;
        }
        Application.ActivityLifecycleCallbacks callbacks = new Application.ActivityLifecycleCallbacks() {
            @Override public void onActivityCreated(Activity a, Bundle savedInstanceState) {}
            @Override public void onActivityStarted(Activity a) {}
            @Override public void onActivityResumed(Activity a) {}
            @Override public void onActivitySaveInstanceState(Activity a, Bundle outState) {}

            @Override
            public void onActivityPaused(Activity a) {
                if (a == boundActivity && a.isFinishing() && policy != null) {
                    policy.pause();
                }
            }

            @Override
            public void onActivityStopped(Activity a) {
                if (a == boundActivity && a.isFinishing() && policy != null) {
                    policy.pause();
                }
            }

            @Override
            public void onActivityDestroyed(Activity a) {
                if (a == boundActivity) {
                    dispose();
                }
            }
        };
        app.registerActivityLifecycleCallbacks(callbacks);
        registeredApplication = app;
        lifecycleCallbacks = callbacks;
    }

    private void unregisterLifecycle() {
        if (registeredApplication != null && lifecycleCallbacks != null) {
            try {
                registeredApplication.unregisterActivityLifecycleCallbacks(lifecycleCallbacks);
            } catch (Throwable ignored) {
                // Ignore teardown races during process shutdown.
            }
        }
        registeredApplication = null;
        lifecycleCallbacks = null;
    }

    private static boolean isProviderAvailable(ExtensionHost host, Provider provider) {
        if (host == null || provider == null) {
            return false;
        }
        Activity activity = host.activity();
        if (activity == null || activity.isFinishing() || activity.isDestroyed()) {
            return false;
        }
        try {
            return provider.isSupported(activity);
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static JSONObject serializeOutcome(WalletPolicy.Outcome outcome) {
        if (outcome == null) {
            return statusOutcome("failed", WalletPolicy.ERR_FAILED);
        }
        if (!"completed".equals(outcome.status)) {
            return statusOutcome(outcome.status, outcome.message);
        }
        try {
            JSONObject payload = new JSONObject();
            payload.put("operation", outcome.operation);
            if (WalletPolicy.OP_CAN_PAY.equals(outcome.operation)) {
                payload.put("ready", Boolean.TRUE.equals(outcome.ready));
                payload.put("provider", outcome.provider);
            } else if (WalletPolicy.OP_PAY.equals(outcome.operation)) {
                JSONObject payment = new JSONObject();
                payment.put("provider", outcome.provider);
                payment.put("tokenJSON", outcome.readTokenJSON());
                payment.put("network", outcome.network);
                String last4 = outcome.readLast4();
                if (!last4.isEmpty()) {
                    payment.put("last4", last4);
                }
                payload.put("payment", payment);
            } else {
                return statusOutcome("failed", WalletPolicy.ERR_FAILED);
            }
            return new JSONObject().put("status", "completed").put("result", payload);
        } catch (JSONException ignored) {
            return statusOutcome("failed", WalletPolicy.ERR_FAILED);
        }
    }

    private static JSONObject statusOutcome(String status, String message) {
        JSONObject out = new JSONObject();
        try {
            out.put("status", status);
            if (message != null && !message.isEmpty()) {
                out.put("message", message);
            }
        } catch (JSONException ignored) {
            // Fixed ASCII keys/values cannot fail.
        }
        return out;
    }

    private static WalletPolicy.Request parseRequest(JSONObject json) {
        if (json == null) {
            return null;
        }
        Iterator<String> keys = json.keys();
        while (keys.hasNext()) {
            if (!REQUEST_KEYS.contains(keys.next())) {
                return null;
            }
        }
        String operation = optStringStrict(json, "operation");
        String environment = optStringStrict(json, "environment");
        if (operation == null || environment == null) {
            return null;
        }
        List<String> networks = parseNetworks(json.opt("networks"));
        if (networks == null) {
            return null;
        }
        String merchantName = optOptionalString(json, "merchantName");
        String countryCode = optOptionalString(json, "countryCode");
        String currencyCode = optOptionalString(json, "currencyCode");
        String gateway = optOptionalString(json, "gateway");
        if (merchantName == null || countryCode == null || currencyCode == null || gateway == null) {
            return null;
        }
        Long amountMinor = optOptionalLong(json, "amountMinor");
        Long timeoutLong = optOptionalLong(json, "timeoutMillis");
        if (amountMinor == null || timeoutLong == null || timeoutLong < Integer.MIN_VALUE || timeoutLong > Integer.MAX_VALUE) {
            return null;
        }
        Map<String, String> gatewayParams = parseGatewayParams(json);
        if (gatewayParams == null) {
            return null;
        }
        List<WalletPolicy.LineItem> lineItems = parseLineItems(json);
        if (lineItems == null) {
            return null;
        }
        return new WalletPolicy.Request(
            operation,
            environment,
            networks,
            merchantName,
            countryCode,
            currencyCode,
            amountMinor,
            gateway,
            gatewayParams,
            lineItems,
            timeoutLong.intValue()
        );
    }

    private static String optStringStrict(JSONObject json, String key) {
        Object value = json.opt(key);
        return value instanceof String ? (String) value : null;
    }

    private static String optOptionalString(JSONObject json, String key) {
        if (!json.has(key) || json.isNull(key)) {
            return "";
        }
        Object value = json.opt(key);
        return value instanceof String ? (String) value : null;
    }

    private static Long optOptionalLong(JSONObject json, String key) {
        if (!json.has(key) || json.isNull(key)) {
            return 0L;
        }
        Object value = json.opt(key);
        if (value instanceof Integer || value instanceof Long) {
            return ((Number) value).longValue();
        }
        return null;
    }

    private static List<String> parseNetworks(Object raw) {
        if (!(raw instanceof JSONArray)) {
            return null;
        }
        JSONArray array = (JSONArray) raw;
        if (array.length() == 0 || array.length() > WalletPolicy.MAX_NETWORKS) {
            return null;
        }
        List<String> out = new ArrayList<>(array.length());
        for (int i = 0; i < array.length(); i++) {
            Object item = array.opt(i);
            if (!(item instanceof String)) {
                return null;
            }
            out.add((String) item);
        }
        return out;
    }

    private static Map<String, String> parseGatewayParams(JSONObject json) {
        if (!json.has("gatewayParameters") || json.isNull("gatewayParameters")) {
            return Collections.emptyMap();
        }
        Object raw = json.opt("gatewayParameters");
        if (!(raw instanceof JSONObject)) {
            return null;
        }
        JSONObject obj = (JSONObject) raw;
        if (obj.length() > WalletPolicy.MAX_GATEWAY_PARAMS) {
            return null;
        }
        Map<String, String> out = new LinkedHashMap<>();
        Iterator<String> it = obj.keys();
        while (it.hasNext()) {
            String k = it.next();
            Object v = obj.opt(k);
            if (!(v instanceof String)) {
                return null;
            }
            out.put(k, (String) v);
        }
        return out;
    }

    private static List<WalletPolicy.LineItem> parseLineItems(JSONObject json) {
        if (!json.has("lineItems") || json.isNull("lineItems")) {
            return Collections.emptyList();
        }
        Object raw = json.opt("lineItems");
        if (!(raw instanceof JSONArray)) {
            return null;
        }
        JSONArray array = (JSONArray) raw;
        if (array.length() > WalletPolicy.MAX_LINE_ITEMS) {
            return null;
        }
        List<WalletPolicy.LineItem> out = new ArrayList<>(array.length());
        for (int i = 0; i < array.length(); i++) {
            Object elem = array.opt(i);
            if (!(elem instanceof JSONObject)) {
                return null;
            }
            JSONObject obj = (JSONObject) elem;
            Iterator<String> keys = obj.keys();
            while (keys.hasNext()) {
                if (!LINE_ITEM_KEYS.contains(keys.next())) {
                    return null;
                }
            }
            String label = optStringStrict(obj, "label");
            Long amount = optOptionalLong(obj, "amountMinor");
            if (label == null || amount == null || !obj.has("amountMinor")) {
                return null;
            }
            out.add(new WalletPolicy.LineItem(label, amount));
        }
        return out;
    }
}
