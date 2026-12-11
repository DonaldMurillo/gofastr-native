package dev.gofastr.nativeui;

import java.nio.ByteBuffer;
import java.nio.CharBuffer;
import java.nio.charset.CharacterCodingException;
import java.nio.charset.CharsetDecoder;
import java.nio.charset.CodingErrorAction;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.TreeMap;
import java.util.function.Consumer;
import java.util.function.Supplier;
import java.util.regex.Pattern;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/**
 * Pure-Java validation, opaque process-scoped ID generation, TXT attribute
 * bounding, and single-settlement foreground lifecycle policy for
 * gofastr.nearby/v1. Has no Android SDK or org.json dependencies so JVM tests
 * exercise this class unmodified.
 */
final class NearbyPolicy {
    static final String CAPABILITY = "gofastr.nearby/v1";
    static final String OP_DISCOVER = "discover";
    static final String OP_ADVERTISE = "advertise";
    static final String OP_STOP_ADVERTISE = "stop-advertise";
    static final List<String> OPERATIONS = Collections.unmodifiableList(
        Arrays.asList(OP_DISCOVER, OP_ADVERTISE, OP_STOP_ADVERTISE));

    static final int DEFAULT_DURATION_MILLIS = 5000;
    static final int MAX_DURATION_MILLIS = 15000;
    static final int DEFAULT_MAX_PEERS = 16;
    static final int MAX_PEERS = 32;
    static final int MAX_NAME_BYTES = 63;
    static final int MAX_ATTRIBUTES = 8;
    static final int MAX_ATTRIBUTE_KEY_BYTES = 32;
    static final int MAX_ATTRIBUTE_VALUE_BYTES = 64;
    static final int MIN_ADVERTISE_PORT = 1;
    static final int MAX_PORT = 65535;
    static final int REGISTER_TIMEOUT_MILLIS = 10000;

    private static final Pattern SERVICE_TYPE = Pattern.compile("^_[a-z0-9][a-z0-9-]{0,14}\\._(tcp|udp)\\.$");
    private static final Pattern PEER_ID = Pattern.compile("^peer-[0-9a-f]{32}$");
    private static final Pattern REGISTRATION_ID = Pattern.compile("^adv-[0-9a-f]{32}$");

    private NearbyPolicy() {}

    static boolean isValidServiceType(String value) {
        return value != null && SERVICE_TYPE.matcher(value).matches();
    }

    /**
     * Normalizes an OS-reported DNS-SD service type (Android NsdServiceInfo may
     * report a leading dot or omit the trailing dot) into canonical form, or
     * returns null if it is not a valid service type.
     */
    static String canonicalServiceType(String raw) {
        if (raw == null || raw.isEmpty()) return null;
        String value = raw.trim().toLowerCase(Locale.ROOT);
        if (value.startsWith(".")) value = value.substring(1);
        if (!value.endsWith(".")) value = value + ".";
        return isValidServiceType(value) ? value : null;
    }

    static boolean isValidPeerId(String value) {
        return value != null && PEER_ID.matcher(value).matches();
    }

    static boolean isValidRegistrationId(String value) {
        return value != null && REGISTRATION_ID.matcher(value).matches();
    }

    static boolean isValidName(String value) {
        if (value == null || value.isEmpty() || value.trim().isEmpty()) return false;
        if (hasControlChar(value)) return false;
        return value.getBytes(StandardCharsets.UTF_8).length <= MAX_NAME_BYTES;
    }

    static String sanitizeObservedName(String raw) {
        return isValidName(raw) ? raw : null;
    }

    static boolean isValidAttributeKey(String key) {
        if (key == null || key.isEmpty() || key.length() > MAX_ATTRIBUTE_KEY_BYTES) return false;
        for (int i = 0; i < key.length(); i++) {
            char c = key.charAt(i);
            if (c < 0x21 || c > 0x7E || c == '=') return false;
        }
        return true;
    }

    static boolean isValidAttributeValue(String value) {
        if (value == null || hasControlChar(value)) return false;
        return value.getBytes(StandardCharsets.UTF_8).length <= MAX_ATTRIBUTE_VALUE_BYTES;
    }

    private static boolean hasControlChar(String value) {
        for (int i = 0; i < value.length(); ) {
            int cp = value.codePointAt(i);
            if (Character.isISOControl(cp)) return true;
            i += Character.charCount(cp);
        }
        return false;
    }

