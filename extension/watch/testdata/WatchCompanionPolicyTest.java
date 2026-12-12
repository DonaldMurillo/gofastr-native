package dev.gofastr.nativeui;

import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicInteger;

/**
 * Pure-JVM verification suite for unmodified WatchCompanionPolicy.java.
 */
public final class WatchCompanionPolicyTest {
    private static final class MemoryStore implements WatchCompanionPolicy.Store {
        final Map<String, String> data = new LinkedHashMap<>();
        boolean failWrites;

        @Override public String read(String key) {
            return data.get(key);
        }

        @Override public boolean write(String key, String value) {
            if (failWrites) {
                return false;
            }
            data.put(key, value);
            return true;
        }
    }

    private static final class FakeScheduler implements WatchCompanionPolicy.Scheduler {
        Runnable pendingTimeout;
        boolean timeoutCancelled;

        @Override public Runnable scheduleTimeout(long delayMillis, Runnable action) {
            pendingTimeout = action;
            timeoutCancelled = false;
            return () -> {
                timeoutCancelled = true;
                if (pendingTimeout == action) {
                    pendingTimeout = null;
                }
            };
        }

        @Override public void post(Runnable action) {
            action.run();
        }

        void fireTimeout() {
            Runnable action = pendingTimeout;
            pendingTimeout = null;
            if (action != null) {
                action.run();
            }
        }
    }

    private static final class FakeTransport implements WatchCompanionPolicy.Transport {
        boolean available = true;
        boolean paired = true;
        boolean companionInstalled = true;
        boolean reachable = true;
        boolean confirmStateDelivery = true;
        int publishCalls;
        int sendCalls;
        int cancelCalls;
        String lastSendMessageId;
        String lastSendTopic;
        String lastSendPayload;
        int lastSendTimeout;
        WatchCompanionPolicy.SendCallback lastCallback;

        @Override public boolean isAvailable() {
            return available;
        }

        @Override public WatchCompanionPolicy.StatusSnapshot status() {
            return new WatchCompanionPolicy.StatusSnapshot(paired, companionInstalled, reachable);
        }

        @Override public boolean publishState(long revision, Map<String, String> entries) {
            publishCalls++;
            return confirmStateDelivery;
        }

        @Override public WatchCompanionPolicy.SendHandle sendMessage(
            String messageId, String topic, String payload, int timeoutMillis, WatchCompanionPolicy.SendCallback callback
        ) {
            sendCalls++;
            lastSendMessageId = messageId;
            lastSendTopic = topic;
            lastSendPayload = payload;
            lastSendTimeout = timeoutMillis;
            lastCallback = callback;
            return () -> cancelCalls++;
        }
    }

    private static void assertTrue(boolean condition, String message) {
        if (!condition) {
            throw new AssertionError("Assertion failed: " + message);
        }
    }

    private static void assertEquals(Object expected, Object actual, String message) {
        if (expected == null ? actual != null : !expected.equals(actual)) {
            throw new AssertionError(message + " expected=" + expected + " actual=" + actual);
        }
    }

    private static WatchCompanionPolicy.Outcome performSync(WatchCompanionPolicy policy, WatchCompanionPolicy.Request req) {
        List<WatchCompanionPolicy.Outcome> results = new ArrayList<>();
        policy.perform(req, "screen-1", () -> true, results::add);
        assertEquals(1, results.size(), "expected synchronous single settlement");
        return results.get(0);
    }

    private static void testCapabilityDiscoveryAndUnavailable() {
        MemoryStore store = new MemoryStore();
        FakeScheduler scheduler = new FakeScheduler();
        FakeTransport transport = new FakeTransport();
        transport.available = false;

        WatchCompanionPolicy policy = new WatchCompanionPolicy(store, transport, scheduler, () -> 1_700_000_000_000L);
        assertEquals("unavailable", policy.capabilityStatus(), "unavailable transport capability");
        assertEquals(5, WatchCompanionPolicy.operations().size(), "five advertised operations");

        WatchCompanionPolicy.Outcome out = performSync(policy, WatchCompanionPolicy.Request.status());
        assertEquals("unsupported", out.status, "status when unavailable must settle unsupported");

        transport.available = true;
        assertEquals("available", policy.capabilityStatus(), "available transport capability");
    }

