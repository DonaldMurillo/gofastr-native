package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.content.Intent;
import android.net.Uri;
import android.view.View;
import android.widget.TextView;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import java.io.IOException;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;

/**
 * JVM tests for the wallet adapter and policy against Android stubs.
 * The renderer fixture runs the extension dispatch block copied from
 * {@code Services.java} and supplies its own lifecycle methods.
 */
public final class GofastrWalletAdapterTest {
    private static final String SECRET_TOKEN = "ADAPTER_SECRET_WALLET_TOKEN_888";
    private static final String SECRET_LAST4 = "4242";
    private static final String SECRET_GW = "ADAPTER_SECRET_GW_KEY_555";

    private static final class FakeHost implements ExtensionHost {
        final Activity activity;
        final List<Runnable> delayed = new ArrayList<>();
        final List<Runnable> cancelledDelayed = new ArrayList<>();

        FakeHost(Activity activity) {
            this.activity = activity;
        }

        boolean isFinishing() { return activity.isFinishing(); }
        Extensions.ForegroundScope foregroundExtensionScope(Object owner) {
            throw new AssertionError("Wallet must receive the initiating owner, not a screen scope");
        }
        @Override public Activity activity() { return activity; }
        @Override public void execute(Runnable work) { work.run(); }
        @Override public void post(Runnable work) { work.run(); }
        @Override public void postDelayed(Runnable work, long delayMillis) { delayed.add(work); }
        @Override public void removeCallbacks(Runnable work) {
            if (delayed.remove(work)) {
                cancelledDelayed.add(work);
            }
        }
        @Override public void choose(Intent intent, Consumer<Uri> picked) {}
        @Override public void capturePhoto(Consumer<Uri> captured) {}
        @Override public void releaseCapture() {}
        @Override public boolean canUseCamera() { return false; }
        @Override public boolean canUseMicrophone() { return false; }
        @Override public void requestExtensionPermissions(String[] names, Consumer<Map<String, Boolean>> done) {}
        @Override public byte[] readBounded(InputStream input, int maxBytes) throws IOException { return new byte[0]; }
        @Override public JSONObject document(String name, String mediaType, byte[] bytes) { return new JSONObject(); }
        @Override public int dp(int value) { return value; }
        @Override public boolean dark() { return false; }
        @Override public int ink() { return 0; }
        @Override public int muted() { return 0; }
        @Override public int background() { return 0; }
        @Override public int accent() { return 0; }
        @Override public TextView text(String text, int sizeSp) { return new TextView(); }
        @Override public void identifyView(View view, String id) {}

        void fireNextDelayed() {
            check(!delayed.isEmpty(), "expected a scheduled timeout runnable");
            delayed.remove(0).run();
        }
    }

    private static final class FakeProvider implements GofastrWallet.Provider {
        String env = WalletPolicy.ENV_TEST;
        boolean supported = true;
        String name = WalletPolicy.PROVIDER_GOOGLE_PAY;
        int canPayCalls;
        int payCalls;
        int cancelCalls;
        WalletPolicy.ProviderConfig lastConfig;
        WalletPolicy.Request lastRequest;
        Consumer<WalletPolicy.ReadinessReply> lastCanPayCallback;
        Consumer<WalletPolicy.PaymentReply> lastPayCallback;

        @Override public String environment() { return env; }
        @Override public boolean isSupported(Activity activity) { return supported; }
        @Override public String providerName() { return name; }

        @Override
        public WalletPolicy.Cancellable canPay(
            Activity activity,
            WalletPolicy.ProviderConfig config,
            WalletPolicy.Request request,
            Consumer<WalletPolicy.ReadinessReply> callback
        ) {
            canPayCalls++;
            lastConfig = config;
            lastRequest = request;
            lastCanPayCallback = callback;
            return () -> cancelCalls++;
        }

        @Override
        public WalletPolicy.Cancellable pay(
            Activity activity,
            WalletPolicy.ProviderConfig config,
            WalletPolicy.Request request,
            Consumer<WalletPolicy.PaymentReply> callback
        ) {
            payCalls++;
            lastConfig = config;
            lastRequest = request;
            lastPayCallback = callback;
            return () -> cancelCalls++;
        }
    }

    /** Renderer fixture for extension dispatch and lifecycle forwarding. */
    private static final class ServicesFixture {
        final FakeHost host;
        boolean foreground;
        boolean disposed;
        Extensions.ForegroundAction extensionAction;
        Extensions.ServiceFactory activeExtension;
        Consumer<JSONObject> result;
        JSONObject finished;

