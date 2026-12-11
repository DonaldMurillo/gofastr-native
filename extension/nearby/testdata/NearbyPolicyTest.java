package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicInteger;

/**
 * JVM fixture exercising unmodified NearbyPolicy.java across validation,
 * opaque ID generation, deduplication, capping, TXT sanitization, timeout
 * settlement, advertise/stop-advertise lifecycle, teardown, and late callback
 * suppression.
 */
public final class NearbyPolicyTest {
    public static void main(String[] args) {
        testServiceTypeValidationAndNormalization();
        testOpaqueIds();
        testTxtAttributeSanitizationAndBounds();
        testDiscoverTimeoutZeroPeers();
        testDiscoverDeduplicationAndMaxPeersCap();
        testDiscoverLateCallbacksAndErrors();
        testAdvertiseAndStopLifecycle();
        testPauseStopOwnerLossAndDisposeTeardown();
        testInFlightAdvertiseTeardownRace();
        testUnavailableAndBackgroundRefusal();
        System.out.println("PASS: NearbyPolicyTest (10 suites)");
    }

    private static void testServiceTypeValidationAndNormalization() {
        check(NearbyPolicy.isValidServiceType("_gofastr._tcp."), "valid tcp service type");
        check(NearbyPolicy.isValidServiceType("_a._udp."), "short udp service type");
        check(NearbyPolicy.isValidServiceType("_a12345678901234._tcp."), "15-char service label");
        check(!NearbyPolicy.isValidServiceType("_a123456789012345._tcp."), "16-char service label rejected");
        check(!NearbyPolicy.isValidServiceType("_GoFastr._tcp."), "uppercase rejected");
        check(!NearbyPolicy.isValidServiceType("_gofastr._tcp"), "missing trailing dot rejected");
        check(!NearbyPolicy.isValidServiceType("._gofastr._tcp."), "leading dot rejected in request");
        check(!NearbyPolicy.isValidServiceType("_-bad._tcp."), "leading hyphen rejected");
        check(!NearbyPolicy.isValidServiceType("_gofastr._sctp."), "unsupported protocol rejected");
        check(!NearbyPolicy.isValidServiceType(null), "null rejected");

        // Android NsdServiceInfo normalization.
        checkEqual("_gofastr._tcp.", NearbyPolicy.canonicalServiceType("._gofastr._tcp"), "leading dot and missing trailing dot normalized");
        checkEqual("_gofastr._tcp.", NearbyPolicy.canonicalServiceType("_gofastr._tcp"), "missing trailing dot normalized");
        checkEqual("_gofastr._udp.", NearbyPolicy.canonicalServiceType("._GOFASTR._UDP."), "case normalized");
        check(NearbyPolicy.canonicalServiceType("_bad!._tcp.") == null, "invalid service type not normalized");

        // Request bounds errors.
        expectThrows(() -> NearbyPolicy.Request.discover("_gofastr._tcp.", 0, 4), "duration 0 rejected");
        expectThrows(() -> NearbyPolicy.Request.discover("_gofastr._tcp.", 15001, 4), "duration > 15000 rejected");
        expectThrows(() -> NearbyPolicy.Request.discover("_gofastr._tcp.", 1000, 0), "maxPeers 0 rejected");
        expectThrows(() -> NearbyPolicy.Request.discover("_gofastr._tcp.", 1000, 33), "maxPeers > 32 rejected");
        expectThrows(() -> NearbyPolicy.Request.advertise("_gofastr._tcp.", "", 8080, null), "empty name rejected");
        expectThrows(() -> NearbyPolicy.Request.advertise("_gofastr._tcp.", "   ", 8080, null), "blank name rejected");
        expectThrows(() -> NearbyPolicy.Request.advertise("_gofastr._tcp.", "Bad\nName", 8080, null), "control char name rejected");
        expectThrows(() -> NearbyPolicy.Request.advertise("_gofastr._tcp.", repeat("a", 64), 8080, null), "64-byte name rejected");
        expectThrows(() -> NearbyPolicy.Request.advertise("_gofastr._tcp.", "Ok", 0, null), "port 0 rejected on advertise");
        expectThrows(() -> NearbyPolicy.Request.advertise("_gofastr._tcp.", "Ok", 65536, null), "port > 65535 rejected on advertise");
        expectThrows(() -> NearbyPolicy.Request.stopAdvertise("peer-0123456789abcdef0123456789abcdef"), "wrong prefix rejected on stop-advertise");
    }