    private static void testStatusAndMonotonicStatePersistence() {
        MemoryStore store = new MemoryStore();
        FakeScheduler scheduler = new FakeScheduler();
        FakeTransport transport = new FakeTransport();
        transport.paired = true;
        transport.companionInstalled = true;
        transport.reachable = false;
        WatchCompanionPolicy policy = new WatchCompanionPolicy(store, transport, scheduler, () -> 1_700_000_000_000L);

        WatchCompanionPolicy.Outcome status0 = performSync(policy, WatchCompanionPolicy.Request.status());
        assertEquals("completed", status0.status, "initial status");
        assertTrue(status0.paired && status0.companionInstalled && !status0.reachable, "honest unreachable status");
        assertEquals(0L, status0.stateRevision, "initial revision 0");
        assertEquals(0, status0.pendingMessages, "initial pending 0");

        // Update state while unreachable -> persisted durably, delivered=false.
        Map<String, String> snap1 = new LinkedHashMap<>();
        snap1.put("workout", "running");
        snap1.put("hr_zone", "2");
        WatchCompanionPolicy.Outcome upd1 = performSync(policy, WatchCompanionPolicy.Request.updateState(1, snap1));
        assertEquals("completed", upd1.status, "update-state rev 1");
        assertEquals(1L, upd1.acceptedRevision, "acceptedRevision 1");
        assertTrue(!upd1.delivered, "unreachable update must report delivered=false");
        assertEquals(0, transport.publishCalls, "unreachable update must not claim transport publish");

        // Stale equal revision rejected cleanly without changing state.
        WatchCompanionPolicy.Outcome staleEq = performSync(policy, WatchCompanionPolicy.Request.updateState(1, Collections.singletonMap("workout", "stale")));
        assertEquals("failed", staleEq.status, "equal revision must fail");
        assertEquals("running", policy.currentState().entries.get("workout"), "state unchanged after equal revision");

        // Reachable update -> delivered=true when transport confirms.
        transport.reachable = true;
        transport.confirmStateDelivery = true;
        WatchCompanionPolicy.Outcome upd2 = performSync(policy, WatchCompanionPolicy.Request.updateState(4, Collections.singletonMap("workout", "cycling")));
        assertEquals("completed", upd2.status, "update-state rev 4");
        assertEquals(4L, upd2.acceptedRevision, "acceptedRevision 4");
        assertTrue(upd2.delivered, "reachable confirmed update reports delivered=true");
        assertEquals(1, transport.publishCalls, "transport publish called once");

        // Transport declining confirmation reports delivered=false honestly.
        transport.confirmStateDelivery = false;
        WatchCompanionPolicy.Outcome upd3 = performSync(policy, WatchCompanionPolicy.Request.updateState(5, Collections.singletonMap("workout", "paused")));
        assertEquals("completed", upd3.status, "update-state rev 5");
        assertTrue(!upd3.delivered, "unconfirmed publish must report delivered=false");

        // Simulate app restart with a brand new WatchCompanionPolicy sharing the same Store.
        WatchCompanionPolicy restarted = new WatchCompanionPolicy(store, transport, scheduler, () -> 1_700_000_001_000L);
        WatchCompanionPolicy.Outcome restartedStatus = performSync(restarted, WatchCompanionPolicy.Request.status());
        assertEquals(5L, restartedStatus.stateRevision, "persisted revision survives restart");
        assertEquals("paused", restarted.currentState().entries.get("workout"), "persisted entries survive restart");

        // Regressing revision rejected after restart.
        WatchCompanionPolicy.Outcome regressing = performSync(restarted, WatchCompanionPolicy.Request.updateState(3, Collections.emptyMap()));
        assertEquals("failed", regressing.status, "regressing revision rejected after restart");

        // Write failure does not advance revision.
        store.failWrites = true;
        WatchCompanionPolicy.Outcome writeFail = performSync(restarted, WatchCompanionPolicy.Request.updateState(6, Collections.singletonMap("a", "b")));
        assertEquals("failed", writeFail.status, "store write failure must fail");
        store.failWrites = false;
        assertEquals(5L, restarted.currentState().revision, "revision unchanged after store failure");
    }

