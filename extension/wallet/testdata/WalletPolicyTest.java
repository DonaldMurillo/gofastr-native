package dev.gofastr.nativeui;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;

/**
 * Pure-JVM tests for unmodified {@link WalletPolicy}.
 */
public final class WalletPolicyTest {
    private static final String SECRET_TOKEN = "SECRET_WALLET_PAYMENT_TOKEN_999111";
    private static final String SECRET_LAST4 = "4242";
    private static final String SECRET_GW_PARAM = "SECRET_GATEWAY_MERCHANT_KEY_777";

    private static final class FakeTimer implements WalletPolicy.Timer {
        final List<Runnable> pending = new ArrayList<>();
        int scheduledCount;
        int cancelledCount;

        @Override
        public Runnable schedule(long delayMillis, Runnable action) {
            scheduledCount++;
            boolean[] cancelled = {false};
            Runnable wrapped = () -> {
                if (!cancelled[0]) {
                    action.run();
                }
            };
            pending.add(wrapped);
            return () -> {
                if (!cancelled[0]) {
                    cancelled[0] = true;
                    cancelledCount++;
                }
            };
        }

        void fireNext() {
            check(!pending.isEmpty(), "no timer scheduled");
            pending.remove(0).run();
        }
    }

    private static final class FakeProvider implements WalletPolicy.Provider {
        String env = WalletPolicy.ENV_TEST;
        boolean supported = true;
        boolean throwOnSupported;
        boolean throwOnEnvironment;
        boolean throwOnPay;
        String name = WalletPolicy.PROVIDER_GOOGLE_PAY;
        int canPayCalls;
        int payCalls;
        int cancelCalls;
        WalletPolicy.ProviderConfig lastConfig;
        WalletPolicy.Request lastRequest;
        Consumer<WalletPolicy.ReadinessReply> lastCanPayCallback;
        Consumer<WalletPolicy.PaymentReply> lastPayCallback;

        @Override
        public String environment() {
            if (throwOnEnvironment) {
                throw new RuntimeException("env crash " + SECRET_GW_PARAM);
            }
            return env;
        }

        @Override
        public boolean isSupported() {
            if (throwOnSupported) {
                throw new RuntimeException("support probe error " + SECRET_TOKEN);
            }
            return supported;
        }

        @Override
        public String providerName() {
            return name;
        }

        @Override
        public WalletPolicy.Cancellable canPay(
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
            WalletPolicy.ProviderConfig config,
            WalletPolicy.Request request,
            Consumer<WalletPolicy.PaymentReply> callback
        ) {
            payCalls++;
            lastConfig = config;
            lastRequest = request;
            if (throwOnPay) {
                throw new RuntimeException("provider crash " + SECRET_TOKEN);
            }
            lastPayCallback = callback;
            return () -> cancelCalls++;
        }
    }

    public static void main(String[] args) {
        testDiscoveryNeverPrompts();
        testConfigValidationAndEnvironmentMismatch();
        testISO4217FormattingAndISO3166Countries();
        testCanPayOutcomesAndAndroidOnlyProvider();
        testPayCompletionAndSensitiveZeroing();
        testUserCancellation();
        testMalformedOversizedAndUnallowedTokenRejectionWithoutLeaks();
        testConcurrentRequestRefusal();
        testSingleSettlementAndLateCallbackSuppression();
        testTimeoutTeardownIncludingLateCanPay();
        testPauseOwnerLossAndDisposeTeardown();
        testRequestValidationAndRedaction();
        System.out.println("WalletPolicyTest: all checks passed");
    }

    private static WalletPolicy.ProviderConfig validConfig() {
        Map<String, String> params = new LinkedHashMap<>();
        params.put("gatewayMerchantId", SECRET_GW_PARAM);
        return new WalletPolicy.ProviderConfig(WalletPolicy.ENV_TEST, "Acme Store", "example-psp", params);
    }

    private static WalletPolicy.Request validCanPay() {
        return WalletPolicy.Request.canPay(Arrays.asList("visa", "mastercard"));
    }