    private static void testOpaqueIds() {
        byte[] keyA = new byte[32];
        Arrays.fill(keyA, (byte) 0x11);
        byte[] keyB = new byte[32];
        Arrays.fill(keyB, (byte) 0x22);
        AtomicInteger counter = new AtomicInteger(1);

        NearbyPolicy.IdGenerator genA = new NearbyPolicy.IdGenerator(keyA, () -> filledBytes(counter.getAndIncrement()));
        NearbyPolicy.IdGenerator genB = new NearbyPolicy.IdGenerator(keyB, () -> filledBytes(counter.getAndIncrement()));

        String id1 = genA.peerId("_gofastr._tcp.", "Studio");
        String id1Again = genA.peerId("_gofastr._tcp.", "Studio");
        String id2 = genA.peerId("_gofastr._tcp.", "Synth");
        String idOtherProcess = genB.peerId("_gofastr._tcp.", "Studio");

        check(NearbyPolicy.isValidPeerId(id1), "peer ID format matches regex: " + id1);
        checkEqual(id1, id1Again, "peer ID deterministic within process");
        check(!id1.equals(id2), "distinct peers produce distinct IDs");
        check(!id1.equals(idOtherProcess), "distinct process keys produce distinct IDs");
        check(!id1.contains("Studio"), "peer ID does not leak service name");

        String adv1 = genA.registrationId();
        String adv2 = genA.registrationId();
        check(NearbyPolicy.isValidRegistrationId(adv1), "registration ID format matches regex: " + adv1);
        check(!adv1.equals(adv2), "distinct advertisements produce distinct registration IDs");
    }

    private static void testTxtAttributeSanitizationAndBounds() {
        Map<String, byte[]> raw = new LinkedHashMap<>();
        raw.put("a_ok", "hello".getBytes(StandardCharsets.UTF_8));
        raw.put("b_empty", null);
        raw.put("c_bad=key", "ignored".getBytes(StandardCharsets.UTF_8));
        raw.put("d_space key", "ignored".getBytes(StandardCharsets.UTF_8));
        raw.put("e_ctrl_val", "line1\nline2".getBytes(StandardCharsets.UTF_8));
        raw.put("f_oversized_val", repeat("x", 65).getBytes(StandardCharsets.UTF_8));
        raw.put("g_invalid_utf8", new byte[]{(byte) 0xFF, (byte) 0xFE});
        raw.put(repeat("h", 33), "oversized key".getBytes(StandardCharsets.UTF_8));
        for (int i = 1; i <= 10; i++) {
            raw.put("k" + (i < 10 ? "0" + i : "" + i), ("v" + i).getBytes(StandardCharsets.UTF_8));
        }

        Map<String, String> clean = NearbyPolicy.sanitizeObservedAttributes(raw);
        checkEqual(8, clean.size(), "observed TXT attributes capped at 8");
        checkEqual("hello", clean.get("a_ok"), "valid attribute kept");
        checkEqual("", clean.get("b_empty"), "null value normalized to empty string");
        check(!clean.containsKey("c_bad=key"), "key with '=' dropped");
        check(!clean.containsKey("d_space key"), "key with space dropped");
        check(!clean.containsKey("e_ctrl_val"), "value with control char dropped");
        check(!clean.containsKey("f_oversized_val"), "oversized value dropped");
        check(!clean.containsKey("g_invalid_utf8"), "invalid UTF-8 dropped");
        check(!clean.containsKey(repeat("h", 33)), "oversized key dropped");

        // Request-side attribute validation is strict and throws instead of dropping.
        Map<String, String> nine = new LinkedHashMap<>();
        for (int i = 0; i < 9; i++) nine.put("k" + i, "v");
        expectThrows(() -> NearbyPolicy.validateRequestAttributes(nine), "9 request attributes rejected");
        expectThrows(() -> NearbyPolicy.validateRequestAttributes(Collections.singletonMap("a=b", "v")), "bad request key rejected");
        expectThrows(() -> NearbyPolicy.validateRequestAttributes(Collections.singletonMap("k", "a\u0007b")), "control request value rejected");
        expectThrows(() -> NearbyPolicy.validateRequestAttributes(Collections.singletonMap("k", repeat("v", 65))), "oversized request value rejected");
    }