    static Map<String, String> validateRequestAttributes(Map<String, String> raw) {
        if (raw == null || raw.isEmpty()) return Collections.emptyMap();
        if (raw.size() > MAX_ATTRIBUTES) {
            throw new IllegalArgumentException("At most 8 TXT attributes are allowed.");
        }
        Map<String, String> copy = new LinkedHashMap<>(raw.size());
        for (Map.Entry<String, String> entry : raw.entrySet()) {
            String key = entry.getKey();
            String value = entry.getValue();
            if (!isValidAttributeKey(key)) {
                throw new IllegalArgumentException("Invalid TXT attribute key.");
            }
            if (!isValidAttributeValue(value)) {
                throw new IllegalArgumentException("Invalid TXT attribute value.");
            }
            copy.put(key, value);
        }
        return Collections.unmodifiableMap(copy);
    }

    /**
     * Bounds and sanitizes raw DNS-SD TXT records observed from the network.
     * Malformed UTF-8, invalid keys, control characters, oversized values, and
     * entries beyond MAX_ATTRIBUTES (in deterministic key order) are dropped.
     */
    static Map<String, String> sanitizeObservedAttributes(Map<String, byte[]> raw) {
        if (raw == null || raw.isEmpty()) return Collections.emptyMap();
        TreeMap<String, byte[]> sorted = new TreeMap<>();
        for (Map.Entry<String, byte[]> entry : raw.entrySet()) {
            if (entry.getKey() != null) sorted.put(entry.getKey(), entry.getValue());
        }
        Map<String, String> clean = new LinkedHashMap<>();
        CharsetDecoder decoder = StandardCharsets.UTF_8.newDecoder()
            .onMalformedInput(CodingErrorAction.REPORT)
            .onUnmappableCharacter(CodingErrorAction.REPORT);
        for (Map.Entry<String, byte[]> entry : sorted.entrySet()) {
            if (clean.size() >= MAX_ATTRIBUTES) break;
            String key = entry.getKey();
            if (!isValidAttributeKey(key)) continue;
            byte[] bytes = entry.getValue();
            String value;
            if (bytes == null || bytes.length == 0) {
                value = "";
            } else {
                if (bytes.length > MAX_ATTRIBUTE_VALUE_BYTES) continue;
                try {
                    decoder.reset();
                    CharBuffer chars = decoder.decode(ByteBuffer.wrap(bytes));
                    value = chars.toString();
                } catch (CharacterCodingException invalidUtf8) {
                    continue;
                }
                if (!isValidAttributeValue(value)) continue;
            }
            clean.put(key, value);
        }
        return Collections.unmodifiableMap(clean);
    }

    static final class IdGenerator {
        private static final class ProcessSession {
            static final IdGenerator INSTANCE = create();

            private static IdGenerator create() {
                SecureRandom random = new SecureRandom();
                byte[] key = new byte[32];
                random.nextBytes(key);
                return new IdGenerator(key, () -> {
                    byte[] bytes = new byte[16];
                    random.nextBytes(bytes);
                    return bytes;
                });
            }
        }

        private final SecretKeySpec key;
        private final Supplier<byte[]> random16;

        IdGenerator(byte[] hmacKey, Supplier<byte[]> random16) {
            if (hmacKey == null || hmacKey.length < 16 || random16 == null) {
                throw new IllegalArgumentException("Invalid ID generator configuration.");
            }
            this.key = new SecretKeySpec(hmacKey.clone(), "HmacSHA256");
            this.random16 = random16;
        }

        static IdGenerator processDefault() {
            return ProcessSession.INSTANCE;
        }

        String peerId(String serviceType, String serviceName) {
            try {
                Mac mac = Mac.getInstance("HmacSHA256");
                mac.init(key);
                byte[] input = ("peer\0" + serviceType + "\0" + serviceName).getBytes(StandardCharsets.UTF_8);
                byte[] digest = mac.doFinal(input);
                return "peer-" + lowerHex(digest, 16);
            } catch (GeneralSecurityException error) {
                throw new IllegalStateException("HMAC-SHA256 unavailable.", error);
            }
        }