        ServicesFixture(FakeHost host) {
            this.host = host;
        }

        void finish(JSONObject outcome) {
            activeExtension = null;
            Consumer<JSONObject> cb = result;
            result = null;
            finished = outcome;
            if (cb != null) {
                cb.accept(outcome);
            }
        }

        void failed(Exception e) {
            finish(outcome("failed", e.getMessage()));
        }

        static JSONObject outcome(String status, String message) {
            JSONObject obj = new JSONObject();
            try {
                obj.put("status", status);
                obj.put("message", message);
            } catch (JSONException ignored) {}
            return obj;
        }

        static String plainMessage(String message) {
            return message == null ? "" : message;
        }

        Consumer<JSONObject> taskCallback(Consumer<JSONObject> settle) {
            Consumer<JSONObject> task = result;
            boolean[] fired = {false};
            return value -> {
                if (fired[0] || result != task) return;
                fired[0] = true;
                settle.accept(value);
            };
        }

        void run(JSONObject request, boolean admittedAction, Object owner) throws Exception {
            finished = null;
            result = value -> {};
            if (false) {}
            // PRODUCTION_EXTENSION_DISPATCH
            else throw new AssertionError("extension request was not dispatched");
        }

        void pause() {
            foreground = false;
            Extensions.ServiceFactory ext = activeExtension;
            if (ext != null) ext.onPause();
        }

        void stopped() {
            Extensions.ServiceFactory ext = activeExtension;
            if (ext != null) ext.onStop();
        }

        void ownerLost(Object owner) {
            Extensions.ServiceFactory ext = activeExtension;
            if (ext != null) ext.ownerLost(owner);
        }

        void dispose() {
            disposed = true;
            Extensions.ServiceFactory ext = activeExtension;
            activeExtension = null;
            if (ext != null) ext.dispose();
            result = null;
        }
    }

    public static void main(String[] args) throws Exception {
        testInstallProviderValidation();
        testForegroundExplicitActionGate();
        testProviderEnvironmentMismatchRefusal();
        testDecimalAmountAndCurrenciesPassedToProvider();
        testRuntimeValidationGuardsAndConfigSmuggling();
        testAndroidAcceptsOnlyGooglePay();
        testLifecyclePauseStopOwnerLostDisposeAndActivityCallbacks();
        testLateCanPayCallbackAfterTimeoutAndCancel();
        testServicesDispatchAndLifecycleFixture();
        System.out.println("GofastrWalletAdapterTest: all checks passed");
    }

    private static WalletPolicy.ProviderConfig testConfig(String env) {
        Map<String, String> params = new LinkedHashMap<>();
        params.put("gatewayMerchantId", SECRET_GW);
        return new WalletPolicy.ProviderConfig(env, "Acme Store", "example-psp", params);
    }

    private static JSONObject validPayJson(String country, String currency, long amountMinor) throws JSONException {
        JSONObject req = new JSONObject();
        req.put("operation", "pay");
        JSONArray networks = new JSONArray();
        networks.put("visa");
        networks.put("mastercard");
        req.put("networks", networks);
        req.put("countryCode", country);
        req.put("currencyCode", currency);
        req.put("amountMinor", amountMinor);
        return req;
    }

    private static JSONObject validCanPayJson() throws JSONException {
        JSONObject req = new JSONObject();
        req.put("operation", "can-pay");
        JSONArray networks = new JSONArray();
        networks.put("visa");
        req.put("networks", networks);
        return req;
    }