    private static void testDiscoverTimeoutZeroPeers() {
        FakePlatform platform = new FakePlatform();
        NearbyPolicy.Controller controller = new NearbyPolicy.Controller(platform, fixedIds());
        List<NearbyPolicy.Outcome> outcomes = new ArrayList<>();
        Object owner = new Object();

        controller.perform(NearbyPolicy.Request.discover("_gofastr._tcp.", 2500, 8), owner, outcomes::add);
        checkEqual(1, platform.discoveryStarts, "discovery started");
        checkEqual(2500L, platform.lastTimeoutMillis, "timeout scheduled for requested duration");
        checkEqual(0, outcomes.size(), "not settled before timer expires");

        platform.fireLastTimeout();
        checkEqual(1, outcomes.size(), "settled once on timeout");
        checkEqual("completed", outcomes.get(0).status, "completed on timeout");
        checkEqual(0, outcomes.get(0).peers.size(), "zero peers allowed");
        checkEqual(1, platform.discoveryStops, "discovery listener stopped on timeout");
        check(!controller.hasActiveDiscovery(), "no active discovery after timeout");

        // Late peer callback after timeout must be ignored and never re-settle.
        platform.lastDiscoverySink.onPeerResolved("Late", "_gofastr._tcp.", 9000, null);
        checkEqual(1, outcomes.size(), "late peer ignored after timeout");
    }

    private static void testDiscoverDeduplicationAndMaxPeersCap() {
        FakePlatform platform = new FakePlatform();
        NearbyPolicy.Controller controller = new NearbyPolicy.Controller(platform, fixedIds());
        List<NearbyPolicy.Outcome> outcomes = new ArrayList<>();
        Object owner = new Object();

        controller.perform(NearbyPolicy.Request.discover("_gofastr._tcp.", 5000, 2), owner, outcomes::add);

        // Wrong service type and invalid names are ignored.
        platform.lastDiscoverySink.onPeerResolved("Other", "_other._tcp.", 8080, null);
        platform.lastDiscoverySink.onPeerResolved("Bad\nPeer", "_gofastr._tcp.", 8080, null);
        platform.lastDiscoverySink.onPeerResolved("BadPort", "_gofastr._tcp.", 70000, null);

        // First peer (Android leading-dot format).
        Map<String, byte[]> attrs1 = Collections.singletonMap("v", "1".getBytes(StandardCharsets.UTF_8));
        platform.lastDiscoverySink.onPeerResolved("Desk", "._gofastr._tcp", 4000, attrs1);
        checkEqual(0, outcomes.size(), "not settled before cap");

        // Same peer resolved again updates in place (deduplicated, still count == 1).
        Map<String, byte[]> attrsUpdated = Collections.singletonMap("v", "2".getBytes(StandardCharsets.UTF_8));
        platform.lastDiscoverySink.onPeerResolved("Desk", "_gofastr._tcp.", 4001, attrsUpdated);
        checkEqual(0, outcomes.size(), "duplicate peer does not count toward cap");

        // Second distinct peer hits maxPeers=2 -> settles immediately and stops discovery + cancels timer.
        platform.lastDiscoverySink.onPeerResolved("Synth", "_gofastr._tcp.", 5000, null);
        checkEqual(1, outcomes.size(), "settled immediately on maxPeers cap");
        checkEqual("completed", outcomes.get(0).status, "completed on cap");
        checkEqual(2, outcomes.get(0).peers.size(), "exactly 2 peers returned");
        checkEqual("Desk", outcomes.get(0).peers.get(0).name, "first peer name");
        checkEqual(4001, outcomes.get(0).peers.get(0).port, "deduplicated peer updated port");
        checkEqual("2", outcomes.get(0).peers.get(0).attributes.get("v"), "deduplicated peer updated TXT");
        checkEqual("Synth", outcomes.get(0).peers.get(1).name, "second peer name");
        checkEqual(1, platform.discoveryStops, "discovery stopped when cap reached");
        checkEqual(1, platform.timeoutsCancelled, "timeout cancelled when cap reached");

        // Third late peer and late timer fire are suppressed.
        platform.lastDiscoverySink.onPeerResolved("Extra", "_gofastr._tcp.", 6000, null);
        platform.fireLastTimeout();
        checkEqual(1, outcomes.size(), "single-settlement preserved after cap");
    }

