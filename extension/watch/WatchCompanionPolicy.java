package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.regex.Pattern;

/**
 * Pure-Java watch companion policy for gofastr.watch/v1.
 *
 * <p>Enforces monotonic state revisions, bounded 32-entry FIFO inbox storage,
 * payload and token limits, honest reachability/delivery reporting, single-settlement
 * guards, and lifecycle cancellation without Android framework dependencies so
 * it can be verified directly in a host JVM.
 */
public final class WatchCompanionPolicy {
    public static final String CAPABILITY = "gofastr.watch/v1";

    public static final String OP_STATUS = "status";
    public static final String OP_UPDATE_STATE = "update-state";
    public static final String OP_SEND_MESSAGE = "send-message";
    public static final String OP_NEXT_MESSAGE = "next-message";
    public static final String OP_ACKNOWLEDGE = "acknowledge";

    public static final int MAX_STATE_ENTRIES = 32;
    public static final int MAX_REQUEST_BYTES = 8192;
    public static final int MAX_KEY_BYTES = 64;
    public static final int MAX_VALUE_BYTES = 1024;
    public static final int MAX_MESSAGE_TOPIC_BYTES = 64;
    public static final int MAX_REPLY_BYTES = 8192;
    public static final int MAX_INBOX_PAYLOAD_BYTES = 8192;
    public static final int MAX_INBOX_ENTRIES = 32;
    public static final int MAX_TIMEOUT_MILLIS = 10000;
    public static final int DEFAULT_TIMEOUT_MILLIS = 5000;

    static final String KEY_STATE = "watch_state";
    static final String KEY_INBOX = "watch_inbox";

    private static final Pattern MESSAGE_ID_PATTERN = Pattern.compile("^wmsg-[0-9a-f]{32}$");
    private static final List<String> OPERATIONS = Collections.unmodifiableList(Arrays.asList(
        OP_STATUS, OP_UPDATE_STATE, OP_SEND_MESSAGE, OP_NEXT_MESSAGE, OP_ACKNOWLEDGE
    ));
    private static final SecureRandom RANDOM = new SecureRandom();
    private static final Object STORAGE_LOCK = new Object();

    /** App-private key-value persistence backing watch state and inbox storage. */
    public interface Store {
        String read(String key);
        boolean write(String key, String value);
    }

    /** Companion transport abstraction (e.g. Wear OS Data Layer or test double). */
    public interface Transport {
        /** Returns true when watch companion host/transport support is present. Never prompts. */
        boolean isAvailable();

        /** Returns honest companion pairing and reachability status. Never prompts. */
        StatusSnapshot status();

        /**
         * Attempts to publish a persisted state snapshot to the watch.
         * Must return true only when the underlying transport confirms delivery.
         */
        boolean publishState(long revision, Map<String, String> entries);

        /** Starts a bounded foreground message send to a reachable companion. */
        SendHandle sendMessage(String messageId, String topic, String payload, int timeoutMillis, SendCallback callback);
    }

    /** Cancellable handle for an in-flight foreground watch message. */
    public interface SendHandle {
        void cancel();
    }

    /** Callback for an in-flight foreground watch message. */
    public interface SendCallback {
        void onReply(String replyPayload);
        /** The adapter reports a fixed message based on status. The diagnostic is ignored. */
        void onFailure(String status, String diagnostic);
    }

    /** Main-thread posting and timeout scheduling abstraction. */
    public interface Scheduler {
        Runnable scheduleTimeout(long delayMillis, Runnable action);
        void post(Runnable action);
    }

    /** Wall-clock millisecond source. */
    public interface Clock {
        long nowMillis();
    }

    /** Honest companion availability snapshot. */
    public static final class StatusSnapshot {
        public final boolean paired;
        public final boolean companionInstalled;
        public final boolean reachable;

        public StatusSnapshot(boolean paired, boolean companionInstalled, boolean reachable) {
            this.paired = paired;
            this.companionInstalled = companionInstalled;
            this.reachable = paired && companionInstalled && reachable;
        }
    }

    /** Persisted app-owned watch state snapshot. */
    public static final class StateSnapshot {
        public final long revision;
        public final Map<String, String> entries;

        public StateSnapshot(long revision, Map<String, String> entries) {
            this.revision = Math.max(0L, revision);
            this.entries = Collections.unmodifiableMap(new LinkedHashMap<>(entries));
        }
    }

