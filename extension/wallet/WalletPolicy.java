package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;

/**
 * Pure-Java wallet payment coordinator and validation policy for
 * {@code gofastr.wallet/v1}.
 *
 * <p>Owns request validation, readiness filtering, payment token/last4/network
 * validation, sensitive-buffer zeroing and redaction, concurrency refusal,
 * single-settlement enforcement, and lifecycle cancellation/teardown without
 * depending on Android framework types or third-party SDKs.
 *
 * <p>All methods must be called on the host main thread. Completing a wallet
 * payment sheet returns an opaque payment token for the application's own
 * backend or PSP to authorize and capture; it does not settle funds.
 */
final class WalletPolicy {
    static final String NAME = "gofastr.wallet/v1";
    static final String OP_CAN_PAY = "can-pay";
    static final String OP_PAY = "pay";

    static final String ENV_TEST = "test";
    static final String ENV_PRODUCTION = "production";

    static final String PROVIDER_GOOGLE_PAY = "google-pay";
    static final String PROVIDER_APPLE_PAY = "apple-pay";
    static final String PROVIDER_NONE = "none";

    static final long MAX_AMOUNT_MINOR = 999_999_999_99L;
    static final int MAX_MERCHANT_NAME_BYTES = 128;
    static final int MAX_NETWORKS = 6;
    static final int MAX_LINE_ITEMS = 16;
    static final int MAX_LINE_ITEM_LABEL_BYTES = 96;
    static final int MAX_GATEWAY_BYTES = 64;
    static final int MAX_GATEWAY_PARAMS = 8;
    static final int MAX_GATEWAY_PARAM_KEY_BYTES = 64;
    static final int MAX_GATEWAY_PARAM_VALUE_BYTES = 256;

    static final int MIN_TIMEOUT_MILLIS = 1;
    static final int DEFAULT_TIMEOUT_MILLIS = 60_000;
    static final int MAX_TIMEOUT_MILLIS = 120_000;
    static final int CAN_PAY_TIMEOUT_MILLIS = 15_000;

    static final int MAX_TOKEN_JSON_BYTES = 32768;
    private static final int MAX_JSON_DEPTH = 64;

    // Fixed non-sensitive messages: never echo token JSON, card digits, or gateway secrets.
    static final String ERR_INVALID_REQUEST = "The wallet request is invalid.";
    static final String ERR_UNAVAILABLE = "Google Pay is unavailable on this device.";
    static final String ERR_BUSY = "Another wallet payment request is already in progress.";
    static final String ERR_CANCELLED = "Wallet payment cancelled.";
    static final String ERR_TIMEOUT = "Wallet payment timed out.";
    static final String ERR_INVALID_TOKEN = "The wallet provider returned an invalid payment token.";
    static final String ERR_FAILED = "Wallet payment failed.";