        String registrationId() {
            byte[] bytes = random16.get();
            if (bytes == null || bytes.length < 16) {
                throw new IllegalStateException("Insufficient entropy for registration identifier.");
            }
            return "adv-" + lowerHex(bytes, 16);
        }

        private static String lowerHex(byte[] bytes, int count) {
            StringBuilder out = new StringBuilder(count * 2);
            for (int i = 0; i < count; i++) {
                out.append(Character.forDigit((bytes[i] >> 4) & 0x0f, 16));
                out.append(Character.forDigit(bytes[i] & 0x0f, 16));
            }
            return out.toString();
        }
    }

    static final class Request {
        final String operation;
        final String serviceType;
        final int durationMillis;
        final int maxPeers;
        final String name;
        final int port;
        final Map<String, String> attributes;
        final String registrationId;

        private Request(String operation, String serviceType, int durationMillis, int maxPeers,
                        String name, int port, Map<String, String> attributes, String registrationId) {
            this.operation = operation;
            this.serviceType = serviceType;
            this.durationMillis = durationMillis;
            this.maxPeers = maxPeers;
            this.name = name;
            this.port = port;
            this.attributes = attributes;
            this.registrationId = registrationId;
        }

        static Request discover(String serviceType, int durationMillis, int maxPeers) {
            if (!isValidServiceType(serviceType)) {
                throw new IllegalArgumentException("Discover requires a valid DNS-SD service type.");
            }
            if (durationMillis < 1 || durationMillis > MAX_DURATION_MILLIS) {
                throw new IllegalArgumentException("Discover duration must be between 1 and 15000 ms.");
            }
            if (maxPeers < 1 || maxPeers > MAX_PEERS) {
                throw new IllegalArgumentException("Discover maxPeers must be between 1 and 32.");
            }
            return new Request(OP_DISCOVER, serviceType, durationMillis, maxPeers, "", 0, Collections.emptyMap(), "");
        }

        static Request advertise(String serviceType, String name, int port, Map<String, String> attributes) {
            if (!isValidServiceType(serviceType)) {
                throw new IllegalArgumentException("Advertise requires a valid DNS-SD service type.");
            }
            if (!isValidName(name)) {
                throw new IllegalArgumentException("Advertise requires a plain UTF-8 name of 1 to 63 bytes.");
            }
            if (port < MIN_ADVERTISE_PORT || port > MAX_PORT) {
                throw new IllegalArgumentException("Advertise port must be between 1 and 65535.");
            }
            Map<String, String> validAttrs = validateRequestAttributes(attributes);
            return new Request(OP_ADVERTISE, serviceType, 0, 0, name, port, validAttrs, "");
        }

        static Request stopAdvertise(String registrationId) {
            String normalized = registrationId == null ? "" : registrationId;
            if (!normalized.isEmpty() && !isValidRegistrationId(normalized)) {
                throw new IllegalArgumentException("Invalid registration identifier.");
            }
            return new Request(OP_STOP_ADVERTISE, "", 0, 0, "", 0, Collections.emptyMap(), normalized);
        }
    }

    static final class Peer {
        final String id;
        final String name;
        final String serviceType;
        final int port;
        final Map<String, String> attributes;

        Peer(String id, String name, String serviceType, int port, Map<String, String> attributes) {
            this.id = id;
            this.name = name;
            this.serviceType = serviceType;
            this.port = port;
            this.attributes = attributes == null ? Collections.emptyMap() : Collections.unmodifiableMap(new LinkedHashMap<>(attributes));
        }
    }

    static final class Outcome {
        final String status;
        final String message;
        final String operation;
        final List<Peer> peers;
        final String registrationId;
        final String name;
        final boolean stopped;

        private Outcome(String status, String message, String operation, List<Peer> peers,
                        String registrationId, String name, boolean stopped) {
            this.status = status;
            this.message = message;
            this.operation = operation;
            this.peers = peers;
            this.registrationId = registrationId;
            this.name = name;
            this.stopped = stopped;
        }

        static Outcome completedDiscover(List<Peer> peers) {
            return new Outcome("completed", "", OP_DISCOVER,
                Collections.unmodifiableList(new ArrayList<>(peers)), "", "", false);
        }

        static Outcome completedAdvertise(String registrationId, String name) {
            return new Outcome("completed", "", OP_ADVERTISE, null, registrationId, name, false);
        }