    /** One watch-originated inbound message held in the bounded app-private inbox. */
    public static final class InboundMessage {
        public final String id;
        public final String topic;
        public final String payload;
        public final long receivedAtMillis;

        public InboundMessage(String id, String topic, String payload, long receivedAtMillis) {
            this.id = id;
            this.topic = topic;
            this.payload = payload;
            this.receivedAtMillis = receivedAtMillis;
        }
    }

    /** Parsed request passed from the Android adapter to the policy. */
    public static final class Request {
        public final String operation;
        public final long revision;
        public final Map<String, String> entries;
        public final String topic;
        public final String payload;
        public final int timeoutMillis;
        public final String messageId;

        private Request(String operation, long revision, Map<String, String> entries, String topic, String payload, int timeoutMillis, String messageId) {
            this.operation = operation;
            this.revision = revision;
            this.entries = entries == null ? null : Collections.unmodifiableMap(new LinkedHashMap<>(entries));
            this.topic = topic;
            this.payload = payload;
            this.timeoutMillis = timeoutMillis;
            this.messageId = messageId;
        }

        public static Request status() {
            return new Request(OP_STATUS, 0L, null, null, null, 0, null);
        }

        public static Request updateState(long revision, Map<String, String> entries) {
            return new Request(OP_UPDATE_STATE, revision, entries == null ? Collections.emptyMap() : entries, null, null, 0, null);
        }

        public static Request sendMessage(String topic, String payload, int timeoutMillis) {
            return new Request(OP_SEND_MESSAGE, 0L, null, topic, payload == null ? "" : payload, timeoutMillis, null);
        }

        public static Request nextMessage() {
            return new Request(OP_NEXT_MESSAGE, 0L, null, null, null, 0, null);
        }

        public static Request acknowledge(String messageId) {
            return new Request(OP_ACKNOWLEDGE, 0L, null, null, null, 0, messageId);
        }
    }

    /** Settled outcome of a watch companion service operation. */
    public static final class Outcome {
        public final String status;
        public final String message;
        public final String operation;

        public final boolean paired;
        public final boolean companionInstalled;
        public final boolean reachable;
        public final long stateRevision;
        public final int pendingMessages;

        public final long acceptedRevision;
        public final boolean delivered;

        public final String messageId;
        public final String replyPayload;

        public final boolean hasMessage;
        public final InboundMessage inboundMessage;

        private Outcome(
            String status, String message, String operation,
            boolean paired, boolean companionInstalled, boolean reachable, long stateRevision, int pendingMessages,
            long acceptedRevision, boolean delivered,
            String messageId, String replyPayload,
            boolean hasMessage, InboundMessage inboundMessage
        ) {
            this.status = status;
            this.message = message == null ? "" : message;
            this.operation = operation == null ? "" : operation;
            this.paired = paired;
            this.companionInstalled = companionInstalled;
            this.reachable = reachable;
            this.stateRevision = stateRevision;
            this.pendingMessages = pendingMessages;
            this.acceptedRevision = acceptedRevision;
            this.delivered = delivered;
            this.messageId = messageId == null ? "" : messageId;
            this.replyPayload = replyPayload == null ? "" : replyPayload;
            this.hasMessage = hasMessage;
            this.inboundMessage = inboundMessage;
        }

        private static Outcome error(String status, String message) {
            return new Outcome(
                status, message, "",
                false, false, false, 0L, 0, 0L, false, "", "", false, null
            );
        }

        public static Outcome statusResult(boolean paired, boolean companionInstalled, boolean reachable, long stateRevision, int pendingMessages) {
            return new Outcome(
                "completed", "", OP_STATUS,
                paired, companionInstalled, paired && companionInstalled && reachable, stateRevision, pendingMessages,
                0L, false, "", "", false, null
            );
        }

        public static Outcome updateStateResult(long acceptedRevision, boolean delivered) {
            return new Outcome(
                "completed", "", OP_UPDATE_STATE,
                false, false, false, 0L, 0,
                acceptedRevision, delivered, "", "", false, null
            );
        }

        public static Outcome sendMessageResult(String messageId, String replyPayload) {
            return new Outcome(
                "completed", "", OP_SEND_MESSAGE,
                false, false, false, 0L, 0,
                0L, false, messageId, replyPayload == null ? "" : replyPayload, false, null
            );
        }