    private static WalletPolicy.Request validPay() {
        List<WalletPolicy.LineItem> items = Arrays.asList(
            new WalletPolicy.LineItem("Subtotal", 1500L),
            new WalletPolicy.LineItem("Discount", -200L)
        );
        return new WalletPolicy.Request(
            WalletPolicy.OP_PAY,
            Arrays.asList("visa", "mastercard"),
            "US",
            "USD",
            1300L,
            items,
            0
        );
    }

    private static void testDiscoveryNeverPrompts() {
        WalletPolicy noProvider = new WalletPolicy(validConfig(), null, new FakeTimer());
        check(!noProvider.isAvailable(), "null provider must be unavailable");
        check(noProvider.operations().isEmpty(), "null provider must have no operations");

        FakeProvider provider = new FakeProvider();
        WalletPolicy noConfig = new WalletPolicy(null, provider, new FakeTimer());
        check(!noConfig.isAvailable(), "null config must be unavailable");

        provider.supported = false;
        WalletPolicy unsupported = new WalletPolicy(validConfig(), provider, new FakeTimer());
        check(!unsupported.isAvailable(), "unsupported provider must be unavailable");
        check(unsupported.operations().isEmpty(), "unsupported provider must have no operations");
        check(provider.canPayCalls == 0 && provider.payCalls == 0, "discovery must never invoke canPay or pay");

        provider.supported = true;
        check(unsupported.isAvailable(), "supported provider must be available");
        check(unsupported.operations().equals(Arrays.asList("can-pay", "pay")), "operations mismatch");
        check(provider.canPayCalls == 0 && provider.payCalls == 0, "discovery must never invoke canPay or pay");

        provider.throwOnSupported = true;
        check(!unsupported.isAvailable(), "throwing isSupported must safely report unavailable");
    }

    private static void testConfigValidationAndEnvironmentMismatch() {
        WalletPolicy.ProviderConfig cfg = validConfig();
        assertNoSecrets(cfg.toString());
        check(WalletPolicy.validateConfig(cfg) != null, "valid config must pass");

        // Invalid configs
        Map<String, String> badKeyParams = new LinkedHashMap<>();
        badKeyParams.put("bad key", "v");
        Map<String, String> badValParams = new LinkedHashMap<>();
        badValParams.put("k", "a\nb");
        Map<String, String> emptyValParams = new LinkedHashMap<>();
        emptyValParams.put("k", "");
        WalletPolicy.ProviderConfig[] badConfigs = new WalletPolicy.ProviderConfig[] {
            null,
            new WalletPolicy.ProviderConfig("staging", "Shop", "psp", null),
            new WalletPolicy.ProviderConfig(WalletPolicy.ENV_TEST, "   ", "psp", null),
            new WalletPolicy.ProviderConfig(WalletPolicy.ENV_TEST, "Shop", "bad gateway!", null),
            new WalletPolicy.ProviderConfig(WalletPolicy.ENV_TEST, "Shop", "psp", badKeyParams),
            new WalletPolicy.ProviderConfig(WalletPolicy.ENV_TEST, "Shop", "psp", badValParams),
            new WalletPolicy.ProviderConfig(WalletPolicy.ENV_TEST, "Shop", "psp", emptyValParams),
        };
        for (int i = 0; i < badConfigs.length; i++) {
            check(WalletPolicy.validateConfig(badConfigs[i]) == null, "bad config " + i + " must fail validation");
        }

        // Provider environment mismatch must refuse with failed and 0 provider calls.
        FakeProvider prodProvider = new FakeProvider();
        prodProvider.env = WalletPolicy.ENV_PRODUCTION;
        WalletPolicy testPolicy = new WalletPolicy(validConfig(), prodProvider, new FakeTimer());

        List<WalletPolicy.Outcome> canPayOut = new ArrayList<>();
        testPolicy.perform(validCanPay(), "screen-1", canPayOut::add);
        check(canPayOut.size() == 1 && "failed".equals(canPayOut.get(0).status)
            && WalletPolicy.ERR_ENVIRONMENT_MISMATCH.equals(canPayOut.get(0).message),
            "can-pay must fail on env mismatch");

        List<WalletPolicy.Outcome> payOut = new ArrayList<>();
        testPolicy.perform(validPay(), "screen-1", payOut::add);
        check(payOut.size() == 1 && "failed".equals(payOut.get(0).status)
            && WalletPolicy.ERR_ENVIRONMENT_MISMATCH.equals(payOut.get(0).message),
            "pay must fail on env mismatch");
        check(prodProvider.canPayCalls == 0 && prodProvider.payCalls == 0, "env mismatch must not call provider");

        prodProvider.throwOnEnvironment = true;
        payOut.clear();
        testPolicy.perform(validPay(), "screen-1", payOut::add);
        check(payOut.size() == 1 && "failed".equals(payOut.get(0).status), "throwing environment() must fail");
        assertNoSecrets(payOut.get(0).message);
    }