    private static void testDiscoverLateCallbacksAndErrors() {
        FakePlatform platform = new FakePlatform();
        NearbyPolicy.Controller controller = new NearbyPolicy.Controller(platform, fixedIds());
        List<NearbyPolicy.Outcome> outcomes = new ArrayList<>();
        Object owner = new Object();

        controller.perform(NearbyPolicy.Request.discover("_gofastr._tcp.", 5000, 4), owner, outcomes::add);
        // Second concurrent discovery rejected without disturbing the active one.
        List<NearbyPolicy.Outcome> concurrent = new ArrayList<>();
        controller.perform(NearbyPolicy.Request.discover("_gofastr._tcp.", 5000, 4), owner, concurrent::add);
        checkEqual(1, concurrent.size(), "concurrent discover settled immediately");
        checkEqual("failed", concurrent.get(0).status, "concurrent discover rejected as failed");
        checkEqual(0, outcomes.size(), "active discover unaffected");

        // Discovery failure settles once and stops listener.
        platform.lastDiscoverySink.onDiscoveryFailed("NSD internal failure");
        checkEqual(1, outcomes.size(), "failed once");
        checkEqual("failed", outcomes.get(0).status, "status failed");
        checkEqual(1, platform.discoveryStops, "listener stopped on failure");

        // Late failure and peer callback after failure are ignored.
        platform.lastDiscoverySink.onDiscoveryFailed("Second failure");
        platform.lastDiscoverySink.onPeerResolved("Late", "_gofastr._tcp.", 1234, null);
        checkEqual(1, outcomes.size(), "late callbacks suppressed after failure");
    }

    private static void testAdvertiseAndStopLifecycle() {
        FakePlatform platform = new FakePlatform();
        NearbyPolicy.Controller controller = new NearbyPolicy.Controller(platform, fixedIds());
        List<NearbyPolicy.Outcome> advOutcomes = new ArrayList<>();
        Object owner = new Object();

        Map<String, String> attrs = Collections.singletonMap("role", "host");
        controller.perform(NearbyPolicy.Request.advertise("_gofastr._tcp.", "Studio", 5150, attrs), owner, advOutcomes::add);
        checkEqual(1, platform.registrationStarts, "registerService called");
        checkEqual(0, advOutcomes.size(), "waiting for onRegistered");

        // OS deduplicates the name.
        platform.lastRegistrationSink.onRegistered("Studio (2)");
        checkEqual(1, advOutcomes.size(), "advertise settled once");
        checkEqual("completed", advOutcomes.get(0).status, "advertise completed");
        checkEqual("Studio (2)", advOutcomes.get(0).name, "OS assigned name returned");
        String regId = advOutcomes.get(0).registrationId;
        check(NearbyPolicy.isValidRegistrationId(regId), "opaque registration ID returned");
        check(controller.hasActiveAdvertisement(), "advertisement stays active while foreground");

        // Late duplicate onRegistered is ignored.
        platform.lastRegistrationSink.onRegistered("Studio (3)");
        checkEqual(1, advOutcomes.size(), "duplicate onRegistered ignored");

        // Stop with wrong ID leaves active advertisement untouched.
        List<NearbyPolicy.Outcome> wrongStop = new ArrayList<>();
        controller.perform(NearbyPolicy.Request.stopAdvertise("adv-ffffffffffffffffffffffffffffffff"), owner, wrongStop::add);
        checkEqual("completed", wrongStop.get(0).status, "mismatch stop completes");
        check(!wrongStop.get(0).stopped, "mismatch stop reports stopped=false");
        checkEqual(0, platform.registrationStops, "active registration not stopped on ID mismatch");
        check(controller.hasActiveAdvertisement(), "active registration still active");

        // Stop with matching ID unregisters cleanly.
        List<NearbyPolicy.Outcome> stopOutcomes = new ArrayList<>();
        controller.perform(NearbyPolicy.Request.stopAdvertise(regId), owner, stopOutcomes::add);
        checkEqual("completed", stopOutcomes.get(0).status, "stop completed");
        check(stopOutcomes.get(0).stopped, "stop reports stopped=true");
        checkEqual(regId, stopOutcomes.get(0).registrationId, "stopped registration ID echoed");
        checkEqual(1, platform.registrationStops, "unregisterService called once");
        check(!controller.hasActiveAdvertisement(), "no active advertisement after stop");

        // Stopping again is idempotent.
        List<NearbyPolicy.Outcome> repeatStop = new ArrayList<>();
        controller.perform(NearbyPolicy.Request.stopAdvertise(""), owner, repeatStop::add);
        checkEqual("completed", repeatStop.get(0).status, "repeat stop completes");
        check(!repeatStop.get(0).stopped, "repeat stop reports stopped=false");
        checkEqual(1, platform.registrationStops, "unregisterService not called twice");
    }