        public static Outcome nextMessageResult(InboundMessage inboundMessage) {
            return new Outcome(
                "completed", "", OP_NEXT_MESSAGE,
                false, false, false, 0L, 0,
                0L, false, "", "", inboundMessage != null, inboundMessage
            );
        }

        public static Outcome acknowledgeResult(String messageId, int pendingMessages) {
            return new Outcome(
                "completed", "", OP_ACKNOWLEDGE,
                false, false, false, 0L, pendingMessages,
                0L, false, messageId, "", false, null
            );
        }
    }

    private final class InFlightSend {
        final Object owner;
        final String messageId;
        final Consumer<Outcome> callback;
        final AtomicBoolean settled = new AtomicBoolean(false);
        volatile boolean cancelled;
        volatile SendHandle handle;
        volatile Runnable cancelTimeout;

        InFlightSend(Object owner, String messageId, Consumer<Outcome> callback) {
            this.owner = owner;
            this.messageId = messageId;
            this.callback = callback;
        }

        void attachHandle(SendHandle sendHandle) {
            this.handle = sendHandle;
            if (cancelled && sendHandle != null) {
                cancelSilently(sendHandle);
            }
        }

        void attachTimeout(Runnable timeoutCanceller) {
            this.cancelTimeout = timeoutCanceller;
            if (settled.get() && timeoutCanceller != null) {
                runSilently(timeoutCanceller);
            }
        }

        void settle(Outcome outcome, boolean cancelTransport) {
            if (!settled.compareAndSet(false, true)) {
                return;
            }
            if (cancelTransport) {
                this.cancelled = true;
            }
            synchronized (WatchCompanionPolicy.this) {
                if (activeSend == this) {
                    activeSend = null;
                }
            }
            Runnable timeoutCanceller = this.cancelTimeout;
            this.cancelTimeout = null;
            if (timeoutCanceller != null) {
                runSilently(timeoutCanceller);
            }
            SendHandle sendHandle = this.handle;
            this.handle = null;
            if (cancelTransport && sendHandle != null) {
                cancelSilently(sendHandle);
            }
            callback.accept(outcome);
        }
    }

    private final Store store;
    private final Transport transport;
    private final Scheduler scheduler;
    private final Clock clock;
    private InFlightSend activeSend;
    private boolean disposed;

    public WatchCompanionPolicy(Store store, Transport transport, Scheduler scheduler, Clock clock) {
        if (store == null || scheduler == null || clock == null) {
            throw new IllegalArgumentException("WatchCompanionPolicy requires store, scheduler and clock");
        }
        this.store = store;
        this.transport = transport;
        this.scheduler = scheduler;
        this.clock = clock;
    }

    public static List<String> operations() {
        return OPERATIONS;
    }

    public static boolean validMessageId(String id) {
        return id != null && MESSAGE_ID_PATTERN.matcher(id).matches();
    }