    private static void testInstallProviderValidation() {
        GofastrWallet.installProvider(null, null);
        check(GofastrWallet.installedProvider() == null && GofastrWallet.installedConfig() == null,
            "clearing provider must clear both fields");

        FakeProvider provider = new FakeProvider();
        expectIllegalArg(() -> GofastrWallet.installProvider(null, provider), "null config with non-null provider");
        expectIllegalArg(() -> GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_TEST), null), "non-null config with null provider");
        expectIllegalArg(() -> GofastrWallet.installProvider(
            new WalletPolicy.ProviderConfig("sandbox", "Shop", "psp", null), provider), "invalid env");
        expectIllegalArg(() -> GofastrWallet.installProvider(
            new WalletPolicy.ProviderConfig(WalletPolicy.ENV_TEST, "Shop", "bad gateway!", null), provider), "invalid gateway");
        Map<String, String> badParams = new LinkedHashMap<>();
        badParams.put("k", "line1\nline2");
        expectIllegalArg(() -> GofastrWallet.installProvider(
            new WalletPolicy.ProviderConfig(WalletPolicy.ENV_TEST, "Shop", "psp", badParams), provider), "control char in gateway param");

        GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_TEST), provider);
        check(GofastrWallet.installedProvider() == provider && GofastrWallet.installedConfig() != null,
            "valid installProvider must succeed");
    }

    private static void testForegroundExplicitActionGate() throws Exception {
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        FakeProvider provider = new FakeProvider();
        GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_TEST), provider);

        GofastrWallet wallet = new GofastrWallet();
        JSONObject payReq = validPayJson("US", "USD", 1299L);

        // 1. 4-arg perform with admittedForegroundAction=false -> cancelled, 0 provider calls
        List<JSONObject> out = new ArrayList<>();
        wallet.perform(host, payReq, false, out::add);
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")),
            "4-arg unadmitted pay must cancel: " + out);
        check(provider.payCalls == 0, "unadmitted pay must not invoke provider");

        // 2. 3-arg legacy perform -> cancelled, 0 provider calls
        out.clear();
        wallet.perform(host, payReq, out::add);
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")),
            "3-arg legacy perform must cancel pay: " + out);
        check(provider.payCalls == 0, "3-arg perform must not invoke provider");

        // 3. Finishing activity -> cancelled, 0 provider calls
        activity.finishing = true;
        out.clear();
        wallet.perform(host, payReq, true, out::add);
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")),
            "finishing activity must cancel pay");
        check(provider.payCalls == 0, "finishing activity must not invoke provider");
        activity.finishing = false;

        // 4. Destroyed activity -> cancelled, 0 provider calls
        activity.destroyed = true;
        out.clear();
        wallet.perform(host, payReq, true, out::add);
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")),
            "destroyed activity must cancel pay");
        check(provider.payCalls == 0, "destroyed activity must not invoke provider");
        activity.destroyed = false;

        // 5. can-pay works even with admittedForegroundAction=false (no-UI readiness check)
        out.clear();
        wallet.perform(host, validCanPayJson(), false, out::add);
        check(provider.canPayCalls == 1, "can-pay should reach provider");
        provider.lastCanPayCallback.accept(WalletPolicy.ReadinessReply.ready(WalletPolicy.PROVIDER_GOOGLE_PAY));
        check(out.size() == 1 && "completed".equals(out.get(0).optString("status")),
            "can-pay should complete");

        // 6. Admitted foreground pay succeeds
        out.clear();
        wallet.perform(host, payReq, true, out::add);
        check(provider.payCalls == 1, "admitted foreground pay must reach provider");
        provider.lastPayCallback.accept(WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"sig\":\"" + SECRET_TOKEN + "\"}", "visa", SECRET_LAST4
        ));
        check(out.size() == 1 && "completed".equals(out.get(0).optString("status")),
            "admitted pay must complete: " + out);
        wallet.dispose();
    }

    private static void testProviderEnvironmentMismatchRefusal() throws Exception {
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        FakeProvider provider = new FakeProvider();
        provider.env = WalletPolicy.ENV_PRODUCTION;
        GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_TEST), provider);

        GofastrWallet wallet = new GofastrWallet();
        List<JSONObject> out = new ArrayList<>();
        wallet.perform(host, validPayJson("US", "USD", 1299L), true, out::add);
        check(out.size() == 1 && "failed".equals(out.get(0).optString("status"))
            && WalletPolicy.ERR_ENVIRONMENT_MISMATCH.equals(out.get(0).optString("message")),
            "test config + production provider must fail: " + out);
        check(provider.payCalls == 0 && provider.canPayCalls == 0, "env mismatch must not invoke provider");

        out.clear();
        wallet.perform(host, validCanPayJson(), true, out::add);
        check(out.size() == 1 && "failed".equals(out.get(0).optString("status")),
            "can-pay must also refuse env mismatch");
        check(provider.canPayCalls == 0, "can-pay env mismatch must not invoke provider");

        // Reverse mismatch: production config + test provider
        provider.env = WalletPolicy.ENV_TEST;
        GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_PRODUCTION), provider);
        out.clear();
        wallet.perform(host, validPayJson("US", "USD", 1299L), true, out::add);
        check(out.size() == 1 && "failed".equals(out.get(0).optString("status")),
            "production config + test provider must fail");
        check(provider.payCalls == 0, "reverse env mismatch must not invoke provider");
        wallet.dispose();
    }

    private static void testDecimalAmountAndCurrenciesPassedToProvider() throws Exception {
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        FakeProvider provider = new FakeProvider();
        GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_TEST), provider);

        GofastrWallet wallet = new GofastrWallet();
        Object[][] cases = new Object[][] {
            {"US", "USD", 1299L, "12.99", 2},
            {"JP", "JPY", 500L, "500", 0},
            {"KW", "KWD", 1510L, "1.51", 3},
            {"BH", "BHD", 10L, "0.01", 3},
        };
        for (Object[] c : cases) {
            List<JSONObject> out = new ArrayList<>();
            wallet.perform(host, validPayJson((String) c[0], (String) c[1], ((Long) c[2]).longValue()), true, out::add);
            check(provider.lastRequest != null, "provider must receive request");
            check(c[3].equals(provider.lastRequest.decimalAmount),
                "decimalAmount for " + c[1] + " = " + provider.lastRequest.decimalAmount + ", want " + c[3]);
            check(provider.lastRequest.currencyExponent == ((Integer) c[4]).intValue(),
                "exponent for " + c[1] + " mismatch");
            check("Acme Store".equals(provider.lastConfig.merchantName)
                && "example-psp".equals(provider.lastConfig.gateway)
                && WalletPolicy.ENV_TEST.equals(provider.lastConfig.environment),
                "registration-time config mismatch");
            provider.lastPayCallback.accept(WalletPolicy.PaymentReply.cancelled());
            check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")), "expected cancelled");
        }
        wallet.dispose();
    }

    private static void testRuntimeValidationGuardsAndConfigSmuggling() throws Exception {
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        FakeProvider provider = new FakeProvider();
        GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_TEST), provider);
        GofastrWallet wallet = new GofastrWallet();

        // Smuggled registration-time fields or unknown keys
        for (String badKey : Arrays.asList("environment", "merchantName", "gateway", "gatewayParameters", "extra")) {
            JSONObject bad = validPayJson("US", "USD", 100L);
            bad.put(badKey, "injected");
            List<JSONObject> out = new ArrayList<>();
            wallet.perform(host, bad, true, out::add);
            check(out.size() == 1 && "failed".equals(out.get(0).optString("status"))
                && WalletPolicy.ERR_INVALID_REQUEST.equals(out.get(0).optString("message")),
                "smuggled key " + badKey + " must fail");
        }

        // Negative amount, unknown op, invalid currency, invalid country, mismatched line items
        JSONObject negAmount = validPayJson("US", "USD", -100L);
        JSONObject unknownOp = validPayJson("US", "USD", 100L);
        unknownOp.put("operation", "refund");
        JSONObject badCurrencyZZZ = validPayJson("US", "ZZZ", 100L);
        JSONObject badCurrencyXXX = validPayJson("US", "XXX", 100L);
        JSONObject badCountryZZ = validPayJson("ZZ", "USD", 100L);
        JSONObject badSum = validPayJson("US", "USD", 1299L);
        JSONArray items = new JSONArray();
        JSONObject item = new JSONObject();
        item.put("label", "Beans");
        item.put("amountMinor", 1200L);
        items.put(item);
        badSum.put("lineItems", items);

        for (JSONObject bad : Arrays.asList(negAmount, unknownOp, badCurrencyZZZ, badCurrencyXXX, badCountryZZ, badSum)) {
            List<JSONObject> out = new ArrayList<>();
            wallet.perform(host, bad, true, out::add);
            check(out.size() == 1 && "failed".equals(out.get(0).optString("status")),
                "invalid request must fail: " + bad);
        }
        check(provider.payCalls == 0 && provider.canPayCalls == 0, "invalid requests must never invoke provider");
        wallet.dispose();
    }

    private static void testAndroidAcceptsOnlyGooglePay() throws Exception {
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        FakeProvider provider = new FakeProvider();
        GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_TEST), provider);
        GofastrWallet wallet = new GofastrWallet();

        // Pay returning apple-pay -> failed + buffer cleared
        List<JSONObject> out = new ArrayList<>();
        wallet.perform(host, validPayJson("US", "USD", 500L), true, out::add);
        WalletPolicy.PaymentReply appleReply = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_APPLE_PAY, "{\"sig\":\"" + SECRET_TOKEN + "\"}", "visa", SECRET_LAST4
        );
        provider.lastPayCallback.accept(appleReply);
        check(out.size() == 1 && "failed".equals(out.get(0).optString("status"))
            && WalletPolicy.ERR_INVALID_TOKEN.equals(out.get(0).optString("message")),
            "Android must reject apple-pay payment result");
        check(appleReply.isCleared(), "rejected apple-pay reply must be cleared");

        // Can-pay returning apple-pay -> failed
        out.clear();
        wallet.perform(host, validCanPayJson(), true, out::add);
        provider.lastCanPayCallback.accept(WalletPolicy.ReadinessReply.ready(WalletPolicy.PROVIDER_APPLE_PAY));
        check(out.size() == 1 && "failed".equals(out.get(0).optString("status")),
            "Android must reject apple-pay readiness result");

        // Pay returning google-pay -> completed
        out.clear();
        wallet.perform(host, validPayJson("US", "USD", 500L), true, out::add);
        provider.lastPayCallback.accept(WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"ok\":true}", "visa", SECRET_LAST4
        ));
        check(out.size() == 1 && "completed".equals(out.get(0).optString("status")),
            "Android must accept google-pay result");
        wallet.dispose();
    }

    private static void testLifecyclePauseStopOwnerLostDisposeAndActivityCallbacks() throws Exception {
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        FakeProvider provider = new FakeProvider();
        GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_TEST), provider);
        GofastrWallet wallet = new GofastrWallet();

        // A finishing host cancels an in-flight payment.
        List<JSONObject> out = new ArrayList<>();
        wallet.perform(host, validPayJson("US", "USD", 500L), true, "screen-1", out::add);
        activity.finishing = true;
        wallet.onPause();
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && provider.cancelCalls == 1,
            "onPause must cancel in-flight pay when the host is finishing");

        activity.finishing = false;
        out.clear();
        wallet.perform(host, validPayJson("US", "USD", 500L), true, "screen-1", out::add);
        activity.finishing = true;
        wallet.onStop();
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && provider.cancelCalls == 2,
            "onStop must cancel in-flight pay when the host is finishing");
        activity.finishing = false;

        // 3. ownerLost ignores other screen, cancels initiating screen
        out.clear();
        wallet.perform(host, validPayJson("US", "USD", 500L), true, "screen-A", out::add);
        wallet.ownerLost("screen-B");
        check(out.isEmpty() && provider.cancelCalls == 2, "unrelated ownerLost must not cancel");
        wallet.ownerLost("screen-A");
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && provider.cancelCalls == 3,
            "matching ownerLost must cancel");

        // 4. ActivityLifecycleCallbacks: non-finishing pause ignored, finishing pause cancels, finishing stop cancels, destroy disposes
        out.clear();
        wallet.perform(host, validPayJson("US", "USD", 500L), true, "screen-C", out::add);
        activity.finishing = false;
        app.dispatchPaused(activity);
        check(out.isEmpty(), "non-finishing activity callback pause must not cancel");
        activity.finishing = true;
        app.dispatchPaused(activity);
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && provider.cancelCalls == 4,
            "finishing activity callback pause must cancel");

        activity.finishing = false;
        out.clear();
        wallet.perform(host, validPayJson("US", "USD", 500L), true, "screen-D", out::add);
        activity.finishing = true;
        app.dispatchStopped(activity);
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && provider.cancelCalls == 5,
            "finishing activity callback stop must cancel");

        activity.finishing = false;
        out.clear();
        wallet.perform(host, validPayJson("US", "USD", 500L), true, "screen-E", out::add);
        app.dispatchDestroyed(activity);
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")) && provider.cancelCalls == 6,
            "activity destroy callback must dispose and cancel");
        check(app.registeredCount() == 0, "destroy must unregister ActivityLifecycleCallbacks");
    }

    private static void testLateCanPayCallbackAfterTimeoutAndCancel() throws Exception {
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        FakeProvider provider = new FakeProvider();
        GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_TEST), provider);
        GofastrWallet wallet = new GofastrWallet();

        // Late can-pay after timeout
        List<JSONObject> out = new ArrayList<>();
        wallet.perform(host, validCanPayJson(), true, "screen-1", out::add);
        Consumer<WalletPolicy.ReadinessReply> lateCb = provider.lastCanPayCallback;
        host.fireNextDelayed();
        check(out.size() == 1 && "failed".equals(out.get(0).optString("status"))
            && WalletPolicy.ERR_TIMEOUT.equals(out.get(0).optString("message")),
            "can-pay timeout must fail");
        lateCb.accept(WalletPolicy.ReadinessReply.ready(WalletPolicy.PROVIDER_GOOGLE_PAY));
        check(out.size() == 1, "late can-pay callback after timeout must be suppressed");

        // Late can-pay after cancellation
        out.clear();
        wallet.perform(host, validCanPayJson(), true, "screen-1", out::add);
        Consumer<WalletPolicy.ReadinessReply> lateCancelCb = provider.lastCanPayCallback;
        wallet.onPause();
        check(out.size() == 1 && "cancelled".equals(out.get(0).optString("status")),
            "onPause must cancel can-pay");
        lateCancelCb.accept(WalletPolicy.ReadinessReply.ready(WalletPolicy.PROVIDER_GOOGLE_PAY));
        check(out.size() == 1, "late can-pay callback after cancel must be suppressed");
        wallet.dispose();
    }

    private static void testServicesDispatchAndLifecycleFixture() throws Exception {
        Application app = new Application();
        Activity activity = new Activity(app);
        FakeHost host = new FakeHost(activity);
        FakeProvider provider = new FakeProvider();
        GofastrWallet.installProvider(testConfig(WalletPolicy.ENV_TEST), provider);
        GofastrWallet wallet = new GofastrWallet();
        Extensions.install(WalletPolicy.NAME, wallet);

        ServicesFixture services = new ServicesFixture(host);
        JSONObject extReq = new JSONObject();
        JSONObject inner = new JSONObject();
        inner.put("name", WalletPolicy.NAME);
        inner.put("payload", validPayJson("US", "USD", 1299L).toString());
        extReq.put("extension", inner);

        // Backgrounded Services.run -> cancelled, 0 provider calls
        services.foreground = false;
        services.run(extReq, true, "frame-1");
        check("cancelled".equals(services.finished.optString("status")) && provider.payCalls == 0,
            "backgrounded Services.run must cancel pay");

        // Unadmitted (deferred/continuation) Services.run -> cancelled, 0 provider calls
        services.foreground = true;
        services.run(extReq, false, "frame-1");
        check("cancelled".equals(services.finished.optString("status")) && provider.payCalls == 0,
            "unadmitted Services.run must cancel pay");

        // Foreground + admitted -> launches provider; ownerLost(frame-2) ignored; ownerLost(frame-1) cancels
        services.foreground = true;
        services.run(extReq, true, "frame-1");
        check(provider.payCalls == 1 && services.finished == null, "admitted foreground pay must start");
        services.ownerLost("frame-2");
        check(services.finished == null, "other frame ownerLost must not cancel");
        services.ownerLost("frame-1");
        check(services.finished != null && "cancelled".equals(services.finished.optString("status")),
            "initiating frame ownerLost must cancel via Services.ownerLost");

        // The payment UI pauses and can stop the host before returning a result.
        services.foreground = true;
        services.run(extReq, true, "frame-2");
        check(provider.payCalls == 2 && services.finished == null, "second pay must start");
        services.pause();
        app.dispatchPaused(activity);
        check(services.finished == null && provider.cancelCalls == 1, "host pause must keep pay pending");
        services.stopped();
        app.dispatchStopped(activity);
        check(services.finished == null && provider.cancelCalls == 1, "host stop must keep pay pending");
        provider.lastPayCallback.accept(WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"sig\":\"" + SECRET_TOKEN + "\"}", "visa", SECRET_LAST4
        ));
        check(services.finished != null && "completed".equals(services.finished.optString("status"))
            && services.finished.optString("extension").contains(SECRET_TOKEN),
            "provider result must complete pay after host pause and stop");

        // Dispose cleans up
        services.foreground = true;
        services.run(extReq, true, "frame-5");
        services.dispose();
        check(provider.cancelCalls == 2, "Services.dispose must cancel in-flight wallet op");
    }

    private static void expectIllegalArg(Runnable action, String desc) {
        try {
            action.run();
        } catch (IllegalArgumentException expected) {
            return;
        }
        throw new AssertionError("expected IllegalArgumentException for " + desc);
    }

    private static void check(boolean condition, String message) {
        if (!condition) {
            throw new AssertionError(message);
        }
    }
}