    private static void testSendMessageReachableUnreachableTimeoutAndSingleSettlement() {
        MemoryStore store = new MemoryStore();
        FakeScheduler scheduler = new FakeScheduler();
        FakeTransport transport = new FakeTransport();
        WatchCompanionPolicy policy = new WatchCompanionPolicy(store, transport, scheduler, () -> 1_700_000_000_000L);

        // Unreachable must fail honestly without invoking transport.sendMessage.
        transport.reachable = false;
        WatchCompanionPolicy.Outcome unreachableOut = performSync(policy, WatchCompanionPolicy.Request.sendMessage("ping", "hi", 3000));
        assertEquals("failed", unreachableOut.status, "unreachable send must fail");
        assertEquals(0, transport.sendCalls, "transport must not be called when unreachable");

        // Reachable with reply + duplicate late callbacks ignored (single settlement).
        transport.reachable = true;
        List<WatchCompanionPolicy.Outcome> outcomes = new ArrayList<>();
        policy.perform(WatchCompanionPolicy.Request.sendMessage("workout.lap", "{\"lap\":1}", 0), "owner-A", () -> true, outcomes::add);
        assertEquals(1, transport.sendCalls, "send called once");
        assertEquals(WatchCompanionPolicy.DEFAULT_TIMEOUT_MILLIS, transport.lastSendTimeout, "default timeout 5000");
        assertTrue(WatchCompanionPolicy.validMessageId(transport.lastSendMessageId), "valid opaque messageId");

        // Second concurrent send rejected cleanly.
        WatchCompanionPolicy.Outcome concurrent = performSync(policy, WatchCompanionPolicy.Request.sendMessage("ping", "", 1000));
        assertEquals("failed", concurrent.status, "concurrent send must fail");

        transport.lastCallback.onReply("{\"ack\":1}");
        transport.lastCallback.onReply("{\"ack\":2}");
        transport.lastCallback.onFailure("failed", "late error");
        scheduler.fireTimeout();

        assertEquals(1, outcomes.size(), "single settlement enforced");
        assertEquals("completed", outcomes.get(0).status, "send completed");
        assertEquals(transport.lastSendMessageId, outcomes.get(0).messageId, "matching messageId");
        assertEquals("{\"ack\":1}", outcomes.get(0).replyPayload, "matching reply");
        assertTrue(scheduler.timeoutCancelled, "timeout cancelled on reply");

        // Timeout cancels transport handle and settles once.
        outcomes.clear();
        policy.perform(WatchCompanionPolicy.Request.sendMessage("slow", "body", 2000), "owner-A", () -> true, outcomes::add);
        int cancelsBefore = transport.cancelCalls;
        scheduler.fireTimeout();
        transport.lastCallback.onReply("too-late");
        assertEquals(1, outcomes.size(), "timeout settles once");
        assertEquals("failed", outcomes.get(0).status, "timeout settles as failed");
        assertEquals(cancelsBefore + 1, transport.cancelCalls, "timeout cancels transport handle");

        // Oversized reply (> 8 KiB) rejected cleanly.
        outcomes.clear();
        policy.perform(WatchCompanionPolicy.Request.sendMessage("big-reply", "", 2000), "owner-A", () -> true, outcomes::add);
        StringBuilder huge = new StringBuilder();
        for (int i = 0; i < WatchCompanionPolicy.MAX_REPLY_BYTES + 1; i++) {
            huge.append('r');
        }
        transport.lastCallback.onReply(huge.toString());
        assertEquals(1, outcomes.size(), "oversized reply settles once");
        assertEquals("failed", outcomes.get(0).status, "oversized reply rejected");
    }