    public static boolean validToken(String value, int maxBytes) {
        if (value == null || value.isEmpty() || !isValidUnicode(value)) {
            return false;
        }
        if (utf8Length(value) > maxBytes) {
            return false;
        }
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            if (Character.isISOControl(cp)) {
                return false;
            }
            i += Character.charCount(cp);
        }
        return true;
    }

    public static boolean validBoundedString(String value, int maxBytes) {
        if (value == null || !isValidUnicode(value) || value.indexOf('\0') >= 0) {
            return false;
        }
        return utf8Length(value) <= maxBytes;
    }

    public String capabilityStatus() {
        return isAvailable() ? "available" : "unavailable";
    }

    public boolean isAvailable() {
        if (transport == null) {
            return false;
        }
        try {
            return transport.isAvailable();
        } catch (RuntimeException e) {
            return false;
        }
    }

    public StateSnapshot currentState() {
        synchronized (STORAGE_LOCK) {
            return loadState(store);
        }
    }

    public List<InboundMessage> pendingInbox() {
        synchronized (STORAGE_LOCK) {
            return Collections.unmodifiableList(loadInbox(store));
        }
    }

    /**
     * Enqueues a watch-originated inbound message into the bounded 32-entry FIFO
     * app-private inbox. When the inbox is full, the oldest entry is evicted so
     * the inbox never exceeds MAX_INBOX_ENTRIES.
     *
     * @return the generated opaque messageId, or null if validation or storage failed.
     */
    public String enqueueInbound(String topic, String payload, long receivedAtMillis) {
        return enqueueInbound(store, topic, payload, receivedAtMillis > 0L ? receivedAtMillis : clock.nowMillis());
    }

    /** Static helper for background services writing directly to app-private storage. */
    public static String enqueueInbound(Store store, String topic, String payload, long receivedAtMillis) {
        if (store == null || !validToken(topic, MAX_MESSAGE_TOPIC_BYTES)) {
            return null;
        }
        String normalizedPayload = payload == null ? "" : payload;
        if (!validBoundedString(normalizedPayload, MAX_INBOX_PAYLOAD_BYTES) || receivedAtMillis <= 0L) {
            return null;
        }
        synchronized (STORAGE_LOCK) {
            List<InboundMessage> inbox = loadInbox(store);
            String id = generateUniqueMessageId(inbox);
            while (inbox.size() >= MAX_INBOX_ENTRIES) {
                inbox.remove(0);
            }
            inbox.add(new InboundMessage(id, topic, normalizedPayload, receivedAtMillis));
            if (!saveInbox(store, inbox)) {
                return null;
            }
            return id;
        }
    }

    public void perform(Request request, Object owner, BooleanSupplier actionCurrent, Consumer<Outcome> callback) {
        if (callback == null) {
            throw new IllegalArgumentException("WatchCompanionPolicy callback is required");
        }
        synchronized (this) {
            if (disposed) {
                callback.accept(Outcome.error("cancelled", "Watch companion service was disposed."));
                return;
            }
        }
        if (request == null || request.operation == null) {
            callback.accept(Outcome.error("failed", "Watch request is invalid."));
            return;
        }
        if (!isAvailable()) {
            callback.accept(Outcome.error("unsupported", "Watch companion support is unavailable."));
            return;
        }

        switch (request.operation) {
            case OP_STATUS:
                callback.accept(handleStatus());
                return;
            case OP_UPDATE_STATE:
                callback.accept(handleUpdateState(request));
                return;
            case OP_SEND_MESSAGE:
                handleSendMessage(request, owner, actionCurrent, callback);
                return;
            case OP_NEXT_MESSAGE:
                callback.accept(handleNextMessage());
                return;
            case OP_ACKNOWLEDGE:
                callback.accept(handleAcknowledge(request));
                return;
            default:
                callback.accept(Outcome.error("failed", "Unsupported watch companion operation."));
        }
    }

    /** Cancels any pending foreground send-message wait when the activity pauses. */
    public void onPause() {
        InFlightSend pending;
        synchronized (this) {
            pending = activeSend;
        }
        if (pending != null) {
            pending.settle(Outcome.error("cancelled", "Watch message cancelled when the app paused."), true);
        }
    }

    /** Cancels a pending foreground send-message wait owned by the lost owner (or any owner if null). */
    public void onOwnerLost(Object owner) {
        InFlightSend pending;
        synchronized (this) {
            pending = activeSend;
            if (pending != null && owner != null && pending.owner != owner) {
                pending = null;
            }
        }
        if (pending != null) {
            pending.settle(Outcome.error("cancelled", "Watch message cancelled because its screen closed."), true);
        }
    }

    /** Marks this policy disposed and cancels any pending foreground send-message wait. */
    public void dispose() {
        InFlightSend pending;
        synchronized (this) {
            disposed = true;
            pending = activeSend;
        }
        if (pending != null) {
            pending.settle(Outcome.error("cancelled", "Watch companion service was disposed."), true);
        }
    }

    private Outcome handleStatus() {
        StatusSnapshot snapshot = safeStatus();
        long revision;
        int pending;
        synchronized (STORAGE_LOCK) {
            revision = loadState(store).revision;
            pending = loadInbox(store).size();
        }
        return Outcome.statusResult(snapshot.paired, snapshot.companionInstalled, snapshot.reachable, revision, pending);
    }

    private Outcome handleUpdateState(Request request) {
        if (request.revision < 1L) {
            return Outcome.error("failed", "Watch state revision must be at least 1.");
        }
        Map<String, String> entries = request.entries == null ? Collections.emptyMap() : request.entries;
        if (entries.size() > MAX_STATE_ENTRIES) {
            return Outcome.error("failed", "Watch state exceeds the maximum entry count.");
        }
        for (Map.Entry<String, String> entry : entries.entrySet()) {
            if (!validToken(entry.getKey(), MAX_KEY_BYTES)) {
                return Outcome.error("failed", "Watch state key is invalid.");
            }
            if (!validBoundedString(entry.getValue(), MAX_VALUE_BYTES)) {
                return Outcome.error("failed", "Watch state value is invalid or too large.");
            }
        }
        String entriesJson = encodeEntriesJson(entries);
        if (utf8Length(entriesJson) > MAX_REQUEST_BYTES) {
            return Outcome.error("failed", "Watch state snapshot exceeds the request size limit.");
        }
        synchronized (STORAGE_LOCK) {
            StateSnapshot existing = loadState(store);
            if (request.revision <= existing.revision) {
                return Outcome.error("failed", "Watch state revision must advance past the accepted revision.");
            }
            String serialized = "{\"revision\":" + request.revision + ",\"entries\":" + entriesJson + "}";
            if (!store.write(KEY_STATE, serialized)) {
                return Outcome.error("failed", "Watch state snapshot could not be persisted.");
            }
        }
        boolean delivered = false;
        StatusSnapshot snapshot = safeStatus();
        if (snapshot.reachable) {
            try {
                delivered = transport.publishState(request.revision, Collections.unmodifiableMap(new LinkedHashMap<>(entries)));
            } catch (RuntimeException ignored) {
                delivered = false;
            }
        }
        return Outcome.updateStateResult(request.revision, delivered);
    }

    private void handleSendMessage(Request request, Object owner, BooleanSupplier actionCurrent, Consumer<Outcome> callback) {
        if (owner == null || actionCurrent == null || !actionCurrent.getAsBoolean()) {
            callback.accept(inactiveAction());
            return;
        }
        if (!validToken(request.topic, MAX_MESSAGE_TOPIC_BYTES)) {
            callback.accept(Outcome.error("failed", "Watch message topic is invalid."));
            return;
        }
        String payload = request.payload == null ? "" : request.payload;
        if (!validBoundedString(payload, MAX_REQUEST_BYTES)) {
            callback.accept(Outcome.error("failed", "Watch message payload is invalid or exceeds the request size limit."));
            return;
        }
        int timeoutMillis = request.timeoutMillis == 0 ? DEFAULT_TIMEOUT_MILLIS : request.timeoutMillis;
        if (timeoutMillis < 1 || timeoutMillis > MAX_TIMEOUT_MILLIS) {
            callback.accept(Outcome.error("failed", "Watch message timeout must be between 1 and 10000 ms."));
            return;
        }
        StatusSnapshot snapshot = safeStatus();
        if (!snapshot.paired || !snapshot.companionInstalled || !snapshot.reachable) {
            callback.accept(Outcome.error("failed", "Watch companion is not reachable."));
            return;
        }
        String messageId = generateMessageId();
        InFlightSend flight = new InFlightSend(owner, messageId, callback);
        synchronized (this) {
            if (disposed) {
                callback.accept(Outcome.error("cancelled", "Watch companion service was disposed."));
                return;
            }
            if (activeSend != null) {
                callback.accept(Outcome.error("failed", "Another watch message is already in progress."));
                return;
            }
            activeSend = flight;
        }
        Runnable cancelTimeout = scheduler.scheduleTimeout(timeoutMillis, () ->
            flight.settle(Outcome.error("failed", "Watch message timed out."), true)
        );
        flight.attachTimeout(cancelTimeout);

        if (flight.settled.get() || !actionCurrent.getAsBoolean()) {
            flight.settle(inactiveAction(), true);
            return;
        }
        try {
            SendHandle handle = transport.sendMessage(messageId, request.topic, payload, timeoutMillis, new SendCallback() {
                @Override public void onReply(String replyPayload) {
                    scheduler.post(() -> {
                        String reply = replyPayload == null ? "" : replyPayload;
                        if (!validBoundedString(reply, MAX_REPLY_BYTES)) {
                            flight.settle(Outcome.error("failed", "Watch reply exceeded the 8 KiB message limit."), false);
                            return;
                        }
                        flight.settle(Outcome.sendMessageResult(messageId, reply), false);
                    });
                }

                @Override public void onFailure(String status, String ignoredMessage) {
                    scheduler.post(() ->
                        flight.settle(transportFailure(status), false)
                    );
                }
            });
            flight.attachHandle(handle);
        } catch (RuntimeException e) {
            flight.settle(Outcome.error("failed", "Watch message could not be sent."), true);
        }
    }

    private Outcome handleNextMessage() {
        synchronized (STORAGE_LOCK) {
            List<InboundMessage> inbox = loadInbox(store);
            if (inbox.isEmpty()) {
                return Outcome.nextMessageResult(null);
            }
            return Outcome.nextMessageResult(inbox.get(0));
        }
    }

    private Outcome handleAcknowledge(Request request) {
        if (!validMessageId(request.messageId)) {
            return Outcome.error("failed", "Watch acknowledge requires a valid messageId.");
        }
        synchronized (STORAGE_LOCK) {
            List<InboundMessage> inbox = loadInbox(store);
            List<InboundMessage> kept = new ArrayList<>(inbox.size());
            boolean removed = false;
            for (InboundMessage item : inbox) {
                if (request.messageId.equals(item.id)) {
                    removed = true;
                } else {
                    kept.add(item);
                }
            }
            if (removed && !saveInbox(store, kept)) {
                return Outcome.error("failed", "Watch inbox update could not be persisted.");
            }
            return Outcome.acknowledgeResult(request.messageId, kept.size());
        }
    }

    private StatusSnapshot safeStatus() {
        try {
            StatusSnapshot snapshot = transport.status();
            return snapshot == null ? new StatusSnapshot(false, false, false) : snapshot;
        } catch (RuntimeException e) {
            return new StatusSnapshot(false, false, false);
        }
    }

    private static String generateMessageId() {
        byte[] bytes = new byte[16];
        RANDOM.nextBytes(bytes);
        StringBuilder out = new StringBuilder(37);
        out.append("wmsg-");
        for (byte b : bytes) {
            out.append(String.format(Locale.ROOT, "%02x", b & 0xff));
        }
        return out.toString();
    }

    private static String generateUniqueMessageId(List<InboundMessage> existing) {
        for (int attempt = 0; attempt < 16; attempt++) {
            String candidate = generateMessageId();
            boolean collision = false;
            for (InboundMessage item : existing) {
                if (candidate.equals(item.id)) {
                    collision = true;
                    break;
                }
            }
            if (!collision) {
                return candidate;
            }
        }
        return generateMessageId();
    }

    private static Outcome inactiveAction() {
        return Outcome.error("cancelled", "Send watch messages from the foreground screen that started the action.");
    }

    private static Outcome transportFailure(String status) {
        switch (status == null ? "" : status) {
            case "cancelled": return Outcome.error("cancelled", "Watch message was cancelled.");
            case "denied": return Outcome.error("denied", "Watch message was denied.");
            case "unsupported": return Outcome.error("unsupported", "Watch messaging is unsupported.");
            default: return Outcome.error("failed", "Watch message could not be sent.");
        }
    }

    private static void cancelSilently(SendHandle handle) {
        try {
            handle.cancel();
        } catch (RuntimeException ignored) {
        }
    }

    private static void runSilently(Runnable runnable) {
        try {
            runnable.run();
        } catch (RuntimeException ignored) {
        }
    }

    private static int utf8Length(String value) {
        return value.getBytes(StandardCharsets.UTF_8).length;
    }

    private static boolean isValidUnicode(String value) {
        int len = value.length();
        for (int i = 0; i < len; i++) {
            char c = value.charAt(i);
            if (Character.isHighSurrogate(c)) {
                if (i + 1 >= len || !Character.isLowSurrogate(value.charAt(i + 1))) {
                    return false;
                }
                i++;
            } else if (Character.isLowSurrogate(c)) {
                return false;
            }
        }
        return true;
    }

    // --- Minimal strict JSON codec for Store persistence (no external dependencies) ---

    static String encodeEntriesJson(Map<String, String> entries) {
        StringBuilder out = new StringBuilder();
        out.append('{');
        boolean first = true;
        for (Map.Entry<String, String> entry : entries.entrySet()) {
            if (!first) {
                out.append(',');
            }
            first = false;
            appendJsonString(out, entry.getKey());
            out.append(':');
            appendJsonString(out, entry.getValue());
        }
        out.append('}');
        return out.toString();
    }

    private static boolean saveInbox(Store store, List<InboundMessage> inbox) {
        StringBuilder out = new StringBuilder();
        out.append('[');
        for (int i = 0; i < inbox.size(); i++) {
            if (i > 0) {
                out.append(',');
            }
            InboundMessage item = inbox.get(i);
            out.append("{\"id\":");
            appendJsonString(out, item.id);
            out.append(",\"topic\":");
            appendJsonString(out, item.topic);
            out.append(",\"payload\":");
            appendJsonString(out, item.payload);
            out.append(",\"receivedAtMillis\":");
            out.append(item.receivedAtMillis);
            out.append('}');
        }
        out.append(']');
        return store.write(KEY_INBOX, out.toString());
    }

    private static StateSnapshot loadState(Store store) {
        String raw = store.read(KEY_STATE);
        if (raw == null || raw.isEmpty()) {
            return new StateSnapshot(0L, Collections.emptyMap());
        }
        try {
            Object parsed = new JsonReader(raw).parseValue();
            if (!(parsed instanceof Map<?, ?>)) {
                return new StateSnapshot(0L, Collections.emptyMap());
            }
            Map<?, ?> obj = (Map<?, ?>) parsed;
            Object revObj = obj.get("revision");
            if (!(revObj instanceof Number)) {
                return new StateSnapshot(0L, Collections.emptyMap());
            }
            long revision = ((Number) revObj).longValue();
            if (revision < 0L) {
                return new StateSnapshot(0L, Collections.emptyMap());
            }
            Map<String, String> entries = new LinkedHashMap<>();
            Object entriesObj = obj.get("entries");
            if (entriesObj instanceof Map<?, ?>) {
                for (Map.Entry<?, ?> e : ((Map<?, ?>) entriesObj).entrySet()) {
                    if (e.getKey() instanceof String && e.getValue() instanceof String) {
                        String k = (String) e.getKey();
                        String v = (String) e.getValue();
                        if (validToken(k, MAX_KEY_BYTES) && validBoundedString(v, MAX_VALUE_BYTES) && entries.size() < MAX_STATE_ENTRIES) {
                            entries.put(k, v);
                        }
                    }
                }
            }
            return new StateSnapshot(revision, entries);
        } catch (RuntimeException e) {
            return new StateSnapshot(0L, Collections.emptyMap());
        }
    }

    private static List<InboundMessage> loadInbox(Store store) {
        List<InboundMessage> items = new ArrayList<>();
        String raw = store.read(KEY_INBOX);
        if (raw == null || raw.isEmpty()) {
            return items;
        }
        try {
            Object parsed = new JsonReader(raw).parseValue();
            if (!(parsed instanceof List<?>)) {
                return items;
            }
            for (Object element : (List<?>) parsed) {
                if (!(element instanceof Map<?, ?>)) {
                    continue;
                }
                Map<?, ?> obj = (Map<?, ?>) element;
                Object idObj = obj.get("id");
                Object topicObj = obj.get("topic");
                Object payloadObj = obj.get("payload");
                Object tsObj = obj.get("receivedAtMillis");
                if (!(idObj instanceof String) || !(topicObj instanceof String) || !(payloadObj instanceof String) || !(tsObj instanceof Number)) {
                    continue;
                }
                String id = (String) idObj;
                String topic = (String) topicObj;
                String payload = (String) payloadObj;
                long ts = ((Number) tsObj).longValue();
                if (validMessageId(id) && validToken(topic, MAX_MESSAGE_TOPIC_BYTES) && validBoundedString(payload, MAX_INBOX_PAYLOAD_BYTES) && ts > 0L) {
                    items.add(new InboundMessage(id, topic, payload, ts));
                }
            }
            while (items.size() > MAX_INBOX_ENTRIES) {
                items.remove(0);
            }
            return items;
        } catch (RuntimeException e) {
            return new ArrayList<>();
        }
    }

    private static void appendJsonString(StringBuilder out, String value) {
        out.append('"');
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            switch (c) {
                case '"': out.append("\\\""); break;
                case '\\': out.append("\\\\"); break;
                case '\b': out.append("\\b"); break;
                case '\f': out.append("\\f"); break;
                case '\n': out.append("\\n"); break;
                case '\r': out.append("\\r"); break;
                case '\t': out.append("\\t"); break;
                default:
                    if (c < 0x20) {
                        out.append(String.format(Locale.ROOT, "\\u%04x", (int) c));
                    } else {
                        out.append(c);
                    }
            }
        }
        out.append('"');
    }

    private static final class JsonReader {
        private final String input;
        private int pos;

        JsonReader(String input) {
            this.input = input;
        }

        Object parseValue() {
            Object value = readValue();
            skipWhitespace();
            if (pos != input.length()) {
                throw new IllegalArgumentException("Trailing JSON content");
            }
            return value;
        }

        private Object readValue() {
            skipWhitespace();
            if (pos >= input.length()) {
                throw new IllegalArgumentException("Unexpected end of JSON");
            }
            char c = input.charAt(pos);
            if (c == '{') return readObject();
            if (c == '[') return readArray();
            if (c == '"') return readString();
            if (c == 't' || c == 'f') return readBoolean();
            if (c == 'n') return readNull();
            if (c == '-' || (c >= '0' && c <= '9')) return readLong();
            throw new IllegalArgumentException("Unexpected JSON token");
        }

        private Map<String, Object> readObject() {
            pos++; // '{'
            Map<String, Object> map = new LinkedHashMap<>();
            skipWhitespace();
            if (pos < input.length() && input.charAt(pos) == '}') {
                pos++;
                return map;
            }
            while (true) {
                skipWhitespace();
                if (pos >= input.length() || input.charAt(pos) != '"') {
                    throw new IllegalArgumentException("Expected object key");
                }
                String key = readString();
                skipWhitespace();
                if (pos >= input.length() || input.charAt(pos) != ':') {
                    throw new IllegalArgumentException("Expected ':'");
                }
                pos++;
                Object value = readValue();
                map.put(key, value);
                skipWhitespace();
                if (pos >= input.length()) {
                    throw new IllegalArgumentException("Unterminated object");
                }
                char next = input.charAt(pos++);
                if (next == '}') {
                    return map;
                }
                if (next != ',') {
                    throw new IllegalArgumentException("Expected ',' or '}'");
                }
            }
        }

        private List<Object> readArray() {
            pos++; // '['
            List<Object> list = new ArrayList<>();
            skipWhitespace();
            if (pos < input.length() && input.charAt(pos) == ']') {
                pos++;
                return list;
            }
            while (true) {
                list.add(readValue());
                skipWhitespace();
                if (pos >= input.length()) {
                    throw new IllegalArgumentException("Unterminated array");
                }
                char next = input.charAt(pos++);
                if (next == ']') {
                    return list;
                }
                if (next != ',') {
                    throw new IllegalArgumentException("Expected ',' or ']'");
                }
            }
        }

        private String readString() {
            pos++; // '"'
            StringBuilder out = new StringBuilder();
            while (pos < input.length()) {
                char c = input.charAt(pos++);
                if (c == '"') {
                    return out.toString();
                }
                if (c == '\\') {
                    if (pos >= input.length()) {
                        throw new IllegalArgumentException("Unterminated escape");
                    }
                    char esc = input.charAt(pos++);
                    switch (esc) {
                        case '"': out.append('"'); break;
                        case '\\': out.append('\\'); break;
                        case '/': out.append('/'); break;
                        case 'b': out.append('\b'); break;
                        case 'f': out.append('\f'); break;
                        case 'n': out.append('\n'); break;
                        case 'r': out.append('\r'); break;
                        case 't': out.append('\t'); break;
                        case 'u':
                            if (pos + 4 > input.length()) {
                                throw new IllegalArgumentException("Invalid unicode escape");
                            }
                            out.append((char) Integer.parseInt(input.substring(pos, pos + 4), 16));
                            pos += 4;
                            break;
                        default:
                            throw new IllegalArgumentException("Invalid escape character");
                    }
                } else {
                    out.append(c);
                }
            }
            throw new IllegalArgumentException("Unterminated string");
        }

        private Boolean readBoolean() {
            if (input.startsWith("true", pos)) {
                pos += 4;
                return Boolean.TRUE;
            }
            if (input.startsWith("false", pos)) {
                pos += 5;
                return Boolean.FALSE;
            }
            throw new IllegalArgumentException("Invalid boolean");
        }

        private Object readNull() {
            if (input.startsWith("null", pos)) {
                pos += 4;
                return null;
            }
            throw new IllegalArgumentException("Invalid null");
        }

        private Long readLong() {
            int start = pos;
            if (input.charAt(pos) == '-') {
                pos++;
            }
            while (pos < input.length()) {
                char c = input.charAt(pos);
                if (c >= '0' && c <= '9') {
                    pos++;
                } else {
                    break;
                }
            }
            return Long.parseLong(input.substring(start, pos));
        }

        private void skipWhitespace() {
            while (pos < input.length()) {
                char c = input.charAt(pos);
                if (c == ' ' || c == '\t' || c == '\r' || c == '\n') {
                    pos++;
                } else {
                    break;
                }
            }
        }
    }
}
