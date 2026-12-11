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
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

/**
 * Native Android service extension adapter for {@code gofastr.wallet/v1}
 * (adapter API 2).
 *
 * <p>Compiles against standard Android SDK API 24+ with zero external
 * dependencies. This class is a provider seam: applications linking Google Play
 * Services Wallet ({@code PaymentsClient}) bind their Google Pay implementation
 * and registration-time {@link WalletPolicy.ProviderConfig} via
 * {@link #installProvider(WalletPolicy.ProviderConfig, Provider)} once before
 * the activity starts and must not swap it while a payment is in flight.
 *
 * <p>Uses only {@link ExtensionHost} and {@link Extensions} from the renderer.
 * Never displays payment UI during capability discovery or {@code can-pay},
 * enforces explicit foreground user-action admission on {@code pay}, and never
 * logs payment tokens, card digits, or gateway parameters.
 */
public final class GofastrWallet implements Extensions.ServiceFactory {
    /**
     * Injectable Google Pay provider seam. Implementations wrap Google Play
     * Services Wallet ({@code PaymentsClient}) without pulling proprietary SDK
     * dependencies into gofastr-native core.
     */
    public interface Provider {
        /**
         * Wallet environment this provider's {@code PaymentsClient} is
         * configured for: {@code "test"} or {@code "production"}. Must match
         * the registered {@link WalletPolicy.ProviderConfig#environment}.
         */
        String environment();

        /**
         * Synchronous, no-UI support check for capability discovery. Must never
         * launch an Activity, dialog, or payment sheet.
         */
        boolean isSupported(Activity activity);

        /** Provider token reported in results; must be {@code "google-pay"} on Android. */
        default String providerName() {
            return WalletPolicy.PROVIDER_GOOGLE_PAY;
        }

        /**
         * No-UI readiness check ({@code PaymentsClient.isReadyToPay}). Must
         * never show UI or prompts.
         */
        WalletPolicy.Cancellable canPay(
            Activity activity,
            WalletPolicy.ProviderConfig config,
            WalletPolicy.Request request,
            Consumer<WalletPolicy.ReadinessReply> callback
        );

        /**
         * Explicit foreground payment sheet request
         * ({@code PaymentsClient.loadPaymentData}). {@code request.decimalAmount}
         * is ready for Google Pay's {@code totalPrice}.
         * {@code request.currencyExponent} holds the ISO 4217 minor-unit
         * exponent. Use {@link WalletPolicy#formatGooglePayPrice(long, String)}
         * for optional display item prices. Completing the sheet returns a
         * payment token for backend authorization and capture.
         */
        WalletPolicy.Cancellable pay(
            Activity activity,
            WalletPolicy.ProviderConfig config,
            WalletPolicy.Request request,
            Consumer<WalletPolicy.PaymentReply> callback
        );
    }