    private static void testISO4217FormattingAndISO3166Countries() {
        check(WalletPolicy.currencyMinorUnits("JPY") == 0, "JPY exponent must be 0");
        check(WalletPolicy.currencyMinorUnits("KRW") == 0, "KRW exponent must be 0");
        check(WalletPolicy.currencyMinorUnits("USD") == 2, "USD exponent must be 2");
        check(WalletPolicy.currencyMinorUnits("EUR") == 2, "EUR exponent must be 2");
        check(WalletPolicy.currencyMinorUnits("KWD") == 3, "KWD exponent must be 3");
        check(WalletPolicy.currencyMinorUnits("BHD") == 3, "BHD exponent must be 3");
        check(WalletPolicy.currencyMinorUnits("ZZZ") == -1, "ZZZ must be rejected");
        check(WalletPolicy.currencyMinorUnits("XXX") == -1, "XXX must be rejected");
        check(WalletPolicy.currencyMinorUnits("XTS") == -1, "XTS must be rejected");

        check("12.99".equals(WalletPolicy.formatDecimalAmount(1299L, "USD")), "USD format");
        check("0.05".equals(WalletPolicy.formatDecimalAmount(5L, "USD")), "USD leading zero");
        check("-2.00".equals(WalletPolicy.formatDecimalAmount(-200L, "USD")), "USD negative");
        check("500".equals(WalletPolicy.formatDecimalAmount(500L, "JPY")), "JPY format");
        check("0".equals(WalletPolicy.formatDecimalAmount(0L, "JPY")), "JPY zero");
        check("1.500".equals(WalletPolicy.formatDecimalAmount(1500L, "KWD")), "KWD format");
        check("0.005".equals(WalletPolicy.formatDecimalAmount(5L, "BHD")), "BHD leading zeros");
        check("0.050".equals(WalletPolicy.formatDecimalAmount(50L, "BHD")), "BHD 2 digits");
        check("-0.01".equals(WalletPolicy.formatGooglePayPrice(-10L, "KWD")), "Google Pay discount format");

        boolean threwInvalidCurrency = false;
        try {
            WalletPolicy.formatDecimalAmount(100L, "ZZZ");
        } catch (IllegalArgumentException expected) {
            threwInvalidCurrency = true;
        }
        check(threwInvalidCurrency, "formatDecimalAmount must reject ZZZ");

        check(WalletPolicy.isValidCountryCode("US"), "US must be valid");
        check(WalletPolicy.isValidCountryCode("JP"), "JP must be valid");
        check(WalletPolicy.isValidCountryCode("KW"), "KW must be valid");
        check(!WalletPolicy.isValidCountryCode("ZZ"), "ZZ must be invalid");
        check(!WalletPolicy.isValidCountryCode("XX"), "XX must be invalid");
        check(!WalletPolicy.isValidCountryCode("UK"), "UK must be invalid");
    }