    private static void testLifecycleCancellationPauseOwnerLossDispose() {
        MemoryStore store = new MemoryStore();
        FakeScheduler scheduler = new FakeScheduler();
        FakeTransport transport = new FakeTransport();
        WatchCompanionPolicy policy = new WatchCompanionPolicy(store, transport, scheduler, () -> 1_700_000_000_000L);

        // 1. onPause cancels pending foreground send.
        List<WatchCompanionPolicy.Outcome> outcomes = new ArrayList<>();
        policy.perform(WatchCompanionPolicy.Request.sendMessage("ping", "", 4000), "owner-1", () -> true, outcomes::add);
        int cancelsBefore = transport.cancelCalls;
        policy.onPause();
        transport.lastCallback.onReply("late-after-pause");
        assertEquals(1, outcomes.size(), "pause settles once");
        assertEquals("cancelled", outcomes.get(0).status, "pause settles as cancelled");
        assertEquals(cancelsBefore + 1, transport.cancelCalls, "pause cancels handle");

        // 2. onOwnerLost ignores unrelated owner, cancels matching owner.
        outcomes.clear();
        policy.perform(WatchCompanionPolicy.Request.sendMessage("ping", "", 4000), "owner-2", () -> true, outcomes::add);
        policy.onOwnerLost("other-owner");
        assertEquals(0, outcomes.size(), "unrelated owner loss does not cancel");
        cancelsBefore = transport.cancelCalls;
        policy.onOwnerLost("owner-2");
        assertEquals(1, outcomes.size(), "matching owner loss settles once");
        assertEquals("cancelled", outcomes.get(0).status, "owner loss settles as cancelled");
        assertEquals(cancelsBefore + 1, transport.cancelCalls, "owner loss cancels handle");

        // 3. dispose cancels pending send and rejects future requests.
        outcomes.clear();
        policy.perform(WatchCompanionPolicy.Request.sendMessage("ping", "", 4000), "owner-3", () -> true, outcomes::add);
        cancelsBefore = transport.cancelCalls;
        policy.dispose();
        assertEquals(1, outcomes.size(), "dispose settles once");
        assertEquals("cancelled", outcomes.get(0).status, "dispose settles as cancelled");
        assertEquals(cancelsBefore + 1, transport.cancelCalls, "dispose cancels handle");

        WatchCompanionPolicy.Outcome afterDispose = performSync(policy, WatchCompanionPolicy.Request.status());
        assertEquals("cancelled", afterDispose.status, "requests after dispose settle cancelled");
    }