    private static final Set<String> ALLOWED_NETWORKS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "visa", "mastercard", "amex", "discover", "jcb", "interac"
    )));

    /** Handle returned by a provider to cancel an in-flight readiness check or payment sheet. */
    @FunctionalInterface
    public interface Cancellable {
        void cancel();
    }

    /** Main-thread timer abstraction for request deadlines. */
    @FunctionalInterface
    interface Timer {
        Runnable schedule(long delayMillis, Runnable action);
    }

    /** Pure-Java wallet provider seam adapted from Android Google Pay in GofastrWallet. */
    interface Provider {
        /** Synchronous, no-UI capability check. Never displays prompts or payment sheets. */
        boolean isSupported();

        /** Provider token reported on readiness/completion (e.g., "google-pay"). */
        String providerName();

        /** No-UI readiness check. Must not present UI or prompts. */
        Cancellable canPay(Request request, Consumer<ReadinessReply> callback);

        /** Explicit foreground payment sheet request. */
        Cancellable pay(Request request, Consumer<PaymentReply> callback);
    }

    /** One display line item on a wallet payment sheet. */
    public static final class LineItem {
        public final String label;
        public final long amountMinor;

        public LineItem(String label, long amountMinor) {
            this.label = label;
            this.amountMinor = amountMinor;
        }
    }

    /** Validated immutable wallet request. */
    public static final class Request {
        public final String operation;
        public final String environment;
        public final List<String> networks;
        public final String merchantName;
        public final String countryCode;
        public final String currencyCode;
        public final long amountMinor;
        public final String gateway;
        public final Map<String, String> gatewayParameters;
        public final List<LineItem> lineItems;
        public final int timeoutMillis;

        public Request(
            String operation,
            String environment,
            List<String> networks,
            String merchantName,
            String countryCode,
            String currencyCode,
            long amountMinor,
            String gateway,
            Map<String, String> gatewayParameters,
            List<LineItem> lineItems,
            int timeoutMillis
        ) {
            this.operation = operation;
            this.environment = environment;
            this.networks = networks == null ? Collections.emptyList() : Collections.unmodifiableList(new ArrayList<>(networks));
            this.merchantName = merchantName == null ? "" : merchantName;
            this.countryCode = countryCode == null ? "" : countryCode;
            this.currencyCode = currencyCode == null ? "" : currencyCode;
            this.amountMinor = amountMinor;
            this.gateway = gateway == null ? "" : gateway;
            this.gatewayParameters = gatewayParameters == null
                ? Collections.emptyMap()
                : Collections.unmodifiableMap(new LinkedHashMap<>(gatewayParameters));
            this.lineItems = lineItems == null
                ? Collections.emptyList()
                : Collections.unmodifiableList(new ArrayList<>(lineItems));
            this.timeoutMillis = timeoutMillis;
        }

        public static Request canPay(String environment, List<String> networks) {
            return new Request(OP_CAN_PAY, environment, networks, "", "", "", 0L, "", null, null, 0);
        }

        @Override
        public String toString() {
            return "WalletPolicy.Request{operation=" + operation
                + ", environment=" + environment
                + ", networks=" + networks
                + ", amountMinor=" + amountMinor
                + ", currencyCode=" + currencyCode
                + ", countryCode=" + countryCode
                + ", gateway=" + gateway
                + ", gatewayParametersCount=" + gatewayParameters.size()
                + "}";
        }
    }

    /** Provider response to a no-UI can-pay check. */
    public static final class ReadinessReply {
        public enum Status { READY, NOT_READY, UNSUPPORTED, FAILED }

        public final Status status;
        public final String provider;

        private ReadinessReply(Status status, String provider) {
            this.status = status;
            this.provider = provider == null ? "" : provider;
        }

        public static ReadinessReply ready(String provider) {
            return new ReadinessReply(Status.READY, provider);
        }

        public static ReadinessReply notReady(String provider) {
            return new ReadinessReply(Status.NOT_READY, provider);
        }

        public static ReadinessReply unsupported() {
            return new ReadinessReply(Status.UNSUPPORTED, PROVIDER_NONE);
        }

        public static ReadinessReply failed() {
            return new ReadinessReply(Status.FAILED, "");
        }
    }

    /**
     * Provider response to a payment sheet request. Sensitive token and card
     * digit buffers are held as {@code char[]} so they can be zeroed once
     * validated, rejected, or delivered.
     */
    public static final class PaymentReply {
        public enum Status { COMPLETED, CANCELLED, UNSUPPORTED, FAILED }

        public final Status status;
        public final String provider;
        private char[] tokenJSON;
        public final String network;
        private char[] last4;

        private PaymentReply(Status status, String provider, String tokenJSON, String network, String last4) {
            this.status = status;
            this.provider = provider == null ? "" : provider;
            this.tokenJSON = tokenJSON == null ? null : tokenJSON.toCharArray();
            this.network = network == null ? "" : network;
            this.last4 = last4 == null ? null : last4.toCharArray();
        }

        public static PaymentReply completed(String provider, String tokenJSON, String network, String last4) {
            return new PaymentReply(Status.COMPLETED, provider, tokenJSON, network, last4);
        }

        public static PaymentReply cancelled() {
            return new PaymentReply(Status.CANCELLED, "", null, "", null);
        }

        public static PaymentReply unsupported() {
            return new PaymentReply(Status.UNSUPPORTED, "", null, "", null);
        }

        public static PaymentReply failed() {
            return new PaymentReply(Status.FAILED, "", null, "", null);
        }

        String readTokenJSON() {
            return tokenJSON == null ? "" : new String(tokenJSON);
        }

        String readLast4() {
            return last4 == null ? "" : new String(last4);
        }

        boolean isCleared() {
            return tokenJSON == null && last4 == null;
        }

        /** Zeroes sensitive token and card digit buffers in place. */
        public void clear() {
            zero(tokenJSON);
            tokenJSON = null;
            zero(last4);
            last4 = null;
        }

        @Override
        public String toString() {
            return "WalletPolicy.PaymentReply{status=" + status
                + ", provider=" + provider
                + ", network=" + network
                + ", token=" + (tokenJSON != null && tokenJSON.length > 0 ? "[REDACTED]" : "")
                + ", last4=" + (last4 != null && last4.length > 0 ? "****" : "")
                + "}";
        }
    }

    /** Settled outcome handed to the Android renderer adapter. */
    static final class Outcome {
        final String status;
        final String message;
        final String operation;
        final Boolean ready;
        final String provider;
        private char[] tokenJSON;
        final String network;
        private char[] last4;

        private Outcome(
            String status,
            String message,
            String operation,
            Boolean ready,
            String provider,
            String tokenJSON,
            String network,
            String last4
        ) {
            this.status = status;
            this.message = message == null ? "" : message;
            this.operation = operation == null ? "" : operation;
            this.ready = ready;
            this.provider = provider == null ? "" : provider;
            this.tokenJSON = tokenJSON == null ? null : tokenJSON.toCharArray();
            this.network = network == null ? "" : network;
            this.last4 = last4 == null ? null : last4.toCharArray();
        }

        static Outcome canPayCompleted(boolean ready, String provider) {
            return new Outcome("completed", "", OP_CAN_PAY, Boolean.valueOf(ready), provider, null, "", null);
        }

        static Outcome payCompleted(String provider, String tokenJSON, String network, String last4) {
            return new Outcome("completed", "", OP_PAY, null, provider, tokenJSON, network, last4);
        }

        static Outcome cancelled(String message) {
            return new Outcome("cancelled", message, "", null, "", null, "", null);
        }

        static Outcome unsupported(String message) {
            return new Outcome("unsupported", message, "", null, "", null, "", null);
        }

        static Outcome failed(String message) {
            return new Outcome("failed", message, "", null, "", null, "", null);
        }

        String readTokenJSON() {
            return tokenJSON == null ? "" : new String(tokenJSON);
        }

        String readLast4() {
            return last4 == null ? "" : new String(last4);
        }

        boolean isSensitiveCleared() {
            return tokenJSON == null && last4 == null;
        }

        /** Zeroes sensitive token and card digit buffers in place. */
        void clearSensitive() {
            zero(tokenJSON);
            tokenJSON = null;
            zero(last4);
            last4 = null;
        }

        String redactedSummary() {
            return "WalletPolicy.Outcome{status=" + status
                + ", operation=" + operation
                + ", ready=" + ready
                + ", provider=" + provider
                + ", network=" + network
                + ", token=" + (tokenJSON != null && tokenJSON.length > 0 ? "[REDACTED]" : "")
                + ", last4=" + (last4 != null && last4.length > 0 ? "****" : "")
                + ", message=" + message
                + "}";
        }

        @Override
        public String toString() {
            return redactedSummary();
        }
    }

    private final class InFlight {
        final Request request;
        final Object owner;
        final Consumer<Outcome> deliver;
        boolean settled;
        Cancellable providerCancel;
        Runnable timerCancel;

        InFlight(Request request, Object owner, Consumer<Outcome> deliver) {
            this.request = request;
            this.owner = owner;
            this.deliver = deliver;
        }
    }

    private final Provider provider;
    private final Timer timer;
    private InFlight active;
    private boolean disposed;

    WalletPolicy(Provider provider, Timer timer) {
        this.provider = provider;
        this.timer = timer;
    }

    /**
     * Reports whether the wallet provider is installed and supported. Never
     * launches UI or prompts.
     */
    boolean isAvailable() {
        if (disposed || provider == null) {
            return false;
        }
        try {
            return provider.isSupported();
        } catch (Throwable ignored) {
            return false;
        }
    }

    /** Lists supported operations when available, or empty when unavailable. */
    List<String> operations() {
        if (!isAvailable()) {
            return Collections.emptyList();
        }
        return Collections.unmodifiableList(Arrays.asList(OP_CAN_PAY, OP_PAY));
    }

    boolean isBusy() {
        return active != null;
    }

    boolean isDisposed() {
        return disposed;
    }

    /**
     * Validates and starts one wallet operation. Guarantees single settlement,
     * concurrency refusal, fixed non-sensitive error messages, and sensitive
     * buffer zeroing.
     */
    void perform(Request rawRequest, Object owner, Consumer<Outcome> callback) {
        if (callback == null) {
            return;
        }
        if (disposed) {
            callback.accept(Outcome.failed(ERR_FAILED));
            return;
        }
        if (!isAvailable()) {
            callback.accept(Outcome.unsupported(ERR_UNAVAILABLE));
            return;
        }
        Request request = validateRequest(rawRequest);
        if (request == null) {
            callback.accept(Outcome.failed(ERR_INVALID_REQUEST));
            return;
        }
        if (active != null) {
            callback.accept(Outcome.failed(ERR_BUSY));
            return;
        }

        InFlight task = new InFlight(request, owner, callback);
        active = task;

        if (timer != null) {
            long deadlineMillis = OP_PAY.equals(request.operation) ? request.timeoutMillis : CAN_PAY_TIMEOUT_MILLIS;
            try {
                task.timerCancel = timer.schedule(deadlineMillis, () -> cancelTask(task, Outcome.failed(ERR_TIMEOUT)));
            } catch (Throwable ignored) {
                cancelTask(task, Outcome.failed(ERR_FAILED));
                return;
            }
        }

        try {
            Cancellable handle;
            if (OP_CAN_PAY.equals(request.operation)) {
                handle = provider.canPay(request, reply -> onReadinessReply(task, reply));
            } else {
                handle = provider.pay(request, reply -> onPaymentReply(task, reply));
            }
            if (!task.settled && active == task) {
                task.providerCancel = handle;
            }
        } catch (Throwable ignored) {
            cancelTask(task, Outcome.failed(ERR_FAILED));
        }
    }

    /** Cancels an in-flight request, if any. */
    boolean cancel() {
        if (active == null) {
            return false;
        }
        cancelTask(active, Outcome.cancelled(ERR_CANCELLED));
        return true;
    }

    /** Cancels any in-flight request when the host pauses. */
    void pause() {
        if (active != null) {
            cancelTask(active, Outcome.cancelled(ERR_CANCELLED));
        }
    }

    /** Cancels an in-flight request when its initiating screen/owner is lost. */
    void ownerLost(Object owner) {
        if (active != null && (owner == null || owner.equals(active.owner))) {
            cancelTask(active, Outcome.cancelled(ERR_CANCELLED));
        }
    }

    /** Disposes the policy, cancelling any in-flight request and refusing future work. */
    void dispose() {
        if (disposed) {
            return;
        }
        disposed = true;
        if (active != null) {
            cancelTask(active, Outcome.cancelled(ERR_CANCELLED));
        }
    }

    private void onReadinessReply(InFlight task, ReadinessReply reply) {
        if (task.settled || active != task) {
            return;
        }
        if (reply == null || reply.status == null) {
            settle(task, Outcome.failed(ERR_FAILED));
            return;
        }
        switch (reply.status) {
            case READY: {
                String prov = nonEmptyOr(reply.provider, safeProviderName());
                if (!isValidActiveProvider(prov)) {
                    settle(task, Outcome.failed(ERR_FAILED));
                    return;
                }
                settle(task, Outcome.canPayCompleted(true, prov));
                return;
            }
            case NOT_READY: {
                String prov = nonEmptyOr(reply.provider, PROVIDER_NONE);
                if (!isValidReadinessProvider(prov)) {
                    settle(task, Outcome.failed(ERR_FAILED));
                    return;
                }
                settle(task, Outcome.canPayCompleted(false, prov));
                return;
            }
            case UNSUPPORTED:
                settle(task, Outcome.unsupported(ERR_UNAVAILABLE));
                return;
            case FAILED:
            default:
                settle(task, Outcome.failed(ERR_FAILED));
        }
    }

    private void onPaymentReply(InFlight task, PaymentReply reply) {
        try {
            if (task.settled || active != task) {
                return;
            }
            if (reply == null || reply.status == null) {
                settle(task, Outcome.failed(ERR_FAILED));
                return;
            }
            switch (reply.status) {
                case CANCELLED:
                    settle(task, Outcome.cancelled(ERR_CANCELLED));
                    return;
                case UNSUPPORTED:
                    settle(task, Outcome.unsupported(ERR_UNAVAILABLE));
                    return;
                case FAILED:
                    settle(task, Outcome.failed(ERR_FAILED));
                    return;
                case COMPLETED: {
                    String prov = nonEmptyOr(reply.provider, safeProviderName());
                    String token = reply.readTokenJSON();
                    String network = reply.network;
                    String last4 = reply.readLast4();
                    if (!isValidActiveProvider(prov)
                        || !isValidJSONObject(token)
                        || !isValidNetwork(network)
                        || !task.request.networks.contains(network)
                        || (!last4.isEmpty() && !isValidLast4(last4))) {
                        settle(task, Outcome.failed(ERR_INVALID_TOKEN));
                        return;
                    }
                    settle(task, Outcome.payCompleted(prov, token, network, last4.isEmpty() ? null : last4));
                    return;
                }
                default:
                    settle(task, Outcome.failed(ERR_FAILED));
            }
        } finally {
            if (reply != null) {
                reply.clear();
            }
        }
    }

    private void cancelTask(InFlight task, Outcome outcome) {
        if (task.settled || active != task) {
            outcome.clearSensitive();
            return;
        }
        Cancellable providerCancel = task.providerCancel;
        task.providerCancel = null;
        if (providerCancel != null) {
            try {
                providerCancel.cancel();
            } catch (Throwable ignored) {
                // Ignore provider cancellation errors; settlement still proceeds once.
            }
        }
        settle(task, outcome);
    }

    private void settle(InFlight task, Outcome outcome) {
        if (task.settled || active != task) {
            outcome.clearSensitive();
            return;
        }
        task.settled = true;
        active = null;
        task.providerCancel = null;
        Runnable timerCancel = task.timerCancel;
        task.timerCancel = null;
        if (timerCancel != null) {
            try {
                timerCancel.run();
            } catch (Throwable ignored) {
                // Ignore timer cancellation failures.
            }
        }
        try {
            task.deliver.accept(outcome);
        } finally {
            outcome.clearSensitive();
        }
    }

    private String safeProviderName() {
        if (provider == null) {
            return "";
        }
        try {
            String name = provider.providerName();
            return name == null ? "" : name;
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static String nonEmptyOr(String value, String fallback) {
        return (value != null && !value.isEmpty()) ? value : fallback;
    }

    static void zero(char[] sensitive) {
        if (sensitive != null) {
            Arrays.fill(sensitive, '\0');
        }
    }

    /**
     * Validates raw and returns a normalized copy (with default timeout filled
     * for Pay when 0), or null when any field violates policy bounds.
     */
    static Request validateRequest(Request raw) {
        if (raw == null) {
            return null;
        }
        if (!isValidEnvironment(raw.environment)) {
            return null;
        }
        if (!isValidNetworks(raw.networks)) {
            return null;
        }
        if (OP_CAN_PAY.equals(raw.operation)) {
            if (!raw.merchantName.isEmpty() || !raw.countryCode.isEmpty() || !raw.currencyCode.isEmpty()
                || raw.amountMinor != 0L || !raw.gateway.isEmpty() || !raw.gatewayParameters.isEmpty()
                || !raw.lineItems.isEmpty() || raw.timeoutMillis != 0) {
                return null;
            }
            return new Request(OP_CAN_PAY, raw.environment, raw.networks, "", "", "", 0L, "", null, null, 0);
        }
        if (!OP_PAY.equals(raw.operation)) {
            return null;
        }
        if (!isPlainNonBlank(raw.merchantName, MAX_MERCHANT_NAME_BYTES)) {
            return null;
        }
        if (!isValidCountryCode(raw.countryCode) || !isValidCurrencyCode(raw.currencyCode)) {
            return null;
        }
        if (raw.amountMinor <= 0L || raw.amountMinor > MAX_AMOUNT_MINOR) {
            return null;
        }
        if (!isSafeToken(raw.gateway, MAX_GATEWAY_BYTES)) {
            return null;
        }
        if (raw.gatewayParameters.size() > MAX_GATEWAY_PARAMS) {
            return null;
        }
        for (Map.Entry<String, String> entry : raw.gatewayParameters.entrySet()) {
            if (!isSafeToken(entry.getKey(), MAX_GATEWAY_PARAM_KEY_BYTES)) {
                return null;
            }
            if (!isPlainText(entry.getValue(), MAX_GATEWAY_PARAM_VALUE_BYTES)) {
                return null;
            }
        }
        if (raw.lineItems.size() > MAX_LINE_ITEMS) {
            return null;
        }
        for (LineItem item : raw.lineItems) {
            if (item == null || !isPlainNonBlank(item.label, MAX_LINE_ITEM_LABEL_BYTES)) {
                return null;
            }
            if (item.amountMinor == 0L || item.amountMinor < -MAX_AMOUNT_MINOR || item.amountMinor > MAX_AMOUNT_MINOR) {
                return null;
            }
        }
        int timeout = raw.timeoutMillis == 0 ? DEFAULT_TIMEOUT_MILLIS : raw.timeoutMillis;
        if (timeout < MIN_TIMEOUT_MILLIS || timeout > MAX_TIMEOUT_MILLIS) {
            return null;
        }
        return new Request(
            OP_PAY,
            raw.environment,
            raw.networks,
            raw.merchantName,
            raw.countryCode,
            raw.currencyCode,
            raw.amountMinor,
            raw.gateway,
            raw.gatewayParameters,
            raw.lineItems,
            timeout
        );
    }

    static boolean isValidEnvironment(String env) {
        return ENV_TEST.equals(env) || ENV_PRODUCTION.equals(env);
    }

    static boolean isValidActiveProvider(String provider) {
        return PROVIDER_GOOGLE_PAY.equals(provider) || PROVIDER_APPLE_PAY.equals(provider);
    }

    static boolean isValidReadinessProvider(String provider) {
        return isValidActiveProvider(provider) || PROVIDER_NONE.equals(provider);
    }

    static boolean isValidNetwork(String network) {
        return network != null && ALLOWED_NETWORKS.contains(network);
    }

    static boolean isValidNetworks(List<String> networks) {
        if (networks == null || networks.isEmpty() || networks.size() > MAX_NETWORKS) {
            return false;
        }
        Set<String> seen = new HashSet<>();
        for (String network : networks) {
            if (!isValidNetwork(network) || !seen.add(network)) {
                return false;
            }
        }
        return true;
    }

    static boolean isValidCountryCode(String code) {
        return code != null && code.length() == 2 && isAsciiUpper(code.charAt(0)) && isAsciiUpper(code.charAt(1));
    }

    static boolean isValidCurrencyCode(String code) {
        return code != null && code.length() == 3
            && isAsciiUpper(code.charAt(0)) && isAsciiUpper(code.charAt(1)) && isAsciiUpper(code.charAt(2));
    }

    static boolean isValidLast4(String last4) {
        if (last4 == null || last4.length() != 4) {
            return false;
        }
        for (int i = 0; i < 4; i++) {
            char c = last4.charAt(i);
            if (c < '0' || c > '9') {
                return false;
            }
        }
        return true;
    }

    static boolean isPlainText(String value, int maxBytes) {
        if (value == null || value.isEmpty()) {
            return false;
        }
        if (value.getBytes(StandardCharsets.UTF_8).length > maxBytes) {
            return false;
        }
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            if (Character.isISOControl(cp) || (cp >= 0xD800 && cp <= 0xDFFF)) {
                return false;
            }
            i += Character.charCount(cp);
        }
        return true;
    }

    static boolean isPlainNonBlank(String value, int maxBytes) {
        return isPlainText(value, maxBytes) && !value.trim().isEmpty();
    }

    static boolean isSafeToken(String value, int maxBytes) {
        if (value == null || value.isEmpty() || value.length() > maxBytes) {
            return false;
        }
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            boolean ok = (c >= 'a' && c <= 'z')
                || (c >= 'A' && c <= 'Z')
                || (c >= '0' && c <= '9')
                || c == '.' || c == '_' || c == ':' || c == '-';
            if (!ok) {
                return false;
            }
        }
        return true;
    }

    private static boolean isAsciiUpper(char c) {
        return c >= 'A' && c <= 'Z';
    }

    /**
     * Validates that raw is a bounded (1..32768 UTF-8 bytes) RFC 8259 JSON
     * object with no trailing content and bounded nesting depth.
     */
    static boolean isValidJSONObject(String raw) {
        if (raw == null || raw.isEmpty()) {
            return false;
        }
        if (raw.getBytes(StandardCharsets.UTF_8).length > MAX_TOKEN_JSON_BYTES) {
            return false;
        }
        for (int i = 0; i < raw.length(); i++) {
            char c = raw.charAt(i);
            if (c == '\0') {
                return false;
            }
            if (Character.isHighSurrogate(c)) {
                if (i + 1 >= raw.length() || !Character.isLowSurrogate(raw.charAt(i + 1))) {
                    return false;
                }
                i++;
            } else if (Character.isLowSurrogate(c)) {
                return false;
            }
        }
        JsonScanner scanner = new JsonScanner(raw);
        scanner.skipWhitespace();
        if (!scanner.parseObject(0)) {
            return false;
        }
        scanner.skipWhitespace();
        return scanner.atEnd();
    }

    /** Minimal RFC 8259 JSON validator with bounded recursion depth. */
    private static final class JsonScanner {
        private final String s;
        private int pos;

        JsonScanner(String s) {
            this.s = s;
        }

        boolean atEnd() {
            return pos == s.length();
        }

        void skipWhitespace() {
            while (pos < s.length()) {
                char c = s.charAt(pos);
                if (c == ' ' || c == '\t' || c == '\n' || c == '\r') {
                    pos++;
                } else {
                    break;
                }
            }
        }

        boolean parseValue(int depth) {
            if (depth > MAX_JSON_DEPTH || pos >= s.length()) {
                return false;
            }
            char c = s.charAt(pos);
            if (c == '{') {
                return parseObject(depth);
            }
            if (c == '[') {
                return parseArray(depth);
            }
            if (c == '"') {
                return parseString();
            }
            if (c == 't') {
                return matchLiteral("true");
            }
            if (c == 'f') {
                return matchLiteral("false");
            }
            if (c == 'n') {
                return matchLiteral("null");
            }
            if (c == '-' || (c >= '0' && c <= '9')) {
                return parseNumber();
            }
            return false;
        }

        boolean parseObject(int depth) {
            if (depth > MAX_JSON_DEPTH || pos >= s.length() || s.charAt(pos) != '{') {
                return false;
            }
            pos++;
            skipWhitespace();
            if (pos < s.length() && s.charAt(pos) == '}') {
                pos++;
                return true;
            }
            while (true) {
                skipWhitespace();
                if (!parseString()) {
                    return false;
                }
                skipWhitespace();
                if (pos >= s.length() || s.charAt(pos) != ':') {
                    return false;
                }
                pos++;
                skipWhitespace();
                if (!parseValue(depth + 1)) {
                    return false;
                }
                skipWhitespace();
                if (pos >= s.length()) {
                    return false;
                }
                char next = s.charAt(pos);
                if (next == '}') {
                    pos++;
                    return true;
                }
                if (next != ',') {
                    return false;
                }
                pos++;
            }
        }

        private boolean parseArray(int depth) {
            if (depth > MAX_JSON_DEPTH || pos >= s.length() || s.charAt(pos) != '[') {
                return false;
            }
            pos++;
            skipWhitespace();
            if (pos < s.length() && s.charAt(pos) == ']') {
                pos++;
                return true;
            }
            while (true) {
                skipWhitespace();
                if (!parseValue(depth + 1)) {
                    return false;
                }
                skipWhitespace();
                if (pos >= s.length()) {
                    return false;
                }
                char next = s.charAt(pos);
                if (next == ']') {
                    pos++;
                    return true;
                }
                if (next != ',') {
                    return false;
                }
                pos++;
            }
        }

        private boolean parseString() {
            if (pos >= s.length() || s.charAt(pos) != '"') {
                return false;
            }
            pos++;
            while (pos < s.length()) {
                char c = s.charAt(pos++);
                if (c == '"') {
                    return true;
                }
                if (c < 0x20) {
                    return false;
                }
                if (c == '\\') {
                    if (pos >= s.length()) {
                        return false;
                    }
                    char esc = s.charAt(pos++);
                    switch (esc) {
                        case '"':
                        case '\\':
                        case '/':
                        case 'b':
                        case 'f':
                        case 'n':
                        case 'r':
                        case 't':
                            break;
                        case 'u':
                            if (pos + 4 > s.length()) {
                                return false;
                            }
                            for (int i = 0; i < 4; i++) {
                                if (!isHex(s.charAt(pos++))) {
                                    return false;
                                }
                            }
                            break;
                        default:
                            return false;
                    }
                }
            }
            return false;
        }

        private boolean parseNumber() {
            if (pos < s.length() && s.charAt(pos) == '-') {
                pos++;
            }
            if (pos >= s.length()) {
                return false;
            }
            char first = s.charAt(pos);
            if (first == '0') {
                pos++;
            } else if (first >= '1' && first <= '9') {
                pos++;
                while (pos < s.length() && isDigit(s.charAt(pos))) {
                    pos++;
                }
            } else {
                return false;
            }
            if (pos < s.length() && s.charAt(pos) == '.') {
                pos++;
                if (pos >= s.length() || !isDigit(s.charAt(pos))) {
                    return false;
                }
                while (pos < s.length() && isDigit(s.charAt(pos))) {
                    pos++;
                }
            }
            if (pos < s.length() && (s.charAt(pos) == 'e' || s.charAt(pos) == 'E')) {
                pos++;
                if (pos < s.length() && (s.charAt(pos) == '+' || s.charAt(pos) == '-')) {
                    pos++;
                }
                if (pos >= s.length() || !isDigit(s.charAt(pos))) {
                    return false;
                }
                while (pos < s.length() && isDigit(s.charAt(pos))) {
                    pos++;
                }
            }
            return true;
        }

        private boolean matchLiteral(String literal) {
            if (s.regionMatches(pos, literal, 0, literal.length())) {
                pos += literal.length();
                return true;
            }
            return false;
        }

        private static boolean isDigit(char c) {
            return c >= '0' && c <= '9';
        }

        private static boolean isHex(char c) {
            return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F');
        }
    }
}