    private static void testCanPayOutcomesAndAndroidOnlyProvider() {
        List<WalletPolicy.Outcome> noProvOut = new ArrayList<>();
        new WalletPolicy(validConfig(), null, new FakeTimer()).perform(validCanPay(), "screen-1", noProvOut::add);
        check(noProvOut.size() == 1 && "unsupported".equals(noProvOut.get(0).status), "expected unsupported without provider");

        FakeProvider provider = new FakeProvider();
        FakeTimer timer = new FakeTimer();
        WalletPolicy policy = new WalletPolicy(validConfig(), provider, timer);
        List<WalletPolicy.Outcome> outcomes = new ArrayList<>();
        policy.perform(validCanPay(), "screen-1", outcomes::add);
        check(provider.canPayCalls == 1 && policy.isBusy(), "canPay should be in flight");
        provider.lastCanPayCallback.accept(WalletPolicy.ReadinessReply.ready(WalletPolicy.PROVIDER_GOOGLE_PAY));
        check(outcomes.size() == 1, "expected 1 outcome");
        WalletPolicy.Outcome ready = outcomes.get(0);
        check("completed".equals(ready.status) && Boolean.TRUE.equals(ready.ready)
            && WalletPolicy.PROVIDER_GOOGLE_PAY.equals(ready.provider) && !policy.isBusy(),
            "ready can-pay outcome mismatch: " + ready);
        check(timer.cancelledCount == 1, "timer should be cancelled after completion");

        // Android rejects apple-pay provider in readiness results.
        outcomes.clear();
        policy.perform(validCanPay(), "screen-1", outcomes::add);
        provider.lastCanPayCallback.accept(WalletPolicy.ReadinessReply.ready(WalletPolicy.PROVIDER_APPLE_PAY));
        check(outcomes.size() == 1 && "failed".equals(outcomes.get(0).status), "apple-pay readiness must fail on Android");

        outcomes.clear();
        policy.perform(validCanPay(), "screen-1", outcomes::add);
        provider.lastCanPayCallback.accept(WalletPolicy.ReadinessReply.notReady(WalletPolicy.PROVIDER_APPLE_PAY));
        check(outcomes.size() == 1 && "failed".equals(outcomes.get(0).status), "apple-pay notReady must fail on Android");

        // Not ready -> completed ready=false provider=none
        outcomes.clear();
        policy.perform(validCanPay(), "screen-1", outcomes::add);
        provider.lastCanPayCallback.accept(WalletPolicy.ReadinessReply.notReady(WalletPolicy.PROVIDER_NONE));
        check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).status)
            && Boolean.FALSE.equals(outcomes.get(0).ready)
            && WalletPolicy.PROVIDER_NONE.equals(outcomes.get(0).provider),
            "not-ready outcome mismatch");

        // Unsupported reply -> unsupported
        outcomes.clear();
        policy.perform(validCanPay(), "screen-1", outcomes::add);
        provider.lastCanPayCallback.accept(WalletPolicy.ReadinessReply.unsupported());
        check(outcomes.size() == 1 && "unsupported".equals(outcomes.get(0).status), "unsupported reply mismatch");
    }

    private static void testPayCompletionAndSensitiveZeroing() {
        FakeProvider provider = new FakeProvider();
        FakeTimer timer = new FakeTimer();
        WalletPolicy policy = new WalletPolicy(validConfig(), provider, timer);

        String validToken = "{\"protocolVersion\":\"ECv2\",\"signature\":\"" + SECRET_TOKEN + "\"}";
        WalletPolicy.PaymentReply reply = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, validToken, "visa", SECRET_LAST4
        );
        assertNoSecrets(reply.toString());

        String[] observedToken = {null};
        String[] observedLast4 = {null};
        WalletPolicy.Outcome[] observedOutcome = {null};

        policy.perform(validPay(), "screen-1", outcome -> {
            observedOutcome[0] = outcome;
            observedToken[0] = outcome.readTokenJSON();
            observedLast4[0] = outcome.readLast4();
            assertNoSecrets(outcome.toString());
            assertNoSecrets(outcome.redactedSummary());
        });

        check(provider.lastRequest != null && "13.00".equals(provider.lastRequest.decimalAmount)
            && provider.lastRequest.currencyExponent == 2,
            "validated request must provide decimalAmount and exponent to provider");
        check(provider.lastConfig != null && "Acme Store".equals(provider.lastConfig.merchantName),
            "provider must receive registration-time ProviderConfig");

        provider.lastPayCallback.accept(reply);

        check(observedOutcome[0] != null && "completed".equals(observedOutcome[0].status), "pay should complete");
        check(validToken.equals(observedToken[0]), "token should be delivered to callback");
        check(SECRET_LAST4.equals(observedLast4[0]), "last4 should be delivered to callback");
        check(WalletPolicy.PROVIDER_GOOGLE_PAY.equals(observedOutcome[0].provider), "provider mismatch");
        check("visa".equals(observedOutcome[0].network), "network mismatch");

        check(reply.isCleared(), "PaymentReply sensitive buffers must be zeroed");
        check(observedOutcome[0].isSensitiveCleared(), "Outcome sensitive buffers must be zeroed after delivery");
        check(observedOutcome[0].readTokenJSON().isEmpty() && observedOutcome[0].readLast4().isEmpty(),
            "zeroed outcome must not retain sensitive values");
        check(!policy.isBusy(), "policy must not remain busy after completion");

        // Pay completion without optional last4 (JPY exponent 0)
        WalletPolicy.Request jpyPay = new WalletPolicy.Request(
            WalletPolicy.OP_PAY, Collections.singletonList("mastercard"), "JP", "JPY", 500L, null, 0
        );
        WalletPolicy.PaymentReply noLast4Reply = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, validToken, "mastercard", null
        );
        List<String> statuses = new ArrayList<>();
        policy.perform(jpyPay, "screen-1", o -> {
            statuses.add(o.status);
            check(o.readLast4().isEmpty(), "empty last4 expected");
        });
        check("500".equals(provider.lastRequest.decimalAmount) && provider.lastRequest.currencyExponent == 0,
            "JPY decimalAmount and exponent mismatch");
        provider.lastPayCallback.accept(noLast4Reply);
        check(statuses.equals(Collections.singletonList("completed")), "pay without last4 should complete");
        check(noLast4Reply.isCleared(), "no-last4 reply must be cleared");
    }

    private static void testUserCancellation() {
        FakeProvider provider = new FakeProvider();
        WalletPolicy policy = new WalletPolicy(validConfig(), provider, new FakeTimer());
        List<WalletPolicy.Outcome> outcomes = new ArrayList<>();
        policy.perform(validPay(), "screen-1", outcomes::add);
        provider.lastPayCallback.accept(WalletPolicy.PaymentReply.cancelled());
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).status), "expected cancelled");
        check(WalletPolicy.ERR_CANCELLED.equals(outcomes.get(0).message), "expected fixed cancelled message");
        check(!policy.isBusy(), "policy must clear active task after cancellation");
    }

    private static void testMalformedOversizedAndUnallowedTokenRejectionWithoutLeaks() {
        FakeProvider provider = new FakeProvider();
        WalletPolicy policy = new WalletPolicy(validConfig(), provider, new FakeTimer());

        StringBuilder oversized = new StringBuilder("{\"s\":\"");
        oversized.append(SECRET_TOKEN);
        while (oversized.length() <= WalletPolicy.MAX_TOKEN_JSON_BYTES) {
            oversized.append('x');
        }
        oversized.append("\"}");

        StringBuilder deep = new StringBuilder();
        for (int i = 0; i < 80; i++) {
            deep.append("{\"a\":");
        }
        deep.append("1");
        for (int i = 0; i < 80; i++) {
            deep.append("}");
        }

        WalletPolicy.PaymentReply[] badReplies = new WalletPolicy.PaymentReply[] {
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, "", "visa", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, "not-json-" + SECRET_TOKEN, "visa", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, "[\"" + SECRET_TOKEN + "\"]", "visa", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"a\":\"" + SECRET_TOKEN + "\"}{}", "visa", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"a\":\"" + SECRET_TOKEN + "\",}", "visa", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"a\":\"" + SECRET_TOKEN + "\0\"}", "visa", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, oversized.toString(), "visa", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, deep.toString(), "visa", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"t\":\"" + SECRET_TOKEN + "\"}", "jcb", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"t\":\"" + SECRET_TOKEN + "\"}", "unknown", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"t\":\"" + SECRET_TOKEN + "\"}", "visa", "123"),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"t\":\"" + SECRET_TOKEN + "\"}", "visa", "42ab"),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_NONE, "{\"t\":\"" + SECRET_TOKEN + "\"}", "visa", SECRET_LAST4),
            WalletPolicy.PaymentReply.completed(WalletPolicy.PROVIDER_APPLE_PAY, "{\"t\":\"" + SECRET_TOKEN + "\"}", "visa", SECRET_LAST4),
        };

        for (int i = 0; i < badReplies.length; i++) {
            List<WalletPolicy.Outcome> out = new ArrayList<>();
            policy.perform(validPay(), "screen-1", out::add);
            WalletPolicy.PaymentReply bad = badReplies[i];
            provider.lastPayCallback.accept(bad);
            check(out.size() == 1, "bad case " + i + " must settle once");
            WalletPolicy.Outcome outcome = out.get(0);
            check("failed".equals(outcome.status), "bad case " + i + " must fail");
            check(WalletPolicy.ERR_INVALID_TOKEN.equals(outcome.message), "bad case " + i + " must use fixed message");
            assertNoSecrets(outcome.message);
            assertNoSecrets(outcome.toString());
            check(bad.isCleared(), "bad case " + i + " must clear rejected PaymentReply");
        }

        provider.throwOnPay = true;
        List<WalletPolicy.Outcome> crashOut = new ArrayList<>();
        policy.perform(validPay(), "screen-1", crashOut::add);
        check(crashOut.size() == 1 && "failed".equals(crashOut.get(0).status), "provider throw must fail");
        assertNoSecrets(crashOut.get(0).message);
        check(WalletPolicy.ERR_FAILED.equals(crashOut.get(0).message), "provider throw must use fixed error");
    }

    private static void testConcurrentRequestRefusal() {
        FakeProvider provider = new FakeProvider();
        WalletPolicy policy = new WalletPolicy(validConfig(), provider, new FakeTimer());

        List<WalletPolicy.Outcome> first = new ArrayList<>();
        List<WalletPolicy.Outcome> second = new ArrayList<>();

        policy.perform(validPay(), "screen-1", first::add);
        policy.perform(validCanPay(), "screen-1", second::add);

        check(first.isEmpty(), "first request must stay in flight");
        check(second.size() == 1 && "failed".equals(second.get(0).status)
            && WalletPolicy.ERR_BUSY.equals(second.get(0).message),
            "concurrent request must be refused with ERR_BUSY");
        check(provider.canPayCalls == 0 && provider.payCalls == 1, "concurrent request must not reach provider");

        provider.lastPayCallback.accept(WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"ok\":true}", "visa", null
        ));
        check(first.size() == 1 && "completed".equals(first.get(0).status), "first request should still complete");
    }

    private static void testSingleSettlementAndLateCallbackSuppression() {
        FakeProvider provider = new FakeProvider();
        WalletPolicy policy = new WalletPolicy(validConfig(), provider, new FakeTimer());

        List<WalletPolicy.Outcome> outcomes = new ArrayList<>();
        policy.perform(validPay(), "screen-1", outcomes::add);

        Consumer<WalletPolicy.PaymentReply> cb = provider.lastPayCallback;
        WalletPolicy.PaymentReply first = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"seq\":1}", "visa", "1111"
        );
        WalletPolicy.PaymentReply second = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"seq\":\"" + SECRET_TOKEN + "\"}", "visa", SECRET_LAST4
        );
        cb.accept(first);
        cb.accept(second);

        check(outcomes.size() == 1 && "completed".equals(outcomes.get(0).status), "must settle exactly once");
        check(first.isCleared() && second.isCleared(), "both first and suppressed late reply must be cleared");
    }

    private static void testTimeoutTeardownIncludingLateCanPay() {
        FakeProvider provider = new FakeProvider();
        FakeTimer timer = new FakeTimer();
        WalletPolicy policy = new WalletPolicy(validConfig(), provider, timer);

        // Pay timeout + late pay callback
        List<WalletPolicy.Outcome> outcomes = new ArrayList<>();
        policy.perform(validPay(), "screen-1", outcomes::add);
        Consumer<WalletPolicy.PaymentReply> lateCb = provider.lastPayCallback;

        timer.fireNext();
        check(outcomes.size() == 1 && "failed".equals(outcomes.get(0).status)
            && WalletPolicy.ERR_TIMEOUT.equals(outcomes.get(0).message),
            "timeout must settle as failed with ERR_TIMEOUT");
        check(provider.cancelCalls == 1, "timeout must invoke provider cancel");

        WalletPolicy.PaymentReply late = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"late\":\"" + SECRET_TOKEN + "\"}", "visa", SECRET_LAST4
        );
        lateCb.accept(late);
        check(outcomes.size() == 1, "late pay callback after timeout must be suppressed");
        check(late.isCleared(), "late pay callback sensitive buffer must be cleared");

        // CanPay timeout + late can-pay callback
        List<WalletPolicy.Outcome> canPayOut = new ArrayList<>();
        policy.perform(validCanPay(), "screen-1", canPayOut::add);
        Consumer<WalletPolicy.ReadinessReply> lateCanPayCb = provider.lastCanPayCallback;
        timer.fireNext();
        check(canPayOut.size() == 1 && "failed".equals(canPayOut.get(0).status)
            && WalletPolicy.ERR_TIMEOUT.equals(canPayOut.get(0).message),
            "can-pay timeout must settle with ERR_TIMEOUT");
        check(provider.cancelCalls == 2, "can-pay timeout must invoke provider cancel");
        lateCanPayCb.accept(WalletPolicy.ReadinessReply.ready(WalletPolicy.PROVIDER_GOOGLE_PAY));
        check(canPayOut.size() == 1, "late can-pay callback after timeout must be suppressed");
    }

    private static void testPauseOwnerLossAndDisposeTeardown() {
        FakeProvider provider = new FakeProvider();
        FakeTimer timer = new FakeTimer();
        WalletPolicy policy = new WalletPolicy(validConfig(), provider, timer);

        // The provider's payment activity can pause the host before returning a result.
        List<WalletPolicy.Outcome> pauseOut = new ArrayList<>();
        policy.perform(validPay(), "owner-A", pauseOut::add);
        policy.pause();
        check(pauseOut.isEmpty() && policy.isBusy(), "pause must keep in-flight pay pending");
        check(provider.cancelCalls == 0 && timer.cancelledCount == 0, "pause must keep provider and timeout active");
        WalletPolicy.PaymentReply pauseReply = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"ok\":true}", "visa", "1234"
        );
        provider.lastPayCallback.accept(pauseReply);
        check(pauseOut.size() == 1 && "completed".equals(pauseOut.get(0).status) && pauseReply.isCleared(),
            "payment must complete after pause and clear the reply");

        // 1b. Pause teardown (can-pay + late readiness callback)
        List<WalletPolicy.Outcome> pauseCanPayOut = new ArrayList<>();
        policy.perform(validCanPay(), "owner-A", pauseCanPayOut::add);
        Consumer<WalletPolicy.ReadinessReply> lateCanPayPause = provider.lastCanPayCallback;
        policy.pause();
        check(pauseCanPayOut.size() == 1 && "cancelled".equals(pauseCanPayOut.get(0).status), "pause must cancel in-flight can-pay");
        lateCanPayPause.accept(WalletPolicy.ReadinessReply.ready(WalletPolicy.PROVIDER_GOOGLE_PAY));
        check(pauseCanPayOut.size() == 1, "late can-pay after pause must be suppressed");

        // 2. Owner-loss teardown (unrelated owner ignored, matching owner cancels)
        List<WalletPolicy.Outcome> ownerOut = new ArrayList<>();
        policy.perform(validPay(), "owner-A", ownerOut::add);
        Consumer<WalletPolicy.PaymentReply> lateAfterOwner = provider.lastPayCallback;
        policy.ownerLost("owner-B");
        check(ownerOut.isEmpty() && policy.isBusy(), "unrelated ownerLost must not cancel request");
        policy.ownerLost("owner-A");
        check(ownerOut.size() == 1 && "cancelled".equals(ownerOut.get(0).status), "matching ownerLost must cancel");
        check(provider.cancelCalls == 2, "ownerLost must invoke provider cancel");
        WalletPolicy.PaymentReply lateOwnerReply = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"late\":true}", "visa", "1234"
        );
        lateAfterOwner.accept(lateOwnerReply);
        check(ownerOut.size() == 1 && lateOwnerReply.isCleared(), "late callback after ownerLost must be suppressed");

        // 3. Dispose teardown
        List<WalletPolicy.Outcome> disposeOut = new ArrayList<>();
        policy.perform(validPay(), "owner-A", disposeOut::add);
        Consumer<WalletPolicy.PaymentReply> lateAfterDispose = provider.lastPayCallback;
        policy.dispose();
        check(disposeOut.size() == 1 && "cancelled".equals(disposeOut.get(0).status), "dispose must cancel in-flight request");
        check(provider.cancelCalls == 3 && policy.isDisposed() && !policy.isAvailable(), "dispose must mark disposed and unavailable");
        WalletPolicy.PaymentReply lateDisposeReply = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"late\":true}", "visa", "1234"
        );
        lateAfterDispose.accept(lateDisposeReply);
        check(disposeOut.size() == 1 && lateDisposeReply.isCleared(), "late callback after dispose must be suppressed");

        // Future requests after dispose must fail cleanly without reaching provider
        int beforeCalls = provider.payCalls;
        List<WalletPolicy.Outcome> afterDispose = new ArrayList<>();
        policy.perform(validPay(), "owner-A", afterDispose::add);
        check(afterDispose.size() == 1 && "failed".equals(afterDispose.get(0).status), "request after dispose must fail");
        check(provider.payCalls == beforeCalls, "disposed policy must not invoke provider");
    }

    private static void testRequestValidationAndRedaction() {
        WalletPolicy.Request req = validPay();
        assertNoSecrets(req.toString());

        WalletPolicy.Request normalized = WalletPolicy.validateRequest(req);
        check(normalized != null && normalized.timeoutMillis == WalletPolicy.DEFAULT_TIMEOUT_MILLIS
            && "13.00".equals(normalized.decimalAmount) && normalized.currencyExponent == 2,
            "default timeout and decimalAmount normalization mismatch");
        WalletPolicy.Request exact = WalletPolicy.validateRequest(new WalletPolicy.Request(
            WalletPolicy.OP_PAY, Collections.singletonList("visa"), "KW", "KWD", 1500L,
            Arrays.asList(new WalletPolicy.LineItem("Item", 1510L), new WalletPolicy.LineItem("Discount", -10L)), 0
        ));
        check(exact != null && "1.50".equals(exact.decimalAmount) && exact.currencyExponent == 3,
            "Google Pay must accept exact KWD totals and line items");

        FakeProvider provider = new FakeProvider();
        WalletPolicy policy = new WalletPolicy(validConfig(), provider, new FakeTimer());
        WalletPolicy.Request[] badReqs = new WalletPolicy.Request[] {
            null,
            new WalletPolicy.Request("refund", Collections.singletonList("visa"), "", "", 0L, null, 0),
            new WalletPolicy.Request("authorize", Collections.singletonList("visa"), "US", "USD", 100L, null, 0),
            WalletPolicy.Request.canPay(Arrays.asList("visa", "visa")),
            new WalletPolicy.Request(WalletPolicy.OP_CAN_PAY, Collections.singletonList("visa"), "US", "", 0L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "us", "USD", 100L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "ZZ", "USD", 100L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "US", "us", 100L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "US", "ZZZ", 100L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "US", "XXX", 100L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "CW", "ANG", 100L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "BG", "BGN", 100L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "KW", "KWD", 1501L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "KW", "KWD", 1500L,
                Arrays.asList(new WalletPolicy.LineItem("Item", 1501L), new WalletPolicy.LineItem("Discount", -1L)), 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "US", "USD", 0L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "US", "USD", -100L, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "US", "USD", WalletPolicy.MAX_AMOUNT_MINOR + 1, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "US", "USD", 1000L,
                Collections.singletonList(new WalletPolicy.LineItem("Item", 900L)), 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, Collections.singletonList("visa"), "US", "USD", 100L, null, WalletPolicy.MAX_TIMEOUT_MILLIS + 1),
        };
        for (int i = 0; i < badReqs.length; i++) {
            List<WalletPolicy.Outcome> out = new ArrayList<>();
            policy.perform(badReqs[i], "screen-1", out::add);
            check(out.size() == 1 && "failed".equals(out.get(0).status)
                && WalletPolicy.ERR_INVALID_REQUEST.equals(out.get(0).message),
                "bad request " + i + " should fail with ERR_INVALID_REQUEST");
        }
        check(provider.canPayCalls == 0 && provider.payCalls == 0, "invalid requests must never reach provider");
    }

    private static void assertNoSecrets(String text) {
        if (text == null) {
            return;
        }
        check(!text.contains(SECRET_TOKEN), "secret token leaked in: " + text);
        check(!text.contains(SECRET_LAST4), "secret last4 leaked in: " + text);
        check(!text.contains(SECRET_GW_PARAM), "gateway param leaked in: " + text);
    }

    private static void check(boolean condition, String message) {
        if (!condition) {
            throw new AssertionError(message);
        }
    }
}