        static Outcome completedStopAdvertise(boolean stopped, String registrationId) {
            return new Outcome("completed", "", OP_STOP_ADVERTISE, null,
                registrationId == null ? "" : registrationId, "", stopped);
        }

        static Outcome error(String status, String message) {
            return new Outcome(status, message == null ? "" : message, "", null, "", "", false);
        }
    }

    interface DiscoveryHandle {
        void stop();
    }

    interface RegistrationHandle {
        void unregister();
    }

    interface DiscoverySink {
        void onPeerResolved(String serviceName, String serviceType, int port, Map<String, byte[]> rawAttributes);
        void onDiscoveryFailed(String message);
        void onCancelled();
    }

    interface RegistrationSink {
        void onRegistered(String assignedName);
        void onRegistrationFailed(String message);
        void onUnregistered();
        void onUnregistrationFailed(boolean listenerRemoved);
    }

    interface Platform {
        boolean isAvailable();
        boolean isForeground(Object owner);
        Runnable scheduleTimeout(Runnable task, long delayMillis);
        DiscoveryHandle startDiscovery(String serviceType, DiscoverySink sink);
        RegistrationHandle registerService(String serviceType, String name, int port,
                                           Map<String, String> attributes, RegistrationSink sink);
    }

    /**
     * Foreground-bounded session coordinator. All methods run on the main thread.
     */
    static final class Controller {
        private final Platform platform;
        private final IdGenerator ids;
        private DiscoverySession activeDiscovery;
        private AdvertisementSession activeAdvertisement;
        private StopRequest pendingStop;

        Controller(Platform platform, IdGenerator ids) {
            this.platform = platform;
            this.ids = ids;
        }

        boolean hasActiveDiscovery() {
            return activeDiscovery != null;
        }

        boolean hasActiveAdvertisement() {
            return activeAdvertisement != null;
        }

        void perform(Request request, Object owner, Consumer<Outcome> callback) {
            if (!platform.isAvailable()) {
                callback.accept(Outcome.error("unsupported", "Nearby peer discovery is unavailable on this device."));
                return;
            }
            if (request == null) {
                callback.accept(Outcome.error("failed", "The nearby request is invalid."));
                return;
            }
            if (owner == null || !platform.isForeground(owner)) {
                callback.accept(Outcome.error("cancelled", "Nearby operations require a current foreground screen action."));
                return;
            }
            switch (request.operation) {
                case OP_DISCOVER:
                    startDiscover(request, owner, callback);
                    break;
                case OP_ADVERTISE:
                    startAdvertise(request, owner, callback);
                    break;
                case OP_STOP_ADVERTISE:
                    performStopAdvertise(request, owner, callback);
                    break;
                default:
                    callback.accept(Outcome.error("failed", "Unsupported nearby operation."));
                    break;
            }
        }

        private void startDiscover(Request request, Object owner, Consumer<Outcome> callback) {
            if (activeDiscovery != null) {
                callback.accept(Outcome.error("failed", "A nearby discovery scan is already running."));
                return;
            }
            DiscoverySession session = new DiscoverySession(request, owner, callback);
            activeDiscovery = session;
            session.cancelTimeout = platform.scheduleTimeout(() -> completeDiscovery(session), request.durationMillis);
            DiscoverySink sink = new DiscoverySink() {
                @Override public void onPeerResolved(String serviceName, String serviceType, int port, Map<String, byte[]> rawAttributes) {
                    observePeer(session, serviceName, serviceType, port, rawAttributes);
                }

                @Override public void onDiscoveryFailed(String message) {
                    settleDiscovery(session, Outcome.error("failed",
                        message == null || message.isEmpty() ? "Nearby discovery failed." : message));
                }

                @Override public void onCancelled() {
                    settleDiscovery(session, Outcome.error("cancelled", "Nearby discovery cancelled."));
                }
            };
            try {
                DiscoveryHandle handle = platform.startDiscovery(request.serviceType, sink);
                session.attachHandle(handle);
            } catch (SecurityException denied) {
                settleDiscovery(session, Outcome.error("denied", "Local network access was denied."));
            } catch (RuntimeException error) {
                settleDiscovery(session, Outcome.error("failed", "Nearby discovery could not start."));
            }
        }