    private static void testInboxAtLeastOnceIdempotencyAndCap() {
        MemoryStore store = new MemoryStore();
        FakeScheduler scheduler = new FakeScheduler();
        FakeTransport transport = new FakeTransport();
        AtomicInteger ticks = new AtomicInteger(100);
        WatchCompanionPolicy policy = new WatchCompanionPolicy(store, transport, scheduler, () -> 1_700_000_000_000L + ticks.incrementAndGet());

        // Empty inbox.
        WatchCompanionPolicy.Outcome empty = performSync(policy, WatchCompanionPolicy.Request.nextMessage());
        assertEquals("completed", empty.status, "empty next-message completed");
        assertTrue(!empty.hasMessage && empty.inboundMessage == null, "empty inbox hasMessage=false");

        // Enqueue 2 messages -> peek does not remove!
        String id1 = policy.enqueueInbound("lap", "{\"n\":1}", 1_700_000_000_001L);
        String id2 = policy.enqueueInbound("lap", "{\"n\":2}", 1_700_000_000_002L);
        assertTrue(WatchCompanionPolicy.validMessageId(id1), "valid id1");
        assertTrue(WatchCompanionPolicy.validMessageId(id2), "valid id2");

        WatchCompanionPolicy.Outcome peek1 = performSync(policy, WatchCompanionPolicy.Request.nextMessage());
        WatchCompanionPolicy.Outcome peek2 = performSync(policy, WatchCompanionPolicy.Request.nextMessage());
        assertTrue(peek1.hasMessage && id1.equals(peek1.inboundMessage.id), "first peek returns oldest");
        assertTrue(peek2.hasMessage && id1.equals(peek2.inboundMessage.id), "second peek still returns oldest");

        // Acknowledge removes id1; re-acknowledging id1 is idempotent.
        WatchCompanionPolicy.Outcome ack1 = performSync(policy, WatchCompanionPolicy.Request.acknowledge(id1));
        assertEquals("completed", ack1.status, "ack1 completed");
        assertEquals(id1, ack1.messageId, "ack1 messageId");
        assertEquals(1, ack1.pendingMessages, "1 message left after ack1");

        WatchCompanionPolicy.Outcome ack1Again = performSync(policy, WatchCompanionPolicy.Request.acknowledge(id1));
        assertEquals("completed", ack1Again.status, "idempotent re-ack completed");
        assertEquals(1, ack1Again.pendingMessages, "still 1 message left");

        // Next peek now returns id2.
        WatchCompanionPolicy.Outcome peekAfterAck = performSync(policy, WatchCompanionPolicy.Request.nextMessage());
        assertTrue(peekAfterAck.hasMessage && id2.equals(peekAfterAck.inboundMessage.id), "peek after ack returns second");

        // Clear id2 then verify 32-entry FIFO cap with 35 enqueued messages.
        performSync(policy, WatchCompanionPolicy.Request.acknowledge(id2));
        List<String> ids = new ArrayList<>();
        for (int i = 0; i < 35; i++) {
            String id = policy.enqueueInbound("tick", "msg-" + i, 1_700_000_001_000L + i);
            assertTrue(WatchCompanionPolicy.validMessageId(id), "generated id " + i);
            ids.add(id);
        }
        WatchCompanionPolicy.Outcome capStatus = performSync(policy, WatchCompanionPolicy.Request.status());
        assertEquals(WatchCompanionPolicy.MAX_INBOX_ENTRIES, capStatus.pendingMessages, "inbox capped at 32");
        WatchCompanionPolicy.Outcome oldestKept = performSync(policy, WatchCompanionPolicy.Request.nextMessage());
        assertEquals(ids.get(3), oldestKept.inboundMessage.id, "oldest 3 evicted, index 3 is oldest remaining");
        assertEquals("msg-3", oldestKept.inboundMessage.payload, "oldest remaining payload matches");

        // Verify inbox survives restart.
        WatchCompanionPolicy restarted = new WatchCompanionPolicy(store, transport, scheduler, () -> 1_700_000_002_000L);
        WatchCompanionPolicy.Outcome persistedPeek = performSync(restarted, WatchCompanionPolicy.Request.nextMessage());
        assertEquals(ids.get(3), persistedPeek.inboundMessage.id, "inbox survives restart");
    }