    private static final Set<String> REQUEST_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "operation", "networks", "countryCode", "currencyCode", "amountMinor",
        "lineItems", "timeoutMillis"
    )));

    private static final Set<String> LINE_ITEM_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "label", "amountMinor"
    )));

    private static WalletPolicy.ProviderConfig installedConfig;
    private static Provider installedProvider;

    private WalletPolicy policy;
    private Activity boundActivity;
    private WalletPolicy.ProviderConfig boundConfig;
    private Provider boundProvider;
    private Application registeredApplication;
    private Application.ActivityLifecycleCallbacks lifecycleCallbacks;

    /** Public no-argument constructor required by {@link Extensions.ServiceFactory}. */
    public GofastrWallet() {}

    /**
     * Installs registration-time configuration and the Android Google Pay
     * provider used by {@code gofastr.wallet/v1}, or clears both when both
     * arguments are {@code null}.
     *
     * <p>Must be called once before the activity starts and must not be swapped
     * while a payment is in flight.
     *
     * @throws IllegalArgumentException if only one argument is {@code null} or
     *         {@code config} violates policy bounds.
     */
    public static synchronized void installProvider(WalletPolicy.ProviderConfig config, Provider provider) {
        if (config == null && provider == null) {
            installedConfig = null;
            installedProvider = null;
            return;
        }
        if (config == null || provider == null) {
            throw new IllegalArgumentException("wallet: config and provider must both be non-null");
        }
        WalletPolicy.ProviderConfig validated = WalletPolicy.validateConfig(config);
        if (validated == null) {
            throw new IllegalArgumentException("wallet: invalid provider configuration");
        }
        installedConfig = validated;
        installedProvider = provider;
    }

    /** Returns the currently installed wallet provider, or {@code null}. */
    public static synchronized Provider installedProvider() {
        return installedProvider;
    }

    /** Returns the currently installed registration-time wallet config, or {@code null}. */
    public static synchronized WalletPolicy.ProviderConfig installedConfig() {
        return installedConfig;
    }

    @Override
    public Map<String, String> capabilities(ExtensionHost host) {
        boolean available = isProviderAvailable(host, installedConfig(), installedProvider());
        return Collections.singletonMap(WalletPolicy.NAME, available ? "available" : "unavailable");
    }

    @Override
    public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        if (!isProviderAvailable(host, installedConfig(), installedProvider())) {
            return Collections.emptyMap();
        }
        return Collections.singletonMap(
            WalletPolicy.NAME,
            Collections.unmodifiableList(Arrays.asList(WalletPolicy.OP_CAN_PAY, WalletPolicy.OP_PAY))
        );
    }

    /**
     * Legacy 3-argument entry point. Always treats {@code admittedForegroundAction}
     * as {@code false} so an unadmitted caller cannot launch {@code pay}.
     */
    @Override
    public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) {
        perform(host, request, false, null, result);
    }

    @Override
    public void perform(ExtensionHost host, JSONObject request, boolean admittedForegroundAction, Consumer<JSONObject> result) {
        perform(host, request, admittedForegroundAction, host == null ? null : host.activity(), result);
    }

    @Override
    public void perform(
        ExtensionHost host,
        JSONObject request,
        boolean admittedForegroundAction,
        Object owner,
        Consumer<JSONObject> result
    ) {
        if (result == null) {
            return;
        }
        WalletPolicy.Request parsed = parseRequest(request);
        if (parsed == null) {
            result.accept(statusOutcome("failed", WalletPolicy.ERR_INVALID_REQUEST));
            return;
        }
        Activity activity = host == null ? null : host.activity();
        if (WalletPolicy.OP_PAY.equals(parsed.operation)) {
            if (!admittedForegroundAction || activity == null || activity.isFinishing() || activity.isDestroyed()) {
                result.accept(statusOutcome("cancelled", WalletPolicy.ERR_CANCELLED));
                return;
            }
        }
        WalletPolicy.ProviderConfig config;
        Provider provider;
        synchronized (GofastrWallet.class) {
            config = installedConfig;
            provider = installedProvider;
        }
        if (!isProviderAvailable(host, config, provider) || activity == null) {
            result.accept(statusOutcome("unsupported", WalletPolicy.ERR_UNAVAILABLE));
            return;
        }
        WalletPolicy current = ensurePolicy(host, activity, config, provider);
        Object taskOwner = owner != null ? owner : activity;
        current.perform(parsed, taskOwner, outcome -> result.accept(serializeOutcome(outcome)));
    }

    /** Cancels readiness checks and any payment whose host is finishing. */
    @Override
    public void onPause() {
        if (policy != null) {
            if (boundActivity.isFinishing()) {
                policy.cancel();
            } else {
                policy.pause();
            }
        }
    }

    /** Applies the same cancellation rules when the host stops. */
    @Override
    public void onStop() {
        onPause();
    }

    /** Cancels any in-flight wallet operation owned by the departing screen frame. */
    @Override
    public void ownerLost(Object owner) {
        if (policy != null) {
            policy.ownerLost(owner);
        }
    }

    /** Compatibility alias for {@link #ownerLost(Object)}. */
    public void onOwnerLost(Object owner) {
        ownerLost(owner);
    }

    /** Cancels any in-flight wallet operation. */
    public boolean cancel() {
        return policy != null && policy.cancel();
    }

    /** Disposes the active coordinator and unregisters lifecycle observers. */
    @Override
    public void dispose() {
        if (policy != null) {
            policy.dispose();
            policy = null;
        }
        unregisterLifecycle();
        boundActivity = null;
        boundConfig = null;
        boundProvider = null;
    }

    private WalletPolicy ensurePolicy(
        ExtensionHost host,
        Activity activity,
        WalletPolicy.ProviderConfig config,
        Provider provider
    ) {
        if (policy != null && !policy.isDisposed()
            && boundActivity == activity
            && boundConfig == config
            && boundProvider == provider) {
            return policy;
        }
        dispose();
        boundActivity = activity;
        boundConfig = config;
        boundProvider = provider;
        WalletPolicy.Provider bridge = new WalletPolicy.Provider() {
            @Override
            public String environment() {
                return provider.environment();
            }

            @Override
            public boolean isSupported() {
                return isProviderAvailable(host, config, provider);
            }

            @Override
            public String providerName() {
                String name = provider.providerName();
                return name == null ? WalletPolicy.PROVIDER_GOOGLE_PAY : name;
            }

            @Override
            public WalletPolicy.Cancellable canPay(
                WalletPolicy.ProviderConfig cfg,
                WalletPolicy.Request req,
                Consumer<WalletPolicy.ReadinessReply> cb
            ) {
                return provider.canPay(activity, cfg, req, reply -> host.post(() -> cb.accept(reply)));
            }

            @Override
            public WalletPolicy.Cancellable pay(
                WalletPolicy.ProviderConfig cfg,
                WalletPolicy.Request req,
                Consumer<WalletPolicy.PaymentReply> cb
            ) {
                return provider.pay(activity, cfg, req, reply -> host.post(() -> cb.accept(reply)));
            }
        };
        WalletPolicy.Timer timer = (delayMillis, action) -> {
            Runnable runnable = () -> action.run();
            host.postDelayed(runnable, delayMillis);
            return () -> host.removeCallbacks(runnable);
        };
        policy = new WalletPolicy(config, bridge, timer);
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
                if (a == boundActivity && a.isFinishing()) {
                    cancel();
                }
            }

            @Override
            public void onActivityStopped(Activity a) {
                if (a == boundActivity && a.isFinishing()) {
                    cancel();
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

    private static boolean isProviderAvailable(
        ExtensionHost host,
        WalletPolicy.ProviderConfig config,
        Provider provider
    ) {
        if (host == null || config == null || provider == null) {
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
        if (operation == null) {
            return null;
        }
        List<String> networks = parseNetworks(json.opt("networks"));
        if (networks == null) {
            return null;
        }
        String countryCode = optOptionalString(json, "countryCode");
        String currencyCode = optOptionalString(json, "currencyCode");
        if (countryCode == null || currencyCode == null) {
            return null;
        }
        Long amountMinor = optOptionalLong(json, "amountMinor");
        Long timeoutLong = optOptionalLong(json, "timeoutMillis");
        if (amountMinor == null || timeoutLong == null || timeoutLong < Integer.MIN_VALUE || timeoutLong > Integer.MAX_VALUE) {
            return null;
        }
        List<WalletPolicy.LineItem> lineItems = parseLineItems(json);
        if (lineItems == null) {
            return null;
        }
        return new WalletPolicy.Request(
            operation,
            networks,
            countryCode,
            currencyCode,
            amountMinor,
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