        private void observePeer(DiscoverySession session, String rawName, String rawServiceType,
                                 int port, Map<String, byte[]> rawAttributes) {
            if (activeDiscovery != session || session.settled) return;
            String canonicalType = canonicalServiceType(rawServiceType);
            if (!session.request.serviceType.equals(canonicalType)) return;
            String cleanName = sanitizeObservedName(rawName);
            if (cleanName == null) return;
            if (port < 0 || port > MAX_PORT) return;
            String peerId = ids.peerId(session.request.serviceType, cleanName);
            Map<String, String> attrs = sanitizeObservedAttributes(rawAttributes);
            session.peers.put(peerId, new Peer(peerId, cleanName, session.request.serviceType, port, attrs));
            if (session.peers.size() >= session.request.maxPeers) {
                completeDiscovery(session);
            }
        }

        private void completeDiscovery(DiscoverySession session) {
            if (activeDiscovery != session || session.settled) return;
            List<Peer> snapshot = new ArrayList<>(session.peers.values());
            settleDiscovery(session, Outcome.completedDiscover(snapshot));
        }

        private void settleDiscovery(DiscoverySession session, Outcome outcome) {
            if (activeDiscovery != session || session.settled) return;
            session.settled = true;
            activeDiscovery = null;
            session.cancelTimeoutOnce();
            session.stopHandleOnce();
            session.peers.clear();
            session.callback.accept(outcome);
        }

        private void startAdvertise(Request request, Object owner, Consumer<Outcome> callback) {
            AdvertisementSession previous = activeAdvertisement;
            if (previous != null) {
                if (previous.callback != null) {
                    callback.accept(Outcome.error("failed", "A nearby advertisement is already starting."));
                    return;
                }
                stopAdvertisement(previous, owner, outcome -> {
                    if ("completed".equals(outcome.status)) perform(request, owner, callback);
                    else callback.accept(outcome);
                });
                return;
            }

            AdvertisementSession session = new AdvertisementSession(ids.registrationId(), owner, callback);
            activeAdvertisement = session;
            session.cancelTimeout = platform.scheduleTimeout(() -> teardownAdvertisement(session,
                Outcome.error("failed", "Nearby advertisement timed out.")), REGISTER_TIMEOUT_MILLIS);
            RegistrationSink sink = new RegistrationSink() {
                @Override public void onRegistered(String assignedName) {
                    if (activeAdvertisement != session || session.stopping) return;
                    String cleanName = sanitizeObservedName(assignedName);
                    settleAdvertisementStart(session, Outcome.completedAdvertise(session.registrationId,
                        cleanName == null ? request.name : cleanName));
                }

                @Override public void onRegistrationFailed(String message) {
                    finishAdvertisement(session, Outcome.error("failed", message),
                        Outcome.completedStopAdvertise(false, session.registrationId));
                }

                @Override public void onUnregistered() {
                    finishAdvertisement(session, Outcome.error("cancelled", "Nearby advertisement stopped."),
                        Outcome.completedStopAdvertise(true, session.registrationId));
                }

                @Override public void onUnregistrationFailed(boolean listenerRemoved) {
                    if (activeAdvertisement != session) return;
                    Outcome failure = Outcome.error("failed", "Android could not stop the nearby advertisement.");
                    if (listenerRemoved) finishAdvertisement(session, failure, failure);
                    else settleStop(failure);
                }
            };
            try {
                session.handle = platform.registerService(
                    request.serviceType, request.name, request.port, request.attributes, sink);
            } catch (SecurityException denied) {
                finishAdvertisement(session, Outcome.error("denied", "Local network access was denied."),
                    Outcome.completedStopAdvertise(false, session.registrationId));
                return;
            } catch (RuntimeException error) {
                finishAdvertisement(session, Outcome.error("failed", "Nearby advertisement could not start."),
                    Outcome.completedStopAdvertise(false, session.registrationId));
                return;
            }
            if (activeAdvertisement == session && session.stopping) session.handle.unregister();
        }

        private void performStopAdvertise(Request request, Object owner, Consumer<Outcome> callback) {
            AdvertisementSession current = activeAdvertisement;
            if (current == null || (!request.registrationId.isEmpty() && !request.registrationId.equals(current.registrationId))) {
                callback.accept(Outcome.completedStopAdvertise(false, request.registrationId));
                return;
            }
            stopAdvertisement(current, owner, callback);
        }