    private static void testBoundsAndInvalidInputs() {
        MemoryStore store = new MemoryStore();
        FakeScheduler scheduler = new FakeScheduler();
        FakeTransport transport = new FakeTransport();
        WatchCompanionPolicy policy = new WatchCompanionPolicy(store, transport, scheduler, () -> 1_700_000_000_000L);

        // Oversized state (> 32 entries)
        Map<String, String> tooMany = new LinkedHashMap<>();
        for (int i = 0; i <= WatchCompanionPolicy.MAX_STATE_ENTRIES; i++) {
            tooMany.put("k" + i, "v");
        }
        assertEquals("failed", performSync(policy, WatchCompanionPolicy.Request.updateState(1, tooMany)).status, ">32 entries rejected");

        // Oversized state (> 8 KiB JSON)
        Map<String, String> tooBig = new LinkedHashMap<>();
        StringBuilder val900 = new StringBuilder();
        for (int i = 0; i < 900; i++) val900.append('x');
        for (int i = 0; i < 20; i++) {
            tooBig.put("key" + i, val900.toString());
        }
        assertEquals("failed", performSync(policy, WatchCompanionPolicy.Request.updateState(1, tooBig)).status, ">8 KiB state rejected");

        // Control char in key
        assertEquals("failed", performSync(policy, WatchCompanionPolicy.Request.updateState(1, Collections.singletonMap("bad\nkey", "ok"))).status, "control char key rejected");

        // Oversized send-message payload (> 8 KiB)
        StringBuilder payloadOver = new StringBuilder();
        for (int i = 0; i < WatchCompanionPolicy.MAX_REQUEST_BYTES + 1; i++) payloadOver.append('p');
        assertEquals("failed", performSync(policy, WatchCompanionPolicy.Request.sendMessage("topic", payloadOver.toString(), 1000)).status, ">8 KiB send payload rejected");

        // Oversized / invalid inbound enqueue rejected
        assertTrue(policy.enqueueInbound("bad\ttopic", "ok", 100L) == null, "control char inbound topic rejected");
        assertTrue(policy.enqueueInbound("ok", payloadOver.toString(), 100L) == null, ">8 KiB inbound payload rejected");
        assertTrue(policy.enqueueInbound("ok", "a\0b", 100L) == null, "NUL inbound payload rejected");

        // Invalid acknowledge ID rejected
        assertEquals("failed", performSync(policy, WatchCompanionPolicy.Request.acknowledge("not-a-wmsg")).status, "invalid ack id rejected");
    }

    private static void testTransportFailureMessages() {
        FakeTransport transport = new FakeTransport();
        WatchCompanionPolicy policy = new WatchCompanionPolicy(new MemoryStore(), transport, new FakeScheduler(), () -> 1L);
        Map<String, String> expected = new LinkedHashMap<>();
        expected.put("denied", "Watch message was denied.");
        expected.put("unsupported", "Watch messaging is unsupported.");
        expected.put("cancelled", "Watch message was cancelled.");
        expected.put("transport-specific-error", "Watch message could not be sent.");
        expected.put(null, "Watch message could not be sent.");
        for (Map.Entry<String, String> failure : expected.entrySet()) {
            List<WatchCompanionPolicy.Outcome> outcomes = new ArrayList<>();
            policy.perform(WatchCompanionPolicy.Request.sendMessage("ping", "", 1000), "screen", () -> true, outcomes::add);
            transport.lastCallback.onFailure(failure.getKey(), "Connection to /dev/watch failed for node-12345678");
            assertEquals(1, outcomes.size(), "transport failure settles once");
            assertEquals(failure.getValue(), outcomes.get(0).message, "adapter-owned failure message");
            String status = failure.getKey();
            if (status == null || status.equals("transport-specific-error")) status = "failed";
            assertEquals(status, outcomes.get(0).status, "normalized transport failure status");
        }
    }

    public static void main(String[] args) {
        testTransportFailureMessages();
        testCapabilityDiscoveryAndUnavailable();
        testStatusAndMonotonicStatePersistence();
        testSendMessageReachableUnreachableTimeoutAndSingleSettlement();
        testLifecycleCancellationPauseOwnerLossDispose();
        testInboxAtLeastOnceIdempotencyAndCap();
        testBoundsAndInvalidInputs();
        System.out.println("WatchCompanionPolicyTest: all checks passed");
    }
}