    private static void testPauseStopOwnerLossAndDisposeTeardown() {
        // 1. Pause stops both active discovery and active advertisement.
        FakePlatform platform = new FakePlatform();
        NearbyPolicy.Controller controller = new NearbyPolicy.Controller(platform, fixedIds());
        Object owner = new Object();
        List<NearbyPolicy.Outcome> advOut = new ArrayList<>();
        List<NearbyPolicy.Outcome> discOut = new ArrayList<>();

        controller.perform(NearbyPolicy.Request.advertise("_gofastr._tcp.", "Studio", 5150, null), owner, advOut::add);
        platform.lastRegistrationSink.onRegistered("Studio");
        controller.perform(NearbyPolicy.Request.discover("_gofastr._tcp.", 5000, 8), owner, discOut::add);

        controller.onPause();
        checkEqual(1, platform.discoveryStops, "pause stops discovery");
        checkEqual(1, platform.registrationStops, "pause unregisters advertisement");
        checkEqual(1, discOut.size(), "pause settles pending discovery");
        checkEqual("cancelled", discOut.get(0).status, "pause cancels discovery");
        check(!controller.hasActiveDiscovery(), "no active discovery after pause");
        check(!controller.hasActiveAdvertisement(), "no active advertisement after pause");

        // 2. Owner loss only tears down sessions belonging to that owner.
        Object ownerA = new Object();
        Object ownerB = new Object();
        List<NearbyPolicy.Outcome> advA = new ArrayList<>();
        List<NearbyPolicy.Outcome> discA = new ArrayList<>();
        controller.perform(NearbyPolicy.Request.advertise("_gofastr._tcp.", "PeerA", 6000, null), ownerA, advA::add);
        platform.lastRegistrationSink.onRegistered("PeerA");
        controller.perform(NearbyPolicy.Request.discover("_gofastr._tcp.", 5000, 8), ownerA, discA::add);

        controller.onOwnerLost(ownerB);
        check(controller.hasActiveDiscovery(), "unrelated owner loss keeps discovery");
        check(controller.hasActiveAdvertisement(), "unrelated owner loss keeps advertisement");

        controller.onOwnerLost(ownerA);
        checkEqual(2, platform.discoveryStops, "owner loss stops discovery");
        checkEqual(2, platform.registrationStops, "owner loss unregisters advertisement");
        checkEqual("cancelled", discA.get(0).status, "owner loss cancels discovery");

        // 3. Dispose tears down everything and refuses further work.
        List<NearbyPolicy.Outcome> advDispose = new ArrayList<>();
        controller.perform(NearbyPolicy.Request.advertise("_gofastr._tcp.", "PeerDispose", 6001, null), ownerA, advDispose::add);
        platform.lastRegistrationSink.onRegistered("PeerDispose");
        controller.dispose();
        checkEqual(3, platform.registrationStops, "dispose unregisters advertisement");
        check(controller.isDisposed(), "controller marked disposed");

        List<NearbyPolicy.Outcome> afterDispose = new ArrayList<>();
        controller.perform(NearbyPolicy.Request.discover("_gofastr._tcp.", 5000, 4), ownerA, afterDispose::add);
        checkEqual("cancelled", afterDispose.get(0).status, "post-dispose request cancelled");
        checkEqual(2, platform.discoveryStarts, "post-dispose never starts NSD discovery");
    }

    private static void testInFlightAdvertiseTeardownRace() {
        FakePlatform platform = new FakePlatform();
        NearbyPolicy.Controller controller = new NearbyPolicy.Controller(platform, fixedIds());
        Object owner = new Object();
        List<NearbyPolicy.Outcome> advOut = new ArrayList<>();

        controller.perform(NearbyPolicy.Request.advertise("_gofastr._tcp.", "Race", 7000, null), owner, advOut::add);
        NearbyPolicy.RegistrationSink sink = platform.lastRegistrationSink;

        // Activity pauses before onRegistered fires.
        controller.onPause();
        checkEqual(1, advOut.size(), "in-flight advertise cancelled on pause");
        checkEqual("cancelled", advOut.get(0).status, "status cancelled");
        checkEqual(1, platform.registrationStops, "unregister called on pause");

        // Late onRegistered arrives after pause -> must not settle again or re-activate advertisement.
        sink.onRegistered("Race");
        checkEqual(1, advOut.size(), "late onRegistered does not double-settle");
        check(!controller.hasActiveAdvertisement(), "late onRegistered does not leave background ad");
    }