        private void stopAdvertisement(AdvertisementSession session, Object owner, Consumer<Outcome> callback) {
            if (pendingStop != null) {
                callback.accept(Outcome.error("failed", "A nearby advertisement is already stopping."));
                return;
            }
            StopRequest stop = new StopRequest(owner, callback);
            pendingStop = stop;
            stop.cancelTimeout = platform.scheduleTimeout(() -> {
                if (pendingStop == stop) settleStop(Outcome.error("failed", "Stopping the nearby advertisement timed out."));
            }, REGISTER_TIMEOUT_MILLIS);
            teardownAdvertisement(session, Outcome.error("cancelled", "Nearby advertisement cancelled."));
        }

        private void teardownAdvertisement(AdvertisementSession session, Outcome outcome) {
            if (activeAdvertisement != session) return;
            session.stopping = true;
            settleAdvertisementStart(session, outcome);
            if (session.handle != null) session.handle.unregister();
        }

        private void finishAdvertisement(AdvertisementSession session, Outcome startOutcome, Outcome stopOutcome) {
            if (activeAdvertisement != session) return;
            StopRequest stop = takePendingStop();
            activeAdvertisement = null;
            settleAdvertisementStart(session, startOutcome);
            if (stop != null) stop.callback.accept(stopOutcome);
        }

        private void settleAdvertisementStart(AdvertisementSession session, Outcome outcome) {
            Runnable cancel = session.cancelTimeout;
            session.cancelTimeout = null;
            if (cancel != null) cancel.run();
            Consumer<Outcome> callback = session.callback;
            session.callback = null;
            if (callback != null) callback.accept(outcome);
        }

        private StopRequest takePendingStop() {
            StopRequest stop = pendingStop;
            pendingStop = null;
            if (stop != null) stop.cancelTimeout.run();
            return stop;
        }

        private void settleStop(Outcome outcome) {
            StopRequest stop = takePendingStop();
            if (stop != null) stop.callback.accept(outcome);
        }

        void onOwnerLost(Object owner) {
            if (owner == null) return;
            if (activeDiscovery != null && owner == activeDiscovery.owner) {
                settleDiscovery(activeDiscovery, Outcome.error("cancelled", "Nearby discovery cancelled."));
            }
            if (pendingStop != null && owner == pendingStop.owner) {
                settleStop(Outcome.error("cancelled", "Nearby advertisement stop cancelled."));
            }
            if (activeAdvertisement != null && owner == activeAdvertisement.owner) {
                teardownAdvertisement(activeAdvertisement, Outcome.error("cancelled", "Nearby advertisement cancelled."));
            }
        }

        private static final class DiscoverySession {
            final Request request;
            final Object owner;
            final Consumer<Outcome> callback;
            final Map<String, Peer> peers = new LinkedHashMap<>();
            Runnable cancelTimeout;
            DiscoveryHandle handle;
            boolean settled;

            DiscoverySession(Request request, Object owner, Consumer<Outcome> callback) {
                this.request = request;
                this.owner = owner;
                this.callback = callback;
            }

            void attachHandle(DiscoveryHandle handle) {
                this.handle = handle;
                if (settled) {
                    stopHandleOnce();
                }
            }

            void cancelTimeoutOnce() {
                Runnable cancel = cancelTimeout;
                cancelTimeout = null;
                if (cancel != null) {
                    try { cancel.run(); } catch (RuntimeException ignored) {}
                }
            }

            void stopHandleOnce() {
                DiscoveryHandle current = handle;
                handle = null;
                if (current != null) {
                    try { current.stop(); } catch (RuntimeException ignored) {}
                }
            }
        }

        private static final class AdvertisementSession {
            final String registrationId;
            final Object owner;
            Consumer<Outcome> callback;
            Runnable cancelTimeout;
            RegistrationHandle handle;
            boolean stopping;

            AdvertisementSession(String registrationId, Object owner, Consumer<Outcome> callback) {
                this.registrationId = registrationId;
                this.owner = owner;
                this.callback = callback;
            }
        }

        private static final class StopRequest {
            final Object owner;
            final Consumer<Outcome> callback;
            Runnable cancelTimeout;

            StopRequest(Object owner, Consumer<Outcome> callback) {
                this.owner = owner;
                this.callback = callback;
            }
        }
    }
}
