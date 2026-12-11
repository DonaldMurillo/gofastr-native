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
        boolean supported = true;
        boolean throwOnSupported;
        boolean throwOnPay;
        String name = WalletPolicy.PROVIDER_GOOGLE_PAY;
        int canPayCalls;
        int payCalls;
        int cancelCalls;
        Consumer<WalletPolicy.ReadinessReply> lastCanPayCallback;
        Consumer<WalletPolicy.PaymentReply> lastPayCallback;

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
        public WalletPolicy.Cancellable canPay(WalletPolicy.Request request, Consumer<WalletPolicy.ReadinessReply> callback) {
            canPayCalls++;
            lastCanPayCallback = callback;
            return () -> cancelCalls++;
        }

        @Override
        public WalletPolicy.Cancellable pay(WalletPolicy.Request request, Consumer<WalletPolicy.PaymentReply> callback) {
            payCalls++;
            if (throwOnPay) {
                throw new RuntimeException("provider crash " + SECRET_TOKEN);
            }
            lastPayCallback = callback;
            return () -> cancelCalls++;
        }
    }

    public static void main(String[] args) {
        testDiscoveryNeverPrompts();
        testCanPayOutcomes();
        testPayCompletionAndSensitiveZeroing();
        testUserCancellation();
        testMalformedOversizedAndUnallowedTokenRejectionWithoutLeaks();
        testConcurrentRequestRefusal();
        testSingleSettlementAndLateCallbackSuppression();
        testTimeoutTeardown();
        testPauseOwnerLossAndDisposeTeardown();
        testRequestValidationAndRedaction();
        System.out.println("WalletPolicyTest: all checks passed");
    }

    private static WalletPolicy.Request validCanPay() {
        return WalletPolicy.Request.canPay(WalletPolicy.ENV_TEST, Arrays.asList("visa", "mastercard"));
    }

    private static WalletPolicy.Request validPay() {
        Map<String, String> params = new LinkedHashMap<>();
        params.put("gatewayMerchantId", SECRET_GW_PARAM);
        List<WalletPolicy.LineItem> items = Arrays.asList(
            new WalletPolicy.LineItem("Subtotal", 1500L),
            new WalletPolicy.LineItem("Discount", -200L)
        );
        return new WalletPolicy.Request(
            WalletPolicy.OP_PAY,
            WalletPolicy.ENV_TEST,
            Arrays.asList("visa", "mastercard"),
            "Acme Store",
            "US",
            "USD",
            1300L,
            "example-psp",
            params,
            items,
            0
        );
    }

    private static void testDiscoveryNeverPrompts() {
        WalletPolicy noProvider = new WalletPolicy(null, new FakeTimer());
        check(!noProvider.isAvailable(), "null provider must be unavailable");
        check(noProvider.operations().isEmpty(), "null provider must have no operations");

        FakeProvider provider = new FakeProvider();
        provider.supported = false;
        WalletPolicy unsupported = new WalletPolicy(provider, new FakeTimer());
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

    private static void testCanPayOutcomes() {
        // No provider -> unsupported
        List<WalletPolicy.Outcome> noProvOut = new ArrayList<>();
        new WalletPolicy(null, new FakeTimer()).perform(validCanPay(), "screen-1", noProvOut::add);
        check(noProvOut.size() == 1 && "unsupported".equals(noProvOut.get(0).status), "expected unsupported without provider");

        // Ready -> completed ready=true
        FakeProvider provider = new FakeProvider();
        FakeTimer timer = new FakeTimer();
        WalletPolicy policy = new WalletPolicy(provider, timer);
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
        WalletPolicy policy = new WalletPolicy(provider, timer);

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

        provider.lastPayCallback.accept(reply);

        check(observedOutcome[0] != null && "completed".equals(observedOutcome[0].status), "pay should complete");
        check(validToken.equals(observedToken[0]), "token should be delivered to callback");
        check(SECRET_LAST4.equals(observedLast4[0]), "last4 should be delivered to callback");
        check(WalletPolicy.PROVIDER_GOOGLE_PAY.equals(observedOutcome[0].provider), "provider mismatch");
        check("visa".equals(observedOutcome[0].network), "network mismatch");

        // Both provider reply and outcome sensitive buffers must be zeroed once settled.
        check(reply.isCleared(), "PaymentReply sensitive buffers must be zeroed");
        check(observedOutcome[0].isSensitiveCleared(), "Outcome sensitive buffers must be zeroed after delivery");
        check(observedOutcome[0].readTokenJSON().isEmpty() && observedOutcome[0].readLast4().isEmpty(),
            "zeroed outcome must not retain sensitive values");
        check(!policy.isBusy(), "policy must not remain busy after completion");

        // Pay completion without optional last4
        WalletPolicy.PaymentReply noLast4Reply = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, validToken, "mastercard", null
        );
        List<String> statuses = new ArrayList<>();
        policy.perform(validPay(), "screen-1", o -> {
            statuses.add(o.status);
            check(o.readLast4().isEmpty(), "empty last4 expected");
        });
        provider.lastPayCallback.accept(noLast4Reply);
        check(statuses.equals(Collections.singletonList("completed")), "pay without last4 should complete");
        check(noLast4Reply.isCleared(), "no-last4 reply must be cleared");
    }

    private static void testUserCancellation() {
        FakeProvider provider = new FakeProvider();
        WalletPolicy policy = new WalletPolicy(provider, new FakeTimer());
        List<WalletPolicy.Outcome> outcomes = new ArrayList<>();
        policy.perform(validPay(), "screen-1", outcomes::add);
        provider.lastPayCallback.accept(WalletPolicy.PaymentReply.cancelled());
        check(outcomes.size() == 1 && "cancelled".equals(outcomes.get(0).status), "expected cancelled");
        check(WalletPolicy.ERR_CANCELLED.equals(outcomes.get(0).message), "expected fixed cancelled message");
        check(!policy.isBusy(), "policy must clear active task after cancellation");
    }

    private static void testMalformedOversizedAndUnallowedTokenRejectionWithoutLeaks() {
        FakeProvider provider = new FakeProvider();
        WalletPolicy policy = new WalletPolicy(provider, new FakeTimer());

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

        // Provider exception must never leak exception message
        provider.throwOnPay = true;
        List<WalletPolicy.Outcome> crashOut = new ArrayList<>();
        policy.perform(validPay(), "screen-1", crashOut::add);
        check(crashOut.size() == 1 && "failed".equals(crashOut.get(0).status), "provider throw must fail");
        assertNoSecrets(crashOut.get(0).message);
        check(WalletPolicy.ERR_FAILED.equals(crashOut.get(0).message), "provider throw must use fixed error");
    }

    private static void testConcurrentRequestRefusal() {
        FakeProvider provider = new FakeProvider();
        WalletPolicy policy = new WalletPolicy(provider, new FakeTimer());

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
        WalletPolicy policy = new WalletPolicy(provider, new FakeTimer());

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

    private static void testTimeoutTeardown() {
        FakeProvider provider = new FakeProvider();
        FakeTimer timer = new FakeTimer();
        WalletPolicy policy = new WalletPolicy(provider, timer);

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
        check(outcomes.size() == 1, "late callback after timeout must be suppressed");
        check(late.isCleared(), "late callback sensitive buffer must be cleared");
    }

    private static void testPauseOwnerLossAndDisposeTeardown() {
        // 1. Pause teardown
        FakeProvider provider = new FakeProvider();
        FakeTimer timer = new FakeTimer();
        WalletPolicy policy = new WalletPolicy(provider, timer);
        List<WalletPolicy.Outcome> pauseOut = new ArrayList<>();
        policy.perform(validPay(), "owner-A", pauseOut::add);
        Consumer<WalletPolicy.PaymentReply> lateAfterPause = provider.lastPayCallback;
        policy.pause();
        check(pauseOut.size() == 1 && "cancelled".equals(pauseOut.get(0).status), "pause must cancel in-flight pay");
        check(provider.cancelCalls == 1 && timer.cancelledCount == 1, "pause must cancel provider and timer");
        WalletPolicy.PaymentReply latePauseReply = WalletPolicy.PaymentReply.completed(
            WalletPolicy.PROVIDER_GOOGLE_PAY, "{\"late\":true}", "visa", "1234"
        );
        lateAfterPause.accept(latePauseReply);
        check(pauseOut.size() == 1 && latePauseReply.isCleared(), "late callback after pause must be suppressed and cleared");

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
        check(normalized != null && normalized.timeoutMillis == WalletPolicy.DEFAULT_TIMEOUT_MILLIS,
            "default timeout should normalize to 60000");

        // Reject invalid requests via perform
        FakeProvider provider = new FakeProvider();
        WalletPolicy policy = new WalletPolicy(provider, new FakeTimer());
        WalletPolicy.Request[] badReqs = new WalletPolicy.Request[] {
            null,
            new WalletPolicy.Request("refund", WalletPolicy.ENV_TEST, Collections.singletonList("visa"), "", "", "", 0L, "", null, null, 0),
            WalletPolicy.Request.canPay("staging", Collections.singletonList("visa")),
            WalletPolicy.Request.canPay(WalletPolicy.ENV_TEST, Arrays.asList("visa", "visa")),
            new WalletPolicy.Request(WalletPolicy.OP_CAN_PAY, WalletPolicy.ENV_TEST, Collections.singletonList("visa"), "Shop", "", "", 0L, "", null, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, WalletPolicy.ENV_TEST, Collections.singletonList("visa"), "Shop", "us", "USD", 100L, "psp", null, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, WalletPolicy.ENV_TEST, Collections.singletonList("visa"), "Shop", "US", "us", 100L, "psp", null, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, WalletPolicy.ENV_TEST, Collections.singletonList("visa"), "Shop", "US", "USD", 0L, "psp", null, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, WalletPolicy.ENV_TEST, Collections.singletonList("visa"), "Shop", "US", "USD", WalletPolicy.MAX_AMOUNT_MINOR + 1, "psp", null, null, 0),
            new WalletPolicy.Request(WalletPolicy.OP_PAY, WalletPolicy.ENV_TEST, Collections.singletonList("visa"), "Shop", "US", "USD", 100L, "psp", null, null, WalletPolicy.MAX_TIMEOUT_MILLIS + 1),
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