    private static void testUnavailableAndBackgroundRefusal() {
        FakePlatform platform = new FakePlatform();
        platform.available = false;
        NearbyPolicy.Controller controller = new NearbyPolicy.Controller(platform, fixedIds());
        List<NearbyPolicy.Outcome> out = new ArrayList<>();
        controller.perform(NearbyPolicy.Request.discover("_gofastr._tcp.", 1000, 4), new Object(), out::add);
        checkEqual("unsupported", out.get(0).status, "unavailable platform returns unsupported");
        checkEqual(0, platform.discoveryStarts, "unavailable never starts discovery");

        platform.available = true;
        platform.foreground = false;
        List<NearbyPolicy.Outcome> bg = new ArrayList<>();
        controller.perform(NearbyPolicy.Request.discover("_gofastr._tcp.", 1000, 4), new Object(), bg::add);
        checkEqual("cancelled", bg.get(0).status, "background discover returns cancelled");
        checkEqual(0, platform.discoveryStarts, "background never starts discovery");
    }

    private static NearbyPolicy.IdGenerator fixedIds() {
        byte[] key = new byte[32];
        Arrays.fill(key, (byte) 0x42);
        AtomicInteger counter = new AtomicInteger(1);
        return new NearbyPolicy.IdGenerator(key, () -> filledBytes(counter.getAndIncrement()));
    }

    private static byte[] filledBytes(int seed) {
        byte[] bytes = new byte[16];
        for (int i = 0; i < bytes.length; i++) bytes[i] = (byte) (seed * 17 + i);
        return bytes;
    }

    private static String repeat(String value, int count) {
        StringBuilder out = new StringBuilder(value.length() * count);
        for (int i = 0; i < count; i++) out.append(value);
        return out.toString();
    }

    private static void expectThrows(Runnable run, String label) {
        try {
            run.run();
        } catch (IllegalArgumentException expected) {
            return;
        }
        throw new AssertionError("expected IllegalArgumentException: " + label);
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError("assertion failed: " + message);
    }

    private static void checkEqual(Object expected, Object actual, String message) {
        if (expected == null ? actual != null : !expected.equals(actual)) {
            throw new AssertionError(message + ": expected=" + expected + " actual=" + actual);
        }
    }

    private static final class FakePlatform implements NearbyPolicy.Platform {
        boolean available = true;
        boolean foreground = true;
        int discoveryStarts;
        int discoveryStops;
        int registrationStarts;
        int registrationStops;
        int timeoutsCancelled;
        long lastTimeoutMillis;
        Runnable lastTimeoutTask;
        boolean lastTimeoutCancelled;
        NearbyPolicy.DiscoverySink lastDiscoverySink;
        NearbyPolicy.RegistrationSink lastRegistrationSink;

        @Override public boolean isAvailable() { return available; }
        @Override public boolean isForeground() { return foreground; }

        @Override public Runnable scheduleTimeout(Runnable task, long delayMillis) {
            lastTimeoutTask = task;
            lastTimeoutMillis = delayMillis;
            lastTimeoutCancelled = false;
            return () -> {
                if (!lastTimeoutCancelled) {
                    lastTimeoutCancelled = true;
                    timeoutsCancelled++;
                }
            };
        }

        void fireLastTimeout() {
            if (lastTimeoutTask != null && !lastTimeoutCancelled) {
                lastTimeoutTask.run();
            }
        }

        @Override public NearbyPolicy.DiscoveryHandle startDiscovery(String serviceType, NearbyPolicy.DiscoverySink sink) {
            discoveryStarts++;
            lastDiscoverySink = sink;
            return () -> discoveryStops++;
        }

        @Override public NearbyPolicy.RegistrationHandle registerService(
            String serviceType, String name, int port,
            Map<String, String> attributes, NearbyPolicy.RegistrationSink sink
        ) {
            registrationStarts++;
            lastRegistrationSink = sink;
            return () -> registrationStops++;
        }
    }
}
